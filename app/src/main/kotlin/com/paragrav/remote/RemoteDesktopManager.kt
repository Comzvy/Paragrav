package com.paragrav.remote

import android.content.Context
import android.content.SharedPreferences
import android.net.Uri
import com.paragrav.nativebridge.AgyNative
import org.json.JSONArray
import org.json.JSONObject
import java.net.URI
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Locale
import java.util.UUID

/**
 * Persists saved Desktop Remote Control connections and last-used workspace
 * preferences in SharedPreferences ("agy_remote_desktop").
 */
object RemoteDesktopManager {

    private const val PREFS_NAME = "agy_remote_desktop"
    private const val KEY_DESKTOPS = "desktops_json"
    private const val KEY_DIRECT_TOKENS = "direct_tokens_json"
    private const val KEY_LAST_UUID = "last_remote_uuid"
    private const val KEY_BYOK_MODE = "remote_byok_mode"
    private const val KEY_BYOK_AUTO_SYNC = "remote_byok_auto_sync"
    private const val KEY_BYOK_LAN_HOST_OVERRIDE = "remote_byok_lan_host_override"
    private const val MAX_DESKTOPS = 20

    private val DIRECT_ID_REGEX = Regex("^direct-[0-9a-f]{12}$")
    private val DIRECT_HOST_REGEX = Regex("^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$")
    private val DIRECT_IPV6_REGEX = Regex("^[0-9a-f:.]+$")

    /** Parsed Direct / LAN / Tunnel Desktop Remote Control target (BYOK-only / account-free). */
    data class DirectRemoteTarget(
        @JvmField val id: String,
        @JvmField val origin: String,
        @JvmField val scheme: String,
        @JvmField val host: String,
        @JvmField val port: Int,
        @JvmField val token: String,
        @JvmField val defaultName: String,
    ) {
        /** Canonical HTTP Host header value (brackets preserved for IPv6; default port omitted). */
        fun hostHeader(): String {
            val h = if (host.contains(':') && !host.startsWith("[")) "[$host]" else host
            val isDefaultPort = (scheme == "http" && port == 80) || (scheme == "https" && port == 443)
            return if (isDefaultPort) h else "$h:$port"
        }

        /** Raw host string suitable for InetSocketAddress (IPv6 brackets stripped). */
        fun socketHost(): String =
            if (host.startsWith("[") && host.endsWith("]") && host.length > 2) {
                host.substring(1, host.length - 1)
            } else {
                host
            }

        /** Matching WebSocket origin (ws:// or wss://) for rewriting upstream HTML/CSP. */
        fun wsOrigin(): String =
            (if (scheme == "https") "wss://" else "ws://") + hostHeader()
    }

    const val BYOK_MODE_LOOPBACK: String = "loopback"
    const val BYOK_MODE_LAN: String = "lan"

    /** Immutable snapshot of persisted Remote Desktop BYOK preferences. */
    class ByokPrefs(
        mode: String?,
        @JvmField val autoSync: Boolean,
        lanHostOverride: String?,
    ) {
        @JvmField
        val mode: String = normalizeByokMode(mode)

        @JvmField
        val lanHostOverride: String = RemoteByokLanServer.sanitizeLanHostOverride(lanHostOverride) ?: ""
    }

    /** Result of parsing and validating incoming Remote BYOK preference updates. */
    class ByokPrefsUpdateResult private constructor(
        @JvmField val ok: Boolean,
        @JvmField val prefs: ByokPrefs,
        error: String?,
    ) {
        @JvmField
        val error: String = error ?: ""

        companion object {
            @JvmStatic
            internal fun success(prefs: ByokPrefs): ByokPrefsUpdateResult =
                ByokPrefsUpdateResult(true, prefs, "")

            @JvmStatic
            internal fun failure(prefs: ByokPrefs, error: String?): ByokPrefsUpdateResult =
                ByokPrefsUpdateResult(false, prefs, error)
        }
    }

