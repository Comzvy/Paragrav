package com.paragrav.runtime

import android.content.Context
import android.content.res.AssetManager
import android.system.Os
import android.system.OsConstants
import android.util.Log
import com.paragrav.install.EnvBundleManifest
import com.paragrav.install.EnvInstaller
import com.paragrav.install.EnvPaths
import com.paragrav.install.PkgInstaller
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.IoUtil
import com.paragrav.util.PathSafety
import com.paragrav.util.Sha256
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.lang.reflect.Array as ReflectArray
import java.lang.reflect.Method
import java.util.Properties
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Atomically refreshes APK-managed overlay files under `$PREFIX` (especially
 * `$PREFIX/bin/agy-{daemon,fix-paths,notify,upgrade}`) on in-place APK upgrades.
 *
 * Unlike `AssetUnpacker.copyFile` (which opens destination files directly with
 * `FileOutputStream` and fails with `ETXTBSY` when `agy-daemon` or another
 * overlay executable is running), every changed file is written to a sibling
 * temp file, chmod'd to `0755`/`0644`, and swapped into place via atomic POSIX
 * `rename(2)`.
 *
 * Warm boots with matching `overlay_sha256`, matching APK `lastUpdateTime`,
 * and intact executable `bin/agy-*` binaries return immediately as a no-op.
 */
object OverlaySync {

    private const val TAG = "OverlaySync"
    internal const val SYNC_MARKER = ".agy-overlay-sync"
    private const val SYNC_SCHEMA = "1"
    private const val MAX_OVERLAY_FILE_BYTES = 32 * 1024 * 1024
    private const val MODE_0755 = 0x1ED // octal 0755
    private const val MODE_0644 = 0x1A4 // octal 0644

    private val CRITICAL_BINS = arrayOf(
        "bin/agy-daemon",
        "bin/agy-fix-paths",
        "bin/agy-notify",
        "bin/agy-upgrade",
        "bin/agy-svc",
        "bin/agy-pkg",
        "bin/agy-env",
        "bin/agy-bus",
        "bin/agy-runner"
    )
    private val PENDING_DAEMON_RESTART = AtomicBoolean(false)

    class SyncResult(
        @JvmField val changed: Boolean,
        @JvmField val daemonUpdated: Boolean,
        @JvmField val updatedFiles: Int
    ) {
        companion object {
            @JvmField
            val NO_OP = SyncResult(false, false, 0)
        }
    }

    /** Minimal asset reader abstraction so overlay sync is directly testable on pure JVM. */
    internal interface AssetSource {
        @Throws(IOException::class)
        fun list(assetPath: String): Array<String>?

        @Throws(IOException::class)
        fun open(assetPath: String): InputStream
    }

    /** Cached reflection handles for java.nio.file fallback on pure JVM / API 26+. */
    private class NioHandles(
        val toPath: Method,
        val move: Method,
        val moveOptions: Any,
        val replaceOptions: Any,
        val isSymbolicLink: Method
    )

    private val nioHandles: NioHandles? by lazy {
        try {
            val filesClass = Class.forName("java.nio.file.Files")
            val pathClass = Class.forName("java.nio.file.Path")
            val copyOptionClass = Class.forName("java.nio.file.CopyOption")
            val stdCopyOptionClass = Class.forName("java.nio.file.StandardCopyOption")
            val atomicMove = enumValueByName(stdCopyOptionClass, "ATOMIC_MOVE")
            val replaceExisting = enumValueByName(stdCopyOptionClass, "REPLACE_EXISTING")
            val options = ReflectArray.newInstance(copyOptionClass, 2)
            ReflectArray.set(options, 0, atomicMove)
            ReflectArray.set(options, 1, replaceExisting)
            val replaceOnly = ReflectArray.newInstance(copyOptionClass, 1)
            ReflectArray.set(replaceOnly, 0, replaceExisting)
            val toPath = File::class.java.getMethod("toPath")
            val move = filesClass.getMethod("move", pathClass, pathClass, options.javaClass)
            val isSym = filesClass.getMethod("isSymbolicLink", pathClass)
            NioHandles(toPath, move, options, replaceOnly, isSym)
        } catch (_: Throwable) {
            null
        }
    }

    private fun enumValueByName(enumClass: Class<*>, name: String): Any {
        val constants = enumClass.enumConstants
        if (constants != null) {
            for (c in constants) {
                if (c is Enum<*> && c.name == name) {
                    return c
                }
            }
        }
        throw IllegalArgumentException("Unknown enum constant: $name")
    }

    /** Consumes the flag set when `bin/agy-daemon` was atomically replaced on this boot. */
    @JvmStatic
    fun consumePendingDaemonRestart(): Boolean = PENDING_DAEMON_RESTART.getAndSet(false)

