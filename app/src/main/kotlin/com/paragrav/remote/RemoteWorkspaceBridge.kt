package com.paragrav.remote

import android.content.Context
import android.webkit.JavascriptInterface
import java.nio.charset.StandardCharsets
import java.security.MessageDigest

/**
 * Strictly scoped JavaScript bridge exposed ONLY to the Remote Desktop WebView
 * as `window.AgyRemoteBridge`.
 *
 * Intentionally exposes ONLY workspace switching, Desktop instance discovery,
 * saved Remote Desktop metadata, redacted Remote BYOK orchestration,
 * authenticated Remote Desktop BYOK config management, and allowlisted
 * Remote Desktop Local AI / Ambient Theme control (19 methods, zero overloads)
 * — NEVER local Android filesystem, shell, Shizuku, local Android API keys,
 * LAN bridge tokens, or OAuth token APIs.
 */
class RemoteWorkspaceBridge {

    /** Internal delegate interface enabling pure-JVM unit tests without MainActivity. */
    internal interface ByokBridgeDelegate {
        fun getRemoteByokStateJson(): String
        fun saveRemoteByokPrefsJson(prefsJson: String?): String
        fun enableRemoteByokAsync(optionsJson: String?, requestId: String?)
        fun disableRemoteByokAsync(requestId: String?)
    }

    /** Internal delegate interface for Desktop BYOK config CRUD/test over authenticated relay. */
    internal interface DesktopAiBridgeDelegate {
        fun getCachedDesktopAiConfigJson(): String
        fun loadDesktopAiConfigAsync(requestId: String?)
        fun saveDesktopAiConfigAsync(requestId: String?, configJson: String?, slotMapJson: String?)
        fun fetchDesktopAiModelsAsync(
            requestId: String?,
            providerId: String?,
            baseUrl: String?,
            apiKey: String?,
            wireProtocol: String?,
        )
        fun testDesktopAiProfileAsync(
            requestId: String?,
            profileId: String?,
            providerId: String?,
            baseUrl: String?,
            apiKey: String?,
            wireProtocol: String?,
        )
    }

    /** Internal delegate interface for Desktop Local AI & Ambient Theme IPC over authenticated relay. */
    internal interface DesktopLocalAiBridgeDelegate {
        fun getRemoteDesktopLocalAiStateJson(): String
        fun invokeRemoteDesktopLocalAiAsync(requestId: String?, requestJson: String?)
    }

    private val appContext: Context?
    private val sessionHost: RemoteSessionHost?
    private val byokDelegate: ByokBridgeDelegate?
    private val desktopAiDelegate: DesktopAiBridgeDelegate?
    private val desktopLocalAiDelegate: DesktopLocalAiBridgeDelegate?
    private val bridgeToken: String

    constructor(appContext: Context?, sessionHost: RemoteSessionHost?, bridgeToken: String?) {
        this.appContext = appContext?.applicationContext ?: appContext
        this.sessionHost = sessionHost
        this.byokDelegate = object : ByokBridgeDelegate {
            override fun getRemoteByokStateJson(): String =
                sessionHost?.getRemoteByokStateJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"

            override fun saveRemoteByokPrefsJson(prefsJson: String?): String =
                sessionHost?.saveRemoteByokPrefsJson(prefsJson) ?: "{\"ok\":false,\"error\":\"Unavailable\"}"

            override fun enableRemoteByokAsync(optionsJson: String?, requestId: String?) {
                sessionHost?.enableRemoteByokAsync(optionsJson, requestId)
            }

            override fun disableRemoteByokAsync(requestId: String?) {
                sessionHost?.disableRemoteByokAsync(requestId)
            }
        }
        this.desktopAiDelegate = object : DesktopAiBridgeDelegate {
            override fun getCachedDesktopAiConfigJson(): String =
                sessionHost?.getCachedRemoteDesktopAiConfigJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"

            override fun loadDesktopAiConfigAsync(requestId: String?) {
                sessionHost?.loadRemoteDesktopAiConfigAsync(requestId)
            }

            override fun saveDesktopAiConfigAsync(requestId: String?, configJson: String?, slotMapJson: String?) {
                sessionHost?.saveRemoteDesktopAiConfigAsync(requestId, configJson, slotMapJson)
            }

            override fun fetchDesktopAiModelsAsync(
                requestId: String?,
                providerId: String?,
                baseUrl: String?,
                apiKey: String?,
                wireProtocol: String?,
            ) {
                sessionHost?.fetchRemoteDesktopAiModelsAsync(requestId, providerId, baseUrl, apiKey, wireProtocol)
            }

            override fun testDesktopAiProfileAsync(
                requestId: String?,
                profileId: String?,
                providerId: String?,
                baseUrl: String?,
                apiKey: String?,
                wireProtocol: String?,
            ) {
                sessionHost?.testRemoteDesktopAiProfileAsync(
                    requestId, profileId, providerId, baseUrl, apiKey, wireProtocol,
                )
            }
        }
        this.desktopLocalAiDelegate = object : DesktopLocalAiBridgeDelegate {
            override fun getRemoteDesktopLocalAiStateJson(): String =
                sessionHost?.getRemoteDesktopLocalAiStateJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"

            override fun invokeRemoteDesktopLocalAiAsync(requestId: String?, requestJson: String?) {
                sessionHost?.invokeRemoteDesktopLocalAiAsync(requestId, requestJson)
            }
        }
        this.bridgeToken = bridgeToken ?: ""
    }

