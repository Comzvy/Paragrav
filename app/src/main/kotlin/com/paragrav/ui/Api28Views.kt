package com.paragrav.ui

import android.os.Build
import android.view.View

/** Isolates API 28 view calls so ART verification on API 24–27 never fails. */
object Api28Views {
    @JvmStatic
    fun setHeading(view: View?) {
        if (view == null || Build.VERSION.SDK_INT < 28) {
            return
        }
        view.setAccessibilityHeading(true)
    }
}
