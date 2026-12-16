package com.paragrav.bridge

import com.paragrav.core.CoreRuntimeState
import com.paragrav.runtime.RuntimeManager
import com.paragrav.util.CoreUrl

/** Read-only engine status exposed to the Web UI. */
class EngineBridge(private val runtime: RuntimeManager) {

    fun isReady(): Boolean = CoreRuntimeState.serverUrl != null

    fun getPort(): Int = CoreRuntimeState.httpsPort.takeIf { it > 0 } ?: runtime.getHttpsPort()

    fun getBaseUrl(): String {
        val url = CoreRuntimeState.serverUrl
        if (url != null) {
            val q = url.indexOf('?')
            return if (q >= 0) url.substring(0, q) else url
        }
        return CoreUrl.baseUrl(getPort())
    }

    fun getCsrfToken(): String = CoreRuntimeState.csrfToken ?: runtime.getCsrfToken()

    fun getHubAuthSecret(): String = CoreRuntimeState.hubAuthSecret ?: runtime.getHubAuthSecret()
}
