package com.paragrav.runtime

import com.paragrav.engine.opencode.OpenCodeInstallMigration
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.UUID

/**
 * Runtime ownership helpers shared by bundled extraction and in-app core
 * updates: interrupted-swap restore, keep-previous-until-ready, rollback,
 * pending staged updates, OpenCode migration, and free-space checks.
 *
 * File-only so JVM unit tests can exercise upgrade, interruption, and
 * low-storage paths without an Android device.
 */
object CoreInstallRecovery {

    const val TRIAL_FILE = ".core-trial.json"
    const val START_FAILED_FILE = ".core-start-failed"
    const val PENDING_READY_FILE = ".core-pending-ready"
    const val MAX_FAILED_STARTS = 2
    const val WEB_OLD_PREFIX = ".web-old-"
    const val CORE_STAGE_PREFIX = ".core-stage-"
    const val PENDING_DIR_NAME = ".core-pending"
    const val FIRST_INSTALL_BYTES = 350L * 1024L * 1024L
    const val SPACE_MARGIN_BYTES = 32L * 1024L * 1024L

    fun interface SpaceProbe {
        fun usableBytes(dir: File): Long
    }

    @JvmField
    val DEFAULT_SPACE: SpaceProbe = SpaceProbe { dir -> dir.usableSpace }

    @Volatile
    @JvmField
    var spaceProbe: SpaceProbe = DEFAULT_SPACE

    @Volatile
    private var installActive: Boolean = false

    @Volatile
    private var launchNotedThisProcess: Boolean = false

    data class TrialState(
        val oldRuntime: String,
        val oldWeb: String,
        val failedStarts: Int,
        val awaitingReady: Boolean,
        val source: String,
    )

    @JvmStatic
    fun beginInstall() {
        installActive = true
    }

    @JvmStatic
    fun endInstall() {
        installActive = false
    }

    @JvmStatic
    fun isInstallActive(): Boolean = installActive

    @JvmStatic
    fun resetProcessFlagsForTest() {
        installActive = false
        launchNotedThisProcess = false
        spaceProbe = DEFAULT_SPACE
    }

    @JvmStatic
    fun prepareRetry() {
        launchNotedThisProcess = false
    }

    @JvmStatic
    @Throws(IOException::class)
    fun ensureFreeSpace(filesDir: File, neededBytes: Long) {
        val usable = spaceProbe.usableBytes(filesDir)
        if (usable < neededBytes) {
            val needMb = (neededBytes + (1024L * 1024L) - 1L) / (1024L * 1024L)
            val haveMb = usable / (1024L * 1024L)
            throw IOException("Not enough storage to install the core (need ${needMb} MB, have ${haveMb} MB)")
        }
    }

    @JvmStatic
    fun requiredFreeBytes(filesDir: File): Long {
        val runtime = dirSize(File(filesDir, RuntimePaths.RUNTIME_ASSET))
        val web = dirSize(File(filesDir, RuntimePaths.WEB_ASSET))
        val live = runtime + web
        val doubled = if (live > 0L) live * 2L else FIRST_INSTALL_BYTES
        return doubled + SPACE_MARGIN_BYTES
    }

    /**
     * Restore a missing live tree from `.runtime-old-*` / `.web-old-*`, migrate
     * OpenCode out of `runtime/`, roll back a repeatedly failing trial, then
     * drop leftover staging folders when no install is active.
     */
    @JvmStatic
    fun recoverOnStartup(filesDir: File?) {
        if (filesDir == null) return
        restoreMissingLiveDirs(filesDir)
        OpenCodeInstallMigration.migrate(filesDir)
        adoptOrphanBackups(filesDir)
        maybeRollbackFailedTrial(filesDir)
        if (!installActive) {
            cleanStagingDirs(filesDir)
            if (readTrial(filesDir) == null) {
                dropBackupDirs(filesDir)
            }
        }
    }

    @JvmStatic
    fun restoreMissingLiveDirs(filesDir: File) {
        val runtime = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        if (!runtime.exists()) {
            val backup = newestBackup(filesDir, CoreInstaller.RUNTIME_OLD_PREFIX)
            if (backup != null) {
                backup.renameTo(runtime)
            }
        }
        val web = File(filesDir, RuntimePaths.WEB_ASSET)
        if (!web.exists()) {
            val backup = newestBackup(filesDir, WEB_OLD_PREFIX)
            if (backup != null) {
                backup.renameTo(web)
            }
        }
    }

