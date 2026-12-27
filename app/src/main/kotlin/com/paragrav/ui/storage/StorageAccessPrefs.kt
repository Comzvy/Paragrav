package com.paragrav.ui.storage

import android.content.Context

/**
 * Remembers that the user postponed or refused All files access so cold starts
 * do not reopen Settings until they ask again.
 */
object StorageAccessPrefs {

    internal const val PREFS = "agy_prefs"
    internal const val KEY_POSTPONED = "storage_access_postponed"

    @Volatile
    private var cachedPostponed: Boolean? = null

    @JvmStatic
    fun isPostponed(context: Context?): Boolean {
        cachedPostponed?.let { return it }
        val appCtx = context?.applicationContext ?: context ?: return false
        return try {
            val prefs = appCtx.getSharedPreferences(PREFS, Context.MODE_PRIVATE) ?: return false
            val resolved = prefs.getBoolean(KEY_POSTPONED, false)
            cachedPostponed = resolved
            resolved
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    fun setPostponed(context: Context?, postponed: Boolean) {
        cachedPostponed = postponed
        try {
            val appCtx = context?.applicationContext ?: context
            appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.edit()
                ?.putBoolean(KEY_POSTPONED, postponed)
                ?.apply()
        } catch (_: Throwable) {
        }
    }

    @JvmStatic
    fun resetCacheForTests() {
        cachedPostponed = null
    }
}
