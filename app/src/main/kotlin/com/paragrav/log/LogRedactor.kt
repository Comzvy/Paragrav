package com.paragrav.log

import com.paragrav.nativebridge.AgyNative
import java.util.regex.Pattern

/**
 * Redacts tokens, keys, and authorization secrets from log lines and reports.
 * Delegates to native Rust `redact_log` when available and mirrors its
 * key, header, and boundary rules in the pure-JVM fallback.
 */
object LogRedactor {

    private val SENSITIVE_HEADER: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:authorization|cookie)[\"']?[ \\t]*[:=][ \\t]*+)[^ \\t,}\\r\\n][^,}\\r\\n]*"
    )

    private val BEARER: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9_-])(Bearer\\s+)[A-Za-z0-9._~+/=-]+"
    )

    private val SECRET_FIELD: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:access[_-]?token|refresh[_-]?token|id[_-]?token|" +
            "csrf[_-]?token|auth[_-]?token|oauth[_-]?token|remote[_-]?token|client[_-]?secret|" +
            "device[_-]?code|code[_-]?verifier|session[_-]?state|password|passwd|" +
            "api[_-]?key|secret)[\"']?\\s*[:=]\\s*[\"']?)([^\"'\\s,;&}]+)"
    )

    @JvmStatic
    fun redact(line: String?): String? {
        if (line == null || line.isEmpty()) {
            return line
        }
        if (AgyNative.isAvailable()) {
            val out = AgyNative.nativeLogRedact(line)
            if (out != null) {
                return out
            }
        }
        return redactJava(line)
    }

    /** Pure-JVM fallback aligned with `rust/libagy_native/src/redact.rs::redact_log`. */
    @JvmStatic
    internal fun redactJava(line: String?): String? {
        if (line == null || line.isEmpty()) {
            return line
        }
        var s = SENSITIVE_HEADER.matcher(line).replaceAll("\$1<redacted>")
        s = BEARER.matcher(s).replaceAll("\$1<redacted>")
        return SECRET_FIELD.matcher(s).replaceAll("\$1<redacted>")
    }
}
