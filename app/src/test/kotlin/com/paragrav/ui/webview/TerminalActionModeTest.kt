package com.paragrav.ui.webview

import android.content.Context
import android.graphics.Rect
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge
import org.junit.Test
import java.lang.reflect.InvocationHandler
import java.lang.reflect.Proxy
import java.util.ArrayList

/**
 * Pure-JVM + JUnit 4 unit tests for [AgyWebView] and [TerminalActionMode]:
 * verifies zero impact outside terminal context, native Paste ordering right
 * after Copy, duplicate Paste suppression (including localized/Chromium IDs),
 * dynamic onPrepareActionMode sync across menu.clear(), click dispatch, and
 * non-toast clipboard MIME checks.
 */
class TerminalActionModeTest {

    private var passed = 0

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

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private class FakeMenuItemData(
        val groupId: Int,
        val itemId: Int,
        val order: Int,
        var title: CharSequence?,
    ) {
        var visible: Boolean = true
        var showAsAction: Int = 0
        val proxy: MenuItem = Proxy.newProxyInstance(
            MenuItem::class.java.classLoader,
            arrayOf(MenuItem::class.java),
            InvocationHandler { proxyObj, method, args ->
                when (method.name) {
                    "getItemId" -> itemId
                    "getGroupId" -> groupId
                    "getOrder" -> order
                    "getTitle" -> title
                    "isVisible" -> visible
                    "setVisible" -> {
                        if (args != null && args.size == 1) {
                            visible = args[0] == true
                            return@InvocationHandler proxyObj
                        }
                        defaultReturn(method.returnType, proxyObj)
                    }
                    "setShowAsAction" -> {
                        if (args != null && args.size == 1) {
                            showAsAction = (args[0] as Int)
                            return@InvocationHandler null
                        }
                        defaultReturn(method.returnType, proxyObj)
                    }
                    "setShowAsActionFlags" -> {
                        if (args != null && args.size == 1) {
                            showAsAction = (args[0] as Int)
                            return@InvocationHandler proxyObj
                        }
                        defaultReturn(method.returnType, proxyObj)
                    }
                    "equals" -> args != null && args.size == 1 && proxyObj === args[0]
                    "hashCode" -> System.identityHashCode(proxyObj)
                    else -> defaultReturn(method.returnType, proxyObj)
                }
            },
        ) as MenuItem
    }

    private class FakeMenu {
        val items = ArrayList<FakeMenuItemData>()
        val proxy: Menu = Proxy.newProxyInstance(
            Menu::class.java.classLoader,
            arrayOf(Menu::class.java),
            InvocationHandler { proxyObj, method, args ->
                when (method.name) {
                    "size" -> items.size
                    "getItem" -> if (args != null && args.size == 1) items[args[0] as Int].proxy else null
                    "findItem" -> {
                        if (args != null && args.size == 1) {
                            val id = args[0] as Int
                            for (entry in items) {
                                if (entry.itemId == id) {
                                    return@InvocationHandler entry.proxy
                                }
                            }
                        }
                        null
                    }
                    "add" -> {
                        if (args != null && args.size == 4 && args[3] is CharSequence) {
                            val groupId = args[0] as Int
                            val itemId = args[1] as Int
                            val order = args[2] as Int
                            val title = args[3] as CharSequence
                            return@InvocationHandler addOrdered(groupId, itemId, order, title).proxy
                        }
                        defaultReturn(method.returnType, proxyObj)
                    }
                    "removeItem" -> {
                        if (args != null && args.size == 1) {
                            val id = args[0] as Int
                            val idx = items.indexOfFirst { it.itemId == id }
                            if (idx >= 0) {
                                items.removeAt(idx)
                            }
                        }
                        null
                    }
                    "clear" -> {
                        items.clear()
                        null
                    }
                    "equals" -> args != null && args.size == 1 && proxyObj === args[0]
                    "hashCode" -> System.identityHashCode(proxyObj)
                    else -> defaultReturn(method.returnType, proxyObj)
                }
            },
        ) as Menu

        fun addOrdered(groupId: Int, itemId: Int, order: Int, title: CharSequence?): FakeMenuItemData {
            val entry = FakeMenuItemData(groupId, itemId, order, title)
            var insertAt = items.size
            for (i in 0 until items.size) {
                if (items[i].order > order) {
                    insertAt = i
                    break
                }
            }
            items.add(insertAt, entry)
            return entry
        }
    }

