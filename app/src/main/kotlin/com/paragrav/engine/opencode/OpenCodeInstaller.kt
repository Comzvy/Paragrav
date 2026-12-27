package com.paragrav.engine.opencode

import android.content.Context
import android.net.Uri
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.CopyOnWriteArraySet
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.GZIPInputStream

/**
 * Downloads the official OpenCode ARM64 release from GitHub Releases
 * (`https://api.github.com/repos/anomalyco/opencode/releases/latest`) or from a
 * user-supplied HTTPS archive URL, verifies required SHA-256, safely extracts
 * `tar.gz`, validates the ELF64/AArch64 header, and installs it under
 * `$HOME/opencode/` with permissions `0755`. Legacy installs under
 * `$HOME/runtime/opencode/` are migrated once and never deleted until the
 * new location holds the binary.
 *
 * Also supports importing a locally chosen binary file via Android SAF or path.
 */
object OpenCodeInstaller {

    private const val TAG = "OpenCodeInstaller"
    const val RELEASES_API_URL = "https://api.github.com/repos/anomalyco/opencode/releases/latest"
    private const val MAX_DOWNLOAD_BYTES = 400L * 1024L * 1024L
    private const val MAX_UNCOMPRESSED_BYTES = 450L * 1024L * 1024L
    private const val MAX_ENTRIES = 128
    private const val USER_AGENT = "Paragrav-OpenCode-Installer/1.0"

    private val ALLOWED_HOSTS = setOf(
        "api.github.com",
        "github.com",
        "objects.githubusercontent.com",
        "release-assets.githubusercontent.com",
        "raw.githubusercontent.com"
    )

    data class State(
        val state: String = "idle",
        val percent: Int = 0,
        val message: String = "",
        val version: String = "",
        val lastError: String = "",
        val latestVersion: String = "",
        val updateAvailable: Boolean = false
    )

    fun interface Listener {
        fun onState(state: State)
    }

    private val cancelled = AtomicBoolean(false)
    private val running = AtomicBoolean(false)

    @Volatile
    private var lastState: State = State()
    @Volatile
    private var listener: Listener? = null
    private val extraListeners = CopyOnWriteArraySet<Listener>()

    @Volatile
    private var cachedProbePath: String = ""
    @Volatile
    private var cachedProbeLength: Long = -1L
    @Volatile
    private var cachedProbeMtime: Long = -1L
    @Volatile
    private var cachedProbeResult: OpenCodeElfProbe.ProbeResult? = null

    @JvmStatic
    fun setListener(l: Listener?) {
        listener = l
    }

    @JvmStatic
    fun addListener(l: Listener) {
        extraListeners.add(l)
    }

    @JvmStatic
    fun removeListener(l: Listener) {
        extraListeners.remove(l)
    }

    @JvmStatic
    fun getState(): State = lastState

    @JvmStatic
    fun cancel() {
        cancelled.set(true)
        publish(State(state = "idle", percent = 0, message = "Cancelled", version = lastState.version, lastError = ""))
    }

    @JvmStatic
    fun isRunning(): Boolean = running.get()

