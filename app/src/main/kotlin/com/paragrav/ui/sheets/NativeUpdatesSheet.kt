package com.paragrav.ui.sheets

import android.graphics.Typeface
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServiceLauncher
import com.paragrav.ui.MainActivity
import com.paragrav.update.AppUpdateManager
import com.paragrav.update.CoreUpdateManager
import com.paragrav.util.UriDispatcher
import org.json.JSONObject
import java.util.Locale

/**
 * Full native Android Software Update sheet backed directly by [AppUpdateManager].
 *
 * Features:
 * - Live state streaming via [AppUpdateManager.StateListener] (cleanly unregistered on dismiss)
 * - Version badges (`vCurrent -> vLatest`), APK size, Pre-release & SHA-256 Verified badges
 * - Live download & SHA-256 verification progress bar with byte counters
 * - Native formatted release notes ("What's New") preserving scroll on progress ticks
 * - Persisted `autoCheck` and `includePrereleases` toggles
 * - Explicit user-initiated Download, Cancel, Check Now, Install Now, and GitHub Releases actions
 */
object NativeUpdatesSheet {

    data class ParsedRelease(
        val tagName: String,
        val version: String,
        val name: String,
        val notes: String,
        val releaseUrl: String,
        val publishedAt: String,
        val prerelease: Boolean,
        val assetName: String,
        val assetUrl: String,
        val assetSize: Long,
        val assetSha256: String,
    )

    data class ParsedUpdateState(
        val ok: Boolean = true,
        val currentVersion: String = "0.0.0",
        val currentVersionCode: Int = 0,
        val state: String = "idle",
        val checking: Boolean = false,
        val updateAvailable: Boolean = false,
        val autoCheck: Boolean = true,
        val includePrereleases: Boolean = false,
        val lastCheckAt: String = "",
        val progressPercent: Int = 0,
        val downloadedBytes: Long = 0L,
        val totalBytes: Long = 0L,
        val checksumVerified: Boolean = false,
        val needsInstallPermission: Boolean = false,
        val message: String = "",
        val lastError: String = "",
        val latestRelease: ParsedRelease? = null,
    )

    enum class NoteKind {
        HEADING,
        BULLET,
        ORDERED,
        PARAGRAPH,
    }

    data class NoteLine(
        val kind: NoteKind,
        val text: String,
        val linkUrl: String? = null,
    )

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
        private var currentState: ParsedUpdateState = parseStateSnapshot(AppUpdateManager.getStateJson(appCtx))
        private var currentCoreState: JSONObject = parseCoreStateJson(CoreUpdateManager.getStateJson(appCtx))
        private var lastRenderedNotesKey: String = ""
        private var cachedNotesCard: LinearLayout? = null
        private var suppressToggleCallbacks: Boolean = false

        private val stateListener = AppUpdateManager.StateListener { stateJson ->
            val parsed = parseStateSnapshot(stateJson)
            host.notifyStateChanged(NativeSheetRouter.SHEET_APP_UPDATES, stateJson)
            sheet.postOnUi {
                currentState = parsed
                render()
            }
        }

        private val coreStateListener = CoreUpdateManager.StateListener { coreJson ->
            val parsed = parseCoreStateJson(coreJson)
            sheet.postOnUi {
                currentCoreState = parsed
                render()
            }
        }

        fun bind() {
            AppUpdateManager.addStateListener(appCtx, stateListener)
            CoreUpdateManager.addStateListener(appCtx, coreStateListener)
            sheet.addOnDismissListener {
                AppUpdateManager.removeStateListener(appCtx, stateListener)
                CoreUpdateManager.removeStateListener(coreStateListener)
                // Always notify WebView on sheet close so Settings card & nav indicator re-sync
                // even when user taps "Remind Me Later" / "Continue in Background" without mutating state.
                host.notifyStateChanged(
                    NativeSheetRouter.SHEET_APP_UPDATES,
                    AppUpdateManager.getStateJson(appCtx),
                )
            }
            sheet.setOnThemeChangedListener {
                cachedNotesCard = null
                lastRenderedNotesKey = ""
                render()
            }
            render()
            // If we haven't checked yet in this session, trigger a gentle background check.
            if (currentState.state == "idle" && !currentState.checking) {
                val snap = AppUpdateManager.checkForUpdatesAsync(appCtx, force = false)
                currentState = parseStateSnapshot(snap)
                render()
            }
        }

