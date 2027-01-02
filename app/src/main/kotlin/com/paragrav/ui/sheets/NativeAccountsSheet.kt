package com.paragrav.ui.sheets

import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Typeface
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.text.Editable
import android.text.InputType
import android.text.TextUtils
import android.text.TextWatcher
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.oauth.CommandCodeAuthManager
import com.paragrav.oauth.OpenCodeAuthManager
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.GoogleAccountPool
import com.paragrav.oauth.OAuthManager
import com.paragrav.ui.touch.TouchMotionHelper
import org.json.JSONArray
import org.json.JSONObject
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.max

/**
 * Full native Android Account management sheet backed by
 * [GoogleAccountManager] and [OAuthManager].
 *
 * Features:
 * - Lists all saved accounts in the `0600` OAuth vault with active/cooldown/error badges
 * - Per-model quota progress bars & reset countdown timers
 * - Seamless account switching (`GoogleAccountManager.switchToAccount`) off the UI thread
 * - Google & CommandCode account management with Add/switch/remove + multiple CommandCode accounts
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

    data class ParsedQuotaWindow(
        val used: Double = 0.0,
        val cap: Double = 0.0,
        val remainingPercent: Int = -1,
        val exceeded: Boolean = false,
        val resetAtMs: Long = 0L,
        val resetRemainingMs: Long = 0L,
        val usedPercent: Int = -1,
    )

    data class ParsedCommandCodeQuota(
        val ok: Boolean = false,
        val fetchedAtMs: Long = 0L,
        val planId: String = "",
        val subscriptionStatus: String = "",
        val periodEnd: String = "",
        val monthlyCredits: Double = 0.0,
        val purchasedCredits: Double = 0.0,
        val freeCredits: Double = 0.0,
        val totalMonthlyCredits: Double = 0.0,
        val belowThreshold: Boolean = false,
        val limited: Boolean = false,
        val fiveHour: ParsedQuotaWindow? = null,
        val weekly: ParsedQuotaWindow? = null,
        val monthly: ParsedQuotaWindow? = null,
        val error: String = "",
    )

    data class ParsedCommandCodeAccount(
        val id: String,
        val name: String,
        val email: String,
        val userId: String,
        val active: Boolean,
        val enabled: Boolean,
        val priority: Int,
        val planId: String = "",
        val quota: ParsedCommandCodeQuota? = null,
    )

    data class ParsedCommandCodeState(
        val ok: Boolean = true,
        val connected: Boolean = false,
        val hasLocalAuthFile: Boolean = false,
        val loginInProgress: Boolean = false,
        val activeAccountId: String = "",
        val accounts: List<ParsedCommandCodeAccount> = emptyList(),
        val error: String = "",
    )

    data class ParsedOpenCodeAccount(
        val id: String,
        val name: String,
        val email: String,
        val userId: String,
        val active: Boolean,
        val enabled: Boolean,
        val priority: Int,
    )

    data class ParsedOpenCodeState(
        val ok: Boolean = true,
        val connected: Boolean = false,
        val hasLocalAuthFile: Boolean = false,
        val loginInProgress: Boolean = false,
        val activeAccountId: String = "",
        val accounts: List<ParsedOpenCodeAccount> = emptyList(),
        val error: String = "",
    )

    data class ParsedXaiQuota(
        val ok: Boolean = false,
        val fetchedAtMs: Long = 0L,
        val teamId: String = "",
        val prepaidBalanceCents: Long = 0L,
        val prepaidBalanceUsd: Double = 0.0,
        val monthSpendUsd: Double = 0.0,
        val hasMonthSpend: Boolean = false,
        val currency: String = "USD",
        val periodLabel: String = "",
        val error: String = "",
        val usageError: String = "",
    )

    data class ParsedXaiAccount(
        val id: String,
        val name: String,
        val authMode: String = "api_key",
        val email: String = "",
        val userId: String = "",
        val authenticatedAt: String = "",
        val tokenExpiresAt: String = "",
        val hasRefreshToken: Boolean = false,
        val hasClientSecret: Boolean = false,
        val teamId: String = "",
        val hasManagementKey: Boolean = false,
        val quota: ParsedXaiQuota? = null,
        val active: Boolean = false,
        val enabled: Boolean = true,
        val priority: Int = 0,
    )

    data class ParsedXaiState(
        val ok: Boolean = true,
        val connected: Boolean = false,
        val loginInProgress: Boolean = false,
        val activeAccountId: String = "",
        val accounts: List<ParsedXaiAccount> = emptyList(),
        val error: String = "",
    )

    internal const val TAB_GOOGLE = 0
    internal const val TAB_COMMANDCODE = 1
    internal const val TAB_OPENCODE = 2
    internal const val TAB_XAI = 3
    internal const val ALL_ACCOUNTS_OPTION = "__all__"

    @JvmStatic
    internal fun resolveDisplayedAccountId(
        requestedId: String?,
        accountIds: List<String>,
        activeId: String? = null,
    ): String {
        if (accountIds.isEmpty()) return ""
        val req = requestedId?.trim().orEmpty()
        if (req == ALL_ACCOUNTS_OPTION) return ALL_ACCOUNTS_OPTION
        if (req.isNotEmpty() && accountIds.contains(req)) return req
        val act = activeId?.trim().orEmpty()
        if (act.isNotEmpty() && accountIds.contains(act)) return act
        return accountIds.firstOrNull().orEmpty()
    }

    private val ioWorkerSeq = AtomicInteger(1)
    private val ioExecutor = ThreadPoolExecutor(
        2,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        { r ->
            Thread(r, "NativeAccountsSheetIO-${ioWorkerSeq.getAndIncrement()}").apply { isDaemon = true }
        },
        ThreadPoolExecutor.CallerRunsPolicy(),
    ).apply { allowCoreThreadTimeOut(true) }

    @JvmStatic
    fun openFullScreen(host: SheetHostContext): Boolean {
        val callback = host.onOpenFullScreenAccount ?: return false
        return try { callback() } catch (_: Throwable) { false }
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
        private var ccState: ParsedCommandCodeState = ParsedCommandCodeState()
        private var ocState: ParsedOpenCodeState = ParsedOpenCodeState()
        private var xaiState: ParsedXaiState = ParsedXaiState()
        private var selectedTab: Int = TAB_GOOGLE
        private var hasOAuthDiskToken: Boolean = false
        private var loading: Boolean = true
        private var actionBusy: Boolean = false
        private var statusMessage: String = ""
        private var statusTone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT
        private var confirmRemoveId: String? = null
        private var ocInputKey: String = ""
        private var ocInputLabel: String = ""
        private var xaiInputKey: String = ""
        private var xaiInputLabel: String = ""
        private var xaiClientId: String = ""
        private var xaiClientSecret: String = ""
        private var xaiScopes: String = com.paragrav.oauth.XaiAuthManager.DEFAULT_OAUTH_SCOPES
        private var xaiCallbackPort: String = ""
        private var xaiShowOAuthForm: Boolean = false
        private var selectedGoogleAccountId: String = ""
        private var selectedCcAccountId: String = ""
        private var selectedOcAccountId: String = ""
        private var selectedXaiAccountId: String = ""
        private var ccQuotaSyncing: Boolean = false
        private var xaiQuotaSyncing: Boolean = false
        private var ccQuotaAutoSynced: Boolean = false
        private var xaiQuotaAutoSynced: Boolean = false
        private var xaiBillingEditId: String = ""
        private var xaiBillingTeamId: String = ""
        private var xaiBillingKey: String = ""

        private data class PickerOption(
            val value: String,
            val label: String,
            val sub: String,
            val badge: String? = null,
            val badgeTone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.NEUTRAL,
        )

        private class ChevronDrawable(
            private val color: Int,
            private val strokeWidthPx: Float,
        ) : Drawable() {
            private val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                this.color = color
                style = Paint.Style.STROKE
                strokeWidth = strokeWidthPx
                strokeCap = Paint.Cap.ROUND
                strokeJoin = Paint.Join.ROUND
            }

            override fun draw(canvas: Canvas) {
                val b = bounds
                val w = b.width().toFloat()
                val h = b.height().toFloat()
                val cx = b.left + w / 2f
                val cy = b.top + h / 2f
                val halfW = w * 0.34f
                val halfH = h * 0.16f
                val p = Path().apply {
                    moveTo(cx - halfW, cy - halfH)
                    lineTo(cx, cy + halfH)
                    lineTo(cx + halfW, cy - halfH)
                }
                canvas.drawPath(p, paint)
            }

            override fun setAlpha(alpha: Int) {
                paint.alpha = alpha
                invalidateSelf()
            }

            override fun setColorFilter(colorFilter: android.graphics.ColorFilter?) {
                paint.colorFilter = colorFilter
                invalidateSelf()
            }

            @Deprecated("Deprecated in Java")
            override fun getOpacity(): Int = android.graphics.PixelFormat.TRANSLUCENT
        }

        private fun buildAccountPickerSlotCard(
            title: String,
            badgeText: String,
            selectedLabel: String,
            onOpenPicker: () -> Unit,
        ): LinearLayout {
            val p = sheet.palette
            val slot = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(sheet.dp(12), sheet.dp(10), sheet.dp(12), sheet.dp(10))
                background = GradientDrawable().apply {
                    setColor(p.cardBgElevated)
                    cornerRadius = sheet.dpF(16f)
                    setStroke(max(1, sheet.dp(1)), p.cardBorder)
                }
            }
            val head = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.START
            }
            val titleTv = TextView(sheet.activity).apply {
                text = title
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            head.addView(titleTv)
            head.addView(
                sheet.createBadge(badgeText, NativeBottomSheet.BadgeTone.ACCENT),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(6) },
            )
            slot.addView(
                head,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )

            val pickerBtn = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                minimumHeight = sheet.dp(44)
                setPadding(sheet.dp(12), sheet.dp(8), sheet.dp(12), sheet.dp(8))
                background = GradientDrawable().apply {
                    setColor(p.cardBg)
                    cornerRadius = sheet.dpF(14f)
                    setStroke(max(1, sheet.dp(1)), p.cardBorder)
                }
                isClickable = true
                isFocusable = true
                contentDescription = "$title: $selectedLabel"
                setOnClickListener { onOpenPicker() }
                TouchMotionHelper.attachTactilePress(this, pressedScale = 1f, haptic = true)
            }
            val valTv = TextView(sheet.activity).apply {
                text = selectedLabel
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                setTextColor(p.textPrimary)
                isSingleLine = true
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            pickerBtn.addView(
                valTv,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(8)
                },
            )
            val chevView = View(sheet.activity).apply {
                background = ChevronDrawable(p.textMuted, sheet.dpF(1.6f))
            }
            pickerBtn.addView(
                chevView,
                LinearLayout.LayoutParams(sheet.dp(12), sheet.dp(12)),
            )
            slot.addView(
                pickerBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            return slot
        }

        private fun openAccountPickerSheet(
            title: String,
            subtitle: String,
            selectedValue: String,
            options: List<PickerOption>,
            allOption: PickerOption? = null,
            onSelect: (String) -> Unit,
        ) {
            val pickerSheet = NativeBottomSheet(host.activity, host.resolvePalette())
            pickerSheet.setHeader(title = title, subtitle = subtitle)
            pickerSheet.clearBody()
            val listContainer = LinearLayout(host.activity).apply { orientation = LinearLayout.VERTICAL }

            fun addOptionCard(opt: PickerOption, topMarginDp: Int) {
                val pp = pickerSheet.palette
                val isSel = opt.value == selectedValue
                val card = LinearLayout(host.activity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(pickerSheet.dp(12), pickerSheet.dp(10), pickerSheet.dp(12), pickerSheet.dp(10))
                    background = GradientDrawable().apply {
                        setColor(if (isSel) pp.accentSubtleBg else pp.cardBg)
                        cornerRadius = pickerSheet.dpF(14f)
                        setStroke(max(1, pickerSheet.dp(1)), if (isSel) pp.accentBorder else pp.cardBorder)
                    }
                    isClickable = true
                    isFocusable = true
                    contentDescription = opt.label
                    setOnClickListener {
                        onSelect(opt.value)
                        pickerSheet.dismiss(animated = true)
                    }
                    TouchMotionHelper.attachTactilePress(this, pressedScale = 1f, haptic = true)
                }
                val infoCol = LinearLayout(host.activity).apply { orientation = LinearLayout.VERTICAL }
                val lblTv = TextView(host.activity).apply {
                    text = opt.label
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(pp.textPrimary)
                    maxLines = 2
                    ellipsize = TextUtils.TruncateAt.END
                }
                infoCol.addView(lblTv)
                if (opt.sub.isNotEmpty()) {
                    val subTv = TextView(host.activity).apply {
                        text = opt.sub
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                        setTextColor(pp.textMuted)
                        maxLines = 1
                        ellipsize = TextUtils.TruncateAt.END
                    }
                    infoCol.addView(
                        subTv,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = pickerSheet.dp(2) },
                    )
                }
                card.addView(
                    infoCol,
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                        marginEnd = pickerSheet.dp(8)
                    },
                )
                val rightCol = LinearLayout(host.activity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                }
                if (!opt.badge.isNullOrEmpty()) {
                    rightCol.addView(pickerSheet.createBadge(opt.badge, opt.badgeTone))
                }
                if (isSel) {
                    val chkTv = TextView(host.activity).apply {
                        text = "\u2713"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(pp.accent)
                    }
                    rightCol.addView(
                        chkTv,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { if (rightCol.childCount > 0) marginStart = pickerSheet.dp(6) },
                    )
                }
                card.addView(rightCol)
                listContainer.addView(
                    card,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = pickerSheet.dp(topMarginDp) },
                )
            }

            fun rebuildList(query: String) {
                listContainer.removeAllViews()
                if (allOption != null) {
                    addOptionCard(allOption, 2)
                    val div = pickerSheet.createDivider()
                    listContainer.addView(
                        div,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            max(1, pickerSheet.dp(1)),
                        ).apply { topMargin = pickerSheet.dp(8); bottomMargin = pickerSheet.dp(8) },
                    )
                }
                val q = query.trim().lowercase(Locale.US)
                val matched = if (q.isEmpty()) {
                    options
                } else {
                    options.filter { opt ->
                        opt.label.lowercase(Locale.US).contains(q) ||
                            opt.sub.lowercase(Locale.US).contains(q)
                    }
                }
                if (matched.isEmpty()) {
                    listContainer.addView(
                        pickerSheet.createEmptyState("No matching accounts", "Try a different search term."),
                    )
                } else {
                    for (i in matched.indices) {
                        addOptionCard(matched[i], if (i == 0) 0 else 8)
                    }
                }
            }

            if (options.size >= 6) {
                val searchInput = pickerSheet.createTextInput(
                    hint = "Search accounts...",
                    inputType = InputType.TYPE_CLASS_TEXT,
                )
                searchInput.addTextChangedListener(object : TextWatcher {
                    override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                    override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                    override fun afterTextChanged(s: Editable?) {
                        rebuildList(s?.toString().orEmpty())
                    }
                })
                pickerSheet.addBodyView(searchInput)
            }

            rebuildList("")
            pickerSheet.addBodyView(
                listContainer,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = pickerSheet.dp(10) },
            )
            pickerSheet.show()
        }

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
                val ccRaw = try {
                    CommandCodeAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load CommandCode accounts").toString()
                }
                val ocRaw = try {
                    OpenCodeAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load OpenCode accounts").toString()
                }
                val xaiRaw = try {
                    com.paragrav.oauth.XaiAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load xAI accounts").toString()
                }
                val parsed = parseAccountsState(raw)
                val parsedCc = parseCommandCodeState(ccRaw)
                val parsedOc = parseOpenCodeState(ocRaw)
                val parsedXai = parseXaiState(xaiRaw)
                sheet.postOnUi {
                    hasOAuthDiskToken = hasToken || parsed.hasDiskToken
                    state = parsed
                    ccState = parsedCc
                    ocState = parsedOc
                    xaiState = parsedXai
                    loading = false
                    render()
                }
            }
        }

        private fun refreshCommandCodeAsync(statusMsg: String = "", tone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT) {
            ioExecutor.execute {
                val ccRaw = try {
                    CommandCodeAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load CommandCode accounts").toString()
                }
                val parsedCc = parseCommandCodeState(ccRaw)
                sheet.postOnUi {
                    ccState = parsedCc
                    if (statusMsg.isNotEmpty()) {
                        statusMessage = statusMsg
                        statusTone = tone
                    }
                    render()
                }
            }
        }

        private fun syncCommandCodeQuotaAsync(force: Boolean = true, statusMsg: String = "") {
            if (ccQuotaSyncing) return
            val targetIds = ccState.accounts
                .filter { force || it.quota == null || !it.quota.ok || (System.currentTimeMillis() - it.quota.fetchedAtMs >= 60_000L) }
                .map { it.id }
                .ifEmpty {
                    if (force) ccState.accounts.map { it.id } else emptyList()
                }
            if (targetIds.isEmpty()) return
            ccQuotaSyncing = true
            if (force && statusMsg.isNotEmpty()) {
                statusMessage = statusMsg
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
            }
            render()
            ioExecutor.execute {
                val lastErrRef = AtomicReference<String?>(null)
                for (id in targetIds) {
                    val latch = CountDownLatch(1)
                    CommandCodeAuthManager.syncQuotaAsync(appCtx, id, force = force) { _, errMsg, _ ->
                        if (errMsg != null) lastErrRef.set(errMsg)
                        latch.countDown()
                    }
                    try {
                        latch.await(12L, TimeUnit.SECONDS)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                        break
                    }
                }
                val ccRaw = try {
                    CommandCodeAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load CommandCode accounts").toString()
                }
                val parsedCc = parseCommandCodeState(ccRaw)
                sheet.postOnUi {
                    ccQuotaSyncing = false
                    ccState = parsedCc
                    if (statusMsg.isNotEmpty()) {
                        val err = lastErrRef.get()
                        if (err != null && parsedCc.accounts.none { it.quota?.ok == true }) {
                            statusMessage = err
                            statusTone = NativeBottomSheet.BadgeTone.WARNING
                        } else {
                            statusMessage = statusMsg
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                        }
                    }
                    render()
                }
            }
        }

        private fun syncXaiQuotaAsync(force: Boolean = true, statusMsg: String = "") {
            if (xaiQuotaSyncing) return
            val targetIds = xaiState.accounts
                .filter { (it.teamId.isNotBlank() || it.hasManagementKey) && (force || it.quota == null || !it.quota.ok || (System.currentTimeMillis() - it.quota.fetchedAtMs >= 60_000L)) }
                .map { it.id }
                .ifEmpty {
                    if (force) xaiState.accounts.filter { it.teamId.isNotBlank() && it.hasManagementKey }.map { it.id } else emptyList()
                }
            if (targetIds.isEmpty()) return
            xaiQuotaSyncing = true
            if (force && statusMsg.isNotEmpty()) {
                statusMessage = statusMsg
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
            }
            render()
            ioExecutor.execute {
                val lastErrRef = AtomicReference<String?>(null)
                for (id in targetIds) {
                    val latch = CountDownLatch(1)
                    com.paragrav.oauth.XaiAuthManager.syncQuotaAsync(appCtx, id, force = force) { _, errMsg, _ ->
                        if (errMsg != null) lastErrRef.set(errMsg)
                        latch.countDown()
                    }
                    try {
                        latch.await(12L, TimeUnit.SECONDS)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                        break
                    }
                }
                val xaiRaw = try {
                    com.paragrav.oauth.XaiAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load xAI accounts").toString()
                }
                val parsedXai = parseXaiState(xaiRaw)
                sheet.postOnUi {
                    xaiQuotaSyncing = false
                    xaiState = parsedXai
                    if (statusMsg.isNotEmpty()) {
                        val err = lastErrRef.get()
                        if (err != null && parsedXai.accounts.none { it.quota?.ok == true }) {
                            statusMessage = err
                            statusTone = NativeBottomSheet.BadgeTone.WARNING
                        } else {
                            statusMessage = statusMsg
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                        }
                    }
                    render()
                }
            }
        }

        private fun refreshOpenCodeAsync(statusMsg: String = "", tone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT) {
            ioExecutor.execute {
                val ocRaw = try {
                    OpenCodeAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load OpenCode accounts").toString()
                }
                val parsedOc = parseOpenCodeState(ocRaw)
                sheet.postOnUi {
                    ocState = parsedOc
                    if (statusMsg.isNotEmpty()) {
                        statusMessage = statusMsg
                        statusTone = tone
                    }
                    render()
                }
            }
        }

        private fun refreshXaiAsync(statusMsg: String = "", tone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT) {
            ioExecutor.execute {
                val xaiRaw = try {
                    com.paragrav.oauth.XaiAuthManager.getAccountsStatusJson(appCtx)
                } catch (e: Throwable) {
                    JSONObject().put("ok", false).put("error", e.message ?: "Failed to load xAI accounts").toString()
                }
                val parsedXai = parseXaiState(xaiRaw)
                sheet.postOnUi {
                    xaiState = parsedXai
                    if (statusMsg.isNotEmpty()) {
                        statusMessage = statusMsg
                        statusTone = tone
                    }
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
            val googleCount = state.accounts.size
            val ccCount = ccState.accounts.size
            val ocCount = ocState.accounts.size
            val xaiCount = xaiState.accounts.size
            val activeProviderKey = when (selectedTab) {
                TAB_COMMANDCODE -> "commandcode"
                TAB_OPENCODE -> "opencode"
                TAB_XAI -> "xai"
                else -> "google"
            }
            val activeProviderCount = when (selectedTab) {
                TAB_COMMANDCODE -> ccCount
                TAB_OPENCODE -> ocCount
                TAB_XAI -> xaiCount
                else -> googleCount
            }
            val activeProviderLabel = when (selectedTab) {
                TAB_COMMANDCODE -> "CommandCode ($ccCount)"
                TAB_OPENCODE -> "OpenCode ($ocCount)"
                TAB_XAI -> "xAI / Grok ($xaiCount)"
                else -> "Google ($googleCount)"
            }
            val headerBadgeText = when {
                loading -> "Loading..."
                selectedTab == TAB_XAI -> if (xaiCount > 0) "$xaiCount saved" else "Not connected"
                selectedTab == TAB_OPENCODE -> if (ocCount > 0) "$ocCount saved" else "Not connected"
                selectedTab == TAB_COMMANDCODE -> if (ccCount > 0) "$ccCount saved" else "Not signed in"
                hasOAuthDiskToken && googleCount > 0 -> "$googleCount saved"
                !hasOAuthDiskToken -> "BYOK Only"
                else -> "No accounts"
            }
            val headerBadgeTone = when {
                loading -> NativeBottomSheet.BadgeTone.NEUTRAL
                selectedTab == TAB_XAI -> if (xaiCount > 0) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL
                selectedTab == TAB_OPENCODE -> if (ocCount > 0) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL
                selectedTab == TAB_COMMANDCODE -> if (ccCount > 0) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL
                hasOAuthDiskToken -> NativeBottomSheet.BadgeTone.ACCENT
                else -> NativeBottomSheet.BadgeTone.SUCCESS
            }
            sheet.setHeader(
                title = "Account",
                subtitle = "Manage your plan, credentials, and account connections.",
                trailingView = sheet.createBadge(headerBadgeText, headerBadgeTone),
            )

            val prevScrollY = sheet.bodyScrollView.scrollY
            sheet.clearBody()

            sheet.addBodyView(
                buildAccountPickerSlotCard(
                    title = "Account Provider",
                    badgeText = if (activeProviderCount > 0) "$activeProviderCount saved" else "Not connected",
                    selectedLabel = activeProviderLabel,
                    onOpenPicker = {
                        val providerOptions = listOf(
                            PickerOption(
                                value = "google",
                                label = "Google ($googleCount)",
                                sub = "Google OAuth accounts & model quotas",
                                badge = if (googleCount > 0) "$googleCount saved" else "Empty",
                                badgeTone = if (googleCount > 0) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                            ),
                            PickerOption(
                                value = "commandcode",
                                label = "CommandCode ($ccCount)",
                                sub = "Multi-account CommandCode browser sign-in",
                                badge = if (ccCount > 0) "$ccCount saved" else "Empty",
                                badgeTone = if (ccCount > 0) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                            ),
                            PickerOption(
                                value = "opencode",
                                label = "OpenCode ($ocCount)",
                                sub = "OpenCode Console API keys & accounts",
                                badge = if (ocCount > 0) "$ocCount saved" else "Empty",
                                badgeTone = if (ocCount > 0) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                            ),
                            PickerOption(
                                value = "xai",
                                label = "xAI / Grok ($xaiCount)",
                                sub = "Official xAI API key & OAuth 2.0 PKCE accounts",
                                badge = if (xaiCount > 0) "$xaiCount saved" else "Empty",
                                badgeTone = if (xaiCount > 0) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                            ),
                        )
                        openAccountPickerSheet(
                            title = "Select Account Provider",
                            subtitle = "Choose which account provider to manage",
                            selectedValue = activeProviderKey,
                            options = providerOptions,
                            allOption = null,
                        ) { picked ->
                            val nextTab = when (picked) {
                                "commandcode" -> TAB_COMMANDCODE
                                "opencode" -> TAB_OPENCODE
                                "xai" -> TAB_XAI
                                else -> TAB_GOOGLE
                            }
                            if (nextTab != selectedTab) {
                                selectedTab = nextTab
                                confirmRemoveId = null
                                render()
                            }
                        }
                    },
                ),
            )

            if (statusMessage.isNotEmpty()) {
                sheet.addBodyView(
                    sheet.createStatusBanner(statusMessage, statusTone),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }

            if (loading) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "Loading Account Vault...",
                        subtitle = "Reading saved account profiles and quota status.",
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(12) },
                )
                sheet.clearFooter()
                return
            }

            if (selectedTab == TAB_GOOGLE) {
                renderGoogleTab(p)
            } else if (selectedTab == TAB_OPENCODE) {
                renderOpenCodeTab(p)
            } else if (selectedTab == TAB_XAI) {
                if (!xaiQuotaAutoSynced && xaiState.accounts.any { it.teamId.isNotBlank() && it.hasManagementKey }) {
                    xaiQuotaAutoSynced = true
                    syncXaiQuotaAsync(force = false)
                }
                renderXaiTab(p)
            } else {
                if (!ccQuotaAutoSynced && ccState.accounts.isNotEmpty()) {
                    ccQuotaAutoSynced = true
                    syncCommandCodeQuotaAsync(force = false)
                }
                renderCommandCodeTab(p)
            }

            renderFooter()

            if (prevScrollY > 0) {
                sheet.bodyScrollView.post {
                    sheet.bodyScrollView.scrollTo(0, prevScrollY)
                }
            }
        }

        private fun renderGoogleTab(p: NativeSheetPalette) {
            val count = state.accounts.size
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
            sheet.addBodyView(
                modeCard,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(12) },
            )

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
                    runMutation("Restoring previous account...", dismissOnSuccess = false) {
                        val raw = GoogleAccountManager.cancelAddAccount(appCtx)
                        MutationResult(ok = true, message = "Restored previous account", rawStateJson = raw, shouldDismiss = false)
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

            sheet.addBodyView(
                sheet.createSectionLabel("Saved Accounts ($count)"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(14) },
            )

            if (state.accounts.isEmpty()) {
                selectedGoogleAccountId = ""
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No Accounts Saved",
                        subtitle = "Paragrav works out of the box with BYOK or Local AI. Tap '+ Add Account' below to sign in.",
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            } else {
                val ids = state.accounts.map { it.id }
                var activeId = state.activeAccountId.takeIf { it.isNotBlank() } ?: ""
                if (activeId.isBlank()) {
                    activeId = state.accounts.firstOrNull { it.active }?.id.orEmpty()
                }
                val displayedId = resolveDisplayedAccountId(selectedGoogleAccountId, ids, activeId)
                selectedGoogleAccountId = displayedId
                val selectedAcct = state.accounts.firstOrNull { it.id == displayedId }
                val selectedLabel = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    "All Accounts (${state.accounts.size})"
                } else {
                    selectedAcct?.let { it.email.ifEmpty { it.displayName.ifEmpty { it.id } } } ?: "Select account"
                }
                val googleOptions = state.accounts.map { acct ->
                    val (pill, tone) = when {
                        acct.active && acct.inCooldown -> "Active \u2022 Cooldown" to NativeBottomSheet.BadgeTone.WARNING
                        acct.active -> "Active" to NativeBottomSheet.BadgeTone.ACCENT
                        acct.inCooldown || acct.status == GoogleAccountPool.STATUS_EXHAUSTED -> "Cooldown" to NativeBottomSheet.BadgeTone.WARNING
                        else -> "Saved" to NativeBottomSheet.BadgeTone.SUCCESS
                    }
                    val subParts = ArrayList<String>(3)
                    subParts.add(if (acct.active) "Active" else "Saved")
                    if (acct.displayName.isNotEmpty() && !acct.displayName.equals(acct.email, ignoreCase = true)) {
                        subParts.add(acct.displayName)
                    }
                    if (acct.planName.isNotEmpty()) subParts.add(acct.planName)
                    if (acct.quotaSummary.isNotEmpty()) subParts.add(acct.quotaSummary)
                    PickerOption(
                        value = acct.id,
                        label = acct.email.ifEmpty { acct.displayName.ifEmpty { acct.id } },
                        sub = subParts.joinToString(" \u2022 "),
                        badge = pill,
                        badgeTone = tone,
                    )
                }
                sheet.addBodyView(
                    buildAccountPickerSlotCard(
                        title = "Account \u2014 View & Switch",
                        badgeText = "Google Account",
                        selectedLabel = selectedLabel,
                        onOpenPicker = {
                            openAccountPickerSheet(
                                title = "Select Google Account",
                                subtitle = "View or switch which saved Google account is displayed",
                                selectedValue = displayedId,
                                options = googleOptions,
                                allOption = PickerOption(
                                    value = ALL_ACCOUNTS_OPTION,
                                    label = "Show All Accounts (${state.accounts.size})",
                                    sub = "Display all saved accounts below",
                                ),
                            ) { picked ->
                                selectedGoogleAccountId = picked
                                render()
                            }
                        },
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
                val displayAccounts = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    state.accounts
                } else {
                    val single = state.accounts.filter { it.id == displayedId }
                    if (single.isNotEmpty()) single else state.accounts
                }
                for (i in displayAccounts.indices) {
                    val acct = displayAccounts[i]
                    val card = buildAccountCard(acct)
                    sheet.addBodyView(
                        card,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            topMargin = if (i == 0) sheet.dp(8) else sheet.dp(10)
                        },
                    )
                }
            }
        }

        private fun renderCommandCodeTab(p: NativeSheetPalette) {
            val localFileAvailable = ccState.hasLocalAuthFile || CommandCodeAuthManager.findLocalAuthFile(appCtx) != null
            val summaryCard = sheet.createCard(elevated = true, accented = ccState.connected)
            val head = sheet.createRow(Gravity.CENTER_VERTICAL)
            val headCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val title = TextView(sheet.activity).apply {
                text = if (ccState.accounts.isEmpty()) "CommandCode Account" else "CommandCode Accounts"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            val sub = TextView(sheet.activity).apply {
                text = if (ccState.connected) {
                    "Active: ${ccState.accounts.firstOrNull { it.active }?.name ?: "CommandCode"} (${ccState.accounts.size} saved)"
                } else {
                    "Sign in with browser or import ~/.commandcode/auth.json. Supports multiple accounts."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.25f)
                setTextColor(p.textMuted)
            }
            headCol.addView(title)
            headCol.addView(
                sub,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(3) },
            )
            head.addView(headCol, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            head.addView(
                sheet.createBadge(
                    if (ccState.connected) "Connected" else "Not Signed In",
                    if (ccState.connected) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
            )
            summaryCard.addView(head)

            val actionRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val addBrowserBtn = sheet.createCompactButton(
                if (ccState.accounts.isEmpty()) "Sign in with Browser" else "+ Add Browser Account",
                NativeBottomSheet.ButtonStyle.PRIMARY,
            ) {
                actionBusy = true
                statusMessage = "Waiting for CommandCode sign-in in browser..."
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
                render()
                CommandCodeAuthManager.beginBrowserLogin(sheet.activity) { creds, err ->
                    if (creds != null) {
                        CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                    }
                    sheet.postOnUi {
                        actionBusy = false
                        if (creds != null) {
                            statusMessage = "Connected CommandCode${if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                            refreshCommandCodeAsync(statusMessage, statusTone)
                        } else {
                            statusMessage = err ?: "CommandCode sign-in failed"
                            statusTone = NativeBottomSheet.BadgeTone.DANGER
                            render()
                        }
                    }
                }
            }.apply { isEnabled = !actionBusy }

            actionRow.addView(addBrowserBtn)

            if (localFileAvailable) {
                val importBtn = sheet.createCompactButton(
                    "Import auth.json",
                    NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    actionBusy = true
                    statusMessage = "Importing ~/.commandcode/auth.json..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val (creds, err) = CommandCodeAuthManager.importFromLocalAuthFile(appCtx, validateOnline = true)
                        if (creds != null) {
                            CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            if (creds != null) {
                                statusMessage = "Imported CommandCode${if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshCommandCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = err ?: "Failed to import auth.json"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                actionRow.addView(
                    importBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
            }

            summaryCard.addView(
                actionRow,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )

            if (ccState.accounts.isNotEmpty()) {
                val quotaRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val syncBtn = sheet.createCompactButton(
                    if (ccQuotaSyncing) "Syncing..." else "Sync Quota",
                    NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    syncCommandCodeQuotaAsync(force = true, statusMsg = "Refreshing CommandCode quota...")
                }.apply { isEnabled = !ccQuotaSyncing && !actionBusy }
                quotaRow.addView(syncBtn)
                summaryCard.addView(
                    quotaRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }
            sheet.addBodyView(
                summaryCard,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(12) },
            )

            sheet.addBodyView(
                sheet.createSectionLabel("Saved CommandCode Accounts (${ccState.accounts.size})"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(14) },
            )

            if (ccState.accounts.isEmpty()) {
                selectedCcAccountId = ""
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No CommandCode Accounts Saved",
                        subtitle = "Tap 'Sign in with Browser' to connect a CommandCode account, or import ~/.commandcode/auth.json.",
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            } else {
                val ids = ccState.accounts.map { it.id }
                var activeId = ccState.activeAccountId.takeIf { it.isNotBlank() } ?: ""
                if (activeId.isBlank()) {
                    activeId = ccState.accounts.firstOrNull { it.active }?.id.orEmpty()
                }
                val displayedId = resolveDisplayedAccountId(selectedCcAccountId, ids, activeId)
                selectedCcAccountId = displayedId
                val selectedAcct = ccState.accounts.firstOrNull { it.id == displayedId }
                val selectedLabel = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    "All Accounts (${ccState.accounts.size})"
                } else {
                    selectedAcct?.let { it.name.ifEmpty { it.email.ifEmpty { it.id } } } ?: "Select account"
                }
                val ccOptions = ccState.accounts.map { acct ->
                    val subParts = ArrayList<String>(2)
                    subParts.add(if (acct.active) "Active" else "Saved")
                    if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) subParts.add(acct.email)
                    if (acct.userId.isNotEmpty()) subParts.add("ID ${acct.userId}")
                    PickerOption(
                        value = acct.id,
                        label = acct.name.ifEmpty { acct.email.ifEmpty { acct.id } },
                        sub = subParts.joinToString(" \u2022 "),
                        badge = if (acct.active) "Active" else "Saved",
                        badgeTone = if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                    )
                }
                sheet.addBodyView(
                    buildAccountPickerSlotCard(
                        title = "Account \u2014 View & Switch",
                        badgeText = "CommandCode",
                        selectedLabel = selectedLabel,
                        onOpenPicker = {
                            openAccountPickerSheet(
                                title = "Select CommandCode Account",
                                subtitle = "View or switch which saved CommandCode account is displayed",
                                selectedValue = displayedId,
                                options = ccOptions,
                                allOption = PickerOption(
                                    value = ALL_ACCOUNTS_OPTION,
                                    label = "Show All Accounts (${ccState.accounts.size})",
                                    sub = "Display all saved accounts below",
                                ),
                            ) { picked ->
                                selectedCcAccountId = picked
                                render()
                            }
                        },
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
                val displayAccounts = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    ccState.accounts
                } else {
                    val single = ccState.accounts.filter { it.id == displayedId }
                    if (single.isNotEmpty()) single else ccState.accounts
                }
                for (i in displayAccounts.indices) {
                    val acct = displayAccounts[i]
                    val card = buildCommandCodeAccountCard(acct)
                    sheet.addBodyView(
                        card,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            topMargin = if (i == 0) sheet.dp(8) else sheet.dp(10)
                        },
                    )
                }
            }
        }

        private fun buildCommandCodeAccountCard(acct: ParsedCommandCodeAccount): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false, accented = acct.active)
            val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val infoCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val titleTv = TextView(sheet.activity).apply {
                text = acct.name.ifEmpty { acct.email.ifEmpty { "CommandCode Account" } }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            val metaParts = ArrayList<String>(3)
            if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) metaParts.add(acct.email)
            if (acct.userId.isNotEmpty()) metaParts.add("ID ${acct.userId}")
            val effectivePlan = acct.planId.ifBlank { acct.quota?.planId.orEmpty() }
            if (effectivePlan.isNotBlank()) metaParts.add("Plan ${formatCommandCodePlan(effectivePlan)}")
            val metaTv = TextView(sheet.activity).apply {
                text = if (metaParts.isNotEmpty()) metaParts.joinToString(" • ") else "Signed in with CommandCode"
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
            topRow.addView(
                sheet.createBadge(
                    if (acct.active) "Active" else "Saved",
                    if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                ),
            )
            card.addView(topRow)

            // Quota & credit display (matches Google account bar styling)
            buildCommandCodeQuotaSection(acct)?.let { quotaView ->
                card.addView(
                    quotaView,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }

            val actionsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val syncQuotaBtn = sheet.createCompactButton(
                if (ccQuotaSyncing) "Syncing..." else "Sync Quota",
                NativeBottomSheet.ButtonStyle.SECONDARY,
            ) {
                syncCommandCodeQuotaAsync(force = true, statusMsg = "Refreshing ${acct.name} quota...")
            }.apply { isEnabled = !ccQuotaSyncing && !actionBusy }
            actionsRow.addView(syncQuotaBtn)
            if (!acct.active) {
                val useBtn = sheet.createCompactButton("Use Now", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Switching to ${acct.name}..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val switched = CommandCodeAuthManager.switchToAccount(appCtx, acct.id)
                        if (switched) {
                            CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            if (switched) {
                                statusMessage = "Switched to ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshCommandCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = "Failed to switch CommandCode account"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(
                    useBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
            }

            if (confirmRemoveId == "cc:${acct.id}") {
                val confirmBtn = sheet.createCompactButton("Confirm Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Removing CommandCode account..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val ok = CommandCodeAuthManager.removeAccount(appCtx, acct.id)
                        if (ok) {
                            CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            confirmRemoveId = null
                            if (ok) {
                                if (selectedCcAccountId == acct.id) selectedCcAccountId = ""
                                statusMessage = "Removed ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshCommandCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = "Failed to remove ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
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
                    ).apply { if (actionsRow.childCount > 0) marginStart = sheet.dp(8) },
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
                    confirmRemoveId = "cc:${acct.id}"
                    render()
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(
                    removeBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { if (actionsRow.childCount > 0) marginStart = sheet.dp(8) },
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

        private fun buildCommandCodeQuotaSection(acct: ParsedCommandCodeAccount): LinearLayout? {
            val p = sheet.palette
            val q = acct.quota ?: return null
            val box = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            if (!q.ok) {
                val errTv = TextView(sheet.activity).apply {
                    text = q.error.ifBlank { "Unable to load CommandCode quota." }
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(p.warning)
                }
                box.addView(errTv)
                return box
            }

            val windows = ArrayList<Triple<String, ParsedQuotaWindow, Boolean>>(3)
            q.fiveHour?.let { windows.add(Triple("5-Hour Limit", it, false)) }
            q.weekly?.let { windows.add(Triple("Weekly Limit", it, false)) }
            q.monthly?.let { windows.add(Triple("Monthly Limit", it, true)) }

            for ((label, w, isMonthly) in windows) {
                val usedPct = resolveCommandCodeUsedPercent(w)
                val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val nameTv = TextView(sheet.activity).apply {
                    text = label
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(p.textSecondary)
                    maxLines = 1
                }
                val displayValue = if (usedPct >= 0 || w.exceeded) "${if (w.exceeded) 100 else usedPct}%" else "Ready"
                val valTv = TextView(sheet.activity).apply {
                    text = displayValue
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                    gravity = Gravity.END
                }
                topRow.addView(nameTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                topRow.addView(valTv, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT))
                box.addView(
                    topRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = if (box.childCount > 0) sheet.dp(10) else 0 },
                )

                val barPct = when {
                    w.exceeded -> 100
                    usedPct >= 0 -> usedPct.coerceIn(0, 100)
                    else -> 0
                }
                val barColor = when {
                    w.exceeded || usedPct >= 100 -> p.danger
                    usedPct >= 80 -> p.warning
                    else -> p.success
                }
                val bar = sheet.createProgressBar(barPct, fillColor = barColor, heightDp = 6, label = label)
                box.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(6),
                    ).apply { topMargin = sheet.dp(6) },
                )

                val footTv = TextView(sheet.activity).apply {
                    text = formatCommandCodeWindowFootnote(isMonthly, w, q.periodEnd)
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 10.5f)
                    setTextColor(p.textMuted)
                }
                box.addView(
                    footTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(4) },
                )
            }

            val creditParts = ArrayList<String>(3)
            creditParts.add("Remaining: Monthly ${formatUsd(q.monthlyCredits)}")
            if (q.purchasedCredits != 0.0) creditParts.add("Purchased ${formatUsd(q.purchasedCredits)}")
            if (q.freeCredits != 0.0) creditParts.add("Free ${formatUsd(q.freeCredits)}")
            val creditsTv = TextView(sheet.activity).apply {
                text = creditParts.joinToString(" \u2022 ")
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                setTextColor(p.textSecondary)
            }
            box.addView(
                creditsTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            return box
        }

        private fun formatCommandCodePlan(raw: String): String {
            return raw.trim().split('-', '_').filter { it.isNotEmpty() }.joinToString(" ") { part ->
                part.replaceFirstChar { it.uppercase() }
            }.ifEmpty { raw.trim() }
        }

        private fun formatUsd(amount: Double): String {
            return if (amount < 0.0) {
                String.format(java.util.Locale.US, "-\$%.2f", -amount)
            } else {
                String.format(java.util.Locale.US, "\$%.2f", amount)
            }
        }

        private fun renderOpenCodeTab(p: NativeSheetPalette) {
            val localFileAvailable = ocState.hasLocalAuthFile || OpenCodeAuthManager.findLocalAuthFile(appCtx) != null
            val summaryCard = sheet.createCard(elevated = true, accented = ocState.connected)
            val head = sheet.createRow(Gravity.CENTER_VERTICAL)
            val headCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val title = TextView(sheet.activity).apply {
                text = if (ocState.accounts.isEmpty()) "OpenCode Account" else "OpenCode Accounts"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            val sub = TextView(sheet.activity).apply {
                text = if (ocState.connected) {
                    "Active: ${ocState.accounts.firstOrNull { it.active }?.name ?: "OpenCode"} (${ocState.accounts.size} saved)"
                } else {
                    "Add your OpenCode Console API key, open Console, or import ~/.local/share/opencode/auth.json. Supports multiple accounts."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.25f)
                setTextColor(p.textMuted)
            }
            headCol.addView(title)
            headCol.addView(
                sub,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(3) },
            )
            head.addView(headCol, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            head.addView(
                sheet.createBadge(
                    if (ocState.connected) "Connected" else "Not Connected",
                    if (ocState.connected) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
            )
            summaryCard.addView(head)

            val keyRow = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            val keyInput = sheet.createTextInput(
                hint = "OPENCODE_API_KEY (sk-...)",
                initialValue = ocInputKey,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                isPassword = true,
            )
            val labelInput = sheet.createTextInput(
                hint = "Optional label (e.g. Work / Personal)",
                initialValue = ocInputLabel,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            keyRow.addView(keyInput)
            keyRow.addView(labelInput, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(6) })
            summaryCard.addView(
                keyRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(10) },
            )

            val actionRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val saveKeyBtn = sheet.createCompactButton("Validate & Save", NativeBottomSheet.ButtonStyle.PRIMARY) {
                if (actionBusy) return@createCompactButton
                val enteredKey = keyInput.text?.toString()?.trim().orEmpty()
                val enteredLabel = labelInput.text?.toString()?.trim().orEmpty()
                if (enteredKey.isEmpty()) {
                    statusMessage = "Paste an OpenCode API key first."
                    statusTone = NativeBottomSheet.BadgeTone.WARNING
                    render()
                    return@createCompactButton
                }
                ocInputKey = enteredKey
                ocInputLabel = enteredLabel
                actionBusy = true
                statusMessage = "Validating OpenCode API key..."
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
                render()
                ioExecutor.execute {
                    val (creds, err) = OpenCodeAuthManager.addApiKeyAccount(appCtx, enteredKey, enteredLabel, validateOnline = true)
                    if (creds != null) {
                        OpenCodeAuthManager.applyOpenCodeConfigChange(appCtx)
                    }
                    sheet.postOnUi {
                        actionBusy = false
                        if (creds != null) {
                            ocInputKey = ""
                            ocInputLabel = ""
                            statusMessage = "Connected OpenCode${if (creds.email.isNotBlank()) " (${creds.email})" else ""}"
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                            refreshOpenCodeAsync(statusMessage, statusTone)
                        } else {
                            statusMessage = err ?: "OpenCode key validation failed"
                            statusTone = NativeBottomSheet.BadgeTone.DANGER
                            render()
                        }
                    }
                }
            }.apply { isEnabled = !actionBusy }

            val consoleBtn = sheet.createCompactButton("Open Console", NativeBottomSheet.ButtonStyle.SECONDARY) {
                OpenCodeAuthManager.openConsoleLogin(sheet.activity) { opened ->
                    sheet.postOnUi {
                        if (!opened) {
                            statusMessage = "Could not open OpenCode Console in browser."
                            statusTone = NativeBottomSheet.BadgeTone.WARNING
                            render()
                        } else {
                            statusMessage = "Opened OpenCode Console. Copy your API key, then return and tap Validate & Save."
                            statusTone = NativeBottomSheet.BadgeTone.ACCENT
                            render()
                        }
                    }
                }
            }.apply { isEnabled = !actionBusy }

            actionRow.addView(saveKeyBtn)
            actionRow.addView(
                consoleBtn,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = sheet.dp(8) },
            )

            if (localFileAvailable) {
                val importBtn = sheet.createCompactButton("Import auth.json", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    actionBusy = true
                    statusMessage = "Importing ~/.local/share/opencode/auth.json..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val (creds, err) = OpenCodeAuthManager.importFromLocalAuthFile(appCtx, validateOnline = true)
                        if (creds != null) {
                            OpenCodeAuthManager.applyOpenCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            if (creds != null) {
                                statusMessage = "Imported OpenCode${if (creds.email.isNotBlank()) " (${creds.email})" else ""}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshOpenCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = err ?: "Failed to import auth.json"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                actionRow.addView(
                    importBtn,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = sheet.dp(8) },
                )
            }

            summaryCard.addView(
                actionRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(10) },
            )
            sheet.addBodyView(
                summaryCard,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(12) },
            )

            sheet.addBodyView(
                sheet.createSectionLabel("Saved OpenCode Accounts (${ocState.accounts.size})"),
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(14) },
            )

            if (ocState.accounts.isEmpty()) {
                selectedOcAccountId = ""
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No OpenCode Accounts Saved",
                        subtitle = "Enter an OpenCode Console API key above, open Console to create one, or import ~/.local/share/opencode/auth.json.",
                    ),
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(8) },
                )
            } else {
                val ids = ocState.accounts.map { it.id }
                var activeId = ocState.activeAccountId.takeIf { it.isNotBlank() } ?: ""
                if (activeId.isBlank()) {
                    activeId = ocState.accounts.firstOrNull { it.active }?.id.orEmpty()
                }
                val displayedId = resolveDisplayedAccountId(selectedOcAccountId, ids, activeId)
                selectedOcAccountId = displayedId
                val selectedAcct = ocState.accounts.firstOrNull { it.id == displayedId }
                val selectedLabel = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    "All Accounts (${ocState.accounts.size})"
                } else {
                    selectedAcct?.let { it.name.ifEmpty { it.email.ifEmpty { it.id } } } ?: "Select account"
                }
                val ocOptions = ocState.accounts.map { acct ->
                    val subParts = ArrayList<String>(2)
                    subParts.add(if (acct.active) "Active" else "Saved")
                    if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) subParts.add(acct.email)
                    if (acct.userId.isNotEmpty()) subParts.add("ID ${acct.userId}")
                    PickerOption(
                        value = acct.id,
                        label = acct.name.ifEmpty { acct.email.ifEmpty { acct.id } },
                        sub = subParts.joinToString(" \u2022 "),
                        badge = if (acct.active) "Active" else "Saved",
                        badgeTone = if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                    )
                }
                sheet.addBodyView(
                    buildAccountPickerSlotCard(
                        title = "Account \u2014 View & Switch",
                        badgeText = "OpenCode",
                        selectedLabel = selectedLabel,
                        onOpenPicker = {
                            openAccountPickerSheet(
                                title = "Select OpenCode Account",
                                subtitle = "View or switch which saved OpenCode account is displayed",
                                selectedValue = displayedId,
                                options = ocOptions,
                                allOption = PickerOption(
                                    value = ALL_ACCOUNTS_OPTION,
                                    label = "Show All Accounts (${ocState.accounts.size})",
                                    sub = "Display all saved accounts below",
                                ),
                            ) { picked ->
                                selectedOcAccountId = picked
                                render()
                            }
                        },
                    ),
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(8) },
                )
                val displayAccounts = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    ocState.accounts
                } else {
                    val single = ocState.accounts.filter { it.id == displayedId }
                    if (single.isNotEmpty()) single else ocState.accounts
                }
                for (i in displayAccounts.indices) {
                    val acct = displayAccounts[i]
                    val card = buildOpenCodeAccountCard(acct)
                    sheet.addBodyView(
                        card,
                        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                            topMargin = if (i == 0) sheet.dp(8) else sheet.dp(10)
                        },
                    )
                }
            }
        }

        private fun buildOpenCodeAccountCard(acct: ParsedOpenCodeAccount): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false, accented = acct.active)
            val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val infoCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val titleTv = TextView(sheet.activity).apply {
                text = acct.name.ifEmpty { acct.email.ifEmpty { "OpenCode Account" } }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            val metaParts = ArrayList<String>(3)
            if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) metaParts.add(acct.email)
            if (acct.userId.isNotEmpty()) metaParts.add("ID ${acct.userId}")
            val metaTv = TextView(sheet.activity).apply {
                text = if (metaParts.isNotEmpty()) metaParts.joinToString(" • ") else "Signed in with OpenCode"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setTextColor(p.textMuted)
                maxLines = 2
                ellipsize = TextUtils.TruncateAt.END
            }
            infoCol.addView(titleTv)
            infoCol.addView(
                metaTv,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(2) },
            )
            topRow.addView(
                infoCol,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply { marginEnd = sheet.dp(8) },
            )
            topRow.addView(
                sheet.createBadge(
                    if (acct.active) "Active" else "Saved",
                    if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                ),
            )
            card.addView(topRow)

            val actionsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            if (!acct.active) {
                val useBtn = sheet.createCompactButton("Use Now", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Switching to ${acct.name}..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val switched = OpenCodeAuthManager.switchToAccount(appCtx, acct.id)
                        if (switched) {
                            OpenCodeAuthManager.applyOpenCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            if (switched) {
                                statusMessage = "Switched to ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshOpenCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = "Failed to switch OpenCode account"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(useBtn)
            }

            if (confirmRemoveId == "oc:${acct.id}") {
                val confirmBtn = sheet.createCompactButton("Confirm Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Removing OpenCode account..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val ok = OpenCodeAuthManager.removeAccount(appCtx, acct.id)
                        if (ok) {
                            OpenCodeAuthManager.applyOpenCodeConfigChange(appCtx)
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            confirmRemoveId = null
                            if (ok) {
                                if (selectedOcAccountId == acct.id) selectedOcAccountId = ""
                                statusMessage = "Removed ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshOpenCodeAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = "Failed to remove ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                val cancelBtn = sheet.createCompactButton("Cancel", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    confirmRemoveId = null
                    render()
                }
                actionsRow.addView(
                    confirmBtn,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
                actionsRow.addView(
                    cancelBtn,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = sheet.dp(6) },
                )
            } else {
                val removeBtn = sheet.createCompactButton("Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    confirmRemoveId = "oc:${acct.id}"
                    render()
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(
                    removeBtn,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
            }

            card.addView(
                actionsRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(10) },
            )
            return card
        }

        private fun renderXaiTab(p: NativeSheetPalette) {
            val summaryCard = sheet.createCard(elevated = true, accented = xaiState.connected)
            val head = sheet.createRow(Gravity.CENTER_VERTICAL)
            val headCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val title = TextView(sheet.activity).apply {
                text = if (xaiState.accounts.isEmpty()) "xAI / Grok Account" else "xAI / Grok Accounts"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            val sub = TextView(sheet.activity).apply {
                text = if (xaiState.connected) {
                    "Active: ${xaiState.accounts.firstOrNull { it.active }?.name ?: "xAI"} (${xaiState.accounts.size} saved)"
                } else {
                    "Sign in with your official xAI API key (xai-...) or a user-registered OAuth 2.0 + PKCE app."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.25f)
                setTextColor(p.textMuted)
            }
            headCol.addView(title)
            headCol.addView(
                sub,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(3) },
            )
            head.addView(headCol, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            head.addView(
                sheet.createBadge(
                    if (xaiState.connected) "Connected" else "Not Connected",
                    if (xaiState.connected) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
            )
            summaryCard.addView(head)

            // API Key section
            val keyRow = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            val keyInput = sheet.createTextInput(
                hint = "xAI API key (xai-...)",
                initialValue = xaiInputKey,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                isPassword = true,
            )
            val labelInput = sheet.createTextInput(
                hint = "Optional label (e.g. Work / Personal)",
                initialValue = xaiInputLabel,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            keyRow.addView(keyInput)
            keyRow.addView(
                labelInput,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(6)
                },
            )
            summaryCard.addView(
                keyRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(10)
                },
            )

            val actionRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val saveKeyBtn = sheet.createCompactButton("Validate & Save", NativeBottomSheet.ButtonStyle.PRIMARY) {
                if (actionBusy) return@createCompactButton
                val enteredKey = keyInput.text?.toString()?.trim().orEmpty()
                val enteredLabel = labelInput.text?.toString()?.trim().orEmpty()
                if (enteredKey.isEmpty()) {
                    statusMessage = "Paste an xAI API key first."
                    statusTone = NativeBottomSheet.BadgeTone.WARNING
                    render()
                    return@createCompactButton
                }
                xaiInputKey = enteredKey
                xaiInputLabel = enteredLabel
                actionBusy = true
                statusMessage = "Validating xAI API key..."
                statusTone = NativeBottomSheet.BadgeTone.ACCENT
                render()
                ioExecutor.execute {
                    val (creds, err) = com.paragrav.oauth.XaiAuthManager.addApiKeyAccount(appCtx, enteredKey, enteredLabel, validateOnline = true)
                    if (creds != null) {
                        com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(appCtx)
                    }
                    sheet.postOnUi {
                        actionBusy = false
                        if (creds != null) {
                            xaiInputKey = ""
                            xaiInputLabel = ""
                            statusMessage = "Connected xAI${if (enteredLabel.isNotBlank()) " ($enteredLabel)" else ""}"
                            statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                            refreshXaiAsync(statusMessage, statusTone)
                        } else {
                            statusMessage = err ?: "xAI API key validation failed"
                            statusTone = NativeBottomSheet.BadgeTone.DANGER
                            render()
                        }
                    }
                }
            }.apply { isEnabled = !actionBusy }

            val consoleBtn = sheet.createCompactButton("Open console.x.ai", NativeBottomSheet.ButtonStyle.SECONDARY) {
                com.paragrav.oauth.XaiAuthManager.openConsoleLogin(sheet.activity) { opened ->
                    sheet.postOnUi {
                        if (!opened) {
                            statusMessage = "Could not open xAI Console in browser."
                            statusTone = NativeBottomSheet.BadgeTone.WARNING
                        } else {
                            statusMessage = "Opened console.x.ai. Create an API key and paste it above."
                            statusTone = NativeBottomSheet.BadgeTone.ACCENT
                        }
                        render()
                    }
                }
            }.apply { isEnabled = !actionBusy }

            actionRow.addView(saveKeyBtn)
            actionRow.addView(
                consoleBtn,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    marginStart = sheet.dp(8)
                },
            )
            summaryCard.addView(
                actionRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(10)
                },
            )

            // Official OAuth 2.0 + PKCE toggle & form
            val oauthToggleRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val oauthToggleBtn = sheet.createCompactButton(
                if (xaiShowOAuthForm) "Hide OAuth 2.0 PKCE" else "Official OAuth 2.0 + PKCE",
                NativeBottomSheet.ButtonStyle.SECONDARY,
            ) {
                xaiShowOAuthForm = !xaiShowOAuthForm
                render()
            }
            oauthToggleRow.addView(oauthToggleBtn)
            summaryCard.addView(
                oauthToggleRow,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(8)
                },
            )

            if (xaiShowOAuthForm) {
                val oauthBox = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
                val clientIdInput = sheet.createTextInput(
                    hint = "OAuth Client ID (oauth_client_...)",
                    initialValue = xaiClientId,
                    inputType = InputType.TYPE_CLASS_TEXT,
                )
                val clientSecretInput = sheet.createTextInput(
                    hint = "Optional Client Secret (public PKCE clients leave blank)",
                    initialValue = xaiClientSecret,
                    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                    isPassword = true,
                )
                val scopesInput = sheet.createTextInput(
                    hint = "Scopes (default: ${com.paragrav.oauth.XaiAuthManager.DEFAULT_OAUTH_SCOPES})",
                    initialValue = xaiScopes,
                    inputType = InputType.TYPE_CLASS_TEXT,
                )
                val portInput = sheet.createTextInput(
                    hint = "Optional callback port (blank/0 = ephemeral; avoid 45257-45272)",
                    initialValue = xaiCallbackPort,
                    inputType = InputType.TYPE_CLASS_NUMBER,
                )
                oauthBox.addView(clientIdInput)
                oauthBox.addView(clientSecretInput, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(6) })
                oauthBox.addView(scopesInput, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(6) })
                oauthBox.addView(portInput, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(6) })

                val oauthBtn = sheet.createCompactButton("Sign in with xAI OAuth", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    if (actionBusy) return@createCompactButton
                    val cid = clientIdInput.text?.toString()?.trim().orEmpty()
                    val csec = clientSecretInput.text?.toString()?.trim().orEmpty()
                    val sc = scopesInput.text?.toString()?.trim().orEmpty()
                    val cp = portInput.text?.toString()?.trim().orEmpty()
                    xaiClientId = cid
                    xaiClientSecret = csec
                    xaiScopes = sc.ifBlank { com.paragrav.oauth.XaiAuthManager.DEFAULT_OAUTH_SCOPES }
                    xaiCallbackPort = cp
                    if (cid.isEmpty()) {
                        statusMessage = "Enter your registered xAI OAuth Client ID first."
                        statusTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                        return@createCompactButton
                    }
                    val (_, portErr) = com.paragrav.oauth.XaiAuthManager.validateCallbackPort(cp)
                    if (portErr != null) {
                        statusMessage = portErr
                        statusTone = NativeBottomSheet.BadgeTone.DANGER
                        render()
                        return@createCompactButton
                    }
                    actionBusy = true
                    statusMessage = "Waiting for xAI OAuth sign-in in browser..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    com.paragrav.oauth.XaiAuthManager.beginOAuthLogin(
                        activity = sheet.activity,
                        clientId = cid,
                        clientSecret = csec,
                        scopes = sc,
                        callbackPort = cp,
                    ) { creds, err ->
                        if (creds != null) com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(appCtx)
                        sheet.postOnUi {
                            actionBusy = false
                            if (creds != null) {
                                xaiClientSecret = ""
                                statusMessage = "Signed in xAI${if (creds.email.isNotBlank()) " (${creds.email})" else if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshXaiAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = err ?: "xAI OAuth sign-in failed"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                oauthBox.addView(
                    oauthBtn,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        topMargin = sheet.dp(8)
                    },
                )
                summaryCard.addView(
                    oauthBox,
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        topMargin = sheet.dp(8)
                    },
                )
            }

            sheet.addBodyView(
                summaryCard,
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(12)
                },
            )

            if (xaiState.accounts.isNotEmpty()) {
                val hasBillingAccount = xaiState.accounts.any { it.teamId.isNotBlank() && it.hasManagementKey }
                val hasAnyBillingField = xaiState.accounts.any { it.teamId.isNotBlank() || it.hasManagementKey }
                if (hasAnyBillingField) {
                    val syncRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val syncBtn = sheet.createCompactButton(
                        if (xaiQuotaSyncing) "Syncing..." else "Sync Balance",
                        NativeBottomSheet.ButtonStyle.SECONDARY,
                    ) {
                        if (!hasBillingAccount) {
                            statusMessage = "Enter both Team ID and Management API Key to sync balance."
                            statusTone = NativeBottomSheet.BadgeTone.WARNING
                            render()
                        } else {
                            syncXaiQuotaAsync(force = true, statusMsg = "Refreshing xAI balance...")
                        }
                    }.apply { isEnabled = !xaiQuotaSyncing && !actionBusy }
                    syncRow.addView(syncBtn)

                    val billingToggleLabel = if (xaiBillingEditId.isNotEmpty()) "Close Billing Form" else "Add / Edit Billing"
                    val billingToggleBtn = sheet.createCompactButton(
                        billingToggleLabel,
                        NativeBottomSheet.ButtonStyle.SECONDARY,
                    ) {
                        if (xaiBillingEditId.isNotEmpty()) {
                            xaiBillingEditId = ""
                            xaiBillingTeamId = ""
                            xaiBillingKey = ""
                        } else {
                            val target = xaiState.activeAccountId.ifBlank { xaiState.accounts.first().id }
                            xaiBillingEditId = target
                            xaiBillingTeamId = xaiState.accounts.firstOrNull { it.id == target }?.teamId.orEmpty()
                            xaiBillingKey = ""
                        }
                        render()
                    }.apply { isEnabled = !actionBusy }
                    syncRow.addView(
                        billingToggleBtn,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { marginStart = sheet.dp(8) },
                    )
                    summaryCard.addView(
                        syncRow,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(8) },
                    )
                }
            }

            sheet.addBodyView(
                sheet.createSectionLabel("Saved xAI Accounts (${xaiState.accounts.size})"),
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    topMargin = sheet.dp(14)
                },
            )

            if (xaiState.accounts.isEmpty()) {
                selectedXaiAccountId = ""
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No xAI Accounts Saved",
                        subtitle = "Add an official xAI API key above, or sign in with a registered OAuth 2.0 PKCE application.",
                    ),
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        topMargin = sheet.dp(8)
                    },
                )
            } else {
                val ids = xaiState.accounts.map { it.id }
                var activeId = xaiState.activeAccountId.takeIf { it.isNotBlank() } ?: ""
                if (activeId.isBlank()) activeId = xaiState.accounts.firstOrNull { it.active }?.id.orEmpty()
                val displayedId = resolveDisplayedAccountId(selectedXaiAccountId, ids, activeId)
                selectedXaiAccountId = displayedId
                val selectedAcct = xaiState.accounts.firstOrNull { it.id == displayedId }
                val selectedLabel = if (displayedId == ALL_ACCOUNTS_OPTION) {
                    "All Accounts (${xaiState.accounts.size})"
                } else {
                    selectedAcct?.let { it.name.ifEmpty { it.email.ifEmpty { it.id } } } ?: "Select account"
                }
                val xaiOptions = xaiState.accounts.map { acct ->
                    val subParts = ArrayList<String>(2)
                    subParts.add(if (acct.active) "Active" else "Saved")
                    if (acct.authMode == "oauth") subParts.add("OAuth") else subParts.add("API Key")
                    if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) subParts.add(acct.email)
                    PickerOption(
                        value = acct.id,
                        label = acct.name.ifEmpty { acct.email.ifEmpty { acct.id } },
                        sub = subParts.joinToString(" \u2022 "),
                        badge = if (acct.active) "Active" else "Saved",
                        badgeTone = if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                    )
                }
                sheet.addBodyView(
                    buildAccountPickerSlotCard(
                        title = "Account \u2014 View & Switch",
                        badgeText = "xAI",
                        selectedLabel = selectedLabel,
                        onOpenPicker = {
                            openAccountPickerSheet(
                                title = "Select xAI Account",
                                subtitle = "View or switch which saved xAI account is displayed",
                                selectedValue = displayedId,
                                options = xaiOptions,
                                allOption = PickerOption(
                                    value = ALL_ACCOUNTS_OPTION,
                                    label = "Show All Accounts (${xaiState.accounts.size})",
                                    sub = "Display all saved accounts below",
                                ),
                            ) { picked ->
                                selectedXaiAccountId = picked
                                render()
                            }
                        },
                    ),
                    LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        topMargin = sheet.dp(8)
                    },
                )
                val renderList = if (displayedId == ALL_ACCOUNTS_OPTION) xaiState.accounts else xaiState.accounts.filter { it.id == displayedId }.ifEmpty { xaiState.accounts }
                for (acct in renderList) {
                    sheet.addBodyView(
                        buildXaiAccountCard(acct),
                        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                            topMargin = sheet.dp(8)
                        },
                    )
                }
            }
        }

        private fun buildXaiAccountCard(acct: ParsedXaiAccount): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false, accented = acct.active)
            val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = acct.name.ifEmpty { acct.email.ifEmpty { "xAI Account" } }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            val metaParts = ArrayList<String>(3)
            metaParts.add(if (acct.authMode == "oauth") "OAuth 2.0" else "API Key")
            if (acct.email.isNotEmpty() && !acct.email.equals(acct.name, ignoreCase = true)) metaParts.add(acct.email)
            if (acct.authMode == "oauth" && acct.tokenExpiresAt.isNotEmpty()) metaParts.add("Expires ${acct.tokenExpiresAt.take(16).replace('T', ' ')}")
            val metaTv = TextView(sheet.activity).apply {
                text = metaParts.joinToString(" \u2022 ")
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setTextColor(p.textMuted)
                maxLines = 2
                ellipsize = TextUtils.TruncateAt.END
            }
            val infoCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
            infoCol.addView(titleTv)
            infoCol.addView(metaTv, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(2) })
            topRow.addView(infoCol, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply { marginEnd = sheet.dp(8) })
            topRow.addView(
                sheet.createBadge(
                    if (acct.active) "Active" else "Saved",
                    if (acct.active) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS,
                ),
            )
            card.addView(topRow)

            // Official xAI Management API balance & spend summary
            val q = acct.quota
            if (q != null) {
                val quotaBox = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
                if (q.ok) {
                    val balRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val balLabel = TextView(sheet.activity).apply {
                        text = "Prepaid Balance"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                        setTextColor(p.textSecondary)
                    }
                    val balUsd = q.prepaidBalanceUsd
                    val balColor = when {
                        balUsd <= 0.0 -> p.danger
                        balUsd < 5.0 -> p.warning
                        else -> p.success
                    }
                    val balVal = TextView(sheet.activity).apply {
                        text = formatUsd(balUsd)
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(balColor)
                    }
                    balRow.addView(balLabel, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                    balRow.addView(balVal)
                    quotaBox.addView(balRow)
                    if (q.hasMonthSpend) {
                        val periodTxt = q.periodLabel.ifBlank { "This Month" }
                        val spendTv = TextView(sheet.activity).apply {
                            text = "$periodTxt: ${formatUsd(q.monthSpendUsd)}"
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                            setTextColor(p.textMuted)
                        }
                        quotaBox.addView(
                            spendTv,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { topMargin = sheet.dp(3) },
                        )
                    }
                    if (q.usageError.isNotEmpty()) {
                        val uErrTv = TextView(sheet.activity).apply {
                            text = q.usageError
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                            setTextColor(p.warning)
                        }
                        quotaBox.addView(
                            uErrTv,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { topMargin = sheet.dp(3) },
                        )
                    }
                } else {
                    val errTv = TextView(sheet.activity).apply {
                        text = q.error.ifBlank { "Unable to load xAI balance." }
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                        setTextColor(p.warning)
                    }
                    quotaBox.addView(errTv)
                }
                card.addView(
                    quotaBox,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            } else if (acct.teamId.isBlank() || !acct.hasManagementKey) {
                val hintTv = TextView(sheet.activity).apply {
                    text = "Add Team ID & Management API Key (management-api.x.ai) to show prepaid balance."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(p.textMuted)
                }
                card.addView(
                    hintTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            if (xaiBillingEditId == acct.id) {
                val editorBox = LinearLayout(sheet.activity).apply {
                    orientation = LinearLayout.VERTICAL
                }
                val teamInput = sheet.createTextInput(
                    hint = "xAI Team ID (from console.x.ai)",
                    initialValue = xaiBillingTeamId,
                    inputType = InputType.TYPE_CLASS_TEXT,
                )
                val keyInput = sheet.createTextInput(
                    hint = if (acct.hasManagementKey) "Management API Key (leave blank to keep saved)" else "Management API Key (xai-...)",
                    initialValue = xaiBillingKey,
                    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                    isPassword = true,
                )
                val hintTv = TextView(sheet.activity).apply {
                    text = "Uses the official xAI Management API (management-api.x.ai) only. Leave both blank and tap Clear to remove."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                    setTextColor(p.textMuted)
                }
                val btnRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val saveBtn = sheet.createCompactButton("Save Billing", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    if (actionBusy) return@createCompactButton
                    val enteredTeam = teamInput.text?.toString()?.trim().orEmpty()
                    val enteredKey = keyInput.text?.toString()?.trim().orEmpty()
                    xaiBillingTeamId = enteredTeam
                    xaiBillingKey = enteredKey
                    if (enteredTeam.isEmpty() && enteredKey.isEmpty()) {
                        statusMessage = "Tap Clear Billing to remove saved billing settings."
                        statusTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                        return@createCompactButton
                    }
                    if (enteredTeam.isEmpty()) {
                        statusMessage = "Team ID is required to save xAI billing."
                        statusTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                        return@createCompactButton
                    }
                    actionBusy = true
                    statusMessage = "Saving xAI billing config..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val (ok, err) = com.paragrav.oauth.XaiAuthManager.saveBillingConfig(appCtx, acct.id, enteredKey, enteredTeam)
                        if (ok && (enteredKey.isNotEmpty() || acct.hasManagementKey)) {
                            val latch = CountDownLatch(1)
                            com.paragrav.oauth.XaiAuthManager.syncQuotaAsync(appCtx, acct.id, force = true) { _, _, _ ->
                                latch.countDown()
                            }
                            try {
                                latch.await(12L, TimeUnit.SECONDS)
                            } catch (_: InterruptedException) {
                                Thread.currentThread().interrupt()
                            }
                        }
                        sheet.postOnUi {
                            actionBusy = false
                            if (ok) {
                                xaiBillingKey = ""
                                xaiBillingTeamId = ""
                                xaiBillingEditId = ""
                                refreshXaiAsync("Saved xAI billing settings", NativeBottomSheet.BadgeTone.SUCCESS)
                            } else {
                                statusMessage = err ?: "Failed to save xAI billing settings"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                val clearBtn = sheet.createCompactButton("Clear", NativeBottomSheet.ButtonStyle.DANGER) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Clearing xAI billing config..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val (ok, err) = com.paragrav.oauth.XaiAuthManager.saveBillingConfig(appCtx, acct.id, "", "")
                        sheet.postOnUi {
                            actionBusy = false
                            if (ok) {
                                xaiBillingKey = ""
                                xaiBillingTeamId = ""
                                xaiBillingEditId = ""
                                refreshXaiAsync("Cleared xAI billing settings", NativeBottomSheet.BadgeTone.SUCCESS)
                            } else {
                                statusMessage = err ?: "Failed to clear xAI billing settings"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                btnRow.addView(saveBtn)
                btnRow.addView(
                    clearBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
                editorBox.addView(teamInput)
                editorBox.addView(keyInput, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(6) })
                editorBox.addView(hintTv, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(4) })
                editorBox.addView(btnRow, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(8) })
                card.addView(
                    editorBox,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }

            val actionsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            if (acct.teamId.isNotBlank() || acct.hasManagementKey) {
                val syncBtn = sheet.createCompactButton(
                    if (xaiQuotaSyncing) "Syncing..." else "Sync Balance",
                    NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    if (acct.teamId.isBlank() || !acct.hasManagementKey) {
                        statusMessage = "Enter both Team ID and Management API Key to sync balance."
                        statusTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                    } else {
                        syncXaiQuotaAsync(force = true, statusMsg = "Refreshing ${acct.name} balance...")
                    }
                }.apply { isEnabled = !xaiQuotaSyncing && !actionBusy }
                actionsRow.addView(syncBtn)
            }
            val billingBtn = sheet.createCompactButton(
                if (xaiBillingEditId == acct.id) "Close Billing" else "Billing & Quota",
                NativeBottomSheet.ButtonStyle.SECONDARY,
            ) {
                if (xaiBillingEditId == acct.id) {
                    xaiBillingEditId = ""
                } else {
                    xaiBillingEditId = acct.id
                    xaiBillingTeamId = acct.teamId
                    xaiBillingKey = ""
                }
                render()
            }.apply { isEnabled = !actionBusy }
            actionsRow.addView(
                billingBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { if (actionsRow.childCount > 0) marginStart = sheet.dp(8) },
            )
            if (!acct.active) {
                    val useBtn = sheet.createCompactButton("Use Now", NativeBottomSheet.ButtonStyle.PRIMARY) {
                        if (actionBusy) return@createCompactButton
                        actionBusy = true
                        statusMessage = "Switching to ${acct.name}..."
                        statusTone = NativeBottomSheet.BadgeTone.ACCENT
                        render()
                        ioExecutor.execute {
                            val ok = com.paragrav.oauth.XaiAuthManager.switchToAccount(appCtx, acct.id)
                            if (ok) com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(appCtx)
                            sheet.postOnUi {
                                actionBusy = false
                                if (ok) {
                                    statusMessage = "Switched to ${acct.name}"
                                    statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                    refreshXaiAsync(statusMessage, statusTone)
                                } else {
                                    statusMessage = "Failed to switch xAI account"
                                    statusTone = NativeBottomSheet.BadgeTone.DANGER
                                    render()
                                }
                            }
                        }
                    }.apply { isEnabled = !actionBusy }
                    actionsRow.addView(
                        useBtn,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { marginStart = sheet.dp(8) },
                    )
                }
            if (confirmRemoveId == "xai:${acct.id}") {
                val confirmBtn = sheet.createCompactButton("Confirm Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    if (actionBusy) return@createCompactButton
                    actionBusy = true
                    statusMessage = "Removing xAI account..."
                    statusTone = NativeBottomSheet.BadgeTone.ACCENT
                    render()
                    ioExecutor.execute {
                        val ok = com.paragrav.oauth.XaiAuthManager.removeAccount(appCtx, acct.id)
                        if (ok) com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(appCtx)
                        sheet.postOnUi {
                            actionBusy = false
                            confirmRemoveId = null
                            if (ok) {
                                if (selectedXaiAccountId == acct.id) selectedXaiAccountId = ""
                                statusMessage = "Removed ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                refreshXaiAsync(statusMessage, statusTone)
                            } else {
                                statusMessage = "Failed to remove ${acct.name}"
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        }
                    }
                }.apply { isEnabled = !actionBusy }
                val cancelBtn = sheet.createCompactButton("Cancel", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    confirmRemoveId = null
                    render()
                }
                actionsRow.addView(confirmBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                })
                actionsRow.addView(cancelBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = sheet.dp(6) })
            } else {
                val removeBtn = sheet.createCompactButton("Remove", NativeBottomSheet.ButtonStyle.DANGER) {
                    confirmRemoveId = "xai:${acct.id}"
                    render()
                }.apply { isEnabled = !actionBusy }
                actionsRow.addView(removeBtn, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                })
            }
            card.addView(actionsRow, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = sheet.dp(10) })
            return card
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
                    val bar = sheet.createProgressBar(
                        pct,
                        fillColor = barColor,
                        heightDp = 6,
                        label = formatQuotaLabel(m.label),
                    )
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
            if (selectedTab == TAB_GOOGLE) {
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
            } else if (selectedTab == TAB_OPENCODE) {
                val consoleBtn = sheet.createPrimaryButton("Open OpenCode Console") {
                    if (actionBusy) return@createPrimaryButton
                    OpenCodeAuthManager.openConsoleLogin(sheet.activity) { opened ->
                        sheet.postOnUi {
                            statusMessage = if (opened) {
                                "Opened OpenCode Console. Copy your API key, then paste above."
                            } else {
                                "Could not open OpenCode Console in browser."
                            }
                            statusTone = if (opened) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.WARNING
                            render()
                        }
                    }
                }.apply {
                    isEnabled = !actionBusy
                    alpha = if (isEnabled) 1f else 0.55f
                }
                row.addView(consoleBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            } else if (selectedTab == TAB_XAI) {
                val consoleBtn = sheet.createPrimaryButton("Open console.x.ai") {
                    if (actionBusy) return@createPrimaryButton
                    com.paragrav.oauth.XaiAuthManager.openConsoleLogin(sheet.activity) { opened ->
                        sheet.postOnUi {
                            statusMessage = if (opened) {
                                "Opened console.x.ai. Create an API key, then paste above or use OAuth 2.0 PKCE."
                            } else {
                                "Could not open xAI Console in browser."
                            }
                            statusTone = if (opened) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.WARNING
                            render()
                        }
                    }
                }.apply {
                    isEnabled = !actionBusy
                    alpha = if (isEnabled) 1f else 0.55f
                }
                row.addView(consoleBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            } else {
                if (ccState.accounts.isNotEmpty()) {
                    val disconnectAllBtn = sheet.createSecondaryButton("Disconnect All") {
                        if (actionBusy) return@createSecondaryButton
                        actionBusy = true
                        statusMessage = "Disconnecting CommandCode accounts..."
                        statusTone = NativeBottomSheet.BadgeTone.ACCENT
                        render()
                        ioExecutor.execute {
                            val ok = CommandCodeAuthManager.disconnect(appCtx)
                            if (ok) CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                            sheet.postOnUi {
                                actionBusy = false
                                if (ok) {
                                    statusMessage = "Disconnected all CommandCode accounts"
                                    statusTone = NativeBottomSheet.BadgeTone.NEUTRAL
                                    refreshCommandCodeAsync(statusMessage, statusTone)
                                } else {
                                    statusMessage = "Failed to disconnect CommandCode accounts"
                                    statusTone = NativeBottomSheet.BadgeTone.DANGER
                                    render()
                                }
                            }
                        }
                    }.apply {
                        isEnabled = !actionBusy
                        alpha = if (isEnabled) 1f else 0.55f
                    }
                    row.addView(disconnectAllBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                } else {
                    val browserBtn = sheet.createPrimaryButton("Sign in with Browser") {
                        if (actionBusy) return@createPrimaryButton
                        actionBusy = true
                        statusMessage = "Waiting for CommandCode sign-in in browser..."
                        statusTone = NativeBottomSheet.BadgeTone.ACCENT
                        render()
                        CommandCodeAuthManager.beginBrowserLogin(sheet.activity) { creds, err ->
                            if (creds != null) CommandCodeAuthManager.applyCommandCodeConfigChange(appCtx)
                            sheet.postOnUi {
                                actionBusy = false
                                if (creds != null) {
                                    statusMessage = "Connected CommandCode${if (creds.userName.isNotBlank()) " (${creds.userName})" else ""}"
                                    statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                    refreshCommandCodeAsync(statusMessage, statusTone)
                                } else {
                                    statusMessage = err ?: "CommandCode sign-in failed"
                                    statusTone = NativeBottomSheet.BadgeTone.DANGER
                                    render()
                                }
                            }
                        }
                    }.apply {
                        isEnabled = !actionBusy
                        alpha = if (isEnabled) 1f else 0.55f
                    }
                    row.addView(browserBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                }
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
    fun resolveCommandCodeUsedPercent(w: ParsedQuotaWindow): Int {
        if (w.exceeded) return 100
        if (w.usedPercent >= 0) return w.usedPercent.coerceIn(0, 100)
        if (w.cap > 0.0) return kotlin.math.round((w.used / w.cap) * 100.0).toInt().coerceIn(0, 100)
        if (w.remainingPercent >= 0) return (100 - w.remainingPercent).coerceIn(0, 100)
        return -1
    }

    @JvmStatic
    fun formatCommandCodeRenewalDate(ms: Long): String {
        if (ms <= 0L) return ""
        return SimpleDateFormat("MMM d, h:mm a", Locale.US).format(Date(ms))
    }

    @JvmStatic
    fun formatCommandCodeWindowFootnote(
        isMonthly: Boolean,
        w: ParsedQuotaWindow,
        periodEnd: String,
    ): String {
        if (isMonthly) {
            val dateStr = formatCommandCodeRenewalDate(w.resetAtMs)
            val durStr = if (w.resetRemainingMs > 0L) {
                GoogleAccountPool.formatCooldownRemaining(w.resetRemainingMs)
            } else {
                ""
            }
            return when {
                dateStr.isNotEmpty() && durStr.isNotEmpty() -> "Renews $dateStr \u00B7 in $durStr"
                durStr.isNotEmpty() -> "Renews in $durStr"
                dateStr.isNotEmpty() -> "Renews $dateStr"
                periodEnd.isNotBlank() -> "Renews $periodEnd"
                w.exceeded -> "Limit reached"
                else -> "Current billing month"
            }
        }
        return when {
            w.resetRemainingMs > 0L -> "Resets in ${GoogleAccountPool.formatCooldownRemaining(w.resetRemainingMs)}"
            w.exceeded -> "Limit reached"
            else -> "Available"
        }
    }

    @JvmStatic
    private fun parseCommandCodeQuotaWindow(obj: JSONObject?): ParsedQuotaWindow? {
        if (obj == null) return null
        return ParsedQuotaWindow(
            used = obj.optDouble("used", 0.0),
            cap = obj.optDouble("cap", 0.0),
            remainingPercent = obj.optInt("remainingPercent", -1),
            exceeded = obj.optBoolean("exceeded", false),
            resetAtMs = obj.optLong("resetAtMs", 0L),
            resetRemainingMs = obj.optLong("resetRemainingMs", 0L),
            usedPercent = obj.optInt("usedPercent", -1),
        )
    }

    @JvmStatic
    private fun parseCommandCodeQuota(obj: JSONObject?): ParsedCommandCodeQuota? {
        if (obj == null) return null
        return ParsedCommandCodeQuota(
            ok = obj.optBoolean("ok", false),
            fetchedAtMs = obj.optLong("fetchedAtMs", 0L),
            planId = obj.optString("planId", "").trim(),
            subscriptionStatus = obj.optString("subscriptionStatus", "").trim(),
            periodEnd = obj.optString("periodEnd", "").trim(),
            monthlyCredits = obj.optDouble("monthlyCredits", 0.0),
            purchasedCredits = obj.optDouble("purchasedCredits", 0.0),
            freeCredits = obj.optDouble("freeCredits", 0.0),
            totalMonthlyCredits = obj.optDouble("totalMonthlyCredits", 0.0),
            belowThreshold = obj.optBoolean("belowThreshold", false),
            limited = obj.optBoolean("limited", false),
            fiveHour = parseCommandCodeQuotaWindow(obj.optJSONObject("fiveHour")),
            weekly = parseCommandCodeQuotaWindow(obj.optJSONObject("weekly")),
            monthly = parseCommandCodeQuotaWindow(obj.optJSONObject("monthly")),
            error = obj.optString("error", "").trim(),
        )
    }

    @JvmStatic
    private fun parseXaiQuota(obj: JSONObject?): ParsedXaiQuota? {
        if (obj == null) return null
        return ParsedXaiQuota(
            ok = obj.optBoolean("ok", false),
            fetchedAtMs = obj.optLong("fetchedAtMs", 0L),
            teamId = obj.optString("teamId", "").trim(),
            prepaidBalanceCents = obj.optLong("prepaidBalanceCents", 0L),
            prepaidBalanceUsd = obj.optDouble("prepaidBalanceUsd", 0.0),
            monthSpendUsd = obj.optDouble("monthSpendUsd", 0.0),
            hasMonthSpend = obj.optBoolean("hasMonthSpend", false),
            currency = obj.optString("currency", "USD").trim().ifBlank { "USD" },
            periodLabel = obj.optString("periodLabel", "").trim(),
            error = obj.optString("error", "").trim(),
            usageError = obj.optString("usageError", "").trim(),
        )
    }

    @JvmStatic
    fun parseCommandCodeState(rawJson: String?): ParsedCommandCodeState {
        if (rawJson.isNullOrBlank()) return ParsedCommandCodeState()
        return try {
            val obj = JSONObject(rawJson)
            val arr = obj.optJSONArray("accounts")
            val accounts = ArrayList<ParsedCommandCodeAccount>(arr?.length() ?: 0)
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val a = arr.optJSONObject(i) ?: continue
                    val name = a.optString("name", "").trim()
                    val email = a.optString("email", "").trim()
                    val id = a.optString("id", "").trim()
                    if (id.isEmpty() && name.isEmpty() && email.isEmpty()) continue
                    accounts.add(
                        ParsedCommandCodeAccount(
                            id = id,
                            name = name.ifEmpty { email.ifEmpty { "CommandCode Account" } },
                            email = email,
                            userId = a.optString("userId", "").trim(),
                            active = a.optBoolean("active", false),
                            enabled = a.optBoolean("enabled", true),
                            priority = a.optInt("priority", i),
                            planId = a.optString("planId", "").trim(),
                            quota = parseCommandCodeQuota(a.optJSONObject("quota")),
                        ),
                    )
                }
            }
            ParsedCommandCodeState(
                ok = obj.optBoolean("ok", true),
                connected = obj.optBoolean("connected", accounts.any { it.active }),
                hasLocalAuthFile = obj.optBoolean("hasLocalAuthFile", false),
                loginInProgress = obj.optBoolean("loginInProgress", false),
                activeAccountId = obj.optString("activeAccountId", ""),
                accounts = accounts,
                error = obj.optString("error", ""),
            )
        } catch (_: Throwable) {
            ParsedCommandCodeState(ok = false, error = "Unable to parse CommandCode accounts status")
        }
    }

    @JvmStatic
    fun parseOpenCodeState(rawJson: String?): ParsedOpenCodeState {
        if (rawJson.isNullOrBlank()) return ParsedOpenCodeState()
        return try {
            val obj = JSONObject(rawJson)
            val arr = obj.optJSONArray("accounts")
            val accounts = ArrayList<ParsedOpenCodeAccount>(arr?.length() ?: 0)
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val a = arr.optJSONObject(i) ?: continue
                    val name = a.optString("name", "").trim()
                    val email = a.optString("email", "").trim()
                    val id = a.optString("id", "").trim()
                    if (id.isEmpty() && name.isEmpty() && email.isEmpty()) continue
                    accounts.add(
                        ParsedOpenCodeAccount(
                            id = id,
                            name = name.ifEmpty { email.ifEmpty { "OpenCode Account" } },
                            email = email,
                            userId = a.optString("userId", "").trim(),
                            active = a.optBoolean("active", false),
                            enabled = a.optBoolean("enabled", true),
                            priority = a.optInt("priority", i),
                        ),
                    )
                }
            }
            ParsedOpenCodeState(
                ok = obj.optBoolean("ok", true),
                connected = obj.optBoolean("connected", accounts.any { it.active }),
                hasLocalAuthFile = obj.optBoolean("hasLocalAuthFile", false),
                loginInProgress = obj.optBoolean("loginInProgress", false),
                activeAccountId = obj.optString("activeAccountId", ""),
                accounts = accounts,
                error = obj.optString("error", ""),
            )
        } catch (_: Throwable) {
            ParsedOpenCodeState(ok = false, error = "Unable to parse OpenCode accounts status")
        }
    }

    @JvmStatic
    fun parseXaiState(rawJson: String?): ParsedXaiState {
        if (rawJson.isNullOrBlank()) return ParsedXaiState()
        return try {
            val obj = JSONObject(rawJson)
            val arr = obj.optJSONArray("accounts")
            val accounts = ArrayList<ParsedXaiAccount>(arr?.length() ?: 0)
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val a = arr.optJSONObject(i) ?: continue
                    val name = a.optString("name", "").trim()
                    val email = a.optString("email", "").trim()
                    val id = a.optString("id", "").trim()
                    if (id.isEmpty() && name.isEmpty() && email.isEmpty()) continue
                    accounts.add(
                        ParsedXaiAccount(
                            id = id,
                            name = name.ifEmpty { email.ifEmpty { "xAI Account" } },
                            authMode = a.optString("authMode", "api_key").trim().ifBlank { "api_key" },
                            email = email,
                            userId = a.optString("userId", "").trim(),
                            authenticatedAt = a.optString("authenticatedAt", "").trim(),
                            tokenExpiresAt = a.optString("tokenExpiresAt", "").trim(),
                            hasRefreshToken = a.optBoolean("hasRefreshToken", false),
                            hasClientSecret = a.optBoolean("hasClientSecret", false),
                            teamId = a.optString("teamId", "").trim(),
                            hasManagementKey = a.optBoolean("hasManagementKey", false),
                            quota = parseXaiQuota(a.optJSONObject("quota")),
                            active = a.optBoolean("active", false),
                            enabled = a.optBoolean("enabled", true),
                            priority = a.optInt("priority", i),
                        ),
                    )
                }
            }
            ParsedXaiState(
                ok = obj.optBoolean("ok", true),
                connected = obj.optBoolean("connected", accounts.any { it.active }),
                loginInProgress = obj.optBoolean("loginInProgress", false),
                activeAccountId = obj.optString("activeAccountId", ""),
                accounts = accounts,
                error = obj.optString("error", ""),
            )
        } catch (_: Throwable) {
            ParsedXaiState(ok = false, error = "Unable to parse xAI accounts status")
        }
    }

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
