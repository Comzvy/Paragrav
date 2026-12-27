package com.paragrav.runtime

import android.content.Context
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import android.util.Log
import com.paragrav.install.EnvInstaller
import com.paragrav.ui.webview.AppLoader
import com.paragrav.ui.webview.LocalAssetServer
import com.paragrav.update.CoreUpdateManager
import com.paragrav.util.AssetUnpacker
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.FileModeUtil
import com.paragrav.util.IoUtil
import com.paragrav.util.Sha256
import com.paragrav.util.ShellQuote
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.Arrays
import java.util.UUID

/** Phase 1: extract + verify the core runtime and the web UI (fail-closed). */
object CoreInstaller {

    private const val TAG = "CoreInstaller"
    internal const val RUNTIME_OLD_PREFIX = ".runtime-old-"
    internal const val RUNTIME_STAGE_PREFIX = ".runtime-stage-"
    private const val MAX_DIR_REMOVE_PASSES = 3
    private const val MODE_0700 = 0x1C0 // octal 0700
    private const val MODE_0777 = 0x1FF // octal 0777

    @JvmStatic
    fun installCore(rm: RuntimeManager) {
        val ctx = rm.appContext()
        val filesDir = ctx.filesDir
        val runtimeDir = rm.getRuntimeDir()
        val expectedHash = getAssetManifestHash(ctx)

        // Serialize runtime/ eviction, staging, swap, wrapper and bridge writes against
        // background EnvInstallThread (ShellBridgeInstaller.install) and any
        // overlapping retry/restart calls across RuntimeManager instances.
        synchronized(ShellBridgeInstaller) {
            cleanupStaleRuntimeDirs(filesDir, ANDROID_FS)
            CoreInstallRecovery.recoverOnStartup(filesDir)
            CoreInstallRecovery.noteLaunchAttempt(filesDir)
            CoreInstallRecovery.beginInstall()
            try {
            try {
                if (CoreInstallRecovery.hasPendingUpdate(filesDir)) {
                    Log.i(TAG, "applying staged core update at controlled restart")
                    CoreInstallRecovery.applyPendingUpdate(filesDir)
                    AppLoader.invalidateCache()
                }
            } catch (e: IOException) {
                throw IllegalStateException(
                    "cannot apply staged core update: ${e.message}", e
                )
            }
            val standaloneNewer = CoreUpdateManager.hasNewerStandaloneCore(filesDir)
            val bundledAvailable = expectedHash.isNotEmpty()
            val installedStandalone = isCoreInstalled(filesDir)
            if (!bundledAvailable && !installedStandalone) {
                throw IllegalStateException(
                    "Core bundle is not installed yet. Download Core from GitHub Releases to continue."
                )
            }
            val upToDate = standaloneNewer || (!bundledAvailable && installedStandalone) || isRuntimeUpToDate(rm, expectedHash)

            if (!upToDate) {
                Log.i(TAG, "extracting assets/runtime (first launch or runtime update)")
                try {
                    CoreInstallRecovery.ensureFreeSpace(
                        filesDir, CoreInstallRecovery.requiredFreeBytes(filesDir)
                    )
                    replaceRuntimeDir(filesDir, runtimeDir, object : StageInstaller {
                        @Throws(IOException::class)
                        override fun populateStage(stageDir: File) {
                            AssetUnpacker.unpackTree(
                                ctx.assets, RuntimePaths.RUNTIME_ASSET, stageDir
                            )
                            FileModeUtil.recursiveSetReadableExecutable(File(stageDir, "bin"))
                            FileModeUtil.recursiveSetReadableExecutable(File(stageDir, "lib"))
                            val manifestError = ManifestVerifier.verifyError(ctx, stageDir)
                            if (manifestError != null) {
                                throw IllegalStateException(
                                    "runtime integrity check failed: $manifestError"
                                )
                            }
                            writeMarker(stageDir, RuntimePaths.RUNTIME_MARKER, expectedHash)
                        }
                    }, ANDROID_FS)
                } catch (e: IOException) {
                    throw IllegalStateException(
                        "cannot unpack assets/runtime into $runtimeDir: ${e.message}", e
                    )
                }
            } else {
                Log.i(TAG, "runtime up to date (manifest hash matched); skipping extract")
            }
            // Always ensure core wrapper and bridges exist. When the env prefix is already
            // installed, ShellBridgeInstaller.install() refreshes fallback/open-url shims in
            // one pass so we avoid writing those 13 files twice on every launch.
            installCoreExecutableWrapper(rm)
            if (EnvInstaller.isInstalled(ctx)) {
                val overlaySync = OverlaySync.syncIfNeeded(ctx)
                ShellBridgeInstaller.install(rm, overlaySync.changed)
            } else {
                ShellBridgeInstaller.installFallbackBridges(rm.getBinDir(), ctx)
                ShellBridgeInstaller.installOpenUrlShims(rm.getBinDir(), ctx)
            }
            } finally {
                CoreInstallRecovery.endInstall()
            }
        }
        val webDir = rm.getWebDir()
        val preserveStandaloneWeb = (expectedHash.isEmpty() || CoreUpdateManager.hasNewerStandaloneCore(filesDir)) && hasExtractedWebBundle(webDir)
        val apkUpdated = isApkUpdated(rm)
        val refreshAppOwned = preserveStandaloneWeb && (
            apkUpdated
                || CoreInstallRecovery.apkStampMismatch(webDir, RuntimeConfig.APP_VERSION_CODE)
                || CoreInstallRecovery.shouldRefreshAppOwnedWeb(
                    webDir, apkUpdated, RuntimePaths.NATIVE_WEB_BRIDGE_VERSION
                )
            )
        if (refreshAppOwned) {
            try {
                Log.i(TAG, "refreshing app-owned web files after APK or bridge update")
                AssetUnpacker.unpackTree(ctx.assets, RuntimePaths.WEB_ASSET, webDir)
                writeMarker(webDir, RuntimePaths.WEB_MARKER)
                CoreInstallRecovery.writeWebBridgeMarker(
                    webDir, RuntimePaths.NATIVE_WEB_BRIDGE_VERSION, RuntimeConfig.APP_VERSION_CODE
                )
                AppLoader.invalidateCache()
            } catch (e: IOException) {
                Log.w(TAG, "cannot refresh app-owned web files: ${e.message}")
            }
        } else if (!preserveStandaloneWeb && !isWebExtracted(rm)) {
            try {
                AssetUnpacker.unpackTree(ctx.assets, RuntimePaths.WEB_ASSET, webDir)
                writeMarker(webDir, RuntimePaths.WEB_MARKER)
                CoreInstallRecovery.writeWebBridgeMarker(
                    webDir, RuntimePaths.NATIVE_WEB_BRIDGE_VERSION, RuntimeConfig.APP_VERSION_CODE
                )
                AppLoader.invalidateCache()
            } catch (e: IOException) {
                throw IllegalStateException(
                    "cannot unpack assets/web into $webDir: ${e.message}", e
                )
            }
        } else if (expectedHash.isNotEmpty()
            && hasExtractedWebBundle(webDir)
            && CoreInstallRecovery.shouldRefreshAppOwnedWeb(
                webDir, false, RuntimePaths.NATIVE_WEB_BRIDGE_VERSION
            )
        ) {
            try {
                AssetUnpacker.unpackTree(ctx.assets, RuntimePaths.WEB_ASSET, webDir)
                writeMarker(webDir, RuntimePaths.WEB_MARKER)
                CoreInstallRecovery.writeWebBridgeMarker(
                    webDir, RuntimePaths.NATIVE_WEB_BRIDGE_VERSION, RuntimeConfig.APP_VERSION_CODE
                )
                AppLoader.invalidateCache()
            } catch (e: IOException) {
                throw IllegalStateException(
                    "cannot refresh assets/web into $webDir: ${e.message}", e
                )
            }
        }
        // Exec bits are set once at extraction (and on every generated bridge), so
        // no recursive chmod is needed on a warm launch.
        rm.writeNetworkConfig()
        rm.startNetworkMonitor()
        OnboardingSeeder.seed(ctx, rm.getAppDataDir(), rm.getProjectsDir())
    }

