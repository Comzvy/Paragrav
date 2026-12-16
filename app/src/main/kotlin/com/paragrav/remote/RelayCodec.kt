package com.paragrav.remote

import java.io.BufferedReader
import java.io.IOException
import java.io.InputStream
import java.io.InputStreamReader
import java.nio.charset.StandardCharsets
import java.security.SecureRandom
import java.util.Locale
import java.util.concurrent.ThreadFactory
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-Kotlin codec utilities for Remote Desktop Cloud Relay traffic:
 * Base64 (API-level independent), SSE & incremental JSON-array stream parsing,
 * Google API / ConnectRPC error code mapping, and shared fast hex/random helpers.
 */
object RelayCodec {

    private val B64_ENC: CharArray =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray()
    private val B64_DEC: IntArray = IntArray(128) { -1 }.apply {
        for (i in B64_ENC.indices) {
            this[B64_ENC[i].code] = i
        }
        this['-'.code] = 62 // URL-safe tolerance
        this['_'.code] = 63
    }

    private val HEX_LOWER: CharArray = "0123456789abcdef".toCharArray()
    private val HEX_UPPER: CharArray = "0123456789ABCDEF".toCharArray()

    internal val SECURE_RANDOM: SecureRandom = SecureRandom()

    fun interface ChunkHandler {
        @Throws(IOException::class)
        fun onJsonObject(json: String)
    }

    @JvmStatic
    fun base64Encode(data: ByteArray?): String {
        if (data == null || data.isEmpty()) {
            return ""
        }
        val len = data.size
        val out = CharArray(((len + 2) / 3) * 4)
        var i = 0
        var o = 0
        while (i < len) {
            val b0 = data[i++].toInt() and 0xFF
            val has1 = i < len
            val b1 = if (has1) (data[i++].toInt() and 0xFF) else 0
            val has2 = i < len
            val b2 = if (has2) (data[i++].toInt() and 0xFF) else 0

            out[o++] = B64_ENC[b0 ushr 2]
            out[o++] = B64_ENC[((b0 and 0x03) shl 4) or (b1 ushr 4)]
            out[o++] = if (has1) B64_ENC[((b1 and 0x0F) shl 2) or (b2 ushr 6)] else '='
            out[o++] = if (has2) B64_ENC[b2 and 0x3F] else '='
        }
        return String(out, 0, o)
    }

    @JvmStatic
    fun base64Decode(input: String?): ByteArray {
        if (input.isNullOrEmpty()) {
            return ByteArray(0)
        }
        val maxBytes = (input.length * 3) / 4 + 3
        val out = ByteArray(maxBytes)
        var outPos = 0
        var acc = 0
        var bits = 0
        for (i in 0 until input.length) {
            val c = input[i]
            if (c == '=') {
                break
            }
            val code = c.code
            if (code >= 128) {
                continue
            }
            val v = B64_DEC[code]
            if (v < 0) {
                continue
            }
            acc = (acc shl 6) or v
            bits += 6
            if (bits >= 8) {
                bits -= 8
                out[outPos++] = ((acc ushr bits) and 0xFF).toByte()
            }
        }
        return if (outPos == out.size) out else out.copyOf(outPos)
    }

    /**
     * Parses Server-Sent Events (text/event-stream) where each event carries
     * one or more "data:" lines forming a JSON object, delimited by blank lines.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun parseSseStream(inStream: InputStream, handler: ChunkHandler) {
        val reader = BufferedReader(InputStreamReader(inStream, StandardCharsets.UTF_8), 8192)
        val dataBuf = StringBuilder()
        var line: String?
        while (reader.readLine().also { line = it } != null) {
            val cur = line!!
            if (cur.isEmpty()) {
                if (dataBuf.isNotEmpty()) {
                    val payload = dataBuf.toString().trim()
                    dataBuf.setLength(0)
                    if (payload.isNotEmpty() && "[DONE]" != payload) {
                        handler.onJsonObject(payload)
                    }
                }
                continue
            }
            if (cur.startsWith(":")) {
                continue // SSE comment / keepalive
            }
            if (cur.startsWith("data:")) {
                var part = cur.substring(5)
                if (part.startsWith(" ")) {
                    part = part.substring(1)
                }
                if (dataBuf.isNotEmpty()) {
                    dataBuf.append('\n')
                }
                dataBuf.append(part)
            }
        }
        if (dataBuf.isNotEmpty()) {
            val payload = dataBuf.toString().trim()
            if (payload.isNotEmpty() && "[DONE]" != payload) {
                handler.onJsonObject(payload)
            }
        }
    }

    /**
     * Incrementally extracts top-level JSON objects from a chunked JSON array
     * stream (e.g. `[{...}, {...}]`) or newline-delimited JSON objects, emitting
     * each object immediately upon its closing brace without buffering the stream.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun parseJsonArrayStream(inStream: InputStream, handler: ChunkHandler) {
        val reader = BufferedReader(InputStreamReader(inStream, StandardCharsets.UTF_8), 8192)
        val buf = CharArray(8192)
        val obj = StringBuilder()
        var depth = 0
        var inString = false
        var escaped = false
        var n: Int
        while (reader.read(buf, 0, buf.size).also { n = it } != -1) {
            for (i in 0 until n) {
                val c = buf[i]
                if (depth == 0) {
                    if (c == '{') {
                        depth = 1
                        obj.setLength(0)
                        obj.append(c)
                        inString = false
                        escaped = false
                    }
                    continue
                }
                obj.append(c)
                if (inString) {
                    if (escaped) {
                        escaped = false
                    } else if (c == '\\') {
                        escaped = true
                    } else if (c == '"') {
                        inString = false
                    }
                } else {
                    if (c == '"') {
                        inString = true
                    } else if (c == '{') {
                        depth++
                    } else if (c == '}') {
                        depth--
                        if (depth == 0) {
                            handler.onJsonObject(obj.toString())
                            obj.setLength(0)
                        }
                    }
                }
            }
        }
    }

    /** Maps Google canonical RPC status string or HTTP status to gRPC code 1..16. */
    @JvmStatic
    fun mapGoogleStatusToCanonical(statusName: String?, httpStatus: Int): Int {
        if (statusName != null && statusName.trim().isNotEmpty()) {
            when (statusName.trim().uppercase(Locale.US)) {
                "CANCELLED", "CANCELED" -> return 1
                "UNKNOWN" -> return 2
                "INVALID_ARGUMENT" -> return 3
                "DEADLINE_EXCEEDED" -> return 4
                "NOT_FOUND" -> return 5
                "ALREADY_EXISTS" -> return 6
                "PERMISSION_DENIED" -> return 7
                "RESOURCE_EXHAUSTED" -> return 8
                "FAILED_PRECONDITION" -> return 9
                "ABORTED" -> return 10
                "OUT_OF_RANGE" -> return 11
                "UNIMPLEMENTED" -> return 12
                "INTERNAL" -> return 13
                "UNAVAILABLE" -> return 14
                "DATA_LOSS" -> return 15
                "UNAUTHENTICATED" -> return 16
            }
        }
        return mapHttpStatusToCanonical(httpStatus)
    }

