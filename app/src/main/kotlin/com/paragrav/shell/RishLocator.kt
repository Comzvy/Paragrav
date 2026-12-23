package com.paragrav.shell

import android.content.Context
import java.io.File

/** Locates the bundled rish binary. */
class RishLocator(context: Context) {

    private val appContext: Context = context.applicationContext

    /** The bundled rish lives next to the core: getFilesDir()/runtime/bin/rish. */
    fun rishBinary(): File {
        val files = appContext.filesDir
        val primary = File(files, "runtime/bin/rish")
        if (primary.exists()) return primary
        val usrBin = File(files, "usr/bin/rish")
        if (usrBin.exists()) return usrBin
        val bin = File(files, "bin/rish")
        if (bin.exists()) return bin
        return primary
    }

    /** Locates `rish_shizuku.dex` in the standard directories checked by the `rish` script. */
    fun rishDex(): File? = findRishDex(appContext.filesDir)

    companion object {
        @JvmStatic
        fun findRishDex(filesDir: File?): File? {
            if (filesDir == null) return null
            val candidates = arrayOf(
                File(filesDir, "usr/bin/rish_shizuku.dex"),
                File(filesDir, "usr/share/rish/rish_shizuku.dex"),
                File(filesDir, "runtime/bin/rish_shizuku.dex"),
                File(filesDir, "bin/rish_shizuku.dex")
            )
            for (candidate in candidates) {
                if (candidate.isFile) return candidate
            }
            return null
        }
    }
}