    private fun testAgyWebViewContract() {
        assertTrue("AgyWebView extends WebView", WebView::class.java.isAssignableFrom(AgyWebView::class.java))
        val ctor = AgyWebView::class.java.getConstructor(Context::class.java, AndroidBridge::class.java)
        assertTrue("AgyWebView(Context, AndroidBridge) exists", ctor != null)
        val m1 = AgyWebView::class.java.getDeclaredMethod("startActionMode", ActionMode.Callback::class.java)
        assertEq("startActionMode(Callback) returns ActionMode", ActionMode::class.java, m1.returnType)
        val m2 = AgyWebView::class.java.getDeclaredMethod(
            "startActionMode",
            ActionMode.Callback::class.java,
            Int::class.javaPrimitiveType!!,
        )
        assertEq("startActionMode(Callback, int) returns ActionMode", ActionMode::class.java, m2.returnType)
        assertTrue(
            "PASTE_JS targets __agTerminalMobile.pasteFromClipboard",
            TerminalActionMode.PASTE_JS.contains("window.__agTerminalMobile.pasteFromClipboard"),
        )
    }

    private fun testConversationUntouchedWhenInactive() {
        val raw = object : ActionMode.Callback {
            override fun onCreateActionMode(mode: ActionMode?, menu: Menu?): Boolean = true
            override fun onPrepareActionMode(mode: ActionMode?, menu: Menu?): Boolean = false
            override fun onActionItemClicked(mode: ActionMode?, item: MenuItem?): Boolean = false
            override fun onDestroyActionMode(mode: ActionMode?) {}
        }

        // Null bridge leaves callback completely untouched
        assertTrue(
            "wrapCallback with null bridge returns original callback",
            TerminalActionMode.wrapCallback(null, null, null, raw) === raw,
        )

        // Inactive terminal context leaves Conversation callback completely untouched
        val inactiveState = object : TerminalActionMode.StateProvider {
            override fun isTerminalContextActive(): Boolean = false
            override fun hasClipboardText(): Boolean = true
        }
        assertTrue(
            "wrapPlainCallback returns original callback outside terminal",
            TerminalActionMode.wrapPlainCallback(raw, inactiveState, null, "Paste", "Copy") === raw,
        )

        // Double-wrap guard returns already-wrapped callback unchanged
        val activeState = object : TerminalActionMode.StateProvider {
            override fun isTerminalContextActive(): Boolean = true
            override fun hasClipboardText(): Boolean = true
        }
        val wrapped = TerminalActionMode.wrapPlainCallback(raw, activeState, null, "Paste", "Copy")
        assertTrue("active terminal wraps callback", wrapped !== raw)
        assertTrue(
            "wrapping already-wrapped callback is idempotent",
            TerminalActionMode.wrapPlainCallback(wrapped, activeState, null, "Paste", "Copy") === wrapped,
        )
    }

    private fun testSyncPasteOrderingAndDeduplication() {
        // 1. Chromium-style private IDs with localized Indonesian labels ("Salin" / "Tempel")
        val menu = FakeMenu()
        menu.addOrdered(100, 0x7f0b0001, 2, "Salin")
        menu.addOrdered(100, 0x7f0b0002, 5, "Bagikan")
        menu.addOrdered(100, 0x7f0b0003, 6, "Pilih semua")

        val changed = TerminalActionMode.syncPasteMenuItem(menu.proxy, true, true, "Tempel", "Salin")
        assertTrue("syncPasteMenuItem adds localized Tempel", changed)
        assertEq("menu has 4 items", 4, menu.items.size)
        assertEq("item[0] is Salin", "Salin", menu.items[0].title)
        assertEq("item[1] is Tempel right after Salin", "Tempel", menu.items[1].title)
        assertEq("item[1] has custom paste ID", TerminalActionMode.MENU_ID_TERMINAL_PASTE, menu.items[1].itemId)
        assertEq(
            "item[1] uses SHOW_AS_ACTION_ALWAYS|WITH_TEXT",
            MenuItem.SHOW_AS_ACTION_ALWAYS or MenuItem.SHOW_AS_ACTION_WITH_TEXT,
            menu.items[1].showAsAction,
        )
        assertEq("item[2] is Bagikan", "Bagikan", menu.items[2].title)

        // 2. Calling sync again is idempotent (no duplicate)
        assertFalse(
            "second sync is no-op",
            TerminalActionMode.syncPasteMenuItem(menu.proxy, true, true, "Tempel", "Salin"),
        )
        assertEq("still 4 items", 4, menu.items.size)

        // 3. Hidden native Paste item must NOT suppress terminal Paste
        val hiddenPasteMenu = FakeMenu()
        hiddenPasteMenu.addOrdered(100, 0x7f0b0001, 2, "Copy")
        val hiddenPaste = hiddenPasteMenu.addOrdered(100, 0x7f0b0009, 3, "Paste")
        hiddenPaste.visible = false
        hiddenPasteMenu.addOrdered(100, 0x7f0b0002, 5, "Share")
        assertTrue(
            "hidden Paste does not suppress custom terminal Paste",
            TerminalActionMode.syncPasteMenuItem(hiddenPasteMenu.proxy, true, true, "Paste", "Copy"),
        )
        assertTrue(
            "custom Paste inserted",
            hiddenPasteMenu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) != null,
        )

