package com.paragrav.util

import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import android.util.Log
import java.io.File

/** Applies unix modes/exec bits to extracted runtime files. */
object FileModeUtil {

    private const val TAG = "FileModeUtil"
    private const val MODE_0755 = 0x1ED // octal 0755
    private const val MODE_0777 = 0x1FF // octal 0777
    private const val MODE_0777_L = 0x1FFL // octal 0777
    private const val MODE_0400_L = 0x100L // octal 0400
    private const val MODE_0200_L = 0x080L // octal 0200
    private const val MODE_0100_L = 0x040L // octal 0100

    private fun isSymlink(file: File): Boolean {
        try {
            val st = Os.lstat(file.absolutePath)
            if (st != null) {
                return OsConstants.S_ISLNK(st.st_mode)
            }
        } catch (_: ErrnoException) {
            return false
        } catch (_: Throwable) {
        }
        return try {
            val parent = file.parentFile
            val inCanonParent = if (parent != null) File(parent.canonicalFile, file.name) else file.absoluteFile
            inCanonParent.canonicalFile != inCanonParent.absoluteFile
        } catch (_: Throwable) {
            false
        }
    }

    /** RuntimeManager semantics: readable + executable, no chmod syscall. */
    @JvmStatic
    fun recursiveSetReadableExecutable(dir: File) {
        if (isSymlink(dir)) {
            return
        }
        val files = dir.listFiles()
        if (files == null) {
            Log.w(TAG, "makeBinExecutable: cannot list $dir")
            return
        }
        for (file in files) {
            if (isSymlink(file)) {
                continue
            }
            if (file.isDirectory) {
                recursiveSetReadableExecutable(file)
                continue
            }
            file.setReadable(true, false)
            if (!file.setExecutable(true, false)) {
                Log.w(TAG, "setExecutable failed: $file")
            }
        }
    }

    /** EnvInstaller semantics: chmod 755 before the Java fallback bits. */
    @JvmStatic
    fun setExec(file: File?) {
        if (file == null || !file.exists()) {
            return
        }
        var chmodOk = false
        try {
            Os.chmod(file.absolutePath, MODE_0755)
            chmodOk = true
        } catch (e: ErrnoException) {
            logWarn("chmod failed $file: $e")
        } catch (_: Throwable) {
            // Pure-JVM android.jar stub; Java setReadable/setExecutable fallback below handles it.
        }
        if (!chmodOk) {
            file.setReadable(true, false)
            if (!file.setExecutable(true, false)) {
                logWarn("setExecutable failed: $file")
            }
        }
    }

    @JvmStatic
    fun recursiveSetExec(dir: File) {
        if (isSymlink(dir)) {
            return
        }
        val files = dir.listFiles()
        if (files == null) {
            logWarn("cannot list $dir")
            return
        }
        for (file in files) {
            if (isSymlink(file)) {
                continue
            }
            if (file.isDirectory) {
                recursiveSetExec(file)
            } else {
                setExec(file)
            }
        }
    }

    @JvmStatic
    fun applyMode(file: File, mode: Long) {
        var chmodOk = false
        try {
            Os.chmod(file.absolutePath, (mode and MODE_0777_L).toInt())
            chmodOk = true
        } catch (e: ErrnoException) {
            logWarn("chmod failed $file: $e")
        } catch (_: Throwable) {
        }
        if (!chmodOk) {
            val readable = (mode and MODE_0400_L) != 0L
            val writable = (mode and MODE_0200_L) != 0L
            val executable = (mode and MODE_0100_L) != 0L || file.isDirectory
            file.setReadable(readable, false)
            file.setWritable(writable, true)
            file.setExecutable(executable, false)
        }
    }

    @JvmStatic
    fun copyPermissions(src: File, dst: File) {
        try {
            val st = Os.stat(src.absolutePath)
            if (st != null) {
                val mode = st.st_mode and MODE_0777
                Os.chmod(dst.absolutePath, mode)
            }
        } catch (e: ErrnoException) {
            logWarn("cannot stat/chmod mode between $src and $dst: $e")
        } catch (_: Throwable) {
        }
    }

    private fun logWarn(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }
}