    /**
     * Writes `runtime/bin/agy-core` (0755) and atomically links
     * `runtime/agy-ex` to it on every launch so Go's patched
     * `os.executable()` resolves cleanly for `plugin-cli` and `agentapi`.
     */
    private fun installCoreExecutableWrapper(rm: RuntimeManager) {
        val bin = rm.getBinDir()
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            Log.w(TAG, "cannot create $bin; skipping agy-core wrapper")
            return
        }
        val loader = File(bin, RuntimePaths.LOADER_NAME)
        val core = File(bin, RuntimePaths.CORE_NAME)
        val lib = rm.getLibDir()
        val lseCompat = File(lib, "liblse_compat.so")
        val cert = rm.getCertFile()
        val agyCore = File(bin, "agy-core")

        val sb = StringBuilder(512)
        sb.append("#!/system/bin/sh\n")
        sb.append("# AGY core wrapper for os.executable() -> runtime/agy-ex\n")
        sb.append("unset LD_PRELOAD\n")
        sb.append("unset LD_LIBRARY_PATH\n")
        sb.append("export GODEBUG=netdns=go\n")
        sb.append("export SSL_CERT_FILE=").append(ShellQuote.quote(cert.absolutePath)).append('\n')
        sb.append("exec ").append(ShellQuote.quote(loader.absolutePath))
            .append(" --library-path ").append(ShellQuote.quote(lib.absolutePath))
        if (lseCompat.isFile) {
            sb.append(" --preload ").append(ShellQuote.quote(lseCompat.absolutePath))
        }
        sb.append(' ').append(ShellQuote.quote(core.absolutePath))
            .append(" \"\$@\"\n")

