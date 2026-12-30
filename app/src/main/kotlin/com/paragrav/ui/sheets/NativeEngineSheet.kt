package com.paragrav.ui.sheets

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.InsetDrawable
import android.graphics.drawable.RippleDrawable
import android.text.InputType
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodeElfProbe
import com.paragrav.engine.opencode.OpenCodeInstaller
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.engine.opencode.OpenCodeSupervisor
import com.paragrav.ui.MainActivity
import org.json.JSONObject
import kotlin.math.max

/**
 * Native Android bottom sheet for switching between Antigravity and OpenCode
 * engines using the Clean Grouped List (Concept A) layout.
 */
object NativeEngineSheet {

    private fun formatBytes(bytes: Long): String {
        if (bytes <= 0L) return ""
        if (bytes < 1024L) return "$bytes B"
        val kb = bytes / 1024.0
        if (kb < 1024.0) return String.format(java.util.Locale.US, "%.1f KB", kb)
        return String.format(java.util.Locale.US, "%.1f MB", kb / 1024.0)
    }

    private fun formatRelativeSync(epochMs: Long): String {
        if (epochMs <= 0L) return "Not synced yet"
        val diff = (System.currentTimeMillis() - epochMs).coerceAtLeast(0L)
        val sec = diff / 1000L
        if (sec < 45L) return "Synced just now"
        val min = sec / 60L
        if (min < 60L) return "Synced ${max(1L, min)}m ago"
        val hr = min / 60L
        if (hr < 24L) return "Synced ${hr}h ago"
        val day = hr / 24L
        return "Synced ${day}d ago"
    }

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val activity: Activity = host.activity
        val ctx = activity.applicationContext ?: activity
        val palette = host.resolvePalette()
        val sheet = NativeBottomSheet(activity, palette)

        var advancedOpen = false
        var diagOpen = false
        var confirmUninstall = false
        var diagData: JSONObject? = null
        var feedbackMsg = ""
        var feedbackTone = NativeBottomSheet.BadgeTone.ACCENT
        var customUrlDraft = ""
        var shaDraft = ""

        lateinit var render: () -> Unit

        fun buildDiagnosticsJson(): JSONObject {
            val active = OpenCodePrefs.getActiveEngine(ctx)
            val probe = OpenCodeInstaller.probeInstalledBinary(ctx)
            val installed = OpenCodeInstaller.isBinaryInstalled(ctx)
            val incompatible = probe?.kind == OpenCodeElfProbe.ElfKind.MUSL || probe?.kind == OpenCodeElfProbe.ElfKind.INVALID
            val version = OpenCodePrefs.getInstalledVersion(ctx)
            val kind = probe?.kind?.name ?: OpenCodePrefs.getInstalledElfKind(ctx)
            val sha = OpenCodePrefs.getInstalledSha256(ctx)
            val binPath = OpenCodeInstaller.resolveBinaryFile(ctx)?.absolutePath.orEmpty()
            val logFile = try {
                OpenCodeSupervisor.resolveLogFile(ctx)
            } catch (_: Throwable) {
                null
            }
            val logTail = try {
                OpenCodeSupervisor.readLogTail(ctx, 32768)
            } catch (_: Throwable) {
                ""
            }
            return JSONObject().apply {
                put("activeEngine", active)
                put("isRunning", EngineManager.isOpenCodeRunning())
                put("proxyPort", EngineManager.getProxyPort())
                put("openCodePort", EngineManager.getOpenCodePort())
                put("installed", installed)
                put("incompatible", incompatible)
                put("version", version)
                put("elfKind", kind)
                put("sha256", sha)
                put("binarySizeBytes", OpenCodeInstaller.getBinarySizeBytes(ctx))
                put("binaryPath", binPath)
                put("activeWorkspace", OpenCodePrefs.getActiveWorkspace(ctx))
                put("lastSyncAt", OpenCodePrefs.getLastSyncAt(ctx))
                put("logPath", logFile?.absolutePath.orEmpty())
                put("logTail", logTail)
            }
        }

