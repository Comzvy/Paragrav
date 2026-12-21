package com.paragrav.runtime

import android.content.Context
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreEnvironment
import com.paragrav.core.CoreRuntimeState
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.update.CoreUpdateManager
import java.io.File
import java.security.SecureRandom
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Unpacks the bundled native runtime (assets/runtime) and web UI (assets/web)
 * into getFilesDir(), verifies the runtime manifest hashes (fail-closed), and
 * describes how to launch the patched core through the glibc loader.
 *
 * targetSdk 28 is required so the loader/core can be exec'd from the data dir.
 */
class RuntimeManager(context: Context) {

    private val appContext: Context = context.applicationContext
    private val csrfToken: String = UUID.randomUUID().toString()
    private val hubAuthSecret: String = generateHexSecret(32)
    private val paths = RuntimePaths(context)
    private val network = NetworkMonitorHolder(context)

    /** Guards against starting the background env install more than once. */
    private val envInstallStarted = AtomicBoolean(false)

    private val configuredHttpsPort: Int = RuntimeConfig.httpsPort(appContext)

    @Volatile
    private var activeHttpsPort: Int = configuredHttpsPort

    fun appContext(): Context = appContext

    fun getConfiguredHttpsPort(): Int = configuredHttpsPort

    fun getHttpsPort(): Int = activeHttpsPort

    fun setActiveHttpsPort(port: Int) {
        if (port in 1..65535) {
            activeHttpsPort = port
        }
    }

    fun getCsrfToken(): String = csrfToken

    fun getHubAuthSecret(): String = hubAuthSecret

    fun getRuntimeDir(): File = paths.getRuntimeDir()

    fun getWebDir(): File = paths.getWebDir()

    fun getBinDir(): File = paths.getBinDir()

    fun getLibDir(): File = paths.getLibDir()

    fun getCertFile(): File = paths.getCertFile()

    fun getGeminiDir(): File = paths.getGeminiDir()

    fun getAppDataDir(): File = paths.getAppDataDir()

    fun getProjectsDir(): File = paths.getProjectsDir()

    /**
     * Phase 1: extract `assets/runtime` (the core + glibc) and the web UI,
     * verify the runtime manifest sha256 (fail-closed), and prepare DNS/onboarding.
     * Idempotent: a runtime whose marker is present and whose manifest still
     * verifies is reused.
     */
    @Synchronized
    fun installCore() {
        CoreInstaller.installCore(this)
    }

    /**
     * Phase 2: extract the bionic toolchain and regenerate `runtime/bin`
     * bridges on a daemon thread, in parallel with core startup. Best-effort.
     */
    fun installEnvInBackground() {
        EnvInstallScheduler.schedule(this, envInstallStarted)
    }

    /** Loader + flags + env required to boot the patched core. */
    fun coreCommand(): Array<String> {
        return coreCommand(
            AiModelManager.shouldUseLocalCloudCodeProxy(
                appContext,
                CloudCodeHybridProxy.hasSwitchedAccountOverride()
            )
        )
    }

