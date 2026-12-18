package com.paragrav.install

import android.util.Log
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.IoUtil
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.regex.Matcher

/** Rewrites termux shebangs to the app prefix, preserving interpreter args. */
object TermuxShebangRewriter {

    private const val TAG = "TermuxShebangRewriter"

    @JvmStatic
    fun rewrite(prefix: File) {
        rewrite(prefix, prefix.absolutePath)
    }

    /** Rewrites a staging tree while emitting shebangs for its eventual install location. */
    @JvmStatic
    fun rewrite(root: File, targetPrefix: String) {
        val headBuf = ByteArray(256)
        var rewritten = 0
        for (dir in EnvPaths.SCRIPT_DIRS) {
            rewritten += rewriteIn(File(root, dir), targetPrefix, headBuf)
        }
        if (rewritten > 0) {
            logInfo("rewrote $rewritten termux shebang(s) -> $targetPrefix")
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

    private fun rewriteIn(dir: File, newPrefix: String, headBuf: ByteArray): Int {
        val children = dir.listFiles() ?: return 0
        var rewritten = 0
        for (child in children) {
            if (TextFileDetector.isSymlink(child)) {
                continue
            }
            if (child.isDirectory) {
                rewritten += rewriteIn(child, newPrefix, headBuf)
            } else if (child.isFile && rewriteFile(child, newPrefix, headBuf)) {
                rewritten++
            }
        }
        return rewritten
    }

    private fun rewriteFile(file: File, newPrefix: String, head: ByteArray): Boolean {
        if (file.length() < 2) {
            return false
        }
        val headLen = try {
            FileInputStream(file).use { input ->
                IoUtil.readFully(input, head)
            }
        } catch (_: IOException) {
            return false
        }
        if (headLen < 4 || head[0] != '#'.code.toByte() || head[1] != '!'.code.toByte()) {
            return false
        }
        var nl = -1
        for (i in 2 until headLen) {
            if (head[i] == '\n'.code.toByte()) {
                nl = i
                break
            }
        }
        // A line longer than the window is not safe to rewrite blindly.
        if (nl < 0 && headLen == head.size) {
            return false
        }
        val lineEnd = if (nl >= 0) nl else headLen
        var firstLine = String(head, 0, lineEnd, StandardCharsets.ISO_8859_1)
        if (firstLine.endsWith("\r")) {
            firstLine = firstLine.substring(0, firstLine.length - 1)
        }
        val isTermux = EnvPaths.TERMUX_SHEBANG.matcher(firstLine).matches()
        val isEnv = EnvPaths.ENV_SHEBANG.matcher(firstLine).matches()
        if (!isTermux && !isEnv) {
            return false
        }
        val full = try {
            FileInputStream(file).use { input ->
                IoUtil.readAllBytes(input)
            }
        } catch (e: IOException) {
            logWarn("cannot read $file: $e")
            return false
        }
        val content = String(full, StandardCharsets.ISO_8859_1)
        var replaced = content
        val quotedPrefix = Matcher.quoteReplacement(newPrefix)
        if (isTermux) {
            replaced = EnvPaths.TERMUX_SHEBANG_LINES.matcher(replaced)
                .replaceAll("#!$quotedPrefix\$2")
        }
        val envMatcher = EnvPaths.ENV_SHEBANG_LINES.matcher(replaced)
        if (envMatcher.find()) {
            val sb = StringBuffer(replaced.length + 64)
            do {
                val tok = envMatcher.group(1) ?: ""
                val rest = envMatcher.group(2) ?: ""
                val rep = if (tok.startsWith("-") || tok.contains('=')) {
                    // Preserve `env` flags/assignments (e.g. `#!/usr/bin/env -S python3 -u`).
                    "#!$quotedPrefix/bin/env ${Matcher.quoteReplacement(tok)}${Matcher.quoteReplacement(rest)}"
                } else {
                    "#!$quotedPrefix/bin/${Matcher.quoteReplacement(tok)}${Matcher.quoteReplacement(rest)}"
                }
                envMatcher.appendReplacement(sb, rep)
            } while (envMatcher.find())
            envMatcher.appendTail(sb)
            replaced = sb.toString()
        }
        if (replaced == content) {
            return false
        }
        return AtomicFileWriter.writeBytes(file, replaced.toByteArray(StandardCharsets.ISO_8859_1))
    }
}
