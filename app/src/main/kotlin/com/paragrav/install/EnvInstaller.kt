package com.paragrav.install

import android.content.Context
import android.content.res.AssetManager
import android.util.Log
import com.paragrav.nativebridge.AgyNative
import com.paragrav.runtime.OverlaySync
import com.paragrav.util.AssetPicker
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.FileModeUtil
import com.paragrav.util.PathSafety
import com.paragrav.util.ProcessUtils
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.util.Properties
import java.util.UUID
import java.util.concurrent.TimeUnit

/** Installs and migrates the mutable Bionic prefix without deleting package/user state. */
object EnvInstaller {

    private const val TAG = "EnvInstaller"
    private const val STATE_SCHEMA = "2"

    @JvmStatic
    fun prefix(context: Context): File = EnvPaths.prefix(context)

    @JvmStatic
    fun isInstalled(context: Context): Boolean {
        val prefix = prefix(context)
        return File(prefix, EnvPaths.MARKER).isFile &&
            File(prefix, EnvPaths.BASH_REL).isFile
    }

    /** @return true when the prefix was built in this call. */
    @JvmStatic
    @Synchronized
    fun install(context: Context?): Boolean {
        if (context == null) {
            throw IllegalArgumentException("null context")
        }
        val ctx = context.applicationContext ?: context
        val assets = ctx.assets
        val prefix = prefix(ctx)
        validatePrefixLocation(ctx, prefix)

        val manifest = EnvBundleManifest.load(assets)
        val bootstrapAsset = AssetPicker.pick(
            assets, EnvPaths.ASSET_BOOTSTRAP, EnvPaths.ASSET_BOOTSTRAP_PLAIN
        ) ?: throw IllegalStateException("required asset missing: ${EnvPaths.ASSET_BOOTSTRAP}")
        if (isInstalled(ctx)) {
            updateManagedLayers(ctx, assets, prefix, bootstrapAsset, manifest)
            return false
        }
        installFresh(ctx, assets, prefix, bootstrapAsset, manifest)
        return true
    }

    private fun validatePrefixLocation(context: Context, prefix: File) {
        try {
            val filesDir = context.filesDir
            val userData = File(filesDir, EnvPaths.USER_DATA_DIR)
            if (!PathSafety.isInside(filesDir, prefix) ||
                PathSafety.isInside(userData, prefix) ||
                PathSafety.isInside(prefix, userData)
            ) {
                throw IllegalStateException("refusing unsafe env prefix location: $prefix")
            }
        } catch (e: IOException) {
            throw IllegalStateException("cannot resolve prefix $prefix", e)
        }
    }

    private fun installFresh(
        context: Context,
        assets: AssetManager,
        prefix: File,
        bootstrapAsset: String,
        manifest: EnvBundleManifest
    ) {
        val parent = prefix.parentFile
        if (parent == null || (!parent.isDirectory && !parent.mkdirs() && !parent.isDirectory)) {
            throw IllegalStateException("cannot create prefix parent: $parent")
        }
        val stage = File(parent, ".usr-stage-${UUID.randomUUID()}")
        var quarantined: File? = null
        try {
            if (!stage.mkdirs() && !stage.isDirectory) {
                throw IOException("cannot create staging prefix: $stage")
            }
            val targetPrefix = prefix.absolutePath
            BootstrapExtractor.extract(
                assets,
                bootstrapAsset,
                stage,
                manifest.bootstrapSha256,
                manifest.bootstrapSymlinkCount
            )
            OverlayCopier.overlay(assets, EnvPaths.ASSET_OVERLAY, stage)
            PkgInstaller.install(assets, stage, targetPrefix)
            prepareTree(assets, stage, targetPrefix)
            writeMarker(
                stage,
                manifest,
                manifest.bootstrapSha256,
                manifest.bootstrapSha256,
                false,
                targetPrefix
            )
            validateTree(stage, manifest.bootstrapSymlinkCount)

            // Preserve a previous interrupted/legacy prefix instead of deleting it.
            if (prefix.exists() && !TextFileDetector.isSymlink(prefix)) {
                quarantined = File(parent, ".usr-incomplete-${UUID.randomUUID()}")
                if (!prefix.renameTo(quarantined)) {
                    throw IOException("cannot preserve incomplete prefix $prefix")
                }
            } else if (TextFileDetector.isSymlink(prefix)) {
                quarantined = File(parent, ".usr-incomplete-${UUID.randomUUID()}")
                if (!prefix.renameTo(quarantined)) {
                    throw IOException("cannot preserve prefix link $prefix")
                }
            }
            if (!stage.renameTo(prefix)) {
                restoreQuarantine(prefix, quarantined)
                throw IOException("cannot atomically publish staging prefix $stage")
            }
            if (!bashSmokeTest(context, prefix)) {
                val failed = File(parent, ".usr-failed-${UUID.randomUUID()}")
                if (!prefix.renameTo(failed)) {
                    Log.e(TAG, "new prefix failed smoke test and could not be quarantined: $prefix")
                }
                restoreQuarantine(prefix, quarantined)
                throw IOException("installed bash failed its smoke test; prefix preserved for diagnosis")
            }
            Log.i(TAG, "env prefix installed atomically: $prefix bundle=${manifest.bundleId}")
        } catch (e: Exception) {
            deleteTreeQuietly(stage, context.filesDir)
            throw IllegalStateException("env install failed: ${e.message}", e)
        }
    }

