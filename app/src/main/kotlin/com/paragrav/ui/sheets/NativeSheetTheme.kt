package com.paragrav.ui.sheets

import android.content.Context
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.ThemePrefs
import com.paragrav.theme.ThemeResolver
import kotlin.math.pow
import kotlin.math.roundToInt

/**
 * Resolved ARGB palette for native Android Framework bottom sheets, synchronized
 * with Paragrav Light (`#FBF9F7`), Dark (`#131314`), and Ambient Glass Night/Light
 * themes (zero AndroidX dependencies; 100% pure-JVM testable).
 */
data class NativeSheetPalette(
    val isDark: Boolean,
    val isAmbient: Boolean,
    val scrimColor: Int,
    val sheetBg: Int,
    val sheetBorder: Int,
    val grabHandleColor: Int,
    val cardBg: Int,
    val cardBgElevated: Int,
    val cardBorder: Int,
    val fieldBg: Int,
    val fieldBorder: Int,
    val dividerColor: Int,
    val textPrimary: Int,
    val textSecondary: Int,
    val textMuted: Int,
    val accent: Int,
    val onAccent: Int,
    val accentSubtleBg: Int,
    val accentBorder: Int,
    val secondaryButtonBg: Int,
    val secondaryButtonText: Int,
    val secondaryButtonBorder: Int,
    val success: Int,
    val successBg: Int,
    val warning: Int,
    val warningBg: Int,
    val danger: Int,
    val dangerBg: Int,
    val dangerBorder: Int,
    val chipBg: Int,
    val chipText: Int,
    val chipActiveBg: Int,
    val chipActiveText: Int,
    val progressTrack: Int,
    val progressFill: Int,
)

/**
 * Resolves [NativeSheetPalette] from [ThemeManager] + [AmbientThemePrefs] using
 * pure bitwise ARGB math so every palette calculation runs cleanly on pure JVM
 * unit tests without Android framework `Color` stubs.
 */
object NativeSheetTheme {

    const val DEFAULT_AMBIENT_ACCENT: Int = 0xFF264AD9.toInt()
    private const val COLOR_WHITE: Int = 0xFFFFFFFF.toInt()
    private const val COLOR_INK_DARK: Int = 0xFF061126.toInt()
    private const val COLOR_SLATE_INK: Int = 0xFF0F172A.toInt()
    private const val COLOR_AMBIENT_NIGHT_SURFACE: Int = 0xFF0A0E1A.toInt()
    private const val COLOR_AMBIENT_NIGHT_CARD: Int = 0xFF111626.toInt()
    private const val COLOR_AMBIENT_NIGHT_ELEVATED: Int = 0xFF181F33.toInt()

    @JvmField
    val LIGHT_PALETTE: NativeSheetPalette = NativeSheetPalette(
        isDark = false,
        isAmbient = false,
        scrimColor = 0x52000000,
        sheetBg = ThemeColors.COLOR_LIGHT, // #FBF9F7
        sheetBorder = 0xFFEBEBEB.toInt(),
        grabHandleColor = 0x3D000000,
        cardBg = 0xFFFFFFFF.toInt(),
        cardBgElevated = 0xFFF3F1EE.toInt(),
        cardBorder = 0xFFEBEBEB.toInt(),
        fieldBg = 0xFFF1F3F7.toInt(),
        fieldBorder = 0xFFDAD7D3.toInt(),
        dividerColor = 0xFFEBEBEB.toInt(),
        textPrimary = 0xFF000000.toInt(),
        textSecondary = 0xFF434545.toInt(),
        textMuted = 0xFF706E6C.toInt(),
        accent = 0xFF3185FF.toInt(),
        onAccent = 0xFFFFFFFF.toInt(),
        accentSubtleBg = 0x1A3185FF,
        accentBorder = 0x553185FF,
        secondaryButtonBg = 0xFFF1F3F7.toInt(),
        secondaryButtonText = 0xFF1F1F1F.toInt(),
        secondaryButtonBorder = 0xFFDAD7D3.toInt(),
        success = 0xFF137333.toInt(),
        successBg = 0x1A137333,
        warning = 0xFFB06000.toInt(),
        warningBg = 0x1AB06000,
        danger = 0xFFC5221F.toInt(),
        dangerBg = 0x16C5221F,
        dangerBorder = 0x4DC5221F,
        chipBg = 0xFFEAEEF6.toInt(),
        chipText = 0xFF434545.toInt(),
        chipActiveBg = 0xFF3185FF.toInt(),
        chipActiveText = 0xFFFFFFFF.toInt(),
        progressTrack = 0xFFE4E7EC.toInt(),
        progressFill = 0xFF3185FF.toInt(),
    )

