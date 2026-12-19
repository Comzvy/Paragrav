package com.paragrav

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.net.URLDecoder
import java.nio.charset.StandardCharsets

/**
 * Pure-JVM unit tests verifying Paragrav's Obtainium configuration (`obtainium.json`)
 * and one-click Obtainium deep link against the real Android package ID, app name,
 * and GitHub Releases APK asset naming contract.
 */
class ObtainiumConfigTest {

    private fun locateRepoRoot(): File {
        var cur: File? = File(System.getProperty("user.dir") ?: ".").canonicalFile
        repeat(6) {
            if (cur != null && File(cur, "obtainium.json").isFile) {
                return cur!!
            }
            cur = cur?.parentFile
        }
        error("Could not locate obtainium.json from ${System.getProperty("user.dir")}")
    }

    @Test
    fun testObtainiumJsonSchemaAndRegex() {
        val root = locateRepoRoot()
        val raw = File(root, "obtainium.json").readText(StandardCharsets.UTF_8)
        val doc = JSONObject(raw)
        val apps = doc.getJSONArray("apps")
        assertEquals("obtainium.json must contain 1 app entry", 1, apps.length())

        val app = apps.getJSONObject(0)
        assertEquals("com.paragrav", app.getString("id"))
        assertEquals("https://github.com/Comzvy/Paragrav", app.getString("url"))
        assertEquals("Comzvy", app.getString("author"))
        assertEquals("Paragrav", app.getString("name"))
        assertEquals(0, app.getInt("preferredApkIndex"))

        val additionalRaw = app.getString("additionalSettings")
        assertNotNull(additionalRaw)
        val additional = JSONObject(additionalRaw)
        assertFalse(additional.getBoolean("includePrereleases"))
        assertTrue(additional.getBoolean("fallbackToOlderReleases"))
        assertTrue(additional.getBoolean("versionDetection"))
        assertFalse(additional.getBoolean("invertAPKFilter"))
        assertTrue(additional.getBoolean("autoApkFilterByArch"))

        val regex = Regex(additional.getString("apkFilterRegEx"))
        assertTrue(regex.containsMatchIn("paragrav-v1.0.0-arm64.apk"))
        assertTrue(regex.containsMatchIn("paragrav-v2.3.4-arm64.apk"))
        assertFalse(regex.containsMatchIn("paragrav-desktop-v1.0.0-windows-amd64.zip"))
        assertFalse(regex.containsMatchIn("paragrav-dev.apk"))
        assertFalse(regex.containsMatchIn("SHA256SUMS.txt"))
    }

    @Test
    fun testReadmeObtainiumRedirectDeepLinkDecodesCleanly() {
        val root = locateRepoRoot()
        val readme = File(root, "README.md").readText(StandardCharsets.UTF_8)
        val prefix = "https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/"
        val start = readme.indexOf(prefix)
        assertTrue("README.md must include Obtainium redirect link", start >= 0)

        val payloadStart = start + prefix.length
        var payloadEnd = payloadStart
        while (payloadEnd < readme.length && readme[payloadEnd] !in setOf('"', ')', ' ', '\n', '\r', '<', '>')) {
            payloadEnd++
        }
        val encoded = readme.substring(payloadStart, payloadEnd)
        val decoded = URLDecoder.decode(encoded, "UTF-8")
        val app = JSONObject(decoded)
        assertEquals("com.paragrav", app.getString("id"))
        assertEquals("https://github.com/Comzvy/Paragrav", app.getString("url"))
        assertEquals("Comzvy", app.getString("author"))
        assertEquals("Paragrav", app.getString("name"))

        val additional = JSONObject(app.getString("additionalSettings"))
        val regex = Regex(additional.getString("apkFilterRegEx"))
        assertTrue(regex.containsMatchIn("paragrav-v1.0.0-arm64.apk"))
    }
}
