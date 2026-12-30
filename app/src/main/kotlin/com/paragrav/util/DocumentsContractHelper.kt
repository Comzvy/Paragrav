package com.paragrav.util

import android.content.Context
import android.net.Uri
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import android.util.Log
import java.io.File
import java.util.Locale

/**
 * Resolves Storage Access Framework (SAF) tree and document URIs to real filesystem paths
 * when backed by shared/external storage (`/storage/emulated/0/...` or mounted volumes).
 */
object DocumentsContractHelper {

    private const val TAG = "DocumentsContractHelper"

    @JvmStatic
    @Suppress("DEPRECATION")
    fun resolveTreeUriToPath(context: Context?, treeUri: Uri?): String? {
        if (treeUri == null) {
            return null
        }
        return try {
            val documentId = DocumentsContract.getTreeDocumentId(treeUri) ?: return null
            resolveExternalDocumentId(documentId, Environment.getExternalStorageDirectory().absolutePath)
        } catch (t: Throwable) {
            Log.w(TAG, "Error resolving tree uri to path: $treeUri", t)
            null
        }
    }

    /**
     * Best-effort resolution of a SAF document URI (from `ACTION_OPEN_DOCUMENT` / `ACTION_GET_CONTENT`)
     * to a real filesystem path on internal/shared storage so multi-GB AI models can be opened
     * zero-copy without duplicating gigabytes into app-private storage.
     */
    @JvmStatic
    @Suppress("DEPRECATION")
    fun resolveDocumentUriToPath(context: Context?, uri: Uri?): String? {
        if (uri == null) return null
        val scheme = uri.scheme?.lowercase(Locale.US) ?: ""
        if (scheme == "file") {
            return uri.path?.takeIf { it.isNotBlank() }
        }
        if (scheme != "content") {
            return null
        }
        val baseStorage = try {
            Environment.getExternalStorageDirectory().absolutePath
        } catch (_: Throwable) {
            "/storage/emulated/0"
        }

        // 1. Standard DocumentsContract URIs (ExternalStorageProvider, DownloadsProvider)
        try {
            if (context != null && DocumentsContract.isDocumentUri(context, uri)) {
                val authority = uri.authority ?: ""
                val docId = DocumentsContract.getDocumentId(uri)
                if (!docId.isNullOrBlank()) {
                    val resolved = resolveDocumentIdForAuthority(authority, docId, baseStorage)
                    if (resolved != null && File(resolved).isFile) {
                        return resolved
                    }
                }
            }
        } catch (t: Throwable) {
            Log.w(TAG, "DocumentsContract resolution fallback for $uri: ${t.message}")
        }

        // 2. Fallback: raw path encoded inside URI path (e.g. /document/primary:... or /root/storage/...)
        try {
            val path = uri.path.orEmpty()
            val decoded = Uri.decode(path)
            val idxPrimary = decoded.indexOf("primary:")
            if (idxPrimary >= 0) {
                val cand = resolveExternalDocumentId(decoded.substring(idxPrimary), baseStorage)
                if (cand != null && File(cand).isFile) {
                    return cand
                }
            }
            val idxStorage = decoded.indexOf("/storage/")
            if (idxStorage >= 0) {
                val cand = decoded.substring(idxStorage)
                if (!hasTraversalSegment(cand) && File(cand).isFile) {
                    return cand
                }
            }
        } catch (_: Throwable) {
        }

        // 3. Fallback: MediaStore / provider `_data` column if exposed
        if (context != null) {
            try {
                context.contentResolver.query(uri, arrayOf("_data"), null, null, null)?.use { cursor ->
                    if (cursor.moveToFirst()) {
                        val col = cursor.getColumnIndex("_data")
                        if (col >= 0) {
                            val dataPath = cursor.getString(col)?.trim()
                            if (!dataPath.isNullOrEmpty() && !hasTraversalSegment(dataPath) && File(dataPath).isFile) {
                                return dataPath
                            }
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
        return null
    }

    /**
     * Queries the human-readable filename (`OpenableColumns.DISPLAY_NAME`) for a `content://` URI.
     */
    @JvmStatic
    fun queryDisplayName(context: Context?, uri: Uri?): String {
        if (uri == null) return ""
        if (context != null && "content".equals(uri.scheme, ignoreCase = true)) {
            try {
                context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                    if (cursor.moveToFirst()) {
                        val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                        if (idx >= 0) {
                            val name = cursor.getString(idx)?.trim()
                            if (!name.isNullOrEmpty()) return name
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
        val lastSeg = uri.lastPathSegment?.trim().orEmpty()
        return lastSeg.substringAfterLast(':').substringAfterLast('/')
    }

    private fun hasTraversalSegment(path: String): Boolean {
        if (path.indexOf('\u0000') >= 0 || path.contains('\\')) return true
        val colonIdx = path.indexOf(':')
        if (colonIdx >= 0) {
            val vol = path.substring(0, colonIdx)
            if (vol == ".." || vol == ".") return true
        }
        val sub = if (colonIdx >= 0) path.substring(colonIdx + 1) else path
        return path.split('/').any { it == ".." } || sub.split('/').any { it == ".." }
    }

    @JvmStatic
    internal fun resolveDocumentIdForAuthority(
        authority: String,
        documentId: String,
        baseStorage: String
    ): String? {
        if (hasTraversalSegment(documentId)) return null
        if (authority == "com.android.externalstorage.documents") {
            return resolveExternalDocumentId(documentId, baseStorage)
        }
        if (authority == "com.android.providers.downloads.documents") {
            if (documentId.startsWith("raw:")) {
                val raw = documentId.substring("raw:".length).trim()
                if (raw.startsWith("/") && !hasTraversalSegment(raw)) return raw
            }
            if (documentId.startsWith("msf:")) {
                return null
            }
        }
        if (documentId.startsWith("primary:") || documentId.contains(":")) {
            return resolveExternalDocumentId(documentId, baseStorage)
        }
        return null
    }

    private fun joinStoragePath(base: String, sub: String): String {
        val cleanSub = sub.trimStart('/')
        if (cleanSub.isEmpty()) {
            return base
        }
        if (base.startsWith("/")) {
            return "${base.trimEnd('/')}/$cleanSub"
        }
        return File(base, cleanSub).absolutePath
    }

    @JvmStatic
    internal fun resolveExternalDocumentId(documentId: String, baseStorage: String): String? {
        if (hasTraversalSegment(documentId)) return null
        // Format is often "primary:Documents/my-project" or "<volume-uuid>:folder/model.litertlm"
        if (documentId.startsWith("primary:")) {
            val subPath = documentId.substring("primary:".length).trimStart('/')
            return if (subPath.isEmpty()) baseStorage else joinStoragePath(baseStorage, subPath)
        }

        val colon = documentId.indexOf(':')
        if (colon > 0) {
            val volume = documentId.substring(0, colon)
            val subPath = documentId.substring(colon + 1).trimStart('/')
            if (volume.equals("primary", ignoreCase = true)) {
                return if (subPath.isEmpty()) baseStorage else joinStoragePath(baseStorage, subPath)
            }
            if (volume.equals("home", ignoreCase = true)) {
                val docsDir = joinStoragePath(baseStorage, "Documents")
                return if (subPath.isEmpty()) docsDir else joinStoragePath(docsDir, subPath)
            }
            if (volume.isNotEmpty() && volume != "." && volume != ".." && !volume.contains('/')) {
                val externalPath = joinStoragePath("/storage/$volume", subPath)
                if (File(externalPath).exists()) {
                    return externalPath
                }
            }
            return if (subPath.isEmpty()) baseStorage else joinStoragePath(baseStorage, subPath)
        }

        val cleanDocId = documentId.trimStart('/')
        return if (cleanDocId.isEmpty()) baseStorage else joinStoragePath(baseStorage, cleanDocId)
    }
}
