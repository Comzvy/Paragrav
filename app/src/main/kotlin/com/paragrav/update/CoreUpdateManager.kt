package com.paragrav.update

import android.content.Context
import android.content.SharedPreferences
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.install.TarExtractor
import com.paragrav.core.CoreRuntimeState
import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.CoreInstaller
import com.paragrav.runtime.ManifestVerifier
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.runtime.RuntimePaths
import com.paragrav.runtime.ShellBridgeInstaller
import com.paragrav.runtime.StandaloneCore
import com.paragrav.ui.webview.AppLoader
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.FileModeUtil
import com.paragrav.util.IoUtil
import com.paragrav.util.Sha256
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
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
import java.util.UUID
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.regex.Pattern

/**
 * Zero-dependency in-app updater for the pre-patched Android Core + Web bundle
 * (`Paragrav-core-v<version>-arm64.tar.gz`) published on GitHub Releases.
 *
 * Mirrors [AppUpdateManager]'s security posture:
 * - Strict GitHub HTTPS host allowlist (including redirects)
 * - ETag caching and resumable HTTP Range downloads into `cacheDir/core-updates/`
 * - Fail-closed SHA-256 verification against GitHub asset digest and/or `SHA256SUMS.txt`
 * - `core-manifest.json` verification (`minAppVersionCode`, `arch`, and every runtime file hash)
 * - Atomic stage-and-swap into `filesDir/runtime` & `filesDir/web` with `.runtime-old-*` / `.web-old-*` backup
 */
object CoreUpdateManager {

    private const val TAG = "CoreUpdateManager"

    const val CORE_MANIFEST_FILE = "core-manifest.json"
    internal const val CORE_CACHE_SUBDIR = "core-updates"
    internal const val PARTIAL_SUFFIX = ".part"
    internal const val WEB_OLD_PREFIX = CoreInstallRecovery.WEB_OLD_PREFIX
    internal const val CORE_STAGE_PREFIX = CoreInstallRecovery.CORE_STAGE_PREFIX
    internal const val PENDING_DIR_NAME = CoreInstallRecovery.PENDING_DIR_NAME

    private const val MAX_RELEASE_JSON_BYTES = 4 * 1024 * 1024 // 4 MiB
    private const val MAX_CHECKSUM_BYTES = 256 * 1024 // 256 KiB
    private const val MAX_CORE_DOWNLOAD_BYTES = 512L * 1024L * 1024L // 512 MiB
    private const val MAX_REDIRECTS = 5
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 25_000
    private const val PROGRESS_EMIT_INTERVAL_MS = 150L

    private const val PREFS_NAME = "paragrav_core_updater"
    private const val KEY_ETAG_URL = "etag_url"
    private const val KEY_ETAG_VALUE = "etag_value"
    private const val KEY_ETAG_BODY = "etag_body"
    private const val KEY_LAST_CHECK_AT_MS = "last_check_at_ms"

    private val CORE_BUNDLE_PATTERN: Pattern = Pattern.compile(
        "^paragrav-core-v(.+)-arm64\\.tar\\.gz$",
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

    data class CoreBundleRelease(
        val tagName: String,
        val coreVersion: String,
        val appVersion: String,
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
            put("coreVersion", coreVersion)
            put("appVersion", appVersion)
            put("releaseUrl", releaseUrl)
            put("publishedAt", publishedAt)
            put("prerelease", prerelease)
            put("assetName", assetName)
            put("assetUrl", assetUrl)
            put("assetSize", assetSize)
            put("assetSha256", assetSha256)
        }
    }

