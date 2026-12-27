package com.paragrav.runtime

import android.content.Context
import android.system.Os
import android.util.Log
import com.paragrav.install.EnvInstaller
import com.paragrav.install.EnvPaths
import com.paragrav.util.IoUtil
import com.paragrav.util.ShellQuote
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.Arrays
import java.util.UUID

/**
 * Materializes the bionic bridges in getFilesDir()/runtime/bin. Must run after
 * EnvInstaller.install() (it provides $PREFIX/bin/bash). Idempotent; only tools
 * that actually exist at runtime get a bridge (missing tools are skipped).
 *
 * The external-URL openers (xdg-open/open_helper/sensible-browser) are NOT
 * bridged to the prefix: the core execs them to open the OAuth browser and the
 * native OpenUrlWatcher listens for the "AGY_OPEN_URL=" line they print. A
 * bionic bridge would swallow that line and no browser would open.
 */
object ShellBridgeInstaller {

    private const val TAG = "ShellBridgeInstaller"
    private const val MODE_0755 = 0x1ED // octal 0755

    private val OPEN_URL_SHIMS = arrayOf(
        "xdg-open", "open", "open_helper", "sensible-browser",
        "x-www-browser", "gnome-open", "google-chrome", "chrome", "chromium"
    )
    private val OPEN_URL_SHIM_SET: Set<String> = OPEN_URL_SHIMS.toHashSet()

    /** Records which prefix the bulk bridges were generated for. Bump when the
     *  bridge script format changes so a warm launch regenerates them once. */
    private const val BRIDGE_MARKER = ".agy-bridges"
    private const val BRIDGE_FORMAT = 11

    private const val FALLBACK_SHELL_SCRIPT =
        "#!/system/bin/sh\n# AGY fallback shell\nexec /system/bin/sh \"\$@\"\n"

    private const val BRIDGE_PRELOAD_GUARD =
        "if [ -f \"\$PREFIX/lib/libtermux-exec.so\" ] && [ ! -e /system/bin/houdini64 ] && [ ! -e /system/bin/houdini ] && [ ! -e /vendor/bin/houdini64 ] && [ ! -e /system/bin/ndk_translation_program_runner_binfmt_misc_arm64 ]; then\n" +
            "  if [ -f \"\$PREFIX/lib/libparagrav-exec.so\" ]; then\n" +
            "    export LD_PRELOAD=\"\$PREFIX/lib/libparagrav-exec.so:\$PREFIX/lib/libtermux-exec.so\"\n" +
            "  else\n" +
            "    export LD_PRELOAD=\"\$PREFIX/lib/libtermux-exec.so\"\n" +
            "  fi\n" +
            "elif [ -f \"\$PREFIX/lib/libparagrav-exec.so\" ] && [ ! -e /system/bin/houdini64 ] && [ ! -e /system/bin/houdini ] && [ ! -e /vendor/bin/houdini64 ] && [ ! -e /system/bin/ndk_translation_program_runner_binfmt_misc_arm64 ]; then\n" +
            "  export LD_PRELOAD=\"\$PREFIX/lib/libparagrav-exec.so\"\n" +
            "else\n" +
            "  unset LD_PRELOAD\n" +
            "fi\n"

    private const val BRIDGE_ENV_TAIL =
        "export LD_LIBRARY_PATH=\"\$PREFIX/lib\"\n" +
            "export PATH=\"\${ANTIGRAVITY_PLUGIN_SHIM_DIR:+\$ANTIGRAVITY_PLUGIN_SHIM_DIR:}\${ANTIGRAVITY_APP_DATA_DIR:+\$ANTIGRAVITY_APP_DATA_DIR/bin:}\$PREFIX/bin:/system/bin\"\n" +
            "unset GODEBUG\n" +
            "export npm_config_update_notifier=\"false\"\n" +
            "export npm_config_loglevel=\"error\"\n" +
            "export OPENSSL_CONF=\"\$PREFIX/etc/tls/openssl.cnf\"\n" +
            "export SSL_CERT_FILE=\"\$PREFIX/etc/tls/cert.pem\"\n" +
            "export CURL_CA_BUNDLE=\"\$PREFIX/etc/tls/cert.pem\"\n" +
            "export GIT_SSL_CAINFO=\"\$PREFIX/etc/tls/cert.pem\"\n" +
            "export GIT_CONFIG_NOSYSTEM=1\n" +
            "export GIT_ATTR_NOSYSTEM=1\n" +
            "export GIT_TEMPLATE_DIR=\"\$PREFIX/share/git-core/templates\"\n" +
            "export GIT_EXEC_PATH=\"\$PREFIX/libexec/git-core\"\n" +
            "export PAGER=\"cat\"\n"

