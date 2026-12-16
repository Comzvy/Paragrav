package com.paragrav.ui.webview

import org.junit.Test

/**
 * Pure-JVM + JUnit 4 unit test for [WebViewCompatCheck]: version-string parsing,
 * the floor comparison, and the user-facing warning text.
 */
class WebViewCompatCheckTest {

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

    /** The bundle's real floor is 119 (Promise.withResolvers); keep it a single constant. */
    private fun floorConstantIsTheDocumentedOne() {
        assertEq("required floor", 119, WebViewCompatCheck.REQUIRED_WEBVIEW_MAJOR)
    }

    private fun parseMajorHandlesRealVersionNames() {
        assertEq("play webview", 119, WebViewCompatCheck.parseMajor("119.0.6045.193"))
        assertEq("chrome", 120, WebViewCompatCheck.parseMajor("120.0.6099.144"))
        assertEq("four digit major", 1234, WebViewCompatCheck.parseMajor("1234.5.6.7"))
        assertEq("bare major", 111, WebViewCompatCheck.parseMajor("111"))
        assertEq("leading/trailing space", 99, WebViewCompatCheck.parseMajor("  99.0.4844.88 "))
    }

    private fun parseMajorRejectsJunk() {
        assertEq("null", 0, WebViewCompatCheck.parseMajor(null))
        assertEq("empty", 0, WebViewCompatCheck.parseMajor(""))
        assertEq("blank", 0, WebViewCompatCheck.parseMajor("   "))
        assertEq("no leading digit", 0, WebViewCompatCheck.parseMajor("v119.0.0"))
        assertEq("word", 0, WebViewCompatCheck.parseMajor("unknown"))
    }

    private fun isBelowFloorUsesTheConstant() {
        assertTrue("118 is below", WebViewCompatCheck.isBelowFloor(118))
        assertTrue("99 is below", WebViewCompatCheck.isBelowFloor(99))
        assertTrue("4 (old stock webview) is below", WebViewCompatCheck.isBelowFloor(4))
        assertFalse("119 meets floor", WebViewCompatCheck.isBelowFloor(119))
        assertFalse("120 is fine", WebViewCompatCheck.isBelowFloor(120))
        // Unknown must never be reported as a verdict, or API 24-25 would warn on every launch.
        assertFalse("unknown major is not below", WebViewCompatCheck.isBelowFloor(0))
        assertFalse("negative major is not below", WebViewCompatCheck.isBelowFloor(-1))
    }

    private fun buildWarningNamesTheDetectedVersionAndFloor() {
        val w = WebViewCompatCheck.buildWarning("com.google.android.webview", "111.0.5563.116")
        assertTrue("names the detected version", w.contains("111.0.5563.116"))
        assertTrue("names the provider", w.contains("com.google.android.webview"))
        assertTrue("names the floor", w.contains("119"))
        assertTrue("tells the user what to do", w.contains("Update"))

        val missing = WebViewCompatCheck.buildWarning(null, null)
        assertTrue("null version degrades to ?", missing.contains("WebView ?"))
        assertTrue("null provider degrades", missing.contains("unknown"))
        assertTrue("still names the floor", missing.contains("119"))
    }

    @Test
    fun runSuite() {
        passed = 0
        floorConstantIsTheDocumentedOne()
        parseMajorHandlesRealVersionNames()
        parseMajorRejectsJunk()
        isBelowFloorUsesTheConstant()
        buildWarningNamesTheDetectedVersionAndFloor()
        println("WebViewCompatCheckTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            WebViewCompatCheckTest().runSuite()
        }
    }
}