    /** Refreshes AGY-owned layers but never wipes the mutable prefix or .gemini data. */
    @Suppress("UNUSED_PARAMETER")
    private fun updateManagedLayers(
        context: Context,
        assets: AssetManager,
        prefix: File,
        bootstrapAsset: String,
        manifest: EnvBundleManifest
    ) {
        val previous = readState(File(prefix, EnvPaths.MARKER))
        val oldBootstrap = previous.getProperty("bootstrap_sha256")
        val oldOverlay = previous.getProperty("overlay_sha256")
        val oldPkg = previous.getProperty("pkg_sha256")
        val oldPath = previous.getProperty("prefix_path")
        val targetPrefix = prefix.absolutePath

        // A full bootstrap replacement can overwrite package-managed/user edits.
        // Preserve legacy/mutable prefixes and report the pending base migration
        // instead of silently deleting or rebasing their contents.
        val bootstrapKnown = oldBootstrap != null && "legacy" != oldBootstrap
        val bootstrapMatches = manifest.bootstrapSha256 == oldBootstrap
        val bootstrapPending = !bootstrapMatches
        val appliedBootstrap = if (bootstrapKnown) oldBootstrap else "legacy"
        if (bootstrapKnown && bootstrapPending) {
            Log.w(
                TAG,
                "bootstrap changed; preserving mutable prefix until an explicit migration " +
                    "is available (installed=$oldBootstrap, bundled=${manifest.bootstrapSha256})"
            )
        } else if (!bootstrapKnown && bootstrapPending) {
            Log.w(
                TAG,
                "legacy prefix has no base version; preserving it and refreshing only " +
                    "AGY-managed overlay/pkg layers"
            )
        }

        val overlayChanged = manifest.overlaySha256 != oldOverlay
        val pkgChanged = manifest.pkgSha256 != oldPkg
        if (overlayChanged) {
            // Prefer atomic tmp + Os.rename via OverlaySync to avoid ETXTBSY on a running agy-daemon.
            val syncResult = OverlaySync.syncIfNeeded(context)
            val syncedSha = readState(File(prefix, OverlaySync.SYNC_MARKER)).getProperty("overlay_sha256")
            if (!syncResult.changed && syncedSha != manifest.overlaySha256) {
                OverlayCopier.overlay(assets, EnvPaths.ASSET_OVERLAY, prefix)
            }
        }
        if (pkgChanged || !File(prefix, "bin/pkg").isFile) {
            PkgInstaller.install(assets, prefix, targetPrefix)
        } else {
            PkgInstaller.ensureEnvAliases(prefix, File(targetPrefix))
        }

        val prefixMoved = targetPrefix != oldPath
        if (prefixMoved || overlayChanged || pkgChanged) {
            if (AgyNative.isAvailable()) {
                val nativeFixed = AgyNative.nativePrepareEnvTree(
                    prefix.absolutePath, targetPrefix
                )
                if (nativeFixed < 0) {
                    TermuxSymlinkFixer.fix(prefix, targetPrefix)
                    TermuxShebangRewriter.rewrite(prefix, targetPrefix)
                    TermuxPrefixRewriter.rewrite(prefix, targetPrefix)
                }
            } else {
                TermuxSymlinkFixer.fix(prefix, targetPrefix)
                TermuxShebangRewriter.rewrite(prefix, targetPrefix)
                TermuxPrefixRewriter.rewrite(prefix, targetPrefix)
            }
        }
        if (overlayChanged || pkgChanged) {
            FileModeUtil.recursiveSetExec(File(prefix, "bin"))
        }
        val pkgScript = File(prefix, "libexec/pkg/pkg")
        if (pkgScript.isFile) {
            FileModeUtil.setExec(pkgScript)
        }
        val fixPaths = File(prefix, EnvPaths.FIX_PATHS_REL)
        if (fixPaths.isFile) {
            FileModeUtil.setExec(fixPaths)
        }
        BusInstaller.install(assets, prefix)
        TermuxHooksRemover.remove(prefix)
        adaptTranslatorProfileOnDisk(prefix)
        validateTree(prefix, 0)
        writeMarker(
            prefix,
            manifest,
            appliedBootstrap,
            manifest.bootstrapSha256,
            bootstrapPending,
            targetPrefix
        )
        Log.i(
            TAG,
            "env managed layers ready: overlay=${if (overlayChanged) "updated" else "current"}" +
                " pkg=${if (pkgChanged) "updated" else "current"}" +
                " bootstrap=${if (bootstrapPending) "pending" else "current"}"
        )
    }

