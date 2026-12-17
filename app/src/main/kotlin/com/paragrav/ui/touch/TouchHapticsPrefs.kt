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
        val resolved = try {
            val appCtx = context?.applicationContext ?: context
            appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.getBoolean(KEY_TOUCH_HAPTICS, true)
                ?: true
        } catch (_: Throwable) {
            true
        }
        cachedEnabled = resolved
        return resolved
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
