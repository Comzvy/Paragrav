package com.paragrav.engine.opencode

import android.content.Context
import android.content.SharedPreferences
import org.json.JSONArray

/**
 * Persisted preferences for the dual-engine (Antigravity vs OpenCode) switcher.
 */
object OpenCodePrefs {

    const val ENGINE_ANTIGRAVITY = "antigravity"
    const val ENGINE_OPENCODE = "opencode"

    private const val PREFS_NAME = "paragrav_engine_prefs"
    private const val KEY_ACTIVE_ENGINE = "active_engine"
    private const val KEY_AUTO_SYNC_BYOK = "auto_sync_byok"
    private const val KEY_LAST_SYNC_AT = "last_sync_at"
    private const val KEY_INSTALLED_VERSION = "installed_version"
    private const val KEY_INSTALLED_SHA256 = "installed_sha256"
    private const val KEY_INSTALLED_ELF_KIND = "installed_elf_kind"
    private const val KEY_CUSTOM_BINARY_PATH = "custom_binary_path"
    private const val KEY_PTY_BINARY_PATH = "pty_binary_path"
    private const val KEY_ACTIVE_WORKSPACE = "active_workspace"
    private const val KEY_RECENT_WORKSPACES = "recent_workspaces"
    private const val MAX_RECENT_WORKSPACES = 16

    @JvmStatic
    fun getActiveEngine(context: Context?): String {
        val raw = prefs(context).getString(KEY_ACTIVE_ENGINE, ENGINE_ANTIGRAVITY) ?: ENGINE_ANTIGRAVITY
        return if (raw == ENGINE_OPENCODE) ENGINE_OPENCODE else ENGINE_ANTIGRAVITY
    }

    @JvmStatic
    fun setActiveEngine(context: Context?, engineId: String?): String {
        val normalized = if (engineId == ENGINE_OPENCODE) ENGINE_OPENCODE else ENGINE_ANTIGRAVITY
        prefs(context).edit().putString(KEY_ACTIVE_ENGINE, normalized).apply()
        return normalized
    }

    @JvmStatic
    fun isAutoSyncByok(context: Context?): Boolean =
        prefs(context).getBoolean(KEY_AUTO_SYNC_BYOK, true)

    @JvmStatic
    fun setAutoSyncByok(context: Context?, enabled: Boolean) {
        prefs(context).edit().putBoolean(KEY_AUTO_SYNC_BYOK, enabled).apply()
    }

    @JvmStatic
    fun getLastSyncAt(context: Context?): Long =
        prefs(context).getLong(KEY_LAST_SYNC_AT, 0L)

    @JvmStatic
    fun setLastSyncAt(context: Context?, epochMs: Long) {
        prefs(context).edit().putLong(KEY_LAST_SYNC_AT, epochMs).apply()
    }

    @JvmStatic
    fun getInstalledVersion(context: Context?): String =
        prefs(context).getString(KEY_INSTALLED_VERSION, "") ?: ""

    @JvmStatic
    fun getInstalledSha256(context: Context?): String =
        prefs(context).getString(KEY_INSTALLED_SHA256, "") ?: ""

    @JvmStatic
    fun getInstalledElfKind(context: Context?): String =
        prefs(context).getString(KEY_INSTALLED_ELF_KIND, "") ?: ""

    @JvmStatic
    fun getCustomBinaryPath(context: Context?): String =
        prefs(context).getString(KEY_CUSTOM_BINARY_PATH, "") ?: ""

    @JvmStatic
    fun getPtyBinaryPath(context: Context?): String =
        prefs(context).getString(KEY_PTY_BINARY_PATH, "") ?: ""

    @JvmStatic
    fun getActiveWorkspace(context: Context?): String =
        prefs(context).getString(KEY_ACTIVE_WORKSPACE, "") ?: ""

    @JvmStatic
    fun setActiveWorkspace(context: Context?, path: String) {
        val clean = path.trim()
        if (clean.isEmpty()) return
        val existingArr = getRecentWorkspaces(context)
        val recent = ArrayList<String>(existingArr.length() + 1)
        for (i in 0 until existingArr.length()) {
            val s = existingArr.optString(i, "").trim()
            if (s.isNotEmpty()) recent.add(s)
        }
        recent.removeAll { it == clean }
        recent.add(0, clean)
        while (recent.size > MAX_RECENT_WORKSPACES) {
            recent.removeAt(recent.size - 1)
        }
        prefs(context).edit()
            .putString(KEY_ACTIVE_WORKSPACE, clean)
            .putString(KEY_RECENT_WORKSPACES, JSONArray(recent).toString())
            .apply()
    }

    @JvmStatic
    fun getRecentWorkspaces(context: Context?): JSONArray {
        val raw = prefs(context).getString(KEY_RECENT_WORKSPACES, "") ?: ""
        if (raw.isEmpty()) return JSONArray()
        return try {
            JSONArray(raw)
        } catch (_: Throwable) {
            JSONArray()
        }
    }

    @JvmStatic
    fun rewriteInstallPaths(context: Context?, binaryPath: String, ptyPath: String) {
        prefs(context).edit()
            .putString(KEY_CUSTOM_BINARY_PATH, binaryPath)
            .putString(KEY_PTY_BINARY_PATH, ptyPath)
            .apply()
    }

    @JvmStatic
    fun setInstalledMetadata(
        context: Context?,
        version: String,
        sha256: String,
        elfKind: String,
        binaryPath: String? = null,
        ptyPath: String? = null
    ) {
        prefs(context).edit()
            .putString(KEY_INSTALLED_VERSION, version)
            .putString(KEY_INSTALLED_SHA256, sha256)
            .putString(KEY_INSTALLED_ELF_KIND, elfKind)
            .apply {
                if (binaryPath != null) putString(KEY_CUSTOM_BINARY_PATH, binaryPath)
                if (ptyPath != null) putString(KEY_PTY_BINARY_PATH, ptyPath)
            }
            .apply()
    }

    @JvmStatic
    fun clearInstalledMetadata(context: Context?) {
        prefs(context).edit()
            .remove(KEY_INSTALLED_VERSION)
            .remove(KEY_INSTALLED_SHA256)
            .remove(KEY_INSTALLED_ELF_KIND)
            .remove(KEY_CUSTOM_BINARY_PATH)
            .remove(KEY_PTY_BINARY_PATH)
            .apply()
    }

    private fun prefs(context: Context?): SharedPreferences {
        val ctx = context?.applicationContext ?: context
            ?: throw IllegalStateException("Application context required for OpenCodePrefs")
        return ctx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    }
}
