package com.paragrav.theme

import android.content.Intent
import android.content.res.Configuration
import com.paragrav.bridge.UiBridge
import com.paragrav.core.AgentNotificationManager
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity
import com.paragrav.ui.launcher.LauncherTrampolineActivity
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

    private fun testLauncherTrampolineAndAuthoritativeResolution() {
        // LauncherDarkActivity & LauncherLightActivity MUST be lightweight trampolines
        // (not subclasses of MainActivity) so MainActivity stays the sole live task root
        // and onStop()/background icon switches never force-finish the live app.
        assertTrue(
            "LauncherDarkActivity extends LauncherTrampolineActivity",
            LauncherTrampolineActivity::class.java.isAssignableFrom(LauncherDarkActivity::class.java),
        )
        assertTrue(
            "LauncherLightActivity extends LauncherTrampolineActivity",
            LauncherTrampolineActivity::class.java.isAssignableFrom(LauncherLightActivity::class.java),
        )
        assertFalse(
            "LauncherDarkActivity does not extend MainActivity",
            MainActivity::class.java.isAssignableFrom(LauncherDarkActivity::class.java),
        )
        assertFalse(
            "LauncherLightActivity does not extend MainActivity",
            MainActivity::class.java.isAssignableFrom(LauncherLightActivity::class.java),
        )

        // Trampoline action forwarding: skip plain ACTION_MAIN, preserve notification & VIEW actions.
        assertFalse("null action not forwarded", LauncherTrampolineActivity.shouldForwardAction(null))
        assertFalse("blank action not forwarded", LauncherTrampolineActivity.shouldForwardAction("   "))
        assertFalse("ACTION_MAIN not forwarded", LauncherTrampolineActivity.shouldForwardAction(Intent.ACTION_MAIN))
        assertTrue(
            "notification action forwarded to MainActivity",
            LauncherTrampolineActivity.shouldForwardAction(AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION),
        )
        assertTrue(
            "VIEW deep-link action forwarded to MainActivity",
            LauncherTrampolineActivity.shouldForwardAction(Intent.ACTION_VIEW),
        )

        // Active trampoline tracking guard.
        LauncherTrampolineActivity.setActiveTrampolineClassForTest(LauncherDarkActivity::class.java)
        assertEq(
            "active trampoline class tracked",
            LauncherDarkActivity::class.java,
            LauncherTrampolineActivity.getActiveTrampolineClass(),
        )
        assertFalse(
            "cannot disable transiently launching LauncherDarkActivity",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetDark = false,
                liveActivityClassName = LauncherTrampolineActivity.getActiveTrampolineClass()?.name,
            ),
        )
        LauncherTrampolineActivity.setActiveTrampolineClassForTest(null)
        assertEq("active trampoline cleared", null, LauncherTrampolineActivity.getActiveTrampolineClass())

        // Authoritative launcher dark resolution (Ambient Glass + System/Dark/Light modes).
        assertFalse(
            "MODE_SYSTEM + light OS + ambient off -> light icon",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_SYSTEM, systemDark = false, ambientEnabled = false),
        )
        assertTrue(
            "MODE_SYSTEM + dark OS + ambient off -> dark icon",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_SYSTEM, systemDark = true, ambientEnabled = false),
        )
        assertTrue(
            "MODE_DARK + light OS + ambient off -> dark icon",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_DARK, systemDark = false, ambientEnabled = false),
        )
        assertFalse(
            "MODE_LIGHT + dark OS + ambient off -> light icon",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_LIGHT, systemDark = true, ambientEnabled = false),
        )
        assertTrue(
            "MODE_SYSTEM + light OS + ambient Night ON -> dark icon (Ambient Glass regression)",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_SYSTEM, systemDark = false, ambientEnabled = true),
        )
        assertTrue(
            "MODE_LIGHT + light OS + ambient Night ON -> dark icon (Ambient Glass regression)",
            ThemeController.resolveLauncherDark(ThemeColors.MODE_LIGHT, systemDark = false, ambientEnabled = true),
        )
        assertFalse(
            "MODE_SYSTEM + dark OS + ambient Light ON -> light icon",
            ThemeController.resolveLauncherDark(
                ThemeColors.MODE_SYSTEM,
                systemDark = true,
                ambientEnabled = true,
                ambientDark = false,
            ),
        )
        assertFalse(
            "MODE_DARK + dark OS + ambient Light ON -> light icon",
            ThemeController.resolveLauncherDark(
                ThemeColors.MODE_DARK,
                systemDark = true,
                ambientEnabled = true,
                ambientDark = false,
            ),
        )
        assertFalse(
            "MODE_DARK + light OS + ambient Light ON -> light icon",
            ThemeController.resolveLauncherDark(
                ThemeColors.MODE_DARK,
                systemDark = false,
                ambientEnabled = true,
                ambientDark = false,
            ),
        )
        assertTrue(
            "MODE_LIGHT + light OS + ambient Night ON (explicit ambientDark=true) -> dark icon",
            ThemeController.resolveLauncherDark(
                ThemeColors.MODE_LIGHT,
                systemDark = false,
                ambientEnabled = true,
                ambientDark = true,
            ),
        )

        // Direct uiMode decoding for onConfigurationChanged(newConfig) without stale resources.
        assertEq(
            "UI_MODE_NIGHT_YES decodes true",
            true,
            ThemeResolver.nightFromUiMode(Configuration.UI_MODE_NIGHT_YES),
        )
        assertEq(
            "UI_MODE_NIGHT_NO decodes false",
            false,
            ThemeResolver.nightFromUiMode(Configuration.UI_MODE_NIGHT_NO),
        )
        assertEq(
            "UI_MODE_NIGHT_UNDEFINED decodes null",
            null,
            ThemeResolver.nightFromUiMode(Configuration.UI_MODE_NIGHT_UNDEFINED),
        )

        // Null-context authoritative resolution honors cached AmbientThemePrefs (Night vs Light).
        AmbientThemePrefs.resetCacheForTests()
        assertFalse("resolveLauncherDark(null) defaults light when ambient off", ThemeController.resolveLauncherDark(null))
        AmbientThemePrefs.save(null, AmbientThemeConfig(enabled = true, mode = AmbientThemePrefs.MODE_DARK))
        assertTrue("resolveLauncherDark(null) resolves dark when ambient Night on", ThemeController.resolveLauncherDark(null))
        AmbientThemePrefs.save(null, AmbientThemeConfig(enabled = true, mode = AmbientThemePrefs.MODE_LIGHT))
        assertFalse("resolveLauncherDark(null) resolves light when ambient Light on", ThemeController.resolveLauncherDark(null))
        AmbientThemePrefs.resetCacheForTests()

        // Preset variant resolution (Default Blue + all 7 Ambient Glass presets + nearest-color fallback).
        assertEq(
            "ambient off + light -> LIGHT (default blue)",
            LauncherIconVariant.LIGHT,
            LauncherIconSwitcher.resolveVariant(dark = false, ambientEnabled = false, ambientColorHex = "#0F8A78"),
        )
        assertEq(
            "ambient off + dark -> DARK (default blue)",
            LauncherIconVariant.DARK,
            LauncherIconSwitcher.resolveVariant(dark = true, ambientEnabled = false, ambientColorHex = "#B8254A"),
        )
        assertEq(
            "cobalt dark preset exact match",
            LauncherIconVariant.COBALT_DARK,
            LauncherIconSwitcher.resolveVariant(dark = true, ambientEnabled = true, ambientColorHex = "#264AD9"),
        )
        assertEq(
            "indigo light preset exact match",
            LauncherIconVariant.INDIGO_LIGHT,
            LauncherIconSwitcher.resolveVariant(dark = false, ambientEnabled = true, ambientColorHex = "#5B3CE6"),
        )
        assertEq(
            "ocean dark preset exact match",
            LauncherIconVariant.OCEAN_DARK,
            LauncherIconSwitcher.resolveVariant(dark = true, ambientEnabled = true, ambientColorHex = "#0D74B8"),
        )
        assertEq(
            "aurora light preset exact match",
            LauncherIconVariant.AURORA_LIGHT,
            LauncherIconSwitcher.resolveVariant(dark = false, ambientEnabled = true, ambientColorHex = "#0F8A78"),
        )
        assertEq(
            "crimson dark preset exact match",
            LauncherIconVariant.CRIMSON_DARK,
            LauncherIconSwitcher.resolveVariant(dark = true, ambientEnabled = true, ambientColorHex = "#B8254A"),
        )
        assertEq(
            "rose light preset exact match",
            LauncherIconVariant.ROSE_LIGHT,
            LauncherIconSwitcher.resolveVariant(dark = false, ambientEnabled = true, ambientColorHex = "#A62B7A"),
        )
        assertEq(
            "amber dark preset exact match",
            LauncherIconVariant.AMBER_DARK,
            LauncherIconSwitcher.resolveVariant(dark = true, ambientEnabled = true, ambientColorHex = "#C26A18"),
        )
        assertEq(
            "custom warm orange resolves to nearest preset (AMBER_LIGHT)",
            LauncherIconVariant.AMBER_LIGHT,
            LauncherIconSwitcher.resolveVariant(dark = false, ambientEnabled = true, ambientColorHex = "#D07020"),
        )
        assertFalse(
            "cannot disable transiently launching preset trampoline when switching to DARK",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetVariant = LauncherIconVariant.DARK,
                liveActivityClassName = LauncherIconVariant.COBALT_LIGHT.activityClass.name,
            ),
        )
        assertTrue(
            "can apply switch when live activity matches target variant",
            LauncherIconSwitcher.canSafelyApplySwitch(
                targetVariant = LauncherIconVariant.COBALT_LIGHT,
                liveActivityClassName = LauncherIconVariant.COBALT_LIGHT.activityClass.name,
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
        testLauncherIconSwitcherLiveActivitySafety()
        testLauncherTrampolineAndAuthoritativeResolution()
        println("ThemeParityTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ThemeParityTest().runSuite()
        }
    }
}
