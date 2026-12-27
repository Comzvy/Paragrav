package com.paragrav.ui.download

import android.Manifest
import android.annotation.TargetApi
import android.app.Activity
import android.app.DownloadManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.util.Base64
import android.util.Log
import android.webkit.CookieManager
import android.webkit.URLUtil
import android.webkit.WebView
import android.widget.Toast
import com.paragrav.bridge.AndroidBridge
import com.paragrav.core.CoreRuntimeState
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.ui.MainActivity
import com.paragrav.util.MainThreadPost
import com.paragrav.util.PathSafety
import com.paragrav.util.SensitiveDataRedactor
import com.paragrav.util.TrustedCoreOrigin
import com.paragrav.util.UriDispatcher
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.util.ArrayDeque
import java.util.ArrayList
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Handles file downloads initiated from the WebView with explicit runtime storage permission checks.
 */
object FileDownloader {

    private const val TAG = "FileDownloader"
    private const val MAX_BLOB_BYTES = 64 * 1024 * 1024
    internal const val MAX_DIRECT_DOWNLOAD_BYTES = 512L * 1024L * 1024L
    private const val MAX_DIRECT_REDIRECTS = 5
    const val REQUEST_STORAGE_DOWNLOAD = 2001

    class DownloadTask(
        @JvmField val url: String?,
        @JvmField val userAgent: String?,
        @JvmField val contentDisposition: String?,
        @JvmField val mimeType: String?,
        @JvmField val contentLength: Long,
        @JvmField val base64Data: String?, // set if blob download
    )

    // Holds only download metadata (never Activity/WebView refs) while awaiting runtime permission.
    private val PENDING_TASKS = ArrayDeque<DownloadTask>()
    private val awaitingAllFilesAccess = AtomicBoolean(false)

    private val workerSeq = AtomicInteger(1)

    /** Bounded shared daemon pool replacing ad-hoc per-download Thread spawns. */
    private val downloadExecutor: ExecutorService = ThreadPoolExecutor(
        4,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        ThreadFactory { r ->
            Thread(r, "AgyFileDownloader-${workerSeq.getAndIncrement()}").apply {
                isDaemon = true
            }
        },
        ThreadPoolExecutor.AbortPolicy(),
    ).apply { allowCoreThreadTimeOut(true) }

    @JvmStatic
    internal fun isStoragePermissionGrantedForSdk(
        sdkInt: Int,
        isExternalStorageManager: Boolean,
        hasWriteExternalStorage: Boolean,
    ): Boolean {
        if (sdkInt >= Build.VERSION_CODES.R) {
            return isExternalStorageManager
        }
        if (sdkInt >= Build.VERSION_CODES.M) {
            return hasWriteExternalStorage
        }
        return true
    }

    @JvmStatic
    internal fun isPermissionResultGranted(grantResults: IntArray?): Boolean =
        grantResults != null && grantResults.isNotEmpty() &&
            grantResults[0] == PackageManager.PERMISSION_GRANTED

    @JvmStatic
    internal fun enqueuePendingTask(task: DownloadTask?) {
        if (task == null) {
            return
        }
        synchronized(PENDING_TASKS) {
            PENDING_TASKS.addLast(task)
        }
    }

    @JvmStatic
    internal fun drainPendingTasks(): List<DownloadTask> {
        synchronized(PENDING_TASKS) {
            if (PENDING_TASKS.isEmpty()) {
                return ArrayList()
            }
            val drained = ArrayList(PENDING_TASKS)
            PENDING_TASKS.clear()
            return drained
        }
    }

    @JvmStatic
    internal fun clearPendingTasks() {
        synchronized(PENDING_TASKS) {
            PENDING_TASKS.clear()
        }
    }

    @JvmStatic
    internal fun pendingTaskCount(): Int {
        synchronized(PENDING_TASKS) {
            return PENDING_TASKS.size
        }
    }

