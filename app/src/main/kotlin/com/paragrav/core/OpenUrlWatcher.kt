package com.paragrav.core

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.GoogleAccountPool
import com.paragrav.oauth.OAuthManager
import com.paragrav.ui.MainActivity
import com.paragrav.util.SensitiveDataRedactor
import java.util.regex.Pattern

/**
 * Dispatches external browser URLs and OAuth flows detected from the core's
 * stdout stream or explicit ACTION_OPEN_URL broadcasts.
 */
class OpenUrlWatcher(context: Context) {

    private val appContext: Context = context.applicationContext
    private val oauth = OAuthManager()
    private val mainHandler = Handler(Looper.getMainLooper())

    private val dedupeLock = Any()
    private var registered: Boolean = false
    private var lastDispatchedUrl: String = ""
    private var lastDispatchedTime: Long = 0L

    private val openUrlReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent == null) return
            val url = intent.getStringExtra("url")
            if (url != null && url.trim().isNotEmpty()) {
                Log.i(TAG, "broadcast ACTION_OPEN_URL received: ${SensitiveDataRedactor.safeUrl(url)}")
                dispatchIfValid(url)
            }
        }
    }

    @Synchronized
    fun start() {
        if (registered) return
        try {
            val filter = IntentFilter("com.paragrav.ACTION_OPEN_URL")
            // The /system/bin/am shim is launched by the app-owned core process.
            // Keep delivery inside this signed app UID; external apps cannot spoof it.
            val senderPermission = "${appContext.packageName}.permission.INTERNAL_BROADCAST"
            if (Build.VERSION.SDK_INT >= 33) {
                appContext.registerReceiver(
                    openUrlReceiver, filter, senderPermission, null, Context.RECEIVER_NOT_EXPORTED
                )
            } else {
                @Suppress("UnspecifiedRegisterReceiverFlag")
                appContext.registerReceiver(openUrlReceiver, filter, senderPermission, null)
            }
            registered = true
            Log.i(TAG, "registered protected ACTION_OPEN_URL receiver")
        } catch (t: Throwable) {
            Log.w(TAG, "failed to register ACTION_OPEN_URL receiver: ${t.message}")
        }
    }

    @Synchronized
    fun stop() {
        if (!registered) return
        registered = false
        try {
            appContext.unregisterReceiver(openUrlReceiver)
        } catch (_: Throwable) {
        }
    }

    /** Detects stdout OPEN_URL prefixes or auth URLs; called by the stream reader. */
    fun handleStreamLine(line: String?) {
        if (line == null) return
        for (prefix in OPEN_URL_PREFIXES) {
            val at = line.indexOf(prefix)
            if (at >= 0) {
                val url = line.substring(at + prefix.length).trim()
                dispatchIfValid(url)
                return
            }
        }
        // Fallback: detect OAuth or login URLs emitted by language_server / openBrowser
        if (line.contains("accounts.google.com")
            || (line.contains("/auth/callback") && line.contains("http"))
        ) {
            val m = URL_PATTERN.matcher(line)
            while (m.find()) {
                val candidate = m.group()
                if (candidate.startsWith("http://") || candidate.startsWith("https://")) {
                    // Ignore internal backend API endpoints and userinfo requests
                    if (isInternalGoogleEndpoint(candidate)) {
                        continue
                    }
                    if (candidate.contains("accounts.google.com")
                        || candidate.contains("/auth/callback")
                        || candidate.contains("antigravity.google/auth")
                    ) {
                        Log.i(
                            TAG,
                            "stream regex detected auth URL: ${SensitiveDataRedactor.safeUrl(candidate)}"
                        )
                        dispatchIfValid(candidate)
                    }
                }
            }
        }
    }

    fun dispatchIfValid(rawUrl: String?) {
        if (rawUrl == null) return
        var url = rawUrl.trim()
        if (url.isEmpty() || (!url.startsWith("http://") && !url.startsWith("https://"))) return

        // Never dispatch internal Google API endpoints to the user's browser
        if (isInternalGoogleEndpoint(url)) {
            return
        }

        val now = System.currentTimeMillis()
        synchronized(dedupeLock) {
            if (url == lastDispatchedUrl && (now - lastDispatchedTime) < 1500L) {
                return
            }
            lastDispatchedUrl = url
            lastDispatchedTime = now
        }
        if (GoogleAccountManager.isPendingAddAccount(appContext)) {
            url = GoogleAccountPool.ensureSelectAccountPrompt(url)
        }
        Log.i(TAG, "dispatching external URL: ${SensitiveDataRedactor.safeUrl(url)}")
        openUrl(url)
    }

    private fun openUrl(url: String) {
        mainHandler.post {
            val target: Context = MainActivity.activeActivity ?: appContext
            val opened = oauth.openInBrowser(target, url)
            if (!opened) {
                Log.w(TAG, "no browser accepted the url: ${SensitiveDataRedactor.safeUrl(url)}")
            }
        }
    }

    companion object {
        private const val TAG = "OpenUrlWatcher"
        private val OPEN_URL_PREFIXES = arrayOf(
            "AGY_OPEN_URL=",
            "ANTIGRAVITY_OPEN_URL:",
            "ANTIGRAVITY_OPEN_URL="
        )
        private val URL_PATTERN: Pattern =
            Pattern.compile("https?://[\\w\\-\\.\\~:\\?\\#\\[\\]\\@\\!\\$\\&\\'\\(\\)\\*\\+,;=%/]+")

        private fun isInternalGoogleEndpoint(url: String): Boolean {
            return url.contains("googleapis.com/oauth2/v2/userinfo")
                || url.contains("googleapis.com/auth")
                || url.contains("daily-cloudcode-pa.googleapis.com")
        }
    }
}
