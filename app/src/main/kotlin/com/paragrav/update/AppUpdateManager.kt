package com.paragrav.update

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.util.Log
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.util.AppFileProvider
import com.paragrav.util.Sha256
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.regex.Pattern

/**
 * Zero-dependency in-app GitHub Releases updater for Paragrav Android.
 *
 * Polls `Comzvy/Paragrav` GitHub Releases (with ETag `If-None-Match` caching),
 * selects the official `paragrav-v*-arm64.apk` asset, streams resumable HTTP
 * `Range` downloads into `cacheDir/updates/`, verifies exact byte size,
 * SHA-256 checksum (against GitHub asset digest and/or `SHA256SUMS.txt`), and
 * APK `packageName`, then hands the verified APK to the Android system package
 * installer via [AppFileProvider] only on an explicit user install tap.
 */
object AppUpdateManager {

    private const val TAG = "AppUpdateManager"

    const val REPO_OWNER = "Comzvy"
    const val REPO_NAME = "Paragrav"
    const val REPO_URL = "https://github.com/Comzvy/Paragrav"
    const val RELEASES_PAGE_URL = "https://github.com/Comzvy/Paragrav/releases"
    const val API_BASE = "https://api.github.com"

    internal const val UPDATES_CACHE_SUBDIR = "updates"
    internal const val PARTIAL_SUFFIX = ".part"
    internal const val MAX_RELEASE_JSON_BYTES = 4 * 1024 * 1024 // 4 MiB
    internal const val MAX_CHECKSUM_BYTES = 256 * 1024 // 256 KiB
    internal const val MAX_APK_DOWNLOAD_BYTES = 512L * 1024L * 1024L // 512 MiB
    internal const val MAX_REDIRECTS = 5
    internal const val MAX_DOWNLOAD_RETRIES = 5
    internal const val RETRY_BASE_DELAY_MS = 1_000L
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 20_000
    private const val PROGRESS_EMIT_INTERVAL_MS = 150L
    private const val AUTO_CHECK_MIN_INTERVAL_MS = 5L * 60L * 1000L // 5 min guard for repeated resume calls

    private const val PREFS_NAME = "paragrav_app_updater"
    private const val KEY_AUTO_CHECK = "auto_check"
    private const val KEY_INCLUDE_PRERELEASES = "include_prereleases"
    private const val KEY_LAST_CHECK_AT_MS = "last_check_at_ms"
    private const val KEY_ETAG_URL = "etag_url"
    private const val KEY_ETAG_VALUE = "etag_value"
    private const val KEY_ETAG_BODY = "etag_body"

    private val ANDROID_APK_PATTERN: Pattern = Pattern.compile(
        "^paragrav-v.*-arm64\\.apk$",
        Pattern.CASE_INSENSITIVE,
    )
    private val HEX_SHA256_PATTERN: Pattern = Pattern.compile("^[0-9a-fA-F]{64}$")

    private val ALLOWED_GITHUB_EXACT: Set<String> = setOf(
        "github.com",
        "api.github.com",
        "objects.githubusercontent.com",
        "release-assets.githubusercontent.com",
    )
    private val ALLOWED_GITHUB_SUFFIXES: Array<String> = arrayOf(
        ".github.com",
        ".githubusercontent.com",
    )

    fun interface StateListener {
        fun onStateChanged(stateJson: String)
    }

    data class ReleaseInfo(
        val tagName: String,
        val version: String,
        val name: String,
        val notes: String,
        val releaseUrl: String,
        val publishedAt: String,
        val prerelease: Boolean,
        val assetName: String,
        val assetUrl: String,
        val assetSize: Long,
        val assetSha256: String,
        val checksumsUrl: String,
    ) {
        fun toJson(): JSONObject = JSONObject().apply {
            put("tagName", tagName)
            put("version", version)
            put("name", name)
            put("notes", notes)
            put("releaseUrl", releaseUrl)
            put("publishedAt", publishedAt)
            put("prerelease", prerelease)
            put("assetName", assetName)
            put("assetUrl", assetUrl)
            put("assetSize", assetSize)
            put("assetSha256", assetSha256)
        }
    }

    data class StateSnapshot(
        val ok: Boolean = true,
        val packageName: String = "com.paragrav",
        val currentVersion: String = RuntimeConfig.APP_VERSION_NAME,
        val currentVersionCode: Int = RuntimeConfig.APP_VERSION_CODE,
        val state: String = "idle", // idle|checking|up-to-date|available|downloading|verifying|ready|error
        val checking: Boolean = false,
        val updateAvailable: Boolean = false,
        val autoCheck: Boolean = true,
        val includePrereleases: Boolean = false,
        val lastCheckAt: String = "",
        val progressPercent: Int = 0,
        val downloadedBytes: Long = 0L,
        val totalBytes: Long = 0L,
        val downloadedPath: String = "",
        val checksumVerified: Boolean = false,
        val needsInstallPermission: Boolean = false,
        val canRequestPackageInstalls: Boolean = true,
        val message: String = "",
        val lastError: String = "",
        val latestRelease: ReleaseInfo? = null,
    ) {
        fun toJsonString(): String = JSONObject().apply {
            put("ok", ok)
            put("platform", "android")
            put("packageName", packageName)
            put("currentVersion", currentVersion)
            put("currentVersionCode", currentVersionCode)
            put("state", state)
            put("checking", checking)
            put("updateAvailable", updateAvailable)
            put("autoCheck", autoCheck)
            put("includePrereleases", includePrereleases)
            put("lastCheckAt", lastCheckAt)
            put("progressPercent", progressPercent)
            put("downloadedBytes", downloadedBytes)
            put("totalBytes", totalBytes)
            put("downloadedPath", downloadedPath)
            put("checksumVerified", checksumVerified)
            put("needsInstallPermission", needsInstallPermission)
            put("canRequestPackageInstalls", canRequestPackageInstalls)
            put("message", message)
            put("lastError", lastError)
            if (latestRelease != null) {
                put("latestRelease", latestRelease.toJson())
            } else {
                put("latestRelease", JSONObject.NULL)
            }
        }.toString()
    }

    internal interface PrefsBackend {
        fun getAutoCheck(): Boolean
        fun setAutoCheck(value: Boolean)
        fun getIncludePrereleases(): Boolean
        fun setIncludePrereleases(value: Boolean)
        fun getLastCheckAtMs(): Long
        fun setLastCheckAtMs(ms: Long)
        fun getCachedEtag(url: String): String?
        fun getCachedBody(url: String): String?
        fun saveEtagCache(url: String, etag: String, body: String)
        fun clearEtagCache()
    }

    private class AndroidPrefsBackend(context: Context) : PrefsBackend {
        private val prefs: SharedPreferences =
            context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

        override fun getAutoCheck(): Boolean = prefs.getBoolean(KEY_AUTO_CHECK, true)
        override fun setAutoCheck(value: Boolean) {
            prefs.edit().putBoolean(KEY_AUTO_CHECK, value).apply()
        }

        override fun getIncludePrereleases(): Boolean = prefs.getBoolean(KEY_INCLUDE_PRERELEASES, false)
        override fun setIncludePrereleases(value: Boolean) {
            prefs.edit().putBoolean(KEY_INCLUDE_PRERELEASES, value).apply()
        }

        override fun getLastCheckAtMs(): Long = prefs.getLong(KEY_LAST_CHECK_AT_MS, 0L)
        override fun setLastCheckAtMs(ms: Long) {
            prefs.edit().putLong(KEY_LAST_CHECK_AT_MS, ms).apply()
        }

