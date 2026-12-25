package com.paragrav.engine.opencode

import android.content.Context
import com.paragrav.core.CoreServerService
import com.paragrav.runtime.RuntimeManager

/**
 * Central coordinator for mutually exclusive Antigravity vs OpenCode engine
 * switching. Ensures `language_server` and `opencode` are never running at the
 * same time.
 */
object EngineManager {

    @Volatile private var proxy: OpenCodeEngineProxy? = null
    @Volatile private var supervisor: OpenCodeSupervisor? = null

    @JvmStatic
    fun getActiveEngine(context: Context?): String = OpenCodePrefs.getActiveEngine(context)

    @JvmStatic
    fun getProxyPort(): Int = proxy?.getPort() ?: 0

    @JvmStatic
    fun getProxyToken(): String = proxy?.getSessionToken() ?: ""

    @JvmStatic
    fun getOpenCodePort(): Int = supervisor?.getActivePort() ?: 0

    @JvmStatic
    fun isOpenCodeRunning(): Boolean = (supervisor?.getActivePort() ?: 0) > 0

    @JvmStatic
    @JvmOverloads
    fun ensureOpenCodeStarted(
        context: Context,
        runtime: RuntimeManager,
        onReady: (() -> Unit)? = null,
        onError: ((String) -> Unit)? = null
    ) {
        val ctx = context.applicationContext ?: context
        val p = proxy ?: OpenCodeEngineProxy(ctx, runtime).also {
            if (!it.start() || it.getPort() <= 0) {
                it.stop()
                onError?.invoke("Failed to start local OpenCode proxy server.")
                return
            }
            proxy = it
        }
        val sup = supervisor ?: OpenCodeSupervisor(ctx, runtime).also {
            it.onReady = { port ->
                p.updateUpstream(port, it.getAuthHeader())
                onReady?.invoke()
            }
            it.onError = { err ->
                onError?.invoke(err)
            }
            it.onStopped = {
                // Only onReady / onError drive lifecycle transitions.
            }
            supervisor = it
        }
        sup.start()
    }

    @JvmStatic
    fun stopOpenCode() {
        supervisor?.stop()
        supervisor = null
        proxy?.stop()
        proxy = null
    }

    @JvmStatic
    fun switchEngine(context: Context?, engineId: String?): Boolean {
        val ctx = context?.applicationContext ?: context ?: return false
        val target = if (engineId == OpenCodePrefs.ENGINE_OPENCODE) {
            OpenCodePrefs.ENGINE_OPENCODE
        } else {
            OpenCodePrefs.ENGINE_ANTIGRAVITY
        }
        if (target == OpenCodePrefs.ENGINE_OPENCODE && !OpenCodeInstaller.isBinaryInstalled(ctx)) {
            return false
        }
        OpenCodePrefs.setActiveEngine(ctx, target)
        return try {
            CoreServerService.requestEngineSwitch(ctx)
            true
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    fun getStatusJson(context: Context?): String {
        val ctx = context?.applicationContext ?: context
        val engine = if (ctx != null) OpenCodePrefs.getActiveEngine(ctx) else OpenCodePrefs.ENGINE_ANTIGRAVITY
        val installed = if (ctx != null) OpenCodeInstaller.isBinaryInstalled(ctx) else false
        val version = if (ctx != null) OpenCodePrefs.getInstalledVersion(ctx) else ""
        val sha = if (ctx != null) OpenCodePrefs.getInstalledSha256(ctx) else ""
        val kind = if (ctx != null) OpenCodePrefs.getInstalledElfKind(ctx) else ""
        val st = OpenCodeInstaller.getState()
        return org.json.JSONObject().apply {
            put("activeEngine", engine)
            put("installed", installed)
            put("version", version)
            put("sha256", sha)
            put("elfKind", kind)
            put("proxyPort", getProxyPort())
            put("openCodePort", getOpenCodePort())
            put("autoSyncByok", if (ctx != null) OpenCodePrefs.isAutoSyncByok(ctx) else true)
            put("installState", st.state)
            put("percent", st.percent)
            put("message", st.message)
            put("lastError", st.lastError)
        }.toString()
    }
}
