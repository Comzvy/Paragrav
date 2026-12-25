package com.paragrav.ui.sheets

import android.app.Activity
import android.view.ViewGroup
import com.paragrav.theme.ThemeManager
import java.util.Collections
import java.util.Locale

/**
 * Host context supplied to every registered [NativeSheetFactory] when opening
 * a native bottom sheet.
 */
class SheetHostContext(
    val activity: Activity,
    val themeManager: ThemeManager? = null,
    val hostContainer: ViewGroup? = null,
    val onStateChanged: ((sheetId: String, payloadJson: String?) -> Unit)? = null,
    val onOpenAnotherSheet: ((sheetId: String) -> Boolean)? = null,
    val onOpenFullScreenAccount: (() -> Boolean)? = null,
) {
    /** Resolves the current Light/Dark/Ambient palette for the host Activity. */
    fun resolvePalette(): NativeSheetPalette = NativeSheetTheme.resolve(activity, themeManager)

    /** Notifies the host (e.g. WebView) that native state mutated inside [sheetId]. */
    fun notifyStateChanged(sheetId: String, payloadJson: String? = null) {
        try {
            onStateChanged?.invoke(sheetId, payloadJson)
        } catch (_: Throwable) {
        }
    }
}

/** Factory contract for creating a [NativeBottomSheet] for a canonical sheet ID. */
fun interface NativeSheetFactory {
    fun create(host: SheetHostContext): NativeBottomSheet
}

/**
 * Central router and lifecycle coordinator for Paragrav's 5 native Android
 * bottom sheets (`app_updates`, `google_accounts`, `catalogue`,
 * `remote_desktop`, `ai_models`).
 *
 * Pre-registers the 3 built-in sheets (`app_updates`, `google_accounts`,
 * `catalogue`) and exposes [register] hooks for `ai_models` and
 * `remote_desktop`. Tracks at most one active sheet at a time, handles
 * Back-press dismissal, theme refresh, and clean teardown via [dismissAll].
 */
class NativeSheetRouter(registerBuiltins: Boolean = true) {

    private val lock = Any()
    private val factories = LinkedHashMap<String, NativeSheetFactory>()

    @Volatile
    private var activeSheet: NativeSheetHandle? = null

    @Volatile
    private var activeId: String? = null

    init {
        if (registerBuiltins) {
            factories[SHEET_APP_UPDATES] = NativeSheetFactory { host -> NativeUpdatesSheet.create(host) }
            factories[SHEET_GOOGLE_ACCOUNTS] = NativeSheetFactory { host -> NativeAccountsSheet.create(host) }
            factories[SHEET_CATALOGUE] = NativeSheetFactory { host -> NativeCatalogueSheet.create(host) }
        }
    }

    /**
     * Registers or replaces a sheet factory for [sheetId] (canonical ID or known
     * alias). Returns `false` if [sheetId] is not a supported canonical sheet.
     */
    fun register(sheetId: String, factory: NativeSheetFactory): Boolean {
        val canonical = normalizeSheetId(sheetId) ?: return false
        synchronized(lock) {
            factories[canonical] = factory
        }
        return true
    }

    /** Unregisters [sheetId] if present. Returns `true` if a factory was removed. */
    fun unregister(sheetId: String?): Boolean {
        val canonical = normalizeSheetId(sheetId) ?: return false
        synchronized(lock) {
            return factories.remove(canonical) != null
        }
    }

    /** True when [sheetId] normalizes to a supported sheet that currently has a factory registered. */
    fun isRegistered(sheetId: String?): Boolean {
        val canonical = normalizeSheetId(sheetId) ?: return false
        synchronized(lock) {
            return factories.containsKey(canonical)
        }
    }

    /** Unmodifiable snapshot of currently registered canonical sheet IDs. */
    fun registeredSheetIds(): Set<String> = synchronized(lock) {
        Collections.unmodifiableSet(LinkedHashSet(factories.keys))
    }

    /** True if a native sheet is currently active and showing. */
    fun hasActiveSheet(): Boolean {
        val current = activeSheet
        return current != null && current.isShowing()
    }

    /** Canonical ID of the currently showing native sheet, or `null` if none. */
    fun activeSheetId(): String? = if (hasActiveSheet()) activeId else null

    /**
     * Opens the native sheet identified by [sheetId] (canonical ID or alias).
     *
     * - Returns `false` if [sheetId] is unknown or unregistered (allowing WebView
     *   JS fallback to run seamlessly).
     * - If the exact same canonical sheet is already showing, keeps it open and
     *   returns `true` without stacking a duplicate.
     * - If a different sheet is open, dismisses it cleanly before presenting the new one.
     */
    fun open(sheetId: String?, host: SheetHostContext): Boolean {
        val canonical = normalizeSheetId(sheetId) ?: return false
        val factory = synchronized(lock) { factories[canonical] } ?: return false
        if (host.activity.isFinishing || host.activity.isDestroyed) {
            return false
        }

        val current = activeSheet
        if (current != null && current.isShowing() && activeId == canonical) {
            return true
        }

        // Dismiss any previously open sheet immediately before presenting the next one.
        if (current != null) {
            clearActiveIfMatches(current)
            try {
                current.dismiss(animated = false)
            } catch (_: Throwable) {
            }
        }

        val effectiveHost = if (host.onOpenAnotherSheet != null) {
            host
        } else {
            SheetHostContext(
                activity = host.activity,
                themeManager = host.themeManager,
                hostContainer = host.hostContainer,
                onStateChanged = host.onStateChanged,
                onOpenAnotherSheet = { nextId -> open(nextId, host) },
            )
        }

        val sheet = factory.create(effectiveHost)
        attachHandleInternal(canonical, sheet)
        sheet.show(effectiveHost.hostContainer)
        return true
    }

