package com.paragrav.util

import com.paragrav.nativebridge.AgyNative
import java.io.File
import java.io.FileInputStream
import java.io.InputStream
import java.security.MessageDigest

/** SHA-256 of a file or stream, lower-case hex. */
object Sha256 {

    private val HEX_DIGITS = charArrayOf(
        '0', '1', '2', '3', '4', '5', '6', '7',
        '8', '9', 'a', 'b', 'c', 'd', 'e', 'f'
    )

    // API 24+ safe ThreadLocal initialization (ThreadLocal.withInitial requires API 26).
    private val digestBuffer = object : ThreadLocal<ByteArray>() {
        override fun initialValue(): ByteArray = ByteArray(64 * 1024)
    }

    @JvmStatic
    @Throws(Exception::class)
    fun of(file: File?): String {
        if (file == null) {
            throw IllegalArgumentException("file is null")
        }
        if (AgyNative.isAvailable()) {
            val nativeHex = AgyNative.nativeSha256File(file.absolutePath)
            if (nativeHex != null && nativeHex.length == 64) {
                return nativeHex
            }
        }
        val digest = MessageDigest.getInstance("SHA-256")
        val buffer = digestBuffer.get() ?: ByteArray(64 * 1024)
        FileInputStream(file).use { input ->
            while (true) {
                val read = input.read(buffer)
                if (read < 0) break
                if (read > 0) digest.update(buffer, 0, read)
            }
        }
        return toHex(digest.digest())
    }

    @JvmStatic
    @Throws(Exception::class)
    fun of(input: InputStream): String {
        val digest = MessageDigest.getInstance("SHA-256")
        val buffer = digestBuffer.get() ?: ByteArray(64 * 1024)
        while (true) {
            val read = input.read(buffer)
            if (read < 0) break
            if (read > 0) digest.update(buffer, 0, read)
        }
        return toHex(digest.digest())
    }

    private fun toHex(hash: ByteArray): String {
        val out = CharArray(hash.size * 2)
        for (i in hash.indices) {
            val b = hash[i].toInt() and 0xFF
            out[i * 2] = HEX_DIGITS[b ushr 4]
            out[i * 2 + 1] = HEX_DIGITS[b and 0x0F]
        }
        return String(out)
    }
}
