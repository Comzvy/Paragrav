package com.paragrav.ui.sheets

import android.app.Activity
import android.content.Intent
import android.graphics.Typeface
import android.text.InputType
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodeInstaller
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.engine.opencode.OpenCodeSupervisor
import org.json.JSONObject

/**
 * Native Android bottom sheet for switching between Antigravity and OpenCode
 * engines, downloading/importing OpenCode binary, and syncing BYOK + Local AI.
 */
object NativeEngineSheet {

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val activity: Activity = host.activity
        val ctx = activity.applicationContext ?: activity
        val palette = host.resolvePalette()
        val sheet = NativeBottomSheet(activity, palette)

        var advancedOpen = false
        var feedbackMsg = ""
        var feedbackTone = NativeBottomSheet.BadgeTone.ACCENT
        var customUrlDraft = ""
        var shaDraft = ""

        lateinit var render: () -> Unit

        val listener = OpenCodeInstaller.Listener { st ->
            sheet.postOnUi {
                if (st.state == "error" && st.lastError.isNotEmpty()) {
                    feedbackMsg = st.lastError
                    feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                } else if (st.state == "installed") {
                    feedbackMsg = st.message.ifEmpty { "OpenCode binary ready." }
                    feedbackTone = NativeBottomSheet.BadgeTone.SUCCESS
                }
                render()
                if (st.state == "installed" && OpenCodePrefs.getActiveEngine(ctx) == OpenCodePrefs.ENGINE_OPENCODE) {
                    host.notifyStateChanged("engine", st.toString())
                }
            }
        }
        OpenCodeInstaller.setListener(listener)
        sheet.addOnDismissListener {
            OpenCodeInstaller.setListener(null)
        }

