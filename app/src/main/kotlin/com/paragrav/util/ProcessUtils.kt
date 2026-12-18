package com.paragrav.util

import android.os.Build
import java.io.IOException
import java.util.concurrent.TimeUnit

/** Process helpers: interrupts, liveness, API 24-safe bounded wait/destroy, and drain. */
object ProcessUtils {

    @JvmStatic
    fun sleep(ms: Long) {
        try {
            Thread.sleep(ms)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        }
    }

    @JvmStatic
    fun isAlive(proc: Process): Boolean {
        return try {
            proc.exitValue()
            false
        } catch (_: IllegalThreadStateException) {
            true
        }
    }

    @JvmStatic
    fun exitCode(proc: Process): Int {
        return try {
            proc.exitValue()
        } catch (_: IllegalThreadStateException) {
            -1
        }
    }

    /** API 24+ safe bounded `Process.waitFor(timeout, unit)` (avoids NoSuchMethodError on API 24-25). */
    @JvmStatic
    @Throws(InterruptedException::class)
    fun waitFor(proc: Process, timeout: Long, unit: TimeUnit): Boolean {
        val safeTimeout = maxOf(0L, timeout)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            return proc.waitFor(safeTimeout, unit)
        }
        val deadlineNanos = System.nanoTime() + unit.toNanos(safeTimeout)
        while (true) {
            try {
                proc.exitValue()
                return true
            } catch (_: IllegalThreadStateException) {
                val remainingMs = TimeUnit.NANOSECONDS.toMillis(deadlineNanos - System.nanoTime())
                if (remainingMs <= 0L) {
                    return false
                }
                Thread.sleep(minOf(25L, remainingMs))
            }
        }
    }

    /** API 24+ safe forcible process termination (avoids NoSuchMethodError on API 24-25). */
    @JvmStatic
    fun destroyForciblyCompat(proc: Process?) {
        if (proc == null) return
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                proc.destroyForcibly()
                return
            } catch (_: Throwable) {
            }
        }
        try {
            proc.destroy()
        } catch (_: Throwable) {
        }
    }

    /**
     * Drains stdout concurrently on a daemon thread while waiting up to `timeout`,
     * preventing a hung child from bypassing the timeout; returns true when it exited in time.
     */
    @JvmStatic
    fun drainAndWait(p: Process, timeout: Long, unit: TimeUnit): Boolean {
        try {
            p.outputStream.close()
        } catch (_: IOException) {
        }
        val drainer = Thread({
            try {
                p.inputStream.use { input ->
                    StreamDrain.drain(input)
                }
            } catch (_: Exception) {
            }
        }, "AgyProcDrain").apply {
            isDaemon = true
            start()
        }
        val finished = try {
            waitFor(p, timeout, unit)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            false
        }
        if (!finished) {
            destroyForciblyCompat(p)
        }
        try {
            drainer.join(1000L)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        }
        return finished
    }
}
