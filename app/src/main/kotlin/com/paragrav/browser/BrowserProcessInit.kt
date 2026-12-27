package com.paragrav.browser

import android.annotation.TargetApi
import android.content.Context
import android.os.Build
import android.util.Log
import android.webkit.WebView

/**
 * Process-scoped initialization for the isolated :browser process.
 * Must run before any WebView instance is constructed so its data directory
 * is isolated from the main IDE WebView and CDP debugging is scoped strictly
 * to the :browser process.
 */
object BrowserProcessInit {

    private const val TAG = "BrowserProcessInit"

    @Volatile
    private var initialized: Boolean = false

    @JvmStatic
    @Synchronized
    fun ensureInit(@Suppress("UNUSED_PARAMETER") context: Context?) {
        if (initialized) {
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            Api28.setDataDirectorySuffix("agent_browser")
        }
        try {
            WebView.setWebContentsDebuggingEnabled(true)
        } catch (t: Throwable) {
            Log.w(TAG, "setWebContentsDebuggingEnabled failed: ${t.message}")
        }
        initialized = true
    }

    @TargetApi(Build.VERSION_CODES.P)
    private object Api28 {
        fun setDataDirectorySuffix(suffix: String) {
            try {
                WebView.setDataDirectorySuffix(suffix)
            } catch (t: Throwable) {
                Log.w(TAG, "setDataDirectorySuffix skipped: ${t.message}")
            }
        }
    }
}
