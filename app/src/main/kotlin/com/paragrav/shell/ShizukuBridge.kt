package com.paragrav.shell

import android.content.Context

/**
 * Rootless shell access through the bundled Shizuku `rish` bridge.
 * No Shizuku API library is linked; `rish` is executed as a child process.
 */
class ShizukuBridge(context: Context) {

    private val locator = RishLocator(context)

    fun isAvailable(): Boolean {
        val rish = locator.rishBinary()
        return rish.exists() && rish.canExecute()
    }
}