    /**
     * Pure-JVM test hook for verifying active-sheet tracking, replacement,
     * Back-press dismissal, and [dismissAll] without Android views.
     */
    internal fun openHandleForTest(sheetId: String?, handle: NativeSheetHandle): Boolean {
        val canonical = normalizeSheetId(sheetId) ?: return false
        val current = activeSheet
        if (current != null && current.isShowing() && activeId == canonical) {
            return true
        }
        if (current != null) {
            clearActiveIfMatches(current)
            current.dismiss(animated = false)
        }
        attachHandleInternal(canonical, handle)
        return true
    }

    private fun attachHandleInternal(canonical: String, handle: NativeSheetHandle) {
        synchronized(lock) {
            activeSheet = handle
            activeId = canonical
        }
        handle.addOnDismissListener {
            clearActiveIfMatches(handle)
        }
    }

    private fun clearActiveIfMatches(handle: NativeSheetHandle) {
        synchronized(lock) {
            if (activeSheet === handle) {
                activeSheet = null
                activeId = null
            }
        }
    }

    /**
     * Dismisses the active native sheet with animation on Back press.
     * Returns `true` if a native sheet consumed the Back press, `false` otherwise.
     */
    fun handleBackPressed(): Boolean = dismissActive(animated = true)

    /** Dismisses the currently showing native sheet if any. Returns `true` if one was active. */
    fun dismissActive(animated: Boolean = true): Boolean {
        val current = synchronized(lock) {
            val s = activeSheet
            if (s != null && s.isShowing()) {
                activeSheet = null
                activeId = null
                s
            } else {
                activeSheet = null
                activeId = null
                null
            }
        } ?: return false
        try {
            current.dismiss(animated = animated)
        } catch (_: Throwable) {
        }
        return true
    }

    /** Dismisses any active sheet and clears tracked references (safe in `Activity.onDestroy`). */
    fun dismissAll(animated: Boolean = false) {
        val current = synchronized(lock) {
            val s = activeSheet
            activeSheet = null
            activeId = null
            s
        }
        if (current != null) {
            try {
                current.dismiss(animated = animated)
            } catch (_: Throwable) {
            }
        }
    }

    /** Applies an updated [NativeSheetPalette] to the active sheet if currently open. */
    fun refreshTheme(palette: NativeSheetPalette) {
        val current = activeSheet
        if (current != null && current.isShowing()) {
            try {
                current.applyTheme(palette)
            } catch (_: Throwable) {
            }
        }
    }

    companion object {
        const val SHEET_APP_UPDATES: String = "app_updates"
        const val SHEET_GOOGLE_ACCOUNTS: String = "google_accounts"
        const val SHEET_CATALOGUE: String = "catalogue"
        const val SHEET_REMOTE_DESKTOP: String = "remote_desktop"
        const val SHEET_AI_MODELS: String = "ai_models"
        const val SHEET_ENGINE: String = "engine"

        const val MAX_SHEET_ID_CHARS: Int = 64

        @JvmField
        val CANONICAL_SHEET_IDS: Set<String> = Collections.unmodifiableSet(
            linkedSetOf(
                SHEET_APP_UPDATES,
                SHEET_GOOGLE_ACCOUNTS,
                SHEET_CATALOGUE,
                SHEET_REMOTE_DESKTOP,
                SHEET_AI_MODELS,
                SHEET_ENGINE,
            ),
        )

        /**
         * Normalizes a sheet identifier or friendly alias to one of the 5 canonical
         * sheet IDs, or returns `null` if null/blank/oversized/unknown.
         */
        @JvmStatic
        fun normalizeSheetId(rawId: String?): String? {
            if (rawId == null || rawId.length > MAX_SHEET_ID_CHARS) {
                return null
            }
            val cleaned = rawId.trim()
                .lowercase(Locale.US)
                .replace('-', '_')
                .replace(' ', '_')
            if (cleaned.isEmpty()) {
                return null
            }
            return when (cleaned) {
                SHEET_APP_UPDATES,
                "app_update",
                "updates",
                "update",
                "software_update",
                "software_updates",
                -> SHEET_APP_UPDATES

                SHEET_GOOGLE_ACCOUNTS,
                "google_account",
                "accounts",
                "account",
                -> SHEET_GOOGLE_ACCOUNTS

                SHEET_CATALOGUE,
                "catalog",
                "skills",
                "plugins",
                "mcp",
                "skills_catalogue",
                -> SHEET_CATALOGUE

                SHEET_REMOTE_DESKTOP,
                "remote",
                "remotes",
                "remote_control",
                -> SHEET_REMOTE_DESKTOP

                SHEET_AI_MODELS,
                "ai_models_menu",
                "ai",
                "models",
                "byok",
                "local_ai",
                "local_llm",
                -> SHEET_AI_MODELS

                SHEET_ENGINE,
                "engine_switcher",
                "opencode_engine",
                "opencode",
                -> SHEET_ENGINE

                else -> null
            }
        }

        /** True when [rawId] resolves to one of the 5 canonical native sheet IDs. */
        @JvmStatic
        fun isSupportedSheetId(rawId: String?): Boolean = normalizeSheetId(rawId) != null
    }
}
