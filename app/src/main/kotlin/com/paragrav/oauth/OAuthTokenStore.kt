package com.paragrav.oauth

import android.content.Context
import android.system.Os
import com.paragrav.util.AtomicFileWriter
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.UUID

/** Null-safe handle to the core's persisted OAuth token file. */
object OAuthTokenStore {

    /** Longest token snapshot we inspect; the real file is a small JSON blob. */
    private const val MAX_SCAN = 65536

    @JvmStatic
    fun unifiedTokenFile(context: Context?): File? {
        return if (context == null) null else tokenChild(context.filesDir, OAuthConstants.TOKEN_NAME_UNIFIED)
    }

    @JvmStatic
    fun unifiedSessionFile(context: Context?): File? {
        return if (context == null) null else tokenChild(context.filesDir, OAuthConstants.TOKEN_NAME_UNIFIED_SESSION)
    }

    /** True when the core's unified-session companion flag file exists on disk. */
    @JvmStatic
    fun hasUnifiedSessionFlag(context: Context?): Boolean {
        return context != null && hasUnifiedSessionFlagInFilesDir(context.filesDir)
    }

    @JvmStatic
    fun hasUnifiedSessionFlagInFilesDir(filesDir: File?): Boolean {
        if (filesDir == null) {
            return false
        }
        val flag = tokenChild(filesDir, OAuthConstants.TOKEN_NAME_UNIFIED_SESSION)
        return flag != null && flag.isFile
    }

    /**
     * Creates the empty companion session flag file required by the v2.40.0+ core
     * `slottedTokenStorage.active()` check before it will load the unified token.
     */
    @JvmStatic
    fun ensureUnifiedSessionFlag(context: Context?): Boolean {
        return context != null && ensureUnifiedSessionFlagInFilesDir(context.filesDir)
    }

    @JvmStatic
    fun ensureUnifiedSessionFlagInFilesDir(filesDir: File?): Boolean {
        if (filesDir == null) {
            return false
        }
        val flag = tokenChild(filesDir, OAuthConstants.TOKEN_NAME_UNIFIED_SESSION) ?: return false
        return try {
            if (flag.isFile) {
                return true
            }
            val parent = flag.parentFile
            if (parent != null && !parent.exists() && !parent.mkdirs()) {
                return false
            }
            AtomicFileWriter.writeText(flag, "")
            flag.isFile
        } catch (_: Exception) {
            false
        }
    }

    /**
     * Writes the v2.40.0+ unified token JSON and marks the unified session active via
     * its `-unified-session` companion file. Without that flag file the core
     * treats the unified token as inactive and forces a fresh Google login on restart.
     */
    @JvmStatic
    fun writeUnifiedToken(context: Context?, tokenJson: String?): Boolean {
        return context != null && writeUnifiedTokenInFilesDir(context.filesDir, tokenJson)
    }

    @JvmStatic
    fun writeUnifiedTokenInFilesDir(filesDir: File?, tokenJson: String?): Boolean {
        if (filesDir == null || tokenJson == null || tokenJson.trim().isEmpty()) {
            return false
        }
        val unified = tokenChild(filesDir, OAuthConstants.TOKEN_NAME_UNIFIED) ?: return false
        return try {
            val parent = unified.parentFile
            if (parent != null && !parent.exists() && !parent.mkdirs()) {
                return false
            }
            val expected = tokenJson.toByteArray(StandardCharsets.UTF_8)
            writePrivateBytesAtomic(unified, expected)
            if (!unified.isFile || unified.length() != expected.size.toLong()) {
                return false
            }
            if (!ensureUnifiedSessionFlagInFilesDir(filesDir)) {
                unified.delete()
                return false
            }
            true
        } catch (_: Exception) {
            false
        }
    }

    @JvmStatic
    fun legacyTokenFile(context: Context?): File? {
        return if (context == null) null else tokenChild(context.filesDir, OAuthConstants.TOKEN_NAME)
    }

    private fun tokenChild(filesDir: File?, name: String): File? {
        return if (filesDir == null) null else File(File(filesDir, OAuthConstants.TOKEN_DIR), name)
    }

    /**
     * Resolves the active OAuth token file, preferring the v2.40.0+ unified file
     * (`jetski-standalone-oauth-token-unified`) and falling back to the legacy
     * `jetski-standalone-oauth-token` when present.
     */
    @JvmStatic
    fun tokenFile(context: Context?): File? {
        return if (context == null) null else resolveTokenFile(context.filesDir)
    }

    @JvmStatic
    fun resolveTokenFile(filesDir: File?): File? {
        if (filesDir == null) {
            return null
        }
        val valid = validTokenFileInFilesDir(filesDir)
        if (valid != null) {
            return valid
        }
        val unified = tokenChild(filesDir, OAuthConstants.TOKEN_NAME_UNIFIED)
        if (unified != null && unified.isFile) {
            return unified
        }
        val legacy = tokenChild(filesDir, OAuthConstants.TOKEN_NAME)
        if (legacy != null && legacy.isFile) {
            return legacy
        }
        return unified
    }

