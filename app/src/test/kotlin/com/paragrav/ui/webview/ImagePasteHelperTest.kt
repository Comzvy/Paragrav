package com.paragrav.ui.webview

import android.content.Context
import android.text.InputType
import android.view.inputmethod.EditorInfo
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge
import org.junit.Test
import java.io.ByteArrayInputStream
import java.nio.charset.StandardCharsets

/**
 * Pure-JVM + JUnit 4 unit tests for [ImagePasteHelper] and its [AgyWebView] integration:
 * verifies MIME advertisement rules (text vs password/email/URI/terminal), MIME deduplication,
 * content URI allowlist, image MIME allowlist, magic-byte format detection, sample/scaled sizing,
 * bounded stream reads, and safe JS payload escaping.
 */
class ImagePasteHelperTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) throw AssertionError("$label: expected <$expected> but got <$actual>")
        passed++
    }

    private fun testShouldAdvertiseImageMimeTypes() {
        assertFalse("TYPE_NULL rejected", ImagePasteHelper.shouldAdvertiseImageMimeTypes(EditorInfo.TYPE_NULL, false))
        assertFalse(
            "terminal active rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(InputType.TYPE_CLASS_TEXT, true),
        )
        assertTrue(
            "plain text allowed",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE,
                false,
            ),
        )
        assertTrue(
            "multiline web cap sentences allowed",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES,
                false,
            ),
        )
        assertFalse(
            "password rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                false,
            ),
        )
        assertFalse(
            "visible password rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD,
                false,
            ),
        )
        assertFalse(
            "web password rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_WEB_PASSWORD,
                false,
            ),
        )
        assertFalse(
            "email rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS,
                false,
            ),
        )
        assertFalse(
            "web email rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_WEB_EMAIL_ADDRESS,
                false,
            ),
        )
        assertFalse(
            "URI rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
                false,
            ),
        )
        assertFalse(
            "number class rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(InputType.TYPE_CLASS_NUMBER, false),
        )
        assertFalse(
            "phone class rejected",
            ImagePasteHelper.shouldAdvertiseImageMimeTypes(InputType.TYPE_CLASS_PHONE, false),
        )
    }

    private fun testMergeMimeTypes() {
        val mergedFromNull = ImagePasteHelper.mergeMimeTypes(null, ImagePasteHelper.ADVERTISED_MIME_TYPES)
        assertEq("null existing merges all advertised", ImagePasteHelper.ADVERTISED_MIME_TYPES.size, mergedFromNull.size)
        assertEq("first mime preserved", "image/png", mergedFromNull[0])

        val merged = ImagePasteHelper.mergeMimeTypes(
            arrayOf("text/plain", "IMAGE/PNG", " ", "image/png"),
            arrayOf("image/png", "image/jpeg", "image/webp"),
        )
        assertEq("order and dedupe", listOf("text/plain", "IMAGE/PNG", "image/jpeg", "image/webp"), merged.toList())
    }

    private fun testIsAllowedContentUriParts() {
        val ownAuthority = "com.paragrav.fileprovider"
        assertTrue(
            "content URI allowed",
            ImagePasteHelper.isAllowedContentUriParts("content", "com.google.android.inputmethod.latin.fileprovider", ownAuthority),
        )
        assertTrue(
            "uppercase CONTENT scheme allowed",
            ImagePasteHelper.isAllowedContentUriParts("CONTENT", "com.example.paste", ownAuthority),
        )
        assertFalse(
            "file scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts("file", "com.example", ownAuthority),
        )
        assertFalse(
            "http scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts("http", "example.com", ownAuthority),
        )
        assertFalse(
            "https scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts("https", "example.com", ownAuthority),
        )
        assertFalse(
            "javascript scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts("javascript", "alert(1)", ownAuthority),
        )
        assertFalse(
            "data scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts("data", "image/png;base64", ownAuthority),
        )
        assertFalse(
            "null scheme rejected",
            ImagePasteHelper.isAllowedContentUriParts(null, "com.example", ownAuthority),
        )
        assertFalse(
            "blank authority rejected",
            ImagePasteHelper.isAllowedContentUriParts("content", "   ", ownAuthority),
        )
        assertFalse(
            "own fileprovider authority rejected",
            ImagePasteHelper.isAllowedContentUriParts("content", "COM.PARAGRAV.FILEPROVIDER", ownAuthority),
        )
    }

    private fun testIsAllowedImageMime() {
        assertTrue("png allowed", ImagePasteHelper.isAllowedImageMime("image/png"))
        assertTrue("jpeg uppercase + params allowed", ImagePasteHelper.isAllowedImageMime("IMAGE/JPEG; charset=binary"))
        assertTrue("gif allowed", ImagePasteHelper.isAllowedImageMime("image/gif"))
        assertTrue("webp allowed", ImagePasteHelper.isAllowedImageMime("image/webp"))
        assertTrue("heic allowed", ImagePasteHelper.isAllowedImageMime("image/heic"))
        assertTrue("avif allowed", ImagePasteHelper.isAllowedImageMime("image/avif"))
        assertTrue("bmp allowed", ImagePasteHelper.isAllowedImageMime("image/bmp"))
        assertTrue("generic image/* allowed", ImagePasteHelper.isAllowedImageMime("image/*"))
        assertFalse("svg+xml rejected", ImagePasteHelper.isAllowedImageMime("image/svg+xml"))
        assertFalse("svg rejected", ImagePasteHelper.isAllowedImageMime("image/svg"))
        assertFalse("svg+xml with params rejected", ImagePasteHelper.isAllowedImageMime("image/svg+xml; charset=utf-8"))
        assertFalse("text/plain rejected", ImagePasteHelper.isAllowedImageMime("text/plain"))
        assertFalse("application/pdf rejected", ImagePasteHelper.isAllowedImageMime("application/pdf"))
        assertFalse("null rejected", ImagePasteHelper.isAllowedImageMime(null))
        assertFalse("blank rejected", ImagePasteHelper.isAllowedImageMime("   "))

        assertEq(
            "prefers concrete image over text/plain",
            "image/png",
            ImagePasteHelper.selectPreferredImageMime(listOf("text/plain", "image/png")),
        )
        assertEq(
            "falls back to image/* over text/plain",
            "image/*",
            ImagePasteHelper.selectPreferredImageMime(listOf("text/plain", "image/*")),
        )
        assertEq(
            "prefers concrete image over image/*",
            "image/webp",
            ImagePasteHelper.selectPreferredImageMime(listOf("image/*", "image/webp")),
        )
        assertEq(
            "skips */* fallback",
            "text/plain",
            ImagePasteHelper.selectPreferredImageMime(listOf("*/*", "text/plain")),
        )
        assertEq(
            "skips svg+xml to pick jpeg",
            "image/jpeg",
            ImagePasteHelper.selectPreferredImageMime(listOf("image/svg+xml", "image/jpeg")),
        )
        assertEq(
            "empty list returns empty",
            "",
            ImagePasteHelper.selectPreferredImageMime(emptyList()),
        )
    }

    private fun testDetectImageFormat() {
        val png = byteArrayOf(
            0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00
        )
        val jpg = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte(), 0x00, 0x10)
        val gif87 = "GIF87a".toByteArray(StandardCharsets.US_ASCII) + byteArrayOf(0x01, 0x00)
        val gif89 = "GIF89a".toByteArray(StandardCharsets.US_ASCII) + byteArrayOf(0x01, 0x00)
        val webp = "RIFF".toByteArray(StandardCharsets.US_ASCII) +
            byteArrayOf(0x24, 0x00, 0x00, 0x00) +
            "WEBP".toByteArray(StandardCharsets.US_ASCII) +
            "VP8 ".toByteArray(StandardCharsets.US_ASCII)
        val bmp = byteArrayOf(0x42, 0x4D, 0x36, 0x00, 0x00, 0x00)
        val heic = byteArrayOf(0x00, 0x00, 0x00, 0x18) + "ftypheic".toByteArray(StandardCharsets.US_ASCII) + byteArrayOf(0x00, 0x00)
        val heif = byteArrayOf(0x00, 0x00, 0x00, 0x18) + "ftypmif1".toByteArray(StandardCharsets.US_ASCII) + byteArrayOf(0x00, 0x00)
        val avif = byteArrayOf(0x00, 0x00, 0x00, 0x18) + "ftypavif".toByteArray(StandardCharsets.US_ASCII) + byteArrayOf(0x00, 0x00)

        val dPng = ImagePasteHelper.detectImageFormat(png)
        assertEq("png mime", "image/png", dPng?.mimeType)
        assertEq("png ext", "png", dPng?.ext)
        assertFalse("png passthrough", dPng?.needsTranscode ?: true)

        val dJpg = ImagePasteHelper.detectImageFormat(jpg)
        assertEq("jpg mime", "image/jpeg", dJpg?.mimeType)
        assertEq("jpg ext", "jpg", dJpg?.ext)
        assertFalse("jpg passthrough", dJpg?.needsTranscode ?: true)

        val dGif87 = ImagePasteHelper.detectImageFormat(gif87)
        assertEq("gif87 mime", "image/gif", dGif87?.mimeType)
        assertEq("gif87 ext", "gif", dGif87?.ext)
        val dGif89 = ImagePasteHelper.detectImageFormat(gif89)
        assertEq("gif89 mime", "image/gif", dGif89?.mimeType)
        assertFalse("gif passthrough", dGif89?.needsTranscode ?: true)

        val dWebp = ImagePasteHelper.detectImageFormat(webp)
        assertEq("webp mime", "image/webp", dWebp?.mimeType)
        assertEq("webp ext", "webp", dWebp?.ext)
        assertFalse("webp passthrough", dWebp?.needsTranscode ?: true)

        val dBmp = ImagePasteHelper.detectImageFormat(bmp)
        assertEq("bmp mime", "image/bmp", dBmp?.mimeType)
        assertEq("bmp ext", "bmp", dBmp?.ext)
        assertTrue("bmp needs transcode", dBmp?.needsTranscode ?: false)

        val dHeic = ImagePasteHelper.detectImageFormat(heic)
        assertEq("heic mime", "image/heic", dHeic?.mimeType)
        assertEq("heic ext", "heic", dHeic?.ext)
        assertTrue("heic needs transcode", dHeic?.needsTranscode ?: false)

        val dHeif = ImagePasteHelper.detectImageFormat(heif)
        assertEq("heif mime", "image/heic", dHeif?.mimeType)
        assertEq("heif ext", "heic", dHeif?.ext)
        assertTrue("heif needs transcode", dHeif?.needsTranscode ?: false)

        val dAvif = ImagePasteHelper.detectImageFormat(avif)
        assertEq("avif mime", "image/avif", dAvif?.mimeType)
        assertEq("avif ext", "avif", dAvif?.ext)
        assertTrue("avif needs transcode", dAvif?.needsTranscode ?: false)

        // Rejected formats
        assertEq("svg rejected", null, ImagePasteHelper.detectImageFormat("<svg xmlns=\"http://www.w3.org/2000/svg\"/>".toByteArray()))
        assertEq("html rejected", null, ImagePasteHelper.detectImageFormat("<html><body>hi</body></html>".toByteArray()))
        assertEq("pdf rejected", null, ImagePasteHelper.detectImageFormat("%PDF-1.7".toByteArray()))
        val wav = "RIFF".toByteArray(StandardCharsets.US_ASCII) +
            byteArrayOf(0x24, 0x00, 0x00, 0x00) +
            "WAVE".toByteArray(StandardCharsets.US_ASCII)
        assertEq("wav rejected", null, ImagePasteHelper.detectImageFormat(wav))
        assertEq("empty rejected", null, ImagePasteHelper.detectImageFormat(ByteArray(0)))
        assertEq("null rejected", null, ImagePasteHelper.detectImageFormat(null))
        assertEq("truncated png rejected", null, ImagePasteHelper.detectImageFormat(byteArrayOf(0x89.toByte(), 0x50, 0x4E)))
    }

    private fun testComputeSampleSizeAndScaledDimensions() {
        assertEq("4000x3000 at 2000 -> sample 2", 2, ImagePasteHelper.computeSampleSize(4000, 3000, 2000))
        assertEq("1000x800 at 2000 -> sample 1 (no downsample)", 1, ImagePasteHelper.computeSampleSize(1000, 800, 2000))
        assertEq("7999x6000 at 2000 -> sample 2", 2, ImagePasteHelper.computeSampleSize(7999, 6000, 2000))
        assertEq("8000x6000 at 2000 -> sample 4", 4, ImagePasteHelper.computeSampleSize(8000, 6000, 2000))
        assertEq("8192x6000 at 2000 -> sample 4", 4, ImagePasteHelper.computeSampleSize(8192, 6000, 2000))
        assertEq("invalid dims -> 1", 1, ImagePasteHelper.computeSampleSize(0, -5, 2000))

        assertEq("4000x3000 scaled", 2000 to 1500, ImagePasteHelper.computeScaledDimensions(4000, 3000, 2000))
        assertEq("1080x2400 scaled", 900 to 2000, ImagePasteHelper.computeScaledDimensions(1080, 2400, 2000))
        assertEq("small image not upscaled", 800 to 600, ImagePasteHelper.computeScaledDimensions(800, 600, 2000))
        assertEq("zero guard", 1 to 1, ImagePasteHelper.computeScaledDimensions(0, 100, 2000))
        assertEq("negative guard", 1 to 1, ImagePasteHelper.computeScaledDimensions(100, -1, 2000))
    }

    private fun testReadBoundedBytes() {
        val small = "hello-image".toByteArray()
        val readSmall = ImagePasteHelper.readBoundedBytes(ByteArrayInputStream(small), 1024)
        assertEq("small payload read", small.toList(), readSmall?.toList())

        val exact = ByteArray(512) { (it % 251).toByte() }
        val readExact = ImagePasteHelper.readBoundedBytes(ByteArrayInputStream(exact), 512)
        assertEq("exact boundary read", exact.toList(), readExact?.toList())

        val oversize = ByteArray(513) { 1 }
        val readOversize = ImagePasteHelper.readBoundedBytes(ByteArrayInputStream(oversize), 512)
        assertEq("oversize returns null", null, readOversize)

        val manySmallReads = object : java.io.InputStream() {
            private var remaining = 1000
            override fun read(): Int = if (remaining-- > 0) 7 else -1
        }
        val readMany = ImagePasteHelper.readBoundedBytes(manySmallReads, 999)
        assertEq("oversize single-byte stream returns null", null, readMany)

        assertEq("zero maxBytes returns null", null, ImagePasteHelper.readBoundedBytes(ByteArrayInputStream(small), 0))
    }

    private fun testJsBuildersEscapeSafely() {
        val bootstrap = ImagePasteHelper.buildBootstrapJs()
        assertTrue("bootstrap defines __agImagePaste", bootstrap.contains("window.__agImagePaste"))
        assertTrue("bootstrap guards terminal", bootstrap.contains(".xterm"))
        assertTrue("bootstrap dispatches ClipboardEvent", bootstrap.contains("new ClipboardEvent('paste'"))
        assertTrue("bootstrap supports OpenCode input", bootstrap.contains("oc-attach-input"))
        assertTrue("bootstrap checks defaultPrevented", bootstrap.contains("ev.defaultPrevented"))
        assertTrue("bootstrap cap matches JS option", !bootstrap.contains("</script"))

        val begin = ImagePasteHelper.buildBeginJs("p1", "image/png", "pasted-1.png")
        assertTrue(
            "begin calls begin",
            begin.contains("__agImagePaste.begin(\"p1\",\"image\\/png\",\"pasted-1.png\")"),
        )

        val trickyChunk = "AB\"CD\\EF\u2028GH\u2029IJ</script>"
        val chunk = ImagePasteHelper.buildChunkJs("p\"1", trickyChunk)
        assertFalse("chunk escapes </script>", chunk.contains("</script>"))
        assertTrue("chunk escapes </", chunk.contains("<\\/"))
        assertTrue("chunk escapes U+2028", chunk.contains("\\u2028"))
        assertTrue("chunk escapes U+2029", chunk.contains("\\u2029"))
        assertFalse("chunk does not break JSON quote", chunk.contains("\"p\"1\""))

        val abort = ImagePasteHelper.buildAbortJs("p1")
        assertTrue("abort calls abort", abort.contains("__agImagePaste.abort(\"p1\")"))

        val commit = ImagePasteHelper.buildCommitJs("p1")
        assertTrue("commit calls commit", commit.contains("__agImagePaste.commit(\"p1\")"))
    }

    private fun testAgyWebViewContractWithImagePaste() {
        assertTrue("AgyWebView extends WebView", WebView::class.java.isAssignableFrom(AgyWebView::class.java))
        val ctor = AgyWebView::class.java.getConstructor(Context::class.java, AndroidBridge::class.java)
        assertTrue("AgyWebView(Context, AndroidBridge) exists", ctor != null)
        val icMethod = AgyWebView::class.java.getDeclaredMethod(
            "onCreateInputConnection",
            EditorInfo::class.java,
        )
        assertTrue("onCreateInputConnection declared", icMethod != null)
        assertTrue(
            "returns InputConnection",
            android.view.inputmethod.InputConnection::class.java.isAssignableFrom(icMethod.returnType),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testShouldAdvertiseImageMimeTypes()
        testMergeMimeTypes()
        testIsAllowedContentUriParts()
        testIsAllowedImageMime()
        testDetectImageFormat()
        testComputeSampleSizeAndScaledDimensions()
        testReadBoundedBytes()
        testJsBuildersEscapeSafely()
        testAgyWebViewContractWithImagePaste()
        println("ImagePasteHelperTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ImagePasteHelperTest().runSuite()
        }
    }
}
