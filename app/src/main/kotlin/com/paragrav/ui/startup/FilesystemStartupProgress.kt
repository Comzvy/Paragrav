package com.paragrav.ui.startup

import com.paragrav.core.CoreRuntimeState
import com.paragrav.runtime.RuntimePaths
import com.paragrav.update.CoreUpdateManager
import org.json.JSONObject
import java.io.File
import java.util.Locale

/**
 * Observes runtime staging directories, install markers, optional slim-core
 * download state, and [CoreRuntimeState] without changing installer logic.
 */
class FilesystemStartupProgress(
    private val filesDir: File?,
    private val coreUpdateJson: (() -> String?)? = null,
    private val clockMs: () -> Long = { System.nanoTime() / 1_000_000L },
    private val minScanIntervalMs: Long = 250L,
) : StartupProgress {

    private var lastScanAtMs: Long = 0L
    private var lastSnapshot: StartupProgress.Snapshot? = null
    private var lastFingerprint: String? = null

    override fun snapshot(): StartupProgress.Snapshot {
        val now = clockMs()
        val cached = lastSnapshot
        if (cached != null && now - lastScanAtMs < minScanIntervalMs) {
            return cached
        }
        val built = buildSnapshot()
        val advancing = lastFingerprint != null && lastFingerprint != built.fingerprint
        val withAdvance = built.copy(advancing = advancing)
        lastFingerprint = built.fingerprint
        lastSnapshot = withAdvance
        lastScanAtMs = now
        return withAdvance
    }

    internal fun buildSnapshot(): StartupProgress.Snapshot {
        val error = CoreRuntimeState.lastError
        if (error != null && !CoreRuntimeState.restarting) {
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.FAILED,
                advancing = false,
                filesWritten = 0,
                bytesWritten = 0L,
                percent = 0,
                fingerprint = "failed:$error",
                technicalDetail = error,
            )
        }
        if (CoreRuntimeState.restarting) {
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.RESTARTING,
                advancing = false,
                filesWritten = 0,
                bytesWritten = 0L,
                percent = -1,
                fingerprint = "restarting:${CoreRuntimeState.activeLaunchGeneration}",
                technicalDetail = error,
            )
        }
        if (CoreRuntimeState.serverUrl != null) {
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.LOADING_UI,
                advancing = false,
                filesWritten = 0,
                bytesWritten = 0L,
                percent = 100,
                fingerprint = "ui:${CoreRuntimeState.readyGeneration}:${CoreRuntimeState.serverUrl}",
                technicalDetail = null,
            )
        }
        if (CoreRuntimeState.activeLaunchGeneration > 0) {
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.STARTING_CORE,
                advancing = false,
                filesWritten = 0,
                bytesWritten = 0L,
                percent = 90,
                fingerprint = "launch:${CoreRuntimeState.activeLaunchGeneration}",
                technicalDetail = null,
            )
        }

        val download = readDownloadProgress()
        if (download != null) {
            return download
        }

        val dir = filesDir
        if (dir == null) {
            return idleSnapshot()
        }

        val stage = newestStageDir(dir)
        if (stage != null) {
            val stats = measureTree(stage)
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.EXTRACTING_RUNTIME,
                advancing = false,
                filesWritten = stats.files,
                bytesWritten = stats.bytes,
                percent = percentFromBytes(stats.bytes, RUNTIME_HINT_BYTES),
                fingerprint = "stage:${stage.name}:${stats.files}:${stats.bytes}:${stage.lastModified()}",
                technicalDetail = null,
            )
        }

        val runtimeDir = File(dir, RuntimePaths.RUNTIME_ASSET)
        val runtimeMarker = File(runtimeDir, RuntimePaths.RUNTIME_MARKER)
        val webDir = File(dir, RuntimePaths.WEB_ASSET)
        val webMarker = File(webDir, RuntimePaths.WEB_MARKER)
        if (runtimeMarker.isFile && !webMarker.isFile) {
            val stats = measureTree(webDir)
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.EXTRACTING_WEB,
                advancing = false,
                filesWritten = stats.files,
                bytesWritten = stats.bytes,
                percent = 70 + (percentFromBytes(stats.bytes, WEB_HINT_BYTES) * 20 / 100),
                fingerprint = "web:${stats.files}:${stats.bytes}:${webDir.lastModified()}",
                technicalDetail = null,
            )
        }
        if (runtimeDir.isDirectory && !runtimeMarker.isFile) {
            val stats = measureTree(runtimeDir)
            return StartupProgress.Snapshot(
                phase = StartupProgress.Phase.EXTRACTING_RUNTIME,
                advancing = false,
                filesWritten = stats.files,
                bytesWritten = stats.bytes,
                percent = percentFromBytes(stats.bytes, RUNTIME_HINT_BYTES),
                fingerprint = "runtime:${stats.files}:${stats.bytes}:${runtimeDir.lastModified()}",
                technicalDetail = null,
            )
        }

        return idleSnapshot()
    }

    private fun idleSnapshot(): StartupProgress.Snapshot =
        StartupProgress.Snapshot(
            phase = StartupProgress.Phase.IDLE,
            advancing = false,
            filesWritten = 0,
            bytesWritten = 0L,
            percent = 0,
            fingerprint = "idle",
            technicalDetail = null,
        )

    private fun readDownloadProgress(): StartupProgress.Snapshot? {
        val raw = try {
            coreUpdateJson?.invoke()
        } catch (_: Throwable) {
            null
        } ?: return null
        return try {
            val json = JSONObject(raw)
            val state = json.optString("state", "").lowercase(Locale.US)
            if (state != "downloading" && state != "verifying" && state != "installing" && state != "checking") {
                return null
            }
            val pct = json.optInt("progressPercent", 0).coerceIn(0, 100)
            val msg = json.optString("message", "")
            StartupProgress.Snapshot(
                phase = if (state == "installing") {
                    StartupProgress.Phase.EXTRACTING_RUNTIME
                } else {
                    StartupProgress.Phase.DOWNLOADING_CORE
                },
                advancing = false,
                filesWritten = 0,
                bytesWritten = 0L,
                percent = pct,
                fingerprint = "download:$state:$pct:$msg",
                technicalDetail = msg.ifEmpty { null },
            )
        } catch (_: Throwable) {
            null
        }
    }

    companion object {
        internal const val RUNTIME_HINT_BYTES = 274L * 1024L * 1024L
        internal const val WEB_HINT_BYTES = 47L * 1024L * 1024L
        private const val MAX_WALK_FILES = 20_000

        @JvmStatic
        fun observe(filesDir: File?, contextForUpdates: android.content.Context?): FilesystemStartupProgress {
            val jsonReader = if (contextForUpdates != null) {
                {
                    try {
                        CoreUpdateManager.getStateJson(contextForUpdates)
                    } catch (_: Throwable) {
                        null
                    }
                }
            } else {
                null
            }
            return FilesystemStartupProgress(filesDir, jsonReader)
        }

        internal fun newestStageDir(filesDir: File): File? {
            val names = filesDir.list() ?: return null
            var newest: File? = null
            var newestTime = Long.MIN_VALUE
            for (name in names) {
                if (!name.startsWith(".runtime-stage-")) continue
                val dir = File(filesDir, name)
                if (!dir.isDirectory) continue
                val t = dir.lastModified()
                if (newest == null || t >= newestTime) {
                    newest = dir
                    newestTime = t
                }
            }
            return newest
        }

        internal data class TreeStats(val files: Int, val bytes: Long)

        internal fun measureTree(root: File?): TreeStats {
            if (root == null || !root.exists()) {
                return TreeStats(0, 0L)
            }
            var files = 0
            var bytes = 0L
            val stack = ArrayDeque<File>()
            stack.add(root)
            while (stack.isNotEmpty() && files < MAX_WALK_FILES) {
                val current = stack.removeLast()
                val children = current.listFiles() ?: continue
                for (child in children) {
                    if (child.isDirectory) {
                        stack.add(child)
                    } else if (child.isFile) {
                        files++
                        bytes += child.length().coerceAtLeast(0L)
                    }
                }
            }
            return TreeStats(files, bytes)
        }

        internal fun percentFromBytes(bytes: Long, hint: Long): Int {
            if (hint <= 0L) return 0
            val pct = ((bytes.coerceAtLeast(0L) * 100L) / hint).toInt()
            return pct.coerceIn(0, 99)
        }
    }
}
