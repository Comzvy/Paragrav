package com.paragrav.bridge

import android.os.Build
import android.view.HapticFeedbackConstants
import android.webkit.JavascriptInterface
import com.paragrav.ui.KeepScreenOnPrefs
import com.paragrav.ui.touch.TouchHapticsPrefs
import org.junit.Test
import java.lang.reflect.Method

/**
 * Dual-path pure-JVM + JUnit 4 tests verifying that all mutating UI & Theme methods
 * on [AndroidBridge] require the native bridge token with exact canonical signatures,
 * read-only getters remain 0-arg, native-only helpers are unannotated, and ZERO
 * overloaded `@JavascriptInterface` method names exist across the entire bridge.
 */
class AndroidBridgeSecurityTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    private fun assertMethodContract(name: String, returnType: Class<*>, vararg params: Class<*>) {
        val m: Method = AndroidBridge::class.java.getMethod(name, *params)
        assertTrue("$name has @JavascriptInterface", m.isAnnotationPresent(JavascriptInterface::class.java))
        assertTrue("$name return type matches ${returnType.simpleName}", returnType == m.returnType)
    }

    private fun assertMethodAbsent(name: String, vararg params: Class<*>) {
        var found = false
        try {
            AndroidBridge::class.java.getMethod(name, *params)
            found = true
        } catch (_: NoSuchMethodException) {
        }
        assertFalse("legacy ungated signature absent for $name", found)
    }

    private fun testCanonicalTokenGatedSignatures() {
        // Legacy mutating UI methods must have exact token-first signatures
        assertMethodContract("openDirectoryPicker", Void.TYPE, String::class.java)
        assertMethodContract("openAgentBrowser", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("setTheme", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("setThemeByUser", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("onVisualThemeChanged", Void.TYPE, String::class.java, String::class.java)
        assertMethodContract("setDesktopMode", Void.TYPE, String::class.java, Boolean::class.javaPrimitiveType!!)
        assertMethodContract("performHapticFeedback", Void.TYPE, String::class.java, String::class.java)
        assertMethodContract("showToast", Void.TYPE, String::class.java, String::class.java)
        assertMethodContract("copyToClipboard", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("readClipboard", String::class.java, String::class.java)
        assertMethodContract("setTerminalContextActive", Void.TYPE, String::class.java, Boolean::class.javaPrimitiveType!!)

        // WebView 1:1 touch gesture haptic method (non-overloaded, short allowlisted kind)
        assertMethodContract("performTouchHaptic", Void.TYPE, String::class.java)

        // Dual-Engine OpenCode Switcher methods (10 token-gated)
        assertMethodContract("getEngineStatus", String::class.java, String::class.java)
        assertMethodContract("switchEngine", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("installOpenCodeBinary", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java, String::class.java)
        assertMethodContract("cancelOpenCodeInstall", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("importOpenCodeBinary", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("syncOpenCodeConfig", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("setOpenCodeAutoSync", Boolean::class.javaPrimitiveType!!, String::class.java, Boolean::class.javaPrimitiveType!!)
        assertMethodContract("getOpenCodeDiagnostics", String::class.java, String::class.java)
        assertMethodContract("uninstallOpenCodeBinary", String::class.java, String::class.java)
        assertMethodContract("checkOpenCodeUpdate", Boolean::class.javaPrimitiveType!!, String::class.java)

        // Removed non-stock theme methods must be absent
        assertMethodAbsent("getThemeTokensJson")
        assertMethodAbsent("getThemeVariant")
        assertMethodAbsent("setThemeStyle", String::class.java, String::class.java)
        assertMethodAbsent("setDynamicColorEnabled", String::class.java, Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("setThemeVariant", String::class.java, String::class.java)

        // Old ungated signatures must not exist
        assertMethodAbsent("openDirectoryPicker")
        assertMethodAbsent("openAgentBrowser")
        assertMethodAbsent("openAgentBrowser", String::class.java, String::class.java)
        assertMethodAbsent("setTheme", String::class.java)
        assertMethodAbsent("setThemeByUser", String::class.java)
        assertMethodAbsent("onVisualThemeChanged", String::class.java)
        assertMethodAbsent("setDesktopMode", Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("performHapticFeedback", String::class.java)
        assertMethodAbsent("showToast", String::class.java)
        assertMethodAbsent("copyToClipboard", String::class.java)
        assertMethodAbsent("readClipboard")
        assertMethodAbsent("setTerminalContextActive", Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("setThemeStyle", String::class.java)
        assertMethodAbsent("setDynamicColorEnabled", Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("setThemeVariant", String::class.java)

        // Native-only helpers must NOT expose @JavascriptInterface
        val isTermCtx = AndroidBridge::class.java.getMethod("isTerminalContextActive")
        assertFalse(
            "isTerminalContextActive is not @JavascriptInterface",
            isTermCtx.isAnnotationPresent(JavascriptInterface::class.java),
        )
        assertTrue("isTerminalContextActive returns boolean", Boolean::class.javaPrimitiveType == isTermCtx.returnType)
        val resetTermCtx = AndroidBridge::class.java.getMethod("resetTerminalContext")
        assertFalse(
            "resetTerminalContext is not @JavascriptInterface",
            resetTermCtx.isAnnotationPresent(JavascriptInterface::class.java),
        )
        val isTouchHaptics = AndroidBridge::class.java.getMethod("isTouchHapticsEnabled")
        assertFalse(
            "isTouchHapticsEnabled is not @JavascriptInterface",
            isTouchHaptics.isAnnotationPresent(JavascriptInterface::class.java),
        )
        assertTrue("isTouchHapticsEnabled returns boolean", Boolean::class.javaPrimitiveType == isTouchHaptics.returnType)
        val isKeepScreenOn = AndroidBridge::class.java.getMethod("isKeepScreenOnEnabled")
        assertFalse(
            "isKeepScreenOnEnabled is not @JavascriptInterface",
            isKeepScreenOn.isAnnotationPresent(JavascriptInterface::class.java),
        )
        assertTrue("isKeepScreenOnEnabled returns boolean", Boolean::class.javaPrimitiveType == isKeepScreenOn.returnType)

        // Read-only getters must remain 0-arg @JavascriptInterface
        assertMethodContract("getTheme", String::class.java)
        assertMethodContract("getSystemTheme", String::class.java)
        assertMethodContract("isDesktopMode", Boolean::class.javaPrimitiveType!!)
        assertMethodContract("isVoiceRecognitionAvailable", Boolean::class.javaPrimitiveType!!)
        assertMethodContract("isNativeSheetsSupported", Boolean::class.javaPrimitiveType!!)

        // Native bottom sheet bridge contract (token-gated, non-overloaded)
        assertMethodContract(
            "openNativeSheet",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodAbsent("openNativeSheet")
        assertMethodAbsent("openNativeSheet", String::class.java)

        // AI Telemetry bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getAiTelemetry", String::class.java, String::class.java, String::class.java)
        assertMethodContract("resetAiTelemetry", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodAbsent("getAiTelemetry")
        assertMethodAbsent("getAiTelemetry", String::class.java)
        assertMethodAbsent("resetAiTelemetry")

        // Safe WebView reload bridge contract (token-gated, non-overloaded)
        assertMethodContract("reloadApp", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodAbsent("reloadApp")

        // Local LLM bridge contracts (async JSON + no overloaded @JavascriptInterface names)
        assertMethodContract("startLocalLlmServer", String::class.java, String::class.java, String::class.java)
        assertMethodContract(
            "startLocalLlmServerWithOptions",
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
            Int::class.javaPrimitiveType!!,
        )
        assertMethodContract("stopLocalLlmServer", String::class.java, String::class.java)
        assertMethodContract("deleteLocalLlmModel", String::class.java, String::class.java, String::class.java)
        assertMethodContract("installLiteRtRuntime", Void.TYPE, String::class.java)
        assertMethodContract(
            "searchHuggingFaceModelsWithFormat",
            Void.TYPE,
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodContract("openLocalModelFilePicker", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("scanExternalLocalModels", Void.TYPE, String::class.java, String::class.java)
        assertMethodContract("importLocalModelPath", String::class.java, String::class.java, String::class.java)
        assertMethodAbsent(
            "startLocalLlmServer",
            String::class.java,
            String::class.java,
            String::class.java,
            Int::class.javaPrimitiveType!!,
        )

        // In-App GitHub Releases Updater bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getAppUpdateState", String::class.java, String::class.java)
        assertMethodContract("checkForAppUpdates", String::class.java, String::class.java, Boolean::class.javaPrimitiveType!!)
        assertMethodContract("downloadAppUpdate", String::class.java, String::class.java)
        assertMethodContract("cancelAppUpdateDownload", String::class.java, String::class.java)
        assertMethodContract("installAppUpdate", String::class.java, String::class.java)
        assertMethodContract("setAppUpdatePrefs", String::class.java, String::class.java, String::class.java)
        assertMethodAbsent("getAppUpdateState")
        assertMethodAbsent("checkForAppUpdates", Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("downloadAppUpdate")
        assertMethodAbsent("cancelAppUpdateDownload")
        assertMethodAbsent("installAppUpdate")
        assertMethodAbsent("setAppUpdatePrefs", String::class.java)

        // Persistent Client Storage bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getClientStorageItems", String::class.java, String::class.java)
        assertMethodContract(
            "updateClientStorageItems",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodAbsent("getClientStorageItems")
        assertMethodAbsent("updateClientStorageItems", String::class.java)

        // Full-screen Account & CommandCode multi-account bridge contracts (token-gated, non-overloaded)
        assertMethodContract("openFullScreenAccount", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("getCommandCodeAccounts", String::class.java, String::class.java)
        assertMethodContract("beginCommandCodeLogin", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("importCommandCodeAuthFile", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract(
            "switchCommandCodeAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "removeCommandCodeAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract("disconnectCommandCode", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract(
            "syncCommandCodeQuota",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodAbsent("openFullScreenAccount")
        assertMethodAbsent("getCommandCodeAccounts")
        assertMethodAbsent("beginCommandCodeLogin")
        assertMethodAbsent("importCommandCodeAuthFile")
        assertMethodAbsent("switchCommandCodeAccount", String::class.java)
        assertMethodAbsent("removeCommandCodeAccount", String::class.java)
        assertMethodAbsent("disconnectCommandCode")
        assertMethodAbsent("syncCommandCodeQuota", String::class.java)

        // OpenCode multi-account bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getOpenCodeAccounts", String::class.java, String::class.java)
        assertMethodContract("beginOpenCodeLogin", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract(
            "addOpenCodeApiKey",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodContract("importOpenCodeAuthFile", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract(
            "switchOpenCodeAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "removeOpenCodeAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodAbsent("getOpenCodeAccounts")
        assertMethodAbsent("beginOpenCodeLogin")
        assertMethodAbsent("addOpenCodeApiKey", String::class.java, String::class.java)
        assertMethodAbsent("importOpenCodeAuthFile")
        assertMethodAbsent("switchOpenCodeAccount", String::class.java)
        assertMethodAbsent("removeOpenCodeAccount", String::class.java)
        assertMethodAbsent("setOpenCodeAutoSync", Boolean::class.javaPrimitiveType!!)
        assertMethodAbsent("getOpenCodeDiagnostics")
        assertMethodAbsent("uninstallOpenCodeBinary")
        assertMethodAbsent("checkOpenCodeUpdate")

        // xAI / Grok Build multi-account bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getXaiAccounts", String::class.java, String::class.java)
        assertMethodContract(
            "beginXaiOAuthLogin",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodContract("openXaiConsole", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract(
            "addXaiApiKey",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "switchXaiAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "removeXaiAccount",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "saveXaiBillingConfig",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "syncXaiQuota",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
        )
        assertMethodContract(
            "fetchAiProfileUsageAsync",
            Void.TYPE,
            String::class.java,
            String::class.java,
            String::class.java,
        )
        assertMethodAbsent("fetchAiProfileUsageAsync")
        assertMethodAbsent("fetchAiProfileUsageAsync", String::class.java, String::class.java)
        assertMethodAbsent("getXaiAccounts")
        assertMethodAbsent("beginXaiOAuthLogin")
        assertMethodAbsent("openXaiConsole")
        assertMethodAbsent("addXaiApiKey", String::class.java, String::class.java)
        assertMethodAbsent("switchXaiAccount", String::class.java)
        assertMethodAbsent("removeXaiAccount", String::class.java)
	        assertMethodAbsent("saveXaiBillingConfig", String::class.java, String::class.java)
        assertMethodAbsent("syncXaiQuota", String::class.java)

        // ChatGPT & Claude multi-account bridge contracts (token-gated, non-overloaded)
        assertMethodContract("getChatGptAccounts", String::class.java, String::class.java)
        assertMethodContract("beginChatGptOAuthLogin", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("addChatGptApiKey", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java, String::class.java)
        assertMethodContract("openChatGptConsole", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("switchChatGptAccount", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("removeChatGptAccount", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("getClaudeAccounts", String::class.java, String::class.java)
        assertMethodContract("addClaudeApiKey", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java, String::class.java)
        assertMethodContract("openClaudeConsole", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertMethodContract("switchClaudeAccount", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodContract("removeClaudeAccount", Boolean::class.javaPrimitiveType!!, String::class.java, String::class.java)
        assertMethodAbsent("getChatGptAccounts")
        assertMethodAbsent("beginChatGptOAuthLogin")
        assertMethodAbsent("addChatGptApiKey", String::class.java, String::class.java)
        assertMethodAbsent("openChatGptConsole")
        assertMethodAbsent("switchChatGptAccount", String::class.java)
        assertMethodAbsent("removeChatGptAccount", String::class.java)
        assertMethodAbsent("getClaudeAccounts")
        assertMethodAbsent("addClaudeApiKey", String::class.java, String::class.java)
        assertMethodAbsent("openClaudeConsole")
        assertMethodAbsent("switchClaudeAccount", String::class.java)
        assertMethodAbsent("removeClaudeAccount", String::class.java)

        // Verify ZERO overloaded @JavascriptInterface method names across the entire AndroidBridge class
        val seenJsMethodNames = HashSet<String>()
        for (m in AndroidBridge::class.java.methods) {
            if (m.isAnnotationPresent(JavascriptInterface::class.java)) {
                assertTrue("no overloaded @JavascriptInterface method: ${m.name}", seenJsMethodNames.add(m.name))
            }
        }
        assertTrue(
            "exact 143 @JavascriptInterface methods exposed (80 stock + 1 performTouchHaptic + 1 reloadApp + 5 LiteRT/storage Local AI + 6 In-App Updater + 2 Native Sheets + 2 Persistent Client Storage + 1 Full-Screen Account + 6 CommandCode Account + 1 CommandCode Quota + 6 OpenCode Account + 6 xAI Account + 2 xAI Quota + 6 ChatGPT Account + 5 Claude Account + 1 BYOK profile usage + 10 Dual-Engine OpenCode Switcher + 2 AI Telemetry)",
            seenJsMethodNames.size == 143,
        )
    }

    private fun testStockThemeBridgeParityAndTouchHaptic() {
        val tb = ThemeBridge(null)
        assertTrue("null ThemeManager getTheme defaults to dark", tb.getTheme() == "dark")
        assertTrue("null ThemeManager getSystemTheme defaults to dark", tb.getSystemTheme() == "dark")
        assertFalse("null ThemeManager setTheme returns false", tb.setTheme("dark"))
        assertFalse("null ThemeManager setThemeByUser returns false", tb.setThemeByUser("light"))
        tb.onVisualThemeChanged("dark")
        passed++

        val themeBridgeMethods = ThemeBridge::class.java.declaredMethods.map { it.name }.toSet()
        assertTrue("ThemeBridge exposes exact 5 stock methods", themeBridgeMethods == setOf(
            "setTheme", "setThemeByUser", "onVisualThemeChanged", "getTheme", "getSystemTheme",
        ))

        // performTouchHaptic kind allowlist & length bounds
        assertTrue("null kind rejected", AndroidBridge.resolveTouchHapticConstant(null, Build.VERSION_CODES.R) == null)
        assertTrue("empty kind rejected", AndroidBridge.resolveTouchHapticConstant("", Build.VERSION_CODES.R) == null)
        assertTrue("blank kind rejected", AndroidBridge.resolveTouchHapticConstant("   ", Build.VERSION_CODES.R) == null)
        assertTrue(
            "oversized kind (>32 chars) rejected",
            AndroidBridge.resolveTouchHapticConstant("a".repeat(33), Build.VERSION_CODES.R) == null,
        )
        assertTrue(
            "clock_tick maps to CLOCK_TICK",
            AndroidBridge.resolveTouchHapticConstant("clock_tick", Build.VERSION_CODES.N) == HapticFeedbackConstants.CLOCK_TICK,
        )
        assertTrue(
            "confirm maps to CONFIRM on API 30+",
            AndroidBridge.resolveTouchHapticConstant("confirm", Build.VERSION_CODES.R) == HapticFeedbackConstants.CONFIRM,
        )
        assertTrue(
            "confirm falls back to VIRTUAL_KEY on API 24..29",
            AndroidBridge.resolveTouchHapticConstant("confirm", Build.VERSION_CODES.Q) == HapticFeedbackConstants.VIRTUAL_KEY,
        )
        assertTrue(
            "reject maps to REJECT on API 30+",
            AndroidBridge.resolveTouchHapticConstant("reject", Build.VERSION_CODES.R) == HapticFeedbackConstants.REJECT,
        )
        assertTrue(
            "reject falls back to LONG_PRESS on API 24..29",
            AndroidBridge.resolveTouchHapticConstant("reject", Build.VERSION_CODES.Q) == HapticFeedbackConstants.LONG_PRESS,
        )
        assertTrue(
            "light maps to KEYBOARD_TAP",
            AndroidBridge.resolveTouchHapticConstant("light", Build.VERSION_CODES.R) == HapticFeedbackConstants.KEYBOARD_TAP,
        )
        assertTrue(
            "unknown gesture kind is rejected (returns null)",
            AndroidBridge.resolveTouchHapticConstant("snap", Build.VERSION_CODES.R) == null,
        )

        // Safe no-op without attached activity
        val bridge = AndroidBridge(tb)
        bridge.performTouchHaptic(null)
        bridge.performTouchHaptic("")
        bridge.performTouchHaptic("a".repeat(40))
        bridge.performTouchHaptic("clock_tick")
        bridge.performTouchHaptic("confirm")
        bridge.performTouchHaptic("reject")
        bridge.performTouchHaptic("light")
        passed += 7

        // Touch haptics preference directive parsing & token-gated toggle
        assertTrue(
            "pref on directive parses true",
            AndroidBridge.parseTouchHapticsPrefDirective(AndroidBridge.HAPTIC_PREF_ON) == true,
        )
        assertTrue(
            "pref off directive parses false",
            AndroidBridge.parseTouchHapticsPrefDirective(AndroidBridge.HAPTIC_PREF_OFF) == false,
        )
        assertTrue(
            "pref boolean strings parse",
            AndroidBridge.parseTouchHapticsPrefDirective("__pref:touch_haptics=true") == true &&
                AndroidBridge.parseTouchHapticsPrefDirective("__pref:touch_haptics=false") == false,
        )
        assertTrue(
            "normal haptic types do not match pref directive",
            AndroidBridge.parseTouchHapticsPrefDirective("tap") == null &&
                AndroidBridge.parseTouchHapticsPrefDirective("long_press") == null &&
                AndroidBridge.parseTouchHapticsPrefDirective(null) == null &&
                AndroidBridge.parseTouchHapticsPrefDirective("a".repeat(33)) == null,
        )
        TouchHapticsPrefs.resetCacheForTests()
        assertTrue("TouchHapticsPrefs defaults enabled", TouchHapticsPrefs.isEnabled(null))
        val validToken = bridge.getBlobBridgeToken()
        assertTrue("AndroidBridge touch haptics defaults enabled", bridge.isTouchHapticsEnabled())
        bridge.performHapticFeedback("wrong-token", AndroidBridge.HAPTIC_PREF_OFF)
        assertTrue("bad token cannot disable touch haptics", bridge.isTouchHapticsEnabled())
        bridge.performHapticFeedback(validToken, AndroidBridge.HAPTIC_PREF_OFF)
        assertFalse("valid token disables touch haptics", bridge.isTouchHapticsEnabled())
        assertFalse("TouchHapticsPrefs updated to false", TouchHapticsPrefs.isEnabled(null))
        bridge.performHapticFeedback("wrong-token", AndroidBridge.HAPTIC_PREF_ON)
        assertFalse("bad token cannot re-enable touch haptics", bridge.isTouchHapticsEnabled())
        bridge.performHapticFeedback(validToken, AndroidBridge.HAPTIC_PREF_ON)
        assertTrue("valid token re-enables touch haptics", bridge.isTouchHapticsEnabled())
        assertTrue("TouchHapticsPrefs updated to true", TouchHapticsPrefs.isEnabled(null))
        TouchHapticsPrefs.resetCacheForTests()

        // Keep Screen On preference directive parsing & token-gated toggle
        assertTrue(
            "keep_screen_on on directive parses true",
            AndroidBridge.parseKeepScreenOnPrefDirective(AndroidBridge.KEEP_SCREEN_ON_PREF_ON) == true,
        )
        assertTrue(
            "keep_screen_on off directive parses false",
            AndroidBridge.parseKeepScreenOnPrefDirective(AndroidBridge.KEEP_SCREEN_ON_PREF_OFF) == false,
        )
        assertTrue(
            "keep_screen_on boolean strings parse",
            AndroidBridge.parseKeepScreenOnPrefDirective("__pref:keep_screen_on=true") == true &&
                AndroidBridge.parseKeepScreenOnPrefDirective("__pref:keep_screen_on=false") == false,
        )
        assertTrue(
            "non-keep-screen-on values do not match directive",
            AndroidBridge.parseKeepScreenOnPrefDirective("tap") == null &&
                AndroidBridge.parseKeepScreenOnPrefDirective(AndroidBridge.HAPTIC_PREF_ON) == null &&
                AndroidBridge.parseKeepScreenOnPrefDirective(null) == null &&
                AndroidBridge.parseKeepScreenOnPrefDirective("a".repeat(33)) == null,
        )
        KeepScreenOnPrefs.resetCacheForTests()
        assertFalse("KeepScreenOnPrefs defaults disabled", KeepScreenOnPrefs.isEnabled(null))
        assertFalse("AndroidBridge keepScreenOn defaults disabled", bridge.isKeepScreenOnEnabled())
        // Verify keep_screen_on directive works even while touch haptics are disabled
        bridge.performHapticFeedback(validToken, AndroidBridge.HAPTIC_PREF_OFF)
        assertFalse("touch haptics disabled before keep_screen_on toggle", bridge.isTouchHapticsEnabled())
        bridge.performHapticFeedback("wrong-token", AndroidBridge.KEEP_SCREEN_ON_PREF_ON)
        assertFalse("bad token cannot enable keep_screen_on", bridge.isKeepScreenOnEnabled())
        bridge.performHapticFeedback(validToken, AndroidBridge.KEEP_SCREEN_ON_PREF_ON)
        assertTrue("valid token enables keep_screen_on even with haptics off", bridge.isKeepScreenOnEnabled())
        assertTrue("KeepScreenOnPrefs updated to true", KeepScreenOnPrefs.isEnabled(null))
        bridge.performHapticFeedback("wrong-token", AndroidBridge.KEEP_SCREEN_ON_PREF_OFF)
        assertTrue("bad token cannot disable keep_screen_on", bridge.isKeepScreenOnEnabled())
        bridge.performHapticFeedback(validToken, AndroidBridge.KEEP_SCREEN_ON_PREF_OFF)
        assertFalse("valid token disables keep_screen_on", bridge.isKeepScreenOnEnabled())
        assertFalse("KeepScreenOnPrefs updated to false", KeepScreenOnPrefs.isEnabled(null))
        bridge.performHapticFeedback(validToken, AndroidBridge.HAPTIC_PREF_ON)
        TouchHapticsPrefs.resetCacheForTests()
        KeepScreenOnPrefs.resetCacheForTests()
    }

    private fun testConstantTimeTokenComparison() {
        val valid = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        assertTrue("exact token matches", AndroidBridge.matchesTokenConstantTime(valid, valid))
        assertFalse("null candidate rejected", AndroidBridge.matchesTokenConstantTime(valid, null))
        assertFalse("empty candidate rejected", AndroidBridge.matchesTokenConstantTime(valid, ""))
        assertFalse("wrong token rejected", AndroidBridge.matchesTokenConstantTime(valid, valid + "0"))
        assertFalse("single-char mismatch rejected", AndroidBridge.matchesTokenConstantTime(valid, "f" + valid.substring(1)))
        assertFalse("null expected rejected", AndroidBridge.matchesTokenConstantTime(null, valid))
    }

    private fun testRuntimeTokenRejectionBeforeSideEffects() {
        // Construct with null ThemeBridge so any call that slips past the token guard throws NPE.
        val bridge = AndroidBridge(null)
        val validToken = bridge.getBlobBridgeToken()
        assertTrue("generated token is 64-char hex", validToken.matches(Regex("^[0-9a-f]{64}$")))
        assertTrue("valid token accepted", bridge.matchesNativeBridgeToken(validToken))
        assertFalse("bad token rejected", bridge.matchesNativeBridgeToken("wrong-token"))
        assertFalse("null token rejected", bridge.matchesNativeBridgeToken(null))

        val badTokens = arrayOf(null, "", "wrong-token", validToken.substring(0, 63) + "X")
        for (bad in badTokens) {
            bridge.openDirectoryPicker(bad)
            assertFalse("openAgentBrowser rejected for bad token", bridge.openAgentBrowser(bad))
            assertFalse("openNativeSheet rejected for bad token", bridge.openNativeSheet(bad, "ai_models"))
            assertFalse("reloadApp rejected for bad token", bridge.reloadApp(bad))
            assertFalse("setTheme rejected for bad token", bridge.setTheme(bad, "dark"))
            assertFalse("setThemeByUser rejected for bad token", bridge.setThemeByUser(bad, "dark"))
            bridge.onVisualThemeChanged(bad, "dark")
            bridge.setDesktopMode(bad, true)
            bridge.performHapticFeedback(bad, "tap")
            bridge.showToast(bad, "hi")
            assertFalse("copyToClipboard rejected for bad token", bridge.copyToClipboard(bad, "secret"))
            assertTrue("readClipboard rejected for bad token", bridge.readClipboard(bad) == "")
            bridge.setTerminalContextActive(bad, true)
            assertFalse("setTerminalContextActive rejected for bad token", bridge.isTerminalContextActive())
            assertFalse("hasNotificationPermission rejected for bad token", bridge.hasNotificationPermission(bad))
            assertFalse("requestNotificationPermission rejected for bad token", bridge.requestNotificationPermission(bad))
            assertFalse(
                "showAgentNotification rejected for bad token",
                bridge.showAgentNotification(bad, "tag", "Title", "Body", false, "conv-1"),
            )
            bridge.cancelAgentNotification(bad, "tag")
            bridge.cancelAgentNotificationsForConversation(bad, "conv-1")
            assertFalse("isAppInForeground rejected for bad token", bridge.isAppInForeground(bad))
            bridge.installLiteRtRuntime(bad)
            bridge.searchHuggingFaceModelsWithFormat(bad, "req1", "gemma", "litert")
            assertFalse("openLocalModelFilePicker rejected for bad token", bridge.openLocalModelFilePicker(bad))
            bridge.scanExternalLocalModels(bad, "scan1")
            assertTrue(
                "importLocalModelPath rejected for bad token",
                bridge.importLocalModelPath(bad, "/storage/emulated/0/Download/m.litertlm").contains("Unauthorized"),
            )
            assertTrue(
                "getAppUpdateState rejected for bad token",
                bridge.getAppUpdateState(bad).contains("Unauthorized"),
            )
            assertTrue(
                "checkForAppUpdates rejected for bad token",
                bridge.checkForAppUpdates(bad, true).contains("Unauthorized"),
            )
            assertTrue(
                "downloadAppUpdate rejected for bad token",
                bridge.downloadAppUpdate(bad).contains("Unauthorized"),
            )
            assertTrue(
                "cancelAppUpdateDownload rejected for bad token",
                bridge.cancelAppUpdateDownload(bad).contains("Unauthorized"),
            )
            assertTrue(
                "installAppUpdate rejected for bad token",
                bridge.installAppUpdate(bad).contains("Unauthorized"),
            )
            assertTrue(
                "setAppUpdatePrefs rejected for bad token",
                bridge.setAppUpdatePrefs(bad, "{\"autoCheck\":false}").contains("Unauthorized"),
            )
            assertTrue(
                "getClientStorageItems rejected for bad token",
                bridge.getClientStorageItems(bad) == "{}",
            )
            assertFalse(
                "updateClientStorageItems rejected for bad token",
                bridge.updateClientStorageItems(bad, "{\"k\":\"v\"}"),
            )
            passed += 10
        }

        // Confirm notification & browser bridge methods fail safely when appContext is null
        assertFalse("openAgentBrowser safe with null appContext", bridge.openAgentBrowser(validToken))
        assertFalse("isNativeSheetsSupported false with null appContext", bridge.isNativeSheetsSupported())
        assertFalse("openNativeSheet safe with null appContext", bridge.openNativeSheet(validToken, "ai_models"))
        assertTrue("getClientStorageItems safe with null appContext", bridge.getClientStorageItems(validToken) == "{}")
        assertFalse(
            "updateClientStorageItems safe with null appContext",
            bridge.updateClientStorageItems(validToken, "{\"k\":\"v\"}"),
        )
        assertFalse("hasNotificationPermission safe with null appContext", bridge.hasNotificationPermission(validToken))
        assertFalse("requestNotificationPermission safe with null appContext", bridge.requestNotificationPermission(validToken))
        assertFalse(
            "showAgentNotification safe with null appContext",
            bridge.showAgentNotification(validToken, "tag", "Title", "Body", false, "conv-1"),
        )
        bridge.cancelAgentNotification(validToken, "tag")
        bridge.cancelAgentNotificationsForConversation(validToken, "conv-1")
        assertFalse("isAppInForeground returns false without active resumed activity", bridge.isAppInForeground(validToken))
        passed += 2

        // Confirm valid token toggles terminalContextActive and native reset clears it
        assertFalse("terminalContextActive defaults false", bridge.isTerminalContextActive())
        bridge.setTerminalContextActive(validToken, true)
        assertTrue("valid token enables terminalContextActive", bridge.isTerminalContextActive())
        bridge.setTerminalContextActive("wrong-token", false)
        assertTrue("bad token cannot clear terminalContextActive", bridge.isTerminalContextActive())
        bridge.setTerminalContextActive(validToken, false)
        assertFalse("valid token disables terminalContextActive", bridge.isTerminalContextActive())
        bridge.setTerminalContextActive(validToken, true)
        bridge.resetTerminalContext()
        assertFalse("resetTerminalContext clears flag", bridge.isTerminalContextActive())

        // Confirm null themeBridge fails safely without NPE even with a valid token
        assertFalse("null themeBridge setTheme returns false safely", bridge.setTheme(validToken, "dark"))
        assertFalse("null themeBridge setThemeByUser returns false safely", bridge.setThemeByUser(validToken, "light"))
        bridge.onVisualThemeChanged(validToken, "dark")
        passed++

        // Confirm valid token passes guard into themeBridge while bad tokens never reach it
        var seenSetTheme: String? = null
        var seenSetThemeByUser: String? = null
        var seenVisual: String? = null
        val spyBridge = AndroidBridge(
            object : ThemeBridge(null) {
                override fun setTheme(mode: String?): Boolean {
                    seenSetTheme = mode
                    return true
                }

                override fun setThemeByUser(mode: String?): Boolean {
                    seenSetThemeByUser = mode
                    return true
                }

                override fun onVisualThemeChanged(visual: String?) {
                    seenVisual = visual
                }
            },
        )
        val spyToken = spyBridge.getBlobBridgeToken()
        assertFalse("bad token blocked before spy setTheme", spyBridge.setTheme("wrong-token", "dark"))
        assertFalse("bad token blocked before spy setThemeByUser", spyBridge.setThemeByUser("wrong-token", "light"))
        spyBridge.onVisualThemeChanged("wrong-token", "dark")
        assertTrue("bad token never invoked spy theme methods", seenSetTheme == null && seenSetThemeByUser == null && seenVisual == null)

        assertTrue("valid token passes guard into setTheme", spyBridge.setTheme(spyToken, "dark"))
        assertTrue("valid token passes guard into setThemeByUser", spyBridge.setThemeByUser(spyToken, "light"))
        spyBridge.onVisualThemeChanged(spyToken, "dark")
        assertTrue(
            "valid token forwarded exact args to ThemeBridge",
            seenSetTheme == "dark" && seenSetThemeByUser == "light" && seenVisual == "dark",
        )
    }

    private fun testClipboardBoundsAndPlainText() {
        var stored: String? = null
        var writeCalls = 0
        var readReturn: CharSequence? = null

        val bridge = AndroidBridge(
            null,
            object : AndroidBridge.ClipboardOps {
                override fun writePlainText(text: String): Boolean {
                    writeCalls++
                    stored = text
                    return true
                }

                override fun readPlainText(): CharSequence? = readReturn
            },
        )
        val validToken = bridge.getBlobBridgeToken()

        assertTrue("copyToClipboard writes normal text", bridge.copyToClipboard(validToken, "hello clipboard"))
        assertTrue("stored text matches", stored == "hello clipboard")
        assertTrue("writeCalls == 1", writeCalls == 1)

        val exactMax = "a".repeat(AndroidBridge.MAX_CLIPBOARD_CHARS)
        assertTrue("copyToClipboard at exact MAX_CLIPBOARD_CHARS succeeds", bridge.copyToClipboard(validToken, exactMax))
        assertTrue("stored exact MAX_CLIPBOARD_CHARS", stored?.length == AndroidBridge.MAX_CLIPBOARD_CHARS)

        val beforeOversized = writeCalls
        assertFalse("copyToClipboard rejects oversized payload", bridge.copyToClipboard(validToken, exactMax + "x"))
        assertTrue("oversized write did not invoke backend", writeCalls == beforeOversized)

        readReturn = "plain text item"
        assertTrue("readClipboard reads plain text", bridge.readClipboard(validToken) == "plain text item")

        readReturn = null
        assertTrue("readClipboard returns empty string for non-text clip item", bridge.readClipboard(validToken) == "")

        val oversizedRead = "z".repeat(AndroidBridge.MAX_CLIPBOARD_CHARS + 5000)
        readReturn = oversizedRead
        val clipped = bridge.readClipboard(validToken)
        assertTrue("readClipboard caps oversized text to MAX_CLIPBOARD_CHARS", clipped.length == AndroidBridge.MAX_CLIPBOARD_CHARS)

        assertTrue("clamp null -> empty", AndroidBridge.clampClipboardText(null) == "")
        assertTrue("clamp empty -> empty", AndroidBridge.clampClipboardText("") == "")
        assertTrue("clamp oversized -> exact limit", AndroidBridge.clampClipboardText(oversizedRead).length == AndroidBridge.MAX_CLIPBOARD_CHARS)

        assertFalse("copyToClipboard rejects bad token with backend", bridge.copyToClipboard("bad", "x"))
        readReturn = "secret"
        assertTrue("readClipboard rejects bad token with backend", bridge.readClipboard("bad") == "")
    }

    @Test
    fun runSuite() {
        passed = 0
        testCanonicalTokenGatedSignatures()
        testStockThemeBridgeParityAndTouchHaptic()
        testConstantTimeTokenComparison()
        testRuntimeTokenRejectionBeforeSideEffects()
        testClipboardBoundsAndPlainText()
        println("AndroidBridgeSecurityTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            AndroidBridgeSecurityTest().runSuite()
        }
    }
}