    private fun prefs(ctx: Context): SharedPreferences =
        ctx.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    @JvmStatic
    fun normalizeRemoteUrl(raw: String?): String? {
        if (raw == null) return null
        var current = raw.trim()
        if (current.isEmpty()) return null
        if (AgyNative.isAvailable()) {
            return AgyNative.nativeNormalizeRemoteUrl(current)
        }

        // Recursively unwrap paragrav://?url=..., upstream antigravity://?url=..., and Google AccountChooser?Email=...&continue=...
        for (depth in 0 until 4) {
            try {
                val u = Uri.parse(current)
                val scheme = u.scheme
                if ("paragrav".equals(scheme, ignoreCase = true) ||
                    "antigravity".equals(scheme, ignoreCase = true)
                ) {
                    val inner = u.getQueryParameter("url")
                    if (!inner.isNullOrBlank()) {
                        current = inner.trim()
                        continue
                    }
                    break
                }
                if ("https".equals(scheme, ignoreCase = true) || "http".equals(scheme, ignoreCase = true)) {
                    var cont = u.getQueryParameter("continue")
                    if (cont.isNullOrBlank()) {
                        cont = u.getQueryParameter("url")
                    }
                    if (!cont.isNullOrBlank()) {
                        val trimmedCont = cont.trim()
                        if (trimmedCont.startsWith("https://") || trimmedCont.startsWith("http://")) {
                            current = trimmedCont
                            continue
                        }
                    }
                }
                break
            } catch (_: Throwable) {
                break
            }
        }

        return try {
            val uri = Uri.parse(current)
            val scheme = uri.scheme
            if (!"https".equals(scheme, ignoreCase = true) && !"http".equals(scheme, ignoreCase = true)) {
                return null
            }
            if (uri.host.isNullOrEmpty()) {
                return null
            }
            uri.toString()
        } catch (_: Throwable) {
            null
        }
    }

    @JvmStatic
    fun isDirectInstanceId(id: String?): Boolean {
        if (id.isNullOrBlank()) return false
        return DIRECT_ID_REGEX.matches(id.trim())
    }

    /**
     * Pure-JVM parser for Paragrav Desktop Direct / LAN / Tunnel pairing URLs:
     *   - `http://<lan-ip-or-host>:45263/?remote_token=<token>`
     *   - `https://<tunnel-host>/?remote_token=<token>`
     *   - `paragrav://?url=<encoded-direct-url>`
     *   - JSON payload `{ "url": "..." }`
     *
     * Returns null for non-direct URLs (including Google Cloud Relay `/r/<uuid>` URLs)
     * or malformed/unsafe inputs.
     */
    @JvmStatic
    fun parseDirectRemoteUrl(raw: String?): DirectRemoteTarget? {
        if (raw == null) return null
        var current = raw.trim()
        if (current.isEmpty()) return null

        if (current.startsWith("{") && current.endsWith("}")) {
            current = try {
                JSONObject(current).optString("url", "").trim()
            } catch (_: Throwable) {
                return null
            }
            if (current.isEmpty()) return null
        }

        // Pure-JVM unwrapping of paragrav://?url=... and antigravity://?url=...
        for (depth in 0 until 4) {
            val idx = current.indexOf("://")
            if (idx <= 0) break
            val sch = current.substring(0, idx).lowercase(Locale.US)
            if (sch == "paragrav" || sch == "antigravity") {
                val inner = extractRawQueryParam(current, "url")
                if (!inner.isNullOrBlank()) {
                    current = inner.trim()
                    continue
                }
                return null
            }
            break
        }

        for (i in current.indices) {
            val c = current[i].code
            if (c <= 0x20 || c == 0x7F || current[i] == '\\') return null
        }

        val uri = try {
            URI(current)
        } catch (_: Throwable) {
            return null
        }

        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (!uri.rawUserInfo.isNullOrEmpty() || !uri.userInfo.isNullOrEmpty()) return null

        val rawPath = uri.rawPath ?: ""
        if (rawPath.contains("..")) return null

        val rawHost = uri.host?.lowercase(Locale.US)?.trim() ?: return null
        if (rawHost.isEmpty()) return null
        val cleanHost = if (rawHost.startsWith("[") && rawHost.endsWith("]") && rawHost.length > 2) {
            val inner = rawHost.substring(1, rawHost.length - 1)
            if (!DIRECT_IPV6_REGEX.matches(inner) || !inner.contains(':')) return null
            inner
        } else {
            if (!DIRECT_HOST_REGEX.matches(rawHost)) return null
            rawHost
        }

        val parsedPort = parseAndValidatePort(uri, scheme) ?: return null

        val token = extractRawQueryParam(current, "remote_token")?.trim() ?: return null
        if (!isValidDirectToken(token)) return null

        val origin = buildCanonicalOrigin(scheme, cleanHost, parsedPort)
        val id = "direct-" + sha256HexLower(origin).substring(0, 12)
        return DirectRemoteTarget(
            id = id,
            origin = origin,
            scheme = scheme,
            host = cleanHost,
            port = parsedPort,
            token = token,
            defaultName = "Desktop ($cleanHost)",
        )
    }