    private fun prepareTree(assets: AssetManager, root: File, targetPrefix: String) {
        // Repair every path representation before anything can execute from the prefix.
        var nativeOk = false
        if (AgyNative.isAvailable()) {
            nativeOk = AgyNative.nativePrepareEnvTree(root.absolutePath, targetPrefix) >= 0
        }
        if (!nativeOk) {
            TermuxSymlinkFixer.fix(root, targetPrefix)
            TermuxShebangRewriter.rewrite(root, targetPrefix)
            TermuxPrefixRewriter.rewrite(root, targetPrefix)
        }
        FileModeUtil.recursiveSetExec(File(root, "bin"))
        val pkgScript = File(root, "libexec/pkg/pkg")
        if (pkgScript.isFile) {
            FileModeUtil.setExec(pkgScript)
        }
        val fixPaths = File(root, EnvPaths.FIX_PATHS_REL)
        if (fixPaths.isFile) {
            FileModeUtil.setExec(fixPaths)
        }
        BusInstaller.install(assets, root)
        TermuxHooksRemover.remove(root)
        adaptTranslatorProfileOnDisk(root)
    }

    private fun adaptTranslatorProfileOnDisk(root: File) {
        if (EnvPaths.shouldUseTermuxExecPreload()) {
            return
        }
        val profileEnv = File(root, "etc/profile.d/00-env.sh")
        if (!profileEnv.isFile) {
            return
        }
        try {
            val raw = FileInputStream(profileEnv).use { it.readBytes() }
            val adapted = EnvPaths.adaptProfileEnvForTranslator(raw)
            if (!adapted.contentEquals(raw)) {
                AtomicFileWriter.writeBytes(profileEnv, adapted)
            }
        } catch (e: Exception) {
            Log.w(TAG, "cannot adapt 00-env.sh for binary translator: ${e.message}")
        }
    }

    private fun validateTree(prefix: File, minimumSymlinks: Int) {
        val bin = File(prefix, "bin")
        requireFile(File(bin, "bash"), "bash")
        requireFile(File(bin, "sh"), "sh")
        requireFile(File(bin, "pkg"), "pkg wrapper")
        requireFile(File(prefix, "lib/libtermux-exec.so"), "libtermux-exec.so")
        if (minimumSymlinks > 0) {
            val actual = countSymlinks(prefix)
            if (actual < minimumSymlinks) {
                throw IllegalStateException("bootstrap symlink set incomplete: $actual < $minimumSymlinks")
            }
        }
    }

    private fun requireFile(file: File, name: String) {
        if (!file.isFile) {
            throw IllegalStateException("required env file missing: $name at $file")
        }
    }

    private fun countSymlinks(dir: File): Int {
        val children = dir.listFiles() ?: return 0
        var count = 0
        for (child in children) {
            if (TextFileDetector.isSymlink(child)) {
                count++
            } else if (child.isDirectory) {
                count += countSymlinks(child)
            }
        }
        return count
    }