    /**
     * Refreshes APK-managed overlay files in `$PREFIX` if the installed overlay marker,
     * APK update timestamp, or managed `bin/agy-*` binaries are stale/missing.
     */
    @JvmStatic
    @Synchronized
    fun syncIfNeeded(context: Context?): SyncResult {
        if (context == null) return SyncResult.NO_OP
        val app = context.applicationContext ?: context
        if (!EnvInstaller.isInstalled(app)) return SyncResult.NO_OP
        val prefix = EnvInstaller.prefix(app)
        return try {
            val assets = app.assets
            val manifest = EnvBundleManifest.load(assets)
            val apkLastUpdateTime = resolveApkLastUpdateTime(app)
            val result = syncIfNeeded(
                prefix, manifest.overlaySha256, apkLastUpdateTime, androidAssetSource(assets)
            )
            if (result.daemonUpdated) {
                PENDING_DAEMON_RESTART.set(true)
            }
            if (result.changed) {
                logInfo(
                    "refreshed ${result.updatedFiles} overlay file(s) atomically" +
                        " (overlay=${manifest.overlaySha256.substring(0, 12)}, daemonUpdated=${result.daemonUpdated})"
                )
            }
            result
        } catch (e: Throwable) {
            logWarn("overlay sync failed (continuing): ${e.message}")
            SyncResult.NO_OP
        }
    }

    @JvmStatic
    @Synchronized
    @Throws(IOException::class)
    internal fun syncIfNeeded(
        prefix: File?,
        expectedOverlaySha256: String?,
        apkLastUpdateTime: Long,
        source: AssetSource?
    ): SyncResult {
        if (prefix == null || !prefix.isDirectory || source == null) {
            return SyncResult.NO_OP
        }
        if (expectedOverlaySha256.isNullOrEmpty()) {
            return SyncResult.NO_OP
        }
        if (isFastPathUpToDate(prefix, expectedOverlaySha256, apkLastUpdateTime)) {
            return SyncResult.NO_OP
        }

        val relPaths = ArrayList<String>()
        collectOverlayFiles(source, EnvPaths.ASSET_OVERLAY, "", relPaths)
        if (relPaths.isEmpty()) {
            throw IOException("missing or empty asset tree: ${EnvPaths.ASSET_OVERLAY}")
        }

        val canonPrefix = prefix.canonicalFile
        val binSizes = LinkedHashMap<String, Long>()
        val readBuf = ByteArray(32768)
        var updatedFiles = 0
        var daemonUpdated = false

        for (relPath in relPaths) {
            val dest = File(canonPrefix, relPath)
            if (!PathSafety.isInside(canonPrefix, dest)) {
                throw IOException("unsafe overlay destination path: $relPath")
            }
            // Preserve live DNS written by NetworkConfigWriter when already populated.
            if ("etc/resolv.conf" == relPath && dest.isFile && dest.length() > 0L) {
                continue
            }
            val rawAssetBytes = readAssetBounded(source, "${EnvPaths.ASSET_OVERLAY}/$relPath", readBuf)
            val assetBytes = if ("etc/profile.d/00-env.sh" == relPath) {
                EnvPaths.adaptProfileEnvForTranslator(rawAssetBytes)
            } else {
                rawAssetBytes
            }
            val exec = needsExecMode(relPath)
            val updated = syncSingleFileAtomically(dest, assetBytes, exec)
            if (updated) {
                updatedFiles++
                if ("bin/agy-daemon" == relPath) {
                    daemonUpdated = true
                }
            }
            if (isTrackedCriticalBin(relPath)) {
                binSizes[relPath] = assetBytes.size.toLong()
            }
        }

        // When unified multicall agy-svc is present, ensure runtime symlinks/wrappers are
        // created and stale standalone legacy ELF binaries are switched over atomically.
        if (File(canonPrefix, "bin/agy-svc").isFile) {
            try {
                PkgInstaller.ensureEnvAliases(canonPrefix, canonPrefix, true)
            } catch (e: Throwable) {
                logWarn("failed to refresh agy-svc aliases: ${e.message}")
            }
        }

        // Keep $PREFIX/.installed's overlay_sha256 aligned so EnvInstaller.updateManagedLayers()
        // does not attempt a redundant non-atomic overwrite over a running agy-daemon.
        updateInstalledMarkerOverlaySha(canonPrefix, expectedOverlaySha256)
        writeSyncMarker(canonPrefix, expectedOverlaySha256, apkLastUpdateTime, binSizes)
        return SyncResult(updatedFiles > 0, daemonUpdated, updatedFiles)
    }