    private fun parseDirectOriginWithToken(
        originRaw: String?,
        directId: String,
        token: String,
        savedName: String?,
    ): DirectRemoteTarget? {
        if (originRaw.isNullOrBlank() || !isDirectInstanceId(directId) || !isValidDirectToken(token)) {
            return null
        }
        val uri = try {
            URI(originRaw.trim())
        } catch (_: Throwable) {
            return null
        }
        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (!uri.rawUserInfo.isNullOrEmpty() || !uri.userInfo.isNullOrEmpty()) return null
        val rawHost = uri.host?.lowercase(Locale.US)?.trim() ?: return null
        val cleanHost = if (rawHost.startsWith("[") && rawHost.endsWith("]") && rawHost.length > 2) {
            val inner = rawHost.substring(1, rawHost.length - 1)
            if (!DIRECT_IPV6_REGEX.matches(inner) || !inner.contains(':')) return null
            inner
        } else {
            if (!DIRECT_HOST_REGEX.matches(rawHost)) return null
            rawHost
        }
        val port = parseAndValidatePort(uri, scheme) ?: return null
        val origin = buildCanonicalOrigin(scheme, cleanHost, port)
        val displayName = if (!savedName.isNullOrBlank()) savedName.trim() else "Desktop ($cleanHost)"
        return DirectRemoteTarget(
            id = directId,
            origin = origin,
            scheme = scheme,
            host = cleanHost,
            port = port,
            token = token,
            defaultName = displayName,
        )
    }

    private fun parseAndValidatePort(uri: URI, scheme: String): Int? {
        val rawAuth = uri.rawAuthority ?: return null
        if (rawAuth.contains('@')) return null
        val explicitPortStr = if (rawAuth.startsWith("[")) {
            val close = rawAuth.indexOf(']')
            if (close < 0) return null
            val tail = rawAuth.substring(close + 1)
            when {
                tail.isEmpty() -> null
                tail.startsWith(":") -> tail.substring(1)
                else -> return null
            }
        } else {
            val colon = rawAuth.indexOf(':')
            if (colon < 0) null else rawAuth.substring(colon + 1)
        }
        if (explicitPortStr != null) {
            if (explicitPortStr.isEmpty() || explicitPortStr.length > 5) return null
            val p = explicitPortStr.toIntOrNull() ?: return null
            return if (p in 1..65535) p else null
        }
        return if (scheme == "https") 443 else 80
    }

    private fun buildCanonicalOrigin(scheme: String, cleanHost: String, port: Int): String {
        val hostPart = if (cleanHost.contains(':')) "[$cleanHost]" else cleanHost
        val isDefault = (scheme == "http" && port == 80) || (scheme == "https" && port == 443)
        return if (isDefault) "$scheme://$hostPart" else "$scheme://$hostPart:$port"
    }

