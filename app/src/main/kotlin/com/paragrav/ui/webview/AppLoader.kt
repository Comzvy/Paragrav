package com.paragrav.ui.webview

import android.content.Context
import android.util.Log
import android.webkit.WebView
import com.paragrav.BuildConfig
import com.paragrav.bridge.AndroidBridge
import com.paragrav.runtime.RuntimePaths
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.util.AssetReader
import com.paragrav.util.CoreUrl
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Loads our asset UI (`assets/web/index.html`) with the app config injected
 * ahead of every app script, based at the core's loopback HTTP origin so relative
 * assets and ConnectRPC are same-origin.
 */
object AppLoader {

    private const val TAG = "WebViewHost"
    private const val APP_ASSET = "web/index.html"

    private class PrewarmedTemplate(
        val webMarkerMtime: Long,
        val apkLastUpdateTime: Long,
        val assetVersion: String,
        val versionedHtml: String,
    )

    @Volatile
    private var cachedTemplate: PrewarmedTemplate? = null

    private val prewarmInFlight = AtomicBoolean(false)

    /**
     * Pre-reads `assets/web/index.html`, computes the deterministic asset version token,
     * and pre-rewrites static asset tags off the main thread so [load] does near-zero
     * synchronous disk I/O on the UI thread.
     */
    @JvmStatic
    fun prewarmAsync(context: Context?) {
        val app = context?.applicationContext ?: context ?: return
        if (getValidCachedTemplate(app) != null) {
            return
        }
        if (!prewarmInFlight.compareAndSet(false, true)) {
            return
        }
        val t = Thread({
            try {
                buildAndCacheTemplate(app)
            } catch (_: Throwable) {
            } finally {
                prewarmInFlight.set(false)
            }
        }, "AgyAppLoaderPrewarm")
        t.isDaemon = true
        t.start()
    }

    /** Clears the pre-warmed HTML/version cache (called after a fresh `assets/web` extract). */
    @JvmStatic
    fun invalidateCache() {
        cachedTemplate = null
    }

    private fun readWebMarkerMtime(context: Context): Long {
        return try {
            val marker = File(File(context.filesDir, "web"), RuntimePaths.WEB_MARKER)
            if (marker.isFile) marker.lastModified() else 0L
        } catch (_: Throwable) {
            0L
        }
    }

    private fun getValidCachedTemplate(context: Context): PrewarmedTemplate? {
        val snap = cachedTemplate ?: return null
        val currentMarkerMtime = readWebMarkerMtime(context)
        val currentApkUpdate = LocalAssetServer.resolveCachedApkLastUpdateTime(context)
        if (currentMarkerMtime == snap.webMarkerMtime && currentApkUpdate == snap.apkLastUpdateTime) {
            return snap
        }
        return null
    }

    private fun buildAndCacheTemplate(context: Context): PrewarmedTemplate? {
        val markerMtime = readWebMarkerMtime(context)
        val apkUpdate = LocalAssetServer.resolveCachedApkLastUpdateTime(context)
        val html = AssetReader.readString(context, APP_ASSET) ?: return null
        val rawVersion = LocalAssetServer.computeAssetVersion(context)
        val safeVersion = LocalAssetServer.sanitizeVersionToken(rawVersion)
            ?: BuildConfig.APP_VERSION_CODE.toString()
        val versionedHtml = AppHtmlInjector.appendAssetVersionToHtml(html, safeVersion) ?: html
        val built = PrewarmedTemplate(markerMtime, apkUpdate, safeVersion, versionedHtml)
        // Only cache once files/web has been extracted so a pre-extract first-launch
        // call never pins a fallback version token.
        if (markerMtime > 0L) {
            cachedTemplate = built
        }
        return built
    }

    /**
     * Builds the versioned, boot-injected HTML document for `assets/web/index.html`.
     * Shared between [load] and main-frame reload interception so `window.location.reload()`
     * never drops `__APP_CONFIG__`, `__AG_NATIVE_BRIDGE_TOKEN__`, or CSP.
     */
    @JvmStatic
    fun buildInjectedHtml(context: Context, theme: ThemeManager?, bridge: AndroidBridge): String? {
        val template = getValidCachedTemplate(context) ?: buildAndCacheTemplate(context) ?: return null
        return AppHtmlInjector.injectPreversioned(template.versionedHtml, bridge, theme, template.assetVersion)
    }

    @JvmStatic
    fun load(context: Context, webView: WebView, theme: ThemeManager?, bridge: AndroidBridge) {
        val injectedHtml = buildInjectedHtml(context, theme, bridge)
        if (injectedHtml == null) {
            Log.e(TAG, "cannot read $APP_ASSET; UI not loaded")
            return
        }
        val port = bridge.getEnginePort()
        // Paint the WebView in the persisted theme BEFORE loading so any frame
        // shown under the fading splash matches the in-app background (no
        // white/dark mismatch flash).
        theme?.applyToWebView(webView)
        val hostTheme = when (theme?.mode()) {
            ThemeColors.MODE_DARK -> "dark"
            ThemeColors.MODE_LIGHT -> "light"
            else -> "system"
        }
        val origin = CoreUrl.startUrl(port)
        val defaultThemeParam = if (hostTheme == "system") "&defaultThemeMode=system" else ""
        val appUrl = "$origin?hostTheme=$hostTheme$defaultThemeParam&wsTransport=3"
        webView.stopLoading()
        webView.loadDataWithBaseURL(
            appUrl,
            injectedHtml,
            "text/html",
            "UTF-8",
            appUrl,
        )
    }
}
