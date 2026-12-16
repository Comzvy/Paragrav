package com.paragrav.core

import org.junit.Test
import java.io.File

/**
 * Pure-JVM unit tests for [CoreServerService] daemon command execution
 * deadlock prevention (#27).
 */
class CoreServerServiceTest {

    private var passed = 0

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

    private fun isWindows(): Boolean =
        (System.getProperty("os.name") ?: "").lowercase(java.util.Locale.US).contains("win")

    private fun testRunDaemonCommandDrainsLargeOutputWithoutDeadlock() {
        val pb = if (isWindows()) {
            val line = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            ProcessBuilder("cmd.exe", "/c", "for /L %i in (1,1,1200) do @(echo $line& echo $line 1>&2)")
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            val script = "i=0; line='0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'; " +
                "while [ \$i -lt 1200 ]; do echo \"\$line\"; echo \"\$line\" >&2; i=\$((i+1)); done"
            ProcessBuilder(sh, "-c", script)
        }
        val start = System.currentTimeMillis()
        val finished = CoreServerService.runDaemonCommand(pb, 8000L, "TestDaemonDrain")
        val elapsed = System.currentTimeMillis() - start
        assertTrue("daemon command writing >128KiB finished cleanly", finished)
        assertTrue("completed without pipe deadlock (elapsed=${elapsed}ms)", elapsed < 7500L)
    }

    private fun testRunDaemonCommandEnforcesTimeout() {
        val pb = if (isWindows()) {
            ProcessBuilder("ping", "-n", "6", "127.0.0.1")
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            ProcessBuilder(sh, "-c", "sleep 5")
        }
        val start = System.currentTimeMillis()
        val finished = CoreServerService.runDaemonCommand(pb, 250L, "TestDaemonTimeout")
        val elapsed = System.currentTimeMillis() - start
        assertFalse("slow daemon command times out", finished)
        assertTrue("timeout bounded (elapsed=${elapsed}ms)", elapsed < 3000L)
    }

    @Test
    fun runSuite() {
        passed = 0
        testRunDaemonCommandDrainsLargeOutputWithoutDeadlock()
        testRunDaemonCommandEnforcesTimeout()
        println("CoreServerServiceTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            CoreServerServiceTest().runSuite()
        }
    }
}