    private fun isValidDirectToken(token: String): Boolean {
        if (token.length < 16 || token.length > 256) return false
        for (i in token.indices) {
            val c = token[i]
            val ok = (c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') ||
                c == '-' || c == '_' || c == '.' || c == '~'
            if (!ok) return false
        }
        return true
    }

    private fun extractRawQueryParam(rawUrl: String, targetKey: String): String? {
        val qStart = rawUrl.indexOf('?')
        if (qStart < 0 || qStart + 1 >= rawUrl.length) return null
        val hashIdx = rawUrl.indexOf('#', qStart + 1)
        val query = if (hashIdx >= 0) rawUrl.substring(qStart + 1, hashIdx) else rawUrl.substring(qStart + 1)
        for (pair in query.split('&')) {
            val eq = pair.indexOf('=')
            if (eq > 0 && pair.substring(0, eq) == targetKey) {
                val rawVal = pair.substring(eq + 1)
                return try {
                    URLDecoder.decode(rawVal, "UTF-8")
                } catch (_: Throwable) {
                    rawVal
                }
            }
        }
        return null
    }

    private fun sha256HexLower(input: String): String {
        val digest = MessageDigest.getInstance("SHA-256")
            .digest(input.toByteArray(StandardCharsets.UTF_8))
        val sb = StringBuilder(digest.size * 2)
        for (b in digest) {
            val v = b.toInt() and 0xFF
            sb.append("0123456789abcdef"[v ushr 4])
            sb.append("0123456789abcdef"[v and 0x0F])
        }
        return sb.toString()
    }

    private fun loadDirectTokensLocked(p: SharedPreferences): JSONObject {
        return try {
            JSONObject(p.getString(KEY_DIRECT_TOKENS, "{}") ?: "{}")
        } catch (_: Throwable) {
            JSONObject()
        }
    }

    private fun saveDirectTokenLocked(p: SharedPreferences, directId: String, token: String) {
        if (!isDirectInstanceId(directId) || !isValidDirectToken(token)) return
        val tokens = loadDirectTokensLocked(p)
        tokens.put(directId, token)
        p.edit().putString(KEY_DIRECT_TOKENS, tokens.toString()).apply()
    }

    private fun removeDirectTokenLocked(p: SharedPreferences, directId: String) {
        if (directId.isEmpty()) return
        val tokens = loadDirectTokensLocked(p)
        if (tokens.has(directId)) {
            tokens.remove(directId)
            p.edit().putString(KEY_DIRECT_TOKENS, tokens.toString()).apply()
        }
    }

    @JvmStatic
    @Synchronized
    fun getDirectToken(ctx: Context, directId: String?): String {
        if (directId.isNullOrBlank()) return ""
        return try {
            loadDirectTokensLocked(prefs(ctx)).optString(directId.trim(), "").trim()
        } catch (_: Throwable) {
            ""
        }
    }

    @JvmStatic
    @Synchronized
    fun getSavedDirectTargets(ctx: Context): List<DirectRemoteTarget> {
        return try {
            val p = prefs(ctx)
            val list = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val tokens = loadDirectTokensLocked(p)
            val out = ArrayList<DirectRemoteTarget>()
            for (i in 0 until list.length()) {
                val item = list.optJSONObject(i) ?: continue
                val instId = item.optString("instanceId", item.optString("uuid", "")).trim()
                val mode = item.optString("mode", "")
                if (!isDirectInstanceId(instId) && !"direct".equals(mode, ignoreCase = true)) {
                    continue
                }
                val token = tokens.optString(instId, "").trim()
                if (token.isEmpty()) continue
                val origin = item.optString("url", "").trim()
                val name = item.optString("name", "").trim()
                val parsed = parseDirectOriginWithToken(origin, instId, token, name)
                if (parsed != null) {
                    out.add(parsed)
                }
            }
            out
        } catch (_: Throwable) {
            emptyList()
        }
    }

    @JvmStatic
    @Synchronized
    fun resolveDirectTarget(ctx: Context, uuidOrUrl: String?): DirectRemoteTarget? {
        if (uuidOrUrl.isNullOrBlank()) return null
        parseDirectRemoteUrl(uuidOrUrl)?.let { return it }
        val id = extractInstanceId(uuidOrUrl)
        if (!isDirectInstanceId(id)) return null
        for (target in getSavedDirectTargets(ctx)) {
            if (target.id == id) return target
        }
        return null
    }

    @JvmStatic
    fun extractInstanceId(raw: String?): String {
        if (raw == null) return ""
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return ""
        // Check Direct / LAN / Tunnel pairing URLs FIRST so BYOK-only pairing works
        // deterministically regardless of precompiled native JNI library version.
        parseDirectRemoteUrl(trimmed)?.let { return it.id }
        if (AgyNative.isAvailable()) {
            val out = AgyNative.nativeExtractInstanceId(trimmed)
            if (out != null && out.isNotEmpty()) {
                return out
            }
        }
        // Accept bare UUID / instance identifier directly
        if (!trimmed.contains("://") && !trimmed.contains("/") && !trimmed.contains(" ")
            && trimmed.length >= 8
        ) {
            return trimmed
        }
        val url = normalizeRemoteUrl(trimmed) ?: return ""
        try {
            val uri = Uri.parse(url)
            val path = uri.path
            if (path != null) {
                val idx = path.indexOf("/r/")
                if (idx >= 0) {
                    val rest = path.substring(idx + 3)
                    val slash = rest.indexOf('/')
                    return if (slash >= 0) rest.substring(0, slash) else rest
                }
            }
        } catch (_: Throwable) {
        }
        return ""
    }

    @JvmStatic
    fun getLastRemoteUuid(ctx: Context): String =
        prefs(ctx).getString(KEY_LAST_UUID, "") ?: ""

    @JvmStatic
    fun setLastRemoteUuid(ctx: Context, uuid: String?) {
        prefs(ctx).edit().putString(KEY_LAST_UUID, uuid?.trim() ?: "").apply()
    }

    @JvmStatic
    @Synchronized
    fun getConfigJson(ctx: Context): String {
        return try {
            val p = prefs(ctx)
            val rawList = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val tokens = loadDirectTokensLocked(p)
            val sanitizedList = JSONArray()
            for (i in 0 until rawList.length()) {
                val item = rawList.optJSONObject(i) ?: continue
                val copy = JSONObject(item.toString())
                val instId = copy.optString("instanceId", copy.optString("uuid", "")).trim()
                val rawUrl = copy.optString("url", "")
                // Defensively strip any query token so remote_token is NEVER exposed to JS/UI.
                val qIdx = rawUrl.indexOf('?')
                if (qIdx >= 0 && rawUrl.contains("remote_token=", ignoreCase = true)) {
                    copy.put("url", rawUrl.substring(0, qIdx).trimEnd('/'))
                }
                if (isDirectInstanceId(instId) || "direct".equals(copy.optString("mode", ""), ignoreCase = true)) {
                    copy.put("mode", "direct")
                    copy.put("hasToken", tokens.optString(instId, "").isNotEmpty())
                } else if (!copy.has("mode") || copy.optString("mode", "").isEmpty()) {
                    copy.put("mode", "cloud")
                }
                sanitizedList.put(copy)
            }
            val out = JSONObject()
            out.put("ok", true)
            out.put("openInApp", true)
            out.put("lastUuid", p.getString(KEY_LAST_UUID, "") ?: "")
            out.put("desktops", sanitizedList)
            out.toString()
        } catch (_: Throwable) {
            "{\"ok\":true,\"openInApp\":true,\"lastUuid\":\"\",\"desktops\":[]}"
        }
    }

    @JvmStatic
    @Synchronized
    fun saveOrTouchDesktop(ctx: Context, uuid: String?, name: String?, url: String?): String {
        return try {
            val input = JSONObject()
            if (!uuid.isNullOrBlank()) {
                input.put("instanceId", uuid.trim())
            }
            if (!name.isNullOrBlank()) {
                input.put("name", name.trim())
            }
            if (!url.isNullOrBlank()) {
                input.put("url", url.trim())
            }
            saveDesktopJson(ctx, input.toString())
        } catch (_: Throwable) {
            getConfigJson(ctx)
        }
    }

    @JvmStatic
    @Synchronized
    fun saveDesktopJson(ctx: Context, jsonStr: String?): String {
        return try {
            val input = JSONObject(jsonStr ?: "{}")
            val rawUrl = input.optString("url", "").trim()
            val directTarget = parseDirectRemoteUrl(rawUrl)
            val url = if (directTarget != null) {
                directTarget.origin
            } else if (rawUrl.isEmpty()) {
                null
            } else {
                normalizeRemoteUrl(rawUrl)
            }
            var instanceId = directTarget?.id ?: input.optString("instanceId", "").trim()
            if (instanceId.isEmpty()) {
                instanceId = input.optString("uuid", "").trim()
            }
            if (instanceId.isEmpty() && url != null) {
                instanceId = extractInstanceId(url)
            }
            if (instanceId.isEmpty() && rawUrl.isNotEmpty()) {
                instanceId = extractInstanceId(rawUrl)
            }
            if (instanceId.isEmpty()) {
                return "{\"ok\":false,\"error\":\"Invalid Remote Control URL or Desktop UUID\"}"
            }

            val isDirect = directTarget != null ||
                isDirectInstanceId(instanceId) ||
                "direct".equals(input.optString("mode", ""), ignoreCase = true)

            val p = prefs(ctx)
            if (directTarget != null) {
                saveDirectTokenLocked(p, directTarget.id, directTarget.token)
            }

            val reqId = input.optString("id", "").trim()
            var name = input.optString("name", "").trim()
            if (name.isEmpty()) {
                name = directTarget?.defaultName ?: run {
                    val shortId = if (instanceId.length > 8) instanceId.substring(0, 8) else instanceId
                    "Desktop ($shortId)"
                }
            }

            val oldList = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val nextList = JSONArray()
            val now = System.currentTimeMillis()

            var preservedDirectOrigin: String? = null
            if (isDirect && directTarget == null) {
                for (j in 0 until oldList.length()) {
                    val existing = oldList.optJSONObject(j) ?: continue
                    val exInst = existing.optString("instanceId", existing.optString("uuid", ""))
                    if (exInst == instanceId) {
                        val exUrl = existing.optString("url", "").trim()
                        if (exUrl.startsWith("http://") || exUrl.startsWith("https://")) {
                            preservedDirectOrigin = exUrl.substringBefore('?').trimEnd('/')
                        }
                        break
                    }
                }
            }

            val storedUrl = if (isDirect) {
                directTarget?.origin
                    ?: preservedDirectOrigin
                    ?: url?.substringBefore('?')?.trimEnd('/')
                    ?: ""
            } else {
                url ?: "https://antigravity.google/remote/r/$instanceId"
            }

            val entry = JSONObject()
            entry.put("id", if (reqId.isEmpty()) UUID.randomUUID().toString() else reqId)
            entry.put("name", name)
            entry.put("url", storedUrl)
            entry.put("instanceId", instanceId)
            entry.put("uuid", instanceId)
            entry.put("mode", if (isDirect) "direct" else "cloud")
            if (isDirect) {
                entry.put("hasToken", loadDirectTokensLocked(p).optString(instanceId, "").isNotEmpty())
            }
            entry.put("addedAt", now)
            entry.put("lastConnectedAt", input.optLong("lastConnectedAt", now))
            nextList.put(entry)

            var i = 0
            while (i < oldList.length() && nextList.length() < MAX_DESKTOPS) {
                val item = oldList.optJSONObject(i)
                i++
                if (item == null) continue
                val itemId = item.optString("id", "")
                val itemInst = item.optString("instanceId", item.optString("uuid", ""))
                if ((reqId.isNotEmpty() && reqId == itemId)
                    || (instanceId.isNotEmpty() && instanceId == itemInst)
                ) {
                    entry.put("addedAt", item.optLong("addedAt", now))
                    if (reqId.isEmpty() && itemId.isNotEmpty()) {
                        entry.put("id", itemId)
                    }
                    continue
                }
                nextList.put(item)
            }

            p.edit().putString(KEY_DESKTOPS, nextList.toString()).apply()
            getConfigJson(ctx)
        } catch (e: Throwable) {
            "{\"ok\":false,\"error\":" + JSONObject.quote(e.message.toString()) + "}"
        }
    }

    @JvmStatic
    @Synchronized
    fun deleteDesktop(ctx: Context, id: String?): String {
        return try {
            val p = prefs(ctx)
            val oldList = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val nextList = JSONArray()
            for (i in 0 until oldList.length()) {
                val item = oldList.optJSONObject(i) ?: continue
                val itemId = item.optString("id", "")
                val itemInst = item.optString("instanceId", item.optString("uuid", ""))
                if (id != null && (id == itemId || id == itemInst || id == item.optString("uuid", ""))) {
                    if (isDirectInstanceId(itemInst)) {
                        removeDirectTokenLocked(p, itemInst)
                    }
                    continue
                }
                nextList.put(item)
            }
            if (id != null && isDirectInstanceId(id)) {
                removeDirectTokenLocked(p, id.trim())
            }
            p.edit().putString(KEY_DESKTOPS, nextList.toString()).apply()
            getConfigJson(ctx)
        } catch (e: Throwable) {
            "{\"ok\":false,\"error\":" + JSONObject.quote(e.message.toString()) + "}"
        }
    }

    @JvmStatic
    @Synchronized
    fun setPreferencesJson(ctx: Context, @Suppress("UNUSED_PARAMETER") jsonStr: String?): String {
        // Native in-app mode is always enabled; keep endpoint backwards-compatible.
        return getConfigJson(ctx)
    }

    @JvmStatic
    fun normalizeByokMode(raw: String?): String {
        if (raw == null) {
            return BYOK_MODE_LOOPBACK
        }
        val trimmed = raw.trim().lowercase(Locale.US)
        return if (BYOK_MODE_LAN == trimmed) BYOK_MODE_LAN else BYOK_MODE_LOOPBACK
    }

    @JvmStatic
    @Synchronized
    fun getByokPrefs(ctx: Context?): ByokPrefs {
        if (ctx == null) {
            return ByokPrefs(BYOK_MODE_LOOPBACK, false, "")
        }
        return try {
            val p = prefs(ctx)
            val mode = normalizeByokMode(p.getString(KEY_BYOK_MODE, BYOK_MODE_LOOPBACK))
            val autoSync = p.getBoolean(KEY_BYOK_AUTO_SYNC, false)
            val rawHost = p.getString(KEY_BYOK_LAN_HOST_OVERRIDE, "")
            val cleanHost = RemoteByokLanServer.sanitizeLanHostOverride(rawHost)
            ByokPrefs(mode, autoSync, cleanHost ?: "")
        } catch (_: Throwable) {
            ByokPrefs(BYOK_MODE_LOOPBACK, false, "")
        }
    }

    /**
     * Pure-JVM testable parser & validator merging partial JSON preference updates onto [current].
     * Rejects invalid `lanHostOverride` values (whitespace, control chars, or URL injection).
     */
    @JvmStatic
    fun parseAndMergeByokPrefs(current: ByokPrefs?, prefsJson: String?): ByokPrefsUpdateResult {
        val base = current ?: ByokPrefs(BYOK_MODE_LOOPBACK, false, "")
        if (prefsJson == null || prefsJson.trim().isEmpty()) {
            return ByokPrefsUpdateResult.success(base)
        }
        return try {
            val obj = JSONObject(prefsJson)
            var mode = base.mode
            if (obj.has("mode") && !obj.isNull("mode")) {
                mode = normalizeByokMode(obj.optString("mode", base.mode))
            }
            var autoSync = base.autoSync
            if (obj.has("autoSync") && !obj.isNull("autoSync")) {
                autoSync = obj.optBoolean("autoSync", base.autoSync)
            }
            var lanHostOverride = base.lanHostOverride
            if (obj.has("lanHostOverride")) {
                val rawHost = if (obj.isNull("lanHostOverride")) "" else obj.optString("lanHostOverride", "")
                val cleanHost = RemoteByokLanServer.sanitizeLanHostOverride(rawHost)
                    ?: return ByokPrefsUpdateResult.failure(
                        base,
                        "Invalid LAN host override. Enter an IPv4 address, IPv6 address, or hostname without spaces or URL paths.",
                    )
                lanHostOverride = cleanHost
            }
            ByokPrefsUpdateResult.success(ByokPrefs(mode, autoSync, lanHostOverride))
        } catch (_: Throwable) {
            ByokPrefsUpdateResult.failure(base, "Invalid Remote BYOK preferences JSON.")
        }
    }

    @JvmStatic
    @Synchronized
    fun saveByokPrefsJson(ctx: Context?, prefsJson: String?): ByokPrefsUpdateResult {
        val current = getByokPrefs(ctx)
        val parsed = parseAndMergeByokPrefs(current, prefsJson)
        if (!parsed.ok) {
            return parsed
        }
        if (ctx != null) {
            try {
                prefs(ctx).edit()
                    .putString(KEY_BYOK_MODE, parsed.prefs.mode)
                    .putBoolean(KEY_BYOK_AUTO_SYNC, parsed.prefs.autoSync)
                    .putString(KEY_BYOK_LAN_HOST_OVERRIDE, parsed.prefs.lanHostOverride)
                    .apply()
            } catch (_: Throwable) {
            }
        }
        return parsed
    }
}
