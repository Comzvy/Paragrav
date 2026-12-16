package com.paragrav.runtime

import android.content.Context
import com.paragrav.BuildConfig

/** App-level constants sourced from the generated BuildConfig. */
object RuntimeConfig {

    const val FALLBACK_HTTPS_PORT: Int = 45257

    @JvmField
    val DEFAULT_HTTPS_PORT: Int = if (BuildConfig.PORT > 0) BuildConfig.PORT else FALLBACK_HTTPS_PORT
    @JvmField val CORE_VERSION: String = BuildConfig.CORE_VERSION
    @JvmField val APP_VERSION_NAME: String = BuildConfig.APP_VERSION_NAME
    @JvmField val APP_VERSION_CODE: Int = BuildConfig.APP_VERSION_CODE
    @JvmField val MIN_API: Int = BuildConfig.MIN_API
    @JvmField val TARGET_SDK: Int = BuildConfig.TARGET_SDK
    @JvmField val DEBUG: Boolean = BuildConfig.DEBUG

    /** The port from res/values/gen.xml, else the BuildConfig default (45257). */
    @JvmStatic
    fun httpsPort(appContext: Context?): Int {
        if (appContext != null) {
            try {
                val resId = appContext.resources.getIdentifier(
                    "https_server_port", "integer", appContext.packageName
                )
                if (resId != 0) {
                    val port = appContext.resources.getInteger(resId)
                    if (port > 0) {
                        return port
                    }
                }
            } catch (_: Exception) {
            }
        }
        return if (DEFAULT_HTTPS_PORT > 0) DEFAULT_HTTPS_PORT else FALLBACK_HTTPS_PORT
    }
}
