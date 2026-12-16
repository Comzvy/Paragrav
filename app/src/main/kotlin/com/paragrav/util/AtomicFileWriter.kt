package com.paragrav.util

import java.io.File
import java.io.FileOutputStream
import java.nio.charset.StandardCharsets

/** Writes files atomically (sibling temp file + rename) so readers see all or nothing. */
object AtomicFileWriter {

    /** Text write via a sibling temp file then rename; falls back to a retry. */
    @JvmStatic
    fun writeText(target: File, content: String) {
        val dir = target.parentFile
        if (dir != null && !dir.exists() && !dir.mkdirs()) {
            return
        }
        val tmp = File(dir, "${target.name}.tmp")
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
            tmp = File.createTempFile("${file.name}.", ".tmp", dir)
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