        private fun render() {
            val st = currentState
            val p = sheet.palette
            val phase = st.state.lowercase(Locale.US)
            val latest = st.latestRelease

            val (badgeText, badgeTone) = when {
                phase == "downloading" -> "${st.progressPercent.coerceIn(0, 100)}%" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "verifying" -> "Verifying" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "ready" -> "Ready" to NativeBottomSheet.BadgeTone.SUCCESS
                phase == "error" -> "Error" to NativeBottomSheet.BadgeTone.DANGER
                st.checking || phase == "checking" -> "Checking..." to NativeBottomSheet.BadgeTone.ACCENT
                st.updateAvailable && latest != null -> "v${latest.version}" to NativeBottomSheet.BadgeTone.ACCENT
                else -> "Up to date" to NativeBottomSheet.BadgeTone.SUCCESS
            }
            val subText = buildString {
                append("Installed v").append(st.currentVersion)
                if (st.currentVersionCode > 0) {
                    append(" (build ").append(st.currentVersionCode).append(')')
                }
            }
            sheet.setHeader(
                title = "Software Update",
                subtitle = subText,
                trailingView = sheet.createBadge(badgeText, badgeTone),
            )

            val prevScrollY = sheet.bodyScrollView.scrollY
            sheet.clearBody()

            // 1. Hero status card
            val heroCard = sheet.createCard(elevated = false, accented = st.updateAvailable || phase == "ready")
            val headline = TextView(sheet.activity).apply {
                text = resolveHeadline(st)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            heroCard.addView(headline)

            val statusDetail = resolveStatusSubtitle(st)
            if (statusDetail.isNotEmpty()) {
                val subTv = TextView(sheet.activity).apply {
                    text = statusDetail
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                    setLineSpacing(0f, 1.25f)
                    setTextColor(p.textSecondary)
                }
                heroCard.addView(
                    subTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(4) },
                )
            }

            // Pill badges row
            val pillsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            if (latest != null && st.updateAvailable) {
                pillsRow.addView(
                    sheet.createBadge(
                        "v${st.currentVersion} \u2192 v${latest.version}",
                        NativeBottomSheet.BadgeTone.ACCENT,
                    ),
                )
            } else {
                pillsRow.addView(
                    sheet.createBadge(
                        "v${st.currentVersion}",
                        NativeBottomSheet.BadgeTone.NEUTRAL,
                    ),
                )
            }
            if (latest != null && latest.assetSize > 0L) {
                pillsRow.addView(
                    sheet.createBadge(formatByteSize(latest.assetSize), NativeBottomSheet.BadgeTone.NEUTRAL),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            if (latest != null && latest.prerelease) {
                pillsRow.addView(
                    sheet.createBadge("Pre-release", NativeBottomSheet.BadgeTone.WARNING),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            if (phase == "ready" && st.checksumVerified) {
                pillsRow.addView(
                    sheet.createBadge("SHA-256 Verified", NativeBottomSheet.BadgeTone.SUCCESS),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            heroCard.addView(
                pillsRow,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )

            // Download / verify progress bar
            if (phase == "downloading" || phase == "verifying") {
                val pct = if (phase == "verifying") 100 else st.progressPercent.coerceIn(0, 100)
                val bar = sheet.createProgressBar(pct, fillColor = p.progressFill, heightDp = 8)
                heroCard.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(8),
                    ).apply { topMargin = sheet.dp(12) },
                )
                val metaRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val leftMeta = TextView(sheet.activity).apply {
                    text = if (phase == "verifying") {
                        "Verifying SHA-256 digest & APK signature..."
                    } else {
                        val dl = formatByteSize(st.downloadedBytes)
                        val tot = formatByteSize(if (st.totalBytes > 0L) st.totalBytes else (latest?.assetSize ?: 0L))
                        if (dl.isNotEmpty() && tot.isNotEmpty()) "$dl / $tot" else dl.ifEmpty { "Downloading..." }
                    }
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(p.textMuted)
                }
                val rightMeta = TextView(sheet.activity).apply {
                    text = "$pct%"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.accent)
                }
                metaRow.addView(leftMeta, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                metaRow.addView(rightMeta)
                heroCard.addView(
                    metaRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            if (st.lastCheckAt.isNotEmpty()) {
                val checkedTv = TextView(sheet.activity).apply {
                    text = "Last checked: ${formatDisplayTimestamp(st.lastCheckAt)}"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(p.textMuted)
                }
                heroCard.addView(
                    checkedTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }
            sheet.addBodyView(heroCard)

            // 1b. Standalone Core & Web Bundle card (download/update core separately from APK)
            sheet.addBodyView(
                buildCoreBundleCard(),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )

            // 2. Permission warning or Error banner
            if (phase == "ready" && st.needsInstallPermission) {
                sheet.addBodyView(
                    sheet.createStatusBanner(
                        st.message.ifEmpty { "Enable 'Install unknown apps' for Paragrav, then tap Install Now again." },
                        NativeBottomSheet.BadgeTone.WARNING,
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            } else if (phase == "error" && (st.lastError.isNotEmpty() || st.message.isNotEmpty())) {
                sheet.addBodyView(
                    sheet.createStatusBanner(
                        st.lastError.ifEmpty { st.message },
                        NativeBottomSheet.BadgeTone.DANGER,
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }

            // 3. Release notes ("What's New")
            if (latest != null && latest.notes.isNotBlank()) {
                val notesKey = "${latest.version}::${latest.notes}"
                val notesCard = if (cachedNotesCard != null && lastRenderedNotesKey == notesKey) {
                    val existing = cachedNotesCard!!
                    (existing.parent as? ViewGroup)?.removeView(existing)
                    existing
                } else {
                    buildReleaseNotesCard(latest).also {
                        cachedNotesCard = it
                        lastRenderedNotesKey = notesKey
                    }
                }
                sheet.addBodyView(
                    notesCard,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(12) },
                )
            }

            // 4. Update channel & auto-check settings card
            sheet.addBodyView(
                sheet.createSectionLabel("Update Preferences"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(14) },
            )
            val prefsCard = sheet.createCard(elevated = false)
            suppressToggleCallbacks = true
            val autoRow = sheet.createToggleRow(
                title = "Auto-check on launch",
                subtitle = "Quietly check GitHub Releases for new Paragrav builds.",
                checked = st.autoCheck,
            ) { checked ->
                if (!suppressToggleCallbacks) {
                    val patch = JSONObject().put("autoCheck", checked).toString()
                    val next = AppUpdateManager.updatePreferences(appCtx, patch)
                    currentState = parseStateSnapshot(next)
                    render()
                }
            }
            val preRow = sheet.createToggleRow(
                title = "Include pre-releases",
                subtitle = "Check beta and release-candidate builds in addition to stable releases.",
                checked = st.includePrereleases,
            ) { checked ->
                if (!suppressToggleCallbacks) {
                    val patch = JSONObject().put("includePrereleases", checked).toString()
                    val next = AppUpdateManager.updatePreferences(appCtx, patch)
                    currentState = parseStateSnapshot(next)
                    render()
                }
            }
            suppressToggleCallbacks = false
            prefsCard.addView(autoRow)
            prefsCard.addView(
                sheet.createDivider(),
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, maxOf(1, sheet.dp(1))).apply {
                    topMargin = sheet.dp(6)
                    bottomMargin = sheet.dp(6)
                },
            )
            prefsCard.addView(preRow)
            sheet.addBodyView(prefsCard)

            // 5. Sticky footer actions
            renderFooter(st, phase, latest)

            if (prevScrollY > 0) {
                sheet.bodyScrollView.post {
                    sheet.bodyScrollView.scrollTo(0, prevScrollY)
                }
            }
        }

        private fun buildReleaseNotesCard(release: ParsedRelease): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = true)
            val headerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val labelTv = TextView(sheet.activity).apply {
                text = "What's New in ${release.tagName.ifEmpty { "v${release.version}" }}"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            headerRow.addView(labelTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (release.publishedAt.isNotEmpty()) {
                val dateTv = TextView(sheet.activity).apply {
                    text = formatDisplayTimestamp(release.publishedAt)
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                    setTextColor(p.textMuted)
                }
                headerRow.addView(dateTv)
            }
            card.addView(headerRow)
            card.addView(
                sheet.createDivider(),
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, maxOf(1, sheet.dp(1))).apply {
                    topMargin = sheet.dp(8)
                    bottomMargin = sheet.dp(8)
                },
            )

            val blocks = parseReleaseNotes(release.notes)
            for (i in blocks.indices) {
                val block = blocks[i]
                val tv = TextView(sheet.activity).apply {
                    when (block.kind) {
                        NoteKind.HEADING -> {
                            text = block.text
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                            typeface = Typeface.DEFAULT_BOLD
                            setTextColor(p.textPrimary)
                        }
                        NoteKind.BULLET -> {
                            text = "\u2022  ${block.text}"
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                            setTextColor(p.textSecondary)
                            setPadding(sheet.dp(4), 0, 0, 0)
                        }
                        NoteKind.ORDERED -> {
                            text = block.text
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                            setTextColor(p.textSecondary)
                            setPadding(sheet.dp(4), 0, 0, 0)
                        }
                        NoteKind.PARAGRAPH -> {
                            text = block.text
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                            setTextColor(p.textSecondary)
                        }
                    }
                    setLineSpacing(0f, 1.28f)
                }
                val linkUrl = block.linkUrl
                if (linkUrl != null) {
                    tv.setTextColor(p.accent)
                    tv.setOnClickListener {
                        UriDispatcher.open(host.activity, linkUrl)
                    }
                }
                card.addView(
                    tv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (i > 0) {
                            topMargin = sheet.dp(if (block.kind == NoteKind.HEADING) 8 else 4)
                        }
                    },
                )
            }
            return card
        }

        private fun buildCoreBundleCard(): LinearLayout {
            val p = sheet.palette
            val cs = currentCoreState
            val phase = cs.optString("state", "idle").lowercase(Locale.US)
            val installedVer = cs.optString("installedCoreVersion", "0.0.0")
            val isStandalone = cs.optBoolean("isStandaloneInstalled", false)
            val updateAvail = cs.optBoolean("updateAvailable", false)
            val restartReq = cs.optBoolean("restartRequired", false)
            val latest = cs.optJSONObject("latestBundle")
            val latestVer = latest?.optString("coreVersion", "").orEmpty()
            val latestSize = latest?.optLong("assetSize", 0L) ?: 0L
            val pct = cs.optInt("progressPercent", 0).coerceIn(0, 100)
            val msg = cs.optString("message", "").ifEmpty {
                cs.optString("lastError", "")
            }

            val card = sheet.createCard(elevated = false, accented = updateAvail || phase == "installed")
            val headerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = "Core & Web Bundle"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            val (badgeText, badgeTone) = when (phase) {
                "downloading" -> "$pct%" to NativeBottomSheet.BadgeTone.ACCENT
                "verifying", "installing" -> "Installing" to NativeBottomSheet.BadgeTone.ACCENT
                "installed" -> "Restart" to NativeBottomSheet.BadgeTone.SUCCESS
                "incompatible" -> "APK Update" to NativeBottomSheet.BadgeTone.WARNING
                "error" -> "Error" to NativeBottomSheet.BadgeTone.DANGER
                "checking" -> "Checking" to NativeBottomSheet.BadgeTone.ACCENT
                "available" -> "v$latestVer" to NativeBottomSheet.BadgeTone.ACCENT
                else -> (if (isStandalone) "Standalone" else "Bundled") to NativeBottomSheet.BadgeTone.NEUTRAL
            }
            headerRow.addView(titleTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            headerRow.addView(sheet.createBadge(badgeText, badgeTone))
            card.addView(headerRow)

            val metaTv = TextView(sheet.activity).apply {
                text = buildString {
                    append("Active core v").append(installedVer)
                    if (updateAvail && latestVer.isNotEmpty()) {
                        append(" \u2192 v").append(latestVer)
                    }
                    if (latestSize > 0L && updateAvail) {
                        append(" (").append(formatByteSize(latestSize)).append(')')
                    }
                    if (msg.isNotEmpty()) {
                        append('\n').append(msg)
                    }
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.2f)
                setLineSpacing(0f, 1.2f)
                setTextColor(if (phase == "error") p.danger else p.textSecondary)
            }
            card.addView(
                metaTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(4) },
            )

            if (phase == "downloading" || phase == "verifying" || phase == "installing") {
                val bar = sheet.createProgressBar(if (phase == "downloading") pct else 100, fillColor = p.progressFill, heightDp = 6)
                card.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(6),
                    ).apply { topMargin = sheet.dp(8) },
                )
            }

            val btnRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            when (phase) {
                "downloading" -> {
                    btnRow.addView(
                        sheet.createDangerButton("Cancel Core Download") {
                            currentCoreState = parseCoreStateJson(CoreUpdateManager.cancelCoreDownload(appCtx))
                            render()
                        },
                        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT),
                    )
                }
                "available" -> {
                    btnRow.addView(
                        sheet.createSecondaryButton("Download Core v$latestVer") {
                            currentCoreState = parseCoreStateJson(CoreUpdateManager.startCoreDownloadAsync(appCtx))
                            render()
                        },
                        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT),
                    )
                }
                "verifying", "installing", "checking" -> {
                    val busyBtn = sheet.createSecondaryButton(
                        when (phase) {
                            "checking" -> "Checking core bundle..."
                            "verifying" -> "Verifying SHA-256..."
                            else -> "Installing core..."
                        },
                    ) {}.apply {
                        isEnabled = false
                        alpha = 0.65f
                    }
                    btnRow.addView(
                        busyBtn,
                        LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT),
                    )
                }
                else -> {
                    if (restartReq) {
                        btnRow.addView(
                            sheet.createPrimaryButton("Restart now") {
                                sheet.dismiss(animated = true)
                                CoreRuntimeState.markCoreRestarting()
                                CoreServiceLauncher.stop(appCtx)
                                CoreServiceLauncher.start(appCtx)
                                MainActivity.notifyCoreRestarting()
                            },
                            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT),
                        )
                    } else {
                        btnRow.addView(
                            sheet.createSecondaryButton("Check Core Update") {
                                currentCoreState = parseCoreStateJson(CoreUpdateManager.checkForCoreUpdatesAsync(appCtx, force = true))
                                render()
                            },
                            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT),
                        )
                    }
                }
            }
            card.addView(
                btnRow,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            return card
        }

        private fun parseCoreStateJson(raw: String): JSONObject {
            return try {
                JSONObject(raw)
            } catch (_: Exception) {
                JSONObject()
            }
        }

        private fun renderFooter(st: ParsedUpdateState, phase: String, latest: ParsedRelease?) {
            sheet.clearFooter()
            val releaseUrl = latest?.releaseUrl?.ifEmpty { AppUpdateManager.RELEASES_PAGE_URL }
                ?: AppUpdateManager.RELEASES_PAGE_URL
            val hasApk = latest != null && latest.assetUrl.isNotEmpty()

            when (phase) {
                "downloading" -> {
                    val bgBtn = sheet.createPrimaryButton("Continue in Background") {
                        sheet.dismiss(animated = true)
                    }
                    val cancelBtn = sheet.createDangerButton("Cancel Download") {
                        val snap = AppUpdateManager.cancelDownload(appCtx)
                        currentState = parseStateSnapshot(snap)
                        render()
                    }
                    sheet.setFooterViews(bgBtn, cancelBtn)
                }
                "verifying" -> {
                    val verifyingBtn = sheet.createPrimaryButton("Verifying SHA-256...") {}.apply {
                        isEnabled = false
                        alpha = 0.65f
                    }
                    val hideBtn = sheet.createSecondaryButton("Hide") {
                        sheet.dismiss(animated = true)
                    }
                    sheet.setFooterViews(verifyingBtn, hideBtn)
                }
                "ready" -> {
                    val installBtn = sheet.createPrimaryButton("Install Now") {
                        val snap = AppUpdateManager.installReadyUpdate(appCtx)
                        currentState = parseStateSnapshot(snap)
                        render()
                    }
                    val laterBtn = sheet.createSecondaryButton("Later") {
                        sheet.dismiss(animated = true)
                    }
                    sheet.setFooterViews(installBtn, laterBtn)
                }
                "checking" -> {
                    val checkingBtn = sheet.createPrimaryButton("Checking GitHub Releases...") {}.apply {
                        isEnabled = false
                        alpha = 0.65f
                    }
                    sheet.setFooterViews(checkingBtn)
                }
                "available" -> {
                    val primary = if (hasApk) {
                        sheet.createPrimaryButton("Download v${latest.version}") {
                            val snap = AppUpdateManager.startDownloadAsync(appCtx)
                            currentState = parseStateSnapshot(snap)
                            render()
                        }
                    } else {
                        sheet.createPrimaryButton("Open GitHub Releases") {
                            UriDispatcher.open(host.activity, releaseUrl)
                            sheet.dismiss(animated = true)
                        }
                    }
                    val secondaryRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val laterBtn = sheet.createSecondaryButton("Remind Me Later") {
                        sheet.dismiss(animated = true)
                    }
                    val githubBtn = sheet.createSecondaryButton("GitHub Releases") {
                        UriDispatcher.open(host.activity, releaseUrl)
                    }
                    secondaryRow.addView(laterBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                    secondaryRow.addView(
                        githubBtn,
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginStart = sheet.dp(8)
                        },
                    )
                    sheet.setFooterViews(primary, secondaryRow)
                }
                else -> {
                    val primary = if (phase == "error" && st.updateAvailable && hasApk) {
                        sheet.createPrimaryButton("Try Again") {
                            val snap = AppUpdateManager.startDownloadAsync(appCtx)
                            currentState = parseStateSnapshot(snap)
                            render()
                        }
                    } else {
                        sheet.createPrimaryButton("Check for Updates") {
                            val snap = AppUpdateManager.checkForUpdatesAsync(appCtx, force = true)
                            currentState = parseStateSnapshot(snap)
                            render()
                        }
                    }
                    val secondaryRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val githubBtn = sheet.createSecondaryButton("GitHub Releases") {
                        UriDispatcher.open(host.activity, releaseUrl)
                    }
                    val closeBtn = sheet.createSecondaryButton("Close") {
                        sheet.dismiss(animated = true)
                    }
                    secondaryRow.addView(githubBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                    secondaryRow.addView(
                        closeBtn,
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginStart = sheet.dp(8)
                        },
                    )
                    sheet.setFooterViews(primary, secondaryRow)
                }
            }
        }
    }

