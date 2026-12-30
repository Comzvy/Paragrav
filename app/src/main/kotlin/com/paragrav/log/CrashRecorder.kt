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
    private const val MAX_CRASH_FILES = 20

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
    fun getLatestCrash(): JSONObject? = latestCrash?.let {
        try {
            JSONObject(it.toString())
        } catch (_: Exception) {
            null
        }
    }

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
            pruneOldCrashFiles(crashesDir)
            Log.i(TAG, "Crash report persisted: ${crashFile.absolutePath}")
        } catch (e: Exception) {
            Log.w(TAG, "failed to persist crash report: ${e.message}")
        }
    }

    private fun pruneOldCrashFiles(crashesDir: File) {
        try {
            val files = crashesDir.listFiles { f ->
                f.isFile && f.name.startsWith("crash_") && f.name.endsWith(".json")
            } ?: return
            if (files.size <= MAX_CRASH_FILES) return
            files.sortWith { a, b ->
                val cmp = b.lastModified().compareTo(a.lastModified())
                if (cmp != 0) cmp else b.name.compareTo(a.name)
            }
            for (i in MAX_CRASH_FILES until files.size) {
                try {
                    files[i].delete()
                } catch (_: Exception) {
                }
            }
        } catch (_: Exception) {
        }
    }
}
