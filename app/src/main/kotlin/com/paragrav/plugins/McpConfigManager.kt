package com.paragrav.plugins

import android.os.Build
import android.system.Os
import android.util.Log
import com.paragrav.util.PathSafety
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.lang.reflect.Array as ReflectArray
import java.lang.reflect.Method
import java.net.URI
import java.nio.charset.StandardCharsets
import java.util.Collections
import java.util.Locale
import java.util.UUID
import java.util.regex.Matcher
import java.util.regex.Pattern

/**
 * Thread-safe, secret-safe reader/writer for `~/.gemini/config/mcp_config.json`.
 *
 * All mutations execute synchronously under [MCP_CONFIG_LOCK] using atomic
 * `0600` sibling temp-file writes (permissions restricted BEFORE writing secret bytes,
 * flushed + fsynced, re-chmodded, and atomically renamed). Read outputs strictly redact
 * `env`/`headers` values, inline secret arguments, database URIs, embedded URI
 * credentials, and sensitive query parameters.
 */
internal object McpConfigManager {

    private const val TAG = "McpConfigManager"
    private const val MODE_0600 = 0x180 // octal 0600 (rw-------)

    @JvmField
    internal val MCP_CONFIG_LOCK: Any = Any()

    internal const val KEEP_EXISTING_SENTINEL: String = "__AGY_KEEP_EXISTING__"
    internal const val REDACTED_PLACEHOLDER: String = "<redacted>"

    private const val MAX_MCP_CONFIG_BYTES = 2 * 1024 * 1024
    private const val MAX_ARGS_COUNT = 32
    private const val MAX_ARG_LENGTH = 1024
    private const val MAX_MAP_ENTRIES = 64
    private const val MAX_VALUE_LENGTH = 8192
    private const val MAX_URL_LENGTH = 2048
    private const val MAX_COMMAND_LENGTH = 512
    private const val MAX_CWD_LENGTH = 1024