    // -------------------------------------------------------------------------
    // Pure-JVM Parsing & Formatting Helpers
    // -------------------------------------------------------------------------

    @JvmStatic
    fun parseStateSnapshot(rawJson: String?): ParsedUpdateState {
        if (rawJson.isNullOrBlank()) return ParsedUpdateState()
        return try {
            val obj = JSONObject(rawJson)
            val relObj = obj.optJSONObject("latestRelease")
            val release = if (relObj != null) {
                ParsedRelease(
                    tagName = relObj.optString("tagName", ""),
                    version = relObj.optString("version", ""),
                    name = relObj.optString("name", ""),
                    notes = relObj.optString("notes", ""),
                    releaseUrl = relObj.optString("releaseUrl", ""),
                    publishedAt = relObj.optString("publishedAt", ""),
                    prerelease = relObj.optBoolean("prerelease", false),
                    assetName = relObj.optString("assetName", ""),
                    assetUrl = relObj.optString("assetUrl", ""),
                    assetSize = relObj.optLong("assetSize", 0L).coerceAtLeast(0L),
                    assetSha256 = relObj.optString("assetSha256", ""),
                )
            } else {
                null
            }
            ParsedUpdateState(
                ok = obj.optBoolean("ok", true),
                currentVersion = obj.optString("currentVersion", "0.0.0"),
                currentVersionCode = obj.optInt("currentVersionCode", 0),
                state = obj.optString("state", "idle"),
                checking = obj.optBoolean("checking", false),
                updateAvailable = obj.optBoolean("updateAvailable", false),
                autoCheck = obj.optBoolean("autoCheck", true),
                includePrereleases = obj.optBoolean("includePrereleases", false),
                lastCheckAt = obj.optString("lastCheckAt", ""),
                progressPercent = obj.optInt("progressPercent", 0).coerceIn(0, 100),
                downloadedBytes = obj.optLong("downloadedBytes", 0L).coerceAtLeast(0L),
                totalBytes = obj.optLong("totalBytes", 0L).coerceAtLeast(0L),
                checksumVerified = obj.optBoolean("checksumVerified", false),
                needsInstallPermission = obj.optBoolean("needsInstallPermission", false),
                message = obj.optString("message", ""),
                lastError = obj.optString("lastError", ""),
                latestRelease = release,
            )
        } catch (_: Throwable) {
            ParsedUpdateState(ok = false, lastError = "Unable to parse updater status")
        }
    }

