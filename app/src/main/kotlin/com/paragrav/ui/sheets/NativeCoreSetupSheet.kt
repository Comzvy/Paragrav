package com.paragrav.ui.sheets

import android.app.Activity
import android.graphics.Typeface
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.theme.ThemeManager
import com.paragrav.update.CoreUpdateManager
import com.paragrav.util.UriDispatcher
import org.json.JSONObject
import java.util.Locale

/**
 * First-launch setup sheet shown by the `slim` APK edition when the pre-patched
 * `Paragrav-core-v<version>-arm64.tar.gz` bundle has not been downloaded yet.
 */
object NativeCoreSetupSheet {

    @JvmStatic
    fun show(activity: Activity, themeManager: ThemeManager? = null, onInstalled: () -> Unit): NativeBottomSheet {
        val palette = NativeSheetTheme.resolve(activity, themeManager)
        val sheet = NativeBottomSheet(activity, palette)
        val appCtx = activity.applicationContext ?: activity
        var currentState = parseJson(CoreUpdateManager.getStateJson(appCtx))
        var installedFired = false

        lateinit var render: () -> Unit

        val listener = CoreUpdateManager.StateListener { raw ->
            val next = parseJson(raw)
            sheet.postOnUi {
                currentState = next
                val phase = next.optString("state", "idle").lowercase(Locale.US)
                if (phase == "installed" && !installedFired) {
                    installedFired = true
                    sheet.dismiss(animated = true)
                    onInstalled()
                    return@postOnUi
                }
                render()
            }
        }

        render = {
            val p = sheet.palette
            val phase = currentState.optString("state", "idle").lowercase(Locale.US)
            val latest = currentState.optJSONObject("latestBundle")
            val latestVer = latest?.optString("coreVersion", "").orEmpty()
            val latestSize = latest?.optLong("assetSize", 0L) ?: 0L
            val pct = currentState.optInt("progressPercent", 0).coerceIn(0, 100)
            val msg = currentState.optString("message", "")
            val err = currentState.optString("lastError", "")

            val (badgeText, badgeTone) = when (phase) {
                "downloading" -> "$pct%" to NativeBottomSheet.BadgeTone.ACCENT
                "verifying", "installing" -> "Installing" to NativeBottomSheet.BadgeTone.ACCENT
                "error" -> "Error" to NativeBottomSheet.BadgeTone.DANGER
                "checking" -> "Checking..." to NativeBottomSheet.BadgeTone.ACCENT
                "available" -> "Ready" to NativeBottomSheet.BadgeTone.ACCENT
                "incompatible" -> "APK Update" to NativeBottomSheet.BadgeTone.WARNING
                else -> "Setup" to NativeBottomSheet.BadgeTone.NEUTRAL
            }
            sheet.setHeader(
                title = "Download Core Bundle",
                subtitle = "Paragrav Slim Edition",
                trailingView = sheet.createBadge(badgeText, badgeTone),
            )

            sheet.clearBody()
            val card = sheet.createCard(elevated = false, accented = phase == "available" || phase == "downloading")
            val headline = TextView(activity).apply {
                text = when (phase) {
                    "downloading" -> "Downloading Core v$latestVer..."
                    "verifying" -> "Verifying SHA-256 checksum..."
                    "installing" -> "Installing runtime & Web UI..."
                    "available" -> "Core v$latestVer is ready to download"
                    "checking" -> "Checking GitHub Releases..."
                    "incompatible" -> "Newer Paragrav APK required"
                    "error" -> "Download failed"
                    else -> "Core runtime is required"
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
            }
            card.addView(headline)

            val detail = TextView(activity).apply {
                text = buildString {
                    append(
                        when {
                            phase == "error" && err.isNotEmpty() -> err
                            msg.isNotEmpty() -> msg
                            else -> "Paragrav Slim keeps the APK small by downloading the patched ARM64 core and Web UI once on first launch (verified via SHA-256)."
                        },
                    )
                    if (latestSize > 0L && phase == "available") {
                        append("\nDownload size: ").append(formatBytes(latestSize))
                    }
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.8f)
                setLineSpacing(0f, 1.25f)
                setTextColor(if (phase == "error") p.danger else p.textSecondary)
            }
            card.addView(
                detail,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(6) },
            )

            if (phase == "downloading" || phase == "verifying" || phase == "installing") {
                val bar = sheet.createProgressBar(
                    if (phase == "downloading") pct else 100,
                    fillColor = p.progressFill,
                    heightDp = 8,
                    label = "Core $phase",
                )
                card.addView(
                    bar,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        sheet.dp(8),
                    ).apply { topMargin = sheet.dp(12) },
                )
            }
            sheet.addBodyView(card)

            sheet.clearFooter()
            when (phase) {
                "downloading" -> {
                    sheet.setFooterViews(
                        sheet.createDangerButton("Cancel Download") {
                            currentState = parseJson(CoreUpdateManager.cancelCoreDownload(appCtx))
                            render()
                        },
                    )
                }
                "verifying", "installing", "checking" -> {
                    val busy = sheet.createPrimaryButton(
                        when (phase) {
                            "checking" -> "Checking..."
                            "verifying" -> "Verifying..."
                            else -> "Installing..."
                        },
                    ) {}.apply {
                        isEnabled = false
                        alpha = 0.65f
                    }
                    sheet.setFooterViews(busy)
                }
                "available" -> {
                    sheet.setFooterViews(
                        sheet.createPrimaryButton("Download Core v$latestVer") {
                            currentState = parseJson(CoreUpdateManager.startCoreDownloadAsync(appCtx))
                            render()
                        },
                    )
                }
                "incompatible" -> {
                    sheet.setFooterViews(
                        sheet.createPrimaryButton("Open GitHub Releases") {
                            UriDispatcher.open(activity, "https://github.com/Comzvy/Paragrav/releases")
                        },
                    )
                }
                else -> {
                    sheet.setFooterViews(
                        sheet.createPrimaryButton("Check & Download Core") {
                            currentState = parseJson(CoreUpdateManager.checkForCoreUpdatesAsync(appCtx, force = true))
                            render()
                        },
                    )
                }
            }
        }

        CoreUpdateManager.addStateListener(appCtx, listener)
        sheet.addOnDismissListener {
            CoreUpdateManager.removeStateListener(listener)
        }
        sheet.setOnThemeChangedListener { render() }
        render()
        sheet.show()

        if (currentState.optString("state", "idle") == "idle" && !currentState.optBoolean("checking", false)) {
            currentState = parseJson(CoreUpdateManager.checkForCoreUpdatesAsync(appCtx, force = false))
            render()
        }
        return sheet
    }

    private fun parseJson(raw: String): JSONObject = try {
        JSONObject(raw)
    } catch (_: Exception) {
        JSONObject()
    }

    private fun formatBytes(bytes: Long): String {
        if (bytes <= 0L) return ""
        val mb = bytes / (1024.0 * 1024.0)
        return String.format(Locale.US, "%.1f MB", mb)
    }
}