    @JvmField
    val DARK_PALETTE: NativeSheetPalette = NativeSheetPalette(
        isDark = true,
        isAmbient = false,
        scrimColor = 0x85000000.toInt(),
        sheetBg = ThemeColors.COLOR_DARK, // #131314
        sheetBorder = 0x1AFFFFFF,
        grabHandleColor = 0x47FFFFFF,
        cardBg = 0xFF1E1F20.toInt(),
        cardBgElevated = 0xFF282A2C.toInt(),
        cardBorder = 0x1AFFFFFF,
        fieldBg = 0xFF282A2C.toInt(),
        fieldBorder = 0x26FFFFFF,
        dividerColor = 0x1AFFFFFF,
        textPrimary = 0xFFE3E3E3.toInt(),
        textSecondary = 0xFFC4C7C5.toInt(),
        textMuted = 0xFF9AA0A6.toInt(),
        accent = 0xFF8AB4F8.toInt(),
        onAccent = 0xFF062E6F.toInt(),
        accentSubtleBg = 0x268AB4F8,
        accentBorder = 0x668AB4F8,
        secondaryButtonBg = 0xFF282A2C.toInt(),
        secondaryButtonText = 0xFFE3E3E3.toInt(),
        secondaryButtonBorder = 0x26FFFFFF,
        success = 0xFF81C995.toInt(),
        successBg = 0x2481C995,
        warning = 0xFFFDD663.toInt(),
        warningBg = 0x24FDD663,
        danger = 0xFFF28B82.toInt(),
        dangerBg = 0x24F28B82,
        dangerBorder = 0x59F28B82,
        chipBg = 0xFF282A2C.toInt(),
        chipText = 0xFFC4C7C5.toInt(),
        chipActiveBg = 0xFF8AB4F8.toInt(),
        chipActiveText = 0xFF062E6F.toInt(),
        progressTrack = 0xFF282A2C.toInt(),
        progressFill = 0xFF8AB4F8.toInt(),
    )

    /**
     * Resolves the active palette for [context], consulting [AmbientThemePrefs]
     * first (matching [ThemeManager.applyToActivity]) and falling back to
     * [themeManager] or persisted [ThemePrefs] + [ThemeResolver].
     */
    @JvmStatic
    @JvmOverloads
    fun resolve(context: Context?, themeManager: ThemeManager? = null): NativeSheetPalette {
        val ambient = AmbientThemePrefs.load(context)
        val dark = when {
            themeManager != null -> try {
                themeManager.isDark()
            } catch (_: Throwable) {
                true
            }
            context != null -> try {
                val appCtx = context.applicationContext ?: context
                val mode = ThemePrefs.load(appCtx)
                ThemeResolver.isDark(mode, context)
            } catch (_: Throwable) {
                false
            }
            else -> false
        }
        val customAccent = if (!ambient.enabled) ThemePrefs.loadAccent(context) else null
        return resolve(isDark = dark, ambient = ambient, customAccentHex = customAccent)
    }

    /**
     * Pure-JVM deterministic palette resolver from darkness polarity and optional
     * [AmbientThemeConfig].
     */
    @JvmStatic
    fun resolve(isDark: Boolean, ambient: AmbientThemeConfig?): NativeSheetPalette =
        resolve(isDark = isDark, ambient = ambient, customAccentHex = null)