        override fun getCachedEtag(url: String): String? {
            if (prefs.getString(KEY_ETAG_URL, null) != url) return null
            return prefs.getString(KEY_ETAG_VALUE, null)
        }

        override fun getCachedBody(url: String): String? {
            if (prefs.getString(KEY_ETAG_URL, null) != url) return null
            return prefs.getString(KEY_ETAG_BODY, null)
        }

        override fun saveEtagCache(url: String, etag: String, body: String) {
            if (body.length > 512 * 1024) {
                // Keep SharedPreferences lean; skip caching abnormally huge release bodies.
                return
            }
            prefs.edit()
                .putString(KEY_ETAG_URL, url)
                .putString(KEY_ETAG_VALUE, etag)
                .putString(KEY_ETAG_BODY, body)
                .apply()
        }

        override fun clearEtagCache() {
            prefs.edit()
                .remove(KEY_ETAG_URL)
                .remove(KEY_ETAG_VALUE)
                .remove(KEY_ETAG_BODY)
                .apply()
        }
    }

    internal data class HttpFetchResult(
        val statusCode: Int,
        val body: String,
        val etag: String?,
    )

    internal class UpdaterEngine(
        private val apiBase: String = API_BASE,
        private val repoOwner: String = REPO_OWNER,
        private val repoName: String = REPO_NAME,
        private val currentVersionProvider: () -> String = { RuntimeConfig.APP_VERSION_NAME },
        private val currentVersionCodeProvider: () -> Int = { RuntimeConfig.APP_VERSION_CODE },
        private val urlValidator: (String?) -> Boolean = ::isAllowedGitHubUrl,
        private val archivePackageResolver: (File) -> String? = { null },
        private val archiveSecurityVerifier: ((File, String) -> String?)? = null,
        private val sleepFn: (Long) -> Unit = { ms -> Thread.sleep(ms) },
        private val nowMsProvider: () -> Long = { System.currentTimeMillis() },
    ) {
        private val lock = Any()
        private val listeners = CopyOnWriteArrayList<StateListener>()
        private val executor: ExecutorService = Executors.newCachedThreadPool { r ->
            Thread(r, "paragrav-app-updater").apply { isDaemon = true }
        }

        @Volatile
        private var activeDownloadFuture: Future<*>? = null

        @Volatile
        private var activeCheckFuture: Future<*>? = null

        @Volatile
        private var activeDownloadConn: HttpURLConnection? = null

        private val downloadCancelled = AtomicBoolean(false)
        private val downloadGeneration = AtomicLong(0L)
        private val startupCheckedThisSession = AtomicBoolean(false)

        private var snapshot: StateSnapshot = StateSnapshot(
            currentVersion = normalizeVersion(currentVersionProvider()),
            currentVersionCode = currentVersionCodeProvider(),
        )

        fun addListener(listener: StateListener) {
            if (!listeners.contains(listener)) {
                listeners.add(listener)
            }
        }

        fun removeListener(listener: StateListener) {
            listeners.remove(listener)
        }

        fun getStateJson(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
        ): String {
            val snap = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                snapshot
            }
            return snap.toJsonString()
        }

        fun clearStaleCache(cacheDir: File) {
            val isBusyOrReady = synchronized(lock) {
                snapshot.state == "downloading" || snapshot.state == "verifying" || snapshot.state == "ready"
            }
            if (isBusyOrReady) return
            val dir = File(cacheDir, UPDATES_CACHE_SUBDIR)
            if (!dir.isDirectory) return
            val files = dir.listFiles() ?: return
            for (f in files) {
                // Keep `.part` files so interrupted downloads resume across launches.
                if (!f.name.endsWith(PARTIAL_SUFFIX)) {
                    try {
                        f.delete()
                    } catch (_: Throwable) {
                    }
                }
            }
        }

