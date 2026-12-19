package com.paragrav.theme

import android.content.Context

/** Immutable Ambient Glass custom theme configuration persisted in `agy_prefs`. */
data class AmbientThemeConfig(
    val enabled: Boolean = false,
    val color: String = AmbientThemePrefs.DEFAULT_COLOR,
    val glass: String = AmbientThemePrefs.GLASS_BALANCED,
    val glow: String = AmbientThemePrefs.GLOW_RICH,
) {
    /** Safe inline-JS JSON literal (all values are strictly allowlisted ASCII). */
    fun toJson(): String =
        "{\"enabled\":$enabled,\"color\":\"$color\",\"glass\":\"$glass\",\"glow\":\"$glow\"}"

    fun toDirective(): String =
        "${AmbientThemePrefs.DIRECTIVE_PREFIX}${if (enabled) "1" else "0"}|$color|$glass|$glow"

    companion object {
        @JvmField
        val DEFAULT = AmbientThemeConfig()
    }
}

/**
 * Persists the Ambient Glass custom theme preference in `agy_prefs` with an
 * in-memory cache so native theme painting performs zero redundant disk I/O
 * and pure-JVM unit tests run cleanly without Android framework stubs.
 */
object AmbientThemePrefs {

    internal const val PREFS = "agy_prefs"
    internal const val KEY_ENABLED = "ambient_theme_enabled_v1"
    internal const val KEY_COLOR = "ambient_theme_color_v1"
    internal const val KEY_GLASS = "ambient_theme_glass_v1"
    internal const val KEY_GLOW = "ambient_theme_glow_v1"

    const val DEFAULT_COLOR = "#264AD9"
    const val GLASS_SUBTLE = "subtle"
    const val GLASS_BALANCED = "balanced"
    const val GLASS_CRYSTAL = "crystal"
    const val GLOW_SOFT = "soft"
    const val GLOW_RICH = "rich"
    const val GLOW_VIVID = "vivid"

    const val DIRECTIVE_PREFIX = "__pref:ambient_theme="
    const val MAX_DIRECTIVE_CHARS = 96

    /** Deep obsidian base canvas color matching the Ambient Glass theme canvas. */
    const val COLOR_OBSIDIAN: Int = 0xFF04060D.toInt()

    @Volatile
    private var cached: AmbientThemeConfig? = null

    @JvmStatic
    fun normalizeHex(raw: String?): String {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return DEFAULT_COLOR
        val s = if (trimmed.startsWith("#")) trimmed.substring(1) else trimmed
        if (s.length == 3 && s.all { isHexDigit(it) }) {
            val sb = StringBuilder(7).append('#')
            for (c in s) {
                val up = c.uppercaseChar()
                sb.append(up).append(up)
            }
            return sb.toString()
        }
        if (s.length == 6 && s.all { isHexDigit(it) }) {
            return "#" + s.uppercase()
        }
        return DEFAULT_COLOR
    }

    private fun isHexDigit(c: Char): Boolean =
        (c in '0'..'9') || (c in 'a'..'f') || (c in 'A'..'F')

    @JvmStatic
    fun normalizeGlass(raw: String?): String = when (raw?.trim()?.lowercase()) {
        GLASS_SUBTLE -> GLASS_SUBTLE
        GLASS_CRYSTAL -> GLASS_CRYSTAL
        else -> GLASS_BALANCED
    }

    @JvmStatic
    fun normalizeGlow(raw: String?): String = when (raw?.trim()?.lowercase()) {
        GLOW_SOFT -> GLOW_SOFT
        GLOW_VIVID -> GLOW_VIVID
        else -> GLOW_RICH
    }

    @JvmStatic
    fun normalize(cfg: AmbientThemeConfig?): AmbientThemeConfig {
        if (cfg == null) return AmbientThemeConfig.DEFAULT
        return AmbientThemeConfig(
            enabled = cfg.enabled,
            color = normalizeHex(cfg.color),
            glass = normalizeGlass(cfg.glass),
            glow = normalizeGlow(cfg.glow),
        )
    }

    /** Parses `"__pref:ambient_theme=1|#264AD9|balanced|rich"`, returning null if unrelated/invalid. */
    @JvmStatic
    fun parseDirective(raw: String?): AmbientThemeConfig? {
        if (raw == null || raw.length > MAX_DIRECTIVE_CHARS) return null
        val trimmed = raw.trim()
        if (!trimmed.startsWith(DIRECTIVE_PREFIX)) return null
        val body = trimmed.substring(DIRECTIVE_PREFIX.length)
        val parts = body.split('|')
        if (parts.isEmpty() || parts.size > 4) return null
        val enabled = when (parts[0].trim().lowercase()) {
            "1", "true" -> true
            "0", "false" -> false
            else -> return null
        }
        val color = if (parts.size >= 2 && parts[1].isNotBlank()) normalizeHex(parts[1]) else DEFAULT_COLOR
        val glass = if (parts.size >= 3 && parts[2].isNotBlank()) normalizeGlass(parts[2]) else GLASS_BALANCED
        val glow = if (parts.size >= 4 && parts[3].isNotBlank()) normalizeGlow(parts[3]) else GLOW_RICH
        return AmbientThemeConfig(enabled = enabled, color = color, glass = glass, glow = glow)
    }

    @JvmStatic
    fun load(context: Context?): AmbientThemeConfig {
        cached?.let { return it }
        val appCtx = context?.applicationContext ?: context ?: return AmbientThemeConfig.DEFAULT
        return try {
            val prefs = appCtx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?: return AmbientThemeConfig.DEFAULT
            val resolved = AmbientThemeConfig(
                enabled = prefs.getBoolean(KEY_ENABLED, false),
                color = normalizeHex(prefs.getString(KEY_COLOR, DEFAULT_COLOR)),
                glass = normalizeGlass(prefs.getString(KEY_GLASS, GLASS_BALANCED)),
                glow = normalizeGlow(prefs.getString(KEY_GLOW, GLOW_RICH)),
            )
            cached = resolved
            resolved
        } catch (_: Throwable) {
            AmbientThemeConfig.DEFAULT
        }
    }

    @JvmStatic
    fun save(context: Context?, config: AmbientThemeConfig): AmbientThemeConfig {
        val norm = normalize(config)
        cached = norm
        try {
            val appCtx = context?.applicationContext ?: context
            appCtx?.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                ?.edit()
                ?.putBoolean(KEY_ENABLED, norm.enabled)
                ?.putString(KEY_COLOR, norm.color)
                ?.putString(KEY_GLASS, norm.glass)
                ?.putString(KEY_GLOW, norm.glow)
                ?.apply()
        } catch (_: Throwable) {
        }
        return norm
    }

    @JvmStatic
    internal fun resetCacheForTests() {
        cached = null
    }
}
