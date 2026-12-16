package com.paragrav.util

import android.os.Handler
import android.os.Looper

/** Posts work to the main looper; used by JS bridges and painters. */
object MainThreadPost {

    private val mainHandler: Handler by lazy(LazyThreadSafetyMode.SYNCHRONIZED) {
        Handler(Looper.getMainLooper())
    }

    @JvmStatic
    fun post(runnable: Runnable) {
        mainHandler.post(runnable)
    }

    fun post(action: () -> Unit) {
        mainHandler.post(Runnable { action() })
    }
}
