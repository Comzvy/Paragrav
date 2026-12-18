package com.paragrav.ui.touch

import android.os.Build
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.Window
import android.view.WindowInsets
import android.view.WindowInsetsAnimation
import android.view.WindowManager
import android.view.animation.DecelerateInterpolator
import android.webkit.WebView
import kotlin.math.abs
import kotlin.math.roundToLong

/**
 * Pure-Kotlin native touchscreen physics, tactile press feedback, and 1:1 IME
 * inset animation helpers (zero AndroidX dependencies; API 24–34 safe).
 */
object TouchMotionHelper {

    private val PRESS_INTERPOLATOR: DecelerateInterpolator by lazy { DecelerateInterpolator(1.6f) }
    private val RELEASE_INTERPOLATOR: DecelerateInterpolator by lazy { DecelerateInterpolator(2.0f) }

    /**
     * Smooth asymptotic rubber-band overscroll resistance curve.
     *
     * Preserves sign, stays continuous at 0, always damps displacement below
     * `|offsetPx| * coefficient`, and asymptotically approaches `dimensionPx`.
     */
    @JvmStatic
    fun rubberBand(offsetPx: Float, dimensionPx: Float, coefficient: Float = 0.55f): Float {
        if (offsetPx == 0f || dimensionPx <= 0f || coefficient <= 0f) {
            return 0f
        }
        val sign = if (offsetPx < 0f) -1f else 1f
        val absOffset = abs(offsetPx)
        val damped = (absOffset * dimensionPx * coefficient) / (dimensionPx + coefficient * absOffset)
        return sign * damped
    }

    /**
     * Velocity-aware commit decision for 1:1 finger-tracking gestures (drawer swipe,
     * modal/sheet drag-to-dismiss, lightbox swipe).
     *
     * Respects strong reverse flings (`velocityPxPerSec <= -flingVelocityPxPerSec`)
     * so users can flick back to cancel even past the distance threshold.
     */
    @JvmStatic
    fun shouldCommitGesture(
        displacementPx: Float,
        velocityPxPerSec: Float,
        thresholdPx: Float,
        flingVelocityPxPerSec: Float,
    ): Boolean {
        val fling = abs(flingVelocityPxPerSec)
        if (fling > 0f && velocityPxPerSec <= -fling) {
            return false
        }
        if (fling > 0f && velocityPxPerSec >= fling && displacementPx >= 0f) {
            return true
        }
        if (thresholdPx <= 0f) {
            return displacementPx > 0f
        }
        return displacementPx >= thresholdPx
    }

    /**
     * Velocity-scaled settle animation duration clamped strictly to `[minMs, maxMs]`.
     * Higher release velocity yields a snappier settle; larger remaining distance
     * yields a proportionally longer ease-out duration.
     */
    @JvmStatic
    fun settleDurationMs(
        remainingPx: Float,
        velocityPxPerSec: Float,
        minMs: Long = 140L,
        maxMs: Long = 320L,
    ): Long {
        val lo = minOf(minMs, maxMs).coerceAtLeast(0L)
        val hi = maxOf(minMs, maxMs).coerceAtLeast(lo)
        val dist = abs(remainingPx)
        if (dist <= 0.5f) {
            return lo
        }
        val speedPxPerMs = abs(velocityPxPerSec) / 1000f
        // Combine base ease-out travel speed (0.9 px/ms) with finger fling velocity.
        val effectivePxPerMs = 0.9f + speedPxPerMs * 0.65f
        val rawMs = (dist / effectivePxPerMs).roundToLong()
        return rawMs.coerceIn(lo, hi)
    }

