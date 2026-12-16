package com.paragrav.oauth

import android.content.Context
import android.util.Log
import com.paragrav.util.SensitiveDataRedactor
import java.io.File

/**
 * OAuth is delegated to an external browser (Google blocks WebView login).
 * This is the thin facade over the matcher, launcher, and token store.
 */
class OAuthManager {

    private val matcher = AuthUrlMatcher()
    private val launcher = CustomTabLauncher()

    /** True when the URL must leave the WebView and go to the system browser. */
    fun isAuthUrl(url: String?): Boolean = matcher.isAuthUrl(url)

    /** True when the URL is a valid OAuth callback deep link (`paragrav://` or `antigravity://`). */
    fun isCallbackUrl(url: String?): Boolean = matcher.isCallbackUrl(url)

    /**
     * Intercepts an auth URL. Returns true if it was handled (opened externally),
     * false if the WebView should load it normally.
     */
    fun intercept(context: Context?, url: String?): Boolean {
        val auth = matcher.isAuthUrl(url)
        Log.i(OAuthConstants.TAG, "intercept isAuthUrl=$auth url=${SensitiveDataRedactor.safeUrl(url)}")
        if (!auth) {
            return false
        }
        Log.i(OAuthConstants.TAG, "isAuthUrl matched -> external browser: ${SensitiveDataRedactor.safeUrl(url)}")
        return launcher.openInBrowser(context, url)
    }

    /** Opens the URL as a Chrome Custom Tab, falling back to any browser. */
    fun openInBrowser(context: Context?, url: String?): Boolean = launcher.openInBrowser(context, url)

    companion object {
        /** Null-safe handle to the core's persisted OAuth token file. */
        @JvmStatic
        fun tokenFile(context: Context?): File? = OAuthTokenStore.tokenFile(context)

        @JvmStatic
        fun hasToken(context: Context?): Boolean = OAuthTokenStore.hasToken(context)
    }
}
