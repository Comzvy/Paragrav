package com.paragrav.core

import android.app.ActivityManager
import android.content.Context
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.install.EnvPaths
import com.paragrav.runtime.RuntimeManager
import java.io.BufferedReader
import java.io.File
import java.io.FileInputStream
import java.io.InputStreamReader
import java.nio.charset.StandardCharsets
import java.util.Locale

/** Builds the environment for the glibc core child process. */
object CoreEnvironment {

    private const val TAG = "CoreEnvironment"
    internal const val GIB = 1024L * 1024L * 1024L
    internal const val ENV_GOMEMLIMIT = "GOMEMLIMIT"
    internal const val DEFAULT_UNKNOWN_GOMEMLIMIT = "1024MiB"
    internal const val ENV_GOMAXPROCS = "GOMAXPROCS"
    internal const val ENV_CARGO_BUILD_JOBS = "CARGO_BUILD_JOBS"
    internal const val ENV_MAKEFLAGS = "MAKEFLAGS"
    internal const val ENV_CMAKE_BUILD_PARALLEL_LEVEL = "CMAKE_BUILD_PARALLEL_LEVEL"
    internal const val DEFAULT_BUILD_PARALLELISM = "2"
    internal const val DEFAULT_MAKEFLAGS = "-j2"

    @JvmStatic
    fun apply(rm: RuntimeManager, pb: ProcessBuilder) {
        val appCtx = rm.appContext()
        val files = appCtx.filesDir
        val bin = rm.getBinDir()
        val env = pb.environment()
        // HOME is the app files dir and never a temp dir; it is stable across
        // builds so the core always finds $HOME/.gemini (token, config, chats).
        env["HOME"] = files.absolutePath
        env["TMPDIR"] = appCtx.cacheDir.absolutePath
        env["SSL_CERT_FILE"] = rm.getCertFile().absolutePath
        val prefix = File(files, EnvPaths.PREFIX_DIR)
        val prefixBin = File(prefix, "bin")
        val inheritedPath = env["PATH"]
        env["PATH"] = bin.absolutePath + ":" + prefixBin.absolutePath +
            if (inheritedPath.isNullOrEmpty()) "" else ":$inheritedPath"
        env["PREFIX"] = prefix.absolutePath
        env["TERMUX__PREFIX"] = prefix.absolutePath
        env["TERMUX__ROOTFS"] = "/"
        env["TERMUX_APP__DATA_DIR"] = files.absolutePath
        env["npm_config_update_notifier"] = "false"
        env["npm_config_loglevel"] = "error"
        // The core's PTY spawner uses $SHELL (or falls back to /bin/bash, which
        // does not exist on Android). Always use the runtime/bin/bash bridge wrapper.
        val runtimeBash = File(bin, "bash")
        env["SHELL"] = if (runtimeBash.isFile && runtimeBash.canExecute()) {
            runtimeBash.absolutePath
        } else {
            "/system/bin/sh"
        }
        // PTY children need a terminal type, and the bootstrap prefix ships the
        // terminfo database that resolves it.
        env["TERM"] = "xterm-256color"
        val terminfo = File(prefix, "share/terminfo")
        if (terminfo.isDirectory) {
            env["TERMINFO"] = terminfo.absolutePath
        }
        env["LANG"] = "C.UTF-8"
        env["LC_ALL"] = "C.UTF-8"

        // Pure-Go resolver keeps DNS independent of Android's missing /etc.
        val godebug = env["GODEBUG"]
        env["GODEBUG"] = if (godebug.isNullOrEmpty()) "netdns=go" else "$godebug,netdns=go"

        // Adaptive Go soft heap limit so Go GC trims memory spikes before Android
        // LMK kills the app on 4-8 GB devices, while respecting explicit overrides.
        val totalRamBytes = detectTotalRamBytes(appCtx)
        applyGoMemLimit(env, totalRamBytes)
        // Conservative default build parallelism keeps parallel toolchains (go/clang/cargo/make)
        // below Android 12+'s default 32-process Phantom Process Killer cap.
        applyBuildParallelismDefaults(env)
        Log.i(
            TAG,
            "core env: HOME=${files.absolutePath}" +
                " appDataDir=${rm.getAppDataDir().absolutePath}" +
                " projectsDir=${rm.getProjectsDir().absolutePath}" +
                " TMPDIR=${appCtx.cacheDir.absolutePath}" +
                " GOMEMLIMIT=${env[ENV_GOMEMLIMIT]}" +
                " GOMAXPROCS=${env[ENV_GOMAXPROCS]}" +
                " totalRamMiB=${if (totalRamBytes > 0L) totalRamBytes / (1024L * 1024L) else -1L}"
        )

        // Emits "ANTIGRAVITY_OPEN_URL: <url>" directly to stdout from language_server
        // so OpenUrlWatcher captures the auth URL and opens the external browser reliably.
        env["ANTIGRAVITY_VSCODE_HOST"] = "1"
        val xdgOpen = File(bin, "xdg-open")
        env["BROWSER"] = xdgOpen.absolutePath
        env["DISPLAY"] = ":0"
        env["WAYLAND_DISPLAY"] = "wayland-0"
        env["XDG_CURRENT_DESKTOP"] = "X-Generic"
        env["XDG_DATA_DIRS"] = rm.getRuntimeDir().absolutePath
        env["XDG_DATA_HOME"] = File(files, ".local/share").absolutePath
        env["XDG_CONFIG_HOME"] = File(files, ".config").absolutePath
        // The glibc loader resolves libraries via --library-path; keep bionic's out of the way.
        env.remove("LD_LIBRARY_PATH")
        // Do NOT export LD_PRELOAD into the process environment (liblse_compat.so is glibc).
        env.remove("LD_PRELOAD")

        // Route outbound HTTP(S) from core and plugin-cli subprocesses through the local
        // SystemGateway proxy (which uses Android native DNS) while bypassing loopback.
        val gwPort = AiModelManager.resolveGatewayPort(appCtx)
        val gwToken = AiModelManager.readPublishedGatewayToken(files)
        val proxyUrl = com.paragrav.gateway.SystemGatewayServer.buildAuthenticatedProxyUrl(gwPort, gwToken)
        val noProxy = "127.0.0.1,localhost,::1"
        env["HTTP_PROXY"] = proxyUrl
        env["http_proxy"] = proxyUrl
        env["HTTPS_PROXY"] = proxyUrl
        env["https_proxy"] = proxyUrl
        env["NO_PROXY"] = noProxy
        env["no_proxy"] = noProxy

        // Apply user-configured AI Provider, API Key, and Model Gateway overrides.
        AiModelManager.applyEnvironment(appCtx, env)
    }