    private fun isFastPathUpToDate(
        prefix: File,
        expectedOverlaySha256: String,
        apkLastUpdateTime: Long
    ): Boolean {
        val syncMarker = File(prefix, SYNC_MARKER)
        if (!syncMarker.isFile) return false
        val syncProps = readProperties(syncMarker)
        if (SYNC_SCHEMA != syncProps.getProperty("schema")
            || expectedOverlaySha256 != syncProps.getProperty("overlay_sha256")
            || apkLastUpdateTime.toString() != syncProps.getProperty("apk_last_update")
        ) {
            return false
        }
        val installedMarker = File(prefix, EnvPaths.MARKER)
        if (installedMarker.isFile) {
            val installedProps = readProperties(installedMarker)
            if (expectedOverlaySha256 != installedProps.getProperty("overlay_sha256")) {
                return false
            }
        }
        for (relBin in CRITICAL_BINS) {
            val expectedSizeStr = syncProps.getProperty("size.$relBin")
            if (expectedSizeStr.isNullOrEmpty()) continue
            val binFile = File(prefix, relBin)
            if (!binFile.isFile || isSymbolicLink(binFile) || !binFile.canExecute()) {
                return false
            }
            val expectedSize = expectedSizeStr.toLongOrNull() ?: return false
            if (binFile.length() != expectedSize) {
                return false
            }
        }
        return true
    }

    @Throws(IOException::class)
    private fun collectOverlayFiles(
        source: AssetSource,
        assetPath: String,
        relPrefix: String,
        outRelPaths: MutableList<String>
    ) {
        val children = source.list(assetPath)
        if (children == null || children.isEmpty()) {
            if (relPrefix.isNotEmpty()) {
                outRelPaths.add(relPrefix)
            }
            return
        }
        for (child in children) {
            if (child.isEmpty() || "." == child || ".." == child) continue
            val nextAsset = "$assetPath/$child"
            val nextRel = if (relPrefix.isEmpty()) child else "$relPrefix/$child"
            collectOverlayFiles(source, nextAsset, nextRel, outRelPaths)
        }
    }

    @Throws(IOException::class)
    private fun readAssetBounded(source: AssetSource, assetPath: String, buf: ByteArray): ByteArray {
        source.open(assetPath).use { input ->
            val out = ByteArrayOutputStream()
            var total = 0
            while (true) {
                val n = input.read(buf)
                if (n == -1) break
                total += n
                if (total > MAX_OVERLAY_FILE_BYTES) {
                    throw IOException("overlay asset exceeds size limit: $assetPath")
                }
                out.write(buf, 0, n)
            }
            return out.toByteArray()
        }
    }

    @Throws(IOException::class)
    private fun syncSingleFileAtomically(
        dest: File,
        expectedBytes: ByteArray,
        executable: Boolean
    ): Boolean {
        var unchanged = false
        if (dest.isFile && !isSymbolicLink(dest) && dest.length() == expectedBytes.size.toLong()) {
            try {
                val expectedSha = Sha256.of(ByteArrayInputStream(expectedBytes))
                val actualSha = Sha256.of(dest)
                if (expectedSha == actualSha) {
                    unchanged = true
                }
            } catch (_: Exception) {
            }
        }
        if (unchanged) {
            if (executable && !dest.canExecute()) {
                applyPermissions(dest, true)
                return true
            }
            return false
        }

        val parent = dest.parentFile
        if (parent != null && !parent.isDirectory && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("cannot create overlay directory: $parent")
        }
        val tmp = File(parent, ".${dest.name}.agy-tmp-${UUID.randomUUID()}")
        var committed = false
        try {
            FileOutputStream(tmp).use { fos ->
                fos.write(expectedBytes)
                fos.flush()
                try {
                    fos.fd.sync()
                } catch (_: IOException) {
                }
            }
            applyPermissions(tmp, executable)
            atomicReplace(tmp, dest)
            committed = true
            return true
        } finally {
            if (!committed) {
                tmp.delete()
            }
        }
    }

    @Throws(IOException::class)
    private fun atomicReplace(tmp: File, dest: File) {
        // 1. Android POSIX rename(2): atomically replaces even a running ELF binary (no ETXTBSY).
        try {
            Os.rename(tmp.absolutePath, dest.absolutePath)
            // Under Gradle unitTests.isReturnDefaultValues=true, Os.rename is a no-op stub;
            // verify tmp was actually moved before returning.
            if (!tmp.exists() && dest.exists()) {
                return
            }
        } catch (_: Throwable) {
            // Pure-JVM android.jar stub throws RuntimeException("Stub!"); fall through.
        }
        // 2. Pure JVM / API 26+ reflection fallback: Files.move(ATOMIC_MOVE, REPLACE_EXISTING).
        val handles = nioHandles
        if (handles != null) {
            try {
                val srcPath = handles.toPath.invoke(tmp)
                val dstPath = handles.toPath.invoke(dest)
                handles.move.invoke(null, srcPath, dstPath, handles.moveOptions)
                return
            } catch (_: Throwable) {
            }
            try {
                val srcPath = handles.toPath.invoke(tmp)
                val dstPath = handles.toPath.invoke(dest)
                handles.move.invoke(null, srcPath, dstPath, handles.replaceOptions)
                return
            } catch (_: Throwable) {
            }
        }
        if (tmp.renameTo(dest)) {
            return
        }
        throw IOException("cannot atomically replace overlay file: $dest")
    }

