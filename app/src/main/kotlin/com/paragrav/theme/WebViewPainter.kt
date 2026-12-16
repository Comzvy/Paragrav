package com.paragrav.theme

import android.webkit.WebView

/** Paints the WebView background so frames under the splash match the theme. */
object WebViewPainter {

    @JvmStatic
    fun apply(webView: WebView?, backgroundColor: Int) {
        webView?.setBackgroundColor(backgroundColor)
    }
}