    @JvmStatic
    fun resolveHeadline(st: ParsedUpdateState): String {
        val ver = st.latestRelease?.version.orEmpty()
        return when (st.state.lowercase(Locale.US)) {
            "checking" -> "Checking GitHub Releases..."
            "downloading" -> if (ver.isNotEmpty()) "Downloading Paragrav v$ver" else "Downloading Update"
            "verifying" -> if (ver.isNotEmpty()) "Verifying Paragrav v$ver" else "Verifying Update"
            "ready" -> if (ver.isNotEmpty()) "Paragrav v$ver Ready to Install" else "Update Ready to Install"
            "available" -> if (ver.isNotEmpty()) "Paragrav v$ver Available" else "Update Available"
            "error" -> "Update Check / Download Issue"
            "up-to-date" -> "Paragrav is Up to Date"
            else -> "Paragrav v${st.currentVersion}"
        }
    }

    @JvmStatic
    fun resolveStatusSubtitle(st: ParsedUpdateState): String {
        if (st.message.isNotBlank()) return st.message.trim()
        return when (st.state.lowercase(Locale.US)) {
            "up-to-date" -> "You are running the latest available build."
            "available" -> "Verified ARM64 release available directly from Comzvy/Paragrav."
            else -> "Check GitHub Releases for new Paragrav improvements and security fixes."
        }
    }

