package com.paragrav.ui.lifecycle

import android.app.Activity
import android.view.View
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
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
        if (theme != null) {
            theme.updateContext(activity)
            theme.applyToActivity(activity)
        }
        if (rootLayout != null) {
            rootLayout.setBackgroundColor(theme?.getBackgroundColor() ?: ThemeColors.COLOR_DARK)
        }
        splash?.refresh()
        if (host != null && theme != null) {
            theme.applyToWebView(host.getWebView())
        }
    }
}
