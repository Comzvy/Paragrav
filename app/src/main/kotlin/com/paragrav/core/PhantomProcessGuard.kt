package com.paragrav.core

import android.content.Context
import android.os.Build
import android.util.Log
import com.paragrav.shell.RishLocator
import com.paragrav.util.ProcessUtils
import java.io.File
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Mitigates Android's Phantom Process Killer (default `max_phantom_processes = 32`
 * on Android 12+), which sends `SIGKILL` (exit code 137) to the core and its child
 * processes during parallel builds (`go`, `clang`, `ld.lld`, `cargo`, etc.).
 *
 * When Shizuku's `rish` bridge and `rish_shizuku.dex` are available, this guard
 * applies the standard ADB/shell override once off the main thread. When Shizuku
 * is unavailable, [exitHint] surfaces clear recovery instructions on exit 137.
 */
object PhantomProcessGuard {

    private const val TAG = "PhantomProcessGuard"
    private const val PREFS_NAME = "paragrav_phantom_guard"
    private const val KEY_APPLIED = "applied_v1"
    internal const val EXIT_CODE_SIGKILL = 137
    internal const val MAX_PHANTOM_PROCESSES_VALUE = "2147483647"
    private const val COMMAND_TIMEOUT_SECONDS = 8L

    private val inFlight = AtomicBoolean(false)

    @Volatile
    private var appliedInProcess = false

    /**
     * Best-effort background attempt to disable Android's phantom process limit
     * via Shizuku `rish`. Never throws and never blocks the caller.
     */
    @JvmStatic
    fun ensureDisabledAsync(context: Context, forceRetry: Boolean = false) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return
        val appCtx = context.applicationContext
        if (!forceRetry && isAlreadyApplied(appCtx)) return
        if (!inFlight.compareAndSet(false, true)) return

        val thread = Thread({
            try {
                tryApplyViaRish(appCtx, forceRetry)
            } catch (t: Throwable) {
                Log.w(TAG, "phantom process guard failed: ${t.message}")
            } finally {
                inFlight.set(false)
            }
        }, "AgyPhantomGuard")
        thread.isDaemon = true
        thread.start()
    }

    private fun isAlreadyApplied(appCtx: Context): Boolean {
        if (appliedInProcess) return true
        return try {
            val prefs = appCtx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            if (prefs.getBoolean(KEY_APPLIED, false)) {
                appliedInProcess = true
                true
            } else {
                false
            }
        } catch (_: Throwable) {
            false
        }
    }

    private fun markApplied(appCtx: Context) {
        appliedInProcess = true
        try {
            appCtx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                .edit()
                .putBoolean(KEY_APPLIED, true)
                .apply()
        } catch (_: Throwable) {
        }
    }

    private fun tryApplyViaRish(appCtx: Context, forceRetry: Boolean) {
        if (!forceRetry && isAlreadyApplied(appCtx)) return
        val locator = RishLocator(appCtx)
        val rish = locator.rishBinary()
        if (!rish.isFile || !rish.canExecute()) {
            Log.i(TAG, "rish binary unavailable; skipping automatic phantom process override")
            return
        }
        val dex = locator.rishDex()
        if (dex == null || !dex.isFile) {
            Log.i(
                TAG,
                "rish_shizuku.dex not found under usr/share/rish or runtime/bin; " +
                    "skipping automatic phantom process override"
            )
            return
        }

        val pb = ProcessBuilder(rish.absolutePath, "-c", buildApplyCommand())
        pb.redirectErrorStream(true)
        pb.environment()["RISH_APPLICATION_ID"] = appCtx.packageName

        val proc = pb.start()
        val output = try {
            val out = StringBuilder()
            proc.inputStream.bufferedReader().use { reader ->
                val buf = CharArray(512)
                while (out.length < 2048) {
                    val n = reader.read(buf)
                    if (n < 0) break
                    out.append(buf, 0, n)
                }
            }
            out.toString().trim()
        } catch (_: Throwable) {
            ""
        }

        val finished = ProcessUtils.waitFor(proc, COMMAND_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        if (!finished) {
            ProcessUtils.destroyForciblyCompat(proc)
            Log.w(TAG, "rish phantom process command timed out after ${COMMAND_TIMEOUT_SECONDS}s")
            return
        }

        if (proc.exitValue() == 0) {
            markApplied(appCtx)
            Log.i(TAG, "Disabled Android phantom process limit via Shizuku rish")
        } else {
            val detail = if (output.isEmpty()) "exit ${proc.exitValue()}" else output.replace('\n', ' ')
            Log.w(TAG, "Could not apply phantom process override via rish: $detail")
        }
    }

    /** Shell command executed through `rish -c` to disable Android's 32-process cap. */
    @JvmStatic
    internal fun buildApplyCommand(): String {
        return "device_config put activity_manager max_phantom_processes $MAX_PHANTOM_PROCESSES_VALUE && " +
            "settings put global settings_enable_monitor_phantom_procs false"
    }

    /**
     * Checks whether `rish_shizuku.dex` exists in any location searched by the
     * bundled `rish` wrapper script.
     */
    @JvmStatic
    internal fun findRishDex(filesDir: File?): File? = RishLocator.findRishDex(filesDir)

    /**
     * Returns an actionable diagnostic hint when the core exits with [EXIT_CODE_SIGKILL]
     * (`137`), or an empty string for all other exit codes.
     */
    @JvmStatic
    internal fun exitHint(exitCode: Int): String {
        if (exitCode != EXIT_CODE_SIGKILL) return ""
        return "\n[hint] Exit code 137 (SIGKILL) is commonly caused by Android's Phantom Process Killer " +
            "(32-process limit during parallel builds) or low memory. " +
            "Fix: enable Developer Options -> 'Disable child process restrictions', " +
            "or start Shizuku (with rish_shizuku.dex in usr/share/rish/) so Paragrav can apply it automatically."
    }
}