    @JvmStatic
    fun formatByteSize(bytes: Long): String {
        if (bytes <= 0L) return ""
        val kb = 1024.0
        val mb = kb * 1024.0
        val gb = mb * 1024.0
        return when {
            bytes >= gb -> String.format(Locale.US, "%.2f GB", bytes / gb)
            bytes >= mb -> String.format(Locale.US, "%.1f MB", bytes / mb)
            bytes >= kb -> String.format(Locale.US, "%.0f KB", bytes / kb)
            else -> "$bytes B"
        }
    }

    @JvmStatic
    fun formatDisplayTimestamp(isoUtc: String?): String {
        val s = isoUtc?.trim().orEmpty()
        if (s.isEmpty()) return ""
        return s.replace('T', ' ').removeSuffix("Z") + if (s.endsWith("Z")) " UTC" else ""
    }

    private val ORDERED_LIST_REGEX = Regex("^\\d+\\.\\s+(.+)$")
    private val MARKDOWN_LINK_REGEX = Regex("\\[([^\\]]+)]\\(([^)]+)\\)")

    @JvmStatic
    fun isSafeHttpsReleaseLink(rawUrl: String?): Boolean {
        if (rawUrl.isNullOrBlank()) return false
        val trimmed = rawUrl.trim()
        if (!trimmed.startsWith("https://", ignoreCase = true)) return false
        for (i in trimmed.indices) {
            val c = trimmed[i].code
            if (c <= 0x20 || c == 0x7f) return false
        }
        return true
    }

