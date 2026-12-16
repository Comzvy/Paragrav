package com.paragrav.ui.touch

import com.paragrav.ui.splash.SplashOverlayHtml
import org.junit.Test
import kotlin.math.abs

/**
 * Dual-path pure-JVM + JUnit 4 unit tests for [TouchMotionHelper] finger-tracking
 * physics (`rubberBand`, `shouldCommitGesture`, `settleDurationMs`) and stock
 * splash touch ergonomics.
 */
class TouchMotionHelperTest {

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

    private fun testRubberBandPhysics() {
        assertEq("zero offset -> 0", 0f, TouchMotionHelper.rubberBand(0f, 400f))
        assertEq("zero dimension -> 0", 0f, TouchMotionHelper.rubberBand(100f, 0f))
        assertEq("negative dimension -> 0", 0f, TouchMotionHelper.rubberBand(100f, -50f))
        assertEq("zero coefficient -> 0", 0f, TouchMotionHelper.rubberBand(100f, 400f, 0f))

        val rSmall = TouchMotionHelper.rubberBand(20f, 400f)
        val rMid = TouchMotionHelper.rubberBand(120f, 400f)
        val rLarge = TouchMotionHelper.rubberBand(500f, 400f)
        val rHuge = TouchMotionHelper.rubberBand(5000f, 400f)

        assertTrue("small positive pull stays positive", rSmall > 0f)
        assertTrue("monotonic small < mid", rSmall < rMid)
        assertTrue("monotonic mid < large", rMid < rLarge)
        assertTrue("monotonic large < huge", rLarge < rHuge)
        assertTrue("damped below raw * coeff (120)", rMid < 120f * 0.55f)
        assertTrue("bounded strictly below dimension even for huge pull", rHuge < 400f)

        val rNeg = TouchMotionHelper.rubberBand(-120f, 400f)
        assertTrue("odd symmetry for negative pull", abs(rNeg + rMid) < 1e-5f)
        assertTrue("negative pull remains negative", rNeg < 0f)
    }

    private fun testShouldCommitGesture() {
        // Distance threshold without fling
        assertTrue(
            "commits past threshold at zero velocity",
            TouchMotionHelper.shouldCommitGesture(120f, 0f, 96f, 600f),
        )
        assertTrue(
            "commits right at threshold",
            TouchMotionHelper.shouldCommitGesture(96f, 0f, 96f, 600f),
        )
        assertFalse(
            "cancels below threshold with gentle velocity",
            TouchMotionHelper.shouldCommitGesture(48f, 150f, 96f, 600f),
        )

        // Velocity fling overrides short distance
        assertTrue(
            "commits short drag with fast forward fling",
            TouchMotionHelper.shouldCommitGesture(28f, 750f, 96f, 600f),
        )
        assertTrue(
            "commits zero displacement on fast forward fling",
            TouchMotionHelper.shouldCommitGesture(0f, 600f, 96f, 600f),
        )

        // Reverse fling cancels even past distance threshold
        assertFalse(
            "cancels past threshold when user flings backward",
            TouchMotionHelper.shouldCommitGesture(150f, -720f, 96f, 600f),
        )
        assertFalse(
            "cancels negative displacement even with forward velocity",
            TouchMotionHelper.shouldCommitGesture(-15f, 720f, 96f, 600f),
        )
        assertFalse(
            "cancels negative displacement with zero velocity",
            TouchMotionHelper.shouldCommitGesture(-40f, 0f, 96f, 600f),
        )
    }

    private fun testSettleDurationMs() {
        assertEq("zero remaining -> minMs", 140L, TouchMotionHelper.settleDurationMs(0f, 0f))
        assertEq("sub-pixel remaining -> minMs", 140L, TouchMotionHelper.settleDurationMs(0.25f, 500f))

        val slowShort = TouchMotionHelper.settleDurationMs(180f, 0f)
        val slowLong = TouchMotionHelper.settleDurationMs(360f, 0f)
        val fastLong = TouchMotionHelper.settleDurationMs(360f, 1800f)

        assertTrue("slowShort in [140, 320]", slowShort in 140L..320L)
        assertTrue("slowLong in [140, 320]", slowLong in 140L..320L)
        assertTrue("fastLong in [140, 320]", fastLong in 140L..320L)
        assertTrue("longer distance takes >= shorter distance", slowLong >= slowShort)
        assertTrue("faster velocity settles <= slower velocity", fastLong <= slowLong)

        assertEq(
            "handles negative remaining & velocity symmetrically",
            TouchMotionHelper.settleDurationMs(240f, 900f),
            TouchMotionHelper.settleDurationMs(-240f, -900f),
        )
        assertEq(
            "respects custom min/max clamps",
            220L,
            TouchMotionHelper.settleDurationMs(10_000f, 0f, minMs = 100L, maxMs = 220L),
        )
    }

    private fun testStockSplashOverlayTouchErgonomics() {
        val html = SplashOverlayHtml.getOverlayHtml(null, "test error", "#ffffff", "#101010", true)
        assertTrue("default title is Paragrav", html.contains("<div class=\"title\">Paragrav</div>"))
        assertTrue("uses touch-action manipulation", html.contains("touch-action: manipulation"))
        assertTrue("uses >= 48px touch targets", html.contains("min-height: 48px"))
        assertTrue("includes active press scale", html.contains(".btn:active"))
        assertFalse("zero backdrop-filter blur", html.contains("backdrop-filter"))
    }

    @Test
    fun runSuite() {
        passed = 0
        testRubberBandPhysics()
        testShouldCommitGesture()
        testSettleDurationMs()
        testStockSplashOverlayTouchErgonomics()
        println("TouchMotionHelperTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            TouchMotionHelperTest().runSuite()
        }
    }
}
