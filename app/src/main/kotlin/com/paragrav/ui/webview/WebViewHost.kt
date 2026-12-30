package com.paragrav.ui.webview

import android.content.Context
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge
import com.paragrav.oauth.OAuthManager
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.MainActivity
import com.paragrav.ui.download.FileDownloader
import com.paragrav.util.CoreUrl

/**
 * Builds and configures the single WebView that hosts *our* patched UI
 * (`assets/web/index.html`). The HTML is injected inline but based at the core's
 * loopback HTTP origin. The native object is exposed as `Android`.
 */
class WebViewHost @JvmOverloads constructor(
    private val context: Context,
    private val theme: ThemeManager,
    private val oauth: OAuthManager,
    private val bridge: AndroidBridge,
    fileChooserCallback: AgyWebChromeClient.FileChooserCallback? = null,
) {

    interface Listener {
        fun onPageFinished(url: String?)
        fun onRenderProcessGone(didCrash: Boolean) {}
    }

    private val webView: WebView = WebViewFactory.create(context, bridge, theme)
    private var listener: Listener? = null

    @Volatile
    private var destroyed: Boolean = false

    init {
        // The bundled UI needs a modern Chromium; report an old engine instead of
        // letting it fail silently. Never blocks, never throws, warns once per install.
        // Run off the main thread after WebViewFactory.create() so getCurrentWebViewPackage()
        // Binder IPC never delays startup frames.
        val appCtx = context.applicationContext ?: context
        Thread({
            WebViewCompatCheck.checkAndWarnOnce(appCtx)
        }, "AgyWebViewCompat").apply {
            isDaemon = true
            start()
        }
        webView.webChromeClient = AgyWebChromeClient(
            PopupWindowHandler(context, oauth),
            fileChooserCallback,
        )
        webView.webViewClient = AgyWebViewClient(
            context,
            oauth,
            LocalAssetServer(),
            bridge,
            object : Listener {
                override fun onPageFinished(url: String?) {
                    listener?.onPageFinished(url)
                }

                override fun onRenderProcessGone(didCrash: Boolean) {
                    listener?.onRenderProcessGone(didCrash)
                }
            },
            theme,
        )
        webView.setDownloadListener { url, userAgent, contentDisposition, mimetype, contentLength ->
            val act = MainActivity.activeActivity
            if (act != null) {
                FileDownloader.handleDownload(
                    act,
                    webView,
                    url,
                    userAgent,
                    contentDisposition,
                    mimetype,
                    contentLength,
                )
            }
        }
    }

    fun getWebView(): WebView = webView

    /** Releases WebView renderer caches; safe to call repeatedly. */
    fun freeMemory() {
        WebViewLifecycle.freeMemory(webView)
    }

    fun setListener(listener: Listener?) {
        this.listener = listener
    }

    fun markDestroyed() {
        destroyed = true
    }

    fun isDesktopMode(): Boolean = DesktopModePrefs.isDesktopMode(context)

    fun setDesktopMode(enabled: Boolean) {
        DesktopModePrefs.setDesktopMode(context, enabled)
        webView.post {
            if (destroyed) {
                return@post
            }
            try {
                WebSettingsFactory.applyDesktopMode(webView, enabled)
                // Re-inject our HTML document instead of webView.reload(): reloading a
                // loadDataWithBaseURL page fetches the raw server URL and drops all
                // injected boot globals (__APP_CONFIG__, native bridge token, CSP).
                loadApp()
            } catch (_: Throwable) {
            }
        }
    }

    /** Loads our asset UI with the app config injected ahead of every app script, or OpenCode Workbench when OpenCode engine is active. */
    fun loadApp() {
        if (destroyed) {
            return
        }
        if (com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(context) ==
            com.paragrav.engine.opencode.OpenCodePrefs.ENGINE_OPENCODE
        ) {
            val proxyPort = com.paragrav.engine.opencode.EngineManager.getProxyPort()
            if (proxyPort > 0) {
                val startUrl = com.paragrav.engine.opencode.EngineManager.getProxyStartUrl()
                    ?.takeIf { it.isNotEmpty() }
                    ?: "http://127.0.0.1:$proxyPort/"
                webView.stopLoading()
                webView.loadUrl(startUrl)
                return
            }
        }
        AppLoader.load(context, webView, theme, bridge)
    }

    companion object {
        @JvmField
        val DESKTOP_UA: String = WebSettingsFactory.DESKTOP_UA

        @JvmStatic
        fun startUrl(port: Int): String = CoreUrl.startUrl(port)

        @JvmStatic
        fun startUrl(port: Int, csrfToken: String?): String = CoreUrl.startUrl(port, csrfToken)
    }
}
