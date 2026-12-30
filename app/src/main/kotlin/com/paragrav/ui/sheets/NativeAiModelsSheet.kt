package com.paragrav.ui.sheets

import android.content.Context
import android.graphics.Typeface
import android.text.InputType
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.ai.local.LocalModelStore
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.OAuthTokenStore
import com.paragrav.ui.MainActivity
import org.json.JSONArray
import org.json.JSONObject
import java.util.Locale
import java.util.UUID
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Native Android Framework bottom sheet for managing BYOK AI Profiles, Hybrid
 * Mode routing, live API Key testing & model fetching, profile health/cooldown
 * resets, and on-device Local AI (`llama.cpp` + Google AI Edge `LiteRT-LM` NPU).
 *
 * Zero AndroidX / Material / Compose dependencies (API 24–34).
 */
object NativeAiModelsSheet {

    private const val TAB_PROFILES = 0
    private const val TAB_EDITOR = 1
    private const val TAB_LOCAL_AI = 2

    private val PROVIDER_PRESETS: List<ProviderPreset> = listOf(
        ProviderPreset("gemini", "Gemini", "https://generativelanguage.googleapis.com/v1beta", "genai"),
        ProviderPreset("openai", "OpenAI", "https://api.openai.com/v1", "openai"),
        ProviderPreset("anthropic", "Anthropic", "https://api.anthropic.com/v1", "anthropic"),
        ProviderPreset("openrouter", "OpenRouter", "https://openrouter.ai/api/v1", "openai"),
        ProviderPreset("deepseek", "DeepSeek", "https://api.deepseek.com/v1", "openai"),
        ProviderPreset("groq", "Groq", "https://api.groq.com/openai/v1", "openai"),
        ProviderPreset("xai", "xAI", "https://api.x.ai/v1", "openai"),
        ProviderPreset("mistral", "Mistral", "https://api.mistral.ai/v1", "openai"),
        ProviderPreset("commandcode", "CommandCode", "https://api.commandcode.ai", "commandcode"),
        ProviderPreset("opencode", "OpenCode", "https://opencode.ai/inference/openai/v1", "openai"),
        ProviderPreset("custom", "Custom OpenAI", "", "openai"),
        ProviderPreset("custom_anthropic", "Custom Anthropic", "", "anthropic"),
    )

    private val WIRE_PROTOCOLS: List<Pair<String, String>> = listOf(
        "openai" to "OpenAI Compat",
        "genai" to "Google GenAI",
        "anthropic" to "Anthropic Messages",
        "commandcode" to "CommandCode",
    )
    private val LOCAL_BACKENDS: List<String> = listOf("cpu", "gpu", "vulkan", "npu")
    private val LOCAL_CTX_PRESETS: List<Int> = listOf(4096, 8192, 16384, 32768)

    private val workerSeq = AtomicInteger(1)
    private val bgExecutor = ThreadPoolExecutor(
        2,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        ThreadFactory { r ->
            Thread(r, "AgyNativeAiSheet-${workerSeq.getAndIncrement()}").apply {
                isDaemon = true
            }
        },
        ThreadPoolExecutor.CallerRunsPolicy(),
    ).apply { allowCoreThreadTimeOut(true) }

    internal data class ProviderPreset(
        val id: String,
        val label: String,
        val defaultBaseUrl: String,
        val defaultWireProtocol: String,
    )

    internal data class HealthBadgeSpec(
        val label: String,
        val tone: NativeBottomSheet.BadgeTone,
        val degraded: Boolean,
        val lastError: String,
    )

    private data class ProfileDraft(
        var id: String = "",
        var isNew: Boolean = true,
        var providerId: String = "gemini",
        var name: String = "Gemini #1",
        var apiKeyInput: String = "",
        var existingApiKey: String = "",
        var baseUrl: String = "https://generativelanguage.googleapis.com/v1beta",
        var wireProtocol: String = "genai",
        var enabled: Boolean = true,
        var models: JSONArray = JSONArray(),
    )

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val sheet = NativeBottomSheet(host.activity, host.resolvePalette())
        val appCtx = host.activity.applicationContext ?: host.activity
        val closed = AtomicBoolean(false)

        var activeTab = TAB_PROFILES
        var statusMsg = ""
        var statusTone = NativeBottomSheet.BadgeTone.ACCENT
        var busyAction = false
        var testingProfileId = ""

        var aiConfig: JSONObject = AiModelManager.getConfig(appCtx)
        var healthJson: JSONObject = safeParseJson(AiModelManager.getProfileHealthJson(appCtx))
        var hasOAuth: Boolean = try {
            OAuthTokenStore.hasToken(appCtx)
        } catch (_: Throwable) {
            false
        }

        var draft = buildNewDraft(aiConfig, "gemini")

        // Local AI async state
        var localLoading = false
        var localState: JSONObject? = null
        var scannedFiles: JSONArray? = null
        var localScanning = false
        var localLogLine = ""

        fun setStatus(msg: String, tone: NativeBottomSheet.BadgeTone) {
            statusMsg = msg
            statusTone = tone
        }

        fun reloadByokSnapshot() {
            aiConfig = AiModelManager.getConfig(appCtx)
            healthJson = safeParseJson(AiModelManager.getProfileHealthJson(appCtx))
            hasOAuth = try {
                OAuthTokenStore.hasToken(appCtx)
            } catch (_: Throwable) {
                false
            }
        }

        lateinit var render: () -> Unit

        fun loadLocalStateAsync(silent: Boolean = false) {
            if (closed.get()) return
            if (!silent) {
                localLoading = true
                render()
            }
            bgExecutor.execute {
                val st = try {
                    LocalLlmManager.getStateJson(appCtx)
                } catch (_: Throwable) {
                    JSONObject().put("ok", false).put("error", "Failed to read Local AI state")
                }
                if (closed.get()) return@execute
                sheet.postOnUi {
                    localLoading = false
                    localState = st
                    render()
                }
            }
        }

