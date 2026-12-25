package com.paragrav.install

import android.content.Context
import android.os.Build
import java.io.File
import java.nio.charset.StandardCharsets
import java.util.regex.Pattern

/** Resolved filesystem layout and asset names for the Bionic environment. */
object EnvPaths {

    const val PREFIX_DIR: String = "usr"
    const val MARKER: String = ".installed"
    const val BASH_REL: String = "bin/bash"
    /** User data (tokens/settings/chats); the mutable env prefix must not overlap it. */
    const val USER_DATA_DIR: String = ".gemini"

    const val ASSET_BOOTSTRAP: String = "env/bootstrap/bootstrap.tar.gz"
    const val ASSET_BOOTSTRAP_PLAIN: String = "env/bootstrap/bootstrap.tar"
    const val ASSET_MANIFEST: String = "env/manifest.json"
    const val ASSET_OVERLAY: String = "env/overlay"
    const val ASSET_PKG: String = "env/pkg"
    const val ASSET_BUS: String = "bus"

    /** Termux, Paragrav (`com.paragrav(.dev)`), and legacy prefixes in `/data/data` and `/data/user/N`. */
    private const val ANDROID_PREFIX_REGEX: String =
        "/data/(?:data|user/[0-9]+)/[A-Za-z0-9._-]+/files/usr"

    const val TERMUX_PREFIX: String = "/data/data/com.termux/files/usr"

    @JvmField
    val TERMUX_SHEBANG: Pattern =
        Pattern.compile("^#!($ANDROID_PREFIX_REGEX)(.*)\$")

    /** Same pattern, applied per-line across a whole script (see gzexe). */
    @JvmField
    val TERMUX_SHEBANG_LINES: Pattern =
        Pattern.compile("(?m)^#!($ANDROID_PREFIX_REGEX)([^\\n]*)\$")

    /** Linux standard /usr/bin/env shebang pattern (not supported on Android bionic). */
    @JvmField
    val ENV_SHEBANG: Pattern =
        Pattern.compile("^#![ \\t]*/usr/bin/env[ \\t]+([^ \\t\\r\\n]+)(.*)\$")

    @JvmField
    val ENV_SHEBANG_LINES: Pattern =
        Pattern.compile("(?m)^#![ \\t]*/usr/bin/env[ \\t]+([^ \\t\\r\\n]+)([^\\n]*)\$")

    /** Any app-private prefix ending at the usr path component. */
    @JvmField
    val TERMUX_ANY_PREFIX: Pattern =
        Pattern.compile("$ANDROID_PREFIX_REGEX(?=/|\$)")

    /** Cheap prefilter before applying the more specific path expression. */
    const val PREFIX_MARKER: String = "/data/"

    /** Directory that holds the reusable post-install path fixer. */
    const val FIX_PATHS_REL: String = "bin/agy-fix-paths"

    /** Directories that hold shell scripts and text configs; aligned with native env_tree.rs. */
    @JvmField
    val SCRIPT_DIRS: Array<String> = arrayOf("bin", "libexec", "etc", "lib", "share", "include", "var")

    const val TOYBOX: String = "/system/bin/toybox"
    const val TAR: String = "/system/bin/tar"
    const val CHMOD: String = "/system/bin/chmod"

    @JvmStatic
    fun prefix(context: Context): File = File(context.filesDir, PREFIX_DIR)

    /**
     * Returns `true` on native ARM64 Android devices and `false` when running under an
     * x86_64 binary translator (`houdini64` / `ndk_translation`), where exporting an
     * `EM_AARCH64` `LD_PRELOAD` (`libtermux-exec.so`) into the environment causes Bionic's
     * `EM_X86_64` linker to abort `/system/bin/houdini64` before translation begins.
     */
    @JvmStatic
    fun shouldUseTermuxExecPreload(): Boolean {
        if (File("/system/bin/houdini64").exists() ||
            File("/system/bin/houdini").exists() ||
            File("/vendor/bin/houdini64").exists() ||
            File("/system/bin/ndk_translation_program_runner_binfmt_misc_arm64").exists()
        ) {
            return false
        }
        if (Build.VERSION.SDK_INT > 0) {
            val abis = Build.SUPPORTED_ABIS
            if (abis != null && abis.isNotEmpty() && "arm64-v8a" != abis[0]) {
                return false
            }
        }
        return true
    }

    /**
     * Neutralizes unconditional `export LD_PRELOAD=...libtermux-exec.so` lines in
     * `etc/profile.d/00-env.sh` bytes when running on an x86_64 binary translator.
     * Returns `raw` unchanged on native ARM64 devices.
     */
    @JvmStatic
    fun adaptProfileEnvForTranslator(raw: ByteArray): ByteArray =
        adaptProfileEnvForTranslator(raw, shouldUseTermuxExecPreload())

    @JvmStatic
    internal fun adaptProfileEnvForTranslator(raw: ByteArray, nativeArm64: Boolean): ByteArray {
        if (nativeArm64) {
            return raw
        }
        val text = String(raw, StandardCharsets.UTF_8)
        if (!text.contains("LD_PRELOAD=")) {
            return raw
        }
        val lines = text.split('\n')
        val sb = StringBuilder(text.length)
        for (i in lines.indices) {
            val line = lines[i]
            val trimmed = line.trim()
            if (trimmed.startsWith("export LD_PRELOAD=") &&
                (trimmed.contains("libtermux-exec.so") || trimmed.contains("libparagrav-exec.so"))
            ) {
                sb.append("    unset LD_PRELOAD")
            } else {
                sb.append(line)
            }
            if (i < lines.size - 1) {
                sb.append('\n')
            }
        }
        return sb.toString().toByteArray(StandardCharsets.UTF_8)
    }
}
