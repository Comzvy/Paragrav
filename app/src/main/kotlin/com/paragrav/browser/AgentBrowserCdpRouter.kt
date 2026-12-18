package com.paragrav.browser

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.IBinder
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.util.IoUtil
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.charset.StandardCharsets

/**
 * Main-process owner of the loopback CDP router for `chrome-devtools-mcp`.
 * Lazily binds [AgentBrowserService] in `:browser` on first non-external
 * CDP connection so idle RAM overhead stays zero until needed.
 */
class AgentBrowserCdpRouter(context: Context) : CdpLoopbackProxyCore.BackendResolver {

    private class AdapterEndpoint(
        val port: Int,
        val token: String?,
    )

    private val appContext: Context = context.applicationContext
    private val core: CdpLoopbackProxyCore = CdpLoopbackProxyCore(
        this.appContext.filesDir,
        this.appContext.cacheDir,
        DEFAULT_PORT,
        this,
    )
    private val bindLock = Any()

    @Volatile
    private var bound: Boolean = false

    @Volatile
    private var cachedAdapterToken: String? = null

    private val serviceConnection = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName?, service: IBinder?) {
            Log.i(TAG, "Bound to AgentBrowserService (:browser)")
        }

        override fun onServiceDisconnected(name: ComponentName?) {
            Log.w(TAG, "AgentBrowserService disconnected; will re-bind on next CDP call")
            synchronized(bindLock) {
                bound = false
                cachedAdapterToken = null
            }
        }

        override fun onBindingDied(name: ComponentName?) {
            Log.w(TAG, "AgentBrowserService binding died; unbinding to allow fresh re-bind")
            unbindQuietlyLocked()
        }

        override fun onNullBinding(name: ComponentName?) {
            Log.w(TAG, "AgentBrowserService returned null binding; unbinding")
            unbindQuietlyLocked()
        }
    }

    private fun unbindQuietlyLocked() {
        synchronized(bindLock) {
            if (bound) {
                try {
                    appContext.unbindService(serviceConnection)
                } catch (_: Throwable) {
                }
            }
            bound = false
            cachedAdapterToken = null
        }
    }

    fun start() {
        try {
            val port = core.start()
            if (port > 0) {
                Log.i(TAG, "CDP router listening on http://127.0.0.1:$port")
            }
        } catch (e: IOException) {
            Log.w(TAG, "Failed to start CDP router: ${e.message}")
        }
    }

    fun stop() {
        synchronized(bindLock) {
            if (bound) {
                try {
                    appContext.unbindService(serviceConnection)
                } catch (_: Throwable) {
                }
                bound = false
            }
        }
        core.stop()
    }

    fun getPort(): Int = core.getPort()

    fun getActiveMode(): String = core.getActiveBackendMode()

    fun getStatusJson(): JSONObject = JSONObject().apply {
        try {
            put("ok", true)
            put("cdp_port", getPort())
            put("mode", getActiveMode())
        } catch (_: Throwable) {
        }
    }

    override fun getBuiltinAdapterToken(): String? = cachedAdapterToken

    @Throws(IOException::class)
    override fun ensureBuiltinBackendPort(): Int = resolveBuiltinEndpoint().port

    @Throws(IOException::class)
    override fun resolveBuiltinEndpoint(): CdpLoopbackProxyCore.BuiltinEndpoint {
        val stateFile = AgentBrowserService.getStateFile(appContext.filesDir)
        val existing = readReachableAdapterEndpoint(stateFile)
        if (existing != null) {
            cachedAdapterToken = existing.token
            return CdpLoopbackProxyCore.BuiltinEndpoint(existing.port, existing.token)
        }

        // If bound was already true while endpoint is unreachable (e.g. :browser died or adapter failed),
        // force unbind+rebind so Android restarts AgentBrowserService cleanly.
        ensureServiceBound(forceRebind = bound)

        val deadline = System.currentTimeMillis() + 10000L
        while (System.currentTimeMillis() < deadline) {
            val ep = readReachableAdapterEndpoint(stateFile)
            if (ep != null) {
                cachedAdapterToken = ep.token
                return CdpLoopbackProxyCore.BuiltinEndpoint(ep.port, ep.token)
            }
            try {
                Thread.sleep(100)
            } catch (e: InterruptedException) {
                Thread.currentThread().interrupt()
                throw IOException("Interrupted waiting for AgentBrowserService", e)
            }
        }
        throw IOException("Timed out waiting for :browser CDP adapter")
    }

    @Throws(IOException::class)
    private fun ensureServiceBound(forceRebind: Boolean) {
        synchronized(bindLock) {
            if (bound) {
                if (!forceRebind) {
                    return
                }
                try {
                    appContext.unbindService(serviceConnection)
                } catch (_: Throwable) {
                }
                bound = false
                cachedAdapterToken = null
            }
            val intent = Intent(appContext, AgentBrowserService::class.java)
            val ok = appContext.bindService(intent, serviceConnection, Context.BIND_AUTO_CREATE)
            if (!ok) {
                throw IOException("bindService(AgentBrowserService) returned false")
            }
            bound = true
        }
    }

    companion object {
        private const val TAG = "AgentBrowserCdpRouter"

        @JvmField
        val DEFAULT_PORT: Int = BuildConfig.GATEWAY_PORT + 10

        private fun readReachableAdapterEndpoint(stateFile: File): AdapterEndpoint? {
            if (!stateFile.isFile || stateFile.length() <= 0L || stateFile.length() > 512L) {
                return null
            }
            try {
                FileInputStream(stateFile).use { input ->
                    val buf = ByteArray(stateFile.length().toInt())
                    val read = IoUtil.readFully(input, buf)
                    val text = String(buf, 0, read, StandardCharsets.UTF_8)
                    val lines = text.trim().split(Regex("\\r?\\n"))
                    if (lines.size < 2) {
                        return null
                    }
                    val port = lines[1].trim().toInt()
                    if (port !in 1..65535) {
                        return null
                    }
                    val token = if (lines.size >= 3) lines[2].trim() else null
                    if (isPortReachable(port, 150)) {
                        return AdapterEndpoint(port, token?.takeIf { it.isNotEmpty() })
                    }
                }
            } catch (_: Exception) {
            }
            return null
        }

        private fun isPortReachable(port: Int, timeoutMs: Int): Boolean {
            return try {
                Socket().use { sock ->
                    sock.connect(InetSocketAddress(InetAddress.getByName("127.0.0.1"), port), timeoutMs)
                    true
                }
            } catch (_: IOException) {
                false
            }
        }
    }
}
