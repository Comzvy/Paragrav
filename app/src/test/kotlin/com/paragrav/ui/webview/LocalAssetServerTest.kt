package com.paragrav.ui.webview

import org.junit.Test
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.nio.file.Files

/**
 * Pure-JVM + JUnit 4 unit tests for [LocalAssetServer] versioned V8 bytecode caching,
 * [AppHtmlInjector] URL rewriting, and [WebViewLifecycle] timer pause predicates.
 */
class LocalAssetServerTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private fun testCacheControlHeaders() {
        val versionedAssets = arrayOf(
            "/generated/main.js",
            "/generated/patches/web_optimizations.js",
            "/prism_bundle.js",
            "/compiled_tailwind.css",
            "/jetbox.css",
            "/fonts/inter.woff2",
            "/icons/logo.svg",
            "/dark.png",
        )
        for (path in versionedAssets) {
            assertEq(
                "versioned $path is immutable",
                LocalAssetServer.CACHE_CONTROL_IMMUTABLE,
                LocalAssetServer.resolveCacheControl(path, "v=42-abcdef012345"),
            )
            assertEq(
                "versioned with extra query $path is immutable",
                LocalAssetServer.CACHE_CONTROL_IMMUTABLE,
                LocalAssetServer.resolveCacheControl(path, "foo=1&v=42-abcdef012345"),
            )
            assertEq(
                "unversioned $path stays no-store",
                LocalAssetServer.CACHE_CONTROL_NO_STORE,
                LocalAssetServer.resolveCacheControl(path, null),
            )
            assertEq(
                "empty ?v= on $path stays no-store",
                LocalAssetServer.CACHE_CONTROL_NO_STORE,
                LocalAssetServer.resolveCacheControl(path, "v="),
            )
        }

        // HTML and root MUST NEVER be cached even with ?v=
        assertEq(
            "root no-store",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            LocalAssetServer.resolveCacheControl("/", "v=42-abc"),
        )
        assertEq(
            "index.html no-store",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            LocalAssetServer.resolveCacheControl("/index.html", "v=42-abc"),
        )
        assertEq(
            "nested htm no-store",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            LocalAssetServer.resolveCacheControl("/sub/frame.htm", "v=42-abc"),
        )

