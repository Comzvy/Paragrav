package com.paragrav.ui.splash

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.widget.Toast
import com.paragrav.bridge.AndroidBridge
import com.paragrav.core.CoreRuntimeState
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.util.SensitiveDataRedactor
import java.io.BufferedReader
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.InputStreamReader
import java.io.OutputStreamWriter
import java.nio.charset.StandardCharsets
import java.text.SimpleDateFormat
import java.util.Arrays
import java.util.Date
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/** Collects diagnostics and core logs for user export and debugging. */
object LogExporter {

    private const val MAX_LOG_BYTES = 300_000
    // Keep Intent.EXTRA_TEXT safely below Android Binder's 1 MiB transaction limit (~128 KiB UTF-16).
    internal const val MAX_SHARE_EXTRA_TEXT_CHARS = 64_000

    @Volatile
    private var mainHandler: Handler? = null

    private val workerSeq = AtomicInteger(1)

    /** Bounded shared daemon pool replacing ad-hoc per-export Thread spawns. */
    private val exportExecutor: ExecutorService = ThreadPoolExecutor(
        2,
        2,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(16),
        ThreadFactory { r ->
            Thread(r, "AgyLogExport-${workerSeq.getAndIncrement()}").apply {
                isDaemon = true
            }
        },
        ThreadPoolExecutor.AbortPolicy(),
    ).apply { allowCoreThreadTimeOut(true) }

    private fun mainHandler(): Handler {
        var h = mainHandler
        if (h == null) {
            synchronized(LogExporter::class.java) {
                h = mainHandler
                if (h == null) {
                    h = Handler(Looper.getMainLooper())
                    mainHandler = h
                }
            }
        }
        return h!!
    }

