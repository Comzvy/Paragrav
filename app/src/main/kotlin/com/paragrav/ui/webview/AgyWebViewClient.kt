package com.paragrav.ui.webview

import android.annotation.TargetApi
import android.content.Context
import android.os.Build
import android.graphics.Bitmap
import android.net.Uri
import android.net.http.SslError
import android.util.Log
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import com.paragrav.ai.AiModelManager
import com.paragrav.bridge.AndroidBridge
import com.paragrav.oauth.OAuthManager
import com.paragrav.theme.ThemeManager
import com.paragrav.util.SensitiveDataRedactor
import com.paragrav.util.TrustedCoreOrigin
import java.io.ByteArrayInputStream
import java.nio.charset.StandardCharsets
import java.util.Locale

/** WebView client: OAuth interception, loopback HTTP/TLS, and static asset serving. */
class AgyWebViewClient @JvmOverloads constructor(
    private val context: Context,
    private val oauth: OAuthManager,
    private val assetServer: LocalAssetServer,
    private val bridge: AndroidBridge?,
    private val listener: WebViewHost.Listener?,
    private val theme: ThemeManager? = null,
) : WebViewClient() {

    private val sidecarProxy = SidecarAuthProxy()

    override fun onReceivedError(v: WebView?, req: WebResourceRequest?, err: WebResourceError?) {
        if (req != null && req.url != null) {
            Log.w(
                TAG,
                "Resource load error: ${SensitiveDataRedactor.safeUrl(req.url.toString())} " +
                    "err=${err?.description ?: "unknown"}",
            )
        }
    }

    override fun shouldOverrideUrlLoading(v: WebView?, request: WebResourceRequest?): Boolean {
        if (request == null || request.url == null) {
            return true
        }
        val uri = request.url
        Log.i(TAG, "shouldOverrideUrlLoading url=${SensitiveDataRedactor.safeUrl(uri.toString())}")
        if (!request.isForMainFrame) {
            // Allow HTTPS, about:, and local loopback HTTP plugin sidecar iframes
            // (e.g. Swarm, Device Hub, Compose Preview) while refusing external HTTP
            // and file/javascript/intent subframes.
            val scheme = uri.scheme
            if ("https".equals(scheme, ignoreCase = true) || "about".equals(scheme, ignoreCase = true)) {
                return false
            }
            if ("http".equals(scheme, ignoreCase = true) && isLoopbackHost(uri.host)) {
                return false
            }
            return true
        }
        return handleNavigation(v, uri.toString())
    }

    @Deprecated("Deprecated in Java")
    @Suppress("OVERRIDE_DEPRECATION")
    override fun shouldOverrideUrlLoading(v: WebView?, url: String?): Boolean {
        Log.i(TAG, "shouldOverrideUrlLoading(deprecated) url=${SensitiveDataRedactor.safeUrl(url)}")
        return handleNavigation(v, url)
    }

    private fun trustedEnginePorts(): IntArray {
        val openCodeActive = com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(context) ==
            com.paragrav.engine.opencode.OpenCodePrefs.ENGINE_OPENCODE
        val primary = if (openCodeActive) {
            com.paragrav.engine.opencode.EngineManager.getProxyPort().takeIf { it > 0 }
                ?: bridge?.getEnginePort() ?: 0
        } else {
            bridge?.getEnginePort() ?: 0
        }
        return intArrayOf(primary)
    }

    private fun handleNavigation(v: WebView?, url: String?): Boolean {
        if (url.isNullOrEmpty() || url == "about:blank") {
            return false
        }
        val enginePort = trustedEnginePorts()[0]
        try {
            val uri = Uri.parse(url)
            if (!TrustedCoreOrigin.matches(uri, enginePort)) {
                val scheme = uri.scheme
                if ("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true)) {
                    // Do not open internal backend API endpoints in external browser
                    if (url.contains("googleapis.com/oauth2/v2/userinfo") ||
                        url.contains("googleapis.com/auth")
                    ) {
                        return true
                    }
                    Log.i(TAG, "non-core navigation -> external browser: ${SensitiveDataRedactor.safeUrl(url)}")
                    oauth.openInBrowser(context, url)
                }
                // Never fall through to render a non-core top-level document in
                // the WebView if no browser handler is installed.
                return true
            }
        } catch (e: Exception) {
            Log.w(TAG, "cannot parse uri: ${SensitiveDataRedactor.safeUrl(url)}", e)
            return true
        }
        return oauth.intercept(context, url)
    }

    /**
     * Server-side (3xx) redirects do not always reach shouldOverrideUrlLoading;
     * only the exact core origin may remain in the bridge-enabled WebView.
     */
    override fun onPageStarted(v: WebView?, url: String?, favicon: Bitmap?) {
        bridge?.resetTerminalContext()
        if (url.isNullOrEmpty() || url == "about:blank") {
            return
        }
        val enginePort = trustedEnginePorts()[0]
        try {
            val uri = Uri.parse(url)
            if (!TrustedCoreOrigin.matches(uri, enginePort)) {
                Log.i(TAG, "onPageStarted intercepted non-core url: ${SensitiveDataRedactor.safeUrl(url)}")
                v?.stopLoading()
                val scheme = uri.scheme
                if ("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true)) {
                    if (!url.contains("googleapis.com/oauth2/v2/userinfo") &&
                        !url.contains("googleapis.com/auth")
                    ) {
                        oauth.openInBrowser(context, url)
                    }
                }
                return
            }
        } catch (_: Exception) {
            v?.stopLoading()
            return
        }
        if (oauth.intercept(context, url)) {
            Log.i(TAG, "onPageStarted stopped auth url=${SensitiveDataRedactor.safeUrl(url)}")
            v?.stopLoading()
        }
    }

    override fun onReceivedSslError(v: WebView?, handler: SslErrorHandler?, error: SslError?) {
        Log.w(TAG, "rejecting TLS error in WebView: ${SensitiveDataRedactor.safeUrl(error?.url)}")
        // The embedded core certificate is trusted through network_security_config.
        // Any remaining TLS error is unexpected and must fail closed.
        handler?.cancel()
    }

    override fun shouldInterceptRequest(v: WebView?, request: WebResourceRequest?): WebResourceResponse? {
        if (request == null || request.url == null) {
            return null
        }
        val enginePort = bridge?.getEnginePort() ?: 0
        if (bridge != null &&
            request.isForMainFrame &&
            "GET".equals(request.method, ignoreCase = true) &&
            TrustedCoreOrigin.matches(request.url, enginePort)
        ) {
            val reqPath = request.url.path ?: "/"
            if (reqPath.isEmpty() || reqPath == "/" || reqPath == "/index.html") {
                val injected = AppLoader.buildInjectedHtml(context, theme, bridge)
                if (injected != null) {
                    val bytes = injected.toByteArray(StandardCharsets.UTF_8)
                    val headers = LocalAssetServer.buildResponseHeaders(
                        reqPath.ifEmpty { "/" },
                        request.url.query,
                        bytes.size.toLong(),
                        enginePort,
                    )
                    Log.i(TAG, "Injected boot config on main-frame reload: ${SensitiveDataRedactor.safeUrl(request.url.toString())}")
                    return WebResourceResponse("text/html", "UTF-8", 200, "OK", headers, ByteArrayInputStream(bytes))
                }
            }
        }
        val localAsset = assetServer.intercept(context, request.url, request.method, enginePort)
        if (localAsset != null) {
            return localAsset
        }
        return sidecarProxy.intercept(
            request,
            enginePort,
            AiModelManager.resolveGatewayPort(context),
        )
    }

    @Deprecated("Deprecated in Java")
    @Suppress("OVERRIDE_DEPRECATION")
    override fun shouldInterceptRequest(v: WebView?, url: String?): WebResourceResponse? {
        if (url == null) {
            return null
        }
        return try {
            assetServer.intercept(context, Uri.parse(url), "GET", bridge?.getEnginePort() ?: 0)
        } catch (_: Exception) {
            null
        }
    }

    override fun onPageFinished(v: WebView?, url: String?) {
        listener?.onPageFinished(url)
    }

    @TargetApi(Build.VERSION_CODES.O)
    override fun onRenderProcessGone(v: WebView?, detail: RenderProcessGoneDetail?): Boolean {
        val didCrash = detail?.didCrash() == true
        Log.e(TAG, "Main WebView render process gone (didCrash=$didCrash); recovering")
        listener?.onRenderProcessGone(didCrash)
        return true
    }

    companion object {
        private const val TAG = "WebViewHost"

        private fun isLoopbackHost(host: String?): Boolean {
            if (host == null) {
                return false
            }
            val h = host.lowercase(Locale.US)
            return "localhost" == h || "127.0.0.1" == h || "::1" == h || "[::1]" == h
        }
    }
}
