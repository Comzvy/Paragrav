package com.paragrav.install

import android.util.Log
import com.paragrav.util.ProcessUtils
import java.io.File
import java.util.ArrayList
import java.util.concurrent.TimeUnit

/** Extracts the bootstrap with toybox tar, then the plain system tar. */
object TarRunner {

    private const val TAG = "TarRunner"

    @JvmStatic
    fun runToyboxTar(archive: File, prefix: File, gzip: Boolean): Boolean {
        if (runTar(EnvPaths.TOYBOX, true, archive, prefix, gzip)) {
            return true
        }
        return runTar(EnvPaths.TAR, false, archive, prefix, gzip)
    }

    private fun runTar(
        exe: String,
        viaToybox: Boolean,
        archive: File,
        prefix: File,
        gzip: Boolean
    ): Boolean {
        if (!File(exe).isFile) {
            return false
        }
        val cmd = ArrayList<String>(6)
        cmd.add(exe)
        if (viaToybox) {
            cmd.add("tar")
        }
        cmd.add(if (gzip) "-xzf" else "-xf")
        cmd.add(archive.absolutePath)
        cmd.add("-C")
        cmd.add(prefix.absolutePath)
        return try {
            val pb = ProcessBuilder(cmd)
            pb.redirectErrorStream(true)
            val p = pb.start()
            if (!ProcessUtils.drainAndWait(p, 120, TimeUnit.SECONDS)) {
                ProcessUtils.destroyForciblyCompat(p)
                Log.w(TAG, "tar timed out: $cmd")
                return false
            }
            val rc = p.exitValue()
            if (rc != 0) {
                Log.w(TAG, "tar exit $rc: $cmd")
            }
            rc == 0
        } catch (e: Exception) {
            Log.w(TAG, "tar exec failed $cmd: $e")
            false
        }
    }
}
