package com.paragrav.ui.sheets

import android.graphics.Typeface
import android.text.InputType
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout
import android.widget.TextView
import com.paragrav.remote.DirectRemoteClient
import com.paragrav.remote.RemoteAuthClient
import com.paragrav.remote.RemoteDesktopManager
import com.paragrav.remote.RemoteRelayClient
import com.paragrav.ui.MainActivity
import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import java.util.Locale
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

/**
 * Native Android Framework bottom sheet for Paragrav Remote Desktop:
 * - Instant Workspace Switcher (Android Local <-> Connected Desktop PC)
 * - Live discovery & reachability probing for both account-free Direct/LAN/Tunnel
 *   hosts ([DirectRemoteClient]) and Google Cloud Relay hosts ([RemoteRelayClient])
 * - Saved Desktops management (connect, live probe, delete)
 * - Add Direct URL + Pairing Token (or full pairing link / Cloud UUID) with
 *   pre-save reachability probe via [RemoteDesktopManager] and [MainActivity] /
 *   [com.paragrav.remote.RemoteSessionHost].
 *
 * Zero AndroidX / Material / Compose dependencies (API 24–34).
 */
object NativeRemoteSheet {

    private const val TAB_HOSTS = 0
    private const val TAB_ADD = 1

    private val workerSeq = AtomicInteger(1)
    private val bgExecutor = ThreadPoolExecutor(
        2,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(24),
        ThreadFactory { r ->
            Thread(r, "AgyNativeRemoteSheet-${workerSeq.getAndIncrement()}").apply {
                isDaemon = true
            }
        },
        ThreadPoolExecutor.CallerRunsPolicy(),
    ).apply { allowCoreThreadTimeOut(true) }

    private data class DiscoveredInstance(
        val uuid: String,
        val name: String,
        val mode: String, // "direct" | "cloud"
        val status: String, // "online" | "idle" | "offline"
        val url: String,
        val version: String,
        val authMode: String,
        val tokenExpired: Boolean,
        val error: String,
    )

    @JvmStatic
    fun create(host: SheetHostContext): NativeBottomSheet {
        val sheet = NativeBottomSheet(host.activity, host.resolvePalette())
        val appCtx = host.activity.applicationContext ?: host.activity
        val mainAct = host.activity as? MainActivity
        val closed = AtomicBoolean(false)

        var activeTab = TAB_HOSTS
        var statusMsg = ""
        var statusTone = NativeBottomSheet.BadgeTone.ACCENT

        var discovering = false
        var byokOnly = false
        var cloudAuthRequired = false
        var discoveryError = ""
        var discovered: List<DiscoveredInstance> = emptyList()
        var savedConfig: JSONObject = safeParseJson(RemoteDesktopManager.getConfigJson(appCtx))
        var wsState: JSONObject = safeParseJson(mainAct?.getRemoteWorkspaceStateJson())
        var probingId = ""

        // Add / Pair form drafts (preserved across re-renders)
        var pairLinkDraft = ""
        var directNameDraft = ""
        var directOriginDraft = ""
        var directTokenDraft = ""
        var testingPair = false

        fun setStatus(msg: String, tone: NativeBottomSheet.BadgeTone) {
            statusMsg = msg
            statusTone = tone
        }

        fun reloadLocalSnapshots() {
            savedConfig = safeParseJson(RemoteDesktopManager.getConfigJson(appCtx))
            wsState = safeParseJson(mainAct?.getRemoteWorkspaceStateJson())
        }

        lateinit var render: () -> Unit

        fun refreshDiscoveryAsync() {
            if (closed.get() || discovering) return
            discovering = true
            discoveryError = ""
            render()

            bgExecutor.execute {
                val directTargets = RemoteDesktopManager.getSavedDirectTargets(appCtx)
                val directItems = if (directTargets.isNotEmpty()) {
                    try {
                        DirectRemoteClient.probeAll(directTargets)
                    } catch (_: Throwable) {
                        emptyList()
                    }
                } else {
                    emptyList()
                }

                val endpointProvider = mainAct?.createRemoteAuthEndpointProvider()
                val authClient = RemoteAuthClient(appCtx, endpointProvider)
                val hasCloudAuth = try {
                    authClient.hasLocalAuthSession()
                } catch (_: Throwable) {
                    false
                }

                val merged = ArrayList<DiscoveredInstance>()
                val seen = HashSet<String>()
                for (item in directItems) {
                    val inst = parseDiscoveredInstance(item, defaultMode = "direct")
                    if (inst.uuid.isNotEmpty() && seen.add(inst.uuid)) {
                        merged.add(inst)
                    }
                }

                var isByokOnly = !hasCloudAuth
                var isCloudAuthReq = !hasCloudAuth
                var errText = ""

                if (hasCloudAuth) {
                    val cloudRes = try {
                        RemoteRelayClient(authClient).listInstances()
                    } catch (t: Throwable) {
                        JSONObject().put("ok", false).put("error", t.message ?: "Cloud Relay error")
                    }
                    val cloudArr = cloudRes.optJSONArray("instances")
                    if (cloudArr != null) {
                        for (i in 0 until cloudArr.length()) {
                            val obj = cloudArr.optJSONObject(i) ?: continue
                            val inst = parseDiscoveredInstance(obj, defaultMode = "cloud")
                            if (inst.uuid.isNotEmpty() && seen.add(inst.uuid)) {
                                merged.add(inst)
                            }
                        }
                    }
                    val cloudOk = cloudRes.optBoolean("ok", false)
                    val authReq = cloudRes.optBoolean("authRequired", false)
                    isByokOnly = authReq
                    isCloudAuthReq = authReq
                    if (!cloudOk && !authReq) {
                        errText = cloudRes.optString("error", "")
                    }
                }

                merged.sortWith(
                    Comparator { a, b ->
                        val ra = statusRank(a.status)
                        val rb = statusRank(b.status)
                        if (ra != rb) ra.compareTo(rb) else a.name.compareTo(b.name, ignoreCase = true)
                    },
                )

                if (closed.get()) return@execute
                sheet.postOnUi {
                    discovering = false
                    byokOnly = isByokOnly
                    cloudAuthRequired = isCloudAuthReq
                    discoveryError = errText
                    discovered = merged
                    reloadLocalSnapshots()
                    render()
                }
            }
        }

        fun connectTarget(urlOrUuid: String, name: String) {
            if (mainAct == null) {
                setStatus("Remote session host unavailable.", NativeBottomSheet.BadgeTone.DANGER)
                render()
                return
            }
            val unwrapped = unwrapPairingInput(urlOrUuid)
            val id = RemoteDesktopManager.extractInstanceId(unwrapped)
            if (id.isEmpty()) {
                setStatus("Invalid Desktop Remote Control ID or Direct Pairing URL.", NativeBottomSheet.BadgeTone.DANGER)
                render()
                return
            }
            mainAct.openRemoteDesktopSession(unwrapped, name)
            host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, "{\"connecting\":true}")
            sheet.dismiss(animated = true)
        }