    data class CoreStateSnapshot(
        val ok: Boolean = true,
        val installedCoreVersion: String = RuntimeConfig.CORE_VERSION,
        val bundledCoreVersion: String = RuntimeConfig.CORE_VERSION,
        val isStandaloneInstalled: Boolean = false,
        val state: String = "idle", // idle|checking|up-to-date|available|downloading|verifying|installing|installed|error|incompatible
        val checking: Boolean = false,
        val updateAvailable: Boolean = false,
        val restartRequired: Boolean = false,
        val lastCheckAt: String = "",
        val progressPercent: Int = 0,
        val downloadedBytes: Long = 0L,
        val totalBytes: Long = 0L,
        val checksumVerified: Boolean = false,
        val message: String = "",
        val lastError: String = "",
        val latestBundle: CoreBundleRelease? = null,
    ) {
        fun toJsonString(): String = JSONObject().apply {
            put("ok", ok)
            put("installedCoreVersion", installedCoreVersion)
            put("bundledCoreVersion", bundledCoreVersion)
            put("isStandaloneInstalled", isStandaloneInstalled)
            put("state", state)
            put("checking", checking)
            put("updateAvailable", updateAvailable)
            put("restartRequired", restartRequired)
            put("lastCheckAt", lastCheckAt)
            put("progressPercent", progressPercent)
            put("downloadedBytes", downloadedBytes)
            put("totalBytes", totalBytes)
            put("checksumVerified", checksumVerified)
            put("message", message)
            put("lastError", lastError)
            put("latestBundle", latestBundle?.toJson() ?: JSONObject.NULL)
        }.toString()
    }

    data class ParsedCoreManifest(
        val schemaVersion: Int,
        val coreVersion: String,
        val appVersion: String,
        val minAppVersionCode: Int,
        val arch: String,
        val filesJson: String,
    )

    private val lock = Any()
    private val listeners = CopyOnWriteArrayList<StateListener>()
    private val checkInFlight = AtomicBoolean(false)
    private val downloadCancelFlag = AtomicBoolean(false)
    private val lastProgressEmitMs = AtomicLong(0L)

    @Volatile
    private var snapshot = CoreStateSnapshot()

    @Volatile
    private var activeDownloadFuture: Future<*>? = null

    private val executor: ExecutorService = Executors.newSingleThreadExecutor { r ->
        Thread(r, "paragrav-core-updater").apply { isDaemon = true }
    }

    fun addStateListener(ctx: Context, listener: StateListener) {
        ensureInitialized(ctx)
        listeners.addIfAbsent(listener)
    }

    fun removeStateListener(listener: StateListener) {
        listeners.remove(listener)
    }

    fun getStateJson(ctx: Context): String {
        ensureInitialized(ctx)
        return snapshot.toJsonString()
    }

    /**
     * Reads the active core version from `filesDir/runtime/core-manifest.json` if present
     * and newer than or equal to [RuntimeConfig.CORE_VERSION]; otherwise returns [RuntimeConfig.CORE_VERSION].
     */
    @JvmStatic
    fun resolveActiveCoreVersion(filesDir: File?): String {
        val bundled = RuntimeConfig.CORE_VERSION
        if (filesDir == null) return bundled
        val manifestFile = File(File(filesDir, RuntimePaths.RUNTIME_ASSET), CORE_MANIFEST_FILE)
        val parsed = readManifestFile(manifestFile) ?: return bundled
        if (parsed.coreVersion.isBlank()) return bundled
        return if (compareVersions(parsed.coreVersion, bundled) >= 0) {
            parsed.coreVersion
        } else {
            bundled
        }
    }

    @JvmStatic
    fun hasNewerStandaloneCore(filesDir: File?): Boolean = StandaloneCore.isNewer(filesDir)

    @JvmStatic
    fun isStandaloneCoreUsable(filesDir: File?): Boolean = StandaloneCore.isUsable(filesDir)

    fun checkForCoreUpdatesAsync(ctx: Context, force: Boolean = false): String {
        val appCtx = ctx.applicationContext ?: ctx
        ensureInitialized(appCtx)
        if (!checkInFlight.compareAndSet(false, true)) {
            return snapshot.toJsonString()
        }
        val activeVer = resolveActiveCoreVersion(appCtx.filesDir)
        updateSnapshot {
            it.copy(
                installedCoreVersion = activeVer,
                bundledCoreVersion = RuntimeConfig.CORE_VERSION,
                isStandaloneInstalled = hasNewerStandaloneCore(appCtx.filesDir),
                state = "checking",
                checking = true,
                message = "Checking GitHub Releases for core bundle...",
                lastError = "",
            )
        }
        executor.execute {
            try {
                val next = performCheck(appCtx, force)
                updateSnapshot { next }
            } catch (e: Exception) {
                Log.w(TAG, "core update check failed: ${e.message}")
                updateSnapshot {
                    it.copy(
                        state = "error",
                        checking = false,
                        message = "Failed to check core updates.",
                        lastError = e.message ?: "Network error",
                    )
                }
            } finally {
                checkInFlight.set(false)
            }
        }
        return snapshot.toJsonString()
    }

