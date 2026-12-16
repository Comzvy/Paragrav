package com.paragrav.ui.webview

import android.annotation.SuppressLint
import android.os.Build
import android.util.Log
import android.webkit.CookieManager
import android.webkit.WebSettings
import android.webkit.WebView
import com.paragrav.runtime.RuntimeConfig

/** Applies the full WebView settings profile (desktop UA, file access, TLS). */
object WebSettingsFactory {

    private const val TAG = "WebViewHost"

    @JvmField
    val DESKTOP_UA: String =
        "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) " +
            "Chrome/130.0.0.0 Safari/537.36 Paragrav/${RuntimeConfig.CORE_VERSION}"

    private var defaultUserAgent: String? = null

    @JvmStatic
    @SuppressLint("SetJavaScriptEnabled")
    fun configure(view: WebView) {
        val settings = view.settings
        if (defaultUserAgent == null) {
            defaultUserAgent = settings.userAgentString
        }
        // LOAD_DEFAULT allows standard WebView caching for HTTP responses while
        // respecting Cache-Control: no-store on HTML and dynamic paths.
        settings.cacheMode = WebSettings.LOAD_DEFAULT
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        @Suppress("DEPRECATION")
        settings.databaseEnabled = true
        settings.setSupportZoom(true)
        settings.builtInZoomControls = true
        settings.displayZoomControls = false
        settings.setSupportMultipleWindows(true)
        settings.javaScriptCanOpenWindowsAutomatically = true
        settings.mediaPlaybackRequiresUserGesture = false

        val desktop = DesktopModePrefs.isDesktopMode(view.context)
        applyDesktopMode(view, desktop)

        // The app document uses its pinned HTTPS loopback origin; file:// access
        // and HTTP mixed content are not needed and expand the bridge attack surface.
        settings.allowFileAccess = false
        // Content access is only needed while a file chooser is in flight; keep it off
        // by default so the app origin cannot read arbitrary content:// providers.
        // The chooser path re-enables it through setFileChooserAccess(...).
        settings.allowContentAccess = false
        @Suppress("DEPRECATION")
        settings.allowFileAccessFromFileURLs = false
        @Suppress("DEPRECATION")
        settings.allowUniversalAccessFromFileURLs = false
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            CookieManager.getInstance().setAcceptThirdPartyCookies(view, true)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            settings.safeBrowsingEnabled = true
        }
        // Offscreen preraster: keeps tiles GPU-ready off the main thread (API 23+).
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            try {
                settings.offscreenPreRaster = true
            } catch (e: Exception) {
                Log.w(TAG, "setOffscreenPreRaster failed", e)
            }
        }
    }

    /**
     * Scoped content:// access for the file-chooser window only: enable before
     * launching the picker, disable again once the result has been delivered.
     */
    @JvmStatic
    fun setFileChooserAccess(view: WebView?, allowed: Boolean) {
        if (view == null) {
            return
        }
        try {
            view.settings.allowContentAccess = allowed
        } catch (t: Throwable) {
            Log.w(TAG, "setAllowContentAccess($allowed) failed", t)
        }
    }

    @JvmStatic
    fun applyDesktopMode(view: WebView, desktop: Boolean) {
        val settings = view.settings
        if (defaultUserAgent == null) {
            defaultUserAgent = settings.userAgentString
        }
        settings.userAgentString = if (desktop) DESKTOP_UA else defaultUserAgent
        settings.useWideViewPort = desktop
        settings.loadWithOverviewMode = desktop
    }
}
