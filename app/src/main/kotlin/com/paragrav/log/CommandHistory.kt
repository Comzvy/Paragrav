package com.paragrav.log

import org.json.JSONArray
import java.util.ArrayList

/**
 * Thread-safe history of recent command execution responses.
 */
class CommandHistory @JvmOverloads constructor(capacity: Int = DEFAULT_CAPACITY) {

    private val capacity: Int = maxOf(10, capacity)
    private val slots: Array<CommandRecord?> = arrayOfNulls(this.capacity)
    private var head: Int = 0
    private var size: Int = 0

    @Synchronized
    fun record(record: CommandRecord?) {
        if (record == null) return
        if (size < capacity) {
            slots[(head + size) % capacity] = record
            size++
        } else {
            slots[head] = record
            head++
            if (head == capacity) head = 0
        }
    }

    @Synchronized
    fun getRecent(maxCount: Int): List<CommandRecord> {
        val count = minOf(maxOf(1, maxCount), size)
        val start = size - count
        val list = ArrayList<CommandRecord>(count)
        var idx = (head + start) % capacity
        for (i in 0 until count) {
            slots[idx]?.let { list.add(it) }
            idx++
            if (idx == capacity) idx = 0
        }
        return list
    }

    @Synchronized
    fun getById(id: String?): CommandRecord? {
        if (id == null) return null
        var idx = head
        for (i in 0 until size) {
            val r = slots[idx]
            if (r != null && id == r.id) {
                return r
            }
            idx++
            if (idx == capacity) idx = 0
        }
        return null
    }

    companion object {
        const val DEFAULT_CAPACITY: Int = 100

        @JvmStatic
        fun toJsonArray(records: List<CommandRecord>?): JSONArray {
            val arr = JSONArray()
            if (records != null) {
                for (r in records) {
                    arr.put(r.toJson())
                }
            }
            return arr
        }
    }
}
