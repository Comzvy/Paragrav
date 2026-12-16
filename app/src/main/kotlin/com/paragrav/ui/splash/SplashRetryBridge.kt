package com.paragrav.ui.splash

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.webkit.JavascriptInterface
import android.webkit.WebView

/** JS bridge named `SplashRetry`; its `retry()` calls back on the main thread. */
object SplashRetryBridge {

    const val RETRY_BRIDGE = "SplashRetry"

    @Volatile
    private var mainHandler: Handler? = null

    private fun mainHandler(): Handler {
        var h = mainHandler
        if (h == null) {
            synchronized(SplashRetryBridge::class.java) {
                h = mainHandler
                if (h == null) {
                    h = Handler(Looper.getMainLooper())
                    mainHandler = h
                }
            }
        }
        return h!!
    }

    /** Binds the retry and log export bridge to the splash WebView. */
    @JvmStatic
    fun bind(splashView: WebView?, context: Context?, listener: SplashRetryListener?) {
        if (splashView == null) {
            return
        }
        splashView.addJavascriptInterface(Bridge(context, listener), RETRY_BRIDGE)
    }

    @JvmStatic
    fun bind(splashView: WebView?, listener: SplashRetryListener?) {
        bind(splashView, null, listener)
    }

    private class Bridge(
        private val context: Context?,
        private val listener: SplashRetryListener?,
    ) {
        @JavascriptInterface
        fun retry() {
            mainHandler().post {
                try {
                    listener?.onRetry()
                } catch (_: Exception) {
                }
            }
        }

        @JavascriptInterface
        fun copyLogs() {
            mainHandler().post {
                LogExporter.copyToClipboard(context)
            }
        }

        @JavascriptInterface
        fun saveLogs() {
            mainHandler().post {
                LogExporter.saveAndShare(context)
            }
        }
    }
}
