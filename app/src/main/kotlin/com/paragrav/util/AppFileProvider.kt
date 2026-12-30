package com.paragrav.util

import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.Environment
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException
import java.util.Locale

/**
 * Lightweight, zero-dependency ContentProvider for sharing files securely
 * with external applications via content:// URIs.
 */
class AppFileProvider : ContentProvider() {

    override fun onCreate(): Boolean = true

    @Throws(FileNotFoundException::class)
    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val file = getFileForUri(uri)
        if (!file.exists()) {
            throw FileNotFoundException("File not found: ${file.absolutePath}")
        }
        // Read-only provider: this is an export channel for the app's own files, so write and
        // create modes ("w"/"wt"/"rw"/"rwt") are never honoured for a granted content:// URI.
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun getType(uri: Uri): String {
        val file = getFileForUri(uri)
        if (file.isDirectory) {
            return "vnd.android.document/directory"
        }
        val name = file.name
        val lower = name.lowercase(Locale.US)
        if (lower.endsWith(".apk")) {
            return "application/vnd.android.package-archive"
        }
        val lastDot = name.lastIndexOf('.')
        if (lastDot >= 0) {
            val extension = name.substring(lastDot + 1).lowercase(Locale.US)
            val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(extension)
            if (mime != null) {
                return mime
            }
        }
        return MimeTypes.getMimeType(name)
    }

