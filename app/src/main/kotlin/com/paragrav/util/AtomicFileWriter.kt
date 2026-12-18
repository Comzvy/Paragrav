package com.paragrav.util

import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.nio.charset.StandardCharsets
import java.util.Arrays
import java.util.UUID

/** Writes files atomically (sibling temp file + rename) so readers see all or nothing. */
object AtomicFileWriter {

    /**
     * Writes `content` atomically only when `target` does not already exist with
     * identical UTF-8 bytes, avoiding unnecessary temp-file creation and `fsync()`
     * stalls on warm boots. Returns `true` if a write was performed.
     */
    @JvmStatic
    fun writeTextIfChanged(target: File, content: String): Boolean {
        val desired = content.toByteArray(StandardCharsets.UTF_8)
        if (target.isFile && target.length() == desired.size.toLong()) {
            try {
                FileInputStream(target).use { input ->
                    val existing = ByteArray(desired.size)
                    val read = IoUtil.readFully(input, existing)
                    if (read == desired.size && Arrays.equals(existing, desired)) {
                        return false
                    }
                }
            } catch (_: Exception) {
            }
        }
        writeText(target, content)
        return true
    }

    /** Text write via a sibling temp file then rename; falls back to a retry. */
    @JvmStatic
    fun writeText(target: File, content: String) {
        val dir = target.parentFile
        if (dir != null && !dir.isDirectory && !dir.mkdirs() && !dir.isDirectory) {
            return
        }
        val tmp = File(dir, "${target.name}.${UUID.randomUUID()}.tmp")
        try {
            FileOutputStream(tmp).use { out ->
                out.write(content.toByteArray(StandardCharsets.UTF_8))
                out.flush()
                out.fd.sync()
            }
        } catch (_: Exception) {
            IoUtil.deleteQuietly(tmp)
            return
        }
        if (tmp.renameTo(target)) {
            return
        }
        if (target.delete() && tmp.renameTo(target)) {
            return
        }
        IoUtil.deleteQuietly(tmp)
    }

    /**
     * Byte write used by the prefix rewriters: temp file, preserve permissions,
     * rename over. Falls back to an in-place write when rename-over is refused.
     * Returns true when the bytes landed.
     */
    @JvmStatic
    fun writeBytes(file: File, data: ByteArray): Boolean {
        val dir = file.parentFile
        var tmp: File? = null
        return try {
            val safeName = file.name.ifEmpty { "tmp" }
            tmp = if (dir != null) {
                File(dir, ".$safeName.${UUID.randomUUID()}.tmp")
            } else {
                File(".$safeName.${UUID.randomUUID()}.tmp")
            }
            FileOutputStream(tmp).use { out ->
                out.write(data)
            }
            FileModeUtil.copyPermissions(file, tmp)
            if (!tmp.renameTo(file)) {
                FileOutputStream(file).use { out ->
                    out.write(data)
                }
                IoUtil.deleteQuietly(tmp)
            }
            true
        } catch (_: Exception) {
            IoUtil.deleteQuietly(tmp)
            false
        }
    }
}
