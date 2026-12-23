package com.paragrav.ui.sheets

import android.graphics.Typeface
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.oauth.CommandCodeAuthManager
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.GoogleAccountPool
import com.paragrav.oauth.OAuthManager
import org.json.JSONObject
import java.util.Locale
import java.util.concurrent.Executors

/**
 * Full native Android Google Accounts & BYOK-Only management sheet backed by
 * [GoogleAccountManager] and [OAuthManager].
 *
 * Features:
 * - Lists all saved accounts in the `0600` OAuth vault with active/cooldown/error badges
 * - Per-model quota progress bars & reset countdown timers
 * - Seamless account switching (`GoogleAccountManager.switchToAccount`) off the UI thread
 * - Add Google Account flow (`beginAddAccount`) + in-flight `Cancel & Restore` (`cancelAddAccount`)
 * - Resume saved account (`resumeSavedAccountOrBeginAdd`) or switch to Local No-Login BYOK-only mode (`enterLocalByokMode`)
 * - Two-tap safe account removal (`removeAccount`) & cooldown reset (`resetAccountCooldown`)
 */
object NativeAccountsSheet {

    data class ParsedQuotaModel(
        val label: String,
        val family: String,
        val remainingPercent: Int,
        val resetRemainingMs: Long,
        val disabled: Boolean,
    )

    data class ParsedAccount(
        val id: String,
        val email: String,
        val displayName: String,
        val planName: String,
        val quotaSummary: String,
        val enabled: Boolean,
        val active: Boolean,
        val status: String,
        val inCooldown: Boolean,
        val cooldownRemainingMs: Long,
        val exhaustedModel: String,
        val lastError: String,
        val quotaModels: List<ParsedQuotaModel>,
    )

    data class ParsedAccountsState(
        val ok: Boolean = true,
        val hasDiskToken: Boolean = false,
        val byokEnabled: Boolean = false,
        val activeAccountId: String = "",
        val pendingAddAccount: Boolean = false,
        val accounts: List<ParsedAccount> = emptyList(),
        val error: String = "",
    )