    /**
     * Sets `GOMEMLIMIT` in `env` according to `totalRamBytes`
     * unless an explicit non-blank `GOMEMLIMIT` override is already present.
     */
    @JvmStatic
    internal fun applyGoMemLimit(env: MutableMap<String, String>?, totalRamBytes: Long) {
        if (env == null) return
        val existing = env[ENV_GOMEMLIMIT]
        if (existing != null && existing.trim().isNotEmpty()) return
        env[ENV_GOMEMLIMIT] = computeGoMemLimit(totalRamBytes)
    }

    /**
     * Sets conservative default parallelism limits for Go, Rust, Make, and CMake
     * child builds so toolchains do not trip Android 12+'s 32-process Phantom
     * Process Killer limit. Explicit non-blank overrides are always preserved.
     */
    @JvmStatic
    internal fun applyBuildParallelismDefaults(env: MutableMap<String, String>?) {
        if (env == null) return
        setIfBlank(env, ENV_GOMAXPROCS, DEFAULT_BUILD_PARALLELISM)
        setIfBlank(env, ENV_CARGO_BUILD_JOBS, DEFAULT_BUILD_PARALLELISM)
        setIfBlank(env, ENV_MAKEFLAGS, DEFAULT_MAKEFLAGS)
        setIfBlank(env, ENV_CMAKE_BUILD_PARALLEL_LEVEL, DEFAULT_BUILD_PARALLELISM)
    }

