package com.paragrav.theme

import com.paragrav.bridge.UiBridge
import com.paragrav.ui.MainActivity
import org.junit.Test

/**
 * Dual-path pure-JVM + JUnit 4 unit tests verifying 100% stock dark/light/system
 * theme parity in `com.paragrav.theme` (colors, prefs, resolver, and exact public API).
 */
class ThemeParityTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private fun testStockThemeColorsAndPrefs() {
        assertEq("MODE_SYSTEM", 0, ThemeColors.MODE_SYSTEM)
        assertEq("MODE_DARK", 1, ThemeColors.MODE_DARK)
        assertEq("MODE_LIGHT", 2, ThemeColors.MODE_LIGHT)

        assertEq("COLOR_DARK", 0xFF101010.toInt(), ThemeColors.COLOR_DARK)
        assertEq("COLOR_LIGHT", 0xFFFFFFFF.toInt(), ThemeColors.COLOR_LIGHT)

        assertEq("THEME_DARK", "dark", ThemeColors.THEME_DARK)
        assertEq("THEME_LIGHT", "light", ThemeColors.THEME_LIGHT)

        assertEq("BG_DARK_HEX", "#101010", ThemeColors.BG_DARK_HEX)
        assertEq("BG_LIGHT_HEX", "#ffffff", ThemeColors.BG_LIGHT_HEX)
        assertEq("FG_DARK_HEX", "#ffffff", ThemeColors.FG_DARK_HEX)
        assertEq("FG_LIGHT_HEX", "#101010", ThemeColors.FG_LIGHT_HEX)

        assertEq("PREFS name", "agy_prefs", ThemePrefs.PREFS)
        assertEq("KEY_MODE", "theme_mode_v4", ThemePrefs.KEY_MODE)
    }

    private fun testThemeResolverParity() {
        assertTrue("MODE_DARK resolves dark", ThemeResolver.isDark(ThemeColors.MODE_DARK, null))
        assertFalse("MODE_LIGHT resolves light", ThemeResolver.isDark(ThemeColors.MODE_LIGHT, null))
        assertFalse(
            "MODE_SYSTEM falls back to light on null context",
            ThemeResolver.isDark(ThemeColors.MODE_SYSTEM, null),
        )
        assertFalse("isSystemDark(null) defaults false", ThemeResolver.isSystemDark(null))
        assertFalse(
            "unknown mode falls back to system/light on null context",
            ThemeResolver.isDark(99, null),
        )
    }

    private fun testStockThemeManagerSurfaceAndClassCount() {
        val expectedMethods = setOf(
            "updateContext",
            "mode",
            "setTheme",
            "setThemeByUser",
            "onVisualThemeChanged",
            "getTheme",
            "getSystemTheme",
            "isDark",
            "getBackgroundColor",
            "getBackgroundHex",
            "getForegroundHex",
            "applyLauncherIcon",
            "applyToActivity",
            "applyToWebView",
        )
        val declaredPublic = ThemeManager::class.java.declaredMethods
            .filter { java.lang.reflect.Modifier.isPublic(it.modifiers) && !it.isSynthetic }
            .map { it.name }
            .toSet()
        assertEq("ThemeManager exposes exact stock public API", expectedMethods, declaredPublic)
    }

    private fun testFirstOpenDefaultsAndLauncherSwitchGuard() {
        // Desktop Mode defaults to enabled when no Activity override is present.
        assertTrue("UiBridge.isDesktopMode defaults true", UiBridge().isDesktopMode())

        // Dynamic launcher icon switching must never run during first-open permission prompts
        // or in-task settings/picker/OAuth flows (which would force-finish the live task).
        assertFalse(
            "blocked before UI loads",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = false,
                storagePermissionSettled = true,
            ),
        )
        assertFalse(
            "blocked while awaiting storage permission",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = true,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
            ),
        )
        assertFalse(
            "blocked while storage permission unsettled",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = false,
            ),
        )
        assertFalse(
            "blocked while awaiting notification settings",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = true,
                appLoaded = true,
                storagePermissionSettled = true,
            ),
        )
        assertFalse(
            "blocked when suppressed for external/in-task flow",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = true,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
            ),
        )
        assertFalse(
            "blocked during configuration change",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = true,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
            ),
        )
        assertTrue(
            "allowed when backgrounded after UI load and permissions settled",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
            ),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testStockThemeColorsAndPrefs()
        testThemeResolverParity()
        testStockThemeManagerSurfaceAndClassCount()
        testFirstOpenDefaultsAndLauncherSwitchGuard()
        println("ThemeParityTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ThemeParityTest().runSuite()
        }
    }
}
