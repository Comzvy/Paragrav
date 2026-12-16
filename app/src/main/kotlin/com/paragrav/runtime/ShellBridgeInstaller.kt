package com.paragrav.runtime

import android.content.Context
import android.system.Os
import android.util.Log
import com.paragrav.install.EnvInstaller
import com.paragrav.util.ShellQuote
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets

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
    private const val BRIDGE_FORMAT = 7

    private const val FALLBACK_SHELL_SCRIPT =
        "#!/system/bin/sh\n# AGY fallback shell\nexec /system/bin/sh \"\$@\"\n"

    private const val BRIDGE_ENV_BODY =
        "if [ -f \"\$PREFIX/lib/libtermux-exec.so\" ] && [ ! -e /system/bin/houdini64 ] && [ ! -e /vendor/bin/houdini64 ] && [ ! -e /system/bin/ndk_translation_program_runner_binfmt_misc_arm64 ]; then\n" +
            "  export LD_PRELOAD=\"\$PREFIX/lib/libtermux-exec.so\"\n" +
            "else\n" +
            "  unset LD_PRELOAD\n" +
            "fi\n" +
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

        val prefixTools = File(prefix, "bin").listFiles()
        val toolCount = countFiles(prefixTools)
        val marker = File(bin, BRIDGE_MARKER)
        if (!force && markerMatches(marker, prefix, toolCount)) {
            return
        }
        if (prefixTools != null) {
            for (toolFile in prefixTools) {
                if (toolFile.isFile) {
                    val name = toolFile.name
                    if ("rish" == name
                        || isOpenUrlShim(name)
                        || isProtectedRuntimeBinary(name)
                    ) {
                        continue
                    }
                    writeBridge(File(bin, name), commonHeader, name)
                }
            }
        }
        writeMarker(marker, prefix, toolCount)
    }

    private fun countFiles(files: Array<File>?): Int {
        if (files == null) return 0
        var n = 0
        for (f in files) {
            if (f.isFile) n++
        }
        return n
    }

    private fun markerMatches(marker: File, prefix: File, toolCount: Int): Boolean {
        if (!marker.isFile) return false
        return try {
            FileInputStream(marker).use { input ->
                val buf = ByteArray(256)
                val n = input.read(buf)
                val content = if (n > 0) String(buf, 0, n, StandardCharsets.UTF_8) else ""
                content == markerContent(prefix, toolCount)
            }
        } catch (_: IOException) {
            false
        }
    }

    private fun writeMarker(marker: File, prefix: File, toolCount: Int) {
        try {
            FileOutputStream(marker).use { out ->
                out.write(markerContent(prefix, toolCount).toByteArray(StandardCharsets.UTF_8))
            }
        } catch (e: IOException) {
            Log.w(TAG, "cannot write bridge marker $marker: ${e.message}")
        }
    }

    /** Version + prefix + tool count: any of these changing forces a rebuild. */
    private fun markerContent(prefix: File, toolCount: Int): String {
        return "$BRIDGE_FORMAT\n${prefix.absolutePath}\n$toolCount\n"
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
     * Builds the AGY URL opener shim. It prints markers for the core stdout
     * reader and sends one signature-protected internal broadcast as a shell-side fallback.
     */
    private fun buildOpenUrlShim(context: Context?): String {
        val pkg = context?.packageName ?: "com.paragrav"
        return "#!/system/bin/sh\n" +
            "# AGY URL opener shim (xdg-open / open / sensible-browser).\n" +
            "unset LD_PRELOAD\n" +
            "unset LD_LIBRARY_PATH\n" +
            "URL=\"\$1\"\n" +
            "[ -z \"\$URL\" ] && URL=\"\$2\"\n" +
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
        return StringBuilder(1024)
            .append("PREFIX=").append(p).append('\n')
            .append("TERMUX__PREFIX=").append(p).append('\n')
            .append("TERMUX__ROOTFS=\"/\"\n")
            .append("TERMUX_APP__DATA_DIR=").append(dataDir).append('\n')
            .append("AGY_APPLICATION_ID=").append(ShellQuote.quote(appId)).append('\n')
            .append("export PREFIX TERMUX__PREFIX TERMUX__ROOTFS TERMUX_APP__DATA_DIR AGY_APPLICATION_ID\n")
            .append(BRIDGE_ENV_BODY)
            .toString()
    }

    /**
     * Writes one 755 bridge script. It is run by Android's /system/bin/sh (a
     * POSIX shell, no bionic env needed), which then sets PREFIX/LD_LIBRARY_PATH/
     * LD_PRELOAD/PATH for the bionic child only and execs it.
     */
    private fun writeBridge(bridge: File, commonBody: String, target: String) {
        val sb = StringBuilder(commonBody.length + target.length * 3 + 160)
        sb.append("#!/system/bin/sh\n")
        sb.append("# AGY bridge -> bionic \$PREFIX/bin/").append(target).append('\n')
        sb.append(commonBody)
        sb.append("if [ -x \"\$PREFIX/bin/").append(target).append("\" ]; then\n")
        sb.append("  exec \"\$PREFIX/bin/").append(target).append("\" \"\$@\"\n")
        sb.append("else\n")
        sb.append("  exec /system/bin/sh \"\$@\"\n")
        sb.append("fi\n")
        writeScript(bridge, sb.toString())
    }

    private fun writeScript(bridge: File, script: String) {
        writeScriptBytes(bridge, script.toByteArray(StandardCharsets.UTF_8))
    }

    private fun writeScriptBytes(bridge: File, bytes: ByteArray) {
        try {
            FileOutputStream(bridge).use { out ->
                out.write(bytes)
            }
        } catch (e: IOException) {
            Log.w(TAG, "cannot write bridge $bridge: ${e.message}")
            return
        }
        bridge.setReadable(true, false)
        bridge.setExecutable(true, false)
        try {
            Os.chmod(bridge.absolutePath, MODE_0755)
        } catch (_: Throwable) {
        }
    }
}
