package com.paragrav.install

import android.content.res.AssetManager
import android.os.Build
import android.system.Os
import android.util.Log
import com.paragrav.util.FileModeUtil
import com.paragrav.util.ShellQuote
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets

/**
 * Installs the bundled `pkg` command and multi-call `agy-env` aliases into `$PREFIX/bin`.
 *
 * Supports both:
 * - Pure-Go rebuild layout: `bin/agy-pkg` and `bin/agy-env` staged from `env/overlay/bin`
 *   (when `assets/env/pkg` is empty or absent), installing an executable `bin/pkg` wrapper
 *   that exports `PREFIX` and execs `bin/agy-pkg`, plus multi-call symlinks (with exec-wrapper
 *   fallback) for `agy-system`, `agy-logs`, `termux-clipboard-get`, and `termux-clipboard-set`.
 * - Legacy layout: shell scripts under `assets/env/pkg` copied to `libexec/pkg` with a
 *   `bin/pkg` wrapper pointing to `libexec/pkg/pkg`.
 */
object PkgInstaller {

    private const val TAG = "PkgInstaller"

    /** Multi-call aliases served by `bin/agy-env` (`aliasName` -> `agy-env <subcommand>` fallback). */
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
            writePkgWrapper(File(root, "bin/pkg"), targetPrefixFile, "libexec/pkg/pkg")
        } else {
            installPureGo(root, targetPrefixFile)
        }
        ensureEnvAliases(root, targetPrefixFile)
    }

    /** Installs the pure-Go `bin/pkg` wrapper pointing to `bin/agy-pkg`. */
    @JvmStatic
    internal fun installPureGo(root: File, targetPrefix: File) {
        val agyPkg = File(root, "bin/agy-pkg")
        if (!agyPkg.isFile) {
            throw IllegalStateException(
                "required pkg missing: assets/${EnvPaths.ASSET_PKG} is empty and bin/agy-pkg not found in $root"
            )
        }
        FileModeUtil.setExec(agyPkg)
        writePkgWrapper(File(root, "bin/pkg"), targetPrefix, "bin/agy-pkg")
    }

    /**
     * Ensures `bin/agy-env` multi-call aliases (`agy-system`, `agy-logs`,
     * `termux-clipboard-get`, `termux-clipboard-set`) exist in `root/bin` via relative symlink
     * (falling back to a thin exec wrapper when symlink creation is unavailable).
     */
    @JvmStatic
    fun ensureEnvAliases(root: File, targetPrefix: File) {
        val agyEnv = File(root, "bin/agy-env")
        if (!agyEnv.isFile) {
            return
        }
        FileModeUtil.setExec(agyEnv)
        val bin = File(root, "bin")
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            return
        }
        for ((aliasName, subCmd) in AGY_ENV_ALIASES) {
            val aliasFile = File(bin, aliasName)
            if (aliasFile.exists() || TextFileDetector.isSymlink(aliasFile)) {
                continue
            }
            var linked = false
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                try {
                    Os.symlink("agy-env", aliasFile.absolutePath)
                    linked = aliasFile.exists() || TextFileDetector.isSymlink(aliasFile)
                } catch (_: Throwable) {
                }
            }
            if (!linked) {
                writeAgyEnvWrapper(aliasFile, targetPrefix, subCmd)
            }
        }
    }

    private fun writePkgWrapper(wrapper: File, prefix: File, targetRelPath: String) {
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
        sb.append("exec ").append(ShellQuote.quote(target)).append(" \"\$@\"").append('\n')
        try {
            FileOutputStream(wrapper).use { out ->
                out.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
            }
        } catch (e: IOException) {
            throw IllegalStateException("cannot write $wrapper: ${e.message}", e)
        }
        FileModeUtil.setExec(wrapper)
    }

    private fun writeAgyEnvWrapper(wrapper: File, prefix: File, subCmd: String) {
        val bash = File(prefix, "bin/bash").absolutePath
        val agyEnv = File(prefix, "bin/agy-env").absolutePath
        val sb = StringBuilder(192)
        sb.append('#').append('!').append(bash).append('\n')
        sb.append("exec ").append(ShellQuote.quote(agyEnv)).append(' ')
            .append(subCmd).append(" \"\$@\"").append('\n')
        try {
            FileOutputStream(wrapper).use { out ->
                out.write(sb.toString().toByteArray(StandardCharsets.UTF_8))
            }
            FileModeUtil.setExec(wrapper)
        } catch (e: IOException) {
            Log.w(TAG, "cannot write agy-env wrapper $wrapper: ${e.message}")
        }
    }
}