        fun openWebQrFlow(autoStartScanner: Boolean) {
            sheet.dismiss(animated = true)
            mainAct?.getWebView()?.post {
                try {
                    val js = if (autoStartScanner) {
                        "window.__agRemoteDesktop&&window.__agRemoteDesktop.openScanner&&window.__agRemoteDesktop.openScanner();"
                    } else {
                        "window.__agOpenRemoteJsModal?window.__agOpenRemoteJsModal(false,{scrollToPair:true}):(window.__agRemoteDesktop&&window.__agRemoteDesktop.openScanner&&window.__agRemoteDesktop.openScanner());"
                    }
                    mainAct.getWebView()?.evaluateJavascript(js, null)
                } catch (_: Throwable) {
                }
            }
        }

        fun probeSavedDirect(directId: String, displayName: String) {
            if (closed.get() || probingId.isNotEmpty()) return
            val target = RemoteDesktopManager.resolveDirectTarget(appCtx, directId)
            if (target == null) {
                setStatus("Direct pairing token not found for $displayName. Re-add its pairing link.", NativeBottomSheet.BadgeTone.WARNING)
                render()
                return
            }
            probingId = directId
            setStatus("Probing $displayName (${target.origin})...", NativeBottomSheet.BadgeTone.ACCENT)
            render()
            bgExecutor.execute {
                val res = DirectRemoteClient.probe(target, 3_500)
                if (closed.get()) return@execute
                sheet.postOnUi {
                    probingId = ""
                    if (res.online) {
                        val ver = if (res.version.isNotEmpty()) " v${res.version}" else ""
                        setStatus(
                            "Online: ${res.name.ifEmpty { displayName }}$ver (${target.origin}).",
                            NativeBottomSheet.BadgeTone.SUCCESS,
                        )
                    } else if (res.tokenExpired) {
                        setStatus(res.error.ifBlank { "Pairing token expired on Desktop." }, NativeBottomSheet.BadgeTone.DANGER)
                    } else {
                        setStatus(res.error.ifBlank { "Cannot reach ${target.origin}." }, NativeBottomSheet.BadgeTone.DANGER)
                    }
                    refreshDiscoveryAsync()
                }
            }
        }

        fun buildStatusBadge(status: String): TextView {
            val (label, tone) = when (status.lowercase(Locale.US)) {
                "online" -> "Online" to NativeBottomSheet.BadgeTone.SUCCESS
                "idle" -> "Idle" to NativeBottomSheet.BadgeTone.WARNING
                else -> "Offline" to NativeBottomSheet.BadgeTone.NEUTRAL
            }
            return sheet.createBadge(label, tone)
        }

