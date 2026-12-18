package com.paragrav.ui

import android.content.Context

/**
 * Persists the user's Keep Screen On (prevent sleep) preference in
 * `agy_prefs` (`keep_screen_on`, default `false`), with an in-memory cache
 * so lifecycle/window checks perform zero redundant disk I/O and pure-JVM
 * unit tests run safely without Android framework stubs.
 */
object KeepScreenOnPrefs {

    internal const val PREFS = "agy_prefs"
    internal const val KEY_KEEP_SCREEN_ON = "keep_screen_on"

    @Volatile
    private var cachedEnabled: Boolean? = null

    @JvmStatic
    fun isEnabled(context: Context?): Boolean {
        cachedEnabled?.let { return it }
        val appCtx = context?.applicationContext ?: context ?: return false
        return try {
            val prefs = appCtx.getSharedPreferences(PREFS, Context.MODE_PRIVATE) ?: return false
            val resolved = prefs.getBoolean(KEY_KEEP_SCREEN_ON, false)
            cachedEnabled = resolved
            resolved
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    fun setEnabled(context: Context?, enabled: Boolean) {
        cachedEnabled = enabled
        try {
            val appCtx = context?.applicationContext ?: context
            appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.edit()
                ?.putBoolean(KEY_KEEP_SCREEN_ON, enabled)
                ?.apply()
        } catch (_: Throwable) {
        }
    }

    /**
     * Pure-JVM decision for whether [MainActivity]'s window should hold
     * `FLAG_KEEP_SCREEN_ON`: active while resumed whenever either the user's
     * Keep Screen On setting is enabled or Voice Mode is active.
     */
    @JvmStatic
    fun shouldKeepScreenOn(
        prefEnabled: Boolean,
        voiceModeActive: Boolean,
        activityResumed: Boolean,
    ): Boolean = activityResumed && (prefEnabled || voiceModeActive)

    @JvmStatic
    internal fun resetCacheForTests() {
        cachedEnabled = null
    }
}
