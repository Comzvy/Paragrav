package com.paragrav.engine.opencode

import android.content.Context
import android.util.Base64
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.ai.local.LocalModelStore
import com.paragrav.core.CoreEnvironment
import com.paragrav.core.CoreLauncher
import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.RuntimeManager
import com.paragrav.runtime.RuntimePaths
import com.paragrav.util.ProcessUtils
import com.paragrav.util.SensitiveDataRedactor
import java.io.File
import java.io.FileWriter
import java.io.RandomAccessFile
import java.net.HttpURLConnection
import java.net.Proxy
import java.net.URL
import java.security.SecureRandom
import java.util.ArrayDeque
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Supervises the OpenCode binary (`opencode serve --hostname 127.0.0.1 --port <port>`).
 * Auto-detects Bionic/static vs glibc ELF binaries: glibc binaries are launched
 * through Paragrav's bundled glibc loader (`libloader.so`) + `liblse_compat.so`.
 */
class OpenCodeSupervisor(
    context: Context,
    private val runtime: RuntimeManager
) {
    private val appContext: Context = context.applicationContext
    private val lock = Any()
    private val stopFlag = AtomicBoolean(false)
    private val recentLinesLock = Any()
    private val recentLines = ArrayDeque<String>(MAX_TAIL_LINES)

    @Volatile private var process: Process? = null
    @Volatile private var worker: Thread? = null
    @Volatile private var activePort: Int = 0
    @Volatile private var activeVersion: String = ""
    @Volatile private var lastError: String? = null
    @Volatile private var authHeader: String = ""

    @Volatile
    var onReady: ((port: Int) -> Unit)? = null
    @Volatile
    var onError: ((error: String) -> Unit)? = null
    @Volatile
    var onStopped: (() -> Unit)? = null

    fun getActivePort(): Int = activePort

    fun getLastError(): String? = lastError

    fun getAuthHeader(): String = authHeader

    fun start() = synchronized(lock) {
        val existing = worker
        if (existing != null && existing.isAlive && !stopFlag.get()) return@synchronized
        stopFlag.set(false)
        lastError = null
        synchronized(recentLinesLock) { recentLines.clear() }
        worker = Thread({ runLoop() }, "OpenCodeSupervisor").also { it.start() }
    }

    fun stop() = synchronized(lock) {
        stopFlag.set(true)
        destroyCurrentProcess()
        worker?.interrupt()
        activePort = 0
    }

    private fun destroyCurrentProcess() {
        val p = process
        process = null
        if (p != null) {
            try { p.destroy() } catch (_: Throwable) {}
            try {
                if (!ProcessUtils.waitFor(p, 1500, java.util.concurrent.TimeUnit.MILLISECONDS)) {
                    ProcessUtils.destroyForciblyCompat(p)
                }
            } catch (_: Throwable) {
                ProcessUtils.destroyForciblyCompat(p)
            }
        }
    }

    private fun runLoop() {
        var reportedReady = false
        var errorMessage: String? = null
        try {
            val ctx = appContext
            val logFile = resolveLogFile(ctx)
            truncateLogFile(logFile)
            val binary = OpenCodeInstaller.resolveBinaryFile(ctx)
            if (binary == null) {
                val err = "OpenCode binary not installed. Switch back to Antigravity or download OpenCode."
                errorMessage = err
                lastError = err
                appendLogLine(logFile, err)
                Log.w(TAG, err)
                return
            }
            val probe = OpenCodeElfProbe.probeFile(binary)
            if (probe.kind == OpenCodeElfProbe.ElfKind.INVALID) {
                val err = "Invalid OpenCode binary: ${probe.error}"
                errorMessage = err
                lastError = err
                appendLogLine(logFile, err)
                Log.w(TAG, err)
                return
            }
            if (probe.kind == OpenCodeElfProbe.ElfKind.MUSL) {
                val err = "Installed OpenCode binary is a musl build (${probe.interp}), which is incompatible with Paragrav's glibc runtime. Switch to Antigravity and reinstall OpenCode (glibc ARM64)."
                errorMessage = err
                lastError = err
                appendLogLine(logFile, err)
                Log.w(TAG, err)
                return
            }

            // Ensure bundled glibc loader + liblse_compat.so are extracted before spawning a GLIBC binary.
            if (probe.kind == OpenCodeElfProbe.ElfKind.GLIBC) {
                try {
                    val loader = File(runtime.getBinDir(), RuntimePaths.LOADER_NAME)
                    if (!loader.isFile) {
                        appendLogLine(logFile, "glibc loader missing; installing core runtime...")
                        runtime.installCore()
                    }
                } catch (t: Throwable) {
                    val err = "Failed to prepare glibc runtime for OpenCode: ${t.message ?: t}"
                    errorMessage = err
                    lastError = err
                    appendLogLine(logFile, err)
                    Log.w(TAG, err, t)
                    return
                }
            }

            if (OpenCodePrefs.isAutoSyncByok(ctx)) {
                syncConfigForContext(ctx)
            }

            val preferredPort = if (BuildConfig.DEBUG) 45274 else 45273
            val port = resolveOpenCodePort(preferredPort)
            val secret = randomHex(32)
            val username = "opencode"
            authHeader = "Basic " + Base64.encodeToString("$username:$secret".toByteArray(Charsets.UTF_8), Base64.NO_WRAP)

            val cmd = buildCommand(binary, probe.kind, port, runtime.getBinDir(), runtime.getLibDir())
            appendLogLine(
                logFile,
                "starting OpenCode (kind=${probe.kind.name}, version=${OpenCodePrefs.getInstalledVersion(ctx)}, port=$port, bin=${binary.name}, cmd0=${File(cmd[0]).name})"
            )

            val pb = ProcessBuilder(cmd)
            pb.directory(ctx.filesDir)
            pb.redirectErrorStream(true)
            val env = pb.environment()
            CoreEnvironment.apply(runtime, pb)
            env["OPENCODE_SERVER_USERNAME"] = username
            env["OPENCODE_SERVER_PASSWORD"] = secret
            val gwToken = AiModelManager.readPublishedGatewayToken(ctx.filesDir)
            if (!gwToken.isNullOrBlank()) {
                env["PARAGRAV_GATEWAY_TOKEN"] = gwToken
            }
            val xdgConfig = File(ctx.filesDir, ".config").apply { if (!isDirectory) mkdirs() }
            val xdgData = File(ctx.filesDir, ".local/share").apply { if (!isDirectory) mkdirs() }
            val xdgState = File(ctx.filesDir, ".local/state").apply { if (!isDirectory) mkdirs() }
            val xdgCache = File(ctx.cacheDir, "xdg-cache").apply { if (!isDirectory) mkdirs() }
            env["XDG_CONFIG_HOME"] = xdgConfig.absolutePath
            env["XDG_DATA_HOME"] = xdgData.absolutePath
            env["XDG_STATE_HOME"] = xdgState.absolutePath
            env["XDG_CACHE_HOME"] = xdgCache.absolutePath
            env["NO_PROXY"] = "127.0.0.1,localhost,::1"
            env["no_proxy"] = "127.0.0.1,localhost,::1"
            if (probe.kind == OpenCodeElfProbe.ElfKind.GLIBC) {
                env.remove("LD_LIBRARY_PATH")
                env.remove("LD_PRELOAD")
            }

            val proc = pb.start()
            process = proc
            val drainThread = startLogDrain(proc, logFile)
            val ready = waitForReady(proc, port, authHeader)
            if (ready) {
                CoreInstallRecovery.confirmReady(ctx.filesDir)
                activePort = port
                activeVersion = OpenCodePrefs.getInstalledVersion(ctx)
                reportedReady = true
                appendLogLine(logFile, "OpenCode ready on 127.0.0.1:$port")
                onReady?.invoke(port)
                val exitCode = try { proc.waitFor() } catch (_: InterruptedException) { null }
                if (!stopFlag.get() && exitCode != null) {
                    val tail = formatTail()
                    errorMessage = "OpenCode exited unexpectedly (code $exitCode)$tail"
                    lastError = errorMessage
                    appendLogLine(logFile, "OpenCode exited with code $exitCode")
                }
            } else if (!stopFlag.get()) {
                try { drainThread.join(400L) } catch (_: InterruptedException) {}
                val exitCode = readExitCodeOrNull(proc)
                val tail = formatTail()
                val err = if (exitCode != null) {
                    "OpenCode exited before becoming ready (exit code $exitCode)$tail"
                } else {
                    "OpenCode server did not become ready on 127.0.0.1:$port within ${READY_TIMEOUT_MS / 1000L}s$tail"
                }
                errorMessage = err
                lastError = err
                appendLogLine(logFile, err)
                Log.w(TAG, err)
                destroyCurrentProcess()
            }
        } catch (t: Throwable) {
            if (!stopFlag.get()) {
                val err = "OpenCode failed to start: ${t.message ?: t}"
                errorMessage = err
                lastError = err
                try { appendLogLine(resolveLogFile(appContext), err) } catch (_: Throwable) {}
                Log.w(TAG, "OpenCode supervisor error", t)
            }
            destroyCurrentProcess()
        } finally {
            activePort = 0
            if (!stopFlag.get()) {
                val err = errorMessage
                if (err != null) {
                    onError?.invoke(err)
                } else if (!reportedReady) {
                    onError?.invoke("OpenCode stopped unexpectedly")
                }
                onStopped?.invoke()
            }
        }
    }

    private fun readExitCodeOrNull(proc: Process): Int? = try {
        proc.exitValue()
    } catch (_: IllegalThreadStateException) {
        null
    }

    private fun resolveOpenCodePort(preferred: Int): Int {
        if (preferred in 1..65535 && !CoreLauncher.isReservedLoopbackPort(preferred)) {
            if (CoreLauncher.canBindLoopbackPort(preferred)) return preferred
        }
        return try {
            CoreLauncher.resolveAvailableHttpsPort(preferred)
        } catch (_: Throwable) {
            preferred
        }
    }

    private fun waitForReady(proc: Process, port: Int, auth: String): Boolean {
        val deadline = System.currentTimeMillis() + READY_TIMEOUT_MS
        while (!stopFlag.get() && System.currentTimeMillis() < deadline) {
            if (readExitCodeOrNull(proc) != null) {
                return false
            }
            if (probeHealth(port, auth)) return true
            ProcessUtils.sleep(150L)
        }
        return false
    }

    private fun probeHealth(port: Int, auth: String): Boolean {
        val paths = arrayOf("/api/info", "/global/health")
        for (p in paths) {
            var conn: HttpURLConnection? = null
            try {
                conn = (URL("http://127.0.0.1:$port$p").openConnection(Proxy.NO_PROXY) as HttpURLConnection).apply {
                    connectTimeout = 500
                    readTimeout = 700
                    requestMethod = "GET"
                    setRequestProperty("Authorization", auth)
                    setRequestProperty("Accept", "application/json")
                    instanceFollowRedirects = false
                }
                val code = conn.responseCode
                val contentType = conn.contentType
                if (isReadyJsonResponse(code, contentType)) return true
            } catch (_: Throwable) {
            } finally {
                try { conn?.disconnect() } catch (_: Throwable) {}
            }
        }
        return false
    }

    private fun startLogDrain(proc: Process, logFile: File): Thread {
        val t = Thread({
            try {
                proc.inputStream.bufferedReader(Charsets.UTF_8).use { br ->
                    while (true) {
                        val line = br.readLine() ?: break
                        val red = SensitiveDataRedactor.redactLine(line)
                        synchronized(recentLinesLock) {
                            if (recentLines.size >= MAX_TAIL_LINES) {
                                recentLines.removeFirst()
                            }
                            recentLines.addLast(red)
                        }
                        appendLogLine(logFile, red)
                        Log.d(TAG, red)
                    }
                }
            } catch (_: Throwable) {
            }
        }, "OpenCodeLogDrain")
        t.isDaemon = true
        t.start()
        return t
    }

    private fun formatTail(): String {
        val lines = synchronized(recentLinesLock) { recentLines.toList() }
        if (lines.isEmpty()) return ""
        return "\n--- opencode.log tail ---\n" + lines.joinToString("\n")
    }

    private fun randomHex(bytes: Int): String {
        val b = ByteArray(bytes)
        SecureRandom().nextBytes(b)
        return b.joinToString("") { "%02x".format(it) }
    }

    companion object {
        private const val TAG = "OpenCodeSupervisor"
        private const val READY_TIMEOUT_MS = 45000L
        private const val MAX_TAIL_LINES = 12
        private const val MAX_LOG_FILE_BYTES = 256L * 1024L

        @JvmStatic
        fun resolveLogFile(context: Context): File {
            val dir = File(context.filesDir, "logs")
            if (!dir.isDirectory) dir.mkdirs()
            return File(dir, "opencode.log")
        }

        @JvmStatic
        @JvmOverloads
        fun readLogTail(context: Context, maxBytes: Int = 32768): String {
            val file = try {
                resolveLogFile(context)
            } catch (_: Throwable) {
                return ""
            }
            if (!file.isFile) return ""
            val limit = maxBytes.coerceAtLeast(0)
            if (limit == 0) return ""
            return try {
                RandomAccessFile(file, "r").use { raf ->
                    val len = raf.length()
                    if (len <= 0L) return ""
                    val toRead = minOf(len, limit.toLong()).toInt()
                    val start = (len - toRead).coerceAtLeast(0L)
                    raf.seek(start)
                    val buf = ByteArray(toRead)
                    var off = 0
                    while (off < toRead) {
                        val n = raf.read(buf, off, toRead - off)
                        if (n <= 0) break
                        off += n
                    }
                    String(buf, 0, off, Charsets.UTF_8)
                }
            } catch (_: Throwable) {
                ""
            }
        }

        private fun truncateLogFile(file: File) {
            try {
                if (file.exists() && file.length() > MAX_LOG_FILE_BYTES) {
                    file.writeText("")
                }
            } catch (_: Throwable) {
            }
        }

        private fun appendLogLine(file: File, line: String) {
            try {
                FileWriter(file, true).use { fw ->
                    fw.write(line)
                    fw.write("\n")
                }
            } catch (_: Throwable) {
            }
        }

        /**
         * Returns true only for HTTP 2xx JSON responses so OpenCode v2's HTML SPA
         * fallback on unknown paths (e.g. `/global/health`) does not trigger false readiness.
         */
        @JvmStatic
        internal fun isReadyJsonResponse(statusCode: Int, contentType: String?): Boolean {
            if (statusCode !in 200..299) return false
            val ct = contentType?.lowercase(java.util.Locale.US).orEmpty()
            return ct.contains("json")
        }

        /**
         * Builds the launch command for [binary]. For [OpenCodeElfProbe.ElfKind.GLIBC],
         * uses Paragrav's bundled glibc loader ([RuntimePaths.LOADER_NAME] = `libloader.so`,
         * falling back to `ld-linux-aarch64.so.1` only if present) and fails fast when missing.
         */
        @JvmStatic
        internal fun buildCommand(
            binary: File,
            kind: OpenCodeElfProbe.ElfKind,
            port: Int,
            binDir: File,
            libDir: File
        ): List<String> {
            if (kind == OpenCodeElfProbe.ElfKind.MUSL) {
                throw IllegalStateException(
                    "OpenCode binary is a musl build, which is incompatible with Paragrav's glibc runtime. Reinstall OpenCode (glibc ARM64)."
                )
            }
            val serveArgs = listOf(
                binary.absolutePath,
                "serve",
                "--hostname", "127.0.0.1",
                "--port", port.toString()
            )
            if (kind == OpenCodeElfProbe.ElfKind.GLIBC) {
                val primaryLoader = File(binDir, RuntimePaths.LOADER_NAME)
                val fallbackLoader = File(binDir, "ld-linux-aarch64.so.1")
                val loader = when {
                    primaryLoader.isFile -> primaryLoader
                    fallbackLoader.isFile -> fallbackLoader
                    else -> throw IllegalStateException(
                        "glibc loader missing (${primaryLoader.absolutePath}). Open Antigravity once or reinstall runtime."
                    )
                }
                val cmd = ArrayList<String>(serveArgs.size + 4)
                cmd.add(loader.absolutePath)
                cmd.add("--library-path")
                cmd.add(libDir.absolutePath)
                val lse = File(libDir, "liblse_compat.so")
                if (lse.isFile) {
                    cmd.add("--preload")
                    cmd.add(lse.absolutePath)
                }
                cmd.addAll(serveArgs)
                return cmd
            }
            return serveArgs
        }

        @JvmStatic
        fun syncConfigForContext(context: Context): Boolean {
            val ctx = context.applicationContext ?: context
            val gwPort = AiModelManager.resolveGatewayPort(ctx)
            val localPort = LocalLlmManager.getActivePort().takeIf { it > 0 } ?: LocalModelStore.DEFAULT_PORT
            val byokModels = try {
                OpenCodeConfigSync.extractByokModelsFromConfig(AiModelManager.getConfig(ctx))
            } catch (_: Throwable) {
                emptyList()
            }
            val localModels = try {
                OpenCodeConfigSync.extractLocalModels(LocalLlmManager.getStateJson(ctx))
            } catch (_: Throwable) {
                emptyList()
            }
            val cfgFile = File(File(ctx.filesDir, ".config/opencode"), "opencode.json")
            val mcpServers = OpenCodeConfigSync.extractMcpServersFromFile(
                File(ctx.filesDir, ".gemini/config/mcp_config.json")
            )
            val ok = OpenCodeConfigSync.syncFile(cfgFile, gwPort, localPort, byokModels, localModels, mcpServers)
            if (ok) {
                OpenCodePrefs.setLastSyncAt(ctx, System.currentTimeMillis())
            }
            return ok
        }
    }
}
