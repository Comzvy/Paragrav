package com.paragrav.theme

import android.webkit.JavascriptInterface
import com.paragrav.bridge.AndroidBridge
import com.paragrav.bridge.ThemeBridge
import org.junit.Test

/**
 * Pure-JVM + JUnit 4 tests for Ambient Glass custom theme persistence,
 * normalization, directive serialization/parsing, and token-gated AndroidBridge sync.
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

        val cfg = AmbientThemeConfig(enabled = true, color = "#0F8A78", glass = "crystal", glow = "vivid")
        assertEq(
            "toJson format",
            "{\"enabled\":true,\"color\":\"#0F8A78\",\"glass\":\"crystal\",\"glow\":\"vivid\"}",
            cfg.toJson(),
        )
        assertEq(
            "toDirective format",
            "__pref:ambient_theme=1|#0F8A78|crystal|vivid",
            cfg.toDirective(),
        )
    }

    private fun testDirectiveParsing() {
        val parsed = AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|#5b3ce6|subtle|soft")
        assertTrue("valid directive parses", parsed != null)
        assertEq("enabled=true", true, parsed?.enabled)
        assertEq("color normalized", "#5B3CE6", parsed?.color)
        assertEq("glass=subtle", AmbientThemePrefs.GLASS_SUBTLE, parsed?.glass)
        assertEq("glow=soft", AmbientThemePrefs.GLOW_SOFT, parsed?.glow)

        val disabled = AmbientThemePrefs.parseDirective("__pref:ambient_theme=false|#264AD9|balanced|rich")
        assertEq("enabled=false", false, disabled?.enabled)

        assertTrue("unrelated haptic returns null", AmbientThemePrefs.parseDirective("tap") == null)
        assertTrue("null returns null", AmbientThemePrefs.parseDirective(null) == null)
        assertTrue("invalid flag returns null", AmbientThemePrefs.parseDirective("__pref:ambient_theme=maybe|#264AD9") == null)
        assertTrue(
            "oversized directive rejected",
            AmbientThemePrefs.parseDirective("__pref:ambient_theme=1|" + "A".repeat(100)) == null,
        )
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
        bridge.performHapticFeedback("wrong-token", "__pref:ambient_theme=1|#5B3CE6|crystal|vivid")
        assertFalse("bad token rejected", AmbientThemePrefs.load(null).enabled)

        // Valid token enables & persists Ambient Glass config and schedules dark launcher icon.
        LauncherIconSwitcher.resetForTest()
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=1|#5B3CE6|crystal|vivid")
        assertTrue("valid token enables ambient", AmbientThemePrefs.load(null).enabled)
        assertEq("enabling ambient schedules dark launcher icon", true, LauncherIconSwitcher.getPendingDark())
        assertEq(
            "bridge JSON reflects updated config",
            "{\"enabled\":true,\"color\":\"#5B3CE6\",\"glass\":\"crystal\",\"glow\":\"vivid\"}",
            bridge.getAmbientThemeJson(),
        )

        // Valid token disables Ambient Glass config cleanly and reschedules non-ambient icon polarity.
        bridge.performHapticFeedback(validToken, "__pref:ambient_theme=0|#264AD9|balanced|rich")
        assertFalse("valid token disables ambient", AmbientThemePrefs.load(null).enabled)
        assertEq("disabling ambient schedules light launcher icon on null/light context", false, LauncherIconSwitcher.getPendingDark())
        LauncherIconSwitcher.resetForTest()
        AmbientThemePrefs.resetCacheForTests()
    }

    @Test
    fun runAll() {
        testNormalizationAndJson()
        testDirectiveParsing()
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