    /** Maps ConnectRPC JSON error code string (snake_case) to gRPC code 1..16, or 0 if unknown. */
    @JvmStatic
    fun mapConnectCodeToCanonical(connectCode: String?): Int {
        if (connectCode == null || connectCode.trim().isEmpty()) {
            return 0
        }
        return when (connectCode.trim().lowercase(Locale.US)) {
            "canceled", "cancelled" -> 1
            "unknown" -> 2
            "invalid_argument" -> 3
            "deadline_exceeded" -> 4
            "not_found" -> 5
            "already_exists" -> 6
            "permission_denied" -> 7
            "resource_exhausted" -> 8
            "failed_precondition" -> 9
            "aborted" -> 10
            "out_of_range" -> 11
            "unimplemented" -> 12
            "internal" -> 13
            "unavailable" -> 14
            "data_loss" -> 15
            "unauthenticated" -> 16
            else -> 0
        }
    }

    @JvmStatic
    fun mapHttpStatusToCanonical(httpStatus: Int): Int = when (httpStatus) {
        400 -> 3  // INVALID_ARGUMENT
        401 -> 16 // UNAUTHENTICATED
        403 -> 7  // PERMISSION_DENIED
        404 -> 5  // NOT_FOUND
        408 -> 4  // DEADLINE_EXCEEDED
        409 -> 10 // ABORTED
        429 -> 8  // RESOURCE_EXHAUSTED
        499 -> 1  // CANCELLED
        501 -> 12 // UNIMPLEMENTED
        502, 503 -> 14 // UNAVAILABLE
        504 -> 4  // DEADLINE_EXCEEDED
        else -> if (httpStatus >= 500) 13 else 2
    }

    /**
     * Checks proxy response headers for an embedded non-2xx upstream status code
     * (e.g. x-http-status, x-proxy-status, :status, status). Returns null if 2xx or absent.
     */
    @JvmStatic
    fun extractUpstreamErrorStatus(headers: Map<String, String>?): String? {
        if (headers.isNullOrEmpty()) {
            return null
        }
        for ((key, value) in headers) {
            val k = key.lowercase(Locale.US)
            if (k == "x-http-status" || k == "x-proxy-status"
                || k == "x-upstream-status" || k == ":status" || k == "status"
            ) {
                val v = value.trim()
                try {
                    val code = v.toInt()
                    if (code < 200 || code >= 300) {
                        return v
                    }
                } catch (_: NumberFormatException) {
                }
            }
        }
        return null
    }

    internal fun bytesToHex(bytes: ByteArray): String {
        val chars = CharArray(bytes.size * 2)
        var j = 0
        for (b in bytes) {
            val v = b.toInt() and 0xFF
            chars[j++] = HEX_LOWER[v ushr 4]
            chars[j++] = HEX_LOWER[v and 0x0F]
        }
        return String(chars)
    }

    internal fun randomHex(byteCount: Int): String {
        val bytes = ByteArray(byteCount)
        SECURE_RANDOM.nextBytes(bytes)
        return bytesToHex(bytes)
    }

    internal fun appendHexUpperByte(sb: StringBuilder, value: Int) {
        val v = value and 0xFF
        sb.append(HEX_UPPER[v ushr 4])
        sb.append(HEX_UPPER[v and 0x0F])
    }

    internal fun appendHexLower4(sb: StringBuilder, value: Int) {
        sb.append(HEX_LOWER[(value ushr 12) and 0x0F])
        sb.append(HEX_LOWER[(value ushr 8) and 0x0F])
        sb.append(HEX_LOWER[(value ushr 4) and 0x0F])
        sb.append(HEX_LOWER[value and 0x0F])
    }

    internal fun namedDaemonFactory(prefix: String): ThreadFactory {
        val seq = AtomicInteger(0)
        return ThreadFactory { r ->
            Thread(r, "$prefix-${seq.incrementAndGet()}").apply {
                isDaemon = true
            }
        }
    }
}