    /**
     * Pure-JVM deterministic palette resolver honoring an optional custom accent
     * hex (`#RRGGBB`) when Ambient Glass is disabled.
     */
    @JvmStatic
    fun resolve(
        isDark: Boolean,
        ambient: AmbientThemeConfig?,
        customAccentHex: String?,
    ): NativeSheetPalette {
        if (ambient == null || !ambient.enabled) {
            val base = if (isDark) DARK_PALETTE else LIGHT_PALETTE
            val normalizedHex = AmbientThemePrefs.normalizeHexOrNull(customAccentHex)
                ?: return base
            val rawAccent = parseHexRgb(normalizedHex, base.accent)
            val accent = if (isDark && relativeLuminance(rawAccent) < 0.22) {
                blendArgb(rawAccent, COLOR_WHITE, 0.38f)
            } else if (!isDark && relativeLuminance(rawAccent) > 0.48) {
                blendArgb(rawAccent, COLOR_SLATE_INK, 0.35f)
            } else {
                rawAccent
            }
            val onAccent = contrastingOnColor(accent)
            return base.copy(
                accent = accent,
                onAccent = onAccent,
                accentSubtleBg = withAlpha(accent, if (isDark) 0x26 else 0x1A),
                accentBorder = withAlpha(accent, if (isDark) 0x66 else 0x55),
                chipActiveBg = accent,
                chipActiveText = onAccent,
                progressFill = accent,
            )
        }
        val normalized = AmbientThemePrefs.normalize(ambient)
        val rawAccent = parseHexRgb(normalized.color, DEFAULT_AMBIENT_ACCENT)
        return if (normalized.isDarkSurface) {
            buildAmbientNightPalette(rawAccent)
        } else {
            buildAmbientLightPalette(rawAccent)
        }
    }

    private fun buildAmbientNightPalette(rawAccent: Int): NativeSheetPalette {
        // Ensure accent pops cleanly on deep obsidian surfaces.
        val accent = if (relativeLuminance(rawAccent) < 0.22) {
            blendArgb(rawAccent, COLOR_WHITE, 0.38f)
        } else {
            rawAccent
        }
        val onAccent = contrastingOnColor(accent)
        val sheetBg = blendArgb(COLOR_AMBIENT_NIGHT_SURFACE, rawAccent, 0.05f)
        val cardBg = blendArgb(COLOR_AMBIENT_NIGHT_CARD, rawAccent, 0.04f)
        val cardElevated = blendArgb(COLOR_AMBIENT_NIGHT_ELEVATED, rawAccent, 0.05f)
        val fieldBg = blendArgb(COLOR_AMBIENT_NIGHT_ELEVATED, COLOR_WHITE, 0.03f)
        return NativeSheetPalette(
            isDark = true,
            isAmbient = true,
            scrimColor = 0x8F02040C.toInt(),
            sheetBg = sheetBg,
            sheetBorder = 0x26FFFFFF,
            grabHandleColor = 0x4DFFFFFF,
            cardBg = cardBg,
            cardBgElevated = cardElevated,
            cardBorder = 0x24FFFFFF,
            fieldBg = fieldBg,
            fieldBorder = 0x2EFFFFFF,
            dividerColor = 0x1EFFFFFF,
            textPrimary = 0xFFF7F9FF.toInt(),
            textSecondary = 0xDDEBF0FF.toInt(),
            textMuted = 0xB3CED7F0.toInt(),
            accent = accent,
            onAccent = onAccent,
            accentSubtleBg = withAlpha(accent, 0x2B),
            accentBorder = withAlpha(accent, 0x6E),
            secondaryButtonBg = 0x1AFFFFFF,
            secondaryButtonText = 0xFFF7F9FF.toInt(),
            secondaryButtonBorder = 0x2EFFFFFF,
            success = 0xFF6EE7B7.toInt(),
            successBg = 0x246EE7B7,
            warning = 0xFFFCD34D.toInt(),
            warningBg = 0x24FCD34D,
            danger = 0xFFFF7B93.toInt(),
            dangerBg = 0x26FF7B93,
            dangerBorder = 0x61FF7B93,
            chipBg = 0x1AFFFFFF,
            chipText = 0xE6EBF0FF.toInt(),
            chipActiveBg = accent,
            chipActiveText = onAccent,
            progressTrack = 0x24FFFFFF,
            progressFill = accent,
        )
    }

