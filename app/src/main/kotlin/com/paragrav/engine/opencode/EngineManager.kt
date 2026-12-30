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

    /** Optional UI host hooks wired by MainActivity when OpenCode's native SPA is active. */
    @Volatile var onUiReady: (() -> Unit)? = null
    @Volatile var onThemeChanged: ((mode: String, visual: String) -> Unit)? = null
    @Volatile var onOpenEngineSheet: (() -> Unit)? = null
    @Volatile var onOpenAiModelsSheet: (() -> Unit)? = null

    @JvmStatic
    fun notifyUiReady() {
        onUiReady?.invoke()
    }

    @JvmStatic
    fun notifyThemeChanged(mode: String, visual: String) {
        onThemeChanged?.invoke(mode, visual)
    }

    @JvmStatic
    fun notifyOpenEngineSheet() {
        onOpenEngineSheet?.invoke()
    }

    @JvmStatic
    fun notifyOpenAiModelsSheet() {
        onOpenAiModelsSheet?.invoke()
    }

    @JvmStatic
    fun reloadOpenCodeUpstreamAsync() {
        proxy?.reloadUpstreamAsync()
    }

    @JvmStatic
    fun syncAndReloadOpenCode(context: Context) {
        val ctx = context.applicationContext ?: context
        try {
            if (OpenCodePrefs.isAutoSyncByok(ctx)) {
                OpenCodeSupervisor.syncConfigForContext(ctx)
            }
        } catch (_: Throwable) {
        }
        reloadOpenCodeUpstreamAsync()
    }

    @JvmStatic
    fun getActiveEngine(context: Context?): String = OpenCodePrefs.getActiveEngine(context)

    @JvmStatic
    fun getProxyPort(): Int = proxy?.getPort() ?: 0

    @JvmStatic
    fun getProxyToken(): String = proxy?.getSessionToken() ?: ""

    @JvmStatic
    fun getProxyBootToken(): String = proxy?.getBootToken() ?: ""

    @JvmStatic
    fun getProxyStartUrl(): String = proxy?.startUrl() ?: ""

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
        val probe = if (ctx != null) OpenCodeInstaller.probeInstalledBinary(ctx) else null
        val incompatible = probe?.kind == OpenCodeElfProbe.ElfKind.MUSL || probe?.kind == OpenCodeElfProbe.ElfKind.INVALID
        val installed = if (ctx != null) OpenCodeInstaller.isBinaryInstalled(ctx) else false
        val version = if (ctx != null) OpenCodePrefs.getInstalledVersion(ctx) else ""
        val sha = if (ctx != null) OpenCodePrefs.getInstalledSha256(ctx) else ""
        val kind = when {
            probe != null -> probe.kind.name
            ctx != null -> OpenCodePrefs.getInstalledElfKind(ctx)
            else -> ""
        }
        val st = OpenCodeInstaller.getState()
        val effectiveError = when {
            st.lastError.isNotEmpty() -> st.lastError
            probe?.kind == OpenCodeElfProbe.ElfKind.MUSL && !OpenCodeInstaller.isRunning() ->
                "Installed binary is a musl build (incompatible with glibc runtime). Tap Download/Reinstall OpenCode to install the glibc ARM64 build."
            else -> ""
        }
        return org.json.JSONObject().apply {
            put("activeEngine", engine)
            put("installed", installed)
            put("incompatible", incompatible)
            put("version", version)
            put("sha256", sha)
            put("elfKind", kind)
            put("proxyPort", getProxyPort())
            put("openCodePort", getOpenCodePort())
            put("isRunning", isOpenCodeRunning())
            put("autoSyncByok", if (ctx != null) OpenCodePrefs.isAutoSyncByok(ctx) else true)
            put("lastSyncAt", if (ctx != null) OpenCodePrefs.getLastSyncAt(ctx) else 0L)
            put("binarySizeBytes", if (ctx != null) OpenCodeInstaller.getBinarySizeBytes(ctx) else 0L)
            put("activeWorkspace", if (ctx != null) OpenCodePrefs.getActiveWorkspace(ctx) else "")
            put("latestVersion", st.latestVersion)
            put("updateAvailable", st.updateAvailable)
            put("installState", st.state)
            put("percent", st.percent)
            put("message", st.message)
            put("lastError", effectiveError)
        }.toString()
    }

    @JvmStatic
    fun uninstallOpenCode(context: Context?): String {
        val ctx = context?.applicationContext ?: context
            ?: return org.json.JSONObject().put("ok", false).put("error", "Application context unavailable").toString()
        if (isOpenCodeRunning()) {
            return org.json.JSONObject().put("ok", false).put("error", "Stop OpenCode runtime before uninstalling.").toString()
        }
        val err = OpenCodeInstaller.uninstallWithError(ctx)
        return if (err == null) {
            org.json.JSONObject().put("ok", true).toString()
        } else {
            org.json.JSONObject().put("ok", false).put("error", err).toString()
        }
    }

    @JvmStatic
    fun getDiagnosticsJson(context: Context?): String {
        val ctx = context?.applicationContext ?: context
        val engine = if (ctx != null) OpenCodePrefs.getActiveEngine(ctx) else OpenCodePrefs.ENGINE_ANTIGRAVITY
        val probe = if (ctx != null) OpenCodeInstaller.probeInstalledBinary(ctx) else null
        val incompatible = probe?.kind == OpenCodeElfProbe.ElfKind.MUSL || probe?.kind == OpenCodeElfProbe.ElfKind.INVALID
        val installed = if (ctx != null) OpenCodeInstaller.isBinaryInstalled(ctx) else false
        val version = if (ctx != null) OpenCodePrefs.getInstalledVersion(ctx) else ""
        val sha = if (ctx != null) OpenCodePrefs.getInstalledSha256(ctx) else ""
        val kind = when {
            probe != null -> probe.kind.name
            ctx != null -> OpenCodePrefs.getInstalledElfKind(ctx)
            else -> ""
        }
        val binaryPath = if (ctx != null) OpenCodeInstaller.resolveBinaryFile(ctx)?.absolutePath.orEmpty() else ""
        val logFile = if (ctx != null) OpenCodeSupervisor.resolveLogFile(ctx) else null
        val logTail = if (ctx != null) OpenCodeSupervisor.readLogTail(ctx, 32768) else ""
        return org.json.JSONObject().apply {
            put("activeEngine", engine)
            put("isRunning", isOpenCodeRunning())
            put("proxyPort", getProxyPort())
            put("openCodePort", getOpenCodePort())
            put("installed", installed)
            put("incompatible", incompatible)
            put("version", version)
            put("elfKind", kind)
            put("sha256", sha)
            put("binarySizeBytes", if (ctx != null) OpenCodeInstaller.getBinarySizeBytes(ctx) else 0L)
            put("binaryPath", binaryPath)
            put("activeWorkspace", if (ctx != null) OpenCodePrefs.getActiveWorkspace(ctx) else "")
            put("lastSyncAt", if (ctx != null) OpenCodePrefs.getLastSyncAt(ctx) else 0L)
            put("logPath", logFile?.absolutePath.orEmpty())
            put("logTail", logTail)
        }.toString()
    }
}
