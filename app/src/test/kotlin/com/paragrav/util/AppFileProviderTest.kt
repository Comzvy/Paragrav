package com.paragrav.util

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
 * Pure-JVM unit tests for [AppFileProvider] canonical-path containment
 * and sensitive internal file denylist (#32).
 */
class AppFileProviderTest {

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
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            System.getenv("PREFIX")?.let { "$it/tmp" },
            "/tmp"
        )
        for (c in candidates) {
            if (!c.isNullOrEmpty()) {
                val p = Paths.get(c)
                if (Files.isDirectory(p) && Files.isWritable(p)) {
                    return Files.createTempDirectory(p, "agy-fileprovider-test-")
                }
            }
        }
        val fallback = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
        Files.createDirectories(fallback)
        return Files.createTempDirectory(fallback, "agy-fileprovider-test-")
    }

    @Throws(IOException::class)
    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) {
            return
        }
        Files.walk(root).use { stream ->
            stream.sorted(Comparator.reverseOrder()).forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: IOException) {
                }
            }
        }
    }

    @Throws(IOException::class)
    private fun assertBlocked(
        label: String,
        rawPath: String,
        filesDir: File?,
        cacheDir: File?,
        appDataDir: File?,
        extStorage: File?
    ) {
        var threw = false
        try {
            AppFileProvider.resolveAllowedFile(rawPath, filesDir, cacheDir, appDataDir, extStorage, null, null)
        } catch (_: SecurityException) {
            threw = true
        }
        assertTrue("$label blocked with SecurityException", threw)
    }

    @Throws(Exception::class)
    private fun testDenylistAndBypassResistance() {
        val root = createTempRoot()
        try {
            val appData = root.resolve("data/com.paragrav")
            val filesDir = appData.resolve("files")
            val cacheDir = appData.resolve("cache")
            val sharedPrefs = appData.resolve("shared_prefs")
            val geminiDir = filesDir.resolve(".gemini")
            val logsDir = filesDir.resolve("logs")
            val browserDir = filesDir.resolve(".config/cd4a")
            val extStorage = root.resolve("sdcard")
            val outside = root.resolve("outside")

            Files.createDirectories(filesDir)
            Files.createDirectories(cacheDir)
            Files.createDirectories(sharedPrefs)
            Files.createDirectories(geminiDir)
            Files.createDirectories(logsDir)
            Files.createDirectories(browserDir)
            Files.createDirectories(extStorage.resolve("Download"))
            Files.createDirectories(outside)

            val okInternal = filesDir.resolve("projects/readme.txt")
            Files.createDirectories(okInternal.parent)
            Files.write(okInternal, "hello".toByteArray(StandardCharsets.UTF_8))
            val okExternal = extStorage.resolve("Download/report.pdf")
            Files.write(okExternal, "%PDF".toByteArray(StandardCharsets.UTF_8))
            // External project having a folder named shared_prefs must remain allowed
            val okExternalPrefs = extStorage.resolve("Documents/app/shared_prefs/sample.xml")
            Files.createDirectories(okExternalPrefs.parent)
            Files.write(okExternalPrefs, "<map/>".toByteArray(StandardCharsets.UTF_8))
            val okExternalBackupNote = extStorage.resolve("Download/agy-backups.txt")
            Files.write(okExternalBackupNote, "notes".toByteArray(StandardCharsets.UTF_8))

            val aiPrefs = sharedPrefs.resolve("agy_ai_models_prefs.xml")
            Files.write(aiPrefs, "<map><string name=\"key\">secret</string></map>".toByteArray(StandardCharsets.UTF_8))
            val geminiConfigDir = geminiDir.resolve("config")
            Files.createDirectories(geminiConfigDir)
            val mcpConfig = geminiConfigDir.resolve("mcp_config.json")
            Files.write(mcpConfig, "{\"mcpServers\":{}}".toByteArray(StandardCharsets.UTF_8))
            val localLlmConfig = geminiConfigDir.resolve("local_llm_config.json")
            Files.write(localLlmConfig, "{\"hfToken\":\"hf_secret\"}".toByteArray(StandardCharsets.UTF_8))
            val agyBackupsDir = filesDir.resolve("agy-backups")
            Files.createDirectories(agyBackupsDir)
            val agyBackupArchive = agyBackupsDir.resolve("latest.tar.gz")
            Files.write(agyBackupArchive, "archive".toByteArray(StandardCharsets.UTF_8))
            val bashHistory = filesDir.resolve(".bash_history")
            Files.write(bashHistory, "export TOKEN=1\n".toByteArray(StandardCharsets.UTF_8))
            val accountsVault = geminiDir.resolve("agy-google-accounts.json")
            Files.write(accountsVault, "{}".toByteArray(StandardCharsets.UTF_8))
            val accountsTmp = geminiDir.resolve("agy-google-accounts.json.tmp")
            Files.write(accountsTmp, "{}".toByteArray(StandardCharsets.UTF_8))
            val oauthToken = geminiDir.resolve("jetski-standalone-oauth-token")
            Files.write(oauthToken, "tok".toByteArray(StandardCharsets.UTF_8))
            val oauthTokenUnified = geminiDir.resolve("jetski-standalone-oauth-token-unified")
            Files.write(oauthTokenUnified, "tok-unified".toByteArray(StandardCharsets.UTF_8))
            val oauthTokenUnifiedSession = geminiDir.resolve("jetski-standalone-oauth-token-unified-session")
            Files.write(oauthTokenUnifiedSession, "".toByteArray(StandardCharsets.UTF_8))
            val gwToken = logsDir.resolve("gateway.token")
            Files.write(gwToken, "deadbeef".toByteArray(StandardCharsets.UTF_8))
            val browserState = logsDir.resolve("agent_browser.state")
            Files.write(browserState, "secret".toByteArray(StandardCharsets.UTF_8))
            val devToolsPort = browserDir.resolve("DevToolsActivePort")
            Files.write(devToolsPort, "45270\n/devtools/browser/abc\n".toByteArray(StandardCharsets.UTF_8))
            val outsideSecret = outside.resolve("secret.txt")
            Files.write(outsideSecret, "outside".toByteArray(StandardCharsets.UTF_8))

            // Symlinks trying to evade the denylist or escape allowed roots
            val symToPrefs = cacheDir.resolve("innocent.xml")
            val symToGateway = filesDir.resolve("public.txt")
            val symToOutside = filesDir.resolve("escape.txt")
            val symToLocalLlm = cacheDir.resolve("local-llm.json")
            val symToBackup = cacheDir.resolve("backup.tar.gz")
            val symlinksSupported = try {
                Files.createSymbolicLink(symToPrefs, aiPrefs)
                Files.createSymbolicLink(symToGateway, gwToken)
                Files.createSymbolicLink(symToOutside, outsideSecret)
                Files.createSymbolicLink(symToLocalLlm, localLlmConfig)
                Files.createSymbolicLink(symToBackup, agyBackupArchive)
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }

            val fFiles = filesDir.toFile()
            val fCache = cacheDir.toFile()
            val fAppData = appData.toFile()
            val fExt = extStorage.toFile()

            // 1. Legitimate files allowed
            val resolvedInternal = AppFileProvider.resolveAllowedFile(
                okInternal.toString(), fFiles, fCache, fAppData, fExt, null, null
            )
            assertEq("allowed internal project file", okInternal.toFile().canonicalFile, resolvedInternal)

            val resolvedExternal = AppFileProvider.resolveAllowedFile(
                okExternal.toString(), fFiles, fCache, fAppData, fExt, null, null
            )
            assertEq("allowed external download file", okExternal.toFile().canonicalFile, resolvedExternal)

            val resolvedExtPrefs = AppFileProvider.resolveAllowedFile(
                okExternalPrefs.toString(), fFiles, fCache, fAppData, fExt, null, null
            )
            assertEq(
                "external project shared_prefs allowed",
                okExternalPrefs.toFile().canonicalFile,
                resolvedExtPrefs
            )

            val resolvedExtBackupNote = AppFileProvider.resolveAllowedFile(
                okExternalBackupNote.toString(), fFiles, fCache, fAppData, fExt, null, null
            )
            assertEq(
                "external Download/agy-backups.txt allowed",
                okExternalBackupNote.toFile().canonicalFile,
                resolvedExtBackupNote
            )

            // 2. Direct sensitive paths blocked
            assertBlocked("shared_prefs dir", sharedPrefs.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("shared_prefs xml", aiPrefs.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".gemini/config/mcp_config.json", mcpConfig.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".config/opencode/opencode.json", fFiles.resolve(".config/opencode/opencode.json").toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".local/share/opencode/auth.json", fFiles.resolve(".local/share/opencode/auth.json").toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("runtime/opencode/install-meta.json", fFiles.resolve("runtime/opencode/install-meta.json").toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("opencode/install-meta.json", fFiles.resolve("opencode/install-meta.json").toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".gemini/config/local_llm_config.json", localLlmConfig.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("agy-backups dir", agyBackupsDir.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("agy-backups/latest.tar.gz", agyBackupArchive.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".bash_history", bashHistory.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".gemini/agy-google-accounts.json", accountsVault.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked(".gemini/agy-google-accounts.json.tmp", accountsTmp.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("jetski-standalone-oauth-token", oauthToken.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("jetski-standalone-oauth-token-unified", oauthTokenUnified.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("jetski-standalone-oauth-token-unified-session", oauthTokenUnifiedSession.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("logs/gateway.token", gwToken.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("logs/agent_browser.state", browserState.toString(), fFiles, fCache, fAppData, fExt)
            assertBlocked("DevToolsActivePort", devToolsPort.toString(), fFiles, fCache, fAppData, fExt)

            // 3. Traversal (..) bypasses blocked
            assertBlocked(
                ".. into shared_prefs",
                "$filesDir/../shared_prefs/agy_ai_models_prefs.xml",
                fFiles, fCache, fAppData, fExt
            )
            assertBlocked(
                ".. into gateway.token",
                "$filesDir/projects/../logs/gateway.token",
                fFiles, fCache, fAppData, fExt
            )
            assertBlocked(
                ".. outside allowed roots",
                "$filesDir/../../../outside/secret.txt",
                fFiles, fCache, fAppData, fExt
            )

            // 4. Symlink bypasses blocked
            if (symlinksSupported) {
                assertBlocked("symlink to shared_prefs", symToPrefs.toString(), fFiles, fCache, fAppData, fExt)
                assertBlocked("symlink to gateway.token", symToGateway.toString(), fFiles, fCache, fAppData, fExt)
                assertBlocked("symlink outside roots", symToOutside.toString(), fFiles, fCache, fAppData, fExt)
                assertBlocked("symlink to local_llm_config.json", symToLocalLlm.toString(), fFiles, fCache, fAppData, fExt)
                assertBlocked("symlink to agy-backups/latest.tar.gz", symToBackup.toString(), fFiles, fCache, fAppData, fExt)
            }

            // 5. Fallback when appDataDir is null still derives parent/shared_prefs from filesDir
            assertBlocked(
                "shared_prefs blocked even with null appDataDir",
                aiPrefs.toString(),
                fFiles, fCache, null, fExt
            )
        } finally {
            deleteTree(root)
        }
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testDenylistAndBypassResistance()
        println("AppFileProviderTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            AppFileProviderTest().runSuite()
        }
    }
}