    private val ioExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "NativeAccountsSheetIO").apply { isDaemon = true }
    }

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val sheet = NativeBottomSheet(host.activity, host.resolvePalette())
        val controller = Controller(host, sheet)
        controller.bind()
        return sheet
    }

    private class Controller(
        private val host: SheetHostContext,
        private val sheet: NativeBottomSheet,
    ) {
        private val appCtx = host.activity.applicationContext ?: host.activity
        private var state: ParsedAccountsState = ParsedAccountsState()
        private var hasOAuthDiskToken: Boolean = false
        private var loading: Boolean = true
        private var actionBusy: Boolean = false
        private var statusMessage: String = ""
        private var statusTone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT
        private var confirmRemoveId: String? = null

        fun bind() {
            sheet.addOnDismissListener {
                // Always sync Settings -> Account card & login buttons on sheet close.
                host.notifyStateChanged(NativeSheetRouter.SHEET_GOOGLE_ACCOUNTS, null)
            }
            sheet.setOnThemeChangedListener { render() }
            render()
            refreshAsync()
        }

        private fun refreshAsync() {
            ioExecutor.execute {
                val hasToken = try {
                    OAuthManager.hasToken(appCtx)
                } catch (_: Throwable) {
                    false
                }
                val raw = try {
                    GoogleAccountManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load accounts").toString()
                }
                val parsed = parseAccountsState(raw)
                sheet.postOnUi {
                    hasOAuthDiskToken = hasToken || parsed.hasDiskToken
                    state = parsed
                    loading = false
                    render()
                }
            }
        }

        private fun runMutation(
            workingLabel: String,
            dismissOnSuccess: Boolean = false,
            block: () -> MutationResult,
        ) {
            if (actionBusy) return
            actionBusy = true
            confirmRemoveId = null
            statusMessage = workingLabel
            statusTone = NativeBottomSheet.BadgeTone.ACCENT
            render()
            ioExecutor.execute {
                val result = try {
                    block()
                } catch (t: Throwable) {
                    MutationResult(
                        ok = false,
                        message = t.message ?: "Operation failed",
                        rawStateJson = null,
                        shouldDismiss = false,
                    )
                }
                val hasTokenNow = try {
                    OAuthManager.hasToken(appCtx)
                } catch (_: Throwable) {
                    false
                }
                val nextJson = result.rawStateJson ?: try {
                    GoogleAccountManager.getAccountsStatusJson(appCtx)
                } catch (_: Throwable) {
                    null
                }
                val nextParsed = if (nextJson != null) parseAccountsState(nextJson) else state
                host.notifyStateChanged(NativeSheetRouter.SHEET_GOOGLE_ACCOUNTS, nextJson)
                sheet.postOnUi {
                    actionBusy = false
                    hasOAuthDiskToken = hasTokenNow || nextParsed.hasDiskToken
                    state = nextParsed
                    if (result.ok && (dismissOnSuccess || result.shouldDismiss)) {
                        sheet.dismiss(animated = true)
                    } else {
                        statusMessage = result.message
                        statusTone = if (result.ok) {
                            NativeBottomSheet.BadgeTone.SUCCESS
                        } else {
                            NativeBottomSheet.BadgeTone.DANGER
                        }
                        render()
                    }
                }
            }
        }

        private fun render() {
            val p = sheet.palette
            val count = state.accounts.size
            val headerBadgeText = when {
                loading -> "Loading..."
                hasOAuthDiskToken && count > 0 -> "$count saved"
                !hasOAuthDiskToken -> "BYOK Only"
                else -> "No accounts"
            }
            val headerBadgeTone = when {
                loading -> NativeBottomSheet.BadgeTone.NEUTRAL
                hasOAuthDiskToken -> NativeBottomSheet.BadgeTone.ACCENT
                else -> NativeBottomSheet.BadgeTone.SUCCESS
            }
            sheet.setHeader(
                title = "Google Accounts",
                subtitle = "Manage saved OAuth accounts, per-model quota & BYOK mode.",
                trailingView = sheet.createBadge(headerBadgeText, headerBadgeTone),
            )

            val prevScrollY = sheet.bodyScrollView.scrollY
            sheet.clearBody()

            if (statusMessage.isNotEmpty()) {
                sheet.addBodyView(
                    sheet.createStatusBanner(statusMessage, statusTone),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { bottomMargin = sheet.dp(10) },
                )
            }

            if (loading) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "Loading Google Account Vault...",
                        subtitle = "Reading saved OAuth profiles and quota status.",
                    ),
                )
                sheet.clearFooter()
                return
            }

            // 1. Session Mode Summary Card
            val modeCard = sheet.createCard(elevated = true)
            val modeHeader = sheet.createRow(Gravity.CENTER_VERTICAL)
            val modeTitle = TextView(sheet.activity).apply {
                text = if (hasOAuthDiskToken) {
                    if (state.byokEnabled) "Google OAuth + Hybrid BYOK" else "Google OAuth Active"
                } else {
                    "Local No-Login BYOK Mode"
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            modeHeader.addView(modeTitle, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            modeHeader.addView(
                sheet.createBadge(
                    if (hasOAuthDiskToken) "Signed In" else "Account-Free",
                    if (hasOAuthDiskToken) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.ACCENT,
                ),
            )
            modeCard.addView(modeHeader)

            val modeDesc = TextView(sheet.activity).apply {
                text = if (hasOAuthDiskToken) {
                    "Saved Google accounts are stored in your encrypted-permission 0600 vault. Switching accounts preserves refresh tokens."
                } else {
                    "Paragrav is running without Google login using your own BYOK or Local AI models. Saved Google accounts remain safely in the vault."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.25f)
                setTextColor(p.textMuted)
            }
            modeCard.addView(
                modeDesc,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(5) },
            )

            if (!hasOAuthDiskToken && state.accounts.isNotEmpty()) {
                val quickRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val resumeBtn = sheet.createCompactButton(
                    "Resume Saved Account",
                    NativeBottomSheet.ButtonStyle.PRIMARY,
                ) {
                    runMutation("Resuming saved Google account...") {
                        val raw = GoogleAccountManager.resumeSavedAccountOrBeginAdd(appCtx)
                        val obj = try { JSONObject(raw) } catch (_: Throwable) { JSONObject() }
                        val switched = obj.optBoolean("switched", false)
                        val seamless = obj.optBoolean("seamless", false)
                        MutationResult(
                            ok = obj.optBoolean("ok", switched),
                            message = if (switched) "Resumed saved Google account" else obj.optString("error", "Could not resume account"),
                            rawStateJson = raw,
                            shouldDismiss = switched && !seamless,
                        )
                    }
                }.apply { isEnabled = !actionBusy }
                quickRow.addView(resumeBtn)
                modeCard.addView(
                    quickRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }
            sheet.addBodyView(modeCard)

            // 1b. CommandCode Account Card (Browser Login / auth.json Import)
            val ccProfile = CommandCodeAuthManager.getConnectedProfile(appCtx)
            val ccLocalFile = CommandCodeAuthManager.findLocalAuthFile(appCtx)
            val ccCard = sheet.createCard(elevated = false, accented = ccProfile != null)
            val ccHeader = sheet.createRow(Gravity.CENTER_VERTICAL)
            val ccTitle = TextView(sheet.activity).apply {
                text = "CommandCode Account"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            ccHeader.addView(
                ccTitle,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            ccHeader.addView(
                sheet.createBadge(
                    if (ccProfile != null) "Connected" else "Not Signed In",
                    if (ccProfile != null) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
            )
            ccCard.addView(ccHeader)

            val ccDesc = TextView(sheet.activity).apply {
                text = if (ccProfile != null) {
                    "Signed in as ${ccProfile.name}. Use CommandCode models from Settings -> AI Models & API Keys."
                } else {
                    "Sign in via browser (commandcode.ai) or import ~/.commandcode/auth.json to use CommandCode AI models."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.25f)
                setTextColor(p.textMuted)
            }
            ccCard.addView(
                ccDesc,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(5) },
            )

            val ccActions = sheet.createRow(Gravity.CENTER_VERTICAL)
            val ccLoginBtn = sheet.createCompactButton(
                if (ccProfile != null) "Re-login Browser" else "Sign in with Browser",
                NativeBottomSheet.ButtonStyle.PRIMARY,
            ) {
                actionBusy = true
                statusMessage = "Waiting for CommandCode sign-in in browser..."
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
                render()
                CommandCodeAuthManager.beginBrowserLogin(sheet.activity) { creds, err ->
                    sheet.postOnUi {
                        actionBusy = false
                        if (creds != null) {
                            statusMessage = "Connected CommandCode${if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                        } else {
                            statusMessage = err ?: "CommandCode sign-in failed"
                            statusTone = NativeBottomSheet.BadgeTone.DANGER
                        }
                        render()
                    }
                }
            }.apply { isEnabled = !actionBusy }
            ccActions.addView(ccLoginBtn)

            if (ccLocalFile != null) {
                val ccImportBtn = sheet.createCompactButton(
                    "Import auth.json",
                    NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    actionBusy = true
                    statusMessage = "Importing ~/.commandcode/auth.json..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val (creds, err) = CommandCodeAuthManager.importFromLocalAuthFile(appCtx, validateOnline = true)
                        sheet.postOnUi {
                            actionBusy = false
                            if (creds != null) {
                                statusMessage = "Imported CommandCode${if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                            } else {
                                statusMessage = err ?: "Failed to import auth.json"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                            }
                            render()
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                ccActions.addView(
                    ccImportBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
            }

            if (ccProfile != null) {
                val ccDisconnectBtn = sheet.createCompactButton(
                    "Disconnect",
                    NativeBottomSheet.ButtonStyle.DANGER,
                ) {
                    CommandCodeAuthManager.disconnect(appCtx)
                    statusMessage = "Disconnected CommandCode account"
                    statusTone = NativeBottomSheet.BadgeTone.NEUTRAL
                    render()
                }.apply { isEnabled = !actionBusy }
                ccActions.addView(
                    ccDisconnectBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
            }

            ccCard.addView(
                ccActions,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            sheet.addBodyView(ccCard)

            // 2. Pending Add-Account Notice
            if (state.pendingAddAccount) {
                val pendCard = sheet.createCard(elevated = false, accented = true)
                val pendRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val pendText = TextView(sheet.activity).apply {
                    text = "Adding new Google account in progress..."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                }
                val cancelBtn = sheet.createCompactButton(
                    "Cancel & Restore",
                    NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    runMutation("Restoring previous account...", dismissOnSuccess = true) {
                        val raw = GoogleAccountManager.cancelAddAccount(appCtx)
                        MutationResult(ok = true, message = "Restored previous account", rawStateJson = raw, shouldDismiss = true)
                    }
                }.apply { isEnabled = !actionBusy }
                pendRow.addView(
                    pendText,
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                        marginEnd = sheet.dp(10)
                    },
                )
                pendRow.addView(cancelBtn)
                pendCard.addView(pendRow)
                sheet.addBodyView(
                    pendCard,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }

            // 3. Saved Accounts Section
            sheet.addBodyView(
                sheet.createSectionLabel("Saved Accounts ($count)"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(14) },
            )

            if (state.accounts.isEmpty()) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No Google Accounts Saved",
                        subtitle = "Paragrav works out of the box with BYOK or Local AI. Tap '+ Add Account' below to sign in with Google.",
                    ),
                )
            } else {
                for (i in state.accounts.indices) {
                    val acct = state.accounts[i]
                    val card = buildAccountCard(acct)
                    sheet.addBodyView(
                        card,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            if (i > 0) topMargin = sheet.dp(10)
                        },
                    )
                }
            }

            // 4. Sticky Footer
            renderFooter()

            if (prevScrollY > 0) {
                sheet.bodyScrollView.post {
                    sheet.bodyScrollView.scrollTo(0, prevScrollY)
                }
            }
        }

        private fun buildAccountCard(acct: ParsedAccount): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false, accented = acct.active)

            // Header row: email + metadata + status badge
            val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val infoCol = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            val titleTv = TextView(sheet.activity).apply {
                text = acct.email.ifEmpty { acct.displayName.ifEmpty { acct.id } }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            val metaParts = ArrayList<String>(3)
            if (acct.displayName.isNotEmpty() && !acct.displayName.equals(acct.email, ignoreCase = true)) {
                metaParts.add(acct.displayName)
            }
            if (acct.planName.isNotEmpty()) metaParts.add(acct.planName)
            if (acct.quotaSummary.isNotEmpty()) metaParts.add(acct.quotaSummary)
            val metaTv = TextView(sheet.activity).apply {
                text = if (metaParts.isNotEmpty()) metaParts.joinToString(" \u2022 ") else "OAuth token saved"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setTextColor(p.textMuted)
                maxLines = 2
                ellipsize = TextUtils.TruncateAt.END
            }
            infoCol.addView(titleTv)
            infoCol.addView(
                metaTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(2) },
            )
            topRow.addView(
                infoCol,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(8)
                },
            )

            val (pillText, pillTone) = when {
                acct.active && acct.inCooldown -> "Active \u2022 Cooldown" to NativeBottomSheet.BadgeTone.WARNING
                acct.active -> "Active" to NativeBottomSheet.BadgeTone.ACCENT
                acct.status == GoogleAccountPool.STATUS_AUTH_ERROR -> "Auth Error" to NativeBottomSheet.BadgeTone.DANGER
                acct.inCooldown || acct.status == GoogleAccountPool.STATUS_EXHAUSTED -> {
                    val rem = GoogleAccountPool.formatCooldownRemaining(acct.cooldownRemainingMs)
                    (if (acct.cooldownRemainingMs > 0L) "Cooldown $rem" else "Exhausted") to NativeBottomSheet.BadgeTone.WARNING
                }
                else -> "Saved" to NativeBottomSheet.BadgeTone.SUCCESS
            }
            topRow.addView(sheet.createBadge(pillText, pillTone))
            card.addView(topRow)

            // Per-model quota breakdown (collapsed & formatted identically to WebView modal.js)
            val displayQuotas = collapseModelsForDisplay(acct.quotaModels)
            if (displayQuotas.isNotEmpty()) {
                val quotaWrap = LinearLayout(sheet.activity).apply {
                    orientation = LinearLayout.VERTICAL
                }
                for (i in displayQuotas.indices) {
                    val m = displayQuotas[i]
                    val qRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val nameTv = TextView(sheet.activity).apply {
                        text = formatQuotaLabel(m.label)
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                        setTextColor(p.textSecondary)
                        maxLines = 1
                        ellipsize = TextUtils.TruncateAt.END
                    }
                    val pct = if (m.disabled) 0 else m.remainingPercent.coerceIn(0, 100)
                    val barColor = when {
                        m.disabled || pct <= 0 -> p.danger
                        pct < 50 -> p.warning
                        else -> p.success
                    }
                    val bar = sheet.createProgressBar(pct, fillColor = barColor, heightDp = 6)
                    val valTv = TextView(sheet.activity).apply {
                        text = formatQuotaStatusText(m.remainingPercent, m.resetRemainingMs, m.disabled)
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(p.textMuted)
                        gravity = Gravity.END
                    }
                    qRow.addView(nameTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1.3f))
                    qRow.addView(
                        bar,
                        LinearLayout.LayoutParams(0, sheet.dp(6), 1f).apply {
                            marginStart = sheet.dp(8)
                            marginEnd = sheet.dp(8)
                        },
                    )
                    qRow.addView(valTv, LinearLayout.LayoutParams(sheet.dp(74), ViewGroup.LayoutParams.WRAP_CONTENT))
                    quotaWrap.addView(
                        qRow,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            if (i > 0) topMargin = sheet.dp(6)
                        },
                    )
                }
                card.addView(
                    quotaWrap,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            } else {
                val hintTv = TextView(sheet.activity).apply {
                    text = resolveEmptyQuotaHint(acct.active, acct.planName)
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setLineSpacing(0f, 1.25f)
                    setTextColor(p.textMuted)
                }
                card.addView(
                    hintTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }

            if (acct.lastError.isNotEmpty()) {
                val errTv = TextView(sheet.activity).apply {
                    text = acct.lastError
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(p.danger)
                    maxLines = 2
                    ellipsize = TextUtils.TruncateAt.END
                }
                card.addView(
                    errTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            // Card Actions row
            val actionsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            if (!acct.active) {
                val useBtn = sheet.createCompactButton("Use Now", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    runMutation("Switching to ${acct.email.ifEmpty { acct.id }}...") {
                        val raw = GoogleAccountManager.switchToAccount(appCtx, acct.id, "Manual switch", false)
                        val obj = try { JSONObject(raw) } catch (_: Throwable) { JSONObject() }
                        val switched = obj.optBoolean("switched", false)
                        val seamless = obj.optBoolean("seamless", false)
                        val targetLabel = obj.optString("activeEmail", "").ifEmpty { acct.email.ifEmpty { acct.id } }
                        MutationResult(
                            ok = switched,
                            message = if (switched) {
                                if (seamless) "Switched seamlessly to $targetLabel" else "Switched to $targetLabel (restarting core)"
                            } else {
                                obj.optString("error", "Failed to switch Google account")
                            },
                            rawStateJson = raw,
                            shouldDismiss = switched && !seamless,
                        )
                    }
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(useBtn)
            }

            if (acct.inCooldown || acct.status == GoogleAccountPool.STATUS_EXHAUSTED) {
                val resetBtn = sheet.createCompactButton("Reset Cooldown", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    runMutation("Clearing cooldown...") {
                        val raw = GoogleAccountManager.resetAccountCooldown(appCtx, acct.id)
                        MutationResult(
                            ok = true,
                            message = "Cooldown cleared for ${acct.email.ifEmpty { acct.id }}",
                            rawStateJson = raw,
                            shouldDismiss = false,
                        )
                    }
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(
                    resetBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
            }

            if (confirmRemoveId == acct.id) {
                val confirmBtn = sheet.createCompactButton("Confirm Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    runMutation("Removing account...") {
                        val raw = GoogleAccountManager.removeAccount(appCtx, acct.id)
                        MutationResult(
                            ok = true,
                            message = "Removed ${acct.email.ifEmpty { acct.id }}",
                            rawStateJson = raw,
                            shouldDismiss = false,
                        )
                    }
                }.apply { isEnabled = !actionBusy }
                val cancelBtn = sheet.createCompactButton("Cancel", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    confirmRemoveId = null
                    render()
                }
                actionsRow.addView(
                    confirmBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
                actionsRow.addView(
                    cancelBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            } else {
                val removeBtn = sheet.createCompactButton("Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    confirmRemoveId = acct.id
                    render()
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(
                    removeBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
            }

            card.addView(
                actionsRow,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            return card
        }

        private fun renderFooter() {
            sheet.clearFooter()
            val row = sheet.createRow(Gravity.CENTER_VERTICAL)
            val addBtn = sheet.createPrimaryButton("+ Add Account") {
                runMutation("Starting Google sign-in...", dismissOnSuccess = true) {
                    val raw = GoogleAccountManager.beginAddAccount(appCtx)
                    MutationResult(
                        ok = true,
                        message = "Starting Google account sign-in...",
                        rawStateJson = raw,
                        shouldDismiss = true,
                    )
                }
            }.apply {
                isEnabled = !actionBusy && !state.pendingAddAccount
                alpha = if (isEnabled) 1f else 0.55f
            }
            row.addView(addBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))

            if (hasOAuthDiskToken) {
                val byokBtn = sheet.createSecondaryButton("Use BYOK Only") {
                    runMutation("Switching to BYOK-only mode...", dismissOnSuccess = true) {
                        val ok = GoogleAccountManager.enterLocalByokMode(appCtx)
                        MutationResult(
                            ok = ok,
                            message = if (ok) "Switched to No-Login BYOK mode" else "Failed to enter BYOK mode",
                            rawStateJson = null,
                            shouldDismiss = ok,
                        )
                    }
                }.apply {
                    isEnabled = !actionBusy
                    alpha = if (isEnabled) 1f else 0.55f
                }
                row.addView(
                    byokBtn,
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                        marginStart = sheet.dp(8)
                    },
                )
            }
            sheet.setFooterViews(row)
        }
    }

    private data class MutationResult(
        val ok: Boolean,
        val message: String,
        val rawStateJson: String?,
        val shouldDismiss: Boolean,
    )

    // -------------------------------------------------------------------------
    // Pure-JVM Parsing & Display Helpers
    // -------------------------------------------------------------------------

    @JvmStatic
    fun parseAccountsState(rawJson: String?): ParsedAccountsState {
        if (rawJson.isNullOrBlank()) return ParsedAccountsState()
        return try {
            val obj = JSONObject(rawJson)
            val arr = obj.optJSONArray("accounts")
            val accounts = ArrayList<ParsedAccount>(arr?.length() ?: 0)
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val a = arr.optJSONObject(i) ?: continue
                    val qArr = a.optJSONArray("quotaModels")
                    val quotas = ArrayList<ParsedQuotaModel>(qArr?.length() ?: 0)
                    if (qArr != null) {
                        for (j in 0 until qArr.length()) {
                            val m = qArr.optJSONObject(j) ?: continue
                            val lbl = m.optString("label", "").trim()
                            if (lbl.isEmpty()) continue
                            quotas.add(
                                ParsedQuotaModel(
                                    label = lbl,
                                    family = m.optString("family", ""),
                                    remainingPercent = m.optInt("remainingPercent", -1),
                                    resetRemainingMs = m.optLong("resetRemainingMs", 0L).coerceAtLeast(0L),
                                    disabled = m.optBoolean("disabled", false),
                                ),
                            )
                        }
                    }
                    accounts.add(
                        ParsedAccount(
                            id = a.optString("id", ""),
                            email = a.optString("email", ""),
                            displayName = a.optString("displayName", ""),
                            planName = a.optString("planName", ""),
                            quotaSummary = a.optString("quotaSummary", ""),
                            enabled = a.optBoolean("enabled", true),
                            active = a.optBoolean("active", false),
                            status = a.optString("status", GoogleAccountPool.STATUS_HEALTHY),
                            inCooldown = a.optBoolean("inCooldown", false),
                            cooldownRemainingMs = a.optLong("cooldownRemainingMs", 0L).coerceAtLeast(0L),
                            exhaustedModel = a.optString("exhaustedModel", ""),
                            lastError = a.optString("lastError", ""),
                            quotaModels = quotas,
                        ),
                    )
                }
            }
            ParsedAccountsState(
                ok = obj.optBoolean("ok", true),
                hasDiskToken = obj.optBoolean("hasDiskToken", false),
                byokEnabled = obj.optBoolean("byokEnabled", false),
                activeAccountId = obj.optString("activeAccountId", ""),
                pendingAddAccount = obj.optBoolean("pendingAddAccount", false),
                accounts = accounts,
                error = obj.optString("error", ""),
            )
        } catch (_: Throwable) {
            ParsedAccountsState(ok = false, error = "Unable to parse accounts status")
        }
    }

    @JvmStatic
    fun formatQuotaStatusText(
        remainingPercent: Int,
        resetRemainingMs: Long,
        disabled: Boolean,
    ): String = when {
        disabled -> "Unavailable"
        remainingPercent == 0 && resetRemainingMs > 0L ->
            "0% \u2022 ${GoogleAccountPool.formatCooldownRemaining(resetRemainingMs)}"
        remainingPercent >= 0 -> "${remainingPercent.coerceIn(0, 100)}%"
        else -> "Ready"
    }

    private val ORCHESTRATOR_SUFFIX_RE = Regex("^orchestrator\\s*\\(", RegexOption.IGNORE_CASE)
    private val THINKING_EFFORT_RE = Regex(
        "\\s*\\((?:xhigh|high|medium|low|thinking|minimal|fast|default)\\)\\s*$",
        RegexOption.IGNORE_CASE,
    )
    private val ENTERPRISE_PLAN_RE = Regex(
        "enterprise|gateway|cloud|business|workspace|team",
        RegexOption.IGNORE_CASE,
    )
    private val GPT_WORD_RE = Regex("\\bgpt\\b", RegexOption.IGNORE_CASE)

    /** Matches Web `patches/google_accounts/modal.js` empty-quota guidance hints. */
    @JvmStatic
    fun resolveEmptyQuotaHint(active: Boolean, planName: String?): String {
        if (!active) {
            return "Switch to this account once to sync model quota details."
        }
        val plan = planName?.trim().orEmpty()
        return if (plan.isNotEmpty() && ENTERPRISE_PLAN_RE.containsMatchIn(plan)) {
            "Managed by your organization / Enterprise plan."
        } else {
            "Active account \u2014 quota details will appear once synced."
        }
    }

    /** Matches Web `patches/google_accounts/config.js` `formatQuotaLabel()`. */
    @JvmStatic
    fun formatQuotaLabel(label: String?): String {
        var s = label?.trim().orEmpty()
        if (s.isEmpty()) return ""
        s = s.replace(Regex("\\bGemini\\s+Models\\b", RegexOption.IGNORE_CASE), "Gemini")
        s = s.replace(Regex("\\bClaude\\s+and\\s+GPT\\s+models?\\b", RegexOption.IGNORE_CASE), "Claude & GPT")
        s = s.replace(Regex("\\bWeekly\\s+Limit(?:\\s+Remaining)?\\b", RegexOption.IGNORE_CASE), "Weekly")
        s = s.replace(Regex("\\b(?:Five|5)\\s+Hour\\s+Limit(?:\\s+Remaining)?\\b", RegexOption.IGNORE_CASE), "5-Hour")
        s = s.replace(Regex("\\b5h\\s+limit\\b", RegexOption.IGNORE_CASE), "5-Hour")
        s = s.replace(Regex("\\bDaily\\s+Limit(?:\\s+Remaining)?\\b", RegexOption.IGNORE_CASE), "Daily")
        return s.replace(Regex("\\s+"), " ").trim()
    }

    private fun stripThinkingEffort(label: String): String {
        val s = label.trim()
        if (s.isEmpty()) return ""
        if (ORCHESTRATOR_SUFFIX_RE.containsMatchIn(s)) return "Orchestrator"
        return THINKING_EFFORT_RE.replace(s, "").trim()
    }

    private fun isClaudeOrGptModel(m: ParsedQuotaModel): Boolean {
        if (m.family.equals("claude", ignoreCase = true)) return true
        val lower = m.label.lowercase(Locale.US)
        return lower.contains("claude") || GPT_WORD_RE.containsMatchIn(lower)
    }

    /**
     * Collapses raw per-effort model quotas into concise display rows matching
     * Web `patches/google_accounts/config.js` `collapseModelsForDisplay()`:
     * preserves already-bucketed rows verbatim, merges effort variants by base
     * name using minimum remaining % and earliest reset, and combines Claude/GPT
     * models into a single `Claude & GPT` row.
     */
    @JvmStatic
    fun collapseModelsForDisplay(models: List<ParsedQuotaModel>): List<ParsedQuotaModel> {
        if (models.isEmpty()) return emptyList()
        val alreadyBucketed = models.any { m ->
            val lbl = m.label.lowercase(Locale.US)
            lbl.contains("claude and gpt") || lbl.contains("claude & gpt") || lbl.contains(" \u2022 ")
        }
        if (alreadyBucketed) {
            return models
        }

        val byBase = LinkedHashMap<String, ParsedQuotaModel>()
        val claudeGpt = ArrayList<ParsedQuotaModel>()
        for (m in models) {
            if (m.label.isBlank()) continue
            if (isClaudeOrGptModel(m)) {
                claudeGpt.add(m)
                continue
            }
            val base = stripThinkingEffort(m.label).ifEmpty { m.label }
            val key = base.lowercase(Locale.US)
            val existing = byBase[key]
            if (existing == null) {
                byBase[key] = m.copy(label = base)
            } else {
                val mergedPct = when {
                    m.remainingPercent >= 0 && (existing.remainingPercent < 0 || m.remainingPercent < existing.remainingPercent) ->
                        m.remainingPercent
                    else -> existing.remainingPercent
                }
                val mergedReset = when {
                    m.resetRemainingMs > 0L && (existing.resetRemainingMs <= 0L || m.resetRemainingMs < existing.resetRemainingMs) ->
                        m.resetRemainingMs
                    else -> existing.resetRemainingMs
                }
                byBase[key] = existing.copy(
                    remainingPercent = mergedPct,
                    resetRemainingMs = mergedReset,
                    disabled = existing.disabled && m.disabled,
                )
            }
        }
        val out = ArrayList<ParsedQuotaModel>(byBase.size + 1)
        out.addAll(byBase.values)
        if (claudeGpt.isNotEmpty()) {
            var minPct = -1
            var earliestReset = 0L
            var allDisabled = true
            for (m in claudeGpt) {
                if (!m.disabled) allDisabled = false
                if (m.remainingPercent >= 0 && (minPct < 0 || m.remainingPercent < minPct)) {
                    minPct = m.remainingPercent
                }
                if (m.resetRemainingMs > 0L && (earliestReset <= 0L || m.resetRemainingMs < earliestReset)) {
                    earliestReset = m.resetRemainingMs
                }
            }
            out.add(
                ParsedQuotaModel(
                    label = "Claude & GPT",
                    family = "claude",
                    remainingPercent = minPct,
                    resetRemainingMs = earliestReset,
                    disabled = allDisabled,
                ),
            )
        }
        return out
    }
}
