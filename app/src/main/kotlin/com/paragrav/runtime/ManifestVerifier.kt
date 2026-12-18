package com.paragrav.runtime

import android.content.Context
import com.paragrav.util.IoUtil
import com.paragrav.util.Sha256
import org.json.JSONObject
import java.io.File
import java.io.InputStream

/** Verifies every runtime file against assets/runtime/manifest.json (fail-closed). */
object ManifestVerifier {

    /** Returns null on success, or a human-readable reason on the first failure. */
    @JvmStatic
    fun verifyError(appContext: Context, runtimeDir: File?): String? {
        return try {
            appContext.assets.open(RuntimePaths.MANIFEST_ASSET).use { raw ->
                verifyError(raw, runtimeDir)
            }
        } catch (e: Exception) {
            "manifest unreadable: ${e.message}"
        }
    }

    /**
     * Verifies every file listed in the manifest stream against `runtimeDir`,
     * including the core executable (`liblanguage_server.so`).
     */
    @JvmStatic
    internal fun verifyError(manifestStream: InputStream?, runtimeDir: File?): String? {
        if (manifestStream == null || runtimeDir == null) {
            return "manifest unreadable: missing input"
        }
        return try {
            val root = JSONObject(IoUtil.readAll(manifestStream, "UTF-8"))
            val files = root.optJSONObject("files") ?: root // accept a flat {path: sha256} object too
            val keys = files.keys()
            while (keys.hasNext()) {
                val relative = keys.next()
                if (relative.endsWith("manifest.json")) {
                    continue
                }
                val expected = if (files.isNull(relative) || !files.has(relative)) null else files.optString(relative)
                if (expected.isNullOrEmpty()) {
                    return "missing expected hash for $relative"
                }
                val target = File(runtimeDir, relative)
                if (!target.isFile) {
                    return "missing runtime file: $relative"
                }
                val actual = Sha256.of(target)
                if (!expected.equals(actual, ignoreCase = true)) {
                    return "hash mismatch for $relative (expected=$expected actual=$actual)"
                }
            }
            null
        } catch (e: Exception) {
            "manifest unreadable: ${e.message}"
        }
    }
}