        fun renderHostsTab() {
            val activeWorkspace = wsState.optString("activeWorkspace", "local")
            val connected = wsState.optBoolean("connected", false)
            val connectedUuid = wsState.optString("uuid", "")
            val connectedName = wsState.optString("name", "").ifBlank { "Desktop" }
            val connectedMode = wsState.optString("mode", "")
            val inDesktop = activeWorkspace == "desktop"

            val liveByUuid = HashMap<String, DiscoveredInstance>(discovered.size * 2)
            for (d in discovered) {
                liveByUuid[d.uuid] = d
            }

            // 1. Active Workspace Switcher card
            val wsCard = sheet.createCard(elevated = false, accented = connected)
            val wsTop = sheet.createRow(Gravity.CENTER_VERTICAL)
            val wsTitle = TextView(sheet.activity).apply {
                text = "Active Workspace"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(sheet.palette.textPrimary)
            }
            wsTop.addView(wsTitle, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            wsTop.addView(
                sheet.createBadge(
                    if (inDesktop) "Desktop" else if (connected) "Android (Warm)" else "Android",
                    if (connected) NativeBottomSheet.BadgeTone.SUCCESS else NativeBottomSheet.BadgeTone.ACCENT,
                ),
            )
            wsCard.addView(wsTop)

            val wsSub = TextView(sheet.activity).apply {
                text = if (connected) {
                    val modeTag = if (connectedMode.isNotEmpty()) " · ${connectedMode.uppercase(Locale.US)}" else ""
                    "Connected to $connectedName$modeTag"
                } else {
                    "Running locally on Android. Connect to a Cloud Relay or Direct / LAN Desktop below."
                }
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                setTextColor(sheet.palette.textSecondary)
                setLineSpacing(0f, 1.25f)
            }
            wsCard.addView(
                wsSub,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(5) },
            )

            if (connected) {
                val connectedLive = liveByUuid[connectedUuid]
                val connectedIsOffline = connectedLive != null && connectedLive.status == "offline"
                val wsActions = sheet.createRow(Gravity.CENTER_VERTICAL)
                if (inDesktop) {
                    wsActions.addView(
                        sheet.createCompactButton("Switch to Android", NativeBottomSheet.ButtonStyle.PRIMARY) {
                            mainAct?.switchToLocalWorkspace()
                            host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, "{\"workspace\":\"local\"}")
                            sheet.dismiss(animated = true)
                        },
                    )
                } else if (connectedUuid.isNotEmpty()) {
                    val openDeskBtn = sheet.createCompactButton(
                        if (connectedIsOffline) "$connectedName (Offline)" else "Open Desktop",
                        if (connectedIsOffline) {
                            NativeBottomSheet.ButtonStyle.SECONDARY
                        } else {
                            NativeBottomSheet.ButtonStyle.PRIMARY
                        },
                    ) {
                        if (!connectedIsOffline) {
                            connectTarget(connectedUuid, connectedName)
                        }
                    }
                    openDeskBtn.isEnabled = !connectedIsOffline
                    wsActions.addView(openDeskBtn)
                }
                wsActions.addView(
                    sheet.createCompactButton("Disconnect", NativeBottomSheet.ButtonStyle.DANGER) {
                        mainAct?.closeRemoteDesktopSession()
                        reloadLocalSnapshots()
                        setStatus("Disconnected from $connectedName.", NativeBottomSheet.BadgeTone.SUCCESS)
                        host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, "{\"disconnected\":true}")
                        render()
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { marginStart = sheet.dp(8) },
                )
                wsCard.addView(
                    wsActions,
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply { topMargin = sheet.dp(10) },
                )
            }
            sheet.addBodyView(wsCard)

