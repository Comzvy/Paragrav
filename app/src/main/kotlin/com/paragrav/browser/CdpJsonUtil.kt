package com.paragrav.browser

import java.security.SecureRandom
import java.util.Locale
import java.util.concurrent.ThreadFactory
import java.util.concurrent.atomic.AtomicInteger
import java.util.regex.Matcher
import java.util.regex.Pattern

/**
 * Pure-Kotlin JSON & security utilities for CDP messages and HTTP `/json` responses.
 * Deliberately avoids `org.json` so pure-JVM unit tests run without Android stubs.
 */
object CdpJsonUtil {

    private val WS_URL_PATTERN: Pattern = Pattern.compile(
        "(\"webSocketDebuggerUrl\"\\s*:\\s*\")wss?://[^/\"]+(/[^\"\\s]*)?(\")",
    )
    private val WEBVIEW_TYPE_PATTERN: Pattern = Pattern.compile(
        "(\"type\"\\s*:\\s*\")webview(\")",
    )

    private val SECURE_RANDOM: SecureRandom = SecureRandom()
    private val HEX_LOWER: CharArray = "0123456789abcdef".toCharArray()

    /**
     * Canonical password manager vault domains blocked from agent navigation/access,
     * synchronized with upstream Antigravity v2.42.0 `guestFramePolicy`.
     */
    @JvmField
    val PROTECTED_PASSWORD_MANAGER_HOSTS: Set<String> = setOf(
        "1password.ca",
        "1password.com",
        "1password.eu",
        "bitwarden.com",
        "bitwarden.eu",
        "dashlane.com",
        "govcloud.keepersecurity.us",
        "keepersecurity.ca",
        "keepersecurity.com",
        "keepersecurity.com.au",
        "keepersecurity.eu",
        "keepersecurity.jp",
        "lastpass.com",
        "nordpass.com",
        "pass.proton.me",
        "passwords.google.com",
    )

