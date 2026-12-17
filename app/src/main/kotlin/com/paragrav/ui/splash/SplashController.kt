package com.paragrav.ui.splash

import android.app.Activity
import android.content.Context
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.animation.PathInterpolator
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.touch.TouchMotionHelper

/**
 * Owns the native splash overlay: displays [NativeSplashDotsView] while loading
 * and stock-themed native error/retry/log-export views on transient restarts or
 * fatal failures. Uses zero `WebView` instances so no extra Chromium renderer
 * RAM is ever allocated or leaked.
 */
class SplashController(
    private val context: Context,
    private val theme: ThemeManager?,
    private val root: FrameLayout?,
) {

    private val density: Float = context.resources.displayMetrics.density
    private val container: FrameLayout
    private val loadingView: NativeSplashDotsView
    private val overlayScroll: ScrollView
    private val titleView: TextView
    private val messageView: TextView
    private val buttonContainer: LinearLayout
    private val retryButton: Button
    private val copyLogsButton: Button
    private val saveLogsButton: Button

    private var retryListener: SplashRetryListener? = null
    private var dismissed: Boolean = false
    private var fatalShown: Boolean = false
    private var destroyed: Boolean = false
    private var mode: Int = MODE_LOADING
    private var lastTransientMsg: String? = null

    init {
        container = FrameLayout(context).apply {
            isClickable = true
            isFocusable = true
        }

        loadingView = NativeSplashDotsView(context)
        val loadingParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            Gravity.CENTER,
        )
        container.addView(loadingView, loadingParams)

        overlayScroll = ScrollView(context).apply {
            isFillViewport = true
            overScrollMode = View.OVER_SCROLL_IF_CONTENT_SCROLLS
            visibility = View.GONE
        }

        val overlayContent = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            val pad = dp(24)
            setPadding(pad, pad, pad, pad)
        }

        titleView = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER_HORIZONTAL
        }
        val titleParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            bottomMargin = dp(10)
        }
        overlayContent.addView(titleView, titleParams)

        messageView = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            gravity = Gravity.CENTER_HORIZONTAL
            setLineSpacing(0f, 1.25f)
            setTextIsSelectable(true)
        }
        val msgParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        )
        overlayContent.addView(messageView, msgParams)

        buttonContainer = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
        }
        val btnContainerParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(20)
        }

        retryButton = createActionButton("Retry").apply {
            minWidth = dp(148)
            setOnClickListener {
                val listener = retryListener
                if (listener != null) {
                    try {
                        listener.onRetry()
                    } catch (_: Exception) {
                    }
                }
            }
        }
        buttonContainer.addView(
            retryButton,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        val logBtnRow = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
        }
        val logRowParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(12)
        }

        copyLogsButton = createActionButton("Copy Logs").apply {
            setOnClickListener { LogExporter.copyToClipboard(this@SplashController.context) }
        }
        logBtnRow.addView(
            copyLogsButton,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        saveLogsButton = createActionButton("Save Logs").apply {
            setOnClickListener { LogExporter.saveAndShare(this@SplashController.context) }
        }
        val saveParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            leftMargin = dp(10)
        }
        logBtnRow.addView(saveLogsButton, saveParams)

        buttonContainer.addView(logBtnRow, logRowParams)
        overlayContent.addView(buttonContainer, btnContainerParams)

        overlayScroll.addView(
            overlayContent,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        container.addView(
            overlayScroll,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        applyThemeColors()
    }

    private fun createActionButton(label: String): Button = Button(context).apply {
        text = label
        isAllCaps = false
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
        typeface = Typeface.DEFAULT_BOLD
        isSingleLine = true
        val minTouchHeight = dp(48)
        minHeight = minTouchHeight
        minimumHeight = minTouchHeight
        minWidth = dp(48)
        minimumWidth = dp(48)
        setPadding(dp(20), dp(12), dp(20), dp(12))
        stateListAnimator = null
        TouchMotionHelper.attachTactilePress(this)
    }

    fun view(): View = container

    fun mode(): Int = mode

    fun isFatalShown(): Boolean = fatalShown

    fun setRetryListener(listener: SplashRetryListener?) {
        this.retryListener = listener
        if (mode == MODE_ERROR) {
            retryButton.visibility = if (listener != null) View.VISIBLE else View.GONE
        }
    }

    /** First render of the loading splash (before any show* call). */
    fun loadInitial() {
        if (destroyed) {
            return
        }
        mode = MODE_LOADING
        lastTransientMsg = null
        applyThemeColors()
        showLoadingViews()
    }

    /** Show the animated loading splash again (startup or post-restart ready). */
    fun showLoading() {
        if (destroyed) {
            return
        }
        val wasDismissed = dismissed
        setVisible()
        if (wasDismissed || mode != MODE_LOADING) {
            mode = MODE_LOADING
            lastTransientMsg = null
            applyThemeColors()
            showLoadingViews()
        }
    }

    /** Non-fatal status (auto-restart running): overlay without Retry/log buttons. */
    fun showTransient(message: String?) {
        if (destroyed || fatalShown) {
            return
        }
        if (!dismissed && mode == MODE_TRANSIENT && lastTransientMsg == message) {
            return
        }
        setVisible()
        mode = MODE_TRANSIENT
        lastTransientMsg = message
        applyThemeColors()
        showOverlayViews("Restarting Paragrav", message, false)
    }

    /** Fail-closed startup failure: readable message with Retry and log export actions. */
    fun showFatalError(message: String?) {
        if (destroyed || fatalShown) {
            return
        }
        fatalShown = true
        mode = MODE_ERROR
        lastTransientMsg = null
        setVisible()
        applyThemeColors()
        showOverlayViews("Paragrav failed to start", message, true)
    }

    /** Called when a fresh ready generation begins; errors can be shown again. */
    fun clearFatal() {
        fatalShown = false
        lastTransientMsg = null
    }

    fun setVisible() {
        if (destroyed) {
            return
        }
        dismissed = false
        SplashAnim31.markDismissed(container, false)
        container.animate().cancel()
        container.alpha = 1f
        if (container.visibility != View.VISIBLE) {
            container.visibility = View.VISIBLE
        }
        root?.bringChildToFront(container)
    }

    /** Idempotent; called by AndroidBridge.onUiReady() on the main thread. */
    fun dismiss() {
        if (dismissed || destroyed) {
            return
        }
        dismissed = true
        lastTransientMsg = null
        SplashAnim31.markDismissed(container, true)
        container.animate()
            .alpha(0f)
            .setDuration(DISMISS_DURATION_MS)
            .setInterpolator(PathInterpolator(0.2f, 0f, 0f, 1f))
            .withEndAction {
                if (!dismissed || destroyed) {
                    return@withEndAction
                }
                loadingView.stopAnimation()
                container.visibility = View.GONE
            }
            .start()
    }

    /** Re-render the splash colors after a theme/configuration change. */
    fun refresh() {
        if (destroyed) {
            return
        }
        applyThemeColors()
    }

    /** API 31+: cross-fade the system splash into this native overlay. */
    fun installExitAnimation(activity: Activity) {
        SplashExitInstaller.install(activity, container)
    }

    /** Releases native splash animators, decoded bitmap, and view references on Activity destroy. */
    fun destroy() {
        if (destroyed) {
            return
        }
        destroyed = true
        dismissed = true
        lastTransientMsg = null
        retryListener = null
        SplashAnim31.markDismissed(container, true)
        try {
            container.animate().cancel()
        } catch (_: Throwable) {
        }
        try {
            loadingView.release()
        } catch (_: Throwable) {
        }
        try {
            container.removeAllViews()
        } catch (_: Throwable) {
        }
        if (root != null) {
            try {
                root.removeView(container)
            } catch (_: Throwable) {
            }
        }
    }

    private fun showLoadingViews() {
        overlayScroll.visibility = View.GONE
        loadingView.visibility = View.VISIBLE
        loadingView.startAnimation()
    }

    private fun showOverlayViews(title: String?, message: String?, showActions: Boolean) {
        loadingView.stopAnimation()
        loadingView.visibility = View.GONE
        titleView.text = title ?: "Paragrav"
        messageView.text = message ?: "unknown error"
        if (showActions) {
            buttonContainer.visibility = View.VISIBLE
            retryButton.visibility = if (retryListener != null) View.VISIBLE else View.GONE
        } else {
            buttonContainer.visibility = View.GONE
        }
        overlayScroll.visibility = View.VISIBLE
        overlayScroll.scrollTo(0, 0)
    }

    private fun applyThemeColors() {
        val dark = isDark()
        val bg = if (dark) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT
        val fg = if (dark) FG_DARK else FG_LIGHT
        val fgMuted = if (dark) FG_MUTED_DARK else FG_MUTED_LIGHT
        val primaryBg = if (dark) PRIMARY_DARK else PRIMARY_LIGHT
        val primaryFg = if (dark) ON_PRIMARY_DARK else ON_PRIMARY_LIGHT
        val outlineStroke = if (dark) BORDER_DARK else BORDER_LIGHT

        container.setBackgroundColor(bg)
        loadingView.setDark(dark)
        titleView.setTextColor(fg)
        messageView.setTextColor(fgMuted)

        val radius = dp(24).toFloat()
        retryButton.background = GradientDrawable().apply {
            setColor(primaryBg)
            cornerRadius = radius
        }
        retryButton.setTextColor(primaryFg)

        applyOutlinedButton(copyLogsButton, fg, outlineStroke, radius)
        applyOutlinedButton(saveLogsButton, fg, outlineStroke, radius)
    }

    private fun applyOutlinedButton(
        button: Button,
        textColor: Int,
        strokeColor: Int,
        radiusPx: Float,
    ) {
        button.background = GradientDrawable().apply {
            setColor(Color.TRANSPARENT)
            setStroke(maxOf(1, dp(1)), strokeColor)
            cornerRadius = radiusPx
        }
        button.setTextColor(textColor)
    }

    private fun isDark(): Boolean = theme == null || theme.isDark()

    private fun dp(value: Int): Int = Math.round(value * density)

    companion object {
        const val MODE_LOADING = 0
        const val MODE_TRANSIENT = 1
        const val MODE_ERROR = 2

        internal const val DISMISS_DURATION_MS = 280L

        private const val FG_DARK = 0xFFE3E3E3.toInt()
        private const val FG_LIGHT = 0xFF000000.toInt()
        private const val FG_MUTED_DARK = 0xFF9AA0A6.toInt()
        private const val FG_MUTED_LIGHT = 0xFF706E6C.toInt()
        private const val PRIMARY_DARK = 0xFF8AB4F8.toInt()
        private const val ON_PRIMARY_DARK = 0xFF062E6F.toInt()
        private const val PRIMARY_LIGHT = 0xFF3185FF.toInt()
        private const val ON_PRIMARY_LIGHT = 0xFFFFFFFF.toInt()
        private const val BORDER_DARK = 0xFF3C4043.toInt()
        private const val BORDER_LIGHT = 0xFFDAD7D3.toInt()
    }
}
