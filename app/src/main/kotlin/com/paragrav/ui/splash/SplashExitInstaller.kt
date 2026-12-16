package com.paragrav.ui.splash

import android.app.Activity
import android.os.Build
import android.view.View

/**
 * API 31+: intercept the system splash exit so the icon fades/scales out and
 * the native splash overlay fades in, instead of a hard cut to the first app frame.
 */
object SplashExitInstaller {

    @JvmStatic
    fun install(activity: Activity, dotSplash: View?) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            SplashAnim31.install(activity, dotSplash)
        }
    }
}
