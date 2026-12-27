package com.paragrav.runtime

import com.paragrav.util.Sha256
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.nio.file.Paths
import java.nio.file.StandardCopyOption
import java.util.Comparator
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM unit tests for [CoreInstaller] atomic runtime staging/eviction
 * (Issue #3) and [ShellBridgeInstaller.isProtectedRuntimeBinary].
 */
class CoreInstallerTest {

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

    private fun createTempRoot(): Path {
        var base = Paths.get(System.getProperty("java.io.tmpdir", "/tmp"))
        if (!Files.isDirectory(base) || !Files.isWritable(base)) {
            base = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
            Files.createDirectories(base)
        }
        return Files.createTempDirectory(base, "agy-core-installer-test")
    }

    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) {
            return
        }
        Files.walk(root)
            .sorted(Comparator.reverseOrder())
            .forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: IOException) {
                }
            }
    }

    private fun nioFs(
        failRename: Boolean,
        undeletableName: String?,
        removeAttempts: AtomicInteger?
    ): CoreInstaller.FsOps {
        return object : CoreInstaller.FsOps {
            override fun lstat(path: File): CoreInstaller.StatInfo {
                val p = path.toPath()
                if (!Files.exists(p, LinkOption.NOFOLLOW_LINKS)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.MISSING, 0)
                }
                if (Files.isSymbolicLink(p)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.SYMLINK, 0x1FF)
                }
                if (Files.isDirectory(p, LinkOption.NOFOLLOW_LINKS)) {
                    return CoreInstaller.StatInfo(CoreInstaller.EntryKind.DIRECTORY, 0x1ED)
                }
                return CoreInstaller.StatInfo(CoreInstaller.EntryKind.FILE, 0x1A4)
            }

            override fun ensureOwnerRwx(dir: File, currentMode: Int) {
                dir.setReadable(true, true)
                dir.setWritable(true, true)
                dir.setExecutable(true, true)
            }

            override fun list(dir: File): Array<String>? = dir.list()

            @Throws(IOException::class)
            override fun remove(path: File) {
                removeAttempts?.incrementAndGet()
                if (undeletableName != null && undeletableName == path.name) {
                    throw IOException("simulated EBUSY/ENOTEMPTY on $path")
                }
                Files.deleteIfExists(path.toPath())
            }

            override fun rename(from: File, to: File): Boolean {
                if (failRename) return false
                return try {
                    Files.move(from.toPath(), to.toPath(), StandardCopyOption.ATOMIC_MOVE)
                    true
                } catch (_: IOException) {
                    from.renameTo(to)
                }
            }

            @Throws(IOException::class)
            override fun mkdirs(dir: File) {
                if (!dir.isDirectory && !dir.mkdirs() && !dir.isDirectory) {
                    throw IOException("cannot create $dir")
                }
            }
        }
    }

    private fun testAtomicEvictionSucceedsEvenWhenOldRuntimeCannotBeDeleted() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val runtimeDir = File(filesDir, "runtime")
            val oldBin = File(runtimeDir, "bin")
            assertTrue("mkdir old runtime/bin", oldBin.mkdirs())
            Files.write(File(oldBin, "stubborn.bin").toPath(), "old".toByteArray(StandardCharsets.UTF_8))
            try {
                Files.createSymbolicLink(
                    File(runtimeDir, "agy-ex").toPath(),
                    File(oldBin, "missing-target").toPath()
                )
            } catch (_: UnsupportedOperationException) {
            } catch (_: IOException) {
            }

            val stubbornFs = nioFs(false, "stubborn.bin", null)
            CoreInstaller.replaceRuntimeDir(filesDir, runtimeDir, object : CoreInstaller.StageInstaller {
                @Throws(IOException::class)
                override fun populateStage(stageDir: File) {
                    val bin = File(stageDir, "bin")
                    assertTrue("mkdir staged bin", bin.mkdirs())
                    Files.write(
                        File(bin, "language_server").toPath(),
                        "v2.38.2-core".toByteArray(StandardCharsets.UTF_8)
                    )
                }
            }, stubbornFs)

            val newCore = File(runtimeDir, "bin/language_server")
            assertTrue("new runtime core exists", newCore.isFile)
            val content = String(Files.readAllBytes(newCore.toPath()), StandardCharsets.UTF_8)
            assertEq("new runtime content", "v2.38.2-core", content)

            val entries = filesDir.list()
            var hasOldDir = false
            var hasStageDir = false
            if (entries != null) {
                for (n in entries) {
                    if (n.startsWith(CoreInstaller.RUNTIME_OLD_PREFIX)) hasOldDir = true
                    if (n.startsWith(CoreInstaller.RUNTIME_STAGE_PREFIX)) hasStageDir = true
                }
            }
            assertTrue("evicted old runtime dir preserved until ready check", hasOldDir)
            assertFalse("no leftover stage dir after swap", hasStageDir)

            CoreInstaller.cleanupStaleRuntimeDirs(filesDir, nioFs(false, null, null))
            val afterCleanup = filesDir.list()
            var oldRemains = false
            if (afterCleanup != null) {
                for (n in afterCleanup) {
                    if (n.startsWith(CoreInstaller.RUNTIME_OLD_PREFIX)) oldRemains = true
                }
            }
            assertTrue("previous runtime kept until the new core is ready", oldRemains)
            CoreInstallRecovery.confirmReady(filesDir)
            val afterReady = filesDir.list()
            var oldAfterReady = false
            if (afterReady != null) {
                for (n in afterReady) {
                    if (n.startsWith(CoreInstaller.RUNTIME_OLD_PREFIX)) oldAfterReady = true
                }
            }
            assertFalse("previous runtime dropped after ready check", oldAfterReady)
        } finally {
            deleteTree(root)
        }
    }

    private fun testFailedStagingPreservesExistingRuntimeAndCleansStage() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val runtimeDir = File(filesDir, "runtime")
            assertTrue("mkdir existing runtime", runtimeDir.mkdirs())
            Files.write(File(runtimeDir, "keep.txt").toPath(), "intact".toByteArray(StandardCharsets.UTF_8))

            var threw = false
            try {
                CoreInstaller.replaceRuntimeDir(filesDir, runtimeDir, object : CoreInstaller.StageInstaller {
                    @Throws(IOException::class)
                    override fun populateStage(stageDir: File) {
                        Files.write(
                            File(stageDir, "partial.bin").toPath(),
                            "half".toByteArray(StandardCharsets.UTF_8)
                        )
                        throw IOException("simulated disk full")
                    }
                }, nioFs(false, null, null))
            } catch (_: IOException) {
                threw = true
            }
            assertTrue("staging error propagated", threw)
            assertTrue("existing runtime preserved", File(runtimeDir, "keep.txt").isFile)
            val entries = filesDir.list()
            var hasStage = false
            if (entries != null) {
                for (n in entries) {
                    if (n.startsWith(CoreInstaller.RUNTIME_STAGE_PREFIX)) hasStage = true
                }
            }
            assertFalse("failed stage dir cleaned up", hasStage)
        } finally {
            deleteTree(root)
        }
    }

    private fun testRollbackOnSwapFailure() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val runtimeDir = File(filesDir, "runtime")
            assertTrue("mkdir existing runtime", runtimeDir.mkdirs())
            Files.write(File(runtimeDir, "keep.txt").toPath(), "original".toByteArray(StandardCharsets.UTF_8))

            val real = nioFs(false, null, null)
            val renameCalls = AtomicInteger(0)
            val failSecondRename = object : CoreInstaller.FsOps {
                @Throws(IOException::class)
                override fun lstat(path: File): CoreInstaller.StatInfo = real.lstat(path)
                override fun ensureOwnerRwx(dir: File, currentMode: Int) = real.ensureOwnerRwx(dir, currentMode)
                override fun list(dir: File): Array<String>? = real.list(dir)
                @Throws(IOException::class)
                override fun remove(path: File) = real.remove(path)
                @Throws(IOException::class)
                override fun mkdirs(dir: File) = real.mkdirs(dir)
                override fun rename(from: File, to: File): Boolean {
                    val call = renameCalls.incrementAndGet()
                    if (call == 2) return false
                    return real.rename(from, to)
                }
            }

            var threw = false
            try {
                CoreInstaller.replaceRuntimeDir(filesDir, runtimeDir, object : CoreInstaller.StageInstaller {
                    @Throws(IOException::class)
                    override fun populateStage(stageDir: File) {
                        Files.write(
                            File(stageDir, "new.txt").toPath(),
                            "staged".toByteArray(StandardCharsets.UTF_8)
                        )
                    }
                }, failSecondRename)
            } catch (_: IOException) {
                threw = true
            }
            assertTrue("swap failure threw IOException", threw)
            assertEq(
                "rolled back original runtime",
                "original",
                String(Files.readAllBytes(File(runtimeDir, "keep.txt").toPath()), StandardCharsets.UTF_8)
            )
        } finally {
            deleteTree(root)
        }
    }

    private fun testSafetyGuardRefusesGeminiUserData() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val geminiDir = File(filesDir, RuntimePaths.GEMINI_DIR)
            assertTrue("mkdir .gemini", geminiDir.mkdirs())
            Files.write(File(geminiDir, "important.json").toPath(), "{}".toByteArray(StandardCharsets.UTF_8))

            val touched = AtomicBoolean(false)
            var threw = false
            try {
                CoreInstaller.replaceRuntimeDir(filesDir, geminiDir, object : CoreInstaller.StageInstaller {
                    override fun populateStage(stageDir: File) {
                        touched.set(true)
                    }
                }, nioFs(false, null, null))
            } catch (_: IOException) {
                threw = true
            }
            assertTrue("refused replacing .gemini", threw)
            assertTrue(".gemini user data untouched", File(geminiDir, "important.json").isFile)
        } finally {
            deleteTree(root)
        }
    }

    private fun testProtectedRuntimeBinaries() {
        assertTrue("language_server protected", ShellBridgeInstaller.isProtectedRuntimeBinary(RuntimePaths.CORE_NAME))
        assertTrue("glibc loader protected", ShellBridgeInstaller.isProtectedRuntimeBinary(RuntimePaths.LOADER_NAME))
        assertTrue("agy-core protected", ShellBridgeInstaller.isProtectedRuntimeBinary("agy-core"))
        assertTrue("bash protected", ShellBridgeInstaller.isProtectedRuntimeBinary("bash"))
        assertTrue("sh protected", ShellBridgeInstaller.isProtectedRuntimeBinary("sh"))
        assertTrue("torch protected", ShellBridgeInstaller.isProtectedRuntimeBinary("torch"))
        assertTrue("bridge marker protected", ShellBridgeInstaller.isProtectedRuntimeBinary(".agy-bridges"))
        assertFalse("normal tool python3 not protected", ShellBridgeInstaller.isProtectedRuntimeBinary("python3"))
        assertFalse("normal tool git not protected", ShellBridgeInstaller.isProtectedRuntimeBinary("git"))
        assertFalse("null not protected", ShellBridgeInstaller.isProtectedRuntimeBinary(null))
    }

    private fun testManifestVerifierChecksCoreExecutableSha256() {
        val root = createTempRoot()
        try {
            val runtimeDir = root.toFile()
            val binDir = File(runtimeDir, "bin")
            val libDir = File(runtimeDir, "lib")
            assertTrue("mkdir bin", binDir.mkdirs())
            assertTrue("mkdir lib", libDir.mkdirs())

            val coreBin = File(binDir, RuntimePaths.CORE_NAME)
            val compatLib = File(libDir, "liblse_compat.so")
            val validCoreBytes = "ELF-valid-core-bytes".toByteArray(StandardCharsets.UTF_8)
            val compatBytes = "ELF-compat-lib".toByteArray(StandardCharsets.UTF_8)
            Files.write(coreBin.toPath(), validCoreBytes)
            Files.write(compatLib.toPath(), compatBytes)

            val coreSha = Sha256.of(coreBin)
            val compatSha = Sha256.of(compatLib)
            val manifestJson = "{\"schema\":1,\"files\":{" +
                "\"bin/liblanguage_server.so\":\"$coreSha\"," +
                "\"lib/liblse_compat.so\":\"$compatSha\"" +
                "}}"

            // 1. Valid core executable passes SHA-256 verification
            val okErr = ManifestVerifier.verifyError(
                ByteArrayInputStream(manifestJson.toByteArray(StandardCharsets.UTF_8)), runtimeDir
            )
            assertEq("valid manifest passes", null, okErr)

            // 2. Corrupted liblanguage_server.so with IDENTICAL non-zero length MUST be rejected!
            val corruptCoreBytes = "ELF-CORRUPT-00-bytes".toByteArray(StandardCharsets.UTF_8)
            assertEq("same non-zero length as valid core", validCoreBytes.size, corruptCoreBytes.size)
            Files.write(coreBin.toPath(), corruptCoreBytes)

            val corruptErr = ManifestVerifier.verifyError(
                ByteArrayInputStream(manifestJson.toByteArray(StandardCharsets.UTF_8)), runtimeDir
            )
            assertTrue(
                "corrupted core executable rejected",
                corruptErr != null && corruptErr.contains("hash mismatch")
                    && corruptErr.contains("liblanguage_server.so")
            )

            // 3. Flat manifest format also verifies and rejects corrupted core executable
            val flatManifest = "{\"bin/liblanguage_server.so\":\"$coreSha\"}"
            val flatErr = ManifestVerifier.verifyError(
                ByteArrayInputStream(flatManifest.toByteArray(StandardCharsets.UTF_8)), runtimeDir
            )
            assertTrue(
                "flat manifest rejects corrupted core",
                flatErr != null && flatErr.contains("hash mismatch")
            )

            // 4. Restoring valid core passes flat manifest
            Files.write(coreBin.toPath(), validCoreBytes)
            val flatOk = ManifestVerifier.verifyError(
                ByteArrayInputStream(flatManifest.toByteArray(StandardCharsets.UTF_8)), runtimeDir
            )
            assertEq("valid flat manifest passes", null, flatOk)

            // 5. Missing file fails closed
            assertTrue("delete core bin", coreBin.delete())
            val missingErr = ManifestVerifier.verifyError(
                ByteArrayInputStream(manifestJson.toByteArray(StandardCharsets.UTF_8)), runtimeDir
            )
            assertTrue(
                "missing core rejected",
                missingErr != null && missingErr.contains("missing runtime file")
            )
        } finally {
            deleteTree(root)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testAtomicEvictionSucceedsEvenWhenOldRuntimeCannotBeDeleted()
        testFailedStagingPreservesExistingRuntimeAndCleansStage()
        testRollbackOnSwapFailure()
        testSafetyGuardRefusesGeminiUserData()
        testProtectedRuntimeBinaries()
        testManifestVerifierChecksCoreExecutableSha256()
        println("CoreInstallerTest: $passed assertions passed.")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            CoreInstallerTest().runSuite()
        }
    }
}