    fun startCoreDownloadAsync(ctx: Context): String {
        val appCtx = ctx.applicationContext ?: ctx
        ensureInitialized(appCtx)
        val bundle = snapshot.latestBundle
        if (bundle == null) {
            return updateSnapshot {
                it.copy(state = "error", message = "No core bundle selected. Check for updates first.")
            }.toJsonString()
        }
        synchronized(lock) {
            if (activeDownloadFuture != null && !activeDownloadFuture!!.isDone) {
                return snapshot.toJsonString()
            }
            downloadCancelFlag.set(false)
            updateSnapshot {
                it.copy(
                    state = "downloading",
                    progressPercent = 0,
                    downloadedBytes = 0L,
                    totalBytes = bundle.assetSize,
                    checksumVerified = false,
                    message = "Downloading ${bundle.assetName}...",
                    lastError = "",
                )
            }
            activeDownloadFuture = executor.submit {
                try {
                    performDownloadAndInstall(appCtx, bundle)
                } catch (_: InterruptedException) {
                    updateSnapshot {
                        it.copy(
                            state = "available",
                            message = "Core download cancelled.",
                            lastError = "",
                        )
                    }
                } catch (e: Exception) {
                    Log.w(TAG, "core download/install failed: ${e.message}")
                    updateSnapshot {
                        it.copy(
                            state = "error",
                            message = "Core update failed.",
                            lastError = e.message ?: "Unknown error",
                        )
                    }
                }
            }
        }
        return snapshot.toJsonString()
    }

    fun cancelCoreDownload(ctx: Context): String {
        ensureInitialized(ctx)
        downloadCancelFlag.set(true)
        synchronized(lock) {
            activeDownloadFuture?.cancel(true)
            activeDownloadFuture = null
        }
        return updateSnapshot {
            it.copy(
                state = if (it.latestBundle != null && it.updateAvailable) "available" else "idle",
                message = "Download cancelled.",
                lastError = "",
            )
        }.toJsonString()
    }

    private fun ensureInitialized(ctx: Context) {
        val active = resolveActiveCoreVersion(ctx.filesDir)
        val standalone = hasNewerStandaloneCore(ctx.filesDir)
        val pendingRestart = CoreInstallRecovery.hasPendingUpdate(ctx.filesDir)
        synchronized(lock) {
            if (snapshot.installedCoreVersion != active
                || snapshot.isStandaloneInstalled != standalone
                || snapshot.restartRequired != pendingRestart
            ) {
                snapshot = snapshot.copy(
                    installedCoreVersion = active,
                    bundledCoreVersion = RuntimeConfig.CORE_VERSION,
                    isStandaloneInstalled = standalone,
                    restartRequired = pendingRestart || snapshot.restartRequired,
                    state = if (pendingRestart && snapshot.state != "downloading"
                        && snapshot.state != "verifying" && snapshot.state != "installing"
                    ) "installed" else snapshot.state,
                    message = if (pendingRestart && snapshot.message.isEmpty()) {
                        "Core update staged. Restart Paragrav to activate."
                    } else snapshot.message,
                )
            }
        }
    }

    private fun updateSnapshot(transform: (CoreStateSnapshot) -> CoreStateSnapshot): CoreStateSnapshot {
        val next: CoreStateSnapshot
        synchronized(lock) {
            next = transform(snapshot)
            snapshot = next
        }
        val json = next.toJsonString()
        for (l in listeners) {
            try {
                l.onStateChanged(json)
            } catch (_: Throwable) {
            }
        }
        return next
    }

