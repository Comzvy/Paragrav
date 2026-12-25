package com.paragrav.engine.opencode

import android.content.Context
import android.util.Base64
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.core.CoreEnvironment
import com.paragrav.core.CoreLauncher
import com.paragrav.runtime.RuntimeManager
import com.paragrav.util.ProcessUtils
import com.paragrav.util.SensitiveDataRedactor
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.Proxy
import java.net.URL
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Supervises the OpenCode binary (`opencode serve --hostname 127.0.0.1 --port <port>`).
 * Auto-detects Bionic/static vs glibc ELF binaries: glibc binaries are launched
 * through Paragrav's bundled glibc loader + `liblse_compat.so`.
 */
class OpenCodeSupervisor(
    context: Context,
    private val runtime: RuntimeManager
) {
    private val appContext: Context = context.applicationContext
    private val lock = Any()
    private val stopFlag = AtomicBoolean(false)

    @Volatile private var process: Process? = null
    @Volatile private var worker: Thread? = null
    @Volatile private var activePort: Int = 0
    @Volatile private var activeVersion: String = ""
    @Volatile private var lastError: String? = null
    @Volatile private var authHeader: String = ""

    @Volatile
    var onReady: ((port: Int) -> Unit)? = null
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
                if (!p.waitFor(1500, java.util.concurrent.TimeUnit.MILLISECONDS)) {
                    p.destroyForcibly()
                }
            } catch (_: Throwable) {
                try { p.destroyForcibly() } catch (_: Throwable) {}
            }
        }
    }

    private fun runLoop() {
        try {
            val ctx = appContext
            val binary = OpenCodeInstaller.resolveBinaryFile(ctx)
            if (binary == null) {
                val err = "OpenCode binary not installed"
                lastError = err
                Log.w(TAG, err)
                return
            }
            val probe = OpenCodeElfProbe.probeFile(binary)
            if (probe.kind == OpenCodeElfProbe.ElfKind.INVALID) {
                val err = "Invalid OpenCode binary: ${probe.error}"
                lastError = err
                Log.w(TAG, err)
                return
            }

            if (OpenCodePrefs.isAutoSyncByok(ctx)) {
                syncConfigForContext(ctx)
            }

            val preferredPort = if (BuildConfig.DEBUG) 45274 else 45273
            val port = resolveOpenCodePort(preferredPort)
            val secret = randomHex(32)
            val username = "opencode"
            authHeader = "Basic " + Base64.encodeToString("$username:$secret".toByteArray(Charsets.UTF_8), Base64.NO_WRAP)

            val cmd = buildCommand(ctx, binary, probe.kind, port)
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
            env["XDG_CONFIG_HOME"] = File(ctx.filesDir, ".config").absolutePath
            env["XDG_DATA_HOME"] = File(ctx.filesDir, ".local/share").absolutePath
            env["NO_PROXY"] = "127.0.0.1,localhost,::1"
            env["no_proxy"] = "127.0.0.1,localhost,::1"
            if (probe.kind == OpenCodeElfProbe.ElfKind.GLIBC) {
                env.remove("LD_LIBRARY_PATH")
                env.remove("LD_PRELOAD")
            }

            val proc = pb.start()
            process = proc
            startLogDrain(proc)
            val ready = waitForReady(port, authHeader)
            if (ready) {
                activePort = port
                activeVersion = OpenCodePrefs.getInstalledVersion(ctx)
                onReady?.invoke(port)
                try { proc.waitFor() } catch (_: InterruptedException) {}
            } else {
                val err = "OpenCode server did not become ready on 127.0.0.1:$port"
                lastError = err
                Log.w(TAG, err)
                destroyCurrentProcess()
            }
        } catch (t: Throwable) {
            lastError = t.message ?: t.toString()
            Log.w(TAG, "OpenCode supervisor error", t)
            destroyCurrentProcess()
        } finally {
            activePort = 0
            if (!stopFlag.get()) onStopped?.invoke()
        }
    }

    private fun buildCommand(
        ctx: Context,
        binary: File,
        kind: OpenCodeElfProbe.ElfKind,
        port: Int
    ): List<String> {
        val serveArgs = listOf(
            binary.absolutePath,
            "serve",
            "--hostname", "127.0.0.1",
            "--port", port.toString()
        )
        if (kind == OpenCodeElfProbe.ElfKind.GLIBC) {
            val binDir = runtime.getBinDir()
            val libDir = runtime.getLibDir()
            val loader = File(binDir, "ld-linux-aarch64.so.1")
            if (loader.isFile) {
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
        }
        return serveArgs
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

    private fun waitForReady(port: Int, auth: String): Boolean {
        val deadline = System.currentTimeMillis() + 45000L
        while (!stopFlag.get() && System.currentTimeMillis() < deadline) {
            if (probeHealth(port, auth)) return true
            ProcessUtils.sleep(150L)
        }
        return false
    }

    private fun probeHealth(port: Int, auth: String): Boolean {
        val paths = arrayOf("/global/health", "/api/info")
        for (p in paths) {
            var conn: HttpURLConnection? = null
            try {
                conn = (URL("http://127.0.0.1:$port$p").openConnection(Proxy.NO_PROXY) as HttpURLConnection).apply {
                    connectTimeout = 500
                    readTimeout = 700
                    requestMethod = "GET"
                    setRequestProperty("Authorization", auth)
                    instanceFollowRedirects = false
                }
                if (conn.responseCode in 200..299) return true
            } catch (_: Throwable) {
            } finally {
                try { conn?.disconnect() } catch (_: Throwable) {}
            }
        }
        return false
    }

    private fun startLogDrain(proc: Process) {
        val t = Thread({
            try {
                proc.inputStream.bufferedReader(Charsets.UTF_8).use { br ->
                    while (true) {
                        val line = br.readLine() ?: break
                        val red = SensitiveDataRedactor.redactLine(line)
                        Log.d(TAG, red)
                    }
                }
            } catch (_: Throwable) {
            }
        }, "OpenCodeLogDrain")
        t.isDaemon = true
        t.start()
    }

    private fun randomHex(bytes: Int): String {
        val b = ByteArray(bytes)
        SecureRandom().nextBytes(b)
        return b.joinToString("") { "%02x".format(it) }
    }

    companion object {
        private const val TAG = "OpenCodeSupervisor"

        @JvmStatic
        fun syncConfigForContext(context: Context): Boolean {
            val ctx = context.applicationContext ?: context
            val gwPort = AiModelManager.resolveGatewayPort(ctx)
            val localPort = 45272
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
            return OpenCodeConfigSync.syncFile(cfgFile, gwPort, localPort, byokModels, localModels, mcpServers)
        }
    }
}
