package com.paragrav.oauth

import android.net.Uri
import java.net.URI
import java.util.Locale

/**
 * Recognizes OAuth initiation URLs that must leave the WebView for the system browser
 * as well as OAuth callback deep links (`paragrav://` and upstream `antigravity://`).
 */
class AuthUrlMatcher {

    private class ParsedParts(
        val scheme: String?,
        val host: String?,
        val path: String?,
    )

    private fun parseUrlParts(raw: String?): ParsedParts? {
        if (raw.isNullOrBlank()) {
            return null
        }
        val trimmed = raw.trim()
        try {
            val androidUri: Uri? = Uri.parse(trimmed)
            if (androidUri != null) {
                return ParsedParts(androidUri.scheme, androidUri.host, androidUri.path)
            }
        } catch (_: Throwable) {
        }
        // Fallback for pure-JVM unit tests where AGP mockable android.net.Uri.parse returns null.
        return try {
            val jUri = URI(trimmed)
            ParsedParts(jUri.scheme, jUri.host, jUri.path)
        } catch (_: Exception) {
            try {
                val base = trimmed.substringBefore('#').substringBefore('?')
                val jUri = URI(base)
                ParsedParts(jUri.scheme, jUri.host, jUri.path)
            } catch (_: Exception) {
                null
            }
        }
    }

    /** Returns true when [scheme] is a supported OAuth callback scheme (`paragrav` or `antigravity`). */
    fun isCallbackScheme(scheme: String?): Boolean =
        OAuthConstants.isSupportedCallbackScheme(scheme)

    /**
     * Returns true when [url] is a valid OAuth callback deep link using either
     * `paragrav://` or upstream `antigravity://`.
     */
    fun isCallbackUrl(url: String?): Boolean {
        val parts = parseUrlParts(url) ?: return false
        if (!isCallbackScheme(parts.scheme)) {
            return false
        }
        val host = parts.host?.lowercase(Locale.US) ?: ""
        val path = parts.path?.lowercase(Locale.US) ?: ""
        return host == OAuthConstants.CALLBACK_HOST ||
            host == OAuthConstants.CALLBACK_HOST_COMPAT ||
            path.contains(OAuthConstants.CALLBACK_HOST) ||
            path.contains(OAuthConstants.CALLBACK_HOST_COMPAT)
    }

    fun isAuthUrl(url: String?): Boolean {
        val parts = parseUrlParts(url) ?: return false
        val scheme = parts.scheme
        if (scheme == null ||
            (!scheme.equals("http", ignoreCase = true) && !scheme.equals("https", ignoreCase = true))
        ) {
            return false
        }
        val rawHost = parts.host ?: return false
        val host = rawHost.lowercase(Locale.US)
        if (host == "accounts.google.com" ||
            host.endsWith(".accounts.google.com") ||
            host == "accounts.googleusercontent.com" ||
            host == "oauth2.googleapis.com"
        ) {
            return true
        }
        val path = parts.path ?: ""
        // The OAuth authorize endpoint: google.com/o/oauth2[/v2]/auth.
        if ((host == "google.com" || host.endsWith(".google.com")) && path.contains("/o/oauth2")) {
            return true
        }
        // Paragrav and upstream antigravity.google OAuth initiation entry points.
        if ((host == "paragrav.app" || host.endsWith(".paragrav.app") ||
                host == "antigravity.google" || host.endsWith(".antigravity.google")) &&
            path.contains("/auth")
        ) {
            return true
        }
        return false
    }
}
