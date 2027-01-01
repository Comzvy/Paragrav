package com.paragrav.ai

import android.system.Os
import android.util.Log
import com.paragrav.util.ProcessUtils
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.nio.charset.StandardCharsets
import java.security.SecureRandom
import java.util.Locale
import java.util.UUID
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

/**
 * Manages the optional loopback Go BYOK proxy sidecar (`$PREFIX/bin/agy-svc byok`).
 *
 * Uses strict `127.0.0.1` loopback binding and parses the startup JSON line emitted by
 * `go/internal/byok`'s `cmdRemote`:
 * `{"ok":true,"service":"...","pid":1234,"port":45678,"cloudCodeUrl":"...","healthUrl":"..."}`.
 *
 * Callers can probe [isHealthy] and route BYOK requests to [currentEndpoint] while retaining
 * full fallback to Kotlin's [CloudCodeHybridProxy] whenever the sidecar is unavailable.
 */
object GoByokSidecar {

    private const val TAG = "GoByokSidecar"
    internal const val LOOPBACK_HOST = "127.0.0.1"
    private const val HEALTH_TIMEOUT_MS = 2_000
    private const val STOP_TIMEOUT_MS = 2_000L
    private const val START_TIMEOUT_MS = 8_000L
    internal const val AUTH_TOKEN_ENV = "AGY_BYOK_TOKEN"
    internal const val HEADER_BYOK_TOKEN = "X-Agy-Byok-Token"

    data class StartupInfo(
        val ok: Boolean,
        val service: String,
        val pid: Int,
        val port: Int,
        val cloudCodeUrl: String,
        val healthUrl: String
    )

    @Volatile private var process: Process? = null
    @Volatile private var endpoint: StartupInfo? = null
    @Volatile private var authToken: String? = null

    private val diskTelemetryCacheLock = Any()
    private var diskTelemetryCachePath: String = ""
    private var diskTelemetryCacheMtime: Long = -1L
    private var diskTelemetryCacheLen: Long = -1L
    private var diskTelemetryCacheJson: JSONObject? = null

    /**
     * Resolves the Go BYOK executable under `prefix/bin`, preferring the unified multicall
     * `agy-svc` binary and falling back to standalone `agy-byok-proxy`.
     */
    @JvmStatic
    internal fun resolveBinary(prefix: File?): Pair<File, Boolean>? {
        if (prefix == null) return null
        val bin = File(prefix, "bin")
        val agySvc = File(bin, "agy-svc")
        if (agySvc.isFile && agySvc.canExecute()) {
            return agySvc to true
        }
        val standalone = File(bin, "agy-byok-proxy")
        if (standalone.isFile && standalone.canExecute()) {
            return standalone to false
        }
        return null
    }

    /**
     * Builds the strict loopback CLI command for starting the Go BYOK sidecar.
     * Pass `port = 0` to let the OS assign an ephemeral loopback port.
     */
    @JvmStatic
    internal fun buildCommand(
        binary: File,
        isMulticall: Boolean,
        port: Int,
        configFile: File,
        pidFile: File,
        upstreams: String? = null
    ): List<String> {
        val cmd = ArrayList<String>(12)
        cmd.add(binary.absolutePath)
        if (isMulticall) {
            cmd.add("byok")
        }
        cmd.add("--host")
        cmd.add(LOOPBACK_HOST)
        cmd.add("--port")
        cmd.add(port.coerceAtLeast(0).toString())
        cmd.add("--config")
        cmd.add(configFile.absolutePath)
        cmd.add("--pid-file")
        cmd.add(pidFile.absolutePath)
        if (!upstreams.isNullOrBlank()) {
            cmd.add("--upstream")
            cmd.add(upstreams.trim())
        }
        return cmd
    }

    /**
     * Resolves the first readable PEM CA certificate bundle available to the Android sidecar.
     * Prefers `$filesDir/runtime/certs/ca-certificates.crt`, then `$prefix/etc/tls/cert.pem`.
     */
    @JvmStatic
    internal fun resolveCertFile(prefix: File, filesDir: File? = prefix.parentFile): File? {
        val candidates = ArrayList<File>(2)
        if (filesDir != null) {
            candidates.add(File(File(File(filesDir, "runtime"), "certs"), "ca-certificates.crt"))
        }
        candidates.add(File(File(File(prefix, "etc"), "tls"), "cert.pem"))
        return candidates.firstOrNull { it.isFile && it.length() > 0L }
    }

