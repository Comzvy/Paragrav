package com.paragrav.ui.sheets

import android.app.Activity
import android.graphics.Typeface
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.Button
import android.widget.EditText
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

        lateinit var render: () -> Unit

        val listener = OpenCodeInstaller.Listener { st ->
            sheet.postOnUi {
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
            val installed = OpenCodeInstaller.isBinaryInstalled(ctx)
            val version = OpenCodePrefs.getInstalledVersion(ctx)
            val kind = OpenCodePrefs.getInstalledElfKind(ctx)
            val st = OpenCodeInstaller.getState()

            sheet.setHeader(
                title = "Engine Switcher",
                subtitle = "Antigravity & OpenCode",
                trailingView = sheet.createBadge(
                    if (active == OpenCodePrefs.ENGINE_OPENCODE) "OpenCode" else "Antigravity",
                    NativeBottomSheet.BadgeTone.ACCENT
                )
            )
            sheet.clearBody()

            // Antigravity card
            val antCard = sheet.createCard(elevated = false, accented = active != OpenCodePrefs.ENGINE_OPENCODE)
            antCard.addView(TextView(activity).apply {
                text = "Antigravity Engine (Google)"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            })
            antCard.addView(TextView(activity).apply {
                text = "Patched language_server core with ConnectRPC + Google Cloud relay."
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                setTextColor(p.textSecondary)
            })
            if (active != OpenCodePrefs.ENGINE_ANTIGRAVITY) {
                antCard.addView(sheet.createSecondaryButton("Switch to Antigravity") {
                    if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_ANTIGRAVITY)) {
                        host.notifyStateChanged("engine", null)
                        sheet.dismiss(animated = true)
                    }
                })
            }
            sheet.addBodyView(antCard)

            // OpenCode card
            val ocCard = sheet.createCard(elevated = false, accented = active == OpenCodePrefs.ENGINE_OPENCODE)
            ocCard.addView(TextView(activity).apply {
                text = "OpenCode Engine"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            })
            val detail = buildString {
                append("Open-source coding agent runtime with LSP, MCP, PTY, and custom Paragrav Workbench.\n")
                append("Binary: ")
                append(if (installed) "Installed" else "Not installed")
                if (version.isNotEmpty()) append(" (v$version)")
                if (kind.isNotEmpty()) append(" · $kind")
                if (st.state == "downloading" || st.state == "checking" || st.state == "verifying") {
                    append("\nStatus: ${st.state} (${st.percent}%) ${st.message}")
                } else if (st.lastError.isNotEmpty()) {
                    append("\nError: ${st.lastError}")
                }
            }
            ocCard.addView(TextView(activity).apply {
                text = detail
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                setLineSpacing(0f, 1.25f)
                setTextColor(if (st.state == "error") p.danger else p.textSecondary)
            })

            if (st.state == "downloading" || st.state == "verifying") {
                ocCard.addView(sheet.createProgressBar(
                    st.percent,
                    fillColor = p.progressFill,
                    heightDp = 8
                ))
            }

            if (OpenCodeInstaller.isRunning()) {
                ocCard.addView(sheet.createDangerButton("Cancel Download") {
                    OpenCodeInstaller.cancel()
                    render()
                })
            } else {
                val customUrlInput = EditText(activity).apply {
                    hint = "Optional custom HTTPS .tar.gz URL (blank = GitHub Releases)"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setTextColor(p.textPrimary)
                    setHintTextColor(p.textSecondary)
                }
                ocCard.addView(customUrlInput, LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ))
                val shaInput = EditText(activity).apply {
                    hint = "Optional expected SHA-256 hex"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setTextColor(p.textPrimary)
                    setHintTextColor(p.textSecondary)
                }
                ocCard.addView(shaInput, LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ))
                ocCard.addView(sheet.createPrimaryButton(
                    if (installed) "Reinstall OpenCode (ARM64)" else "Download OpenCode (ARM64)"
                ) {
                    OpenCodeInstaller.installAsync(
                        ctx,
                        customUrlInput.text?.toString()?.trim(),
                        shaInput.text?.toString()?.trim(),
                        null
                    )
                    render()
                })
                ocCard.addView(sheet.createSecondaryButton("Import Local Binary") {
                    host.activity.startActivityForResult(
                        android.content.Intent(android.content.Intent.ACTION_OPEN_DOCUMENT).apply {
                            addCategory(android.content.Intent.CATEGORY_OPENABLE)
                            type = "*/*"
                        },
                        4091
                    )
                })
                ocCard.addView(sheet.createSecondaryButton("Sync BYOK & Local AI to opencode.json") {
                    OpenCodeSupervisor.syncConfigForContext(ctx)
                    render()
                })
                ocCard.addView(sheet.createPrimaryButton(
                    if (active == OpenCodePrefs.ENGINE_OPENCODE) "Reload OpenCode Engine" else "Switch to OpenCode"
                ) {
                    if (EngineManager.switchEngine(ctx, OpenCodePrefs.ENGINE_OPENCODE)) {
                        host.notifyStateChanged("engine", null)
                        sheet.dismiss(animated = true)
                    }
                })
            }
            sheet.addBodyView(ocCard)
        }

        render()
        return sheet
    }

    @JvmStatic
    fun parseStatus(json: String?): JSONObject = try {
        JSONObject(json ?: "{}")
    } catch (_: Throwable) {
        JSONObject()
    }
}
