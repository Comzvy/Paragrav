package com.paragrav.ui.sheets

import android.view.ViewGroup
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import org.junit.Test
import kotlin.math.abs

/**
 * Dual-runner pure-JVM + JUnit 4 unit test suite for Paragrav's native bottom
 * sheet engine (`NativeSheetTheme`, `NativeBottomSheet`, `NativeSheetRouter`)
 * and sheet state/formatting helpers (`NativeUpdatesSheet`,
 * `NativeAccountsSheet`, `NativeCatalogueSheet`).
 *
 * Runs cleanly on pure JVM without Android framework stubs.
 */
class NativeBottomSheetTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private class FakeSheetHandle : NativeSheetHandle {
        var showing: Boolean = true
        var dismissCount: Int = 0
        var lastDismissAnimated: Boolean? = null
        var lastThemePalette: NativeSheetPalette? = null
        private val listeners = ArrayList<() -> Unit>()

        override fun isShowing(): Boolean = showing

        override fun dismiss(animated: Boolean) {
            if (!showing) return
            showing = false
            dismissCount++
            lastDismissAnimated = animated
            val snapshot = ArrayList(listeners)
            listeners.clear()
            for (l in snapshot) {
                l.invoke()
            }
        }

        override fun addOnDismissListener(listener: () -> Unit) {
            if (!showing) {
                listener.invoke()
                return
            }
            listeners.add(listener)
        }

        override fun setOnDismissListener(listener: (() -> Unit)?) {
            listeners.clear()
            if (listener != null) {
                addOnDismissListener(listener)
            }
        }

