package com.paragrav.ui.splash

import android.animation.ValueAnimator
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.PorterDuff
import android.graphics.PorterDuffColorFilter
import android.graphics.RectF
import android.util.AttributeSet
import android.view.View
import android.view.animation.AccelerateDecelerateInterpolator
import android.view.animation.PathInterpolator

/**
 * Clean, lightweight native splash loading view (zero WebView RAM overhead).
 * Displays a smooth pulsing tinted Paragrav logo with seamless entrance fade,
 * falling back to three subtle pulsing dots if the bitmap resource is absent.
 */
class NativeSplashDotsView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
    defStyleAttr: Int = 0,
) : View(context, attrs, defStyleAttr) {

    private val logoPaint = Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG)
    private val fallbackDotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.FILL
    }
    private val destRect = RectF()
    private var pulseAnimator: ValueAnimator? = null
    private var entranceAnimator: ValueAnimator? = null

    private var density: Float = 1.0f
    private var logoSizePx: Float = 70.0f
    private var logoBitmap: Bitmap? = null
    private var entranceAlpha: Float = 0f
    private var pulseAlpha: Float = 1f
    private var isDark: Boolean = true
    private var released: Boolean = false
    private var windowVisible: Boolean = true

    init {
        density = resources.displayMetrics.density
        logoSizePx = 70.0f * density
        updateTint()
        try {
            val logoResId = resources.getIdentifier(
                "splash_logo",
                "drawable",
                context.packageName,
            )
            if (logoResId != 0) {
                logoBitmap = BitmapFactory.decodeResource(resources, logoResId)
            }
        } catch (_: Throwable) {
        }
    }

    fun setDotColor(color: Int) {
        isDark = (color == Color.WHITE || color == 0xFFE3E3E3.toInt())
        updateTint()
        invalidate()
    }

    fun setDark(dark: Boolean) {
        isDark = dark
        updateTint()
        invalidate()
    }

    private fun updateTint() {
        // Gemini 2026 muted ink: #9AA0A6 on #131314 dark canvas, #706E6C on #FBF9F7 warm paper
        val gray = if (isDark) 0xFF9AA0A6.toInt() else 0xFF706E6C.toInt()
        logoPaint.colorFilter = PorterDuffColorFilter(gray, PorterDuff.Mode.SRC_IN)
        fallbackDotPaint.color = gray
    }

    fun startAnimation() {
        if (released) {
            return
        }
        if (pulseAnimator?.isRunning == true) {
            return
        }
        stopAnimation()

        // 1. Smooth emphasized decelerate entrance fade-in (280ms) if not yet faded in
        if (entranceAlpha < 0.99f) {
            entranceAnimator = ValueAnimator.ofFloat(entranceAlpha.coerceIn(0f, 1f), 1f).apply {
                duration = 280L
                interpolator = ENTRANCE_INTERPOLATOR
                addUpdateListener { anim ->
                    entranceAlpha = (anim.animatedValue as Float)
                    invalidate()
                }
                start()
            }
        } else {
            entranceAlpha = 1f
        }

        // 2. Slow, gentle continuous breathing animation (2400ms per phase)
        pulseAnimator = ValueAnimator.ofFloat(0.25f, 0.90f).apply {
            duration = 2400L
            repeatCount = ValueAnimator.INFINITE
            repeatMode = ValueAnimator.REVERSE
            interpolator = PULSE_INTERPOLATOR
            addUpdateListener { anim ->
                pulseAlpha = (anim.animatedValue as Float)
                invalidate()
            }
            start()
        }
    }

    fun stopAnimation() {
        entranceAnimator?.cancel()
        entranceAnimator = null
        pulseAnimator?.cancel()
        pulseAnimator = null
    }

    /** Permanently stops animations and releases decoded bitmap memory on Activity destroy. */
    fun release() {
        released = true
        stopAnimation()
        val bmp = logoBitmap
        if (bmp != null) {
            try {
                if (!bmp.isRecycled) {
                    bmp.recycle()
                }
            } catch (_: Throwable) {
            }
            logoBitmap = null
        }
    }

    private fun updateAnimationState() {
        if (!released && isAttachedToWindow && windowVisible && isShown) {
            if (pulseAnimator == null || pulseAnimator?.isRunning != true) {
                startAnimation()
            }
        } else {
            stopAnimation()
        }
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        windowVisible = (windowVisibility == VISIBLE)
        updateAnimationState()
    }

    override fun onDetachedFromWindow() {
        super.onDetachedFromWindow()
        stopAnimation()
    }

    override fun onVisibilityChanged(changedView: View, visibility: Int) {
        super.onVisibilityChanged(changedView, visibility)
        updateAnimationState()
    }

    override fun onWindowVisibilityChanged(visibility: Int) {
        super.onWindowVisibilityChanged(visibility)
        windowVisible = (visibility == VISIBLE)
        updateAnimationState()
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val totalWidth = logoSizePx + paddingLeft + paddingRight
        val totalHeight = logoSizePx + paddingTop + paddingBottom
        setMeasuredDimension(
            resolveSize(Math.ceil(totalWidth.toDouble()).toInt(), widthMeasureSpec),
            resolveSize(Math.ceil(totalHeight.toDouble()).toInt(), heightMeasureSpec),
        )
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val centerX = width / 2f
        val centerY = height / 2f
        val currentAlpha = (entranceAlpha * pulseAlpha).coerceIn(0f, 1f)
        val alphaByte = Math.round(255f * currentAlpha)

        val bmp = logoBitmap
        if (bmp != null && !bmp.isRecycled) {
            val logoLeft = centerX - (logoSizePx / 2f)
            val logoTop = centerY - (logoSizePx / 2f)
            destRect.set(logoLeft, logoTop, logoLeft + logoSizePx, logoTop + logoSizePx)
            logoPaint.alpha = alphaByte
            canvas.drawBitmap(bmp, null, destRect, logoPaint)
            return
        }

        // Lightweight native fallback dots if splash_logo bitmap could not be decoded.
        val radius = 3.0f * density
        val spacing = 10.0f * density
        fallbackDotPaint.alpha = alphaByte
        canvas.drawCircle(centerX - spacing, centerY, radius, fallbackDotPaint)
        canvas.drawCircle(centerX, centerY, radius, fallbackDotPaint)
        canvas.drawCircle(centerX + spacing, centerY, radius, fallbackDotPaint)
    }

    companion object {
        private val ENTRANCE_INTERPOLATOR: PathInterpolator by lazy { PathInterpolator(0.2f, 0f, 0f, 1f) }
        private val PULSE_INTERPOLATOR: AccelerateDecelerateInterpolator by lazy { AccelerateDecelerateInterpolator() }
    }
}
