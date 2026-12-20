package com.paragrav.util

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.util.Log
import android.widget.Toast
import java.io.File
import java.util.Locale

/**
 * Universal dispatcher for opening web links, documents, local files, and folders.
 */
object UriDispatcher {

    private const val TAG = "UriDispatcher"

    @JvmStatic
    fun open(context: Context?, uriOrPath: String?): Boolean {
        if (context == null || uriOrPath == null) {
            return false
        }
        val trimmed = uriOrPath.trim()
        if (trimmed.isEmpty()) {
            return false
        }

        // 1. Web links: http://, https:// (case-insensitive scheme check)
        val lowerTrimmed = trimmed.lowercase(Locale.US)
        if (lowerTrimmed.startsWith("http://") || lowerTrimmed.startsWith("https://")) {
            // Never open internal Google API endpoints
            if (lowerTrimmed.contains("googleapis.com/oauth2/v2/userinfo") ||
                lowerTrimmed.contains("googleapis.com/auth") ||
                lowerTrimmed.contains("daily-cloudcode-pa.googleapis.com")
            ) {
                return false
            }
            return try {
                val intent = Intent(Intent.ACTION_VIEW, Uri.parse(trimmed))
                intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                intent.putExtra("android.support.customtabs.extra.TITLE_VISIBILITY", 1)
                context.startActivity(intent)
                true
            } catch (e: Exception) {
                Log.w(TAG, "Cannot open web uri: ${SensitiveDataRedactor.safeUrl(trimmed)}", e)
                false
            }
        }

        // 2. Local files & directories: file:// or /storage/...
        var targetFile: File? = null
        if (lowerTrimmed.startsWith("file://")) {
            try {
                val parsedPath = Uri.parse(trimmed).path
                if (parsedPath != null) {
                    targetFile = File(parsedPath)
                }
            } catch (_: Exception) {
            }
            if (targetFile == null) {
                return false
            }
        } else if (trimmed.startsWith("/")) {
            targetFile = File(trimmed)
        }

        if (targetFile != null) {
            if (targetFile.isDirectory) {
                return openDirectory(context, targetFile)
            } else if (targetFile.isFile) {
                return openFile(context, targetFile)
            }
            return false
        }

        // 3. Generic URIs: allowlist safe non-privileged schemes; never forward intent:/javascript:/file:
        //    or re-export our own FileProvider URIs with FLAG_GRANT_READ_URI_PERMISSION.
        return try {
            val uri = Uri.parse(trimmed)
            val scheme = uri.scheme?.lowercase(Locale.US) ?: return false
            val allowedGeneric = scheme == "mailto" || scheme == "tel" ||
                scheme == "sms" || scheme == "smsto" ||
                scheme == "geo" || scheme == "market" || scheme == "content"
            if (!allowedGeneric) {
                Log.w(TAG, "Blocked disallowed generic URI scheme: $scheme")
                return false
            }
            if (scheme == "content") {
                val auth = uri.authority?.lowercase(Locale.US).orEmpty()
                val ownAuth = "${context.packageName}.fileprovider".lowercase(Locale.US)
                if (auth == ownAuth || auth == "com.paragrav.fileprovider" || auth == "com.paragrav.dev.fileprovider") {
                    Log.w(TAG, "Blocked external re-export of internal FileProvider URI")
                    return false
                }
            }
            val intent = Intent(Intent.ACTION_VIEW, uri)
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            context.startActivity(intent)
            true
        } catch (e: Exception) {
            Log.w(TAG, "Cannot open generic uri: ${SensitiveDataRedactor.safeUrl(trimmed)}", e)
            false
        }
    }

    @JvmStatic
    fun openDirectory(context: Context, dir: File): Boolean {
        return try {
            val contentUri = AppFileProvider.getUriForFile(context, dir)
            val intent = Intent(Intent.ACTION_VIEW)
            intent.setDataAndType(contentUri, "vnd.android.document/directory")
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            context.startActivity(intent)
            true
        } catch (e: Exception) {
            Log.w(TAG, "Cannot open directory: ${dir.name}", e)
            false
        }
    }

    @JvmStatic
    fun openFile(context: Context?, file: File?): Boolean {
        if (context == null || file == null || !file.isFile) {
            return false
        }
        return try {
            val contentUri = AppFileProvider.getUriForFile(context, file)
            val name = file.name
            val isApk = name.lowercase(Locale.US).endsWith(".apk")
            if (isApk) {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
                    !context.packageManager.canRequestPackageInstalls()
                ) {
                    postToast(context, "Allow 'Install unknown apps' for Paragrav, then tap Install again")
                    val settingsIntent = Intent(
                        Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:${context.packageName}")
                    )
                    settingsIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    context.startActivity(settingsIntent)
                    return true
                }
                val installIntent = Intent(Intent.ACTION_VIEW)
                installIntent.setDataAndType(contentUri, "application/vnd.android.package-archive")
                installIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                context.startActivity(installIntent)
                return true
            }

            var mime = context.contentResolver.getType(contentUri)
            if (mime.isNullOrEmpty() || "application/octet-stream" == mime) {
                mime = "*/*"
            }
            try {
                val viewIntent = Intent(Intent.ACTION_VIEW)
                viewIntent.setDataAndType(contentUri, mime)
                viewIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                val chooser = Intent.createChooser(viewIntent, "Open $name")
                chooser.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                context.startActivity(chooser)
                true
            } catch (_: ActivityNotFoundException) {
                if ("*/*" != mime) {
                    val fallback = Intent(Intent.ACTION_VIEW)
                    fallback.setDataAndType(contentUri, "*/*")
                    fallback.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    val chooser = Intent.createChooser(fallback, "Open $name")
                    chooser.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    context.startActivity(chooser)
                    return true
                }
                postToast(context, "No app found to open $name")
                false
            }
        } catch (e: Exception) {
            Log.w(TAG, "Cannot open file: $file", e)
            postToast(context, "Cannot open file: ${file.name}")
            false
        }
    }

    private fun postToast(context: Context, message: String) {
        val appCtx = context.applicationContext ?: context
        MainThreadPost.post {
            try {
                Toast.makeText(appCtx, message, Toast.LENGTH_LONG).show()
            } catch (_: Throwable) {
            }
        }
    }
}
