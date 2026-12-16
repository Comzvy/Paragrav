package com.paragrav.oauth

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.util.Log
import com.paragrav.ui.MainActivity
import com.paragrav.util.SensitiveDataRedactor

/**
 * Opens URLs and OAuth flows in the user's external web browser.
 */
class CustomTabLauncher {

    fun openInBrowser(context: Context?, url: String?): Boolean {
        if (context == null || url == null || url.trim().isEmpty()) {
            return false
        }
        val effectiveUrl = if (GoogleAccountManager.isPendingAddAccount(context)) {
            GoogleAccountPool.ensureSelectAccountPrompt(url)
        } else {
            url
        }
        val uri = try {
            Uri.parse(effectiveUrl.trim())
        } catch (e: Exception) {
            Log.e(TAG, "bad url: ${SensitiveDataRedactor.safeUrl(effectiveUrl)}", e)
            return false
        }

        val scheme = uri.scheme
        val host = uri.host
        if (!("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true)) ||
            host == null || host.isEmpty() ||
            uri.userInfo != null
        ) {
            Log.w(TAG, "refusing non-web or credential-bearing URL: ${SensitiveDataRedactor.safeUrl(uri.toString())}")
            return false
        }

        val target: Context = MainActivity.activeActivity ?: context
        return doOpen(target, uri)
    }

    private fun doOpen(context: Context, uri: Uri): Boolean {
        val defaultPkg = resolveDefaultBrowserPackage(context)

        // 1. Target resolved default browser explicitly if available
        if (defaultPkg != null) {
            val view = Intent(Intent.ACTION_VIEW, uri).apply {
                addCategory(Intent.CATEGORY_BROWSABLE)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                setPackage(defaultPkg)
            }
            try {
                MainActivity.suppressNextLauncherIconSwitch()
                context.startActivity(view)
                Log.i(
                    TAG,
                    "opened external browser pkg=$defaultPkg url=${SensitiveDataRedactor.safeUrl(uri.toString())}",
                )
                return true
            } catch (e: Exception) {
                Log.w(TAG, "failed to launch default browser pkg=$defaultPkg: ${e.message}")
            }
        }

        // No verified default is configured: require an explicit user choice
        // instead of silently launching an arbitrary HTTPS intent handler.
        val fallback = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        return try {
            val chooser = Intent.createChooser(fallback, "Open in browser")
            chooser.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            MainActivity.suppressNextLauncherIconSwitch()
            context.startActivity(chooser)
            Log.i(TAG, "opened chooser for url=${SensitiveDataRedactor.safeUrl(uri.toString())}")
            true
        } catch (e: Exception) {
            Log.e(TAG, "browser chooser launch failed for url: ${SensitiveDataRedactor.safeUrl(uri.toString())}", e)
            false
        }
    }

    companion object {
        private const val TAG = OAuthConstants.TAG

        /**
         * Resolves the user's default web browser package using a neutral HTTPS URL,
         * specifically filtering out Google Play Services and system disambiguation.
         */
        @JvmStatic
        @Suppress("DEPRECATION")
        fun resolveDefaultBrowserPackage(context: Context?): String? {
            if (context == null) return null
            val pm = context.packageManager ?: return null

            val testIntent = Intent(Intent.ACTION_VIEW, Uri.parse("https://example.com")).apply {
                addCategory(Intent.CATEGORY_BROWSABLE)
            }

            // Only target an explicitly selected default. Do not pick the first
            // arbitrary app that registered an HTTPS intent filter.
            try {
                val defaultResolve = pm.resolveActivity(testIntent, PackageManager.MATCH_DEFAULT_ONLY)
                val pkg = defaultResolve?.activityInfo?.packageName
                if (isRealBrowserPackage(pkg)) {
                    return pkg
                }
            } catch (t: Throwable) {
                Log.w(TAG, "resolveActivity failed: ${t.message}")
            }
            return null
        }

        private fun isRealBrowserPackage(pkg: String?): Boolean {
            if (pkg == null || pkg.isEmpty()) return false
            if ("android" == pkg) return false
            if ("com.android.internal.app.ResolverActivity" == pkg) return false
            if ("com.android.internal.app.ChooserActivity" == pkg) return false
            if ("com.google.android.gms" == pkg) return false
            if ("com.google.android.googlequicksearchbox" == pkg) return false
            return true
        }
    }
}
