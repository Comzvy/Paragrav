package com.paragrav.ui.webview

import android.annotation.TargetApi
import android.content.ClipData
import android.content.ClipDescription
import android.content.ContentResolver
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.media.ExifInterface
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.text.InputType
import android.util.Base64
import android.util.Log
import android.view.ContentInfo
import android.view.OnReceiveContentListener
import android.view.View
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputConnectionWrapper
import android.view.inputmethod.InputContentInfo
import android.webkit.ValueCallback
import android.webkit.WebView
import android.widget.Toast
import com.paragrav.bridge.AndroidBridge
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.lang.ref.WeakReference
import java.nio.ByteBuffer
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/**
 * Adds image-pasting support for Android WebViews via:
 * 1. API 25+ [EditorInfo.contentMimeTypes] + [InputConnectionWrapper.commitContent] (Gboard Clipboard,
 *    Samsung Keyboard, SwiftKey, etc. IME `commitContent` flow).
 * 2. API 31+ [View.OnReceiveContentListener] (Android 12+ system Clipboard paste/context menu
 *    and Drag-and-Drop URI/image payloads).
 *
 * Image bytes are validated via magic-byte sniffing, transcoded/resized when needed off the main
 * thread (no AndroidX dependencies, minSdk 24 safe), then streamed in base64 chunks into the
 * WebView where `window.__agImagePaste` dispatches a synthetic `ClipboardEvent("paste", { clipboardData })`
 * to Antigravity's Lexical composer or feeds OpenCode's file attachment input.
 */
internal object ImagePasteHelper {

    private const val TAG = "ImagePasteHelper"

    internal val ADVERTISED_MIME_TYPES = arrayOf(
        "image/png",
        "image/jpeg",
        "image/gif",
        "image/webp",
        "image/*",
    )

    /** Hard cap on bytes read from any clipboard/IME stream. */
    internal const val MAX_INPUT_BYTES = 20 * 1024 * 1024

    /** Keep static images under 4 MiB untouched; oversized images are resized/recompressed. */
    internal const val PASSTHROUGH_STATIC_BYTES = 4 * 1024 * 1024

    /** Preserve animated GIFs up to 12 MiB untouched. */
    internal const val MAX_GIF_BYTES = 12 * 1024 * 1024

    /** Final raw byte cap for streaming to JS (12 MiB raw -> 16 MiB base64). */
    internal const val MAX_JS_PAYLOAD_BYTES = 12 * 1024 * 1024

    /** Maximum long edge (px) when resizing oversized screenshots/photos. */
    internal const val MAX_IMAGE_EDGE_PX = 2000

    /** Multiple of 3 so base64 chunks never introduce mid-stream padding (192 KiB -> 256 KiB b64). */
    internal const val CHUNK_RAW_BYTES = 192 * 1024

    private const val READ_BUFFER_BYTES = 16 * 1024
    private const val MAX_CONCURRENT_TRANSFERS_JS = 8
    private const val TRANSFER_TTL_MS_JS = 30_000

    private val nextPasteId = AtomicInteger(0)
    private val workerCounter = AtomicInteger(0)

    @Volatile
    private var mainHandler: Handler? = null

    private fun getMainHandler(): Handler? {
        var h = mainHandler
        if (h == null) {
            val looper = Looper.getMainLooper()
            if (looper != null) {
                h = Handler(looper)
                mainHandler = h
            }
        }
        return h
    }

    private val executor: ThreadPoolExecutor = ThreadPoolExecutor(
        1,
        2,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(8),
        ThreadFactory { r ->
            Thread(r, "AgyImagePaste-${workerCounter.incrementAndGet()}").apply {
                isDaemon = true
            }
        },
    ).apply {
        allowCoreThreadTimeOut(true)
    }

    internal data class DetectedImage(
        val mimeType: String,
        val ext: String,
        val needsTranscode: Boolean,
    )

    internal data class ProcessedImage(
        val bytes: ByteArray,
        val mimeType: String,
        val ext: String,
    )

    internal data class QueueOutcome(
        val accepted: Boolean,
        val errorMessage: String? = null,
    )

    // -------------------------------------------------------------------------
    // Pure-JVM testable helpers
    // -------------------------------------------------------------------------

