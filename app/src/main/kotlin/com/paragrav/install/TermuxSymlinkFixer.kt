package com.paragrav.install

import android.system.ErrnoException
import android.system.Os
import android.util.Log
import java.io.File
import java.util.UUID

/** Repoints absolute Android-private symlinks at the active app prefix. */
object TermuxSymlinkFixer {

    private const val TAG = "TermuxSymlinkFixer"

    @JvmStatic
    fun fix(prefix: File): Int = fix(prefix, prefix.absolutePath)

    /** Rewrites links in a staging tree to the final (stable) prefix path. */
    @JvmStatic
    fun fix(root: File, targetPrefix: String): Int {
        val fixed = fixIn(root, targetPrefix)
        if (fixed > 0) {
            Log.i(TAG, "repointed $fixed Android-prefix symlink(s) -> $targetPrefix")
        }
        return fixed
    }

    private fun fixIn(dir: File, targetPrefix: String): Int {
        val children = dir.listFiles() ?: return 0
        var fixed = 0
        for (child in children) {
            if (TextFileDetector.isSymlink(child)) {
                val target: String? = try {
                    Os.readlink(child.absolutePath)
                } catch (e: ErrnoException) {
                    Log.w(TAG, "readlink failed $child: $e")
                    continue
                }
                if (target == null) {
                    continue
                }
                val matcher = EnvPaths.TERMUX_ANY_PREFIX.matcher(target)
                if (!matcher.lookingAt()) {
                    continue
                }
                val suffix = target.substring(matcher.end())
                if (suffix.isNotEmpty() && !suffix.startsWith("/")) {
                    continue
                }
                val newTarget = targetPrefix + suffix
                val temporary = File(
                    child.parentFile,
                    "${child.name}.agy-link-${UUID.randomUUID()}"
                )
                try {
                    Os.symlink(newTarget, temporary.absolutePath)
                    Os.rename(temporary.absolutePath, child.absolutePath)
                    fixed++
                } catch (e: Exception) {
                    try {
                        Os.remove(temporary.absolutePath)
                    } catch (_: ErrnoException) {
                    }
                    Log.w(TAG, "cannot repoint symlink $child: $e")
                }
            } else if (child.isDirectory) {
                fixed += fixIn(child, targetPrefix)
            }
        }
        return fixed
    }
}
