package com.paragrav.install

import android.util.Log
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.IoUtil
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.regex.Matcher

/**
 * Full rewrite pass: replaces every Android app-private prefix
 * (`/data/data/com.termux/files/usr`, `/data/user/0/com.paragrav(.dev)/files/usr`,
 * `/data/data/com.paragrav(.dev)/files/usr`, and legacy app-id prefixes)
 * with the active `$PREFIX` in text files.
 */
object TermuxPrefixRewriter {

    private const val TAG = "TermuxPrefixRewriter"

    @JvmStatic
    fun rewrite(prefix: File) {
        rewrite(prefix, prefix.absolutePath)
    }

    /** Rewrites a staging tree while emitting paths for its eventual install location. */
    @JvmStatic
    fun rewrite(root: File, targetPrefix: String) {
        val magicBuf = ByteArray(4)
        var rewritten = 0
        for (dir in EnvPaths.SCRIPT_DIRS) {
            rewritten += rewriteIn(File(root, dir), targetPrefix, magicBuf)
        }
        if (rewritten > 0) {
            try {
                Log.i(TAG, "rewrote termux paths in $rewritten file(s) -> $targetPrefix")
            } catch (_: Throwable) {
            }
        }
    }

    private fun rewriteIn(dir: File, newPrefix: String, magicBuf: ByteArray): Int {
        val children = dir.listFiles() ?: return 0
        var rewritten = 0
        for (child in children) {
            if (TextFileDetector.isSymlink(child)) {
                continue
            }
            if (child.isDirectory) {
                rewritten += rewriteIn(child, newPrefix, magicBuf)
            } else if (child.isFile && rewriteFile(child, newPrefix, magicBuf)) {
                rewritten++
            }
        }
        return rewritten
    }

    private fun rewriteFile(file: File, newPrefix: String, magicBuf: ByteArray): Boolean {
        if (file.length() == 0L) {
            return false
        }
        val full: ByteArray = try {
            FileInputStream(file).use { input ->
                // Fast 4-byte \x7fELF (and NUL) rejection before reading whole file into memory.
                val headRead = IoUtil.readFully(input, magicBuf)
                if (headRead == 0) {
                    return false
                }
                if (headRead >= 4 &&
                    magicBuf[0] == 0x7f.toByte() &&
                    magicBuf[1] == 'E'.code.toByte() &&
                    magicBuf[2] == 'L'.code.toByte() &&
                    magicBuf[3] == 'F'.code.toByte()
                ) {
                    return false
                }
                for (i in 0 until headRead) {
                    if (magicBuf[i] == 0.toByte()) {
                        return false
                    }
                }
                val rest = IoUtil.readAllBytes(input)
                if (rest.isEmpty()) {
                    magicBuf.copyOf(headRead)
                } else {
                    val combined = ByteArray(headRead + rest.size)
                    System.arraycopy(magicBuf, 0, combined, 0, headRead)
                    System.arraycopy(rest, 0, combined, headRead, rest.size)
                    combined
                }
            }
        } catch (_: IOException) {
            return false
        }
        if (!TextFileDetector.isTextFile(full)) {
            return false
        }
        // Cheap marker test before the regex over the whole file.
        val content = String(full, StandardCharsets.ISO_8859_1)
        if (!content.contains(EnvPaths.PREFIX_MARKER)) {
            return false
        }
        val replaced = EnvPaths.TERMUX_ANY_PREFIX.matcher(content)
            .replaceAll(Matcher.quoteReplacement(newPrefix))
        if (replaced == content) {
            return false
        }
        return AtomicFileWriter.writeBytes(file, replaced.toByteArray(StandardCharsets.ISO_8859_1))
    }
}