        // 4. Visible native Paste item (e.g. editable input) MUST prevent duplicate Paste
        val editableMenu = FakeMenu()
        editableMenu.addOrdered(100, android.R.id.copy, 2, "Copy")
        editableMenu.addOrdered(100, android.R.id.paste, 3, "Paste")
        assertFalse(
            "visible android.R.id.paste suppresses duplicate",
            TerminalActionMode.syncPasteMenuItem(editableMenu.proxy, true, true, "Paste", "Copy"),
        )
        assertTrue(
            "no custom Paste added to editable menu",
            editableMenu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) == null,
        )

        val chromiumEditableMenu = FakeMenu()
        chromiumEditableMenu.addOrdered(100, 0x7f0b0001, 2, "Salin")
        chromiumEditableMenu.addOrdered(100, 0x7f0b0009, 3, "Tempel")
        assertFalse(
            "visible Chromium localized Tempel suppresses duplicate",
            TerminalActionMode.syncPasteMenuItem(chromiumEditableMenu.proxy, true, true, "Tempel", "Salin"),
        )
        assertTrue(
            "no custom Paste added when Chromium Tempel visible",
            chromiumEditableMenu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) == null,
        )

        // 5. Empty clipboard or inactive context removes previously added custom Paste
        assertTrue(
            "empty clipboard removes custom Paste",
            TerminalActionMode.syncPasteMenuItem(menu.proxy, true, false, "Tempel", "Salin"),
        )
        assertTrue(
            "custom Paste removed on empty clipboard",
            menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) == null,
        )
    }

    private fun testActionModeLifecycleAndClickDispatch() {
        val terminalActive = booleanArrayOf(true)
        val hasClip = booleanArrayOf(true)
        val pasteClicks = intArrayOf(0)
        val delegateClicks = intArrayOf(0)
        val destroyCalls = intArrayOf(0)

        val chromiumDelegate = object : ActionMode.Callback {
            override fun onCreateActionMode(mode: ActionMode?, menu: Menu?): Boolean {
                menu?.add(Menu.NONE, android.R.id.copy, 2, "Copy")
                menu?.add(Menu.NONE, 9001, 5, "Share")
                return true
            }

            override fun onPrepareActionMode(mode: ActionMode?, menu: Menu?): Boolean {
                // Chromium clears and rebuilds menu on every handle drag
                menu?.clear()
                menu?.add(Menu.NONE, android.R.id.copy, 2, "Copy")
                menu?.add(Menu.NONE, 9001, 5, "Share")
                return false
            }

            override fun onActionItemClicked(mode: ActionMode?, item: MenuItem?): Boolean {
                delegateClicks[0]++
                return true
            }

            override fun onDestroyActionMode(mode: ActionMode?) {
                destroyCalls[0]++
            }
        }

        val state = object : TerminalActionMode.StateProvider {
            override fun isTerminalContextActive(): Boolean = terminalActive[0]
            override fun hasClipboardText(): Boolean = hasClip[0]
        }

        val wrapped = TerminalActionMode.wrapPlainCallback(
            chromiumDelegate,
            state,
            Runnable { pasteClicks[0]++ },
            "Paste",
            "Copy",
        )!!

        val menu = FakeMenu()
        assertTrue("onCreateActionMode succeeds", wrapped.onCreateActionMode(null, menu.proxy))
        assertTrue(
            "Paste present after create",
            menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) != null,
        )

        // Chromium clears & rebuilds menu in onPrepareActionMode -> wrapper re-injects Paste and returns true
        assertTrue(
            "onPrepareActionMode reports change after menu.clear() rebuild",
            wrapped.onPrepareActionMode(null, menu.proxy),
        )
        val pasteItem = menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE)
        assertTrue("Paste re-added after Chromium menu.clear()", pasteItem != null)
        assertEq("Paste sits between Copy and Share", "Paste", menu.items[1].title)

        // Clicking Paste triggers pasteAction and does NOT hit Chromium delegate
        assertTrue("Paste click consumed", wrapped.onActionItemClicked(null, pasteItem))
        assertEq("pasteAction invoked once", 1, pasteClicks[0])
        assertEq("delegate not called for Paste", 0, delegateClicks[0])

        // Clicking Copy delegates cleanly to Chromium
        val copyItem = menu.proxy.findItem(android.R.id.copy)
        assertTrue("Copy click delegated", wrapped.onActionItemClicked(null, copyItem))
        assertEq("delegate invoked once for Copy", 1, delegateClicks[0])

        // Switching out of terminal before next prepare omits Paste
        terminalActive[0] = false
        wrapped.onPrepareActionMode(null, menu.proxy)
        assertTrue(
            "Paste absent once terminal context turns false",
            menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) == null,
        )

        wrapped.onDestroyActionMode(null)
        assertEq("onDestroyActionMode delegated", 1, destroyCalls[0])
    }

    private fun testFinishBeforePasteOrdering() {
        val events = ArrayList<String>()
        TerminalActionMode.finishAndDispatchPaste(
            Runnable { events.add("finish") },
            Runnable { events.add("paste") },
        )
        assertEq("two events recorded", 2, events.size)
        assertEq("finish runs first", "finish", events[0])
        assertEq("paste runs second", "paste", events[1])

        // Even if mode.finish() throws, paste must still execute
        val pasteAfterThrow = intArrayOf(0)
        TerminalActionMode.finishAndDispatchPaste(
            Runnable { throw RuntimeException("simulated finish error") },
            Runnable { pasteAfterThrow[0]++ },
        )
        assertEq("paste executes even when finish throws", 1, pasteAfterThrow[0])
    }

    private fun testClipboardMimePredicate() {
        assertFalse(
            "no clip -> false",
            TerminalActionMode.isClipboardTextMimeType(false, true, true, true),
        )
        assertTrue(
            "clip with null description fallback -> true",
            TerminalActionMode.isClipboardTextMimeType(true, false, false, false),
        )
        assertTrue(
            "text/plain -> true",
            TerminalActionMode.isClipboardTextMimeType(true, true, true, false),
        )
        assertTrue(
            "text/html -> true",
            TerminalActionMode.isClipboardTextMimeType(true, true, false, true),
        )
        assertFalse(
            "image/png or uri-list only -> false",
            TerminalActionMode.isClipboardTextMimeType(true, true, false, false),
        )
    }

    private fun allocateWithoutConstructor(cls: Class<*>): Any {
        val unsafeCls = Class.forName("sun.misc.Unsafe")
        val theUnsafe = unsafeCls.getDeclaredField("theUnsafe")
        theUnsafe.isAccessible = true
        val unsafe = theUnsafe.get(null)
        val alloc = unsafeCls.getMethod("allocateInstance", Class::class.java)
        return alloc.invoke(unsafe, cls)!!
    }

    private class RecordingCallback2 : ActionMode.Callback2() {
        var createCalls: Int = 0
        var prepareCalls: Int = 0
        var clickCalls: Int = 0
        var destroyCalls: Int = 0
        var contentRectCalls: Int = 0

        override fun onCreateActionMode(mode: ActionMode?, menu: Menu?): Boolean {
            createCalls++
            menu?.add(Menu.NONE, android.R.id.copy, 2, "Copy")
            return true
        }

        override fun onPrepareActionMode(mode: ActionMode?, menu: Menu?): Boolean {
            prepareCalls++
            return false
        }

        override fun onActionItemClicked(mode: ActionMode?, item: MenuItem?): Boolean {
            clickCalls++
            return true
        }

        override fun onDestroyActionMode(mode: ActionMode?) {
            destroyCalls++
        }

        override fun onGetContentRect(mode: ActionMode?, view: View?, outRect: Rect?) {
            contentRectCalls++
        }
    }

    private fun testTerminalCallback2Delegation() {
        // Instantiate ActionMode.Callback2 & TerminalCallback2 bypassing android.jar Stub! super ctor
        val delegate2 = allocateWithoutConstructor(RecordingCallback2::class.java) as RecordingCallback2
        val pasteClicks = intArrayOf(0)
        val activeState = object : TerminalActionMode.StateProvider {
            override fun isTerminalContextActive(): Boolean = true
            override fun hasClipboardText(): Boolean = true
        }

        val cb1Cls = Class.forName("com.paragrav.ui.webview.TerminalActionMode\$TerminalCallback")
        val cb1Ctor = cb1Cls.getDeclaredConstructor(
            ActionMode.Callback::class.java,
            TerminalActionMode.StateProvider::class.java,
            Runnable::class.java,
            String::class.java,
            String::class.java,
        )
        cb1Ctor.isAccessible = true
        val inner = cb1Ctor.newInstance(
            delegate2,
            activeState,
            Runnable { pasteClicks[0]++ },
            "Paste",
            "Copy",
        )

        val cb2Cls = Class.forName("com.paragrav.ui.webview.TerminalActionMode\$TerminalCallback2")
        val wrapped2 = allocateWithoutConstructor(cb2Cls) as ActionMode.Callback2
        val delegate2Field = cb2Cls.getDeclaredField("delegate2")
        delegate2Field.isAccessible = true
        delegate2Field.set(wrapped2, delegate2)
        val innerField = cb2Cls.getDeclaredField("inner")
        innerField.isAccessible = true
        innerField.set(wrapped2, inner)

        val menu = FakeMenu()
        assertTrue("TerminalCallback2 onCreateActionMode returns true", wrapped2.onCreateActionMode(null, menu.proxy))
        assertEq("delegate2 onCreateActionMode called", 1, delegate2.createCalls)
        assertTrue(
            "TerminalCallback2 injects Paste",
            menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE) != null,
        )

        wrapped2.onPrepareActionMode(null, menu.proxy)
        assertEq("delegate2 onPrepareActionMode called", 1, delegate2.prepareCalls)

        val pasteItem = menu.proxy.findItem(TerminalActionMode.MENU_ID_TERMINAL_PASTE)
        assertTrue("TerminalCallback2 handles Paste click", wrapped2.onActionItemClicked(null, pasteItem))
        assertEq("TerminalCallback2 pasteAction invoked", 1, pasteClicks[0])
        assertEq("delegate2 not invoked for Paste click", 0, delegate2.clickCalls)

        wrapped2.onGetContentRect(null, null, null)
        assertEq("TerminalCallback2 delegates onGetContentRect", 1, delegate2.contentRectCalls)

        wrapped2.onDestroyActionMode(null)
        assertEq("TerminalCallback2 delegates onDestroyActionMode", 1, delegate2.destroyCalls)

        // Double-wrap guard preserves TerminalCallback2 identity
        assertTrue(
            "wrapPlainCallback does not double-wrap TerminalCallback2",
            TerminalActionMode.wrapPlainCallback(wrapped2, activeState, null, "Paste", "Copy") === wrapped2,
        )
    }

    private fun testWebViewClientOnPageStartedResetsTerminalContext() {
        val bridgeCtor = AndroidBridge::class.java.getDeclaredConstructor(
            Class.forName("com.paragrav.bridge.ThemeBridge"),
        )
        bridgeCtor.isAccessible = true
        val bridge = bridgeCtor.newInstance(*arrayOf<Any?>(null))
        val token = bridge.getBlobBridgeToken()

        bridge.setTerminalContextActive(token, true)
        assertTrue("terminal context active before onPageStarted", bridge.isTerminalContextActive())

        val client = allocateWithoutConstructor(AgyWebViewClient::class.java) as AgyWebViewClient
        val bridgeField = AgyWebViewClient::class.java.getDeclaredField("bridge")
        bridgeField.isAccessible = true
        bridgeField.set(client, bridge)

        client.onPageStarted(null, "about:blank", null)
        assertFalse("onPageStarted resets terminalContextActive to false", bridge.isTerminalContextActive())
    }

    @Test
    fun runSuite() {
        passed = 0
        testAgyWebViewContract()
        testConversationUntouchedWhenInactive()
        testSyncPasteOrderingAndDeduplication()
        testActionModeLifecycleAndClickDispatch()
        testFinishBeforePasteOrdering()
        testClipboardMimePredicate()
        testTerminalCallback2Delegation()
        testWebViewClientOnPageStartedResetsTerminalContext()
        println("TerminalActionModeTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        private fun defaultReturn(type: Class<*>, self: Any): Any? = when {
            type == Void.TYPE -> null
            type == Boolean::class.javaPrimitiveType -> false
            type == Int::class.javaPrimitiveType -> 0
            type == Char::class.javaPrimitiveType -> '\u0000'
            type.isInstance(self) -> self
            else -> null
        }

        @JvmStatic
        fun main(args: Array<String>) {
            TerminalActionModeTest().runSuite()
        }
    }
}