        val listener = OpenCodeInstaller.Listener { st ->
            sheet.postOnUi {
                if (st.state == "error" && st.lastError.isNotEmpty()) {
                    feedbackMsg = st.lastError
                    feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                } else if (st.state == "installed") {
                    feedbackMsg = st.message.ifEmpty { "OpenCode binary ready." }
                    feedbackTone = NativeBottomSheet.BadgeTone.SUCCESS
                } else if (st.state == "update_available" || st.state == "up_to_date") {
                    feedbackMsg = st.message
                    feedbackTone = if (st.updateAvailable) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.SUCCESS
                } else if (st.state == "idle" && st.message == "OpenCode binary removed.") {
                    feedbackMsg = st.message
                    feedbackTone = NativeBottomSheet.BadgeTone.ACCENT
                }
                render()
                if (st.state == "installed" && OpenCodePrefs.getActiveEngine(ctx) == OpenCodePrefs.ENGINE_OPENCODE) {
                    host.notifyStateChanged("engine", st.toString())
                }
            }
        }
        OpenCodeInstaller.addListener(listener)
        sheet.addOnDismissListener {
            OpenCodeInstaller.removeListener(listener)
        }

        fun makeGroupDivider(topMarginDp: Int = 0, bottomMarginDp: Int = 0): LinearLayout {
            val div = sheet.createDivider()
            return LinearLayout(activity).apply {
                orientation = LinearLayout.VERTICAL
                addView(
                    div,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        max(1, sheet.dp(1))
                    )
                )
                setPadding(0, sheet.dp(topMarginDp), 0, sheet.dp(bottomMarginDp))
            }
        }

        fun makeRadioRow(
            title: String,
            subtitle: String,
            selected: Boolean,
            iconGlyph: String,
            trailingView: View,
            onClick: (() -> Unit)? = null
        ): LinearLayout {
            val p = sheet.palette
            val row = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                minimumHeight = sheet.dp(64)
                setPadding(sheet.dp(14), sheet.dp(12), sheet.dp(14), sheet.dp(12))
                if (selected) {
                    background = GradientDrawable().apply {
                        setColor(p.accentSubtleBg)
                    }
                }
                if (onClick != null) {
                    isClickable = true
                    isFocusable = true
                    setOnClickListener { onClick() }
                }
            }
            // Radio ring
            val ring = View(activity).apply {
                background = GradientDrawable().apply {
                    shape = GradientDrawable.OVAL
                    if (selected) {
                        setColor(p.accent)
                    } else {
                        setColor(0x00000000)
                        setStroke(max(1, sheet.dp(2)), p.secondaryButtonBorder)
                    }
                }
            }
            row.addView(
                ring,
                LinearLayout.LayoutParams(sheet.dp(18), sheet.dp(18)).apply {
                    marginEnd = sheet.dp(10)
                }
            )
            // Icon badge
            val iconTv = TextView(activity).apply {
                text = iconGlyph
                gravity = Gravity.CENTER
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                setTextColor(if (selected) p.accent else p.textMuted)
            }
            row.addView(
                iconTv,
                LinearLayout.LayoutParams(sheet.dp(24), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                    marginEnd = sheet.dp(8)
                }
            )
            // Main text column
            val mainCol = LinearLayout(activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            mainCol.addView(
                TextView(activity).apply {
                    text = title
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                }
            )
            mainCol.addView(
                TextView(activity).apply {
                    text = subtitle
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setLineSpacing(0f, 1.2f)
                    setTextColor(p.textMuted)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = sheet.dp(2) }
            )
            row.addView(
                mainCol,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(10)
                }
            )
            row.addView(
                trailingView,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                )
            )
            return row
        }

        fun makeListRow(
            title: String,
            subtitle: String? = null,
            iconGlyph: String? = null,
            trailingView: View? = null,
            onClick: (() -> Unit)? = null
        ): LinearLayout {
            val p = sheet.palette
            val row = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                minimumHeight = sheet.dp(60)
                setPadding(sheet.dp(14), sheet.dp(12), sheet.dp(14), sheet.dp(12))
                if (onClick != null) {
                    isClickable = true
                    isFocusable = true
                    setOnClickListener { onClick() }
                }
            }
            if (!iconGlyph.isNullOrEmpty()) {
                row.addView(
                    TextView(activity).apply {
                        text = iconGlyph
                        gravity = Gravity.CENTER
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                        setTextColor(p.textMuted)
                    },
                    LinearLayout.LayoutParams(sheet.dp(24), ViewGroup.LayoutParams.WRAP_CONTENT).apply {
                        marginEnd = sheet.dp(10)
                    }
                )
            }
            val mainCol = LinearLayout(activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            mainCol.addView(
                TextView(activity).apply {
                    text = title
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                }
            )
            if (!subtitle.isNullOrEmpty()) {
                mainCol.addView(
                    TextView(activity).apply {
                        text = subtitle
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                        setLineSpacing(0f, 1.2f)
                        setTextColor(p.textMuted)
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(2) }
                )
            }
            row.addView(
                mainCol,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(10)
                }
            )
            if (trailingView != null) {
                row.addView(
                    trailingView,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    )
                )
            }
            return row
        }

        fun makeTextAction(label: String, tone: NativeBottomSheet.BadgeTone, onClick: () -> Unit): TextView {
            val p = sheet.palette
            val fg = when (tone) {
                NativeBottomSheet.BadgeTone.DANGER -> p.danger
                NativeBottomSheet.BadgeTone.ACCENT -> p.accent
                NativeBottomSheet.BadgeTone.SUCCESS -> p.success
                else -> p.textSecondary
            }
            val rippleColor = NativeSheetTheme.withAlpha(fg, if (p.isDark) 0x33 else 0x22)
            val mask = GradientDrawable().apply {
                setColor(Color.WHITE)
                cornerRadius = sheet.dpF(99f)
            }
            return TextView(activity).apply {
                text = label
                isSingleLine = true
                gravity = Gravity.CENTER
                minHeight = sheet.dp(48)
                minimumHeight = sheet.dp(48)
                minWidth = sheet.dp(48)
                minimumWidth = sheet.dp(48)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(fg)
                setPadding(sheet.dp(10), sheet.dp(8), sheet.dp(10), sheet.dp(8))
                background = InsetDrawable(
                    RippleDrawable(ColorStateList.valueOf(rippleColor), null, mask),
                    0,
                    sheet.dp(6),
                    0,
                    sheet.dp(6),
                )
                isClickable = true
                isFocusable = true
                setOnClickListener { onClick() }
            }
        }

        fun makeTrailingChevron(down: Boolean = false): TextView = TextView(activity).apply {
            text = if (down) "▾" else "›"
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            setTextColor(sheet.palette.textMuted)
        }

        fun makeMutedLabel(text: String): TextView = TextView(activity).apply {
            this.text = text
            isSingleLine = true
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setTextColor(sheet.palette.textMuted)
        }

        render = {
            val p = sheet.palette
            val active = OpenCodePrefs.getActiveEngine(ctx)
            val isOpenCodeActive = active == OpenCodePrefs.ENGINE_OPENCODE
            val installed = OpenCodeInstaller.isBinaryInstalled(ctx)
            val probe = OpenCodeInstaller.probeInstalledBinary(ctx)
            val incompatibleMusl = probe?.kind == OpenCodeElfProbe.ElfKind.MUSL || probe?.kind == OpenCodeElfProbe.ElfKind.INVALID
            val version = OpenCodePrefs.getInstalledVersion(ctx)
            val kind = probe?.kind?.name ?: OpenCodePrefs.getInstalledElfKind(ctx)
            val binarySize = OpenCodeInstaller.getBinarySizeBytes(ctx)
            val lastSyncAt = OpenCodePrefs.getLastSyncAt(ctx)
            val st = OpenCodeInstaller.getState()
            val isBusy = OpenCodeInstaller.isRunning() ||
                st.state == "downloading" || st.state == "checking" || st.state == "verifying"

            sheet.setHeader(
                title = "Engine",
                subtitle = "Choose your coding runtime and manage sync.",
                trailingView = sheet.createBadge(
                    if (isOpenCodeActive) "OpenCode" else "Antigravity",
                    NativeBottomSheet.BadgeTone.ACCENT
                )
            )
            sheet.clearBody()

            // -----------------------------------------------------------------
            // 1. ACTIVE ENGINE — unified compact radio card
            // -----------------------------------------------------------------
            sheet.addBodyView(sheet.createSectionLabel("Active Engine"))
            val engineCard = sheet.createCard(elevated = false, accented = false).apply {
                setPadding(0, 0, 0, 0)
                clipToOutline = true
            }

            val antBadge = sheet.createBadge(
                if (!isOpenCodeActive) "Active" else "Ready",
                if (!isOpenCodeActive) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL
            )
            engineCard.addView(
                makeRadioRow(
                    title = "Antigravity",
                    subtitle = "Built-in cloud agent runtime",
                    selected = !isOpenCodeActive,
                    iconGlyph = "✦",
                    trailingView = antBadge,
                    onClick = if (isOpenCodeActive) {
                        {
                            if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_ANTIGRAVITY)) {
                                host.notifyStateChanged("engine", null)
                                sheet.dismiss(animated = true)
                            }
                        }
                    } else null
                )
            )
            engineCard.addView(makeGroupDivider())

            val ocBadgeText = when {
                isOpenCodeActive && installed -> "Active"
                incompatibleMusl -> "MUSL"
                installed -> "Ready"
                else -> "Install"
            }
            val ocBadgeTone = when {
                incompatibleMusl -> NativeBottomSheet.BadgeTone.DANGER
                isOpenCodeActive && installed -> NativeBottomSheet.BadgeTone.ACCENT
                installed -> NativeBottomSheet.BadgeTone.SUCCESS
                else -> NativeBottomSheet.BadgeTone.WARNING
            }
            val ocTrailWrap = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                addView(sheet.createBadge(ocBadgeText, ocBadgeTone))
                if (!isOpenCodeActive && installed && !isBusy) {
                    addView(
                        makeTrailingChevron(),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { marginStart = sheet.dp(6) }
                    )
                }
            }
            val ocSubtitle = when {
                incompatibleMusl -> "Incompatible musl binary · reinstall required"
                installed && version.isNotEmpty() -> "Local open-source runtime · v$version"
                installed -> "Local open-source runtime · Installed"
                else -> "Local open-source runtime · Not installed"
            }
            engineCard.addView(
                makeRadioRow(
                    title = "OpenCode",
                    subtitle = ocSubtitle,
                    selected = isOpenCodeActive && installed,
                    iconGlyph = ">_",
                    trailingView = ocTrailWrap,
                    onClick = {
                        if (!isBusy) {
                            if (installed && !incompatibleMusl) {
                                if (!isOpenCodeActive) {
                                    if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_OPENCODE)) {
                                        host.notifyStateChanged("engine", null)
                                        sheet.dismiss(animated = true)
                                    } else {
                                        feedbackMsg = "Could not switch to OpenCode. Check binary installation."
                                        feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                                        render()
                                    }
                                }
                            } else {
                                feedbackMsg = ""
                                OpenCodeInstaller.installAsync(ctx, customUrlDraft.trim(), shaDraft.trim(), null)
                                render()
                            }
                        }
                    }
                )
            )
            sheet.addBodyView(engineCard)

            // -----------------------------------------------------------------
            // 2. CONFIGURATION — 3 uniform rows
            // -----------------------------------------------------------------
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("Configuration"))
            val configCard = sheet.createCard(elevated = false, accented = false).apply {
                setPadding(0, 0, 0, 0)
                clipToOutline = true
            }
            configCard.addView(
                sheet.createToggleRow(
                    title = "Auto-sync BYOK & Local AI",
                    subtitle = "Update opencode.json on launch",
                    checked = OpenCodePrefs.isAutoSyncByok(ctx)
                ) { enabled ->
                    OpenCodePrefs.setAutoSyncByok(ctx, enabled)
                }.apply {
                    setPadding(sheet.dp(14), sheet.dp(8), sheet.dp(14), sheet.dp(8))
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                )
            )
            configCard.addView(makeGroupDivider(topMarginDp = 4, bottomMarginDp = 4))

            val modelsTrail = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                addView(makeMutedLabel("Manage providers"))
                addView(
                    makeTrailingChevron(),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { marginStart = sheet.dp(4) }
                )
            }
            configCard.addView(
                makeListRow(
                    title = "AI Models & API Keys",
                    subtitle = "Configure BYOK providers and Local AI",
                    iconGlyph = "⊞",
                    trailingView = modelsTrail,
                    onClick = {
                        val opened = host.onOpenAnotherSheet?.invoke(NativeSheetRouter.SHEET_AI_MODELS) == true
                        sheet.dismiss(animated = !opened)
                        if (!opened) {
                            EngineManager.notifyOpenAiModelsSheet()
                        }
                    }
                )
            )
            configCard.addView(makeGroupDivider())

            val syncTrail = LinearLayout(activity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                addView(makeMutedLabel(formatRelativeSync(lastSyncAt)))
                addView(
                    makeTrailingChevron(),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { marginStart = sheet.dp(4) }
                )
            }
            configCard.addView(
                makeListRow(
                    title = "Sync Config Now",
                    subtitle = "Write providers & MCP into opencode.json",
                    iconGlyph = "↻",
                    trailingView = syncTrail,
                    onClick = {
                        val ok = OpenCodeSupervisor.syncConfigForContext(ctx)
                        feedbackMsg = if (ok) {
                            "BYOK & Local AI synced to opencode.json."
                        } else {
                            "Config sync failed. Check storage permissions."
                        }
                        feedbackTone = if (ok) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.DANGER
                        render()
                    }
                )
            )
            sheet.addBodyView(configCard)

            // -----------------------------------------------------------------
            // 3. OPENCODE BINARY
            // -----------------------------------------------------------------
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("OpenCode Binary"))
            val binaryCard = sheet.createCard(elevated = false, accented = false).apply {
                setPadding(0, 0, 0, 0)
                clipToOutline = true
            }

            if (isBusy) {
                val busyCol = LinearLayout(activity).apply {
                    orientation = LinearLayout.VERTICAL
                    setPadding(sheet.dp(14), sheet.dp(12), sheet.dp(14), sheet.dp(12))
                }
                val statusText = buildString {
                    append(st.state.replaceFirstChar { it.uppercase() })
                    if (st.percent > 0) append(" (${st.percent}%)")
                    if (st.message.isNotEmpty()) append(" · ${st.message}")
                }
                busyCol.addView(
                    TextView(activity).apply {
                        text = statusText
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(p.textPrimary)
                    }
                )
                busyCol.addView(
                    sheet.createProgressBar(
                        st.percent,
                        fillColor = p.progressFill,
                        heightDp = 6,
                        label = "OpenCode ${st.state}",
                    ),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply {
                        topMargin = sheet.dp(8)
                        bottomMargin = sheet.dp(8)
                    }
                )
                busyCol.addView(
                    sheet.createCompactButton("Cancel Download", NativeBottomSheet.ButtonStyle.DANGER) {
                        OpenCodeInstaller.cancel()
                        feedbackMsg = "Download cancelled."
                        feedbackTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    )
                )
                binaryCard.addView(busyCol)
            } else {
                // Row 1: Update Check / Install
                val updateSub = when {
                    installed && st.updateAvailable && st.latestVersion.isNotEmpty() ->
                        "Update available: v${st.latestVersion} (installed v$version)"
                    installed -> {
                        val parts = ArrayList<String>()
                        if (version.isNotEmpty()) parts.add("v$version")
                        if (kind.isNotEmpty()) parts.add("ARM64 · ${kind.lowercase()}")
                        val sz = formatBytes(binarySize)
                        if (sz.isNotEmpty()) parts.add(sz)
                        if (parts.isEmpty()) "Installed" else parts.joinToString(" · ")
                    }
                    st.latestVersion.isNotEmpty() -> "Latest release: v${st.latestVersion}"
                    else -> "Not installed yet"
                }
                val updateActionLabel = when {
                    !installed -> "Install"
                    st.updateAvailable -> "Update"
                    else -> "Check"
                }
                val updateBtn = makeTextAction(updateActionLabel, NativeBottomSheet.BadgeTone.ACCENT) {
                    if (!installed || st.updateAvailable) {
                        feedbackMsg = ""
                        OpenCodeInstaller.installAsync(ctx, customUrlDraft.trim(), shaDraft.trim(), null)
                        render()
                    } else {
                        feedbackMsg = "Checking GitHub Releases…"
                        feedbackTone = NativeBottomSheet.BadgeTone.ACCENT
                        OpenCodeInstaller.checkUpdateAsync(ctx, null)
                        render()
                    }
                }
                binaryCard.addView(
                    makeListRow(
                        title = "Update Check",
                        subtitle = updateSub,
                        iconGlyph = "↓",
                        trailingView = updateBtn
                    )
                )
                binaryCard.addView(makeGroupDivider())

                // Row 2: Import Local Binary
                binaryCard.addView(
                    makeListRow(
                        title = "Import Local Binary",
                        subtitle = "Install from .tar.gz or local ARM64 file",
                        iconGlyph = "⊕",
                        trailingView = makeTrailingChevron(),
                        onClick = {
                            host.activity.startActivityForResult(
                                Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                                    addCategory(Intent.CATEGORY_OPENABLE)
                                    type = "*/*"
                                },
                                MainActivity.REQUEST_OPENCODE_BINARY_IMPORT
                            )
                        }
                    )
                )
                binaryCard.addView(makeGroupDivider())

                // Row 3: Diagnostics & Logs
                binaryCard.addView(
                    makeListRow(
                        title = "Diagnostics & Logs",
                        subtitle = "View runtime status, ports & logs",
                        iconGlyph = "⌁",
                        trailingView = makeTrailingChevron(down = diagOpen),
                        onClick = {
                            diagOpen = !diagOpen
                            if (diagOpen) {
                                diagData = buildDiagnosticsJson()
                            }
                            render()
                        }
                    )
                )

                if (diagOpen) {
                    val diag = diagData ?: buildDiagnosticsJson()
                    val diagCol = LinearLayout(activity).apply {
                        orientation = LinearLayout.VERTICAL
                        setPadding(sheet.dp(14), sheet.dp(12), sheet.dp(14), sheet.dp(14))
                        background = GradientDrawable().apply {
                            setColor(if (p.isDark) 0x14FFFFFF else 0x0A000000)
                        }
                    }
                    val pairs = listOf(
                        "Runtime" to if (diag.optBoolean("isRunning")) "Running" else if (isOpenCodeActive) "Starting" else "Standby",
                        "Proxy Port" to diag.optInt("proxyPort").let { if (it > 0) it.toString() else "—" },
                        "OpenCode Port" to diag.optInt("openCodePort").let { if (it > 0) it.toString() else "—" },
                        "Binary Size" to formatBytes(diag.optLong("binarySizeBytes")).ifEmpty { "—" },
                        "ELF Kind" to diag.optString("elfKind").ifEmpty { "—" },
                        "SHA-256" to (diag.optString("sha256").take(12).let { if (it.isNotEmpty()) "$it…" else "—" }),
                        "Workspace" to diag.optString("activeWorkspace").ifEmpty { "Default" },
                        "Last Sync" to formatRelativeSync(diag.optLong("lastSyncAt"))
                    )
                    val summary = pairs.joinToString("\n") { (k, v) -> "$k: $v" }
                    diagCol.addView(
                        TextView(activity).apply {
                            text = summary
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                            typeface = Typeface.MONOSPACE
                            setLineSpacing(0f, 1.3f)
                            setTextColor(p.textSecondary)
                        }
                    )
                    val logTail = diag.optString("logTail")
                    diagCol.addView(
                        TextView(activity).apply {
                            text = logTail.ifEmpty { "No runtime logs recorded yet." }
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                            typeface = Typeface.MONOSPACE
                            setLineSpacing(0f, 1.25f)
                            setTextColor(p.textMuted)
                            maxLines = 12
                            ellipsize = TextUtils.TruncateAt.END
                        },
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { topMargin = sheet.dp(10) }
                    )
                    val diagActions = LinearLayout(activity).apply {
                        orientation = LinearLayout.HORIZONTAL
                        gravity = Gravity.CENTER_VERTICAL
                    }
                    diagActions.addView(
                        sheet.createCompactButton("Refresh", NativeBottomSheet.ButtonStyle.SECONDARY) {
                            diagData = buildDiagnosticsJson()
                            render()
                        },
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginEnd = sheet.dp(8)
                        }
                    )
                    if (isOpenCodeActive && installed) {
                        diagActions.addView(
                            sheet.createCompactButton("Reload OpenCode", NativeBottomSheet.ButtonStyle.SECONDARY) {
                                if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_OPENCODE)) {
                                    host.notifyStateChanged("engine", null)
                                    sheet.dismiss(animated = true)
                                } else {
                                    feedbackMsg = "Could not reload OpenCode. Check binary installation."
                                    feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                                    render()
                                }
                            },
                            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
                        )
                    }
                    diagCol.addView(
                        diagActions,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { topMargin = sheet.dp(10) }
                    )
                    binaryCard.addView(diagCol)
                }
            }
            sheet.addBodyView(binaryCard)

            // -----------------------------------------------------------------
            // 4. Collapsible Advanced options footer
            // -----------------------------------------------------------------
            sheet.addBodyView(sheet.createSpacer(8))
            val advToggle = sheet.createRow(Gravity.CENTER_VERTICAL).apply {
                setPadding(sheet.dp(4), sheet.dp(8), sheet.dp(4), sheet.dp(8))
                isClickable = true
                isFocusable = true
                setOnClickListener {
                    advancedOpen = !advancedOpen
                    render()
                }
            }
            val advLabelCol = LinearLayout(activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            advLabelCol.addView(
                TextView(activity).apply {
                    text = "Advanced options"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textSecondary)
                }
            )
            advLabelCol.addView(
                TextView(activity).apply {
                    text = "Custom URL, SHA-256, uninstall"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(p.textMuted)
                }
            )
            advToggle.addView(
                advLabelCol,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
            )
            advToggle.addView(makeTrailingChevron(down = advancedOpen))
            sheet.addBodyView(advToggle)

            if (advancedOpen && !isBusy) {
                val advCard = sheet.createCard(elevated = false, accented = false)
                val customUrlInput = sheet.createTextInput(
                    hint = "Custom HTTPS .tar.gz URL (blank = GitHub Releases)",
                    initialValue = customUrlDraft,
                    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
                ).apply {
                    addTextChangedListener(SimpleTextWatcher { customUrlDraft = it })
                }
                advCard.addView(
                    customUrlInput,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    )
                )
                val shaInput = sheet.createTextInput(
                    hint = "SHA-256 hex digest (required for custom URL)",
                    initialValue = shaDraft,
                    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
                ).apply {
                    addTextChangedListener(SimpleTextWatcher { shaDraft = it })
                }
                advCard.addView(
                    shaInput,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(8) }
                )
                advCard.addView(
                    sheet.createCompactButton(
                        if (installed) "Download / Reinstall ARM64" else "Download ARM64",
                        NativeBottomSheet.ButtonStyle.PRIMARY
                    ) {
                        feedbackMsg = ""
                        OpenCodeInstaller.installAsync(
                            ctx,
                            customUrlDraft.trim(),
                            shaDraft.trim(),
                            null
                        )
                        render()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(10) }
                )

                if (installed) {
                    advCard.addView(makeGroupDivider(topMarginDp = 12, bottomMarginDp = 4))
                    val sizeStr = formatBytes(binarySize)
                    val uninstallTrailing = if (confirmUninstall) {
                        "Tap again to remove"
                    } else {
                        "Remove${if (sizeStr.isNotEmpty()) " · $sizeStr" else ""}"
                    }
                    val uninstallSub = if (isOpenCodeActive) {
                        "Switch to Antigravity before uninstalling"
                    } else {
                        "Free binary storage on this device"
                    }
                    val uninstallBtn = makeTextAction(uninstallTrailing, NativeBottomSheet.BadgeTone.DANGER) {
                        if (isOpenCodeActive) {
                            feedbackMsg = "Switch to Antigravity before uninstalling OpenCode."
                            feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                            render()
                            return@makeTextAction
                        }
                        if (!confirmUninstall) {
                            confirmUninstall = true
                            render()
                            return@makeTextAction
                        }
                        confirmUninstall = false
                        val err = OpenCodeInstaller.uninstallWithError(ctx)
                        if (err == null) {
                            feedbackMsg = "OpenCode binary removed."
                            feedbackTone = NativeBottomSheet.BadgeTone.ACCENT
                        } else {
                            feedbackMsg = err
                            feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                        }
                        render()
                    }
                    advCard.addView(
                        makeListRow(
                            title = "Uninstall OpenCode Binary",
                            subtitle = uninstallSub,
                            iconGlyph = "✕",
                            trailingView = uninstallBtn,
                            onClick = { uninstallBtn.performClick() }
                        )
                    )
                }
                sheet.addBodyView(advCard)
            }

            // -----------------------------------------------------------------
            // 5. Status banner
            // -----------------------------------------------------------------
            val bannerMsg = feedbackMsg.ifEmpty {
                when {
                    st.state == "error" && st.lastError.isNotEmpty() -> st.lastError
                    incompatibleMusl && !isBusy ->
                        "Installed OpenCode binary is a musl build (incompatible with glibc runtime). Tap Install or Update to fetch the glibc ARM64 build."
                    else -> ""
                }
            }
            if (bannerMsg.isNotEmpty()) {
                val tone = if (feedbackMsg.isNotEmpty()) {
                    feedbackTone
                } else {
                    NativeBottomSheet.BadgeTone.DANGER
                }
                sheet.addBodyView(sheet.createSpacer(10))
                sheet.addBodyView(sheet.createStatusBanner(bannerMsg, tone))
            }
        }

        render()
        return sheet
    }

    private class SimpleTextWatcher(
        private val onChanged: (String) -> Unit
    ) : android.text.TextWatcher {
        override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
        override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
        override fun afterTextChanged(s: android.text.Editable?) {
            onChanged(s?.toString() ?: "")
        }
    }

    @JvmStatic
    fun parseStatus(json: String?): JSONObject = try {
        JSONObject(json ?: "{}")
    } catch (_: Throwable) {
        JSONObject()
    }
}
