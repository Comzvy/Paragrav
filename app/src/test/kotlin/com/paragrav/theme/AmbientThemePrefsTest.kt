package com.paragrav.theme

import android.os.Build
import android.view.View
import android.view.WindowInsetsController
import android.webkit.JavascriptInterface
import com.paragrav.bridge.AndroidBridge
import com.paragrav.bridge.ThemeBridge
import org.junit.Test

/**
 * Pure-JVM + JUnit 4 tests for Ambient Glass custom theme persistence,
 * normalization, Light/Night mode & breathing support, directive
 * serialization/parsing, surface/system-bar parity, and token-gated AndroidBridge sync.
 */
class AmbientThemePrefsTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    @Suppress("DEPRECATION")
    private fun testNormalizationAndJson() {
        assertEq("3-hex expands uppercase", "#AABBCC", AmbientThemePrefs.normalizeHex("abc"))
        assertEq("6-hex trims & uppercases", "#264AD9", AmbientThemePrefs.normalizeHex("  #264ad9 "))
        assertEq("invalid hex falls back", AmbientThemePrefs.DEFAULT_COLOR, AmbientThemePrefs.normalizeHex("zzzzzz"))
        assertEq("null hex falls back", AmbientThemePrefs.DEFAULT_COLOR, AmbientThemePrefs.normalizeHex(null))

        assertEq("glass subtle", AmbientThemePrefs.GLASS_SUBTLE, AmbientThemePrefs.normalizeGlass("SUBTLE"))
        assertEq("glass crystal", AmbientThemePrefs.GLASS_CRYSTAL, AmbientThemePrefs.normalizeGlass("crystal"))
        assertEq("glass invalid -> balanced", AmbientThemePrefs.GLASS_BALANCED, AmbientThemePrefs.normalizeGlass("thick"))

        assertEq("glow soft", AmbientThemePrefs.GLOW_SOFT, AmbientThemePrefs.normalizeGlow("soft"))
        assertEq("glow vivid", AmbientThemePrefs.GLOW_VIVID, AmbientThemePrefs.normalizeGlow("VIVID"))
        assertEq("glow invalid -> rich", AmbientThemePrefs.GLOW_RICH, AmbientThemePrefs.normalizeGlow("max"))

        assertEq("mode dark", AmbientThemePrefs.MODE_DARK, AmbientThemePrefs.normalizeMode("dark"))
        assertEq("mode light uppercase/trim", AmbientThemePrefs.MODE_LIGHT, AmbientThemePrefs.normalizeMode("  LIGHT "))
        assertEq("mode unknown -> dark", AmbientThemePrefs.MODE_DARK, AmbientThemePrefs.normalizeMode("sepia"))
        assertEq("mode null -> dark", AmbientThemePrefs.MODE_DARK, AmbientThemePrefs.normalizeMode(null))

        // Exact base canvas colors matching Web CSS #agy-gemini-aura for zero startup flash.
        assertEq("COLOR_OBSIDIAN matches #03050C", 0xFF03050C.toInt(), AmbientThemePrefs.COLOR_OBSIDIAN)
        assertEq("COLOR_LIGHT_BASE matches #F6F8FC", 0xFFF6F8FC.toInt(), AmbientThemePrefs.COLOR_LIGHT_BASE)

        // SharedPreferences persistence key stability.
        assertEq("KEY_MODE", "ambient_theme_mode_v1", AmbientThemePrefs.KEY_MODE)
        assertEq("KEY_BREATHE", "ambient_theme_breathe_v1", AmbientThemePrefs.KEY_BREATHE)

        // Default config: Night mode, breathing off, obsidian canvas.
        assertEq("default mode is dark", AmbientThemePrefs.MODE_DARK, AmbientThemeConfig.DEFAULT.mode)
        assertFalse("default breathe is false", AmbientThemeConfig.DEFAULT.breathe)
        assertFalse("default isLightMode is false", AmbientThemeConfig.DEFAULT.isLightMode)
        assertTrue("default isDarkSurface is true", AmbientThemeConfig.DEFAULT.isDarkSurface)
        assertEq("default surfaceColor is obsidian", AmbientThemePrefs.COLOR_OBSIDIAN, AmbientThemeConfig.DEFAULT.surfaceColor())

        val darkCfg = AmbientThemeConfig(enabled = true, color = "#0F8A78", glass = "crystal", glow = "vivid")
        assertFalse("darkCfg isLightMode", darkCfg.isLightMode)
        assertTrue("darkCfg isDarkSurface", darkCfg.isDarkSurface)
        assertEq("darkCfg surfaceColor", AmbientThemePrefs.COLOR_OBSIDIAN, darkCfg.surfaceColor())
        assertEq(
            "darkCfg toJson format",
            "{\"enabled\":true,\"color\":\"#0F8A78\",\"glass\":\"crystal\",\"glow\":\"vivid\",\"mode\":\"dark\",\"breathe\":false}",
            darkCfg.toJson(),
        )
        assertEq(
            "darkCfg toDirective format",
            "__pref:ambient_theme=1|#0F8A78|crystal|vivid|dark|0",
            darkCfg.toDirective(),
        )

        val lightBreatheCfg = AmbientThemeConfig(
            enabled = true,
            color = "#0F8A78",
            glass = "crystal",
            glow = "vivid",
            mode = AmbientThemePrefs.MODE_LIGHT,
            breathe = true,
        )
        assertTrue("lightCfg isLightMode", lightBreatheCfg.isLightMode)
        assertFalse("lightCfg isDarkSurface", lightBreatheCfg.isDarkSurface)
        assertEq("lightCfg surfaceColor is #F6F8FC", AmbientThemePrefs.COLOR_LIGHT_BASE, lightBreatheCfg.surfaceColor())
        assertEq(
            "lightCfg toJson format",
            "{\"enabled\":true,\"color\":\"#0F8A78\",\"glass\":\"crystal\",\"glow\":\"vivid\",\"mode\":\"light\",\"breathe\":true}",
            lightBreatheCfg.toJson(),
        )
        assertEq(
            "lightCfg toDirective format",
            "__pref:ambient_theme=1|#0F8A78|crystal|vivid|light|1",
            lightBreatheCfg.toDirective(),
        )

        // Normalize preserves breathe & normalizes mode/color/glass/glow.
        val normalized = AmbientThemePrefs.normalize(
            AmbientThemeConfig(
                enabled = true,
                color = "abc",
                glass = "bogus",
                glow = "VIVID",
                mode = "LIGHT",
                breathe = true,
            ),
        )
        assertEq("normalized hex", "#AABBCC", normalized.color)
        assertEq("normalized glass", AmbientThemePrefs.GLASS_BALANCED, normalized.glass)
        assertEq("normalized glow", AmbientThemePrefs.GLOW_VIVID, normalized.glow)
        assertEq("normalized mode", AmbientThemePrefs.MODE_LIGHT, normalized.mode)
        assertTrue("normalized breathe preserved", normalized.breathe)
        assertEq("normalize(null) returns DEFAULT", AmbientThemeConfig.DEFAULT, AmbientThemePrefs.normalize(null))

        // System-bar dark flag parity for Ambient Light vs Ambient Night.
        val expectedLightBars = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
            WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS
        assertEq(
            "Ambient Light sets light status & nav bars (API 30+)",
            expectedLightBars,
            ActivityPainter.computeInsetsAppearance(lightBreatheCfg.isDarkSurface),
        )
        assertEq(
            "Ambient Night clears light bar flags for white icons (API 30+)",
            0,
            ActivityPainter.computeInsetsAppearance(darkCfg.isDarkSurface),
        )
        val legacyLight = ActivityPainter.computeLegacySystemUiVisibility(0, lightBreatheCfg.isDarkSurface, Build.VERSION_CODES.P)
        assertTrue(
            "Ambient Light sets legacy LIGHT_STATUS_BAR & LIGHT_NAVIGATION_BAR",
            (legacyLight and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0 &&
                (legacyLight and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR) != 0,
        )
        val legacyDark = ActivityPainter.computeLegacySystemUiVisibility(legacyLight, darkCfg.isDarkSurface, Build.VERSION_CODES.P)
        assertEq(
            "Ambient Night clears legacy light bar flags",
            0,
            legacyDark and (View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR),
        )
    }

    private fun testDirectiveParsing() {
        // Backward-compatible legacy 4-part directive defaults to mode="dark", breathe=false.
        val parsed4 = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#5b3ce6|subtle|soft")
        assertTrue("4-part directive parses", parsed4 != null)
        assertEq("4-part enabled=true", true, parsed4?.enabled)
        assertEq("4-part color normalized", "#5B3CE6", parsed4?.color)
        assertEq("4-part glass=subtle", AmbientThemePrefs.GLASS_SUBTLE, parsed4?.glass)
        assertEq("4-part glow=soft", AmbientThemePrefs.GLOW_SOFT, parsed4?.glow)
        assertEq("4-part mode defaults dark", AmbientThemePrefs.MODE_DARK, parsed4?.mode)
        assertEq("4-part breathe defaults false", false, parsed4?.breathe)

        // Backward-compatible 5-part directives parse mode and default breathe=false.
        val parsed5Light = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#0f8a78|balanced|rich|light")
        assertTrue("5-part light directive parses", parsed5Light != null)
        assertEq("5-part light mode", AmbientThemePrefs.MODE_LIGHT, parsed5Light?.mode)
        assertEq("5-part light breathe defaults false", false, parsed5Light?.breathe)

        val parsed5Unknown = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#0f8a78|balanced|rich|unknown")
        assertTrue("5-part unknown mode parses", parsed5Unknown != null)
        assertEq("5-part unknown mode -> dark", AmbientThemePrefs.MODE_DARK, parsed5Unknown?.mode)
        assertEq("5-part unknown mode breathe defaults false", false, parsed5Unknown?.breathe)

        // Full 6-part directives (Light/Night + breathe ON/OFF) + round-trip.
        val parsed6LightBreathe = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#0f8a78|crystal|vivid|light|1")
        assertTrue("6-part light+breathe directive parses", parsed6LightBreathe != null)
        assertEq("6-part enabled", true, parsed6LightBreathe?.enabled)
        assertEq("6-part color", "#0F8A78", parsed6LightBreathe?.color)
        assertEq("6-part glass", AmbientThemePrefs.GLASS_CRYSTAL, parsed6LightBreathe?.glass)
        assertEq("6-part glow", AmbientThemePrefs.GLOW_VIVID, parsed6LightBreathe?.glow)
        assertEq("6-part mode=light", AmbientThemePrefs.MODE_LIGHT, parsed6LightBreathe?.mode)
        assertEq("6-part breathe=true", true, parsed6LightBreathe?.breathe)
        assertEq(
            "6-part round-trip via toDirective",
            parsed6LightBreathe,
            AmbientThemePrefs.parseDirective(parsed6LightBreathe?.toDirective()),
        )

        val parsed6DarkBreatheTrue = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#264ad9|balanced|rich|DARK|true")
        assertEq("6-part DARK+true mode", AmbientThemePrefs.MODE_DARK, parsed6DarkBreatheTrue?.mode)
        assertEq("6-part DARK+true breathe", true, parsed6DarkBreatheTrue?.breathe)

        val parsed6LightBreatheFalse = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#264ad9|balanced|rich|LIGHT|false")
        assertEq("6-part LIGHT+false mode", AmbientThemePrefs.MODE_LIGHT, parsed6LightBreatheFalse?.mode)
        assertEq("6-part LIGHT+false breathe", false, parsed6LightBreatheFalse?.breathe)

        val parsed6EmptyMode = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#264ad9|balanced|rich||1")
        assertEq("6-part blank mode -> dark", AmbientThemePrefs.MODE_DARK, parsed6EmptyMode?.mode)
        assertEq("6-part blank mode preserves breathe=true", true, parsed6EmptyMode?.breathe)

        val disabled = AmbientThemePrefs.parseDirective("__pref:ambient_theme=false|#264AD9|balanced|rich")
        assertEq("enabled=false", false, disabled?.enabled)

        assertTrue("unrelated haptic returns null", AmbientThemePrefs.parseDirective("tap") == null)
        assertTrue("null returns null", AmbientThemePrefs.parseDirective(null) == null)
        assertTrue("invalid flag returns null", AmbientThemePrefs.parseDirective("__pref:ambient_theme=maybe|#264AD9") == null)
        assertTrue(
            "7-part directive rejected",
            AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#264AD9|balanced|rich|light|1|extra") == null,
        )
        assertTrue(
            "oversized directive rejected",
            AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|" + "A".repeat(100)) == null,
        )
    }

    private fun testPersistenceRoundTrip() {
        AmbientThemePrefs.resetCacheForTests()
        assertEq("fresh cache loads DEFAULT", AmbientThemeConfig.DEFAULT, AmbientThemePrefs.load(null))

        val lightBreathing = AmbientThemeConfig(
            enabled = true,
            color = "#0f8a78",
            glass = "crystal",
            glow = "vivid",
            mode = "LIGHT",
            breathe = true,
        )
        val savedLight = AmbientThemePrefs.save(null, lightBreathing)
        assertEq("saved light mode normalized", AmbientThemePrefs.MODE_LIGHT, savedLight.mode)
        assertTrue("saved light breathe=true", savedLight.breathe)
        assertEq("load returns cached light+breathe", savedLight, AmbientThemePrefs.load(null))

        val darkStatic = AmbientThemeConfig(
            enabled = true,
            color = "#264AD9",
            glass = "balanced",
            glow = "rich",
            mode = "unknown-mode",
            breathe = false,
        )
        val savedDark = AmbientThemePrefs.save(null, darkStatic)
        assertEq("saved unknown mode normalized to dark", AmbientThemePrefs.MODE_DARK, savedDark.mode)
        assertFalse("saved dark breathe=false", savedDark.breathe)
        assertEq("load returns cached dark+static", savedDark, AmbientThemePrefs.load(null))

        AmbientThemePrefs.resetCacheForTests()
    }

    private fun testBridgeTokenGateAndUnannotatedGetter() {
        AmbientThemePrefs.resetCacheForTests()
        val bridge = AndroidBridge(ThemeBridge(null))
        val validToken = bridge.getBlobBridgeToken()

        // Native-only getter must NOT carry @JavascriptInterface (preserves 86-method contract).
        val getter = AndroidBridge::class.java.getMethod("getAmbientThemeJson")
        assertFalse(
            "getAmbientThemeJson is not @JavascriptInterface",
            getter.isAnnotationPresent(JavascriptInterface::class.java),
        )
        assertEq("default JSON disabled", AmbientThemeConfig.DEFAULT.toJson(), bridge.getAmbientThemeJson())

        // Wrong token cannot mutate Ambient Glass config.
        bridge.performHapticFeedback("wrong-token", "__pref:ambient_theme=1|#5B3CE6|crystal|vivid|light|1")
        assertFalse("bad token rejected", AmbientThemePrefs.load(null).enabled)

        // Legacy 4-part directive with valid token enables Night mode (dark icon, breathe=false).
        LauncherIconSwitcher.resetForTest()
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=1|#5B3CE6|crystal|vivid")
        assertTrue("valid token enables ambient", AmbientThemePrefs.load(null).enabled)
        assertEq("4-part directive defaults mode=dark", AmbientThemePrefs.MODE_DARK, AmbientThemePrefs.load(null).mode)
        assertFalse("4-part directive defaults breathe=false", AmbientThemePrefs.load(null).breathe)
        assertEq("enabling Ambient Night schedules dark launcher icon", true, LauncherIconSwitcher.getPendingDark())
        assertEq("enabling Ambient Indigo Night schedules INDIGO_DARK variant", LauncherIconVariant.INDIGO_DARK, LauncherIconSwitcher.getPendingVariant())
        assertEq(
            "bridge JSON reflects updated Night config",
            "{\"enabled\":true,\"color\":\"#5B3CE6\",\"glass\":\"crystal\",\"glow\":\"vivid\",\"mode\":\"dark\",\"breathe\":false}",
            bridge.getAmbientThemeJson(),
        )

        // 6-part Ambient Light + breathing directive schedules LIGHT launcher icon.
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=1|#0F8A78|balanced|rich|light|1")
        assertTrue("Ambient Light enabled", AmbientThemePrefs.load(null).enabled)
        assertEq("Ambient Light mode persisted", AmbientThemePrefs.MODE_LIGHT, AmbientThemePrefs.load(null).mode)
        assertTrue("Ambient Light breathe persisted", AmbientThemePrefs.load(null).breathe)
        assertEq("enabling Ambient Light schedules light launcher icon", false, LauncherIconSwitcher.getPendingDark())
        assertEq("enabling Ambient Aurora Light schedules AURORA_LIGHT variant", LauncherIconVariant.AURORA_LIGHT, LauncherIconSwitcher.getPendingVariant())
        assertEq(
            "bridge JSON reflects Ambient Light + breathe config",
            "{\"enabled\":true,\"color\":\"#0F8A78\",\"glass\":\"balanced\",\"glow\":\"rich\",\"mode\":\"light\",\"breathe\":true}",
            bridge.getAmbientThemeJson(),
        )

        // Switching back to Ambient Night + breathing off schedules DARK launcher icon.
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=1|#5B3CE6|crystal|vivid|dark|0")
        assertEq("Ambient Night mode persisted", AmbientThemePrefs.MODE_DARK, AmbientThemePrefs.load(null).mode)
        assertFalse("Ambient Night breathe=false persisted", AmbientThemePrefs.load(null).breathe)
        assertEq("switching back to Ambient Night schedules dark launcher icon", true, LauncherIconSwitcher.getPendingDark())

        // Valid token disables Ambient Glass config cleanly and reschedules non-ambient icon polarity.
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=0|#264AD9|balanced|rich|dark|0")
        assertFalse("valid token disables ambient", AmbientThemePrefs.load(null).enabled)
        assertEq("disabling ambient schedules light launcher icon on null/light context", false, LauncherIconSwitcher.getPendingDark())
        assertEq("disabling ambient schedules default LIGHT variant", LauncherIconVariant.LIGHT, LauncherIconSwitcher.getPendingVariant())
        LauncherIconSwitcher.resetForTest()
        AmbientThemePrefs.resetCacheForTests()
    }

    @Test
    fun runAll() {
        testNormalizationAndJson()
        testDirectiveParsing()
        testPersistenceRoundTrip()
        testBridgeTokenGateAndUnannotatedGetter()
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            val t = AmbientThemePrefsTest()
            t.runAll()
            println("AmbientThemePrefsTest PASSED (" + t.passed + " assertions)")
        }
    }
}