        // Dynamic / JSON endpoints stay no-store even with ?v=
        assertEq(
            "json no-store",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            LocalAssetServer.resolveCacheControl("/config.json", "v=42-abc"),
        )
        assertEq(
            "invalid token chars rejected",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            LocalAssetServer.resolveCacheControl("/generated/main.js", "v=bad\"token"),
        )
    }

    private fun testDeterministicAssetVersionBustsOnBundleChange() {
        val webDir = createTempDir("agy-web-ver-")
        try {
            val genDir = File(webDir, "generated")
            val patchesDir = File(genDir, "patches")
            assertTrue("mkdir patches", patchesDir.mkdirs())

            val mainJs = File(genDir, "main.js")
            val patchJs = File(patchesDir, "startup_ready.js")
            Files.write(mainJs.toPath(), "console.log('v1');".toByteArray(StandardCharsets.UTF_8))
            Files.write(patchJs.toPath(), "window.__ready=1;".toByteArray(StandardCharsets.UTF_8))

            val v1 = LocalAssetServer.computeAssetVersion(webDir, 42, 1_700_000_000_000L)
            val v1Repeat = LocalAssetServer.computeAssetVersion(webDir, 42, 1_700_000_000_000L)
            assertEq("deterministic across repeated calls", v1, v1Repeat)
            assertTrue("version token starts with appVersionCode", v1.startsWith("42-"))
            assertTrue("version token passes sanitizer", LocalAssetServer.sanitizeVersionToken(v1) != null)

            // Rebuilding APK (versionCode or lastUpdateTime) busts cache immediately
            val vBumpCode = LocalAssetServer.computeAssetVersion(webDir, 43, 1_700_000_000_000L)
            assertFalse("versionCode bump changes token", v1 == vBumpCode)
            val vBumpTime = LocalAssetServer.computeAssetVersion(webDir, 42, 1_700_000_001_000L)
            assertFalse("apkLastUpdateTime bump changes token", v1 == vBumpTime)

            // Updating main.js content/size busts cache immediately
            Files.write(mainJs.toPath(), "console.log('v2-rebuilt-bundle');".toByteArray(StandardCharsets.UTF_8))
            val vAfterMain = LocalAssetServer.computeAssetVersion(webDir, 42, 1_700_000_000_000L)
            assertFalse("rebuilt main.js changes token", v1 == vAfterMain)

            // Updating a patch script busts cache immediately
            Files.write(
                patchJs.toPath(),
                "window.__ready=2;console.log('patched');".toByteArray(StandardCharsets.UTF_8),
            )
            val vAfterPatch = LocalAssetServer.computeAssetVersion(webDir, 42, 1_700_000_000_000L)
            assertFalse("updated patch changes token", vAfterMain == vAfterPatch)

            // Null/missing dir safely returns a valid token
            val fallback = LocalAssetServer.computeAssetVersion(null, 42, 0L)
            assertTrue("null webDir returns valid token", LocalAssetServer.sanitizeVersionToken(fallback) != null)
        } finally {
            deleteRecursive(webDir)
        }
    }

    private fun testHtmlVersionRewriting() {
        val sampleHtml = "<!doctype html><html><head>" +
            "<link rel=\"icon\" href=\"data:image/svg+xml,%3Csvg/%3E\" />" +
            "<link rel=\"preconnect\" href=\"https://www.gstatic.com\" />" +
            "<link rel=\"dns-prefetch\" href=\"https://fonts.gstatic.com\" />" +
            "<link rel=\"stylesheet\" href=\"./jetbox.css\" />" +
            "<link rel=\"stylesheet\" href=\"./compiled_tailwind.css\" />" +
            "<script src=\"./generated/boot/theme-bootstrap.js\"></script>" +
            "<link rel=\"preload\" as=\"script\" href=\"./generated/main.js\" />" +
            "<script defer src=\"./prism_bundle.js\"></script>" +
            "<script defer src=\"./generated/main.js\"></script>" +
            "<script src=\"./already.js?v=custom1\"></script>" +
            "<link rel=\"prefetch\" href=\"./index.html\" />" +
            "</head><body></body></html>"

        val rewritten = AppHtmlInjector.appendAssetVersionToHtml(sampleHtml, "42-a1b2c3d4e5f6")!!
        assertTrue("jetbox.css versioned", rewritten.contains("href=\"./jetbox.css?v=42-a1b2c3d4e5f6\""))
        assertTrue("tailwind versioned", rewritten.contains("href=\"./compiled_tailwind.css?v=42-a1b2c3d4e5f6\""))
        assertTrue(
            "boot script versioned",
            rewritten.contains("src=\"./generated/boot/theme-bootstrap.js?v=42-a1b2c3d4e5f6\""),
        )
        assertTrue(
            "preload main.js versioned identically",
            rewritten.contains("href=\"./generated/main.js?v=42-a1b2c3d4e5f6\""),
        )
        assertTrue("prism_bundle versioned", rewritten.contains("src=\"./prism_bundle.js?v=42-a1b2c3d4e5f6\""))
        assertTrue("main.js versioned", rewritten.contains("src=\"./generated/main.js?v=42-a1b2c3d4e5f6\""))
        assertTrue("data URI untouched", rewritten.contains("href=\"data:image/svg+xml,%3Csvg/%3E\""))
        assertTrue("https preconnect untouched", rewritten.contains("href=\"https://www.gstatic.com\""))
        assertTrue("https dns-prefetch untouched", rewritten.contains("href=\"https://fonts.gstatic.com\""))
        assertTrue("already versioned untouched", rewritten.contains("src=\"./already.js?v=custom1\""))
        assertTrue("html link untouched", rewritten.contains("href=\"./index.html\""))

        // Idempotent on second pass
        assertEq(
            "idempotent rewrite",
            rewritten,
            AppHtmlInjector.appendAssetVersionToHtml(rewritten, "42-a1b2c3d4e5f6"),
        )

        // Query + fragment preservation
        assertEq(
            "preserves existing query and fragment",
            "./app.js?mode=1&v=42-abc#sec",
            AppHtmlInjector.appendVersionToUrl("./app.js?mode=1#sec", "42-abc"),
        )

        // Inline <script>, <style>, and HTML comments must NEVER have string literals rewritten
        val inlineJsHtml = "<!doctype html><html><head>" +
            "<!-- <script src=\"./commented.js\"></script><link href=\"./commented.css\"> -->" +
            "<script>var a = '<script src=\"./inline-fake.js\"><\\/script>'; var b = '<link rel=\"stylesheet\" href=\"./inline-fake.css\">';</script>" +
            "<style>.x::after { content: '<link href=\"./style-fake.css\">'; }</style>" +
            "<script src=\"./real.js\"></script>" +
            "<link rel=\"stylesheet\" href=\"./real.css\" />" +
            "</head><body></body></html>"
        val inlineRewritten = AppHtmlInjector.appendAssetVersionToHtml(inlineJsHtml, "42-safe123")!!
        assertTrue("real.js rewritten", inlineRewritten.contains("src=\"./real.js?v=42-safe123\""))
        assertTrue("real.css rewritten", inlineRewritten.contains("href=\"./real.css?v=42-safe123\""))
        assertTrue("inline JS <script> string untouched", inlineRewritten.contains("src=\"./inline-fake.js\""))
        assertTrue("inline JS <link> string untouched", inlineRewritten.contains("href=\"./inline-fake.css\""))
        assertTrue("inline <style> string untouched", inlineRewritten.contains("href=\"./style-fake.css\""))
        assertTrue("HTML comment <script> untouched", inlineRewritten.contains("src=\"./commented.js\""))
        assertTrue("HTML comment <link> untouched", inlineRewritten.contains("href=\"./commented.css\""))
    }

    private fun testLoopbackOriginCorsHeaders() {
        assertEq(
            "exact loopback HTTP origin for valid port",
            "http://127.0.0.1:45257",
            LocalAssetServer.resolveAllowedOrigin(45257),
        )
        assertEq("unset port 0 omits origin", null, LocalAssetServer.resolveAllowedOrigin(0))
        assertEq("negative port omits origin", null, LocalAssetServer.resolveAllowedOrigin(-1))
        assertEq("out-of-range port omits origin", null, LocalAssetServer.resolveAllowedOrigin(70000))

        val headers = LocalAssetServer.buildResponseHeaders(
            "/generated/main.js", "v=42-abcdef012345", 1024L, 45257,
        )
        assertEq(
            "ACAO pinned to exact loopback origin",
            "http://127.0.0.1:45257",
            headers["Access-Control-Allow-Origin"],
        )
        assertFalse("ACAO is never wildcard *", "*" == headers["Access-Control-Allow-Origin"])
        assertEq("Vary Origin set with ACAO", "Origin", headers["Vary"])
        assertEq(
            "Cache-Control immutable for versioned JS",
            LocalAssetServer.CACHE_CONTROL_IMMUTABLE,
            headers["Cache-Control"],
        )
        assertEq("ETag matches version token", "\"42-abcdef012345\"", headers["ETag"])
        assertEq("Content-Length set", "1024", headers["Content-Length"])

        val noPortHeaders = LocalAssetServer.buildResponseHeaders(
            "/generated/main.js", null, 512L, 0,
        )
        assertFalse(
            "unset port omits ACAO (no wildcard fallback)",
            noPortHeaders.containsKey("Access-Control-Allow-Origin"),
        )
        assertEq(
            "unversioned JS is no-store",
            LocalAssetServer.CACHE_CONTROL_NO_STORE,
            noPortHeaders["Cache-Control"],
        )
    }

    @Throws(IOException::class)
    private fun createTempDir(prefix: String): File {
        val home = System.getenv("HOME")
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            if (!home.isNullOrEmpty()) "$home/tmp" else null,
            "/data/user/0/com.paragrav/cache",
            System.getProperty("user.dir"),
        )
        for (dir in candidates) {
            if (!dir.isNullOrEmpty()) {
                val f = File(dir)
                if (f.isDirectory && f.canWrite()) {
                    return Files.createTempDirectory(f.toPath(), prefix).toFile()
                }
            }
        }
        return Files.createTempDirectory(prefix).toFile()
    }

    private fun testWebViewTimerPausePredicate() {
        assertTrue(
            "pause when completely idle",
            WebViewLifecycle.shouldPauseTimers(false, false, false, false),
        )
        assertFalse(
            "keep alive during voice",
            WebViewLifecycle.shouldPauseTimers(true, false, false, false),
        )
        assertFalse(
            "keep alive during stream",
            WebViewLifecycle.shouldPauseTimers(false, true, false, false),
        )
        assertFalse(
            "keep alive during remote desktop",
            WebViewLifecycle.shouldPauseTimers(false, false, true, false),
        )
        assertFalse(
            "keep alive during pending permission prompt",
            WebViewLifecycle.shouldPauseTimers(false, false, false, true),
        )
        assertTrue(
            "dispatch deferred keyguard resume when focus arrives on unlocked foreground workspace",
            WebViewLifecycle.shouldDispatchDeferredKeyguardResume(true, true, true),
        )
        assertFalse(
            "do not dispatch deferred keyguard resume when focus is lost",
            WebViewLifecycle.shouldDispatchDeferredKeyguardResume(false, true, true),
        )
        assertFalse(
            "do not dispatch deferred keyguard resume when onResume already ran unlocked",
            WebViewLifecycle.shouldDispatchDeferredKeyguardResume(true, false, true),
        )
        assertFalse(
            "do not dispatch deferred keyguard resume while keyguard is still locked",
            WebViewLifecycle.shouldDispatchDeferredKeyguardResume(true, true, false),
        )
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) {
            return
        }
        if (f.isDirectory) {
            val children = f.listFiles()
            if (children != null) {
                for (child in children) {
                    deleteRecursive(child)
                }
            }
        }
        f.delete()
    }

    @Test
    fun runSuite() {
        passed = 0
        testCacheControlHeaders()
        testDeterministicAssetVersionBustsOnBundleChange()
        testHtmlVersionRewriting()
        testLoopbackOriginCorsHeaders()
        testWebViewTimerPausePredicate()
        println("LocalAssetServerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            LocalAssetServerTest().runSuite()
        }
    }
}
