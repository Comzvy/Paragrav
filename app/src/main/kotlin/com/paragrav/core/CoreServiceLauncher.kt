package com.paragrav.core

import android.content.Context
import android.content.Intent
import android.os.Build

/** Starts/stops the foreground core host service. */
object CoreServiceLauncher {

    /** May throw if the platform refuses the service start; callers surface it. */
    @JvmStatic
    fun start(context: Context) {
        val intent = Intent(context, CoreServerService::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.startForegroundService(intent)
        } else {
            context.startService(intent)
        }
    }

    @JvmStatic
    fun stop(context: Context) {
        try {
            context.stopService(Intent(context, CoreServerService::class.java))
        } catch (_: Exception) {
        }
    }
}
