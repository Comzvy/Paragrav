package com.paragrav.util

import java.io.IOException
import java.io.InputStream

/** Discards a process stream so the child never blocks on a full pipe. */
object StreamDrain {

    // API 24+ safe ThreadLocal initialization (ThreadLocal.withInitial requires API 26).
    private val drainBuffer = object : ThreadLocal<ByteArray>() {
        override fun initialValue(): ByteArray = ByteArray(8192)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun drain(input: InputStream) {
        val buffer = drainBuffer.get() ?: ByteArray(8192)
        while (input.read(buffer) >= 0) {
            // discard process output
        }
    }
}
