package com.paragrav.theme

import android.annotation.TargetApi
import android.app.Activity
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowInsetsController
import android.view.WindowManager
import com.paragrav.ui.touch.TouchMotionHelper
import java.util.concurrent.atomic.AtomicInteger

/**
 * Paints the activity window (status/navigation bar backgrounds and icon polarity)
 * across API 24-29 (`SYSTEM_UI_FLAG_LIGHT_*`) and API 30+
 * ([WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS]).
 */
object ActivityPainter {

    private val APPLY_SEQ = AtomicInteger(0)

    @JvmStatic
    @JvmOverloads
    fun apply(
        activity: Activity?,
        dark: Boolean,
        backgroundColor: Int = if (dark) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT,
        edgeToEdgeNavigationBar: Boolean = false,
    ) {
        if (activity == null) {
            return
        }
        val bg = backgroundColor
        val window = activity.window ?: return
        val transparentNav = edgeToEdgeNavigationBar || TouchMotionHelper.isEdgeToEdgeWindow(window)
        window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS)
        @Suppress("DEPRECATION")
        window.statusBarColor = bg
        @Suppress("DEPRECATION")
        window.navigationBarColor = computeNavigationBarColor(bg, Build.VERSION.SDK_INT, transparentNav)
        if (shouldDisableNavigationBarContrast(Build.VERSION.SDK_INT, transparentNav)) {
            @Suppress("DEPRECATION")
            window.clearFlags(WindowManager.LayoutParams.FLAG_TRANSLUCENT_NAVIGATION)
            Api30.applyTransparentNavigationBar(window)
        }
        // Window background comes from a day/night resource (system-resolved);
        // override it so a forced in-app mode never flashes the other theme.
        window.setBackgroundDrawable(ColorDrawable(bg))
        val decorView = window.decorView
        decorView.setBackgroundColor(bg)

        val seq = APPLY_SEQ.incrementAndGet()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val applied = Api30.applySystemBarsAppearance(window, dark)
            if (!applied) {
                // Early onCreate() before decor attachment can return a null controller;
                // apply legacy flags immediately and re-apply WindowInsetsController once attached.
                applyLegacySystemUiFlags(decorView, dark)
                decorView.post {
                    if (APPLY_SEQ.get() == seq) {
                        Api30.applySystemBarsAppearance(window, dark)
                    }
                }
            }
        } else {
            applyLegacySystemUiFlags(decorView, dark)
        }
    }

    @Suppress("DEPRECATION")
    private fun applyLegacySystemUiFlags(decorView: View, dark: Boolean) {
        val current = decorView.systemUiVisibility
        val updated = computeLegacySystemUiVisibility(current, dark, Build.VERSION.SDK_INT)
        if (updated != current) {
            decorView.systemUiVisibility = updated
        }
    }

    /**
     * Pure-JVM computation of legacy `View.SYSTEM_UI_FLAG_LIGHT_*` flags
     * for API 24-29 (and pre-attachment fallback).
     */
    @JvmStatic
    @Suppress("DEPRECATION")
    internal fun computeLegacySystemUiVisibility(currentFlags: Int, dark: Boolean, sdkInt: Int): Int {
        var flags = currentFlags
        if (dark) {
            flags = flags and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR.inv()
            if (sdkInt >= Build.VERSION_CODES.O) {
                flags = flags and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR.inv()
            }
        } else {
            if (sdkInt >= Build.VERSION_CODES.M) {
                flags = flags or View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR
            }
            if (sdkInt >= Build.VERSION_CODES.O) {
                flags = flags or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
            }
        }
        return flags
    }

    /**
     * Immediately clears the system navigation-bar color, divider, and contrast
     * enforcement scrim on API 30+ once edge-to-edge bottom bleed is enabled.
     */
    @JvmStatic
    internal fun applyTransparentNavigationBar(window: Window?) {
        if (window == null || !shouldDisableNavigationBarContrast(Build.VERSION.SDK_INT, edgeToEdge = true)) {
            return
        }
        try {
            window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS)
            @Suppress("DEPRECATION")
            window.clearFlags(WindowManager.LayoutParams.FLAG_TRANSLUCENT_NAVIGATION)
            @Suppress("DEPRECATION")
            window.navigationBarColor = Color.TRANSPARENT
            Api30.applyTransparentNavigationBar(window)
        } catch (_: Throwable) {
        }
    }

    /**
     * Pure-JVM computation of `window.navigationBarColor`:
     * transparent (`Color.TRANSPARENT`) on API 30+ when edge-to-edge bottom bleed
     * is active so the WebView canvas flows seamlessly behind gesture/3-button
     * navigation, and solid [backgroundColor] otherwise (API 24-29 or non-edge-to-edge
     * activities such as `AgentBrowserActivity`).
     */
    @JvmStatic
    internal fun computeNavigationBarColor(
        backgroundColor: Int,
        sdkInt: Int,
        edgeToEdge: Boolean,
    ): Int = if (edgeToEdge && sdkInt >= Build.VERSION_CODES.R) {
        Color.TRANSPARENT
    } else {
        backgroundColor
    }

    /**
     * Pure-JVM decision on whether to disable Android's automatic navigation-bar
     * contrast scrim (`isNavigationBarContrastEnforced = false`) and divider color.
     */
    @JvmStatic
    internal fun shouldDisableNavigationBarContrast(
        sdkInt: Int,
        edgeToEdge: Boolean,
    ): Boolean = edgeToEdge && sdkInt >= Build.VERSION_CODES.R

    /**
     * Pure-JVM computation of API 30+ `WindowInsetsController` appearance mask
     * (`APPEARANCE_LIGHT_STATUS_BARS | APPEARANCE_LIGHT_NAVIGATION_BARS` for light theme,
     * `0` for dark theme).
     */
    @JvmStatic
    internal fun computeInsetsAppearance(dark: Boolean): Int =
        if (dark) {
            0
        } else {
            WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
                WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS
        }

    /** Isolated API 30+ helper so API 24-29 ART verification never resolves WindowInsetsController. */
    @TargetApi(Build.VERSION_CODES.R)
    private object Api30 {
        private const val LIGHT_BARS_MASK: Int =
            WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
                WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS

        fun applyTransparentNavigationBar(window: Window) {
            try {
                window.navigationBarDividerColor = Color.TRANSPARENT
            } catch (_: Throwable) {
            }
            try {
                window.isNavigationBarContrastEnforced = false
            } catch (_: Throwable) {
            }
        }

        fun applySystemBarsAppearance(window: Window, dark: Boolean): Boolean = try {
            val controller = window.insetsController
            if (controller == null) {
                false
            } else {
                controller.setSystemBarsAppearance(computeInsetsAppearance(dark), LIGHT_BARS_MASK)
                true
            }
        } catch (_: Throwable) {
            false
        }
    }
}
