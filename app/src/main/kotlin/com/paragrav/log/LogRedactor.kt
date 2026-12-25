package com.paragrav.log

import com.paragrav.nativebridge.AgyNative
import java.util.regex.Pattern

/**
 * Redacts tokens, keys, and authorization secrets from log lines and reports.
 * Delegates to native Rust `redact_log` when available and mirrors its
 * key, header, and boundary rules in the pure-JVM fallback.
 */
object LogRedactor {

    private val SENSITIVE_HEADER_QUOTED: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:authorization|cookie)[\"']?[ \\t]*[:=][ \\t]*+([\"']))(?:\\\\.|(?!\\2)[^\\r\\n])+(?=\\2)"
    )

    private val SENSITIVE_HEADER_UNQUOTED: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:authorization|cookie)[\"']?[ \\t]*[:=][ \\t]*+)[^ \\t\"',}\\r\\n](?:[^,}\\r\\n]|,[ \\t]+\\d{1,2}[ \\t]+[A-Za-z]{3})*"
    )

    private val BEARER: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9_-])(Bearer\\s+)[A-Za-z0-9._~+/=-]+"
    )

    private val BASIC_AUTH: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9_-])(Basic\\s+)[A-Za-z0-9+/=]{8,}"
    )

    private const val SECRET_KEY_NAMES: String =
        "access[_-]?token|refresh[_-]?token|id[_-]?token|" +
            "csrf[_-]?token|auth[_-]?token|oauth[_-]?token|remote[_-]?token|" +
            "gateway[_-]?token|bridge[_-]?token|session[_-]?token|bearer[_-]?token|" +
            "opencode[_-]?server[_-]?password|opencode[_-]?token|" +
            "client[_-]?secret|signing[_-]?secret|webhook[_-]?secret|token[_-]?secret|api[_-]?secret|" +
            "secret[_-]?key|access[_-]?key|private[_-]?key|signing[_-]?key|api[_-]?key|" +
            "device[_-]?code|code[_-]?verifier|session[_-]?state|password|passwd|secret"

    private val SECRET_FIELD_QUOTED: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:" + SECRET_KEY_NAMES + ")[\"']?\\s*[:=]\\s*([\"']))(?:\\\\.|(?!\\2)[^\\r\\n])+(?=\\2)"
    )

    private val SECRET_FIELD_UNQUOTED: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:" + SECRET_KEY_NAMES + ")[\"']?\\s*[:=]\\s*)([^\"'\\s,;&}]+)"
    )

    private val RAW_PROVIDER_TOKEN: Pattern = Pattern.compile(
        "(?<![A-Za-z0-9_-])(?:" +
            "sk-(?:proj|ant)-[A-Za-z0-9_-]{16,}|" +
            "sk-[A-Za-z0-9_-]{20,}|" +
            "AIza[0-9A-Za-z_-]{20,}|" +
            "ya29\\.[0-9A-Za-z._-]{16,}|" +
            "gh[pousr]_[A-Za-z0-9_]{20,}|" +
            "github_pat_[A-Za-z0-9_]{20,}|" +
            "hf_[A-Za-z0-9]{20,})"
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
        var s = SENSITIVE_HEADER_QUOTED.matcher(line).replaceAll("\$1<redacted>")
        s = SENSITIVE_HEADER_UNQUOTED.matcher(s).replaceAll("\$1<redacted>")
        s = BEARER.matcher(s).replaceAll("\$1<redacted>")
        s = BASIC_AUTH.matcher(s).replaceAll("\$1<redacted>")
        s = SECRET_FIELD_QUOTED.matcher(s).replaceAll("\$1<redacted>")
        s = SECRET_FIELD_UNQUOTED.matcher(s).replaceAll("\$1<redacted>")
        return RAW_PROVIDER_TOKEN.matcher(s).replaceAll("<redacted>")
    }
}
