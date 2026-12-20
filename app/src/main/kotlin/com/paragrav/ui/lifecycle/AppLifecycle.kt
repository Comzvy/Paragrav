package com.paragrav.ui.lifecycle

import android.content.ComponentCallbacks2
import android.os.Handler
import android.webkit.WebView
import com.paragrav.ui.webview.WebViewHost
import com.paragrav.ui.webview.WebViewLifecycle

/** Activity lifecycle glue: WebView resume/suspend, trim-memory and handler teardown. */
object AppLifecycle {

    @JvmStatic
    fun resume(webView: WebView?) {
        WebViewLifecycle.resume(webView)
    }

    @JvmStatic
    fun resumeWithoutHostEvent(webView: WebView?) {
        WebViewLifecycle.resumeWithoutHostEvent(webView)
    }

    @JvmStatic
    fun dispatchHostResume(webView: WebView?) {
        WebViewLifecycle.dispatchHostResume(webView)
    }

    @JvmStatic
    fun resumeTimersOnly(webView: WebView?) {
        WebViewLifecycle.resumeTimersOnly(webView)
    }

    @JvmStatic
    fun pause(webView: WebView?) {
        WebViewLifecycle.pause(webView)
    }

    @JvmStatic
    fun pause(webView: WebView?, pauseTimersAndView: Boolean) {
        WebViewLifecycle.pause(webView, pauseTimersAndView)
    }

    @JvmStatic
    fun suspendIdle(webView: WebView?) {
        WebViewLifecycle.suspendIdle(webView)
    }

    @JvmStatic
    fun trimMemory(level: Int, handler: Handler?, host: WebViewHost?) {
        if (level >= ComponentCallbacks2.TRIM_MEMORY_MODERATE && host != null && handler != null) {
            handler.post { host.freeMemory() }
        }
    }

    @JvmStatic
    fun destroy(handler: Handler?) {
        handler?.removeCallbacksAndMessages(null)
    }
}
