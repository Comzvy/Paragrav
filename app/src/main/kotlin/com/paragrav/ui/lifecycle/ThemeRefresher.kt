package com.paragrav.ui.lifecycle

import android.app.Activity
import android.view.View
import com.paragrav.theme.ActivityPainter
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.WebViewPainter
import com.paragrav.ui.splash.SplashController
import com.paragrav.ui.webview.WebViewHost

/** Re-applies the resolved theme to the activity, splash and host WebView. */
object ThemeRefresher {

    @JvmStatic
    fun refresh(
        activity: Activity?,
        theme: ThemeManager?,
        rootLayout: View?,
        splash: SplashController?,
        host: WebViewHost?,
    ) {
        val ambient = AmbientThemePrefs.load(activity)
        if (theme != null) {
            theme.updateContext(activity)
            if (ambient.enabled) {
                ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
            } else {
                theme.applyToActivity(activity)
            }
        } else if (ambient.enabled) {
            ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
        }
        if (rootLayout != null) {
            val bg = if (ambient.enabled) {
                ambient.surfaceColor()
            } else {
                theme?.getBackgroundColor() ?: ThemeColors.COLOR_DARK
            }
            rootLayout.setBackgroundColor(bg)
        }
        splash?.refresh()
        if (host != null) {
            if (ambient.enabled) {
                WebViewPainter.apply(host.getWebView(), ambient.surfaceColor())
            } else if (theme != null) {
                theme.applyToWebView(host.getWebView())
            }
        }
    }
}