    @JvmStatic
    fun isAllowedUrl(rawUrl: String?): Boolean {
        if (rawUrl.isNullOrBlank()) return false
        return try {
            val u = URL(rawUrl.trim())
            val proto = u.protocol.lowercase(Locale.US)
            val host = u.host?.lowercase(Locale.US).orEmpty()
            proto == "https" && host in ALLOWED_HOSTS
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    fun isBinaryInstalled(context: Context?): Boolean {
        val f = resolveBinaryFile(context) ?: return false
        if (!f.isFile || !f.canExecute()) return false
        val probe = probeInstalledBinary(context) ?: return false
        return probe.kind != OpenCodeElfProbe.ElfKind.INVALID &&
            probe.kind != OpenCodeElfProbe.ElfKind.MUSL
    }

    /** Returns `null` on success, or an error message when uninstall is rejected/failed. */
    @JvmStatic
    fun uninstallWithError(context: Context?): String? {
        val ctx = context?.applicationContext ?: context ?: return "Application context unavailable"
        if (OpenCodePrefs.getActiveEngine(ctx) == OpenCodePrefs.ENGINE_OPENCODE) {
            return "Switch to Antigravity before uninstalling OpenCode."
        }
        if (isRunning()) {
            return "Cannot uninstall while an install/update is running."
        }
        val filesDir = ctx.filesDir ?: return "App files directory unavailable"
        val allowedDirs = listOf(
            defaultInstallDir(ctx),
            OpenCodeInstallMigration.legacyInstallDir(filesDir)
        )
        val candidates = LinkedHashSet<File>()
        resolveBinaryFile(ctx)?.let { candidates.add(it) }
        val custom = OpenCodePrefs.getCustomBinaryPath(ctx)
        if (custom.isNotBlank()) {
            val rewritten = OpenCodeInstallMigration.rewriteLegacyPath(custom, filesDir)
            if (rewritten.isNotBlank()) candidates.add(File(rewritten))
        }
        val pty = OpenCodePrefs.getPtyBinaryPath(ctx)
        if (pty.isNotBlank()) {
            val rewritten = OpenCodeInstallMigration.rewriteLegacyPath(pty, filesDir)
            if (rewritten.isNotBlank()) candidates.add(File(rewritten))
        }
        for (dir in allowedDirs) {
            candidates.add(File(dir, OpenCodeInstallMigration.BINARY_NAME))
            candidates.add(File(dir, OpenCodeInstallMigration.PTY_NAME))
        }
        var firstErr: String? = null
        for (file in candidates) {
            if (!file.exists()) continue
            val canonicalFile = try {
                file.canonicalFile
            } catch (_: Throwable) {
                file.absoluteFile
            }
            val inAllowed = allowedDirs.any { dir ->
                val dirCanon = try {
                    dir.canonicalFile.absolutePath
                } catch (_: Throwable) {
                    dir.absoluteFile.absolutePath
                }
                canonicalFile.absolutePath.startsWith(dirCanon + File.separator)
            }
            if (!inAllowed) continue
            if (canonicalFile.isFile && !canonicalFile.delete()) {
                if (firstErr == null) firstErr = "Failed to delete ${canonicalFile.name}."
            }
        }
        if (firstErr != null) return firstErr
        OpenCodePrefs.clearInstalledMetadata(ctx)
        invalidateProbeCache()
        publish(State(state = "idle", percent = 0, message = "OpenCode binary removed."))
        return null
    }

    @JvmStatic
    fun checkUpdateAsync(context: Context?, l: Listener?): Boolean {
        val ctx = context?.applicationContext ?: context ?: return false
        if (!running.compareAndSet(false, true)) return false
        cancelled.set(false)
        if (l != null) listener = l
        val thread = Thread({
            try {
                publish(State(state = "checking", message = "Checking GitHub Releases..."))
                val rel = fetchLatestRelease()
                if (rel == null) {
                    if (lastState.state != "error" || lastState.lastError.isBlank()) {
                        publish(State(state = "error", lastError = "Could not resolve official glibc opencode-linux-arm64.tar.gz asset"))
                    }
                    return@Thread
                }
                val latest = rel.version.removePrefix("v").trim()
                val current = OpenCodePrefs.getInstalledVersion(ctx).removePrefix("v").trim()
                val installed = isBinaryInstalled(ctx)
                val updateAvailable = if (!installed) {
                    true
                } else {
                    isNewerVersion(latest, current)
                }
                val msg = when {
                    !installed -> "OpenCode v$latest is ready to install."
                    updateAvailable -> "Update available: v$latest"
                    else -> "OpenCode is up to date (v$latest)."
                }
                publish(
                    State(
                        state = if (updateAvailable) "update_available" else "up_to_date",
                        percent = 0,
                        message = msg,
                        version = if (installed) current else "",
                        latestVersion = latest,
                        updateAvailable = updateAvailable
                    )
                )
            } catch (t: Throwable) {
                Log.w(TAG, "OpenCode update check failed", t)
                publish(State(state = "error", lastError = t.message ?: "Update check failed"))
            } finally {
                running.set(false)
            }
        }, "OpenCodeUpdateCheck")
        thread.isDaemon = true
        thread.start()
        return true
    }

    internal fun isNewerVersion(latest: String, current: String): Boolean {
        val l = latest.removePrefix("v").trim()
        val c = current.removePrefix("v").trim()
        if (l.isEmpty()) return false
        if (c.isEmpty()) return true
        val lp = l.split('.')
        val cp = c.split('.')
        if (lp.size >= 2 && cp.size >= 2) {
            val lParts = lp.map { it.toIntOrNull() }
            val cParts = cp.map { it.toIntOrNull() }
            if (lParts.all { it != null } && cParts.all { it != null }) {
                val n = maxOf(lParts.size, cParts.size)
                for (i in 0 until n) {
                    val lv = lParts.getOrNull(i) ?: 0
                    val cv = cParts.getOrNull(i) ?: 0
                    if (lv != cv) return lv > cv
                }
                return false
            }
        }
        return l != c
    }

    @JvmStatic
    fun getBinarySizeBytes(context: Context?): Long {
        val f = resolveBinaryFile(context) ?: return 0L
        return if (f.isFile) f.length() else 0L
    }

    @JvmStatic
    fun probeInstalledBinary(context: Context?): OpenCodeElfProbe.ProbeResult? {
        val f = resolveBinaryFile(context) ?: return null
        if (!f.isFile) return null
        val path = f.absolutePath
        val len = f.length()
        val mtime = f.lastModified()
        val cached = cachedProbeResult
        if (cached != null && path == cachedProbePath && len == cachedProbeLength && mtime == cachedProbeMtime) {
            return cached
        }
        val res = OpenCodeElfProbe.probeFile(f)
        cachedProbePath = path
        cachedProbeLength = len
        cachedProbeMtime = mtime
        cachedProbeResult = res
        return res
    }

    private fun invalidateProbeCache() {
        cachedProbePath = ""
        cachedProbeLength = -1L
        cachedProbeMtime = -1L
        cachedProbeResult = null
    }

    @JvmStatic
    fun resolveBinaryFile(context: Context?): File? {
        val ctx = context?.applicationContext ?: context ?: return null
        migrateLegacyInstall(ctx)
        val custom = OpenCodePrefs.getCustomBinaryPath(ctx)
        if (custom.isNotBlank()) {
            val rewritten = OpenCodeInstallMigration.rewriteLegacyPath(custom, ctx.filesDir)
            val f = File(rewritten)
            if (f.isFile) return f
        }
        val def = File(defaultInstallDir(ctx), "opencode")
        if (def.isFile) return def
        val legacy = File(OpenCodeInstallMigration.legacyInstallDir(ctx.filesDir), "opencode")
        return if (legacy.isFile) legacy else null
    }

    @JvmStatic
    fun defaultInstallDir(context: Context): File {
        val ctx = context.applicationContext ?: context
        migrateLegacyInstall(ctx)
        return OpenCodeInstallMigration.installDir(ctx.filesDir)
    }

    @JvmStatic
    fun migrateLegacyInstall(context: Context?) {
        val ctx = context?.applicationContext ?: context ?: return
        val filesDir = ctx.filesDir ?: return
        OpenCodeInstallMigration.migrate(filesDir)
        val custom = OpenCodePrefs.getCustomBinaryPath(ctx)
        val pty = OpenCodePrefs.getPtyBinaryPath(ctx)
        val nextCustom = OpenCodeInstallMigration.rewriteLegacyPath(custom, filesDir)
        val nextPty = OpenCodeInstallMigration.rewriteLegacyPath(pty, filesDir)
        if (nextCustom != custom || nextPty != pty) {
            OpenCodePrefs.rewriteInstallPaths(ctx, nextCustom, nextPty)
        }
    }

    /**
     * Starts a background download + install. If [customUrl] is blank, queries
     * GitHub Releases latest API for `opencode-linux-arm64.tar.gz`.
     */
    @JvmStatic
    fun installAsync(
        context: Context?,
        customUrl: String?,
        expectedSha256: String?,
        l: Listener?
    ): Boolean {
        val ctx = context?.applicationContext ?: context ?: return false
        if (!running.compareAndSet(false, true)) return false
        cancelled.set(false)
        if (l != null) listener = l

        val thread = Thread({
            try {
                val url = customUrl?.trim().orEmpty()
                val sha = expectedSha256?.trim()?.lowercase(Locale.US).orEmpty()
                if (url.isNotEmpty()) {
                    if (!url.lowercase(Locale.US).endsWith(".tar.gz")) {
                        publish(State(state = "error", lastError = "Custom URL must point to a .tar.gz archive"))
                        return@Thread
                    }
                    if (!isAllowedUrl(url)) {
                        publish(State(state = "error", lastError = "Blocked URL host; only trusted HTTPS hosts allowed"))
                        return@Thread
                    }
                    downloadAndInstall(ctx, url, cmdVersion = "", sha)
                } else {
                    publish(State(state = "checking", message = "Checking GitHub Releases..."))
                    val rel = fetchLatestRelease()
                    if (rel == null) {
                        if (lastState.state != "error" || lastState.lastError.isBlank()) {
                            publish(State(state = "error", lastError = "Could not resolve official glibc opencode-linux-arm64.tar.gz asset"))
                        }
                        return@Thread
                    }
                    downloadAndInstall(ctx, rel.downloadUrl, rel.version, sha.ifEmpty { rel.expectedSha })
                }
            } catch (t: Throwable) {
                Log.w(TAG, "OpenCode install failed", t)
                publish(State(state = "error", lastError = t.message ?: "Install failed"))
            } finally {
                running.set(false)
            }
        }, "OpenCodeInstaller")
        thread.isDaemon = true
        thread.start()
        return true
    }

    /** Imports a local OpenCode binary from an Android content:// URI or filesystem path. */
    @JvmStatic
    fun importFromUriOrPath(context: Context?, uriOrPath: String?): Boolean {
        val ctx = context?.applicationContext ?: context ?: return false
        val raw = uriOrPath?.trim().orEmpty()
        if (raw.isEmpty()) return false
        return try {
            val dir = defaultInstallDir(ctx)
            if (!dir.isDirectory) dir.mkdirs()
            val target = File(dir, "opencode")
            if (raw.startsWith("content://") || raw.startsWith("file://")) {
                val uri = Uri.parse(raw)
                val input = ctx.contentResolver.openInputStream(uri) ?: return false
                input.use { ins -> target.outputStream().use { outs -> ins.copyTo(outs) } }
            } else {
                val src = File(raw)
                if (!src.isFile) return false
                src.inputStream().use { ins -> target.outputStream().use { outs -> ins.copyTo(outs) } }
            }
            finalizeBinary(ctx, target, version = OpenCodePrefs.getInstalledVersion(ctx), sha = "", pty = null)
        } catch (t: Throwable) {
            Log.w(TAG, "OpenCode import failed", t)
            publish(State(state = "error", lastError = t.message ?: "Import failed"))
            false
        }
    }

    internal data class ReleaseAsset(
        val downloadUrl: String,
        val version: String,
        val expectedSha: String = ""
    )

    /**
     * Selects the glibc Linux ARM64 `.tar.gz` release asset, preferring the exact
     * `opencode-linux-arm64.tar.gz` name and strictly rejecting `-musl`, desktop,
     * `.AppImage`, `.deb`, and `.rpm` artifacts (which fail under Paragrav's glibc loader).
     */
    @JvmStatic
    internal fun selectLinuxArm64Asset(assets: JSONArray?): ReleaseAsset? {
        if (assets == null) return null
        var fallback: ReleaseAsset? = null
        for (i in 0 until assets.length()) {
            val a = assets.optJSONObject(i) ?: continue
            val name = a.optString("name", "").trim().lowercase(Locale.US)
            if (!name.endsWith(".tar.gz")) continue
            if (!name.contains("linux") || !name.contains("arm64")) continue
            if (name.contains("musl") || name.contains("desktop") || name.contains("baseline")) continue
            val u = a.optString("browser_download_url", "").trim()
            if (!isAllowedUrl(u)) continue
            val digest = a.optString("digest", "").trim()
            val sha = if (digest.startsWith("sha256:", ignoreCase = true)) {
                digest.substring(7).lowercase(Locale.US)
            } else {
                ""
            }
            val candidate = ReleaseAsset(u, "", sha)
            if (name == "opencode-linux-arm64.tar.gz") {
                return candidate
            }
            if (fallback == null) {
                fallback = candidate
            }
        }
        return fallback
    }

    private fun fetchLatestRelease(): ReleaseAsset? {
        var conn: HttpURLConnection? = null
        try {
            val url = URL(RELEASES_API_URL)
            conn = (url.openConnection() as HttpURLConnection).apply {
                connectTimeout = 15000
                readTimeout = 15000
                requestMethod = "GET"
                setRequestProperty("Accept", "application/vnd.github+json")
                setRequestProperty("User-Agent", USER_AGENT)
                instanceFollowRedirects = true
            }
            val code = conn.responseCode
            if (code != 200) {
                val hint = if (code == 403 || code == 429) " (GitHub API rate limit; try again shortly)" else ""
                publish(State(state = "error", lastError = "GitHub Releases API returned HTTP $code$hint"))
                return null
            }
            val body = conn.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() }
            val json = JSONObject(body)
            val tag = json.optString("tag_name", "").removePrefix("v")
            val selected = selectLinuxArm64Asset(json.optJSONArray("assets")) ?: run {
                publish(State(state = "error", lastError = "Latest OpenCode release does not provide a glibc opencode-linux-arm64.tar.gz asset"))
                return null
            }
            return selected.copy(version = tag)
        } catch (t: Throwable) {
            Log.w(TAG, "Failed to query GitHub Releases", t)
            publish(State(state = "error", lastError = "Failed to query GitHub Releases: ${t.message ?: t}"))
            return null
        } finally {
            conn?.disconnect()
        }
    }

    @JvmStatic
    internal fun sha256Required(expectedSha: String?): Boolean {
        return expectedSha?.trim().orEmpty().isNotEmpty()
    }

    private fun downloadAndInstall(ctx: Context, urlStr: String, cmdVersion: String, expectedSha: String) {
        if (!sha256Required(expectedSha)) {
            publish(State(state = "error", lastError = "SHA-256 is required for OpenCode downloads"))
            return
        }
        val dir = defaultInstallDir(ctx)
        if (!dir.isDirectory) dir.mkdirs()
        val stagingDir = File(dir, ".staging-${System.currentTimeMillis()}")
        val tmpArchive = File(ctx.cacheDir, "opencode-arm64.tar.gz.tmp")
        var conn: HttpURLConnection? = null
        try {
            publish(State(state = "downloading", percent = 0, message = "Connecting to download server...", version = cmdVersion))
            val firstConn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
                connectTimeout = 20000
                readTimeout = 30000
                requestMethod = "GET"
                setRequestProperty("User-Agent", USER_AGENT)
                instanceFollowRedirects = false
            }
            conn = firstConn
            var hops = 0
            var activeConn: HttpURLConnection = firstConn
            while (activeConn.responseCode in 301..308 && hops < 5) {
                val location = activeConn.getHeaderField("Location")
                if (location.isNullOrBlank()) {
                    publish(State(state = "error", lastError = "Redirect missing Location header"))
                    return
                }
                if (!isAllowedUrl(location)) {
                    publish(State(state = "error", lastError = "Blocked redirect to untrusted host"))
                    return
                }
                activeConn.disconnect()
                activeConn = (URL(location).openConnection() as HttpURLConnection).apply {
                    connectTimeout = 20000
                    readTimeout = 30000
                    requestMethod = "GET"
                    setRequestProperty("User-Agent", USER_AGENT)
                    instanceFollowRedirects = false
                }
                conn = activeConn
                hops++
            }
            if (activeConn.responseCode != 200) {
                publish(State(state = "error", lastError = "Download HTTP ${activeConn.responseCode}"))
                return
            }
            val total = activeConn.contentLengthLong.coerceAtLeast(0L)
            if (total > MAX_DOWNLOAD_BYTES) {
                publish(State(state = "error", lastError = "Archive exceeds 400 MiB limit"))
                return
            }
            val md = MessageDigest.getInstance("SHA-256")
            var readBytes = 0L
            var lastPct = -1
            var lastReportedBytes = 0L
            BufferedInputStream(activeConn.inputStream).use { ins ->
                FileOutputStream(tmpArchive).use { outs ->
                    val buf = ByteArray(32768)
                    while (true) {
                        if (cancelled.get()) {
                            publish(State(state = "idle", percent = 0, message = "Cancelled", version = cmdVersion))
                            return
                        }
                        val n = ins.read(buf)
                        if (n <= 0) break
                        readBytes += n
                        if (readBytes > MAX_DOWNLOAD_BYTES) {
                            publish(State(state = "error", lastError = "Download exceeded 400 MiB limit"))
                            return
                        }
                        outs.write(buf, 0, n)
                        md.update(buf, 0, n)
                        if (total > 0) {
                            val pct = ((readBytes * 100L) / total).toInt().coerceIn(0, 100)
                            if (pct != lastPct) {
                                lastPct = pct
                                publish(
                                    State(
                                        state = "downloading",
                                        percent = pct,
                                        message = "Downloading OpenCode... ${pct}% (${formatMiB(readBytes)} / ${formatMiB(total)})",
                                        version = cmdVersion
                                    )
                                )
                            }
                        } else if (readBytes - lastReportedBytes >= 512L * 1024L) {
                            lastReportedBytes = readBytes
                            publish(
                                State(
                                    state = "downloading",
                                    percent = 0,
                                    message = "Downloading OpenCode... ${formatMiB(readBytes)}",
                                    version = cmdVersion
                                )
                            )
                        }
                    }
                }
            }
            val actualSha = md.digest().joinToString("") { "%02x".format(it) }
            if (!actualSha.equals(expectedSha, ignoreCase = true)) {
                publish(State(state = "error", lastError = "SHA-256 mismatch (expected $expectedSha, got $actualSha)"))
                return
            }
            publish(State(state = "verifying", percent = 100, message = "Verifying & extracting archive...", version = cmdVersion))
            if (!stagingDir.mkdirs() && !stagingDir.isDirectory) {
                publish(State(state = "error", lastError = "Failed to create staging directory"))
                return
            }
            extractTarGz(tmpArchive, stagingDir)
            val stagedBin = findExtractedBinary(stagingDir, "opencode")
            val stagedPty = findExtractedBinary(stagingDir, "opencode-pty")
            if (stagedBin == null) {
                publish(State(state = "error", lastError = "Archive did not contain opencode binary"))
                return
            }
            val probe = OpenCodeElfProbe.probeFile(stagedBin)
            if (probe.kind == OpenCodeElfProbe.ElfKind.INVALID) {
                publish(State(state = "error", lastError = "Invalid binary: ${probe.error}"))
                return
            }
            if (probe.kind == OpenCodeElfProbe.ElfKind.MUSL) {
                publish(
                    State(
                        state = "error",
                        lastError = "Unsupported musl build (${probe.interp}). Use the glibc opencode-linux-arm64.tar.gz release."
                    )
                )
                return
            }
            val targetBin = File(dir, "opencode")
            val targetPty = if (stagedPty != null) File(dir, "opencode-pty") else null
            moveAtomically(stagedBin, targetBin)
            if (stagedPty != null && targetPty != null) {
                moveAtomically(stagedPty, targetPty)
            }
            finalizeBinary(ctx, targetBin, cmdVersion, actualSha, targetPty)
        } catch (t: Throwable) {
            if (cancelled.get()) {
                publish(State(state = "idle", percent = 0, message = "Cancelled", version = cmdVersion))
            } else {
                publish(State(state = "error", lastError = t.message ?: "Download failed"))
            }
        } finally {
            try { conn?.disconnect() } catch (_: Throwable) {}
            try { if (tmpArchive.exists()) tmpArchive.delete() } catch (_: Throwable) {}
            try { if (stagingDir.exists()) stagingDir.deleteRecursively() } catch (_: Throwable) {}
        }
    }

