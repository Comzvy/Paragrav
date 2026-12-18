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
    private const val MAX_TEXT_FILE_BYTES = 4L * 1024L * 1024L
    private const val BINARY_PROBE_BYTES = 4096

    @JvmStatic
    fun rewrite(prefix: File) {
        rewrite(prefix, prefix.absolutePath)
    }

    /** Rewrites a staging tree while emitting paths for its eventual install location. */
    @JvmStatic
    fun rewrite(root: File, targetPrefix: String) {
        val probeBuf = ByteArray(BINARY_PROBE_BYTES)
        var rewritten = 0
        for (dir in EnvPaths.SCRIPT_DIRS) {
            rewritten += rewriteIn(File(root, dir), targetPrefix, probeBuf)
        }
        if (rewritten > 0) {
            try {
                Log.i(TAG, "rewrote termux paths in $rewritten file(s) -> $targetPrefix")
            } catch (_: Throwable) {
            }
        }
    }

    private fun rewriteIn(dir: File, newPrefix: String, probeBuf: ByteArray): Int {
        val children = dir.listFiles() ?: return 0
        var rewritten = 0
        for (child in children) {
            if (TextFileDetector.isSymlink(child)) {
                continue
            }
            if (child.isDirectory) {
                rewritten += rewriteIn(child, newPrefix, probeBuf)
            } else if (child.isFile && rewriteFile(child, newPrefix, probeBuf)) {
                rewritten++
            }
        }
        return rewritten
    }

    private fun rewriteFile(file: File, newPrefix: String, probeBuf: ByteArray): Boolean {
        val len = file.length()
        if (len <= 0L || len > MAX_TEXT_FILE_BYTES) {
            return false
        }
        val full: ByteArray = try {
            FileInputStream(file).use { input ->
                // Fast ELF + 4 KiB NUL-byte binary probe before allocating/reading whole file into heap.
                val headRead = IoUtil.readFully(input, probeBuf)
                if (headRead == 0) {
                    return false
                }
                if (headRead >= 4 &&
                    probeBuf[0] == 0x7f.toByte() &&
                    probeBuf[1] == 'E'.code.toByte() &&
                    probeBuf[2] == 'L'.code.toByte() &&
                    probeBuf[3] == 'F'.code.toByte()
                ) {
                    return false
                }
                for (i in 0 until headRead) {
                    if (probeBuf[i] == 0.toByte()) {
                        return false
                    }
                }
                val rest = IoUtil.readAllBytes(input)
                if (rest.isEmpty()) {
                    probeBuf.copyOf(headRead)
                } else {
                    if (headRead.toLong() + rest.size.toLong() > MAX_TEXT_FILE_BYTES) {
                        return false
                    }
                    val combined = ByteArray(headRead + rest.size)
                    System.arraycopy(probeBuf, 0, combined, 0, headRead)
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
