package com.paragrav.engine.opencode

import com.paragrav.ai.AiProfileStore
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.nio.charset.StandardCharsets
import java.util.Locale

/**
 * Non-destructively merges Paragrav's BYOK profiles, Local AI models, and MCP
 * servers into `~/.config/opencode/opencode.json`.
 *
 * User-owned top-level fields (`$schema`, `permission`, `instructions`, custom
 * `provider` entries, and OpenCode-only `mcp` keys) are preserved. The gateway
 * token is referenced via `"{env:PARAGRAV_GATEWAY_TOKEN}"` so raw secrets are
 * never persisted in `opencode.json`. Never log secret env/header values.
 */
object OpenCodeConfigSync {

    const val PROVIDER_BYOK_ID = "paragrav-byok"
    const val PROVIDER_LOCAL_ID = "paragrav-local"
    const val GATEWAY_TOKEN_ENV_REF = "{env:PARAGRAV_GATEWAY_TOKEN}"

    private val SAFE_MCP_ID = Regex("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$")

    data class ModelEntry(
        val id: String,
        val name: String = id
    )

    @JvmStatic
    @JvmOverloads
    fun syncFile(
        configFile: File,
        gatewayPort: Int,
        localAiPort: Int,
        byokModels: List<ModelEntry>,
        localModels: List<ModelEntry>,
        mcpServers: JSONObject? = null
    ): Boolean {
        return try {
            val existingText = if (configFile.isFile && configFile.canRead()) {
                configFile.readText(StandardCharsets.UTF_8)
            } else {
                ""
            }
            val existing = parseJsonSafe(existingText) ?: JSONObject()
            val merged = merge(existing, gatewayPort, localAiPort, byokModels, localModels, mcpServers)
            writePrivateJsonFile(configFile, merged)
            true
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    @JvmOverloads
    fun merge(
        existingInput: JSONObject?,
        gatewayPort: Int,
        localAiPort: Int,
        byokModels: List<ModelEntry>,
        localModels: List<ModelEntry>,
        mcpServers: JSONObject? = null
    ): JSONObject {
        val out = parseJsonSafe(existingInput?.toString() ?: "{}") ?: JSONObject()
        if (!out.has("\$schema")) {
            out.put("\$schema", "https://opencode.ai/config.json")
        }
        val providers = out.optJSONObject("provider") ?: JSONObject().also { out.put("provider", it) }

        if (byokModels.isNotEmpty()) {
            providers.put(
                PROVIDER_BYOK_ID,
                JSONObject().apply {
                    put("npm", "@ai-sdk/openai-compatible")
                    put("name", "Paragrav BYOK")
                    put(
                        "options",
                        JSONObject().apply {
                            put("baseURL", "http://127.0.0.1:${gatewayPort.coerceAtLeast(1)}/v1")
                            put("apiKey", GATEWAY_TOKEN_ENV_REF)
                        }
                    )
                    put("models", buildModelsObject(byokModels))
                }
            )
        } else {
            providers.remove(PROVIDER_BYOK_ID)
        }

        if (localModels.isNotEmpty()) {
            providers.put(
                PROVIDER_LOCAL_ID,
                JSONObject().apply {
                    put("npm", "@ai-sdk/openai-compatible")
                    put("name", "Paragrav Local AI")
                    put(
                        "options",
                        JSONObject().apply {
                            put("baseURL", "http://127.0.0.1:${localAiPort.coerceAtLeast(1)}/v1")
                            put("apiKey", "local")
                        }
                    )
                    put("models", buildModelsObject(localModels))
                }
            )
        } else {
            providers.remove(PROVIDER_LOCAL_ID)
        }

        mergeMcp(out, mcpServers)
        return out
    }

    /**
     * Non-destructively translates Paragrav `mcp_config.json` `mcpServers` entries
     * into OpenCode's `mcp` map. OpenCode-only MCP keys not present in
     * `mcpConfigServers` are preserved untouched.
     */
    @JvmStatic
    fun mergeMcp(out: JSONObject, mcpConfigServers: JSONObject?) {
        if (mcpConfigServers == null || mcpConfigServers.length() == 0) return
        val mcp = out.optJSONObject("mcp") ?: JSONObject().also { out.put("mcp", it) }
        val keys = mcpConfigServers.keys()
        while (keys.hasNext()) {
            val name = keys.next()
            if (!SAFE_MCP_ID.matches(name)) continue
            val entry = mcpConfigServers.optJSONObject(name) ?: continue
            val enabled = !entry.optBoolean("disabled", false)
            val remoteUrl = entry.optString("serverUrl", "").ifEmpty {
                entry.optString("url", "")
            }.trim()
            if (remoteUrl.isNotEmpty()) {
                if (!isAllowedMcpUrl(remoteUrl)) continue
                val obj = JSONObject().apply {
                    put("type", "remote")
                    put("url", remoteUrl)
                    put("enabled", enabled)
                }
                val headers = entry.optJSONObject("headers")
                if (headers != null && headers.length() > 0) {
                    obj.put("headers", JSONObject(headers.toString()))
                }
                mcp.put(name, obj)
            } else {
                val cmd = entry.optString("command", "").trim()
                if (cmd.isEmpty()) continue
                val cmdArr = JSONArray()
                cmdArr.put(cmd)
                val args = entry.optJSONArray("args")
                if (args != null) {
                    for (i in 0 until args.length()) {
                        cmdArr.put(args.optString(i, ""))
                    }
                }
                val obj = JSONObject().apply {
                    put("type", "local")
                    put("command", cmdArr)
                    put("enabled", enabled)
                }
                val env = entry.optJSONObject("env")
                if (env != null && env.length() > 0) {
                    obj.put("environment", JSONObject(env.toString()))
                }
                mcp.put(name, obj)
            }
        }
        if (mcp.length() == 0) {
            out.remove("mcp")
        }
    }

    @JvmStatic
    fun extractMcpServersFromFile(mcpConfigFile: File): JSONObject? {
        if (!mcpConfigFile.isFile || !mcpConfigFile.canRead()) return null
        return try {
            val root = parseJsonSafe(mcpConfigFile.readText(StandardCharsets.UTF_8)) ?: return null
            root.optJSONObject("mcpServers")
        } catch (_: Throwable) {
            null
        }
    }

    /**
     * Non-destructively imports OpenCode `mcp` entries into Paragrav
     * `mcp_config.json` `mcpServers` when the server ID is not already present.
     * Returns the number of newly imported entries.
     */
    @JvmStatic
    fun importMcpFromOpenCode(openCodeFile: File, mcpConfigFile: File): Int {
        if (!openCodeFile.isFile || !openCodeFile.canRead()) return 0
        return try {
            val ocRoot = parseJsonSafe(openCodeFile.readText(StandardCharsets.UTF_8)) ?: return 0
            val ocMcp = ocRoot.optJSONObject("mcp") ?: return 0
            if (ocMcp.length() == 0) return 0

            val existingText = if (mcpConfigFile.isFile && mcpConfigFile.canRead()) {
                mcpConfigFile.readText(StandardCharsets.UTF_8)
            } else {
                ""
            }
            val root = parseJsonSafe(existingText) ?: JSONObject()
            val servers = root.optJSONObject("mcpServers") ?: JSONObject().also {
                root.put("mcpServers", it)
            }

            var imported = 0
            val keys = ocMcp.keys()
            while (keys.hasNext()) {
                val name = keys.next()
                if (!SAFE_MCP_ID.matches(name)) continue
                if (servers.has(name)) continue
                val src = ocMcp.optJSONObject(name) ?: continue
                val enabled = if (src.has("enabled")) src.optBoolean("enabled", true) else true
                val type = src.optString("type", "").trim().lowercase(Locale.US)
                val url = src.optString("url", "").trim()
                if (type == "remote" || url.isNotEmpty()) {
                    if (url.isEmpty() || !isAllowedMcpUrl(url)) continue
                    val dst = JSONObject().apply {
                        put("serverUrl", url)
                        if (!enabled) put("disabled", true)
                    }
                    val headers = src.optJSONObject("headers")
                    if (headers != null && headers.length() > 0) {
                        dst.put("headers", JSONObject(headers.toString()))
                    }
                    servers.put(name, dst)
                    imported++
                } else {
                    val cmd = src.opt("command")
                    val (exe, argList) = when (cmd) {
                        is JSONArray -> {
                            if (cmd.length() == 0) continue
                            val first = cmd.optString(0, "").trim()
                            val rest = ArrayList<String>()
                            for (i in 1 until cmd.length()) rest.add(cmd.optString(i, ""))
                            first to rest
                        }
                        is String -> cmd.trim() to emptyList<String>()
                        else -> continue
                    }
                    if (exe.isEmpty()) continue
                    val dst = JSONObject().apply {
                        put("command", exe)
                        if (argList.isNotEmpty()) put("args", JSONArray(argList))
                        if (!enabled) put("disabled", true)
                    }
                    val env = src.optJSONObject("environment") ?: src.optJSONObject("env")
                    if (env != null && env.length() > 0) {
                        dst.put("env", JSONObject(env.toString()))
                    }
                    servers.put(name, dst)
                    imported++
                }
            }

            if (imported > 0) {
                writePrivateJsonFile(mcpConfigFile, root)
            }
            imported
        } catch (_: Throwable) {
            0
        }
    }

    @JvmStatic
    fun extractByokModelsFromConfig(cfg: JSONObject?): List<ModelEntry> {
        if (cfg == null) return emptyList()
        val out = LinkedHashMap<String, ModelEntry>()
        val specs = AiProfileStore.extractSpecs(cfg)
        for (spec in specs) {
            if (!spec.enabled) continue
            if (!AiProfileStore.isUsableProfile(spec)) continue
            if (spec.wireProtocol != "openai") continue
            val ids = LinkedHashSet<String>()
            ids.addAll(spec.enabledModelIds)
            ids.addAll(spec.allModelIds)
            for (raw in ids) {
                val clean = raw.trim()
                if (clean.isEmpty() || clean.contains("::effort=")) continue
                val key = "${spec.id}::$clean"
                out[key] = ModelEntry(key, "${spec.name.ifEmpty { spec.providerId }}: $clean")
            }
        }
        return out.values.toList()
    }

    @JvmStatic
    fun extractLocalModels(localStateJson: JSONObject?): List<ModelEntry> {
        if (localStateJson == null) return emptyList()
        val out = ArrayList<ModelEntry>(4)
        val arr: JSONArray? = localStateJson.optJSONArray("downloadedModels")
            ?: localStateJson.optJSONArray("models")
        if (arr != null) {
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                val id = obj.optString("modelId", "").ifEmpty {
                    obj.optString("id", "").ifEmpty { obj.optString("name", "") }
                }.trim()
                if (id.isEmpty()) continue
                val display = obj.optString("displayName", id).ifEmpty { id }
                out.add(ModelEntry(id, display))
            }
        }
        return out
    }

    private fun isAllowedMcpUrl(url: String): Boolean {
        val lower = url.lowercase(Locale.US)
        if (lower.startsWith("https://")) return true
        if (lower.startsWith("http://127.0.0.1") || lower.startsWith("http://localhost") ||
            lower.startsWith("http://[::1]")
        ) {
            return true
        }
        return false
    }

    private fun buildModelsObject(models: List<ModelEntry>): JSONObject {
        val obj = JSONObject()
        for (m in models) {
            val cleanId = m.id.trim()
            if (cleanId.isEmpty()) continue
            obj.put(
                cleanId,
                JSONObject().apply {
                    put("name", m.name.ifEmpty { cleanId })
                }
            )
        }
        return obj
    }

    private fun writePrivateJsonFile(target: File, json: JSONObject) {
        val parent = target.parentFile
        if (parent != null && !parent.isDirectory) {
            parent.mkdirs()
        }
        val tmp = File(parent ?: target.parentFile, "." + target.name + ".tmp")
        FileOutputStream(tmp).use { fos ->
            fos.write(json.toString(2).toByteArray(StandardCharsets.UTF_8))
            fos.fd.sync()
        }
        try {
            tmp.setReadable(false, false)
            tmp.setReadable(true, true)
            tmp.setWritable(false, false)
            tmp.setWritable(true, true)
            tmp.setExecutable(false, false)
        } catch (_: Throwable) {
        }
        if (target.exists()) {
            target.delete()
        }
        if (!tmp.renameTo(target)) {
            tmp.copyTo(target, overwrite = true)
            tmp.delete()
        }
    }

    private fun parseJsonSafe(raw: String): JSONObject? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null
        return try {
            JSONObject(trimmed)
        } catch (_: Throwable) {
            null
        }
    }
}
