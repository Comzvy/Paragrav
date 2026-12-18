package com.paragrav.ui.webview

import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Rect
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge

/**
 * Enhances Android WebView's native floating text-selection [ActionMode]
 * with a localized `Paste` action ONLY while the user is interacting with
 * the terminal ([AndroidBridge.isTerminalContextActive]).
 *
 * Outside the terminal (e.g. Conversation), [wrapCallback] returns the
 * original [ActionMode.Callback] untouched. Clipboard presence is checked
 * strictly via [ClipboardManager.hasPrimaryClip] and
 * [ClipboardManager.getPrimaryClipDescription] so Android 12+ never
 * emits a spurious "pasted from clipboard" notification before the user taps
 * Paste.
 */
internal object TerminalActionMode {

    /** Private menu ID ("AGPT") avoiding collision with `android.R.id.*` and Chromium IDs. */
    internal const val MENU_ID_TERMINAL_PASTE = 0x41475054

    internal const val PASTE_JS =
        "(function(){try{if(window.__agTerminalMobile" +
            "&&typeof window.__agTerminalMobile.pasteFromClipboard==='function'){" +
            "window.__agTerminalMobile.pasteFromClipboard();" +
            "}}catch(e){}})();"

    /** Internal state hook enabling pure-JVM unit tests without Android stubs. */
    internal interface StateProvider {
        fun isTerminalContextActive(): Boolean
        fun hasClipboardText(): Boolean
    }

    /** Marker preventing double-wrapping if a ROM delegates 1-arg to 2-arg startActionMode. */
    private interface TerminalCallbackMarker

    /**
     * Wraps `delegate` when terminal context is active, preserving
     * [ActionMode.Callback2.onGetContentRect] for floating toolbar positioning.
     * Returns `delegate` untouched outside terminal context.
     */
    @JvmStatic
    internal fun wrapCallback(
        context: Context?,
        webView: WebView?,
        bridge: AndroidBridge?,
        delegate: ActionMode.Callback?,
    ): ActionMode.Callback? {
        if (delegate == null || bridge == null || !bridge.isTerminalContextActive()) {
            return delegate
        }
        if (delegate is TerminalCallbackMarker) {
            return delegate
        }
        val state = object : StateProvider {
            override fun isTerminalContextActive(): Boolean = bridge.isTerminalContextActive()
            override fun hasClipboardText(): Boolean = hasClipboardPlainText(context)
        }
        val pasteAction = Runnable { dispatchTerminalPaste(webView) }
        val pasteTitle = resolveSystemLabel(context, android.R.string.paste, "Paste")
        val copyTitle = resolveSystemLabel(context, android.R.string.copy, "Copy")
        if (delegate is ActionMode.Callback2) {
            return TerminalCallback2(delegate, state, pasteAction, pasteTitle, copyTitle)
        }
        return TerminalCallback(delegate, state, pasteAction, pasteTitle, copyTitle)
    }

    /** Internal plain-interface wrapper for pure-JVM unit tests. */
    @JvmStatic
    internal fun wrapPlainCallback(
        delegate: ActionMode.Callback?,
        state: StateProvider?,
        pasteAction: Runnable?,
        pasteTitle: String?,
        copyTitle: String?,
    ): ActionMode.Callback? {
        if (delegate == null || state == null || !state.isTerminalContextActive()) {
            return delegate
        }
        if (delegate is TerminalCallbackMarker) {
            return delegate
        }
        return TerminalCallback(delegate, state, pasteAction, pasteTitle, copyTitle)
    }

