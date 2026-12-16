package com.paragrav.oauth

import com.paragrav.BuildConfig

/** OAuth/Custom-Tab constants, inlined (no androidx.browser dependency). */
object OAuthConstants {

    const val TAG = "OAuthManager"

    const val CHROME_PACKAGE = "com.android.chrome"

    // Custom Tabs protocol extras (androidx.browser constants, inlined).
    const val EXTRA_SESSION = "android.support.customtabs.extra.SESSION"
    const val EXTRA_TOOLBAR_COLOR = "android.support.customtabs.extra.TOOLBAR_COLOR"
    const val EXTRA_APP_ID = "com.android.browser.application_id"
    const val TOOLBAR_COLOR_DARK: Int = 0xFF101010.toInt()

    const val CALLBACK_SCHEME_PARAGRAV = "paragrav"

    /** Upstream OAuth redirect scheme retained for language_server callback compatibility. */
    const val CALLBACK_SCHEME_UPSTREAM = "antigravity"

    @JvmField
    val CALLBACK_SCHEME: String = BuildConfig.OAUTH_SCHEME

    /** Host emitted by the OAuth callback redirect page. */
    const val CALLBACK_HOST = "oauth-success"

    /** Legacy host kept for backward compatibility. */
    const val CALLBACK_HOST_COMPAT = "auth-success"

    @JvmStatic
    fun isSupportedCallbackScheme(scheme: String?): Boolean {
        if (scheme.isNullOrEmpty()) return false
        return CALLBACK_SCHEME_PARAGRAV.equals(scheme, ignoreCase = true) ||
            CALLBACK_SCHEME_UPSTREAM.equals(scheme, ignoreCase = true) ||
            CALLBACK_SCHEME.equals(scheme, ignoreCase = true)
    }

    /**
     * Where the standalone core persists the OAuth token. HOME is the app's
     * getFilesDir(), so the v2.40.0+ unified token file is
     * `<filesDir>/.gemini/jetski-standalone-oauth-token-unified` (with
     * `jetski-standalone-oauth-token` kept as legacy fallback).
     */
    const val TOKEN_DIR = ".gemini"
    const val TOKEN_NAME_UNIFIED = "jetski-standalone-oauth-token-unified"
    const val TOKEN_NAME_UNIFIED_SESSION = "jetski-standalone-oauth-token-unified-session"
    const val TOKEN_NAME = "jetski-standalone-oauth-token"
}
