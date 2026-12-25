package com.paragrav.install

import android.content.res.AssetManager
import android.os.Build
import android.system.Os
import android.util.Log
import com.paragrav.util.FileModeUtil
import com.paragrav.util.ShellQuote
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets

/**
 * Installs the bundled `pkg` command and multi-call Go CLI aliases into `$PREFIX/bin`.
 *
 * Supports:
 * - Unified multicall Go layout: `bin/agy-svc` staged from `env/overlay/bin`, installing
 *   an executable `bin/pkg` wrapper that exports `PREFIX` and execs `bin/agy-svc pkg`, plus
 *   relative symlinks (with exec-wrapper fallback) for `agy-pkg`, `agy-env`, `agy-system`,
 *   `agy-logs`, `termux-clipboard-get`, `termux-clipboard-set`, `agy-bus`, and `agy-runner`.
 * - Legacy pure-Go layout: standalone `bin/agy-pkg` and `bin/agy-env` binaries.
 * - Legacy shell layout: shell scripts under `assets/env/pkg` copied to `libexec/pkg` with a
 *   `bin/pkg` wrapper pointing to `libexec/pkg/pkg`.
 */
object PkgInstaller {

    private const val TAG = "PkgInstaller"

    /** Multi-call aliases served by `bin/agy-svc` (`aliasName` -> `agy-svc <subcommand>` fallback). */
    private val AGY_SVC_ALIASES: Array<Pair<String, String>> = arrayOf(
        "agy-pkg" to "pkg",
        "agy-env" to "env",
        "agy-system" to "system",
        "agy-logs" to "logs",
        "termux-clipboard-get" to "clip-get",
        "termux-clipboard-set" to "clip-set",
        "agy-bus" to "bus",
        "agy-runner" to "runner"
    )

    /** Standalone legacy ELF binaries eligible to be replaced by symlinks to `agy-svc` on upgrade. */
    private val LEGACY_STANDALONE_ELFS: Set<String> = setOf(
        "agy-pkg",
        "agy-env",
        "agy-bus",
        "agy-runner"
    )

    /** Multi-call aliases served by legacy `bin/agy-env` (`aliasName` -> `agy-env <subcommand>` fallback). */
    private val AGY_ENV_ALIASES: Array<Pair<String, String>> = arrayOf(
        "agy-system" to "system",
        "agy-logs" to "logs",
        "termux-clipboard-get" to "clip-get",
        "termux-clipboard-set" to "clip-set"
    )

    @JvmStatic
    fun install(assets: AssetManager, prefix: File) {
        install(assets, prefix, prefix.absolutePath)
    }

    /** Installs into a staging root while generating scripts for the stable prefix path. */
    @JvmStatic
    fun install(assets: AssetManager, root: File, targetPrefix: String) {
        val targetPrefixFile = File(targetPrefix)
        val pkgChildren = try {
            assets.list(EnvPaths.ASSET_PKG)
        } catch (e: IOException) {
            Log.w(TAG, "cannot list assets/${EnvPaths.ASSET_PKG}: $e")
            null
        }
        if (pkgChildren != null && pkgChildren.isNotEmpty()) {
            val libexec = File(root, "libexec/pkg")
            if (!libexec.isDirectory && !libexec.mkdirs() && !libexec.isDirectory) {
                throw IllegalStateException("cannot create $libexec")
            }
            OverlayCopier.copyTree(assets, EnvPaths.ASSET_PKG, libexec)
            val script = File(libexec, "pkg")
            if (!script.isFile) {
                throw IllegalStateException("required asset missing: ${EnvPaths.ASSET_PKG}/pkg")
            }
            FileModeUtil.setExec(script)
            writePkgWrapper(File(root, "bin/pkg"), targetPrefixFile, "libexec/pkg/pkg", null)
        } else {
            installPureGo(root, targetPrefixFile)
        }
        ensureEnvAliases(root, targetPrefixFile)
    }

    /** Installs the pure-Go `bin/pkg` wrapper pointing to `bin/agy-svc pkg` (or legacy `bin/agy-pkg`). */
    @JvmStatic
    internal fun installPureGo(root: File, targetPrefix: File) {
        val agySvc = File(root, "bin/agy-svc")
        if (agySvc.isFile) {
            FileModeUtil.setExec(agySvc)
            writePkgWrapper(File(root, "bin/pkg"), targetPrefix, "bin/agy-svc", "pkg")
            return
        }
        val agyPkg = File(root, "bin/agy-pkg")
        if (!agyPkg.isFile) {
            throw IllegalStateException(
                "required pkg missing: assets/${EnvPaths.ASSET_PKG} is empty and neither bin/agy-svc nor bin/agy-pkg found in $root"
            )
        }
        FileModeUtil.setExec(agyPkg)
        writePkgWrapper(File(root, "bin/pkg"), targetPrefix, "bin/agy-pkg", null)
    }

