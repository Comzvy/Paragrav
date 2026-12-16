package com.paragrav.util

import android.view.ViewGroup
import android.widget.FrameLayout

/** Shared full-bleed layout params for the stacked WebViews. */
object ViewParams {

    @JvmStatic
    fun full(): FrameLayout.LayoutParams {
        return FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT
        )
    }
}