        val desiredBytes = sb.toString().toByteArray(StandardCharsets.UTF_8)
        var coreUnchanged = false
        if (agyCore.isFile && agyCore.length() == desiredBytes.size.toLong() && agyCore.canExecute()) {
            try {
                FileInputStream(agyCore).use { input ->
                    val existing = ByteArray(desiredBytes.size)
                    val read = IoUtil.readFully(input, existing)
                    if (read == desiredBytes.size && Arrays.equals(existing, desiredBytes)) {
                        coreUnchanged = true
                    }
                }
            } catch (_: IOException) {
            }
        }
        if (!coreUnchanged) {
            val tmpCore = File(bin, "agy-core.tmp")
            try {
                FileOutputStream(tmpCore).use { out ->
                    out.write(desiredBytes)
                    out.flush()
                }
            } catch (e: IOException) {
                deleteQuietly(tmpCore)
                Log.w(TAG, "cannot write $agyCore: ${e.message}")
                return
            }
            FileModeUtil.setExec(tmpCore)
            try {
                Os.rename(tmpCore.absolutePath, agyCore.absolutePath)
            } catch (e: Exception) {
                if (!tmpCore.renameTo(agyCore)) {
                    deleteQuietly(agyCore)
                    if (!tmpCore.renameTo(agyCore)) {
                        deleteQuietly(tmpCore)
                        Log.w(TAG, "cannot install $agyCore: ${e.message}")
                        return
                    }
                }
            }
        }