    private fun moveAtomically(src: File, dst: File) {
        if (dst.exists()) dst.delete()
        if (!src.renameTo(dst)) {
            src.copyTo(dst, overwrite = true)
            src.delete()
        }
    }

    private fun formatMiB(bytes: Long): String {
        val mib = bytes.toDouble() / (1024.0 * 1024.0)
        return String.format(Locale.US, "%.1f MB", mib)
    }

    private fun finalizeBinary(ctx: Context, bin: File, version: String, sha: String, pty: File?): Boolean {
        if (!bin.isFile) {
            publish(State(state = "error", lastError = "Extracted archive did not contain opencode binary"))
            return false
        }
        val probe = OpenCodeElfProbe.probeFile(bin)
        if (probe.kind == OpenCodeElfProbe.ElfKind.INVALID) {
            publish(State(state = "error", lastError = "Invalid binary: ${probe.error}"))
            bin.delete()
            invalidateProbeCache()
            return false
        }
        if (probe.kind == OpenCodeElfProbe.ElfKind.MUSL) {
            publish(
                State(
                    state = "error",
                    lastError = "Unsupported musl build (${probe.interp}). Use the glibc opencode-linux-arm64.tar.gz release."
                )
            )
            bin.delete()
            invalidateProbeCache()
            return false
        }
        try {
            bin.setExecutable(true, true)
            pty?.setExecutable(true, true)
        } catch (_: Throwable) {
        }
        val finalSha = sha.ifEmpty { computeSha256(bin) }
        OpenCodePrefs.setInstalledMetadata(
            ctx,
            version = version,
            sha256 = finalSha,
            elfKind = probe.kind.name,
            binaryPath = bin.absolutePath,
            ptyPath = pty?.absolutePath ?: ""
        )
        invalidateProbeCache()
        publish(
            State(
                state = "installed",
                percent = 100,
                message = "OpenCode installed (${probe.kind.name})",
                version = version,
                lastError = ""
            )
        )
        return true
    }

