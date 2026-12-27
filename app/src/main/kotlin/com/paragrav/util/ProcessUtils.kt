package com.paragrav.util

import android.annotation.TargetApi
import android.os.Build
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.util.concurrent.TimeUnit

/** Process helpers: interrupts, liveness, API 24-safe bounded wait/destroy, redirect, and drain. */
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

    /** True on API 26+ where [ProcessBuilder.Redirect] and timed [Process] APIs exist. */
    @JvmStatic
    fun supportsApi26ProcessIo(): Boolean =
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.O

    /** API 24+ safe bounded `Process.waitFor(timeout, unit)` (avoids NoSuchMethodError on API 24-25). */
    @JvmStatic
    @Throws(InterruptedException::class)
    fun waitFor(proc: Process, timeout: Long, unit: TimeUnit): Boolean {
        val safeTimeout = maxOf(0L, timeout)
        if (supportsApi26ProcessIo()) {
            return Api26.waitFor(proc, safeTimeout, unit)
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
        if (supportsApi26ProcessIo()) {
            try {
                Api26.destroyForcibly(proc)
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
     * Redirects stdin from `/dev/null` and stdout to `/dev/null` on API 26+.
     * Returns false on API 24/25 so the caller can drain pipes instead.
     */
    @JvmStatic
    fun redirectDetachedToDevNull(pb: ProcessBuilder): Boolean {
        if (!supportsApi26ProcessIo()) {
            return false
        }
        val devNull = File("/dev/null")
        if (!devNull.exists()) {
            return false
        }
        return try {
            Api26.redirectDetachedToDevNull(pb, devNull)
            true
        } catch (_: Throwable) {
            false
        }
    }

    /**
     * Appends merged stdout/stderr to [file] via [ProcessBuilder.Redirect] on API 26+.
     * Returns false on API 24/25 so the caller can drain into the file instead.
     */
    @JvmStatic
    fun redirectOutputAppend(pb: ProcessBuilder, file: File): Boolean {
        if (!supportsApi26ProcessIo()) {
            return false
        }
        return try {
            Api26.redirectOutputAppend(pb, file)
            true
        } catch (_: Throwable) {
            false
        }
    }

    /** Copies a process stream into [file] on a daemon thread (API 24/25 redirect fallback). */
    @JvmStatic
    fun drainMergedOutputToFile(proc: Process, file: File, threadName: String): Thread {
        val drainer = Thread({
            try {
                FileOutputStream(file, true).use { out ->
                    proc.inputStream.use { input ->
                        val buf = ByteArray(8192)
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            out.write(buf, 0, n)
                        }
                        out.flush()
                    }
                }
            } catch (_: Exception) {
            }
        }, threadName)
        drainer.isDaemon = true
        drainer.start()
        return drainer
    }

    @JvmStatic
    fun joinQuietly(thread: Thread?, timeoutMs: Long) {
        if (thread == null) return
        try {
            thread.join(timeoutMs)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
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
        joinQuietly(drainer, 1000L)
        return finished
    }

    /** API 26 Process / ProcessBuilder calls isolated so API 24–25 never resolves them. */
    @TargetApi(Build.VERSION_CODES.O)
    private object Api26 {
        fun waitFor(proc: Process, timeout: Long, unit: TimeUnit): Boolean =
            proc.waitFor(timeout, unit)

        fun destroyForcibly(proc: Process) {
            proc.destroyForcibly()
        }

        fun redirectDetachedToDevNull(pb: ProcessBuilder, devNull: File) {
            pb.redirectInput(ProcessBuilder.Redirect.from(devNull))
            pb.redirectOutput(ProcessBuilder.Redirect.to(devNull))
        }

        fun redirectOutputAppend(pb: ProcessBuilder, file: File) {
            pb.redirectOutput(ProcessBuilder.Redirect.appendTo(file))
        }
    }
}
