package com.paragrav.util

import android.content.Context
import android.net.Uri
import android.os.Environment
import android.provider.DocumentsContract
import android.util.Log
import java.io.File

/**
 * Resolves Storage Access Framework (SAF) tree URIs to real filesystem paths.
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
            val baseStorage = Environment.getExternalStorageDirectory().absolutePath

            // Format is often "primary:Documents/my-project" or "<volume-uuid>:folder"
            if (documentId.startsWith("primary:")) {
                var subPath = documentId.substring("primary:".length)
                if (subPath.startsWith("/")) {
                    subPath = subPath.substring(1)
                }
                return if (subPath.isEmpty()) baseStorage else File(baseStorage, subPath).absolutePath
            }

            val parts = documentId.split(":")
            if (parts.size > 1) {
                val volume = parts[0]
                var subPath = parts[1]
                if (subPath.startsWith("/")) {
                    subPath = subPath.substring(1)
                }
                if (volume.equals("primary", ignoreCase = true)) {
                    return if (subPath.isEmpty()) baseStorage else File(baseStorage, subPath).absolutePath
                }
                val external = File("/storage/$volume/$subPath")
                if (external.exists()) {
                    return external.absolutePath
                }
                return if (subPath.isEmpty()) baseStorage else File(baseStorage, subPath).absolutePath
            }

            val cleanDocId = if (documentId.startsWith("/")) documentId.substring(1) else documentId
            if (cleanDocId.isEmpty()) baseStorage else File(baseStorage, cleanDocId).absolutePath
        } catch (t: Throwable) {
            Log.w(TAG, "Error resolving tree uri to path: $treeUri", t)
            null
        }
    }
}
