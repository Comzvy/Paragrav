package com.paragrav.ui.webview

import android.content.Context

/** Persists the user's desktop mode preference. */
object DesktopModePrefs {

    private const val PREFS = "agy_prefs"
    private const val KEY_DESKTOP_MODE = "desktop_mode"

    @JvmStatic
    fun isDesktopMode(context: Context): Boolean =
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .getBoolean(KEY_DESKTOP_MODE, false)

    @JvmStatic
    fun setDesktopMode(context: Context, enabled: Boolean) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit()
            .putBoolean(KEY_DESKTOP_MODE, enabled)
            .apply()
    }
}
