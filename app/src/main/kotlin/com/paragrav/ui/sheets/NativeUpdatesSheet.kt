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
import java.text.SimpleDateFormat
import java.util.Locale
import java.util.TimeZone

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
        private var notesExpanded: Boolean = false
        private var notesExpandedKey: String = ""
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
            val cs = currentCoreState
            val corePhase = cs.optString("state", "idle").lowercase(Locale.US)
            val coreUpdateAvail = cs.optBoolean("updateAvailable", false)

            val (badgeText, badgeTone) = when {
                phase == "downloading" -> "${st.progressPercent.coerceIn(0, 100)}%" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "verifying" -> "Verifying" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "ready" -> "Ready" to NativeBottomSheet.BadgeTone.SUCCESS
                phase == "error" -> "Error" to NativeBottomSheet.BadgeTone.DANGER
                st.checking || phase == "checking" -> "Checking..." to NativeBottomSheet.BadgeTone.ACCENT
                st.updateAvailable && latest != null -> "v${latest.version}" to NativeBottomSheet.BadgeTone.ACCENT
                else -> "Up to date" to NativeBottomSheet.BadgeTone.SUCCESS
            }
            val subText = if (st.lastCheckAt.isBlank()) {
                "Not checked yet"
            } else {
                "Checked ${formatRelativeTimestamp(st.lastCheckAt, System.currentTimeMillis())}"
            }
            sheet.setHeader(
                title = "Updates",
                subtitle = subText,
                trailingView = sheet.createBadge(badgeText, badgeTone),
            )

            val prevScrollY = sheet.bodyScrollView.scrollY
            sheet.clearBody()

            // 1. Single combined card: Paragrav + Core & Web
            val combinedCard = sheet.createCard(
                elevated = false,
                accented = st.updateAvailable || phase == "ready" || coreUpdateAvail || corePhase == "installed",
            )
            populateParagravRow(combinedCard, st, phase, latest)
            combinedCard.addView(
                sheet.createDivider(),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    maxOf(1, sheet.dp(1)),
                ).apply {
                    topMargin = sheet.dp(12)
                    bottomMargin = sheet.dp(12)
                },
            )
            populateCoreRow(combinedCard, cs, corePhase, coreUpdateAvail)
            sheet.addBodyView(combinedCard)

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

            // 3. Release notes ("What's New") — only when there is an active update phase
            val showNotes = latest != null &&
                latest.notes.isNotBlank() &&
                (phase == "available" || phase == "downloading" || phase == "verifying" || phase == "ready")
            if (showNotes && latest != null) {
                val baseNotesKey = "${latest.version}::${latest.notes}"
                if (notesExpandedKey != baseNotesKey) {
                    notesExpandedKey = baseNotesKey
                    notesExpanded = false
                }
                val renderKey = "$baseNotesKey::$notesExpanded"
                val notesCard = if (cachedNotesCard != null && lastRenderedNotesKey == renderKey) {
                    val existing = cachedNotesCard!!
                    (existing.parent as? ViewGroup)?.removeView(existing)
                    existing
                } else {
                    buildReleaseNotesCard(latest, expanded = notesExpanded).also {
                        cachedNotesCard = it
                        lastRenderedNotesKey = renderKey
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

            // 4. Sticky footer actions
            renderFooter(st, phase, latest)

            if (prevScrollY > 0) {
                sheet.bodyScrollView.post {
                    sheet.bodyScrollView.scrollTo(0, prevScrollY)
                }
            }
        }

        private fun populateParagravRow(
            container: LinearLayout,
            st: ParsedUpdateState,
            phase: String,
            latest: ParsedRelease?,
        ) {
            val p = sheet.palette
            val headerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = "Paragrav"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            val (rowBadgeText, rowBadgeTone) = when {
                phase == "downloading" -> "${st.progressPercent.coerceIn(0, 100)}%" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "verifying" -> "Verifying" to NativeBottomSheet.BadgeTone.ACCENT
                phase == "ready" -> "Ready" to NativeBottomSheet.BadgeTone.SUCCESS
                phase == "error" -> "Error" to NativeBottomSheet.BadgeTone.DANGER
                st.checking || phase == "checking" -> "Checking..." to NativeBottomSheet.BadgeTone.ACCENT
                st.updateAvailable && latest != null -> "Available" to NativeBottomSheet.BadgeTone.ACCENT
                else -> "Up to date" to NativeBottomSheet.BadgeTone.SUCCESS
            }
            headerRow.addView(titleTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            headerRow.addView(sheet.createBadge(rowBadgeText, rowBadgeTone))
            container.addView(headerRow)

            val versionText = if (st.updateAvailable && latest != null) {
                "v${st.currentVersion} \u2192 v${latest.version}"
            } else {
                buildString {
                    append("v").append(st.currentVersion)
                    if (st.currentVersionCode > 0) {
                        append(" \u00b7 build ").append(st.currentVersionCode)
                    }
                }
            }
            val verTv = TextView(sheet.activity).apply {
                text = versionText
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.8f)
                setTextColor(if (st.updateAvailable && latest != null) p.accent else p.textPrimary)
            }
            container.addView(
                verTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(3) },
            )

            // Subtitle / compact chips (size, Pre-release only when latest.prerelease == true, SHA-256 Verified)
            val pillsRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            var pillCount = 0
            fun addPill(label: String, tone: NativeBottomSheet.BadgeTone) {
                val lp = LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply {
                    if (pillCount > 0) marginStart = sheet.dp(6)
                }
                pillsRow.addView(sheet.createBadge(label, tone), lp)
                pillCount++
            }
            if (latest != null && latest.assetSize > 0L) {
                addPill(formatByteSize(latest.assetSize), NativeBottomSheet.BadgeTone.NEUTRAL)
            }
            if (latest != null && latest.prerelease) {
                addPill("Pre-release", NativeBottomSheet.BadgeTone.WARNING)
            }
            if (phase == "ready" && st.checksumVerified) {
                addPill("SHA-256 Verified", NativeBottomSheet.BadgeTone.SUCCESS)
            }
            if (pillCount > 0) {
                container.addView(
                    pillsRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            } else {
                val metaSub = TextView(sheet.activity).apply {
                    text = "Android ARM64"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(p.textMuted)
                }
                container.addView(
                    metaSub,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(2) },
                )
            }

            // Download / verify progress bar
            if (phase == "downloading" || phase == "verifying") {
                val pct = if (phase == "verifying") 100 else st.progressPercent.coerceIn(0, 100)
                val bar = sheet.createProgressBar(
                    pct,
                    fillColor = p.progressFill,
                    heightDp = 6,
                    label = "App update $phase",
                )
                container.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(6),
                    ).apply { topMargin = sheet.dp(10) },
                )
                val metaRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val leftMeta = TextView(sheet.activity).apply {
                    text = if (phase == "verifying") {
                        "Verifying SHA-256 and APK signature\u2026"
                    } else {
                        val dl = formatByteSize(st.downloadedBytes)
                        val tot = formatByteSize(if (st.totalBytes > 0L) st.totalBytes else (latest?.assetSize ?: 0L))
                        if (dl.isNotEmpty() && tot.isNotEmpty()) "$dl / $tot" else dl.ifEmpty { "Downloading\u2026" }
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
                container.addView(
                    metaRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }
        }

        private fun buildReleaseNotesCard(release: ParsedRelease, expanded: Boolean): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = true)
            val displayVersion = release.version.ifEmpty { release.tagName.removePrefix("v") }
            val headerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val labelTv = TextView(sheet.activity).apply {
                text = "What's New in v$displayVersion"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            headerRow.addView(labelTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            card.addView(headerRow)
            card.addView(
                sheet.createDivider(),
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, maxOf(1, sheet.dp(1))).apply {
                    topMargin = sheet.dp(8)
                    bottomMargin = sheet.dp(8)
                },
            )

            val allBlocks = parseReleaseNotes(release.notes)
            val bulletBlocks = allBlocks.filter { it.kind == NoteKind.BULLET }
            val previewSource = if (bulletBlocks.isNotEmpty()) bulletBlocks else allBlocks
            val previewBlocks = previewSource.take(3)
            val blocksToShow = if (expanded) allBlocks else previewBlocks
            val canToggleExpand = expanded || allBlocks.size > previewBlocks.size

            for (i in blocksToShow.indices) {
                val block = blocksToShow[i]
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
                    if (!expanded) {
                        maxLines = 2
                        ellipsize = TextUtils.TruncateAt.END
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

            if (canToggleExpand) {
                val toggleTv = TextView(sheet.activity).apply {
                    text = if (expanded) "See less" else "See more"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.accent)
                    setPadding(0, sheet.dp(6), sheet.dp(8), sheet.dp(2))
                    setOnClickListener {
                        notesExpanded = !notesExpanded
                        render()
                    }
                }
                card.addView(
                    toggleTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(4) },
                )
            }
            return card
        }

        private fun populateCoreRow(
            container: LinearLayout,
            cs: JSONObject,
            phase: String,
            updateAvail: Boolean,
        ) {
            val p = sheet.palette
            val installedVer = cs.optString("installedCoreVersion", "0.0.0")
            val isStandalone = cs.optBoolean("isStandaloneInstalled", false)
            val restartReq = cs.optBoolean("restartRequired", false)
            val latest = cs.optJSONObject("latestBundle")
            val latestVer = latest?.optString("coreVersion", "").orEmpty()
            val latestSize = latest?.optLong("assetSize", 0L) ?: 0L
            val pct = cs.optInt("progressPercent", 0).coerceIn(0, 100)
            val msg = cs.optString("message", "").ifEmpty {
                cs.optString("lastError", "")
            }

            val headerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = "Core & Web"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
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
            container.addView(headerRow)

            val versionLine = buildString {
                append("v").append(installedVer)
                if (updateAvail && latestVer.isNotEmpty()) {
                    append(" \u2192 v").append(latestVer)
                }
                if (latestSize > 0L && updateAvail) {
                    append(" (").append(formatByteSize(latestSize)).append(')')
                }
            }
            val verTv = TextView(sheet.activity).apply {
                text = versionLine
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.8f)
                setTextColor(p.textPrimary)
            }
            container.addView(
                verTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(3) },
            )

            val subLabel = when (phase) {
                "checking" -> "Checking core bundle\u2026"
                "verifying" -> "Verifying SHA-256\u2026"
                "installing" -> "Installing core\u2026"
                "error", "incompatible" -> msg.ifEmpty { "Core bundle issue" }
                "installed" -> if (restartReq) msg.ifEmpty { "Restart required to activate new core." } else msg.ifEmpty { "Core updated." }
                "available" -> msg.ifEmpty { "Core update ready to download." }
                "downloading" -> msg.ifEmpty { "Downloading core bundle\u2026" }
                else -> if (isStandalone) "Standalone package" else "Bundled package"
            }
            val subTv = TextView(sheet.activity).apply {
                text = subLabel
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setLineSpacing(0f, 1.2f)
                setTextColor(if (phase == "error") p.danger else p.textMuted)
            }
            container.addView(
                subTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(2) },
            )

            if (phase == "downloading" || phase == "verifying" || phase == "installing") {
                val bar = sheet.createProgressBar(
                    if (phase == "downloading") pct else 100,
                    fillColor = p.progressFill,
                    heightDp = 6,
                    label = "Core update $phase",
                )
                container.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(6),
                    ).apply { topMargin = sheet.dp(8) },
                )
            }

            // Show an action button only when Core requires action (never on idle / checking / verifying / installing)
            val actionBtn: View? = when {
                phase == "downloading" -> sheet.createDangerButton("Cancel Core Download") {
                    currentCoreState = parseCoreStateJson(CoreUpdateManager.cancelCoreDownload(appCtx))
                    render()
                }
                phase == "available" -> sheet.createSecondaryButton("Download Core v$latestVer") {
                    currentCoreState = parseCoreStateJson(CoreUpdateManager.startCoreDownloadAsync(appCtx))
                    render()
                }
                phase == "installed" && restartReq -> sheet.createPrimaryButton("Restart now") {
                    sheet.dismiss(animated = true)
                    CoreRuntimeState.markCoreRestarting()
                    CoreServiceLauncher.stop(appCtx)
                    CoreServiceLauncher.start(appCtx)
                    MainActivity.notifyCoreRestarting()
                }
                else -> null
            }
            if (actionBtn != null) {
                container.addView(
                    actionBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }
        }

        private fun triggerCheckBoth() {
            val snap = AppUpdateManager.checkForUpdatesAsync(appCtx, force = true)
            currentState = parseStateSnapshot(snap)
            try {
                currentCoreState = parseCoreStateJson(CoreUpdateManager.checkForCoreUpdatesAsync(appCtx, force = true))
            } catch (_: Throwable) {
                // Keep app check result visible if core check fails to start.
            }
            render()
        }

        private fun createCenteredTextLink(label: String, color: Int, onClick: () -> Unit): TextView =
            TextView(sheet.activity).apply {
                text = label
                gravity = Gravity.CENTER
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(color)
                val padV = sheet.dp(10)
                setPadding(sheet.dp(16), padV, sheet.dp(16), padV)
                minHeight = sheet.dp(40)
                isClickable = true
                isFocusable = true
                setOnClickListener { onClick() }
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
            val p = sheet.palette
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
                    val checkingBtn = sheet.createPrimaryButton("Checking...") {}.apply {
                        isEnabled = false
                        alpha = 0.65f
                    }
                    sheet.setFooterViews(checkingBtn)
                }
                "available" -> {
                    val primary = if (hasApk) {
                        val dlSize = formatByteSize(latest.assetSize)
                        val dlLabel = if (dlSize.isNotEmpty()) "Download $dlSize" else "Download v${latest.version}"
                        sheet.createPrimaryButton(dlLabel) {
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
                    val checkBtn = sheet.createSecondaryButton("Check for Updates") {
                        triggerCheckBoth()
                    }
                    val laterLink = createCenteredTextLink("Later", p.textMuted) {
                        sheet.dismiss(animated = true)
                    }
                    sheet.setFooterViews(primary, checkBtn, laterLink)
                }
                else -> {
                    if (phase == "error" && st.updateAvailable && hasApk) {
                        val retryBtn = sheet.createPrimaryButton("Try Again") {
                            val snap = AppUpdateManager.startDownloadAsync(appCtx)
                            currentState = parseStateSnapshot(snap)
                            render()
                        }
                        val checkBtn = sheet.createSecondaryButton("Check for Updates") {
                            triggerCheckBoth()
                        }
                        sheet.setFooterViews(retryBtn, checkBtn)
                    } else {
                        val checkBtn = sheet.createPrimaryButton("Check for Updates") {
                            triggerCheckBoth()
                        }
                        val githubLink = createCenteredTextLink("GitHub", p.accent) {
                            UriDispatcher.open(host.activity, releaseUrl)
                        }
                        sheet.setFooterViews(checkBtn, githubLink)
                    }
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

    private val ISO_FRACTION_REGEX = Regex("\\.(\\d+)")
    private val ISO_TZ_OFFSET_REGEX = Regex("([+-])(\\d{2}):(\\d{2})$")

    @JvmStatic
    fun formatRelativeTimestamp(isoUtc: String?, nowMs: Long): String {
        val raw = isoUtc?.trim().orEmpty()
        if (raw.isEmpty()) return ""
        return try {
            val parsedMs = parseIsoUtcMillis(raw) ?: return formatDisplayTimestamp(raw)
            val diffSec = maxOf(0L, (nowMs - parsedMs) / 1000L)
            when {
                diffSec < 45L -> "Just now"
                diffSec < 60L * 60L -> {
                    val mins = maxOf(1L, diffSec / 60L)
                    if (mins == 1L) "1 minute ago" else "$mins minutes ago"
                }
                diffSec < 36L * 60L * 60L -> {
                    val hours = maxOf(1L, diffSec / 3600L)
                    if (hours == 1L) "1 hour ago" else "$hours hours ago"
                }
                else -> formatDisplayTimestamp(raw)
            }
        } catch (_: Throwable) {
            formatDisplayTimestamp(raw)
        }
    }

    private fun parseIsoUtcMillis(iso: String): Long? {
        val normalized = ISO_FRACTION_REGEX.replace(iso) { m ->
            val digits = m.groupValues[1]
            "." + digits.padEnd(3, '0').take(3)
        }
        val patterns = listOf(
            "yyyy-MM-dd'T'HH:mm:ss.SSS'Z'",
            "yyyy-MM-dd'T'HH:mm:ss'Z'",
        )
        for (pattern in patterns) {
            try {
                val fmt = SimpleDateFormat(pattern, Locale.US).apply {
                    isLenient = false
                    timeZone = TimeZone.getTimeZone("UTC")
                }
                val parsed = fmt.parse(normalized)
                if (parsed != null) return parsed.time
            } catch (_: Throwable) {
            }
        }
        val tzNormalized = ISO_TZ_OFFSET_REGEX.replace(normalized) { m ->
            "${m.groupValues[1]}${m.groupValues[2]}${m.groupValues[3]}"
        }
        val tzPatterns = listOf(
            "yyyy-MM-dd'T'HH:mm:ss.SSSZ",
            "yyyy-MM-dd'T'HH:mm:ssZ",
        )
        for (pattern in tzPatterns) {
            try {
                val fmt = SimpleDateFormat(pattern, Locale.US).apply {
                    isLenient = false
                    timeZone = TimeZone.getTimeZone("UTC")
                }
                val parsed = fmt.parse(tzNormalized)
                if (parsed != null) return parsed.time
            } catch (_: Throwable) {
            }
        }
        return null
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