    @JvmStatic
    fun noteLaunchAttempt(filesDir: File?) {
        if (filesDir == null) return
        if (launchNotedThisProcess) return
        launchNotedThisProcess = true
        val trial = readTrial(filesDir) ?: return
        var failed = trial.failedStarts
        if (trial.awaitingReady) {
            failed += 1
        }
        writeTrial(filesDir, trial.copy(failedStarts = failed, awaitingReady = true))
        if (failed >= MAX_FAILED_STARTS) {
            rollbackTrial(filesDir)
        }
    }

    @JvmStatic
    fun confirmReady(filesDir: File?) {
        if (filesDir == null) return
        val trial = readTrial(filesDir)
        if (trial != null) {
            dropNamedBackup(filesDir, trial.oldRuntime)
            dropNamedBackup(filesDir, trial.oldWeb)
            File(filesDir, TRIAL_FILE).delete()
        }
        File(filesDir, START_FAILED_FILE).delete()
        dropBackupDirs(filesDir)
        launchNotedThisProcess = false
    }

    @JvmStatic
    fun markStartFailed(filesDir: File?) {
        if (filesDir == null) return
        try {
            File(filesDir, START_FAILED_FILE).writeText("1\n", StandardCharsets.UTF_8)
        } catch (_: Exception) {
        }
    }

    @JvmStatic
    fun recoverFromRetry(filesDir: File?, bundledAvailable: Boolean): Boolean {
        if (filesDir == null) return false
        prepareRetry()
        OpenCodeInstallMigration.migrate(filesDir)
        restoreMissingLiveDirs(filesDir)
        val trial = readTrial(filesDir)
        if (trial != null) {
            rollbackTrial(filesDir)
            return true
        }
        val startFailed = File(filesDir, START_FAILED_FILE).isFile
        val standalone = StandaloneCore.isNewer(filesDir)
        val usable = StandaloneCore.isUsable(filesDir)
        var discarded = false
        if (standalone && (startFailed || !usable)) {
            discardStandaloneCore(filesDir)
            discarded = true
        } else if (!usable && startFailed && bundledAvailable) {
            discardStandaloneCore(filesDir)
            discarded = true
        }
        File(filesDir, START_FAILED_FILE).delete()
        return discarded
    }

    @JvmStatic
    fun discardStandaloneCore(filesDir: File) {
        OpenCodeInstallMigration.migrate(filesDir)
        val runtime = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        val web = File(filesDir, RuntimePaths.WEB_ASSET)
        runtime.deleteRecursively()
        web.deleteRecursively()
        File(filesDir, TRIAL_FILE).delete()
        dropBackupDirs(filesDir)
    }

    @JvmStatic
    fun rollbackTrial(filesDir: File): Boolean {
        val trial = readTrial(filesDir) ?: return false
        OpenCodeInstallMigration.migrate(filesDir)
        val runtime = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        val web = File(filesDir, RuntimePaths.WEB_ASSET)
        val oldRuntime = File(filesDir, trial.oldRuntime)
        val oldWeb = File(filesDir, trial.oldWeb)
        var restored = false
        if (oldRuntime.isDirectory) {
            val failed = File(filesDir, CoreInstaller.RUNTIME_STAGE_PREFIX + "failed-" + UUID.randomUUID())
            if (runtime.exists()) {
                runtime.renameTo(failed)
            }
            if (oldRuntime.renameTo(runtime)) {
                restored = true
            } else if (failed.exists()) {
                failed.renameTo(runtime)
            }
            failed.deleteRecursively()
        }
        if (trial.oldWeb.isNotEmpty() && oldWeb.isDirectory) {
            val failedWeb = File(filesDir, WEB_OLD_PREFIX + "failed-" + UUID.randomUUID())
            if (web.exists()) {
                web.renameTo(failedWeb)
            }
            if (!oldWeb.renameTo(web) && failedWeb.exists()) {
                failedWeb.renameTo(web)
            }
            failedWeb.deleteRecursively()
        }
        File(filesDir, TRIAL_FILE).delete()
        File(filesDir, START_FAILED_FILE).delete()
        return restored || File(filesDir, RuntimePaths.RUNTIME_ASSET).isDirectory
    }

    @JvmStatic
    fun recordTrial(filesDir: File, oldRuntime: File?, oldWeb: File?, source: String) {
        if (oldRuntime == null && oldWeb == null) return
        val existing = readTrial(filesDir)
        val runtimeName = existing?.oldRuntime?.takeIf { it.isNotEmpty() }
            ?: oldRuntime?.name.orEmpty()
        val webName = existing?.oldWeb?.takeIf { it.isNotEmpty() }
            ?: oldWeb?.name.orEmpty()
        if (runtimeName.isEmpty() && webName.isEmpty()) return
        writeTrial(
            filesDir,
            TrialState(
                oldRuntime = runtimeName,
                oldWeb = webName,
                failedStarts = existing?.failedStarts ?: 0,
                awaitingReady = existing?.awaitingReady ?: false,
                source = existing?.source ?: source,
            ),
        )
    }