    internal fun shouldAdvertiseImageMimeTypes(inputType: Int, terminalActive: Boolean): Boolean {
        if (terminalActive) return false
        if (inputType == InputType.TYPE_NULL) return false
        if ((inputType and InputType.TYPE_MASK_CLASS) != InputType.TYPE_CLASS_TEXT) return false
        val variation = inputType and InputType.TYPE_MASK_VARIATION
        return when (variation) {
            InputType.TYPE_TEXT_VARIATION_PASSWORD,
            InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD,
            InputType.TYPE_TEXT_VARIATION_WEB_PASSWORD,
            InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS,
            InputType.TYPE_TEXT_VARIATION_WEB_EMAIL_ADDRESS,
            InputType.TYPE_TEXT_VARIATION_URI,
            -> false
            else -> true
        }
    }

    internal fun mergeMimeTypes(existing: Array<String>?, toAdd: Array<String>): Array<String> {
        val result = ArrayList<String>((existing?.size ?: 0) + toAdd.size)
        val seen = HashSet<String>()
        if (existing != null) {
            for (mime in existing) {
                val trimmed = mime.trim()
                if (trimmed.isEmpty()) continue
                val key = trimmed.lowercase()
                if (seen.add(key)) {
                    result.add(trimmed)
                }
            }
        }
        for (mime in toAdd) {
            val trimmed = mime.trim()
            if (trimmed.isEmpty()) continue
            val key = trimmed.lowercase()
            if (seen.add(key)) {
                result.add(trimmed)
            }
        }
        return result.toTypedArray()
    }

    internal fun isAllowedContentUriParts(
        scheme: String?,
        authority: String?,
        ownFileProviderAuthority: String?,
    ): Boolean {
        if (!"content".equals(scheme, ignoreCase = true)) return false
        if (authority.isNullOrBlank()) return false
        if (!ownFileProviderAuthority.isNullOrBlank() &&
            authority.equals(ownFileProviderAuthority, ignoreCase = true)
        ) {
            return false
        }
        return true
    }

    internal fun normalizeMimeType(mime: String?): String {
        if (mime == null) return ""
        val semi = mime.indexOf(';')
        val base = if (semi >= 0) mime.substring(0, semi) else mime
        return base.trim().lowercase()
    }

    internal fun isAllowedImageMime(mime: String?): Boolean {
        val normalized = normalizeMimeType(mime)
        if (!normalized.startsWith("image/")) return false
        if (normalized == "image/svg+xml" || normalized == "image/svg") return false
        return true
    }

    internal fun selectPreferredImageMime(mimes: List<String>?): String {
        if (mimes.isNullOrEmpty()) return ""
        var wildcardFallback = ""
        var otherFallback = ""
        for (raw in mimes) {
            val m = normalizeMimeType(raw)
            if (m.isEmpty() || m == "*/*") continue
            if (m == "image/*") {
                if (wildcardFallback.isEmpty()) wildcardFallback = m
            } else if (isAllowedImageMime(m)) {
                return m
            } else if (otherFallback.isEmpty()) {
                otherFallback = m
            }
        }
        return if (wildcardFallback.isNotEmpty()) wildcardFallback else otherFallback
    }

    internal fun detectImageFormat(bytes: ByteArray?): DetectedImage? {
        if (bytes == null || bytes.isEmpty()) return null
        // PNG: 89 50 4E 47 0D 0A 1A 0A
        if (bytes.size >= 8 &&
            (bytes[0].toInt() and 0xFF) == 0x89 &&
            (bytes[1].toInt() and 0xFF) == 0x50 &&
            (bytes[2].toInt() and 0xFF) == 0x4E &&
            (bytes[3].toInt() and 0xFF) == 0x47 &&
            (bytes[4].toInt() and 0xFF) == 0x0D &&
            (bytes[5].toInt() and 0xFF) == 0x0A &&
            (bytes[6].toInt() and 0xFF) == 0x1A &&
            (bytes[7].toInt() and 0xFF) == 0x0A
        ) {
            return DetectedImage("image/png", "png", needsTranscode = false)
        }
        // JPEG: FF D8 FF
        if (bytes.size >= 3 &&
            (bytes[0].toInt() and 0xFF) == 0xFF &&
            (bytes[1].toInt() and 0xFF) == 0xD8 &&
            (bytes[2].toInt() and 0xFF) == 0xFF
        ) {
            return DetectedImage("image/jpeg", "jpg", needsTranscode = false)
        }
        // GIF: GIF87a or GIF89a
        if (bytes.size >= 6 &&
            bytes[0] == 'G'.code.toByte() &&
            bytes[1] == 'I'.code.toByte() &&
            bytes[2] == 'F'.code.toByte() &&
            bytes[3] == '8'.code.toByte() &&
            (bytes[4] == '7'.code.toByte() || bytes[4] == '9'.code.toByte()) &&
            bytes[5] == 'a'.code.toByte()
        ) {
            return DetectedImage("image/gif", "gif", needsTranscode = false)
        }
        // WebP: RIFF....WEBP
        if (bytes.size >= 12 &&
            bytes[0] == 'R'.code.toByte() &&
            bytes[1] == 'I'.code.toByte() &&
            bytes[2] == 'F'.code.toByte() &&
            bytes[3] == 'F'.code.toByte() &&
            bytes[8] == 'W'.code.toByte() &&
            bytes[9] == 'E'.code.toByte() &&
            bytes[10] == 'B'.code.toByte() &&
            bytes[11] == 'P'.code.toByte()
        ) {
            return DetectedImage("image/webp", "webp", needsTranscode = false)
        }
        // BMP: BM
        if (bytes.size >= 2 &&
            bytes[0] == 'B'.code.toByte() &&
            bytes[1] == 'M'.code.toByte()
        ) {
            return DetectedImage("image/bmp", "bmp", needsTranscode = true)
        }
        // ISO BMFF image containers: HEIC / HEIF / AVIF (bytes 4..7 == "ftyp")
        if (bytes.size >= 12 &&
            bytes[4] == 'f'.code.toByte() &&
            bytes[5] == 't'.code.toByte() &&
            bytes[6] == 'y'.code.toByte() &&
            bytes[7] == 'p'.code.toByte()
        ) {
            val brand = String(bytes, 8, 4, Charsets.US_ASCII)
            return when (brand) {
                "avif", "avis" -> DetectedImage("image/avif", "avif", needsTranscode = true)
                "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1" ->
                    DetectedImage("image/heic", "heic", needsTranscode = true)
                else -> null
            }
        }
        return null
    }

