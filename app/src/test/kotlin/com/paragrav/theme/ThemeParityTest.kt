package com.paragrav.theme

import com.paragrav.bridge.UiBridge
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity
import com.paragrav.ui.splash.SplashController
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

        assertEq("COLOR_DARK", 0xFF131314.toInt(), ThemeColors.COLOR_DARK)
        assertEq("COLOR_LIGHT", 0xFFFBF9F7.toInt(), ThemeColors.COLOR_LIGHT)

        assertEq("THEME_DARK", "dark", ThemeColors.THEME_DARK)
        assertEq("THEME_LIGHT", "light", ThemeColors.THEME_LIGHT)

        assertEq("BG_DARK_HEX", "#131314", ThemeColors.BG_DARK_HEX)
        assertEq("BG_LIGHT_HEX", "#FBF9F7", ThemeColors.BG_LIGHT_HEX)
        assertEq("FG_DARK_HEX", "#E3E3E3", ThemeColors.FG_DARK_HEX)
        assertEq("FG_LIGHT_HEX", "#000000", ThemeColors.FG_LIGHT_HEX)

        assertEq("SplashController.DISMISS_DURATION_MS", 140L, SplashController.DISMISS_DURATION_MS)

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
                isFinishing = true,
            ),
        )
        assertFalse(
            "blocked in onStop when no switch is pending",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = false,
                liveActivityClassName = MainActivity::class.java.name,
                pendingDark = null,
            ),
        )
        // Screenshot / Recents / Edit / App-Switch regression guard:
        // disabling the live non-finishing launcher Activity in onStop() causes Android
        // WindowManager to force-finish the Activity and vanish its Task even with DONT_KILL_APP.
        assertFalse(
            "blocked in onStop when switching LauncherDarkActivity -> Light while live (screenshot force-close regression)",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = false,
                liveActivityClassName = LauncherDarkActivity::class.java.name,
                pendingDark = false,
            ),
        )
        assertFalse(
            "blocked in onStop when switching LauncherLightActivity -> Dark while live (screenshot force-close regression)",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = false,
                liveActivityClassName = LauncherLightActivity::class.java.name,
                pendingDark = true,
            ),
        )
        assertTrue(
            "allowed in onStop when Activity is finishing",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = true,
                liveActivityClassName = LauncherDarkActivity::class.java.name,
                pendingDark = false,
            ),
        )
        assertTrue(
            "allowed in onStop when live Activity is deep-link MainActivity",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = false,
                liveActivityClassName = MainActivity::class.java.name,
                pendingDark = false,
            ),
        )
        assertTrue(
            "allowed in onStop when disabled component differs from live launcher Activity",
            MainActivity.shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = false,
                suppressLauncherSwitchOnStop = false,
                awaitingStoragePermissionResult = false,
                awaitingNotificationSettingsResult = false,
                appLoaded = true,
                storagePermissionSettled = true,
                isFinishing = false,
                liveActivityClassName = LauncherLightActivity::class.java.name,
                pendingDark = false,
            ),
        )
    }

    private fun testLauncherIconSwitcherLiveActivitySafety() {
        assertFalse(
            "cannot disable live LauncherDarkActivity when switching to light",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = false,
                liveActivityClassName = LauncherDarkActivity::class.java.name,
            ),
        )
        assertFalse(
            "cannot disable live LauncherLightActivity when switching to dark",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = true,
                liveActivityClassName = LauncherLightActivity::class.java.name,
            ),
        )
        assertTrue(
            "safe to ensure LauncherDarkActivity when LauncherDarkActivity is live",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = true,
                liveActivityClassName = LauncherDarkActivity::class.java.name,
            ),
        )
        assertTrue(
            "safe to ensure LauncherLightActivity when LauncherLightActivity is live",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = false,
                liveActivityClassName = LauncherLightActivity::class.java.name,
            ),
        )
        assertTrue(
            "safe to switch either icon when MainActivity (deep link) is live",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = false,
                liveActivityClassName = MainActivity::class.java.name,
            ) && LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = true,
                liveActivityClassName = MainActivity::class.java.name,
            ),
        )
        assertTrue(
            "safe to switch when no Activity is live (onDestroy / onTaskRemoved)",
            LauncherIconSwitcher.canSafelyApplySwitch(targetDark = false, liveActivityClassName = null) &&
                LauncherIconSwitcher.canSafelyApplySwitch(targetDark = true, liveActivityClassName = null),
        )

        LauncherIconSwitcher.resetForTest()
        assertEq("pendingDark starts null", null, LauncherIconSwitcher.getPendingDark())
        LauncherIconSwitcher.scheduleSwitch(false)
        assertEq("pendingDark stores light target", false, LauncherIconSwitcher.getPendingDark())
        LauncherIconSwitcher.onAppBackgrounded(null)
        assertEq("pendingDark preserved when context is null", false, LauncherIconSwitcher.getPendingDark())
        LauncherIconSwitcher.scheduleSwitch(true)
        assertEq("pendingDark updated to dark target", true, LauncherIconSwitcher.getPendingDark())
        LauncherIconSwitcher.resetForTest()
    }

    @Test
    fun runSuite() {
        passed = 0
        testStockThemeColorsAndPrefs()
        testThemeResolverParity()
        testStockThemeManagerSurfaceAndClassCount()
        testFirstOpenDefaultsAndLauncherSwitchGuard()
        testLauncherIconSwitcherLiveActivitySafety()
        println("ThemeParityTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ThemeParityTest().runSuite()
        }
    }
}