    private fun setIfBlank(env: MutableMap<String, String>, key: String, defaultValue: String) {
        val existing = env[key]
        if (existing == null || existing.trim().isEmpty()) {
            env[key] = defaultValue
        }
    }

    /**
     * Maps device physical RAM to a conservative Go soft memory limit
     * (`768MiB` on `<=4GiB`, `1024MiB` on `<=6GiB`,
     * `1536MiB` on `<=8GiB`, `2048MiB` on `>8GiB`).
     */
    @JvmStatic
    internal fun computeGoMemLimit(totalRamBytes: Long): String {
        if (totalRamBytes <= 0L) return DEFAULT_UNKNOWN_GOMEMLIMIT
        if (totalRamBytes <= 4L * GIB) return "768MiB"
        if (totalRamBytes <= 6L * GIB) return "1024MiB"
        if (totalRamBytes <= 8L * GIB) return "1536MiB"
        return "2048MiB"
    }

    /**
     * Detects total device RAM in bytes via [ActivityManager.getMemoryInfo],
     * falling back to pure-JVM parsing of `/proc/meminfo` when ActivityManager
     * is unavailable.
     */
    @JvmStatic
    internal fun detectTotalRamBytes(context: Context?): Long {
        if (context != null) {
            try {
                val am = context.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager
                if (am != null) {
                    val info = ActivityManager.MemoryInfo()
                    am.getMemoryInfo(info)
                    if (info.totalMem > 0L) {
                        return info.totalMem
                    }
                }
            } catch (_: Throwable) {
            }
        }
        return readTotalRamFromMemInfo(File("/proc/meminfo"))
    }

    @JvmStatic
    internal fun readTotalRamFromMemInfo(memInfoFile: File?): Long {
        if (memInfoFile == null || !memInfoFile.isFile || !memInfoFile.canRead()) {
            return 0L
        }
        try {
            BufferedReader(
                InputStreamReader(FileInputStream(memInfoFile), StandardCharsets.UTF_8)
            ).use { reader ->
                while (true) {
                    val line = reader.readLine() ?: break
                    val parsed = parseMemTotalLine(line)
                    if (parsed > 0L) return parsed
                }
            }
        } catch (_: Throwable) {
        }
        return 0L
    }

    @JvmStatic
    internal fun parseMemTotalBytes(memInfoContent: String?): Long {
        if (memInfoContent.isNullOrEmpty()) return 0L
        var start = 0
        val len = memInfoContent.length
        while (start < len) {
            var end = memInfoContent.indexOf('\n', start)
            if (end < 0) end = len
            val line = memInfoContent.substring(start, end)
            val parsed = parseMemTotalLine(line)
            if (parsed > 0L) return parsed
            start = end + 1
        }
        return 0L
    }

    private fun parseMemTotalLine(line: String?): Long {
        if (line == null) return 0L
        val trimmed = line.trim()
        if (!trimmed.startsWith("MemTotal:")) return 0L
        val rest = trimmed.substring("MemTotal:".length).trim()
        if (rest.isEmpty()) return 0L
        // Split first two whitespace-delimited tokens without regex allocation
        var firstEnd = 0
        while (firstEnd < rest.length && !rest[firstEnd].isWhitespace()) {
            firstEnd++
        }
        val numStr = rest.substring(0, firstEnd)
        val value = numStr.toLongOrNull() ?: return 0L
        if (value <= 0L) return 0L
        var unitStart = firstEnd
        while (unitStart < rest.length && rest[unitStart].isWhitespace()) {
            unitStart++
        }
        var unitEnd = unitStart
        while (unitEnd < rest.length && !rest[unitEnd].isWhitespace()) {
            unitEnd++
        }
        val unit = if (unitStart < unitEnd) {
            rest.substring(unitStart, unitEnd).lowercase(Locale.US)
        } else {
            "kb"
        }
        return when (unit) {
            "b" -> value
            "mb" -> if (value <= Long.MAX_VALUE / (1024L * 1024L)) value * 1024L * 1024L else 0L
            "gb" -> if (value <= Long.MAX_VALUE / GIB) value * GIB else 0L
            else -> if (value <= Long.MAX_VALUE / 1024L) value * 1024L else 0L
        }
    }
}