    private fun applyPermissions(file: File, executable: Boolean) {
        val mode = if (executable) MODE_0755 else MODE_0644
        try {
            Os.chmod(file.absolutePath, mode)
        } catch (_: Throwable) {
        }
        file.setReadable(true, false)
        file.setWritable(true, true)
        file.setExecutable(executable, false)
    }

    private fun needsExecMode(relPath: String): Boolean {
        return relPath.startsWith("bin/") || relPath.endsWith(".so")
    }

    private fun isTrackedCriticalBin(relPath: String): Boolean {
        for (bin in CRITICAL_BINS) {
            if (bin == relPath) return true
        }
        return false
    }

    private fun updateInstalledMarkerOverlaySha(prefix: File, overlaySha256: String) {
        val marker = File(prefix, EnvPaths.MARKER)
        if (!marker.isFile) return
        val current = readProperties(marker)
        if (overlaySha256 == current.getProperty("overlay_sha256")) return
        val existingText = try {
            FileInputStream(marker).use { input -> IoUtil.readAll(input, "UTF-8") }
        } catch (_: IOException) {
            return
        }
        val lines = existingText.split('\n')
        val updated = StringBuilder(existingText.length + 80)
        var replaced = false
        for (rawLine in lines) {
            val line = if (rawLine.endsWith("\r")) rawLine.substring(0, rawLine.length - 1) else rawLine
            if (line.isEmpty()) continue
            if (line.startsWith("overlay_sha256=")) {
                updated.append("overlay_sha256=").append(overlaySha256).append('\n')
                replaced = true
            } else {
                updated.append(line).append('\n')
            }
        }
        if (!replaced) {
            updated.append("overlay_sha256=").append(overlaySha256).append('\n')
        }
        AtomicFileWriter.writeText(marker, updated.toString())
    }

    private fun writeSyncMarker(
        prefix: File,
        overlaySha256: String,
        apkLastUpdateTime: Long,
        binSizes: Map<String, Long>
    ) {
        val sb = StringBuilder(256)
        sb.append("schema=").append(SYNC_SCHEMA).append('\n')
        sb.append("overlay_sha256=").append(overlaySha256).append('\n')
        sb.append("apk_last_update=").append(apkLastUpdateTime).append('\n')
        for ((k, v) in binSizes) {
            sb.append("size.").append(k).append('=').append(v).append('\n')
        }
        AtomicFileWriter.writeText(File(prefix, SYNC_MARKER), sb.toString())
    }

    private fun readProperties(file: File): Properties {
        val props = Properties()
        try {
            FileInputStream(file).use { input -> props.load(input) }
        } catch (_: Exception) {
        }
        return props
    }

    private fun resolveApkLastUpdateTime(context: Context): Long {
        return try {
            @Suppress("DEPRECATION")
            val info = context.packageManager.getPackageInfo(context.packageName, 0)
            info?.lastUpdateTime ?: 0L
        } catch (_: Throwable) {
            0L
        }
    }

    private fun androidAssetSource(assets: AssetManager): AssetSource {
        return object : AssetSource {
            @Throws(IOException::class)
            override fun list(assetPath: String): Array<String>? = assets.list(assetPath)

            @Throws(IOException::class)
            override fun open(assetPath: String): InputStream = assets.open(assetPath)
        }
    }

    private fun isSymbolicLink(f: File?): Boolean {
        if (f == null) return false
        try {
            val st = Os.lstat(f.path)
            if (st != null) {
                return OsConstants.S_ISLNK(st.st_mode)
            }
        } catch (_: Throwable) {
        }
        val handles = nioHandles
        if (handles != null) {
            try {
                val path = handles.toPath.invoke(f)
                val res = handles.isSymbolicLink.invoke(null, path)
                if (res is Boolean) return res
            } catch (_: Throwable) {
            }
        }
        return try {
            val parent = f.parentFile
            val inCanonParent = if (parent != null) File(parent.canonicalFile, f.name) else f.absoluteFile
            inCanonParent.canonicalFile != inCanonParent.absoluteFile
        } catch (_: IOException) {
            true
        }
    }

    private fun logInfo(msg: String) {
        try {
            Log.i(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun logWarn(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }
}