    private val VALID_ID_PATTERN: Pattern =
        Pattern.compile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}\$")
    private val VALID_ENV_KEY_PATTERN: Pattern =
        Pattern.compile("^[A-Za-z_][A-Za-z0-9_]{0,63}\$")
    private val VALID_HEADER_KEY_PATTERN: Pattern =
        Pattern.compile("^[A-Za-z0-9_-]{1,64}\$")

    private val FORBIDDEN_KEYS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            ".", "..", "__proto__", "constructor", "prototype"
        )
    )

    private val ALLOWED_BARE_COMMANDS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "npx", "node", "python3", "python", "uvx"
        )
    )

    private val BLOCKED_SHELL_NAMES: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "sh", "bash", "dash", "ash", "zsh", "ksh", "csh", "tcsh", "fish",
            "su", "sudo", "rish", "env", "xargs"
        )
    )

    private val LOOPBACK_HOSTS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "127.0.0.1", "localhost", "::1", "[::1]"
        )
    )

    private val DANGEROUS_ENV_KEYS: Set<String> = Collections.unmodifiableSet(
        hashSetOf(
            "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "NODE_OPTIONS",
            "PYTHONPATH", "PYTHONSTARTUP", "BASH_ENV", "ENV",
            "IFS", "PERL5OPT", "RUBYOPT", "UV_PYTHON"
        )
    )

    private val SENSITIVE_FLAG_EQUALS: Pattern = Pattern.compile(
        "(?i)^((?:--?(?:[a-z0-9_-]*(?:api[-_]?key|access[-_]?token|auth[-_]?token|" +
            "refresh[-_]?token|client[-_]?secret|private[-_]?key|bearer|" +
            "token|secret|password|passwd|auth|credential|dsn|" +
            "connection[-_]?string|database[-_]?url|db[-_]?url|headers?)[a-z0-9_-]*|" +
            "(?:[a-z0-9_-]*[-_])?(?:key|pwd|pat|sig|signature|cookie|session)(?:[-_][a-z0-9_-]*)?)|(?-i:-H))=)(.*)\$"
    )

    private val SENSITIVE_FLAG_NAME: Pattern = Pattern.compile(
        "(?i)^(--?(?:[a-z0-9_-]*(?:api[-_]?key|access[-_]?token|auth[-_]?token|" +
            "refresh[-_]?token|client[-_]?secret|private[-_]?key|bearer|" +
            "token|secret|password|passwd|auth|credential|dsn|" +
            "connection[-_]?string|database[-_]?url|db[-_]?url|headers?)[a-z0-9_-]*|" +
            "(?:[a-z0-9_-]*[-_])?(?:key|pwd|pat|sig|signature|cookie|session)(?:[-_][a-z0-9_-]*)?)|(?-i:-H))\$"
    )

    private val SENSITIVE_ENV_STYLE_ARG: Pattern = Pattern.compile(
        "(?i)^([A-Za-z_][A-Za-z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|PAT|AUTH|CREDENTIAL|COOKIE|SESSION|SIGNATURE)[A-Za-z0-9_]*=)(.+)\$"
    )

    private val DATABASE_URI_PATTERN: Pattern = Pattern.compile(
        "(?i)^(postgres(?:ql)?|mysql|mariadb|mongodb(?:\\+srv)?|rediss?|amqps?|mssql|sqlserver)://.+\$"
    )

    private val EMBEDDED_DATABASE_URI_PATTERN: Pattern = Pattern.compile(
        "(?i)(postgres(?:ql)?|mysql|mariadb|mongodb(?:\\+srv)?|rediss?|amqps?|mssql|sqlserver)://[^\\s\"']+"
    )

    private val EMBEDDED_WEB_URL_PATTERN: Pattern = Pattern.compile(
        "(?i)(?:https?|wss?)://[^\\s\"'<>}\\]]+"
    )

    private val URI_USERINFO_PATTERN: Pattern = Pattern.compile(
        "(?i)^([a-z][a-z0-9+.-]*://)([^/?#\\s]+)@(.*)\$"
    )

    private val EMBEDDED_URI_USERINFO_PATTERN: Pattern = Pattern.compile(
        "(?i)([a-z][a-z0-9+.-]*://)([^/?#\\s]+)@"
    )

    private val AUTH_HEADER_PATTERN: Pattern = Pattern.compile(
        "(?i)^((?:(?:proxy-)?authorization|cookie|set-cookie|x-[a-z0-9_-]*(?:key|token|secret|auth)[a-z0-9_-]*)\\s*:\\s*)(.+)\$"
    )

    private val BEARER_TOKEN_PATTERN: Pattern = Pattern.compile(
        "(?i)(\\bBearer\\s+)([^\\s,;]+)"
    )

    private val SENSITIVE_QUERY_KEY_PATTERN: Pattern = Pattern.compile(
        "(?i)(?:key|token|secret|auth|password|passwd|pwd|pat|sig|signature|credential|bearer|session|cookie)"
    )

    private val JSON_SYNTAX_CHAR_POS: Pattern = Pattern.compile("at character (\\d+)")

    internal fun interface WarnLogger {
        fun warn(message: String)
    }

    @Volatile
    @JvmField
    internal var testWarnLogger: WarnLogger? = null

    @JvmStatic
    internal fun getMcpConfigFile(filesDir: File?): File {
        return File(filesDir, ".gemini/config/mcp_config.json")
    }

    @JvmStatic
    internal fun safeOptString(obj: JSONObject?, key: String?, fallback: String): String {
        if (obj == null || key == null || !obj.has(key) || obj.isNull(key)) {
            return fallback
        }
        val v = obj.opt(key)
        return if (v is String) v else fallback
    }

    /**
     * Populates `mcpServers` and redacted `mcpDetails` on [outResp].
     * Never exposes raw `env`, `headers`, inline secret args, or secret query params.
     */
    @JvmStatic
    @Throws(JSONException::class)
    internal fun appendInstalledMcpFields(filesDir: File?, outResp: JSONObject) {
        val serverIds = JSONArray()
        val details = JSONArray()
        if (filesDir == null) {
            outResp.put("mcpServers", serverIds)
            outResp.put("mcpDetails", details)
            return
        }
        synchronized(MCP_CONFIG_LOCK) {
            val configFile = getMcpConfigFile(filesDir)
            if (!configFile.isFile) {
                outResp.put("mcpServers", serverIds)
                outResp.put("mcpDetails", details)
                return
            }
            try {
                val root = readConfigObjectOrEmpty(configFile, false)
                val servers = root.optJSONObject("mcpServers")
                if (servers != null) {
                    val ids = ArrayList<String>()
                    val it: Iterator<*> = servers.keys()
                    while (it.hasNext()) {
                        val id = it.next().toString()
                        if (servers.optJSONObject(id) != null) {
                            ids.add(id)
                        }
                    }
                    ids.sort()
                    for (id in ids) {
                        val entry = servers.optJSONObject(id) ?: continue
                        serverIds.put(id)
                        details.put(buildRedactedMcpDetail(id, entry))
                    }
                }
            } catch (e: JSONException) {
                logWarn("Failed reading mcp_config.json: ${sanitizeJsonParseError(e)}")
            } catch (e: Exception) {
                logWarn("Failed reading mcp_config.json (${e.javaClass.simpleName})")
            }
        }
        outResp.put("mcpServers", serverIds)
        outResp.put("mcpDetails", details)
    }

    /**
     * Synchronous handler for `kind == "mcp"` requests routed via
     * [CatalogueManager.installAsync].
     */
    @JvmStatic
    internal fun handleMcpRequest(filesDir: File?, req: JSONObject?): String {
        if (filesDir == null) {
            return errorResponse("App files directory unavailable")
        }
        if (req == null) {
            return errorResponse("Empty MCP request")
        }
        val rawId = safeOptString(req, "id", "")
        if (!isValidMcpId(rawId)) {
            return errorResponse("Invalid MCP server id")
        }
        val id = rawId
        var action = safeOptString(req, "mcpAction", "install").trim().lowercase(Locale.US)
        if (action.isEmpty()) {
            action = "install"
        }

        synchronized(MCP_CONFIG_LOCK) {
            return try {
                when (action) {
                    "install" -> handleInstallOrUpdate(filesDir, id, req)
                    "toggle" -> handleToggle(filesDir, id, req)
                    "uninstall" -> handleUninstall(filesDir, id)
                    else -> errorResponse("Unsupported mcpAction: $action")
                }
            } catch (e: IllegalArgumentException) {
                errorResponse(e.message)
            } catch (e: JSONException) {
                val safeDetail = sanitizeJsonParseError(e)
                logWarn("MCP action $action failed for $id: $safeDetail")
                errorResponse("MCP operation failed: $safeDetail")
            } catch (e: Exception) {
                val errMsg = e.message
                val safeMsg = if (e is IOException && !errMsg.isNullOrEmpty()) {
                    errMsg
                } else {
                    e.javaClass.simpleName
                }
                logWarn("MCP action $action failed for $id: $safeMsg")
                val msg = e.message
                errorResponse(if (!msg.isNullOrEmpty()) msg else "MCP operation failed")
            }
        }
    }

    @Throws(IOException::class, JSONException::class)
    private fun handleInstallOrUpdate(filesDir: File, id: String, req: JSONObject): String {
        val configFile = getMcpConfigFile(filesDir)
        val root = readConfigObjectOrEmpty(configFile, true)
        val servers = getOrCreateServersObject(root)
        val existing = servers.optJSONObject(id)
        val updated = if (existing != null) deepCopyObject(existing) else JSONObject()

        var transport = safeOptString(req, "transport", "").trim().lowercase(Locale.US)
        if (transport.isEmpty()) {
            val probeUrl = safeOptString(req, "serverUrl", "").trim()
            val probeCmd = safeOptString(req, "command", "").trim()
            transport = when {
                probeUrl.isNotEmpty() -> "remote"
                probeCmd.isNotEmpty() -> "stdio"
                else -> throw IllegalArgumentException("Missing MCP transport (expected stdio or remote)")
            }
        }

        when (transport) {
            "remote" -> {
                val serverUrl = validateMcpServerUrl(safeOptString(req, "serverUrl", ""))
                val existingHeaders = existing?.optJSONObject("headers")
                val mergedHeaders = mergeSecretMap(
                    existingHeaders,
                    req,
                    "headers",
                    "clearHeaderKeys",
                    VALID_HEADER_KEY_PATTERN,
                    "header"
                )

                // Clean stdio-only & legacy url keys; preserve extra/unknown fields.
                updated.remove("command")
                updated.remove("args")
                updated.remove("env")
                updated.remove("cwd")
                updated.remove("url")
                updated.put("serverUrl", serverUrl)
                if (mergedHeaders.length() > 0) {
                    updated.put("headers", mergedHeaders)
                } else {
                    updated.remove("headers")
                }
            }
            "stdio" -> {
                val command = validateMcpCommand(filesDir, safeOptString(req, "command", ""))
                val existingArgs = existing?.optJSONArray("args")
                val mergedArgs = mergeArgs(existingArgs, req)

                val existingEnv = existing?.optJSONObject("env")
                val mergedEnv = mergeSecretMap(
                    existingEnv,
                    req,
                    "env",
                    "clearEnvKeys",
                    VALID_ENV_KEY_PATTERN,
                    "env"
                )

                // Clean remote-only & legacy url keys if converting from remote -> stdio; preserve extra/unknown fields.
                updated.remove("serverUrl")
                updated.remove("url")
                updated.remove("headers")
                updated.put("command", command)
                if (mergedArgs != null) {
                    updated.put("args", mergedArgs)
                }
                if (mergedEnv.length() > 0) {
                    updated.put("env", mergedEnv)
                } else {
                    updated.remove("env")
                }

                if (req.has("cwd")) {
                    if (req.isNull("cwd")) {
                        updated.remove("cwd")
                    } else {
                        val cwdObj = req.opt("cwd")
                        if (cwdObj !is String) {
                            throw IllegalArgumentException("Invalid cwd value")
                        }
                        val cwd = validateCwd(cwdObj)
                        if (cwd.isNotEmpty()) {
                            updated.put("cwd", cwd)
                        } else {
                            updated.remove("cwd")
                        }
                    }
                }
            }
            else -> throw IllegalArgumentException("Unsupported MCP transport: $transport")
        }

        if (req.has("disabled") && !req.isNull("disabled")) {
            val dObj = req.opt("disabled")
            if (dObj !is Boolean) {
                throw IllegalArgumentException("disabled must be a boolean")
            }
            updated.put("disabled", dObj)
        }

        servers.put(id, updated)
        root.put("mcpServers", servers)
        writeMcpConfigAtomically(configFile, root.toString(2) + "\n")

        return successResponse("install", id, buildRedactedMcpDetail(id, updated))
    }

    @Throws(IOException::class, JSONException::class)
    private fun handleToggle(filesDir: File, id: String, req: JSONObject): String {
        if (!req.has("enabled") || req.isNull("enabled") || req.opt("enabled") !is Boolean) {
            throw IllegalArgumentException("Toggle requires boolean 'enabled' field")
        }
        val enabled = req.opt("enabled") as Boolean

        val configFile = getMcpConfigFile(filesDir)
        if (!configFile.isFile) {
            throw IllegalArgumentException("MCP server not found: $id")
        }
        val root = readConfigObjectOrEmpty(configFile, true)
        val servers = getOrCreateServersObject(root)
        val existing = servers.optJSONObject(id)
            ?: throw IllegalArgumentException("MCP server not found: $id")

        val updated = deepCopyObject(existing)
        updated.put("disabled", !enabled)
        servers.put(id, updated)
        root.put("mcpServers", servers)
        writeMcpConfigAtomically(configFile, root.toString(2) + "\n")

        return successResponse("toggle", id, buildRedactedMcpDetail(id, updated))
    }

    @Throws(IOException::class, JSONException::class)
    private fun handleUninstall(filesDir: File, id: String): String {
        val configFile = getMcpConfigFile(filesDir)
        if (!configFile.isFile) {
            return successResponse("uninstall", id, null)
        }
        val root = readConfigObjectOrEmpty(configFile, true)
        val servers = root.optJSONObject("mcpServers")
        if (servers != null && servers.has(id)) {
            servers.remove(id)
            root.put("mcpServers", servers)
            writeMcpConfigAtomically(configFile, root.toString(2) + "\n")
        }
        return successResponse("uninstall", id, null)
    }

    @JvmStatic
    internal fun isValidMcpId(id: String?): Boolean {
        if (id.isNullOrEmpty() || id.length > 64) {
            return false
        }
        if (containsControlChar(id) || id.contains("..")) {
            return false
        }
        if (FORBIDDEN_KEYS.contains(id.lowercase(Locale.US))) {
            return false
        }
        return VALID_ID_PATTERN.matcher(id).matches()
    }

    @JvmStatic
    @Throws(IOException::class)
    internal fun validateMcpCommand(filesDir: File?, rawCommand: String?): String {
        if (rawCommand.isNullOrEmpty()) {
            throw IllegalArgumentException("Missing MCP command")
        }
        if (containsControlChar(rawCommand)) {
            throw IllegalArgumentException("MCP command contains control characters")
        }
        val cmd = rawCommand.trim()
        if (cmd.isEmpty() || cmd.length > MAX_COMMAND_LENGTH) {
            throw IllegalArgumentException("Invalid MCP command length")
        }
        val isWindowsAbsPath = File.separatorChar == '\\' &&
            cmd.length >= 3 &&
            cmd[0].isLetter() &&
            cmd[1] == ':' &&
            (cmd[2] == '\\' || cmd[2] == '/')
        for (i in 0 until cmd.length) {
            val c = cmd[i]
            if (c.code <= 0x20 || c.code == 0x7f ||
                c == ';' || c == '|' || c == '&' || c == '$' || c == '`' ||
                c == '(' || c == ')' || c == '<' || c == '>' || c == '*' ||
                c == '?' || c == '\'' || c == '"' || (c == '\\' && !isWindowsAbsPath)
            ) {
                throw IllegalArgumentException("MCP command contains unsafe characters")
            }
        }
        if (ALLOWED_BARE_COMMANDS.contains(cmd)) {
            return cmd
        }
        if ((!cmd.startsWith("/") && !isWindowsAbsPath) ||
            cmd.endsWith("/") ||
            (isWindowsAbsPath && cmd.endsWith("\\")) ||
            cmd.contains("..")
        ) {
            throw IllegalArgumentException("MCP command is not allowlisted: $cmd")
        }
        if (filesDir == null) {
            throw IllegalArgumentException("Cannot validate absolute MCP command path")
        }
        val cmdFile = File(cmd)
        val baseName = cmdFile.name.lowercase(Locale.US)
        if (baseName.isEmpty() || BLOCKED_SHELL_NAMES.contains(baseName)) {
            throw IllegalArgumentException("Shell commands are not allowed for MCP: $baseName")
        }
        val canonCmd = PathSafety.canonicalFile(cmdFile)
        val canonBase = canonCmd.name.lowercase(Locale.US)
        if (canonBase.isEmpty() || BLOCKED_SHELL_NAMES.contains(canonBase)) {
            throw IllegalArgumentException("Resolved shell command is not allowed for MCP")
        }
        if (canonCmd.isDirectory) {
            throw IllegalArgumentException("MCP command must not be a directory")
        }

        val usrBin = File(filesDir, "usr/bin")
        val runtimeBin = File(filesDir, "runtime/bin")
        val inUsrBin = PathSafety.isInside(usrBin, cmdFile) &&
            canonCmd != PathSafety.canonicalFile(usrBin)
        val inRuntimeBin = PathSafety.isInside(runtimeBin, cmdFile) &&
            canonCmd != PathSafety.canonicalFile(runtimeBin)
        if (!inUsrBin && !inRuntimeBin) {
            throw IllegalArgumentException("MCP command path outside allowed bin directories")
        }
        return cmd
    }

    @JvmStatic
    internal fun validateMcpServerUrl(rawUrl: String?): String {
        if (rawUrl.isNullOrEmpty()) {
            throw IllegalArgumentException("Missing MCP serverUrl")
        }
        if (containsControlChar(rawUrl)) {
            throw IllegalArgumentException("MCP serverUrl contains control characters")
        }
        val u = rawUrl.trim()
        if (u.isEmpty() || u.length > MAX_URL_LENGTH) {
            throw IllegalArgumentException("Invalid MCP serverUrl length")
        }
        for (i in 0 until u.length) {
            val c = u[i]
            if (c.code <= 0x20 || c.code == 0x7f || c == '\\') {
                throw IllegalArgumentException("MCP serverUrl contains unsafe characters")
            }
        }

        val uri = try {
            URI(u)
        } catch (_: Exception) {
            throw IllegalArgumentException("Invalid MCP serverUrl format")
        }
        val scheme = uri.scheme
            ?: throw IllegalArgumentException("MCP serverUrl missing scheme")
        val lowerScheme = scheme.lowercase(Locale.US)
        if ("https" != lowerScheme && "http" != lowerScheme) {
            throw IllegalArgumentException("Only HTTPS (or loopback HTTP) MCP serverUrl is allowed")
        }
        if (uri.rawUserInfo != null) {
            throw IllegalArgumentException("Embedded credentials in MCP serverUrl are not allowed")
        }
        val host = uri.host
        if (host == null || host.trim().isEmpty() || host.length > 253) {
            throw IllegalArgumentException("Invalid host in MCP serverUrl")
        }
        val lowerHost = host.lowercase(Locale.US)
        if ("http" == lowerScheme && !LOOPBACK_HOSTS.contains(lowerHost)) {
            throw IllegalArgumentException("HTTP MCP serverUrl is only allowed for localhost/127.0.0.1")
        }
        val port = uri.port
        if (port != -1 && (port < 1 || port > 65535)) {
            throw IllegalArgumentException("Invalid port in MCP serverUrl")
        }

        try {
            val parsedUrl = uri.toURL()
            if (parsedUrl.userInfo != null) {
                throw IllegalArgumentException("Embedded credentials in MCP serverUrl are not allowed")
            }
            val urlHost = parsedUrl.host
            if (urlHost == null || lowerHost != urlHost.lowercase(Locale.US)) {
                throw IllegalArgumentException("Inconsistent host in MCP serverUrl")
            }
        } catch (e: IllegalArgumentException) {
            throw e
        } catch (_: Exception) {
            throw IllegalArgumentException("Invalid MCP serverUrl")
        }
        return u
    }

    @JvmStatic
    internal fun validateCwd(rawCwd: String?): String {
        if (rawCwd == null) {
            return ""
        }
        if (containsControlChar(rawCwd)) {
            throw IllegalArgumentException("MCP cwd contains control characters")
        }
        val cwd = rawCwd.trim()
        if (cwd.isEmpty()) {
            return ""
        }
        if (cwd.length > MAX_CWD_LENGTH) {
            throw IllegalArgumentException("MCP cwd exceeds maximum length")
        }
        if (!cwd.startsWith("/") || cwd.indexOf('\\') >= 0) {
            throw IllegalArgumentException("MCP cwd must be an absolute path")
        }
        val parts = cwd.split('/')
        val normalized = StringBuilder()
        for (seg in parts) {
            if (seg.isEmpty()) {
                continue
            }
            if ("." == seg || ".." == seg) {
                throw IllegalArgumentException("MCP cwd must be a normalized path without '.' or '..'")
            }
            normalized.append('/').append(seg)
        }
        return if (normalized.length == 0) "/" else normalized.toString()
    }

    @Throws(JSONException::class)
    private fun mergeArgs(existingArgs: JSONArray?, req: JSONObject): JSONArray? {
        if (!req.has("args") || req.isNull("args")) {
            return if (existingArgs != null) JSONArray(existingArgs.toString()) else null
        }
        val rawObj = req.opt("args")
        if (rawObj !is JSONArray) {
            throw IllegalArgumentException("MCP args must be an array")
        }
        if (rawObj.length() > MAX_ARGS_COUNT) {
            throw IllegalArgumentException("MCP args exceeds maximum count ($MAX_ARGS_COUNT)")
        }
        val out = JSONArray()
        for (i in 0 until rawObj.length()) {
            if (rawObj.isNull(i) || rawObj.opt(i) !is String) {
                throw IllegalArgumentException("MCP arg at index $i must be a string")
            }
            val arg = rawObj.getString(i)
            if (arg.length > MAX_ARG_LENGTH) {
                throw IllegalArgumentException("MCP arg at index $i exceeds maximum length")
            }
            if (containsControlChar(arg)) {
                throw IllegalArgumentException("MCP arg at index $i contains control characters")
            }
            if (KEEP_EXISTING_SENTINEL == arg) {
                if (existingArgs != null && i < existingArgs.length() &&
                    !existingArgs.isNull(i) && existingArgs.opt(i) is String
                ) {
                    out.put(existingArgs.getString(i))
                } else {
                    throw IllegalArgumentException(
                        "Cannot keep existing argument at index $i: no existing value"
                    )
                }
            } else if (arg.endsWith("=$KEEP_EXISTING_SENTINEL")) {
                val prefix = arg.substring(0, arg.length - KEEP_EXISTING_SENTINEL.length)
                if (existingArgs != null && i < existingArgs.length() &&
                    !existingArgs.isNull(i) && existingArgs.opt(i) is String &&
                    existingArgs.getString(i).startsWith(prefix)
                ) {
                    out.put(existingArgs.getString(i))
                } else {
                    throw IllegalArgumentException(
                        "Cannot keep existing flag argument at index $i: no matching existing value"
                    )
                }
            } else if (arg.contains(KEEP_EXISTING_SENTINEL)) {
                throw IllegalArgumentException("Invalid keep-existing sentinel in arg at index $i")
            } else {
                out.put(arg)
            }
        }
        return out
    }

    @Throws(JSONException::class)
    private fun mergeSecretMap(
        existingMap: JSONObject?,
        req: JSONObject,
        mapKey: String,
        clearKeysField: String,
        keyPattern: Pattern,
        label: String
    ): JSONObject {
        val merged = if (existingMap != null) deepCopyObject(existingMap) else JSONObject()

        val cleared = HashSet<String>()
        if (req.has(clearKeysField) && !req.isNull(clearKeysField)) {
            val clearObj = req.opt(clearKeysField)
            if (clearObj !is JSONArray) {
                throw IllegalArgumentException("$clearKeysField must be an array")
            }
            for (i in 0 until clearObj.length()) {
                if (clearObj.isNull(i) || clearObj.opt(i) !is String) {
                    continue
                }
                val ck = clearObj.getString(i)
                merged.remove(ck)
                cleared.add(ck)
            }
        }

        if (req.has(mapKey) && !req.isNull(mapKey)) {
            val incomingObj = req.opt(mapKey)
            if (incomingObj !is JSONObject) {
                throw IllegalArgumentException("MCP $mapKey must be an object")
            }
            val it: Iterator<*> = incomingObj.keys()
            while (it.hasNext()) {
                val key = it.next().toString()
                if (containsControlChar(key) ||
                    FORBIDDEN_KEYS.contains(key.lowercase(Locale.US)) ||
                    !keyPattern.matcher(key).matches()
                ) {
                    throw IllegalArgumentException("Invalid MCP $label key: $key")
                }
                if ("env" == mapKey && isDangerousEnvKey(key)) {
                    throw IllegalArgumentException("Dangerous MCP env key is not allowed: $key")
                }
                if (incomingObj.isNull(key) || incomingObj.opt(key) !is String) {
                    throw IllegalArgumentException("MCP $label value must be a string for $key")
                }
                val valStr = incomingObj.getString(key)
                if (valStr.length > MAX_VALUE_LENGTH) {
                    throw IllegalArgumentException("MCP $label value exceeds maximum length for $key")
                }
                if (valStr.indexOf('\u0000') >= 0 || valStr.indexOf('\r') >= 0 || valStr.indexOf('\n') >= 0) {
                    throw IllegalArgumentException("MCP $label value contains control characters for $key")
                }
                if (valStr.isEmpty() || KEEP_EXISTING_SENTINEL == valStr) {
                    if (existingMap != null && existingMap.has(key) && !existingMap.isNull(key) &&
                        !cleared.contains(key)
                    ) {
                        merged.put(key, safeOptString(existingMap, key, ""))
                    } else {
                        merged.remove(key)
                    }
                } else {
                    merged.put(key, valStr)
                }
            }
        }

        if (merged.length() > MAX_MAP_ENTRIES) {
            throw IllegalArgumentException("MCP $mapKey exceeds maximum count ($MAX_MAP_ENTRIES)")
        }
        return merged
    }

    @JvmStatic
    @Throws(JSONException::class)
    internal fun buildRedactedMcpDetail(id: String, entry: JSONObject): JSONObject {
        val detail = JSONObject()
        val explicitName = safeOptString(entry, "name", "").trim()
        val name = if (explicitName.isEmpty()) id else explicitName
        var rawServerUrl = safeOptString(entry, "serverUrl", "").trim()
        if (rawServerUrl.isEmpty()) {
            rawServerUrl = safeOptString(entry, "url", "").trim()
        }
        val command = safeOptString(entry, "command", "").trim()
        val transport = if (rawServerUrl.isNotEmpty()) "remote" else "stdio"

        val redactedUrl = if (rawServerUrl.isEmpty()) "" else redactServerUrl(rawServerUrl)
        val redactedArgs = redactArgs(entry.optJSONArray("args"))

        val envKeys = ArrayList<String>()
        var envConfiguredCount = 0
        val envObj = entry.optJSONObject("env")
        if (envObj != null) {
            val it: Iterator<*> = envObj.keys()
            while (it.hasNext()) {
                val k = it.next().toString()
                envKeys.add(k)
                val v = safeOptString(envObj, k, "")
                if (v.isNotEmpty()) {
                    envConfiguredCount++
                }
            }
            envKeys.sort()
        }

        val headerKeys = ArrayList<String>()
        var headerConfiguredCount = 0
        val headersObj = entry.optJSONObject("headers")
        if (headersObj != null) {
            val it: Iterator<*> = headersObj.keys()
            while (it.hasNext()) {
                val k = it.next().toString()
                headerKeys.add(k)
                val v = safeOptString(headersObj, k, "")
                if (v.isNotEmpty()) {
                    headerConfiguredCount++
                }
            }
            headerKeys.sort()
        }

        val disabledTools = JSONArray()
        val rawDisabledTools = entry.optJSONArray("disabledTools")
        if (rawDisabledTools != null) {
            for (i in 0 until rawDisabledTools.length()) {
                if (!rawDisabledTools.isNull(i) && rawDisabledTools.opt(i) is String) {
                    disabledTools.put(rawDisabledTools.getString(i))
                }
            }
        }

        val redactedArgsList = ArrayList<String>(redactedArgs.length())
        for (i in 0 until redactedArgs.length()) {
            redactedArgsList.add(redactedArgs.optString(i, ""))
        }
        val explicitCategory = safeOptString(entry, "category", "").trim()
        val tags = CatalogueManager.extractManifestTags(entry)
        val category = CatalogueManager.detectCategory(
            explicitCategory,
            id,
            name,
            "",
            tags,
            command,
            redactedArgsList,
            redactedUrl,
            null,
            null,
            safeOptString(entry, "description", "")
        )

        detail.put("id", id)
        detail.put("name", name)
        detail.put("transport", transport)
        detail.put("command", command)
        detail.put("args", redactedArgs)
        detail.put("serverUrl", redactedUrl)
        detail.put("disabled", entry.optBoolean("disabled", false))
        detail.put("disabledTools", disabledTools)
        detail.put("envKeys", toJsonArray(envKeys))
        detail.put("headerKeys", toJsonArray(headerKeys))
        detail.put("envConfiguredCount", envConfiguredCount)
        detail.put("headerConfiguredCount", headerConfiguredCount)
        detail.put("category", category)
        detail.put("tags", toJsonArray(tags))
        return detail
    }

    @JvmStatic
    internal fun redactArgs(rawArgs: JSONArray?): JSONArray {
        val out = JSONArray()
        if (rawArgs == null) {
            return out
        }
        var redactNextValue = false
        for (i in 0 until rawArgs.length()) {
            if (rawArgs.isNull(i) || rawArgs.opt(i) !is String) {
                redactNextValue = false
                continue
            }
            val arg = rawArgs.optString(i, "")
            if (redactNextValue) {
                redactNextValue = false
                if (!arg.startsWith("--")) {
                    out.put(REDACTED_PLACEHOLDER)
                    continue
                }
            }
            if (SENSITIVE_FLAG_NAME.matcher(arg).matches()) {
                redactNextValue = true
                out.put(arg)
                continue
            }
            out.put(redactSingleArg(arg))
        }
        return out
    }

    private inline fun replaceMatches(
        input: String,
        pattern: Pattern,
        appendReplacement: (StringBuilder, Matcher) -> Unit
    ): String {
        val m = pattern.matcher(input)
        if (!m.find()) {
            return input
        }
        val sb = StringBuilder(input.length)
        var lastEnd = 0
        do {
            sb.append(input, lastEnd, m.start())
            appendReplacement(sb, m)
            lastEnd = m.end()
        } while (m.find())
        sb.append(input, lastEnd, input.length)
        return sb.toString()
    }

    @JvmStatic
    internal fun redactSingleArg(arg: String?): String {
        if (arg.isNullOrEmpty()) {
            return ""
        }
        val flagEq = SENSITIVE_FLAG_EQUALS.matcher(arg)
        if (flagEq.matches()) {
            return (flagEq.group(1) ?: "") + REDACTED_PLACEHOLDER
        }
        val dbUri = DATABASE_URI_PATTERN.matcher(arg)
        if (dbUri.matches()) {
            return (dbUri.group(1) ?: "") + "://" + REDACTED_PLACEHOLDER
        }
        val envStyle = SENSITIVE_ENV_STYLE_ARG.matcher(arg)
        if (envStyle.matches()) {
            return (envStyle.group(1) ?: "") + REDACTED_PLACEHOLDER
        }
        val authHdr = AUTH_HEADER_PATTERN.matcher(arg)
        if (authHdr.matches()) {
            return (authHdr.group(1) ?: "") + REDACTED_PLACEHOLDER
        }
        if (URI_USERINFO_PATTERN.matcher(arg).matches()) {
            return redactServerUrl(arg)
        }
        if (startsWithWebSchemeIgnoreCase(arg)) {
            return redactServerUrl(arg)
        }
        if (arg.startsWith("-")) {
            val eq = arg.indexOf('=')
            if (eq > 1 && eq + 1 < arg.length) {
                val prefix = arg.substring(0, eq + 1)
                val rhs = arg.substring(eq + 1)
                if (DATABASE_URI_PATTERN.matcher(rhs).matches() ||
                    URI_USERINFO_PATTERN.matcher(rhs).matches() ||
                    startsWithWebSchemeIgnoreCase(rhs)
                ) {
                    return prefix + redactServerUrl(rhs)
                }
            }
        }
        var result = arg
        result = replaceMatches(result, EMBEDDED_DATABASE_URI_PATTERN) { sb, m ->
            sb.append(m.group(1)).append("://").append(REDACTED_PLACEHOLDER)
        }
        result = replaceMatches(result, EMBEDDED_WEB_URL_PATTERN) { sb, m ->
            sb.append(redactServerUrl(m.group()))
        }
        result = replaceMatches(result, EMBEDDED_URI_USERINFO_PATTERN) { sb, m ->
            sb.append(m.group(1)).append(REDACTED_PLACEHOLDER).append('@')
        }
        result = replaceMatches(result, BEARER_TOKEN_PATTERN) { sb, m ->
            sb.append(m.group(1)).append(REDACTED_PLACEHOLDER)
        }
        return result
    }

    @JvmStatic
    internal fun isDangerousEnvKey(key: String?): Boolean {
        if (key.isNullOrEmpty()) {
            return false
        }
        return DANGEROUS_ENV_KEYS.contains(key) ||
            key.startsWith("LD_") ||
            key.startsWith("DYLD_") ||
            key.startsWith("PYTHON")
    }

    @JvmStatic
    internal fun sanitizeJsonParseError(e: JSONException?): String {
        if (e == null) {
            return "malformed JSON (JSONException)"
        }
        val rawMsg = e.message
        if (rawMsg != null) {
            val m = JSON_SYNTAX_CHAR_POS.matcher(rawMsg)
            if (m.find()) {
                return "malformed JSON (JSONException at character ${m.group(1)})"
            }
        }
        return "malformed JSON (${e.javaClass.simpleName})"
    }

    private fun startsWithWebSchemeIgnoreCase(s: String?): Boolean {
        if (s == null) {
            return false
        }
        return s.regionMatches(0, "https://", 0, 8, ignoreCase = true) ||
            s.regionMatches(0, "http://", 0, 7, ignoreCase = true) ||
            s.regionMatches(0, "wss://", 0, 6, ignoreCase = true) ||
            s.regionMatches(0, "ws://", 0, 5, ignoreCase = true)
    }

    @JvmStatic
    internal fun redactServerUrl(rawUrl: String?): String {
        if (rawUrl.isNullOrEmpty()) {
            return ""
        }
        val dbUri = DATABASE_URI_PATTERN.matcher(rawUrl)
        if (dbUri.matches()) {
            return (dbUri.group(1) ?: "") + "://" + REDACTED_PLACEHOLDER
        }

        var working: String = rawUrl
        // Strip/mask embedded userinfo before splitting query/fragment
        val userInfo = URI_USERINFO_PATTERN.matcher(working)
        if (userInfo.matches()) {
            working = (userInfo.group(1) ?: "") + REDACTED_PLACEHOLDER + "@" + (userInfo.group(3) ?: "")
        }

        var fragment = ""
        val hashIdx = working.indexOf('#')
        if (hashIdx >= 0) {
            fragment = working.substring(hashIdx + 1)
            working = working.substring(0, hashIdx)
            fragment = if (fragment.isNotEmpty()) {
                "#" + redactQueryLikeParams(fragment)
            } else {
                "#"
            }
        }

        val qIdx = working.indexOf('?')
        if (qIdx < 0) {
            return working + fragment
        }
        val base = working.substring(0, qIdx)
        val query = working.substring(qIdx + 1)
        return base + "?" + redactQueryLikeParams(query) + fragment
    }

    private fun redactQueryLikeParams(query: String?): String {
        if (query.isNullOrEmpty()) {
            return ""
        }
        val parts = query.split('&')
        val sb = StringBuilder()
        for (i in parts.indices) {
            if (i > 0) {
                sb.append('&')
            }
            val part = parts[i]
            val eq = part.indexOf('=')
            if (eq > 0) {
                val k = part.substring(0, eq)
                if (SENSITIVE_QUERY_KEY_PATTERN.matcher(k).find()) {
                    sb.append(k).append('=').append(REDACTED_PLACEHOLDER)
                } else {
                    sb.append(part)
                }
            } else {
                sb.append(part)
            }
        }
        return sb.toString()
    }

    /**
     * Atomically writes `mcp_config.json` with strict `0600` permissions:
     * creates sibling temp file, applies `Os.chmod(tmp, 0600)` + Java owner-only fallback
     * BEFORE writing bytes, flushes + fsyncs, re-applies `0600`, renames atomically,
     * and deletes temp on any failure.
     */
    @JvmStatic
    @Throws(IOException::class)
    internal fun writeMcpConfigAtomically(target: File, content: String) {
        val parent = target.parentFile
        if (parent != null && !parent.isDirectory && !parent.mkdirs()) {
            throw IOException("Cannot create MCP config directory: $parent")
        }
        val tmp = File(parent, "${target.name}.${UUID.randomUUID()}.tmp")
        var renamed = false
        try {
            if (!tmp.createNewFile()) {
                throw IOException("Temp MCP config file already exists: ${tmp.name}")
            }
            // Enforce owner-only 0600 BEFORE writing any secret bytes
            applyOwnerOnly0600(tmp)

            val bytes = content.toByteArray(StandardCharsets.UTF_8)
            FileOutputStream(tmp).use { out ->
                out.write(bytes)
                out.flush()
                out.fd.sync()
            }

            // Re-apply 0600 before atomic replace
            applyOwnerOnly0600(tmp)

            if (!replaceFileAtomically(tmp, target)) {
                throw IOException("Atomic rename failed for ${target.name}")
            }
            renamed = true
        } finally {
            if (!renamed && tmp.exists()) {
                tmp.delete()
            }
        }
    }

    private class NioMoveHandles(
        val toPath: Method,
        val move: Method,
        val atomicReplaceOptions: Any,
        val replaceOptions: Any
    )

    private val nioMoveHandles: NioMoveHandles? by lazy {
        try {
            val filesClass = Class.forName("java.nio.file.Files")
            val pathClass = Class.forName("java.nio.file.Path")
            val copyOptionClass = Class.forName("java.nio.file.CopyOption")
            val stdCopyOptionClass = Class.forName("java.nio.file.StandardCopyOption")
            val constants = stdCopyOptionClass.enumConstants
            var atomicMove: Any? = null
            var replaceExisting: Any? = null
            if (constants != null) {
                for (c in constants) {
                    if (c is Enum<*>) {
                        when (c.name) {
                            "ATOMIC_MOVE" -> atomicMove = c
                            "REPLACE_EXISTING" -> replaceExisting = c
                        }
                    }
                }
            }
            if (atomicMove == null || replaceExisting == null) return@lazy null
            val atomicOpts = ReflectArray.newInstance(copyOptionClass, 2)
            ReflectArray.set(atomicOpts, 0, atomicMove)
            ReflectArray.set(atomicOpts, 1, replaceExisting)
            val replaceOpts = ReflectArray.newInstance(copyOptionClass, 1)
            ReflectArray.set(replaceOpts, 0, replaceExisting)
            val toPath = File::class.java.getMethod("toPath")
            val move = filesClass.getMethod("move", pathClass, pathClass, atomicOpts.javaClass)
            NioMoveHandles(toPath, move, atomicOpts, replaceOpts)
        } catch (_: Throwable) {
            null
        }
    }

    private fun replaceFileAtomically(tmp: File, target: File): Boolean {
        if (tmp.renameTo(target)) {
            return true
        }
        // Windows File.renameTo fails when target exists; use reflective Files.move
        // (ATOMIC_MOVE + REPLACE_EXISTING, with REPLACE_EXISTING fallback) for API 24 compatibility.
        val handles = nioMoveHandles ?: return false
        try {
            val src = handles.toPath.invoke(tmp)
            val dst = handles.toPath.invoke(target)
            handles.move.invoke(null, src, dst, handles.atomicReplaceOptions)
            return true
        } catch (_: Throwable) {
        }
        return try {
            val src = handles.toPath.invoke(tmp)
            val dst = handles.toPath.invoke(target)
            handles.move.invoke(null, src, dst, handles.replaceOptions)
            true
        } catch (_: Throwable) {
            false
        }
    }

    private fun applyOwnerOnly0600(file: File) {
        var chmodSucceeded = false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                Os.chmod(file.absolutePath, MODE_0600)
                chmodSucceeded = true
            } catch (_: Throwable) {
            }
        }
        if (!chmodSucceeded) {
            // Clear all group/other/exec bits first, then grant owner read+write only (0600)
            file.setReadable(false, false)
            file.setWritable(false, false)
            file.setExecutable(false, false)
            file.setReadable(true, true)
            file.setWritable(true, true)
        }
    }

    @Throws(IOException::class, JSONException::class)
    private fun readConfigObjectOrEmpty(configFile: File, failOnCorrupt: Boolean): JSONObject {
        if (!configFile.isFile) {
            return JSONObject()
        }
        val raw = readBoundedUtf8Strict(configFile, MAX_MCP_CONFIG_BYTES)
        if (raw.trim().isEmpty()) {
            return JSONObject()
        }
        return try {
            JSONObject(raw)
        } catch (e: JSONException) {
            val safeDetail = sanitizeJsonParseError(e)
            if (failOnCorrupt) {
                throw IOException("Existing mcp_config.json is $safeDetail; refusing to overwrite")
            }
            throw JSONException("mcp_config.json is $safeDetail")
        }
    }

    @Throws(JSONException::class)
    private fun getOrCreateServersObject(root: JSONObject): JSONObject {
        if (!root.has("mcpServers") || root.isNull("mcpServers")) {
            val created = JSONObject()
            root.put("mcpServers", created)
            return created
        }
        val existing = root.opt("mcpServers")
        if (existing !is JSONObject) {
            throw IllegalArgumentException("Existing mcp_config.json has non-object mcpServers field")
        }
        return existing
    }

    @Throws(IOException::class)
    private fun readBoundedUtf8Strict(file: File, maxBytes: Int): String {
        val baos = ByteArrayOutputStream()
        val buf = ByteArray(8192)
        var total = 0
        BufferedInputStream(FileInputStream(file)).use { input ->
            var n: Int
            while (input.read(buf).also { n = it } != -1) {
                total += n
                if (total > maxBytes) {
                    throw IOException("mcp_config.json exceeds maximum allowed size")
                }
                baos.write(buf, 0, n)
            }
        }
        return String(baos.toByteArray(), StandardCharsets.UTF_8)
    }

    @Throws(JSONException::class)
    private fun deepCopyObject(src: JSONObject): JSONObject {
        return JSONObject(src.toString())
    }

    private fun containsControlChar(s: String?): Boolean {
        if (s == null) {
            return false
        }
        for (i in 0 until s.length) {
            val c = s[i].code
            if (c < 0x20 || c == 0x7f) {
                return true
            }
        }
        return false
    }

    private fun toJsonArray(items: List<String>): JSONArray {
        val arr = JSONArray()
        for (item in items) {
            arr.put(item)
        }
        return arr
    }

    private fun successResponse(action: String, id: String, mcpDetail: JSONObject?): String {
        val out = JSONObject()
        try {
            out.put("ok", true)
            out.put("sync", true)
            out.put("kind", "mcp")
            out.put("action", action)
            out.put("id", id)
            out.put("mcp", mcpDetail ?: JSONObject.NULL)
        } catch (_: Exception) {
        }
        return out.toString()
    }

    private fun errorResponse(error: String?): String {
        val out = JSONObject()
        try {
            out.put("ok", false)
            out.put("sync", true)
            out.put("kind", "mcp")
            out.put("error", error ?: "MCP request failed")
        } catch (_: Exception) {
        }
        return out.toString()
    }

    private fun logWarn(message: String) {
        val hook = testWarnLogger
        hook?.warn(message)
        try {
            Log.w(TAG, message)
        } catch (_: Throwable) {
            // Pure-JVM unit tests use android.jar stubs
        }
    }
}