    private fun prefs(ctx: Context): SharedPreferences =
        ctx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    private fun performCheck(ctx: Context, force: Boolean): CoreStateSnapshot {
        val url = "${AppUpdateManager.API_BASE}/repos/${AppUpdateManager.REPO_OWNER}/${AppUpdateManager.REPO_NAME}/releases?per_page=10"
        val p = prefs(ctx)
        val savedUrl = p.getString(KEY_ETAG_URL, "").orEmpty()
        val savedEtag = if (!force && savedUrl == url) p.getString(KEY_ETAG_VALUE, "").orEmpty() else ""
        val cachedBody = if (!force && savedUrl == url) p.getString(KEY_ETAG_BODY, "").orEmpty() else ""

        val body: String = executeAllowedGet(url, mapOf(
            "Accept" to "application/vnd.github+json",
            "User-Agent" to "Paragrav-Android/${RuntimeConfig.APP_VERSION_NAME}",
        ) + if (savedEtag.isNotEmpty()) mapOf("If-None-Match" to savedEtag) else emptyMap()) { conn ->
            val code = conn.responseCode
            if (code == HttpURLConnection.HTTP_NOT_MODIFIED && cachedBody.isNotEmpty()) {
                cachedBody
            } else if (code in 200..299) {
                val read = conn.inputStream.use { readBoundedUtf8(it, MAX_RELEASE_JSON_BYTES) }
                val newEtag = conn.getHeaderField("ETag").orEmpty()
                p.edit()
                    .putString(KEY_ETAG_URL, url)
                    .putString(KEY_ETAG_VALUE, newEtag)
                    .putString(KEY_ETAG_BODY, read)
                    .putLong(KEY_LAST_CHECK_AT_MS, System.currentTimeMillis())
                    .apply()
                read
            } else {
                throw IOException("GitHub API HTTP $code")
            }
        }

        val nowIso = formatIsoNow()
        val activeVer = resolveActiveCoreVersion(ctx.filesDir)
        val includePre = ctx.getSharedPreferences("paragrav_app_updater", Context.MODE_PRIVATE)
            .getBoolean("include_prereleases", false)
        val latest = parseLatestCoreBundle(body, includePrereleases = includePre)
        if (latest == null) {
            return CoreStateSnapshot(
                installedCoreVersion = activeVer,
                bundledCoreVersion = RuntimeConfig.CORE_VERSION,
                isStandaloneInstalled = hasNewerStandaloneCore(ctx.filesDir),
                state = "up-to-date",
                checking = false,
                updateAvailable = false,
                lastCheckAt = nowIso,
                message = "No separate core bundle published yet.",
            )
        }
        val requiresInitialInstall = BuildConfig.SLIM_APK && !CoreInstaller.isCoreInstalled(ctx.filesDir)
        val isNewer = isCoreBundleInstallable(latest.coreVersion, activeVer, requiresInitialInstall)
        return CoreStateSnapshot(
            installedCoreVersion = activeVer,
            bundledCoreVersion = RuntimeConfig.CORE_VERSION,
            isStandaloneInstalled = hasNewerStandaloneCore(ctx.filesDir),
            state = if (isNewer) "available" else "up-to-date",
            checking = false,
            updateAvailable = isNewer,
            lastCheckAt = nowIso,
            message = when {
                requiresInitialInstall -> "Core v${latest.coreVersion} is ready to download."
                isNewer -> "Core v${latest.coreVersion} is available."
                else -> "Core v$activeVer is up to date."
            },
            latestBundle = latest,
        )
    }

    internal fun isCoreBundleInstallable(
        latestCoreVersion: String,
        activeCoreVersion: String,
        requiresInitialCoreInstall: Boolean,
    ): Boolean = requiresInitialCoreInstall || compareVersions(latestCoreVersion, activeCoreVersion) > 0

