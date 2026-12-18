package com.paragrav.util

import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.charset.Charset
import java.nio.charset.StandardCharsets

/** Generic stream/file plumbing shared across installers and runtime code. */
object IoUtil {

    // API 24+ safe ThreadLocal initialization (ThreadLocal.withInitial requires API 26).
    private val copyBuffer = object : ThreadLocal<ByteArray>() {
        override fun initialValue(): ByteArray = ByteArray(64 * 1024)
    }

    private val readBuffer = object : ThreadLocal<ByteArray>() {
        override fun initialValue(): ByteArray = ByteArray(8192)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun pipe(input: InputStream, out: OutputStream) {
        val buffer = copyBuffer.get() ?: ByteArray(64 * 1024)
        while (true) {
            val read = input.read(buffer)
            if (read < 0) break
            if (read > 0) out.write(buffer, 0, read)
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    fun readAllBytes(input: InputStream): ByteArray {
        val out = ByteArrayOutputStream()
        val buffer = readBuffer.get() ?: ByteArray(8192)
        while (true) {
            val read = input.read(buffer)
            if (read < 0) break
            if (read > 0) out.write(buffer, 0, read)
        }
        return out.toByteArray()
    }

    @JvmStatic
    @Throws(IOException::class)
    fun readAll(input: InputStream, charset: String): String {
        val cs = if (charset.equals("UTF-8", ignoreCase = true)) {
            StandardCharsets.UTF_8
        } else {
            Charset.forName(charset)
        }
        return String(readAllBytes(input), cs)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun readFully(input: InputStream, buf: ByteArray): Int {
        var off = 0
        while (off < buf.size) {
            val read = input.read(buf, off, buf.size - off)
            if (read < 0) {
                break
            }
            off += read
        }
        return off
    }

    @JvmStatic
    fun closeQuietly(closeable: Closeable?) {
        if (closeable != null) {
            try {
                closeable.close()
            } catch (_: Exception) {
            }
        }
    }

    @JvmStatic
    fun deleteQuietly(file: File?) {
        if (file != null && file.exists() && !file.delete()) {
            // best-effort cleanup
        }
    }
}
