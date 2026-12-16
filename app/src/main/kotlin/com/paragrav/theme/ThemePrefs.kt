package com.paragrav.theme

import android.content.Context

/** Persists the user's theme mode. */
object ThemePrefs {

    internal const val PREFS: String = "agy_prefs"

    // v4: v3 was clobbered with the resolved visual theme on every Web UI
    // paint (system mode was lost), so start every install back on "system".
    internal const val KEY_MODE: String = "theme_mode_v4"

    @JvmStatic
    fun load(appContext: Context): Int =
        appContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .getInt(KEY_MODE, ThemeColors.MODE_SYSTEM)

    @JvmStatic
    fun save(appContext: Context, mode: Int) {
        appContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit()
            .putInt(KEY_MODE, mode)
            .apply()
    }
}
