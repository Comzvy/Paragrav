package com.paragrav.ui.webview

import android.util.Log
import android.webkit.WebView

/**
 * WebView resume/pause/timer/memory lifecycle, kept out of the activity.
 *
 * Pauses the WebView ([WebView.onPause] + [WebView.pauseTimers])
 * when the app moves to the background and is genuinely idle (no active Voice
 * Mode, AI/proxy streaming, Remote Desktop session, or pending runtime permission
 * prompt), and resumes cleanly ([WebView.resumeTimers] + [WebView.onResume])
 * on return to the foreground.
 */
object WebViewLifecycle {

    private const val TAG = "WebViewHost"

    /**
     * Pure-JVM decision predicate: returns `true` when it is safe to pause
     * WebView JS timers and rendering while the app is backgrounded.
     */
    @JvmStatic
    fun shouldPauseTimers(
        hasActiveVoice: Boolean,
        hasActiveStream: Boolean,
        hasActiveRemoteDesktop: Boolean,
        hasPendingPermission: Boolean,
    ): Boolean = !hasActiveVoice && !hasActiveStream && !hasActiveRemoteDesktop && !hasPendingPermission

    /**
     * Pure-JVM decision predicate: returns `true` when `onWindowFocusChanged(true)`
     * should emit a deferred `agy:host-resume` after `onResume()` ran while the
     * Android keyguard was still locked.
     */
    @JvmStatic
    fun shouldDispatchDeferredKeyguardResume(
        hasFocus: Boolean,
        resumeDeferredForKeyguard: Boolean,
        localWorkspaceForeground: Boolean,
    ): Boolean = hasFocus && resumeDeferredForKeyguard && localWorkspaceForeground

    /** Resume timers and WebView rendering and notify the page the host is back in front. */
    @JvmStatic
    fun resume(webView: WebView?) {
        if (webView == null) {
            return
        }
        resumeWithoutHostEvent(webView)
        dispatchHostResume(webView)
    }

    /**
     * Resumes timers and WebView rendering without emitting `agy:host-resume`.
     * Used in `onStart()` when waking an idle WebView so `onStart()` + `onResume()`
     * never emit duplicate `agy:host-resume` events back-to-back.
     */
    @JvmStatic
    fun resumeWithoutHostEvent(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            webView.resumeTimers()
            webView.onResume()
        } catch (e: Exception) {
            Log.w(TAG, "failed to resume webView", e)
        }
    }

    /** Emits `agy:host-resume` to the WebView page without altering timer/view state. */
    @JvmStatic
    fun dispatchHostResume(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            webView.evaluateJavascript(
                "(function(){ try { window.dispatchEvent(new CustomEvent('agy:host-resume')); } catch(e){} })();",
                null,
            )
        } catch (e: Exception) {
            Log.w(TAG, "failed to notify webView resume", e)
        }
    }

    /** Resumes process-global WebView timers without calling `onResume()` on a hidden WebView. */
    @JvmStatic
    fun resumeTimersOnly(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            webView.resumeTimers()
        } catch (e: Exception) {
            Log.w(TAG, "failed to resume webView timers", e)
        }
    }

    /**
     * Non-destructive pause notification (used on `onPause()` so transient
     * permission prompts or overlays never abort active getUserMedia/voice flows).
     */
    @JvmStatic
    fun pause(webView: WebView?) {
        pause(webView, false)
    }

    /**
     * Notifies the page of host pause, and when `pauseTimersAndView` is
     * `true`, suspends WebView rendering and JS timers to save background battery.
     */
    @JvmStatic
    fun pause(webView: WebView?, pauseTimersAndView: Boolean) {
        if (webView == null) {
            return
        }
        try {
            webView.evaluateJavascript(
                "(function(){ try { window.dispatchEvent(new CustomEvent('agy:host-pause')); } catch(e){} })();",
                null,
            )
        } catch (e: Exception) {
            Log.w(TAG, "failed to notify webView pause", e)
        }
        if (pauseTimersAndView) {
            suspendIdle(webView)
        }
    }

    /**
     * Suspends WebView rendering and JS timers when backgrounded and idle
     * (without re-emitting `agy:host-pause`).
     */
    @JvmStatic
    fun suspendIdle(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            webView.onPause()
            webView.pauseTimers()
        } catch (e: Exception) {
            Log.w(TAG, "failed to suspend idle webView", e)
        }
    }

    @JvmStatic
    fun freeMemory(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            @Suppress("DEPRECATION")
            webView.freeMemory()
        } catch (e: Exception) {
            Log.w(TAG, "freeMemory failed", e)
        }
    }
}
