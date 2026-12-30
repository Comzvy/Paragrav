package com.paragrav.ui.lifecycle

import android.app.Activity
import android.content.res.Configuration
import android.view.View
import com.paragrav.theme.ActivityPainter
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.ThemeResolver
import com.paragrav.theme.WebViewPainter
import com.paragrav.ui.splash.SplashController
import com.paragrav.ui.webview.WebViewHost

/** Re-applies the resolved theme to the activity, splash and host WebView. */
object ThemeRefresher {

    @JvmStatic
    @JvmOverloads
    fun refresh(
        activity: Activity?,
        theme: ThemeManager?,
        rootLayout: View?,
        splash: SplashController?,
        host: WebViewHost?,
        config: Configuration? = null,
    ) {
        val ambient = AmbientThemePrefs.load(activity)
        val resolvedDark = when {
            ambient.enabled -> ambient.isDarkSurface
            theme != null && config != null -> ThemeResolver.isDark(theme.mode(), config, activity)
            theme != null -> theme.isDark()
            else -> true
        }
        val bg = if (ambient.enabled) {
            ambient.surfaceColor()
        } else if (theme != null && config != null) {
            if (resolvedDark) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT
        } else {
            theme?.getBackgroundColor() ?: ThemeColors.COLOR_DARK
        }
        if (theme != null) {
            theme.updateContext(activity)
            if (ambient.enabled) {
                ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
            } else if (config != null) {
                ActivityPainter.apply(activity, resolvedDark)
            } else {
                theme.applyToActivity(activity)
            }
        } else if (ambient.enabled) {
            ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
        }
        if (rootLayout != null) {
            rootLayout.setBackgroundColor(bg)
        }
        splash?.refresh()
        if (host != null) {
            if (ambient.enabled || config != null) {
                WebViewPainter.apply(host.getWebView(), bg)
            } else if (theme != null) {
                theme.applyToWebView(host.getWebView())
            }
        }
    }
}
