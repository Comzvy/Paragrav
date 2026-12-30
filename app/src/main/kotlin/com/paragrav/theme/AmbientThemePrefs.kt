package com.paragrav.theme

import android.content.Context

/** Immutable Ambient Glass custom theme configuration persisted in `agy_prefs`. */
data class AmbientThemeConfig(
    val enabled: Boolean = false,
    val color: String = AmbientThemePrefs.DEFAULT_COLOR,
    val glass: String = AmbientThemePrefs.GLASS_BALANCED,
    val glow: String = AmbientThemePrefs.GLOW_RICH,
    val mode: String = AmbientThemePrefs.MODE_DARK,
    val breathe: Boolean = false,
) {
    /** True when Ambient Glass is configured in Light mode (`mode == "light"`). */
    val isLightMode: Boolean
        get() = AmbientThemePrefs.normalizeMode(mode) == AmbientThemePrefs.MODE_LIGHT

    /** True when Ambient Glass paints a dark obsidian surface (Night mode, default). */
    val isDarkSurface: Boolean
        get() = !isLightMode

    /** Exact base canvas color matching Web CSS `#agy-gemini-aura` for zero startup flash. */
    fun surfaceColor(): Int =
        if (isLightMode) AmbientThemePrefs.COLOR_LIGHT_BASE else AmbientThemePrefs.COLOR_OBSIDIAN

    /** Safe inline-JS JSON literal (all values are strictly allowlisted ASCII). */
    fun toJson(): String {
        val safeMode = AmbientThemePrefs.normalizeMode(mode)
        return "{\"enabled\":$enabled,\"color\":\"$color\",\"glass\":\"$glass\",\"glow\":\"$glow\",\"mode\":\"$safeMode\",\"breathe\":$breathe}"
    }

    fun toDirective(): String {
        val safeMode = AmbientThemePrefs.normalizeMode(mode)
        return "${AmbientThemePrefs.DIRECTIVE_PREFIX}${if (enabled) "1" else "0"}|$color|$glass|$glow|$safeMode|${if (breathe) "1" else "0"}"
    }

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
    internal const val KEY_MODE = "ambient_theme_mode_v1"
    internal const val KEY_BREATHE = "ambient_theme_breathe_v1"

    const val DEFAULT_COLOR = "#264AD9"
    const val GLASS_SUBTLE = "subtle"
    const val GLASS_BALANCED = "balanced"
    const val GLASS_CRYSTAL = "crystal"
    const val GLOW_SOFT = "soft"
    const val GLOW_RICH = "rich"
    const val GLOW_VIVID = "vivid"
    const val MODE_DARK = "dark"
    const val MODE_LIGHT = "light"

    const val DIRECTIVE_PREFIX = "__pref:ambient_theme="
    const val MAX_DIRECTIVE_CHARS = 96

    /** Deep obsidian base canvas color matching Web CSS `#agy-gemini-aura` (Night mode). */
    const val COLOR_OBSIDIAN: Int = 0xFF03050C.toInt()

    /** Soft daylight pearl base canvas color matching Web CSS `#agy-gemini-aura` (Light mode). */
    const val COLOR_LIGHT_BASE: Int = 0xFFF6F8FC.toInt()

    @Volatile
    private var cached: AmbientThemeConfig? = null

    @JvmStatic
    fun normalizeHex(raw: String?): String = normalizeHexOrNull(raw) ?: DEFAULT_COLOR

    /**
     * Parses a `#RGB`, `RGB`, `#RRGGBB`, or `RRGGBB` string into uppercase `"#RRGGBB"`,
     * returning `null` when blank or containing non-hex characters.
     */
    @JvmStatic
    fun normalizeHexOrNull(raw: String?): String? {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return null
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
        return null
    }

    /**
     * Pure-JVM parser for `#RGB`, `RGB`, `#RRGGBB`, or `RRGGBB` hex colors
     * returning opaque ARGB (`0xFFRRGGBB`), falling back to [fallbackArgb].
     */
    @JvmStatic
    @JvmOverloads
    fun parseHexRgb(hex: String?, fallbackArgb: Int = 0xFF264AD9.toInt()): Int {
        val norm = normalizeHexOrNull(hex) ?: return fallbackArgb
        var acc = 0
        for (i in 1..6) {
            val n = hexNibble(norm[i])
            if (n < 0) return fallbackArgb
            acc = (acc shl 4) or n
        }
        return (0xFF shl 24) or acc
    }

    private fun hexNibble(c: Char): Int = when (c) {
        in '0'..'9' -> c - '0'
        in 'a'..'f' -> c - 'a' + 10
        in 'A'..'F' -> c - 'A' + 10
        else -> -1
    }

    private fun isHexDigit(c: Char): Boolean = hexNibble(c) >= 0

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
    fun normalizeMode(raw: String?): String = when (raw?.trim()?.lowercase()) {
        MODE_LIGHT -> MODE_LIGHT
        else -> MODE_DARK
    }

    private fun parseBreatheFlag(raw: String?): Boolean = when (raw?.trim()?.lowercase()) {
        "1", "true" -> true
        else -> false
    }

    @JvmStatic
    fun normalize(cfg: AmbientThemeConfig?): AmbientThemeConfig {
        if (cfg == null) return AmbientThemeConfig.DEFAULT
        return AmbientThemeConfig(
            enabled = cfg.enabled,
            color = normalizeHex(cfg.color),
            glass = normalizeGlass(cfg.glass),
            glow = normalizeGlow(cfg.glow),
            mode = normalizeMode(cfg.mode),
            breathe = cfg.breathe,
        )
    }

    /**
     * Parses `"__pref:ambient_theme=1|#264AD9|balanced|rich|dark|0"` (or legacy
     * 1..5-part directives with defaults `mode="dark"` and `breathe=false`),
     * returning null if unrelated/invalid.
     */
    @JvmStatic
    fun parseDirective(raw: String?): AmbientThemeConfig? {
        if (raw == null || raw.length > MAX_DIRECTIVE_CHARS) return null
        val trimmed = raw.trim()
        if (!trimmed.startsWith(DIRECTIVE_PREFIX)) return null
        val body = trimmed.substring(DIRECTIVE_PREFIX.length)
        val parts = body.split('|')
        if (parts.isEmpty() || parts.size > 6) return null
        val enabled = when (parts[0].trim().lowercase()) {
            "1", "true" -> true
            "0", "false" -> false
            else -> return null
        }
        val color = if (parts.size >= 2 && parts[1].isNotBlank()) normalizeHex(parts[1]) else DEFAULT_COLOR
        val glass = if (parts.size >= 3 && parts[2].isNotBlank()) normalizeGlass(parts[2]) else GLASS_BALANCED
        val glow = if (parts.size >= 4 && parts[3].isNotBlank()) normalizeGlow(parts[3]) else GLOW_RICH
        val mode = if (parts.size >= 5 && parts[4].isNotBlank()) normalizeMode(parts[4]) else MODE_DARK
        val breathe = if (parts.size >= 6) parseBreatheFlag(parts[5]) else false
        return AmbientThemeConfig(
            enabled = enabled,
            color = color,
            glass = glass,
            glow = glow,
            mode = mode,
            breathe = breathe,
        )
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
                mode = normalizeMode(prefs.getString(KEY_MODE, MODE_DARK)),
                breathe = prefs.getBoolean(KEY_BREATHE, false),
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
                ?.putString(KEY_MODE, norm.mode)
                ?.putBoolean(KEY_BREATHE, norm.breathe)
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
