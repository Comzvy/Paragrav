package com.paragrav.install

import android.system.Os
import android.system.OsConstants
import java.io.File

/** Detects text files (no NUL, not ELF) and symlinks. */
object TextFileDetector {

    @JvmStatic
    fun isTextFile(data: ByteArray): Boolean {
        if (data.size >= 4 &&
            data[0] == 0x7f.toByte() &&
            data[1] == 'E'.code.toByte() &&
            data[2] == 'L'.code.toByte() &&
            data[3] == 'F'.code.toByte()
        ) {
            return false
        }
        for (b in data) {
            if (b == 0.toByte()) {
                return false
            }
        }
        return true
    }

    @JvmStatic
    fun isSymlink(file: File): Boolean {
        return try {
            val st = Os.lstat(file.absolutePath)
            st != null && OsConstants.S_ISLNK(st.st_mode)
        } catch (_: Throwable) {
            false
        }
    }
}
