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
}
