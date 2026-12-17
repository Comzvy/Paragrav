package com.paragrav.ui.touch

import android.os.Build
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowInsets
import android.view.WindowInsetsAnimation
import android.view.animation.DecelerateInterpolator
import kotlin.math.abs
import kotlin.math.roundToLong

/**
 * Pure-Kotlin native touchscreen physics, tactile press feedback, and 1:1 IME
 * inset animation helpers (zero AndroidX dependencies; API 24–34 safe).
 */
object TouchMotionHelper {

    private val PRESS_INTERPOLATOR = DecelerateInterpolator(1.6f)
    private val RELEASE_INTERPOLATOR = DecelerateInterpolator(2.0f)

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

        view.setOnTouchListener { v, event ->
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
     * Installs smooth 1:1 IME/keyboard inset slide tracking on API 30+ via
     * `WindowInsetsAnimation.Callback`, cooperating with `adjustResize` without
     * double-padding the target view, with a clean API 24–29 fallback.
     */
    @JvmStatic
    fun installImeInsetAnimation(rootView: View?, targetView: View?) {
        if (rootView == null || targetView == null) {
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
                                activeImeAnim = true
                            }
                        }

                        override fun onStart(
                            animation: WindowInsetsAnimation,
                            bounds: WindowInsetsAnimation.Bounds,
                        ): WindowInsetsAnimation.Bounds {
                            if ((animation.typeMask and WindowInsets.Type.ime()) != 0) {
                                val endBottom = targetView.bottom
                                startDeltaY = (startBottom - endBottom).toFloat()
                                if (startDeltaY != 0f) {
                                    targetView.translationY = startDeltaY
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