    /**
     * Returns the token file the core will actually consider active: the unified
     * token only when its `-unified-session` companion flag exists, otherwise
     * the legacy token file when valid. Returns `null` when no active token exists.
     */
    @JvmStatic
    fun validTokenFileInFilesDir(filesDir: File?): File? {
        if (filesDir == null) {
            return null
        }
        val unified = tokenChild(filesDir, OAuthConstants.TOKEN_NAME_UNIFIED)
        if (hasValidTokenFile(unified) && hasUnifiedSessionFlagInFilesDir(filesDir)) {
            return unified
        }
        val legacy = tokenChild(filesDir, OAuthConstants.TOKEN_NAME)
        if (hasValidTokenFile(legacy)) {
            return legacy
        }
        return null
    }

    @JvmStatic
    fun activeTokenFile(context: Context?): File? {
        return if (context == null) null else validTokenFileInFilesDir(context.filesDir)
    }

    @JvmStatic
    fun activeTokenFileInFilesDir(filesDir: File?): File? {
        return validTokenFileInFilesDir(filesDir)
    }

    /**
     * True once the core has persisted a REAL token. The core first writes the
     * placeholder `{"token":null}` while the login is in flight and only
     * later overwrites it with the exchanged token, so a mere non-empty check
     * would report success too early and the UI would reload back to login.
     * Callers must poll this.
     *
     * When the unified token file is valid, it only counts as active if the
     * core's `-unified-session` companion flag file is present too; otherwise
     * `slottedTokenStorage.active()` hides the unified token and the core
     * boots logged out.
     */
    @JvmStatic
    fun hasToken(context: Context?): Boolean {
        return context != null && hasTokenInFilesDir(context.filesDir)
    }

    @JvmStatic
    fun hasTokenInFilesDir(filesDir: File?): Boolean {
        return validTokenFileInFilesDir(filesDir) != null
    }

    /** Deletes both unified and legacy token files (and the unified session marker). */
    @JvmStatic
    fun deleteTokenFiles(context: Context?): Boolean {
        return context == null || deleteTokenFilesInFilesDir(context.filesDir)
    }

    @JvmStatic
    fun deleteTokenFilesInFilesDir(filesDir: File?): Boolean {
        if (filesDir == null) {
            return true
        }
        var allOk = true
        val names = arrayOf(
            OAuthConstants.TOKEN_NAME_UNIFIED,
            OAuthConstants.TOKEN_NAME,
            OAuthConstants.TOKEN_NAME_UNIFIED_SESSION,
        )
        for (name in names) {
            val f = tokenChild(filesDir, name)
            if (f != null && f.exists() && !f.delete()) {
                allOk = false
            }
        }
        return allOk
    }

    private fun hasValidTokenFile(file: File?): Boolean {
        if (file == null || !file.isFile || file.length() == 0L) {
            return false
        }
        return try {
            FileInputStream(file).use { input ->
                val out = ByteArrayOutputStream(minOf(file.length(), MAX_SCAN.toLong()).toInt())
                val chunk = ByteArray(4096)
                var remaining = MAX_SCAN
                while (remaining > 0) {
                    val n = input.read(chunk, 0, minOf(chunk.size, remaining))
                    if (n < 0) break
                    if (n == 0) continue
                    out.write(chunk, 0, n)
                    remaining -= n
                }
                if (out.size() == 0) {
                    return false
                }
                val text = String(out.toByteArray(), StandardCharsets.UTF_8)
                GoogleAccountPool.isValidTokenJson(text)
            }
        } catch (_: Exception) {
            false
        }
    }

    @Throws(IOException::class)
    private fun writePrivateBytesAtomic(target: File, bytes: ByteArray) {
        val parent = target.parentFile
            ?: throw IOException("No parent directory for ${target.path}")
        val tmp = File(parent, ".${target.name}.${UUID.randomUUID()}.tmp")
        var moved = false
        try {
            if (!tmp.createNewFile()) {
                throw IOException("Failed to create temp token file: ${tmp.path}")
            }
            applyPrivateMode(tmp)
            FileOutputStream(tmp).use { out ->
                out.write(bytes)
                out.flush()
                try {
                    out.fd.sync()
                } catch (_: IOException) {
                }
            }
            applyPrivateMode(tmp)
            try {
                Os.rename(tmp.absolutePath, target.absolutePath)
                if (!tmp.exists() && target.exists()) {
                    moved = true
                }
            } catch (_: Throwable) {
            }
            if (!moved) {
                if (tmp.renameTo(target)) {
                    moved = true
                } else {
                    if (target.exists()) {
                        target.delete()
                    }
                    if (!tmp.renameTo(target)) {
                        throw IOException("Failed to rename ${tmp.path} to ${target.path}")
                    }
                    moved = true
                }
            }
        } finally {
            if (!moved) {
                tmp.delete()
            }
        }
    }

    private fun applyPrivateMode(file: File) {
        try {
            Os.chmod(file.absolutePath, 0x180) // 0600 (rw-------)
        } catch (_: Throwable) {
        }
        try {
            file.setReadable(false, false)
            file.setReadable(true, true)
            file.setWritable(false, false)
            file.setWritable(true, true)
        } catch (_: Throwable) {
        }
    }
}
