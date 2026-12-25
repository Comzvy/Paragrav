package com.paragrav.engine.opencode

import android.content.Context
import android.net.Uri
import android.util.Log
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.GZIPInputStream

/**
 * Downloads the official OpenCode ARM64 release from GitHub Releases
 * (`https://api.github.com/repos/anomalyco/opencode/releases/latest`) or from a
 * user-supplied HTTPS archive URL, verifies optional SHA-256, safely extracts
 * `tar.gz`, validates the ELF64/AArch64 header, and installs it under
 * `$HOME/runtime/opencode/` with permissions `0755`.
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
        val lastError: String = ""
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

    @JvmStatic
    fun setListener(l: Listener?) {
        listener = l
    }

    @JvmStatic
    fun getState(): State = lastState

    @JvmStatic
    fun cancel() {
        cancelled.set(true)
        publish(lastState.copy(state = "idle", message = "Cancelled"))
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
        val f = resolveBinaryFile(context)
        return f != null && f.isFile && f.canExecute()
    }

    @JvmStatic
    fun resolveBinaryFile(context: Context?): File? {
        val ctx = context?.applicationContext ?: context ?: return null
        val custom = OpenCodePrefs.getCustomBinaryPath(ctx)
        if (custom.isNotBlank()) {
            val f = File(custom)
            if (f.isFile) return f
        }
        val def = File(File(ctx.filesDir, "runtime/opencode"), "opencode")
        return if (def.isFile) def else null
    }

    @JvmStatic
    fun defaultInstallDir(context: Context): File {
        val ctx = context.applicationContext ?: context
        return File(ctx.filesDir, "runtime/opencode")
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
                        publish(State(state = "error", lastError = "Could not resolve official opencode-linux-arm64.tar.gz asset"))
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

    private data class ReleaseAsset(
        val downloadUrl: String,
        val version: String,
        val expectedSha: String = ""
    )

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
            if (conn.responseCode != 200) {
                publish(State(state = "error", lastError = "GitHub Releases API returned HTTP ${conn.responseCode}"))
                return null
            }
            val body = conn.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() }
            val json = JSONObject(body)
            val tag = json.optString("tag_name", "").removePrefix("v")
            val assets = json.optJSONArray("assets") ?: return null
            var chosenUrl = ""
            var chosenSha = ""
            for (i in 0 until assets.length()) {
                val a = assets.optJSONObject(i) ?: continue
                val name = a.optString("name", "").lowercase(Locale.US)
                if (name.contains("linux") && name.contains("arm64") && name.endsWith(".tar.gz")) {
                    val u = a.optString("browser_download_url", "")
                    if (isAllowedUrl(u)) {
                        chosenUrl = u
                        val digest = a.optString("digest", "")
                        if (digest.startsWith("sha256:")) {
                            chosenSha = digest.removePrefix("sha256:").lowercase(Locale.US)
                        }
                        break
                    }
                }
            }
            if (chosenUrl.isEmpty()) return null
            return ReleaseAsset(chosenUrl, tag, chosenSha)
        } catch (t: Throwable) {
            Log.w(TAG, "Failed to query GitHub Releases", t)
            return null
        } finally {
            conn?.disconnect()
        }
    }

    private fun downloadAndInstall(ctx: Context, urlStr: String, cmdVersion: String, expectedSha: String) {
        val dir = defaultInstallDir(ctx)
        if (!dir.isDirectory) dir.mkdirs()
        val tmpArchive = File(ctx.cacheDir, "opencode-arm64.tar.gz.tmp")
        var conn: HttpURLConnection? = null
        try {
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
                val location = activeConn.getHeaderField("Location") ?: return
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
            BufferedInputStream(activeConn.inputStream).use { ins ->
                FileOutputStream(tmpArchive).use { outs ->
                    val buf = ByteArray(32768)
                    while (true) {
                        if (cancelled.get()) {
                            publish(State(state = "idle", message = "Cancelled"))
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
                                publish(State(state = "downloading", percent = pct, message = "Downloading OpenCode... ${pct}%", version = cmdVersion))
                            }
                        }
                    }
                }
            }
            val actualSha = md.digest().joinToString("") { "%02x".format(it) }
            if (expectedSha.isNotEmpty() && !actualSha.equals(expectedSha, ignoreCase = true)) {
                publish(State(state = "error", lastError = "SHA-256 mismatch (expected $expectedSha, got $actualSha)"))
                return
            }
            publish(State(state = "verifying", message = "Verifying & extracting archive...", version = cmdVersion))
            extractTarGz(tmpArchive, dir)
            val bin = findExtractedBinary(dir, "opencode")
            val pty = findExtractedBinary(dir, "opencode-pty")
            if (bin == null || !finalizeBinary(ctx, bin, cmdVersion, actualSha, pty)) {
                publish(State(state = "error", lastError = "Archive did not contain opencode binary"))
                return
            }
            publish(State(state = "installed", percent = 100, message = "OpenCode installed", version = cmdVersion))
        } catch (t: Throwable) {
            publish(State(state = "error", lastError = t.message ?: "Download failed"))
        } finally {
            try { conn?.disconnect() } catch (_: Throwable) {}
            try { if (tmpArchive.exists()) tmpArchive.delete() } catch (_: Throwable) {}
        }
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
        publish(
            State(
                state = "installed",
                percent = 100,
                message = "OpenCode installed (${probe.kind.name})",
                version = version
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
    }
}
