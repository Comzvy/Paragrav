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
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.theme.AmbientThemePrefs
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

    // Lazily inflated ONLY if a transient restart or fatal error actually occurs,
    // keeping cold-start view inflation minimal on normal launches.
    private var overlayScroll: ScrollView? = null
    private var titleView: TextView? = null
    private var messageView: TextView? = null
    private var buttonContainer: LinearLayout? = null
    private var retryButton: Button? = null
    private var switchEngineButton: Button? = null
    private var copyLogsButton: Button? = null
    private var saveLogsButton: Button? = null

    private var retryListener: SplashRetryListener? = null
    private var dismissed: Boolean = false
    private var fatalShown: Boolean = false
    private var destroyed: Boolean = false
    private var mode: Int = MODE_LOADING
    private var lastTransientMsg: String? = null
    private var appliedBaseDark: Boolean? = null
    private var appliedBaseBg: Int? = null
    private var appliedOverlayDark: Boolean? = null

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

        applyThemeColors()
    }

    private fun ensureOverlayViews() {
        if (overlayScroll != null) {
            return
        }
        val scroll = ScrollView(context).apply {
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

        val title = TextView(context).apply {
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
        overlayContent.addView(title, titleParams)

        val message = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            gravity = Gravity.CENTER_HORIZONTAL
            setLineSpacing(0f, 1.25f)
            setTextIsSelectable(true)
        }
        val msgParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        )
        overlayContent.addView(message, msgParams)

        val btnContainer = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
        }
        val btnContainerParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(20)
        }

        val retry = createActionButton("Retry").apply {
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
        btnContainer.addView(
            retry,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        val switchBack = createActionButton("Switch to Antigravity").apply {
            visibility = View.GONE
            setOnClickListener {
                try {
                    OpenCodePrefs.setActiveEngine(this@SplashController.context, OpenCodePrefs.ENGINE_ANTIGRAVITY)
                } catch (_: Throwable) {
                }
                val listener = retryListener
                if (listener != null) {
                    try {
                        listener.onRetry()
                    } catch (_: Exception) {
                    }
                }
            }
        }
        btnContainer.addView(
            switchBack,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                topMargin = dp(10)
            },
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

        val copyLogs = createActionButton("Copy Logs").apply {
            setOnClickListener { LogExporter.copyToClipboard(this@SplashController.context) }
        }
        logBtnRow.addView(
            copyLogs,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        val saveLogs = createActionButton("Save Logs").apply {
            setOnClickListener { LogExporter.saveAndShare(this@SplashController.context) }
        }
        val saveParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            leftMargin = dp(10)
        }
        logBtnRow.addView(saveLogs, saveParams)

        btnContainer.addView(logBtnRow, logRowParams)
        overlayContent.addView(btnContainer, btnContainerParams)

        scroll.addView(
            overlayContent,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        container.addView(
            scroll,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        overlayScroll = scroll
        titleView = title
        messageView = message
        buttonContainer = btnContainer
        retryButton = retry
        switchEngineButton = switchBack
        copyLogsButton = copyLogs
        saveLogsButton = saveLogs
        appliedOverlayDark = null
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
            retryButton?.visibility = if (listener != null) View.VISIBLE else View.GONE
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
        ensureOverlayViews()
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
        ensureOverlayViews()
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
        container.isClickable = true
        container.isFocusable = true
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
        // Release touch interception immediately on frame 0 of the fade so the UI is
        // instantly interactive like native Gemini without waiting for fade completion.
        container.isClickable = false
        container.isFocusable = false
        container.animate().cancel()
        container.animate()
            .alpha(0f)
            .setDuration(DISMISS_DURATION_MS)
            .setInterpolator(DISMISS_INTERPOLATOR)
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
        overlayScroll = null
        titleView = null
        messageView = null
        buttonContainer = null
        retryButton = null
        switchEngineButton = null
        copyLogsButton = null
        saveLogsButton = null
        if (root != null) {
            try {
                root.removeView(container)
            } catch (_: Throwable) {
            }
        }
    }

    private fun showLoadingViews() {
        overlayScroll?.visibility = View.GONE
        loadingView.visibility = View.VISIBLE
        loadingView.startAnimation()
    }

    private fun showOverlayViews(title: String?, message: String?, showActions: Boolean) {
        ensureOverlayViews()
        loadingView.stopAnimation()
        loadingView.visibility = View.GONE
        titleView?.text = title ?: "Paragrav"
        messageView?.text = message ?: "unknown error"
        if (showActions) {
            buttonContainer?.visibility = View.VISIBLE
            retryButton?.visibility = if (retryListener != null) View.VISIBLE else View.GONE
            val openCodeActive = try {
                OpenCodePrefs.getActiveEngine(context) == OpenCodePrefs.ENGINE_OPENCODE
            } catch (_: Throwable) {
                false
            }
            switchEngineButton?.visibility = if (openCodeActive && retryListener != null) View.VISIBLE else View.GONE
        } else {
            buttonContainer?.visibility = View.GONE
        }
        overlayScroll?.visibility = View.VISIBLE
        overlayScroll?.scrollTo(0, 0)
    }

    private fun applyThemeColors() {
        val ambient = AmbientThemePrefs.load(context)
        val dark = if (ambient.enabled) ambient.isDarkSurface else isDark()
        val bg = if (ambient.enabled) {
            ambient.surfaceColor()
        } else if (dark) {
            ThemeColors.COLOR_DARK
        } else {
            ThemeColors.COLOR_LIGHT
        }
        if (appliedBaseDark != dark || appliedBaseBg != bg) {
            appliedBaseDark = dark
            appliedBaseBg = bg
            container.setBackgroundColor(bg)
            loadingView.setDark(dark)
        }
        if (overlayScroll == null || appliedOverlayDark == dark) {
            return
        }
        appliedOverlayDark = dark
        val fg = if (dark) FG_DARK else FG_LIGHT
        val fgMuted = if (dark) FG_MUTED_DARK else FG_MUTED_LIGHT
        val primaryBg = if (dark) PRIMARY_DARK else PRIMARY_LIGHT
        val primaryFg = if (dark) ON_PRIMARY_DARK else ON_PRIMARY_LIGHT
        val outlineStroke = if (dark) BORDER_DARK else BORDER_LIGHT

        titleView?.setTextColor(fg)
        messageView?.setTextColor(fgMuted)

        val radius = dp(24).toFloat()
        retryButton?.let { btn ->
            btn.background = GradientDrawable().apply {
                setColor(primaryBg)
                cornerRadius = radius
            }
            btn.setTextColor(primaryFg)
        }

        switchEngineButton?.let { applyOutlinedButton(it, primaryBg, primaryBg, radius) }
        copyLogsButton?.let { applyOutlinedButton(it, fg, outlineStroke, radius) }
        saveLogsButton?.let { applyOutlinedButton(it, fg, outlineStroke, radius) }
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

        internal const val DISMISS_DURATION_MS = 140L

        private val DISMISS_INTERPOLATOR: PathInterpolator by lazy { PathInterpolator(0.2f, 0f, 0f, 1f) }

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
