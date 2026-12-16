package com.paragrav.runtime

import android.content.Context
import android.util.Log
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.IoUtil
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream

/**
 * Materializes a fully-onboarded Paragrav state before the core starts, so the Welcome
 * wizard is skipped. Idempotent and non-destructive: only writes when the
 * target is absent (or a zero-byte stub) or requires Android-specific normalization.
 */
object OnboardingSeeder {

    private const val TAG = "OnboardingSeeder"

    @JvmStatic
    fun seed(appContext: Context, appData: File, projects: File) {
        try {
            if (!appData.exists() && !appData.mkdirs()) {
                Log.w(TAG, "cannot create $appData")
                return
            }
            seedStateFile(appContext, "jetski_state.pbtxt", File(appData, "jetski_state.pbtxt"))
            // Upstream liblanguage_server.so onboarding state filename contract:
            seedStateFile(appContext, "antigravity_state.pbtxt", File(appData, "antigravity_state.pbtxt"))

            // Seed default agent rules (AGENTS.md) and config.json into ~/.gemini/config/
            val configDir = projects.parentFile
            if (configDir != null && (configDir.isDirectory || configDir.mkdirs())) {
                seedStateFile(appContext, "AGENTS.md", File(configDir, "AGENTS.md"))
                seedUserConfig(configDir)
            }

            // The project store resolves its projects here; without the
            // pseudo-project file it logs project_store_get_file_missing.
            if (!projects.exists() && !projects.mkdirs()) {
                Log.w(TAG, "cannot create $projects")
                return
            }
            val outside = File(projects, "outside-of-project.json")
            seedOutsideProject(outside)
        } catch (e: Exception) {
            Log.w(TAG, "onboarding seed failed (continuing): ${e.message}")
        }
    }

    /**
     * Ensures `outside-of-project.json` carries a non-empty `"id"`
     * field so `ReadProjects` does not log `read_projects_empty_id`
     * and the UI's project list reconciliation does not re-fetch on every update.
     */
    private fun seedOutsideProject(outside: File) {
        var obj = JSONObject()
        if (outside.isFile && outside.length() > 0L) {
            try {
                FileInputStream(outside).use { input ->
                    val raw = IoUtil.readAll(input, "UTF-8")
                    if (raw.trim().isNotEmpty()) {
                        obj = JSONObject(raw)
                    }
                }
            } catch (e: Exception) {
                Log.w(TAG, "could not parse existing outside-of-project.json, recreating: ${e.message}")
            }
        }
        if ("outside-of-project" == obj.optString("id", "")) {
            return
        }
        obj.put("id", "outside-of-project")
        AtomicFileWriter.writeText(outside, obj.toString(2) + "\n")
    }

    /**
     * Ensures ~/.gemini/config/config.json disables the desktop Linux terminal sandbox
     * (which is unsupported on Android and causes `libloader.so: invalid argument`) and
     * allows terminal execution and non-workspace file access by default.
     * Skips redundant disk write + fsync on warm boot when all required fields already match.
     */
    private fun seedUserConfig(configDir: File) {
        try {
            val migrated = File(configDir, ".migrated")
            if (!migrated.isFile) {
                AtomicFileWriter.writeText(migrated, "")
            }

            val configFile = File(configDir, "config.json")
            var root = JSONObject()
            var needsWrite = !configFile.isFile || configFile.length() == 0L
            if (!needsWrite) {
                try {
                    FileInputStream(configFile).use { input ->
                        val raw = IoUtil.readAll(input, "UTF-8")
                        if (raw.trim().isNotEmpty()) {
                            root = JSONObject(raw)
                        } else {
                            needsWrite = true
                        }
                    }
                } catch (e: Exception) {
                    Log.w(TAG, "could not parse existing config.json, recreating: ${e.message}")
                    needsWrite = true
                }
            }

            var userSettings = root.optJSONObject("userSettings")
            if (userSettings == null) {
                userSettings = JSONObject()
                root.put("userSettings", userSettings)
                needsWrite = true
            }

            // Always force enableTerminalSandbox = false on Android
            if (!userSettings.has("enableTerminalSandbox")
                || userSettings.opt("enableTerminalSandbox") != false
            ) {
                userSettings.put("enableTerminalSandbox", false)
                needsWrite = true
            }

            val autoExec = userSettings.optString("autoExecutionPolicy", "")
            if (autoExec.isEmpty()
                || "CASCADE_COMMANDS_AUTO_EXECUTION_PROCEED_IN_SANDBOX" == autoExec
                || "CASCADE_COMMANDS_AUTO_EXECUTION_UNSPECIFIED" == autoExec
            ) {
                userSettings.put("autoExecutionPolicy", "CASCADE_COMMANDS_AUTO_EXECUTION_EAGER")
                needsWrite = true
            }

            val fileAccess = userSettings.optString("nonWorkspaceFileAccessPolicy", "")
            if (fileAccess.isEmpty() || "AGENT_SETTING_POLICY_UNSPECIFIED" == fileAccess) {
                userSettings.put("nonWorkspaceFileAccessPolicy", "AGENT_SETTING_POLICY_ALLOW")
                needsWrite = true
            }

            if (!userSettings.has("artifactReviewMode")) {
                userSettings.put("artifactReviewMode", "ARTIFACT_REVIEW_MODE_ALWAYS")
                needsWrite = true
            }

            val themeMode = userSettings.optString("themeMode", "")
            if (themeMode.isEmpty() || "THEME_MODE_UNSPECIFIED" == themeMode) {
                userSettings.put("themeMode", "THEME_MODE_INHERIT")
                needsWrite = true
            }

            if (!userSettings.has("fontSize") || userSettings.optInt("fontSize", 0) <= 0) {
                userSettings.put("fontSize", 12)
                needsWrite = true
            }

            if (needsWrite) {
                AtomicFileWriter.writeText(configFile, root.toString(2) + "\n")
            }
        } catch (e: Exception) {
            Log.w(TAG, "seedUserConfig failed: ${e.message}")
        }
    }

    private fun seedStateFile(appContext: Context, assetName: String, target: File) {
        if (target.isFile && target.length() > 0L) {
            Log.i(TAG, "state present; left untouched: $target")
            return
        }
        appContext.assets.open("${RuntimePaths.SEED_ASSET}/$assetName").use { input ->
            val content = IoUtil.readAll(input, "UTF-8")
            AtomicFileWriter.writeText(target, content)
        }
        Log.i(TAG, "seeded onboarding state (was missing): $target")
    }
}
