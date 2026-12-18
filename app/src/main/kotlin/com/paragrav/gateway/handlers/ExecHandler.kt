package com.paragrav.gateway.handlers

import android.content.Context
import android.os.Build
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.log.CommandHistory
import com.paragrav.log.CommandRecord
import com.paragrav.log.LogRingBuffer
import org.json.JSONObject
import java.io.BufferedReader
import java.io.File
import java.io.InputStream
import java.io.InputStreamReader
import java.nio.charset.StandardCharsets
import java.util.UUID
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.SynchronousQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/**
 * Handles command execution requests with detailed telemetry, outputs, and exit codes.
 */
class ExecHandler(
    context: Context,
    private val history: CommandHistory?,
    private val logBuffer: LogRingBuffer?,
) {

    private val context: Context = context.applicationContext ?: context

    fun handle(payload: JSONObject): JSONObject {
        val cmd = payload.optString("cmd", "").trim()
        val source = payload.optString("source", "agent")
        val timeoutMs = payload.optLong("timeout_ms", 30_000L)
        val useRish = payload.optBoolean("rish", false)
        val cwdPath = payload.optString("cwd", context.filesDir.absolutePath)

        val cmdId = "cmd_${System.currentTimeMillis()}_${UUID.randomUUID().toString().substring(0, 4)}"
        val startTime = System.currentTimeMillis()

        if (cmd.isEmpty()) {
            val err = JSONObject()
            try {
                err.put("ok", false)
                err.put("error", "empty command")
            } catch (_: Exception) {
            }
            return err
        }

        if (BuildConfig.DEBUG) {
            val startMsg = "[EXEC] START [$cmdId] (source=$source): $cmd"
            Log.d(TAG, startMsg)
            logBuffer?.append("exec", "DEBUG", startMsg)
        }

        var exitCode = -1
        val stdoutBuf = StringBuilder()
        val stderrBuf = StringBuilder()
        var status = "ERROR"

        try {
            val pb = if (useRish) {
                ProcessBuilder(resolveRishPath(), "-c", cmd)
            } else {
                ProcessBuilder("/system/bin/sh", "-c", cmd)
            }

            val cwd = File(cwdPath)
            if (cwd.isDirectory) {
                pb.directory(cwd)
            }

            val home = context.filesDir.absolutePath
            val env = pb.environment()
            env["HOME"] = home
            val inheritedPath = System.getenv("PATH")
            val basePath = "$home/usr/bin:$home/runtime/bin:/system/bin"
            env["PATH"] = if (inheritedPath == null || inheritedPath.trim().isEmpty()) {
                basePath
            } else {
                "$basePath:$inheritedPath"
            }
            env["RISH_APPLICATION_ID"] = context.packageName
            env.remove("LD_LIBRARY_PATH")

            val proc = pb.start()

            // Drain stdout and stderr concurrently on bounded named daemon threads to avoid pipe deadlocks.
            val awaitStdout = startDrain(proc.inputStream, stdoutBuf, "AgyExecStdout")
            val awaitStderr = startDrain(proc.errorStream, stderrBuf, "AgyExecStderr")

            val finished = waitForProcess(proc, timeoutMs)
            if (finished) {
                exitCode = proc.exitValue()
                awaitStdout()
                awaitStderr()
                status = if (exitCode == 0) "SUCCESS" else "FAILED"
            } else {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    proc.destroyForcibly()
                } else {
                    proc.destroy()
                }
                awaitStdout()
                awaitStderr()
                status = "TIMEOUT"
                stderrBuf.append("\n[Process timed out after ").append(timeoutMs).append("ms]")
            }
        } catch (e: Exception) {
            status = "ERROR"
            stderrBuf.append("\nExecution exception: ").append(e.message)
            Log.w(TAG, "exec error: ${e.message}")
        }

        val durationMs = System.currentTimeMillis() - startTime
        val stdoutStr = stdoutBuf.toString().trim()
        val stderrStr = stderrBuf.toString().trim()

        val record = CommandRecord(cmdId, startTime, cmd, exitCode, durationMs, stdoutStr, stderrStr, status, source)
        history?.record(record)

        if (BuildConfig.DEBUG) {
            val endMsg = "[EXEC] DONE [$cmdId] (exit=$exitCode, ${durationMs}ms, status=$status)"
            Log.d(TAG, endMsg)
            if (logBuffer != null) {
                logBuffer.append("exec", if (exitCode == 0) "INFO" else "WARN", endMsg)
                if (stderrStr.isNotEmpty()) {
                    logBuffer.append("exec", "WARN", "[stderr] $stderrStr")
                }
            }
        }

        val resp = record.toJson()
        try {
            resp.put("ok", "SUCCESS" == status)
        } catch (_: Exception) {
        }
        return resp
    }

    private fun resolveRishPath(): String {
        val files = context.filesDir
        val candidates = arrayOf(
            File(files, "usr/bin/rish"),
            File(files, "runtime/bin/rish"),
            File(files, "bin/rish"),
        )
        for (candidate in candidates) {
            if (candidate.exists() && candidate.canExecute()) {
                return candidate.absolutePath
            }
        }
        for (candidate in candidates) {
            if (candidate.exists()) {
                return candidate.absolutePath
            }
        }
        return File(files, "usr/bin/rish").absolutePath
    }

    companion object {
        private const val TAG = "ExecHandler"
        private const val DRAIN_MAX_THREADS = 32
        private const val DRAIN_KEEP_ALIVE_SEC = 30L
        private const val DRAIN_JOIN_TIMEOUT_MS = 500L

        private val drainThreadCounter = AtomicInteger(1)
        private val DRAIN_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
            0,
            DRAIN_MAX_THREADS,
            DRAIN_KEEP_ALIVE_SEC,
            TimeUnit.SECONDS,
            SynchronousQueue(),
            ThreadFactory { r ->
                Thread(r, "AgyExecDrain-${drainThreadCounter.getAndIncrement()}").apply {
                    isDaemon = true
                }
            },
            ThreadPoolExecutor.AbortPolicy(),
        )

        private fun startDrain(stream: InputStream, out: StringBuilder, fallbackName: String): () -> Unit {
            val task = Runnable { drainStream(stream, out) }
            return try {
                val future = DRAIN_EXECUTOR.submit(task)
                val awaitFuture: () -> Unit = {
                    try {
                        future.get(DRAIN_JOIN_TIMEOUT_MS, TimeUnit.MILLISECONDS)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                    } catch (_: Exception) {
                    }
                }
                awaitFuture
            } catch (_: RejectedExecutionException) {
                val thread = Thread(task, fallbackName).apply { isDaemon = true }
                thread.start()
                val awaitThread: () -> Unit = {
                    try {
                        thread.join(DRAIN_JOIN_TIMEOUT_MS)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                    }
                }
                awaitThread
            }
        }

        private fun waitForProcess(proc: Process, timeoutMs: Long): Boolean {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                return proc.waitFor(timeoutMs, TimeUnit.MILLISECONDS)
            }
            val deadlineNanos = System.nanoTime() + TimeUnit.MILLISECONDS.toNanos(maxOf(0L, timeoutMs))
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

        private fun drainStream(input: InputStream, out: StringBuilder) {
            try {
                BufferedReader(InputStreamReader(input, StandardCharsets.UTF_8)).use { reader ->
                    while (true) {
                        val line = reader.readLine() ?: break
                        if (out.isNotEmpty()) {
                            out.append('\n')
                        }
                        out.append(line)
                    }
                }
            } catch (_: Exception) {
            }
        }
    }
}
