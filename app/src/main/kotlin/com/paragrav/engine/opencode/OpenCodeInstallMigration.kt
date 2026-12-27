package com.paragrav.engine.opencode

import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.CoreInstaller
import java.io.File
import java.io.IOException

/**
 * Moves a v1.1.4-era OpenCode install out of `files/runtime/opencode/` into
 * `files/opencode/` so core swaps cannot delete it. Copy-first: the source is
 * left in place until the destination binary exists.
 */
object OpenCodeInstallMigration {

    const val INSTALL_DIR_NAME = "opencode"
    const val LEGACY_RELATIVE = "runtime/opencode"
    const val BINARY_NAME = "opencode"
    const val PTY_NAME = "opencode-pty"

    @JvmStatic
    fun installDir(filesDir: File): File = File(filesDir, INSTALL_DIR_NAME)

    @JvmStatic
    fun legacyInstallDir(filesDir: File): File = File(filesDir, LEGACY_RELATIVE)

    /**
     * Idempotent. Never deletes a source tree until [installDir] holds an
     * `opencode` file. Safe to call on every launch.
     */
    @JvmStatic
    fun migrate(filesDir: File?): Boolean {
        if (filesDir == null) return false
        val dest = installDir(filesDir)
        if (hasBinary(dest)) {
            return true
        }
        val sources = collectSources(filesDir)
        for (source in sources) {
            if (!hasBinary(source) && !hasAnyPayload(source)) continue
            if (promote(source, dest)) {
                return hasBinary(dest) || dest.isDirectory
            }
        }
        return hasBinary(dest)
    }

    @JvmStatic
    fun rewriteLegacyPath(path: String?, filesDir: File?): String {
        if (path.isNullOrEmpty() || filesDir == null) return path.orEmpty()
        val legacy = legacyInstallDir(filesDir).absolutePath
        val dest = installDir(filesDir).absolutePath
        return when {
            path == legacy -> dest
            path.startsWith(legacy + File.separator) -> dest + path.substring(legacy.length)
            else -> path
        }
    }

    internal fun collectSources(filesDir: File): List<File> {
        val out = ArrayList<File>()
        val live = legacyInstallDir(filesDir)
        if (live.isDirectory) out.add(live)
        val names = filesDir.list() ?: return out
        for (name in names) {
            if (name.startsWith(CoreInstaller.RUNTIME_OLD_PREFIX)) {
                val nested = File(File(filesDir, name), INSTALL_DIR_NAME)
                if (nested.isDirectory) out.add(nested)
            }
        }
        val pending = File(File(filesDir, CoreInstallRecovery.PENDING_DIR_NAME), "runtime/$INSTALL_DIR_NAME")
        if (pending.isDirectory) out.add(pending)
        return out
    }

    private fun promote(source: File, dest: File): Boolean {
        if (!source.isDirectory) return false
        return try {
            if (!dest.exists()) {
                if (source.renameTo(dest)) {
                    return hasBinary(dest) || dest.isDirectory
                }
            }
            copyTree(source, dest)
            hasBinary(dest) || dest.isDirectory
        } catch (_: IOException) {
            hasBinary(dest)
        }
    }

    private fun hasBinary(dir: File): Boolean = File(dir, BINARY_NAME).isFile

    private fun hasAnyPayload(dir: File): Boolean {
        if (!dir.isDirectory) return false
        val names = dir.list() ?: return false
        return names.isNotEmpty()
    }

    @Throws(IOException::class)
    private fun copyTree(source: File, dest: File) {
        if (source.isDirectory) {
            if (!dest.isDirectory && !dest.mkdirs() && !dest.isDirectory) {
                throw IOException("cannot create $dest")
            }
            val children = source.listFiles() ?: throw IOException("cannot list $source")
            for (child in children) {
                copyTree(child, File(dest, child.name))
            }
            return
        }
        if (!source.isFile) return
        val parent = dest.parentFile
        if (parent != null && !parent.isDirectory && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("cannot create $parent")
        }
        if (dest.isFile && dest.length() == source.length() && dest.lastModified() >= source.lastModified()) {
            return
        }
        source.inputStream().use { input ->
            dest.outputStream().use { output -> input.copyTo(output) }
        }
        dest.setReadable(true, true)
        dest.setWritable(true, true)
        if (source.canExecute()) {
            dest.setExecutable(true, true)
        }
    }
}