    /**
     * Synchronizes our terminal Paste menu item idempotently.
     *
     * @return `true` if `menu` was modified.
     */
    @JvmStatic
    internal fun syncPasteMenuItem(
        menu: Menu?,
        terminalActive: Boolean,
        hasClipboardText: Boolean,
        localizedPasteTitle: String?,
        localizedCopyTitle: String?,
    ): Boolean {
        if (menu == null) {
            return false
        }
        val existingCustom = menu.findItem(MENU_ID_TERMINAL_PASTE)
        if (!terminalActive || !hasClipboardText || hasOtherVisiblePasteItem(menu, localizedPasteTitle)) {
            if (existingCustom != null) {
                menu.removeItem(MENU_ID_TERMINAL_PASTE)
                return true
            }
            return false
        }
        if (existingCustom != null) {
            return false
        }
        val order = resolvePasteOrder(menu, localizedCopyTitle)
        val label = if (!localizedPasteTitle.isNullOrBlank()) localizedPasteTitle else "Paste"
        val added = menu.add(Menu.NONE, MENU_ID_TERMINAL_PASTE, order, label)
        added?.setShowAsAction(MenuItem.SHOW_AS_ACTION_ALWAYS or MenuItem.SHOW_AS_ACTION_WITH_TEXT)
        return true
    }

    /**
     * Returns `true` if `menu` already contains a visible Paste action
     * (either `android.R.id.paste` or Chromium's private paste item matched by label).
     */
    @JvmStatic
    internal fun hasOtherVisiblePasteItem(menu: Menu?, localizedPasteTitle: String?): Boolean {
        if (menu == null) {
            return false
        }
        val size = menu.size()
        for (i in 0 until size) {
            val item = menu.getItem(i)
            if (item == null || item.itemId == MENU_ID_TERMINAL_PASTE || !item.isVisible) {
                continue
            }
            if (item.itemId == android.R.id.paste) {
                return true
            }
            val title = item.title
            if (matchesLabel(title, localizedPasteTitle) || matchesLabel(title, "Paste")) {
                return true
            }
        }
        return false
    }

    /**
     * Computes insertion order so Paste lands immediately after Copy in Android's
     * floating toolbar (same order value inserts right after existing equal-order items).
     */
    @JvmStatic
    internal fun resolvePasteOrder(menu: Menu?, localizedCopyTitle: String?): Int {
        if (menu == null) {
            return Menu.NONE
        }
        val size = menu.size()
        for (i in 0 until size) {
            val item = menu.getItem(i)
            if (item == null || item.itemId == MENU_ID_TERMINAL_PASTE || !item.isVisible) {
                continue
            }
            if (item.itemId == android.R.id.copy ||
                matchesLabel(item.title, localizedCopyTitle) ||
                matchesLabel(item.title, "Copy")
            ) {
                return item.order
            }
        }
        return Menu.NONE
    }

    @JvmStatic
    internal fun matchesLabel(title: CharSequence?, expected: String?): Boolean {
        if (title == null || expected == null) {
            return false
        }
        val actual = title.toString().trim()
        val target = expected.trim()
        return actual.isNotEmpty() && target.isNotEmpty() && actual.equals(target, ignoreCase = true)
    }

    /**
     * Checks clipboard metadata only (never `getPrimaryClip()`) so Android 12–17
     * does not trigger a clipboard access toast when opening the selection toolbar.
     */
    @JvmStatic
    internal fun hasClipboardPlainText(context: Context?): Boolean {
        if (context == null) {
            return false
        }
        return try {
            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
            if (cm == null || !cm.hasPrimaryClip()) {
                return false
            }
            val desc = cm.primaryClipDescription
            val hasDesc = desc != null
            val hasPlain = desc != null && desc.hasMimeType(ClipDescription.MIMETYPE_TEXT_PLAIN)
            val hasHtml = desc != null && desc.hasMimeType(ClipDescription.MIMETYPE_TEXT_HTML)
            isClipboardTextMimeType(true, hasDesc, hasPlain, hasHtml)
        } catch (_: Throwable) {
            false
        }
    }

    /** Pure-JVM MIME predicate for clipboard Paste visibility (testable without Android stubs). */
    @JvmStatic
    internal fun isClipboardTextMimeType(
        hasPrimaryClip: Boolean,
        hasDescription: Boolean,
        hasPlainText: Boolean,
        hasHtmlText: Boolean,
    ): Boolean {
        if (!hasPrimaryClip) {
            return false
        }
        if (!hasDescription) {
            return true
        }
        return hasPlainText || hasHtmlText
    }

