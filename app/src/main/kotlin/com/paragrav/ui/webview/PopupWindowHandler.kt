package com.paragrav.ui.webview

import android.annotation.SuppressLint
import android.annotation.TargetApi
import android.app.Activity
import android.content.Context
import android.graphics.Bitmap
import android.net.http.SslError
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.util.Log
import android.view.View
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import com.paragrav.oauth.OAuthManager
import com.paragrav.util.SensitiveDataRedactor
import java.lang.ref.WeakReference
import java.net.URI
import java.net.URISyntaxException
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Handles `window.open`: the popup is a transient, sandboxed WebView whose
 * valid `http(s)` navigations are handed off to the external browser (Google
 * blocks WebView OAuth) and whose WebView is always destroyed on redirect, close,
 * blocked scheme, TLS error, or idle timeout.
 */
class PopupWindowHandler(
    private val context: Context?,
    private val oauth: OAuthManager?,
) {

    internal enum class PopupUrlAction {
        ALLOW_BLANK,
        OPEN_EXTERNAL,
        BLOCK,
    }

    fun handle(
        parent: WebView?,
        isDialog: Boolean,
        isUserGesture: Boolean,
        resultMsg: Message?,
    ): Boolean {
        Log.i(TAG, "onCreateWindow isDialog=$isDialog isUserGesture=$isUserGesture")
        if (!isUserGesture) {
            Log.w(TAG, "onCreateWindow blocked non-user-gesture popup (isDialog=$isDialog)")
            return false
        }
        val ctx = context
        val oauthMgr = oauth
        val transport = resultMsg?.obj as? WebView.WebViewTransport
        if (ctx == null || oauthMgr == null || transport == null) {
            return false
        }
        if (ctx is Activity && (ctx.isFinishing || ctx.isDestroyed)) {
            return false
        }
        if (activePopups.incrementAndGet() > MAX_ACTIVE_POPUPS) {
            activePopups.decrementAndGet()
            Log.w(TAG, "onCreateWindow blocked: active popup limit reached")
            return false
        }

        val popup = try {
            WebView(ctx)
        } catch (t: Throwable) {
            activePopups.decrementAndGet()
            Log.w(TAG, "onCreateWindow failed creating transient WebView: ${t.message}")
            return false
        }
        configurePopupSettings(popup.settings)

        val ctxRef = WeakReference(ctx)
        val parentRef = WeakReference(parent)
        val mainHandler = sharedMainHandler()
        val opened = AtomicBoolean(false)
        val destroyed = AtomicBoolean(false)
        val timeoutRef = arrayOfNulls<Runnable>(1)
        val detachListenerRef = arrayOfNulls<View.OnAttachStateChangeListener>(1)

        val cleanup = Runnable {
            if (!destroyed.compareAndSet(false, true)) {
                return@Runnable
            }
            activePopups.decrementAndGet()
            val timeout = timeoutRef[0]
            if (timeout != null) {
                mainHandler.removeCallbacks(timeout)
            }
            val detachListener = detachListenerRef[0]
            val p = parentRef.get()
            if (detachListener != null && p != null) {
                try {
                    p.removeOnAttachStateChangeListener(detachListener)
                } catch (_: Exception) {
                }
            }
            try {
                popup.stopLoading()
            } catch (_: Exception) {
            }
            try {
                popup.webChromeClient = null
                popup.webViewClient = WebViewClient()
                popup.destroy()
            } catch (_: Exception) {
            }
        }

        if (parent != null) {
            val detachListener = object : View.OnAttachStateChangeListener {
                override fun onViewAttachedToWindow(v: View) {}
                override fun onViewDetachedFromWindow(v: View) {
                    cleanup.run()
                }
            }
            detachListenerRef[0] = detachListener
            try {
                parent.addOnAttachStateChangeListener(detachListener)
            } catch (_: Exception) {
            }
        }

        timeoutRef[0] = cleanup
        mainHandler.postDelayed(cleanup, POPUP_TIMEOUT_MS)

        popup.webChromeClient = object : WebChromeClient() {
            override fun onCloseWindow(window: WebView?) {
                cleanup.run()
            }
        }

        popup.webViewClient = object : WebViewClient() {
            private fun interceptUrl(v: WebView?, url: String?, source: String): Boolean {
                val action = classifyPopupUrl(url)
                if (action == PopupUrlAction.ALLOW_BLANK) {
                    return false
                }
                if (action == PopupUrlAction.OPEN_EXTERNAL) {
                    val sanitizedUrl = url!!.trim()
                    Log.i(
                        TAG,
                        "popup $source -> external browser url=${SensitiveDataRedactor.safeUrl(sanitizedUrl)}",
                    )
                    if (opened.compareAndSet(false, true)) {
                        val liveCtx = ctxRef.get()
                        if (liveCtx != null && (liveCtx !is Activity || (!liveCtx.isFinishing && !liveCtx.isDestroyed))) {
                            oauthMgr.openInBrowser(liveCtx, sanitizedUrl)
                        }
                    }
                    cleanup.run()
                    return true
                }
                Log.w(TAG, "popup $source blocked unsafe url=${SensitiveDataRedactor.safeUrl(url)}")
                cleanup.run()
                return true
            }

            override fun shouldOverrideUrlLoading(v: WebView?, request: WebResourceRequest?): Boolean {
                val url = request?.url?.toString()
                return interceptUrl(v, url, "shouldOverrideUrlLoading")
            }

            @Deprecated("Deprecated in Java")
            @Suppress("OVERRIDE_DEPRECATION")
            override fun shouldOverrideUrlLoading(v: WebView?, url: String?): Boolean =
                interceptUrl(v, url, "shouldOverrideUrlLoading(deprecated)")

            override fun onPageStarted(v: WebView?, url: String?, favicon: Bitmap?) {
                interceptUrl(v, url, "onPageStarted")
            }

            override fun onReceivedSslError(v: WebView?, sslHandler: SslErrorHandler?, error: SslError?) {
                Log.w(TAG, "popup rejecting TLS error url=${SensitiveDataRedactor.safeUrl(error?.url)}")
                sslHandler?.cancel()
                cleanup.run()
            }

            @TargetApi(Build.VERSION_CODES.O)
            override fun onRenderProcessGone(v: WebView?, detail: RenderProcessGoneDetail?): Boolean {
                Log.w(TAG, "popup WebView renderer gone (didCrash=${detail?.didCrash()})")
                cleanup.run()
                return true
            }
        }

        transport.webView = popup
        resultMsg.sendToTarget()
        return true
    }

    companion object {
        private const val TAG = "WebViewHost"
        internal const val POPUP_TIMEOUT_MS = 15_000L
        private const val MAX_ACTIVE_POPUPS = 4
        private val activePopups = AtomicInteger(0)

        @Volatile
        private var cachedMainHandler: Handler? = null

        private fun sharedMainHandler(): Handler {
            cachedMainHandler?.let { return it }
            return synchronized(this) {
                cachedMainHandler ?: Handler(Looper.getMainLooper()).also { cachedMainHandler = it }
            }
        }

        /**
         * Pure-JVM popup URL classification: allows `about:blank` as an initial
         * placeholder, forwards valid non-credential `http://`/`https://` URLs
         * to the external browser, and blocks `file://`, `javascript:`,
         * `content://`, `data:`, `intent:`, control chars, and malformed URLs.
         */
        @JvmStatic
        internal fun classifyPopupUrl(rawUrl: String?): PopupUrlAction {
            if (rawUrl.isNullOrEmpty()) {
                return PopupUrlAction.BLOCK
            }
            for (i in 0 until rawUrl.length) {
                val c = rawUrl[i]
                if (c.code < 0x20 || c.code == 0x7F) {
                    return PopupUrlAction.BLOCK
                }
            }
            val trimmed = rawUrl.trim()
            if (trimmed.isEmpty()) {
                return PopupUrlAction.BLOCK
            }
            if ("about:blank".equals(trimmed, ignoreCase = true)) {
                return PopupUrlAction.ALLOW_BLANK
            }
            var cut = trimmed.length
            val q = trimmed.indexOf('?')
            if (q >= 0 && q < cut) {
                cut = q
            }
            val h = trimmed.indexOf('#')
            if (h >= 0 && h < cut) {
                cut = h
            }
            val prefix = trimmed.substring(0, cut)
            for (i in 0 until prefix.length) {
                if (prefix[i].code <= 0x20) {
                    return PopupUrlAction.BLOCK
                }
            }
            return try {
                val uri = URI(prefix)
                if (uri.isOpaque || uri.rawUserInfo != null) {
                    return PopupUrlAction.BLOCK
                }
                val scheme = uri.scheme
                if (!("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true))) {
                    return PopupUrlAction.BLOCK
                }
                val lower = prefix.lowercase(Locale.US)
                if (!(lower.startsWith("http://") || lower.startsWith("https://"))) {
                    return PopupUrlAction.BLOCK
                }
                val authority = uri.rawAuthority
                if (authority.isNullOrEmpty() || authority.indexOf('@') >= 0) {
                    return PopupUrlAction.BLOCK
                }
                val host = uri.host
                if (host.isNullOrEmpty()) {
                    return PopupUrlAction.BLOCK
                }
                PopupUrlAction.OPEN_EXTERNAL
            } catch (_: URISyntaxException) {
                PopupUrlAction.BLOCK
            }
        }

        @JvmStatic
        @SuppressLint("SetJavaScriptEnabled")
        internal fun configurePopupSettings(settings: WebSettings?) {
            if (settings == null) {
                return
            }
            settings.javaScriptEnabled = true
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            @Suppress("DEPRECATION")
            settings.allowFileAccessFromFileURLs = false
            @Suppress("DEPRECATION")
            settings.allowUniversalAccessFromFileURLs = false
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            settings.setSupportMultipleWindows(false)
            settings.javaScriptCanOpenWindowsAutomatically = false
            settings.setGeolocationEnabled(false)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                settings.safeBrowsingEnabled = true
            }
        }
    }
}
