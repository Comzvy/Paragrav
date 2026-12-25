package com.paragrav.util

import android.net.Uri
import com.paragrav.nativebridge.AgyNative
import java.util.Locale
import java.util.regex.Pattern

/** Redacts credentials and query strings before URLs enter logs or exported reports. */
object SensitiveDataRedactor {

    private val URL: Pattern = Pattern.compile("(?i)(?:https?|wss?)://[^\\s\\\"'<>]+")
    private val SECRET_FIELD: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:access[_-]?token|refresh[_-]?token|id[_-]?token|" +
            "csrf[_-]?token|auth[_-]?token|oauth[_-]?token|remote[_-]?token|client[_-]?secret|" +
            "device[_-]?code|code[_-]?verifier|session[_-]?state|password|passwd|" +
            "api[_-]?key|secret|opencode[_-]?server[_-]?password|opencode[_-]?token)[\"']?\\s*[:=]\\s*[\"']?)([^\"'\\s,;&}]+)"
    )
    private val SENSITIVE_HEADER: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9])((?:authorization|cookie)[\"']?[ \\t]*[:=][ \\t]*+)[^ \\t,}\\r\\n][^,}\\r\\n]*"
    )
    private val BEARER: Pattern = Pattern.compile(
        "(?i)(?<![A-Za-z0-9_-])(Bearer\\s+)[A-Za-z0-9._~+/=-]+"
    )

    /** Returns only the scheme, host, and port; path, credentials, query and fragment are omitted. */
    @JvmStatic
    fun safeUrl(value: String?): String {
        if (value.isNullOrEmpty()) {
            return "<url>"
        }
        if (AgyNative.isAvailable()) {
            val out = AgyNative.nativeSafeUrl(value)
            if (out != null) {
                return out
            }
        }
        return try {
            val uri = Uri.parse(value)
            val scheme = uri.scheme
            val host = uri.host
            if (scheme == null || host.isNullOrEmpty()) {
                return "<url>"
            }
            val safe = StringBuilder(scheme.length + host.length + 24)
                .append(scheme.lowercase(Locale.US))
                .append("://")
                .append(host)
            val port = uri.port
            if (port >= 0) {
                safe.append(':').append(port)
            }
            safe.append("/<redacted>").toString()
        } catch (_: Exception) {
            "<url>"
        }
    }

    /** Redacts full URL paths and sensitive token fields embedded in arbitrary log text. */
    @JvmStatic
    fun redactLine(line: String?): String {
        if (line.isNullOrEmpty()) {
            return ""
        }
        if (AgyNative.isAvailable()) {
            val out = AgyNative.nativeRedactLine(line)
            if (out != null) {
                return out
            }
        }
        val urls = URL.matcher(line)
        val afterUrls = if (!urls.find()) {
            line
        } else {
            val output = StringBuilder(line.length)
            var lastEnd = 0
            do {
                output.append(line, lastEnd, urls.start())
                output.append(safeUrl(urls.group()))
                lastEnd = urls.end()
            } while (urls.find())
            output.append(line, lastEnd, line.length)
            output.toString()
        }
        var redacted = SECRET_FIELD.matcher(afterUrls).replaceAll("\$1<redacted>")
        redacted = SENSITIVE_HEADER.matcher(redacted).replaceAll("\$1<redacted>")
        return BEARER.matcher(redacted).replaceAll("\$1<redacted>")
    }
}
