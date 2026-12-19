package com.paragrav.theme

import android.graphics.Color
import android.os.Build
import android.view.View
import android.view.WindowInsetsController
import org.junit.Test

/**
 * Dual-path pure-JVM + JUnit 4 unit tests for [ActivityPainter] status/navigation bar
 * light/dark icon polarity flags across API 24–29 and API 30+.
 */
class ActivityPainterTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Int, actual: Int) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    @Suppress("DEPRECATION")
    private fun testLegacySystemUiFlags() {
        val unrelated = View.SYSTEM_UI_FLAG_LAYOUT_STABLE

        // API 24 light theme: sets LIGHT_STATUS_BAR only (LIGHT_NAVIGATION_BAR is API 26+)
        val api24Light = ActivityPainter.computeLegacySystemUiVisibility(
            unrelated, false, Build.VERSION_CODES.N,
        )
        assertTrue(
            "API 24 light sets LIGHT_STATUS_BAR",
            (api24Light and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0,
        )
        assertEq(
            "API 24 light does not set LIGHT_NAVIGATION_BAR",
            0,
            api24Light and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR,
        )
        assertTrue("preserves unrelated flag", (api24Light and unrelated) != 0)

        // API 28 light theme: sets both LIGHT_STATUS_BAR and LIGHT_NAVIGATION_BAR
        val api28Light = ActivityPainter.computeLegacySystemUiVisibility(
            unrelated, false, Build.VERSION_CODES.P,
        )
        assertTrue(
            "API 28 light sets LIGHT_STATUS_BAR",
            (api28Light and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0,
        )
        assertTrue(
            "API 28 light sets LIGHT_NAVIGATION_BAR",
            (api28Light and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR) != 0,
        )

        // API 28 dark theme: clears both light bar flags so icons render white
        val api28Dark = ActivityPainter.computeLegacySystemUiVisibility(
            api28Light, true, Build.VERSION_CODES.P,
        )
        assertEq("API 28 dark clears LIGHT_STATUS_BAR", 0, api28Dark and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR)
        assertEq("API 28 dark clears LIGHT_NAVIGATION_BAR", 0, api28Dark and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR)
        assertTrue("dark preserves unrelated flag", (api28Dark and unrelated) != 0)
    }

    private fun testApi30InsetsAppearance() {
        val expectedLight = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
            WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS
        assertEq(
            "API 30+ light sets light status & nav bar appearance",
            expectedLight,
            ActivityPainter.computeInsetsAppearance(false),
        )
        assertEq(
            "API 30+ dark clears light bar appearance (white icons)",
            0,
            ActivityPainter.computeInsetsAppearance(true),
        )
    }

    private fun testEdgeToEdgeNavigationBarPolicy() {
        val surfaces = intArrayOf(
            AmbientThemePrefs.COLOR_LIGHT_BASE,
            AmbientThemePrefs.COLOR_OBSIDIAN,
            ThemeColors.COLOR_LIGHT,
            ThemeColors.COLOR_DARK,
        )
        for (bg in surfaces) {
            assertEq(
                "API 30 edge-to-edge uses transparent nav bar for bg=0x${Integer.toHexString(bg)}",
                Color.TRANSPARENT,
                ActivityPainter.computeNavigationBarColor(bg, Build.VERSION_CODES.R, edgeToEdge = true),
            )
            assertEq(
                "API 34 edge-to-edge uses transparent nav bar for bg=0x${Integer.toHexString(bg)}",
                Color.TRANSPARENT,
                ActivityPainter.computeNavigationBarColor(bg, Build.VERSION_CODES.UPSIDE_DOWN_CAKE, edgeToEdge = true),
            )
            assertEq(
                "API 30 non-edge-to-edge keeps solid bg=0x${Integer.toHexString(bg)}",
                bg,
                ActivityPainter.computeNavigationBarColor(bg, Build.VERSION_CODES.R, edgeToEdge = false),
            )
            assertEq(
                "API 29 legacy keeps solid bg=0x${Integer.toHexString(bg)}",
                bg,
                ActivityPainter.computeNavigationBarColor(bg, Build.VERSION_CODES.Q, edgeToEdge = true),
            )
            assertEq(
                "API 24 legacy keeps solid bg=0x${Integer.toHexString(bg)}",
                bg,
                ActivityPainter.computeNavigationBarColor(bg, Build.VERSION_CODES.N, edgeToEdge = true),
            )
        }

        assertTrue(
            "API 30 edge-to-edge disables nav bar contrast scrim",
            ActivityPainter.shouldDisableNavigationBarContrast(Build.VERSION_CODES.R, edgeToEdge = true),
        )
        assertTrue(
            "API 34 edge-to-edge disables nav bar contrast scrim",
            ActivityPainter.shouldDisableNavigationBarContrast(Build.VERSION_CODES.UPSIDE_DOWN_CAKE, edgeToEdge = true),
        )
        assertTrue(
            "API 30 non-edge-to-edge keeps default contrast scrim",
            !ActivityPainter.shouldDisableNavigationBarContrast(Build.VERSION_CODES.R, edgeToEdge = false),
        )
        assertTrue(
            "API 29 legacy keeps default contrast scrim",
            !ActivityPainter.shouldDisableNavigationBarContrast(Build.VERSION_CODES.Q, edgeToEdge = true),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testLegacySystemUiFlags()
        testApi30InsetsAppearance()
        testEdgeToEdgeNavigationBarPolicy()
        println("ActivityPainterTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ActivityPainterTest().runSuite()
        }
    }
}
