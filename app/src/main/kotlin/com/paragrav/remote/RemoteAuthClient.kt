package com.paragrav.remote

import android.content.Context
import android.content.SharedPreferences
import android.util.Log
import com.paragrav.oauth.OAuthTokenStore
import com.paragrav.runtime.RuntimePaths
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.ParseException
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.regex.Pattern

/**
 * Retrieves, caches, and refreshes the signed-in Google OAuth access token and
 * local Remote Control instance ID for Android's native Remote Desktop relay.
 *
 * Resolution order:
 *  1. Unexpired persisted token from [OAuthTokenStore.activeTokenFile] or
 *     cached refreshed token in private SharedPreferences (keyed by refresh-token SHA-256).
 *  2. Direct OAuth2 refresh_token exchange against oauth2.googleapis.com/token using
 *     OAuth client credentials extracted from the local language_server binary.
 *  3. Live in-memory token from local core (GetHubOAuthAccessToken with Hub auth secret).
 *  4. Core wake-up RPCs (GetUserStatus / GetAuthStatus) + retry.
 */
class RemoteAuthClient(
    context: Context?,
    private val endpointProvider: CoreEndpointProvider?,
) {

    interface CoreEndpointProvider {
        fun getCorePort(): Int
        fun getCsrfToken(): String?
        fun getHubAuthSecret(): String = ""
    }

    class AuthRequiredException(message: String) : Exception(message)

    internal class OAuthClientPair(
        @JvmField val clientId: String,
        @JvmField val clientSecret: String,
    )

    internal class RefreshResult(
        @JvmField val token: TokenSnapshot?,
        @JvmField val winningPair: OAuthClientPair?,
    )

    class TokenRefreshOutcome(
        accessToken: String?,
        @JvmField val expiryMs: Long,
        updatedTokenJson: String?,
    ) {
        @JvmField val accessToken: String = accessToken ?: ""
        @JvmField val updatedTokenJson: String = updatedTokenJson ?: ""
    }

    internal class TokenSnapshot(
        accessToken: String?,
        refreshToken: String?,
        authMethod: String?,
        @JvmField val expiryMs: Long,
    ) {
        @JvmField val accessToken: String = accessToken ?: ""
        @JvmField val refreshToken: String = refreshToken ?: ""
        @JvmField val authMethod: String = authMethod ?: ""
    }

    private class HttpResult(
        val status: Int,
        val body: String?,
    )

    private val appContext: Context? = context?.applicationContext
    private val tokenLock = Any()
    private val selfIdLock = Any()

    @Volatile
    private var cachedToken: String? = null
    private var cachedExpiryMs: Long = 0L
    private var cachedRefreshTokenHash: String = ""
    private var lastRejectedToken: String? = null
    private var cachedSelfInstanceId: String? = null
    private var selfInstanceFetchedAtMs: Long = 0L

    fun invalidate() {
        val tok = cachedToken
        cachedToken = null
        synchronized(tokenLock) {
            if (!tok.isNullOrEmpty()) {
                lastRejectedToken = tok
            }
            cachedToken = null
            cachedExpiryMs = 0L
        }
        clearPersistedRefreshedToken()
    }

    fun hasLocalAuthSession(): Boolean {
        if (!cachedToken.isNullOrEmpty()) {
            return true
        }
        return OAuthTokenStore.hasToken(appContext)
    }

    @Throws(AuthRequiredException::class, IOException::class)
    fun getAccessToken(forceRefresh: Boolean): String = synchronized(tokenLock) {
        val now = System.currentTimeMillis()
        val disk = readTokenFromStore()
        val rtHash = if (disk != null && disk.refreshToken.isNotEmpty()) {
            sha256Hex(disk.refreshToken)
        } else {
            ""
        }
        if (rtHash != cachedRefreshTokenHash) {
            cachedToken = null
            cachedExpiryMs = 0L
            lastRejectedToken = null
            cachedRefreshTokenHash = rtHash
        }

        val currentCached = cachedToken
        if (!forceRefresh && !currentCached.isNullOrEmpty()
            && (cachedExpiryMs - REFRESH_MARGIN_MS) > now
        ) {
            return currentCached
        }

        // 1. Secondary/disk check: when disk has an unexpired token or refreshed cache,
        // prefer it if hub token might be stale after a seamless account switch.
        if (disk != null && disk.accessToken.isNotEmpty()
            && (disk.expiryMs - REFRESH_MARGIN_MS) > now
            && (!forceRefresh || disk.accessToken != lastRejectedToken)
        ) {
            cachedToken = disk.accessToken
            cachedExpiryMs = disk.expiryMs
            return disk.accessToken
        }

        if (!forceRefresh && rtHash.isNotEmpty()) {
            val prefsSnap = readPersistedRefreshedToken(rtHash)
            if (prefsSnap != null && prefsSnap.accessToken.isNotEmpty()
                && (prefsSnap.expiryMs - REFRESH_MARGIN_MS) > now
                && prefsSnap.accessToken != lastRejectedToken
            ) {
                cachedToken = prefsSnap.accessToken
                cachedExpiryMs = prefsSnap.expiryMs
                return prefsSnap.accessToken
            }
        }

        // 2. Direct OAuth2 refresh_token exchange using OAuth client credentials from local core binary.
        if (disk != null && disk.refreshToken.isNotEmpty()) {
            val pairs = loadOAuthClientPairs(appContext)
            if (pairs.isNotEmpty()) {
                try {
                    val refreshed = refreshWithOAuthEndpoint(
                        GOOGLE_TOKEN_ENDPOINT, disk.refreshToken, pairs
                    )
                    val refreshedToken = refreshed?.token
                    if (refreshedToken != null
                        && refreshedToken.accessToken.isNotEmpty()
                        && refreshedToken.accessToken != lastRejectedToken
                    ) {
                        cachedToken = refreshedToken.accessToken
                        cachedExpiryMs = refreshedToken.expiryMs
                        persistRefreshedToken(rtHash, refreshedToken.accessToken, cachedExpiryMs, refreshed.winningPair)
                        return refreshedToken.accessToken
                    }
                } catch (e: AuthRequiredException) {
                    cachedToken = null
                    cachedExpiryMs = 0L
                    clearPersistedRefreshedToken()
                    throw e
                } catch (e: IOException) {
                    logWarn("Direct OAuth2 token refresh failed: ${e.message}")
                }
            }
        }

        // 3. Fallback: query live in-memory token from local core (GetHubOAuthAccessToken).
        val hub = tryGetHubOAuthToken()
        if (hub != null && hub.accessToken.isNotEmpty()
            && (!forceRefresh || hub.accessToken != lastRejectedToken)
            && ((hub.expiryMs - REFRESH_MARGIN_MS) > now || hub.accessToken != lastRejectedToken)
        ) {
            cachedToken = hub.accessToken
            cachedExpiryMs = hub.expiryMs
            return hub.accessToken
        }

        // 4. Tertiary: nudge local core auth endpoints, then re-query Hub RPC and disk store.
        triggerCoreTokenRefresh()
        val hubRetry = tryGetHubOAuthToken()
        if (hubRetry != null && hubRetry.accessToken.isNotEmpty()
            && (!forceRefresh || hubRetry.accessToken != lastRejectedToken)
        ) {
            cachedToken = hubRetry.accessToken
            cachedExpiryMs = hubRetry.expiryMs
            return hubRetry.accessToken
        }

        val refreshedDisk = readTokenFromStore()
        if (refreshedDisk != null && refreshedDisk.accessToken.isNotEmpty()) {
            val unexpired = (refreshedDisk.expiryMs - REFRESH_MARGIN_MS) > now
            val prevDiskToken = disk?.accessToken ?: ""
            val changedFromPrev = refreshedDisk.accessToken != prevDiskToken
            val notRejected = refreshedDisk.accessToken != lastRejectedToken
            if ((unexpired || changedFromPrev) && notRejected) {
                cachedToken = refreshedDisk.accessToken
                cachedExpiryMs = refreshedDisk.expiryMs
                return refreshedDisk.accessToken
            }
        }

        cachedToken = null
        cachedExpiryMs = 0L
        if (!OAuthTokenStore.hasToken(appContext)) {
            throw AuthRequiredException(
                "Sign in with Google in Paragrav Android first to use Remote Desktop."
            )
        }
        throw IOException(
            "Unable to refresh your Google session token from the local core. Tap Refresh or restart Paragrav."
        )
    }

    /**
     * Best-effort lookup of this Android device's own Remote Control instance ID
     * so discovery filters Android itself out of the Desktop list.
     */
    fun getSelfInstanceId(): String = synchronized(selfIdLock) {
        val now = System.currentTimeMillis()
        val cached = cachedSelfInstanceId
        if (cached != null && (now - selfInstanceFetchedAtMs) < 30_000L) {
            return cached
        }
        val port = endpointProvider?.getCorePort() ?: 0
        val csrf = endpointProvider?.getCsrfToken() ?: ""
        if (port <= 0 || csrf.isEmpty()) {
            return cached ?: ""
        }
        try {
            val url = "http://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/GetRemoteControlInfo"
            val res = postLocalCore(url, csrf, "{}", null, null)
            if (res.status in 200..299 && res.body != null) {
                val obj = JSONObject(res.body)
                var id = obj.optString("instanceId", "").trim()
                if (id.isEmpty()) {
                    id = obj.optString("instance_id", "").trim()
                }
                cachedSelfInstanceId = id
                selfInstanceFetchedAtMs = now
                return id
            }
        } catch (t: Throwable) {
            logDebug("GetRemoteControlInfo unavailable: ${t.message}")
        }
        return cachedSelfInstanceId ?: ""
    }

    private fun getPrefs(): SharedPreferences? =
        appContext?.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    private fun readPersistedRefreshedToken(expectedRtHash: String?): TokenSnapshot? {
        val prefs = getPrefs()
        if (prefs == null || expectedRtHash.isNullOrEmpty()) {
            return null
        }
        val storedHash = prefs.getString(PREF_RT_HASH, "") ?: ""
        if (expectedRtHash != storedHash) {
            return null
        }
        val access = prefs.getString(PREF_ACCESS_TOKEN, "") ?: ""
        val exp = prefs.getLong(PREF_EXPIRY_MS, 0L)
        if (access.isEmpty() || exp <= 0L) {
            return null
        }
        return TokenSnapshot(access, "", "", exp)
    }

    private fun persistRefreshedToken(
        rtHash: String?,
        accessToken: String,
        expiryMs: Long,
        winningPair: OAuthClientPair?,
    ) {
        val prefs = getPrefs() ?: return
        val ed = prefs.edit()
        if (!rtHash.isNullOrEmpty()) {
            ed.putString(PREF_RT_HASH, rtHash)
            ed.putString(PREF_ACCESS_TOKEN, accessToken)
            ed.putLong(PREF_EXPIRY_MS, expiryMs)
        }
        if (winningPair != null) {
            ed.putString(PREF_WINNING_ID, winningPair.clientId)
            ed.putString(PREF_WINNING_SECRET, winningPair.clientSecret)
        }
        ed.apply()
    }

    private fun clearPersistedRefreshedToken() {
        getPrefs()?.edit()
            ?.remove(PREF_RT_HASH)
            ?.remove(PREF_ACCESS_TOKEN)
            ?.remove(PREF_EXPIRY_MS)
            ?.apply()
    }

    private fun readTokenFromStore(): TokenSnapshot? {
        val ctx = appContext ?: return null
        val file = OAuthTokenStore.activeTokenFile(ctx)
        if (file == null || !file.isFile || file.length() == 0L) {
            return null
        }
        return try {
            FileInputStream(file).use { fis ->
                val raw = readAllUtf8(fis)
                if (raw.trim().isEmpty()) {
                    return null
                }
                val root = JSONObject(raw)
                val tokObj = root.optJSONObject("token") ?: return null
                var access = tokObj.optString("access_token", "").trim()
                if (access.isEmpty()) {
                    access = tokObj.optString("accessToken", "").trim()
                }
                var refresh = tokObj.optString("refresh_token", "").trim()
                if (refresh.isEmpty()) {
                    refresh = tokObj.optString("refreshToken", "").trim()
                }
                val authMethod = root.optString("auth_method", "").trim()
                if (access.isEmpty() && refresh.isEmpty()) {
                    return null
                }
                val fallbackExpiry = System.currentTimeMillis() + DEFAULT_TTL_MS
                val expiryMs = parseExpiryMillis(tokObj.opt("expiry"), fallbackExpiry)
                TokenSnapshot(access, refresh, authMethod, expiryMs)
            }
        } catch (t: Throwable) {
            logWarn("Failed to read persisted OAuth token: ${t.message}")
            null
        }
    }

    private fun triggerCoreTokenRefresh() {
        val port = endpointProvider?.getCorePort() ?: 0
        val csrf = endpointProvider?.getCsrfToken() ?: ""
        if (port <= 0 || csrf.isEmpty()) {
            return
        }
        val base = "http://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/"
        try {
            postLocalCore(base + "GetUserStatus", csrf, "{}", null, null)
        } catch (t: Throwable) {
            logDebug("Core GetUserStatus wake-up failed: ${t.message}")
        }
        try {
            postLocalCore(base + "GetAuthStatus", csrf, "{}", null, null)
        } catch (t: Throwable) {
            logDebug("Core GetAuthStatus wake-up failed: ${t.message}")
        }
    }

    private fun tryGetHubOAuthToken(): TokenSnapshot? {
        val port = endpointProvider?.getCorePort() ?: 0
        val csrf = endpointProvider?.getCsrfToken() ?: ""
        val hubSecret = endpointProvider?.getHubAuthSecret() ?: ""
        if (port <= 0 || csrf.isEmpty()) {
            return null
        }
        try {
            val url = "http://127.0.0.1:$port/exa.language_server_pb.LanguageServerService/GetHubOAuthAccessToken"
            var res = postLocalCore(url, csrf, "{}", null, hubSecret)
            if (res.status == 403) {
                res = postLocalCore(url, csrf, "{}", "http://127.0.0.1:$port", hubSecret)
            }
            if (res.status in 200..299 && res.body != null) {
                val obj = JSONObject(res.body)
                var token = obj.optString("accessToken", "").trim()
                if (token.isEmpty()) {
                    token = obj.optString("access_token", "").trim()
                }
                if (token.isNotEmpty()) {
                    val expiryMs = parseExpiryMillis(
                        obj.opt("expiry"),
                        System.currentTimeMillis() + DEFAULT_TTL_MS,
                    )
                    return TokenSnapshot(token, "", "", expiryMs)
                }
            } else {
                logWarn("GetHubOAuthAccessToken returned HTTP ${res.status}")
            }
        } catch (t: Throwable) {
            logWarn("GetHubOAuthAccessToken unavailable: ${t.message}")
        }
        return null
    }

    companion object {
        private const val TAG = "RemoteAuthClient"
        private const val REFRESH_MARGIN_MS = 60_000L
        private const val DEFAULT_TTL_MS = 10 * 60_000L
        private const val CONNECT_TIMEOUT_MS = 5000
        private const val READ_TIMEOUT_MS = 10000
        private const val GOOGLE_TOKEN_ENDPOINT = "https://oauth2.googleapis.com/token"
        private const val PREFS_NAME = "agy_remote_oauth_cache"
        private const val PREF_RT_HASH = "refreshed_rt_hash"
        private const val PREF_ACCESS_TOKEN = "refreshed_access_token"
        private const val PREF_EXPIRY_MS = "refreshed_expiry_ms"
        private const val PREF_CORE_FP = "core_fingerprint"
        private const val PREF_PAIRS_JSON = "oauth_pairs_json"
        private const val PREF_WINNING_ID = "winning_client_id"
        private const val PREF_WINNING_SECRET = "winning_client_secret"

        private val OAUTH_SCAN_LOCK = Any()
        private var cachedCoreFp: String = ""
        private var cachedCorePairs: List<OAuthClientPair>? = null

        private val CLIENT_ID_PATTERN: Pattern =
            Pattern.compile("(\\d{12,13}-[a-z0-9]{32}\\.apps\\.googleusercontent\\.com)")
        private val CLIENT_SECRET_PATTERN: Pattern =
            Pattern.compile("(GOCSPX-[A-Za-z0-9_-]{28})")

        private val UTC_TIME_ZONE: TimeZone = TimeZone.getTimeZone("UTC")

        private val ISO_UTC_FORMAT: ThreadLocal<SimpleDateFormat> = object : ThreadLocal<SimpleDateFormat>() {
            override fun initialValue(): SimpleDateFormat =
                SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US).apply {
                    timeZone = UTC_TIME_ZONE
                }
        }

        private val ISO_OFFSET_FORMAT: ThreadLocal<SimpleDateFormat> = object : ThreadLocal<SimpleDateFormat>() {
            override fun initialValue(): SimpleDateFormat =
                SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssZ", Locale.US).apply {
                    timeZone = UTC_TIME_ZONE
                }
        }

        /**
         * Parses a persisted `jetski-standalone-oauth-token` JSON string and returns a valid
         * access token, refreshing it via `oauth2.googleapis.com/token` if expired or forced.
         */
        @JvmStatic
        @Throws(AuthRequiredException::class, IOException::class)
        fun refreshTokenFromStoreJson(
            appContext: Context?,
            rawTokenJson: String?,
            forceRefresh: Boolean,
        ): TokenRefreshOutcome {
            if (rawTokenJson == null || rawTokenJson.trim().isEmpty()) {
                throw AuthRequiredException("Missing Google OAuth token JSON")
            }
            try {
                val root = JSONObject(rawTokenJson)
                val tokObj = root.optJSONObject("token")
                    ?: throw AuthRequiredException("Invalid OAuth token JSON")
                var access = tokObj.optString("access_token", "").trim()
                if (access.isEmpty()) {
                    access = tokObj.optString("accessToken", "").trim()
                }
                var refresh = tokObj.optString("refresh_token", "").trim()
                if (refresh.isEmpty()) {
                    refresh = tokObj.optString("refreshToken", "").trim()
                }
                val now = System.currentTimeMillis()
                val expiryMs = parseExpiryMillis(tokObj.opt("expiry"), 0L)
                if (!forceRefresh && access.isNotEmpty() && (expiryMs - REFRESH_MARGIN_MS) > now) {
                    return TokenRefreshOutcome(access, expiryMs, rawTokenJson)
                }
                if (refresh.isEmpty()) {
                    if (access.isNotEmpty() && !forceRefresh) {
                        return TokenRefreshOutcome(access, now + DEFAULT_TTL_MS, rawTokenJson)
                    }
                    throw AuthRequiredException("Google OAuth refresh_token is missing")
                }
                val pairs = loadOAuthClientPairs(appContext)
                if (pairs.isEmpty()) {
                    throw IOException("No OAuth client credentials available in language_server")
                }
                val refreshed = refreshWithOAuthEndpoint(GOOGLE_TOKEN_ENDPOINT, refresh, pairs)
                val refreshedToken = refreshed?.token
                if (refreshedToken == null || refreshedToken.accessToken.isEmpty()) {
                    throw IOException("OAuth token refresh returned empty access_token")
                }
                val newAccess = refreshedToken.accessToken
                val newExpiryMs = refreshedToken.expiryMs
                tokObj.put("access_token", newAccess)
                if (refreshedToken.refreshToken.isNotEmpty() && refreshedToken.refreshToken != refresh) {
                    tokObj.put("refresh_token", refreshedToken.refreshToken)
                }
                tokObj.put("expiry", ISO_UTC_FORMAT.get()!!.format(Date(newExpiryMs)))
                root.put("token", tokObj)

                val ctx = appContext?.applicationContext
                val win = refreshed.winningPair
                if (ctx != null && win != null) {
                    val prefs = ctx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    prefs.edit()
                        .putString(PREF_WINNING_ID, win.clientId)
                        .putString(PREF_WINNING_SECRET, win.clientSecret)
                        .apply()
                }
                return TokenRefreshOutcome(newAccess, newExpiryMs, root.toString())
            } catch (e: AuthRequiredException) {
                throw e
            } catch (e: IOException) {
                throw e
            } catch (t: Throwable) {
                throw IOException("Failed to parse or refresh OAuth token: ${t.message}", t)
            }
        }

        @JvmStatic
        internal fun resolveCoreBinary(appContext: Context?): File? {
            val app = appContext?.applicationContext ?: return null
            val paths = RuntimePaths(app)
            val primary = File(paths.getBinDir(), RuntimePaths.CORE_NAME)
            if (primary.isFile && primary.canRead()) {
                return primary
            }
            val legacy = File(app.filesDir, "runtime/bin/language_server")
            if (legacy.isFile && legacy.canRead()) {
                return legacy
            }
            return null
        }

        private fun loadOAuthClientPairs(appContext: Context?): List<OAuthClientPair> {
            val ordered = ArrayList<OAuthClientPair>()
            val app = appContext?.applicationContext
            val prefs = app?.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            val winId = prefs?.getString(PREF_WINNING_ID, "") ?: ""
            val winSec = prefs?.getString(PREF_WINNING_SECRET, "") ?: ""
            if (winId.isNotEmpty() && winSec.isNotEmpty()) {
                ordered.add(OAuthClientPair(winId, winSec))
            }

            val coreBin = resolveCoreBinary(app) ?: return ordered
            val fp = "${coreBin.name}:${coreBin.length()}:${coreBin.lastModified()}"
            val extracted: List<OAuthClientPair>
            synchronized(OAUTH_SCAN_LOCK) {
                val cached = cachedCorePairs
                if (fp == cachedCoreFp && !cached.isNullOrEmpty()) {
                    extracted = cached
                } else {
                    var loaded: List<OAuthClientPair> = emptyList()
                    if (prefs != null && fp == prefs.getString(PREF_CORE_FP, "")) {
                        loaded = deserializePairs(prefs.getString(PREF_PAIRS_JSON, ""))
                    }
                    if (loaded.isEmpty()) {
                        loaded = try {
                            FileInputStream(coreBin).use { fis -> extractOAuthClientPairs(fis) }
                        } catch (e: IOException) {
                            logWarn("Failed scanning ${coreBin.name} for OAuth client pairs: ${e.message}")
                            ArrayList()
                        }
                        if (prefs != null && loaded.isNotEmpty()) {
                            prefs.edit()
                                .putString(PREF_CORE_FP, fp)
                                .putString(PREF_PAIRS_JSON, serializePairs(loaded))
                                .apply()
                        }
                    }
                    if (loaded.isNotEmpty()) {
                        cachedCoreFp = fp
                        cachedCorePairs = loaded
                    }
                    extracted = loaded
                }
            }
            for (p in extracted) {
                if (p.clientId != winId || p.clientSecret != winSec) {
                    ordered.add(p)
                }
            }
            return ordered
        }

        private fun serializePairs(pairs: List<OAuthClientPair>): String {
            val arr = JSONArray()
            for (p in pairs) {
                try {
                    val o = JSONObject()
                    o.put("id", p.clientId)
                    o.put("secret", p.clientSecret)
                    arr.put(o)
                } catch (_: Throwable) {
                }
            }
            return arr.toString()
        }

        private fun deserializePairs(raw: String?): List<OAuthClientPair> {
            val out = ArrayList<OAuthClientPair>()
            if (raw.isNullOrEmpty()) {
                return out
            }
            try {
                val arr = JSONArray(raw)
                for (i in 0 until arr.length()) {
                    val o = arr.optJSONObject(i) ?: continue
                    val id = o.optString("id", "").trim()
                    val sec = o.optString("secret", "").trim()
                    if (id.isNotEmpty() && sec.isNotEmpty()) {
                        out.add(OAuthClientPair(id, sec))
                    }
                }
            } catch (_: Throwable) {
            }
            return out
        }

        /**
         * Streams a binary and extracts Google OAuth client IDs and client secrets
         * in order of appearance using bounded regexes and a 256-byte chunk overlap.
         */
        @JvmStatic
        @Throws(IOException::class)
        internal fun extractOAuthClientPairs(inStream: InputStream): List<OAuthClientPair> {
            val ids = LinkedHashSet<String>()
            val secrets = LinkedHashSet<String>()
            val chunk = ByteArray(256 * 1024)
            var tail = ""
            var n: Int
            while (inStream.read(chunk).also { n = it } != -1) {
                val text = tail + String(chunk, 0, n, StandardCharsets.ISO_8859_1)
                val idMatcher = CLIENT_ID_PATTERN.matcher(text)
                while (idMatcher.find()) {
                    idMatcher.group(1)?.let { ids.add(it) }
                }
                val secMatcher = CLIENT_SECRET_PATTERN.matcher(text)
                while (secMatcher.find()) {
                    secMatcher.group(1)?.let { secrets.add(it) }
                }
                tail = if (text.length > 256) text.substring(text.length - 256) else text
            }
            val idList = ArrayList(ids)
            val secretList = ArrayList(secrets)
            val pairs = ArrayList<OAuthClientPair>()
            val matched = minOf(idList.size, secretList.size)
            for (i in 0 until matched) {
                pairs.add(OAuthClientPair(idList[i], secretList[i]))
            }
            for (i in idList.indices) {
                for (j in secretList.indices) {
                    if (i != j) {
                        pairs.add(OAuthClientPair(idList[i], secretList[j]))
                    }
                }
            }
            return pairs
        }

        private const val DEFAULT_TRANSIENT_RETRY_DELAY_MS = 250L

        @JvmStatic
        internal fun isTransientOAuthHttpStatus(status: Int): Boolean =
            status == 429 || status == 500 || status == 502 || status == 503 || status == 504

        @JvmStatic
        @Throws(AuthRequiredException::class, IOException::class)
        internal fun refreshWithOAuthEndpoint(
            tokenEndpoint: String,
            refreshToken: String,
            pairs: List<OAuthClientPair>,
        ): RefreshResult? = refreshWithOAuthEndpoint(
            tokenEndpoint,
            refreshToken,
            pairs,
            DEFAULT_TRANSIENT_RETRY_DELAY_MS,
        )

        @JvmStatic
        @Throws(AuthRequiredException::class, IOException::class)
        internal fun refreshWithOAuthEndpoint(
            tokenEndpoint: String,
            refreshToken: String,
            pairs: List<OAuthClientPair>,
            retryDelayMs: Long,
        ): RefreshResult? {
            var lastError: IOException? = null
            for (pair in pairs) {
                if (pair.clientId.isEmpty() || pair.clientSecret.isEmpty()) {
                    continue
                }
                val form = "grant_type=refresh_token" +
                    "&refresh_token=" + URLEncoder.encode(refreshToken, "UTF-8") +
                    "&client_id=" + URLEncoder.encode(pair.clientId, "UTF-8") +
                    "&client_secret=" + URLEncoder.encode(pair.clientSecret, "UTF-8")
                for (attempt in 0..1) {
                    val res = try {
                        postForm(tokenEndpoint, form)
                    } catch (ioe: IOException) {
                        if (attempt == 0) {
                            sleepQuietly(retryDelayMs)
                            continue
                        }
                        throw ioe
                    }
                    if (res.status in 200..299 && res.body != null) {
                        try {
                            val obj = JSONObject(res.body)
                            val access = obj.optString("access_token", "").trim()
                            val rotatedRefresh = obj.optString("refresh_token", "").trim()
                            var expiresInSec = obj.optLong("expires_in", 3599L)
                            if (expiresInSec <= 0L) {
                                expiresInSec = 3599L
                            }
                            if (access.isNotEmpty()) {
                                val effectiveRefresh = if (rotatedRefresh.isNotEmpty()) {
                                    rotatedRefresh
                                } else {
                                    refreshToken
                                }
                                val expiryMs = System.currentTimeMillis() + expiresInSec * 1000L
                                return RefreshResult(
                                    TokenSnapshot(access, effectiveRefresh, "", expiryMs),
                                    pair,
                                )
                            }
                        } catch (t: Throwable) {
                            lastError = IOException("Invalid OAuth token response", t)
                        }
                        break
                    } else {
                        var errCode = ""
                        try {
                            if (!res.body.isNullOrEmpty()) {
                                errCode = JSONObject(res.body).optString("error", "").trim()
                            }
                        } catch (_: Throwable) {
                        }
                        if ("invalid_grant" == errCode) {
                            throw AuthRequiredException(
                                "Your Google session expired or was revoked. Sign in again in Paragrav."
                            )
                        }
                        if ("invalid_client" == errCode || "unauthorized_client" == errCode) {
                            break
                        }
                        val err = IOException(
                            "OAuth token endpoint returned HTTP ${res.status}" +
                                if (errCode.isEmpty()) "" else " ($errCode)"
                        )
                        if (isTransientOAuthHttpStatus(res.status)) {
                            if (attempt == 0) {
                                sleepQuietly(retryDelayMs)
                                continue
                            }
                            throw err
                        }
                        lastError = err
                        break
                    }
                }
            }
            if (lastError != null) {
                throw lastError
            }
            return null
        }

        private fun sleepQuietly(ms: Long) {
            if (ms <= 0L) return
            try {
                Thread.sleep(ms)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }

        @Throws(IOException::class)
        private fun postForm(urlStr: String, formBody: String): HttpResult {
            val conn = URL(urlStr).openConnection() as HttpURLConnection
            return try {
                conn.requestMethod = "POST"
                conn.connectTimeout = CONNECT_TIMEOUT_MS
                conn.readTimeout = READ_TIMEOUT_MS
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
                val bytes = formBody.toByteArray(StandardCharsets.UTF_8)
                conn.setFixedLengthStreamingMode(bytes.size)
                conn.outputStream.use { os -> os.write(bytes) }
                val code = conn.responseCode
                val stream = if (code in 200..399) conn.inputStream else conn.errorStream
                val body = if (stream != null) readAllUtf8(stream) else ""
                HttpResult(code, body)
            } finally {
                conn.disconnect()
            }
        }

        @Throws(IOException::class)
        private fun postLocalCore(
            urlStr: String,
            csrf: String,
            jsonBody: String,
            originHeader: String?,
            hubAuthSecret: String?,
        ): HttpResult {
            val conn = URL(urlStr).openConnection() as HttpURLConnection
            return try {
                conn.requestMethod = "POST"
                conn.connectTimeout = CONNECT_TIMEOUT_MS
                conn.readTimeout = READ_TIMEOUT_MS
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.setRequestProperty("Connect-Protocol-Version", "1")
                conn.setRequestProperty("X-Codeium-Csrf-Token", csrf)
                if (!originHeader.isNullOrEmpty()) {
                    conn.setRequestProperty("Origin", originHeader)
                }
                if (!hubAuthSecret.isNullOrEmpty()) {
                    conn.setRequestProperty("X-Codeium-Hub-Auth-Secret", hubAuthSecret)
                }
                val bytes = jsonBody.toByteArray(StandardCharsets.UTF_8)
                conn.setFixedLengthStreamingMode(bytes.size)
                conn.outputStream.use { os -> os.write(bytes) }
                val code = conn.responseCode
                val stream = if (code in 200..399) conn.inputStream else conn.errorStream
                val body = if (stream != null) readAllUtf8(stream) else ""
                HttpResult(code, body)
            } finally {
                conn.disconnect()
            }
        }

        private fun sha256Hex(input: String?): String {
            if (input.isNullOrEmpty()) {
                return ""
            }
            return try {
                val digest = MessageDigest.getInstance("SHA-256")
                    .digest(input.toByteArray(StandardCharsets.UTF_8))
                RelayCodec.bytesToHex(digest)
            } catch (_: Throwable) {
                input.hashCode().toString()
            }
        }

        @Throws(IOException::class)
        private fun readAllUtf8(inStream: InputStream): String {
            inStream.use { input ->
                val bos = ByteArrayOutputStream()
                val buf = ByteArray(8192)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    bos.write(buf, 0, n)
                }
                return String(bos.toByteArray(), StandardCharsets.UTF_8)
            }
        }

        @JvmStatic
        internal fun parseExpiryMillis(expiryVal: Any?, fallbackMs: Long): Long {
            if (expiryVal == null || expiryVal === JSONObject.NULL) {
                return fallbackMs
            }
            if (expiryVal is Number) {
                val n = expiryVal.toLong()
                return if (n > 10_000_000_000L) n else n * 1000L
            }
            if (expiryVal is JSONObject) {
                val sec = expiryVal.optLong("seconds", 0L)
                return if (sec > 0L) sec * 1000L else fallbackMs
            }
            var s = expiryVal.toString().trim()
            if (s.isEmpty()) {
                return fallbackMs
            }
            // Normalize RFC 3339 fractional seconds & timezone suffix
            val dot = s.indexOf('.')
            if (dot > 0) {
                var tzStart = -1
                for (i in dot + 1 until s.length) {
                    val c = s[i]
                    if (c == 'Z' || c == '+' || c == '-') {
                        tzStart = i
                        break
                    }
                }
                if (tzStart > dot) {
                    s = s.substring(0, dot) + s.substring(tzStart)
                }
            }
            return try {
                if (s.endsWith("Z")) {
                    ISO_UTC_FORMAT.get()!!.parse(s)?.time ?: fallbackMs
                } else {
                    if (s.length >= 6 && (s[s.length - 6] == '+' || s[s.length - 6] == '-')
                        && s[s.length - 3] == ':'
                    ) {
                        s = s.substring(0, s.length - 3) + s.substring(s.length - 2)
                    }
                    ISO_OFFSET_FORMAT.get()!!.parse(s)?.time ?: fallbackMs
                }
            } catch (_: ParseException) {
                fallbackMs
            }
        }

        private fun logWarn(msg: String) {
            try {
                Log.w(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logDebug(msg: String) {
            try {
                Log.d(TAG, msg)
            } catch (_: Throwable) {
            }
        }
    }
}
