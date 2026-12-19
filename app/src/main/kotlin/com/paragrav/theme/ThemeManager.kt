package com.paragrav.theme

import android.app.Activity
import android.content.Context
import android.webkit.WebView

/**
 * Three user modes (system/dark/light) collapse to two real themes:
 * dark `#101010` and light `#ffffff`. Thin facade over the theme helpers.
 */
class ThemeManager(context: Context) {

    private val controller = ThemeController(context)

    fun updateContext(context: Context?) {
        controller.updateContext(context)
    }

    fun mode(): Int = controller.mode()

    /**
     * Persist and apply an explicit "system"/"light"/"dark" choice (from the Web UI).
     * Returns false for any other value. Also keeps the launcher in sync.
     */
    fun setTheme(theme: String?): Boolean = controller.setTheme(theme)

    fun setThemeByUser(theme: String?): Boolean = controller.setThemeByUser(theme)

    fun onVisualThemeChanged(visual: String?) {
        controller.onVisualThemeChanged(visual)
    }

    /** Effective theme as a "light"/"dark" string (system mode is resolved). */
    fun getTheme(): String = controller.getTheme()

    /** Raw OS theme as "light"/"dark", independent of the in-app mode. */
    fun getSystemTheme(): String = controller.getSystemTheme()

    fun isDark(): Boolean = controller.isDark()

    fun getBackgroundColor(): Int = controller.getBackgroundColor()

    fun getBackgroundHex(): String = controller.getBackgroundHex()

    fun getForegroundHex(): String = controller.getForegroundHex()

    fun applyLauncherIcon() {
        controller.applyLauncherIcon()
    }

    fun applyToActivity(activity: Activity?) {
        if (activity != null) {
            val ambient = AmbientThemePrefs.load(activity)
            if (ambient.enabled) {
                ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
            } else {
                ActivityPainter.apply(activity, controller.isDark())
            }
        }
    }

    fun applyToWebView(webView: WebView?) {
        val ambient = AmbientThemePrefs.load(webView?.context)
        val bg = if (ambient.enabled) {
            ambient.surfaceColor()
        } else {
            controller.getBackgroundColor()
        }
        WebViewPainter.apply(webView, bg)
    }
}