        val runtimeDir = rm.getRuntimeDir()
        if (!runtimeDir.isDirectory && !runtimeDir.mkdirs() && !runtimeDir.isDirectory) {
            Log.w(TAG, "cannot create $runtimeDir; skipping agy-ex symlink")
            return
        }
        val agyEx = File(runtimeDir, "agy-ex")
        try {
            if (Os.readlink(agyEx.absolutePath) == agyCore.absolutePath) {
                return
            }
        } catch (_: Throwable) {
        }
        val tmpEx = File(runtimeDir, "agy-ex.tmp")
        try {
            deleteQuietly(tmpEx)
            Os.symlink(agyCore.absolutePath, tmpEx.absolutePath)
            try {
                Os.rename(tmpEx.absolutePath, agyEx.absolutePath)
            } catch (_: Exception) {
                deleteQuietly(agyEx)
                Os.symlink(agyCore.absolutePath, agyEx.absolutePath)
                deleteQuietly(tmpEx)
            }
        } catch (e: Exception) {
            deleteQuietly(tmpEx)
            Log.w(TAG, "cannot create symlink $agyEx -> $agyCore: ${e.message}")
        }
    }

    private fun deleteQuietly(file: File?) {
        if (file == null) return
        try {
            Os.remove(file.absolutePath)
        } catch (_: Exception) {
            file.delete()
        }
    }

    private fun isRuntimeUpToDate(rm: RuntimeManager, expectedHash: String): Boolean {
        if (expectedHash.isEmpty()) return false
        val marker = File(rm.getRuntimeDir(), RuntimePaths.RUNTIME_MARKER)
        val core = File(rm.getBinDir(), RuntimePaths.CORE_NAME)
        val loader = File(rm.getBinDir(), RuntimePaths.LOADER_NAME)
        val lseCompat = File(rm.getLibDir(), "liblse_compat.so")
        if (!marker.isFile || !core.isFile || !loader.isFile || !lseCompat.isFile) {
            return false
        }
        return try {
            FileInputStream(marker).use { input ->
                val actual = IoUtil.readAll(input, "UTF-8").trim()
                expectedHash == actual
            }
        } catch (_: Exception) {
            false
        }
    }

    private fun getAssetManifestHash(ctx: Context): String {
        return try {
            ctx.assets.open(RuntimePaths.MANIFEST_ASSET).use { input -> Sha256.of(input) }
        } catch (e: Exception) {
            Log.w(TAG, "cannot hash asset manifest: ${e.message}")
            ""
        }
    }

    @JvmStatic
    fun isCoreInstalled(filesDir: File?): Boolean {
        if (filesDir == null) return false
        val bin = File(filesDir, RuntimePaths.BIN_DIR)
        val core = File(bin, RuntimePaths.CORE_NAME)
        val loader = File(bin, RuntimePaths.LOADER_NAME)
        val webIndex = File(File(filesDir, RuntimePaths.WEB_ASSET), "index.html")
        return core.isFile && loader.isFile && webIndex.isFile
    }

    @JvmStatic
    fun hasExtractedWebBundle(webDir: File?): Boolean {
        if (webDir == null) return false
        return File(webDir, RuntimePaths.WEB_MARKER).isFile
            && File(webDir, "index.html").isFile
            && File(webDir, "generated/main.js").isFile
    }

    private fun isWebExtracted(rm: RuntimeManager): Boolean {
        val webDir = rm.getWebDir()
        if (!hasExtractedWebBundle(webDir)) return false
        if (isApkUpdated(rm)) {
            Log.i(TAG, "APK updated; refreshing assets/web")
            return false
        }
        if (CoreInstallRecovery.apkStampMismatch(webDir, RuntimeConfig.APP_VERSION_CODE)) {
            return false
        }
        return true
    }

    private fun isApkUpdated(rm: RuntimeManager): Boolean {
        val webDir = rm.getWebDir()
        val marker = File(webDir, RuntimePaths.WEB_MARKER)
        return try {
            val lastUpdate = LocalAssetServer.resolveCachedApkLastUpdateTime(rm.appContext())
            lastUpdate > 0L && marker.isFile && marker.lastModified() < lastUpdate
        } catch (_: Exception) {
            false
        }
    }

    private fun writeMarker(dir: File, name: String, content: String = "1") {
        try {
            AtomicFileWriter.writeText(File(dir, name), "$content\n")
        } catch (e: Exception) {
            Log.w(TAG, "cannot write marker $name: ${e.message}")
        }
    }

    internal enum class EntryKind {
        MISSING, FILE, DIRECTORY, SYMLINK
    }

    internal class StatInfo(
        @JvmField val kind: EntryKind,
        @JvmField val mode: Int
    )

    internal interface StageInstaller {
        @Throws(IOException::class)
        fun populateStage(stageDir: File)
    }

    internal interface FsOps {
        @Throws(IOException::class)
        fun lstat(path: File): StatInfo
        fun ensureOwnerRwx(dir: File, currentMode: Int)
        fun list(dir: File): Array<String>?
        @Throws(IOException::class)
        fun remove(path: File)
        fun rename(from: File, to: File): Boolean
        @Throws(IOException::class)
        fun mkdirs(dir: File)
    }

    @JvmField
    internal val ANDROID_FS: FsOps = object : FsOps {
        @Throws(IOException::class)
        override fun lstat(path: File): StatInfo {
            return try {
                val st = Os.lstat(path.absolutePath)
                when {
                    OsConstants.S_ISLNK(st.st_mode) -> StatInfo(EntryKind.SYMLINK, st.st_mode)
                    OsConstants.S_ISDIR(st.st_mode) -> StatInfo(EntryKind.DIRECTORY, st.st_mode)
                    else -> StatInfo(EntryKind.FILE, st.st_mode)
                }
            } catch (e: ErrnoException) {
                if (e.errno == OsConstants.ENOENT) {
                    StatInfo(EntryKind.MISSING, 0)
                } else {
                    throw IOException("cannot stat $path: ${e.message}", e)
                }
            }
        }

        override fun ensureOwnerRwx(dir: File, currentMode: Int) {
            if ((currentMode and MODE_0700) != MODE_0700) {
                try {
                    Os.chmod(dir.absolutePath, (currentMode and MODE_0777) or MODE_0700)
                } catch (e: ErrnoException) {
                    logWarn("cannot chmod directory before wipe $dir: ${e.message}")
                }
            }
        }

        override fun list(dir: File): Array<String>? = dir.list()

        @Throws(IOException::class)
        override fun remove(path: File) {
            removeEntry(path)
        }

        override fun rename(from: File, to: File): Boolean {
            return try {
                Os.rename(from.absolutePath, to.absolutePath)
                true
            } catch (_: Throwable) {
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

    private fun logWarn(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    /**
     * Best-effort cleanup of leftover `.runtime-old-*` and `.runtime-stage-*`
     * directories inside `filesDir`. Never aborts startup if an evicted directory
     * is still temporarily busy on Android 10+.
     */
    @JvmStatic
    internal fun cleanupStaleRuntimeDirs(filesDir: File?, fs: FsOps?) {
        if (filesDir == null || fs == null) return
        val names = fs.list(filesDir)
        if (names == null || names.isEmpty()) return
        val filesPath: String
        val geminiPath: String
        try {
            filesPath = filesDir.canonicalPath
            geminiPath = File(filesDir, RuntimePaths.GEMINI_DIR).canonicalPath
        } catch (e: IOException) {
            logWarn("cannot canonicalize filesDir for stale runtime cleanup: ${e.message}")
            return
        }
        CoreInstallRecovery.restoreMissingLiveDirs(filesDir)
        if (CoreInstallRecovery.isInstallActive()) {
            return
        }
        for (name in names) {
            val stage = name.startsWith(RUNTIME_STAGE_PREFIX)
                || name.startsWith(CoreInstallRecovery.CORE_STAGE_PREFIX)
            if (stage) {
                wipeQuietly(filesPath, geminiPath, File(filesDir, name), fs)
            }
        }
    }

    /**
     * Stages a fresh runtime into `filesDir/.runtime-stage-<uuid>`, verifies/populates
     * it via `installer`, evicts any existing `runtimeDir` out of the way via O(1)
     * `rename()` to `filesDir/.runtime-old-<uuid>` (falling back to in-place wipe
     * only if rename fails), swaps the staged directory into `runtimeDir`, and keeps
     * the evicted old directory until the new core passes its ready check.
     */
    @JvmStatic
    @Throws(IOException::class)
    internal fun replaceRuntimeDir(
        filesDir: File?,
        runtimeDir: File?,
        installer: StageInstaller?,
        fs: FsOps?
    ) {
        if (filesDir == null || runtimeDir == null || installer == null || fs == null) {
            throw IOException("invalid runtime replacement arguments")
        }
        fs.mkdirs(filesDir)
        val filesPath = filesDir.canonicalPath
        val geminiPath = File(filesDir, RuntimePaths.GEMINI_DIR).canonicalPath

        val token = UUID.randomUUID().toString()
        val stageDir = File(filesDir, RUNTIME_STAGE_PREFIX + token)
        assertSafeToWipe(filesPath, geminiPath, stageDir, false)
        fs.mkdirs(stageDir)

        var stageCommitted = false
        var evictedOldDir: File? = null
        try {
            installer.populateStage(stageDir)

            val existing = fs.lstat(runtimeDir)
            if (existing.kind != EntryKind.MISSING) {
                assertSafeToWipe(filesPath, geminiPath, runtimeDir, existing.kind == EntryKind.SYMLINK)
                val candidateOld = File(filesDir, RUNTIME_OLD_PREFIX + token)
                assertSafeToWipe(filesPath, geminiPath, candidateOld, false)
                if (fs.rename(runtimeDir, candidateOld)) {
                    evictedOldDir = candidateOld
                } else {
                    logWarn(
                        "cannot rename existing runtime $runtimeDir to $candidateOld" +
                            "; falling back to multi-pass in-place wipe"
                    )
                    wipeRecursiveMultiPass(filesPath, geminiPath, runtimeDir, fs)
                }
            }

            if (!fs.rename(stageDir, runtimeDir)) {
                if (evictedOldDir != null) {
                    if (!fs.rename(evictedOldDir, runtimeDir)) {
                        logWarn("rollback rename failed from $evictedOldDir to $runtimeDir")
                    } else {
                        evictedOldDir = null
                    }
                }
                throw IOException("cannot move staged runtime $stageDir into $runtimeDir")
            }
            stageCommitted = true
            if (evictedOldDir != null) {
                CoreInstallRecovery.recordTrial(filesDir, evictedOldDir, null, "bundled")
            }
        } finally {
            if (!stageCommitted) {
                wipeQuietly(filesPath, geminiPath, stageDir, fs)
            }
            // Keep the previous runtime until the new core passes its ready check.
        }
    }

    private fun wipeQuietly(filesPath: String, geminiPath: String, target: File, fs: FsOps) {
        try {
            wipeRecursiveMultiPass(filesPath, geminiPath, target, fs)
        } catch (e: IOException) {
            logWarn("deferred cleanup of $target (${e.message})")
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun wipeRecursiveMultiPass(
        filesPath: String,
        geminiPath: String,
        dir: File,
        fs: FsOps
    ) {
        var lastErr: IOException? = null
        for (pass in 0 until MAX_DIR_REMOVE_PASSES) {
            try {
                wipeRecursive(filesPath, geminiPath, dir, fs)
                return
            } catch (e: IOException) {
                lastErr = e
            }
        }
        if (lastErr != null) {
            throw lastErr
        }
    }

    @Throws(IOException::class)
    private fun wipeRecursive(filesPath: String, geminiPath: String, dir: File, fs: FsOps) {
        val st = fs.lstat(dir)
        if (st.kind == EntryKind.MISSING) {
            assertSafeToWipe(filesPath, geminiPath, dir, false)
            return
        }

        val isSymlink = st.kind == EntryKind.SYMLINK
        val isDir = st.kind == EntryKind.DIRECTORY
        assertSafeToWipe(filesPath, geminiPath, dir, isSymlink)

        // Never follow symlinks (live or dangling, such as runtime/agy-ex after
        // runtime/bin is removed): unlink the symlink itself and never recurse into list().
        if (isDir) {
            fs.ensureOwnerRwx(dir, st.mode)
            val childNames = fs.list(dir) ?: throw IOException("cannot list $dir")
            for (childName in childNames) {
                wipeRecursive(filesPath, geminiPath, File(dir, childName), fs)
            }
        }

        fs.remove(dir)
    }

    @Throws(IOException::class)
    private fun removeEntry(target: File) {
        val path = target.absolutePath
        try {
            Os.remove(path)
            return
        } catch (e: ErrnoException) {
            if (e.errno == OsConstants.ENOENT) return
            if (target.delete()) return
            var detail = OsConstants.errnoName(e.errno) ?: "errno=${e.errno}"
            if (e.errno == OsConstants.ENOTEMPTY) {
                val remaining = target.list()
                if (remaining != null && remaining.isNotEmpty()) {
                    val sb = StringBuilder()
                    val limit = minOf(remaining.size, 5)
                    for (i in 0 until limit) {
                        if (i > 0) sb.append(", ")
                        sb.append(remaining[i])
                    }
                    if (remaining.size > limit) {
                        sb.append(", ... (").append(remaining.size).append(" total)")
                    }
                    detail += " (remaining: $sb)"
                }
            }
            throw IOException("cannot delete $target ($detail)", e)
        }
    }

    /**
     * Hard safety net: only regenerable state may be wiped. Refuses the app
     * files dir itself, the `$HOME/.gemini` user data, any ancestor of it,
     * and anything outside `getFilesDir()`.
     */
    @Throws(IOException::class)
    private fun assertSafeToWipe(
        filesPath: String,
        geminiPath: String,
        dir: File,
        isSymlink: Boolean
    ) {
        val abs = dir.absoluteFile
        val parent = abs.parentFile
        val name = abs.name
        if (parent == null || name.isEmpty() || "." == name || ".." == name) {
            throw IOException("refusing to wipe unsafe path: $dir")
        }
        val parentCanonical = parent.canonicalPath
        val entryPath = if (parentCanonical.endsWith(File.separator)) {
            parentCanonical + name
        } else {
            parentCanonical + File.separator + name
        }
        assertPathWithinRegenerableFiles(dir, filesPath, geminiPath, entryPath)

        if (!isSymlink) {
            assertPathWithinRegenerableFiles(dir, filesPath, geminiPath, abs.canonicalPath)
        }
    }

    @Throws(IOException::class)
    private fun assertPathWithinRegenerableFiles(
        original: File,
        filesPath: String,
        geminiPath: String,
        target: String
    ) {
        val filesPrefix = if (filesPath.endsWith(File.separator)) {
            filesPath
        } else {
            filesPath + File.separator
        }
        if (!target.startsWith(filesPrefix)) {
            throw IOException("refusing to wipe outside filesDir: $original")
        }
        if (target == geminiPath
            || target.startsWith(geminiPath + File.separator)
            || geminiPath.startsWith(target + File.separator)
        ) {
            throw IOException("refusing to wipe user data under .gemini: $original")
        }
    }
}