    /**
     * Attaches immediate tactile press scale + subtle haptic feedback to any interactive view.
     * Cancels cleanly if the finger moves beyond touch slop or leaves view bounds, and returns
     * `false` so standard click/accessibility listeners remain completely intact.
     */
    @JvmStatic
    fun attachTactilePress(
        view: View?,
        pressedScale: Float = 0.96f,
        haptic: Boolean = true,
    ) {
        if (view == null) {
            return
        }
        val safeScale = pressedScale.coerceIn(0.85f, 1.0f)
        val touchSlop = try {
            ViewConfiguration.get(view.context).scaledTouchSlop.toFloat()
        } catch (_: Throwable) {
            24f
        }
        var downX = 0f
        var downY = 0f
        var pressed = false

        fun animateTo(target: View, scale: Float, durationMs: Long, isPress: Boolean) {
            target.animate().cancel()
            target.animate()
                .scaleX(scale)
                .scaleY(scale)
                .setDuration(durationMs)
                .setInterpolator(if (isPress) PRESS_INTERPOLATOR else RELEASE_INTERPOLATOR)
                .start()
        }

        view.addOnAttachStateChangeListener(
            object : View.OnAttachStateChangeListener {
                override fun onViewAttachedToWindow(v: View) {
                }

                override fun onViewDetachedFromWindow(v: View) {
                    if (pressed || v.scaleX != 1f || v.scaleY != 1f) {
                        pressed = false
                        v.animate().cancel()
                        v.scaleX = 1f
                        v.scaleY = 1f
                    }
                }
            },
        )

        view.setOnTouchListener { v, event ->
            if (!v.isEnabled) {
                if (pressed) {
                    pressed = false
                    animateTo(v, 1f, 120L, isPress = false)
                }
                return@setOnTouchListener false
            }
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.x
                    downY = event.y
                    pressed = true
                    animateTo(v, safeScale, 75L, isPress = true)
                    if (haptic && TouchHapticsPrefs.isEnabled(v.context)) {
                        try {
                            @Suppress("DEPRECATION")
                            v.performHapticFeedback(
                                HapticFeedbackConstants.KEYBOARD_TAP,
                                HapticFeedbackConstants.FLAG_IGNORE_GLOBAL_SETTING,
                            )
                        } catch (_: Throwable) {
                        }
                    }
                }
                MotionEvent.ACTION_MOVE -> {
                    if (pressed) {
                        val dx = event.x - downX
                        val dy = event.y - downY
                        val outside = event.x < 0f || event.x > v.width || event.y < 0f || event.y > v.height
                        if (outside || dx * dx + dy * dy > touchSlop * touchSlop) {
                            pressed = false
                            animateTo(v, 1f, 120L, isPress = false)
                        }
                    }
                }
                MotionEvent.ACTION_UP,
                MotionEvent.ACTION_CANCEL -> {
                    if (pressed) {
                        pressed = false
                        animateTo(v, 1f, 140L, isPress = false)
                    }
                }
            }
            false
        }
    }

    /**
     * Resolved pixel padding for an edge-to-edge root container hosting a full-screen
     * [WebView] (combining system bars, display cutout, and IME bottom inset).
     */
    data class EdgePadding(
        val left: Int,
        val top: Int,
        val right: Int,
        val bottom: Int,
    )

    private val installedEdgeToEdgeRoots = java.util.WeakHashMap<View, Boolean>()

    /**
     * Pure-JVM computation of edge-to-edge container padding from system bars,
     * display cutout, and IME bottom insets (all edges clamped to `>= 0`).
     */
    @JvmStatic
    @JvmOverloads
    fun computeEdgeToEdgePadding(
        sysLeft: Int,
        sysTop: Int,
        sysRight: Int,
        sysBottom: Int,
        cutoutLeft: Int,
        cutoutTop: Int,
        cutoutRight: Int,
        imeBottom: Int,
        cutoutBottom: Int = 0,
    ): EdgePadding = EdgePadding(
        left = maxOf(0, sysLeft, cutoutLeft),
        top = maxOf(0, sysTop, cutoutTop),
        right = maxOf(0, sysRight, cutoutRight),
        bottom = maxOf(0, sysBottom, cutoutBottom, imeBottom),
    )

    /**
     * Pure-JVM decision on whether an IME `WindowInsetsAnimation` should be
     * tracked for asymmetric open-deferral:
     * - `durationMillis > 0L`: standard animated IME slide -> track (`true`).
     * - `durationMillis < 0L`: interactive / gesture-driven IME transition -> track (`true`).
     * - `durationMillis == 0L`: Accessibility "Remove animations" / animator scale 0
     *   (no slide animation; some OEMs omit `onEnd`) -> skip deferral (`false`).
     */
    @JvmStatic
    fun shouldTrackImeAnimation(durationMillis: Long): Boolean = durationMillis != 0L

    /**
     * Pure-JVM IME bottom-inset deferral decision for full-screen `WebView` containers.
     *
     * Always returns `false`: under `setDecorFitsSystemWindows(false)` +
     * `SOFT_INPUT_ADJUST_NOTHING` on API 30+, both IME open and IME close apply
     * edge-to-edge padding immediately in a single pass inside `onApplyWindowInsets`
     * so `WebView` never suffers a delayed 280ms resize flash on `WindowInsetsAnimation.onEnd`.
     */
    @JvmStatic
    fun shouldDeferImeBottomInset(
        imeAnimationRunning: Boolean,
        currentBottomPx: Int,
        targetBottomPx: Int,
    ): Boolean = false

    /**
     * Installs synchronized edge-to-edge + asymmetric IME inset padding for a full-screen
     * `WebView` host on API 30+ (and safe `adjustResize` cooperation on API 24–29).
     * Idempotent per `rootView`.
     */
    @JvmStatic
    fun installWebViewEdgeToEdgeImeInsets(
        window: Window?,
        rootView: View?,
        webView: WebView?,
    ) {
        if (webView != null && webView.translationY != 0f) {
            webView.translationY = 0f
        }
        if (rootView == null) {
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R && window != null) {
            val alreadyInstalled = synchronized(installedEdgeToEdgeRoots) {
                if (installedEdgeToEdgeRoots[rootView] == true) {
                    true
                } else {
                    installedEdgeToEdgeRoots[rootView] = true
                    false
                }
            }
            if (!alreadyInstalled) {
                Api30.installEdgeToEdgeImeInsets(window, rootView)
            }
            return
        }
        if (webView != null) {
            installImeInsetAnimation(rootView, webView)
        }
    }

    /**
     * Decides whether a `WindowInsetsAnimation` should apply vertical `translationY`
     * to `targetView`.
     *
     * Full-screen `WebView` instances under `adjustResize` + `interactive-widget=resizes-content`
     * must NEVER be vertically translated during IME open/close/height transitions: shifting a
     * resized hardware-composited `WebView` tears its bottom edge away from the keyboard,
     * exposing blank window-background voids and hard-clipping `position: fixed` modal footers.
     * Similarly, any top-anchored (`topPx <= 0`) container would shift off the top/bottom edges.
     * Only genuinely bottom-anchored native views (`!isWebView && topPx > 0`) should slide.
     */
    @JvmStatic
    fun shouldTranslateForImeAnimation(
        isWebView: Boolean,
        topPx: Int,
        startBottomPx: Int,
        endBottomPx: Int,
    ): Boolean {
        if (isWebView) {
            return false
        }
        if (topPx <= 0) {
            return false
        }
        return startBottomPx != endBottomPx
    }

    /**
     * Installs smooth 1:1 IME/keyboard inset slide tracking on API 30+ via
     * `WindowInsetsAnimation.Callback`, cooperating with `adjustResize` without
     * double-padding the target view, with a clean API 24–29 fallback.
     *
     * For full-screen `WebView` targets, keeps `translationY == 0f` so Chromium's
     * own `adjustResize` + `interactive-widget=resizes-content` viewport layout
     * never clips fixed footers or exposes background voids above the keyboard.
     */
    @JvmStatic
    fun installImeInsetAnimation(rootView: View?, targetView: View?) {
        if (rootView == null || targetView == null) {
            return
        }
        if (targetView is WebView) {
            targetView.translationY = 0f
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                Api30.clear(rootView)
            }
            rootView.setOnApplyWindowInsetsListener { v, insets ->
                if (targetView.translationY != 0f) {
                    targetView.translationY = 0f
                }
                v.onApplyWindowInsets(insets)
            }
            rootView.requestApplyInsets()
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Api30.install(rootView, targetView)
        } else {
            // API 24-29: cooperate with adjustResize cleanly without double padding.
            rootView.setOnApplyWindowInsetsListener { v, insets ->
                targetView.translationY = 0f
                v.onApplyWindowInsets(insets)
            }
            rootView.requestApplyInsets()
        }
    }

    /** Isolated API 30+ helper so API 24–29 ART verification never resolves WindowInsetsAnimation. */
    private object Api30 {
        fun clear(rootView: View) {
            try {
                rootView.setWindowInsetsAnimationCallback(null)
            } catch (_: Throwable) {
            }
        }

        fun installEdgeToEdgeImeInsets(window: Window, rootView: View) {
            try {
                window.setDecorFitsSystemWindows(false)
                window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING)

                fun extractPadding(insets: WindowInsets): EdgePadding {
                    val sys = insets.getInsets(WindowInsets.Type.systemBars())
                    val cutout = insets.getInsets(WindowInsets.Type.displayCutout())
                    val ime = insets.getInsets(WindowInsets.Type.ime())
                    return computeEdgeToEdgePadding(
                        sysLeft = sys.left,
                        sysTop = sys.top,
                        sysRight = sys.right,
                        sysBottom = sys.bottom,
                        cutoutLeft = cutout.left,
                        cutoutTop = cutout.top,
                        cutoutRight = cutout.right,
                        imeBottom = ime.bottom,
                        cutoutBottom = cutout.bottom,
                    )
                }

                fun applyPaddingIfChanged(left: Int, top: Int, right: Int, bottom: Int) {
                    if (rootView.paddingLeft != left ||
                        rootView.paddingTop != top ||
                        rootView.paddingRight != right ||
                        rootView.paddingBottom != bottom
                    ) {
                        rootView.setPadding(left, top, right, bottom)
                    }
                }

                rootView.addOnAttachStateChangeListener(
                    object : View.OnAttachStateChangeListener {
                        override fun onViewAttachedToWindow(v: View) {
                            v.requestApplyInsets()
                        }

                        override fun onViewDetachedFromWindow(v: View) {
                        }
                    },
                )

                rootView.setWindowInsetsAnimationCallback(null)
                rootView.setOnApplyWindowInsetsListener { _, insets ->
                    val p = extractPadding(insets)
                    applyPaddingIfChanged(p.left, p.top, p.right, p.bottom)
                    WindowInsets.CONSUMED
                }

                rootView.requestApplyInsets()
            } catch (_: Throwable) {
                try {
                    window.setDecorFitsSystemWindows(true)
                    @Suppress("DEPRECATION")
                    window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
                } catch (_: Throwable) {
                }
            }
        }

        fun install(rootView: View, targetView: View) {
            try {
                var startBottom = 0
                var startDeltaY = 0f
                var activeImeAnim = false

                rootView.setWindowInsetsAnimationCallback(
                    object : WindowInsetsAnimation.Callback(DISPATCH_MODE_CONTINUE_ON_SUBTREE) {
                        override fun onPrepare(animation: WindowInsetsAnimation) {
                            if ((animation.typeMask and WindowInsets.Type.ime()) != 0) {
                                startBottom = targetView.bottom
                                startDeltaY = 0f
                                activeImeAnim = true
                            }
                        }

                        override fun onStart(
                            animation: WindowInsetsAnimation,
                            bounds: WindowInsetsAnimation.Bounds,
                        ): WindowInsetsAnimation.Bounds {
                            if ((animation.typeMask and WindowInsets.Type.ime()) != 0) {
                                val endBottom = targetView.bottom
                                if (shouldTranslateForImeAnimation(
                                        isWebView = targetView is WebView,
                                        topPx = targetView.top,
                                        startBottomPx = startBottom,
                                        endBottomPx = endBottom,
                                    )
                                ) {
                                    startDeltaY = (startBottom - endBottom).toFloat()
                                    targetView.translationY = startDeltaY
                                } else {
                                    startDeltaY = 0f
                                    targetView.translationY = 0f
                                }
                            }
                            return bounds
                        }

                        override fun onProgress(
                            insets: WindowInsets,
                            runningAnimations: MutableList<WindowInsetsAnimation>,
                        ): WindowInsets {
                            if (activeImeAnim && startDeltaY != 0f) {
                                var imeAnim: WindowInsetsAnimation? = null
                                for (i in 0 until runningAnimations.size) {
                                    val anim = runningAnimations[i]
                                    if ((anim.typeMask and WindowInsets.Type.ime()) != 0) {
                                        imeAnim = anim
                                        break
                                    }
                                }
                                if (imeAnim != null) {
                                    val fraction = imeAnim.interpolatedFraction.coerceIn(0f, 1f)
                                    targetView.translationY = startDeltaY * (1f - fraction)
                                }
                            }
                            return insets
                        }

                        override fun onEnd(animation: WindowInsetsAnimation) {
                            if ((animation.typeMask and WindowInsets.Type.ime()) != 0) {
                                activeImeAnim = false
                                startDeltaY = 0f
                                targetView.translationY = 0f
                            }
                        }
                    },
                )
            } catch (_: Throwable) {
                targetView.translationY = 0f
            }
        }
    }
}