    /** Internal constructor for pure-JVM unit tests. */
    internal constructor(
        byokDelegate: ByokBridgeDelegate?,
        bridgeToken: String?,
        desktopAiDelegate: DesktopAiBridgeDelegate? = null,
        desktopLocalAiDelegate: DesktopLocalAiBridgeDelegate? = null,
    ) {
        this.appContext = null
        this.sessionHost = null
        this.byokDelegate = byokDelegate
        this.desktopAiDelegate = desktopAiDelegate
        this.desktopLocalAiDelegate = desktopLocalAiDelegate
        this.bridgeToken = bridgeToken ?: ""
    }

    private fun isAuthorized(token: String?): Boolean {
        if (bridgeToken.isEmpty() || token.isNullOrEmpty()) {
            return false
        }
        return MessageDigest.isEqual(
            bridgeToken.toByteArray(StandardCharsets.UTF_8),
            token.toByteArray(StandardCharsets.UTF_8),
        )
    }

    @JavascriptInterface
    fun getWorkspaceState(token: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        return sessionHost?.getWorkspaceStateJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"
    }

    @JavascriptInterface
    fun switchToLocal(token: String?) {
        if (!isAuthorized(token)) return
        sessionHost?.switchToLocal()
    }

    @JavascriptInterface
    fun connectDesktop(token: String?, uuidOrUrl: String?, name: String?): Boolean {
        if (!isAuthorized(token)) return false
        val uuid = RemoteDesktopManager.extractInstanceId(uuidOrUrl)
        if (uuid.isEmpty()) return false
        val host = sessionHost ?: return false
        host.connectDesktop(uuidOrUrl ?: uuid, name)
        return true
    }

    @JavascriptInterface
    fun disconnectDesktop(token: String?) {
        if (!isAuthorized(token)) return
        sessionHost?.disconnectDesktop()
    }

    @JavascriptInterface
    fun fetchRemoteInstancesAsync(token: String?, requestId: String?) {
        if (!isAuthorized(token)) return
        sessionHost?.fetchInstancesAsync(requestId, true)
    }

    @JavascriptInterface
    fun getRemoteConfig(token: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        val ctx = appContext ?: return "{\"ok\":false,\"error\":\"Unavailable\"}"
        return RemoteDesktopManager.getConfigJson(ctx)
    }

    @JavascriptInterface
    fun saveRemoteDesktop(token: String?, json: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        val ctx = appContext ?: return "{\"ok\":false,\"error\":\"Unavailable\"}"
        return RemoteDesktopManager.saveDesktopJson(ctx, json)
    }

    @JavascriptInterface
    fun deleteRemoteDesktop(token: String?, id: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        val ctx = appContext ?: return "{\"ok\":false,\"error\":\"Unavailable\"}"
        return RemoteDesktopManager.deleteDesktop(ctx, id)
    }

    @JavascriptInterface
    fun getRemoteByokState(token: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        return byokDelegate?.getRemoteByokStateJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"
    }

    @JavascriptInterface
    fun saveRemoteByokPrefs(token: String?, prefsJson: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        return byokDelegate?.saveRemoteByokPrefsJson(prefsJson) ?: "{\"ok\":false,\"error\":\"Unavailable\"}"
    }

    @JavascriptInterface
    fun enableRemoteByokAsync(token: String?, optionsJson: String?, requestId: String?) {
        if (!isAuthorized(token)) return
        byokDelegate?.enableRemoteByokAsync(optionsJson, requestId)
    }

    @JavascriptInterface
    fun disableRemoteByokAsync(token: String?, requestId: String?) {
        if (!isAuthorized(token)) return
        byokDelegate?.disableRemoteByokAsync(requestId)
    }

    @JavascriptInterface
    fun getCachedRemoteDesktopAiConfig(token: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        return desktopAiDelegate?.getCachedDesktopAiConfigJson() ?: "{\"ok\":false,\"error\":\"Unavailable\"}"
    }

    @JavascriptInterface
    fun loadRemoteDesktopAiConfigAsync(token: String?, requestId: String?) {
        if (!isAuthorized(token)) return
        desktopAiDelegate?.loadDesktopAiConfigAsync(requestId)
    }

    @JavascriptInterface
    fun saveRemoteDesktopAiConfigAsync(
        token: String?,
        requestId: String?,
        configJson: String?,
        slotMapJson: String?,
    ) {
        if (!isAuthorized(token)) return
        desktopAiDelegate?.saveDesktopAiConfigAsync(requestId, configJson, slotMapJson)
    }

    @JavascriptInterface
    fun fetchRemoteDesktopAiModelsAsync(
        token: String?,
        requestId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        if (!isAuthorized(token)) return
        desktopAiDelegate?.fetchDesktopAiModelsAsync(requestId, providerId, baseUrl, apiKey, wireProtocol)
    }

    @JavascriptInterface
    fun testRemoteDesktopAiProfileAsync(
        token: String?,
        requestId: String?,
        profileId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        if (!isAuthorized(token)) return
        desktopAiDelegate?.testDesktopAiProfileAsync(
            requestId, profileId, providerId, baseUrl, apiKey, wireProtocol,
        )
    }

    @JavascriptInterface
    fun getRemoteDesktopLocalAiState(token: String?): String {
        if (!isAuthorized(token)) {
            return "{\"ok\":false,\"error\":\"Unauthorized\"}"
        }
        return desktopLocalAiDelegate?.getRemoteDesktopLocalAiStateJson()
            ?: "{\"ok\":false,\"error\":\"Unavailable\"}"
    }

    @JavascriptInterface
    fun invokeRemoteDesktopLocalAiAsync(token: String?, requestId: String?, requestJson: String?) {
        if (!isAuthorized(token)) return
        desktopLocalAiDelegate?.invokeRemoteDesktopLocalAiAsync(requestId, requestJson)
    }
}
