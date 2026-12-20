package com.paragrav.ui.webview

import android.net.Uri
import android.os.Message
import android.util.Log
import android.webkit.ConsoleMessage
import android.webkit.PermissionRequest
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebView
import com.paragrav.ui.MainActivity
import com.paragrav.util.SensitiveDataRedactor
import com.paragrav.util.TrustedCoreOrigin
import java.lang.ref.WeakReference
import java.net.URI
import java.net.URISyntaxException

/**
 * Routes console output to logcat, popups to [PopupWindowHandler], and file chooser
 * and media permissions to [MainActivity].
 */
class AgyWebChromeClient private constructor(
    private val popupHandler: PopupWindowHandler,
    private val fileChooserCallback: FileChooserCallback?,
    private val remoteRelayScoped: Boolean,
    private val scopedRemoteRelayPort: Int,
) : WebChromeClient() {

    interface FileChooserCallback {
        fun onShowFileChooser(
            webView: WebView?,
            filePathCallback: ValueCallback<Array<Uri>>?,
            fileChooserParams: FileChooserParams?,
        ): Boolean
    }

    /**
     * Identifies the most recent chooser request, so a stale timeout cannot revoke the
     * access granted to a newer one.
     */
    private var chooserGeneration: Int = 0
    private var pendingResetWebView: WeakReference<WebView>? = null
    private var pendingResetRunnable: Runnable? = null

    constructor(
        popupHandler: PopupWindowHandler,
        fileChooserCallback: FileChooserCallback?,
    ) : this(popupHandler, fileChooserCallback, false, -1)

    constructor(popupHandler: PopupWindowHandler) : this(popupHandler, null, false, -1)

    override fun onConsoleMessage(cm: ConsoleMessage?): Boolean {
        if (cm != null) {
            val msg = SensitiveDataRedactor.redactLine(cm.message())
            val src = SensitiveDataRedactor.safeUrl(cm.sourceId())
            val line = cm.lineNumber()
            val lvl = cm.messageLevel()
            val tag = "AGY_JS"
            when (lvl) {
                ConsoleMessage.MessageLevel.ERROR -> Log.e(tag, "[$src:$line] $msg")
                ConsoleMessage.MessageLevel.WARNING -> Log.w(tag, "[$src:$line] $msg")
                else -> Log.i(tag, "[$src:$line] $msg")
            }
        }
        return true
    }

    override fun onCreateWindow(
        parent: WebView?,
        isDialog: Boolean,
        isUserGesture: Boolean,
        resultMsg: Message?,
    ): Boolean = popupHandler.handle(parent, isDialog, isUserGesture, resultMsg)

    override fun onShowFileChooser(
        webView: WebView?,
        filePathCallback: ValueCallback<Array<Uri>>?,
        fileChooserParams: FileChooserParams?,
    ): Boolean {
        // WebSettingsFactory keeps content:// access off by default; it is granted only for
        // the lifetime of one chooser request, because the picker hands back content:// URIs
        // that the page can only load while that access is enabled.
        val generation = ++chooserGeneration
        WebSettingsFactory.setFileChooserAccess(webView, true)
        scheduleChooserAccessReset(webView, generation)
        val scoped: ValueCallback<Array<Uri>> =
            ScopedFileChooserCallback(webView, filePathCallback, this, generation)
        if (fileChooserCallback != null) {
            val handled = fileChooserCallback.onShowFileChooser(webView, scoped, fileChooserParams)
            if (!handled) {
                WebSettingsFactory.setFileChooserAccess(webView, false)
            }
            return handled
        }
        val handled = super.onShowFileChooser(webView, scoped, fileChooserParams)
        if (!handled) {
            WebSettingsFactory.setFileChooserAccess(webView, false)
        }
        return handled
    }

    /** Last-resort reset so a chooser whose callback never fires cannot leave access on. */
    private fun scheduleChooserAccessReset(webView: WebView?, generation: Int) {
        cancelChooserAccessReset()
        if (webView == null) {
            return
        }
        val ref = WeakReference(webView)
        val task = Runnable {
            if (generation == chooserGeneration) {
                pendingResetRunnable = null
                pendingResetWebView = null
                WebSettingsFactory.setFileChooserAccess(ref.get(), false)
            }
        }
        pendingResetWebView = ref
        pendingResetRunnable = task
        webView.postDelayed(task, CHOOSER_ACCESS_TIMEOUT_MS)
    }

    private fun cancelChooserAccessReset() {
        val prevRunnable = pendingResetRunnable
        val prevView = pendingResetWebView?.get()
        pendingResetRunnable = null
        pendingResetWebView = null
        if (prevRunnable != null && prevView != null) {
            try {
                prevView.removeCallbacks(prevRunnable)
            } catch (_: Throwable) {
            }
        }
    }

    /**
     * Turns content:// access off again as soon as the picker delivers (or cancels).
     * A superseded request (one cancelled when a newer chooser opens) must not revoke the
     * access that the newer request granted, hence the generation check.
     */
    private class ScopedFileChooserCallback(
        webView: WebView?,
        private val delegate: ValueCallback<Array<Uri>>?,
        private val owner: AgyWebChromeClient,
        private val generation: Int,
    ) : ValueCallback<Array<Uri>> {
        private val webViewRef = WeakReference(webView)
        private var delivered: Boolean = false

        override fun onReceiveValue(value: Array<Uri>?) {
            if (!delivered) {
                delivered = true
                if (generation == owner.chooserGeneration) {
                    owner.cancelChooserAccessReset()
                    WebSettingsFactory.setFileChooserAccess(webViewRef.get(), false)
                }
            }
            delegate?.onReceiveValue(value)
        }
    }

    override fun onPermissionRequest(request: PermissionRequest?) {
        if (request == null) {
            return
        }
        val origin = request.origin
        val act = MainActivity.activeActivity
        if (act == null) {
            Log.w(
                TAG,
                "onPermissionRequest denied: no active MainActivity for origin=" +
                    SensitiveDataRedactor.safeUrl(origin?.toString()),
            )
            denyQuietly(request)
            return
        }
        if (remoteRelayScoped) {
            val activeRelayPort = act.getActiveRemoteRelayPort()
            if (scopedRemoteRelayPort <= 0 ||
                activeRelayPort != scopedRemoteRelayPort ||
                !isTrustedRemoteRelayOrigin(origin, scopedRemoteRelayPort)
            ) {
                Log.w(
                    TAG,
                    "onPermissionRequest denied untrusted remote origin=" +
                        SensitiveDataRedactor.safeUrl(origin?.toString()) +
                        " expectedRelayPort=$scopedRemoteRelayPort activeRelayPort=$activeRelayPort",
                )
                denyQuietly(request)
                return
            }
        } else {
            val expectedPort = act.getTrustedCorePort()
            if (!isTrustedPermissionOrigin(origin, expectedPort)) {
                Log.w(
                    TAG,
                    "onPermissionRequest denied untrusted origin=" +
                        SensitiveDataRedactor.safeUrl(origin?.toString()) +
                        " expectedPort=$expectedPort",
                )
                denyQuietly(request)
                return
            }
        }
        act.handleWebPermissionRequest(request)
    }

    override fun onPermissionRequestCanceled(request: PermissionRequest?) {
        super.onPermissionRequestCanceled(request)
        MainActivity.activeActivity?.cancelWebPermissionRequest(request)
    }

    companion object {
        private const val TAG = "WebViewHost"

        /** Upper bound for how long a pending chooser may keep content:// access enabled. */
        private const val CHOOSER_ACCESS_TIMEOUT_MS = 5 * 60 * 1000L

        /**
         * Creates a WebChromeClient for the Remote Desktop relay WebView, scoped strictly
         * to `http://127.0.0.1:<remoteRelayPort>` instead of the local core HTTPS origin.
         */
        @JvmStatic
        fun forRemoteRelayOrigin(
            popupHandler: PopupWindowHandler,
            fileChooserCallback: FileChooserCallback?,
            remoteRelayPort: Int,
        ): AgyWebChromeClient =
            AgyWebChromeClient(popupHandler, fileChooserCallback, true, remoteRelayPort)

        /**
         * Pure-JVM origin validation for WebView media permissions (usable on pure JVM tests
         * and Android runtime). Only the exact local core origin (`http://127.0.0.1:<port>`)
         * with no userInfo is trusted; arbitrary `http(s)://` iframes and other loopback ports
         * are denied.
         */
        @JvmStatic
        fun isTrustedOriginParts(
            scheme: String?,
            host: String?,
            userInfo: String?,
            port: Int,
            expectedPort: Int,
        ): Boolean =
            expectedPort in 1..65535 &&
                "http".equals(scheme, ignoreCase = true) &&
                "127.0.0.1" == host &&
                userInfo == null &&
                port == expectedPort

        /**
         * Pure-JVM origin URL validator for [PermissionRequest.getOrigin] string forms.
         * Rejects `null`, empty, control/whitespace characters, opaque URIs (`about:blank`,
         * `file:`, `javascript:`), userInfo-bearing authorities, and non-matching
         * schemes/hosts/ports.
         */
        @JvmStatic
        fun isTrustedPermissionOriginUrl(originUrl: String?, expectedPort: Int): Boolean {
            if (originUrl.isNullOrEmpty() || expectedPort !in 1..65535) {
                return false
            }
            for (i in 0 until originUrl.length) {
                val c = originUrl[i]
                if (c.code <= 0x20 || c.code == 0x7F) {
                    return false
                }
            }
            return try {
                val uri = URI(originUrl)
                if (uri.isOpaque || uri.rawUserInfo != null) {
                    return false
                }
                if ("127.0.0.1:$expectedPort" != uri.rawAuthority) {
                    return false
                }
                isTrustedOriginParts(uri.scheme, uri.host, uri.userInfo, uri.port, expectedPort)
            } catch (_: URISyntaxException) {
                false
            }
        }

        /** Android runtime origin check combining [TrustedCoreOrigin] and exact authority checks. */
        @JvmStatic
        fun isTrustedPermissionOrigin(origin: Uri?, expectedPort: Int): Boolean {
            if (origin == null || expectedPort !in 1..65535) {
                return false
            }
            if (!TrustedCoreOrigin.matches(origin, expectedPort)) {
                return false
            }
            if ("127.0.0.1:$expectedPort" != origin.encodedAuthority) {
                return false
            }
            return isTrustedOriginParts(
                origin.scheme,
                origin.host,
                origin.userInfo,
                origin.port,
                expectedPort,
            )
        }

        /**
         * Pure-JVM origin validation for the embedded Remote Desktop relay WebView
         * (`http://127.0.0.1:<expectedRelayPort>` with no userInfo).
         */
        @JvmStatic
        fun isTrustedRemoteRelayOriginParts(
            scheme: String?,
            host: String?,
            userInfo: String?,
            port: Int,
            expectedRelayPort: Int,
        ): Boolean =
            expectedRelayPort in 1..65535 &&
                "http".equals(scheme, ignoreCase = true) &&
                "127.0.0.1" == host &&
                userInfo == null &&
                port == expectedRelayPort

        /** Pure-JVM origin URL validator for the Remote Desktop relay origin. */
        @JvmStatic
        fun isTrustedRemoteRelayOriginUrl(originUrl: String?, expectedRelayPort: Int): Boolean {
            if (originUrl.isNullOrEmpty() || expectedRelayPort !in 1..65535) {
                return false
            }
            for (i in 0 until originUrl.length) {
                val c = originUrl[i]
                if (c.code <= 0x20 || c.code == 0x7F) {
                    return false
                }
            }
            return try {
                val uri = URI(originUrl)
                if (uri.isOpaque || uri.rawUserInfo != null) {
                    return false
                }
                if ("127.0.0.1:$expectedRelayPort" != uri.rawAuthority) {
                    return false
                }
                isTrustedRemoteRelayOriginParts(
                    uri.scheme,
                    uri.host,
                    uri.userInfo,
                    uri.port,
                    expectedRelayPort,
                )
            } catch (_: URISyntaxException) {
                false
            }
        }

        /** Android runtime origin validator for the Remote Desktop relay WebView. */
        @JvmStatic
        fun isTrustedRemoteRelayOrigin(origin: Uri?, expectedRelayPort: Int): Boolean {
            if (origin == null || expectedRelayPort !in 1..65535) {
                return false
            }
            if ("127.0.0.1:$expectedRelayPort" != origin.encodedAuthority) {
                return false
            }
            return isTrustedRemoteRelayOriginParts(
                origin.scheme,
                origin.host,
                origin.userInfo,
                origin.port,
                expectedRelayPort,
            )
        }

        /**
         * Pure-JVM validator for [MainActivity]: trusts the local core HTTPS origin or,
         * only while the RemoteRelayServer is running, its exact bound loopback HTTP origin.
         */
        @JvmStatic
        fun isTrustedAppPermissionOriginUrl(
            originUrl: String?,
            coreHttpsPort: Int,
            activeRemoteRelayPort: Int,
        ): Boolean =
            isTrustedPermissionOriginUrl(originUrl, coreHttpsPort) ||
                (activeRemoteRelayPort > 0 && isTrustedRemoteRelayOriginUrl(originUrl, activeRemoteRelayPort))

        /** Android runtime validator for [MainActivity] permission handling. */
        @JvmStatic
        fun isTrustedAppPermissionOrigin(
            origin: Uri?,
            coreHttpsPort: Int,
            activeRemoteRelayPort: Int,
        ): Boolean =
            isTrustedPermissionOrigin(origin, coreHttpsPort) ||
                (activeRemoteRelayPort > 0 && isTrustedRemoteRelayOrigin(origin, activeRemoteRelayPort))

        private fun denyQuietly(request: PermissionRequest) {
            try {
                request.deny()
            } catch (t: Throwable) {
                Log.w(TAG, "onPermissionRequest deny failed: ${t.message}")
            }
        }
    }
}
