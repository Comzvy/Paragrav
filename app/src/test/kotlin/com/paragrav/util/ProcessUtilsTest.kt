package com.paragrav.util

import android.os.Build
import org.junit.Test
import java.io.File
import java.nio.charset.StandardCharsets
import java.util.concurrent.TimeUnit

/**
 * Pure-JVM regression tests for API 24-safe process helpers.
 * Android unit-test stubs report [Build.VERSION.SDK_INT] 0, which must take the
 * same fallback path as API 24/25 rather than calling API 26 ProcessBuilder.Redirect.
 */
class ProcessUtilsTest {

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

    private fun shellCommand(script: String): ProcessBuilder {
        return if (isWindows()) {
            ProcessBuilder("cmd.exe", "/c", script)
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            ProcessBuilder(sh, "-c", script)
        }
    }

    private fun testRedirectSkippedWhenApi26Unavailable() {
        assertTrue(
            "unit-test SDK_INT is below Oreo so API 26 Process IO is unavailable",
            Build.VERSION.SDK_INT < Build.VERSION_CODES.O,
        )
        assertFalse("supportsApi26ProcessIo is false on API 24/25 stubs", ProcessUtils.supportsApi26ProcessIo())

        val pb = ProcessBuilder("true")
        assertFalse(
            "redirectDetachedToDevNull refuses API 26 Redirect on API 24/25",
            ProcessUtils.redirectDetachedToDevNull(pb),
        )
        val log = File.createTempFile("agy-redirect-", ".log")
        try {
            assertFalse(
                "redirectOutputAppend refuses API 26 Redirect on API 24/25",
                ProcessUtils.redirectOutputAppend(pb, log),
            )
        } finally {
            log.delete()
        }
    }

    private fun testDrainMergedOutputToFileCapturesStdout() {
        val log = File.createTempFile("agy-drain-", ".log")
        log.writeText("")
        try {
            val pb = if (isWindows()) {
                ProcessBuilder("cmd.exe", "/c", "echo drain-marker-xyz")
            } else {
                shellCommand("echo drain-marker-xyz")
            }
            pb.redirectErrorStream(true)
            val proc = pb.start()
            try {
                proc.outputStream.close()
            } catch (_: Exception) {
            }
            val drainer = ProcessUtils.drainMergedOutputToFile(proc, log, "TestDrainToFile")
            assertTrue("drain fallback process exits", ProcessUtils.waitFor(proc, 5, TimeUnit.SECONDS))
            ProcessUtils.joinQuietly(drainer, 1000L)
            val body = String(log.readBytes(), StandardCharsets.UTF_8)
            assertTrue("drain fallback wrote process output to the log file", body.contains("drain-marker-xyz"))
        } finally {
            log.delete()
        }
    }

    private fun testWaitAndDestroyStayApi24Safe() {
        val pb = if (isWindows()) {
            ProcessBuilder("ping", "-n", "6", "127.0.0.1")
        } else {
            shellCommand("sleep 5")
        }
        val proc = pb.start()
        try {
            proc.outputStream.close()
        } catch (_: Exception) {
        }
        val finished = ProcessUtils.waitFor(proc, 200L, TimeUnit.MILLISECONDS)
        assertFalse("bounded wait times out without API 26 waitFor", finished)
        ProcessUtils.destroyForciblyCompat(proc)
        assertTrue(
            "destroyForciblyCompat reaps the child on API 24/25",
            ProcessUtils.waitFor(proc, 3, TimeUnit.SECONDS),
        )
        assertFalse("destroyed process is not alive", ProcessUtils.isAlive(proc))
    }

    @Test
    fun runSuite() {
        passed = 0
        testRedirectSkippedWhenApi26Unavailable()
        testDrainMergedOutputToFileCapturesStdout()
        testWaitAndDestroyStayApi24Safe()
        println("ProcessUtilsTest: ALL $passed ASSERTIONS PASSED")
    }
}