    /**
     * Applies required runtime environment variables for the static Linux ARM64 Go sidecar on
     * Android so TLS certificate verification and DNS resolution work without desktop `/etc` paths.
     */
    @JvmStatic
    internal fun applyEnvironment(
        env: MutableMap<String, String>,
        prefix: File,
        filesDir: File? = prefix.parentFile
    ) {
        if (filesDir != null && env["HOME"].isNullOrBlank()) {
            env["HOME"] = filesDir.absolutePath
        }
        if (env["PREFIX"].isNullOrBlank()) {
            env["PREFIX"] = prefix.absolutePath
        }
        if (env["SSL_CERT_FILE"].isNullOrBlank()) {
            resolveCertFile(prefix, filesDir)?.let { cert ->
                env["SSL_CERT_FILE"] = cert.absolutePath
            }
        }
        val godebug = env["GODEBUG"]
        if (godebug.isNullOrBlank()) {
            env["GODEBUG"] = "netdns=go"
        } else if (!godebug.split(',').any { it.trim() == "netdns=go" }) {
            env["GODEBUG"] = "$godebug,netdns=go"
        }
        env.remove("LD_PRELOAD")
    }

    /** Generates a 256-bit hex sidecar secret. Never placed on argv. */
    @JvmStatic
    internal fun generateAuthToken(): String {
        val bytes = ByteArray(32)
        SecureRandom().nextBytes(bytes)
        val out = CharArray(64)
        val hex = "0123456789abcdef"
        for (i in bytes.indices) {
            val v = bytes[i].toInt() and 0xff
            out[i * 2] = hex[v ushr 4]
            out[i * 2 + 1] = hex[v and 0x0f]
        }
        return String(out)
    }

    @JvmStatic
    internal fun applyAuthToken(env: MutableMap<String, String>, token: String) {
        env[AUTH_TOKEN_ENV] = token
    }

    /** Parses the single startup JSON line written to stdout by `go/internal/byok`. */
    @JvmStatic
    internal fun parseStartupLine(line: String?): StartupInfo? {
        if (line.isNullOrBlank()) return null
        return try {
            val obj = JSONObject(line.trim())
            val ok = obj.optBoolean("ok", false)
            val port = obj.optInt("port", 0)
            val cloudCodeUrl = obj.optString("cloudCodeUrl", "")
            val healthUrl = obj.optString("healthUrl", "")
            if (!ok || port <= 0 || cloudCodeUrl.isEmpty() || healthUrl.isEmpty()) {
                return null
            }
            // Fail-closed: only accept strict loopback endpoints.
            if (!isLoopbackUrl(cloudCodeUrl) || !isLoopbackUrl(healthUrl)) {
                return null
            }
            StartupInfo(
                ok = true,
                service = obj.optString("service", ""),
                pid = obj.optInt("pid", 0),
                port = port,
                cloudCodeUrl = cloudCodeUrl,
                healthUrl = healthUrl
            )
        } catch (_: Throwable) {
            null
        }
    }