        override fun applyTheme(newPalette: NativeSheetPalette) {
            lastThemePalette = newPalette
        }
    }

    private fun testThemeResolution() {
        // Pure-JVM ARGB hex parser & color math
        assertEq("parse 6-hex", 0xFF264AD9.toInt(), NativeSheetTheme.parseHexRgb("#264ad9"))
        assertEq("parse 3-hex", 0xFFAABBCC.toInt(), NativeSheetTheme.parseHexRgb(" abc "))
        assertEq("parse invalid falls back", NativeSheetTheme.DEFAULT_AMBIENT_ACCENT, NativeSheetTheme.parseHexRgb("not-hex"))
        assertEq("parse null falls back", 0xFF112233.toInt(), NativeSheetTheme.parseHexRgb(null, 0xFF112233.toInt()))

        assertEq("withAlpha replaces alpha", 0x40264AD9, NativeSheetTheme.withAlpha(0xFF264AD9.toInt(), 0x40))
        assertEq("withAlpha clamps negative to 0", 0x00264AD9, NativeSheetTheme.withAlpha(0xFF264AD9.toInt(), -5))
        assertEq("withAlpha clamps >255 to 255", 0xFF264AD9.toInt(), NativeSheetTheme.withAlpha(0x00264AD9, 400))

        assertEq("blend ratio 0 returns from", 0xFF000000.toInt(), NativeSheetTheme.blendArgb(0xFF000000.toInt(), 0xFFFFFFFF.toInt(), 0f))
        assertEq("blend ratio 1 returns to", 0xFFFFFFFF.toInt(), NativeSheetTheme.blendArgb(0xFF000000.toInt(), 0xFFFFFFFF.toInt(), 1f))
        assertEq("blend ratio NaN returns from", 0xFF102030.toInt(), NativeSheetTheme.blendArgb(0xFF102030.toInt(), 0xFFFFFFFF.toInt(), Float.NaN))
        val mid = NativeSheetTheme.blendArgb(0xFF000000.toInt(), 0xFFFFFFFF.toInt(), 0.5f)
        val midR = (mid ushr 16) and 0xFF
        assertTrue("midpoint blend near 128", midR in 127..128)

        assertTrue("black luminance ~0", NativeSheetTheme.relativeLuminance(0xFF000000.toInt()) < 0.001)
        assertTrue("white luminance ~1", NativeSheetTheme.relativeLuminance(0xFFFFFFFF.toInt()) > 0.999)
        assertEq("dark bg gets white text", 0xFFFFFFFF.toInt(), NativeSheetTheme.contrastingOnColor(0xFF131314.toInt()))
        assertTrue("light bg gets dark text", NativeSheetTheme.contrastingOnColor(0xFFFFFFFF.toInt()) != 0xFFFFFFFF.toInt())

        // Standard Light / Dark resolution
        val light = NativeSheetTheme.resolve(isDark = false, ambient = null)
        assertFalse("light isDark=false", light.isDark)
        assertFalse("light isAmbient=false", light.isAmbient)
        assertEq("light sheetBg matches ThemeColors.COLOR_LIGHT", ThemeColors.COLOR_LIGHT, light.sheetBg)

        val dark = NativeSheetTheme.resolve(isDark = true, ambient = AmbientThemeConfig(enabled = false))
        assertTrue("dark isDark=true", dark.isDark)
        assertFalse("disabled ambient isAmbient=false", dark.isAmbient)
        assertEq("dark sheetBg matches ThemeColors.COLOR_DARK", ThemeColors.COLOR_DARK, dark.sheetBg)

        // Ambient Glass Night overrides base light mode and lifts dark accents for obsidian contrast
        val ambientNight = NativeSheetTheme.resolve(
            isDark = false,
            ambient = AmbientThemeConfig(enabled = true, color = "#264AD9", mode = AmbientThemePrefs.MODE_DARK),
        )
        assertTrue("ambient night isDark=true", ambientNight.isDark)
        assertTrue("ambient night isAmbient=true", ambientNight.isAmbient)
        assertTrue(
            "ambient night lifts dark blue accent luminance for obsidian legibility",
            NativeSheetTheme.relativeLuminance(ambientNight.accent) > NativeSheetTheme.relativeLuminance(0xFF264AD9.toInt()),
        )

        // Ambient Glass Light overrides base dark mode and darkens pastel accents for pearl contrast
        val ambientLight = NativeSheetTheme.resolve(
            isDark = true,
            ambient = AmbientThemeConfig(enabled = true, color = "#B3E5FC", mode = AmbientThemePrefs.MODE_LIGHT),
        )
        assertFalse("ambient light isDark=false", ambientLight.isDark)
        assertTrue("ambient light isAmbient=true", ambientLight.isAmbient)
        assertTrue(
            "ambient light darkens pastel accent for contrast",
            NativeSheetTheme.relativeLuminance(ambientLight.accent) < NativeSheetTheme.relativeLuminance(0xFFB3E5FC.toInt()),
        )

        // Context-free resolve safety (pure JVM)
        val prevAmbient = AmbientThemePrefs.load(null)
        try {
            AmbientThemePrefs.save(null, AmbientThemeConfig.DEFAULT)
            val safeNullCtx = NativeSheetTheme.resolve(null, null)
            assertFalse("null context + default ambient resolves cleanly to light", safeNullCtx.isDark)
        } finally {
            AmbientThemePrefs.save(null, prevAmbient)
        }
    }

    private fun testSheetIdNormalizationAndRouting() {
        // Canonical IDs
        for (id in NativeSheetRouter.CANONICAL_SHEET_IDS) {
            assertEq("canonical $id normalizes to itself", id, NativeSheetRouter.normalizeSheetId(id))
            assertTrue("canonical $id supported", NativeSheetRouter.isSupportedSheetId(id))
        }
        assertEq("exact 6 canonical sheet IDs", 6, NativeSheetRouter.CANONICAL_SHEET_IDS.size)

        // Aliases
        assertEq("updates alias", NativeSheetRouter.SHEET_APP_UPDATES, NativeSheetRouter.normalizeSheetId("  Software-Updates "))
        assertEq("accounts alias", NativeSheetRouter.SHEET_GOOGLE_ACCOUNTS, NativeSheetRouter.normalizeSheetId("accounts"))
        assertEq("catalogue alias", NativeSheetRouter.SHEET_CATALOGUE, NativeSheetRouter.normalizeSheetId("Skills"))
        assertEq("mcp alias -> catalogue", NativeSheetRouter.SHEET_CATALOGUE, NativeSheetRouter.normalizeSheetId("mcp"))
        assertEq("remote alias", NativeSheetRouter.SHEET_REMOTE_DESKTOP, NativeSheetRouter.normalizeSheetId("remote-control"))
        assertEq("ai alias", NativeSheetRouter.SHEET_AI_MODELS, NativeSheetRouter.normalizeSheetId("ai_models_menu"))
        assertEq("byok alias", NativeSheetRouter.SHEET_AI_MODELS, NativeSheetRouter.normalizeSheetId("BYOK"))
        assertEq("local_ai alias", NativeSheetRouter.SHEET_AI_MODELS, NativeSheetRouter.normalizeSheetId("local-ai"))
        assertEq("engine alias", NativeSheetRouter.SHEET_ENGINE, NativeSheetRouter.normalizeSheetId("engine_switcher"))

        // Rejected inputs
        assertEq("null rejected", null, NativeSheetRouter.normalizeSheetId(null))
        assertEq("blank rejected", null, NativeSheetRouter.normalizeSheetId("   "))
        assertEq("unknown rejected", null, NativeSheetRouter.normalizeSheetId("settings"))
        assertEq("traversal rejected", null, NativeSheetRouter.normalizeSheetId("../app_updates"))
        assertEq("oversized rejected", null, NativeSheetRouter.normalizeSheetId("a".repeat(65)))
        assertFalse("unknown unsupported", NativeSheetRouter.isSupportedSheetId("unknown"))

        // Builtin registration defaults
        val router = NativeSheetRouter(registerBuiltins = true)
        assertTrue("app_updates pre-registered", router.isRegistered(NativeSheetRouter.SHEET_APP_UPDATES))
        assertTrue("google_accounts pre-registered", router.isRegistered(NativeSheetRouter.SHEET_GOOGLE_ACCOUNTS))
        assertTrue("catalogue pre-registered", router.isRegistered(NativeSheetRouter.SHEET_CATALOGUE))
        assertFalse("ai_models awaits registration", router.isRegistered(NativeSheetRouter.SHEET_AI_MODELS))
        assertFalse("remote_desktop awaits registration", router.isRegistered(NativeSheetRouter.SHEET_REMOTE_DESKTOP))
        assertFalse("engine awaits registration", router.isRegistered(NativeSheetRouter.SHEET_ENGINE))
        assertEq("3 builtins initially registered", 3, router.registeredSheetIds().size)

        // Registration & unregistration via aliases
        assertFalse("registering unknown id returns false", router.register("unknown_sheet") { error("unused") })
        assertTrue("register ai_models via alias", router.register("byok") { error("unused") })
        assertTrue("ai_models now registered", router.isRegistered(NativeSheetRouter.SHEET_AI_MODELS))
        assertTrue("register remote_desktop", router.register(NativeSheetRouter.SHEET_REMOTE_DESKTOP) { error("unused") })
        assertTrue("register engine", router.register(NativeSheetRouter.SHEET_ENGINE) { error("unused") })
        assertEq("all 6 registered", 6, router.registeredSheetIds().size)
        assertTrue("unregister remote_desktop", router.unregister("remote"))
        assertFalse("remote_desktop unregistered", router.isRegistered(NativeSheetRouter.SHEET_REMOTE_DESKTOP))

        // Active sheet tracking, deduplication, replacement, theme refresh, Back & dismissAll
        val emptyRouter = NativeSheetRouter(registerBuiltins = false)
        assertFalse("no active sheet initially", emptyRouter.hasActiveSheet())
        assertEq("no active id initially", null, emptyRouter.activeSheetId())
        assertFalse("Back not consumed when no sheet open", emptyRouter.handleBackPressed())

        val hUpdates = FakeSheetHandle()
        assertFalse("rejects invalid sheet id on handle open", emptyRouter.openHandleForTest("invalid", hUpdates))
        assertTrue("opens app_updates handle", emptyRouter.openHandleForTest("updates", hUpdates))
        assertTrue("hasActiveSheet true", emptyRouter.hasActiveSheet())
        assertEq("active id normalized", NativeSheetRouter.SHEET_APP_UPDATES, emptyRouter.activeSheetId())

        // Opening same sheet again does NOT stack or dismiss active handle
        val hUpdatesDup = FakeSheetHandle()
        assertTrue("re-opening same sheet returns true", emptyRouter.openHandleForTest("app_updates", hUpdatesDup))
        assertEq("existing sheet not dismissed on duplicate open", 0, hUpdates.dismissCount)
        assertTrue("existing sheet stays showing", hUpdates.isShowing())

        // Theme refresh forwards to active sheet
        emptyRouter.refreshTheme(NativeSheetTheme.DARK_PALETTE)
        assertEq("refreshTheme applied to active handle", NativeSheetTheme.DARK_PALETTE, hUpdates.lastThemePalette)

        // Opening a different sheet dismisses the previous one non-animated and activates the new one
        val hCat = FakeSheetHandle()
        assertTrue("opening catalogue replaces updates", emptyRouter.openHandleForTest("catalogue", hCat))
        assertEq("previous sheet dismissed once", 1, hUpdates.dismissCount)
        assertEq("previous sheet dismissed non-animated", false, hUpdates.lastDismissAnimated)
        assertEq("active id updated to catalogue", NativeSheetRouter.SHEET_CATALOGUE, emptyRouter.activeSheetId())

        // Back press dismisses active sheet with animation
        assertTrue("Back press consumed by active sheet", emptyRouter.handleBackPressed())
        assertEq("catalogue dismissed once", 1, hCat.dismissCount)
        assertEq("Back dismissal is animated", true, hCat.lastDismissAnimated)
        assertFalse("no active sheet after Back", emptyRouter.hasActiveSheet())
        assertEq("active id null after Back", null, emptyRouter.activeSheetId())
        assertFalse("second Back not consumed", emptyRouter.handleBackPressed())

        // Self-dismiss (e.g. swipe down / scrim tap) clears router automatically
        val hAcct = FakeSheetHandle()
        assertTrue("opens google_accounts", emptyRouter.openHandleForTest("google_accounts", hAcct))
        hAcct.dismiss(animated = true)
        assertFalse("router clears after self-dismiss", emptyRouter.hasActiveSheet())
        assertEq("active id null after self-dismiss", null, emptyRouter.activeSheetId())

        // dismissAll tears down active sheet cleanly (onDestroy)
        val hModels = FakeSheetHandle()
        assertTrue("opens ai_models", emptyRouter.openHandleForTest("ai_models", hModels))
        emptyRouter.dismissAll(animated = false)
        assertEq("dismissAll dismissed handle", 1, hModels.dismissCount)
        assertEq("dismissAll non-animated", false, hModels.lastDismissAnimated)
        assertFalse("no active sheet after dismissAll", emptyRouter.hasActiveSheet())
    }

    private fun testBottomSheetPhysicsAndInsets() {
        // 1:1 downward drag + damped upward rubber-band
        assertEq("downward drag is 1:1", 125f, NativeBottomSheet.computeDragTranslationY(125f, 800f))
        assertEq("zero drag -> 0", 0f, NativeBottomSheet.computeDragTranslationY(0f, 800f))
        assertEq("NaN drag -> 0", 0f, NativeBottomSheet.computeDragTranslationY(Float.NaN, 800f))
        val pullUpSmall = NativeBottomSheet.computeDragTranslationY(-40f, 800f)
        val pullUpLarge = NativeBottomSheet.computeDragTranslationY(-400f, 800f)
        assertTrue("upward pull stays negative", pullUpSmall < 0f)
        assertTrue("upward pull is heavily damped (< 22% of raw)", abs(pullUpSmall) < 40f * 0.22f)
        assertTrue("upward pull is monotonic", abs(pullUpLarge) > abs(pullUpSmall))

        // Scrim alpha progression
        assertEq("rest scrim alpha is 1f", 1f, NativeBottomSheet.computeScrimAlpha(0f, 800f))
        assertEq("upward pull keeps scrim alpha 1f", 1f, NativeBottomSheet.computeScrimAlpha(-20f, 800f))
        val halfAlpha = NativeBottomSheet.computeScrimAlpha(400f, 800f)
        val fullAlpha = NativeBottomSheet.computeScrimAlpha(800f, 800f)
        assertTrue("half drag dims scrim smoothly", halfAlpha in 0.50f..0.65f)
        assertTrue("full drag reduces scrim near 0.15", abs(fullAlpha - 0.15f) < 0.01f)
        assertTrue("scrim alpha strictly decreases downward", fullAlpha < halfAlpha)

        // Dismiss threshold clamping [72dp, 140dp]
        assertEq("short sheet clamps threshold to 72dp", 144f, NativeBottomSheet.computeDismissThresholdPx(200f, 2f))
        assertEq("tall sheet clamps threshold to 140dp", 280f, NativeBottomSheet.computeDismissThresholdPx(2400f, 2f))
        val midThresh = NativeBottomSheet.computeDismissThresholdPx(800f, 2f)
        assertTrue("mid sheet threshold proportional (224px)", abs(midThresh - 224f) < 0.01f)

        // Commit decision (distance + fling + reverse fling override)
        assertTrue("commits past threshold at rest", NativeBottomSheet.shouldCommitDismiss(240f, 0f, 800f, 2f))
        assertFalse("cancels below threshold at gentle speed", NativeBottomSheet.shouldCommitDismiss(80f, 200f, 800f, 2f))
        assertTrue("commits short drag on fast downward fling", NativeBottomSheet.shouldCommitDismiss(30f, 1500f, 800f, 2f))
        assertFalse("reverse upward fling cancels past threshold", NativeBottomSheet.shouldCommitDismiss(300f, -1600f, 800f, 2f))

        // Velocity-scaled settle durations
        val slowDismiss = NativeBottomSheet.computeSettleDurationMs(100f, 800f, 0f, dismissing = true)
        val fastDismiss = NativeBottomSheet.computeSettleDurationMs(100f, 800f, 2500f, dismissing = true)
        val snapBack = NativeBottomSheet.computeSettleDurationMs(180f, 0f, 0f, dismissing = false)
        assertTrue("slow dismiss in [130, 240]", slowDismiss in 130L..240L)
        assertTrue("fast dismiss in [130, 240]", fastDismiss in 130L..240L)
        assertTrue("faster fling dismisses <= slower", fastDismiss <= slowDismiss)
        assertTrue("snap back in [140, 280]", snapBack in 140L..280L)

        // Inset computation (full-bleed android.R.id.content vs padded rootLayout)
        val fullBleedClosed = NativeBottomSheet.computeSheetInsets(
            sysLeft = 0, sysTop = 108, sysRight = 0, sysBottom = 63,
            cutoutLeft = 0, cutoutTop = 96, cutoutRight = 0, cutoutBottom = 0,
            imeBottom = 0,
        )
        assertEq("full-bleed top reserves status bar", 108, fullBleedClosed.top)
        assertEq("full-bleed bottom reserves nav bar", 63, fullBleedClosed.bottom)

        val fullBleedIme = NativeBottomSheet.computeSheetInsets(
            sysLeft = 0, sysTop = 108, sysRight = 0, sysBottom = 63,
            cutoutLeft = 0, cutoutTop = 96, cutoutRight = 0, cutoutBottom = 0,
            imeBottom = 920,
        )
        assertEq("full-bleed IME bottom uses max(nav, ime) without doubling", 920, fullBleedIme.bottom)

        val paddedRootIme = NativeBottomSheet.computeSheetInsets(
            sysLeft = 0, sysTop = 108, sysRight = 0, sysBottom = 63,
            cutoutLeft = 0, cutoutTop = 108, cutoutRight = 0, cutoutBottom = 0,
            imeBottom = 920,
            hostPadLeft = 0, hostPadTop = 108, hostPadRight = 0, hostPadBottom = 920,
        )
        assertEq("padded host subtracts top so zero double-padding", 0, paddedRootIme.top)
        assertEq("padded host subtracts IME bottom so zero double-padding", 0, paddedRootIme.bottom)

        val paddedRootClosed = NativeBottomSheet.computeSheetInsets(
            sysLeft = 0, sysTop = 108, sysRight = 0, sysBottom = 63,
            cutoutLeft = 0, cutoutTop = 108, cutoutRight = 0, cutoutBottom = 0,
            imeBottom = 0,
            hostPadLeft = 0, hostPadTop = 108, hostPadRight = 0, hostPadBottom = 0,
        )
        assertEq("padded host keeps nav clearance when IME closed", 63, paddedRootClosed.bottom)

        // Responsive sizing
        assertEq("phone width -> MATCH_PARENT", ViewGroup.LayoutParams.MATCH_PARENT, NativeBottomSheet.computeMaxSheetWidthPx(1080, 2.625f))
        assertEq("tablet width -> 560dp cap", 1120, NativeBottomSheet.computeMaxSheetWidthPx(1600, 2.0f))
        val maxH = NativeBottomSheet.computeMaxSheetHeightPx(2000, 2.0f)
        assertEq("max sheet height 88% cap", 1760, maxH)
    }

    private fun testSheetStateParsersAndHelpers() {
        // 1. Updates sheet helpers
        assertEq("byte format B", "512 B", NativeUpdatesSheet.formatByteSize(512L))
        assertEq("byte format KB", "2 KB", NativeUpdatesSheet.formatByteSize(2048L))
        assertEq("byte format MB", "12.5 MB", NativeUpdatesSheet.formatByteSize((12.5 * 1024 * 1024).toLong()))
        assertEq("zero bytes -> empty", "", NativeUpdatesSheet.formatByteSize(0L))

        val notes = NativeUpdatesSheet.parseReleaseNotes(
            "## Highlights\n- **Fast** native sheets (`v2.0`)\n* [Changelog](https://github.com/Comzvy/Paragrav)\n1. First numbered step\n- Unsafe [click](javascript:alert(1))\n---\nEnjoy!",
        )
        assertEq("notes parsed 6 blocks (skipping hr)", 6, notes.size)
        assertEq("block 0 heading", NativeUpdatesSheet.NoteKind.HEADING, notes[0].kind)
        assertEq("block 0 text", "Highlights", notes[0].text)
        assertEq("block 1 bullet strips markdown", "Fast native sheets (v2.0)", notes[1].text)
        assertEq("block 2 link strips url cleanly", "Changelog", notes[2].text)
        assertEq("block 2 preserves safe https link", "https://github.com/Comzvy/Paragrav", notes[2].linkUrl)
        assertEq("block 3 ordered list kind", NativeUpdatesSheet.NoteKind.ORDERED, notes[3].kind)
        assertEq("block 3 ordered list text", "1. First numbered step", notes[3].text)
        assertEq("block 4 unsafe javascript link rejected", null, notes[4].linkUrl)
        assertEq("block 5 paragraph", NativeUpdatesSheet.NoteKind.PARAGRAPH, notes[5].kind)
        assertTrue("https link allowed", NativeUpdatesSheet.isSafeHttpsReleaseLink("https://github.com/Comzvy/Paragrav"))
        assertFalse("http link rejected", NativeUpdatesSheet.isSafeHttpsReleaseLink("http://example.com"))
        assertFalse("javascript link rejected", NativeUpdatesSheet.isSafeHttpsReleaseLink("javascript:alert(1)"))

        val hasRealOrgJson = try {
            val probe = org.json.JSONObject("{\"ok\":true}")
            probe.optBoolean("ok", false)
        } catch (_: Throwable) {
            false
        }

        // Pure-JVM headline & filter tests (always run even on stub android.jar without android-json)
        val synthUpd = NativeUpdatesSheet.ParsedUpdateState(
            ok = true,
            currentVersion = "1.0.0",
            state = "available",
            updateAvailable = true,
            latestRelease = NativeUpdatesSheet.ParsedRelease(
                tagName = "v1.2.0-rc.1",
                version = "1.2.0-rc.1",
                name = "Paragrav 1.2 RC1",
                notes = "- Native sheets",
                releaseUrl = "https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0-rc.1",
                publishedAt = "2026-12-20T00:00:00Z",
                prerelease = true,
                assetName = "paragrav-v1.2.0-rc.1-arm64.apk",
                assetUrl = "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0-rc.1/paragrav-v1.2.0-rc.1-arm64.apk",
                assetSize = 52_428_800L,
                assetSha256 = "",
            ),
        )
        assertTrue("headline references version", NativeUpdatesSheet.resolveHeadline(synthUpd).contains("1.2.0-rc.1"))
        assertEq("timestamp display strips T/Z", "2026-12-20 00:00:00 UTC", NativeUpdatesSheet.formatDisplayTimestamp("2026-12-20T00:00:00Z"))
        val fixedNowMs = 1_797_724_800_000L // 2026-12-20T00:00:00Z
        assertEq("relative timestamp 30s ago", "Just now", NativeUpdatesSheet.formatRelativeTimestamp("2026-12-19T23:59:30Z", fixedNowMs))
        assertEq("relative timestamp 5m ago", "5 minutes ago", NativeUpdatesSheet.formatRelativeTimestamp("2026-12-19T23:55:00Z", fixedNowMs))
        assertEq("relative timestamp 1h ago", "1 hour ago", NativeUpdatesSheet.formatRelativeTimestamp("2026-12-19T23:00:00Z", fixedNowMs))
        assertEq(
            "relative timestamp 3d ago falls back to display",
            NativeUpdatesSheet.formatDisplayTimestamp("2026-12-17T00:00:00Z"),
            NativeUpdatesSheet.formatRelativeTimestamp("2026-12-17T00:00:00Z", fixedNowMs),
        )
        assertEq("relative timestamp empty", "", NativeUpdatesSheet.formatRelativeTimestamp("", fixedNowMs))

        // 2. Accounts sheet helpers
        assertEq("disabled quota text", "Unavailable", NativeAccountsSheet.formatQuotaStatusText(0, 0L, disabled = true))
        assertEq("normal quota text", "85%", NativeAccountsSheet.formatQuotaStatusText(85, 0L, disabled = false))
        assertEq("unknown quota text", "Ready", NativeAccountsSheet.formatQuotaStatusText(-1, 0L, disabled = false))
        assertTrue(
            "zero quota with reset includes countdown",
            NativeAccountsSheet.formatQuotaStatusText(0, 3_600_000L, disabled = false).startsWith("0%"),
        )
        assertEq(
            "empty quota hint for enterprise active account",
            "Managed by your organization / Enterprise plan.",
            NativeAccountsSheet.resolveEmptyQuotaHint(active = true, planName = "Google Workspace Enterprise"),
        )
        assertTrue(
            "empty quota hint for regular active account",
            NativeAccountsSheet.resolveEmptyQuotaHint(active = true, planName = "Pro").contains("once synced"),
        )
        assertTrue(
            "empty quota hint for inactive account",
            NativeAccountsSheet.resolveEmptyQuotaHint(active = false, planName = "Pro").contains("Switch to this account"),
        )
        assertEq(
            "formatQuotaLabel shortens Gemini & Weekly Limit",
            "Gemini \u2022 Weekly",
            NativeAccountsSheet.formatQuotaLabel("Gemini Models \u2022 Weekly Limit Remaining"),
        )
        assertEq(
            "formatQuotaLabel shortens Claude and GPT + 5h limit",
            "Claude & GPT \u2022 5-Hour",
            NativeAccountsSheet.formatQuotaLabel("Claude and GPT models \u2022 5h limit"),
        )
        val rawModels = listOf(
            NativeAccountsSheet.ParsedQuotaModel("Gemini 2.5 Pro (high)", "gemini", 80, 60_000L, false),
            NativeAccountsSheet.ParsedQuotaModel("Gemini 2.5 Pro (low)", "gemini", 60, 30_000L, false),
            NativeAccountsSheet.ParsedQuotaModel("Claude Sonnet 4", "claude", 40, 120_000L, false),
            NativeAccountsSheet.ParsedQuotaModel("GPT-5", "other", 20, 90_000L, false),
        )
        val collapsed = NativeAccountsSheet.collapseModelsForDisplay(rawModels)
        assertEq("collapses 4 raw models into 2 rows (Gemini + Claude & GPT)", 2, collapsed.size)
        assertEq("Gemini effort variants merged to base name", "Gemini 2.5 Pro", collapsed[0].label)
        assertEq("Gemini merged min percent", 60, collapsed[0].remainingPercent)
        assertEq("Gemini merged earliest reset", 30_000L, collapsed[0].resetRemainingMs)
        assertEq("Claude & GPT combined row", "Claude & GPT", collapsed[1].label)
        assertEq("Claude & GPT min percent", 20, collapsed[1].remainingPercent)
        assertEq("Claude & GPT earliest reset", 90_000L, collapsed[1].resetRemainingMs)

        val preBucketed = listOf(
            NativeAccountsSheet.ParsedQuotaModel("Gemini \u2022 5-Hour", "gemini", 95, 0L, false),
            NativeAccountsSheet.ParsedQuotaModel("Claude & GPT \u2022 Weekly", "claude", 70, 0L, false),
        )
        assertEq("pre-bucketed list preserved verbatim", preBucketed, NativeAccountsSheet.collapseModelsForDisplay(preBucketed))

        // 2b. Accounts view-selector helper
        assertEq(
            "resolveDisplayedAccountId empty list",
            "",
            NativeAccountsSheet.resolveDisplayedAccountId("acc-1", emptyList(), "acc-1"),
        )
        assertEq(
            "resolveDisplayedAccountId allows ALL_ACCOUNTS_OPTION",
            NativeAccountsSheet.ALL_ACCOUNTS_OPTION,
            NativeAccountsSheet.resolveDisplayedAccountId(NativeAccountsSheet.ALL_ACCOUNTS_OPTION, listOf("a", "b"), "b"),
        )
        assertEq(
            "resolveDisplayedAccountId keeps explicit valid selection",
            "a",
            NativeAccountsSheet.resolveDisplayedAccountId("a", listOf("a", "b"), "b"),
        )
        assertEq(
            "resolveDisplayedAccountId falls back to active id on stale selection",
            "b",
            NativeAccountsSheet.resolveDisplayedAccountId("removed-id", listOf("a", "b"), "b"),
        )
        assertEq(
            "resolveDisplayedAccountId falls back to first when no active id",
            "a",
            NativeAccountsSheet.resolveDisplayedAccountId("", listOf("a", "b"), ""),
        )

        // 3. Catalogue sheet pure-JVM helpers
        assertEq("derive GitHub HTTPS repo ID", "rtk", NativeCatalogueSheet.deriveItemIdFromGitHubUrl("https://github.com/rtk-ai/rtk.git"))
        assertEq("derive GitHub SSH repo ID", "impeccable", NativeCatalogueSheet.deriveItemIdFromGitHubUrl("git@github.com:pbakaus/impeccable.git"))
        assertEq("derive rejects traversal", "", NativeCatalogueSheet.deriveItemIdFromGitHubUrl("https://github.com/owner/.."))
        assertEq("splitCommandArgs parses args", listOf("-y", "@mcp/memory"), NativeCatalogueSheet.splitCommandArgs(" -y   @mcp/memory "))

        val synthCat = NativeCatalogueSheet.ParsedCatalogueState(
            ok = true,
            plugins = listOf(
                NativeCatalogueSheet.PluginItem("rtk", "rtk", "RTK", "Token saver", "1.3.0", "Optimization", 1, true, true),
            ),
            skills = listOf(
                NativeCatalogueSheet.SkillItem("custom-skill", "Custom Skill", "User skill", false, "Developer Tools"),
                NativeCatalogueSheet.SkillItem("agy-builtin", "Built-in Skill", "Core skill", true, "System"),
            ),
            mcpServers = listOf(
                NativeCatalogueSheet.McpServerItem("context7", "Context7", "remote", "", emptyList(), "https://mcp.context7.com/mcp", false, "Documentation"),
            ),
        )
        assertEq("total installed count", 4, synthCat.totalInstalledCount)
        assertEq("filter skills matches custom", 1, NativeCatalogueSheet.filterSkills(synthCat.skills, "custom").size)
        assertEq("filter MCP matches remote", 1, NativeCatalogueSheet.filterMcpServers(synthCat.mcpServers, "remote").size)
        assertEq("filter plugins no match", 0, NativeCatalogueSheet.filterPlugins(synthCat.plugins, "nonexistent").size)

        // Full org.json parser round-trips (active under Gradle android-json and any real org.json runtime)
        if (hasRealOrgJson) {
            val updJson = """
                {
                  "ok": true,
                  "currentVersion": "1.0.0",
                  "currentVersionCode": 1,
                  "state": "available",
                  "updateAvailable": true,
                  "autoCheck": true,
                  "includePrereleases": true,
                  "progressPercent": 42,
                  "latestRelease": {
                    "tagName": "v1.2.0-rc.1",
                    "version": "1.2.0-rc.1",
                    "name": "Paragrav 1.2 RC1",
                    "notes": "- Native sheets",
                    "releaseUrl": "https://github.com/Comzvy/Paragrav/releases/tag/v1.2.0-rc.1",
                    "prerelease": true,
                    "assetUrl": "https://github.com/Comzvy/Paragrav/releases/download/v1.2.0-rc.1/paragrav-v1.2.0-rc.1-arm64.apk",
                    "assetSize": 52428800
                  }
                }
            """.trimIndent()
            val parsedUpd = NativeUpdatesSheet.parseStateSnapshot(updJson)
            assertTrue("updates parsed ok", parsedUpd.ok)
            assertTrue("updates available", parsedUpd.updateAvailable)
            assertTrue("prereleases enabled", parsedUpd.includePrereleases)
            assertEq("latest release version", "1.2.0-rc.1", parsedUpd.latestRelease?.version)
            assertFalse("malformed updates JSON fails closed", NativeUpdatesSheet.parseStateSnapshot("{bad").ok)

            val acctJson = """
                {
                  "ok": true,
                  "hasDiskToken": true,
                  "byokEnabled": true,
                  "activeAccountId": "acct_1",
                  "pendingAddAccount": false,
                  "accounts": [
                    {
                      "id": "acct_1",
                      "email": "dev@example.com",
                      "displayName": "Dev User",
                      "planName": "Pro",
                      "active": true,
                      "status": "healthy",
                      "quotaModels": [
                        {"label": "Gemini 2.5 Pro", "family": "gemini", "remainingPercent": 80, "resetRemainingMs": 0, "disabled": false}
                      ]
                    }
                  ]
                }
            """.trimIndent()
            val parsedAcct = NativeAccountsSheet.parseAccountsState(acctJson)
            assertTrue("accounts parsed ok", parsedAcct.ok)
            assertTrue("hasDiskToken true", parsedAcct.hasDiskToken)
            assertEq("1 parsed account", 1, parsedAcct.accounts.size)
            assertEq("account email", "dev@example.com", parsedAcct.accounts[0].email)
            assertEq("1 parsed quota model", 1, parsedAcct.accounts[0].quotaModels.size)

            val ccJson = """
                {
                  "ok": true,
                  "connected": true,
                  "hasLocalAuthFile": true,
                  "activeAccountId": "prof_commandcode_1",
                  "accounts": [
                    {
                      "id": "prof_commandcode_1",
                      "name": "CommandCode (Alice)",
                      "email": "alice@example.com",
                      "userId": "u1",
                      "planId": "individual-goat",
                      "active": true,
                      "enabled": true,
                      "priority": 0,
                      "quota": {
                        "ok": true,
                        "fetchedAtMs": 1700000000000,
                        "planId": "individual-goat",
                        "monthlyCredits": 26.5,
                        "purchasedCredits": 3.0,
                        "freeCredits": 0.0,
                        "totalMonthlyCredits": 43.4,
                        "fiveHour": {"used": 2.0, "cap": 14.0, "usedPercent": 14, "remainingPercent": 86, "exceeded": false, "resetAtMs": 1800003600000, "resetRemainingMs": 300000},
                        "weekly": {"used": 14.0, "cap": 35.0, "usedPercent": 40, "remainingPercent": 60, "exceeded": false, "resetAtMs": 1800600000000, "resetRemainingMs": 600000},
                        "monthly": {"used": 26.5, "cap": 43.4, "usedPercent": 61, "remainingPercent": 39, "exceeded": false, "resetAtMs": 1800600000000, "resetRemainingMs": 1987200000}
                      }
                    },
                    {"id": "prof_commandcode_2", "name": "CommandCode (Bob)", "email": "bob@example.com", "userId": "u2", "active": false, "enabled": true, "priority": 1}
                  ]
                }
            """.trimIndent()
            val parsedCc = NativeAccountsSheet.parseCommandCodeState(ccJson)
            assertTrue("commandcode parsed ok", parsedCc.ok)
            assertTrue("commandcode connected", parsedCc.connected)
            assertEq("2 commandcode accounts", 2, parsedCc.accounts.size)
            assertEq("active commandcode account", "prof_commandcode_1", parsedCc.activeAccountId)
            assertTrue("second commandcode not active", !parsedCc.accounts[1].active)
            assertEq("commandcode planId", "individual-goat", parsedCc.accounts[0].planId)
            val ccQuota = parsedCc.accounts[0].quota!!
            assertTrue("commandcode quota ok", ccQuota.ok)
            assertEq("commandcode 5h remaining", 86, ccQuota.fiveHour?.remainingPercent)
            assertEq("commandcode 5h used", 14, ccQuota.fiveHour?.usedPercent)
            assertEq("commandcode weekly remaining", 60, ccQuota.weekly?.remainingPercent)
            assertEq("commandcode weekly used", 40, ccQuota.weekly?.usedPercent)
            assertTrue("commandcode monthly credits", ccQuota.monthlyCredits == 26.5)
            assertTrue("commandcode monthly limit parsed", ccQuota.monthly != null)
            assertEq("commandcode monthly used", 61, ccQuota.monthly?.usedPercent)
            assertEq("commandcode monthly remaining", 39, ccQuota.monthly?.remainingPercent)

            val pwDirect = NativeAccountsSheet.ParsedQuotaWindow(used = 6.0, cap = 20.0, usedPercent = 31, remainingPercent = 70)
            assertEq("resolveCommandCodeUsedPercent prefers usedPercent", 31, NativeAccountsSheet.resolveCommandCodeUsedPercent(pwDirect))
            val pwCapFallback = NativeAccountsSheet.ParsedQuotaWindow(used = 6.0, cap = 20.0, usedPercent = -1, remainingPercent = 69)
            assertEq("resolveCommandCodeUsedPercent falls back to used/cap", 30, NativeAccountsSheet.resolveCommandCodeUsedPercent(pwCapFallback))
            val pwRemFallback = NativeAccountsSheet.ParsedQuotaWindow(used = 0.0, cap = 0.0, usedPercent = -1, remainingPercent = 25)
            assertEq("resolveCommandCodeUsedPercent falls back to 100 - remainingPercent", 75, NativeAccountsSheet.resolveCommandCodeUsedPercent(pwRemFallback))
            val pwExceeded = NativeAccountsSheet.ParsedQuotaWindow(used = 15.0, cap = 14.0, usedPercent = 10, remainingPercent = 10, exceeded = true, resetRemainingMs = 600000)
            assertEq("resolveCommandCodeUsedPercent exceeded is 100", 100, NativeAccountsSheet.resolveCommandCodeUsedPercent(pwExceeded))
            assertEq("footnote 5h", "Resets in 10m", NativeAccountsSheet.formatCommandCodeWindowFootnote(false, pwExceeded, ""))
            val monthlyFootnote = NativeAccountsSheet.formatCommandCodeWindowFootnote(
                true,
                NativeAccountsSheet.ParsedQuotaWindow(resetAtMs = 1800600000000L, resetRemainingMs = 2_030_400_000L),
                "",
            )
            assertTrue("monthly footnote contains Renews and in", monthlyFootnote.startsWith("Renews ") && monthlyFootnote.contains(" \u00B7 in 23d 12h"))
            assertEq("monthly footnote periodEnd fallback", "Renews 2027-01-16T00:00:00.000Z", NativeAccountsSheet.formatCommandCodeWindowFootnote(true, NativeAccountsSheet.ParsedQuotaWindow(), "2027-01-16T00:00:00.000Z"))

            val ocJson = """
                {
                  "ok": true,
                  "connected": true,
                  "hasLocalAuthFile": true,
                  "activeAccountId": "prof_opencode_1",
                  "accounts": [
                    {"id": "prof_opencode_1", "name": "OpenCode (alice@example.com)", "email": "alice@example.com", "userId": "u1", "active": true, "enabled": true, "priority": 0},
                    {"id": "prof_opencode_2", "name": "OpenCode (Personal)", "email": "", "userId": "", "active": false, "enabled": true, "priority": 1}
                  ]
                }
            """.trimIndent()
            val parsedOc = NativeAccountsSheet.parseOpenCodeState(ocJson)
            assertTrue("opencode parsed ok", parsedOc.ok)
            assertTrue("opencode connected", parsedOc.connected)
            assertEq("2 opencode accounts", 2, parsedOc.accounts.size)
            assertEq("active opencode account", "prof_opencode_1", parsedOc.activeAccountId)
            assertTrue("second opencode not active", !parsedOc.accounts[1].active)

            val xaiJson = """
                {
                  "ok": true,
                  "connected": true,
                  "loginInProgress": false,
                  "activeAccountId": "prof_xai_1",
                  "accounts": [
                    {
                      "id": "prof_xai_1",
                      "name": "xAI (alice@x.ai)",
                      "authMode": "oauth",
                      "email": "alice@x.ai",
                      "userId": "u1",
                      "tokenExpiresAt": "2026-12-28T20:00:00Z",
                      "hasRefreshToken": true,
                      "hasClientSecret": false,
                      "teamId": "team_abc",
                      "hasManagementKey": true,
                      "active": true,
                      "enabled": true,
                      "priority": 0,
                      "quota": {
                        "ok": true,
                        "fetchedAtMs": 1700000000000,
                        "teamId": "team_abc",
                        "prepaidBalanceCents": 22500,
                        "prepaidBalanceUsd": 225.0,
                        "monthSpendUsd": 20.25,
                        "hasMonthSpend": true,
                        "currency": "USD",
                        "periodLabel": "2026-12 UTC"
                      }
                    },
                    {"id": "prof_xai_2", "name": "xAI Account", "authMode": "api_key", "email": "", "userId": "", "active": false, "enabled": true, "priority": 1}
                  ]
                }
            """.trimIndent()
            val parsedXai = NativeAccountsSheet.parseXaiState(xaiJson)
            assertTrue("xai parsed ok", parsedXai.ok)
            assertTrue("xai connected", parsedXai.connected)
            assertEq("2 xai accounts", 2, parsedXai.accounts.size)
            assertEq("active xai account", "prof_xai_1", parsedXai.activeAccountId)
            assertEq("first xai oauth mode", "oauth", parsedXai.accounts[0].authMode)
            assertTrue("first xai hasRefreshToken", parsedXai.accounts[0].hasRefreshToken)
            assertTrue("second xai not active", !parsedXai.accounts[1].active)
            assertEq("xai teamId", "team_abc", parsedXai.accounts[0].teamId)
            assertTrue("xai hasManagementKey", parsedXai.accounts[0].hasManagementKey)
            val xq = parsedXai.accounts[0].quota!!
            assertTrue("xai quota ok", xq.ok)
            assertTrue("xai prepaid balance usd", xq.prepaidBalanceUsd == 225.0)
            assertTrue("xai month spend usd", xq.monthSpendUsd == 20.25)

            val catJson = """
                {
                  "ok": true,
                  "pluginDetails": [
                    {"id": "rtk", "name": "rtk", "displayName": "RTK", "description": "Token saver", "version": "1.3.0", "category": "Optimization", "skills": ["a"], "hasRules": true, "hasHooks": true}
                  ],
                  "skillDetails": [
                    {"id": "custom-skill", "name": "Custom Skill", "description": "User skill", "isBuiltin": false, "category": "Developer Tools"},
                    {"id": "agy-builtin", "name": "Built-in Skill", "description": "Core skill", "isBuiltin": true, "category": "System"}
                  ],
                  "mcpDetails": [
                    {"id": "context7", "name": "Context7", "transport": "remote", "serverUrl": "https://mcp.context7.com/mcp", "disabled": false, "category": "Documentation"}
                  ]
                }
            """.trimIndent()
            val parsedCat = NativeCatalogueSheet.parseInstalledCatalogue(catJson)
            assertTrue("catalogue parsed ok", parsedCat.ok)
            assertEq("parsed total installed count", 4, parsedCat.totalInstalledCount)
            assertTrue("plugin hasHooks preserved", parsedCat.plugins[0].hasHooks)
            assertEq("plugin child skills count", 1, parsedCat.plugins[0].childSkillsCount)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testThemeResolution()
        testSheetIdNormalizationAndRouting()
        testBottomSheetPhysicsAndInsets()
        testSheetStateParsersAndHelpers()
        println("NativeBottomSheetTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            NativeBottomSheetTest().runSuite()
        }
    }
}
