package com.paragrav.ui.webview

import android.annotation.SuppressLint
import android.content.Context
import android.os.Build
import android.view.MotionEvent
import android.view.View
import android.webkit.WebView
import com.paragrav.BuildConfig
import com.paragrav.bridge.AndroidBridge
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeManager

/** Creates and hardware-configures the host WebView. */
object WebViewFactory {

    @JvmStatic
    @SuppressLint("ClickableViewAccessibility")
    fun create(context: Context, bridge: AndroidBridge, theme: ThemeManager): WebView {
        val view: WebView = AgyWebView(context, bridge)
        val ambient = AmbientThemePrefs.load(context)
        view.setBackgroundColor(
            if (ambient.enabled) ambient.surfaceColor() else theme.getBackgroundColor(),
        )
        view.isFocusable = true
        view.isFocusableInTouchMode = true
        view.requestFocus(View.FOCUS_DOWN)
        // Keep default LAYER_TYPE_NONE under manifest android:hardwareAccelerated="true".
        // Forcing LAYER_TYPE_HARDWARE on a full-screen WebView allocates an extra offscreen
        // FBO texture that HWUI destroys/reallocates on every IME resize, causing 1-frame
        // compositor tile dropouts and modal disappearance flashes.
        view.addJavascriptInterface(bridge, "Android")
        // Android WebView needs an explicit focus grant for the soft keyboard to show.
        view.setOnTouchListener { v, event ->
            if (event.actionMasked == MotionEvent.ACTION_DOWN && !v.hasFocus()) {
                v.requestFocus(View.FOCUS_DOWN)
            }
            false
        }

        WebSettingsFactory.configure(view)

        // Keep the renderer process important while the app is backgrounded or
        // the screen is locked (waivedWhenNotVisible=false), so the agent UI is
        // not killed/throttled first under memory pressure.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                view.setRendererPriorityPolicy(WebView.RENDERER_PRIORITY_IMPORTANT, false)
            } catch (_: Exception) {
            }
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.KITKAT && BuildConfig.DEBUG) {
            WebView.setWebContentsDebuggingEnabled(true)
        }
        return view
    }
}
