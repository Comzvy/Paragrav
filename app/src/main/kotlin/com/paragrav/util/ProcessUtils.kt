package com.paragrav.util

import java.util.concurrent.TimeUnit

/** Process helpers: interrupts, liveness and bounded wait/drain. */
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

    /** Drains stdout then waits up to `timeout`; true when it exited in time. */
    @JvmStatic
    fun drainAndWait(p: Process, timeout: Long, unit: TimeUnit): Boolean {
        try {
            p.inputStream.use { input ->
                StreamDrain.drain(input)
            }
        } catch (_: Exception) {
        }
        return try {
            p.waitFor(timeout, unit)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            false
        }
    }
}
