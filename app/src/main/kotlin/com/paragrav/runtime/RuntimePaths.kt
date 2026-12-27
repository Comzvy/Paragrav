package com.paragrav.runtime

import android.content.Context
import java.io.File

/** Resolves the app-private runtime/web/user-state directories and asset names. */
class RuntimePaths(context: Context) {

    private val appContext: Context = context.applicationContext

    fun getRuntimeDir(): File = File(appContext.filesDir, RUNTIME_ASSET)

    fun getWebDir(): File = File(appContext.filesDir, WEB_ASSET)

    fun getBinDir(): File = File(appContext.filesDir, BIN_DIR)

    fun getLibDir(): File = File(appContext.filesDir, LIB_DIR)

    fun getCertFile(): File = File(appContext.filesDir, CERT_REL)

    fun getGeminiDir(): File = File(appContext.filesDir, GEMINI_DIR)

    fun getAppDataDir(): File = File(getGeminiDir(), APP_DATA_DIR_NAME)

    fun getProjectsDir(): File = File(getGeminiDir(), CONFIG_PROJECTS)

    companion object {
        const val RUNTIME_ASSET = "runtime"
        const val WEB_ASSET = "web"
        const val MANIFEST_ASSET = "$RUNTIME_ASSET/manifest.json"
        const val SEED_ASSET = "$RUNTIME_ASSET/seed"

        /** Written after runtime extraction + manifest verification. Skips re-extract. */
        const val RUNTIME_MARKER = ".installed"
        const val WEB_MARKER = ".web_installed"

        /**
         * Native ↔ WebView bridge contract. Bump when Kotlin bridge methods or
         * boot injection change in a way that older extracted web patches cannot
         * talk to. App-owned web files are refreshed when this value changes.
         */
        const val NATIVE_WEB_BRIDGE_VERSION = 1
        const val NATIVE_WEB_BRIDGE_FILE = ".native-web-bridge"
        const val APK_WEB_STAMP_FILE = ".apk-web-stamp"

        const val BIN_DIR = "runtime/bin"
        const val LIB_DIR = "runtime/lib"
        const val CERT_REL = "runtime/certs/ca-certificates.crt"
        const val LOADER_NAME = "libloader.so"
        const val CORE_NAME = "liblanguage_server.so"

        /**
         * Paragrav preserves upstream `language_server` / `agy-daemon` / `agy-upgrade` state layout
         * under `$HOME/.gemini/<app_data_dir>` (HOME = getFilesDir(), app_data_dir = "antigravity-app")
         * and resolves projects under `$HOME/.gemini/config/projects`.
         */
        const val GEMINI_DIR = ".gemini"
        const val APP_DATA_DIR_NAME = "antigravity-app"
        const val CONFIG_PROJECTS = "config/projects"

        @JvmStatic
        fun getBinDir(filesDir: File): File = File(filesDir, BIN_DIR)
    }
}
