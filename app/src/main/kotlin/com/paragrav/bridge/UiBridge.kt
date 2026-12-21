package com.paragrav.bridge

import android.util.Log
import com.paragrav.ui.MainActivity
import com.paragrav.util.SensitiveDataRedactor
import java.lang.ref.WeakReference

/**
 * Routes UI-ready/error callbacks from JS to the host activity. `addJavascriptInterface`
 * callbacks land on a WebView thread, so hop to the main thread first.
 */
class UiBridge {

    @Volatile
    private var activityRef: WeakReference<MainActivity>? = null

    fun setActivity(activity: MainActivity?) {
        activityRef = if (activity != null) WeakReference(activity) else null
    }

    fun onUiReady() {
        Log.i(TAG, "onUiReady() received from JavaScript; posting dismissSplash")
        val host = activityRef?.get() ?: return
        if (host.isFinishing || host.isDestroyed) return
        host.runOnUiThread {
            if (!host.isFinishing && !host.isDestroyed) {
                host.dismissSplash()
            }
        }
    }

    fun onUiError(errorMessage: String?) {
        val safeError = SensitiveDataRedactor.redactLine(errorMessage)
        Log.e(TAG, "onUiError() received from JavaScript: $safeError")
        val host = activityRef?.get() ?: return
        if (host.isFinishing || host.isDestroyed) return
        host.runOnUiThread {
            if (!host.isFinishing && !host.isDestroyed) {
                host.showFatalError(safeError)
            }
        }
    }

    fun isDesktopMode(): Boolean = activityRef?.get()?.isDesktopMode() ?: true

    fun setDesktopMode(enabled: Boolean) {
        val host = activityRef?.get() ?: return
        if (host.isFinishing || host.isDestroyed) return
        host.runOnUiThread {
            if (!host.isFinishing && !host.isDestroyed) {
                host.setDesktopMode(enabled)
            }
        }
    }

    fun isKeepScreenOn(): Boolean = activityRef?.get()?.isKeepScreenOn() ?: false

    fun setKeepScreenOn(enabled: Boolean) {
        val host = activityRef?.get() ?: return
        if (host.isFinishing || host.isDestroyed) return
        host.runOnUiThread {
            if (!host.isFinishing && !host.isDestroyed) {
                host.setKeepScreenOn(enabled)
            }
        }
    }

    /**
     * Reloads the local WebView UI via [MainActivity.reloadApp], re-injecting boot globals
     * (`__APP_CONFIG__`, `__AG_NATIVE_BRIDGE_TOKEN__`, CSP) instead of calling `window.location.reload()`.
     */
    fun reloadApp(): Boolean {
        val host = activityRef?.get() ?: return false
        if (host.isFinishing || host.isDestroyed) return false
        return try {
            host.runOnUiThread {
                if (!host.isFinishing && !host.isDestroyed) {
                    host.reloadApp()
                }
            }
            true
        } catch (_: Throwable) {
            false
        }
    }

    companion object {
        private const val TAG = "AndroidBridge"
    }
}
