package com.paragrav.ui.sheets

import android.graphics.Typeface
import android.text.Editable
import android.text.InputType
import android.text.TextUtils
import android.text.TextWatcher
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.core.CoreServerService
import com.paragrav.plugins.CatalogueManager
import org.json.JSONArray
import org.json.JSONObject
import java.util.Locale
import java.util.concurrent.Executors

/**
 * Full native Android Catalogue sheet for Skills, Plugins, and MCP servers
 * backed directly by [CatalogueManager].
 *
 * Features:
 * - Segmented tabs: All Installed, Plugins, Skills, MCP Servers, + Install
 * - Real-time search filter across installed plugins, skills, and MCP servers
 * - Plugin cards with category, version, hooks/rules badges, and two-tap Uninstall
 * - Skill cards distinguishing Built-in (protected) vs Custom user skills with Uninstall
 * - MCP server cards with STDIO/REMOTE badge, redacted target, live Enable/Disable toggle, and Remove
 * - `+ Install` tab supporting:
 *   1. Direct GitHub repository install for Plugins or Skills (with optional subpath & live progress via [CatalogueManager.EventEmitter])
 *   2. Adding Remote (HTTPS/loopback) or Stdio (`npx`/`node`/`python3`/`uvx`) MCP servers
 *   3. One-tap curated Paragrav plugins (`rtk`, `antislop`, `impeccable`, `context-mode`, `planning-with-files`, `anthropic-skills`)
 * - Optional "Restart Core to Apply" action when items are installed/uninstalled/toggled
 */
object NativeCatalogueSheet {

    data class PluginItem(
        val id: String,
        val name: String,
        val displayName: String,
        val description: String,
        val version: String,
        val category: String,
        val childSkillsCount: Int,
        val hasRules: Boolean,
        val hasHooks: Boolean,
    )

    data class SkillItem(
        val id: String,
        val name: String,
        val description: String,
        val isBuiltin: Boolean,
        val category: String,
    )

    data class McpServerItem(
        val id: String,
        val name: String,
        val transport: String,
        val command: String,
        val args: List<String>,
        val serverUrl: String,
        val disabled: Boolean,
        val category: String,
    )

    data class ParsedCatalogueState(
        val ok: Boolean = true,
        val plugins: List<PluginItem> = emptyList(),
        val skills: List<SkillItem> = emptyList(),
        val mcpServers: List<McpServerItem> = emptyList(),
        val error: String = "",
    ) {
        val totalInstalledCount: Int
            get() = plugins.size + skills.size + mcpServers.size
    }

    data class CuratedEntry(
        val id: String,
        val name: String,
        val category: String,
        val isPlugin: Boolean,
        val repoUrl: String,
        val description: String,
    )

    @JvmField
    val FEATURED_PLUGINS: List<CuratedEntry> = listOf(
        CuratedEntry(
            id = "rtk",
            name = "RTK (Runtime Tool Kit)",
            category = "Optimization",
            isPlugin = true,
            repoUrl = "https://github.com/rtk-ai/rtk.git",
            description = "Condenses terminal output to save context window tokens on ARM64.",
        ),
        CuratedEntry(
            id = "antislop",
            name = "Anti-Slop",
            category = "Quality & Review",
            isPlugin = true,
            repoUrl = "https://github.com/miqdadbadjuber/anti-slop.git",
            description = "Global anti-slop quality filter across agents and models.",
        ),
        CuratedEntry(
            id = "impeccable",
            name = "Impeccable",
            category = "UI & Design",
            isPlugin = true,
            repoUrl = "https://github.com/pbakaus/impeccable.git",
            description = "Frontend craft, typography scale, and layout hygiene rules.",
        ),
        CuratedEntry(
            id = "context-mode",
            name = "Context Mode",
            category = "Optimization",
            isPlugin = true,
            repoUrl = "https://github.com/mksglu/context-mode.git",
            description = "Keeps large tool output out of context using FTS5 search.",
        ),
        CuratedEntry(
            id = "planning-with-files",
            name = "Planning With Files",
            category = "Productivity",
            isPlugin = true,
            repoUrl = "https://github.com/OthmanAdi/planning-with-files.git",
            description = "Persistent file-based planning preventing context rot in long sessions.",
        ),
        CuratedEntry(
            id = "anthropic-skills",
            name = "Anthropic Skills Pack",
            category = "AI & Agents",
            isPlugin = true,
            repoUrl = "https://github.com/anthropics/skills.git",
            description = "Official agent skills pack for MCP, frontend design, testing, and documents.",
        ),
    )

