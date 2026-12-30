package com.paragrav.core

import android.util.Log
import com.paragrav.util.SensitiveDataRedactor
import java.io.BufferedWriter
import java.io.File
import java.io.FileOutputStream
import java.io.OutputStreamWriter
import java.io.Writer
import java.nio.charset.StandardCharsets

/** Appends core stdout to files/logs/core.log with size rotation and batched flushing. */
object CoreLogWriter {

    private const val TAG = "CoreLogWriter"
    internal const val MAX_LOG_BYTES = 5L * 1024L * 1024L
    private const val FLUSH_INTERVAL_MS = 250L
    private const val FLUSH_LINE_INTERVAL = 32

    private class BoundedRotatingLogWriter(
        private val file: File,
        private val maxBytes: Long
    ) : Writer() {
        private var delegate: BufferedWriter = openDelegate(file)
        private var bytesWritten: Long = 0L
        private var linesSinceFlush: Int = 0
        private var lastFlushMs: Long = System.currentTimeMillis()
        private var closed: Boolean = false

        private fun openDelegate(target: File): BufferedWriter =
            BufferedWriter(
                OutputStreamWriter(FileOutputStream(target, false), StandardCharsets.UTF_8),
                8192
            )

        private fun rotateFileToBackup(target: File) {
            if (!target.isFile || target.length() <= 0L) return
            val rotated = File(target.parentFile, "${target.name}.1")
            try {
                if (rotated.exists()) rotated.delete()
                target.renameTo(rotated)
            } catch (_: Exception) {
            }
        }

        private fun rotateIfNeeded(incomingChars: Int) {
            // Conservative 3x worst-case UTF-8 byte check avoids allocating a UTF-8 byte array per line.
            if (bytesWritten > 0L && bytesWritten + incomingChars.toLong() * 3L > maxBytes) {
                try {
                    delegate.flush()
                } catch (_: Exception) {
                }
                try {
                    delegate.close()
                } catch (_: Exception) {
                }
                rotateFileToBackup(file)
                delegate = openDelegate(file)
                bytesWritten = 0L
                linesSinceFlush = 0
                lastFlushMs = System.currentTimeMillis()
            }
        }

        @Synchronized
        override fun write(cbuf: CharArray, off: Int, len: Int) {
            if (closed || len <= 0) return
            rotateIfNeeded(len)
            delegate.write(cbuf, off, len)
            bytesWritten += len.toLong()
        }

        @Synchronized
        fun writeLineAndMaybeFlush(line: String) {
            if (closed) return
            rotateIfNeeded(line.length + 1)
            delegate.write(line)
            delegate.write('\n'.code)
            bytesWritten += (line.length + 1).toLong()
            linesSinceFlush++
            val now = System.currentTimeMillis()
            val urgent = line.contains("ERROR", ignoreCase = true) ||
                line.contains("FATAL", ignoreCase = true) ||
                line.contains("panic", ignoreCase = true)
            if (urgent || linesSinceFlush >= FLUSH_LINE_INTERVAL || (now - lastFlushMs) >= FLUSH_INTERVAL_MS) {
                delegate.flush()
                linesSinceFlush = 0
                lastFlushMs = now
            }
        }

        @Synchronized
        override fun flush() {
            if (closed) return
            delegate.flush()
            linesSinceFlush = 0
            lastFlushMs = System.currentTimeMillis()
        }

        @Synchronized
        override fun close() {
            if (closed) return
            closed = true
            try {
                delegate.flush()
            } catch (_: Exception) {
            }
            delegate.close()
        }
    }

    @JvmStatic
    fun open(filesDir: File): Writer? {
        return try {
            val dir = File(filesDir, "logs")
            dir.mkdirs()
            val logFile = File(dir, "core.log")
            if (logFile.isFile && logFile.length() > 0L) {
                val rotated = File(dir, "${logFile.name}.1")
                try {
                    if (rotated.exists()) rotated.delete()
                    logFile.renameTo(rotated)
                } catch (_: Exception) {
                }
            }
            BoundedRotatingLogWriter(logFile, MAX_LOG_BYTES)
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
            if (log is BoundedRotatingLogWriter) {
                log.writeLineAndMaybeFlush(redactedLine)
            } else {
                log.write(redactedLine)
                log.write('\n'.code)
                log.flush()
            }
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
