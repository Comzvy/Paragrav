package com.paragrav.browser

import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.UUID

/**
 * Seeds DevToolsActivePort and `$XDG_CONFIG_HOME/cd4a/config.json` so
 * chrome-devtools-mcp's `--autoConnect` takes the userDataDir branch on Android
 * instead of failing in `@puppeteer/browsers` `detectBrowserPlatform()`.
 */
object CdpConfigSeeder {

    const val DEFAULT_EXTERNAL_CDP_PORT: Int = 9222
    const val WS_BROWSER_PATH: String = "/devtools/browser"
    private const val MODE_0600: Int = 0x180 // POSIX octal 0600

    @JvmStatic
    fun getBrowserUserDataDir(filesDir: File): File = File(filesDir, ".config/agy-browser")

    @JvmStatic
    fun getChromeUserDataDir(filesDir: File): File = File(filesDir, ".config/google-chrome")

    @JvmStatic
    fun getCd4aConfigFile(filesDir: File): File = File(filesDir, ".config/cd4a/config.json")

    @JvmStatic
    @JvmOverloads
    fun writeDevToolsActivePort(filesDir: File?, port: Int, wsBrowserPath: String? = WS_BROWSER_PATH) {
        if (filesDir == null || port <= 0 || port > 65535) {
            return
        }
        val safePath = if (wsBrowserPath != null && wsBrowserPath.startsWith("/")) {
            wsBrowserPath
        } else {
            WS_BROWSER_PATH
        }
        val payload = "$port\n$safePath\n"
        writeSecretTextAtomic(File(getBrowserUserDataDir(filesDir), "DevToolsActivePort"), payload)
        writeSecretTextAtomic(File(getChromeUserDataDir(filesDir), "DevToolsActivePort"), payload)
    }

    @JvmStatic
    fun removeDevToolsActivePort(filesDir: File?) {
        if (filesDir == null) {
            return
        }
        deleteQuietly(File(getBrowserUserDataDir(filesDir), "DevToolsActivePort"))
        deleteQuietly(File(getChromeUserDataDir(filesDir), "DevToolsActivePort"))
    }

