package com.paragrav.ui.webview

import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.webkit.WebView
import android.widget.Toast

/**
 * Version floor for the WebView engine that renders the bundled web UI.
 *
 * The shipped bundle (`assets/web`, built from `web/`) is plain ES2022 + modern CSS
 * with no polyfills, so the engine has to provide the features itself:
 * - Chromium >= 99 — CSS `@layer`
 * - Chromium >= 111 — `oklch()` colour syntax
 * - Chromium >= 119 — `Promise.withResolvers`, used by the PostMessageTransport unary path
 *
 * [REQUIRED_WEBVIEW_MAJOR] is therefore 119 and is the single place to change
 * when the bundle's floor moves.
 *
 * This check never throws, never blocks and never stops the app: an older
 * engine is reported once to the user (a toast, remembered in
 * `SharedPreferences`) and on every launch in logcat.
 */
object WebViewCompatCheck {

    /** Single source of truth: minimum Chromium major the bundled web UI needs. */
    const val REQUIRED_WEBVIEW_MAJOR = 119

    private const val TAG = "WebViewCompatCheck"
    private const val PREFS = "agy_prefs"
    private const val KEY_FLOOR_WARNED = "webview_floor_warned"

    /** Detected WebView provider. */
    class Detected internal constructor(
        @JvmField val packageName: String,
        @JvmField val versionName: String,
        /** Chromium major, or `0` when the version string could not be parsed. */
        @JvmField val major: Int,
    ) {
        override fun toString(): String = "$packageName $versionName"
    }

    /**
     * Reads the current WebView provider version. [WebView.getCurrentWebViewPackage]
     * only exists from API 26, so on API 24-25 this returns `null` (unknown) instead of
     * guessing. Returns `null` rather than throwing on any provider failure.
     */
    @JvmStatic
    fun detect(): Detected? {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            return null
        }
        return try {
            val info = WebView.getCurrentWebViewPackage() ?: return null
            val pkg = info.packageName ?: "unknown"
            val ver = info.versionName ?: ""
            Detected(pkg, ver, parseMajor(ver))
        } catch (t: Throwable) {
            Log.w(TAG, "Could not read the WebView package version: $t")
            null
        }
    }

    /** Parses the leading integer of a WebView version name (`"119.0.6045.193"` -> `119`). */
    @JvmStatic
    fun parseMajor(versionName: String?): Int {
        if (versionName == null) {
            return 0
        }
        val s = versionName.trim()
        var end = 0
        while (end < s.length && s[end].isDigit()) {
            end++
        }
        if (end == 0) {
            return 0
        }
        return try {
            s.substring(0, end).toInt()
        } catch (_: NumberFormatException) {
            0
        }
    }

    /** True only for a known major below the floor; an unparseable version is not a verdict. */
    @JvmStatic
    fun isBelowFloor(major: Int): Boolean = major in 1 until REQUIRED_WEBVIEW_MAJOR

    /** User-facing, single-line explanation; also used verbatim for the log line. */
    @JvmStatic
    fun buildWarning(packageName: String?, versionName: String?): String =
        "WebView ${if (versionName.isNullOrEmpty()) "?" else versionName} " +
            "(${packageName ?: "unknown"}) is older than the $REQUIRED_WEBVIEW_MAJOR " +
            "required by this app's UI; pages may render or fail to load. " +
            "Update Android System WebView or Chrome from the Play Store."

    /**
     * Logs the detected engine on every launch and, if it is below
     * [REQUIRED_WEBVIEW_MAJOR], shows the warning to the user once per install.
     *
     * @return true when the detected engine is below the floor.
     */
    @JvmStatic
    fun checkAndWarnOnce(context: Context?): Boolean {
        val d = detect()
        if (d == null) {
            Log.w(
                TAG,
                "WebView version unknown (needs API 26+ to query the provider); " +
                    "assuming the required floor of $REQUIRED_WEBVIEW_MAJOR",
            )
            return false
        }
        if (!isBelowFloor(d.major)) {
            Log.i(TAG, "WebView ${d.versionName} (${d.packageName}) meets floor $REQUIRED_WEBVIEW_MAJOR")
            return false
        }
        val warning = buildWarning(d.packageName, d.versionName)
        Log.e(TAG, warning)
        showOnce(context, warning)
        return true
    }

    private fun showOnce(context: Context?, message: String) {
        if (context == null) {
            return
        }
        try {
            val app = context.applicationContext ?: context
            val prefs = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            if (prefs.getBoolean(KEY_FLOOR_WARNED, false)) {
                return
            }
            prefs.edit().putBoolean(KEY_FLOOR_WARNED, true).apply()
            Handler(Looper.getMainLooper()).post {
                try {
                    Toast.makeText(app, message, Toast.LENGTH_LONG).show()
                } catch (t: Throwable) {
                    Log.w(TAG, "Could not show the WebView version warning: $t")
                }
            }
        } catch (t: Throwable) {
            // A warning must never be the reason the UI fails to start.
            Log.w(TAG, "Could not record the WebView version warning: $t")
        }
    }
}
