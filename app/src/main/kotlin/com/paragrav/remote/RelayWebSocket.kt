package com.paragrav.remote

import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.NoSuchAlgorithmException
import java.util.concurrent.ThreadLocalRandom

/**
 * Pure-Kotlin RFC 6455 WebSocket server handshake & framing helper.
 * Zero external dependencies; handles masked/unmasked frames, 7/16/64-bit
 * payload lengths, fragmented continuation frames, PING/PONG/CLOSE control frames,
 * and zero-duplication chunked masking.
 */
object RelayWebSocket {

    private const val WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
    private const val MAX_FRAME_BYTES = 32 * 1024 * 1024 // 32 MB safety cap
    private const val MASK_CHUNK_BYTES = 16 * 1024

    const val OP_CONT: Int = 0x0
    const val OP_TEXT: Int = 0x1
    const val OP_BINARY: Int = 0x2
    const val OP_CLOSE: Int = 0x8
    const val OP_PING: Int = 0x9
    const val OP_PONG: Int = 0xA

    class Frame(
        @JvmField val opcode: Int,
        payload: ByteArray?,
    ) {
        @JvmField
        val payload: ByteArray = payload ?: ByteArray(0)

        fun text(): String = String(payload, StandardCharsets.UTF_8)
    }

    @JvmStatic
    fun computeAcceptKey(secWebSocketKey: String): String {
        return try {
            val sha1 = MessageDigest.getInstance("SHA-1")
            val digest = sha1.digest((secWebSocketKey.trim() + WS_GUID).toByteArray(StandardCharsets.US_ASCII))
            RelayCodec.base64Encode(digest)
        } catch (e: NoSuchAlgorithmException) {
            throw IllegalStateException("SHA-1 unavailable", e)
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    fun performServerHandshake(out: OutputStream, headers: Map<String, String>?): Boolean {
        if (headers == null) {
            return false
        }
        var key: String? = null
        for ((k, v) in headers) {
            if ("sec-websocket-key".equals(k, ignoreCase = true)) {
                key = v
                break
            }
        }
        if (key == null || key.trim().isEmpty()) {
            return false
        }
        val accept = computeAcceptKey(key)
        val resp = "HTTP/1.1 101 Switching Protocols\r\n" +
            "Upgrade: websocket\r\n" +
            "Connection: Upgrade\r\n" +
            "Sec-WebSocket-Accept: $accept\r\n\r\n"
        out.write(resp.toByteArray(StandardCharsets.US_ASCII))
        out.flush()
        return true
    }

    /**
     * Stateful per-connection RFC 6455 frame reader that preserves fragmented message
     * assembly state across interleaved control frames (PING/PONG/CLOSE) per RFC 6455 §5.4.
     */
    class FrameReader(private val inStream: InputStream) {
        private var assembledOpcode: Int = -1
        private var assembled: ByteArrayOutputStream? = null
        private val hdr = ByteArray(2)
        private val ext = ByteArray(12)

        @Throws(IOException::class)
        fun readFrame(): Frame? {
            while (true) {
                val first = inStream.read()
                if (first < 0) {
                    return null
                }
                hdr[0] = first.toByte()
                val second = inStream.read()
                if (second < 0) {
                    throw EOFException("Unexpected EOF in WebSocket frame header")
                }
                hdr[1] = second.toByte()

                val b0 = hdr[0].toInt() and 0xFF
                val b1 = hdr[1].toInt() and 0xFF
                val fin = (b0 and 0x80) != 0
                val rsv = b0 and 0x70
                val opcode = b0 and 0x0F
                val masked = (b1 and 0x80) != 0
                var len = (b1 and 0x7F).toLong()

                if (rsv != 0) {
                    throw IOException("Unsupported non-zero WebSocket RSV bits: $rsv")
                }
                val isControlFrame = (opcode and 0x08) != 0
                if (isControlFrame && (!fin || len > 125L)) {
                    throw IOException("Invalid WebSocket control frame (fin=$fin, len=$len)")
                }

                val extLenBytes = when (len) {
                    126L -> 2
                    127L -> 8
                    else -> 0
                }
                val maskBytes = if (masked) 4 else 0
                val totalExt = extLenBytes + maskBytes
                if (totalExt > 0) {
                    readFully(inStream, ext, 0, totalExt)
                }

                if (extLenBytes == 2) {
                    len = ((ext[0].toLong() and 0xFFL) shl 8) or (ext[1].toLong() and 0xFFL)
                } else if (extLenBytes == 8) {
                    len = 0L
                    for (i in 0 until 8) {
                        len = (len shl 8) or (ext[i].toLong() and 0xFFL)
                    }
                }

                if (len < 0L || len > MAX_FRAME_BYTES) {
                    throw IOException("WebSocket frame too large: $len")
                }

                // Read payload incrementally in 16 KiB chunks instead of upfront ByteArray(payloadLen)
                // so a malicious header claiming 32 MiB on an idle/EOF socket cannot trigger OOM.
                val payloadLen = len.toInt()
                val payload = if (payloadLen == 0) {
                    ByteArray(0)
                } else if (payloadLen <= 64 * 1024) {
                    val small = ByteArray(payloadLen)
                    readFully(inStream, small, 0, payloadLen)
                    small
                } else {
                    val baos = ByteArrayOutputStream(64 * 1024)
                    val chunkBuf = ByteArray(16 * 1024)
                    var remaining = payloadLen
                    while (remaining > 0) {
                        val toRead = minOf(chunkBuf.size, remaining)
                        readFully(inStream, chunkBuf, 0, toRead)
                        baos.write(chunkBuf, 0, toRead)
                        remaining -= toRead
                    }
                    baos.toByteArray()
                }
                if (payloadLen > 0 && masked) {
                    val m0 = ext[extLenBytes]
                    val m1 = ext[extLenBytes + 1]
                    val m2 = ext[extLenBytes + 2]
                    val m3 = ext[extLenBytes + 3]
                    var i = 0
                    val limit4 = payloadLen and 3.inv()
                    while (i < limit4) {
                        payload[i] = (payload[i].toInt() xor m0.toInt()).toByte()
                        payload[i + 1] = (payload[i + 1].toInt() xor m1.toInt()).toByte()
                        payload[i + 2] = (payload[i + 2].toInt() xor m2.toInt()).toByte()
                        payload[i + 3] = (payload[i + 3].toInt() xor m3.toInt()).toByte()
                        i += 4
                    }
                    while (i < payloadLen) {
                        payload[i] = (payload[i].toInt() xor ext[extLenBytes + (i and 3)].toInt()).toByte()
                        i++
                    }
                }

                // Control frames (CLOSE/PING/PONG) may arrive mid-fragmentation; return directly
                // while retaining any in-progress fragmented message state in this reader.
                if (isControlFrame) {
                    return Frame(opcode, payload)
                }

                if (opcode != OP_CONT) {
                    if (assembled != null) {
                        throw IOException("Unexpected new WebSocket data frame during fragmentation")
                    }
                    if (fin) {
                        return Frame(opcode, payload)
                    }
                    assembledOpcode = opcode
                    assembled = ByteArrayOutputStream(payload.size).also { it.write(payload) }
                } else {
                    val acc = assembled ?: throw IOException("Unexpected WebSocket continuation frame")
                    if (acc.size() + payload.size > MAX_FRAME_BYTES) {
                        assembled = null
                        assembledOpcode = -1
                        throw IOException("Assembled WebSocket message exceeds limit")
                    }
                    acc.write(payload)
                    if (fin) {
                        val resultOpcode = assembledOpcode
                        val bytes = acc.toByteArray()
                        assembled = null
                        assembledOpcode = -1
                        return Frame(resultOpcode, bytes)
                    }
                }
            }
        }
    }

    /**
     * Reads one complete logical WebSocket message (reassembling fragmented
     * continuation frames). Returns null on clean EOF.
     *
     * For long-lived connections that may interleave control frames (PING/PONG)
     * mid-fragmentation, prefer [FrameReader].
     */
    @JvmStatic
    @Throws(IOException::class)
    fun readFrame(inStream: InputStream): Frame? = FrameReader(inStream).readFrame()

    @JvmStatic
    @Throws(IOException::class)
    fun writeTextFrame(out: OutputStream, text: String?) {
        val bytes = text?.toByteArray(StandardCharsets.UTF_8) ?: ByteArray(0)
        writeServerFrame(out, OP_TEXT, bytes)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writeBinaryFrame(out: OutputStream, payload: ByteArray?) {
        writeServerFrame(out, OP_BINARY, payload ?: ByteArray(0))
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writePingFrame(out: OutputStream, payload: ByteArray?) {
        writeServerFrame(out, OP_PING, payload ?: ByteArray(0))
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writePongFrame(out: OutputStream, payload: ByteArray?) {
        writeServerFrame(out, OP_PONG, payload ?: ByteArray(0))
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writeCloseFrame(out: OutputStream, code: Int, reason: String?) {
        val reasonBytes = reason?.toByteArray(StandardCharsets.UTF_8) ?: ByteArray(0)
        val payload = ByteArray(2 + reasonBytes.size)
        payload[0] = ((code ushr 8) and 0xFF).toByte()
        payload[1] = (code and 0xFF).toByte()
        System.arraycopy(reasonBytes, 0, payload, 2, reasonBytes.size)
        writeServerFrame(out, OP_CLOSE, payload)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writeMaskedTextFrame(out: OutputStream, text: String?) {
        val bytes = text?.toByteArray(StandardCharsets.UTF_8) ?: ByteArray(0)
        writeMaskedFrame(out, OP_TEXT, bytes)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun writeMaskedFrame(out: OutputStream, opcode: Int, payload: ByteArray?) {
        writeFrame(out, opcode, payload ?: ByteArray(0), true)
    }

    @Throws(IOException::class)
    private fun writeServerFrame(out: OutputStream, opcode: Int, payload: ByteArray?) {
        writeFrame(out, opcode, payload ?: ByteArray(0), false)
    }

    /**
     * Writes a single RFC 6455 frame using a stack 14-byte header buffer and a bounded
     * 16 KiB chunked masking buffer (zero full-payload duplication).
     */
    @Throws(IOException::class)
    private fun writeFrame(out: OutputStream, opcode: Int, payload: ByteArray, mask: Boolean) {
        val len = payload.size
        val maskBit = if (mask) 0x80 else 0
        val header = ByteArray(14)
        var hdrLen = 0
        header[hdrLen++] = (0x80 or (opcode and 0x0F)).toByte()
        if (len <= 125) {
            header[hdrLen++] = (maskBit or len).toByte()
        } else if (len <= 65535) {
            header[hdrLen++] = (maskBit or 126).toByte()
            header[hdrLen++] = ((len ushr 8) and 0xFF).toByte()
            header[hdrLen++] = (len and 0xFF).toByte()
        } else {
            header[hdrLen++] = (maskBit or 127).toByte()
            val l = len.toLong() and 0xFFFFFFFFL
            var shift = 56
            while (shift >= 0) {
                header[hdrLen++] = ((l ushr shift) and 0xFFL).toByte()
                shift -= 8
            }
        }

        if (mask) {
            val maskKey = ByteArray(4)
            ThreadLocalRandom.current().nextBytes(maskKey)
            header[hdrLen++] = maskKey[0]
            header[hdrLen++] = maskKey[1]
            header[hdrLen++] = maskKey[2]
            header[hdrLen++] = maskKey[3]
            out.write(header, 0, hdrLen)
            if (len > 0) {
                val chunkBuf = ByteArray(minOf(len, MASK_CHUNK_BYTES))
                var offset = 0
                while (offset < len) {
                    val chunkLen = minOf(chunkBuf.size, len - offset)
                    for (i in 0 until chunkLen) {
                        chunkBuf[i] = (payload[offset + i].toInt() xor maskKey[(offset + i) and 3].toInt()).toByte()
                    }
                    out.write(chunkBuf, 0, chunkLen)
                    offset += chunkLen
                }
            }
        } else {
            out.write(header, 0, hdrLen)
            if (len > 0) {
                out.write(payload)
            }
        }
        out.flush()
    }

    @Throws(IOException::class)
    private fun readFully(inStream: InputStream, buf: ByteArray, off: Int, len: Int) {
        var read = 0
        while (read < len) {
            val n = inStream.read(buf, off + read, len - read)
            if (n < 0) {
                throw EOFException("Unexpected EOF reading WebSocket payload")
            }
            read += n
        }
    }
}