    @JvmStatic
    @Synchronized
    fun installFallbackBridges(bin: File?) {
        installFallbackBridges(bin, null)
    }

    @JvmStatic
    @Synchronized
    fun installFallbackBridges(bin: File?, context: Context?) {
        if (bin == null) return
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            Log.w(TAG, "cannot create $bin; skipping fallback bridges")
            return
        }
        // Always guarantee bash and sh exist immediately
        val bash = File(bin, "bash")
        if (!bash.isFile) {
            writeScript(bash, FALLBACK_SHELL_SCRIPT)
        }
        val sh = File(bin, "sh")
        if (!sh.isFile) {
            writeScript(sh, FALLBACK_SHELL_SCRIPT)
        }
        val prefix = if (context != null) {
            EnvInstaller.prefix(context)
        } else {
            File(bin.parentFile?.parentFile ?: bin, EnvPaths.PREFIX_DIR)
        }
        val appId = context?.packageName ?: "com.paragrav"
        writeNodeBridge(File(bin, "node"), buildBridgeCommonBody(prefix, appId))
        writeTorchShims(bin, context)
    }

    @JvmStatic
    @Synchronized
    fun writeTorchShims(bin: File, context: Context?) {
        val pkg = context?.packageName ?: "com.paragrav"
        val script = "#!/system/bin/sh\n" +
            "# AGY Torch / Flashlight shim\n" +
            "STATE=\"\$1\"\n" +
            "[ -z \"\$STATE\" ] && STATE=\"on\"\n" +
            "ENABLE=\"true\"\n" +
            "if [ \"\$STATE\" = \"off\" ] || [ \"\$STATE\" = \"0\" ] || [ \"\$STATE\" = \"false\" ]; then\n" +
            "  ENABLE=\"false\"\n" +
            "fi\n" +
            "if [ -x /system/bin/cmd ]; then\n" +
            "  /system/bin/cmd camera set-torch-mode 0 \"\$STATE\" >/dev/null 2>&1 || true\n" +
            "fi\n" +
            "if [ -x /system/bin/am ]; then\n" +
            "  /system/bin/am broadcast -a com.paragrav.ACTION_TORCH -p $pkg --ez enabled \"\$ENABLE\" --es state \"\$STATE\" >/dev/null 2>&1 || true\n" +
            "fi\n" +
            "echo \"Flashlight set to \$STATE\"\n" +
            "exit 0\n"
        val bytes = script.toByteArray(StandardCharsets.UTF_8)
        writeScriptBytes(File(bin, "torch"), bytes)
        writeScriptBytes(File(bin, "termux-torch"), bytes)
        writeScriptBytes(File(bin, "termux-camera-torch"), bytes)
    }

    @JvmStatic
    @Synchronized
    fun installOpenUrlShims(bin: File?) {
        installOpenUrlShims(bin, null)
    }

    @JvmStatic
    @Synchronized
    fun installOpenUrlShims(bin: File?, context: Context?) {
        if (bin == null) return
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            Log.w(TAG, "cannot create $bin; skipping open-url shims")
            return
        }
        val scriptBytes = buildOpenUrlShim(context).toByteArray(StandardCharsets.UTF_8)
        for (opener in OPEN_URL_SHIMS) {
            writeScriptBytes(File(bin, opener), scriptBytes)
        }
    }

    @JvmStatic
    @Synchronized
    fun install(rm: RuntimeManager) {
        install(rm, false)
    }

    /**
     * Materializes the bionic bridges. The bulk pass (one script per $PREFIX/bin
     * tool, ~400 files) only runs when the marker is missing/stale or `force`
     * is set (fresh env install); a warm launch just refreshes the cheap critical
     * shims.
     */
    @JvmStatic
    @Synchronized
    fun install(rm: RuntimeManager, force: Boolean) {
        val bin = rm.getBinDir()
        if (!bin.isDirectory && !bin.mkdirs() && !bin.isDirectory) {
            Log.w(TAG, "cannot create $bin; skipping shell bridges")
            return
        }
        // Always ensure fallback shells and shims exist FIRST
        installFallbackBridges(bin, rm.appContext())
        installOpenUrlShims(bin, rm.appContext())

        val prefix = EnvInstaller.prefix(rm.appContext())
        val prefixBash = File(prefix, "bin/bash")
        if (!prefixBash.isFile) {
            Log.w(TAG, "prefix bash missing ($prefixBash); keeping fallback shell bridges")
            return
        }
        val appId = rm.appContext().packageName
        val commonHeader = buildBridgeCommonBody(prefix, appId)
        writeBridge(File(bin, "bash"), commonHeader, "bash")
        writeBridge(File(bin, "sh"), commonHeader, "bash")
        writeNodeBridge(File(bin, "node"), commonHeader)

        val prefixBin = File(prefix, "bin")
        val prefixNames = prefixBin.list()
        val entryCount = prefixNames?.size ?: 0
        val binDirMtime = prefixBin.lastModified()
        val marker = File(bin, BRIDGE_MARKER)
        if (!force && markerMatches(marker, prefix, entryCount, binDirMtime)) {
            return
        }
        if (prefixNames != null) {
            for (name in prefixNames) {
                val toolFile = File(prefixBin, name)
                if (toolFile.isFile) {
                    if ("rish" == name
                        || "node" == name
                        || isOpenUrlShim(name)
                        || isProtectedRuntimeBinary(name)
                    ) {
                        continue
                    }
                    writeBridge(File(bin, name), commonHeader, name)
                }
            }
        }
        writeMarker(marker, prefix, entryCount, binDirMtime)
    }

    private fun markerMatches(marker: File, prefix: File, entryCount: Int, binDirMtime: Long): Boolean {
        if (!marker.isFile) return false
        return try {
            FileInputStream(marker).use { input ->
                val buf = ByteArray(256)
                val n = input.read(buf)
                val content = if (n > 0) String(buf, 0, n, StandardCharsets.UTF_8) else ""
                content == markerContent(prefix, entryCount, binDirMtime)
            }
        } catch (_: IOException) {
            false
        }
    }

    private fun writeMarker(marker: File, prefix: File, entryCount: Int, binDirMtime: Long) {
        try {
            FileOutputStream(marker).use { out ->
                out.write(markerContent(prefix, entryCount, binDirMtime).toByteArray(StandardCharsets.UTF_8))
            }
        } catch (e: IOException) {
            Log.w(TAG, "cannot write bridge marker $marker: ${e.message}")
        }
    }

    /** Version + prefix + bin entry count + bin dir mtime: any change forces a rebuild without 400 stat()s. */
    private fun markerContent(prefix: File, entryCount: Int, binDirMtime: Long): String {
        return "$BRIDGE_FORMAT\n${prefix.absolutePath}\n$entryCount\n$binDirMtime\n"
    }

    @JvmStatic
    internal fun isProtectedRuntimeBinary(name: String?): Boolean {
        if (name.isNullOrEmpty()) return false
        return RuntimePaths.CORE_NAME == name
            || RuntimePaths.LOADER_NAME == name
            || "agy-core" == name
            || "agy-core.tmp" == name
            || "bash" == name
            || "sh" == name
            || "torch" == name
            || "termux-torch" == name
            || "termux-camera-torch" == name
            || BRIDGE_MARKER == name
    }

    private fun isOpenUrlShim(name: String): Boolean = OPEN_URL_SHIM_SET.contains(name)

    /**
     * Builds the AGY URL opener shim. It scans argv for the first URL (skipping flags like
     * `--new-window`), prints markers for the core stdout reader, and sends one signature-protected
     * internal broadcast as a shell-side fallback.
     */
    private fun buildOpenUrlShim(context: Context?): String {
        val pkg = ShellQuote.quote(context?.packageName ?: "com.paragrav")
        return "#!/system/bin/sh\n" +
            "# AGY URL opener shim (xdg-open / open / sensible-browser).\n" +
            "unset LD_PRELOAD\n" +
            "unset LD_LIBRARY_PATH\n" +
            "URL=\"\"\n" +
            "for arg in \"\$@\"; do\n" +
            "  case \"\$arg\" in\n" +
            "    http://*|https://*)\n" +
            "      URL=\"\$arg\"\n" +
            "      break\n" +
            "      ;;\n" +
            "  esac\n" +
            "done\n" +
            "if [ -z \"\$URL\" ]; then\n" +
            "  for arg in \"\$@\"; do\n" +
            "    case \"\$arg\" in\n" +
            "      -*|\"\") ;;\n" +
            "      *)\n" +
            "        URL=\"\$arg\"\n" +
            "        break\n" +
            "        ;;\n" +
            "    esac\n" +
            "  done\n" +
            "fi\n" +
            "[ -z \"\$URL\" ] && exit 0\n" +
            "echo \"AGY_OPEN_URL=\$URL\"\n" +
            "echo \"ANTIGRAVITY_OPEN_URL: \$URL\"\n" +
            "if [ -x /system/bin/am ]; then\n" +
            "  /system/bin/am broadcast -a com.paragrav.ACTION_OPEN_URL -p $pkg --es url \"\$URL\" >/dev/null 2>&1 || true\n" +
            "fi\n" +
            "exit 0\n"
    }

    /** Precomputes the prefix/env section shared by every bridge script in a bulk pass. */
    private fun buildBridgeCommonBody(prefix: File, appId: String): String {
        val p = ShellQuote.quote(prefix.absolutePath)
        val dataDir = ShellQuote.quote(
            prefix.parentFile?.absolutePath ?: prefix.absolutePath
        )
        val preloadSection = if (EnvPaths.shouldUseTermuxExecPreload()) {
            BRIDGE_PRELOAD_GUARD
        } else {
            "unset LD_PRELOAD\n"
        }
        return StringBuilder(1024)
            .append("PREFIX=").append(p).append('\n')
            .append("TERMUX__PREFIX=").append(p).append('\n')
            .append("TERMUX__ROOTFS=\"/\"\n")
            .append("TERMUX_APP__DATA_DIR=").append(dataDir).append('\n')
            .append("AGY_APPLICATION_ID=").append(ShellQuote.quote(appId)).append('\n')
            .append("export PREFIX TERMUX__PREFIX TERMUX__ROOTFS TERMUX_APP__DATA_DIR AGY_APPLICATION_ID\n")
            .append(preloadSection)
            .append(BRIDGE_ENV_TAIL)
            .toString()
    }

    /**
     * Writes `runtime/bin/node` (0755). Fast-paths straight to `exec "$PREFIX/bin/node"`
     * when installed; if missing (e.g. first launch before `SeedPackageInstaller` completes
     * or upgrading an existing prefix without Node.js), coordinates on the shared
     * `.pkg-seed.lock` and auto-installs `nodejs` via `pkg` so built-in Node.js sidecar
     * plugins like Swarm start without `exec: "node": executable file not found in $PATH`.
     */
    @JvmStatic
    internal fun buildNodeBridgeScript(prefix: File, appId: String): String =
        buildNodeBridgeScript(buildBridgeCommonBody(prefix, appId))

    private fun buildNodeBridgeScript(commonBody: String): String {
        val sb = StringBuilder(commonBody.length + 1800)
        sb.append("#!/system/bin/sh\n")
        sb.append("# AGY bridge -> bionic \$PREFIX/bin/node (auto-provisions nodejs if missing)\n")
        sb.append(commonBody)
        sb.append("if [ -x \"\$PREFIX/bin/node\" ]; then\n")
        sb.append("  exec \"\$PREFIX/bin/node\" \"\$@\"\n")
        sb.append("fi\n")
        sb.append("_i=0\n")
        sb.append("while [ ! -x \"\$PREFIX/bin/node\" ] && [ ! -x \"\$PREFIX/bin/pkg\" ] && [ \"\$_i\" -lt 25 ]; do\n")
        sb.append("  sleep 1\n")
        sb.append("  _i=\$((_i + 1))\n")
        sb.append("done\n")
        sb.append("if [ -x \"\$PREFIX/bin/node\" ]; then\n")
        sb.append("  exec \"\$PREFIX/bin/node\" \"\$@\"\n")
        sb.append("fi\n")
        sb.append("if [ -x \"\$PREFIX/bin/pkg\" ]; then\n")
        sb.append("  _lock=\"\$PREFIX/var/lib/pkg/.pkg-seed.lock\"\n")
        sb.append("  mkdir -p \"\$PREFIX/var/lib/pkg\" 2>/dev/null || true\n")
        sb.append("  _got=0\n")
        sb.append("  _w=0\n")
        sb.append("  while [ \"\$_w\" -lt 120 ]; do\n")
        sb.append("    if [ -x \"\$PREFIX/bin/node\" ]; then\n")
        sb.append("      exec \"\$PREFIX/bin/node\" \"\$@\"\n")
        sb.append("    fi\n")
        sb.append("    if mkdir \"\$_lock\" 2>/dev/null; then\n")
        sb.append("      echo \"\$\$\" > \"\$_lock/pid\" 2>/dev/null || true\n")
        sb.append("      _got=1\n")
        sb.append("      break\n")
        sb.append("    fi\n")
        sb.append("    if [ -f \"\$_lock/pid\" ]; then\n")
        sb.append("      read -r _opid < \"\$_lock/pid\" 2>/dev/null || _opid=\"\"\n")
        sb.append("      case \"\$_opid\" in\n")
        sb.append("        ''|*[!0-9]*) ;;\n")
        sb.append("        *)\n")
        sb.append("          if [ ! -d \"/proc/\$_opid\" ]; then\n")
        sb.append("            rm -f \"\$_lock/pid\" 2>/dev/null || true\n")
        sb.append("            rmdir \"\$_lock\" 2>/dev/null || true\n")
        sb.append("            continue\n")
        sb.append("          fi\n")
        sb.append("          ;;\n")
        sb.append("      esac\n")
        sb.append("    fi\n")
        sb.append("    sleep 1\n")
        sb.append("    _w=\$((_w + 1))\n")
        sb.append("  done\n")
        sb.append("  if [ \"\$_got\" -eq 1 ]; then\n")
        sb.append("    trap 'rm -f \"\$_lock/pid\" 2>/dev/null || true; rmdir \"\$_lock\" 2>/dev/null || true' EXIT INT TERM HUP\n")
        sb.append("    if [ ! -x \"\$PREFIX/bin/node\" ]; then\n")
        sb.append("      (\n")
        sb.append("        if [ -z \"\${HTTP_PROXY:-}\" ] && [ -z \"\${HTTPS_PROXY:-}\" ] && [ -f \"\$TERMUX_APP__DATA_DIR/logs/gateway.port\" ]; then\n")
        sb.append("          read -r _gw < \"\$TERMUX_APP__DATA_DIR/logs/gateway.port\" 2>/dev/null || _gw=\"\"\n")
        sb.append("          case \"\$_gw\" in\n")
        sb.append("            ''|*[!0-9]*) _gw=\"\" ;;\n")
        sb.append("          esac\n")
        sb.append("          _gt=\"\"\n")
        sb.append("          if [ -f \"\$TERMUX_APP__DATA_DIR/logs/gateway.token\" ]; then\n")
        sb.append("            read -r _gt < \"\$TERMUX_APP__DATA_DIR/logs/gateway.token\" 2>/dev/null || _gt=\"\"\n")
        sb.append("          fi\n")
        sb.append("          if [ -n \"\$_gw\" ] && [ -n \"\$_gt\" ]; then\n")
        sb.append("            export HTTP_PROXY=\"http://agy:\${_gt}@127.0.0.1:\$_gw\"\n")
        sb.append("            export http_proxy=\"\$HTTP_PROXY\"\n")
        sb.append("            export HTTPS_PROXY=\"\$HTTP_PROXY\"\n")
        sb.append("            export https_proxy=\"\$HTTP_PROXY\"\n")
        sb.append("            export NO_PROXY=\"\${NO_PROXY:-127.0.0.1,localhost,::1}\"\n")
        sb.append("            export no_proxy=\"\$NO_PROXY\"\n")
        sb.append("          fi\n")
        sb.append("        fi\n")
        sb.append("        echo \"[paragrav] Installing Node.js for Swarm/plugin runtime...\" >&2\n")
        sb.append("        _has_idx=0\n")
        sb.append("        for _f in \"\$PREFIX/var/lib/pkg/index\"/*.tsv; do\n")
        sb.append("          if [ -f \"\$_f\" ]; then _has_idx=1; break; fi\n")
        sb.append("        done\n")
        sb.append("        if [ \"\$_has_idx\" -eq 0 ]; then\n")
        sb.append("          \"\$PREFIX/bin/pkg\" update >&2 || true\n")
        sb.append("        fi\n")
        sb.append("        \"\$PREFIX/bin/pkg\" install nodejs >&2 || {\n")
        sb.append("          \"\$PREFIX/bin/pkg\" update >&2 && \"\$PREFIX/bin/pkg\" install nodejs >&2\n")
        sb.append("        }\n")
        sb.append("      ) || true\n")
        sb.append("    fi\n")
        sb.append("    rm -f \"\$_lock/pid\" 2>/dev/null || true\n")
        sb.append("    rmdir \"\$_lock\" 2>/dev/null || true\n")
        sb.append("    trap - EXIT INT TERM HUP\n")
        sb.append("  fi\n")
        sb.append("fi\n")
        sb.append("if [ -x \"\$PREFIX/bin/node\" ]; then\n")
        sb.append("  exec \"\$PREFIX/bin/node\" \"\$@\"\n")
        sb.append("fi\n")
        sb.append("echo \"node is not installed yet (required by Swarm). Connect to the internet or run 'pkg update && pkg install nodejs' in the terminal, then retry.\" >&2\n")
        sb.append("exit 127\n")
        return sb.toString()
    }

    private fun writeNodeBridge(bridge: File, commonBody: String) {
        writeScript(bridge, buildNodeBridgeScript(commonBody))
    }

    /**
     * Writes one 755 bridge script. It is run by Android's /system/bin/sh (a
     * POSIX shell, no bionic env needed), which then sets PREFIX/LD_LIBRARY_PATH/
     * LD_PRELOAD/PATH for the bionic child only and execs it.
     */
    private fun writeBridge(bridge: File, commonBody: String, target: String) {
        val quotedTarget = ShellQuote.quote(target)
        val commentTarget = target.replace('\n', ' ').replace('\r', ' ')
        val isShell = target == "bash" || target == "sh"
        val sb = StringBuilder(commonBody.length + quotedTarget.length * 3 + 180)
        sb.append("#!/system/bin/sh\n")
        sb.append("# AGY bridge -> bionic \$PREFIX/bin/").append(commentTarget).append('\n')
        sb.append(commonBody)
        sb.append("if [ -x \"\$PREFIX/bin/\"").append(quotedTarget).append(" ]; then\n")
        sb.append("  exec \"\$PREFIX/bin/\"").append(quotedTarget).append(" \"\$@\"\n")
        sb.append("else\n")
        if (isShell) {
            sb.append("  exec /system/bin/sh \"\$@\"\n")
        } else {
            sb.append("  printf '%s: not found in %s/bin\\n' ").append(quotedTarget).append(" \"\$PREFIX\" >&2\n")
            sb.append("  exit 127\n")
        }
        sb.append("fi\n")
        writeScript(bridge, sb.toString())
    }

    private fun writeScript(bridge: File, script: String) {
        writeScriptBytes(bridge, script.toByteArray(StandardCharsets.UTF_8))
    }

    private fun writeScriptBytes(bridge: File, bytes: ByteArray) {
        if (bridge.isFile && bridge.length() == bytes.size.toLong() && bridge.canExecute()) {
            try {
                FileInputStream(bridge).use { input ->
                    val existing = ByteArray(bytes.size)
                    val read = IoUtil.readFully(input, existing)
                    if (read == bytes.size && Arrays.equals(existing, bytes)) {
                        return
                    }
                }
            } catch (_: IOException) {
            }
        }
        val parent = bridge.parentFile
        val tmp = if (parent != null) {
            File(parent, ".${bridge.name}.${UUID.randomUUID()}.tmp")
        } else {
            File(".${bridge.name}.${UUID.randomUUID()}.tmp")
        }
        var committed = false
        try {
            FileOutputStream(tmp).use { out ->
                out.write(bytes)
            }
            applyExecutableMode(tmp)
            var renamed = false
            try {
                Os.rename(tmp.absolutePath, bridge.absolutePath)
                if (!tmp.exists() && bridge.exists()) {
                    renamed = true
                }
            } catch (_: Throwable) {
            }
            if (!renamed && tmp.renameTo(bridge)) {
                renamed = true
            }
            if (!renamed) {
                if (bridge.exists()) {
                    bridge.delete()
                }
                if (tmp.renameTo(bridge)) {
                    renamed = true
                }
            }
            if (!renamed) {
                // Fallback direct write if rename across filesystem is refused
                FileOutputStream(bridge).use { out ->
                    out.write(bytes)
                }
                applyExecutableMode(bridge)
            }
            committed = true
        } catch (e: IOException) {
            Log.w(TAG, "cannot write bridge $bridge: ${e.message}")
        } finally {
            if (!committed || tmp.exists()) {
                IoUtil.deleteQuietly(tmp)
            }
        }
    }

    private fun applyExecutableMode(file: File) {
        var chmodOk = false
        try {
            Os.chmod(file.absolutePath, MODE_0755)
            chmodOk = true
        } catch (_: Throwable) {
        }
        if (!chmodOk) {
            file.setReadable(true, false)
            file.setWritable(true, true)
            file.setExecutable(true, false)
        }
    }
}