    private fun findExtractedBinary(dir: File, name: String): File? {
        val direct = File(dir, name)
        if (direct.isFile) return direct
        return dir.walkTopDown().maxDepth(2).firstOrNull { it.isFile && it.name == name }
    }

    internal fun extractTarGz(archive: File, destDir: File) {
        var totalExtracted = 0L
        var count = 0
        val destCanon = destDir.canonicalFile
        GZIPInputStream(BufferedInputStream(archive.inputStream())).use { gz ->
            val header = ByteArray(512)
            while (true) {
                if (cancelled.get()) throw IOException("Cancelled")
                val n = readFully(gz, header, 512)
                if (n <= 0) break
                if (isZeroBlock(header)) break
                if (++count > MAX_ENTRIES) throw IOException("Too many archive entries")
                val prefix = String(header, 345, 155, Charsets.UTF_8).substringBefore('\u0000').trim()
                val baseName = String(header, 0, 100, Charsets.UTF_8).substringBefore('\u0000').trim()
                val rawName = if (prefix.isNotEmpty()) "$prefix/$baseName" else baseName
                val name = rawName.removePrefix("./")
                if (name.isEmpty() || name.contains("..")) continue
                val sizeOct = String(header, 124, 12, Charsets.US_ASCII).trim().trim('\u0000')
                val size = sizeOct.toLongOrNull(8) ?: 0L
                val typeFlag = header[156].toInt().toChar()
                val padded = ((size + 511L) / 512L) * 512L
                val outFile = File(destCanon, name)
                val outCanon = outFile.canonicalFile
                if (!outCanon.path.startsWith(destCanon.path + File.separator) && outCanon != destCanon) {
                    skipExact(gz, padded)
                    continue
                }
                if (typeFlag == '0' || typeFlag == '\u0000') {
                    totalExtracted += size
                    if (totalExtracted > MAX_UNCOMPRESSED_BYTES) throw IOException("Archive exceeds uncompressed size limit")
                    outCanon.parentFile?.mkdirs()
                    FileOutputStream(outCanon).use { outs ->
                        var left = size
                        val buf = ByteArray(16384)
                        while (left > 0) {
                            val r = gz.read(buf, 0, minOf(buf.size.toLong(), left).toInt())
                            if (r <= 0) break
                            outs.write(buf, 0, r)
                            left -= r
                        }
                    }
                    val rem = padded - size
                    if (rem > 0) skipExact(gz, rem)
                } else {
                    skipExact(gz, padded)
                }
            }
        }
    }

    private fun readFully(ins: java.io.InputStream, buf: ByteArray, len: Int): Int {
        var off = 0
        while (off < len) {
            val r = ins.read(buf, off, len - off)
            if (r <= 0) break
            off += r
        }
        return off
    }

    private fun isZeroBlock(b: ByteArray): Boolean {
        for (x in b) if (x.toInt() != 0) return false
        return true
    }

    private fun skipExact(ins: java.io.InputStream, count: Long) {
        var left = count
        val buf = ByteArray(4096)
        while (left > 0) {
            val r = ins.read(buf, 0, minOf(buf.size.toLong(), left).toInt())
            if (r <= 0) break
            left -= r
        }
    }

    @JvmStatic
    fun computeSha256(file: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { ins ->
            val buf = ByteArray(32768)
            while (true) {
                val n = ins.read(buf)
                if (n <= 0) break
                md.update(buf, 0, n)
            }
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }

    private fun publish(st: State) {
        lastState = st
        try { listener?.onState(st) } catch (_: Throwable) {}
        for (l in extraListeners) {
            try { l.onState(st) } catch (_: Throwable) {}
        }
    }
}