    private fun buildAmbientLightPalette(rawAccent: Int): NativeSheetPalette {
        // Keep pastel ambient accents legible on bright daylight pearl surfaces.
        val accent = if (relativeLuminance(rawAccent) > 0.48) {
            blendArgb(rawAccent, COLOR_SLATE_INK, 0.35f)
        } else {
            rawAccent
        }
        val onAccent = contrastingOnColor(accent)
        val sheetBg = blendArgb(AmbientThemePrefs.COLOR_LIGHT_BASE, rawAccent, 0.025f)
        val cardElevated = blendArgb(0xFFEEF2F9.toInt(), rawAccent, 0.03f)
        return NativeSheetPalette(
            isDark = false,
            isAmbient = true,
            scrimColor = 0x4D0F172A,
            sheetBg = sheetBg,
            sheetBorder = 0x1F0F172A,
            grabHandleColor = 0x380F172A,
            cardBg = 0xFFFFFFFF.toInt(),
            cardBgElevated = cardElevated,
            cardBorder = 0x1A0F172A,
            fieldBg = 0xFFFFFFFF.toInt(),
            fieldBorder = 0x240F172A,
            dividerColor = 0x1A0F172A,
            textPrimary = 0xFF0F172A.toInt(),
            textSecondary = 0xFF334155.toInt(),
            textMuted = 0xFF475569.toInt(),
            accent = accent,
            onAccent = onAccent,
            accentSubtleBg = withAlpha(accent, 0x1C),
            accentBorder = withAlpha(accent, 0x5C),
            secondaryButtonBg = 0x100F172A,
            secondaryButtonText = 0xFF0F172A.toInt(),
            secondaryButtonBorder = 0x1F0F172A,
            success = 0xFF0F766E.toInt(),
            successBg = 0x1A0F766E,
            warning = 0xFFB45309.toInt(),
            warningBg = 0x1AB45309,
            danger = 0xFFDC2626.toInt(),
            dangerBg = 0x16DC2626,
            dangerBorder = 0x4DDC2626,
            chipBg = 0x120F172A,
            chipText = 0xFF334155.toInt(),
            chipActiveBg = accent,
            chipActiveText = onAccent,
            progressTrack = 0x1F0F172A,
            progressFill = accent,
        )
    }

    /**
     * Pure-JVM parser for `#RGB`, `RGB`, `#RRGGBB`, or `RRGGBB` hex colors
     * returning opaque ARGB (`0xFFRRGGBB`), falling back to [fallbackArgb].
     */
    @JvmStatic
    @JvmOverloads
    fun parseHexRgb(hex: String?, fallbackArgb: Int = DEFAULT_AMBIENT_ACCENT): Int =
        AmbientThemePrefs.parseHexRgb(hex, fallbackArgb)

    /** Replaces the alpha channel of [argb] with [alpha] clamped to `0..255`. */
    @JvmStatic
    fun withAlpha(argb: Int, alpha: Int): Int {
        val a = alpha.coerceIn(0, 255)
        return (a shl 24) or (argb and 0x00FFFFFF)
    }

    /** Linearly blends two ARGB colors with [ratio] clamped to `0f..1f`. */
    @JvmStatic
    fun blendArgb(fromArgb: Int, toArgb: Int, ratio: Float): Int {
        val t = if (ratio.isFinite()) ratio.coerceIn(0f, 1f) else 0f
        val inv = 1f - t
        val a = (((fromArgb ushr 24) and 0xFF) * inv + ((toArgb ushr 24) and 0xFF) * t).roundToInt().coerceIn(0, 255)
        val r = (((fromArgb ushr 16) and 0xFF) * inv + ((toArgb ushr 16) and 0xFF) * t).roundToInt().coerceIn(0, 255)
        val g = (((fromArgb ushr 8) and 0xFF) * inv + ((toArgb ushr 8) and 0xFF) * t).roundToInt().coerceIn(0, 255)
        val b = ((fromArgb and 0xFF) * inv + (toArgb and 0xFF) * t).roundToInt().coerceIn(0, 255)
        return (a shl 24) or (r shl 16) or (g shl 8) or b
    }

    /** WCAG 2.1 relative luminance (`0.0` black .. `1.0` white) using pure-JVM math. */
    @JvmStatic
    fun relativeLuminance(argb: Int): Double {
        fun linearize(channel: Int): Double {
            val s = channel / 255.0
            return if (s <= 0.03928) s / 12.92 else ((s + 0.055) / 1.055).pow(2.4)
        }
        val r = linearize((argb ushr 16) and 0xFF)
        val g = linearize((argb ushr 8) and 0xFF)
        val b = linearize(argb and 0xFF)
        return 0.2126 * r + 0.7152 * g + 0.0722 * b
    }

    /** Returns a high-contrast foreground color (white or deep obsidian ink) for [bgArgb]. */
    @JvmStatic
    fun contrastingOnColor(bgArgb: Int): Int =
        if (relativeLuminance(bgArgb) > 0.42) COLOR_INK_DARK else COLOR_WHITE
}
