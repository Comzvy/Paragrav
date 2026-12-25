package com.paragrav.ui.sheets

import android.webkit.JavascriptInterface
import com.paragrav.bridge.AndroidBridge
import com.paragrav.ui.MainActivity
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.lang.reflect.Modifier

/**
 * Pure-JVM + JUnit 4 dual-runner tests covering:
 * - [NativeSheetRouter] canonical ID normalization, 5-sheet registration,
 *   active-sheet lifecycle, Back-press dismissal, theme refresh, and teardown
 * - [AndroidBridge.openNativeSheet] constant-time token gate and
 *   [AndroidBridge.isNativeSheetsSupported] capability contract
 * - Pure-JVM state/formatting helpers in [NativeAiModelsSheet] and [NativeRemoteSheet]
 * - [MainActivity] reflection parity for preserved `@Volatile` fields.
 */
class NativeSheetRouterTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private class FakeSheetHandle : NativeSheetHandle {
        var showing: Boolean = true
        var dismissCount: Int = 0
        var lastDismissAnimated: Boolean? = null
        var lastPalette: NativeSheetPalette? = null
        private val dismissListeners = ArrayList<() -> Unit>()

        override fun isShowing(): Boolean = showing

        override fun dismiss(animated: Boolean) {
            dismissCount++
            lastDismissAnimated = animated
            if (!showing) return
            showing = false
            val copy = ArrayList(dismissListeners)
            dismissListeners.clear()
            for (l in copy) l()
        }

        override fun addOnDismissListener(listener: () -> Unit) {
            if (!showing) {
                listener()
            } else {
                dismissListeners.add(listener)
            }
        }

        override fun setOnDismissListener(listener: (() -> Unit)?) {
            dismissListeners.clear()
            if (listener != null) addOnDismissListener(listener)
        }

