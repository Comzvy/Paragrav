package com.paragrav.gateway.handlers

import android.content.Context
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.log.CommandHistory
import com.paragrav.log.CommandRecord
import com.paragrav.log.LogRedactor
import com.paragrav.log.LogRingBuffer
import com.paragrav.shell.RishLocator
import com.paragrav.util.ProcessUtils
import org.json.JSONObject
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
        val rawTimeout = payload.optLong("timeout_ms", DEFAULT_TIMEOUT_MS)
        val timeoutMs = rawTimeout.coerceIn(MIN_TIMEOUT_MS, MAX_TIMEOUT_MS)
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
            val startMsg = "[EXEC] START [$cmdId] (source=$source): ${LogRedactor.redact(cmd)}"
            Log.d(TAG, startMsg)
            logBuffer?.append("exec", "DEBUG", startMsg)
        }

        var exitCode = -1
        val stdoutBuf = BoundedStringBuffer(MAX_OUTPUT_CHARS)
        val stderrBuf = BoundedStringBuffer(MAX_OUTPUT_CHARS)
        var status = "ERROR"
        var proc: Process? = null
        var finished = false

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
            // runtime/bin MUST precede usr/bin so Bionic bridge wrappers set LD_LIBRARY_PATH cleanly.
            val basePath = "$home/runtime/bin:$home/usr/bin:/system/bin"
            env["PATH"] = if (inheritedPath == null || inheritedPath.trim().isEmpty()) {
                basePath
            } else {
                "$basePath:$inheritedPath"
            }
            env["RISH_APPLICATION_ID"] = context.packageName
            env["AGY_APPLICATION_ID"] = context.packageName
            env.remove("LD_LIBRARY_PATH")
            env.remove("LD_PRELOAD")

            val startedProc = pb.start()
            proc = startedProc
            try {
                startedProc.outputStream.close()
            } catch (_: Throwable) {
            }

            // Drain stdout and stderr concurrently on bounded named daemon threads to avoid pipe deadlocks.
            val awaitStdout: () -> Unit
            val awaitStderr: () -> Unit
            try {
                awaitStdout = startDrain(startedProc.inputStream, stdoutBuf)
                awaitStderr = try {
                    startDrain(startedProc.errorStream, stderrBuf)
                } catch (rej: RejectedExecutionException) {
                    ProcessUtils.destroyForciblyCompat(startedProc)
                    closeProcessPipesQuietly(startedProc)
                    awaitStdout()
                    throw rej
                }
            } catch (_: RejectedExecutionException) {
                ProcessUtils.destroyForciblyCompat(startedProc)
                closeProcessPipesQuietly(startedProc)
                val busy = JSONObject()
                try {
                    busy.put("ok", false)
                    busy.put("status", 503)
                    busy.put("error", "exec drain pool saturated")
                } catch (_: Exception) {
                }
                return busy
            }

            try {
                finished = ProcessUtils.waitFor(startedProc, timeoutMs, TimeUnit.MILLISECONDS)
                if (finished) {
                    exitCode = startedProc.exitValue()
                    awaitStdout()
                    awaitStderr()
                    status = if (exitCode == 0) "SUCCESS" else "FAILED"
                } else {
                    ProcessUtils.destroyForciblyCompat(startedProc)
                    closeProcessPipesQuietly(startedProc)
                    awaitStdout()
                    awaitStderr()
                    status = "TIMEOUT"
                    stderrBuf.appendNote("\n[Process timed out after ${timeoutMs}ms]")
                }
            } catch (ie: InterruptedException) {
                Thread.currentThread().interrupt()
                ProcessUtils.destroyForciblyCompat(startedProc)
                closeProcessPipesQuietly(startedProc)
                status = "ERROR"
                stderrBuf.appendNote("\nExecution interrupted")
            } finally {
                if (!finished) {
                    ProcessUtils.destroyForciblyCompat(startedProc)
                }
                closeProcessPipesQuietly(startedProc)
            }
        } catch (e: Exception) {
            proc?.let {
                ProcessUtils.destroyForciblyCompat(it)
                closeProcessPipesQuietly(it)
            }
            status = "ERROR"
            stderrBuf.appendNote("\nExecution exception: ${e.message}")
            Log.w(TAG, "exec error: ${e.message}")
        }

        val durationMs = System.currentTimeMillis() - startTime
        val stdoutStr = stdoutBuf.snapshot().trim()
        val stderrStr = stderrBuf.snapshot().trim()

        val record = CommandRecord(cmdId, startTime, cmd, exitCode, durationMs, stdoutStr, stderrStr, status, source)
        history?.record(record)

        if (BuildConfig.DEBUG) {
            val endMsg = "[EXEC] DONE [$cmdId] (exit=$exitCode, ${durationMs}ms, status=$status)"
            Log.d(TAG, endMsg)
            if (logBuffer != null) {
                logBuffer.append("exec", if (exitCode == 0) "INFO" else "WARN", endMsg)
                if (stderrStr.isNotEmpty()) {
                    logBuffer.append("exec", "WARN", "[stderr] ${LogRedactor.redact(stderrStr)}")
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

    private fun resolveRishPath(): String = RishLocator(context).rishBinary().absolutePath

    private class BoundedStringBuffer(private val maxChars: Int) {
        private val sb = StringBuilder()
        private var truncated = false

        @Synchronized
        fun appendChars(buf: CharArray, offset: Int, len: Int) {
            if (truncated || len <= 0) return
            val remaining = maxChars - sb.length
            if (remaining <= 0) {
                truncated = true
                sb.append("\n[output truncated at ").append(maxChars).append(" chars]")
                return
            }
            if (len <= remaining) {
                sb.append(buf, offset, len)
            } else {
                sb.append(buf, offset, remaining)
                truncated = true
                sb.append("\n[output truncated at ").append(maxChars).append(" chars]")
            }
        }

        @Synchronized
        fun appendNote(note: String) {
            sb.append(note)
        }

        @Synchronized
        fun snapshot(): String = sb.toString()
    }

    companion object {
        private const val TAG = "ExecHandler"
        private const val MIN_TIMEOUT_MS = 1_000L
        private const val DEFAULT_TIMEOUT_MS = 30_000L
        private const val MAX_TIMEOUT_MS = 300_000L
        private const val MAX_OUTPUT_CHARS = 512 * 1024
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

        private fun closeProcessPipesQuietly(proc: Process) {
            try {
                proc.inputStream.close()
            } catch (_: Throwable) {
            }
            try {
                proc.errorStream.close()
            } catch (_: Throwable) {
            }
            try {
                proc.outputStream.close()
            } catch (_: Throwable) {
            }
        }

        private fun startDrain(stream: InputStream, out: BoundedStringBuffer): () -> Unit {
            val task = Runnable { drainStream(stream, out) }
            val future = DRAIN_EXECUTOR.submit(task)
            return {
                try {
                    future.get(DRAIN_JOIN_TIMEOUT_MS, TimeUnit.MILLISECONDS)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                } catch (_: Exception) {
                    future.cancel(true)
                }
            }
        }

        private fun drainStream(input: InputStream, out: BoundedStringBuffer) {
            try {
                InputStreamReader(input, StandardCharsets.UTF_8).use { reader ->
                    val buf = CharArray(8192)
                    while (true) {
                        val n = reader.read(buf)
                        if (n == -1) break
                        out.appendChars(buf, 0, n)
                    }
                }
            } catch (_: Exception) {
            }
        }
    }
}