            // 2. Discovered / Online Desktops
            val onlineCount = discovered.count { it.status != "offline" }
            sheet.addBodyView(sheet.createSpacer(12))
            val discHdr = sheet.createRow(Gravity.CENTER_VERTICAL)
            discHdr.addView(
                sheet.createSectionLabel("Available Desktops ($onlineCount online)"),
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            val refreshDiscBtn = sheet.createCompactButton(
                if (discovering) "Probing..." else "Refresh",
                NativeBottomSheet.ButtonStyle.SECONDARY,
            ) {
                refreshDiscoveryAsync()
            }
            refreshDiscBtn.isEnabled = !discovering
            discHdr.addView(refreshDiscBtn)
            sheet.addBodyView(discHdr)

            if (discovering && discovered.isEmpty()) {
                sheet.addBodyView(
                    sheet.createStatusBanner(
                        "Checking saved Direct / LAN hosts and Cloud Relay instances...",
                        NativeBottomSheet.BadgeTone.ACCENT,
                    ),
                )
            } else {
                if (byokOnly || cloudAuthRequired) {
                    sheet.addBodyView(
                        sheet.createStatusBanner(
                            "BYOK-Only / Without Account mode: Pair any Desktop without a Google account via Direct / LAN / Tunnel Pairing Link (Desktop -> Settings -> Remote -> Direct / LAN Remote Control).",
                            NativeBottomSheet.BadgeTone.NEUTRAL,
                        ),
                    )
                    sheet.addBodyView(sheet.createSpacer(8))
                }
                if (discoveryError.isNotEmpty()) {
                    sheet.addBodyView(
                        sheet.createStatusBanner(discoveryError, NativeBottomSheet.BadgeTone.DANGER),
                    )
                    sheet.addBodyView(sheet.createSpacer(8))
                }
                if (discovered.isEmpty()) {
                    val emptySub = if (byokOnly || cloudAuthRequired) {
                        "Enable Direct / LAN Remote Control on Desktop Paragrav and scan its QR code, pick a QR image, or paste the link in Add Direct / Pair."
                    } else {
                        "Enable Remote Control (Cloud WebRTC or Direct / LAN) on Desktop Paragrav, then tap Refresh or pair via QR / Link."
                    }
                    sheet.addBodyView(
                        sheet.createEmptyState(
                            title = "No Online Desktops Detected",
                            subtitle = emptySub,
                        ),
                    )
                } else {
                    for (idx in discovered.indices) {
                        val inst = discovered[idx]
                        val isOffline = inst.status == "offline"
                        val isActive = connected && connectedUuid == inst.uuid
                        val isDirect = inst.mode == "direct" || RemoteDesktopManager.isDirectInstanceId(inst.uuid)

                        val card = sheet.createCard(elevated = false, accented = isActive)
                        val top = sheet.createRow(Gravity.CENTER_VERTICAL)
                        val nm = TextView(sheet.activity).apply {
                            text = inst.name
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                            typeface = Typeface.DEFAULT_BOLD
                            setTextColor(sheet.palette.textPrimary)
                            maxLines = 1
                            ellipsize = TextUtils.TruncateAt.END
                        }
                        top.addView(
                            nm,
                            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                                marginEnd = sheet.dp(8)
                            },
                        )
                        top.addView(
                            sheet.createBadge(
                                if (isDirect) "Direct" else "Cloud",
                                if (isDirect) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL,
                            ),
                        )
                        top.addView(
                            buildStatusBadge(inst.status),
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(6) },
                        )
                        card.addView(top)

                        val subText = formatInstanceSubtitle(
                            mode = inst.mode,
                            url = inst.url,
                            uuid = inst.uuid,
                            version = inst.version,
                            authMode = inst.authMode,
                            tokenExpired = inst.tokenExpired,
                        )
                        card.addView(
                            TextView(sheet.activity).apply {
                                text = subText
                                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                                setTextColor(if (inst.tokenExpired) sheet.palette.danger else sheet.palette.textMuted)
                                maxLines = 2
                                ellipsize = TextUtils.TruncateAt.END
                            },
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.MATCH_PARENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { topMargin = sheet.dp(4) },
                        )

                        val rowBtns = sheet.createRow(Gravity.CENTER_VERTICAL)
                        val connectLabel = when {
                            isOffline && inst.tokenExpired -> "Re-pair Needed"
                            isOffline -> "Offline"
                            isActive && inDesktop -> "Active"
                            isActive -> "Switch"
                            else -> "Connect"
                        }
                        val goBtn = sheet.createCompactButton(
                            connectLabel,
                            if (isOffline || (isActive && inDesktop)) {
                                NativeBottomSheet.ButtonStyle.SECONDARY
                            } else {
                                NativeBottomSheet.ButtonStyle.PRIMARY
                            },
                        ) {
                            connectTarget(inst.uuid, inst.name)
                        }
                        goBtn.isEnabled = !isOffline && !(isActive && inDesktop)
                        rowBtns.addView(goBtn)

                        if (isDirect) {
                            val probeBtn = sheet.createCompactButton(
                                if (probingId == inst.uuid) "Probing..." else "Probe",
                                NativeBottomSheet.ButtonStyle.SECONDARY,
                            ) {
                                probeSavedDirect(inst.uuid, inst.name)
                            }
                            probeBtn.isEnabled = probingId.isEmpty()
                            rowBtns.addView(
                                probeBtn,
                                LinearLayout.LayoutParams(
                                    ViewGroup.LayoutParams.WRAP_CONTENT,
                                    ViewGroup.LayoutParams.WRAP_CONTENT,
                                ).apply { marginStart = sheet.dp(8) },
                            )
                        }

                        card.addView(
                            rowBtns,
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
                                if (idx > 0) topMargin = sheet.dp(10)
                            },
                        )
                    }
                }
            }

            // 3. Saved Desktops
            val savedArr = savedConfig.optJSONArray("desktops") ?: JSONArray()
            sheet.addBodyView(sheet.createSpacer(14))
            sheet.addBodyView(sheet.createSectionLabel("Saved Desktops (${savedArr.length()})"))
            if (savedArr.length() == 0) {
                sheet.addBodyView(
                    sheet.createStatusBanner(
                        "No saved Desktop hosts yet. Tap Add Direct / Pair to save a LAN, Tunnel, or Cloud host.",
                        NativeBottomSheet.BadgeTone.NEUTRAL,
                    ),
                )
            } else {
                for (i in 0 until savedArr.length()) {
                    val item = savedArr.optJSONObject(i) ?: continue
                    val itemId = item.optString("id", "")
                    val itemUuid = item.optString("instanceId", item.optString("uuid", ""))
                    val itemName = item.optString("name", "Desktop").ifBlank { "Desktop" }
                    val itemUrl = item.optString("url", "")
                    val isDirect = item.optString("mode", "") == "direct" ||
                        RemoteDesktopManager.isDirectInstanceId(itemUuid)
                    val hasToken = item.optBoolean("hasToken", true)
                    val live = liveByUuid[itemUuid]
                    val resolvedName = live?.name?.ifBlank { itemName } ?: itemName
                    val resolvedStatus = resolveSavedDesktopStatus(
                        liveStatus = live?.status,
                        isDirect = isDirect,
                        discovering = discovering,
                        byokOnly = byokOnly,
                        cloudAuthRequired = cloudAuthRequired,
                        discoveryError = discoveryError,
                    )
                    val isOffline = resolvedStatus == "offline"
                    val isActive = connected && itemUuid.isNotEmpty() && connectedUuid == itemUuid

                    val sCard = sheet.createCard(elevated = false, accented = isActive)
                    val sTop = sheet.createRow(Gravity.CENTER_VERTICAL)
                    sTop.addView(
                        TextView(sheet.activity).apply {
                            text = resolvedName
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                            typeface = Typeface.DEFAULT_BOLD
                            setTextColor(sheet.palette.textPrimary)
                            maxLines = 1
                            ellipsize = TextUtils.TruncateAt.END
                        },
                        LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                            marginEnd = sheet.dp(8)
                        },
                    )
                    sTop.addView(
                        sheet.createBadge(
                            if (isDirect) "Direct" else "Cloud",
                            if (isDirect) NativeBottomSheet.BadgeTone.ACCENT else NativeBottomSheet.BadgeTone.NEUTRAL,
                        ),
                    )
                    if (resolvedStatus.isNotEmpty()) {
                        sTop.addView(
                            buildStatusBadge(resolvedStatus),
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(6) },
                        )
                    }
                    sCard.addView(sTop)

                    val detailText = when {
                        isDirect && live?.tokenExpired == true -> "${itemUrl.ifBlank { itemUuid }} · Token rotated (re-scan QR)"
                        isDirect && !hasToken -> "${itemUrl.ifBlank { itemUuid }} · Token missing (re-pair)"
                        isDirect -> itemUrl.ifBlank { itemUuid }
                        else -> itemUuid.ifBlank { itemUrl }
                    }
                    sCard.addView(
                        TextView(sheet.activity).apply {
                            text = detailText
                            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                            typeface = Typeface.MONOSPACE
                            setTextColor(
                                if (isDirect && (live?.tokenExpired == true || !hasToken)) {
                                    sheet.palette.danger
                                } else {
                                    sheet.palette.textMuted
                                },
                            )
                            maxLines = 1
                            ellipsize = TextUtils.TruncateAt.MIDDLE
                        },
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(4) },
                    )

                    val sBtns = sheet.createRow(Gravity.CENTER_VERTICAL)
                    val canConnect = !isOffline && !(isDirect && !hasToken)
                    val savedConnectLabel = when {
                        isOffline && live?.tokenExpired == true -> "Re-pair"
                        isOffline -> "Offline"
                        isDirect && !hasToken -> "Re-pair"
                        isActive && inDesktop -> "Active"
                        isActive -> "Switch"
                        else -> "Connect"
                    }
                    val cBtn = sheet.createCompactButton(
                        savedConnectLabel,
                        if (canConnect && !(isActive && inDesktop)) {
                            NativeBottomSheet.ButtonStyle.PRIMARY
                        } else {
                            NativeBottomSheet.ButtonStyle.SECONDARY
                        },
                    ) {
                        connectTarget(itemUuid.ifBlank { itemUrl }, resolvedName)
                    }
                    cBtn.isEnabled = canConnect && !(isActive && inDesktop)
                    sBtns.addView(cBtn)

                    if (isDirect && hasToken) {
                        val pBtn = sheet.createCompactButton(
                            if (probingId == itemUuid) "Probing..." else "Probe",
                            NativeBottomSheet.ButtonStyle.SECONDARY,
                        ) {
                            probeSavedDirect(itemUuid, resolvedName)
                        }
                        pBtn.isEnabled = probingId.isEmpty()
                        sBtns.addView(
                            pBtn,
                            LinearLayout.LayoutParams(
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                                ViewGroup.LayoutParams.WRAP_CONTENT,
                            ).apply { marginStart = sheet.dp(8) },
                        )
                    }

                    sBtns.addView(
                        sheet.createCompactButton("Delete", NativeBottomSheet.ButtonStyle.DANGER) {
                            RemoteDesktopManager.deleteDesktop(appCtx, itemId.ifBlank { itemUuid })
                            reloadLocalSnapshots()
                            setStatus("Removed $resolvedName.", NativeBottomSheet.BadgeTone.SUCCESS)
                            host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, "{\"deleted\":true}")
                            render()
                        },
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { marginStart = sheet.dp(8) },
                    )

                    sCard.addView(
                        sBtns,
                        LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT,
                        ).apply { topMargin = sheet.dp(10) },
                    )
                    sheet.addBodyView(
                        sCard,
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
            footerRow.addView(
                sheet.createPrimaryButton("+ Add / Pair") {
                    activeTab = TAB_ADD
                    statusMsg = ""
                    render()
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            footerRow.addView(
                sheet.createSecondaryButton("Scan QR") {
                    openWebQrFlow(autoStartScanner = true)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            footerRow.addView(
                sheet.createSecondaryButton("QR Image") {
                    openWebQrFlow(autoStartScanner = false)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { marginStart = sheet.dp(8) },
            )
            sheet.setFooterViews(footerRow)
        }

        fun renderAddTab() {
            // Section 0: Quick QR Code Pairing (Live Camera or QR Screenshot Image)
            sheet.addBodyView(sheet.createSectionLabel("Pair via QR Code"))
            val qrCard = sheet.createCard(elevated = false)
            val qrRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            qrRow.addView(
                sheet.createCompactButton("Scan QR Camera", NativeBottomSheet.ButtonStyle.PRIMARY) {
                    openWebQrFlow(autoStartScanner = true)
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
            )
            qrRow.addView(
                sheet.createCompactButton("Pick QR Image", NativeBottomSheet.ButtonStyle.SECONDARY) {
                    openWebQrFlow(autoStartScanner = false)
                },
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginStart = sheet.dp(8)
                },
            )
            qrCard.addView(qrRow)
            qrCard.addView(
                TextView(sheet.activity).apply {
                    text = "Scan the QR code from Desktop -> Settings -> Remote or decode a saved QR screenshot."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(sheet.palette.textMuted)
                    setLineSpacing(0f, 1.25f)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            sheet.addBodyView(qrCard)
            sheet.addBodyView(sheet.createSpacer(12))

            // Section 1: Direct / LAN / Tunnel Host + Token
            sheet.addBodyView(sheet.createSectionLabel("Direct / LAN / Tunnel Host (Account-Free)"))
            val directCard = sheet.createCard(elevated = false)

            fun addLabel(parent: LinearLayout, text: String, topDp: Int = 0) {
                parent.addView(
                    TextView(sheet.activity).apply {
                        this.text = text
                        setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                        typeface = Typeface.DEFAULT_BOLD
                        setTextColor(sheet.palette.textSecondary)
                    },
                    LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT,
                    ).apply {
                        if (topDp > 0) topMargin = sheet.dp(topDp)
                        bottomMargin = sheet.dp(4)
                    },
                )
            }

            addLabel(directCard, "Desktop Name (optional)")
            val nameInput = sheet.createTextInput(
                hint = "e.g. Office Windows PC",
                initialValue = directNameDraft,
            )
            directCard.addView(nameInput)

            addLabel(directCard, "Direct Host URL", topDp = 10)
            val originInput = sheet.createTextInput(
                hint = "http://192.168.1.25:45263 or https://my-pc.ts.net",
                initialValue = directOriginDraft,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
            )
            directCard.addView(originInput)

            addLabel(directCard, "Pairing Token (64-hex)", topDp = 10)
            val tokenInput = sheet.createTextInput(
                hint = "Paste pairing token from Desktop -> Settings -> Remote",
                initialValue = directTokenDraft,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD,
                isPassword = true,
            )
            directCard.addView(tokenInput)
            sheet.addBodyView(directCard)

            // Section 2: Or Paste Full Pairing Link / Cloud UUID
            sheet.addBodyView(sheet.createSpacer(12))
            sheet.addBodyView(sheet.createSectionLabel("Or Paste Full Pairing Link / Cloud UUID"))
            val linkCard = sheet.createCard(elevated = false)
            val linkInput = sheet.createTextInput(
                hint = "http://...:45263/?remote_token=... or Cloud /r/<uuid>",
                initialValue = pairLinkDraft,
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI,
            )
            linkCard.addView(linkInput)
            linkCard.addView(
                TextView(sheet.activity).apply {
                    text = "Pairing tokens are stored privately on Android and never written into logs or WebView URLs."
                    setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                    setTextColor(sheet.palette.textMuted)
                    setLineSpacing(0f, 1.25f)
                },
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = sheet.dp(8) },
            )
            sheet.addBodyView(linkCard)

            fun resolveSubmittedInput(): Pair<String, String> {
                directNameDraft = nameInput.text?.toString()?.trim().orEmpty()
                directOriginDraft = originInput.text?.toString()?.trim().orEmpty()
                directTokenDraft = tokenInput.text?.toString()?.trim().orEmpty()
                pairLinkDraft = linkInput.text?.toString()?.trim().orEmpty()
                val rawUrl = if (directOriginDraft.isNotEmpty() && directTokenDraft.isNotEmpty()) {
                    buildDirectPairingUrl(directOriginDraft, directTokenDraft) ?: ""
                } else {
                    unwrapPairingInput(pairLinkDraft)
                }
                return rawUrl to directNameDraft
            }

            // Footer: Probe + Save & Connect
            val footerRow = sheet.createRow(Gravity.CENTER_VERTICAL)
            val probeBtn = sheet.createSecondaryButton(if (testingPair) "Probing..." else "Probe") {
                if (testingPair) return@createSecondaryButton
                val (rawUrl, customName) = resolveSubmittedInput()
                val directTarget = RemoteDesktopManager.parseDirectRemoteUrl(rawUrl)
                if (directTarget == null) {
                    setStatus(
                        "Enter a valid Direct URL + pairing token (min 16 chars) to probe reachability.",
                        NativeBottomSheet.BadgeTone.WARNING,
                    )
                    render()
                    return@createSecondaryButton
                }
                testingPair = true
                setStatus("Probing ${directTarget.origin}...", NativeBottomSheet.BadgeTone.ACCENT)
                render()
                bgExecutor.execute {
                    val probe = DirectRemoteClient.probe(directTarget, 3_500)
                    if (closed.get()) return@execute
                    sheet.postOnUi {
                        testingPair = false
                        if (probe.online) {
                            val resolved = customName.ifEmpty { probe.name.ifEmpty { directTarget.defaultName } }
                            val ver = if (probe.version.isNotEmpty()) " v${probe.version}" else ""
                            setStatus("Reachable: $resolved$ver (${directTarget.origin}).", NativeBottomSheet.BadgeTone.SUCCESS)
                        } else if (probe.tokenExpired) {
                            setStatus(probe.error.ifBlank { "Pairing token rejected by Desktop." }, NativeBottomSheet.BadgeTone.DANGER)
                        } else {
                            setStatus(probe.error.ifBlank { "Cannot reach ${directTarget.origin}." }, NativeBottomSheet.BadgeTone.DANGER)
                        }
                        render()
                    }
                }
            }
            probeBtn.isEnabled = !testingPair

            val saveConnectBtn = sheet.createPrimaryButton("Save & Connect") {
                val (rawUrl, customName) = resolveSubmittedInput()
                if (rawUrl.isEmpty()) {
                    setStatus("Enter a Direct Host URL + Token, or paste a pairing link / Desktop UUID.", NativeBottomSheet.BadgeTone.WARNING)
                    render()
                    return@createPrimaryButton
                }
                val payload = JSONObject().apply {
                    put("url", rawUrl)
                    if (customName.isNotEmpty()) put("name", customName)
                }
                val saveRes = safeParseJson(RemoteDesktopManager.saveDesktopJson(appCtx, payload.toString()))
                if (!saveRes.optBoolean("ok", false)) {
                    setStatus(
                        saveRes.optString("error", "Invalid Remote Desktop URL or token."),
                        NativeBottomSheet.BadgeTone.DANGER,
                    )
                    render()
                    return@createPrimaryButton
                }
                host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, "{\"saved\":true}")
                connectTarget(rawUrl, customName)
            }

            footerRow.addView(
                probeBtn,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )
            footerRow.addView(
                saveConnectBtn,
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                    marginStart = sheet.dp(8)
                },
            )
            sheet.setFooterViews(footerRow)
        }

        render = {
            if (!closed.get()) {
                val connected = wsState.optBoolean("connected", false)
                val connName = wsState.optString("name", "")
                val sub = if (connected && connName.isNotEmpty()) {
                    "Connected to $connName"
                } else {
                    "Cloud Relay & Direct / LAN Workspaces"
                }
                sheet.setHeader("Remote Desktop", sub)
                sheet.clearBody()

                sheet.addBodyView(
                    sheet.createTabBar(
                        tabs = listOf("Workspaces & Hosts", "Add Direct / Pair"),
                        selectedIndex = activeTab,
                    ) { idx ->
                        if (idx != activeTab) {
                            activeTab = idx
                            render()
                        }
                    },
                )
                sheet.addBodyView(sheet.createSpacer(12))

                if (statusMsg.isNotEmpty()) {
                    sheet.addBodyView(sheet.createStatusBanner(statusMsg, statusTone))
                    sheet.addBodyView(sheet.createSpacer(10))
                }

                when (activeTab) {
                    TAB_HOSTS -> renderHostsTab()
                    TAB_ADD -> renderAddTab()
                }
            }
        }

        sheet.addOnDismissListener {
            closed.set(true)
            host.notifyStateChanged(NativeSheetRouter.SHEET_REMOTE_DESKTOP, null)
        }
        sheet.setOnThemeChangedListener {
            render()
        }

        render()
        refreshDiscoveryAsync()
        return sheet
    }

    /**
     * Pure-JVM helper combining a user-entered Direct host origin (`http://192.168.1.5:45263`
     * or `192.168.1.5:45263` or `https://pc.ts.net`) and pairing token into a canonical
     * Direct pairing URL validated by [RemoteDesktopManager.parseDirectRemoteUrl].
     */
    @JvmStatic
    internal fun buildDirectPairingUrl(rawOrigin: String?, rawToken: String?): String? {
        val originInput = rawOrigin?.trim().orEmpty()
        val token = rawToken?.trim().orEmpty()
        if (originInput.isEmpty() || token.isEmpty()) return null
        val withScheme = if (originInput.contains("://")) originInput else "http://$originInput"
        val cleanBase = withScheme.substringBefore('?').substringBefore('#').trimEnd('/')
        val encodedTok = try {
            URLEncoder.encode(token, "UTF-8")
        } catch (_: Throwable) {
            token
        }
        val candidate = "$cleanBase/?remote_token=$encodedTok"
        val parsed = RemoteDesktopManager.parseDirectRemoteUrl(candidate) ?: return null
        return "${parsed.origin}/?remote_token=${parsed.token}"
    }

    /** Pure-JVM subtitle formatter for discovered Remote Desktop cards (zero secret leakage). */
    @JvmStatic
    internal fun formatInstanceSubtitle(
        mode: String?,
        url: String?,
        uuid: String?,
        version: String?,
        authMode: String?,
        tokenExpired: Boolean,
    ): String {
        val isDirect = "direct".equals(mode, ignoreCase = true) ||
            RemoteDesktopManager.isDirectInstanceId(uuid)
        if (isDirect) {
            val base = url?.substringBefore('?')?.trim().orEmpty()
                .ifEmpty { uuid?.take(14).orEmpty() }
            return when {
                tokenExpired -> "$base · Token rotated (re-pair)"
                "byok_only".equals(authMode, ignoreCase = true) -> "$base · BYOK-Only"
                !version.isNullOrBlank() -> "$base · v$version"
                else -> base
            }
        }
        return if (!version.isNullOrBlank()) {
            "Paragrav v$version"
        } else {
            uuid?.take(12).orEmpty()
        }
    }

    /**
     * Pure-JVM helper unwrapping JSON QR payloads (`{"url":"..."}` / `{"uuid":"..."}`)
     * into the underlying pairing link or Desktop UUID, matching `parseRemoteQrPayload` in JS.
     */
    @JvmStatic
    internal fun unwrapPairingInput(raw: String?): String {
        val text = raw?.trim().orEmpty()
        if (text.isEmpty() || !text.startsWith("{") || !text.endsWith("}")) {
            return text
        }
        val fromJson = extractJsonStringField(text, "url")
            ?: extractJsonStringField(text, "uuid")
        return fromJson?.trim().takeUnless { it.isNullOrEmpty() } ?: text
    }

    /**
     * Pure-JVM status resolver matching `remote_desktop/modal.js` saved-desktop offline guards:
     * returns `"online"`, `"idle"`, `"offline"`, or `""` (unknown while still probing or errored).
     */
    @JvmStatic
    internal fun resolveSavedDesktopStatus(
        liveStatus: String?,
        isDirect: Boolean,
        discovering: Boolean,
        byokOnly: Boolean,
        cloudAuthRequired: Boolean,
        discoveryError: String?,
    ): String {
        if (!liveStatus.isNullOrBlank()) {
            return liveStatus.trim().lowercase(Locale.US)
        }
        val hasErr = !discoveryError.isNullOrBlank()
        val discoveryDone = if (isDirect) {
            !discovering && !hasErr
        } else {
            !discovering && !byokOnly && !cloudAuthRequired && !hasErr
        }
        return if (discoveryDone) "offline" else ""
    }

    private fun extractJsonStringField(json: String, field: String): String? {
        val keyToken = "\"$field\""
        var idx = json.indexOf(keyToken)
        while (idx >= 0) {
            var pos = idx + keyToken.length
            while (pos < json.length && json[pos].isWhitespace()) pos++
            if (pos < json.length && json[pos] == ':') {
                pos++
                while (pos < json.length && json[pos].isWhitespace()) pos++
                if (pos < json.length && json[pos] == '"') {
                    pos++
                    val sb = StringBuilder()
                    while (pos < json.length) {
                        val c = json[pos++]
                        if (c == '\\' && pos < json.length) {
                            when (val esc = json[pos++]) {
                                '"', '\\', '/' -> sb.append(esc)
                                'n' -> sb.append('\n')
                                'r' -> sb.append('\r')
                                't' -> sb.append('\t')
                                else -> sb.append(esc)
                            }
                        } else if (c == '"') {
                            return sb.toString()
                        } else {
                            sb.append(c)
                        }
                    }
                    return null
                }
            }
            idx = json.indexOf(keyToken, idx + keyToken.length)
        }
        return null
    }

    private fun statusRank(status: String): Int = when (status.lowercase(Locale.US)) {
        "online" -> 0
        "idle" -> 1
        else -> 2
    }

    private fun parseDiscoveredInstance(obj: JSONObject, defaultMode: String): DiscoveredInstance {
        val uuid = obj.optString("uuid", "").trim()
        val mode = obj.optString("mode", defaultMode).ifBlank { defaultMode }
        return DiscoveredInstance(
            uuid = uuid,
            name = obj.optString("name", "Desktop").ifBlank { "Desktop" },
            mode = mode,
            status = obj.optString("status", "offline").ifBlank { "offline" },
            url = obj.optString("url", "").substringBefore('?').trim(),
            version = obj.optString("version", "").trim(),
            authMode = obj.optString("authMode", "").trim(),
            tokenExpired = obj.optBoolean("tokenExpired", false),
            error = obj.optString("error", "").trim(),
        )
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
