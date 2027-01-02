package com.paragrav.core

import org.junit.Test
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files

/**
 * Pure-JVM unit tests for [CoreEnvironment] adaptive `GOMEMLIMIT`
 * tiering, explicit override preservation, and `/proc/meminfo` parsing.
 */
class CoreEnvironmentTest {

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

    private fun testComputeGoMemLimitTiers() {
        val gib = CoreEnvironment.GIB
        assertEq("unknown 0 -> 1024MiB", "1024MiB", CoreEnvironment.computeGoMemLimit(0L))
        assertEq("negative -> 1024MiB", "1024MiB", CoreEnvironment.computeGoMemLimit(-1L))
        assertEq("3 GiB -> 768MiB", "768MiB", CoreEnvironment.computeGoMemLimit(3L * gib))
        assertEq("3.7 GiB -> 768MiB", "768MiB", CoreEnvironment.computeGoMemLimit(3_900_000_000L))
        assertEq("exact 4 GiB -> 768MiB", "768MiB", CoreEnvironment.computeGoMemLimit(4L * gib))
        assertEq("4 GiB + 1 -> 1024MiB", "1024MiB", CoreEnvironment.computeGoMemLimit(4L * gib + 1L))
        assertEq("exact 6 GiB -> 1024MiB", "1024MiB", CoreEnvironment.computeGoMemLimit(6L * gib))
        assertEq("6 GiB + 1 -> 1536MiB", "1536MiB", CoreEnvironment.computeGoMemLimit(6L * gib + 1L))
        assertEq("exact 8 GiB -> 1536MiB", "1536MiB", CoreEnvironment.computeGoMemLimit(8L * gib))
        assertEq("8 GiB + 1 -> 2048MiB", "2048MiB", CoreEnvironment.computeGoMemLimit(8L * gib + 1L))
        assertEq("12 GiB -> 2048MiB", "2048MiB", CoreEnvironment.computeGoMemLimit(12L * gib))
        assertEq("16 GiB -> 2048MiB", "2048MiB", CoreEnvironment.computeGoMemLimit(16L * gib))
    }

    private fun testApplyRespectsUserOverride() {
        val gib = CoreEnvironment.GIB
        val env = HashMap<String, String>()
        CoreEnvironment.applyGoMemLimit(env, 4L * gib)
        assertEq("sets GOMEMLIMIT when absent", "768MiB", env["GOMEMLIMIT"])

        // Blank override is treated as unset
        val blankEnv = HashMap<String, String>()
        blankEnv["GOMEMLIMIT"] = "   "
        CoreEnvironment.applyGoMemLimit(blankEnv, 12L * gib)
        assertEq("blank override replaced", "2048MiB", blankEnv["GOMEMLIMIT"])

        // Explicit user override is never overwritten
        val userEnv = HashMap<String, String>()
        userEnv["GOMEMLIMIT"] = "3072MiB"
        CoreEnvironment.applyGoMemLimit(userEnv, 4L * gib)
        assertEq("explicit override preserved", "3072MiB", userEnv["GOMEMLIMIT"])

        // Null-safe
        CoreEnvironment.applyGoMemLimit(null, 8L * gib)
        passed++
    }