    @JvmStatic
    fun collectDiagnostics(context: Context?): String {
        val sb = StringBuilder()
        sb.append("=== Paragrav Diagnostics ===\n")
        sb.append("Timestamp: ")
            .append(SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US).format(Date()))
            .append('\n')
        var verName = RuntimeConfig.APP_VERSION_NAME
        var verCode = RuntimeConfig.APP_VERSION_CODE.toLong()
        if (context != null) {
            try {
                @Suppress("DEPRECATION")
                val pi = context.packageManager.getPackageInfo(context.packageName, 0)
                if (pi.versionName != null) {
                    verName = pi.versionName
                }
                @Suppress("DEPRECATION")
                verCode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                    pi.longVersionCode
                } else {
                    pi.versionCode.toLong()
                }
            } catch (_: Exception) {
            }
        }
        sb.append("App Version: ").append(verName).append(" (versionCode ").append(verCode).append(")\n")
        sb.append("Device: ").append(Build.MANUFACTURER).append(' ').append(Build.MODEL)
            .append(" (").append(Build.DEVICE).append(")\n")
        sb.append("Android OS: ").append(Build.VERSION.RELEASE)
            .append(" (API ").append(Build.VERSION.SDK_INT).append(")\n")
        sb.append("Supported ABIs: ").append(Arrays.toString(Build.SUPPORTED_ABIS)).append('\n')
        val lastError = CoreRuntimeState.lastError
        sb.append("Last Error: ").append(
            if (lastError != null) SensitiveDataRedactor.redactLine(lastError) else "none",
        ).append('\n')
        val serverUrl = CoreRuntimeState.serverUrl
        sb.append("Server URL: ").append(
            if (serverUrl != null) SensitiveDataRedactor.safeUrl(serverUrl) else "none",
        ).append('\n')
        if (context != null) {
            try {
                val activeEngine = com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(context)
                val ocVer = com.paragrav.engine.opencode.OpenCodePrefs.getInstalledVersion(context)
                val ocKind = com.paragrav.engine.opencode.OpenCodePrefs.getInstalledElfKind(context)
                val ocInstalled = com.paragrav.engine.opencode.OpenCodeInstaller.isBinaryInstalled(context)
                sb.append("Active Engine: ").append(activeEngine)
                if (ocInstalled || ocVer.isNotEmpty() || ocKind.isNotEmpty()) {
                    sb.append(" (opencode installed=").append(ocInstalled)
                    if (ocVer.isNotEmpty()) sb.append(" version=").append(ocVer)
                    if (ocKind.isNotEmpty()) sb.append(" kind=").append(ocKind)
                    sb.append(')')
                }
                sb.append('\n')
            } catch (_: Throwable) {
            }
        }
        sb.append("\n=== Core Log (files/logs/core.log) ===\n")

        if (context == null) {
            sb.append("(context is null; cannot locate log file)\n")
            return sb.toString()
        }

        val logFile = File(context.filesDir, "logs/core.log")
        appendRedactedLogFile(sb, logFile, "logs/core.log", MAX_LOG_BYTES)

        val ocLogFile = File(context.filesDir, "logs/opencode.log")
        if (ocLogFile.exists() && ocLogFile.length() > 0L) {
            sb.append("\n=== OpenCode Log (files/logs/opencode.log) ===\n")
            appendRedactedLogFile(sb, ocLogFile, "logs/opencode.log", MAX_LOG_BYTES / 2)
        }
        return sb.toString()
    }

    private fun appendRedactedLogFile(sb: StringBuilder, logFile: File, label: String, maxBytes: Int) {
        if (!logFile.exists() || logFile.length() == 0L) {
            sb.append("(").append(label).append(" is empty or does not exist)\n")
            return
        }
        try {
            val len = logFile.length()
            val skipBytes = maxOf(0L, len - maxBytes)
            FileInputStream(logFile).use { fis ->
                if (skipBytes > 0L) {
                    var skipped = 0L
                    try {
                        fis.channel.position(skipBytes)
                        skipped = skipBytes
                    } catch (_: Throwable) {
                        while (skipped < skipBytes) {
                            val step = fis.skip(skipBytes - skipped)
                            if (step <= 0L) break
                            skipped += step
                        }
                    }
                    sb.append("... [truncated ").append(skipped)
                        .append(" bytes; showing last ").append(maxOf(0L, len - skipped))
                        .append(" bytes of ").append(len).append(" total] ...\n")
                }
                BufferedReader(InputStreamReader(fis, StandardCharsets.UTF_8)).use { reader ->
                    if (skipBytes > 0L) {
                        // Discard partial line / split UTF-8 codepoint after mid-file seek.
                        reader.readLine()
                    }
                    while (true) {
                        val line = reader.readLine() ?: break
                        sb.append(SensitiveDataRedactor.redactLine(line)).append('\n')
                    }
                }
            }
        } catch (e: Exception) {
            sb.append("Error reading ").append(label).append(": ").append(e.message).append('\n')
        }
    }

    @JvmStatic
    fun copyToClipboard(context: Context?) {
        if (context == null) {
            return
        }
        val appCtx = context.applicationContext ?: context
        try {
            exportExecutor.execute {
                try {
                    val report = collectDiagnostics(appCtx)
                    val bounded = if (report.length > AndroidBridge.MAX_CLIPBOARD_CHARS) {
                        report.substring(0, AndroidBridge.MAX_CLIPBOARD_CHARS)
                    } else {
                        report
                    }
                    mainHandler().post {
                        try {
                            val cm = appCtx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                            if (cm != null) {
                                val clip = ClipData.newPlainText("Paragrav Logs", bounded)
                                cm.setPrimaryClip(clip)
                                Toast.makeText(appCtx, "Logs copied to clipboard", Toast.LENGTH_SHORT).show()
                            }
                        } catch (e: Exception) {
                            Toast.makeText(appCtx, "Failed to copy logs: ${e.message}", Toast.LENGTH_SHORT).show()
                        }
                    }
                } catch (e: Exception) {
                    mainHandler().post {
                        Toast.makeText(appCtx, "Failed to copy logs: ${e.message}", Toast.LENGTH_SHORT).show()
                    }
                }
            }
        } catch (_: Exception) {
            mainHandler().post {
                Toast.makeText(appCtx, "Log export busy, please retry", Toast.LENGTH_SHORT).show()
            }
        }
    }

    @JvmStatic
    internal fun buildShareText(report: String, savedPath: String?): String {
        if (report.isBlank()) {
            return if (!savedPath.isNullOrEmpty()) {
                "Diagnostics saved to $savedPath"
            } else {
                "(No diagnostics available)"
            }
        }
        if (report.length <= MAX_SHARE_EXTRA_TEXT_CHARS) {
            return report
        }
        val header = if (!savedPath.isNullOrEmpty()) {
            "[Showing tail of diagnostics; full log saved to $savedPath]\n\n"
        } else {
            "[Showing tail of diagnostics]\n\n"
        }
        val tailBudget = maxOf(0, MAX_SHARE_EXTRA_TEXT_CHARS - header.length)
        val tailStart = maxOf(0, report.length - tailBudget)
        return header + report.substring(tailStart)
    }

    @JvmStatic
    fun saveAndShare(context: Context?) {
        if (context == null) {
            return
        }
        val appCtx = context.applicationContext ?: context
        try {
            exportExecutor.execute {
                try {
                    val report = collectDiagnostics(appCtx)
                    var savedFile: File? = null

                    @Suppress("DEPRECATION")
                    val downloadsDir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
                    if (downloadsDir != null && (downloadsDir.exists() || downloadsDir.mkdirs())) {
                        val target = File(downloadsDir, "paragrav-core.log")
                        try {
                            OutputStreamWriter(FileOutputStream(target), StandardCharsets.UTF_8).use { writer ->
                                writer.write(report)
                                savedFile = target
                            }
                        } catch (_: Exception) {
                        }
                    }

                    if (savedFile == null) {
                        @Suppress("DEPRECATION")
                        val direct = File(Environment.getExternalStorageDirectory(), "Download/paragrav-core.log")
                        try {
                            OutputStreamWriter(FileOutputStream(direct), StandardCharsets.UTF_8).use { writer ->
                                writer.write(report)
                                savedFile = direct
                            }
                        } catch (_: Exception) {
                        }
                    }

                    if (savedFile == null) {
                        val appExternal = appCtx.getExternalFilesDir(null)
                        if (appExternal != null && (appExternal.exists() || appExternal.mkdirs())) {
                            val target = File(appExternal, "paragrav-core.log")
                            try {
                                OutputStreamWriter(FileOutputStream(target), StandardCharsets.UTF_8).use { writer ->
                                    writer.write(report)
                                    savedFile = target
                                }
                            } catch (_: Exception) {
                            }
                        }
                    }

                    val finalSavedFile = savedFile
                    val shareText = buildShareText(report, finalSavedFile?.absolutePath)
                    mainHandler().post {
                        try {
                            if (finalSavedFile != null) {
                                Toast.makeText(
                                    appCtx,
                                    "Logs saved to ${finalSavedFile.absolutePath}",
                                    Toast.LENGTH_LONG,
                                ).show()
                            } else {
                                Toast.makeText(
                                    appCtx,
                                    "Could not write logs to Downloads",
                                    Toast.LENGTH_SHORT,
                                ).show()
                            }

                            val sendIntent = Intent(Intent.ACTION_SEND).apply {
                                type = "text/plain"
                                putExtra(Intent.EXTRA_SUBJECT, "Paragrav Logs")
                                putExtra(Intent.EXTRA_TEXT, shareText)
                                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            }
                            val chooser = Intent.createChooser(sendIntent, "Share logs")
                            chooser.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            appCtx.startActivity(chooser)
                        } catch (e: Exception) {
                            Toast.makeText(
                                appCtx,
                                "Failed to export logs: ${e.message}",
                                Toast.LENGTH_SHORT,
                            ).show()
                        }
                    }
                } catch (e: Exception) {
                    mainHandler().post {
                        Toast.makeText(
                            appCtx,
                            "Failed to export logs: ${e.message}",
                            Toast.LENGTH_SHORT,
                        ).show()
                    }
                }
            }
        } catch (_: Exception) {
            mainHandler().post {
                Toast.makeText(appCtx, "Log export busy, please retry", Toast.LENGTH_SHORT).show()
            }
        }
    }
}