    private const val DEFAULT_CATEGORY = "General"
    private const val TAB_ALL = 0
    private const val TAB_PLUGINS = 1
    private const val TAB_SKILLS = 2
    private const val TAB_MCP = 3
    private const val TAB_INSTALL = 4

    private val ioExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "NativeCatalogueSheetIO").apply { isDaemon = true }
    }

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val sheet = NativeBottomSheet(host.activity, host.resolvePalette())
        val controller = Controller(host, sheet)
        controller.bind()
        return sheet
    }

    private class Controller(
        private val host: SheetHostContext,
        private val sheet: NativeBottomSheet,
    ) {
        private val appCtx = host.activity.applicationContext ?: host.activity
        private var state: ParsedCatalogueState = ParsedCatalogueState()
        private var loading: Boolean = true
        private var selectedTab: Int = TAB_ALL
        private var searchQuery: String = ""
        private var statusMessage: String = ""
        private var statusTone: NativeBottomSheet.BadgeTone = NativeBottomSheet.BadgeTone.ACCENT
        private var changesMade: Boolean = false
        private var confirmRemoveKey: String? = null
        private val inFlightIds = LinkedHashSet<String>()

        // Install form persisted across re-renders
        private var installAsPlugin: Boolean = true
        private var installRepoUrl: String = ""
        private var installCustomId: String = ""
        private var installSubPath: String = ""
        private var mcpTransportRemote: Boolean = true
        private var mcpIdInput: String = ""
        private var mcpUrlOrCmdInput: String = ""
        private var mcpArgsInput: String = ""

        fun bind() {
            sheet.setOnThemeChangedListener { render() }
            render()
            refreshAsync()
        }

        private fun refreshAsync() {
            ioExecutor.execute {
                val raw = try {
                    CatalogueManager.listInstalledJson(appCtx)
                } catch (t: Throwable) {
                    JSONObject().put("ok", false).put("error", t.message ?: "Failed to read catalogue").toString()
                }
                val parsed = parseInstalledCatalogue(raw)
                sheet.postOnUi {
                    state = parsed
                    loading = false
                    render()
                }
            }
        }

        private fun startGithubInstall(
            id: String,
            name: String,
            description: String,
            isPlugin: Boolean,
            repoUrl: String,
            subPath: String,
        ) {
            val safeId = CatalogueManager.sanitizeId(id)
            if (safeId.isEmpty()) {
                statusMessage = "Invalid package ID. Use letters, digits, '.', '_', or '-'."
                statusTone = NativeBottomSheet.BadgeTone.DANGER
                render()
                return
            }
            val key = (if (isPlugin) "plugin:" else "skill:") + safeId
            inFlightIds.add(key)
            statusMessage = "Starting installation of $name..."
            statusTone = NativeBottomSheet.BadgeTone.ACCENT
            render()

            val payload = JSONObject().apply {
                put("id", safeId)
                put("name", name.ifEmpty { safeId })
                put("description", description)
                put("isPlugin", isPlugin)
                put("repoUrl", repoUrl.trim())
                if (subPath.isNotBlank()) put("subPath", subPath.trim())
            }.toString()

            val resRaw = CatalogueManager.installAsync(
                appCtx,
                payload,
                CatalogueManager.EventEmitter { _, evId, evIsPlugin, _, msg, done, ok ->
                    sheet.postOnUi {
                        val evKey = (if (evIsPlugin) "plugin:" else "skill:") + (evId ?: safeId)
                        if (done) {
                            inFlightIds.remove(evKey)
                            if (ok) {
                                changesMade = true
                                statusMessage = msg?.ifEmpty { "$safeId installed successfully." }
                                    ?: "$safeId installed successfully."
                                statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                                host.notifyStateChanged(NativeSheetRouter.SHEET_CATALOGUE, null)
                                refreshAsync()
                            } else {
                                statusMessage = msg?.ifEmpty { "Installation failed for $safeId." }
                                    ?: "Installation failed for $safeId."
                                statusTone = NativeBottomSheet.BadgeTone.DANGER
                                render()
                            }
                        } else {
                            inFlightIds.add(evKey)
                            statusMessage = msg?.ifEmpty { "Installing $safeId..." } ?: "Installing $safeId..."
                            statusTone = NativeBottomSheet.BadgeTone.ACCENT
                            render()
                        }
                    }
                },
            )
            val resObj = try { JSONObject(resRaw) } catch (_: Throwable) { JSONObject() }
            if (!resObj.optBoolean("ok", false)) {
                inFlightIds.remove(key)
                statusMessage = resObj.optString("error", "Could not start installation")
                statusTone = NativeBottomSheet.BadgeTone.DANGER
                render()
            }
        }

        private fun uninstallPluginOrSkill(id: String, isPlugin: Boolean) {
            confirmRemoveKey = null
            statusMessage = "Removing $id..."
            statusTone = NativeBottomSheet.BadgeTone.ACCENT
            render()
            ioExecutor.execute {
                val raw = CatalogueManager.uninstall(appCtx, id, isPlugin)
                val obj = try { JSONObject(raw) } catch (_: Throwable) { JSONObject() }
                val ok = obj.optBoolean("ok", false)
                val err = obj.optString("error", "Failed to remove $id")
                val updatedList = CatalogueManager.listInstalledJson(appCtx)
                val parsed = parseInstalledCatalogue(updatedList)
                if (ok) {
                    host.notifyStateChanged(NativeSheetRouter.SHEET_CATALOGUE, updatedList)
                }
                sheet.postOnUi {
                    state = parsed
                    if (ok) {
                        changesMade = true
                        statusMessage = "Removed ${if (isPlugin) "plugin" else "skill"} $id."
                        statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                    } else {
                        statusMessage = err
                        statusTone = NativeBottomSheet.BadgeTone.DANGER
                    }
                    render()
                }
            }
        }

        private fun runMcpMutation(req: JSONObject, successMsg: String, clearFormOnSuccess: Boolean = false) {
            confirmRemoveKey = null
            ioExecutor.execute {
                val raw = CatalogueManager.installAsync(appCtx, req.toString(), null)
                val obj = try { JSONObject(raw) } catch (_: Throwable) { JSONObject() }
                val ok = obj.optBoolean("ok", false)
                val err = obj.optString("error", "MCP update failed")
                val updatedList = CatalogueManager.listInstalledJson(appCtx)
                val parsed = parseInstalledCatalogue(updatedList)
                if (ok) {
                    host.notifyStateChanged(NativeSheetRouter.SHEET_CATALOGUE, updatedList)
                }
                sheet.postOnUi {
                    state = parsed
                    if (ok) {
                        changesMade = true
                        if (clearFormOnSuccess) {
                            mcpIdInput = ""
                            mcpUrlOrCmdInput = ""
                            mcpArgsInput = ""
                        }
                        statusMessage = successMsg
                        statusTone = NativeBottomSheet.BadgeTone.SUCCESS
                    } else {
                        statusMessage = err
                        statusTone = NativeBottomSheet.BadgeTone.DANGER
                    }
                    render()
                }
            }
        }

        private fun render() {
            val total = state.totalInstalledCount
            sheet.setHeader(
                title = "Catalogue",
                subtitle = "Installed skills, plugins & MCP servers",
                trailingView = sheet.createBadge(
                    if (loading) "Loading..." else "$total installed",
                    if (loading) NativeBottomSheet.BadgeTone.NEUTRAL else NativeBottomSheet.BadgeTone.ACCENT,
                ),
            )

            val prevScrollY = sheet.bodyScrollView.scrollY
            sheet.clearBody()

            // Tab bar
            val tabs = listOf(
                "All ($total)",
                "Plugins (${state.plugins.size})",
                "Skills (${state.skills.size})",
                "MCP (${state.mcpServers.size})",
                "+ Install",
            )
            sheet.addBodyView(
                sheet.createTabBar(tabs, selectedTab) { idx ->
                    selectedTab = idx
                    confirmRemoveKey = null
                    render()
                },
            )

            if (statusMessage.isNotEmpty()) {
                sheet.addBodyView(
                    sheet.createStatusBanner(statusMessage, statusTone),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }

            if (loading) {
                sheet.addBodyView(
                    sheet.createEmptyState("Scanning Catalogue...", "Loading plugins, skills, and MCP servers."),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(12) },
                )
                renderFooter()
                return
            }

            if (selectedTab == TAB_INSTALL) {
                renderInstallTab()
            } else {
                renderInstalledTabs()
            }

            renderFooter()

            if (prevScrollY > 0 && selectedTab != TAB_INSTALL) {
                sheet.bodyScrollView.post {
                    sheet.bodyScrollView.scrollTo(0, prevScrollY)
                }
            }
        }

        private fun renderInstalledTabs() {
            // Search input (rebuilds list without losing focus by only updating a dedicated list container)
            val listHolder = LinearLayout(sheet.activity).apply {
                orientation = LinearLayout.VERTICAL
            }
            val searchInput = sheet.createTextInput(
                hint = "Filter by name, ID, or category...",
                initialValue = searchQuery,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            searchInput.addTextChangedListener(
                object : TextWatcher {
                    override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                    override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                    override fun afterTextChanged(s: Editable?) {
                        searchQuery = s?.toString().orEmpty()
                        populateInstalledList(listHolder)
                    }
                },
            )
            sheet.addBodyView(
                searchInput,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(12) },
            )

            populateInstalledList(listHolder)
            sheet.addBodyView(
                listHolder,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
        }

        private fun populateInstalledList(container: LinearLayout) {
            container.removeAllViews()
            val q = searchQuery.trim()
            val showPlugins = selectedTab == TAB_ALL || selectedTab == TAB_PLUGINS
            val showSkills = selectedTab == TAB_ALL || selectedTab == TAB_SKILLS
            val showMcp = selectedTab == TAB_ALL || selectedTab == TAB_MCP

            val plugins = if (showPlugins) filterPlugins(state.plugins, q) else emptyList()
            val skills = if (showSkills) filterSkills(state.skills, q) else emptyList()
            val mcps = if (showMcp) filterMcpServers(state.mcpServers, q) else emptyList()

            if (plugins.isEmpty() && skills.isEmpty() && mcps.isEmpty()) {
                val emptyTitle = if (q.isNotEmpty()) "No Matches Found" else "Nothing Installed Yet"
                val emptySub = if (q.isNotEmpty()) {
                    "No installed items match \"$q\"."
                } else {
                    "Switch to the '+ Install' tab to add plugins, skills from GitHub, or MCP servers."
                }
                container.addView(sheet.createEmptyState(emptyTitle, emptySub))
                return
            }

            if (plugins.isNotEmpty()) {
                container.addView(sheet.createSectionLabel("Plugins (${plugins.size})"))
                for (i in plugins.indices) {
                    container.addView(
                        buildPluginCard(plugins[i]),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { if (i > 0) topMargin = sheet.dp(8) },
                    )
                }
            }

            if (mcps.isNotEmpty()) {
                container.addView(
                    sheet.createSectionLabel("MCP Servers (${mcps.size})"),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { if (container.childCount > 0) topMargin = sheet.dp(12) },
                )
                for (i in mcps.indices) {
                    container.addView(
                        buildMcpCard(mcps[i]),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { if (i > 0) topMargin = sheet.dp(8) },
                    )
                }
            }

            if (skills.isNotEmpty()) {
                container.addView(
                    sheet.createSectionLabel("Skills (${skills.size})"),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { if (container.childCount > 0) topMargin = sheet.dp(12) },
                )
                for (i in skills.indices) {
                    container.addView(
                        buildSkillCard(skills[i]),
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { if (i > 0) topMargin = sheet.dp(8) },
                    )
                }
            }
        }

        private fun buildPluginCard(plugin: PluginItem): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false)
            val top = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = plugin.displayName.ifEmpty { plugin.name.ifEmpty { plugin.id } }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            top.addView(titleTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (plugin.version.isNotEmpty()) {
                top.addView(sheet.createBadge("v${plugin.version}", NativeBottomSheet.BadgeTone.NEUTRAL))
            }
            card.addView(top)

            val badges = sheet.createRow(Gravity.CENTER_VERTICAL)
            badges.addView(sheet.createBadge(plugin.category.ifEmpty { "General" }, NativeBottomSheet.BadgeTone.ACCENT))
            if (plugin.childSkillsCount > 0) {
                badges.addView(
                    sheet.createBadge("${plugin.childSkillsCount} skills", NativeBottomSheet.BadgeTone.NEUTRAL),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            if (plugin.hasHooks) {
                badges.addView(
                    sheet.createBadge("Hooks", NativeBottomSheet.BadgeTone.WARNING),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            if (plugin.hasRules) {
                badges.addView(
                    sheet.createBadge("Rules", NativeBottomSheet.BadgeTone.SUCCESS),
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(6) },
                )
            }
            card.addView(
                badges,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(6) },
            )

            if (plugin.description.isNotEmpty()) {
                val descTv = TextView(sheet.activity).apply {
                    text = plugin.description
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setTextColor(p.textSecondary)
                    setLineSpacing(0f, 1.25f)
                    maxLines = 3
                    ellipsize = TextUtils.TruncateAt.END
                }
                card.addView(
                    descTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            val removeKey = "plugin:${plugin.id}"
            card.addView(
                buildRemoveActionRow(removeKey) {
                    uninstallPluginOrSkill(plugin.id, isPlugin = true)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            return card
        }

        private fun buildSkillCard(skill: SkillItem): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false)
            val top = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = skill.name.ifEmpty { skill.id }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            top.addView(titleTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            top.addView(
                sheet.createBadge(
                    if (skill.isBuiltin) "Built-in" else skill.category.ifEmpty { "Skill" },
                    if (skill.isBuiltin) NativeBottomSheet.BadgeTone.NEUTRAL else NativeBottomSheet.BadgeTone.ACCENT,
                ),
            )
            card.addView(top)

            if (skill.description.isNotEmpty()) {
                val descTv = TextView(sheet.activity).apply {
                    text = skill.description
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    setTextColor(p.textSecondary)
                    setLineSpacing(0f, 1.25f)
                    maxLines = 3
                    ellipsize = TextUtils.TruncateAt.END
                }
                card.addView(
                    descTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            if (!skill.isBuiltin) {
                val removeKey = "skill:${skill.id}"
                card.addView(
                    buildRemoveActionRow(removeKey) {
                        uninstallPluginOrSkill(skill.id, isPlugin = false)
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }
            return card
        }

        private fun buildMcpCard(mcp: McpServerItem): LinearLayout {
            val p = sheet.palette
            val card = sheet.createCard(elevated = false, accented = !mcp.disabled)
            val top = sheet.createRow(Gravity.CENTER_VERTICAL)
            val titleTv = TextView(sheet.activity).apply {
                text = mcp.name.ifEmpty { mcp.id }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(p.textPrimary)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }
            top.addView(titleTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            top.addView(
                sheet.createBadge(
                    mcp.transport.uppercase(Locale.US),
                    NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
            )
            top.addView(
                sheet.createBadge(
                    if (mcp.disabled) "Disabled" else "Active",
                    if (mcp.disabled) NativeBottomSheet.BadgeTone.WARNING else NativeBottomSheet.BadgeTone.SUCCESS,
                ),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(6) },
            )
            card.addView(top)

            val endpoint = if (mcp.transport == "remote") {
                mcp.serverUrl
            } else {
                buildString {
                    append(mcp.command)
                    if (mcp.args.isNotEmpty()) {
                        append(' ').append(mcp.args.joinToString(" "))
                    }
                }.trim()
            }
            if (endpoint.isNotEmpty()) {
                val epTv = TextView(sheet.activity).apply {
                    text = endpoint
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    typeface = Typeface.MONOSPACE
                    setTextColor(p.textMuted)
                    maxLines = 2
                    ellipsize = TextUtils.TruncateAt.END
                }
                card.addView(
                    epTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            val toggleRow = sheet.createToggleRow(
                title = "Enabled",
                subtitle = null,
                checked = !mcp.disabled,
            ) { nowEnabled ->
                val req = JSONObject().apply {
                    put("kind", "mcp")
                    put("mcpAction", "toggle")
                    put("id", mcp.id)
                    put("enabled", nowEnabled)
                }
                runMcpMutation(
                    req,
                    successMsg = "${mcp.id} ${if (nowEnabled) "enabled" else "disabled"}.",
                )
            }
            card.addView(
                toggleRow,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(6) },
            )

            val removeKey = "mcp:${mcp.id}"
            card.addView(
                buildRemoveActionRow(removeKey) {
                    val req = JSONObject().apply {
                        put("kind", "mcp")
                        put("mcpAction", "uninstall")
                        put("id", mcp.id)
                    }
                    runMcpMutation(req, successMsg = "Removed MCP server ${mcp.id}.")
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(6) },
            )
            return card
        }

        private fun buildRemoveActionRow(confirmKey: String, onConfirmed: () -> Unit): LinearLayout {
            val row = sheet.createRow(Gravity.CENTER_VERTICAL)
            if (confirmRemoveKey == confirmKey) {
                val confirmBtn = sheet.createCompactButton("Confirm Uninstall", NativeBottomSheet.ButtonStyle.DANGER) {
                    onConfirmed()
                }
                val cancelBtn = sheet.createCompactButton("Cancel", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    confirmRemoveKey = null
                    render()
                }
                row.addView(confirmBtn)
                row.addView(
                    cancelBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
            } else {
                val uninstallBtn = sheet.createCompactButton("Uninstall", NativeBottomSheet.ButtonStyle.DANGER) {
                    confirmRemoveKey = confirmKey
                    render()
                }
                row.addView(uninstallBtn)
            }
            return row
        }

        private fun renderInstallTab() {
            val p = sheet.palette

            // 1. Featured Curated Plugins
            sheet.addBodyView(
                sheet.createSectionLabel("Featured Paragrav Plugins"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(12) },
            )
            val installedPluginIds = HashSet<String>(state.plugins.size)
            for (pl in state.plugins) installedPluginIds.add(pl.id.lowercase(Locale.US))

            for (i in FEATURED_PLUGINS.indices) {
                val entry = FEATURED_PLUGINS[i]
                val card = sheet.createCard(elevated = false)
                val row = sheet.createRow(Gravity.CENTER_VERTICAL)
                val col = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
                val titleTv = TextView(sheet.activity).apply {
                    text = entry.name
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(p.textPrimary)
                }
                val descTv = TextView(sheet.activity).apply {
                    text = entry.description
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(p.textMuted)
                    setLineSpacing(0f, 1.2f)
                }
                col.addView(titleTv)
                col.addView(
                    descTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(2) },
                )
                row.addView(
                    col,
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                        marginEnd = sheet.dp(10)
                    },
                )

                val jobKey = "plugin:${entry.id}"
                val isInstalled = installedPluginIds.contains(entry.id.lowercase(Locale.US))
                val isBusy = inFlightIds.contains(jobKey)
                when {
                    isBusy -> row.addView(sheet.createBadge("Installing...", NativeBottomSheet.BadgeTone.ACCENT))
                    isInstalled -> row.addView(sheet.createBadge("Installed", NativeBottomSheet.BadgeTone.SUCCESS))
                    else -> row.addView(
                        sheet.createCompactButton("Install", NativeBottomSheet.ButtonStyle.PRIMARY) {
                            startGithubInstall(
                                id = entry.id,
                                name = entry.name,
                                description = entry.description,
                                isPlugin = true,
                                repoUrl = entry.repoUrl,
                                subPath = "",
                            )
                        },
                    )
                }
                card.addView(row)
                sheet.addBodyView(
                    card,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { if (i > 0) topMargin = sheet.dp(8) },
                )
            }

            // 2. Install from GitHub URL
            sheet.addBodyView(
                sheet.createSectionLabel("Install Skill or Plugin from GitHub"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(16) },
            )
            val ghCard = sheet.createCard(elevated = true)
            ghCard.addView(
                sheet.createTabBar(listOf("Plugin", "Skill"), if (installAsPlugin) 0 else 1) { idx ->
                    installAsPlugin = idx == 0
                    render()
                },
            )
            val urlInput = sheet.createTextInput(
                hint = "https://github.com/owner/repository",
                initialValue = installRepoUrl,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
            )
            val idInput = sheet.createTextInput(
                hint = "Package ID (optional, derived from repo)",
                initialValue = installCustomId,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            val subInput = sheet.createTextInput(
                hint = "Subpath inside repo (optional, e.g. skills/my-skill)",
                initialValue = installSubPath,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            ghCard.addView(
                urlInput,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            ghCard.addView(
                idInput,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            if (!installAsPlugin) {
                ghCard.addView(
                    subInput,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }
            val ghInstallBtn = sheet.createPrimaryButton(
                if (installAsPlugin) "Install Plugin from GitHub" else "Install Skill from GitHub",
            ) {
                installRepoUrl = urlInput.text?.toString().orEmpty().trim()
                installCustomId = idInput.text?.toString().orEmpty().trim()
                installSubPath = subInput.text?.toString().orEmpty().trim()
                val derivedId = installCustomId.ifEmpty { deriveItemIdFromGitHubUrl(installRepoUrl) }
                if (installRepoUrl.isEmpty() || derivedId.isEmpty()) {
                    statusMessage = "Enter a valid HTTPS GitHub repository URL (e.g. https://github.com/owner/repo)."
                    statusTone = NativeBottomSheet.BadgeTone.DANGER
                    render()
                } else {
                    startGithubInstall(
                        id = derivedId,
                        name = derivedId,
                        description = "Installed from $installRepoUrl",
                        isPlugin = installAsPlugin,
                        repoUrl = installRepoUrl,
                        subPath = if (installAsPlugin) "" else installSubPath,
                    )
                }
            }
            ghCard.addView(
                ghInstallBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            sheet.addBodyView(ghCard)

            // 3. Add MCP Server
            sheet.addBodyView(
                sheet.createSectionLabel("Add MCP Server"),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(16) },
            )
            val mcpCard = sheet.createCard(elevated = true)
            mcpCard.addView(
                sheet.createTabBar(listOf("Remote URL", "Stdio Command"), if (mcpTransportRemote) 0 else 1) { idx ->
                    mcpTransportRemote = idx == 0
                    render()
                },
            )
            val mcpIdEt = sheet.createTextInput(
                hint = "Server ID (e.g. context7, filesystem)",
                initialValue = mcpIdInput,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            val mcpTargetEt = sheet.createTextInput(
                hint = if (mcpTransportRemote) "https://mcp.example.com/sse" else "Command (npx, node, python3, uvx)",
                initialValue = mcpUrlOrCmdInput,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
            )
            val mcpArgsEt = sheet.createTextInput(
                hint = "Arguments (space-separated, e.g. -y @modelcontextprotocol/server-memory)",
                initialValue = mcpArgsInput,
                inputType = InputType.TYPE_CLASS_TEXT,
            )
            mcpCard.addView(
                mcpIdEt,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            mcpCard.addView(
                mcpTargetEt,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            if (!mcpTransportRemote) {
                mcpCard.addView(
                    mcpArgsEt,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(8) },
                )
            }
            val saveMcpBtn = sheet.createPrimaryButton("Save MCP Server") {
                mcpIdInput = mcpIdEt.text?.toString().orEmpty().trim()
                mcpUrlOrCmdInput = mcpTargetEt.text?.toString().orEmpty().trim()
                mcpArgsInput = mcpArgsEt.text?.toString().orEmpty().trim()
                val req = JSONObject().apply {
                    put("kind", "mcp")
                    put("mcpAction", "install")
                    put("id", mcpIdInput)
                    if (mcpTransportRemote) {
                        put("transport", "remote")
                        put("serverUrl", mcpUrlOrCmdInput)
                    } else {
                        put("transport", "stdio")
                        put("command", mcpUrlOrCmdInput)
                        val argsArr = JSONArray()
                        for (arg in splitCommandArgs(mcpArgsInput)) {
                            argsArr.put(arg)
                        }
                        put("args", argsArr)
                    }
                }
                runMcpMutation(
                    req = req,
                    successMsg = "Saved MCP server $mcpIdInput.",
                    clearFormOnSuccess = true,
                )
            }
            mcpCard.addView(
                saveMcpBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )
            sheet.addBodyView(mcpCard)
        }

        private fun renderFooter() {
            sheet.clearFooter()
            if (changesMade) {
                val restartBtn = sheet.createPrimaryButton("Restart Core to Apply Changes") {
                    ioExecutor.execute {
                        CoreServerService.restartCore(appCtx)
                    }
                    changesMade = false
                    sheet.dismiss(animated = true)
                }
                val doneBtn = sheet.createSecondaryButton("Done") {
                    sheet.dismiss(animated = true)
                }
                sheet.setFooterViews(restartBtn, doneBtn)
            } else if (selectedTab != TAB_INSTALL) {
                val row = sheet.createRow(Gravity.CENTER_VERTICAL)
                val installBtn = sheet.createPrimaryButton("+ Install New") {
                    selectedTab = TAB_INSTALL
                    render()
                }
                val refreshBtn = sheet.createSecondaryButton("Refresh") {
                    refreshAsync()
                }
                row.addView(installBtn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1.3f))
                row.addView(
                    refreshBtn,
                    LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 0.9f).apply {
                        marginStart = sheet.dp(8)
                    },
                )
                sheet.setFooterViews(row)
            }
        }
    }

    // -------------------------------------------------------------------------
    // Pure-JVM Parsing, Filtering & Derivation Helpers
    // -------------------------------------------------------------------------

    @JvmStatic
    fun parseInstalledCatalogue(rawJson: String?): ParsedCatalogueState {
        if (rawJson.isNullOrBlank()) return ParsedCatalogueState()
        return try {
            val obj = JSONObject(rawJson)
            val plugins = ArrayList<PluginItem>()
            val pArr = obj.optJSONArray("pluginDetails")
            if (pArr != null) {
                for (i in 0 until pArr.length()) {
                    val o = pArr.optJSONObject(i) ?: continue
                    val id = o.optString("id", "").trim()
                    if (id.isEmpty()) continue
                    val childSkills = o.optJSONArray("skills")
                    plugins.add(
                        PluginItem(
                            id = id,
                            name = o.optString("name", id),
                            displayName = o.optString("displayName", id),
                            description = o.optString("description", ""),
                            version = o.optString("version", ""),
                            category = o.optString("category", DEFAULT_CATEGORY),
                            childSkillsCount = childSkills?.length() ?: 0,
                            hasRules = o.optBoolean("hasRules", false),
                            hasHooks = o.optBoolean("hasHooks", false),
                        ),
                    )
                }
            }

            val skills = ArrayList<SkillItem>()
            val sArr = obj.optJSONArray("skillDetails")
            if (sArr != null) {
                for (i in 0 until sArr.length()) {
                    val o = sArr.optJSONObject(i) ?: continue
                    val id = o.optString("id", "").trim()
                    if (id.isEmpty()) continue
                    skills.add(
                        SkillItem(
                            id = id,
                            name = o.optString("name", id),
                            description = o.optString("description", ""),
                            isBuiltin = o.optBoolean("isBuiltin", false),
                            category = o.optString("category", DEFAULT_CATEGORY),
                        ),
                    )
                }
            }

            val mcps = ArrayList<McpServerItem>()
            val mArr = obj.optJSONArray("mcpDetails")
            if (mArr != null) {
                for (i in 0 until mArr.length()) {
                    val o = mArr.optJSONObject(i) ?: continue
                    val id = o.optString("id", "").trim()
                    if (id.isEmpty()) continue
                    val argsArr = o.optJSONArray("args")
                    val argsList = ArrayList<String>(argsArr?.length() ?: 0)
                    if (argsArr != null) {
                        for (j in 0 until argsArr.length()) {
                            argsList.add(argsArr.optString(j, ""))
                        }
                    }
                    mcps.add(
                        McpServerItem(
                            id = id,
                            name = o.optString("name", id),
                            transport = o.optString("transport", "stdio"),
                            command = o.optString("command", ""),
                            args = argsList,
                            serverUrl = o.optString("serverUrl", ""),
                            disabled = o.optBoolean("disabled", false),
                            category = o.optString("category", DEFAULT_CATEGORY),
                        ),
                    )
                }
            }

            ParsedCatalogueState(
                ok = obj.optBoolean("ok", true),
                plugins = plugins,
                skills = skills,
                mcpServers = mcps,
                error = obj.optString("error", ""),
            )
        } catch (_: Throwable) {
            ParsedCatalogueState(ok = false, error = "Unable to parse installed catalogue")
        }
    }

    @JvmStatic
    fun deriveItemIdFromGitHubUrl(rawUrl: String?): String {
        if (rawUrl.isNullOrBlank()) return ""
        var u = rawUrl.trim()
        if (u.startsWith("git@github.com:")) {
            u = "https://github.com/" + u.substring("git@github.com:".length)
        }
        val withoutQuery = u.substringBefore('?').substringBefore('#').trimEnd('/')
        val tail = withoutQuery.substringAfterLast('/')
            .removeSuffix(".git")
            .removeSuffix(".zip")
            .lowercase(Locale.US)
        val cleaned = tail.replace(Regex("[^a-z0-9._-]+"), "-").trimStart('.', '-').trimEnd('-')
        return CatalogueManager.sanitizeId(cleaned)
    }

    @JvmStatic
    fun splitCommandArgs(rawArgs: String?): List<String> {
        if (rawArgs.isNullOrBlank()) return emptyList()
        return rawArgs.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }
    }

    @JvmStatic
    fun filterPlugins(items: List<PluginItem>, query: String): List<PluginItem> {
        val q = query.trim().lowercase(Locale.US)
        if (q.isEmpty()) return items
        return items.filter {
            it.id.lowercase(Locale.US).contains(q) ||
                it.name.lowercase(Locale.US).contains(q) ||
                it.displayName.lowercase(Locale.US).contains(q) ||
                it.category.lowercase(Locale.US).contains(q) ||
                it.description.lowercase(Locale.US).contains(q)
        }
    }

    @JvmStatic
    fun filterSkills(items: List<SkillItem>, query: String): List<SkillItem> {
        val q = query.trim().lowercase(Locale.US)
        if (q.isEmpty()) return items
        return items.filter {
            it.id.lowercase(Locale.US).contains(q) ||
                it.name.lowercase(Locale.US).contains(q) ||
                it.category.lowercase(Locale.US).contains(q) ||
                it.description.lowercase(Locale.US).contains(q)
        }
    }

    @JvmStatic
    fun filterMcpServers(items: List<McpServerItem>, query: String): List<McpServerItem> {
        val q = query.trim().lowercase(Locale.US)
        if (q.isEmpty()) return items
        return items.filter {
            it.id.lowercase(Locale.US).contains(q) ||
                it.name.lowercase(Locale.US).contains(q) ||
                it.transport.lowercase(Locale.US).contains(q) ||
                it.category.lowercase(Locale.US).contains(q) ||
                it.command.lowercase(Locale.US).contains(q) ||
                it.serverUrl.lowercase(Locale.US).contains(q)
        }
    }
}