    /** Loader + flags required to boot the patched core with a pre-resolved CloudCode proxy decision. */
    fun coreCommand(useLocalCloudCodeProxy: Boolean): Array<String> {
        val bin = getBinDir()
        val lib = getLibDir()
        val loader = File(bin, RuntimePaths.LOADER_NAME)
        val core = File(bin, RuntimePaths.CORE_NAME)
        val lseCompat = File(lib, "liblse_compat.so")
        if (!loader.isFile) {
            throw IllegalStateException("glibc loader missing: $loader")
        }
        if (!core.isFile) {
            throw IllegalStateException("core binary missing: $core")
        }

        val cmd = ArrayList<String>(28)
        cmd.add(loader.absolutePath)
        cmd.add("--library-path")
        cmd.add(lib.absolutePath)
        if (lseCompat.isFile) {
            cmd.add("--preload")
            cmd.add(lseCompat.absolutePath)
        }
        cmd.add(core.absolutePath)
        cmd.add("--standalone")
        // Upstream liblanguage_server.so CLI contract: selects antigravity_state.pbtxt and CloudCode IDE auth.
        cmd.add("--override_ide_name")
        cmd.add("antigravity")
        cmd.add("--subclient_type")
        cmd.add("hub")
        cmd.add("--override_ide_version")
        cmd.add(CoreUpdateManager.resolveActiveCoreVersion(appContext.filesDir))
        cmd.add("--override_user_agent_name")
        cmd.add("antigravity")
        // Upstream v2.42.0+ generates an ephemeral in-memory self-signed TLS cert on every boot
        // (incompatible with Android WebView static network_security_config subresource trust)
        // and serves the identical ConnectRPC + /connect-websocket + UI mux on --http_server_port.
        cmd.add("--http_server_port")
        cmd.add(getHttpsPort().toString())
        // CSRF token is passed via ANTIGRAVITY_SERVER_CSRF_TOKEN in applyEnvironment()
        // (read and immediately unset by language_server's ResolveCsrfTokensFromEnv)
        // instead of --csrf_token argv so it stays out of /proc/<pid>/cmdline.
        // Stable across builds: HOME/.gemini/<APP_DATA_DIR_NAME>.
        cmd.add("--app_data_dir")
        cmd.add(RuntimePaths.APP_DATA_DIR_NAME)
        cmd.add("--web_bundle_path")
        cmd.add(getWebDir().absolutePath)
        if (useLocalCloudCodeProxy) {
            cmd.add("--cloud_code_endpoint")
            cmd.add(
                SystemGatewayServer.buildCloudCodeEndpointUrl(
                    AiModelManager.resolveGatewayPort(appContext),
                    AiModelManager.readPublishedGatewayToken(appContext.filesDir),
                ),
            )
        }
        cmd.add("--enable_sidecars")
        cmd.add("--read_hub_auth_secret_from_stdin")

        return cmd.toTypedArray()
    }

    fun applyEnvironment(pb: ProcessBuilder) {
        CoreEnvironment.apply(this, pb)
        applyCsrfTokenEnv(pb)
    }

    fun applyEnvironment(pb: ProcessBuilder, useLocalCloudCodeProxy: Boolean) {
        AiModelManager.runWithLaunchCloudCodeProxyMode(useLocalCloudCodeProxy, Runnable {
            CoreEnvironment.apply(this@RuntimeManager, pb)
        })
        applyCsrfTokenEnv(pb)
    }

    private fun applyCsrfTokenEnv(pb: ProcessBuilder?) {
        if (pb != null && csrfToken.isNotEmpty()) {
            pb.environment()[ENV_SERVER_CSRF_TOKEN] = csrfToken
        }
    }

    // ---- network config ---------------------------------------------------

    /** Start watching the default network; on changes the DNS config is rewritten. */
    fun startNetworkMonitor() {
        network.start()
    }

    /** Unregisters the process network callback when the core service stops. */
    fun stopNetworkMonitor() {
        network.unregister()
    }

    /**
     * Refresh DNS config in place. Rewriting resolv.conf is enough for a running
     * core: it uses GODEBUG=netdns=go and re-reads the file, so the process is
     * not restarted.
     */
    @Synchronized
    fun refreshNetwork() {
        writeNetworkConfig()
        if (CoreRuntimeState.serverUrl != null) {
            Log.d(TAG, "network changed; rewrote DNS config (core stays up)")
        } else {
            Log.d(TAG, "network changed; DNS config refreshed")
        }
    }

    @Synchronized
    fun writeNetworkConfig() {
        NetworkConfigWriter.write(appContext)
    }

    companion object {
        private const val TAG = "RuntimeManager"
        private val HEX_CHARS = "0123456789abcdef".toCharArray()
        private val SECURE_RANDOM = SecureRandom()

        @JvmField
        val CORE_VERSION: String = RuntimeConfig.CORE_VERSION

        /** Env var read (and immediately unset) by language_server's ResolveCsrfTokensFromEnv. */
        const val ENV_SERVER_CSRF_TOKEN = "ANTIGRAVITY_SERVER_CSRF_TOKEN"

        private fun generateHexSecret(byteCount: Int): String {
            val bytes = ByteArray(byteCount)
            SECURE_RANDOM.nextBytes(bytes)
            val chars = CharArray(byteCount * 2)
            for (i in 0 until byteCount) {
                val v = bytes[i].toInt() and 0xFF
                chars[i * 2] = HEX_CHARS[v ushr 4]
                chars[i * 2 + 1] = HEX_CHARS[v and 0x0F]
            }
            return String(chars)
        }
    }
}
