package com.paragrav.install

import android.util.Log
import com.paragrav.util.PathSafety
import java.io.File
import java.io.IOException

/** Deletes Termux profile hooks that would run at shell startup. */
object TermuxHooksRemover {

    private const val TAG = "TermuxHooksRemover"

    private val HOOKS = arrayOf(
        "01-termux-bootstrap-second-stage-fallback.sh",
        "init-termux-properties.sh"
    )

    @JvmStatic
    fun remove(prefix: File) {
        val profileD = File(prefix, "etc/profile.d")
        for (hook in HOOKS) {
            val file = File(profileD, hook)
            try {
                if (!PathSafety.isInside(prefix, file)) {
                    Log.w(TAG, "refusing to delete outside prefix: $file")
                    continue
                }
            } catch (e: IOException) {
                Log.w(TAG, "cannot resolve $file: $e")
                continue
            }
            if (file.exists() && !file.delete()) {
                Log.w(TAG, "cannot delete profile hook: $file")
            }
        }
    }
}