    internal fun computeSampleSize(srcW: Int, srcH: Int, maxEdge: Int): Int {
        if (srcW <= 0 || srcH <= 0 || maxEdge <= 0) return 1
        val longEdge = maxOf(srcW, srcH)
        var sample = 1
        while (longEdge / (sample * 2) >= maxEdge) {
            sample *= 2
        }
        return sample.coerceAtLeast(1)
    }

    internal fun computeScaledDimensions(srcW: Int, srcH: Int, maxEdge: Int): Pair<Int, Int> {
        if (srcW <= 0 || srcH <= 0 || maxEdge <= 0) return 1 to 1
        val longEdge = maxOf(srcW, srcH)
        if (longEdge <= maxEdge) return srcW to srcH
        val scale = maxEdge.toDouble() / longEdge.toDouble()
        val dstW = (srcW * scale).toInt().coerceIn(1, maxEdge)
        val dstH = (srcH * scale).toInt().coerceIn(1, maxEdge)
        return dstW to dstH
    }

    /** Reads up to [maxBytes] from [input]; returns `null` if stream exceeds [maxBytes]. */
    internal fun readBoundedBytes(input: InputStream, maxBytes: Int): ByteArray? {
        if (maxBytes <= 0) return null
        val out = ByteArrayOutputStream(minOf(maxBytes, 64 * 1024))
        val buf = ByteArray(minOf(READ_BUFFER_BYTES, maxBytes))
        var total = 0
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            if (n == 0) continue
            if (total + n > maxBytes) {
                return null
            }
            out.write(buf, 0, n)
            total += n
        }
        return out.toByteArray()
    }

    // -------------------------------------------------------------------------
    // JS builder helpers
    // -------------------------------------------------------------------------

    internal fun buildBootstrapJs(): String {
        val js = """
            (function(){
              try {
                if (window.__agImagePaste && window.__agImagePaste.__v === 1) return;
                var transfers = Object.create(null);
                var maxTransfers = $MAX_CONCURRENT_TRANSFERS_JS;
                var ttlMs = $TRANSFER_TTL_MS_JS;

                function isTerminalEl(el) {
                  if (!el || typeof el.closest !== 'function') return false;
                  return !!(el.closest('.xterm') || el.closest('.xterm-screen') || el.closest('[data-ag-terminal="1"]'));
                }

                function isVisible(el) {
                  if (!el || !el.isConnected) return false;
                  try {
                    if (el.getClientRects && el.getClientRects().length === 0) return false;
                    var style = window.getComputedStyle(el);
                    if (style && (style.display === 'none' || style.visibility === 'hidden')) return false;
                  } catch (_) {}
                  return true;
                }

                function findComposerTarget() {
                  var ae = document.activeElement;
                  if (isTerminalEl(ae)) return null;
                  if (ae && ae.isContentEditable) return ae;
                  if (ae && typeof ae.closest === 'function') {
                    var ce = ae.closest('[contenteditable="true"]');
                    if (ce && !isTerminalEl(ce)) return ce;
                  }
                  if (!ae || ae === document.body || ae === document.documentElement) {
                    var cands = document.querySelectorAll('[data-testid="chat-composer"] [contenteditable="true"], .surface-composer [contenteditable="true"], [contenteditable="true"][role="textbox"]');
                    for (var i = 0; i < cands.length; i++) {
                      var c = cands[i];
                      if (!isTerminalEl(c) && isVisible(c)) return c;
                    }
                  }
                  return null;
                }

                function pruneTransfers() {
                  var now = Date.now();
                  var keys = Object.keys(transfers);
                  for (var i = 0; i < keys.length; i++) {
                    var k = keys[i];
                    if (transfers[k] && (now - transfers[k].ts) > ttlMs) {
                      delete transfers[k];
                    }
                  }
                  keys = Object.keys(transfers);
                  while (keys.length >= maxTransfers) {
                    var oldestKey = keys[0];
                    var oldestTs = transfers[oldestKey].ts;
                    for (var j = 1; j < keys.length; j++) {
                      var ts = transfers[keys[j]].ts;
                      if (ts < oldestTs) {
                        oldestTs = ts;
                        oldestKey = keys[j];
                      }
                    }
                    delete transfers[oldestKey];
                    keys = Object.keys(transfers);
                  }
                }

                function decodeChunks(chunks) {
                  var total = 0;
                  var decoded = new Array(chunks.length);
                  for (var i = 0; i < chunks.length; i++) {
                    var bin = atob(chunks[i]);
                    var arr = new Uint8Array(bin.length);
                    for (var j = 0; j < bin.length; j++) arr[j] = bin.charCodeAt(j);
                    decoded[i] = arr;
                    total += arr.length;
                  }
                  var out = new Uint8Array(total);
                  var offset = 0;
                  for (var k = 0; k < decoded.length; k++) {
                    out.set(decoded[k], offset);
                    offset += decoded[k].length;
                  }
                  return out;
                }

                window.__agImagePaste = {
                  __v: 1,
                  begin: function(id, mime, filename) {
                    pruneTransfers();
                    transfers[id] = { mime: String(mime || 'image/png'), name: String(filename || 'pasted.png'), chunks: [], ts: Date.now() };
                  },
                  chunk: function(id, b64) {
                    var e = transfers[id];
                    if (!e) return;
                    e.chunks.push(String(b64 || ''));
                  },
                  abort: function(id) {
                    delete transfers[id];
                  },
                  commit: function(id) {
                    var e = transfers[id];
                    if (!e) return false;
                    delete transfers[id];
                    var bytes = decodeChunks(e.chunks);
                    var file = new File([bytes], e.name, { type: e.mime });
                    var dt = new DataTransfer();
                    dt.items.add(file);
                    var target = findComposerTarget();
                    var ae = document.activeElement;
                    if (target) {
                      try { target.focus({ preventScroll: true }); } catch (_) {}
                      var ev = new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true });
                      target.dispatchEvent(ev);
                      if (ev.defaultPrevented) return true;
                    }
                    var inModalOrTerm = ae && typeof ae.closest === 'function' && !!(ae.closest('.oc-modal') || ae.closest('.xterm') || ae.closest('.xterm-screen'));
                    var ocEligible = !ae || ae === document.body || ae === document.documentElement || (ae && ae.id === 'oc-prompt-input');
                    if (!inModalOrTerm && ocEligible) {
                      var ocInput = document.getElementById('oc-attach-input');
                      if (ocInput && ocInput.tagName === 'INPUT' && String(ocInput.type || '').toLowerCase() === 'file') {
                        try {
                          ocInput.files = dt.files;
                          ocInput.dispatchEvent(new Event('change', { bubbles: true }));
                          return true;
                        } catch (_) {}
                      }
                    }
                    return false;
                  }
                };
              } catch (_) {}
            })();
        """.trimIndent()
        return js
    }

    private fun safeJsString(value: String): String =
        AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(value))

    internal fun buildBeginJs(id: String, mime: String, filename: String): String {
        val safeId = safeJsString(id)
        val safeMime = safeJsString(mime)
        val safeName = safeJsString(filename)
        return "window.__agImagePaste&&window.__agImagePaste.begin($safeId,$safeMime,$safeName);"
    }

    internal fun buildChunkJs(id: String, base64Chunk: String): String {
        val safeId = safeJsString(id)
        val safeChunk = safeJsString(base64Chunk)
        // base64 contains only [A-Za-z0-9+/=], safe to slice out of JSON string quotes.
        return "window.__agImagePaste&&window.__agImagePaste.chunk($safeId,$safeChunk);"
    }

    internal fun buildAbortJs(id: String): String {
        val safeId = safeJsString(id)
        return "window.__agImagePaste&&window.__agImagePaste.abort($safeId);"
    }

    internal fun buildCommitJs(id: String): String {
        val safeId = safeJsString(id)
        return "window.__agImagePaste&&window.__agImagePaste.commit($safeId);"
    }

    // -------------------------------------------------------------------------
    // Image normalization & transcoding (off-heap worker)
    // -------------------------------------------------------------------------

    internal class ImageProcessException(val userMessage: String, cause: Throwable? = null) :
        Exception(userMessage, cause)

    internal fun processImageBytes(raw: ByteArray): ProcessedImage {
        val detected = detectImageFormat(raw)
            ?: throw ImageProcessException("Unsupported image format")

        if (detected.ext == "gif") {
            if (raw.size > MAX_GIF_BYTES) {
                throw ImageProcessException("Image is too large to paste")
            }
            return ProcessedImage(raw, detected.mimeType, detected.ext)
        }

        if (!detected.needsTranscode && raw.size <= PASSTHROUGH_STATIC_BYTES) {
            return ProcessedImage(raw, detected.mimeType, detected.ext)
        }

        val decoded = try {
            decodeBitmapOffThread(raw)
        } catch (t: Throwable) {
            if (!detected.needsTranscode && raw.size <= MAX_JS_PAYLOAD_BYTES) {
                return ProcessedImage(raw, detected.mimeType, detected.ext)
            }
            throw ImageProcessException("Unsupported image format", t)
        } ?: run {
            if (!detected.needsTranscode && raw.size <= MAX_JS_PAYLOAD_BYTES) {
                return ProcessedImage(raw, detected.mimeType, detected.ext)
            }
            throw ImageProcessException("Unsupported image format")
        }

        var working = decoded
        try {
            val (targetW, targetH) = computeScaledDimensions(working.width, working.height, MAX_IMAGE_EDGE_PX)
            if (targetW != working.width || targetH != working.height) {
                val scaled = Bitmap.createScaledBitmap(working, targetW, targetH, true)
                if (scaled !== working) {
                    working.recycle()
                    working = scaled
                }
            }

            if (working.hasAlpha()) {
                val pngBytes = compressBitmap(working, Bitmap.CompressFormat.PNG, 100)
                if (pngBytes.size <= PASSTHROUGH_STATIC_BYTES) {
                    return ProcessedImage(pngBytes, "image/png", "png")
                }
            }

            var jpegBytes: ByteArray? = null
            val qualities = intArrayOf(90, 80, 70)
            for (q in qualities) {
                val compressed = compressBitmap(working, Bitmap.CompressFormat.JPEG, q)
                jpegBytes = compressed
                if (compressed.size <= PASSTHROUGH_STATIC_BYTES) {
                    break
                }
            }
            val finalJpeg = jpegBytes
            if (finalJpeg == null || finalJpeg.isEmpty() || finalJpeg.size > MAX_JS_PAYLOAD_BYTES) {
                throw ImageProcessException("Image is too large to paste")
            }
            return ProcessedImage(finalJpeg, "image/jpeg", "jpg")
        } finally {
            if (!working.isRecycled) {
                working.recycle()
            }
        }
    }

    private fun compressBitmap(bitmap: Bitmap, format: Bitmap.CompressFormat, quality: Int): ByteArray {
        val out = ByteArrayOutputStream()
        val ok = bitmap.compress(format, quality, out)
        if (!ok) {
            throw ImageProcessException("Failed to compress image")
        }
        return out.toByteArray()
    }

    private fun decodeBitmapOffThread(raw: ByteArray): Bitmap? {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            try {
                return decodeBitmapApi28(raw)
            } catch (_: Throwable) {
                // Fall through to BitmapFactory + ExifInterface fallback.
            }
        }
        return decodeBitmapLegacy(raw)
    }

    @TargetApi(Build.VERSION_CODES.P)
    private fun decodeBitmapApi28(raw: ByteArray): Bitmap? {
        val source = ImageDecoder.createSource(ByteBuffer.wrap(raw))
        return ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
            decoder.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE)
            val (dstW, dstH) = computeScaledDimensions(info.size.width, info.size.height, MAX_IMAGE_EDGE_PX)
            decoder.setTargetSize(dstW, dstH)
        }
    }

    private fun decodeBitmapLegacy(raw: ByteArray): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(raw, 0, raw.size, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        val sampleSize = computeSampleSize(bounds.outWidth, bounds.outHeight, MAX_IMAGE_EDGE_PX)
        val opts = BitmapFactory.Options().apply {
            inSampleSize = sampleSize
            inPreferredConfig = Bitmap.Config.ARGB_8888
        }
        val bitmap = BitmapFactory.decodeByteArray(raw, 0, raw.size, opts) ?: return null
        val orientation = try {
            ExifInterface(ByteArrayInputStream(raw)).getAttributeInt(
                ExifInterface.TAG_ORIENTATION,
                ExifInterface.ORIENTATION_NORMAL,
            )
        } catch (_: Throwable) {
            ExifInterface.ORIENTATION_NORMAL
        }
        return applyExifOrientation(bitmap, orientation)
    }

    private fun applyExifOrientation(bitmap: Bitmap, orientation: Int): Bitmap {
        if (orientation == ExifInterface.ORIENTATION_NORMAL || orientation == ExifInterface.ORIENTATION_UNDEFINED) {
            return bitmap
        }
        val matrix = Matrix()
        when (orientation) {
            ExifInterface.ORIENTATION_FLIP_HORIZONTAL -> matrix.setScale(-1f, 1f)
            ExifInterface.ORIENTATION_ROTATE_180 -> matrix.setRotate(180f)
            ExifInterface.ORIENTATION_FLIP_VERTICAL -> matrix.setScale(1f, -1f)
            ExifInterface.ORIENTATION_TRANSPOSE -> {
                matrix.setRotate(90f)
                matrix.postScale(-1f, 1f)
            }
            ExifInterface.ORIENTATION_ROTATE_90 -> matrix.setRotate(90f)
            ExifInterface.ORIENTATION_TRANSVERSE -> {
                matrix.setRotate(-90f)
                matrix.postScale(-1f, 1f)
            }
            ExifInterface.ORIENTATION_ROTATE_270 -> matrix.setRotate(-90f)
            else -> return bitmap
        }
        return try {
            val transformed = Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, matrix, true)
            if (transformed !== bitmap) {
                bitmap.recycle()
            }
            transformed
        } catch (_: Throwable) {
            bitmap
        }
    }

    // -------------------------------------------------------------------------
    // API 25+ InputConnection wrapper (IME commitContent — Gboard Clipboard)
    // -------------------------------------------------------------------------

    @TargetApi(Build.VERSION_CODES.N_MR1)
    internal fun wrapInputConnection(
        outAttrs: EditorInfo?,
        baseIc: InputConnection?,
        context: Context,
        webView: WebView,
        bridge: AndroidBridge?,
    ): InputConnection? {
        if (baseIc == null || outAttrs == null) return baseIc
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N_MR1) return baseIc
        val terminalActive = bridge?.isTerminalContextActive() ?: false
        if (!shouldAdvertiseImageMimeTypes(outAttrs.inputType, terminalActive)) {
            return baseIc
        }
        outAttrs.contentMimeTypes = mergeMimeTypes(outAttrs.contentMimeTypes, ADVERTISED_MIME_TYPES)
        val wvRef = WeakReference(webView)
        val bridgeRef = WeakReference(bridge)
        return object : InputConnectionWrapper(baseIc, false) {
            override fun commitContent(
                inputContentInfo: InputContentInfo,
                flags: Int,
                opts: android.os.Bundle?,
            ): Boolean {
                val activeBridge = bridgeRef.get()
                if (activeBridge != null && activeBridge.isTerminalContextActive()) {
                    return super.commitContent(inputContentInfo, flags, opts)
                }
                val uri = inputContentInfo.contentUri
                val ownAuthority = resolveOwnFileProviderAuthority(context)
                if (!isAllowedContentUriParts(uri.scheme, uri.authority, ownAuthority)) {
                    return false
                }
                val desc = inputContentInfo.description
                val descMime = firstDescriptionMime(desc)
                val contentResolver = context.contentResolver
                val resolvedMime = resolveEffectiveMime(descMime, uri, contentResolver)
                if (!isAllowedImageMime(resolvedMime)) {
                    return super.commitContent(inputContentInfo, flags, opts)
                }
                val releasePermission = (flags and InputConnection.INPUT_CONTENT_GRANT_READ_URI_PERMISSION) != 0
                if (releasePermission) {
                    try {
                        inputContentInfo.requestPermission()
                    } catch (_: Throwable) {
                        return false
                    }
                }
                val releaseAction: () -> Unit = {
                    if (releasePermission) {
                        try {
                            inputContentInfo.releasePermission()
                        } catch (_: Throwable) {
                        }
                    }
                }
                val targetWv = wvRef.get()
                if (targetWv == null) {
                    releaseAction()
                    return false
                }
                val outcome = enqueueStream(
                    streamOpener = { contentResolver.openInputStream(uri) },
                    releaseAction = releaseAction,
                    context = context,
                    webView = targetWv,
                    fallbackError = "Unable to read pasted image",
                )
                return outcome.accepted || outcome.errorMessage != null
            }
        }
    }

    // -------------------------------------------------------------------------
    // API 31+ OnReceiveContentListener (Clipboard / Drag-and-Drop)
    // -------------------------------------------------------------------------

    @TargetApi(Build.VERSION_CODES.S)
    internal fun installReceiveContentListener(webView: WebView, bridge: AndroidBridge?) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return
        val wvRef = WeakReference(webView)
        val bridgeRef = WeakReference(bridge)
        val context = webView.context
        webView.setOnReceiveContentListener(
            ADVERTISED_MIME_TYPES,
            object : OnReceiveContentListener {
                override fun onReceiveContent(view: View, payload: ContentInfo): ContentInfo? {
                    val activeBridge = bridgeRef.get()
                    if (activeBridge != null && activeBridge.isTerminalContextActive()) {
                        return payload
                    }
                    val clip = payload.clip
                    if (clip.itemCount <= 0) {
                        return payload
                    }
                    val ownAuthority = resolveOwnFileProviderAuthority(context)
                    val contentResolver = context.contentResolver
                    val descMime = firstDescriptionMime(clip.description)
                    val acceptedStreams = ArrayList<InputStream>(2)
                    val remainingItems = ArrayList<ClipData.Item>(clip.itemCount)
                    var errorCount = 0
                    for (i in 0 until clip.itemCount) {
                        val item = clip.getItemAt(i)
                        val uri = item.uri
                        if (uri == null || !isAllowedContentUriParts(uri.scheme, uri.authority, ownAuthority)) {
                            remainingItems.add(item)
                            continue
                        }
                        val mime = resolveEffectiveMime(descMime, uri, contentResolver)
                        if (!isAllowedImageMime(mime)) {
                            remainingItems.add(item)
                            continue
                        }
                        // Open stream while transient SOURCE_DRAG_AND_DROP URI grants are valid;
                        // reading bytes happens strictly off the main thread.
                        val stream = try {
                            contentResolver.openInputStream(uri)
                        } catch (_: Throwable) {
                            null
                        }
                        if (stream == null) {
                            errorCount++
                        } else {
                            acceptedStreams.add(stream)
                        }
                    }
                    if (errorCount > 0) {
                        postToast(context, "Unable to read pasted image")
                    }
                    if (acceptedStreams.isEmpty() && errorCount == 0) {
                        return payload
                    }
                    val targetWv = wvRef.get()
                    if (targetWv == null) {
                        closeAllQuietly(acceptedStreams)
                    } else {
                        for (stream in acceptedStreams) {
                            enqueueStream(
                                streamOpener = { stream },
                                releaseAction = null,
                                context = context,
                                webView = targetWv,
                                fallbackError = "Unable to paste image here",
                                onRejected = { closeQuietly(stream) },
                            )
                        }
                    }
                    if (remainingItems.isEmpty()) {
                        return null
                    }
                    val remainingClip = ClipData(clip.description, remainingItems[0])
                    for (i in 1 until remainingItems.size) {
                        remainingClip.addItem(remainingItems[i])
                    }
                    return ContentInfo.Builder(remainingClip, payload.source)
                        .setFlags(payload.flags)
                        .setLinkUri(payload.linkUri)
                        .setExtras(payload.extras)
                        .build()
                }
            },
        )
    }

    internal fun installIfSupported(webView: WebView, bridge: AndroidBridge?) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            installReceiveContentListener(webView, bridge)
        }
    }

    // -------------------------------------------------------------------------
    // Stream enqueue & chunked JS delivery
    // -------------------------------------------------------------------------

    private fun enqueueStream(
        streamOpener: () -> InputStream?,
        releaseAction: (() -> Unit)?,
        context: Context,
        webView: WebView,
        fallbackError: String,
        onRejected: (() -> Unit)? = null,
    ): QueueOutcome {
        val wvRef = WeakReference(webView)
        val appCtx = context.applicationContext ?: context
        val task = Runnable {
            var stream: InputStream? = null
            var released = false
            fun releaseOnce() {
                if (!released) {
                    released = true
                    releaseAction?.invoke()
                }
            }
            try {
                stream = try {
                    streamOpener()
                } catch (_: Throwable) {
                    null
                }
                if (stream == null) {
                    postToast(appCtx, "Unable to read pasted image")
                    return@Runnable
                }
                val raw = try {
                    readBoundedBytes(stream!!, MAX_INPUT_BYTES)
                } catch (_: Throwable) {
                    null
                }
                if (raw == null) {
                    postToast(appCtx, "Image is too large to paste")
                    return@Runnable
                }
                val processed = try {
                    processImageBytes(raw)
                } catch (e: ImageProcessException) {
                    postToast(appCtx, e.userMessage)
                    return@Runnable
                } catch (_: Throwable) {
                    postToast(appCtx, fallbackError)
                    return@Runnable
                }
                val targetWv = wvRef.get()
                if (targetWv == null) {
                    return@Runnable
                }
                dispatchProcessedImage(targetWv, appCtx, processed)
            } finally {
                if (stream != null) {
                    try {
                        stream.close()
                    } catch (_: Throwable) {
                    }
                }
                releaseOnce()
            }
        }
        return try {
            executor.execute(task)
            QueueOutcome(accepted = true)
        } catch (_: RejectedExecutionException) {
            releaseAction?.invoke()
            onRejected?.invoke()
            postToast(appCtx, "Too many images pasting, please wait")
            QueueOutcome(accepted = false, errorMessage = "Too many images pasting, please wait")
        }
    }

    private fun dispatchProcessedImage(
        webView: WebView,
        appCtx: Context,
        processed: ProcessedImage,
    ) {
        val wvRef = WeakReference(webView)
        val seq = nextPasteId.incrementAndGet()
        val id = "p$seq"
        val filename = "pasted-$seq.${processed.ext}"
        val bytes = processed.bytes

        getMainHandler()?.post {
            val wv = wvRef.get() ?: return@post
            try {
                wv.evaluateJavascript(buildBootstrapJs() + buildBeginJs(id, processed.mimeType, filename), null)
                var offset = 0
                while (offset < bytes.size) {
                    val end = minOf(offset + CHUNK_RAW_BYTES, bytes.size)
                    val b64 = Base64.encodeToString(bytes, offset, end - offset, Base64.NO_WRAP)
                    wv.evaluateJavascript(buildChunkJs(id, b64), null)
                    offset = end
                }
                wv.evaluateJavascript(
                    buildCommitJs(id),
                    ValueCallback<String> { result ->
                        if (result == "false") {
                            postToast(appCtx, "Unable to paste image here")
                        }
                    },
                )
            } catch (_: Throwable) {
                try {
                    wv.evaluateJavascript(buildAbortJs(id), null)
                } catch (_: Throwable) {
                }
            }
        }
    }

    // -------------------------------------------------------------------------
    // MIME / URI / Toast helpers
    // -------------------------------------------------------------------------

    private fun resolveOwnFileProviderAuthority(context: Context): String {
        val pkg = context.packageName
        return if (pkg.isNullOrBlank()) "" else "$pkg.fileprovider"
    }

    private fun firstDescriptionMime(desc: ClipDescription?): String {
        if (desc == null || desc.mimeTypeCount <= 0) return ""
        val mimes = ArrayList<String>(desc.mimeTypeCount)
        for (i in 0 until desc.mimeTypeCount) {
            val m = desc.getMimeType(i)
            if (m != null) mimes.add(m)
        }
        return selectPreferredImageMime(mimes)
    }

    private fun resolveEffectiveMime(
        descMime: String,
        uri: Uri,
        contentResolver: ContentResolver,
    ): String {
        val normalizedDesc = normalizeMimeType(descMime)
        if (normalizedDesc.isNotEmpty() && normalizedDesc != "image/*") {
            return normalizedDesc
        }
        val resolved = try {
            normalizeMimeType(contentResolver.getType(uri))
        } catch (_: Throwable) {
            ""
        }
        if (resolved.isNotEmpty() && resolved != "image/*") {
            return resolved
        }
        return normalizedDesc
    }

    private fun closeQuietly(stream: InputStream) {
        try {
            stream.close()
        } catch (_: Throwable) {
        }
    }

    private fun closeAllQuietly(streams: List<InputStream>) {
        for (s in streams) {
            closeQuietly(s)
        }
    }

    private fun postToast(context: Context, message: String) {
        val appCtx = context.applicationContext ?: context
        val r = Runnable {
            try {
                Toast.makeText(appCtx, message, Toast.LENGTH_SHORT).show()
            } catch (e: Throwable) {
                Log.w(TAG, "Unable to show toast: ${e.message}")
            }
        }
        if (Looper.myLooper() === Looper.getMainLooper()) {
            r.run()
        } else {
            getMainHandler()?.post(r)
        }
    }
}