    /** Verifies whether a `/health` JSON payload reports `{"ok": true}`. */
    @JvmStatic
    internal fun isHealthyResponse(httpStatus: Int, body: String?): Boolean {
        if (httpStatus != 200 || body.isNullOrBlank()) return false
        return try {
            JSONObject(body).optBoolean("ok", false)
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    internal fun isLoopbackUrl(rawUrl: String): Boolean {
        return try {
            val u = URL(rawUrl)
            if (!u.userInfo.isNullOrEmpty() || u.port <= 0) return false
            val host = u.host?.lowercase(Locale.US)?.trim('[', ']') ?: return false
            (u.protocol.equals("http", ignoreCase = true) || u.protocol.equals("https", ignoreCase = true)) &&
                (host == "127.0.0.1" || host == "localhost" || host == "::1")
        } catch (_: Throwable) {
            false
        }
    }

    /** Builds the CloudCode `v1internal:*` inference endpoint URL on the sidecar. */
    @JvmStatic
    internal fun buildInferenceUrl(info: StartupInfo, isStream: Boolean): String {
        val base = info.cloudCodeUrl.trimEnd('/')
        return if (isStream) {
            "$base/v1internal:streamGenerateContent?alt=sse"
        } else {
            "$base/v1internal:generateContent"
        }
    }

    /**
     * Clones the CloudCode request payload (shallow top-level copy) and pins `model` to
     * [byokModelKey] without mutating the caller's [JSONObject] or re-parsing nested payloads.
     */
    @JvmStatic
    internal fun buildInferenceRequestBody(byokModelKey: String, cloudCodeReq: JSONObject): String {
        val clone = JSONObject()
        val keys = cloudCodeReq.keys()
        while (keys.hasNext()) {
            val k = keys.next()
            clone.put(k, cloudCodeReq.opt(k))
        }
        clone.put("model", byokModelKey)
        return clone.toString()
    }

    /**
     * Forwards a CloudCode BYOK inference request to the running Go sidecar and writes the HTTP
     * response to [clientOut]. Returns `true` when the response was handled (including client
     * cancellation); returns `false` before any bytes are committed so the caller can safely fall
     * back to the Kotlin proxy.
     */
    @JvmStatic
    internal fun forwardInference(
        byokModelKey: String,
        cloudCodeReq: JSONObject,
        isStream: Boolean,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream,
        activeUpstream: java.util.concurrent.atomic.AtomicReference<HttpURLConnection?>,
        clientCancelled: java.util.concurrent.atomic.AtomicBoolean
    ): Boolean {
        val info = currentEndpoint() ?: return false
        if (!isLoopbackUrl(info.cloudCodeUrl)) return false
        if (clientCancelled.get()) return true

        val url = buildInferenceUrl(info, isStream)
        var conn: HttpURLConnection? = null
        try {
            conn = URL(url).openConnection() as HttpURLConnection
            conn.requestMethod = "POST"
            conn.doOutput = true
            conn.connectTimeout = 5_000
            conn.readTimeout = if (isStream) {
                CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS
            } else {
                CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
            }
            conn.setRequestProperty("Content-Type", "application/json; charset=utf-8")
            currentAuthToken()?.let { conn.setRequestProperty(HEADER_BYOK_TOKEN, it) }
            activeUpstream.set(conn)

            val payload = buildInferenceRequestBody(byokModelKey, cloudCodeReq)
                .toByteArray(StandardCharsets.UTF_8)
            conn.outputStream.use { out ->
                out.write(payload)
                out.flush()
            }
            if (clientCancelled.get()) return true

            val status = conn.responseCode
            val contentType = conn.contentType?.takeIf { it.isNotBlank() }
                ?: if (isStream) "text/event-stream; charset=utf-8" else "application/json; charset=utf-8"
            val contentEncoding = conn.contentEncoding?.takeIf { it.isNotBlank() }
            val upstreamIn = try {
                if (status in 200..299) conn.inputStream else conn.errorStream
            } catch (_: IOException) {
                conn.errorStream
            }
            CloudCodeHybridProxy.writeChunkedStreamResponse(
                status = status,
                contentType = contentType,
                contentEncoding = contentEncoding,
                upstreamIn = upstreamIn,
                clientOut = clientOut,
                metrics = null
            )
            logInfo("forwarded BYOK inference to Go sidecar (status=$status, stream=$isStream)")
            return true
        } catch (_: Throwable) {
            return clientOut.isCommitted() || clientCancelled.get()
        } finally {
            activeUpstream.compareAndSet(conn, null)
            conn?.disconnect()
        }
    }

    @JvmStatic
    fun currentEndpoint(): StartupInfo? {
        val proc = process
        val info = endpoint
        return if (proc != null && ProcessUtils.isAlive(proc) && info != null) info else null
    }

    @JvmStatic
    internal fun currentAuthToken(): String? = authToken?.takeIf { it.isNotBlank() }

    @JvmStatic
    fun isRunning(): Boolean = currentEndpoint() != null

    /** Returns the runtime telemetry JSON file path persisted by the Go BYOK sidecar. */
    @JvmStatic
    internal fun sidecarTelemetryFile(filesDir: File): File =
        File(File(filesDir, "runtime"), "ai_telemetry_v1.json")

    /** Derives the loopback base URL (`http://127.0.0.1:<port>`) from [info]. */
    private fun resolveLoopbackBaseUrl(info: StartupInfo): String? {
        val candidate = info.healthUrl.takeIf { it.isNotBlank() } ?: info.cloudCodeUrl
        if (!isLoopbackUrl(candidate)) return null
        return try {
            val u = URL(candidate)
            val port = u.port
            if (port <= 0) return null
            "${u.protocol}://${u.host}:$port"
        } catch (_: Throwable) {
            null
        }
    }

    @JvmStatic
    internal fun buildTelemetryUrl(info: StartupInfo, raw: Boolean): String? {
        val base = resolveLoopbackBaseUrl(info) ?: return null
        return if (raw) "$base/telemetry?raw=1" else "$base/telemetry?range=month"
    }

    @JvmStatic
    internal fun buildTelemetryResetUrl(info: StartupInfo): String? {
        val base = resolveLoopbackBaseUrl(info) ?: return null
        return "$base/telemetry/reset"
    }

    /**
     * Fetches telemetry recorded by the Go BYOK sidecar (live in-memory raw payload when
     * supported, or disk-backed `runtime/ai_telemetry_v1.json` plus live snapshot overlay for
     * older `agy-svc` binaries or when the sidecar is stopped).
     */
    @JvmStatic
    internal fun fetchTelemetryPayload(filesDir: File?): AiTelemetryStore.SidecarTelemetryPayload? {
        var rawJson: JSONObject? = null
        var snapshotJson: JSONObject? = null
        var activeStreams = 0
        var liveTps = 0.0

        val info = currentEndpoint()
        if (info != null && isLoopbackUrl(info.cloudCodeUrl)) {
            val rawUrl = buildTelemetryUrl(info, raw = true)
            if (rawUrl != null) {
                val resp = httpGetJson(rawUrl, timeoutMs = 400)
                if (resp != null) {
                    resp.optJSONObject("live")?.let { live ->
                        activeStreams = live.optInt("activeStreams", 0).coerceAtLeast(0)
                        liveTps = live.optDouble("liveTokPerSec", 0.0).takeIf { it.isFinite() && it >= 0.0 } ?: 0.0
                    }
                    if (resp.has("hourly") || resp.has("daily")) {
                        rawJson = resp
                    } else if (resp.has("recent") || resp.has("summary")) {
                        // Older prebuilt agy-svc ignores ?raw=1 and returns a TelemetrySnapshot.
                        snapshotJson = resp
                    }
                }
            }
        }

        if (rawJson == null && filesDir != null) {
            val diskFile = sidecarTelemetryFile(filesDir)
            if (diskFile.isFile && diskFile.length() > 0L) {
                val path = diskFile.absolutePath
                val mtime = diskFile.lastModified()
                val len = diskFile.length()
                synchronized(diskTelemetryCacheLock) {
                    if (
                        diskTelemetryCacheJson != null &&
                        diskTelemetryCachePath == path &&
                        diskTelemetryCacheMtime == mtime &&
                        diskTelemetryCacheLen == len
                    ) {
                        rawJson = diskTelemetryCacheJson
                    } else {
                        val parsed = try {
                            JSONObject(diskFile.readText(StandardCharsets.UTF_8))
                        } catch (_: Throwable) {
                            null
                        }
                        if (parsed != null) {
                            diskTelemetryCachePath = path
                            diskTelemetryCacheMtime = mtime
                            diskTelemetryCacheLen = len
                            diskTelemetryCacheJson = parsed
                            rawJson = parsed
                        }
                    }
                }
            }
        }

        if (rawJson == null && snapshotJson == null && activeStreams == 0 && liveTps <= 0.0) {
            return null
        }
        return AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = rawJson,
            snapshotJson = snapshotJson,
            activeStreams = activeStreams,
            liveTokPerSec = liveTps
        )
    }

    /** Clears Go BYOK sidecar telemetry both in memory (when running) and on disk. */
    @JvmStatic
    internal fun resetTelemetry(filesDir: File?) {
        val info = currentEndpoint()
        if (info != null) {
            val resetUrl = buildTelemetryResetUrl(info)
            if (resetUrl != null) {
                httpPostEmpty(resetUrl, timeoutMs = 1_500)
            }
        }
        synchronized(diskTelemetryCacheLock) {
            diskTelemetryCachePath = ""
            diskTelemetryCacheMtime = -1L
            diskTelemetryCacheLen = -1L
            diskTelemetryCacheJson = null
        }
        if (filesDir != null) {
            try {
                val f = sidecarTelemetryFile(filesDir)
                if (f.exists()) f.delete()
            } catch (_: Throwable) {
            }
        }
    }

    private fun httpGetJson(url: String, timeoutMs: Int): JSONObject? {
        if (!isLoopbackUrl(url)) return null
        var conn: HttpURLConnection? = null
        return try {
            conn = URL(url).openConnection() as HttpURLConnection
            conn.requestMethod = "GET"
            conn.connectTimeout = timeoutMs
            conn.readTimeout = timeoutMs
            currentAuthToken()?.let { conn.setRequestProperty(HEADER_BYOK_TOKEN, it) }
            val code = conn.responseCode
            if (code !in 200..299) return null
            val body = conn.inputStream?.bufferedReader(StandardCharsets.UTF_8)?.use { it.readText() }
                ?: return null
            if (body.isBlank()) null else JSONObject(body)
        } catch (_: Throwable) {
            null
        } finally {
            conn?.disconnect()
        }
    }

    private fun httpPostEmpty(url: String, timeoutMs: Int): Boolean {
        if (!isLoopbackUrl(url)) return false
        var conn: HttpURLConnection? = null
        return try {
            conn = URL(url).openConnection() as HttpURLConnection
            conn.requestMethod = "POST"
            conn.doOutput = false
            conn.connectTimeout = timeoutMs
            conn.readTimeout = timeoutMs
            currentAuthToken()?.let { conn.setRequestProperty(HEADER_BYOK_TOKEN, it) }
            conn.responseCode in 200..299
        } catch (_: Throwable) {
            false
        } finally {
            conn?.disconnect()
        }
    }

    /** Returns the private runtime config file path used by the Go BYOK sidecar. */
    @JvmStatic
    internal fun sidecarConfigFile(filesDir: File): File =
        File(File(filesDir, "runtime"), "byok-sidecar-config.json")

    /** Returns the runtime PID file path used by the Go BYOK sidecar. */
    @JvmStatic
    internal fun sidecarPidFile(filesDir: File): File =
        File(File(filesDir, "runtime"), "byok-sidecar.pid")

    /**
     * Atomically synchronizes the BYOK JSON config to a private runtime file readable by
     * `agy-svc byok`. Returns the target config [File] on success.
     */
    @JvmStatic
    internal fun syncConfigFile(filesDir: File, configJson: String): File {
        val target = sidecarConfigFile(filesDir)
        val parent = target.parentFile ?: filesDir
        if (!parent.exists() && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("cannot create runtime directory: ${parent.absolutePath}")
        }
        val tmp = File(parent, ".${target.name}.${UUID.randomUUID()}.tmp")
        val bytes = configJson.toByteArray(StandardCharsets.UTF_8)
        try {
            if (tmp.createNewFile()) {
                applyPrivateMode(tmp)
            }
            FileOutputStream(tmp).use { out ->
                applyPrivateMode(tmp)
                out.write(bytes)
                out.flush()
                try {
                    out.fd.sync()
                } catch (_: Throwable) {
                }
            }
            if (!tmp.renameTo(target)) {
                if (target.exists() && !target.delete()) {
                    throw IOException("cannot replace config file: ${target.absolutePath}")
                }
                if (!tmp.renameTo(target)) {
                    throw IOException("cannot rename config temp file to ${target.absolutePath}")
                }
            }
            applyPrivateMode(target)
            return target
        } catch (t: Throwable) {
            tmp.delete()
            throw t
        }
    }

    private fun applyPrivateMode(f: File) {
        try {
            Os.chmod(f.absolutePath, 0x180) // 0600 (rw-------)
        } catch (_: Throwable) {
        }
        try {
            f.setReadable(false, false)
            f.setReadable(true, true)
            f.setWritable(false, false)
            f.setWritable(true, true)
            f.setExecutable(false, false)
        } catch (_: Throwable) {
        }
    }

    /** Starts the Go BYOK sidecar on loopback, returning its verified startup info or null. */
    @JvmStatic
    @Synchronized
    fun start(
        prefix: File,
        configFile: File,
        pidFile: File,
        port: Int = 0,
        upstreams: String? = null
    ): StartupInfo? {
        currentEndpoint()?.let { existing ->
            if (checkHealth(existing.healthUrl)) {
                return existing
            }
            stop()
        }

        val resolved = resolveBinary(prefix) ?: return null
        val (bin, isMulticall) = resolved
        val cmd = buildCommand(bin, isMulticall, port, configFile, pidFile, upstreams)
        val token = generateAuthToken()
        return try {
            val pb = ProcessBuilder(cmd)
            applyEnvironment(pb.environment(), prefix)
            applyAuthToken(pb.environment(), token)
            pb.redirectErrorStream(false)
            val proc = pb.start()
            drainQuietly(proc.errorStream, "GoByokSidecarStderr")
            val line = readStartupLine(proc.inputStream, START_TIMEOUT_MS)
            if (line == null) {
                proc.destroy()
                ProcessUtils.waitFor(proc, STOP_TIMEOUT_MS, TimeUnit.MILLISECONDS)
                if (ProcessUtils.isAlive(proc)) ProcessUtils.destroyForciblyCompat(proc)
                return null
            }
            drainQuietly(proc.inputStream, "GoByokSidecarStdout")
            val info = parseStartupLine(line)
            authToken = token
            if (info == null || !checkHealth(info.healthUrl)) {
                authToken = null
                proc.destroy()
                ProcessUtils.waitFor(proc, STOP_TIMEOUT_MS, TimeUnit.MILLISECONDS)
                if (ProcessUtils.isAlive(proc)) ProcessUtils.destroyForciblyCompat(proc)
                return null
            }
            process = proc
            endpoint = info
            logInfo("started Go BYOK sidecar on port ${info.port} (pid=${info.pid})")
            info
        } catch (e: IOException) {
            authToken = null
            logWarn("failed to start Go BYOK sidecar: ${e.message}")
            null
        } catch (_: InterruptedException) {
            authToken = null
            Thread.currentThread().interrupt()
            null
        }
    }

    private fun readStartupLine(stream: InputStream, timeoutMs: Long): String? {
        val holder = AtomicReference<String?>(null)
        val readerThread = Thread({
            try {
                val buf = StringBuilder()
                while (true) {
                    val b = stream.read()
                    if (b < 0) break
                    if (b == '\n'.code) break
                    if (b != '\r'.code) buf.append(b.toChar())
                    if (buf.length > 16_384) break
                }
                holder.set(if (buf.isEmpty()) null else buf.toString())
            } catch (_: Throwable) {
            }
        }, "GoByokSidecarStartup")
        readerThread.isDaemon = true
        readerThread.start()
        return try {
            readerThread.join(timeoutMs)
            if (readerThread.isAlive) {
                null
            } else {
                holder.get()
            }
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            null
        }
    }

    private fun drainQuietly(stream: InputStream?, threadName: String) {
        if (stream == null) return
        val t = Thread({
            try {
                val buf = ByteArray(4096)
                while (stream.read(buf) >= 0) {
                    // Drain so the child never blocks on a full pipe.
                }
            } catch (_: Throwable) {
            }
        }, threadName)
        t.isDaemon = true
        t.start()
    }

    /** Stops the running Go BYOK sidecar process if any. */
    @JvmStatic
    @Synchronized
    fun stop() {
        val proc = process
        process = null
        endpoint = null
        authToken = null
        if (proc == null) return
        try {
            proc.destroy()
            if (!ProcessUtils.waitFor(proc, STOP_TIMEOUT_MS, TimeUnit.MILLISECONDS)) {
                ProcessUtils.destroyForciblyCompat(proc)
            }
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            ProcessUtils.destroyForciblyCompat(proc)
        } catch (_: Throwable) {
        }
    }

    @JvmStatic
    fun checkHealth(healthUrl: String): Boolean {
        if (!isLoopbackUrl(healthUrl)) return false
        var conn: HttpURLConnection? = null
        return try {
            conn = URL(healthUrl).openConnection() as HttpURLConnection
            conn.requestMethod = "GET"
            conn.connectTimeout = HEALTH_TIMEOUT_MS
            conn.readTimeout = HEALTH_TIMEOUT_MS
            currentAuthToken()?.let { conn.setRequestProperty(HEADER_BYOK_TOKEN, it) }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader(StandardCharsets.UTF_8)?.use { it.readText() }
            isHealthyResponse(code, body)
        } catch (_: Throwable) {
            false
        } finally {
            conn?.disconnect()
        }
    }

    private fun logInfo(msg: String) {
        try {
            Log.i(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun logWarn(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }
}
