package com.paragrav.theme

import android.content.Context

/** Persists the user's theme mode. */
object ThemePrefs {

    internal const val PREFS: String = "agy_prefs"

    // v4: v3 was clobbered with the resolved visual theme on every Web UI
    // paint (system mode was lost), so start every install back on "system".
    internal const val KEY_MODE: String = "theme_mode_v4"

    internal const val KEY_ACCENT: String = "theme_accent_v1"
    const val ACCENT_DIRECTIVE_PREFIX: String = "__pref:theme_accent="
    const val MAX_ACCENT_DIRECTIVE_CHARS: Int = 36

    @Volatile
    private var cachedAccent: String? = null
    @Volatile
    private var accentLoaded: Boolean = false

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

    /**
     * Parses `"__pref:theme_accent=#RRGGBB"` (returns normalized `"#RRGGBB"`) or
     * `"__pref:theme_accent=default"` / `"none"` (returns `""` meaning clear).
     * Returns `null` when unrelated or invalid.
     */
    @JvmStatic
    fun parseAccentDirective(raw: String?): String? {
        if (raw == null || raw.length > MAX_ACCENT_DIRECTIVE_CHARS) return null
        val trimmed = raw.trim()
        if (!trimmed.startsWith(ACCENT_DIRECTIVE_PREFIX)) return null
        val value = trimmed.substring(ACCENT_DIRECTIVE_PREFIX.length).trim()
        if (value.isEmpty() || value.equals("default", ignoreCase = true) || value.equals("none", ignoreCase = true)) {
            return ""
        }
        val hex = if (value.startsWith("#")) value.substring(1) else value
        if (hex.length == 3 && hex.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }) {
            val sb = StringBuilder(7).append('#')
            for (c in hex) {
                val u = c.uppercaseChar()
                sb.append(u).append(u)
            }
            return sb.toString()
        }
        if (hex.length == 6 && hex.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }) {
            return "#" + hex.uppercase()
        }
        return null
    }

    @JvmStatic
    fun loadAccent(context: Context?): String? {
        if (accentLoaded) return cachedAccent
        val appCtx = context?.applicationContext ?: context ?: return cachedAccent
        return try {
            val raw = appCtx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.getString(KEY_ACCENT, null)
            val norm = raw?.takeIf { it.length == 7 && it.startsWith('#') }
            cachedAccent = norm
            accentLoaded = true
            norm
        } catch (_: Throwable) {
            cachedAccent
        }
    }

    @JvmStatic
    fun saveAccent(context: Context?, hexOrEmpty: String?): String? {
        val norm = hexOrEmpty?.takeIf { it.length == 7 && it.startsWith('#') }?.uppercase()
        cachedAccent = norm
        accentLoaded = true
        try {
            val appCtx = context?.applicationContext ?: context
            val editor = appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)?.edit()
            if (norm == null) {
                editor?.remove(KEY_ACCENT)?.apply()
            } else {
                editor?.putString(KEY_ACCENT, norm)?.apply()
            }
        } catch (_: Throwable) {
        }
        return norm
    }

    @JvmStatic
    internal fun resetAccentCacheForTest() {
        cachedAccent = null
        accentLoaded = false
    }
}
