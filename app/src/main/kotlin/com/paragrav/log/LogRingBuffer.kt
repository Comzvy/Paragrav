package com.paragrav.log

import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.util.ArrayList

/**
 * High-performance thread-safe circular ring buffer for execution logs and telemetry.
 */
class LogRingBuffer @JvmOverloads constructor(capacity: Int = DEFAULT_CAPACITY) {

    class LogEntry(
        @JvmField val timestamp: Long,
        channel: String?,
        level: String?,
        text: String?
    ) {
        @JvmField
        val channel: String = channel ?: "core"

        @JvmField
        val level: String = level ?: "INFO"

        @JvmField
        val text: String = text ?: ""

        fun toJson(): JSONObject {
            val obj = JSONObject()
            try {
                obj.put("time", timestamp)
                obj.put("channel", channel)
                obj.put("level", level)
                obj.put("msg", text)
            } catch (_: JSONException) {
            }
            return obj
        }
    }

    private val capacity: Int = maxOf(50, capacity)
    private val slots: Array<LogEntry?> = arrayOfNulls(this.capacity)
    private var head: Int = 0
    private var size: Int = 0

    @Synchronized
    fun append(channel: String?, level: String?, text: String?) {
        val entry = LogEntry(System.currentTimeMillis(), channel, level, text)
        if (size < capacity) {
            slots[(head + size) % capacity] = entry
            size++
        } else {
            slots[head] = entry
            head++
            if (head == capacity) head = 0
        }
    }

    @Synchronized
    fun appendLine(line: String?) {
        if (line == null || line.trim().isEmpty()) {
            return
        }
        val channel = "core"
        val level = when {
            line.contains("[ERROR]") || line.contains("ERROR:") || line.startsWith("E ") -> "ERROR"
            line.contains("[WARN]") || line.contains("WARNING:") || line.startsWith("W ") -> "WARN"
            line.contains("[DEBUG]") || line.startsWith("D ") -> "DEBUG"
            else -> "INFO"
        }
        append(channel, level, line)
    }

    @Synchronized
    fun getRecent(maxCount: Int): List<LogEntry> {
        val count = minOf(maxOf(1, maxCount), size)
        val start = size - count
        val result = ArrayList<LogEntry>(count)
        var idx = (head + start) % capacity
        for (i in 0 until count) {
            slots[idx]?.let { result.add(it) }
            idx++
            if (idx == capacity) idx = 0
        }
        return result
    }

    @Synchronized
    fun getSince(sinceTimestamp: Long): List<LogEntry> {
        val result = ArrayList<LogEntry>()
        var idx = head
        for (i in 0 until size) {
            val entry = slots[idx]
            if (entry != null && entry.timestamp > sinceTimestamp) {
                result.add(entry)
            }
            idx++
            if (idx == capacity) idx = 0
        }
        return result
    }

    companion object {
        const val DEFAULT_CAPACITY: Int = 500

        @JvmStatic
        fun toJsonArray(entries: List<LogEntry>?): JSONArray {
            val arr = JSONArray()
            if (entries != null) {
                for (entry in entries) {
                    arr.put(entry.toJson())
                }
            }
            return arr
        }
    }
}
