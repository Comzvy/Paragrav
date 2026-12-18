package com.paragrav.ui.lifecycle

import android.app.Activity
import android.os.SystemClock
import android.webkit.WebView
import android.widget.Toast
import com.paragrav.ui.MainActivity

/**
 * Back handling:
 * 1. Dismiss open WebView modals/overlays/drawers via `window.__agHandleAndroidBack()`.
 * 2. Walk WebView navigation history if available.
 * 3. Require a double-back-press within 2 seconds before minimizing/exiting the app.
 */
object BackNavigator {

    private const val EXIT_CONFIRM_WINDOW_MS = 2000L

    @Volatile
    private var lastBackPressMs: Long = 0L

    /** Returns true when the back press was consumed (always handled asynchronously when WebView exists). */
    fun handle(activity: Activity?, webView: WebView?, fallbackBackAction: () -> Unit): Boolean =
        handle(activity, webView, Runnable { fallbackBackAction() })

    /** Returns true when the back press was consumed (always handled asynchronously when WebView exists). */
    @JvmStatic
    fun handle(activity: Activity?, webView: WebView?, fallbackBackAction: Runnable?): Boolean {
        if (webView == null) {
            return false
        }
        return try {
            webView.evaluateJavascript(
                "(function(){try{return !!(window.__agHandleAndroidBack&&window.__agHandleAndroidBack());}catch(e){return false;}})()"
            ) { value ->
                if (activity != null && (activity.isFinishing || activity.isDestroyed)) {
                    return@evaluateJavascript
                }
                if ("true" == value) {
                    return@evaluateJavascript
                }
                val navigatedBack = try {
                    if (webView.canGoBack()) {
                        webView.goBack()
                        true
                    } else {
                        false
                    }
                } catch (_: Throwable) {
                    false
                }
                if (navigatedBack) {
                    return@evaluateJavascript
                }
                val now = SystemClock.elapsedRealtime()
                if (now - lastBackPressMs < EXIT_CONFIRM_WINDOW_MS) {
                    lastBackPressMs = 0L
                    try {
                        if (fallbackBackAction != null) {
                            fallbackBackAction.run()
                        } else {
                            activity?.moveTaskToBack(true)
                        }
                    } catch (_: Throwable) {
                    }
                } else {
                    lastBackPressMs = now
                    if (activity != null && !activity.isFinishing && !activity.isDestroyed) {
                        try {
                            val toastCtx = activity.applicationContext ?: activity
                            Toast.makeText(toastCtx, "Press back again to exit", Toast.LENGTH_SHORT).show()
                        } catch (_: Throwable) {
                        }
                    }
                }
            }
            true
        } catch (_: Throwable) {
            try {
                if (webView.canGoBack()) {
                    webView.goBack()
                    true
                } else {
                    false
                }
            } catch (_: Throwable) {
                false
            }
        }
    }

    /** Legacy overload for compatibility. */
    @JvmStatic
    fun handle(webView: WebView?): Boolean = handle(MainActivity.activeActivity, webView, null)
}