        fun persistAndRefreshAiConfig(nextCfg: JSONObject, successMessage: String) {
            if (busyAction || closed.get()) return
            busyAction = true
            render()
            bgExecutor.execute {
                val saved = saveAiConfigAndRefresh(appCtx, nextCfg)
                if (closed.get()) return@execute
                sheet.postOnUi {
                    busyAction = false
                    reloadByokSnapshot()
                    if (saved) {
                        setStatus(successMessage, NativeBottomSheet.BadgeTone.SUCCESS)
                        host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"saved\":true}")
                    } else {
                        setStatus("Failed to save AI configuration.", NativeBottomSheet.BadgeTone.DANGER)
                    }
                    render()
                }
            }
        }

        fun testProfileAsync(
            profileId: String,
            providerId: String,
            baseUrl: String,
            apiKey: String,
            wireProtocol: String,
            applyToDraft: Boolean,
        ) {
            if (closed.get() || testingProfileId.isNotEmpty()) return
            testingProfileId = profileId.ifEmpty { "__draft__" }
            setStatus("Testing connection & fetching models...", NativeBottomSheet.BadgeTone.ACCENT)
            render()
            bgExecutor.execute {
                val raw = try {
                    AiModelManager.testProfileAndFetchModels(
                        appCtx,
                        profileId,
                        providerId,
                        baseUrl,
                        apiKey,
                        wireProtocol,
                    )
                } catch (t: Throwable) {
                    JSONObject().put("ok", false).put("error", t.message ?: "Test failed").toString()
                }
                val res = safeParseJson(raw)
                val ok = res.optBoolean("ok", false)
                val fetchedModels = res.optJSONArray("models")
                if (ok && !applyToDraft && profileId.isNotEmpty() && fetchedModels != null && fetchedModels.length() > 0) {
                    // Merge discovered models into the saved profile atomically.
                    val latest = AiModelManager.getConfig(appCtx)
                    val profs = latest.optJSONArray("profiles")
                    if (profs != null) {
                        for (i in 0 until profs.length()) {
                            val p = profs.optJSONObject(i) ?: continue
                            if (p.optString("id", "") == profileId) {
                                p.put("models", mergeFetchedModels(p.optJSONArray("models"), fetchedModels))
                                saveAiConfigAndRefresh(appCtx, latest)
                                break
                            }
                        }
                    }
                }
                if (closed.get()) return@execute
                sheet.postOnUi {
                    testingProfileId = ""
                    reloadByokSnapshot()
                    if (ok) {
                        val count = fetchedModels?.length() ?: 0
                        if (applyToDraft && fetchedModels != null && fetchedModels.length() > 0) {
                            draft.models = mergeFetchedModels(draft.models, fetchedModels)
                        }
                        val note = if (count > 0) {
                            "Connection OK · $count model(s) fetched."
                        } else {
                            "Connection OK."
                        }
                        setStatus(note, NativeBottomSheet.BadgeTone.SUCCESS)
                        if (!applyToDraft) {
                            host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"tested\":true}")
                        }
                    } else {
                        val err = res.optString("error", "").ifBlank { "Provider test failed." }
                        setStatus(err, NativeBottomSheet.BadgeTone.DANGER)
                    }
                    render()
                }
            }
        }

        fun openEditorForProfile(profObj: JSONObject) {
            val pid = profObj.optString("id", "")
            val provId = profObj.optString("providerId", "custom")
            val mArr = profObj.optJSONArray("models")
            draft = ProfileDraft(
                id = pid,
                isNew = false,
                providerId = provId,
                name = profObj.optString("name", provId),
                apiKeyInput = "",
                existingApiKey = profObj.optString("apiKey", "").trim(),
                baseUrl = profObj.optString("baseUrl", "").trim(),
                wireProtocol = AiProfileStore.normalizeWireProtocol(
                    profObj.optString("wireProtocol", ""),
                    provId,
                ),
                enabled = profObj.optBoolean("enabled", true),
                models = if (mArr != null) JSONArray(mArr.toString()) else JSONArray(),
            )
            activeTab = TAB_EDITOR
            statusMsg = ""
            render()
        }

        fun openEditorForNew(providerId: String = "gemini") {
            draft = buildNewDraft(aiConfig, providerId)
            activeTab = TAB_EDITOR
            statusMsg = ""
            render()
        }

        fun renderProfilesTab() {
            val profilesArr = aiConfig.optJSONArray("profiles") ?: JSONArray()
            val byokEnabled = aiConfig.optBoolean("enabled", false)
            val multiMode = aiConfig.optBoolean("multiProviderMode", false)
            val autoFailover = aiConfig.optBoolean("autoFailover", true)
            val activeId = aiConfig.optString("activeProfileId", "")

            // Mode & Routing card
            val modeCard = sheet.createCard(elevated = false, accented = byokEnabled)
            val modeHeader = sheet.createRow(Gravity.CENTER_VERTICAL)
            val modeTitle = TextView(sheet.activity).apply {
                text = "Routing & Mode"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(sheet.palette.textPrimary)
            }
            modeHeader.addView(
                modeTitle,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            val modeBadgeText = when {
                hasOAuth && byokEnabled -> "Hybrid (Google + BYOK)"
                hasOAuth -> "Google Account"
                byokEnabled -> "Pure BYOK"
                else -> "Setup Required"
            }
            val modeBadgeTone = when {
                byokEnabled -> NativeBottomSheet.BadgeTone.SUCCESS
                hasOAuth -> NativeBottomSheet.BadgeTone.ACCENT
                else -> NativeBottomSheet.BadgeTone.WARNING
            }
            modeHeader.addView(sheet.createBadge(modeBadgeText, modeBadgeTone))
            modeCard.addView(modeHeader)

            modeCard.addView(sheet.createSpacer(6))
            modeCard.addView(
                sheet.createToggleRow(
                    title = "Enable Custom API Keys (BYOK)",
                    subtitle = if (hasOAuth) {
                        "Use your own API keys side-by-side with Google models"
                    } else {
                        "Route Paragrav directly through your configured API profiles"
                    },
                    checked = byokEnabled,
                ) { next ->
                    val clone = JSONObject(aiConfig.toString())
                    clone.put("enabled", next)
                    persistAndRefreshAiConfig(
                        clone,
                        if (next) "BYOK models enabled." else "BYOK models disabled.",
                    )
                },
            )
            modeCard.addView(sheet.createDivider())
            modeCard.addView(
                sheet.createToggleRow(
                    title = "Multi-Provider Mode",
                    subtitle = "Expose all enabled profiles together in the Model Picker",
                    checked = multiMode,
                ) { next ->
                    val clone = JSONObject(aiConfig.toString())
                    clone.put("multiProviderMode", next)
                    persistAndRefreshAiConfig(
                        clone,
                        if (next) "Multi-Provider Mode enabled." else "Single active profile mode enabled.",
                    )
                },
            )
            modeCard.addView(sheet.createDivider())
            modeCard.addView(
                sheet.createToggleRow(
                    title = "Automatic Failover",
                    subtitle = "Automatically switch to healthy backup profiles on rate-limit or errors",
                    checked = autoFailover,
                ) { next ->
                    val clone = JSONObject(aiConfig.toString())
                    clone.put("autoFailover", next)
                    persistAndRefreshAiConfig(
                        clone,
                        if (next) "Automatic Failover enabled." else "Automatic Failover disabled.",
                    )
                },
            )

            if (hasOAuth) {
                modeCard.addView(sheet.createSpacer(8))
                val byokOnlyBtn = sheet.createCompactButton(
                    label = "Switch to Pure BYOK (No Google Login)",
                    style = NativeBottomSheet.ButtonStyle.SECONDARY,
                ) {
                    if (busyAction) return@createCompactButton
                    busyAction = true
                    setStatus("Switching to Pure BYOK mode...", NativeBottomSheet.BadgeTone.ACCENT)
                    render()
                    bgExecutor.execute {
                        val ok = try {
                            GoogleAccountManager.enterLocalByokMode(appCtx)
                        } catch (_: Throwable) {
                            false
                        }
                        if (closed.get()) return@execute
                        sheet.postOnUi {
                            busyAction = false
                            reloadByokSnapshot()
                            if (ok) {
                                setStatus("Switched to Pure BYOK mode. Core is refreshing.", NativeBottomSheet.BadgeTone.SUCCESS)
                                host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"byokOnly\":true}")
                            } else {
                                setStatus("Could not switch to Pure BYOK mode.", NativeBottomSheet.BadgeTone.DANGER)
                            }
                            render()
                        }
                    }
                }
                modeCard.addView(
                    byokOnlyBtn,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ),
                )
            }
            sheet.addBodyView(modeCard)

            // Health summary / recent failover card if any profile is degraded
            val healthProfiles = healthJson.optJSONObject("profiles")
            val degradedIds = ArrayList<String>()
            if (healthProfiles != null) {
                val keys = healthProfiles.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    val hObj = healthProfiles.optJSONObject(k)
                    val spec = resolveProfileHealth(hObj)
                    if (spec.degraded) degradedIds.add(k)
                }
            }
            if (degradedIds.isNotEmpty()) {
                sheet.addBodyView(sheet.createSpacer(10))
                val healthCard = sheet.createCard(elevated = true)
                val hRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                val hTv = TextView(sheet.activity).apply {
                    text = "${degradedIds.size} profile(s) in cooldown or error state"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(sheet.palette.warning)
                }
                hRow.addView(hTv, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                hRow.addView(
                    sheet.createCompactButton("Reset All", NativeBottomSheet.ButtonStyle.SECONDARY) {
                        AiModelManager.resetProfileHealth(appCtx, null)
                        reloadByokSnapshot()
                        setStatus("Cleared health cooldowns for all profiles.", NativeBottomSheet.BadgeTone.SUCCESS)
                        host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"healthReset\":true}")
                        render()
                    },
                )
                healthCard.addView(hRow)
                sheet.addBodyView(healthCard)
            }

            // Profiles list section
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("Configured Profiles (${profilesArr.length()})"))

            if (profilesArr.length() == 0) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No API Profiles Yet",
                        subtitle = "Add a Gemini, OpenAI, Anthropic, OpenRouter, or custom OpenAI-compatible API key to start using BYOK models.",
                    ),
                )
            } else {
                for (i in 0 until profilesArr.length()) {
                    val p = profilesArr.optJSONObject(i) ?: continue
                    val pid = p.optString("id", "")
                    val pname = p.optString("name", pid).ifBlank { pid }
                    val provId = p.optString("providerId", "custom")
                    val baseUrl = p.optString("baseUrl", "").trim()
                    val wireProto = AiProfileStore.normalizeWireProtocol(p.optString("wireProtocol", ""), provId)
                    val pEnabled = p.optBoolean("enabled", true)
                    val isManagedLocal = p.optBoolean("managedLocalLlm", false) || pid == LocalLlmManager.LOCAL_PROFILE_ID
                    val isActive = pid == activeId && byokEnabled
                    val hasKey = p.optString("apiKey", "").trim().isNotEmpty()
                    val modelsArr = p.optJSONArray("models")
                    var enabledModels = 0
                    val totalModels = modelsArr?.length() ?: 0
                    if (modelsArr != null) {
                        for (mIdx in 0 until modelsArr.length()) {
                            if (modelsArr.optJSONObject(mIdx)?.optBoolean("enabled", true) == true) {
                                enabledModels++
                            }
                        }
                    }
                    val healthSpec = resolveProfileHealth(healthProfiles?.optJSONObject(pid))

                    val card = sheet.createCard(elevated = false, accented = isActive)
                    val topRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val nameTv = TextView(sheet.activity).apply {
                        text = pname
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(sheet.palette.textPrimary)
                        maxLines = 1
                        ellipsize = TextUtils.TruncateAt.END
                    }
                    topRow.addView(
                        nameTv,
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginEnd = sheet.dp(8)
                        },
                    )
                    if (isActive) {
                        topRow.addView(sheet.createBadge("Active", NativeBottomSheet.BadgeTone.ACCENT))
                    } else if (!pEnabled) {
                        topRow.addView(sheet.createBadge("Disabled", NativeBottomSheet.BadgeTone.NEUTRAL))
                    }
                    if (isManagedLocal) {
                        val b = sheet.createBadge("Local AI", NativeBottomSheet.BadgeTone.ACCENT)
                        topRow.addView(
                            b,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(6) },
                        )
                    } else if (healthSpec.label.isNotEmpty()) {
                        val hb = sheet.createBadge(healthSpec.label, healthSpec.tone)
                        topRow.addView(
                            hb,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(6) },
                        )
                    }
                    card.addView(topRow)

                    val keySummary = when {
                        isManagedLocal -> "On-device loopback"
                        hasKey -> "API key configured"
                        AiProfileStore.isKeylessAllowed(provId) -> "Keyless endpoint"
                        else -> "No API key"
                    }
                    val metaTv = TextView(sheet.activity).apply {
                        text = buildString {
                            append(provId.uppercase(Locale.US))
                            append(" · ").append(wireProto)
                            append(" · ").append(keySummary)
                            append(" · ").append(enabledModels).append('/').append(totalModels).append(" models")
                        }
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                        setTextColor(sheet.palette.textSecondary)
                        setLineSpacing(0f, 1.2f)
                    }
                    card.addView(
                        metaTv,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(4) },
                    )

                    if (baseUrl.isNotEmpty()) {
                        val urlTv = TextView(sheet.activity).apply {
                            text = baseUrl
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                            typeface = Typeface.MONOSPACE
                            setTextColor(sheet.palette.textMuted)
                            maxLines = 1
                            ellipsize = TextUtils.TruncateAt.MIDDLE
                        }
                        card.addView(
                            urlTv,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { topMargin = sheet.dp(2) },
                        )
                    }

                    if (healthSpec.degraded && healthSpec.lastError.isNotEmpty()) {
                        val errTv = TextView(sheet.activity).apply {
                            text = healthSpec.lastError
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                            setTextColor(sheet.palette.danger)
                            maxLines = 2
                            ellipsize = TextUtils.TruncateAt.END
                        }
                        card.addView(
                            errTv,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { topMargin = sheet.dp(4) },
                        )
                    }

                    // Action buttons strip (horizontally scrollable so pills never crush on narrow screens)
                    val actionsScroll = HorizontalScrollView(sheet.activity).apply {
                        isHorizontalScrollBarEnabled = false
                        overScrollMode = View.OVER_SCROLL_NEVER
                    }
                    val actionsRow = sheet.createRow(Gravity.CENTER_VERTICAL)

                    fun addActionPill(btn: View) {
                        val lp = LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            if (actionsRow.childCount > 0) marginStart = sheet.dp(8)
                        }
                        actionsRow.addView(btn, lp)
                    }

                    if (!isActive && pEnabled) {
                        addActionPill(
                            sheet.createCompactButton("Use Active", NativeBottomSheet.ButtonStyle.PRIMARY) {
                                val clone = JSONObject(aiConfig.toString())
                                clone.put("enabled", true)
                                clone.put("activeProfileId", pid)
                                persistAndRefreshAiConfig(clone, "Switched active profile to $pname.")
                            },
                        )
                    }

                    if (!isManagedLocal) {
                        val isTestingThis = testingProfileId == pid
                        val testBtn = sheet.createCompactButton(
                            if (isTestingThis) "Testing..." else "Test & Fetch",
                            NativeBottomSheet.ButtonStyle.SECONDARY,
                        ) {
                            testProfileAsync(
                                profileId = pid,
                                providerId = provId,
                                baseUrl = baseUrl,
                                apiKey = p.optString("apiKey", ""),
                                wireProtocol = wireProto,
                                applyToDraft = false,
                            )
                        }
                        testBtn.isEnabled = testingProfileId.isEmpty() && !busyAction
                        addActionPill(testBtn)

                        addActionPill(
                            sheet.createCompactButton("Edit", NativeBottomSheet.ButtonStyle.SECONDARY) {
                                openEditorForProfile(p)
                            },
                        )
                    } else {
                        addActionPill(
                            sheet.createCompactButton("Manage Local AI", NativeBottomSheet.ButtonStyle.PRIMARY) {
                                activeTab = TAB_LOCAL_AI
                                loadLocalStateAsync()
                            },
                        )
                    }

                    addActionPill(
                        sheet.createCompactButton(
                            if (pEnabled) "Disable" else "Enable",
                            NativeBottomSheet.ButtonStyle.SECONDARY,
                        ) {
                            val clone = JSONObject(aiConfig.toString())
                            val arr = clone.optJSONArray("profiles")
                            if (arr != null) {
                                for (k in 0 until arr.length()) {
                                    val item = arr.optJSONObject(k)
                                    if (item != null && item.optString("id", "") == pid) {
                                        item.put("enabled", !pEnabled)
                                        break
                                    }
                                }
                            }
                            persistAndRefreshAiConfig(
                                clone,
                                if (pEnabled) "Disabled $pname." else "Enabled $pname.",
                            )
                        },
                    )

                    if (healthSpec.degraded) {
                        addActionPill(
                            sheet.createCompactButton("Reset Health", NativeBottomSheet.ButtonStyle.SECONDARY) {
                                AiModelManager.resetProfileHealth(appCtx, pid)
                                reloadByokSnapshot()
                                setStatus("Reset health for $pname.", NativeBottomSheet.BadgeTone.SUCCESS)
                                render()
                            },
                        )
                    }

                    if (!isManagedLocal) {
                        addActionPill(
                            sheet.createCompactButton("Delete", NativeBottomSheet.ButtonStyle.DANGER) {
                                val clone = JSONObject(aiConfig.toString())
                                val oldArr = clone.optJSONArray("profiles")
                                val nextArr = JSONArray()
                                if (oldArr != null) {
                                    for (k in 0 until oldArr.length()) {
                                        val item = oldArr.optJSONObject(k) ?: continue
                                        if (item.optString("id", "") != pid) {
                                            nextArr.put(item)
                                        }
                                    }
                                }
                                clone.put("profiles", nextArr)
                                if (clone.optString("activeProfileId", "") == pid) {
                                    clone.put("activeProfileId", "")
                                }
                                persistAndRefreshAiConfig(clone, "Deleted profile $pname.")
                            },
                        )
                    }

                    actionsScroll.addView(actionsRow)
                    card.addView(
                        actionsScroll,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(10) },
                    )
                    sheet.addBodyView(
                        card,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            if (i > 0) topMargin = sheet.dp(10)
                        },
                    )
                }
            }

            // Footer
            val footerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val addBtn = sheet.createPrimaryButton("+ Add Profile") {
                openEditorForNew("gemini")
            }
            val refreshBtn = sheet.createSecondaryButton("Refresh") {
                reloadByokSnapshot()
                setStatus("Refreshed AI profile configuration & health.", NativeBottomSheet.BadgeTone.ACCENT)
                render()
            }
            footerRow.addView(
                addBtn,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            footerRow.addView(
                refreshBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            sheet.setFooterViews(footerRow)
        }

        fun renderEditorTab() {
            sheet.addBodyView(
                sheet.createSectionLabel(if (draft.isNew) "New BYOK Profile" else "Edit BYOK Profile"),
            )

            // Provider preset chips
            val presetLabels = PROVIDER_PRESETS.map { it.label }
            val selectedPresetIdx = PROVIDER_PRESETS.indexOfFirst { it.id == draft.providerId }.coerceAtLeast(0)
            sheet.addBodyView(
                sheet.createTabBar(presetLabels, selectedPresetIdx) { idx ->
                    val chosen = PROVIDER_PRESETS[idx]
                    draft.providerId = chosen.id
                    draft.wireProtocol = chosen.defaultWireProtocol
                    val defaultsProv = aiConfig.optJSONObject("providers")?.optJSONObject(chosen.id)
                    val defaultUrl = defaultsProv?.optString("baseUrl", "")?.trim().orEmpty()
                        .ifEmpty { chosen.defaultBaseUrl }
                    draft.baseUrl = defaultUrl
                    if (draft.isNew) {
                        draft.name = nextProfileName(aiConfig, chosen.id, chosen.label)
                        val defModels = defaultsProv?.optJSONArray("models")
                        draft.models = if (defModels != null) JSONArray(defModels.toString()) else JSONArray()
                    }
                    render()
                },
            )

            sheet.addBodyView(sheet.createSpacer(12))
            val formCard = sheet.createCard(elevated = false)

            fun addFieldLabel(label: String, topMarginDp: Int = 0) {
                val tv = TextView(sheet.activity).apply {
                    text = label
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(sheet.palette.textSecondary)
                }
                formCard.addView(
                    tv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (topMarginDp > 0) topMargin = sheet.dp(topMarginDp)
                        bottomMargin = sheet.dp(4)
                    },
                )
            }

            addFieldLabel("Profile Name")
            val nameInput = sheet.createTextInput(
                hint = "e.g. Gemini Primary",
                initialValue = draft.name,
            )
            formCard.addView(nameInput)

            addFieldLabel("API Key", topMarginDp = 10)
            val keyHint = if (!draft.isNew && draft.existingApiKey.isNotEmpty()) {
                "Key saved — leave blank to keep existing key"
            } else {
                "Paste provider API key (sk-..., AIza..., etc.)"
            }
            val apiKeyInput = sheet.createTextInput(
                hint = keyHint,
                initialValue = draft.apiKeyInput,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                isPassword = true,
            )
            formCard.addView(apiKeyInput)

            addFieldLabel("Base URL", topMarginDp = 10)
            val baseUrlInput = sheet.createTextInput(
                hint = "https://api.example.com/v1",
                initialValue = draft.baseUrl,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
            )
            formCard.addView(baseUrlInput)

            addFieldLabel("Wire Protocol", topMarginDp = 10)
            val protoIdx = WIRE_PROTOCOLS.indexOfFirst { it.first == draft.wireProtocol }.coerceAtLeast(0)
            formCard.addView(
                sheet.createTabBar(
                    WIRE_PROTOCOLS.map { it.second },
                    protoIdx,
                ) { idx ->
                    draft.name = nameInput.text?.toString()?.trim().orEmpty().ifEmpty { draft.name }
                    draft.apiKeyInput = apiKeyInput.text?.toString()?.trim().orEmpty()
                    draft.baseUrl = baseUrlInput.text?.toString()?.trim().orEmpty()
                    draft.wireProtocol = WIRE_PROTOCOLS[idx].first
                    render()
                },
            )

            sheet.addBodyView(formCard)

            // Models list on this profile
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("Profile Models (${draft.models.length()})"))
            if (draft.models.length() == 0) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No Models Loaded Yet",
                        subtitle = "Tap Test & Fetch below to discover available models from this endpoint.",
                    ),
                )
            } else {
                val modelsCard = sheet.createCard(elevated = false)
                val indexedModels = ArrayList<Pair<Int, JSONObject>>()
                for (mi in 0 until draft.models.length()) {
                    val mm = draft.models.optJSONObject(mi) ?: continue
                    if (mm.optString("modelId", "").trim().isNotEmpty()) indexedModels.add(Pair(mi, mm))
                }
                indexedModels.sortWith(compareBy<Pair<Int, JSONObject>> { if (it.second.optBoolean("enabled", true)) 0 else 1 }.thenBy { it.first })
                val maxDisplay = minOf(indexedModels.size, 40)
                for (di in 0 until maxDisplay) {
                    val m = indexedModels[di].second
                    val mid = m.optString("modelId", "").trim()
                    if (mid.isEmpty()) continue
                    val disp = m.optString("displayName", mid).ifBlank { mid }
                    val mEnabled = m.optBoolean("enabled", true)
                    if (di > 0) modelsCard.addView(sheet.createDivider())
                    modelsCard.addView(
                        sheet.createToggleRow(
                            title = disp,
                            subtitle = if (disp != mid) mid else null,
                            checked = mEnabled,
                        ) { checked ->
                            m.put("enabled", checked)
                            render()
                        },
                    )
                }
                if (indexedModels.size > maxDisplay) {
                    val moreTv = TextView(sheet.activity).apply {
                        text = "+ ${indexedModels.size - maxDisplay} more models saved on this profile"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                        setTextColor(sheet.palette.textMuted)
                        setPadding(sheet.dp(4), sheet.dp(8), sheet.dp(4), 0)
                    }
                    modelsCard.addView(moreTv)
                }
                sheet.addBodyView(modelsCard)
            }

            // Footer: Save & Test
            fun syncInputsIntoDraft() {
                draft.name = nameInput.text?.toString()?.trim().orEmpty().ifEmpty { draft.providerId }
                draft.apiKeyInput = apiKeyInput.text?.toString()?.trim().orEmpty()
                draft.baseUrl = baseUrlInput.text?.toString()?.trim().orEmpty()
            }

            val footerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val saveBtn = sheet.createPrimaryButton(if (busyAction) "Saving..." else "Save & Apply") {
                syncInputsIntoDraft()
                val effectiveKey = draft.apiKeyInput.ifEmpty { draft.existingApiKey }
                if (effectiveKey.isEmpty() && !AiProfileStore.isKeylessAllowed(draft.providerId)) {
                    setStatus("Enter an API key for ${draft.providerId}.", NativeBottomSheet.BadgeTone.WARNING)
                    render()
                    return@createPrimaryButton
                }
                if (draft.baseUrl.isEmpty()) {
                    setStatus("Base URL is required.", NativeBottomSheet.BadgeTone.WARNING)
                    render()
                    return@createPrimaryButton
                }
                val clone = JSONObject(aiConfig.toString())
                val profs = clone.optJSONArray("profiles") ?: JSONArray().also { clone.put("profiles", it) }
                val targetId = if (draft.id.isNotEmpty()) draft.id else "prof_${UUID.randomUUID().toString().take(8)}"
                val entry = JSONObject().apply {
                    put("id", targetId)
                    put("name", draft.name)
                    put("providerId", draft.providerId)
                    put("apiKey", effectiveKey)
                    put("baseUrl", draft.baseUrl)
                    put("wireProtocol", draft.wireProtocol)
                    put("enabled", draft.enabled)
                    put("models", JSONArray(draft.models.toString()))
                }
                var replaced = false
                for (k in 0 until profs.length()) {
                    val existing = profs.optJSONObject(k)
                    if (existing != null && existing.optString("id", "") == targetId) {
                        val existingHeaders = existing.optJSONObject("customHeaders")
                        if (existingHeaders != null) {
                            entry.put("customHeaders", existingHeaders)
                        }
                        profs.put(k, entry)
                        replaced = true
                        break
                    }
                }
                if (!replaced) {
                    profs.put(entry)
                }
                clone.put("enabled", true)
                if (draft.isNew || clone.optString("activeProfileId", "").isEmpty()) {
                    clone.put("activeProfileId", targetId)
                }
                activeTab = TAB_PROFILES
                persistAndRefreshAiConfig(clone, "Saved profile ${draft.name}.")
            }
            saveBtn.isEnabled = !busyAction

            val testBtn = sheet.createSecondaryButton(
                if (testingProfileId.isNotEmpty()) "Testing..." else "Test & Fetch",
            ) {
                syncInputsIntoDraft()
                val effectiveKey = draft.apiKeyInput.ifEmpty { draft.existingApiKey }
                testProfileAsync(
                    profileId = draft.id,
                    providerId = draft.providerId,
                    baseUrl = draft.baseUrl,
                    apiKey = effectiveKey,
                    wireProtocol = draft.wireProtocol,
                    applyToDraft = true,
                )
            }
            testBtn.isEnabled = testingProfileId.isEmpty() && !busyAction

            footerRow.addView(
                saveBtn,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            footerRow.addView(
                testBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            sheet.setFooterViews(footerRow)
        }

        fun renderLocalAiTab() {
            val st = localState
            if (localLoading && st == null) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "Loading Local AI Status...",
                        subtitle = "Checking hardware accelerators, installed runtimes, and on-device models.",
                    ),
                )
                sheet.clearFooter()
                return
            }

            val runtime = st?.optJSONObject("runtime")
            val server = st?.optJSONObject("server")
            val device = st?.optJSONObject("device")
            val settings = st?.optJSONObject("settings")
            val models = st?.optJSONArray("models") ?: JSONArray()

            val llamaInstalled = runtime?.optBoolean("installed", false) == true
            val llamaInstalling = runtime?.optBoolean("installing", false) == true
            val needsRepair = runtime?.optBoolean("needsRepair", false) == true
            val liteRtObj = runtime?.optJSONObject("litert")
            val liteRtInstalled = liteRtObj?.optBoolean("installed", false) == true
            val npuObj = runtime?.optJSONObject("npu")
            val npuDetected = npuObj?.optBoolean("detected", false) == true ||
                device?.optBoolean("npuDetected", false) == true
            val npuName = npuObj?.optString("name", "")?.ifBlank { null }
                ?: device?.optString("npuName", "")?.ifBlank { null }
                ?: "CPU / GPU"

            val serverRunning = server?.optBoolean("running", false) == true
            val serverStateStr = server?.optString("state", "stopped") ?: "stopped"
            val loadedModelId = server?.optString("loadedModelId", "") ?: ""
            val loadedBackend = server?.optString("loadedBackend", "") ?: ""
            val loadedEngine = server?.optString("engine", "") ?: ""
            val effCtx = server?.optInt("effectiveContextSize", 0) ?: 0
            val serverPort = server?.optInt("port", LocalModelStore.DEFAULT_PORT) ?: LocalModelStore.DEFAULT_PORT
            val serverLastErr = server?.optString("lastError", "") ?: ""

            // 1. Hardware & Runtimes card
            val hwCard = sheet.createCard(elevated = false, accented = serverRunning)
            val hwTop = sheet.createRow(Gravity.CENTER_VERTICAL)
            val hwTitle = TextView(sheet.activity).apply {
                text = "On-Device Inference Runtime"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(sheet.palette.textPrimary)
            }
            hwTop.addView(hwTitle, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            val srvBadgeTone = when {
                serverRunning -> NativeBottomSheet.BadgeTone.SUCCESS
                serverStateStr == "starting" -> NativeBottomSheet.BadgeTone.WARNING
                serverStateStr == "error" -> NativeBottomSheet.BadgeTone.DANGER
                else -> NativeBottomSheet.BadgeTone.NEUTRAL
            }
            hwTop.addView(sheet.createBadge(serverStateStr.uppercase(Locale.US), srvBadgeTone))
            hwCard.addView(hwTop)

            if (device != null) {
                val totalRam = device.optLong("totalRamMb", 0L)
                val availRam = device.optLong("availRamMb", 0L)
                val freeStorage = device.optLong("freeStorageMb", 0L)
                val cores = device.optInt("cpuCores", 0)
                val devTv = TextView(sheet.activity).apply {
                    text = buildString {
                        append("RAM: ").append(availRam).append(" / ").append(totalRam).append(" MB")
                        append(" · Free Storage: ").append(freeStorage).append(" MB")
                        if (cores > 0) append(" · ").append(cores).append(" cores")
                        if (npuDetected) append("\nAccelerator: ").append(npuName)
                    }
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(sheet.palette.textSecondary)
                    setLineSpacing(0f, 1.25f)
                }
                hwCard.addView(
                    devTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            if (serverRunning && loadedModelId.isNotEmpty()) {
                val activeTv = TextView(sheet.activity).apply {
                    text = "Loaded: $loadedModelId ($loadedEngine · $loadedBackend · ctx $effCtx · :$serverPort)"
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    typeface = Typeface.DEFAULT_BOLD
                    setTextColor(sheet.palette.success)
                }
                hwCard.addView(
                    activeTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            } else if (serverLastErr.isNotEmpty()) {
                val errTv = TextView(sheet.activity).apply {
                    text = serverLastErr
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                    setTextColor(sheet.palette.danger)
                }
                hwCard.addView(
                    errTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            if (localLogLine.isNotEmpty()) {
                val logTv = TextView(sheet.activity).apply {
                    text = localLogLine
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    typeface = Typeface.MONOSPACE
                    setTextColor(sheet.palette.textMuted)
                    maxLines = 3
                    ellipsize = TextUtils.TruncateAt.END
                }
                hwCard.addView(
                    logTv,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(6) },
                )
            }

            // Runtime badges + install/stop controls
            val rtBadges = sheet.createRow(Gravity.CENTER_VERTICAL)
            rtBadges.addView(
                sheet.createBadge(
                    if (llamaInstalled && !needsRepair) "llama.cpp Ready" else if (needsRepair) "llama.cpp Repair" else "llama.cpp Missing",
                    if (llamaInstalled && !needsRepair) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.WARNING,
                ),
            )
            rtBadges.addView(
                sheet.createBadge(
                    if (liteRtInstalled) "LiteRT-LM Ready" else "LiteRT-LM Optional",
                    if (liteRtInstalled) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.NEUTRAL,
                ),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            hwCard.addView(
                rtBadges,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(10) },
            )

            val rtActionsScroll = HorizontalScrollView(sheet.activity).apply {
                isHorizontalScrollBarEnabled = false
                overScrollMode = View.OVER_SCROLL_NEVER
            }
            val rtActions = sheet.createRow(Gravity.CENTER_VERTICAL)

            fun addRtBtn(v: View) {
                rtActions.addView(
                    v,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (rtActions.childCount > 0) marginStart = sheet.dp(8)
                    },
                )
            }

            if (serverRunning) {
                addRtBtn(
                    sheet.createCompactButton("Stop Server", NativeBottomSheet.ButtonStyle.DANGER) {
                        setStatus("Stopping local inference server...", NativeBottomSheet.BadgeTone.ACCENT)
                        render()
                        bgExecutor.execute {
                            LocalLlmManager.stopServer()
                            if (closed.get()) return@execute
                            sheet.postOnUi {
                                setStatus("Local AI server stopped.", NativeBottomSheet.BadgeTone.SUCCESS)
                                loadLocalStateAsync(silent = true)
                            }
                        }
                    },
                )
            }
            if (!llamaInstalled || needsRepair) {
                val installLlamaBtn = sheet.createCompactButton(
                    if (llamaInstalling) "Installing..." else if (needsRepair) "Repair llama.cpp" else "Install llama.cpp",
                    NativeBottomSheet.ButtonStyle.PRIMARY,
                ) {
                    val preferredBackend = settings?.optString("backend", LocalModelStore.DEFAULT_BACKEND)
                        ?: LocalModelStore.DEFAULT_BACKEND
                    setStatus("Installing llama.cpp runtime ($preferredBackend)...", NativeBottomSheet.BadgeTone.ACCENT)
                    render()
                    LocalLlmManager.installRuntimeAsync(appCtx, preferredBackend) { ev ->
                        if (closed.get() || ev == null) return@installRuntimeAsync
                        val t = ev.optString("type", "")
                        val msg = ev.optString("message", "")
                        sheet.postOnUi {
                            if (msg.isNotEmpty()) localLogLine = msg.lines().lastOrNull().orEmpty()
                            when (t) {
                                "install_done" -> {
                                    setStatus("llama.cpp runtime installed and verified.", NativeBottomSheet.BadgeTone.SUCCESS)
                                    loadLocalStateAsync(silent = true)
                                }
                                "install_error" -> {
                                    setStatus(msg.ifBlank { "llama.cpp install failed." }, NativeBottomSheet.BadgeTone.DANGER)
                                    loadLocalStateAsync(silent = true)
                                }
                                else -> render()
                            }
                        }
                    }
                }
                installLlamaBtn.isEnabled = !llamaInstalling
                addRtBtn(installLlamaBtn)
            }
            if (!liteRtInstalled) {
                addRtBtn(
                    sheet.createCompactButton("Install LiteRT-LM", NativeBottomSheet.ButtonStyle.SECONDARY) {
                        setStatus("Installing Google AI Edge LiteRT-LM runtime...", NativeBottomSheet.BadgeTone.ACCENT)
                        render()
                        LocalLlmManager.installLiteRtRuntimeAsync(appCtx) { ev ->
                            if (closed.get() || ev == null) return@installLiteRtRuntimeAsync
                            val t = ev.optString("type", "")
                            val msg = ev.optString("message", "")
                            sheet.postOnUi {
                                if (msg.isNotEmpty()) localLogLine = msg.lines().lastOrNull().orEmpty()
                                if (t.contains("done") || ev.optBoolean("ok", false)) {
                                    setStatus("LiteRT-LM runtime ready.", NativeBottomSheet.BadgeTone.SUCCESS)
                                    loadLocalStateAsync(silent = true)
                                } else if (t.contains("error")) {
                                    setStatus(msg.ifBlank { "LiteRT-LM install failed." }, NativeBottomSheet.BadgeTone.DANGER)
                                    loadLocalStateAsync(silent = true)
                                } else {
                                    render()
                                }
                            }
                        }
                    },
                )
            }

            if (rtActions.childCount > 0) {
                rtActionsScroll.addView(rtActions)
                hwCard.addView(
                    rtActionsScroll,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }
            sheet.addBodyView(hwCard)

            // 2. Installed Local Models
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("On-Device Models (${models.length()})"))

            if (models.length() == 0) {
                sheet.addBodyView(
                    sheet.createEmptyState(
                        title = "No Local Models Installed",
                        subtitle = "Scan internal storage for existing .gguf / .litertlm files or pick a model file zero-copy.",
                    ),
                )
            } else {
                for (i in 0 until models.length()) {
                    val m = models.optJSONObject(i) ?: continue
                    val mid = m.optString("id", "")
                    if (mid.isEmpty()) continue
                    val disp = m.optString("displayName", mid).ifBlank { mid }
                    val fmt = m.optString("format", "gguf").uppercase(Locale.US)
                    val engine = m.optString("engine", "llama.cpp")
                    val sizeMb = m.optLong("sizeMb", 0L)
                    val isLinked = !m.optBoolean("managedFile", true)
                    val isLoaded = serverRunning && loadedModelId == mid

                    val mCard = sheet.createCard(elevated = false, accented = isLoaded)
                    val mTop = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val mName = TextView(sheet.activity).apply {
                        text = disp
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(sheet.palette.textPrimary)
                        maxLines = 1
                        ellipsize = TextUtils.TruncateAt.END
                    }
                    mTop.addView(
                        mName,
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginEnd = sheet.dp(8)
                        },
                    )
                    mTop.addView(sheet.createBadge(fmt, NativeBottomSheet.BadgeTone.ACCENT))
                    if (isLoaded) {
                        mTop.addView(
                            sheet.createBadge("Running", NativeBottomSheet.BadgeTone.SUCCESS),
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(6) },
                        )
                    }
                    mCard.addView(mTop)

                    val mMeta = TextView(sheet.activity).apply {
                        text = buildString {
                            append(sizeMb).append(" MB · ").append(engine)
                            if (isLinked) append(" · Zero-Copy Storage")
                        }
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                        setTextColor(sheet.palette.textSecondary)
                    }
                    mCard.addView(
                        mMeta,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(4) },
                    )

                    val mActions = sheet.createRow(Gravity.CENTER_VERTICAL)
                    if (isLoaded) {
                        mActions.addView(
                            sheet.createCompactButton("Stop", NativeBottomSheet.ButtonStyle.DANGER) {
                                bgExecutor.execute {
                                    LocalLlmManager.stopServer()
                                    if (closed.get()) return@execute
                                    sheet.postOnUi {
                                        setStatus("Stopped $disp.", NativeBottomSheet.BadgeTone.SUCCESS)
                                        loadLocalStateAsync(silent = true)
                                    }
                                }
                            },
                        )
                    } else {
                        mActions.addView(
                            sheet.createCompactButton("Start Model", NativeBottomSheet.ButtonStyle.PRIMARY) {
                                setStatus("Starting $disp...", NativeBottomSheet.BadgeTone.ACCENT)
                                render()
                                val res = LocalLlmManager.startServerAsync(appCtx, mid, null, 0) { ev ->
                                    if (closed.get() || ev == null) return@startServerAsync
                                    val t = ev.optString("type", "")
                                    sheet.postOnUi {
                                        when (t) {
                                            "server_started" -> {
                                                setStatus("Local model $disp is running.", NativeBottomSheet.BadgeTone.SUCCESS)
                                                host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"localStarted\":true}")
                                                loadLocalStateAsync(silent = true)
                                            }
                                            "server_error" -> {
                                                val err = ev.optString("error", "Failed to start local model.")
                                                setStatus(err, NativeBottomSheet.BadgeTone.DANGER)
                                                loadLocalStateAsync(silent = true)
                                            }
                                            else -> loadLocalStateAsync(silent = true)
                                        }
                                    }
                                }
                                if (!res.optBoolean("ok", false)) {
                                    setStatus(
                                        res.optString("error", "Could not start $disp."),
                                        NativeBottomSheet.BadgeTone.DANGER,
                                    )
                                    render()
                                }
                            },
                        )
                    }
                    mActions.addView(
                        sheet.createCompactButton(
                            if (isLinked) "Unlink" else "Delete",
                            NativeBottomSheet.ButtonStyle.DANGER,
                        ) {
                            bgExecutor.execute {
                                if (mid == LocalLlmManager.getLoadedModelId()) {
                                    LocalLlmManager.stopServer()
                                }
                                val del = LocalModelStore.deleteModelDetailed(appCtx, mid)
                                LocalLlmManager.syncAiProfile(appCtx)
                                if (closed.get()) return@execute
                                sheet.postOnUi {
                                    reloadByokSnapshot()
                                    if (del.ok) {
                                        val note = if (del.preservedExternalFile) {
                                            "Unlinked $disp (original file on storage preserved)."
                                        } else {
                                            "Deleted local model $disp."
                                        }
                                        setStatus(note, NativeBottomSheet.BadgeTone.SUCCESS)
                                        host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"localDeleted\":true}")
                                    } else {
                                        setStatus("Could not remove $disp.", NativeBottomSheet.BadgeTone.DANGER)
                                    }
                                    loadLocalStateAsync(silent = true)
                                }
                            }
                        },
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { marginStart = sheet.dp(8) },
                    )
                    mCard.addView(
                        mActions,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(10) },
                    )
                    sheet.addBodyView(
                        mCard,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            if (i > 0) topMargin = sheet.dp(10)
                        },
                    )
                }
            }

            // 3. Storage scan results (if scanned)
            val foundArr = scannedFiles
            if (foundArr != null) {
                sheet.addBodyView(sheet.createSpacer(12))
                sheet.addBodyView(sheet.createSectionLabel("Scanned Storage Files (${foundArr.length()})"))
                if (foundArr.length() == 0) {
                    sheet.addBodyView(
                        sheet.createStatusBanner(
                            "No .gguf or .litertlm model files found in common storage folders.",
                            NativeBottomSheet.BadgeTone.NEUTRAL,
                        ),
                    )
                } else {
                    for (i in 0 until minOf(foundArr.length(), 15)) {
                        val f = foundArr.optJSONObject(i) ?: continue
                        val fPath = f.optString("path", "")
                        val fName = f.optString("displayName", f.optString("filename", fPath))
                        val fSize = f.optLong("sizeMb", 0L)
                        val fFmt = f.optString("format", "").uppercase(Locale.US)
                        val already = f.optBoolean("alreadyAdded", false)
                        val sCard = sheet.createCard(elevated = true)
                        val sRow = sheet.createRow(Gravity.CENTER_VERTICAL)
                        val sCol = LinearLayout(sheet.activity).apply { orientation = LinearLayout.VERTICAL }
                        sCol.addView(
                            TextView(sheet.activity).apply {
                                text = fName
                                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
                                typeface = Typeface.DEFAULT_BOLD
                                setTextColor(sheet.palette.textPrimary)
                                maxLines = 1
                                ellipsize = TextUtils.TruncateAt.END
                            },
                        )
                        sCol.addView(
                            TextView(sheet.activity).apply {
                                text = "$fFmt · ${fSize} MB"
                                setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                                setTextColor(sheet.palette.textMuted)
                            },
                        )
                        sRow.addView(
                            sCol,
                            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                                marginEnd = sheet.dp(8)
                            },
                        )
                        if (already) {
                            sRow.addView(sheet.createBadge("Added", NativeBottomSheet.BadgeTone.SUCCESS))
                        } else {
                            sRow.addView(
                                sheet.createCompactButton("Link", NativeBottomSheet.ButtonStyle.PRIMARY) {
                                    bgExecutor.execute {
                                        val imp = LocalModelStore.registerExternalModelFile(appCtx, fPath)
                                        if (imp.optBoolean("ok", false)) {
                                            LocalLlmManager.syncAiProfile(appCtx)
                                        }
                                        if (closed.get()) return@execute
                                        sheet.postOnUi {
                                            reloadByokSnapshot()
                                            if (imp.optBoolean("ok", false)) {
                                                f.put("alreadyAdded", true)
                                                setStatus("Linked $fName zero-copy.", NativeBottomSheet.BadgeTone.SUCCESS)
                                                host.notifyStateChanged(NativeSheetRouter.SHEET_AI_MODELS, "{\"localImported\":true}")
                                                loadLocalStateAsync(silent = true)
                                            } else {
                                                setStatus(
                                                    imp.optString("error", "Failed to link model."),
                                                    NativeBottomSheet.BadgeTone.DANGER,
                                                )
                                                render()
                                            }
                                        }
                                    }
                                },
                            )
                        }
                        sCard.addView(sRow)
                        sheet.addBodyView(
                            sCard,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply {
                                if (i > 0) topMargin = sheet.dp(8)
                            },
                        )
                    }
                }
            }

            // 4. Local AI quick settings (Backend & Context Size)
            if (settings != null) {
                sheet.addBodyView(sheet.createSpacer(12))
                sheet.addBodyView(sheet.createSectionLabel("Local Inference Preferences"))
                val prefCard = sheet.createCard(elevated = false)
                val curBackend = settings.optString("backend", LocalModelStore.DEFAULT_BACKEND)
                val bIdx = LOCAL_BACKENDS.indexOf(curBackend).coerceAtLeast(0)
                prefCard.addView(
                    TextView(sheet.activity).apply {
                        text = "Preferred Backend"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(sheet.palette.textSecondary)
                    },
                )
                prefCard.addView(sheet.createSpacer(6))
                prefCard.addView(
                    sheet.createTabBar(LOCAL_BACKENDS.map { it.uppercase(Locale.US) }, bIdx) { idx ->
                        val nextB = LOCAL_BACKENDS[idx]
                        bgExecutor.execute {
                            LocalModelStore.updateSettings(appCtx, JSONObject().put("backend", nextB))
                            LocalLlmManager.syncAiProfile(appCtx)
                            if (closed.get()) return@execute
                            sheet.postOnUi {
                                setStatus("Preferred backend set to ${nextB.uppercase(Locale.US)}.", NativeBottomSheet.BadgeTone.SUCCESS)
                                loadLocalStateAsync(silent = true)
                            }
                        }
                    },
                )

                val curCtx = settings.optInt("contextSize", 8192)
                val cIdx = LOCAL_CTX_PRESETS.indexOf(curCtx).let { if (it >= 0) it else 1 }
                prefCard.addView(sheet.createSpacer(10))
                prefCard.addView(
                    TextView(sheet.activity).apply {
                        text = "Context Window (tokens)"
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(sheet.palette.textSecondary)
                    },
                )
                prefCard.addView(sheet.createSpacer(6))
                prefCard.addView(
                    sheet.createTabBar(LOCAL_CTX_PRESETS.map { "${it / 1024}K" }, cIdx) { idx ->
                        val nextCtx = LOCAL_CTX_PRESETS[idx]
                        bgExecutor.execute {
                            LocalModelStore.updateSettings(appCtx, JSONObject().put("contextSize", nextCtx))
                            LocalLlmManager.syncAiProfile(appCtx)
                            if (closed.get()) return@execute
                            sheet.postOnUi {
                                setStatus("Context window set to $nextCtx tokens.", NativeBottomSheet.BadgeTone.SUCCESS)
                                loadLocalStateAsync(silent = true)
                            }
                        }
                    },
                )
                sheet.addBodyView(prefCard)
            }

            // Footer: Scan Storage + Pick File + Refresh
            val footerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val scanBtn = sheet.createPrimaryButton(if (localScanning) "Scanning..." else "Scan Storage") {
                if (localScanning) return@createPrimaryButton
                localScanning = true
                render()
                bgExecutor.execute {
                    val res = try {
                        LocalModelStore.scanExternalStorageForModels(appCtx)
                    } catch (_: Throwable) {
                        JSONObject().put("ok", false).put("files", JSONArray())
                    }
                    if (closed.get()) return@execute
                    sheet.postOnUi {
                        localScanning = false
                        val files = res.optJSONArray("files") ?: JSONArray()
                        scannedFiles = files
                        setStatus(
                            "Found ${files.length()} model file(s) on storage.",
                            NativeBottomSheet.BadgeTone.ACCENT,
                        )
                        render()
                    }
                }
            }
            scanBtn.isEnabled = !localScanning

            val pickBtn = sheet.createSecondaryButton("Pick File") {
                val mainAct = host.activity as? MainActivity
                if (mainAct != null) {
                    mainAct.launchLocalModelFilePicker()
                    sheet.dismiss(animated = true)
                } else {
                    setStatus("File picker requires MainActivity.", NativeBottomSheet.BadgeTone.WARNING)
                    render()
                }
            }

            footerRow.addView(
                scanBtn,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            footerRow.addView(
                pickBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            sheet.setFooterViews(footerRow)
        }

        render = {
            if (!closed.get()) {
                val profCount = aiConfig.optJSONArray("profiles")?.length() ?: 0
                val modeSub = if (hasOAuth) {
                    "Hybrid Mode (Google + BYOK) · $profCount profile(s)"
                } else {
                    "Pure BYOK / Local AI · $profCount profile(s)"
                }
                sheet.setHeader("AI Models & API Keys", modeSub)
                sheet.clearBody()

                val tabBar = sheet.createTabBar(
                    tabs = listOf(
                        "BYOK Profiles",
                        if (draft.isNew) "Add Profile" else "Edit Profile",
                        "Local AI",
                    ),
                    selectedIndex = activeTab,
                ) { nextTab ->
                    if (nextTab != activeTab) {
                        activeTab = nextTab
                        if (nextTab == TAB_LOCAL_AI && localState == null && !localLoading) {
                            loadLocalStateAsync()
                        } else {
                            render()
                        }
                    }
                }
                sheet.addBodyView(tabBar)
                sheet.addBodyView(sheet.createSpacer(12))

                if (statusMsg.isNotEmpty()) {
                    sheet.addBodyView(sheet.createStatusBanner(statusMsg, statusTone))
                    sheet.addBodyView(sheet.createSpacer(10))
                }

                when (activeTab) {
                    TAB_PROFILES -> renderProfilesTab()
                    TAB_EDITOR -> renderEditorTab()
                    TAB_LOCAL_AI -> renderLocalAiTab()
                }
            }
        }

        sheet.addOnDismissListener {
            closed.set(true)
        }
        sheet.setOnThemeChangedListener {
            render()
        }

        render()
        return sheet
    }

    /**
     * Persists [cfg] via [AiModelManager.saveConfigJson] and refreshes the running core's
     * model catalog in-place (matching `AndroidBridge.saveAiConfig`), falling back to a core
     * restart only when required.
     */
    private fun saveAiConfigAndRefresh(ctx: Context, cfg: JSONObject): Boolean {
        val saved = AiModelManager.saveConfigJson(ctx, cfg.toString())
        if (saved) {
            val hasOAuth = try {
                OAuthTokenStore.hasToken(ctx)
            } catch (_: Throwable) {
                false
            }
            val wasPendingAddAccount = !hasOAuth && GoogleAccountManager.isPendingAddAccount(ctx)
            if (wasPendingAddAccount) {
                GoogleAccountManager.clearPendingAddAccount(ctx)
            }
            if (AiModelManager.isHybridModeActive(ctx) && CoreRuntimeState.serverUrl != null) {
                if (CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(ctx)) {
                    CoreServerService.restartCore(ctx)
                }
            } else if (AiModelManager.shouldLiveRefreshPureByokSave(
                    hasOAuth,
                    wasPendingAddAccount,
                    CoreRuntimeState.serverUrl != null,
                    CoreRuntimeState.restarting,
                    AiModelManager.isCoreRunningInGatewayMode(),
                    AiModelManager.getCoreGatewayWireProtocol(),
                    AiModelManager.getConfig(ctx),
                )
            ) {
                CloudCodeHybridProxy.invalidateGatewayModelCacheAsync(ctx)
            } else {
                CoreServerService.restartCore(ctx)
            }
        }
        return saved
    }

    private fun buildNewDraft(cfg: JSONObject, providerId: String): ProfileDraft {
        val preset = PROVIDER_PRESETS.firstOrNull { it.id == providerId } ?: PROVIDER_PRESETS[0]
        val provObj = cfg.optJSONObject("providers")?.optJSONObject(preset.id)
        val defaultUrl = provObj?.optString("baseUrl", "")?.trim().orEmpty()
            .ifEmpty { preset.defaultBaseUrl }
        val defaultProto = AiProfileStore.normalizeWireProtocol(
            provObj?.optString("wireProtocol", preset.defaultWireProtocol),
            preset.id,
        )
        val defModels = provObj?.optJSONArray("models")
        return ProfileDraft(
            id = "",
            isNew = true,
            providerId = preset.id,
            name = nextProfileName(cfg, preset.id, preset.label),
            apiKeyInput = "",
            existingApiKey = "",
            baseUrl = defaultUrl,
            wireProtocol = defaultProto,
            enabled = true,
            models = if (defModels != null) JSONArray(defModels.toString()) else JSONArray(),
        )
    }

    private fun nextProfileName(cfg: JSONObject, providerId: String, label: String): String {
        val profs = cfg.optJSONArray("profiles")
        var count = 0
        if (profs != null) {
            for (i in 0 until profs.length()) {
                if (profs.optJSONObject(i)?.optString("providerId", "") == providerId) {
                    count++
                }
            }
        }
        return "$label #${count + 1}"
    }

    @JvmStatic
    internal fun mergeFetchedModels(existing: JSONArray?, fetched: JSONArray?): JSONArray {
        val out = JSONArray()
        if (fetched == null || fetched.length() == 0) {
            return if (existing != null) JSONArray(existing.toString()) else out
        }
        val prevEnabled = HashMap<String, Boolean>()
        if (existing != null) {
            for (i in 0 until existing.length()) {
                val m = existing.optJSONObject(i) ?: continue
                val id = m.optString("modelId", "").trim()
                if (id.isNotEmpty()) {
                    prevEnabled[id.lowercase(Locale.US)] = m.optBoolean("enabled", true)
                }
            }
        }
        val seen = HashSet<String>()
        for (i in 0 until fetched.length()) {
            val fm = fetched.optJSONObject(i) ?: continue
            val id = fm.optString("modelId", "").trim()
            if (id.isEmpty()) continue
            val key = id.lowercase(Locale.US)
            if (!seen.add(key)) continue
            val copy = JSONObject(fm.toString())
            val enabled = prevEnabled[key] ?: (out.length() < 8)
            copy.put("enabled", enabled)
            out.put(copy)
        }
        return out
    }

    /** Pure-JVM helper translating a profile health JSON entry into a badge label and tone. */
    @JvmStatic
    internal fun resolveProfileHealth(healthObj: JSONObject?): HealthBadgeSpec {
        if (healthObj == null) {
            return HealthBadgeSpec("Healthy", NativeBottomSheet.BadgeTone.SUCCESS, false, "")
        }
        return resolveProfileHealth(
            status = healthObj.optString("status", "healthy"),
            inCooldown = healthObj.optBoolean("inCooldown", false),
            hardBlocked = healthObj.optBoolean("hardBlocked", false),
            cooldownRemainingMs = healthObj.optLong("cooldownRemainingMs", 0L),
            lastError = healthObj.optString("lastError", ""),
        )
    }

    /** Pure-JVM helper translating profile health fields without requiring `org.json` runtime. */
    @JvmStatic
    internal fun resolveProfileHealth(
        status: String?,
        inCooldown: Boolean,
        hardBlocked: Boolean,
        cooldownRemainingMs: Long,
        lastError: String?,
    ): HealthBadgeSpec {
        val normStatus = status?.trim()?.lowercase(Locale.US).orEmpty().ifEmpty { "healthy" }
        val cleanErr = lastError?.trim().orEmpty()

        if (!inCooldown && !hardBlocked && normStatus == "healthy") {
            return HealthBadgeSpec("Healthy", NativeBottomSheet.BadgeTone.SUCCESS, false, "")
        }
        if (hardBlocked || normStatus == "auth_error") {
            val label = if (normStatus == "auth_error") "Auth Error" else "Exhausted"
            return HealthBadgeSpec(label, NativeBottomSheet.BadgeTone.DANGER, true, cleanErr)
        }
        if (normStatus == "exhausted") {
            val suffix = if (cooldownRemainingMs > 0L) " (${formatCooldownDuration(cooldownRemainingMs)})" else ""
            return HealthBadgeSpec("Exhausted$suffix", NativeBottomSheet.BadgeTone.DANGER, true, cleanErr)
        }
        if (inCooldown || cooldownRemainingMs > 0L) {
            val suffix = if (cooldownRemainingMs > 0L) " ${formatCooldownDuration(cooldownRemainingMs)}" else ""
            return HealthBadgeSpec("Cooldown$suffix", NativeBottomSheet.BadgeTone.WARNING, true, cleanErr)
        }
        return HealthBadgeSpec(
            normStatus.replace('_', ' ').replaceFirstChar { it.uppercaseChar() },
            NativeBottomSheet.BadgeTone.WARNING,
            true,
            cleanErr,
        )
    }

    /** Pure-JVM human duration formatter for cooldown badges (`45s`, `3m`, `2h 15m`). */
    @JvmStatic
    internal fun formatCooldownDuration(ms: Long): String {
        if (ms <= 0L) return "0s"
        val totalSec = (ms + 999L) / 1000L
        if (totalSec < 60L) return "${totalSec}s"
        val totalMin = totalSec / 60L
        if (totalMin < 60L) return "${totalMin}m"
        val hours = totalMin / 60L
        val mins = totalMin % 60L
        return if (mins > 0L) "${hours}h ${mins}m" else "${hours}h"
    }

    private fun safeParseJson(raw: String?): JSONObject {
        if (raw.isNullOrBlank()) return JSONObject()
        return try {
            JSONObject(raw)
        } catch (_: Throwable) {
            JSONObject()
        }
    }
}