    @JvmStatic
    fun readTrial(filesDir: File): TrialState? {
        val file = File(filesDir, TRIAL_FILE)
        if (!file.isFile) return null
        return try {
            val json = JSONObject(file.readText(StandardCharsets.UTF_8))
            TrialState(
                oldRuntime = json.optString("oldRuntime", ""),
                oldWeb = json.optString("oldWeb", ""),
                failedStarts = json.optInt("failedStarts", 0),
                awaitingReady = json.optBoolean("awaitingReady", false),
                source = json.optString("source", ""),
            )
        } catch (_: Exception) {
            null
        }
    }

    @JvmStatic
    fun hasPendingUpdate(filesDir: File?): Boolean {
        if (filesDir == null) return false
        val pending = File(filesDir, PENDING_DIR_NAME)
        return File(filesDir, PENDING_READY_FILE).isFile
            && File(pending, RuntimePaths.RUNTIME_ASSET).isDirectory
            && File(pending, RuntimePaths.WEB_ASSET).isDirectory
    }

    /**
     * Apply a staged core bundle. Keeps the previous runtime/web until
     * [confirmReady]. Returns true when live trees were replaced.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun applyPendingUpdate(filesDir: File): Boolean {
        if (!hasPendingUpdate(filesDir)) return false
        OpenCodeInstallMigration.migrate(filesDir)
        ensureFreeSpace(filesDir, requiredFreeBytes(filesDir))
        val pending = File(filesDir, PENDING_DIR_NAME)
        val stagedRuntime = File(pending, RuntimePaths.RUNTIME_ASSET)
        val stagedWeb = File(pending, RuntimePaths.WEB_ASSET)
        swapLiveTrees(filesDir, stagedRuntime, stagedWeb, "standalone")
        File(filesDir, PENDING_READY_FILE).delete()
        pending.deleteRecursively()
        return true
    }

    @JvmStatic
    @Throws(IOException::class)
    fun swapLiveTrees(filesDir: File, stagedRuntime: File, stagedWeb: File, source: String) {
        OpenCodeInstallMigration.migrate(filesDir)
        val liveRuntime = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        val liveWeb = File(filesDir, RuntimePaths.WEB_ASSET)
        val token = UUID.randomUUID().toString()
        val oldRuntime = File(filesDir, CoreInstaller.RUNTIME_OLD_PREFIX + token)
        val oldWeb = File(filesDir, WEB_OLD_PREFIX + token)
        var evictedRuntime: File? = null
        var evictedWeb: File? = null
        try {
            if (liveRuntime.exists()) {
                if (!liveRuntime.renameTo(oldRuntime)) {
                    throw IOException("Cannot swap existing runtime directory")
                }
                evictedRuntime = oldRuntime
            }
            if (!stagedRuntime.renameTo(liveRuntime)) {
                throw IOException("Cannot move staged runtime into place")
            }
            if (liveWeb.exists()) {
                if (!liveWeb.renameTo(oldWeb)) {
                    throw IOException("Cannot swap existing web directory")
                }
                evictedWeb = oldWeb
            }
            if (!stagedWeb.renameTo(liveWeb)) {
                throw IOException("Cannot move staged web bundle into place")
            }
            recordTrial(filesDir, evictedRuntime, evictedWeb, source)
        } catch (e: Exception) {
            if (liveRuntime.exists() && !stagedRuntime.exists()) {
                liveRuntime.renameTo(stagedRuntime)
            }
            if (evictedRuntime != null && !liveRuntime.exists()) {
                evictedRuntime.renameTo(liveRuntime)
            }
            if (liveWeb.exists() && !stagedWeb.exists()) {
                liveWeb.renameTo(stagedWeb)
            }
            if (evictedWeb != null && !liveWeb.exists()) {
                evictedWeb.renameTo(liveWeb)
            }
            if (e is IOException) throw e
            throw IOException(e.message ?: "core swap failed", e)
        }
    }

    @JvmStatic
    fun shouldRefreshAppOwnedWeb(
        webDir: File,
        apkUpdated: Boolean,
        expectedBridgeVersion: Int,
    ): Boolean {
        if (!webDir.isDirectory) return true
        if (apkUpdated) return true
        val bridge = File(webDir, RuntimePaths.NATIVE_WEB_BRIDGE_FILE)
        if (!bridge.isFile) return true
        val stored = try {
            bridge.readText(StandardCharsets.UTF_8).trim().toInt()
        } catch (_: Exception) {
            return true
        }
        return stored != expectedBridgeVersion
    }

    @JvmStatic
    fun writeWebBridgeMarker(webDir: File, bridgeVersion: Int, appVersionCode: Int) {
        try {
            if (!webDir.isDirectory) webDir.mkdirs()
            File(webDir, RuntimePaths.NATIVE_WEB_BRIDGE_FILE)
                .writeText("$bridgeVersion\n", StandardCharsets.UTF_8)
            File(webDir, RuntimePaths.APK_WEB_STAMP_FILE)
                .writeText("$appVersionCode\n", StandardCharsets.UTF_8)
        } catch (_: Exception) {
        }
    }

    @JvmStatic
    fun apkStampMismatch(webDir: File, appVersionCode: Int): Boolean {
        val stamp = File(webDir, RuntimePaths.APK_WEB_STAMP_FILE)
        if (!stamp.isFile) return true
        return try {
            stamp.readText(StandardCharsets.UTF_8).trim().toInt() != appVersionCode
        } catch (_: Exception) {
            true
        }
    }

    /**
     * Overlay files from [src] onto [dest]. Used to refresh APK-owned web
     * patches on top of a newer standalone core's web tree.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun overlayTree(src: File, dest: File) {
        if (!src.exists()) return
        if (src.isDirectory) {
            if (!dest.isDirectory && !dest.mkdirs() && !dest.isDirectory) {
                throw IOException("cannot create $dest")
            }
            val children = src.listFiles() ?: return
            for (child in children) {
                overlayTree(child, File(dest, child.name))
            }
            return
        }
        val parent = dest.parentFile
        if (parent != null && !parent.isDirectory && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("cannot create $parent")
        }
        src.inputStream().use { input ->
            dest.outputStream().use { output -> input.copyTo(output) }
        }
    }

    private fun maybeRollbackFailedTrial(filesDir: File) {
        val trial = readTrial(filesDir) ?: return
        if (trial.failedStarts >= MAX_FAILED_STARTS) {
            rollbackTrial(filesDir)
        }
    }

    private fun adoptOrphanBackups(filesDir: File) {
        if (readTrial(filesDir) != null) return
        val runtime = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        val web = File(filesDir, RuntimePaths.WEB_ASSET)
        if (!runtime.isDirectory) return
        val oldRuntime = newestBackup(filesDir, CoreInstaller.RUNTIME_OLD_PREFIX) ?: return
        val oldWeb = newestBackup(filesDir, WEB_OLD_PREFIX)
        recordTrial(filesDir, oldRuntime, if (web.isDirectory) oldWeb else oldWeb, "adopted")
    }

    private fun cleanStagingDirs(filesDir: File) {
        val names = filesDir.list() ?: return
        for (name in names) {
            if (name.startsWith(CoreInstaller.RUNTIME_STAGE_PREFIX)
                || name.startsWith(CORE_STAGE_PREFIX)
            ) {
                File(filesDir, name).deleteRecursively()
            }
        }
    }

    private fun dropBackupDirs(filesDir: File) {
        val names = filesDir.list() ?: return
        for (name in names) {
            if (name.startsWith(CoreInstaller.RUNTIME_OLD_PREFIX) || name.startsWith(WEB_OLD_PREFIX)) {
                File(filesDir, name).deleteRecursively()
            }
        }
    }

    private fun dropNamedBackup(filesDir: File, name: String) {
        if (name.isEmpty()) return
        File(filesDir, name).deleteRecursively()
    }

    private fun newestBackup(filesDir: File, prefix: String): File? {
        val names = filesDir.list() ?: return null
        var best: File? = null
        for (name in names) {
            if (!name.startsWith(prefix)) continue
            val candidate = File(filesDir, name)
            if (!candidate.isDirectory) continue
            if (best == null || candidate.lastModified() >= best.lastModified()) {
                best = candidate
            }
        }
        return best
    }

    private fun writeTrial(filesDir: File, trial: TrialState) {
        val json = JSONObject()
            .put("oldRuntime", trial.oldRuntime)
            .put("oldWeb", trial.oldWeb)
            .put("failedStarts", trial.failedStarts)
            .put("awaitingReady", trial.awaitingReady)
            .put("source", trial.source)
        File(filesDir, TRIAL_FILE).writeText(json.toString() + "\n", StandardCharsets.UTF_8)
    }

    private fun dirSize(dir: File): Long {
        if (!dir.exists()) return 0L
        if (dir.isFile) return dir.length()
        var total = 0L
        val children = dir.listFiles() ?: return 0L
        for (child in children) {
            total += dirSize(child)
        }
        return total
    }
}