    internal fun parseLatestCoreBundle(jsonBody: String, includePrereleases: Boolean): CoreBundleRelease? {
        val arr = JSONArray(jsonBody)
        var best: CoreBundleRelease? = null
        for (i in 0 until arr.length()) {
            val rel = arr.optJSONObject(i) ?: continue
            if (rel.optBoolean("draft", false)) continue
            val isPre = rel.optBoolean("prerelease", false)
            if (isPre && !includePrereleases) continue
            val assets = rel.optJSONArray("assets") ?: continue
            var checksumsUrl = ""
            for (j in 0 until assets.length()) {
                val a = assets.optJSONObject(j) ?: continue
                if (a.optString("name").equals("SHA256SUMS.txt", ignoreCase = true)) {
                    checksumsUrl = a.optString("browser_download_url")
                }
            }
            for (j in 0 until assets.length()) {
                val a = assets.optJSONObject(j) ?: continue
                val name = a.optString("name")
                val m = CORE_BUNDLE_PATTERN.matcher(name)
                if (!m.matches()) continue
                val coreVer = m.group(1).orEmpty()
                val dlUrl = a.optString("browser_download_url")
                if (!isAllowedGitHubUrl(dlUrl)) continue
                val digest = a.optString("digest").removePrefix("sha256:").trim()
                val candidate = CoreBundleRelease(
                    tagName = rel.optString("tag_name"),
                    coreVersion = coreVer,
                    appVersion = rel.optString("tag_name").removePrefix("v"),
                    releaseUrl = rel.optString("html_url"),
                    publishedAt = rel.optString("published_at"),
                    prerelease = isPre,
                    assetName = name,
                    assetUrl = dlUrl,
                    assetSize = a.optLong("size", 0L),
                    assetSha256 = if (HEX_SHA256_PATTERN.matcher(digest).matches()) digest.lowercase(Locale.US) else "",
                    checksumsUrl = checksumsUrl,
                )
                if (best == null || compareVersions(candidate.coreVersion, best.coreVersion) > 0) {
                    best = candidate
                }
            }
        }
        return best
    }

    private fun performDownloadAndInstall(ctx: Context, bundle: CoreBundleRelease) {
        val cacheDir = File(ctx.cacheDir, CORE_CACHE_SUBDIR).apply { mkdirs() }
        val partFile = File(cacheDir, bundle.assetName + PARTIAL_SUFFIX)
        val archiveFile = File(cacheDir, bundle.assetName)

        // 1. Download with Range resume + safe GitHub redirect following
        val existingBytes = if (partFile.isFile) partFile.length() else 0L
        val headers = mutableMapOf("User-Agent" to "Paragrav-Android/${RuntimeConfig.APP_VERSION_NAME}")
        if (existingBytes > 0L && (bundle.assetSize <= 0L || existingBytes < bundle.assetSize)) {
            headers["Range"] = "bytes=$existingBytes-"
        }
        executeAllowedGet(bundle.assetUrl, headers) { conn ->
            val code = conn.responseCode
            val resume = code == HttpURLConnection.HTTP_PARTIAL && existingBytes > 0L
            if (!resume && code !in 200..299) {
                throw IOException("Download failed with HTTP $code")
            }
            val contentLength = conn.contentLengthLong
            val total = if (resume && contentLength > 0L) existingBytes + contentLength
                else if (bundle.assetSize > 0L) bundle.assetSize
                else if (contentLength > 0L) contentLength
                else 0L
            if (total > MAX_CORE_DOWNLOAD_BYTES) {
                throw IOException("Core bundle exceeds size limit ($total bytes)")
            }
            var downloaded = if (resume) existingBytes else 0L
            FileOutputStream(partFile, resume).use { out ->
                conn.inputStream.use { input ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        if (downloadCancelFlag.get() || Thread.currentThread().isInterrupted) {
                            throw InterruptedException("cancelled")
                        }
                        val n = input.read(buf)
                        if (n < 0) break
                        downloaded += n
                        if (downloaded > MAX_CORE_DOWNLOAD_BYTES) {
                            throw IOException("Core bundle exceeded size limit during download")
                        }
                        out.write(buf, 0, n)
                        val now = System.currentTimeMillis()
                        if (now - lastProgressEmitMs.get() >= PROGRESS_EMIT_INTERVAL_MS || (total > 0L && downloaded >= total)) {
                            lastProgressEmitMs.set(now)
                            val pct = if (total > 0L) ((downloaded * 100L) / total).toInt().coerceIn(0, 100) else 0
                            updateSnapshot {
                                it.copy(
                                    state = "downloading",
                                    progressPercent = pct,
                                    downloadedBytes = downloaded,
                                    totalBytes = total,
                                    message = "Downloading core v${bundle.coreVersion}... ($pct%)",
                                )
                            }
                        }
                    }
                }
            }
            if (bundle.assetSize > 0L && partFile.length() != bundle.assetSize) {
                throw IOException("Downloaded size mismatch (expected=${bundle.assetSize} actual=${partFile.length()})")
            }
            if (archiveFile.exists()) archiveFile.delete()
            if (!partFile.renameTo(archiveFile)) {
                throw IOException("Cannot finalize core archive")
            }
        }

