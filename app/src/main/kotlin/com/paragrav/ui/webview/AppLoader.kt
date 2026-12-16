package com.paragrav.ui.webview

import android.content.Context
import android.util.Log
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.util.AssetReader

/**
 * Loads our asset UI (`assets/web/index.html`) with the app config injected
 * ahead of every app script, based at the core's https origin so relative
 * assets and ConnectRPC are same-origin.
 */
object AppLoader {

    private const val TAG = "WebViewHost"
    private const val APP_ASSET = "web/index.html"

    @JvmStatic
    fun load(context: Context, webView: WebView, theme: ThemeManager?, bridge: AndroidBridge) {
        val html = AssetReader.readString(context, APP_ASSET)
        if (html == null) {
            Log.e(TAG, "cannot read $APP_ASSET; UI not loaded")
            return
        }
        val port = bridge.getEnginePort()
        // Paint the WebView in the persisted theme BEFORE loading so any frame
        // shown under the fading splash matches the in-app background (no
        // white/dark mismatch flash).
        theme?.applyToWebView(webView)
        val hostTheme = when (theme?.mode()) {
            ThemeColors.MODE_DARK -> "dark"
            ThemeColors.MODE_LIGHT -> "light"
            else -> "system"
        }
        val origin = "https://127.0.0.1:$port/"
        val defaultThemeParam = if (hostTheme == "system") "&defaultThemeMode=system" else ""
        val appUrl = "$origin?hostTheme=$hostTheme$defaultThemeParam&wsTransport=3"
        val assetVersion = LocalAssetServer.computeAssetVersion(context)
        webView.stopLoading()
        webView.loadDataWithBaseURL(
            appUrl,
            AppHtmlInjector.inject(html, bridge, theme, assetVersion),
            "text/html",
            "UTF-8",
            appUrl,
        )
    }
}
