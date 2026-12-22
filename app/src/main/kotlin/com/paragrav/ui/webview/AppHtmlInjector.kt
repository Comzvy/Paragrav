package com.paragrav.ui.webview

import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.bridge.AndroidBridge
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.touch.TouchMotionHelper
import org.json.JSONObject
import java.util.regex.Matcher
import java.util.regex.Pattern

/**
 * Injects the boot config and the `startup_ready` script ahead of the app UI,
 * and appends a deterministic cache-busting `?v=<token>` parameter to local
 * static `<script src="./...">` and `<link href="./...">` HTML tags
 * (skipping inline `<script>`/`<style>` bodies and HTML comments).
 */
object AppHtmlInjector {

    private const val TAG = "WebViewHost"

    /** Web layer generates the ready signal under generated/patches. */
    private const val READY_SCRIPT = "./generated/patches/startup_ready.js"
    private const val CSP =
        "default-src 'self' https: data: blob:; " +
            "script-src 'self' 'unsafe-inline' 'unsafe-eval' blob: data:; " +
            "style-src 'self' 'unsafe-inline' https:; " +
            "img-src 'self' https: data: blob:; font-src 'self' https: data:; " +
            "media-src 'self' https: data: blob:; " +
            "connect-src 'self' https: http://localhost:* http://127.0.0.1:* wss: ws:; " +
            "frame-src 'self' https: http://localhost:* http://127.0.0.1:* data: blob:; " +
            "worker-src 'self' blob: data:; object-src 'none'; base-uri 'self'"

    private val LOCAL_ASSET_TAG_PATTERN: Pattern = Pattern.compile(
        "(<(?:script|link)\\b[^>]*?\\b(?:src|href)\\s*=\\s*)([\"'])(\\./[^\"']+)\\2",
        Pattern.CASE_INSENSITIVE,
    )

    @JvmStatic
    fun inject(html: String?, bridge: AndroidBridge, theme: ThemeManager?): String =
        inject(html, bridge, theme, null)

    @JvmStatic
    fun inject(
        html: String?,
        bridge: AndroidBridge,
        theme: ThemeManager?,
        assetVersion: String?,
    ): String {
        if (html == null) {
            return ""
        }
        val ver = LocalAssetServer.sanitizeVersionToken(assetVersion)
            ?: BuildConfig.APP_VERSION_CODE.toString()
        val versionedHtml = appendAssetVersionToHtml(html, ver) ?: ""
        return injectPreversioned(versionedHtml, bridge, theme, ver)
    }

