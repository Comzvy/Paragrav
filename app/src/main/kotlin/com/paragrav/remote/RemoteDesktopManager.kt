package com.paragrav.remote

import android.content.Context
import android.content.SharedPreferences
import android.net.Uri
import com.paragrav.nativebridge.AgyNative
import org.json.JSONArray
import org.json.JSONObject
import java.util.Locale
import java.util.UUID

/**
 * Persists saved Desktop Remote Control connections and last-used workspace
 * preferences in SharedPreferences ("agy_remote_desktop").
 */
object RemoteDesktopManager {

    private const val PREFS_NAME = "agy_remote_desktop"
    private const val KEY_DESKTOPS = "desktops_json"
    private const val KEY_LAST_UUID = "last_remote_uuid"
    private const val KEY_BYOK_MODE = "remote_byok_mode"
    private const val KEY_BYOK_AUTO_SYNC = "remote_byok_auto_sync"
    private const val KEY_BYOK_LAN_HOST_OVERRIDE = "remote_byok_lan_host_override"
    private const val MAX_DESKTOPS = 20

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
    fun extractInstanceId(raw: String?): String {
        if (raw == null) return ""
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return ""
        if (AgyNative.isAvailable()) {
            val out = AgyNative.nativeExtractInstanceId(trimmed)
            if (out != null) {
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
            val list = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val out = JSONObject()
            out.put("ok", true)
            out.put("openInApp", true)
            out.put("lastUuid", p.getString(KEY_LAST_UUID, "") ?: "")
            out.put("desktops", list)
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
            val url = if (rawUrl.isEmpty()) null else normalizeRemoteUrl(rawUrl)
            var instanceId = input.optString("instanceId", "").trim()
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

            val reqId = input.optString("id", "").trim()
            var name = input.optString("name", "").trim()
            if (name.isEmpty()) {
                val shortId = if (instanceId.length > 8) instanceId.substring(0, 8) else instanceId
                name = "Desktop ($shortId)"
            }

            val p = prefs(ctx)
            val oldList = JSONArray(p.getString(KEY_DESKTOPS, "[]") ?: "[]")
            val nextList = JSONArray()
            val now = System.currentTimeMillis()

            val entry = JSONObject()
            entry.put("id", if (reqId.isEmpty()) UUID.randomUUID().toString() else reqId)
            entry.put("name", name)
            // Upstream remote control canonical URL structure
            entry.put("url", url ?: "https://antigravity.google/remote/r/$instanceId")
            entry.put("instanceId", instanceId)
            entry.put("uuid", instanceId)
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
                if (id != null && (id == item.optString("id", "")
                        || id == item.optString("instanceId", "")
                        || id == item.optString("uuid", ""))
                ) {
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
