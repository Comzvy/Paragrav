package com.paragrav.ui.touch

import android.content.Context

/**
 * Persists the user's Touch Vibration (haptic feedback) preference in
 * `agy_prefs` (`touch_haptics_enabled`, default `true`), with an in-memory
 * cache so hot touch paths perform zero disk I/O and pure-JVM unit tests
 * run safely without Android framework stubs.
 */
object TouchHapticsPrefs {

    internal const val PREFS = "agy_prefs"
    internal const val KEY_TOUCH_HAPTICS = "touch_haptics_enabled"

    @Volatile
    private var cachedEnabled: Boolean? = null

    @JvmStatic
    fun isEnabled(context: Context?): Boolean {
        cachedEnabled?.let { return it }
        val appCtx = context?.applicationContext ?: context ?: return true
        return try {
            val prefs = appCtx.getSharedPreferences(PREFS, Context.MODE_PRIVATE) ?: return true
            val resolved = prefs.getBoolean(KEY_TOUCH_HAPTICS, true)
            cachedEnabled = resolved
            resolved
        } catch (_: Throwable) {
            true
        }
    }

    @JvmStatic
    fun setEnabled(context: Context?, enabled: Boolean) {
        cachedEnabled = enabled
        try {
            val appCtx = context?.applicationContext ?: context
            appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.edit()
                ?.putBoolean(KEY_TOUCH_HAPTICS, enabled)
                ?.apply()
        } catch (_: Throwable) {
        }
    }

    @JvmStatic
    internal fun resetCacheForTests() {
        cachedEnabled = null
    }
}
