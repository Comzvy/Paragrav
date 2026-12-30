package com.paragrav.core

import android.content.Context
import android.util.Log
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.log.CrashRecorder
import com.paragrav.log.LogRingBuffer
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.RuntimeManager
import com.paragrav.util.CoreUrl
import com.paragrav.util.ErrorText
import com.paragrav.util.ProcessUtils
import com.paragrav.util.SensitiveDataRedactor
import java.io.BufferedReader
import java.io.File
import java.io.FileInputStream
import java.io.InputStreamReader
import java.io.Writer
import java.nio.charset.StandardCharsets
import java.util.ArrayDeque

/**
 * Supervises the core for its whole life. One pass = install, launch, wait for
 * ready, then block until exit. Intentional stops end the loop; an unexpected
 * exit is auto-restarted with exponential backoff up to MAX_RESTARTS, the
 * budget refilling after SUSTAINED_READY_MS of uptime.
 */
class CoreProcessSupervisor(
    context: Context,
    private val runtime: RuntimeManager,
    private val openUrlWatcher: OpenUrlWatcher,
    private val logBuffer: LogRingBuffer?,
    private val terminalListener: Runnable?
) {

    private val appContext: Context = context.applicationContext

    @Volatile
    private var process: Process? = null

    @Volatile
    private var stopping: Boolean = false

    @Volatile
    private var killOrphansOnStop: Boolean = true

    @Volatile
    private var restartRequested: Boolean = false

    @Volatile
    private var worker: Thread? = null

    private val controlLock = Any()

    fun start() = synchronized(controlLock) {
        val existing = worker
        if (existing != null && existing.isAlive && !stopping) {
            return@synchronized
        }
        stopping = false
        killOrphansOnStop = true
        restartRequested = false
        worker = Thread({ runCore() }, "CoreServerThread").also { it.start() }
    }

    fun stop(killOrphans: Boolean = true) = synchronized(controlLock) {
        stopping = true
        killOrphansOnStop = killOrphans
        restartRequested = false
        if (killOrphans) {
            destroy(process)
        } else {
            terminateProcessOnly(process)
        }
        worker?.interrupt()
    }

    /** Cleanly restarts language_server to apply new AI Provider / API Key / Model settings. */
    fun restart() = synchronized(controlLock) {
        if (stopping) return@synchronized
        Log.i(TAG, "Intentional core restart requested to apply new configuration")
        restartRequested = true
        CoreRuntimeState.markCoreRestarting()
        terminateProcessOnly(process)
        val w = worker
        if (w == null || !w.isAlive) {
            restartRequested = false
            start()
        } else {
            w.interrupt()
        }
    }

    private fun runCore() {
        try {
            while (!stopping) {
                runCoreLoop()
                val shouldContinue = synchronized(controlLock) {
                    if (!stopping && restartRequested) {
                        restartRequested = false
                        true
                    } else {
                        false
                    }
                }
                if (!shouldContinue) break
            }
        } finally {
            if (!stopping && terminalListener != null) {
                try {
                    terminalListener.run()
                } catch (e: Exception) {
                    Log.w(TAG, "terminal callback failed", e)
                }
            }
        }
    }

    private fun runCoreLoop() {
        var attempt = 0
        while (!stopping) {
            var log: Writer? = CoreLogWriter.open(appContext.filesDir)
            var streamer: Thread? = null
            try {
                CoreRuntimeState.lastError = null
                CloudCodeHybridProxy.clearSwitchedAccountOverride()
                GoogleAccountManager.syncActiveTokenFromDisk(appContext)
                val proc: Process
                val ready: Boolean
                CoreServerService.acquireWakeLease(
                    WakeLockHolder.LEASE_CORE_STARTUP, WakeLockHolder.STARTUP_LEASE_TIMEOUT_MS
                )
                try {
                    proc = CoreLauncher.launch(runtime, appContext.filesDir)
                    process = proc

                    val streamWriter = log
                    val s = Thread({ streamLog(proc, streamWriter) }, "CoreStreamThread")
                    s.isDaemon = true
                    streamer = s
                    s.start()

                    ready = waitForReady(proc, log)
                } finally {
                    CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_CORE_STARTUP)
                }
                if (!ready) {
                    if (stopping) {
                        if (killOrphansOnStop) destroy(proc) else terminateProcessOnly(proc)
                        break
                    }
                    if (restartRequested) {
                        restartRequested = false
                        attempt = 0
                        destroy(proc)
                        continue
                    }
                    // Ready timeout / launch death is fatal: no blind auto-restart.
                    CoreInstallRecovery.markStartFailed(appContext.filesDir)
                    if (CoreRuntimeState.lastError == null) {
                        val err = "core did not become ready within ${CoreReadyProbe.READY_TIMEOUT_MS}ms"
                        CoreRuntimeState.markCoreError(err, false)
                        CoreLogWriter.writeLine(log, err)
                    } else {
                        CoreRuntimeState.markCoreError(CoreRuntimeState.lastError, false)
                    }
                    destroy(proc)
                    break
                }

                val readyAt = System.currentTimeMillis()
                try {
                    proc.waitFor()
                } catch (_: InterruptedException) {
                    // Clear interrupt flag if waking for an intentional restart; keep if stopping.
                    if (stopping) {
                        Thread.currentThread().interrupt()
                    }
                } finally {
                    try {
                        proc.outputStream.close()
                    } catch (_: Throwable) {
                    }
                }
                if (stopping) {
                    if (killOrphansOnStop) destroy(proc) else terminateProcessOnly(proc)
                    break
                }
                if (restartRequested) {
                    restartRequested = false
                    attempt = 0
                    CoreRuntimeState.markCoreRestarting()
                    CoreLogWriter.writePreRedactedLine(
                        log, "core restarting intentionally for configuration reload"
                    )
                    continue
                }

                val code = ProcessUtils.exitCode(proc)
                val exitHint = PhantomProcessGuard.exitHint(code)
                if (code == PhantomProcessGuard.EXIT_CODE_SIGKILL) {
                    PhantomProcessGuard.ensureDisabledAsync(appContext, forceRetry = true)
                }
                if (System.currentTimeMillis() - readyAt >= CoreRestartPolicy.SUSTAINED_READY_MS) {
                    attempt = 0
                }
                CoreRuntimeState.serverUrl = null
                attempt++
                val tail = getLastLinesFromLog(appContext.filesDir, 15)
                if (attempt > CoreRestartPolicy.MAX_RESTARTS) {
                    val fatalMsg = "core crashed ${CoreRestartPolicy.MAX_RESTARTS}" +
                        " times; giving up (last exit code $code)" +
                        exitHint +
                        if (tail.isEmpty()) "" else "\n--- core.log tail ---\n$tail"
                    CoreInstallRecovery.markStartFailed(appContext.filesDir)
                    CoreRuntimeState.markCoreError(fatalMsg, false)
                    CoreLogWriter.writeLine(log, fatalMsg)
                    CrashRecorder.recordCrash(
                        appContext, code, System.currentTimeMillis() - readyAt,
                        fatalMsg, logBuffer
                    )
                    break
                }
                val delay = CoreRestartPolicy.delayFor(attempt)
                val transientMsg = "core exited unexpectedly (code $code)" +
                    "; restarting in ${delay / 1000}s (attempt $attempt/${CoreRestartPolicy.MAX_RESTARTS})" +
                    exitHint +
                    if (tail.isEmpty()) "" else "\n--- core.log tail ---\n$tail"
                CoreRuntimeState.markCoreError(transientMsg, true)
                Log.w(TAG, transientMsg)
                CoreLogWriter.writeLine(log, transientMsg)
                CrashRecorder.recordCrash(
                    appContext, code, System.currentTimeMillis() - readyAt,
                    transientMsg, logBuffer
                )
                CoreLogWriter.closeQuietly(log)
                log = null
                if (sleepInterruptible(delay)) {
                    attempt = 0
                }
            } catch (e: Exception) {
                if (stopping) break
                Log.e(TAG, "core start failed", e)
                val failMsg = ErrorText.describe(e)
                CoreInstallRecovery.markStartFailed(appContext.filesDir)
                CoreRuntimeState.markCoreError(failMsg, false)
                CoreLogWriter.writeLine(log, "core start failed: $failMsg")
                // install/launch failure: fail-closed, user retries from the splash.
                break
            } finally {
                if (streamer != null) {
                    try {
                        streamer.join(500L)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                    }
                }
                CoreLogWriter.closeQuietly(log)
            }
        }
    }

    private fun waitForReady(proc: Process, log: Writer?): Boolean {
        val start = System.currentTimeMillis()
        val csrf = runtime.getCsrfToken()
        val port = CoreRuntimeState.httpsPort
        CoreReadyProbe.prewarmExpectedCert(appContext)
        while (true) {
            val elapsed = System.currentTimeMillis() - start
            if (elapsed >= CoreReadyProbe.READY_TIMEOUT_MS) break
            if (stopping || restartRequested) return false
            if (!ProcessUtils.isAlive(proc)) {
                return recordPrematureExitBeforeReady(proc, log)
            }
            if (CoreReadyProbe.probeOnce(appContext, port, elapsed, csrf)) {
                // Re-verify our own spawned core process is still alive so a foreign
                // UID process occupying `port` can never trigger a false-positive `core ready`.
                if (!confirmReadyProcessAlive(READY_CONFIRM_ALIVE_DELAY_MS) {
                        !stopping && !restartRequested && ProcessUtils.isAlive(proc)
                    }
                ) {
                    if (stopping || restartRequested) return false
                    return recordPrematureExitBeforeReady(proc, log)
                }
                CoreRuntimeState.markCoreReady(CoreUrl.startUrl(port, csrf))
                CoreInstallRecovery.confirmReady(appContext.filesDir)
                val readyStatus = "core ready on 127.0.0.1:$port"
                Log.i(TAG, readyStatus)
                CoreLogWriter.writePreRedactedLine(log, readyStatus)
                return true
            }
        }
        return false
    }

    private fun recordPrematureExitBeforeReady(proc: Process, log: Writer?): Boolean {
        val code = ProcessUtils.exitCode(proc)
        val exitHint = PhantomProcessGuard.exitHint(code)
        if (code == PhantomProcessGuard.EXIT_CODE_SIGKILL) {
            PhantomProcessGuard.ensureDisabledAsync(appContext, forceRetry = true)
        }
        ProcessUtils.sleep(200)
        val lastLogs = getLastLinesFromLog(appContext.filesDir, 10)
        val err = "core process exited before it became ready (exit code $code)" +
            exitHint +
            if (lastLogs.isEmpty()) "" else "\n--- core.log tail ---\n$lastLogs"
        CoreRuntimeState.markCoreError(err, false)
        CoreLogWriter.writeLine(log, err)
        return false
    }

    private fun streamLog(proc: Process, log: Writer?) {
        try {
            BufferedReader(InputStreamReader(proc.inputStream, StandardCharsets.UTF_8)).use { reader ->
                while (true) {
                    val line = reader.readLine() ?: break
                    // Single-pass redaction: safeLine is shared across Logcat, ring buffer, and core.log
                    val safeLine = SensitiveDataRedactor.redactLine(line)
                    Log.d(TAG, safeLine)
                    logBuffer?.appendLine(safeLine)
                    CoreLogWriter.writePreRedactedLine(log, safeLine)
                    openUrlWatcher.handleStreamLine(line)
                    GoogleAccountManager.observeCoreLogLine(appContext, line)
                }
            }
        } catch (e: Exception) {
            Log.w(TAG, "log stream ended", e)
        }
    }

    /** Returns true if woken early by an intentional [restartRequested]. */
    private fun sleepInterruptible(ms: Long): Boolean {
        val end = System.currentTimeMillis() + ms
        while (!stopping) {
            if (restartRequested) {
                restartRequested = false
                // Clear any pending interrupt from restart() so next launch isn't immediately interrupted.
                Thread.interrupted()
                return true
            }
            val left = end - System.currentTimeMillis()
            if (left <= 0L) return false
            try {
                Thread.sleep(minOf(left, 250L))
            } catch (_: InterruptedException) {
                if (restartRequested && !stopping) {
                    restartRequested = false
                    return true
                }
                if (stopping) {
                    Thread.currentThread().interrupt()
                    return false
                }
            }
        }
        return false
    }

    companion object {
        private const val TAG = "CoreProcessSupervisor"
        internal const val READY_CONFIRM_ALIVE_DELAY_MS = 25L

        @JvmStatic
        internal fun confirmReadyProcessAlive(delayMs: Long, isStillAlive: () -> Boolean): Boolean {
            if (delayMs > 0L) {
                ProcessUtils.sleep(delayMs)
            }
            return isStillAlive()
        }

        private fun terminateProcessOnly(proc: Process?) {
            if (proc != null) {
                try {
                    proc.outputStream.close()
                } catch (_: Exception) {
                }
                try {
                    proc.destroy()
                } catch (_: Exception) {
                }
                ProcessUtils.destroyForciblyCompat(proc)
            }
        }

        private fun destroy(proc: Process?) {
            terminateProcessOnly(proc)
            CoreLauncher.killOrphanCoreProcesses()
        }

        private const val TAIL_READ_BYTES = 32 * 1024L

        internal fun getLastLinesFromLog(filesDir: File, maxLines: Int): String {
            val logFile = File(filesDir, "logs/core.log")
            if (!logFile.isFile) return ""
            val lines = ArrayDeque<String>(maxLines + 1)
            try {
                FileInputStream(logFile).use { fis ->
                    val len = logFile.length()
                    val skip = maxOf(0L, len - TAIL_READ_BYTES)
                    if (skip > 0L) {
                        try {
                            fis.channel.position(skip)
                        } catch (_: Throwable) {
                            fis.skip(skip)
                        }
                    }
                    BufferedReader(
                        InputStreamReader(fis, StandardCharsets.UTF_8)
                    ).use { br ->
                        if (skip > 0L) {
                            br.readLine()
                        }
                        while (true) {
                            val l = br.readLine() ?: break
                            if (lines.size >= maxLines) {
                                lines.pollFirst()
                            }
                            lines.addLast(l)
                        }
                    }
                }
            } catch (_: Exception) {
            }
            if (lines.isEmpty()) return ""
            val sb = StringBuilder()
            var first = true
            for (line in lines) {
                if (!first) sb.append('\n')
                sb.append(SensitiveDataRedactor.redactLine(line))
                first = false
            }
            return sb.toString()
        }
    }
}