    @JvmStatic
    fun ensureCd4aConfig(filesDir: File?, cacheDir: File?) {
        if (filesDir == null) {
            return
        }
        val configFile = getCd4aConfigFile(filesDir)
        val agyBrowserDir = getBrowserUserDataDir(filesDir).absolutePath
        val existing = readTextIfPresent(configFile)
        if (existing != null) {
            val trimmed = existing.trim()
            if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
                if (CdpJsonUtil.hasTopLevelKey(trimmed, "browserUrl")
                    || CdpJsonUtil.hasTopLevelKey(trimmed, "wsEndpoint")
                    || CdpJsonUtil.hasTopLevelKey(trimmed, "executablePath")
                    || CdpJsonUtil.hasTopLevelKey(trimmed, "isolated")
                ) {
                    return
                }
                val userDataDir = CdpJsonUtil.extractStringField(trimmed, "userDataDir")
                if (!userDataDir.isNullOrEmpty() && agyBrowserDir != userDataDir) {
                    return
                }
                val hasFsScope = CdpJsonUtil.hasTopLevelKey(trimmed, "filesystemRoot")
                    || CdpJsonUtil.hasTopLevelKey(trimmed, "allowUnrestrictedPaths")
                if (agyBrowserDir == userDataDir && hasFsScope) {
                    return
                }
                val merged = mergeIntoJsonObject(
                    trimmed,
                    agyBrowserDir,
                    userDataDir.isNullOrEmpty(),
                    !hasFsScope,
                    filesDir,
                    cacheDir,
                )
                writeTextAtomic(configFile, merged)
                return
            }
        }
        writeTextAtomic(configFile, buildFreshConfigJson(agyBrowserDir, filesDir, cacheDir))
    }

    @JvmStatic
    fun readExternalCdpPort(filesDir: File?, defaultPort: Int): Int {
        if (filesDir == null) {
            return defaultPort
        }
        val portFile = File(getBrowserUserDataDir(filesDir), "external_cdp_port")
        val raw = readTextIfPresent(portFile) ?: return defaultPort
        return try {
            val parsed = raw.trim().toInt()
            if (parsed in 1..65535) parsed else defaultPort
        } catch (_: NumberFormatException) {
            defaultPort
        }
    }

    private fun mergeIntoJsonObject(
        trimmedObj: String,
        agyBrowserDir: String,
        addUserDataDir: Boolean,
        addFilesystemRoot: Boolean,
        filesDir: File,
        cacheDir: File?,
    ): String {
        if (!addUserDataDir && !addFilesystemRoot) {
            return "$trimmedObj\n"
        }
        val inner = trimmedObj.substring(1, trimmedObj.length - 1).trim()
        if (inner.isEmpty()) {
            return buildFreshConfigJson(agyBrowserDir, filesDir, cacheDir)
        }
        val sb = StringBuilder()
        sb.append("{\n  ")
        sb.append(inner)
        if (!inner.endsWith(",")) {
            sb.append(',')
        }
        if (addUserDataDir) {
            sb.append("\n  \"userDataDir\": ").append(CdpJsonUtil.escapeString(agyBrowserDir))
            if (addFilesystemRoot) {
                sb.append(',')
            }
        }
        if (addFilesystemRoot) {
            sb.append("\n  \"filesystemRoot\": ").append(buildFilesystemRootArrayJson(filesDir, cacheDir))
        }
        sb.append("\n}\n")
        return sb.toString()
    }

    private fun buildFreshConfigJson(agyBrowserDir: String, filesDir: File, cacheDir: File?): String =
        "{\n" +
            "  \"userDataDir\": ${CdpJsonUtil.escapeString(agyBrowserDir)},\n" +
            "  \"filesystemRoot\": ${buildFilesystemRootArrayJson(filesDir, cacheDir)}\n" +
            "}\n"

    private fun buildFilesystemRootArrayJson(filesDir: File, cacheDir: File?): String {
        val roots = LinkedHashSet<String>()
        roots.add(filesDir.absolutePath)
        if (cacheDir != null) {
            roots.add(cacheDir.absolutePath)
        }
        roots.add("/storage/emulated/0")
        val sb = StringBuilder("[")
        var first = true
        for (root in roots) {
            if (!first) {
                sb.append(", ")
            }
            sb.append(CdpJsonUtil.escapeString(root))
            first = false
        }
        sb.append(']')
        return sb.toString()
    }

    private fun readTextIfPresent(file: File?): String? {
        if (file == null || !file.isFile || file.length() <= 0L || file.length() > 1024L * 1024L) {
            return null
        }
        return try {
            FileInputStream(file).use { input ->
                val baos = ByteArrayOutputStream()
                val buf = ByteArray(8192)
                var n: Int
                while (input.read(buf).also { n = it } > 0) {
                    baos.write(buf, 0, n)
                }
                String(baos.toByteArray(), StandardCharsets.UTF_8)
            }
        } catch (_: Exception) {
            null
        }
    }

    @JvmStatic
    internal fun writeSecretTextAtomic(target: File, content: String) {
        val dir = target.parentFile
        if (dir != null && !dir.exists() && !dir.mkdirs()) {
            return
        }
        val tmp = File(dir, ".${target.name}.${UUID.randomUUID()}.tmp")
        try {
            if (tmp.createNewFile()) {
                applyPrivateMode(tmp)
            }
            FileOutputStream(tmp).use { out ->
                applyPrivateMode(tmp)
                out.write(content.toByteArray(StandardCharsets.UTF_8))
                out.flush()
                out.fd.sync()
            }
            if (atomicRename(tmp, target)) {
                applyPrivateMode(target)
                return
            }
        } catch (_: IOException) {
        }
        deleteQuietly(tmp)
    }

    @JvmStatic
    internal fun applyPrivateMode(f: File?) {
        if (f == null || !f.exists()) {
            return
        }
        try {
            val osClass = Class.forName("android.system.Os")
            osClass.getMethod("chmod", String::class.java, Int::class.javaPrimitiveType)
                .invoke(null, f.absolutePath, MODE_0600)
        } catch (_: Throwable) {
        }
        try {
            f.setReadable(false, false)
            f.setReadable(true, true)
            f.setWritable(false, false)
            f.setWritable(true, true)
        } catch (_: Throwable) {
        }
    }

    private fun writeTextAtomic(target: File, content: String) {
        val dir = target.parentFile
        if (dir != null && !dir.exists() && !dir.mkdirs()) {
            return
        }
        val tmp = File(dir, ".${target.name}.${UUID.randomUUID()}.tmp")
        try {
            FileOutputStream(tmp).use { out ->
                out.write(content.toByteArray(StandardCharsets.UTF_8))
                out.flush()
                out.fd.sync()
            }
            if (atomicRename(tmp, target)) {
                return
            }
        } catch (_: IOException) {
        }
        deleteQuietly(tmp)
    }

    private fun atomicRename(tmp: File, target: File): Boolean {
        try {
            val osClass = Class.forName("android.system.Os")
            osClass.getMethod("rename", String::class.java, String::class.java)
                .invoke(null, tmp.absolutePath, target.absolutePath)
            if (!tmp.exists() && target.exists()) {
                return true
            }
        } catch (_: Throwable) {
        }
        if (tmp.renameTo(target)) {
            return true
        }
        try {
            val filesClass = Class.forName("java.nio.file.Files")
            val pathClass = Class.forName("java.nio.file.Path")
            val copyOptClass = Class.forName("java.nio.file.CopyOption")
            val stdCopyClass = Class.forName("java.nio.file.StandardCopyOption")
            val replace = stdCopyClass.enumConstants?.firstOrNull { (it as? Enum<*>)?.name == "REPLACE_EXISTING" }
            if (replace != null) {
                val opts = java.lang.reflect.Array.newInstance(copyOptClass, 1)
                java.lang.reflect.Array.set(opts, 0, replace)
                val toPath = File::class.java.getMethod("toPath")
                val move = filesClass.getMethod("move", pathClass, pathClass, opts.javaClass)
                move.invoke(null, toPath.invoke(tmp), toPath.invoke(target), opts)
                return true
            }
        } catch (_: Throwable) {
        }
        return target.delete() && tmp.renameTo(target)
    }

    private fun deleteQuietly(file: File?) {
        if (file != null && file.exists()) {
            file.delete()
        }
    }
}