    private fun testApplyBuildParallelismDefaults() {
        val env = HashMap<String, String>()
        CoreEnvironment.applyBuildParallelismDefaults(env)
        assertEq("leaves GOMAXPROCS uncapped for core", null, env["GOMAXPROCS"])
        assertEq("sets CARGO_BUILD_JOBS default", "2", env["CARGO_BUILD_JOBS"])
        assertEq("sets MAKEFLAGS default", "-j2", env["MAKEFLAGS"])
        assertEq("sets CMAKE_BUILD_PARALLEL_LEVEL default", "2", env["CMAKE_BUILD_PARALLEL_LEVEL"])

        val blankEnv = HashMap<String, String>()
        blankEnv["GOMAXPROCS"] = "  "
        blankEnv["MAKEFLAGS"] = ""
        CoreEnvironment.applyBuildParallelismDefaults(blankEnv)
        assertEq("blank GOMAXPROCS left untouched", "  ", blankEnv["GOMAXPROCS"])
        assertEq("blank MAKEFLAGS replaced", "-j2", blankEnv["MAKEFLAGS"])

        val userEnv = HashMap<String, String>()
        userEnv["GOMAXPROCS"] = "8"
        userEnv["CARGO_BUILD_JOBS"] = "4"
        userEnv["MAKEFLAGS"] = "-j4"
        userEnv["CMAKE_BUILD_PARALLEL_LEVEL"] = "6"
        CoreEnvironment.applyBuildParallelismDefaults(userEnv)
        assertEq("preserves GOMAXPROCS override", "8", userEnv["GOMAXPROCS"])
        assertEq("preserves CARGO_BUILD_JOBS override", "4", userEnv["CARGO_BUILD_JOBS"])
        assertEq("preserves MAKEFLAGS override", "-j4", userEnv["MAKEFLAGS"])
        assertEq("preserves CMAKE_BUILD_PARALLEL_LEVEL override", "6", userEnv["CMAKE_BUILD_PARALLEL_LEVEL"])

        CoreEnvironment.applyBuildParallelismDefaults(null)
        passed++
    }

    private fun testProcMemInfoParsing() {
        val sample = "MemTotal:        7812400 kB\n" +
            "MemFree:          512000 kB\n" +
            "MemAvailable:    3200000 kB\n"
        assertEq("standard kB MemTotal", 7812400L * 1024L, CoreEnvironment.parseMemTotalBytes(sample))
        assertEq(
            "7.45 GiB maps to 1536MiB",
            "1536MiB",
            CoreEnvironment.computeGoMemLimit(CoreEnvironment.parseMemTotalBytes(sample))
        )

        assertEq(
            "CRLF and mB unit",
            4096L * 1024L * 1024L,
            CoreEnvironment.parseMemTotalBytes("Foo: 1 kB\r\nMemTotal: 4096 mB\r\n")
        )
        assertEq("missing MemTotal -> 0", 0L, CoreEnvironment.parseMemTotalBytes("MemFree: 1234 kB\n"))
        assertEq("malformed MemTotal -> 0", 0L, CoreEnvironment.parseMemTotalBytes("MemTotal: notanumber kB\n"))
        assertEq("empty -> 0", 0L, CoreEnvironment.parseMemTotalBytes(""))
        assertEq("null -> 0", 0L, CoreEnvironment.parseMemTotalBytes(null))

        val tmpDir = createTempDir("agy-meminfo-")
        val tmp = File(tmpDir, "meminfo.txt")
        try {
            Files.write(tmp.toPath(), sample.toByteArray(StandardCharsets.UTF_8))
            assertEq(
                "readTotalRamFromMemInfo reads file",
                7812400L * 1024L,
                CoreEnvironment.readTotalRamFromMemInfo(tmp)
            )
        } finally {
            tmp.delete()
            tmpDir.delete()
        }
        assertEq(
            "missing file -> 0",
            0L,
            CoreEnvironment.readTotalRamFromMemInfo(File("/nonexistent/agy/meminfo"))
        )
        assertTrue(
            "detectTotalRamBytes(null) does not throw",
            CoreEnvironment.detectTotalRamBytes(null) >= 0L
        )
    }

    private fun createTempDir(prefix: String): File {
        val home = System.getenv("HOME")
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            if (!home.isNullOrEmpty()) "$home/tmp" else null,
            "/data/user/0/com.paragrav/cache",
            System.getProperty("user.dir")
        )
        for (dir in candidates) {
            if (!dir.isNullOrEmpty()) {
                val f = File(dir)
                if (f.isDirectory && f.canWrite()) {
                    return Files.createTempDirectory(f.toPath(), prefix).toFile()
                }
            }
        }
        return Files.createTempDirectory(prefix).toFile()
    }

    @Test
    fun runSuite() {
        passed = 0
        testComputeGoMemLimitTiers()
        testApplyRespectsUserOverride()
        testApplyBuildParallelismDefaults()
        testProcMemInfoParsing()
        println("CoreEnvironmentTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            CoreEnvironmentTest().runSuite()
        }
    }
}
