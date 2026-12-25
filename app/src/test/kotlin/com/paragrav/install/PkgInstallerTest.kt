package com.paragrav.install

import org.junit.Test
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.nio.file.Paths
import java.util.Comparator

/**
 * Pure-JVM unit tests for [PkgInstaller] pure-Go `bin/agy-pkg` wrapper generation
 * and `bin/agy-env` multi-call alias installation.
 */
class PkgInstallerTest {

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

    @Throws(IOException::class)
    private fun createTempRoot(): Path {
        val tmp = System.getProperty("java.io.tmpdir")
        if (!tmp.isNullOrEmpty()) {
            val p = Paths.get(tmp)
            if (Files.isDirectory(p) && Files.isWritable(p)) {
                return Files.createTempDirectory(p, "agy-pkg-installer-test-")
            }
        }
        val fallback = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
        Files.createDirectories(fallback)
        return Files.createTempDirectory(fallback, "agy-pkg-installer-test-")
    }

    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) return
        Files.walk(root).use { stream ->
            stream.sorted(Comparator.reverseOrder()).forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: IOException) {
                }
            }
        }
    }

    private fun testPureGoPkgAndEnvAliases() {
        val root = createTempRoot()
        try {
            val stage = root.resolve("stage").toFile()
            val bin = File(stage, "bin")
            assertTrue("mkdir bin", bin.mkdirs())

            // Fail-closed when bin/agy-pkg is absent
            var threwMissing = false
            try {
                PkgInstaller.installPureGo(stage, File("/data/user/0/com.paragrav/files/usr"))
            } catch (_: IllegalStateException) {
                threwMissing = true
            }
            assertTrue("missing agy-pkg fails closed", threwMissing)

            // Stage pure-Go binaries
            Files.write(File(bin, "agy-pkg").toPath(), byteArrayOf(0x7f, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte()))
            Files.write(File(bin, "agy-env").toPath(), byteArrayOf(0x7f, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte()))
            // Pre-existing alias must be preserved
            val preExisting = File(bin, "agy-logs")
            Files.write(preExisting.toPath(), "#!/bin/sh\necho custom\n".toByteArray(StandardCharsets.UTF_8))

            val targetPrefix = File("/data/user/0/com.paragrav/files/usr")
            PkgInstaller.installPureGo(stage, targetPrefix)
            PkgInstaller.ensureEnvAliases(stage, targetPrefix)

            val pkgWrapper = File(bin, "pkg")
            assertTrue("bin/pkg exists", pkgWrapper.isFile)
            val pkgBody = String(Files.readAllBytes(pkgWrapper.toPath()), StandardCharsets.UTF_8)
            assertTrue("pkg wrapper shebang targets bash", pkgBody.startsWith("#!"))
            assertTrue("pkg wrapper exports PREFIX", pkgBody.contains("export PREFIX="))
            assertTrue("pkg wrapper execs agy-pkg", pkgBody.contains("agy-pkg") && pkgBody.contains("\"\$@\""))

            for (alias in arrayOf("agy-system", "termux-clipboard-get", "termux-clipboard-set")) {
                val f = File(bin, alias)
                assertTrue("alias $alias installed", f.isFile)
                val body = String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8)
                assertTrue("alias $alias invokes agy-env", body.contains("agy-env"))
            }
            assertEq(
                "pre-existing agy-logs preserved",
                "#!/bin/sh\necho custom\n",
                String(Files.readAllBytes(preExisting.toPath()), StandardCharsets.UTF_8)
            )
        } finally {
            deleteTree(root)
        }
    }

    private fun testAgySvcMulticallLayoutAndLegacyElfReplacement() {
        val root = createTempRoot()
        try {
            val stage = root.resolve("stage").toFile()
            val bin = File(stage, "bin")
            assertTrue("mkdir agy-svc bin", bin.mkdirs())

            val elfBytes = byteArrayOf(0x7f, 'E'.code.toByte(), 'L'.code.toByte(), 'F'.code.toByte())
            Files.write(File(bin, "agy-svc").toPath(), elfBytes)
            // Legacy standalone ELF binaries should be replaced when replaceLegacyElf=true
            Files.write(File(bin, "agy-pkg").toPath(), elfBytes)
            Files.write(File(bin, "agy-bus").toPath(), elfBytes)
            // Custom non-ELF script must always be preserved
            val customLogs = File(bin, "agy-logs")
            Files.write(customLogs.toPath(), "#!/bin/sh\necho custom-logs\n".toByteArray(StandardCharsets.UTF_8))

            val targetPrefix = File("/data/user/0/com.paragrav/files/usr")
            PkgInstaller.installPureGo(stage, targetPrefix)
            PkgInstaller.ensureEnvAliases(stage, targetPrefix, true)

            val pkgWrapper = File(bin, "pkg")
            assertTrue("agy-svc bin/pkg exists", pkgWrapper.isFile)
            val pkgBody = String(Files.readAllBytes(pkgWrapper.toPath()), StandardCharsets.UTF_8)
            assertTrue("pkg wrapper execs agy-svc pkg", pkgBody.contains("agy-svc") && pkgBody.contains(" pkg \"\$@\""))

            for (alias in arrayOf(
                "agy-pkg", "agy-env", "agy-system",
                "termux-clipboard-get", "termux-clipboard-set",
                "agy-bus", "agy-runner"
            )) {
                val f = File(bin, alias)
                assertTrue("agy-svc alias $alias exists", f.exists())
                val body = String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8)
                assertTrue("agy-svc alias $alias invokes agy-svc", body.contains("agy-svc"))
            }
            assertEq(
                "custom non-ELF agy-logs preserved",
                "#!/bin/sh\necho custom-logs\n",
                String(Files.readAllBytes(customLogs.toPath()), StandardCharsets.UTF_8)
            )
        } finally {
            deleteTree(root)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testPureGoPkgAndEnvAliases()
        testAgySvcMulticallLayoutAndLegacyElfReplacement()
        testTranslatorProfileAdaptation()
        testPrefixRewriterHandlesTermuxParagravAndLegacyPrefixes()
        println("PkgInstallerTest: ALL $passed ASSERTIONS PASSED")
    }

    private fun testPrefixRewriterHandlesTermuxParagravAndLegacyPrefixes() {
        val root = createTempRoot()
        try {
            val stage = root.resolve("prefix").toFile()
            val bin = File(stage, "bin")
            assertTrue("mkdir prefix bin", bin.mkdirs())

            val legacyPkg = "com." + "agy"
            val sampleScript = File(bin, "env-check.sh")
            val original = (
                "#!/data/data/com.termux/files/usr/bin/sh\n" +
                    "A=/data/data/com.termux/files/usr/lib\n" +
                    "B=/data/user/0/com.paragrav/files/usr/bin\n" +
                    "C=/data/user/0/com.paragrav.dev/files/usr/etc\n" +
                    "D=/data/user/0/$legacyPkg/files/usr/share\n" +
                    "E=/data/data/$legacyPkg.dev/files/usr/var\n"
                )
            Files.write(sampleScript.toPath(), original.toByteArray(StandardCharsets.UTF_8))

            val activePrefix = "/data/user/0/com.paragrav/files/usr"
            TermuxShebangRewriter.rewrite(stage, activePrefix)
            TermuxPrefixRewriter.rewrite(stage, activePrefix)

            val rewritten = String(Files.readAllBytes(sampleScript.toPath()), StandardCharsets.UTF_8)
            assertEq(
                "all termux, paragrav(.dev), and legacy prefixes rewritten to activePrefix",
                "#!/data/user/0/com.paragrav/files/usr/bin/sh\n" +
                    "A=/data/user/0/com.paragrav/files/usr/lib\n" +
                    "B=/data/user/0/com.paragrav/files/usr/bin\n" +
                    "C=/data/user/0/com.paragrav/files/usr/etc\n" +
                    "D=/data/user/0/com.paragrav/files/usr/share\n" +
                    "E=/data/user/0/com.paragrav/files/usr/var\n",
                rewritten
            )
        } finally {
            deleteTree(root)
        }
    }

    private fun testTranslatorProfileAdaptation() {
        val sample = (
            "export PATH=\"\$PREFIX/bin:/system/bin\"\n" +
                "if [ -f \"\$PREFIX/lib/liblse_compat.so\" ]; then\n" +
                "    export LD_PRELOAD=\"\$PREFIX/lib/liblse_compat.so:\$PREFIX/lib/libtermux-exec.so\"\n" +
                "else\n" +
                "    export LD_PRELOAD=\"\$PREFIX/lib/libtermux-exec.so\"\n" +
                "fi\n"
            ).toByteArray(StandardCharsets.UTF_8)

        val untouched = EnvPaths.adaptProfileEnvForTranslator(sample, true)
        assertTrue("native arm64 keeps 00-env.sh unchanged", untouched === sample)

        val adapted = String(EnvPaths.adaptProfileEnvForTranslator(sample, false), StandardCharsets.UTF_8)
        assertTrue("translator removes libtermux-exec LD_PRELOAD", !adapted.contains("export LD_PRELOAD="))
        assertTrue("translator emits unset LD_PRELOAD", adapted.contains("unset LD_PRELOAD"))
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            PkgInstallerTest().runSuite()
        }
    }
}