    /**
     * Splices per-session boot config + `startup_ready.js` into an HTML document whose
     * static asset URLs were already versioned off the main thread by [AppLoader.prewarmAsync].
     */
    @JvmStatic
    internal fun injectPreversioned(
        versionedHtml: String,
        bridge: AndroidBridge,
        theme: ThemeManager?,
        safeVersion: String,
    ): String {
        val ver = LocalAssetServer.sanitizeVersionToken(safeVersion)
            ?: BuildConfig.APP_VERSION_CODE.toString()
        val readyScriptUrl = appendVersionToUrl(READY_SCRIPT, ver)
        val boot: String
        try {
            val config = JSONObject(bridge.getConfig())
            val endpoints = JSONObject().apply {
                val base = bridge.getEngineBaseUrl()
                put("core", base)
                put("core_http", base)
                put("enginePort", bridge.getEnginePort())
            }
            val hostTheme = when (theme?.mode()) {
                ThemeColors.MODE_DARK -> "dark"
                ThemeColors.MODE_LIGHT -> "light"
                else -> "system"
            }
            val resolvedTheme = theme?.getTheme() ?: "light"
            val systemTheme = theme?.getSystemTheme() ?: "light"
            val safeConfig = AndroidBridge.escapeJsonForEvaluateJavascript(config.toString())
            val safeEndpoints = AndroidBridge.escapeJsonForEvaluateJavascript(endpoints.toString())
            val safeCsrf = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(bridge.getCsrfToken()))
            val safeToken = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(bridge.getBlobBridgeToken()))
            val safeInsetsBoot = if (TouchMotionHelper.isEdgeToEdgeActive()) {
                TouchMotionHelper.buildSafeInsetsJs(TouchMotionHelper.getLastSafeBottomCssPx())
            } else {
                ""
            }
            boot = "<meta http-equiv=\"Content-Security-Policy\" content=\"$CSP\">" +
                "<script>(function(){" +
                "window.__APP_CONFIG__=$safeConfig;" +
                "window.__AG_ENDPOINTS__=$safeEndpoints;" +
                "window.__AG_CSRF__=$safeCsrf;" +
                "window.__AG_HOST_THEME__=${JSONObject.quote(hostTheme)};" +
                "window.__AG_RESOLVED_THEME__=${JSONObject.quote(resolvedTheme)};" +
                "window.__AG_SYSTEM_THEME__=${JSONObject.quote(systemTheme)};" +
                "window.__AG_NATIVE_BRIDGE_TOKEN__=$safeToken;" +
                "window.__AG_TOUCH_HAPTICS_ENABLED__=${bridge.isTouchHapticsEnabled()};" +
                "window.__AG_KEEP_SCREEN_ON__=${bridge.isKeepScreenOnEnabled()};" +
                "window.__AG_AMBIENT_THEME__=${AndroidBridge.escapeJsonForEvaluateJavascript(bridge.getAmbientThemeJson())};" +
                safeInsetsBoot +
                "window.AndroidBridge=window.Android;" +
                "window.dialog={showOpenDialog:function(){return new Promise(function(resolve){window.__onDirectoryPicked=function(path){window.__onDirectoryPicked=null;resolve(path);};if(window.Android&&typeof window.Android.openDirectoryPicker==='function'){window.Android.openDirectoryPicker(window.__AG_NATIVE_BRIDGE_TOKEN__||'');}else{window.__onDirectoryPicked=null;resolve(null);}});}};" +
                "if(window.Android&&typeof window.Android.getClientStorageItems==='function'&&typeof window.Android.updateClientStorageItems==='function'){" +
                "window.nativeStorage={" +
                "getItems:function(){try{var t=window.__AG_NATIVE_BRIDGE_TOKEN__||'';var raw=window.Android.getClientStorageItems(t);var data=raw?JSON.parse(raw):{};if(!data||typeof data!=='object'){data={};}if(!data.__paragrav_ls_migrated__){var seed={__paragrav_ls_migrated__:'1'};try{if(window.localStorage){for(var i=0;i<window.localStorage.length;i++){var k=window.localStorage.key(i);if(!k||k==='agy_session_csrf_token'||k.indexOf('ag_')===0||k.indexOf('paragrav.')===0){continue;}if(!Object.prototype.hasOwnProperty.call(data,k)){var v=window.localStorage.getItem(k);if(typeof v==='string'){data[k]=v;seed[k]=v;}}}}}catch(_){}try{window.Android.updateClientStorageItems(t,JSON.stringify(seed));}catch(_){}}delete data.__paragrav_ls_migrated__;return Promise.resolve(data);}catch(_){return Promise.resolve({});}}," +
                "updateItems:function(changes){try{if(changes&&typeof changes==='object'){window.Android.updateClientStorageItems(window.__AG_NATIVE_BRIDGE_TOKEN__||'',JSON.stringify(changes));}}catch(_){}return Promise.resolve();}," +
                "onChanged:function(){return function(){};}" +
                "};}" +
                "})();</script>" +
                // Signals first paint back to native (AndroidBridge.onUiReady)
                // so the splash is dismissed on real content, not a timer.
                "<script src=\"$readyScriptUrl\"></script>"
        } catch (e: Exception) {
            Log.w(TAG, "config injection failed", e)
            return versionedHtml
        }
        val headStart = versionedHtml.indexOf("<head", ignoreCase = true)
        if (headStart >= 0) {
            val headEnd = findTagEnd(versionedHtml, headStart)
            if (headEnd >= 0) {
                val at = headEnd + 1
                return versionedHtml.substring(0, at) + "\n" + boot + versionedHtml.substring(at)
            }
        }
        return boot + versionedHtml
    }

    /**
     * Rewrites relative local static `<script src="./...">` and
     * `<link href="./...">` tags to include `?v=<assetVersion>`.
     * Inline `<script>`/`<style>` bodies, HTML comments, external
     * URLs, `data:` URIs, HTML files, and already-versioned URLs are left
     * untouched.
     */
    @JvmStatic
    internal fun appendAssetVersionToHtml(html: String?, assetVersion: String?): String? {
        val safeVersion = LocalAssetServer.sanitizeVersionToken(assetVersion)
        if (html.isNullOrEmpty() || safeVersion == null) {
            return html
        }
        val len = html.length
        val out = StringBuilder(len + 256)
        var i = 0
        while (i < len) {
            val lt = html.indexOf('<', i)
            if (lt < 0) {
                out.append(html, i, len)
                break
            }
            out.append(html, i, lt)

            // Preserve HTML comments verbatim.
            if (html.startsWith("<!--", lt)) {
                val commentEnd = html.indexOf("-->", lt + 4)
                val next = if (commentEnd >= 0) commentEnd + 3 else len
                out.append(html, lt, next)
                i = next
                continue
            }

            if (matchesTagStart(html, lt, "script")) {
                val gt = findTagEnd(html, lt)
                if (gt < 0) {
                    out.append(html, lt, len)
                    break
                }
                val openTag = html.substring(lt, gt + 1)
                out.append(rewriteSingleTag(openTag, safeVersion))
                // Skip raw inline JS body verbatim up to closing </script> so JS string
                // literals containing "<script src='./...'>" are never mutated.
                val closeStart = findClosingTag(html, gt + 1, "script")
                if (closeStart < 0) {
                    out.append(html, gt + 1, len)
                    break
                }
                val closeEnd = html.indexOf('>', closeStart)
                val next = if (closeEnd >= 0) closeEnd + 1 else len
                out.append(html, gt + 1, next)
                i = next
                continue
            }

            if (matchesTagStart(html, lt, "style")) {
                val gt = findTagEnd(html, lt)
                if (gt < 0) {
                    out.append(html, lt, len)
                    break
                }
                val closeStart = findClosingTag(html, gt + 1, "style")
                if (closeStart < 0) {
                    out.append(html, lt, len)
                    break
                }
                val closeEnd = html.indexOf('>', closeStart)
                val next = if (closeEnd >= 0) closeEnd + 1 else len
                out.append(html, lt, next)
                i = next
                continue
            }

            if (matchesTagStart(html, lt, "link")) {
                val gt = findTagEnd(html, lt)
                if (gt < 0) {
                    out.append(html, lt, len)
                    break
                }
                val openTag = html.substring(lt, gt + 1)
                out.append(rewriteSingleTag(openTag, safeVersion))
                i = gt + 1
                continue
            }

            out.append('<')
            i = lt + 1
        }
        return out.toString()
    }

    private fun rewriteSingleTag(openTag: String, safeVersion: String): String {
        val matcher = LOCAL_ASSET_TAG_PATTERN.matcher(openTag)
        if (!matcher.find()) {
            return openTag
        }
        val sb = StringBuffer(openTag.length + 32)
        do {
            val prefix = matcher.group(1) ?: ""
            val quote = matcher.group(2) ?: "\""
            val rawUrl = matcher.group(3) ?: ""
            val rewritten = appendVersionToUrl(rawUrl, safeVersion) ?: rawUrl
            val replacement = prefix + quote + rewritten + quote
            matcher.appendReplacement(sb, Matcher.quoteReplacement(replacement))
        } while (matcher.find())
        matcher.appendTail(sb)
        return sb.toString()
    }

    private fun matchesTagStart(html: String, lt: Int, tagName: String): Boolean {
        val nameStart = lt + 1
        val nameLen = tagName.length
        if (nameStart + nameLen > html.length) {
            return false
        }
        if (!html.regionMatches(nameStart, tagName, 0, nameLen, ignoreCase = true)) {
            return false
        }
        if (nameStart + nameLen == html.length) {
            return true
        }
        val next = html[nameStart + nameLen]
        return next.isWhitespace() || next == '>' || next == '/'
    }

    private fun findTagEnd(html: String, start: Int): Int {
        var quote = '\u0000'
        for (i in (start + 1) until html.length) {
            val c = html[i]
            if (quote != '\u0000') {
                if (c == quote) {
                    quote = '\u0000'
                }
            } else if (c == '"' || c == '\'') {
                quote = c
            } else if (c == '>') {
                return i
            }
        }
        return -1
    }

    private fun findClosingTag(html: String, fromIndex: Int, tagName: String): Int {
        val len = html.length
        val nameLen = tagName.length
        var idx = fromIndex
        while (idx < len) {
            val pos = html.indexOf("</", idx)
            if (pos < 0 || pos + 2 + nameLen > len) {
                return -1
            }
            if (html.regionMatches(pos + 2, tagName, 0, nameLen, ignoreCase = true)) {
                val after = pos + 2 + nameLen
                if (after == len) {
                    return pos
                }
                val c = html[after]
                if (c.isWhitespace() || c == '>') {
                    return pos
                }
            }
            idx = pos + 2
        }
        return -1
    }

    @JvmStatic
    internal fun appendVersionToUrl(url: String?, assetVersion: String?): String? {
        val safeVersion = LocalAssetServer.sanitizeVersionToken(assetVersion)
        if (url.isNullOrEmpty() || safeVersion == null) {
            return url
        }
        val hashIdx = url.indexOf('#')
        val withoutFragment = if (hashIdx >= 0) url.substring(0, hashIdx) else url
        val fragment = if (hashIdx >= 0) url.substring(hashIdx) else ""

        val queryIdx = withoutFragment.indexOf('?')
        val pathPart = if (queryIdx >= 0) withoutFragment.substring(0, queryIdx) else withoutFragment
        val queryPart = if (queryIdx >= 0) withoutFragment.substring(queryIdx + 1) else ""

        if (!LocalAssetServer.isCacheableStaticAsset(pathPart)) {
            return url
        }
        if (LocalAssetServer.extractVersionToken(queryPart) != null) {
            return url
        }
        val sep = if (queryPart.isEmpty()) "?" else "&"
        return "$withoutFragment$sep${LocalAssetServer.VERSION_QUERY_PARAM}=$safeVersion$fragment"
    }
}