        fun onAppStartup(
            prefs: PrefsBackend?,
            cacheDir: File,
            packageName: String,
            canRequestInstalls: Boolean,
        ) {
            executor.execute {
                clearStaleCache(cacheDir)
            }
            val shouldCheck = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                snapshot.autoCheck && startupCheckedThisSession.compareAndSet(false, true)
            }
            if (shouldCheck) {
                checkAsync(prefs, packageName, canRequestInstalls, force = false)
            }
        }

        fun onHostResumed(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
        ) {
            val emitJson: String? = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                if (snapshot.needsInstallPermission && canRequestInstalls) {
                    snapshot = snapshot.copy(
                        needsInstallPermission = false,
                        canRequestPackageInstalls = true,
                        message = if (snapshot.state == "ready" && snapshot.latestRelease != null) {
                            "Update v${snapshot.latestRelease!!.version} verified and ready to install."
                        } else {
                            snapshot.message
                        },
                    )
                    snapshot.toJsonString()
                } else {
                    null
                }
            }
            if (emitJson != null) {
                emitState(emitJson)
            }
        }

        fun updatePrefs(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
            prefsJson: String?,
        ): String {
            var prereleaseChanged = false
            val outJson = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                if (!prefsJson.isNullOrBlank()) {
                    val obj = try {
                        JSONObject(prefsJson)
                    } catch (_: Exception) {
                        return snapshot.copy(ok = false, lastError = "Invalid preferences JSON").toJsonString()
                    }
                    var nextAuto = snapshot.autoCheck
                    var nextPre = snapshot.includePrereleases
                    if (obj.has("autoCheck")) {
                        nextAuto = obj.optBoolean("autoCheck", nextAuto)
                        prefs?.setAutoCheck(nextAuto)
                    }
                    if (obj.has("includePrereleases")) {
                        val candidate = obj.optBoolean("includePrereleases", nextPre)
                        if (candidate != nextPre) {
                            prereleaseChanged = true
                            nextPre = candidate
                            prefs?.setIncludePrereleases(nextPre)
                            prefs?.clearEtagCache()
                        }
                    }
                    snapshot = snapshot.copy(
                        ok = true,
                        autoCheck = nextAuto,
                        includePrereleases = nextPre,
                    )
                }
                snapshot.toJsonString()
            }
            emitState(outJson)
            if (prereleaseChanged) {
                checkAsync(prefs, packageName, canRequestInstalls, force = true)
            }
            return outJson
        }

        fun checkAsync(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
            force: Boolean,
        ): String {
            val startJson: String? = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                if (snapshot.checking || snapshot.state == "downloading" || snapshot.state == "verifying") {
                    return snapshot.toJsonString()
                }
                val lastMs = prefs?.getLastCheckAtMs() ?: 0L
                val now = nowMsProvider()
                if (!force && lastMs > 0L && (now - lastMs) < AUTO_CHECK_MIN_INTERVAL_MS && snapshot.latestRelease != null) {
                    return snapshot.toJsonString()
                }
                snapshot = snapshot.copy(
                    ok = true,
                    checking = true,
                    state = if (snapshot.state == "ready") "ready" else "checking",
                    lastError = "",
                    message = "Checking GitHub Releases...",
                )
                snapshot.toJsonString()
            }
            if (startJson != null) {
                emitState(startJson)
            }
            activeCheckFuture = executor.submit {
                runCheckBlocking(prefs, packageName, canRequestInstalls)
            }
            return synchronized(lock) { snapshot.toJsonString() }
        }

        internal fun runCheckBlocking(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
        ): StateSnapshot {
            val includePre = synchronized(lock) {
                syncPrefsIntoSnapshotLocked(prefs, packageName, canRequestInstalls)
                snapshot.includePrereleases
            }
            val currentVer = normalizeVersion(currentVersionProvider())
            val nowMs = nowMsProvider()
            val checkedIso = formatIsoUtc(nowMs)

            return try {
                val release = fetchBestRelease(prefs, includePre)
                prefs?.setLastCheckAtMs(nowMs)

                val updated = synchronized(lock) {
                    val prevReadyPath = snapshot.downloadedPath
                    val prevReadyVer = snapshot.latestRelease?.version ?: ""
                    if (release == null) {
                        snapshot = snapshot.copy(
                            ok = true,
                            checking = false,
                            updateAvailable = false,
                            state = "up-to-date",
                            lastCheckAt = checkedIso,
                            lastError = "",
                            message = "No published GitHub Releases found yet.",
                            latestRelease = null,
                        )
                    } else if (isNewerVersion(release.version, currentVer)) {
                        val stillReady = snapshot.state == "ready" &&
                            prevReadyVer == release.version &&
                            prevReadyPath.isNotEmpty() &&
                            File(prevReadyPath).isFile
                        snapshot = snapshot.copy(
                            ok = true,
                            checking = false,
                            updateAvailable = true,
                            state = if (stillReady) "ready" else "available",
                            lastCheckAt = checkedIso,
                            lastError = "",
                            downloadedPath = if (stillReady) prevReadyPath else "",
                            checksumVerified = stillReady,
                            progressPercent = if (stillReady) 100 else 0,
                            message = if (stillReady) {
                                "Update v${release.version} verified and ready to install."
                            } else {
                                "Paragrav v${release.version} is available."
                            },
                            latestRelease = release,
                        )
                    } else {
                        snapshot = snapshot.copy(
                            ok = true,
                            checking = false,
                            updateAvailable = false,
                            state = "up-to-date",
                            lastCheckAt = checkedIso,
                            lastError = "",
                            downloadedPath = "",
                            checksumVerified = false,
                            progressPercent = 0,
                            downloadedBytes = 0L,
                            totalBytes = 0L,
                            message = "You are on the latest version (v$currentVer).",
                            latestRelease = release,
                        )
                    }
                    snapshot
                }
                emitState(updated.toJsonString())
                updated
            } catch (e: Exception) {
                val errMsg = (e.message ?: e.javaClass.simpleName).trim().ifEmpty { "Update check failed" }
                safeLogW("Update check failed: $errMsg")
                val failed = synchronized(lock) {
                    snapshot = snapshot.copy(
                        ok = false,
                        checking = false,
                        state = if (snapshot.updateAvailable) "available" else "error",
                        lastCheckAt = checkedIso,
                        lastError = errMsg,
                        message = errMsg,
                    )
                    snapshot
                }
                emitState(failed.toJsonString())
                failed
            }
        }

        private fun fetchBestRelease(prefs: PrefsBackend?, includePrereleases: Boolean): ReleaseInfo? {
            val baseRepo = "${apiBase.trimEnd('/')}/repos/$repoOwner/$repoName"
            val primaryUrl = if (includePrereleases) {
                "$baseRepo/releases?per_page=15"
            } else {
                "$baseRepo/releases/latest"
            }
            val primaryRes = fetchTextWithEtag(primaryUrl, prefs, MAX_RELEASE_JSON_BYTES)
            if (primaryRes.statusCode == 404) {
                if (!includePrereleases) {
                    // Fallback to recent releases list in case `/releases/latest` is absent.
                    val listRes = fetchTextWithEtag("$baseRepo/releases?per_page=15", prefs, MAX_RELEASE_JSON_BYTES)
                    if (listRes.statusCode == 404) return null
                    if (listRes.statusCode !in 200..299) {
                        throw IOException("GitHub API returned HTTP ${listRes.statusCode}")
                    }
                    return resolveChecksumsIfNeeded(selectReleaseCandidate(listRes.body, includePrereleases = false))
                }
                return null
            }
            if (primaryRes.statusCode == 403 || primaryRes.statusCode == 429) {
                throw IOException("GitHub API rate limit reached (HTTP ${primaryRes.statusCode}). Try again later.")
            }
            if (primaryRes.statusCode !in 200..299) {
                throw IOException("GitHub API returned HTTP ${primaryRes.statusCode}")
            }

            var candidate = selectReleaseCandidate(primaryRes.body, includePrereleases)
            // Obtainium-style fallbackToOlderReleases: if latest release lacks an Android APK asset yet,
            // inspect recent releases for the newest release that ships paragrav-v*-arm64.apk.
            if (!includePrereleases && (candidate == null || candidate.assetUrl.isEmpty())) {
                val listRes = fetchTextWithEtag("$baseRepo/releases?per_page=15", prefs, MAX_RELEASE_JSON_BYTES)
                if (listRes.statusCode in 200..299) {
                    val fallback = selectReleaseCandidate(listRes.body, includePrereleases = false)
                    if (fallback != null && fallback.assetUrl.isNotEmpty()) {
                        candidate = fallback
                    }
                }
            }
            return resolveChecksumsIfNeeded(candidate)
        }

        private fun resolveChecksumsIfNeeded(candidate: ReleaseInfo?): ReleaseInfo? {
            if (candidate == null || candidate.assetName.isEmpty()) return candidate
            if (candidate.assetSha256.isNotEmpty() || candidate.checksumsUrl.isEmpty()) return candidate
            return try {
                val res = fetchTextWithEtag(candidate.checksumsUrl, null, MAX_CHECKSUM_BYTES)
                if (res.statusCode in 200..299) {
                    val sha = parseSha256Sums(res.body, candidate.assetName)
                    if (!sha.isNullOrEmpty()) {
                        return candidate.copy(assetSha256 = sha)
                    }
                }
                candidate
            } catch (_: Exception) {
                candidate
            }
        }

        fun startDownloadAsync(
            cacheDir: File,
            packageName: String,
            canRequestInstalls: Boolean,
        ): String {
            val release: ReleaseInfo
            val startedJson = synchronized(lock) {
                val rel = snapshot.latestRelease
                if (rel == null || !snapshot.updateAvailable) {
                    return snapshot.copy(ok = false, lastError = "No update available to download.").toJsonString()
                }
                if (rel.assetUrl.isEmpty()) {
                    return snapshot.copy(
                        ok = false,
                        lastError = "This release has no matching Android ARM64 APK asset.",
                    ).toJsonString()
                }
                if (snapshot.state == "downloading" || snapshot.state == "verifying") {
                    return snapshot.toJsonString()
                }
                if (snapshot.state == "ready" && snapshot.downloadedPath.isNotEmpty() && File(snapshot.downloadedPath).isFile) {
                    return snapshot.toJsonString()
                }
                release = rel
                val jobGen = downloadGeneration.incrementAndGet()
                downloadCancelled.set(false)
                snapshot = snapshot.copy(
                    ok = true,
                    packageName = packageName,
                    canRequestPackageInstalls = canRequestInstalls,
                    state = "downloading",
                    progressPercent = 0,
                    downloadedBytes = 0L,
                    totalBytes = rel.assetSize.coerceAtLeast(0L),
                    checksumVerified = false,
                    needsInstallPermission = false,
                    lastError = "",
                    message = "Downloading Paragrav v${rel.version}...",
                )
                jobGen to snapshot.toJsonString()
            }.let { (jobGen, json) ->
                emitState(json)
                val prevFuture = activeDownloadFuture
                activeDownloadFuture = executor.submit {
                    try {
                        prevFuture?.get()
                    } catch (_: Throwable) {
                    }
                    if (downloadGeneration.get() != jobGen || downloadCancelled.get()) {
                        return@submit
                    }
                    runDownloadBlocking(release, cacheDir, packageName, canRequestInstalls, jobGen)
                }
                return json
            }
        }

        internal fun runDownloadBlocking(
            release: ReleaseInfo,
            cacheDir: File,
            packageName: String,
            canRequestInstalls: Boolean,
            jobGen: Long = downloadGeneration.incrementAndGet(),
        ): StateSnapshot {
            val isJobCancelled = { downloadCancelled.get() || downloadGeneration.get() != jobGen }
            val updatesDir = File(cacheDir, UPDATES_CACHE_SUBDIR).apply { mkdirs() }
            val safeFileName = sanitizeApkFileName(release.assetName, release.version)
            val target = File(updatesDir, safeFileName)
            val partial = File(updatesDir, safeFileName + PARTIAL_SUFFIX)
            val etagFile = File(updatesDir, safeFileName + PARTIAL_SUFFIX + ".etag")

            // Drop any leftover APK / partial file belonging to a different version.
            updatesDir.listFiles()?.forEach { f ->
                if (f != partial && f != etagFile) {
                    try {
                        f.delete()
                    } catch (_: Throwable) {
                    }
                }
            }

            var attempt = 0
            while (true) {
                try {
                    val completed = transferResumable(release.assetUrl, partial, etagFile, release.assetSize, isJobCancelled)
                    if (!completed || isJobCancelled()) {
                        return finishCancelled(jobGen)
                    }

                    // Transition to verifying phase before SHA-256 + package inspection.
                    val verifyingJson = synchronized(lock) {
                        snapshot = snapshot.copy(
                            state = "verifying",
                            progressPercent = 100,
                            message = "Verifying SHA-256 checksum & APK package...",
                        )
                        snapshot.toJsonString()
                    }
                    emitState(verifyingJson)

                    // Ensure we have a checksum from SHA256SUMS.txt if GitHub API digest was absent.
                    var expectedSha = release.assetSha256
                    if (expectedSha.isEmpty() && release.checksumsUrl.isNotEmpty()) {
                        try {
                            val sumRes = fetchTextWithEtag(release.checksumsUrl, null, MAX_CHECKSUM_BYTES)
                            if (sumRes.statusCode in 200..299) {
                                expectedSha = parseSha256Sums(sumRes.body, release.assetName).orEmpty()
                            }
                        } catch (_: Exception) {
                        }
                    }

                    val archivePkg = try {
                        archivePackageResolver(partial)
                    } catch (_: Throwable) {
                        null
                    }
                    val verifyErr = verifyDownloadedApk(
                        file = partial,
                        expectedSize = release.assetSize,
                        expectedSha256 = expectedSha.ifEmpty { null },
                        archivePackageName = archivePkg,
                        expectedPackageName = packageName,
                    ) ?: archiveSecurityVerifier?.invoke(partial, packageName)
                    if (verifyErr != null) {
                        try {
                            partial.delete()
                            etagFile.delete()
                        } catch (_: Throwable) {
                        }
                        return finishDownloadError(verifyErr)
                    }

                    if (target.exists()) {
                        target.delete()
                    }
                    if (!partial.renameTo(target)) {
                        throw IOException("Failed to finalize downloaded APK")
                    }
                    try {
                        etagFile.delete()
                    } catch (_: Throwable) {
                    }

                    val ready = synchronized(lock) {
                        snapshot = snapshot.copy(
                            ok = true,
                            packageName = packageName,
                            canRequestPackageInstalls = canRequestInstalls,
                            state = "ready",
                            progressPercent = 100,
                            downloadedBytes = target.length(),
                            totalBytes = if (release.assetSize > 0L) release.assetSize else target.length(),
                            downloadedPath = target.absolutePath,
                            checksumVerified = expectedSha.isNotEmpty(),
                            needsInstallPermission = false,
                            lastError = "",
                            message = "Update v${release.version} verified and ready to install.",
                            latestRelease = if (expectedSha.isNotEmpty() && release.assetSha256.isEmpty()) {
                                release.copy(assetSha256 = expectedSha)
                            } else {
                                release
                            },
                        )
                        snapshot
                    }
                    emitState(ready.toJsonString())
                    return ready
                } catch (e: IOException) {
                    if (isJobCancelled()) {
                        return finishCancelled(jobGen)
                    }
                    attempt++
                    if (attempt > MAX_DOWNLOAD_RETRIES) {
                        return finishDownloadError(e.message ?: "Download failed")
                    }
                    try {
                        sleepFn(RETRY_BASE_DELAY_MS shl (attempt - 1))
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                        return finishCancelled(jobGen)
                    }
                } catch (e: Exception) {
                    if (isJobCancelled()) {
                        return finishCancelled(jobGen)
                    }
                    return finishDownloadError(e.message ?: "Download failed")
                }
            }
        }

        private fun transferResumable(
            url: String,
            partial: File,
            etagFile: File,
            expectedSize: Long,
            isJobCancelled: () -> Boolean,
        ): Boolean {
            if (isJobCancelled()) return false
            val have = if (partial.isFile) partial.length() else 0L
            if (have > MAX_APK_DOWNLOAD_BYTES || (expectedSize > 0L && have > expectedSize)) {
                partial.delete()
                etagFile.delete()
                throw IOException("Partial download size exceeded expected bounds; restarting")
            }

            val headers = LinkedHashMap<String, String>()
            headers["Accept-Encoding"] = "identity"
            headers["User-Agent"] = "Paragrav-Android/${normalizeVersion(currentVersionProvider())}"
            if (have > 0L) {
                headers["Range"] = "bytes=$have-"
                val savedEtag = try {
                    if (etagFile.isFile) etagFile.readText(StandardCharsets.UTF_8).trim() else ""
                } catch (_: Throwable) {
                    ""
                }
                if (savedEtag.isNotEmpty() && !savedEtag.startsWith("W/")) {
                    headers["If-Range"] = savedEtag
                }
            }

            val conn = openValidatedConnection(url, headers)
            activeDownloadConn = conn
            try {
                if (isJobCancelled()) return false
                val code = conn.responseCode
                if (code == 416) {
                    val total = parseContentRangeTotal(conn.getHeaderField("Content-Range"))
                    if (total != null && total == have && have > 0L) {
                        return true
                    }
                    partial.delete()
                    etagFile.delete()
                    throw IOException("Server rejected byte range; restarting download")
                }
                if (isTransientStatus(code)) {
                    throw IOException("Download interrupted: HTTP $code")
                }
                if (code !in 200..299) {
                    throw IllegalStateException("Download failed: HTTP $code")
                }

                val respEtag = conn.getHeaderField("ETag")?.trim().orEmpty()
                if (respEtag.isNotEmpty() && !respEtag.startsWith("W/")) {
                    try {
                        etagFile.writeText(respEtag, StandardCharsets.UTF_8)
                    } catch (_: Throwable) {
                    }
                }

                val resumed = code == 206 && have > 0L
                if (resumed) {
                    val rangeStart = parseContentRangeStart(conn.getHeaderField("Content-Range"))
                    if (rangeStart != have) {
                        partial.delete()
                        etagFile.delete()
                        throw IOException("Server resumed from unexpected offset")
                    }
                }

                val offset = if (resumed) have else 0L
                val remaining = parseContentLength(conn)
                val total = when {
                    remaining > 0L -> offset + remaining
                    expectedSize > 0L -> expectedSize
                    else -> 0L
                }
                if (total > MAX_APK_DOWNLOAD_BYTES) {
                    throw IllegalStateException("APK size exceeds 512 MiB safety limit")
                }

                var written = offset
                var lastEmitMs = 0L
                var lastEmitPct = -1

                conn.inputStream.use { input ->
                    FileOutputStream(partial, resumed).use { output ->
                        val buffer = ByteArray(64 * 1024)
                        while (true) {
                            if (isJobCancelled()) return false
                            val read = input.read(buffer)
                            if (read == -1) break
                            if (read > 0) {
                                written += read
                                if (written > MAX_APK_DOWNLOAD_BYTES) {
                                    throw IllegalStateException("Download exceeded 512 MiB safety limit")
                                }
                                output.write(buffer, 0, read)
                                val pct = if (total > 0L) {
                                    ((written * 100L) / total).toInt().coerceIn(0, 100)
                                } else {
                                    0
                                }
                                val now = nowMsProvider()
                                if (pct != lastEmitPct && (now - lastEmitMs >= PROGRESS_EMIT_INTERVAL_MS || pct == 100)) {
                                    lastEmitMs = now
                                    lastEmitPct = pct
                                    val progressJson = synchronized(lock) {
                                        if (isJobCancelled()) return false
                                        snapshot = snapshot.copy(
                                            state = "downloading",
                                            progressPercent = pct,
                                            downloadedBytes = written,
                                            totalBytes = total,
                                            message = if (total > 0L) {
                                                "Downloading update ($pct%)..."
                                            } else {
                                                "Downloading update..."
                                            },
                                        )
                                        snapshot.toJsonString()
                                    }
                                    emitState(progressJson)
                                }
                            }
                        }
                    }
                }
                if (total > 0L && written != total) {
                    throw IOException("Connection closed early ($written / $total bytes)")
                }
                return true
            } finally {
                activeDownloadConn = null
                try {
                    conn.disconnect()
                } catch (_: Throwable) {
                }
            }
        }

        fun cancelDownload(): String {
            downloadGeneration.incrementAndGet()
            downloadCancelled.set(true)
            try {
                activeDownloadConn?.disconnect()
            } catch (_: Throwable) {
            }
            return finishCancelled(downloadGeneration.get()).toJsonString()
        }

        private fun finishCancelled(jobGen: Long): StateSnapshot {
            val cancelled = synchronized(lock) {
                if (downloadGeneration.get() != jobGen) {
                    return snapshot
                }
                val rel = snapshot.latestRelease
                snapshot = snapshot.copy(
                    ok = true,
                    state = if (rel != null && snapshot.updateAvailable) "available" else "idle",
                    progressPercent = 0,
                    lastError = "",
                    message = if (rel != null && snapshot.updateAvailable) {
                        "Download paused. Tap Download to resume v${rel.version}."
                    } else {
                        "Download cancelled."
                    },
                )
                snapshot
            }
            emitState(cancelled.toJsonString())
            return cancelled
        }

        private fun finishDownloadError(errMsg: String): StateSnapshot {
            safeLogW("Update download failed: $errMsg")
            val failed = synchronized(lock) {
                snapshot = snapshot.copy(
                    ok = false,
                    state = "error",
                    lastError = errMsg,
                    message = errMsg,
                )
                snapshot
            }
            emitState(failed.toJsonString())
            return failed
        }

        fun resolveReadyApkForInstall(cacheDir: File, expectedPackageName: String): Pair<File?, String?> {
            val snap = synchronized(lock) { snapshot }
            if (snap.state != "ready" || snap.downloadedPath.isEmpty()) {
                return null to "No verified update APK is ready to install."
            }
            val updatesRoot = File(cacheDir, UPDATES_CACHE_SUBDIR).canonicalFile
            val candidate = File(snap.downloadedPath).canonicalFile
            val rootPrefix = updatesRoot.path + File.separator
            if (!candidate.path.startsWith(rootPrefix) || !candidate.isFile) {
                return null to "Downloaded update file is no longer available. Please download again."
            }
            val archivePkg = try {
                archivePackageResolver(candidate)
            } catch (_: Throwable) {
                null
            }
            if (archivePkg == null || archivePkg != expectedPackageName) {
                try {
                    candidate.delete()
                } catch (_: Throwable) {
                }
                val reason = if (archivePkg == null) {
                    "Downloaded file is not a valid Android APK archive"
                } else {
                    "Downloaded APK is for $archivePkg, not $expectedPackageName"
                }
                finishDownloadError(reason)
                return null to reason
            }
            return candidate to null
        }

        fun markNeedsInstallPermission(needsPermission: Boolean, canRequestInstalls: Boolean, message: String): String {
            val out = synchronized(lock) {
                snapshot = snapshot.copy(
                    ok = true,
                    needsInstallPermission = needsPermission,
                    canRequestPackageInstalls = canRequestInstalls,
                    lastError = "",
                    message = message,
                )
                snapshot.toJsonString()
            }
            emitState(out)
            return out
        }

        fun markInstallFailed(errMsg: String): String {
            val out = synchronized(lock) {
                snapshot = snapshot.copy(
                    ok = false,
                    lastError = errMsg,
                    message = errMsg,
                )
                snapshot.toJsonString()
            }
            emitState(out)
            return out
        }

        private fun fetchTextWithEtag(url: String, prefs: PrefsBackend?, maxBytes: Int): HttpFetchResult {
            val headers = LinkedHashMap<String, String>()
            headers["Accept"] = "application/vnd.github+json"
            headers["X-GitHub-Api-Version"] = "2022-11-28"
            headers["User-Agent"] = "Paragrav-Android/${normalizeVersion(currentVersionProvider())}"
            val cachedEtag = prefs?.getCachedEtag(url)
            val cachedBody = prefs?.getCachedBody(url)
            if (!cachedEtag.isNullOrEmpty() && !cachedBody.isNullOrEmpty()) {
                headers["If-None-Match"] = cachedEtag
            }

            val conn = openValidatedConnection(url, headers)
            try {
                val code = conn.responseCode
                if (code == 304 && !cachedBody.isNullOrEmpty()) {
                    return HttpFetchResult(200, cachedBody, cachedEtag)
                }
                val stream: InputStream? = if (code in 200..299) conn.inputStream else conn.errorStream
                val bytes = if (stream != null) readAllBounded(stream, maxBytes) else ByteArray(0)
                val body = String(bytes, StandardCharsets.UTF_8)
                val etag = conn.getHeaderField("ETag")?.trim()?.takeIf { it.isNotEmpty() }
                if (code in 200..299 && etag != null && prefs != null) {
                    prefs.saveEtagCache(url, etag, body)
                }
                return HttpFetchResult(code, body, etag)
            } finally {
                try {
                    conn.disconnect()
                } catch (_: Throwable) {
                }
            }
        }

        private fun openValidatedConnection(
            initialUrl: String,
            headers: Map<String, String>,
        ): HttpURLConnection {
            var currentUrl = initialUrl
            var redirects = 0
            while (true) {
                if (!urlValidator(currentUrl)) {
                    throw SecurityException("Blocked untrusted updater URL host")
                }
                val conn = (URL(currentUrl).openConnection() as HttpURLConnection).apply {
                    instanceFollowRedirects = false
                    requestMethod = "GET"
                    connectTimeout = CONNECT_TIMEOUT_MS
                    readTimeout = READ_TIMEOUT_MS
                    useCaches = false
                    for ((k, v) in headers) {
                        setRequestProperty(k, v)
                    }
                }
                val code = conn.responseCode
                if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
                    val location = conn.getHeaderField("Location")?.trim()
                    conn.disconnect()
                    if (location.isNullOrEmpty()) {
                        throw IOException("Redirect without Location header")
                    }
                    redirects++
                    if (redirects > MAX_REDIRECTS) {
                        throw IOException("Too many redirects while contacting GitHub")
                    }
                    currentUrl = URI(currentUrl).resolve(location).toString()
                    continue
                }
                return conn
            }
        }

        private fun syncPrefsIntoSnapshotLocked(
            prefs: PrefsBackend?,
            packageName: String,
            canRequestInstalls: Boolean,
        ) {
            val auto = prefs?.getAutoCheck() ?: snapshot.autoCheck
            val pre = prefs?.getIncludePrereleases() ?: snapshot.includePrereleases
            val lastMs = prefs?.getLastCheckAtMs() ?: 0L
            val lastIso = if (lastMs > 0L) formatIsoUtc(lastMs) else snapshot.lastCheckAt
            snapshot = snapshot.copy(
                packageName = packageName,
                currentVersion = normalizeVersion(currentVersionProvider()),
                currentVersionCode = currentVersionCodeProvider(),
                autoCheck = auto,
                includePrereleases = pre,
                lastCheckAt = lastIso,
                canRequestPackageInstalls = canRequestInstalls,
            )
        }

        private fun emitState(json: String) {
            for (listener in listeners) {
                try {
                    listener.onStateChanged(json)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private val defaultEngineLock = Any()

    @Volatile
    private var defaultEngine: UpdaterEngine? = null

    private fun engineFor(context: Context): UpdaterEngine {
        val existing = defaultEngine
        if (existing != null) return existing
        return synchronized(defaultEngineLock) {
            defaultEngine ?: UpdaterEngine(
                archivePackageResolver = { file -> resolveArchivePackageName(context.applicationContext, file) },
                archiveSecurityVerifier = { file, expectedPkg ->
                    verifyArchiveSigningAndVersion(context.applicationContext, file, expectedPkg)
                },
            ).also { defaultEngine = it }
        }
    }

    @JvmStatic
    fun addStateListener(context: Context, listener: StateListener) {
        engineFor(context).addListener(listener)
    }

    @JvmStatic
    fun removeStateListener(context: Context, listener: StateListener) {
        engineFor(context).removeListener(listener)
    }

    @JvmStatic
    fun onAppStartup(context: Context) {
        val appCtx = context.applicationContext ?: context
        engineFor(appCtx).onAppStartup(
            prefs = AndroidPrefsBackend(appCtx),
            cacheDir = appCtx.cacheDir,
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
        )
    }

    @JvmStatic
    fun onHostResumed(context: Context) {
        val appCtx = context.applicationContext ?: context
        engineFor(appCtx).onHostResumed(
            prefs = AndroidPrefsBackend(appCtx),
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
        )
    }

    @JvmStatic
    fun getStateJson(context: Context): String {
        val appCtx = context.applicationContext ?: context
        return engineFor(appCtx).getStateJson(
            prefs = AndroidPrefsBackend(appCtx),
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
        )
    }

    @JvmStatic
    fun checkForUpdatesAsync(context: Context, force: Boolean): String {
        val appCtx = context.applicationContext ?: context
        return engineFor(appCtx).checkAsync(
            prefs = AndroidPrefsBackend(appCtx),
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
            force = force,
        )
    }

    @JvmStatic
    fun startDownloadAsync(context: Context): String {
        val appCtx = context.applicationContext ?: context
        return engineFor(appCtx).startDownloadAsync(
            cacheDir = appCtx.cacheDir,
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
        )
    }

    @JvmStatic
    fun cancelDownload(context: Context): String {
        val appCtx = context.applicationContext ?: context
        return engineFor(appCtx).cancelDownload()
    }

    @JvmStatic
    fun updatePreferences(context: Context, prefsJson: String?): String {
        val appCtx = context.applicationContext ?: context
        return engineFor(appCtx).updatePrefs(
            prefs = AndroidPrefsBackend(appCtx),
            packageName = appCtx.packageName,
            canRequestInstalls = canRequestPackageInstalls(appCtx),
            prefsJson = prefsJson,
        )
    }

    /**
     * Hands the verified update APK in `cacheDir/updates/` to the Android
     * system package installer. Must only be triggered by an explicit user tap.
     */
    @JvmStatic
    fun installReadyUpdate(context: Context): String {
        val appCtx = context.applicationContext ?: context
        val engine = engineFor(appCtx)
        val (apkFile, err) = engine.resolveReadyApkForInstall(appCtx.cacheDir, appCtx.packageName)
        if (apkFile == null) {
            return engine.markInstallFailed(err ?: "No verified update APK is ready.")
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !canRequestPackageInstalls(appCtx)) {
            val openedSettings = try {
                val settingsIntent = Intent(
                    Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    Uri.parse("package:${appCtx.packageName}"),
                ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                appCtx.startActivity(settingsIntent)
                true
            } catch (e: Exception) {
                safeLogW("Failed to open unknown app sources settings: ${e.message}")
                false
            }
            if (openedSettings) {
                return engine.markNeedsInstallPermission(
                    needsPermission = true,
                    canRequestInstalls = false,
                    message = "Enable 'Install unknown apps' for Paragrav, then tap Install Now again.",
                )
            }
        }

        return try {
            val contentUri = AppFileProvider.getUriForFile(appCtx, apkFile)
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(contentUri, "application/vnd.android.package-archive")
                putExtra(Intent.EXTRA_NOT_UNKNOWN_SOURCE, true)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
            try {
                appCtx.startActivity(installIntent)
            } catch (_: ActivityNotFoundException) {
                @Suppress("DEPRECATION")
                val fallback = Intent(Intent.ACTION_INSTALL_PACKAGE).apply {
                    setDataAndType(contentUri, "application/vnd.android.package-archive")
                    putExtra(Intent.EXTRA_NOT_UNKNOWN_SOURCE, true)
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                appCtx.startActivity(fallback)
            }
            engine.markNeedsInstallPermission(
                needsPermission = false,
                canRequestInstalls = canRequestPackageInstalls(appCtx),
                message = "System installer opened for ${apkFile.name}.",
            )
        } catch (e: Exception) {
            val msg = "Could not launch installer: ${e.message ?: e.javaClass.simpleName}"
            safeLogW(msg)
            engine.markInstallFailed(msg)
        }
    }

    private fun canRequestPackageInstalls(context: Context): Boolean {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                context.packageManager.canRequestPackageInstalls()
            } catch (_: Throwable) {
                true
            }
        } else {
            true
        }
    }

    @Suppress("DEPRECATION")
    private fun resolveArchivePackageName(context: Context, file: File): String? {
        return try {
            context.packageManager.getPackageArchiveInfo(file.absolutePath, 0)?.packageName
        } catch (_: Throwable) {
            null
        }
    }

    @Suppress("DEPRECATION")
    private fun extractSigningCertDigests(info: PackageInfo?): Set<String> {
        if (info == null) return emptySet()
        val sigs = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            val si = info.signingInfo
            if (si != null) {
                if (si.hasMultipleSigners()) si.apkContentsSigners else si.signingCertificateHistory
            } else {
                info.signatures
            }
        } else {
            info.signatures
        } ?: return emptySet()
        val out = LinkedHashSet<String>(sigs.size)
        val md = MessageDigest.getInstance("SHA-256")
        for (sig in sigs) {
            val bytes = sig?.toByteArray() ?: continue
            val digest = md.digest(bytes)
            val sb = StringBuilder(digest.size * 2)
            for (b in digest) {
                sb.append(String.format(Locale.US, "%02x", b.toInt() and 0xff))
            }
            out.add(sb.toString())
        }
        return out
    }

    @Suppress("DEPRECATION")
    private fun extractLongVersionCode(info: PackageInfo): Long {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            info.longVersionCode
        } else {
            info.versionCode.toLong()
        }
    }

    @Suppress("DEPRECATION")
    private fun verifyArchiveSigningAndVersion(context: Context, file: File, expectedPackageName: String): String? {
        return try {
            val pm = context.packageManager
            val flags = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                PackageManager.GET_SIGNING_CERTIFICATES
            } else {
                PackageManager.GET_SIGNATURES
            }
            val installed = pm.getPackageInfo(expectedPackageName, flags)
            val archive = pm.getPackageArchiveInfo(file.absolutePath, flags)
                ?: return "Downloaded file is not a valid Android APK archive"
            val installedVer = extractLongVersionCode(installed)
            val archiveVer = extractLongVersionCode(archive)
            if (archiveVer < installedVer) {
                return "Downloaded APK versionCode ($archiveVer) is older than installed ($installedVer)"
            }
            val installedCerts = extractSigningCertDigests(installed)
            val archiveCerts = extractSigningCertDigests(archive)
            if (installedCerts.isEmpty() || archiveCerts.isEmpty() || installedCerts.intersect(archiveCerts).isEmpty()) {
                return "Downloaded APK signing certificate does not match installed app"
            }
            null
        } catch (t: Throwable) {
            "Failed to verify downloaded APK signature: ${t.message ?: t.javaClass.simpleName}"
        }
    }

    // -------------------------------------------------------------------------
    // Pure, deterministic helpers (unit-tested on pure JVM + Android)
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun isAllowedGitHubUrl(rawUrl: String?): Boolean {
        if (rawUrl.isNullOrBlank()) return false
        return try {
            val uri = URI(rawUrl.trim())
            if (!"https".equals(uri.scheme, ignoreCase = true)) return false
            if (!uri.userInfo.isNullOrEmpty()) return false
            val host = uri.host?.lowercase(Locale.US)?.trimEnd('.') ?: return false
            if (host.isEmpty()) return false
            if (ALLOWED_GITHUB_EXACT.contains(host)) return true
            for (suffix in ALLOWED_GITHUB_SUFFIXES) {
                if (host.endsWith(suffix) && host.length > suffix.length) {
                    return true
                }
            }
            false
        } catch (_: Exception) {
            false
        }
    }

    @JvmStatic
    internal fun matchesAndroidApkName(name: String?): Boolean {
        if (name.isNullOrBlank()) return false
        return ANDROID_APK_PATTERN.matcher(name.trim()).matches()
    }

    @JvmStatic
    internal fun normalizeVersion(raw: String?): String {
        if (raw.isNullOrBlank()) return "0.0.0"
        val trimmed = raw.trim()
        return if (trimmed.startsWith("v", ignoreCase = true) &&
            trimmed.length > 1 &&
            trimmed[1].isDigit()
        ) {
            trimmed.substring(1)
        } else {
            trimmed
        }
    }

    internal data class ParsedSemVer(
        val core: List<Int>,
        val prerelease: List<String>,
    )

    internal fun parseSemVer(raw: String?): ParsedSemVer {
        val norm = normalizeVersion(raw).substringBefore('+')
        val dash = norm.indexOf('-')
        val corePart = if (dash >= 0) norm.substring(0, dash) else norm
        val prePart = if (dash >= 0) norm.substring(dash + 1) else ""
        val coreNums = corePart.split('.').map { seg ->
            val digits = seg.takeWhile { it.isDigit() }
            digits.toIntOrNull() ?: 0
        }
        val preTokens = if (prePart.isEmpty()) emptyList() else prePart.split('.').filter { it.isNotEmpty() }
        return ParsedSemVer(coreNums, preTokens)
    }

    /**
     * SemVer numeric comparison: `1.10.0 > 1.9.0`, stable `1.2.0 > 1.2.0-rc.1`,
     * and prerelease `1.2.0-rc.10 > 1.2.0-rc.2`.
     */
    @JvmStatic
    internal fun isNewerVersion(latest: String?, current: String?): Boolean {
        if (latest.isNullOrBlank()) return false
        val l = parseSemVer(latest)
        val c = parseSemVer(current)
        val maxCore = maxOf(l.core.size, c.core.size)
        for (i in 0 until maxCore) {
            val a = l.core.getOrElse(i) { 0 }
            val b = c.core.getOrElse(i) { 0 }
            if (a != b) return a > b
        }
        val lPre = l.prerelease
        val cPre = c.prerelease
        if (lPre.isEmpty() && cPre.isEmpty()) return false
        if (lPre.isEmpty()) return true // stable outranks prerelease of same core
        if (cPre.isEmpty()) return false
        val maxPre = maxOf(lPre.size, cPre.size)
        for (i in 0 until maxPre) {
            if (i >= lPre.size) return false
            if (i >= cPre.size) return true
            val a = lPre[i]
            val b = cPre[i]
            if (a == b) continue
            val aNum = a.toIntOrNull()
            val bNum = b.toIntOrNull()
            if (aNum != null && bNum != null) {
                return aNum > bNum
            }
            if (aNum != null) return false // SemVer: numeric < non-numeric
            if (bNum != null) return true
            return a.compareTo(b, ignoreCase = true) > 0
        }
        return false
    }

    @JvmStatic
    internal fun selectReleaseCandidate(rawJson: String?, includePrereleases: Boolean): ReleaseInfo? {
        if (rawJson.isNullOrBlank()) return null
        val trimmed = rawJson.trim()
        val objects = ArrayList<JSONObject>()
        try {
            if (trimmed.startsWith("[")) {
                val arr = JSONArray(trimmed)
                for (i in 0 until arr.length()) {
                    val obj = arr.optJSONObject(i)
                    if (obj != null) objects.add(obj)
                }
            } else if (trimmed.startsWith("{")) {
                objects.add(JSONObject(trimmed))
            } else {
                return null
            }
        } catch (_: Exception) {
            return null
        }

        var bestWithApk: ReleaseInfo? = null
        var bestFallback: ReleaseInfo? = null
        for (obj in objects) {
            if (obj.optBoolean("draft", false)) continue
            val isPre = obj.optBoolean("prerelease", false)
            if (isPre && !includePrereleases) continue
            val parsed = parseReleaseObject(obj) ?: continue
            if (parsed.assetUrl.isNotEmpty()) {
                if (bestWithApk == null || isNewerVersion(parsed.version, bestWithApk.version)) {
                    bestWithApk = parsed
                }
            } else if (bestFallback == null || isNewerVersion(parsed.version, bestFallback.version)) {
                bestFallback = parsed
            }
        }
        return bestWithApk ?: bestFallback
    }

    private fun parseReleaseObject(obj: JSONObject): ReleaseInfo? {
        val tag = obj.optString("tag_name", "").trim()
        if (tag.isEmpty()) return null
        val version = normalizeVersion(tag)
        if (version.firstOrNull()?.isDigit() != true) return null
        val name = obj.optString("name", "").trim().ifEmpty { "Paragrav $tag" }
        val notes = obj.optString("body", "").trim()
        val releaseUrl = obj.optString("html_url", "").trim().ifEmpty { RELEASES_PAGE_URL }
        val publishedAt = obj.optString("published_at", "").trim()
        val prerelease = obj.optBoolean("prerelease", false)

        var apkName = ""
        var apkUrl = ""
        var apkSize = 0L
        var apkSha256 = ""
        var checksumsUrl = ""

        val assets = obj.optJSONArray("assets")
        if (assets != null) {
            for (i in 0 until assets.length()) {
                val asset = assets.optJSONObject(i) ?: continue
                val aName = asset.optString("name", "").trim()
                val aUrl = asset.optString("browser_download_url", "").trim()
                val aState = asset.optString("state", "uploaded").trim()
                if (aName.isEmpty() || aUrl.isEmpty()) continue
                if (aState.isNotEmpty() && !aState.equals("uploaded", ignoreCase = true)) continue

                if (aName.equals("SHA256SUMS.txt", ignoreCase = true)) {
                    checksumsUrl = aUrl
                    continue
                }
                if (apkUrl.isEmpty() && matchesAndroidApkName(aName)) {
                    apkName = aName
                    apkUrl = aUrl
                    apkSize = asset.optLong("size", 0L).coerceAtLeast(0L)
                    val digest = asset.optString("digest", "").trim()
                    if (digest.startsWith("sha256:", ignoreCase = true)) {
                        val candidate = digest.substring("sha256:".length).trim().lowercase(Locale.US)
                        if (HEX_SHA256_PATTERN.matcher(candidate).matches()) {
                            apkSha256 = candidate
                        }
                    }
                }
            }
        }

        return ReleaseInfo(
            tagName = tag,
            version = version,
            name = name,
            notes = notes,
            releaseUrl = releaseUrl,
            publishedAt = publishedAt,
            prerelease = prerelease,
            assetName = apkName,
            assetUrl = apkUrl,
            assetSize = apkSize,
            assetSha256 = apkSha256,
            checksumsUrl = checksumsUrl,
        )
    }

    @JvmStatic
    internal fun parseSha256Sums(content: String?, targetAssetName: String?): String? {
        if (content.isNullOrBlank() || targetAssetName.isNullOrBlank()) return null
        val targetBase = targetAssetName.trim().substringAfterLast('/').substringAfterLast('\\')
        val lines = content.split('\n')
        for (rawLine in lines) {
            val line = rawLine.trim()
            if (line.isEmpty() || line.startsWith("#")) continue
            val wsIdx = line.indexOfFirst { it == ' ' || it == '\t' }
            if (wsIdx != 64) continue
            val hash = line.substring(0, 64).lowercase(Locale.US)
            if (!HEX_SHA256_PATTERN.matcher(hash).matches()) continue
            val rest = line.substring(wsIdx).trim().removePrefix("*").trim()
            val fileBase = rest.substringAfterLast('/').substringAfterLast('\\')
            if (fileBase.equals(targetBase, ignoreCase = true)) {
                return hash
            }
        }
        return null
    }

    @JvmOverloads
    @JvmStatic
    internal fun verifyDownloadedApk(
        file: File,
        expectedSize: Long,
        expectedSha256: String?,
        archivePackageName: String?,
        expectedPackageName: String,
        archiveVersionCode: Long? = null,
        installedVersionCode: Long? = null,
    ): String? {
        if (!file.isFile) return "Downloaded APK file is missing"
        if (expectedSize > 0L && file.length() != expectedSize) {
            return "Downloaded APK size mismatch (${file.length()} vs $expectedSize bytes)"
        }
        // Fail closed: require a verified SHA-256 digest before accepting any downloaded APK.
        if (expectedSha256.isNullOrBlank()) {
            return "Downloaded APK missing required SHA-256 checksum"
        }
        val actual = try {
            Sha256.of(file)
        } catch (e: Exception) {
            return "Failed to compute SHA-256 checksum: ${e.message}"
        }
        if (!expectedSha256.trim().equals(actual, ignoreCase = true)) {
            return "Downloaded APK failed SHA-256 verification"
        }
        if (archivePackageName == null) {
            return "Downloaded file is not a valid Android APK archive"
        }
        if (archivePackageName != expectedPackageName) {
            return "Downloaded APK package ($archivePackageName) does not match installed app ($expectedPackageName)"
        }
        if (installedVersionCode != null && archiveVersionCode != null && archiveVersionCode < installedVersionCode) {
            return "Downloaded APK versionCode ($archiveVersionCode) is older than installed ($installedVersionCode)"
        }
        return null
    }

    @JvmStatic
    internal fun parseContentRangeStart(header: String?): Long? {
        if (header.isNullOrBlank()) return null
        val trimmed = header.trim()
        if (!trimmed.startsWith("bytes ", ignoreCase = true)) return null
        val range = trimmed.substring("bytes ".length).trim()
        val dash = range.indexOf('-')
        if (dash <= 0) return null
        return range.substring(0, dash).trim().toLongOrNull()
    }

    @JvmStatic
    internal fun parseContentRangeTotal(header: String?): Long? {
        if (header.isNullOrBlank()) return null
        val slash = header.lastIndexOf('/')
        if (slash < 0 || slash + 1 >= header.length) return null
        return header.substring(slash + 1).trim().toLongOrNull()
    }

    private fun parseContentLength(conn: HttpURLConnection): Long {
        val header = conn.getHeaderField("Content-Length")?.trim()
        val parsed = header?.toLongOrNull()
        if (parsed != null && parsed >= 0L) return parsed
        return try {
            conn.contentLengthLong
        } catch (_: Throwable) {
            conn.contentLength.toLong()
        }
    }

    private fun isTransientStatus(code: Int): Boolean =
        code == 408 || code == 425 || code == 429 || code >= 500

    private fun sanitizeApkFileName(assetName: String, version: String): String {
        val base = assetName.trim().substringAfterLast('/').substringAfterLast('\\')
        if (matchesAndroidApkName(base) && !base.contains("..")) {
            return base
        }
        val cleanVer = version.replace(Regex("[^0-9A-Za-z._-]"), "")
        return "paragrav-v${cleanVer.ifEmpty { "update" }}-arm64.apk"
    }

    private fun readAllBounded(input: InputStream, maxBytes: Int): ByteArray {
        val out = ByteArrayOutputStream()
        val buf = ByteArray(16 * 1024)
        var total = 0
        input.use { stream ->
            while (true) {
                val n = stream.read(buf)
                if (n == -1) break
                if (n > 0) {
                    total += n
                    if (total > maxBytes) {
                        throw IOException("GitHub response exceeded $maxBytes byte safety cap")
                    }
                    out.write(buf, 0, n)
                }
            }
        }
        return out.toByteArray()
    }

    private fun formatIsoUtc(ms: Long): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date(ms))
    }

    private fun safeLogW(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }
}