    private fun resolveSystemLabel(context: Context?, resId: Int, fallback: String): String {
        if (context == null) {
            return fallback
        }
        return try {
            val label = context.getString(resId)
            if (label.isNotBlank()) label else fallback
        } catch (_: Throwable) {
            fallback
        }
    }

    private fun dispatchTerminalPaste(webView: WebView?) {
        if (webView == null) {
            return
        }
        try {
            webView.evaluateJavascript(PASTE_JS, null)
        } catch (_: Throwable) {
        }
    }

    /**
     * Dismisses the native ActionMode BEFORE queuing `PASTE_JS` so Chromium's
     * synchronous `onDestroyActionMode` / unselect IPC reaches Blink before
     * `pasteFromClipboard()` pastes and refocuses the terminal.
     */
    @JvmStatic
    internal fun finishAndDispatchPaste(finishAction: Runnable?, pasteAction: Runnable?) {
        if (finishAction != null) {
            try {
                finishAction.run()
            } catch (_: Throwable) {
            }
        }
        pasteAction?.run()
    }

    private class TerminalCallback(
        private val delegate: ActionMode.Callback,
        private val state: StateProvider,
        private val pasteAction: Runnable?,
        private val pasteTitle: String?,
        private val copyTitle: String?,
    ) : ActionMode.Callback, TerminalCallbackMarker {

        override fun onCreateActionMode(mode: ActionMode?, menu: Menu?): Boolean {
            val created = delegate.onCreateActionMode(mode, menu)
            if (created && menu != null) {
                syncPasteMenuItem(
                    menu,
                    state.isTerminalContextActive(),
                    state.hasClipboardText(),
                    pasteTitle,
                    copyTitle,
                )
            }
            return created
        }

        override fun onPrepareActionMode(mode: ActionMode?, menu: Menu?): Boolean {
            val prepared = delegate.onPrepareActionMode(mode, menu)
            val changed = menu != null && syncPasteMenuItem(
                menu,
                state.isTerminalContextActive(),
                state.hasClipboardText(),
                pasteTitle,
                copyTitle,
            )
            return prepared || changed
        }

        override fun onActionItemClicked(mode: ActionMode?, item: MenuItem?): Boolean {
            if (item != null && item.itemId == MENU_ID_TERMINAL_PASTE) {
                val finishAction = if (mode != null) Runnable { mode.finish() } else null
                finishAndDispatchPaste(finishAction, pasteAction)
                return true
            }
            return delegate.onActionItemClicked(mode, item)
        }

        override fun onDestroyActionMode(mode: ActionMode?) {
            delegate.onDestroyActionMode(mode)
        }
    }

    private class TerminalCallback2(
        private val delegate2: ActionMode.Callback2,
        state: StateProvider,
        pasteAction: Runnable?,
        pasteTitle: String?,
        copyTitle: String?,
    ) : ActionMode.Callback2(), TerminalCallbackMarker {

        private val inner: TerminalCallback =
            TerminalCallback(delegate2, state, pasteAction, pasteTitle, copyTitle)

        override fun onCreateActionMode(mode: ActionMode?, menu: Menu?): Boolean =
            inner.onCreateActionMode(mode, menu)

        override fun onPrepareActionMode(mode: ActionMode?, menu: Menu?): Boolean =
            inner.onPrepareActionMode(mode, menu)

        override fun onActionItemClicked(mode: ActionMode?, item: MenuItem?): Boolean =
            inner.onActionItemClicked(mode, item)

        override fun onDestroyActionMode(mode: ActionMode?) {
            inner.onDestroyActionMode(mode)
        }

        override fun onGetContentRect(mode: ActionMode?, view: View?, outRect: Rect?) {
            delegate2.onGetContentRect(mode, view, outRect)
        }
    }
}
