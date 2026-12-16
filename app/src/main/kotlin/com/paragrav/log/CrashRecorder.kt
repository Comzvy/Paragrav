package com.paragrav.log

import android.content.Context
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.nio.charset.StandardCharsets

/**
 * Captures, formats, and persists crash telemetry and diagnostics reports.
 */
object CrashRecorder {

    private const val TAG = "CrashRecorder"

    @Volatile
    private var latestCrash: JSONObject? = null

    @JvmStatic
    @Synchronized
    fun recordCrash(
        context: Context,
        exitCode: Int,
        uptimeMs: Long,
        errorDescription: String?,
        logBuffer: LogRingBuffer?
    ): JSONObject {
        val report = JSONObject()
        try {
            val now = System.currentTimeMillis()
            report.put("timestamp", now)
            report.put("exit_code", exitCode)
            report.put("uptime_ms", uptimeMs)
            report.put("error", LogRedactor.redact(errorDescription))

            // Runtime metrics
            val rt = Runtime.getRuntime()
            val mem = JSONObject()
            mem.put("free_mb", rt.freeMemory() / (1024 * 1024))
            mem.put("total_mb", rt.totalMemory() / (1024 * 1024))
            mem.put("max_mb", rt.maxMemory() / (1024 * 1024))
            report.put("memory", mem)

            // Disk metrics
            val filesDir = context.filesDir
            val disk = JSONObject()
            disk.put("usable_mb", filesDir.usableSpace / (1024 * 1024))
            disk.put("total_mb", filesDir.totalSpace / (1024 * 1024))
            report.put("storage", disk)

            // Recent log tail
            if (logBuffer != null) {
                val recent = logBuffer.getRecent(50)
                val logArray = JSONArray()
                for (entry in recent) {
                    logArray.put(LogRedactor.redact(entry.text))
                }
                report.put("log_tail", logArray)
            }

            latestCrash = report
            persistReport(context, report, now)
        } catch (e: Exception) {
            Log.w(TAG, "failed to record crash: ${e.message}")
        }
        return report
    }

    @JvmStatic
    fun getLatestCrash(): JSONObject? = latestCrash

    private fun persistReport(context: Context, report: JSONObject, timestamp: Long) {
        try {
            val crashesDir = File(context.filesDir, "logs/crashes")
            if (!crashesDir.exists()) {
                crashesDir.mkdirs()
            }
            val crashFile = File(crashesDir, "crash_$timestamp.json")
            FileOutputStream(crashFile).use { fos ->
                fos.write(report.toString(2).toByteArray(StandardCharsets.UTF_8))
            }
            Log.i(TAG, "Crash report persisted: ${crashFile.absolutePath}")
        } catch (e: Exception) {
            Log.w(TAG, "failed to persist crash report: ${e.message}")
        }
    }
}