        // 2. Verify SHA-256 (fail-closed)
        updateSnapshot { it.copy(state = "verifying", progressPercent = 100, message = "Verifying SHA-256...") }
        val expectedSha = bundle.assetSha256.ifEmpty {
            fetchExpectedShaFromChecksums(bundle.checksumsUrl, bundle.assetName)
        }
        if (expectedSha.isEmpty()) {
            archiveFile.delete()
            throw IOException("Missing SHA-256 checksum for ${bundle.assetName}")
        }
        val actualSha = Sha256.of(archiveFile)
        if (!expectedSha.equals(actualSha, ignoreCase = true)) {
            archiveFile.delete()
            throw IOException("SHA-256 mismatch for ${bundle.assetName}")
        }

        // 3. Extract & verify core-manifest.json
        updateSnapshot { it.copy(state = "installing", checksumVerified = true, message = "Installing core v${bundle.coreVersion}...") }
        val filesDir = ctx.filesDir
        CoreInstallRecovery.ensureFreeSpace(filesDir, CoreInstallRecovery.requiredFreeBytes(filesDir))
        val stageRoot = File(filesDir, CORE_STAGE_PREFIX + UUID.randomUUID().toString())
        stageRoot.mkdirs()
        CoreInstallRecovery.beginInstall()
        try {
            FileInputStream(archiveFile).use { fis ->
                TarExtractor.untarGz(fis, stageRoot)
            }
            val manifestFile = File(stageRoot, CORE_MANIFEST_FILE)
            val parsedManifest = readManifestFile(manifestFile)
                ?: throw IOException("Missing or invalid $CORE_MANIFEST_FILE in core bundle")
            if (parsedManifest.arch != "arm64-v8a") {
                throw IOException("Unsupported core bundle architecture: ${parsedManifest.arch}")
            }
            if (parsedManifest.minAppVersionCode > RuntimeConfig.APP_VERSION_CODE) {
                updateSnapshot {
                    it.copy(
                        state = "incompatible",
                        checksumVerified = true,
                        message = "Core v${parsedManifest.coreVersion} requires app build ${parsedManifest.minAppVersionCode}+. Update the APK first.",
                        lastError = "",
                    )
                }
                return
            }
            val stagedRuntime = File(stageRoot, RuntimePaths.RUNTIME_ASSET)
            val stagedWeb = File(stageRoot, RuntimePaths.WEB_ASSET)
            if (!stagedRuntime.isDirectory || !stagedWeb.isDirectory) {
                throw IOException("Core bundle missing runtime/ or web/ directory")
            }
            FileModeUtil.recursiveSetReadableExecutable(File(stagedRuntime, "bin"))
            FileModeUtil.recursiveSetReadableExecutable(File(stagedRuntime, "lib"))
            val manifestBytes = manifestFile.readBytes()
            val verifyErr = ByteArrayInputStream(manifestBytes).use {
                ManifestVerifier.verifyError(it, stagedRuntime)
            }
            if (verifyErr != null) {
                throw IOException("Core bundle integrity check failed: $verifyErr")
            }
            // Persist core-manifest.json and runtime markers inside stagedRuntime/stagedWeb
            AtomicFileWriter.writeText(
                File(stagedRuntime, CORE_MANIFEST_FILE),
                String(manifestBytes, StandardCharsets.UTF_8),
            )
            AtomicFileWriter.writeText(
                File(stagedRuntime, RuntimePaths.RUNTIME_MARKER),
                Sha256.of(manifestFile),
            )
            AtomicFileWriter.writeText(
                File(stagedWeb, RuntimePaths.WEB_MARKER),
                parsedManifest.coreVersion,
            )

            // 4. Stage the verified bundle. Apply immediately only when the core
            // is not running; otherwise wait for a controlled restart.
            val pendingRoot = File(filesDir, PENDING_DIR_NAME)
            pendingRoot.deleteRecursively()
            if (!pendingRoot.mkdirs() && !pendingRoot.isDirectory) {
                throw IOException("Cannot create pending core directory")
            }
            if (!stagedRuntime.renameTo(File(pendingRoot, RuntimePaths.RUNTIME_ASSET))) {
                throw IOException("Cannot stage runtime for pending core update")
            }
            if (!stagedWeb.renameTo(File(pendingRoot, RuntimePaths.WEB_ASSET))) {
                throw IOException("Cannot stage web bundle for pending core update")
            }
            File(pendingRoot, CORE_MANIFEST_FILE).writeBytes(manifestBytes)
            AtomicFileWriter.writeText(File(filesDir, CoreInstallRecovery.PENDING_READY_FILE), parsedManifest.coreVersion)

            val coreRunning = CoreRuntimeState.serverUrl != null || CoreRuntimeState.activeLaunchGeneration > 0
            if (!coreRunning) {
                synchronized(ShellBridgeInstaller) {
                    CoreInstallRecovery.beginInstall()
                    try {
                        CoreInstallRecovery.applyPendingUpdate(filesDir)
                    } finally {
                        CoreInstallRecovery.endInstall()
                    }
                }
                AppLoader.invalidateCache()
            }
            archiveFile.delete()
            val applied = !CoreInstallRecovery.hasPendingUpdate(filesDir)
            updateSnapshot {
                it.copy(
                    installedCoreVersion = if (applied) parsedManifest.coreVersion else resolveActiveCoreVersion(filesDir),
                    isStandaloneInstalled = hasNewerStandaloneCore(filesDir),
                    state = "installed",
                    updateAvailable = false,
                    restartRequired = !applied,
                    checksumVerified = true,
                    progressPercent = 100,
                    message = if (applied) {
                        "Core v${parsedManifest.coreVersion} installed."
                    } else {
                        "Core v${parsedManifest.coreVersion} staged. Restart Paragrav to activate."
                    },
                    lastError = "",
                )
            }
        } finally {
            CoreInstallRecovery.endInstall()
            stageRoot.deleteRecursively()
        }
    }

    /** Apply a staged core update after the running core has been stopped. */
    @JvmStatic
    fun applyPendingCoreUpdate(ctx: Context): Boolean {
        val filesDir = ctx.filesDir
        if (!CoreInstallRecovery.hasPendingUpdate(filesDir)) return false
        synchronized(ShellBridgeInstaller) {
            CoreInstallRecovery.beginInstall()
            try {
                CoreInstallRecovery.applyPendingUpdate(filesDir)
            } finally {
                CoreInstallRecovery.endInstall()
            }
        }
        AppLoader.invalidateCache()
        updateSnapshot {
            it.copy(
                installedCoreVersion = resolveActiveCoreVersion(filesDir),
                isStandaloneInstalled = hasNewerStandaloneCore(filesDir),
                state = "installed",
                updateAvailable = false,
                restartRequired = false,
                message = "Core update applied.",
                lastError = "",
            )
        }
        return true
    }

    private fun fetchExpectedShaFromChecksums(checksumsUrl: String, assetName: String): String {
        if (checksumsUrl.isEmpty() || !isAllowedGitHubUrl(checksumsUrl)) return ""
        return executeAllowedGet(checksumsUrl, mapOf("User-Agent" to "Paragrav-Android/${RuntimeConfig.APP_VERSION_NAME}")) { conn ->
            if (conn.responseCode !in 200..299) ""
            else {
                val text = conn.inputStream.use { readBoundedUtf8(it, MAX_CHECKSUM_BYTES) }
                parseSha256FromSums(text, assetName)
            }
        }
    }

    internal fun parseSha256FromSums(text: String, assetName: String): String {
        for (line in text.lineSequence()) {
            val trimmed = line.trim()
            if (trimmed.isEmpty()) continue
            val parts = trimmed.split(Regex("\\s+"), limit = 2)
            if (parts.size != 2) continue
            val hash = parts[0]
            val name = parts[1].removePrefix("*").substringAfterLast('/')
            if (name.equals(assetName, ignoreCase = true) && HEX_SHA256_PATTERN.matcher(hash).matches()) {
                return hash.lowercase(Locale.US)
            }
        }
        return ""
    }

    internal fun readManifestFile(file: File): ParsedCoreManifest? {
        if (!file.isFile) return null
        return try {
            val text = FileInputStream(file).use { IoUtil.readAll(it, "UTF-8") }
            val json = JSONObject(text)
            ParsedCoreManifest(
                schemaVersion = json.optInt("schemaVersion", 1),
                coreVersion = json.optString("coreVersion", "").trim(),
                appVersion = json.optString("appVersion", "").trim(),
                minAppVersionCode = json.optInt("minAppVersionCode", 0),
                arch = json.optString("arch", "arm64-v8a").trim(),
                filesJson = json.optJSONObject("files")?.toString().orEmpty(),
            )
        } catch (_: Exception) {
            null
        }
    }

    internal fun compareVersions(a: String, b: String): Int {
        val pa = a.removePrefix("v").substringBefore('-').split('.')
        val pb = b.removePrefix("v").substringBefore('-').split('.')
        val n = maxOf(pa.size, pb.size)
        for (i in 0 until n) {
            val va = pa.getOrNull(i)?.toIntOrNull() ?: 0
            val vb = pb.getOrNull(i)?.toIntOrNull() ?: 0
            if (va != vb) return va.compareTo(vb)
        }
        return 0
    }

    internal fun isAllowedGitHubUrl(raw: String): Boolean {
        return try {
            val uri = URI(raw)
            if (!"https".equals(uri.scheme, ignoreCase = true)) return false
            val host = uri.host?.lowercase(Locale.US) ?: return false
            host in ALLOWED_GITHUB_EXACT || ALLOWED_GITHUB_SUFFIXES.any { host.endsWith(it) }
        } catch (_: Exception) {
            false
        }
    }

    private fun <T> executeAllowedGet(
        rawUrl: String,
        headers: Map<String, String>,
        handler: (HttpURLConnection) -> T,
    ): T {
        var current = rawUrl
        var redirects = 0
        while (true) {
            if (!isAllowedGitHubUrl(current)) {
                throw IOException("Blocked untrusted URL: $current")
            }
            val conn = (URL(current).openConnection() as HttpURLConnection).apply {
                requestMethod = "GET"
                connectTimeout = CONNECT_TIMEOUT_MS
                readTimeout = READ_TIMEOUT_MS
                instanceFollowRedirects = false
                for ((k, v) in headers) {
                    setRequestProperty(k, v)
                }
            }
            val code = try {
                conn.responseCode
            } catch (t: Throwable) {
                conn.disconnect()
                throw t
            }
            if (code == HttpURLConnection.HTTP_MOVED_PERM ||
                code == HttpURLConnection.HTTP_MOVED_TEMP ||
                code == HttpURLConnection.HTTP_SEE_OTHER ||
                code == 307 || code == 308
            ) {
                val loc = try {
                    conn.getHeaderField("Location")
                } finally {
                    conn.disconnect()
                }
                if (loc.isNullOrBlank()) throw IOException("Redirect without Location header")
                if (++redirects > MAX_REDIRECTS) throw IOException("Too many redirects")
                current = URI(current).resolve(loc).toString()
                continue
            }
            return try {
                handler(conn)
            } finally {
                conn.disconnect()
            }
        }
    }

    private fun readBoundedUtf8(input: InputStream, maxBytes: Int): String {
        val out = ByteArrayOutputStream()
        val buf = ByteArray(8192)
        var total = 0
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            total += n
            if (total > maxBytes) throw IOException("Response exceeds $maxBytes bytes")
            out.write(buf, 0, n)
        }
        return out.toString(StandardCharsets.UTF_8.name())
    }

    private fun formatIsoNow(): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date())
    }
}