    /**
     * Converts GitHub Release Markdown into clean, XSS-free native text lines
     * suitable for Android [TextView] rendering, preserving headings, bulleted
     * and numbered lists, and safe `https://` release links.
     */
    @JvmStatic
    fun parseReleaseNotes(markdown: String?): List<NoteLine> {
        if (markdown.isNullOrBlank()) return emptyList()
        val lines = markdown.replace("\r\n", "\n").replace('\r', '\n').split('\n')
        val out = ArrayList<NoteLine>(lines.size)
        for (raw in lines) {
            val trimmed = raw.trim()
            if (trimmed.isEmpty()) continue
            if (trimmed == "---" || trimmed == "***" || trimmed == "___") continue
            val firstSafeLink = extractFirstSafeHttpsLink(trimmed)
            when {
                trimmed.startsWith("#") -> {
                    val title = stripInlineMarkdown(trimmed.trimStart('#').trim())
                    if (title.isNotEmpty()) out.add(NoteLine(NoteKind.HEADING, title, firstSafeLink))
                }
                trimmed.startsWith("- ") || trimmed.startsWith("* ") || trimmed.startsWith("+ ") -> {
                    val body = stripInlineMarkdown(trimmed.substring(2).trim())
                    if (body.isNotEmpty()) out.add(NoteLine(NoteKind.BULLET, body, firstSafeLink))
                }
                ORDERED_LIST_REGEX.matches(trimmed) -> {
                    val cleaned = stripInlineMarkdown(trimmed)
                    if (cleaned.isNotEmpty()) out.add(NoteLine(NoteKind.ORDERED, cleaned, firstSafeLink))
                }
                else -> {
                    val cleaned = stripInlineMarkdown(trimmed)
                    if (cleaned.isNotEmpty()) out.add(NoteLine(NoteKind.PARAGRAPH, cleaned, firstSafeLink))
                }
            }
        }
        return out
    }

    private fun extractFirstSafeHttpsLink(input: String): String? {
        val m = MARKDOWN_LINK_REGEX.find(input) ?: return null
        val href = m.groupValues.getOrNull(2)?.trim()
        return if (isSafeHttpsReleaseLink(href)) href else null
    }

    private fun stripInlineMarkdown(input: String): String {
        var s = input
        // Replace [label](https://...) with label
        s = MARKDOWN_LINK_REGEX.replace(s, "$1")
        // Strip bold/italic/code delimiters while keeping inner text readable
        s = s.replace("**", "").replace("__", "").replace("`", "")
        return s.trim()
    }
}