        render = {
            val p = sheet.palette
            val active = OpenCodePrefs.getActiveEngine(ctx)
            val isOpenCodeActive = active == OpenCodePrefs.ENGINE_OPENCODE
            val installed = OpenCodeInstaller.isBinaryInstalled(ctx)
            val probe = OpenCodeInstaller.probeInstalledBinary(ctx)
            val incompatibleMusl = probe?.kind == com.paragrav.engine.opencode.OpenCodeElfProbe.ElfKind.MUSL
            val version = OpenCodePrefs.getInstalledVersion(ctx)
            val kind = probe?.kind?.name ?: OpenCodePrefs.getInstalledElfKind(ctx)
            val st = OpenCodeInstaller.getState()
            val isBusy = OpenCodeInstaller.isRunning() ||
                st.state == "downloading" || st.state == "checking" || st.state == "verifying"

            sheet.setHeader(
                title = "Engine",
                subtitle = "Choose runtime and manage OpenCode",
                trailingView = sheet.createBadge(
                    if (isOpenCodeActive) "OpenCode" else "Antigravity",
                    NativeBottomSheet.BadgeTone.ACCENT
                )
            )
            sheet.clearBody()

            // Section 1: Active Runtime
            sheet.addBodyView(sheet.createSectionLabel("Active Runtime"))

            // Antigravity card
            val antCard = sheet.createCard(elevated = false, accented = !isOpenCodeActive)
            val antHead = sheet.createRow(Gravity.CENTER_VERTICAL)
            antHead.addView(
                TextView(activity).apply {
                    text = "Antigravity"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 15.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(8)
                }
            )
            antHead.addView(
                sheet.createBadge(
                    if (!isOpenCodeActive) "Active" else "Ready",
                    if (!isOpenCodeActive) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL
                )
            )
            antCard.addView(antHead)
            antCard.addView(
                TextView(activity).apply {
                    text = "Google patched language_server core with ConnectRPC and Cloud relay."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setLineSpacing(0f, 1.25f)
                    setTextColor(p.textSecondary)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = sheet.dp(6) }
            )
            if (isOpenCodeActive) {
                antCard.addView(
                    sheet.createCompactButton("Switch to Antigravity", NativeBottomSheet.ButtonStyle.PRIMARY) {
                        if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_ANTIGRAVITY)) {
                            host.notifyStateChanged("engine", null)
                            sheet.dismiss(animated = true)
                        }
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(12) }
                )
            }
            sheet.addBodyView(antCard)
            sheet.addBodyView(sheet.createSpacer(10))

            // OpenCode card
            val ocCard = sheet.createCard(elevated = false, accented = isOpenCodeActive)
            val ocHead = sheet.createRow(Gravity.CENTER_VERTICAL)
            ocHead.addView(
                TextView(activity).apply {
                    text = "OpenCode"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 15.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginEnd = sheet.dp(8)
                }
            )
            val ocBadgeText = when {
                isOpenCodeActive && installed -> "Active"
                incompatibleMusl -> "MUSL · Reinstall"
                installed -> "Installed"
                else -> "Not Installed"
            }
            val ocBadgeTone = when {
                incompatibleMusl -> NativeBottomSheet.BadgeTone.DANGER
                isOpenCodeActive && installed -> NativeBottomSheet.BadgeTone.ACCENT
                installed -> NativeBottomSheet.BadgeTone.SUCCESS
                else -> NativeBottomSheet.BadgeTone.WARNING
            }
            ocHead.addView(sheet.createBadge(ocBadgeText, ocBadgeTone))
            ocCard.addView(ocHead)

            ocCard.addView(
                TextView(activity).apply {
                    text = "Open-source coding agent runtime with LSP, MCP, PTY, and Paragrav Workbench."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setLineSpacing(0f, 1.25f)
                    setTextColor(p.textSecondary)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = sheet.dp(6) }
            )

            if (installed || version.isNotEmpty() || kind.isNotEmpty()) {
                val metaRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                if (version.isNotEmpty()) {
                    metaRow.addView(
                        sheet.createBadge("v$version", NativeBottomSheet.BadgeTone.NEUTRAL),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { marginEnd = sheet.dp(6) }
                    )
                }
                if (kind.isNotEmpty()) {
                    metaRow.addView(
                        sheet.createBadge(kind, NativeBottomSheet.BadgeTone.NEUTRAL),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { marginEnd = sheet.dp(6) }
                    )
                }
                ocCard.addView(
                    metaRow,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(10) }
                )
            }

            if (installed && !isBusy) {
                ocCard.addView(
                    sheet.createCompactButton(
                        if (isOpenCodeActive) "Reload OpenCode" else "Switch to OpenCode",
                        if (isOpenCodeActive) NativeBottomSheet.ButtonStyle.SECONDARY else NativeBottomSheet.ButtonStyle.PRIMARY
                    ) {
                        if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_OPENCODE)) {
                            host.notifyStateChanged("engine", null)
                            sheet.dismiss(animated = true)
                        } else {
                            feedbackMsg = "Could not switch to OpenCode. Check binary installation."
                            feedbackTone = NativeBottomSheet.BadgeTone.DANGER
                            render()
                        }
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(12) }
                )
            }
            sheet.addBodyView(ocCard)

            // Section 2: OpenCode Management
            sheet.addBodyView(sheet.createSpacer(14))
            sheet.addBodyView(sheet.createSectionLabel("OpenCode Runtime"))

            val manageCard = sheet.createCard(elevated = false, accented = false)

            if (isBusy) {
                val statusText = buildString {
                    append(st.state.replaceFirstChar { it.uppercase() })
                    if (st.percent > 0) append(" (${st.percent}%)")
                    if (st.message.isNotEmpty()) append(" · ${st.message}")
                }
                manageCard.addView(sheet.createStatusBanner(statusText, NativeBottomSheet.BadgeTone.ACCENT))
                manageCard.addView(
                    sheet.createProgressBar(st.percent, fillColor = p.progressFill, heightDp = 6),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(10) }
                )
                manageCard.addView(
                    sheet.createCompactButton("Cancel Download", NativeBottomSheet.ButtonStyle.DANGER) {
                        OpenCodeInstaller.cancel()
                        feedbackMsg = "Download cancelled."
                        feedbackTone = NativeBottomSheet.BadgeTone.WARNING
                        render()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(12) }
                )
            } else {
                // Row of 2 compact buttons: Download/Reinstall + Import Local
                val actionRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                actionRow.addView(
                    sheet.createCompactButton(
                        if (installed) "Reinstall ARM64" else "Download ARM64",
                        if (installed) NativeBottomSheet.ButtonStyle.SECONDARY else NativeBottomSheet.ButtonStyle.PRIMARY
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
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                        marginEnd = sheet.dp(8)
                    }
                )
                actionRow.addView(
                    sheet.createCompactButton("Import Binary", NativeBottomSheet.ButtonStyle.SECONDARY) {
                        host.activity.startActivityForResult(
                            Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                                addCategory(Intent.CATEGORY_OPENABLE)
                                type = "*/*"
                            },
                            4091
                        )
                    },
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
                )
                manageCard.addView(actionRow)

                manageCard.addView(
                    sheet.createDivider(),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(1).coerceAtLeast(1)
                    ).apply {
                        topMargin = sheet.dp(12)
                        bottomMargin = sheet.dp(6)
                    }
                )

                // Auto-sync toggle + manual Sync Now
                manageCard.addView(
                    sheet.createToggleRow(
                        title = "Auto-sync BYOK & Local AI",
                        subtitle = "Keep opencode.json updated on launch",
                        checked = OpenCodePrefs.isAutoSyncByok(ctx)
                    ) { enabled ->
                        OpenCodePrefs.setAutoSyncByok(ctx, enabled)
                    }
                )
                manageCard.addView(
                    sheet.createCompactButton("Sync Config Now", NativeBottomSheet.ButtonStyle.SECONDARY) {
                        val ok = OpenCodeSupervisor.syncConfigForContext(ctx)
                        feedbackMsg = if (ok) {
                            "BYOK & Local AI synced to opencode.json."
                        } else {
                            "Config sync failed. Check storage permissions."
                        }
                        feedbackTone = if (ok) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.DANGER
                        render()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(6) }
                )
                manageCard.addView(
                    sheet.createCompactButton("AI Models & API Keys", NativeBottomSheet.ButtonStyle.SECONDARY) {
                        sheet.dismiss(animated = true)
                        EngineManager.notifyOpenAiModelsSheet()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { topMargin = sheet.dp(8) }
                )

                manageCard.addView(
                    sheet.createDivider(),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(1).coerceAtLeast(1)
                    ).apply {
                        topMargin = sheet.dp(12)
                        bottomMargin = sheet.dp(8)
                    }
                )

                // Collapsible Advanced Install Options
                val advToggle = sheet.createRow(Gravity.CENTER_VERTICAL).apply {
                    setPadding(sheet.dp(2), sheet.dp(4), sheet.dp(2), sheet.dp(4))
                    isClickable = true
                    isFocusable = true
                    setOnClickListener {
                        advancedOpen = !advancedOpen
                        render()
                    }
                }
                advToggle.addView(
                    TextView(activity).apply {
                        text = "Advanced install options"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(p.textSecondary)
                    },
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
                )
                advToggle.addView(
                    TextView(activity).apply {
                        text = if (advancedOpen) "Hide" else "Show"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(p.accent)
                    }
                )
                manageCard.addView(advToggle)

                if (advancedOpen) {
                    val customUrlInput = sheet.createTextInput(
                        hint = "Custom HTTPS .tar.gz URL (optional)",
                        initialValue = customUrlDraft,
                        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
                    ).apply {
                        addTextChangedListener(SimpleTextWatcher { customUrlDraft = it })
                    }
                    manageCard.addView(
                        customUrlInput,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { topMargin = sheet.dp(8) }
                    )
                    val shaInput = sheet.createTextInput(
                        hint = "Expected SHA-256 hex digest (optional)",
                        initialValue = shaDraft,
                        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
                    ).apply {
                        addTextChangedListener(SimpleTextWatcher { shaDraft = it })
                    }
                    manageCard.addView(
                        shaInput,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT
                        ).apply { topMargin = sheet.dp(8) }
                    )
                }
            }

            sheet.addBodyView(manageCard)

            val bannerMsg = feedbackMsg.ifEmpty {
                when {
                    st.state == "error" && st.lastError.isNotEmpty() -> st.lastError
                    incompatibleMusl && !isBusy -> "Installed OpenCode binary is a musl build (incompatible with Paragrav's glibc runtime). Tap Download ARM64 to install the glibc build."
                    else -> ""
                }
            }
            if (bannerMsg.isNotEmpty()) {
                val tone = if (feedbackMsg.isNotEmpty()) feedbackTone else NativeBottomSheet.BadgeTone.DANGER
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
