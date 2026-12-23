package com.paragrav.core

import org.junit.Test
import java.io.File
import java.nio.file.Files

/**
 * Pure-JVM unit tests for [PhantomProcessGuard] diagnostic hints,
 * shell command formatting, and `rish_shizuku.dex` discovery.
 */
class PhantomProcessGuardTest {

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

    private fun testExitHint() {
        val hint137 = PhantomProcessGuard.exitHint(137)
        assertTrue("137 mentions Phantom Process Killer", hint137.contains("Phantom Process Killer"))
        assertTrue("137 mentions Disable child process restrictions", hint137.contains("Disable child process restrictions"))
        assertTrue("137 mentions Shizuku", hint137.contains("Shizuku"))

        assertEq("0 -> empty hint", "", PhantomProcessGuard.exitHint(0))
        assertEq("1 -> empty hint", "", PhantomProcessGuard.exitHint(1))
        assertEq("143 -> empty hint", "", PhantomProcessGuard.exitHint(143))
    }

    private fun testBuildApplyCommand() {
        val cmd = PhantomProcessGuard.buildApplyCommand()
        assertTrue(
            "sets max_phantom_processes",
            cmd.contains("device_config put activity_manager max_phantom_processes 2147483647")
        )
        assertTrue(
            "disables monitor phantom procs",
            cmd.contains("settings put global settings_enable_monitor_phantom_procs false")
        )
    }

    private fun testFindRishDex() {
        assertEq("null filesDir -> null", null, PhantomProcessGuard.findRishDex(null))

        val tmp = Files.createTempDirectory("paragrav-rish-dex-").toFile()
        try {
            assertEq("empty dir -> null", null, PhantomProcessGuard.findRishDex(tmp))

            val shareDir = File(tmp, "usr/share/rish")
            shareDir.mkdirs()
            val dex = File(shareDir, "rish_shizuku.dex")
            dex.writeText("stub")
            assertEq("finds dex in usr/share/rish", dex.absolutePath, PhantomProcessGuard.findRishDex(tmp)?.absolutePath)
        } finally {
            tmp.deleteRecursively()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testExitHint()
        testBuildApplyCommand()
        testFindRishDex()
        println("PhantomProcessGuardTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            PhantomProcessGuardTest().runSuite()
        }
    }
}
