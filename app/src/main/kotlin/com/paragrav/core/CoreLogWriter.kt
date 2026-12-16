package com.paragrav.core

import android.util.Log
import com.paragrav.util.SensitiveDataRedactor
import java.io.BufferedWriter
import java.io.File
import java.io.FileOutputStream
import java.io.OutputStreamWriter
import java.io.Writer
import java.nio.charset.StandardCharsets

/** Appends core stdout to files/logs/core.log. */
object CoreLogWriter {

    private const val TAG = "CoreLogWriter"

    @JvmStatic
    fun open(filesDir: File): Writer? {
        return try {
            val dir = File(filesDir, "logs")
            dir.mkdirs()
            BufferedWriter(
                OutputStreamWriter(FileOutputStream(File(dir, "core.log"), false), StandardCharsets.UTF_8),
                8192
            )
        } catch (e: Exception) {
            Log.w(TAG, "cannot open core log", e)
            null
        }
    }

    @JvmStatic
    fun writeLine(log: Writer?, line: String?) {
        if (log == null || line == null) return
        writePreRedactedLine(log, SensitiveDataRedactor.redactLine(line))
    }

    /** Writes a line that has already passed through [SensitiveDataRedactor.redactLine]. */
    @JvmStatic
    internal fun writePreRedactedLine(log: Writer?, redactedLine: String?) {
        if (log == null || redactedLine == null) return
        try {
            log.write(redactedLine)
            log.write('\n'.code)
            log.flush()
        } catch (_: Exception) {
        }
    }

    @JvmStatic
    fun closeQuietly(writer: Writer?) {
        if (writer != null) {
            try {
                writer.close()
            } catch (_: Exception) {
            }
        }
    }
}
