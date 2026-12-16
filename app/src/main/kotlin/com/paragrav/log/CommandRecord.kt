package com.paragrav.log

import org.json.JSONException
import org.json.JSONObject

/**
 * Detailed telemetry record of an executed command and its full response.
 */
class CommandRecord(
    @JvmField val id: String?,
    @JvmField val timestamp: Long,
    cmd: String?,
    @JvmField val exitCode: Int,
    @JvmField val durationMs: Long,
    stdout: String?,
    stderr: String?,
    status: String?,
    source: String?
) {

    @JvmField
    val cmd: String = cmd ?: ""

    @JvmField
    val stdout: String = stdout ?: ""

    @JvmField
    val stderr: String = stderr ?: ""

    @JvmField
    val status: String = status ?: "UNKNOWN"

    @JvmField
    val source: String = source ?: "system"

    fun toJson(): JSONObject {
        val obj = JSONObject()
        try {
            obj.put("id", id)
            obj.put("time", timestamp)
            obj.put("cmd", LogRedactor.redact(cmd))
            obj.put("exit_code", exitCode)
            obj.put("duration_ms", durationMs)
            obj.put("stdout", LogRedactor.redact(stdout))
            obj.put("stderr", LogRedactor.redact(stderr))
            obj.put("status", status)
            obj.put("source", source)
        } catch (_: JSONException) {
        }
        return obj
    }
}