    @JvmStatic
    fun escapeString(s: String?): String {
        if (s == null) {
            return "null"
        }
        val sb = StringBuilder(s.length + 8)
        sb.append('"')
        for (i in 0 until s.length) {
            val c = s[i]
            when (c) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\b' -> sb.append("\\b")
                '\u000C' -> sb.append("\\f")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                else -> {
                    val code = c.code
                    if (code < 0x20) {
                        sb.append("\\u")
                        sb.append(HEX_LOWER[(code ushr 12) and 0x0F])
                        sb.append(HEX_LOWER[(code ushr 8) and 0x0F])
                        sb.append(HEX_LOWER[(code ushr 4) and 0x0F])
                        sb.append(HEX_LOWER[code and 0x0F])
                    } else {
                        sb.append(c)
                    }
                }
            }
        }
        sb.append('"')
        return sb.toString()
    }

    @JvmStatic
    fun hasTopLevelKey(json: String?, key: String?): Boolean =
        findTopLevelValueBounds(json, key) != null

    @JvmStatic
    fun extractRawField(json: String?, key: String?): String? {
        if (json == null) return null
        val bounds = findTopLevelValueBounds(json, key) ?: return null
        return json.substring(bounds[0], bounds[1])
    }

    @JvmStatic
    fun extractStringField(json: String?, key: String?): String? {
        if (json == null) return null
        val bounds = findTopLevelValueBounds(json, key) ?: return null
        val start = bounds[0]
        val end = bounds[1]
        if (end - start < 2 || json[start] != '"' || json[end - 1] != '"') {
            return null
        }
        return unescapeStringContent(json, start + 1, end - 1)
    }

    @JvmStatic
    fun extractIntField(json: String?, key: String?): Int? {
        val raw = extractRawField(json, key)
        if (raw.isNullOrEmpty() || raw[0] == '"') {
            return null
        }
        return try {
            raw.trim().toInt()
        } catch (_: NumberFormatException) {
            null
        }
    }

    @JvmStatic
    fun extractLongField(json: String?, key: String?): Long? {
        val raw = extractRawField(json, key)
        if (raw.isNullOrEmpty() || raw[0] == '"') {
            return null
        }
        return try {
            raw.trim().toLong()
        } catch (_: NumberFormatException) {
            null
        }
    }

    /**
     * Returns true if `json` contains duplicate object keys anywhere in its JSON tree
     * (up to depth 32). Rejecting duplicate keys closes first-key-wins vs last-key-wins
     * parser differential bypasses against Chromium DevTools.
     */
    @JvmStatic
    fun hasDuplicateKeys(json: String?): Boolean {
        if (json.isNullOrEmpty()) return false
        val n = json.length
        val start = skipWs(json, 0, n)
        if (start >= n) return false
        return scanValueForDuplicateKeys(json, start, n, 0)
    }

    private fun scanValueForDuplicateKeys(json: String, start: Int, n: Int, depth: Int): Boolean {
        if (depth > 32 || start >= n) return false
        return when (json[start]) {
            '{' -> {
                val seen = HashSet<String>(8)
                var i = skipWs(json, start + 1, n)
                while (i < n) {
                    val c = json[i]
                    if (c == '}') return false
                    if (c == ',') {
                        i = skipWs(json, i + 1, n)
                        continue
                    }
                    if (c != '"') return true // Malformed object -> fail closed
                    val keyEnd = findClosingQuote(json, i + 1, n)
                    if (keyEnd < 0) return true
                    val key = unescapeStringContent(json, i + 1, keyEnd)
                    if (!seen.add(key)) {
                        return true
                    }
                    i = skipWs(json, keyEnd + 1, n)
                    if (i >= n || json[i] != ':') return true
                    val valStart = skipWs(json, i + 1, n)
                    if (valStart >= n) return true
                    if (scanValueForDuplicateKeys(json, valStart, n, depth + 1)) {
                        return true
                    }
                    val valEnd = skipJsonValue(json, valStart, n)
                    if (valEnd < 0) return true
                    i = skipWs(json, valEnd, n)
                }
                true
            }
            '[' -> {
                var i = skipWs(json, start + 1, n)
                while (i < n) {
                    val c = json[i]
                    if (c == ']') return false
                    if (c == ',') {
                        i = skipWs(json, i + 1, n)
                        continue
                    }
                    if (scanValueForDuplicateKeys(json, i, n, depth + 1)) {
                        return true
                    }
                    val valEnd = skipJsonValue(json, i, n)
                    if (valEnd < 0) return true
                    i = skipWs(json, valEnd, n)
                }
                true
            }
            else -> false
        }
    }

    @JvmStatic
    fun rewriteWebSocketHost(json: String?, advertisedHost: String?): String? {
        if (json == null || advertisedHost.isNullOrEmpty()) {
            return json
        }
        val m = WS_URL_PATTERN.matcher(json)
        val sb = StringBuffer()
        while (m.find()) {
            val path = m.group(2) ?: ""
            val replacement = "${m.group(1)}ws://$advertisedHost$path${m.group(3)}"
            m.appendReplacement(sb, Matcher.quoteReplacement(replacement))
        }
        m.appendTail(sb)
        return sb.toString()
    }

    @JvmStatic
    fun extractWsPathFromVersionJson(versionJson: String?): String {
        val wsUrl = extractStringField(versionJson, "webSocketDebuggerUrl")
        if (wsUrl.isNullOrEmpty()) {
            return "/devtools/browser"
        }
        val schemeIdx = wsUrl.indexOf("://")
        val startSearch = if (schemeIdx >= 0) schemeIdx + 3 else 0
        val slashIdx = wsUrl.indexOf('/', startSearch)
        if (slashIdx < 0) {
            return "/devtools/browser"
        }
        val path = wsUrl.substring(slashIdx).trim()
        return path.ifEmpty { "/devtools/browser" }
    }

    @JvmStatic
    fun extractBooleanField(json: String?, key: String?): Boolean? {
        val raw = extractRawField(json, key) ?: return null
        return when (raw.trim()) {
            "true" -> true
            "false" -> false
            else -> null
        }
    }

    @JvmStatic
    fun normalizeTargetType(type: String?): String =
        if (type.isNullOrEmpty() || "webview" == type) "page" else type

    @JvmStatic
    fun normalizeWebViewTypeInJson(json: String?): String? {
        if (json == null || !json.contains("webview")) {
            return json
        }
        return WEBVIEW_TYPE_PATTERN.matcher(json).replaceAll("\$1page\$2")
    }

    /**
     * Strict URL scheme allowlist for Agent Browser navigation:
     * permits ONLY `http://`, `https://`, and exact `about:blank`.
     * Rejects `file://`, `content://`, `javascript:`, `data:`, etc.
     */
    @JvmStatic
    fun isAllowedNavigationUrl(rawUrl: String?): Boolean {
        if (rawUrl == null) {
            return false
        }
        for (i in 0 until rawUrl.length) {
            val c = rawUrl[i]
            if (c.code < 0x20 || c.code == 0x7f) {
                return false
            }
        }
        val u = rawUrl.trim()
        if (u.isEmpty()) {
            return false
        }
        if ("about:blank".equals(u, ignoreCase = true)) {
            return true
        }
        val rest = when {
            u.regionMatches(0, "https://", 0, 8, ignoreCase = true) -> u.substring(8)
            u.regionMatches(0, "http://", 0, 7, ignoreCase = true) -> u.substring(7)
            else -> return false
        }
        if (rest.isEmpty()) {
            return false
        }
        val first = rest[0]
        return first != '/' && first != '\\' && first != '?' && first != '#' && !first.isWhitespace()
    }

    /**
     * Returns true when `rawUrl` targets one of the 16 protected password manager
     * vault domains (exact host or subdomain, including regional hosts and `blob:` wrappers).
     */
    @JvmStatic
    fun isProtectedPasswordManagerUrl(rawUrl: String?): Boolean {
        val host = extractNormalizedHost(rawUrl) ?: return false
        for (domain in PROTECTED_PASSWORD_MANAGER_HOSTS) {
            if (host == domain || host.endsWith(".$domain")) {
                return true
            }
        }
        return false
    }

    /**
     * Strict URL gate for agent-initiated CDP navigation: requires an allowlisted
     * scheme (`http://`, `https://`, `about:blank`) AND blocks protected password
     * manager vault domains.
     */
    @JvmStatic
    fun isAllowedAgentNavigationUrl(rawUrl: String?): Boolean =
        isAllowedNavigationUrl(rawUrl) && !isProtectedPasswordManagerUrl(rawUrl)

    internal fun extractNormalizedHost(rawUrl: String?): String? {
        if (rawUrl == null) {
            return null
        }
        var u = rawUrl.trim()
        if (u.isEmpty()) {
            return null
        }
        if (u.regionMatches(0, "blob:", 0, 5, ignoreCase = true)) {
            u = u.substring(5).trim()
        }
        val rest = when {
            u.regionMatches(0, "https://", 0, 8, ignoreCase = true) -> u.substring(8)
            u.regionMatches(0, "http://", 0, 7, ignoreCase = true) -> u.substring(7)
            else -> return null
        }
        if (rest.isEmpty()) {
            return null
        }
        var end = rest.length
        for (i in 0 until rest.length) {
            val c = rest[i]
            if (c == '/' || c == '?' || c == '#' || c == '\\') {
                end = i
                break
            }
        }
        var authority = rest.substring(0, end)
        val atIdx = authority.lastIndexOf('@')
        if (atIdx >= 0) {
            authority = authority.substring(atIdx + 1)
        }
        var host = if (authority.startsWith("[")) {
            val closeBracket = authority.indexOf(']')
            if (closeBracket > 1) authority.substring(1, closeBracket) else return null
        } else {
            val colonIdx = authority.indexOf(':')
            if (colonIdx >= 0) authority.substring(0, colonIdx) else authority
        }
        host = percentDecodeAsciiHost(host)
            .replace('\u3002', '.')
            .replace('\uFF0E', '.')
            .replace('\uFF61', '.')
            .trim()
            .lowercase(Locale.US)
        while (host.endsWith(".")) {
            host = host.substring(0, host.length - 1)
        }
        if (host.startsWith("www.")) {
            host = host.substring(4)
        }
        return host.ifEmpty { null }
    }

    private fun percentDecodeAsciiHost(raw: String): String {
        if (!raw.contains('%')) return raw
        val out = StringBuilder(raw.length)
        var i = 0
        while (i < raw.length) {
            val c = raw[i]
            if (c == '%' && i + 2 < raw.length) {
                val hi = Character.digit(raw[i + 1], 16)
                val lo = Character.digit(raw[i + 2], 16)
                if (hi >= 0 && lo >= 0) {
                    out.append(((hi shl 4) or lo).toChar())
                    i += 3
                    continue
                }
            }
            out.append(c)
            i++
        }
        return out.toString()
    }

    /**
     * Extracts a top-level JSON array of strings (e.g. `commands` or `files`) without `org.json`.
     */
    @JvmStatic
    fun extractStringArrayField(json: String?, key: String?): List<String> {
        val result = ArrayList<String>()
        if (json == null || key == null) {
            return result
        }
        val bounds = findTopLevelValueBounds(json, key) ?: return result
        val start = bounds[0]
        val end = bounds[1]
        if (end - start < 2 || json[start] != '[' || json[end - 1] != ']') {
            return result
        }
        var i = skipWs(json, start + 1, end - 1)
        while (i < end - 1) {
            val c = json[i]
            if (c == ',') {
                i = skipWs(json, i + 1, end - 1)
                continue
            }
            val valEnd = skipJsonValue(json, i, end - 1)
            if (valEnd < 0) {
                break
            }
            if (c == '"' && valEnd - i >= 2 && json[valEnd - 1] == '"') {
                result.add(unescapeStringContent(json, i + 1, valEnd - 1))
            }
            i = skipWs(json, valEnd, end - 1)
        }
        return result
    }

    /**
     * Detects CDP `Input.dispatchKeyEvent` payloads that would trigger a system paste
     * shortcut (`Ctrl+V`, `Meta/Cmd+V`, `Shift+Insert`, `Paste` key/code, or Blink
     * `paste*` edit commands), preventing agents from reading the user's clipboard.
     */
    @JvmStatic
    fun isBlockedAgentPasteKeyEvent(paramsJson: String?): Boolean {
        if (paramsJson.isNullOrEmpty()) {
            return false
        }
        val commands = extractStringArrayField(paramsJson, "commands")
        for (cmd in commands) {
            if (cmd.trim().lowercase(Locale.US).startsWith("paste")) {
                return true
            }
        }
        val key = extractStringField(paramsJson, "key")?.trim()?.lowercase(Locale.US) ?: ""
        val code = extractStringField(paramsJson, "code")?.trim()?.lowercase(Locale.US) ?: ""
        if (key == "paste" || code == "paste") {
            return true
        }
        val modifiers = extractIntField(paramsJson, "modifiers") ?: 0
        val vk = extractIntField(paramsJson, "windowsVirtualKeyCode") ?: 0
        val nvk = extractIntField(paramsJson, "nativeVirtualKeyCode") ?: 0
        // CDP Input modifier bitmask: Alt=1, Ctrl=2, Meta/Command=4, Shift=8
        val hasCtrlOrMeta = (modifiers and 6) != 0
        if (hasCtrlOrMeta && (code == "keyv" || key == "v" || vk == 86 || nvk == 86)) {
            return true
        }
        val hasShift = (modifiers and 8) != 0
        if (hasShift && (code == "insert" || key == "insert" || vk == 45 || nvk == 45)) {
            return true
        }
        return false
    }

    /**
     * Rejects sensitive credential, system, or path-traversal paths passed to CDP
     * `DOM.setFileInputFiles` by an automated agent.
     */
    @JvmStatic
    fun isBlockedAgentUploadFilePath(rawPath: String?): Boolean {
        if (rawPath == null) {
            return true
        }
        for (i in 0 until rawPath.length) {
            val c = rawPath[i]
            if (c.code < 0x20 || c.code == 0x7f) {
                return true
            }
        }
        val trimmed = rawPath.trim()
        if (trimmed.isEmpty()) {
            return true
        }
        if (isBlockedNormalizedUploadPath(trimmed)) {
            return true
        }
        // Resolve symlinks / canonicalize existing filesystem targets so a symlink
        // inside a benign directory cannot smuggle shared_prefs/ or .gemini/ files.
        try {
            val f = java.io.File(trimmed)
            if (f.exists()) {
                val canonical = f.canonicalPath
                if (canonical != trimmed && isBlockedNormalizedUploadPath(canonical)) {
                    return true
                }
            }
        } catch (_: Throwable) {
            return true
        }
        return false
    }

    private fun isBlockedNormalizedUploadPath(raw: String): Boolean {
        val slashNorm = raw.replace('\\', '/')
        val lowerRaw = slashNorm.lowercase(Locale.US)
        if (lowerRaw.startsWith("file:") || lowerRaw.startsWith("content:")) {
            return true
        }
        // Collapse repeated slashes and strip "/./" segments before checking prefixes,
        // while still rejecting any ".." segment upfront.
        val parts = lowerRaw.split('/')
        val cleanParts = ArrayList<String>(parts.size)
        for (seg in parts) {
            if (seg == "..") {
                return true
            }
            if (seg.isEmpty() || seg == ".") {
                continue
            }
            cleanParts.add(seg)
        }
        val lower = if (lowerRaw.startsWith("/")) "/" + cleanParts.joinToString("/") else cleanParts.joinToString("/")
        if (lower.isEmpty()) {
            return true
        }
        if (lower.startsWith("/proc/") || lower == "/proc" ||
            lower.startsWith("/sys/") || lower == "/sys" ||
            lower.startsWith("/dev/") || lower == "/dev" ||
            lower.startsWith("/data/system/")
        ) {
            return true
        }
        val base = cleanParts.lastOrNull() ?: ""
        val strippedBase = base.trimStart('.')
        return lower.contains("/shared_prefs/") ||
            lower.contains("/app_webview/") ||
            lower.contains("/app_webview_agent_browser/") ||
            lower.contains("/databases/") ||
            lower.contains("/.gemini/antigravity-app/") ||
            lower.contains("/agy-backups/") ||
            lower.contains("/.ssh/") ||
            lower.contains("/.gnupg/") ||
            lower.contains("/.aws/") ||
            lower.contains("/logs/") && (base.endsWith(".log") || base.contains("gateway.token") || base.contains("agent_browser.state")) ||
            strippedBase.startsWith("jetski-standalone-oauth-token") ||
            strippedBase.startsWith("agy-google-accounts.json") ||
            strippedBase.startsWith("gateway.token") ||
            strippedBase.startsWith("agent_browser.state") ||
            strippedBase.startsWith("devtoolsactiveport") ||
            strippedBase.startsWith("agy-ai-config.json") ||
            strippedBase.startsWith("agy-ai-profiles.json") ||
            strippedBase.startsWith("local_llm_config.json") ||
            strippedBase.startsWith("mcp_config.json") ||
            base == ".bash_history" ||
            base == ".git-credentials" ||
            base == ".netrc" ||
            base == ".npmrc" ||
            base == ".env" ||
            base.startsWith(".env.")
    }

    /**
     * Normalizes interactive address-bar input into an allowlisted URL, or returns
     * `null` if the user entered a disallowed scheme (`file:`, `content:`, `javascript:`, `data:`, etc.).
     */
    @JvmStatic
    fun normalizeUserNavigationUrl(rawUrl: String?): String? {
        if (rawUrl == null) {
            return null
        }
        for (i in 0 until rawUrl.length) {
            val c = rawUrl[i]
            if (c.code < 0x20 || c.code == 0x7f) {
                return null
            }
        }
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty()) {
            return null
        }
        if ("about:blank".equals(trimmed, ignoreCase = true)) {
            return "about:blank"
        }
        if (trimmed.regionMatches(0, "http://", 0, 7, ignoreCase = true)
            || trimmed.regionMatches(0, "https://", 0, 8, ignoreCase = true)
        ) {
            return if (isAllowedNavigationUrl(trimmed)) trimmed else null
        }
        if (trimmed.contains("://")) {
            return null
        }
        val colonIdx = trimmed.indexOf(':')
        if (colonIdx > 0) {
            var firstDelim = trimmed.length
            for (i in 0 until trimmed.length) {
                val c = trimmed[i]
                if (c == '/' || c == '?' || c == '#') {
                    firstDelim = i
                    break
                }
            }
            if (colonIdx < firstDelim) {
                val afterColon = trimmed.substring(colonIdx + 1, firstDelim)
                var looksLikePort = afterColon.isNotEmpty() && afterColon.length <= 5
                if (looksLikePort) {
                    for (i in 0 until afterColon.length) {
                        val c = afterColon[i]
                        if (c < '0' || c > '9') {
                            looksLikePort = false
                            break
                        }
                    }
                }
                if (!looksLikePort) {
                    // Explicit non-http(s) scheme such as javascript:, data:, file:, content:, about:*
                    return null
                }
            }
        }
        val candidate = "https://$trimmed"
        return if (isAllowedNavigationUrl(candidate)) candidate else null
    }

    /**
     * Validates an HTTP `Host` header strictly matches `127.0.0.1[:port]`
     * or `localhost[:port]` to block DNS rebinding attacks.
     */
    @JvmStatic
    fun isAllowedLoopbackHostHeader(hostHeader: String?): Boolean {
        if (hostHeader == null) {
            return false
        }
        val h = hostHeader.trim().lowercase(Locale.US)
        if (h.isEmpty()) {
            return false
        }
        for (i in 0 until h.length) {
            val c = h[i]
            if (c.code <= 0x20 || c.code >= 0x7f) {
                return false
            }
        }
        val colon = h.indexOf(':')
        if (colon < 0) {
            return h == "127.0.0.1" || h == "localhost"
        }
        if (h.indexOf(':', colon + 1) >= 0) {
            return false
        }
        val host = h.substring(0, colon)
        val portStr = h.substring(colon + 1)
        if (host != "127.0.0.1" && host != "localhost") {
            return false
        }
        if (portStr.isEmpty() || portStr.length > 5) {
            return false
        }
        for (i in 0 until portStr.length) {
            val c = portStr[i]
            if (c < '0' || c > '9') {
                return false
            }
        }
        val port = portStr.toInt()
        return port in 1..65535
    }

    @JvmStatic
    fun constantTimeEquals(a: String?, b: String?): Boolean {
        if (a == null || b == null || a.length != b.length) {
            return false
        }
        var diff = 0
        for (i in 0 until a.length) {
            diff = diff or (a[i].code xor b[i].code)
        }
        return diff == 0
    }

    @JvmStatic
    fun generateHexToken(byteCount: Int): String {
        val bytes = ByteArray(byteCount)
        SECURE_RANDOM.nextBytes(bytes)
        val chars = CharArray(byteCount * 2)
        var j = 0
        for (b in bytes) {
            val v = b.toInt() and 0xFF
            chars[j++] = HEX_LOWER[v ushr 4]
            chars[j++] = HEX_LOWER[v and 0x0F]
        }
        return String(chars)
    }

    @JvmStatic
    fun splitTopLevelArrayObjects(arrayJson: String?): List<String> {
        val result = ArrayList<String>()
        if (arrayJson == null) {
            return result
        }
        val n = arrayJson.length
        var i = skipWs(arrayJson, 0, n)
        if (i >= n || arrayJson[i] != '[') {
            return result
        }
        i = skipWs(arrayJson, i + 1, n)
        while (i < n) {
            val c = arrayJson[i]
            if (c == ']') {
                break
            }
            if (c == ',') {
                i = skipWs(arrayJson, i + 1, n)
                continue
            }
            val end = skipJsonValue(arrayJson, i, n)
            if (end < 0) {
                break
            }
            if (c == '{') {
                result.add(arrayJson.substring(i, end))
            }
            i = skipWs(arrayJson, end, n)
        }
        return result
    }

    internal fun namedDaemonFactory(prefix: String): ThreadFactory {
        val seq = AtomicInteger(0)
        return ThreadFactory { r ->
            Thread(r, "$prefix-${seq.incrementAndGet()}").apply {
                isDaemon = true
            }
        }
    }

    private fun findTopLevelValueBounds(json: String?, targetKey: String?): IntArray? {
        if (json == null || targetKey == null) {
            return null
        }
        val n = json.length
        var i = skipWs(json, 0, n)
        if (i >= n || json[i] != '{') {
            return null
        }
        i = skipWs(json, i + 1, n)
        while (i < n) {
            val c = json[i]
            if (c == '}') {
                return null
            }
            if (c == ',') {
                i = skipWs(json, i + 1, n)
                continue
            }
            if (c != '"') {
                return null
            }
            val keyEndQuote = findClosingQuote(json, i + 1, n)
            if (keyEndQuote < 0) {
                return null
            }
            val key = unescapeStringContent(json, i + 1, keyEndQuote)
            i = skipWs(json, keyEndQuote + 1, n)
            if (i >= n || json[i] != ':') {
                return null
            }
            val valStart = skipWs(json, i + 1, n)
            if (valStart >= n) {
                return null
            }
            val valEnd = skipJsonValue(json, valStart, n)
            if (valEnd < 0) {
                return null
            }
            if (targetKey == key) {
                return intArrayOf(valStart, valEnd)
            }
            i = skipWs(json, valEnd, n)
        }
        return null
    }

    private fun skipWs(s: String, start: Int, n: Int): Int {
        var i = start
        while (i < n) {
            val c = s[i]
            if (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
                i++
            } else {
                break
            }
        }
        return i
    }

    private fun findClosingQuote(s: String, start: Int, n: Int): Int {
        var i = start
        var escaped = false
        while (i < n) {
            val c = s[i]
            if (escaped) {
                escaped = false
            } else if (c == '\\') {
                escaped = true
            } else if (c == '"') {
                return i
            }
            i++
        }
        return -1
    }

    private fun skipJsonValue(s: String, start: Int, n: Int): Int {
        val first = s[start]
        if (first == '"') {
            val endQuote = findClosingQuote(s, start + 1, n)
            return if (endQuote < 0) -1 else endQuote + 1
        }
        if (first == '{' || first == '[') {
            var depth = 1
            var i = start + 1
            var inStr = false
            var escaped = false
            while (i < n && depth > 0) {
                val c = s[i]
                if (inStr) {
                    if (escaped) {
                        escaped = false
                    } else if (c == '\\') {
                        escaped = true
                    } else if (c == '"') {
                        inStr = false
                    }
                } else {
                    if (c == '"') {
                        inStr = true
                    } else if (c == '{' || c == '[') {
                        depth++
                    } else if (c == '}' || c == ']') {
                        depth--
                    }
                }
                i++
            }
            return if (depth == 0) i else -1
        }
        var i = start
        while (i < n) {
            val c = s[i]
            if (c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\n' || c == '\r') {
                break
            }
            i++
        }
        return if (i > start) i else -1
    }

    /**
     * Strips query strings and fragments (`?...`, `#...`) from `"url"` fields inside
     * CDP `/json` and `/json/list` JSON payloads so unauthenticated local loopback callers
     * cannot harvest OAuth codes or session query tokens from open tab URLs.
     */
    @JvmStatic
    fun redactQueryFragmentsInTargetListJson(json: String): String {
        val sb = StringBuilder(json.length)
        var i = 0
        val n = json.length
        while (i < n) {
            if (json[i] != '"') {
                sb.append(json[i++])
                continue
            }
            val keyEnd = findClosingQuote(json, i + 1, n)
            if (keyEnd < 0) {
                sb.append(json, i, n)
                break
            }
            val key = unescapeStringContent(json, i + 1, keyEnd)
            sb.append(json, i, keyEnd + 1)
            i = keyEnd + 1
            if (key != "url") continue
            val colon = skipWs(json, i, n)
            if (colon >= n || json[colon] != ':') continue
            val valStart = skipWs(json, colon + 1, n)
            if (valStart >= n || json[valStart] != '"') continue
            val valEnd = findClosingQuote(json, valStart + 1, n)
            if (valEnd < 0) continue
            val url = unescapeStringContent(json, valStart + 1, valEnd)
            val qIdx = url.indexOf('?')
            val hIdx = url.indexOf('#')
            val cut = when {
                qIdx >= 0 && hIdx >= 0 -> minOf(qIdx, hIdx)
                qIdx >= 0 -> qIdx
                hIdx >= 0 -> hIdx
                else -> -1
            }
            sb.append(json, i, valStart)
            if (cut >= 0) {
                sb.append(escapeString(url.substring(0, cut)))
            } else {
                sb.append(json, valStart, valEnd + 1)
            }
            i = valEnd + 1
        }
        return sb.toString()
    }

    private fun unescapeStringContent(s: String, start: Int, end: Int): String {
        val sb = StringBuilder(end - start)
        var i = start
        while (i < end) {
            val c = s[i]
            if (c != '\\' || i + 1 >= end) {
                sb.append(c)
                i++
                continue
            }
            val next = s[++i]
            when (next) {
                '"', '\\', '/' -> sb.append(next)
                'b' -> sb.append('\b')
                'f' -> sb.append('\u000C')
                'n' -> sb.append('\n')
                'r' -> sb.append('\r')
                't' -> sb.append('\t')
                'u' -> {
                    if (i + 4 < end) {
                        try {
                            val code = s.substring(i + 1, i + 5).toInt(16)
                            sb.append(code.toChar())
                            i += 4
                        } catch (_: NumberFormatException) {
                            sb.append("\\u")
                        }
                    } else {
                        sb.append("\\u")
                    }
                }
                else -> sb.append(next)
            }
            i++
        }
        return sb.toString()
    }
}