        override fun applyTheme(newPalette: NativeSheetPalette) {
            lastPalette = newPalette
        }
    }

    private fun testSheetIdNormalizationAndRegistration() {
        assertEq("canonical app_updates", "app_updates", NativeSheetRouter.normalizeSheetId("app_updates"))
        assertEq("canonical google_accounts", "google_accounts", NativeSheetRouter.normalizeSheetId("google_accounts"))
        assertEq("canonical catalogue", "catalogue", NativeSheetRouter.normalizeSheetId("catalogue"))
        assertEq("canonical remote_desktop", "remote_desktop", NativeSheetRouter.normalizeSheetId("remote_desktop"))
        assertEq("canonical ai_models", "ai_models", NativeSheetRouter.normalizeSheetId("ai_models"))
        assertEq("canonical engine", "engine", NativeSheetRouter.normalizeSheetId("engine"))

        // Alias & formatting normalization
        assertEq("alias updates", "app_updates", NativeSheetRouter.normalizeSheetId("  Updates "))
        assertEq("alias google-account", "google_accounts", NativeSheetRouter.normalizeSheetId("google-account"))
        assertEq("alias skills", "catalogue", NativeSheetRouter.normalizeSheetId("SKILLS"))
        assertEq("alias remote control", "remote_desktop", NativeSheetRouter.normalizeSheetId("remote control"))
        assertEq("alias byok", "ai_models", NativeSheetRouter.normalizeSheetId("byok"))
        assertEq("alias ai_models_menu", "ai_models", NativeSheetRouter.normalizeSheetId("ai_models_menu"))
        assertEq("alias engine_switcher", "engine", NativeSheetRouter.normalizeSheetId("engine_switcher"))
        assertEq("alias opencode_engine", "engine", NativeSheetRouter.normalizeSheetId("opencode_engine"))

        // Rejected invalid IDs
        assertEq("null rejected", null, NativeSheetRouter.normalizeSheetId(null))
        assertEq("empty rejected", null, NativeSheetRouter.normalizeSheetId(""))
        assertEq("blank rejected", null, NativeSheetRouter.normalizeSheetId("   "))
        assertEq("unknown rejected", null, NativeSheetRouter.normalizeSheetId("unknown_sheet"))
        assertEq("oversized rejected", null, NativeSheetRouter.normalizeSheetId("a".repeat(NativeSheetRouter.MAX_SHEET_ID_CHARS + 1)))
        assertFalse("isSupportedSheetId false for unknown", NativeSheetRouter.isSupportedSheetId("foo"))
        assertTrue("isSupportedSheetId true for ai_models", NativeSheetRouter.isSupportedSheetId("ai_models"))

        // Registration of all 5 canonical sheets
        val router = NativeSheetRouter(registerBuiltins = true)
        assertTrue("app_updates pre-registered", router.isRegistered("app_updates"))
        assertTrue("google_accounts pre-registered", router.isRegistered("google_accounts"))
        assertTrue("catalogue pre-registered", router.isRegistered("catalogue"))
        assertFalse("ai_models not pre-registered before hook", router.isRegistered("ai_models"))
        assertFalse("remote_desktop not pre-registered before hook", router.isRegistered("remote_desktop"))

        assertFalse("register unknown sheet returns false", router.register("nonexistent") { error("unused") })
        assertTrue("register ai_models via alias", router.register("byok") { host -> NativeAiModelsSheet.create(host) })
        assertTrue("register remote_desktop", router.register("remote_desktop") { host -> NativeRemoteSheet.create(host) })
        assertTrue("register engine sheet", router.register("engine") { host -> NativeEngineSheet.create(host) })

        assertEq(
            "all 6 canonical sheet IDs registered",
            NativeSheetRouter.CANONICAL_SHEET_IDS,
            router.registeredSheetIds(),
        )
        assertTrue("unregister remote_desktop succeeds", router.unregister("remote_desktop"))
        assertFalse("remote_desktop unregistered", router.isRegistered("remote_desktop"))
        assertFalse("second unregister returns false", router.unregister("remote_desktop"))
    }

    private fun testActiveSheetLifecycleBackPressAndThemeRefresh() {
        val router = NativeSheetRouter(registerBuiltins = false)
        assertFalse("no active sheet initially", router.hasActiveSheet())
        assertEq("activeSheetId null initially", null, router.activeSheetId())
        assertFalse("handleBackPressed false when idle", router.handleBackPressed())

        val h1 = FakeSheetHandle()
        assertFalse("unknown sheet handle rejected", router.openHandleForTest("bogus", h1))
        assertTrue("open ai_models handle", router.openHandleForTest("ai_models", h1))
        assertTrue("hasActiveSheet true", router.hasActiveSheet())
        assertEq("activeSheetId is ai_models", "ai_models", router.activeSheetId())

        // Re-opening same canonical sheet (via alias) must NOT dismiss or duplicate
        val h1Dup = FakeSheetHandle()
        assertTrue("re-opening same sheet via alias returns true", router.openHandleForTest("byok", h1Dup))
        assertEq("existing sheet not dismissed", 0, h1.dismissCount)
        assertEq("activeSheetId remains ai_models", "ai_models", router.activeSheetId())

        // Theme refresh forwards palette to active sheet
        router.refreshTheme(NativeSheetTheme.DARK_PALETTE)
        assertEq("theme forwarded to active sheet", NativeSheetTheme.DARK_PALETTE, h1.lastPalette)

        // Opening a different sheet dismisses the previous one cleanly (unanimated)
        val h2 = FakeSheetHandle()
        assertTrue("open remote_desktop replaces ai_models", router.openHandleForTest("remote_desktop", h2))
        assertEq("previous sheet dismissed once", 1, h1.dismissCount)
        assertEq("replacement dismissal is immediate", false, h1.lastDismissAnimated)
        assertEq("activeSheetId updated to remote_desktop", "remote_desktop", router.activeSheetId())

        // Back press dismisses active sheet with animation
        assertTrue("handleBackPressed consumes back", router.handleBackPressed())
        assertEq("active sheet dismissed on back", 1, h2.dismissCount)
        assertEq("back dismissal is animated", true, h2.lastDismissAnimated)
        assertFalse("hasActiveSheet false after back", router.hasActiveSheet())
        assertFalse("second handleBackPressed returns false", router.handleBackPressed())

        // dismissAll clears active sheet immediately (safe for onDestroy)
        val h3 = FakeSheetHandle()
        assertTrue("open app_updates handle", router.openHandleForTest("app_updates", h3))
        router.dismissAll(animated = false)
        assertEq("dismissAll dismissed sheet", 1, h3.dismissCount)
        assertEq("dismissAll used animated=false", false, h3.lastDismissAnimated)
        assertFalse("hasActiveSheet false after dismissAll", router.hasActiveSheet())
        assertEq("activeSheetId null after dismissAll", null, router.activeSheetId())
    }

    private fun testAndroidBridgeTokenValidationAndRouting() {
        val openedSheets = ArrayList<String>()
        var supported = true
        var throwOnOpen = false

        val bridge = AndroidBridge(
            themeBridge = null,
            clipboardOps = null,
            nativeSheetOpener = object : AndroidBridge.NativeSheetOpener {
                override fun isSupported(): Boolean = supported
                override fun openSheet(canonicalSheetId: String): Boolean {
                    if (throwOnOpen) throw RuntimeException("simulated failure")
                    openedSheets.add(canonicalSheetId)
                    return true
                }
            },
        )

        // Reflection contract checks (zero overloads, exact signatures)
        val openM = AndroidBridge::class.java.getMethod(
            "openNativeSheet",
            String::class.java,
            String::class.java,
        )
        assertTrue("openNativeSheet has @JavascriptInterface", openM.isAnnotationPresent(JavascriptInterface::class.java))
        assertEq("openNativeSheet returns boolean", Boolean::class.javaPrimitiveType, openM.returnType)

        val supM = AndroidBridge::class.java.getMethod("isNativeSheetsSupported")
        assertTrue("isNativeSheetsSupported has @JavascriptInterface", supM.isAnnotationPresent(JavascriptInterface::class.java))
        assertEq("isNativeSheetsSupported returns boolean", Boolean::class.javaPrimitiveType, supM.returnType)

        assertTrue("isNativeSheetsSupported returns true when enabled", bridge.isNativeSheetsSupported())
        supported = false
        assertFalse("isNativeSheetsSupported returns false when disabled", bridge.isNativeSheetsSupported())
        supported = true

        val validToken = bridge.getBlobBridgeToken()
        assertTrue("bridge token is 64-char hex", validToken.matches(Regex("^[0-9a-f]{64}$")))

        // Invalid tokens MUST fail closed before reaching opener
        val badTokens = arrayOf(null, "", "bad-token", validToken.substring(0, 63) + "Z", validToken + "0")
        for (bad in badTokens) {
            assertFalse("bad token rejected for ai_models", bridge.openNativeSheet(bad, "ai_models"))
            assertFalse("bad token rejected for remote_desktop", bridge.openNativeSheet(bad, "remote_desktop"))
        }
        assertEq("no sheets opened on bad tokens", 0, openedSheets.size)

        // Valid token with invalid sheet IDs MUST return false without calling opener
        assertFalse("null sheetId rejected", bridge.openNativeSheet(validToken, null))
        assertFalse("blank sheetId rejected", bridge.openNativeSheet(validToken, "   "))
        assertFalse("unknown sheetId rejected", bridge.openNativeSheet(validToken, "settings_hack"))
        assertFalse("oversized sheetId rejected", bridge.openNativeSheet(validToken, "x".repeat(80)))
        assertEq("no sheets opened on invalid sheetIds", 0, openedSheets.size)

        // Valid token routes all 6 canonical sheets & aliases to normalized IDs
        val inputs = listOf(
            "app_updates" to "app_updates",
            "google-accounts" to "google_accounts",
            "skills" to "catalogue",
            "remote" to "remote_desktop",
            "byok" to "ai_models",
            "engine_switcher" to "engine",
        )
        for ((rawId, expectedCanonical) in inputs) {
            assertTrue("openNativeSheet succeeds for $rawId", bridge.openNativeSheet(validToken, rawId))
            assertEq("normalized canonical ID dispatched", expectedCanonical, openedSheets.last())
        }
        assertEq("exact 6 dispatches recorded", 6, openedSheets.size)

        // Opener exception fails closed cleanly (allowing JS fallback)
        throwOnOpen = true
        assertFalse("opener exception fails closed", bridge.openNativeSheet(validToken, "ai_models"))
        throwOnOpen = false

        // Null-context default bridge fails closed cleanly
        val nullCtxBridge = AndroidBridge(null)
        assertFalse("null-context isNativeSheetsSupported is false", nullCtxBridge.isNativeSheetsSupported())
        assertFalse(
            "null-context openNativeSheet returns false safely",
            nullCtxBridge.openNativeSheet(nullCtxBridge.getBlobBridgeToken(), "ai_models"),
        )
    }

    private fun testSheetHelpersAndMainActivityReflectionParity() {
        // NativeAiModelsSheet pure-JVM helpers
        assertEq("0ms duration", "0s", NativeAiModelsSheet.formatCooldownDuration(0L))
        assertEq("45s duration", "45s", NativeAiModelsSheet.formatCooldownDuration(45_000L))
        assertEq("3m duration", "3m", NativeAiModelsSheet.formatCooldownDuration(180_000L))
        assertEq("2h 15m duration", "2h 15m", NativeAiModelsSheet.formatCooldownDuration((2 * 3600 + 15 * 60) * 1000L))

        val healthy = NativeAiModelsSheet.resolveProfileHealth(null)
        assertEq("null health -> Healthy", "Healthy", healthy.label)
        assertFalse("null health not degraded", healthy.degraded)

        val cdHealth = NativeAiModelsSheet.resolveProfileHealth(
            status = "rate_limited",
            inCooldown = true,
            hardBlocked = false,
            cooldownRemainingMs = 90_000L,
            lastError = "HTTP 429",
        )
        assertTrue("cooldown badge starts with Cooldown", cdHealth.label.startsWith("Cooldown"))
        assertTrue("cooldown is degraded", cdHealth.degraded)
        assertEq("cooldown tone WARNING", NativeBottomSheet.BadgeTone.WARNING, cdHealth.tone)

        val authErrHealth = NativeAiModelsSheet.resolveProfileHealth(
            status = "auth_error",
            inCooldown = true,
            hardBlocked = true,
            cooldownRemainingMs = 0L,
            lastError = "Invalid key",
        )
        assertEq("auth error label", "Auth Error", authErrHealth.label)
        assertEq("auth error tone DANGER", NativeBottomSheet.BadgeTone.DANGER, authErrHealth.tone)

        val exhaustedHealth = NativeAiModelsSheet.resolveProfileHealth(
            status = "exhausted",
            inCooldown = true,
            hardBlocked = false,
            cooldownRemainingMs = 120_000L,
            lastError = "Quota exhausted",
        )
        assertEq("exhausted label with duration", "Exhausted (2m)", exhaustedHealth.label)
        assertEq("exhausted tone DANGER", NativeBottomSheet.BadgeTone.DANGER, exhaustedHealth.tone)

        // When real org.json runtime is present (Gradle JUnit), also verify JSONObject/JSONArray paths
        val hasRealJson = try {
            JSONObject().put("ok", true).optBoolean("ok", false)
        } catch (_: Throwable) {
            false
        }
        if (hasRealJson) {
            val jsonHealth = NativeAiModelsSheet.resolveProfileHealth(
                JSONObject()
                    .put("status", "rate_limited")
                    .put("inCooldown", true)
                    .put("cooldownRemainingMs", 90_000L)
                    .put("lastError", "HTTP 429"),
            )
            assertEq("json health tone WARNING", NativeBottomSheet.BadgeTone.WARNING, jsonHealth.tone)

            val existingModels = JSONArray().put(
                JSONObject().put("modelId", "gpt-4o").put("enabled", false),
            )
            val fetchedModels = JSONArray()
                .put(JSONObject().put("modelId", "gpt-4o").put("displayName", "GPT-4o"))
                .put(JSONObject().put("modelId", "GPT-4O").put("displayName", "Dup"))
                .put(JSONObject().put("modelId", "o3-mini").put("displayName", "o3-mini"))
            val merged = NativeAiModelsSheet.mergeFetchedModels(existingModels, fetchedModels)
            assertEq("merged deduplicated count", 2, merged.length())
            assertFalse("existing disabled flag preserved", merged.getJSONObject(0).getBoolean("enabled"))
            assertTrue("new model enabled by default", merged.getJSONObject(1).getBoolean("enabled"))
        }

        // NativeRemoteSheet pure-JVM helpers
        val tok = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        val builtHttp = NativeRemoteSheet.buildDirectPairingUrl("192.168.1.42:45263", tok)
        assertEq(
            "bare host:port normalized to http origin with token",
            "http://192.168.1.42:45263/?remote_token=$tok",
            builtHttp,
        )
        val builtHttps = NativeRemoteSheet.buildDirectPairingUrl("https://my-pc.ts.net/", tok)
        assertEq(
            "https origin trailing slash stripped cleanly",
            "https://my-pc.ts.net/?remote_token=$tok",
            builtHttps,
        )
        assertEq("short token rejected", null, NativeRemoteSheet.buildDirectPairingUrl("http://192.168.1.42:45263", "short"))
        assertEq("blank origin rejected", null, NativeRemoteSheet.buildDirectPairingUrl("  ", tok))

        // Subtitle helper never leaks query token
        val subDirect = NativeRemoteSheet.formatInstanceSubtitle(
            mode = "direct",
            url = "http://192.168.1.42:45263/?remote_token=$tok",
            uuid = "direct-1234567890ab",
            version = "1.0.0",
            authMode = "byok_only",
            tokenExpired = false,
        )
        assertFalse("subtitle never leaks pairing token", subDirect.contains(tok))
        assertTrue("subtitle includes sanitized origin", subDirect.contains("http://192.168.1.42:45263"))
        assertTrue("subtitle includes BYOK-Only badge", subDirect.contains("BYOK-Only"))

        val subExpired = NativeRemoteSheet.formatInstanceSubtitle(
            mode = "direct",
            url = "https://my-pc.ts.net",
            uuid = "direct-1234567890ab",
            version = "",
            authMode = "",
            tokenExpired = true,
        )
        assertTrue("expired direct subtitle mentions re-pair", subExpired.contains("re-pair"))

        // NativeRemoteSheet QR JSON unwrapping & saved-desktop offline resolution parity
        assertEq(
            "unwrapPairingInput unwraps Cloud JSON url payload",
            "https://antigravity.google/remote/r/abcdef123456",
            NativeRemoteSheet.unwrapPairingInput("{\"url\":\"https:\\/\\/antigravity.google\\/remote\\/r\\/abcdef123456\"}"),
        )
        assertEq(
            "unwrapPairingInput unwraps bare JSON uuid payload",
            "abcdef12-3456-7890-abcd-ef1234567890",
            NativeRemoteSheet.unwrapPairingInput("{\"uuid\": \"abcdef12-3456-7890-abcd-ef1234567890\"}"),
        )
        assertEq(
            "unwrapPairingInput passes plain link unchanged",
            "http://192.168.1.42:45263/?remote_token=abcdef1234567890",
            NativeRemoteSheet.unwrapPairingInput("  http://192.168.1.42:45263/?remote_token=abcdef1234567890  "),
        )
        assertEq(
            "saved direct host marked offline after clean discovery miss",
            "offline",
            NativeRemoteSheet.resolveSavedDesktopStatus(
                liveStatus = null,
                isDirect = true,
                discovering = false,
                byokOnly = true,
                cloudAuthRequired = true,
                discoveryError = "",
            ),
        )
        assertEq(
            "saved cloud host stays unknown in BYOK-only mode without cloud auth",
            "",
            NativeRemoteSheet.resolveSavedDesktopStatus(
                liveStatus = null,
                isDirect = false,
                discovering = false,
                byokOnly = true,
                cloudAuthRequired = true,
                discoveryError = "",
            ),
        )
        assertEq(
            "saved cloud host marked offline after clean authenticated discovery miss",
            "offline",
            NativeRemoteSheet.resolveSavedDesktopStatus(
                liveStatus = null,
                isDirect = false,
                discovering = false,
                byokOnly = false,
                cloudAuthRequired = false,
                discoveryError = "",
            ),
        )
        assertEq(
            "live status takes precedence over discovery flags",
            "online",
            NativeRemoteSheet.resolveSavedDesktopStatus(
                liveStatus = "Online",
                isDirect = false,
                discovering = true,
                byokOnly = true,
                cloudAuthRequired = true,
                discoveryError = "err",
            ),
        )

        // MainActivity preserved @Volatile reflection fields check
        val remoteHostField = MainActivity::class.java.getDeclaredField("remoteSessionHost")
        assertTrue("remoteSessionHost remains volatile", Modifier.isVolatile(remoteHostField.modifiers))
        val remoteShowingField = MainActivity::class.java.getDeclaredField("remoteDesktopShowing")
        assertTrue("remoteDesktopShowing remains volatile", Modifier.isVolatile(remoteShowingField.modifiers))
    }

    @Test
    fun runSuite() {
        passed = 0
        testSheetIdNormalizationAndRegistration()
        testActiveSheetLifecycleBackPressAndThemeRefresh()
        testAndroidBridgeTokenValidationAndRouting()
        testSheetHelpersAndMainActivityReflectionParity()
        println("NativeSheetRouterTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            NativeSheetRouterTest().runSuite()
        }
    }
}