    @JvmStatic
    fun hasStoragePermission(context: Context?): Boolean {
        if (context == null) {
            return false
        }
        val sdkInt = Build.VERSION.SDK_INT
        if (sdkInt >= Build.VERSION_CODES.R) {
            var manager = false
            try {
                manager = Api30.isExternalStorageManager()
            } catch (_: Throwable) {
            }
            return isStoragePermissionGrantedForSdk(sdkInt, manager, false)
        }
        if (sdkInt >= Build.VERSION_CODES.M) {
            val hasWrite = context.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) ==
                PackageManager.PERMISSION_GRANTED
            return isStoragePermissionGrantedForSdk(sdkInt, false, hasWrite)
        }
        return isStoragePermissionGrantedForSdk(sdkInt, false, false)
    }

    @JvmStatic
    fun requestStoragePermission(activity: Activity?, task: DownloadTask?) {
        if (activity == null || task == null || activity.isFinishing || activity.isDestroyed) {
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            if (hasStoragePermission(activity)) {
                executeTask(activity, null, task)
                return
            }
            enqueuePendingTask(task)
            awaitingAllFilesAccess.set(true)
            Toast.makeText(
                activity,
                com.paragrav.ui.NativeCopy.text(activity, "storage_download_blocked"),
                Toast.LENGTH_SHORT,
            ).show()
            if (activity is MainActivity) {
                activity.promptStorageAccessForDownload()
            } else {
                try {
                    MainActivity.suppressNextLauncherIconSwitch()
                    val intent = Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION)
                    intent.data = Uri.parse("package:${activity.packageName}")
                    activity.startActivity(intent)
                } catch (_: Exception) {
                    try {
                        MainActivity.suppressNextLauncherIconSwitch()
                        activity.startActivity(Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION))
                    } catch (_: Exception) {
                        awaitingAllFilesAccess.set(false)
                        clearPendingTasks()
                    }
                }
            }
        } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            enqueuePendingTask(task)
            Toast.makeText(
                activity,
                com.paragrav.ui.NativeCopy.text(activity, "storage_download_blocked"),
                Toast.LENGTH_SHORT,
            ).show()
            if (activity is MainActivity) {
                activity.promptStorageAccessForDownload()
                return
            }
            MainActivity.suppressNextLauncherIconSwitch()
            activity.requestPermissions(
                arrayOf(
                    Manifest.permission.WRITE_EXTERNAL_STORAGE,
                    Manifest.permission.READ_EXTERNAL_STORAGE,
                ),
                REQUEST_STORAGE_DOWNLOAD,
            )
        } else {
            executeTask(activity, null, task)
        }
    }

    @JvmStatic
    fun onHostResumed(activity: Activity?, webView: WebView?) {
        if (activity == null || activity.isFinishing || activity.isDestroyed) {
            return
        }
        if (!awaitingAllFilesAccess.compareAndSet(true, false)) {
            return
        }
        if (hasStoragePermission(activity)) {
            val tasks = drainPendingTasks()
            for (task in tasks) {
                executeTask(activity, webView, task)
            }
        } else {
            clearPendingTasks()
            Toast.makeText(
                activity,
                com.paragrav.ui.NativeCopy.text(activity, "storage_download_denied"),
                Toast.LENGTH_LONG,
            ).show()
        }
    }

    @JvmStatic
    fun onPermissionResult(
        activity: Activity?,
        webView: WebView?,
        requestCode: Int,
        grantResults: IntArray?,
    ) {
        if (requestCode != REQUEST_STORAGE_DOWNLOAD) {
            return
        }
        if (isPermissionResultGranted(grantResults)) {
            val tasks = drainPendingTasks()
            for (task in tasks) {
                executeTask(activity, webView, task)
            }
        } else {
            clearPendingTasks()
            if (activity != null) {
                Toast.makeText(
                    activity,
                    com.paragrav.ui.NativeCopy.text(activity, "storage_download_denied"),
                    Toast.LENGTH_LONG,
                ).show()
            }
        }
    }

    @JvmStatic
    fun handleDownload(
        activity: Activity?,
        webView: WebView?,
        url: String?,
        userAgent: String?,
        contentDisposition: String?,
        mimeType: String?,
        contentLength: Long,
    ) {
        val task = DownloadTask(url, userAgent, contentDisposition, mimeType, contentLength, null)
        if (!hasStoragePermission(activity)) {
            requestStoragePermission(activity, task)
        } else {
            executeTask(activity, webView, task)
        }
    }

    @JvmStatic
    fun handleBlobData(
        activity: Activity?,
        base64Data: String?,
        filename: String?,
        mimeType: String?,
    ) {
        val task = DownloadTask(null, null, filename, mimeType, 0L, base64Data)
        if (!hasStoragePermission(activity)) {
            requestStoragePermission(activity, task)
        } else {
            executeTask(activity, null, task)
        }
    }

    private fun executeTask(activity: Activity?, webView: WebView?, task: DownloadTask?) {
        if (task == null || activity == null || activity.isFinishing || activity.isDestroyed) {
            return
        }

        // Case 1: Base64 blob data
        if (task.base64Data != null) {
            saveBase64ToDownloads(activity, task.base64Data, task.contentDisposition, task.mimeType)
            return
        }

        val rawUrl = task.url?.trim()
        if (rawUrl.isNullOrEmpty()) {
            return
        }

        // Case 2a: base64 data: URL -> decode directly off main thread without bouncing through WebView JS
        if (rawUrl.startsWith("data:", ignoreCase = true)) {
            val comma = rawUrl.indexOf(',')
            val header = if (comma > 0) rawUrl.substring(5, comma) else ""
            if (comma > 0 && header.contains(";base64", ignoreCase = true)) {
                val inferredMime = header.substringBefore(';').trim().ifEmpty { task.mimeType }
                val safeName = URLUtil.guessFileName("data:download", task.contentDisposition, inferredMime)
                saveBase64ToDownloads(activity, rawUrl, safeName, inferredMime)
                return
            }
        }

        // Case 2b: blob: or non-base64 data: URL -> extract data via JS in WebView
        if (rawUrl.startsWith("blob:") || rawUrl.startsWith("data:")) {
            if (webView != null) {
                val safeName = URLUtil.guessFileName(rawUrl, task.contentDisposition, task.mimeType)
                extractBlobViaJs(webView, rawUrl, safeName, task.mimeType)
            } else {
                Toast.makeText(
                    activity,
                    "Cannot download blob without active WebView",
                    Toast.LENGTH_SHORT,
                ).show()
            }
            return
        }

        // Case 3: exact HTTPS core origin -> direct download to avoid DownloadManager
        // TLS errors. Other loopback ports are not treated as trusted core endpoints.
        val uri = Uri.parse(rawUrl)
        val scheme = uri.scheme
        if (!("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true)) ||
            uri.host.isNullOrEmpty() ||
            uri.userInfo != null
        ) {
            Log.w(TAG, "refusing non-web or credential-bearing download URL")
            Toast.makeText(activity, "Invalid download URL", Toast.LENGTH_SHORT).show()
            return
        }
        val activePort = CoreRuntimeState.httpsPort.takeIf { it > 0 } ?: RuntimeConfig.httpsPort(activity)
        if (TrustedCoreOrigin.matches(uri, activePort)) {
            downloadDirect(activity, rawUrl, task.contentDisposition, task.mimeType)
            return
        }

        // Case 4: Standard HTTP / HTTPS -> enqueue in system DownloadManager
        try {
            val request = DownloadManager.Request(uri)
            if (!task.mimeType.isNullOrEmpty()) {
                request.setMimeType(task.mimeType)
            }
            var fileName = safeFileName(
                URLUtil.guessFileName(rawUrl, task.contentDisposition, task.mimeType),
            )
            if (fileName.isEmpty()) {
                fileName = "download_${System.currentTimeMillis()}"
            }
            request.setTitle(fileName)
            request.setDescription("Downloading file")
            @Suppress("DEPRECATION")
            request.allowScanningByMediaScanner()
            request.setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
            request.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, fileName)

            if (!task.userAgent.isNullOrEmpty()) {
                request.addRequestHeader("User-Agent", task.userAgent)
            }
            val cookies = CookieManager.getInstance().getCookie(rawUrl)
            if (!cookies.isNullOrEmpty()) {
                request.addRequestHeader("Cookie", cookies)
            }

            val dm = activity.getSystemService(Context.DOWNLOAD_SERVICE) as? DownloadManager
            if (dm != null) {
                dm.enqueue(request)
                Toast.makeText(activity, "Downloading: $fileName", Toast.LENGTH_SHORT).show()
                Log.i(TAG, "Download enqueued: $fileName url=${SensitiveDataRedactor.safeUrl(rawUrl)}")
            }
        } catch (e: Exception) {
            Log.w(TAG, "DownloadManager failed, falling back to direct download: ${e.message}")
            downloadDirect(activity, rawUrl, task.contentDisposition, task.mimeType)
        }
    }

    private fun extractBlobViaJs(
        webView: WebView,
        blobUrl: String?,
        filename: String?,
        mimeType: String?,
    ) {
        val js = "(function(blobUrl, filename, mimeType) {" +
            "  try {" +
            "    var xhr = new XMLHttpRequest();" +
            "    xhr.open('GET', blobUrl, true);" +
            "    xhr.responseType = 'blob';" +
            "    xhr.onload = function() {" +
            "      if (xhr.status === 200 || xhr.status === 0) {" +
            "        var reader = new FileReader();" +
            "        reader.onloadend = function() {" +
            "          if (window.Android && window.Android.saveBlob && window.__AG_NATIVE_BRIDGE_TOKEN__) {" +
            "            window.Android.saveBlob(window.__AG_NATIVE_BRIDGE_TOKEN__, reader.result, filename, mimeType);" +
            "          }" +
            "        };" +
            "        reader.readAsDataURL(xhr.response);" +
            "      }" +
            "    };" +
            "    xhr.send();" +
            "  } catch(e) {" +
            "    console.error('Failed to extract blob', e);" +
            "  }" +
            "})(" + AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(blobUrl ?: "")) + "," +
            AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(filename ?: "")) + "," +
            AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(mimeType ?: "")) + ");"
        webView.evaluateJavascript(js, null)
    }

    @JvmStatic
    fun saveBase64ToDownloads(
        context: Context,
        dataUrlOrBase64: String,
        filename: String?,
        mimeType: String?,
    ) {
        val appContext = context.applicationContext ?: context
        try {
            downloadExecutor.execute {
                var targetFile: File? = null
                var completed = false
                try {
                    var base64 = dataUrlOrBase64
                    val comma = base64.indexOf(',')
                    if (comma >= 0) {
                        base64 = base64.substring(comma + 1)
                    }
                    val estimatedBytes = (base64.length.toLong() * 3L) / 4L
                    if (estimatedBytes > MAX_BLOB_BYTES) {
                        throw IOException("blob exceeds the 64 MiB download limit")
                    }
                    val bytes = Base64.decode(base64, Base64.DEFAULT)

                    @Suppress("DEPRECATION")
                    val downloadsDir =
                        Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
                    if (!downloadsDir.exists() && !downloadsDir.mkdirs() && !downloadsDir.isDirectory) {
                        throw IOException("cannot create Downloads directory")
                    }

                    var name = safeFileName(filename)
                    if (name.isEmpty()) {
                        name = "download_${System.currentTimeMillis()}"
                    }
                    val target = getSafeUniqueFile(downloadsDir, name)
                    targetFile = target

                    FileOutputStream(target).use { fos ->
                        fos.write(bytes)
                        fos.flush()
                    }
                    completed = true

                    MediaScannerConnection.scanFile(
                        appContext,
                        arrayOf(target.absolutePath),
                        null,
                        null,
                    )

                    notifyDownloadSaved(appContext, target, mimeType)
                    Log.i(TAG, "Blob saved to: ${target.absolutePath}")
                } catch (e: Exception) {
                    if (!completed) {
                        try {
                            targetFile?.delete()
                        } catch (_: Throwable) {
                        }
                    }
                    Log.e(TAG, "Failed to save blob", e)
                    MainThreadPost.post {
                        Toast.makeText(
                            appContext,
                            "Failed to save file: ${e.message}",
                            Toast.LENGTH_SHORT,
                        ).show()
                    }
                }
            }
        } catch (_: Exception) {
            MainThreadPost.post {
                Toast.makeText(appContext, "Download queue busy, please retry", Toast.LENGTH_SHORT).show()
            }
        }
    }

    private fun downloadDirect(
        activity: Activity,
        fileUrl: String,
        contentDisposition: String?,
        mimeType: String?,
    ) {
        val appContext = activity.applicationContext ?: activity
        val cookies = try {
            CookieManager.getInstance().getCookie(fileUrl)
        } catch (_: Throwable) {
            null
        }
        try {
            downloadExecutor.execute {
                var conn: HttpURLConnection? = null
                var targetFile: File? = null
                var completed = false
                try {
                    var currentUrl = URL(fileUrl)
                    val initialOrigin = originKey(currentUrl)
                    var redirectCount = 0
                    while (true) {
                        val scheme = currentUrl.protocol.lowercase(Locale.US)
                        if (scheme != "http" && scheme != "https") {
                            throw IOException("Unsupported download redirect scheme: $scheme")
                        }
                        conn?.disconnect()
                        conn = (currentUrl.openConnection() as HttpURLConnection).apply {
                            instanceFollowRedirects = false
                            connectTimeout = 15000
                            readTimeout = 30000
                            setRequestProperty("User-Agent", "Mozilla/5.0 Paragrav")
                            if (!cookies.isNullOrEmpty() && originKey(currentUrl) == initialOrigin) {
                                setRequestProperty("Cookie", cookies)
                            }
                        }
                        conn.connect()
                        val code = conn.responseCode
                        if (code == HttpURLConnection.HTTP_MOVED_PERM ||
                            code == HttpURLConnection.HTTP_MOVED_TEMP ||
                            code == HttpURLConnection.HTTP_SEE_OTHER ||
                            code == 307 ||
                            code == 308
                        ) {
                            val location = conn.getHeaderField("Location")?.trim()
                            if (location.isNullOrEmpty() || redirectCount >= MAX_DIRECT_REDIRECTS) {
                                throw IOException("Too many or invalid redirects (HTTP $code)")
                            }
                            redirectCount++
                            currentUrl = URL(currentUrl, location)
                            continue
                        }
                        if (code >= 400) {
                            throw RuntimeException("HTTP $code")
                        }
                        break
                    }

                    val advertisedLen = conn.contentLengthLong
                    if (advertisedLen > MAX_DIRECT_DOWNLOAD_BYTES) {
                        throw IOException("Download exceeds maximum allowed size (${MAX_DIRECT_DOWNLOAD_BYTES / (1024 * 1024)} MB)")
                    }

                    var disp = conn.getHeaderField("Content-Disposition")
                    if (disp.isNullOrEmpty()) {
                        disp = contentDisposition
                    }
                    var type = conn.contentType
                    if (type.isNullOrEmpty()) {
                        type = mimeType
                    }

                    var fileName = safeFileName(URLUtil.guessFileName(currentUrl.toString(), disp, type))
                    if (fileName.isEmpty()) {
                        fileName = "download_${System.currentTimeMillis()}"
                    }
                    @Suppress("DEPRECATION")
                    val downloadsDir =
                        Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
                    if (!downloadsDir.exists() && !downloadsDir.mkdirs() && !downloadsDir.isDirectory) {
                        throw IOException("cannot create Downloads directory")
                    }

                    val target = getSafeUniqueFile(downloadsDir, fileName)
                    targetFile = target

                    conn.inputStream.use { input ->
                        FileOutputStream(target).use { out ->
                            val buffer = ByteArray(8192)
                            var totalRead = 0L
                            while (true) {
                                val read = input.read(buffer)
                                if (read == -1) break
                                totalRead += read
                                if (totalRead > MAX_DIRECT_DOWNLOAD_BYTES) {
                                    throw IOException("Download exceeds maximum allowed size (${MAX_DIRECT_DOWNLOAD_BYTES / (1024 * 1024)} MB)")
                                }
                                out.write(buffer, 0, read)
                            }
                            out.flush()
                        }
                    }
                    completed = true

                    MediaScannerConnection.scanFile(
                        appContext,
                        arrayOf(target.absolutePath),
                        null,
                        null,
                    )

                    notifyDownloadSaved(appContext, target, type)
                    Log.i(TAG, "Direct download saved: ${target.name}")
                } catch (e: Exception) {
                    if (!completed) {
                        try {
                            targetFile?.delete()
                        } catch (_: Throwable) {
                        }
                    }
                    val safeMsg = SensitiveDataRedactor.redactLine(e.message ?: e.javaClass.simpleName)
                    Log.e(TAG, "Direct download failed: $safeMsg")
                    MainThreadPost.post {
                        Toast.makeText(
                            appContext,
                            "Download failed: $safeMsg",
                            Toast.LENGTH_SHORT,
                        ).show()
                    }
                } finally {
                    conn?.disconnect()
                }
            }
        } catch (_: Exception) {
            MainThreadPost.post {
                Toast.makeText(appContext, "Download queue busy, please retry", Toast.LENGTH_SHORT).show()
            }
        }
    }

    /**
     * Never auto-open downloaded Android package archives (`.apk`, `.apks`,
     * `.xapk`, or `application/vnd.android.package-archive`) immediately after
     * download so web content cannot trigger an unsolicited package installer prompt.
     */
    @JvmStatic
    internal fun shouldAutoOpenDownloadedFile(savedFile: File?, mimeType: String?): Boolean {
        if (savedFile == null) {
            return false
        }
        val name = savedFile.name
        if (name != null) {
            val lower = name.trim().lowercase(Locale.US)
            if (lower.endsWith(".apk") || lower.endsWith(".apks") || lower.endsWith(".xapk")) {
                return false
            }
        }
        if (mimeType != null) {
            var lowerMime = mimeType.trim().lowercase(Locale.US)
            val semi = lowerMime.indexOf(';')
            if (semi >= 0) {
                lowerMime = lowerMime.substring(0, semi).trim()
            }
            if ("application/vnd.android.package-archive" == lowerMime) {
                return false
            }
        }
        return true
    }

    private fun notifyDownloadSaved(context: Context, savedFile: File, mimeType: String?) {
        val autoOpen = shouldAutoOpenDownloadedFile(savedFile, mimeType)
        MainThreadPost.post {
            if (autoOpen) {
                Toast.makeText(context, "Saved to Downloads: ${savedFile.name}", Toast.LENGTH_LONG).show()
                UriDispatcher.openFile(context, savedFile)
            } else {
                Toast.makeText(
                    context,
                    "APK saved to Downloads: ${savedFile.name} (open manually to install)",
                    Toast.LENGTH_LONG,
                ).show()
            }
        }
    }

    private fun safeFileName(filename: String?): String {
        if (filename == null) {
            return ""
        }
        var name = filename.trim().replace('\\', '/')
        val slash = name.lastIndexOf('/')
        if (slash >= 0) {
            name = name.substring(slash + 1)
        }
        val clean = StringBuilder(minOf(name.length, 180))
        var i = 0
        while (i < name.length && clean.length < 180) {
            val ch = name[i]
            if (ch.code < 0x20 || ch.code == 0x7f) {
                clean.append('_')
            } else if (ch != '/' && ch != '\\') {
                clean.append(ch)
            }
            i++
        }
        name = clean.toString().trim()
        return if ("." == name || ".." == name) "" else name
    }

    private fun originKey(url: URL): String {
        val scheme = url.protocol.lowercase(Locale.US)
        val host = (url.host ?: "").lowercase(Locale.US)
        val port = if (url.port != -1) url.port else url.defaultPort
        return "$scheme://$host:$port"
    }

    @Throws(IOException::class)
    internal fun getSafeUniqueFile(downloadsDir: File, requestedName: String): File {
        val root = downloadsDir.canonicalFile
        val name = safeFileName(requestedName)
        if (name.isEmpty()) {
            throw IOException("invalid download filename")
        }
        val target = File(root, name).canonicalFile
        if (target == root || !PathSafety.isInside(root, target)) {
            throw IOException("download path escaped Downloads directory")
        }
        val unique = allocateUniqueFile(target)
        if (unique == root || !PathSafety.isInside(root, unique)) {
            unique.delete()
            throw IOException("download path escaped Downloads directory")
        }
        return unique
    }

    @Throws(IOException::class)
    private fun allocateUniqueFile(initial: File): File {
        if (initial.createNewFile()) {
            return initial
        }
        val parent = initial.parentFile
        val name = initial.name
        var base = name
        var ext = ""
        val dot = name.lastIndexOf('.')
        if (dot > 0) {
            base = name.substring(0, dot)
            ext = name.substring(dot)
        }
        for (count in 1..10_000) {
            val candidate = File(parent, "$base ($count)$ext")
            if (candidate.createNewFile()) {
                return candidate
            }
        }
        throw IOException("too many duplicate filenames for $name")
    }

    @TargetApi(Build.VERSION_CODES.R)
    private object Api30 {
        fun isExternalStorageManager(): Boolean = Environment.isExternalStorageManager()
    }
}
