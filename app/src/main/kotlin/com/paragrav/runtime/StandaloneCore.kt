package com.paragrav.runtime

import com.paragrav.update.CoreUpdateManager
import java.io.File

/**
 * Standalone (downloaded) core detection. A tree counts only when the
 * binaries, install marker, and a newer `core-manifest.json` are all present.
 */
object StandaloneCore {

    @JvmStatic
    fun isUsable(filesDir: File?): Boolean {
        if (filesDir == null) return false
        val runtimeDir = File(filesDir, RuntimePaths.RUNTIME_ASSET)
        val manifestFile = File(runtimeDir, CoreUpdateManager.CORE_MANIFEST_FILE)
        val parsed = CoreUpdateManager.readManifestFile(manifestFile) ?: return false
        if (parsed.coreVersion.isBlank()) return false
        val bin = File(runtimeDir, "bin")
        if (!File(bin, RuntimePaths.CORE_NAME).isFile) return false
        if (!File(bin, RuntimePaths.LOADER_NAME).isFile) return false
        if (!File(runtimeDir, RuntimePaths.RUNTIME_MARKER).isFile) return false
        val webIndex = File(File(filesDir, RuntimePaths.WEB_ASSET), "index.html")
        return webIndex.isFile
    }

    @JvmStatic
    fun isNewer(filesDir: File?): Boolean {
        if (!isUsable(filesDir) || filesDir == null) return false
        val parsed = CoreUpdateManager.readManifestFile(
            File(File(filesDir, RuntimePaths.RUNTIME_ASSET), CoreUpdateManager.CORE_MANIFEST_FILE),
        ) ?: return false
        return CoreUpdateManager.compareVersions(parsed.coreVersion, RuntimeConfig.CORE_VERSION) > 0
    }
}