    /**
     * Ensures multi-call aliases exist in `root/bin` via relative symlink (falling back to a
     * thin exec wrapper when symlink creation is unavailable). Prefers unified `bin/agy-svc`
     * when present; otherwise falls back to legacy `bin/agy-env`.
     */
    @JvmStatic
    fun ensureEnvAliases(root: File, targetPrefix: File) {
        ensureEnvAliases(root, targetPrefix, false)
    }

    /**
     * Same as [ensureEnvAliases], optionally replacing stale standalone legacy ELF binaries
     * (`agy-pkg`, `agy-env`, `agy-bus`, `agy-runner`) with symlinks to `agy-svc` during in-place
     * APK upgrades. Custom non-ELF scripts are always preserved.
     */
    @JvmStatic
    fun ensureEnvAliases(root: File, targetPrefix: File, replaceLegacyElf: Boolean) {
        val bin = File(root, "bin")
        val agySvc = File(bin, "agy-svc")
        if (agySvc.isFile) {
            FileModeUtil.setExec(agySvc)
            if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
                return
            }
            installAliasesForTarget(bin, targetPrefix, "agy-svc", AGY_SVC_ALIASES, replaceLegacyElf)
            return
        }

        val agyEnv = File(bin, "agy-env")
        if (!agyEnv.isFile) {
            return
        }
        FileModeUtil.setExec(agyEnv)
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            return
        }
        installAliasesForTarget(bin, targetPrefix, "agy-env", AGY_ENV_ALIASES, false)
    }

    private fun installAliasesForTarget(
        bin: File,
        targetPrefix: File,
        targetName: String,
        aliases: Array<Pair<String, String>>,
        replaceLegacyElf: Boolean
    ) {
        for ((aliasName, subCmd) in aliases) {
            val aliasFile = File(bin, aliasName)
            val exists = aliasFile.exists() || TextFileDetector.isSymlink(aliasFile)
            if (exists) {
                val canReplace = replaceLegacyElf &&
                    targetName == "agy-svc" &&
                    aliasName in LEGACY_STANDALONE_ELFS &&
                    !TextFileDetector.isSymlink(aliasFile) &&
                    isElfBinary(aliasFile)
                if (!canReplace) {
                    continue
                }
                if (!aliasFile.delete()) {
                    Log.w(TAG, "cannot replace legacy binary $aliasFile")
                    continue
                }
            }
            var linked = false
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                try {
                    Os.symlink(targetName, aliasFile.absolutePath)
                    linked = aliasFile.exists() || TextFileDetector.isSymlink(aliasFile)
                } catch (_: Throwable) {
                }
            }
            if (!linked) {
                writeAliasWrapper(aliasFile, targetPrefix, "bin/$targetName", subCmd)
            }
        }
    }

    private fun isElfBinary(file: File): Boolean {
        if (!file.isFile || file.length() < 4L) return false
        return try {
            FileInputStream(file).use { input ->
                val magic = ByteArray(4)
                val n = input.read(magic)
                n == 4 &&
                    magic[0] == 0x7f.toByte() &&
                    magic[1] == 'E'.code.toByte() &&
                    magic[2] == 'L'.code.toByte() &&
                    magic[3] == 'F'.code.toByte()
            }
        } catch (_: IOException) {
            false
        }
    }

    private fun writePkgWrapper(
        wrapper: File,
        prefix: File,
        targetRelPath: String,
        subCmd: String?
    ) {
        val bin = wrapper.parentFile
        if (bin != null && !bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            throw IllegalStateException("cannot create $bin")
        }
        // Unlink if wrapper is an existing symlink so we never overwrite its target binary.
        if (TextFileDetector.isSymlink(wrapper)) {
            wrapper.delete()
        }
        val bash = File(prefix, "bin/bash").absolutePath
        val target = File(prefix, targetRelPath).absolutePath
        val sb = StringBuilder(256)
        sb.append('#').append('!').append(bash).append('\n')
        sb.append("export PREFIX=").append(ShellQuote.quote(prefix.absolutePath)).append('\n')
        sb.append("exec ").append(ShellQuote.quote(target))
        if (!subCmd.isNullOrEmpty()) {
            sb.append(' ').append(subCmd)
        }
        sb.append(" \"\$@\"").append('\n')
        try {
            FileOutputStream(wrapper).use { out ->
                out.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
            }
        } catch (e: IOException) {
            throw IllegalStateException("cannot write $wrapper: ${e.message}", e)
        }
        FileModeUtil.setExec(wrapper)
    }

    private fun writeAliasWrapper(
        wrapper: File,
        prefix: File,
        targetRelPath: String,
        subCmd: String
    ) {
        val bash = File(prefix, "bin/bash").absolutePath
        val target = File(prefix, targetRelPath).absolutePath
        val sb = StringBuilder(192)
        sb.append('#').append('!').append(bash).append('\n')
        sb.append("exec ").append(ShellQuote.quote(target)).append(' ')
            .append(subCmd).append(" \"\$@\"").append('\n')
        try {
            FileOutputStream(wrapper).use { out ->
                out.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
            }
            FileModeUtil.setExec(wrapper)
        } catch (e: IOException) {
            Log.w(TAG, "cannot write alias wrapper $wrapper: ${e.message}")
        }
    }
}
