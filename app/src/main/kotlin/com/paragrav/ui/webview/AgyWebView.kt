package com.paragrav.ui.webview

import android.content.Context
import android.view.ActionMode
import android.view.MotionEvent
import android.view.View
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.webkit.WebView
import com.paragrav.bridge.AndroidBridge
import com.paragrav.ui.touch.TouchHapticsPrefs

/**
 * Host [WebView] subclass that delegates native text-selection
 * [ActionMode] callbacks through [TerminalActionMode] so long-pressing
 * inside the terminal exposes a native localized `Paste` button alongside
 * `Copy`, while leaving Conversation and all other views completely untouched.
 *
 * Configured for smooth responsive touchscreen scrolling, native overscroll
 * physics, haptic feedback, and unobstructed multi-touch gesture forwarding.
 */
open class AgyWebView(
    context: Context,
    private val bridge: AndroidBridge?,
) : WebView(context) {

    init {
        overScrollMode = View.OVER_SCROLL_ALWAYS
        isScrollbarFadingEnabled = true
        isHapticFeedbackEnabled = TouchHapticsPrefs.isEnabled(context)
        ImagePasteHelper.installIfSupported(this, bridge)
    }

    override fun onCreateInputConnection(outAttrs: EditorInfo?): InputConnection? {
        val base = super.onCreateInputConnection(outAttrs) ?: return null
        return ImagePasteHelper.wrapInputConnection(outAttrs, base, context, this, bridge)
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        // Keep parent containers from stealing horizontal/edge swipes or multi-touch pinch/pan
        // once the user starts interacting with the WebView.
        if (event.pointerCount > 1) {
            parent?.requestDisallowInterceptTouchEvent(true)
        }
        return super.onTouchEvent(event)
    }

    override fun startActionMode(callback: ActionMode.Callback?): ActionMode? =
        super.startActionMode(
            TerminalActionMode.wrapCallback(context, this, bridge, callback),
        )

    override fun startActionMode(callback: ActionMode.Callback?, type: Int): ActionMode? =
        super.startActionMode(
            TerminalActionMode.wrapCallback(context, this, bridge, callback),
            type,
        )
}
