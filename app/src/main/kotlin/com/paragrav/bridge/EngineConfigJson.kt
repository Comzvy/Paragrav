package com.paragrav.bridge

import android.content.Context
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.runtime.RuntimeManager
import com.paragrav.shell.ShizukuBridge
import org.json.JSONObject

/** Serializes the app config object injected as `window.__APP_CONFIG__`. */
class EngineConfigJson(
    private val appContext: Context,
    private val runtime: RuntimeManager,
    private val engine: EngineBridge,
    private val shizuku: ShizukuBridge,
    private val theme: ThemeBridge,
) {
    fun get(): String = try {
        JSONObject().apply {
            put("productName", "Paragrav")
            put("csrfToken", engine.getCsrfToken())
            put("appVersion", RuntimeConfig.APP_VERSION_NAME)
            put("appVersionCode", RuntimeConfig.APP_VERSION_CODE)
            put("coreVersion", RuntimeConfig.CORE_VERSION)
            put("releaseChannel", if (RuntimeConfig.DEBUG) "dev" else "stable")
            put("devMode", RuntimeConfig.DEBUG)
            put("enginePort", engine.getPort())
            put("engineBaseUrl", engine.getBaseUrl())
            put("filesDir", appContext.filesDir.absolutePath)
            put("runtimeDir", runtime.getRuntimeDir().absolutePath)
            put("home", appContext.filesDir.absolutePath)
            put("tmpDir", appContext.cacheDir.absolutePath)
            put("appDataDir", runtime.getAppDataDir().absolutePath)
            put("shizukuAvailable", shizuku.isAvailable())
            put("theme", theme.getTheme())
        }.toString()
    } catch (_: Exception) {
        "{}"
    }
}