    private fun readState(marker: File): Properties {
        val state = Properties()
        if (!marker.isFile) {
            return state
        }
        try {
            FileInputStream(marker).use { input ->
                state.load(input)
            }
        } catch (e: Exception) {
            Log.w(TAG, "cannot read env state $marker: ${e.message}")
        }
        return state
    }

    private fun writeMarker(
        prefix: File,
        manifest: EnvBundleManifest,
        appliedBootstrap: String,
        targetBootstrap: String,
        pending: Boolean,
        targetPrefix: String
    ) {
        val content = "schema=$STATE_SCHEMA\n" +
            "bundle_id=${manifest.bundleId}\n" +
            "bootstrap_sha256=$appliedBootstrap\n" +
            "bootstrap_target_sha256=$targetBootstrap\n" +
            "bootstrap_update_pending=$pending\n" +
            "overlay_sha256=${manifest.overlaySha256}\n" +
            "pkg_sha256=${manifest.pkgSha256}\n" +
            "prefix_path=$targetPrefix\n"
        val marker = File(prefix, EnvPaths.MARKER)
        AtomicFileWriter.writeText(marker, content)
        val written = readState(marker)
        if (manifest.bundleId != written.getProperty("bundle_id")) {
            throw IllegalStateException("cannot persist env state marker: $marker")
        }
    }

    private fun bashSmokeTest(context: Context, prefix: File): Boolean {
        var process: Process? = null
        return try {
            val builder = ProcessBuilder(
                File(prefix, "bin/bash").absolutePath, "-c", "exit 0"
            )
            builder.directory(context.filesDir)
            builder.redirectErrorStream(true)
            val env = builder.environment()
            env["PREFIX"] = prefix.absolutePath
            env["HOME"] = File(prefix.parentFile, "home").absolutePath
            env["TMPDIR"] = File(prefix, "tmp").absolutePath
            env["PATH"] = "${File(prefix, "bin").absolutePath}:/system/bin"
            env["LD_LIBRARY_PATH"] = File(prefix, "lib").absolutePath
            val preload = File(prefix, "lib/libtermux-exec.so")
            if (preload.isFile && EnvPaths.shouldUseTermuxExecPreload()) {
                val paragravExec = File(prefix, "lib/libparagrav-exec.so")
                env["LD_PRELOAD"] = if (paragravExec.isFile) {
                    "${paragravExec.absolutePath}:${preload.absolutePath}"
                } else {
                    preload.absolutePath
                }
            } else {
                env.remove("LD_PRELOAD")
            }
            env["AGY_APPLICATION_ID"] = context.packageName
            process = builder.start()
            if (!ProcessUtils.drainAndWait(process, 15, TimeUnit.SECONDS)) {
                ProcessUtils.destroyForciblyCompat(process)
                return false
            }
            process.exitValue() == 0
        } catch (e: Exception) {
            ProcessUtils.destroyForciblyCompat(process)
            Log.w(TAG, "bash smoke test failed: ${e.message}")
            false
        }
    }

    private fun restoreQuarantine(prefix: File, quarantined: File?) {
        if (quarantined != null && quarantined.exists() && !prefix.exists() &&
            !quarantined.renameTo(prefix)
        ) {
            Log.e(TAG, "cannot restore preserved prefix $quarantined -> $prefix")
        }
    }

    private fun deleteTreeQuietly(root: File?, filesDir: File) {
        if (root == null || !root.exists() || TextFileDetector.isSymlink(root)) {
            if (root != null && TextFileDetector.isSymlink(root)) {
                root.delete()
            }
            return
        }
        try {
            if (!PathSafety.isInside(filesDir, root) || root == filesDir) {
                Log.e(TAG, "refusing to clean unsafe staging path: $root")
                return
            }
            val children = root.listFiles()
            if (children != null) {
                for (child in children) {
                    deleteTreeQuietly(child, filesDir)
                }
            }
            if (!root.delete()) {
                Log.w(TAG, "cannot remove failed staging path: $root")
            }
        } catch (e: IOException) {
            Log.w(TAG, "cannot validate failed staging path: ${e.message}")
        }
    }
}