    override fun query(
        uri: Uri,
        projection: Array<out String>?,
        selection: String?,
        selectionArgs: Array<out String>?,
        sortOrder: String?
    ): Cursor {
        val file = getFileForUri(uri)
        val cols: Array<out String> = projection
            ?: arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        val cursor = MatrixCursor(cols, 1)
        val row = cursor.newRow()
        for (col in cols) {
            when (col) {
                OpenableColumns.DISPLAY_NAME -> row.add(file.name)
                OpenableColumns.SIZE -> row.add(file.length())
                else -> row.add(null)
            }
        }
        return cursor
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? = null

    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = 0

    override fun update(
        uri: Uri,
        values: ContentValues?,
        selection: String?,
        selectionArgs: Array<out String>?
    ): Int = 0

    @Suppress("DEPRECATION")
    private fun getFileForUri(uri: Uri): File {
        val path = uri.path ?: throw IllegalArgumentException("Invalid URI: $uri")
        val ctx = context ?: throw SecurityException("Provider context unavailable")
        val filesDir = ctx.filesDir
        val cacheDir = ctx.cacheDir
        val appInfo = ctx.applicationInfo
        val appDataDir = if (appInfo?.dataDir != null) File(appInfo.dataDir) else null
        val extStorage = Environment.getExternalStorageDirectory()
        val extFiles = ctx.getExternalFilesDir(null)
        val extCache = ctx.externalCacheDir
        return try {
            resolveAllowedFile(path, filesDir, cacheDir, appDataDir, extStorage, extFiles, extCache)
        } catch (e: IOException) {
            throw IllegalArgumentException("Failed to resolve canonical path: $path", e)
        }
    }

    companion object {
        @JvmStatic
        fun getUriForFile(context: Context, file: File): Uri {
            val authority = "${context.packageName}.fileprovider"
            return Uri.Builder()
                .scheme("content")
                .authority(authority)
                .path(file.absolutePath)
                .build()
        }

        @JvmStatic
        @Throws(IOException::class)
        internal fun resolveAllowedFile(
            rawPath: String?,
            filesDir: File?,
            cacheDir: File?,
            appDataDir: File?,
            extStorage: File?,
            extFiles: File?,
            extCache: File?
        ): File {
            if (rawPath.isNullOrEmpty()) {
                throw IllegalArgumentException("Invalid file path")
            }
            val canonical = PathSafety.canonicalPath(File(rawPath))
            val allowedDirs = arrayOf(
                filesDir,
                cacheDir,
                appDataDir,
                extStorage,
                extFiles,
                extCache
            )

            var isAllowed = false
            for (dir in allowedDirs) {
                if (dir != null && isSameOrInside(dir, canonical)) {
                    isAllowed = true
                    break
                }
            }
            if (!isAllowed) {
                throw SecurityException("Path traversal attempt or unauthorized path: $canonical")
            }
            if (isSensitiveCanonicalPath(canonical, filesDir, appDataDir)) {
                throw SecurityException("Access denied to sensitive internal path: $canonical")
            }
            return File(canonical)
        }

        /**
         * Denylist for sensitive internal app state that must never be exported via `content://`
         * URIs or opened externally, evaluated on canonical paths so `..` and symlink bypasses
         * cannot evade it.
         */
        @JvmStatic
        @Throws(IOException::class)
        fun isSensitivePath(canonicalPath: String?, filesDir: File?, appDataDir: File?): Boolean {
            if (canonicalPath.isNullOrEmpty()) {
                return true
            }
            val canonical = PathSafety.canonicalPath(File(canonicalPath))
            return isSensitiveCanonicalPath(canonical, filesDir, appDataDir)
        }

        @Throws(IOException::class)
        private fun isSensitiveCanonicalPath(
            canonical: String,
            filesDir: File?,
            appDataDir: File?
        ): Boolean {
            val effectiveDataDir = appDataDir ?: filesDir?.parentFile
            if (effectiveDataDir != null) {
                if (isSameOrInside(File(effectiveDataDir, "shared_prefs"), canonical)
                    || isSameOrInside(File(effectiveDataDir, "databases"), canonical)
                    || isSameOrInside(File(effectiveDataDir, "app_webview"), canonical)
                    || isSameOrInside(File(effectiveDataDir, "app_webview_agent_browser"), canonical)
                ) {
                    return true
                }
                val effectiveDataCanonical = PathSafety.canonicalPath(effectiveDataDir)
                if (isSameOrInsideCanonical(effectiveDataCanonical, canonical)
                    && (hasPathSegment(canonical, effectiveDataCanonical, "shared_prefs")
                        || hasPathSegment(canonical, effectiveDataCanonical, "databases")
                        || hasPathSegment(canonical, effectiveDataCanonical, "app_webview")
                        || hasPathSegment(canonical, effectiveDataCanonical, "app_webview_agent_browser"))
                ) {
                    return true
                }
            }
            if (filesDir != null) {
                if (isSameOrInside(File(filesDir, "shared_prefs"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/agy-google-accounts.json"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/jetski-standalone-oauth-token"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/jetski-standalone-oauth-token-unified"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/jetski-standalone-oauth-token-unified-session"), canonical)
                    || isSameOrInside(File(filesDir, "logs/gateway.token"), canonical)
                    || isSameOrInside(File(filesDir, "logs/agent_browser.state"), canonical)
                    || isSameOrInside(File(filesDir, "logs/crashes"), canonical)
                    || isSameOrInside(File(filesDir, "env-seed-install.log"), canonical)
                ) {
                    return true
                }
                // MCP server definitions carry API keys in "env"/"headers", local_llm_config.json
                // stores the Hugging Face token, agy-backups holds archived app state, .bash_history
                // and dotfiles (.ssh/.gnupg/.aws/.netrc/.npmrc/.git-credentials/.env*) may contain
                // secrets, and antigravity-app holds conversation/credential data.
                if (isSameOrInside(File(filesDir, ".gemini/config/mcp_config.json"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/config/local_llm_config.json"), canonical)
                    || isSameOrInside(File(filesDir, ".gemini/antigravity-app"), canonical)
                    || isSameOrInside(File(filesDir, ".config/opencode"), canonical)
                    || isSameOrInside(File(filesDir, ".local/share/opencode"), canonical)
                    || isSameOrInside(File(filesDir, "runtime/opencode/install-meta.json"), canonical)
                    || isSameOrInside(File(filesDir, "runtime/byok-sidecar-config.json"), canonical)
                    || isSameOrInside(File(filesDir, "opencode/install-meta.json"), canonical)
                    || isSameOrInside(File(filesDir, "agy-backups"), canonical)
                    || isSameOrInside(File(filesDir, ".bash_history"), canonical)
                    || isSameOrInside(File(filesDir, ".ssh"), canonical)
                    || isSameOrInside(File(filesDir, ".gnupg"), canonical)
                    || isSameOrInside(File(filesDir, ".aws"), canonical)
                    || isSameOrInside(File(filesDir, ".git-credentials"), canonical)
                    || isSameOrInside(File(filesDir, ".netrc"), canonical)
                    || isSameOrInside(File(filesDir, ".npmrc"), canonical)
                    || isSameOrInside(File(filesDir, ".env"), canonical)
                ) {
                    return true
                }
            }
            if (isInsideLogFile(canonical, filesDir) || isInsideLogFile(canonical, appDataDir)) {
                return true
            }

            val baseName = File(canonical).name
            return matchesSensitiveFileName(baseName, "agy-google-accounts.json")
                || matchesSensitiveFileName(baseName, "jetski-standalone-oauth-token")
                || matchesSensitiveFileName(baseName, "jetski-standalone-oauth-token-unified")
                || matchesSensitiveFileName(baseName, "jetski-standalone-oauth-token-unified-session")
                || matchesSensitiveFileName(baseName, "mcp_config.json")
                || matchesSensitiveFileName(baseName, "local_llm_config.json")
                || matchesSensitiveFileName(baseName, "opencode.json")
                || matchesSensitiveFileName(baseName, "auth.json")
                || matchesSensitiveFileName(baseName, "install-meta.json")
                || matchesSensitiveFileName(baseName, "byok-sidecar-config.json")
                || matchesSensitiveFileName(baseName, "agy-ai-config.json")
                || matchesSensitiveFileName(baseName, "agy-ai-profiles.json")
                || matchesSensitiveFileName(baseName, "env-seed-install.log")
                || matchesSensitiveFileName(baseName, ".bash_history")
                || matchesSensitiveFileName(baseName, ".git-credentials")
                || matchesSensitiveFileName(baseName, ".netrc")
                || matchesSensitiveFileName(baseName, ".npmrc")
                || matchesSensitiveFileName(baseName, ".env")
                || matchesSensitiveFileName(baseName, "gateway.token")
                || matchesSensitiveFileName(baseName, "agent_browser.state")
                || matchesSensitiveFileName(baseName, "DevToolsActivePort")
        }

        /**
         * True for log files under `<root>/logs/` ending in `.log`: core/daemon logs contain
         * account ids, tool output and redacted-but-still-sensitive operational detail, so they
         * are never exported.
         */
        @Throws(IOException::class)
        private fun isInsideLogFile(canonical: String, root: File?): Boolean {
            if (root == null) {
                return false
            }
            if (!isSameOrInside(File(root, "logs"), canonical)) {
                return false
            }
            return canonical.lowercase(Locale.US).endsWith(".log")
        }

        private fun matchesSensitiveFileName(baseName: String, target: String): Boolean {
            val lowerBase = baseName.lowercase(Locale.US)
            val lowerTarget = target.lowercase(Locale.US)
            // Also catch leading-dot atomic temp files like `.agy-google-accounts.json.<uuid>.tmp`.
            val strippedBase = if (lowerBase.startsWith(".") && !lowerTarget.startsWith(".")) {
                lowerBase.substring(1)
            } else {
                lowerBase
            }
            return strippedBase == lowerTarget
                || (strippedBase.length > lowerTarget.length
                    && strippedBase[lowerTarget.length] == '.'
                    && strippedBase.startsWith(lowerTarget))
        }

        @Throws(IOException::class)
        private fun isSameOrInside(root: File, canonicalTarget: String): Boolean {
            return isSameOrInsideCanonical(PathSafety.canonicalPath(root), canonicalTarget)
        }

        private fun isSameOrInsideCanonical(allowedDir: String, canonicalTarget: String): Boolean {
            return canonicalTarget == allowedDir
                || (canonicalTarget.length > allowedDir.length
                    && canonicalTarget[allowedDir.length] == File.separatorChar
                    && canonicalTarget.startsWith(allowedDir))
        }

        private fun hasPathSegment(
            canonicalTarget: String,
            canonicalRoot: String,
            segment: String
        ): Boolean {
            if (canonicalTarget == canonicalRoot) {
                return false
            }
            val sep = File.separatorChar
            val len = canonicalTarget.length
            val segLen = segment.length
            var start = canonicalRoot.length
            while (start < len) {
                if (canonicalTarget[start] == sep) {
                    start++
                    continue
                }
                var end = canonicalTarget.indexOf(sep, start)
                if (end < 0) {
                    end = len
                }
                if (end - start == segLen
                    && canonicalTarget.regionMatches(start, segment, 0, segLen)
                ) {
                    return true
                }
                start = end + 1
            }
            return false
        }
    }
}
