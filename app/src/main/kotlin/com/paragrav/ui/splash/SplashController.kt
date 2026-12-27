package com.paragrav.ui.splash

import android.app.Activity
import android.content.Context
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.accessibility.AccessibilityEvent
import android.view.animation.PathInterpolator
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.Api28Views
import com.paragrav.ui.NativeCopy
import com.paragrav.ui.startup.SplashErrorCopy
import com.paragrav.ui.startup.StartupProgress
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
    private val loadingColumn: LinearLayout
    private val loadingView: NativeSplashDotsView
    private val preparingView: TextView
    private val phaseView: TextView
    private val progressBar: ProgressBar
    private val longerView: TextView

    // Lazily inflated ONLY if a transient restart or fatal error actually occurs,
    // keeping cold-start view inflation minimal on normal launches.
    private var overlayScroll: ScrollView? = null
    private var overlayContent: LinearLayout? = null
    private var titleView: TextView? = null
    private var messageView: TextView? = null
    private var nextStepView: TextView? = null
    private var detailsToggle: Button? = null
    private var detailsView: TextView? = null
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
    private var lastTechnicalDetail: String? = null
    private var detailsExpanded: Boolean = false
    private var appliedBaseDark: Boolean? = null
    private var appliedBaseBg: Int? = null
    private var appliedOverlayDark: Boolean? = null
    private var lastAnnouncedPhase: String? = null

    init {
        container = FrameLayout(context).apply {
            isClickable = true
            isFocusable = true
        }

        loadingView = NativeSplashDotsView(context)
        preparingView = statusText(16f, bold = true)
        phaseView = statusText(14f, bold = false)
        longerView = statusText(14f, bold = false)
        progressBar = ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
            max = 100
            isIndeterminate = true
            visibility = View.GONE
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
        }

        loadingColumn = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            addView(
                loadingView,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )
            addView(preparingView, wrapCenter(top = 16))
            addView(phaseView, wrapCenter(top = 6))
            addView(
                progressBar,
                LinearLayout.LayoutParams(dp(220), dp(8)).apply {
                    topMargin = dp(12)
                    gravity = Gravity.CENTER_HORIZONTAL
                },
            )
            addView(longerView, wrapCenter(top = 10))
        }
        container.addView(
            loadingColumn,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.CENTER,
            ),
        )

        applyThemeColors()
        applyLoadingLayout()
        hidePreparationCopy()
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

        val overlay = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
        }

        val title = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 20f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER_HORIZONTAL
            Api28Views.setHeading(this)
        }
        overlay.addView(title, matchWrap(bottom = 10))

        val message = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            gravity = Gravity.CENTER_HORIZONTAL
            setLineSpacing(0f, 1.25f)
        }
        overlay.addView(message, matchWrap(bottom = 8))

        val nextStep = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            gravity = Gravity.CENTER_HORIZONTAL
            setLineSpacing(0f, 1.25f)
        }
        overlay.addView(nextStep, matchWrap(bottom = 8))

        val detailsBtn = createActionButton("", primary = false).apply {
            visibility = View.GONE
            setOnClickListener { toggleDetails() }
        }
        overlay.addView(detailsBtn, matchWrap(bottom = 8))

        val details = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            gravity = Gravity.START
            setLineSpacing(0f, 1.2f)
            setTextIsSelectable(true)
            visibility = View.GONE
        }
        overlay.addView(details, matchWrap(bottom = 8))

        val btnContainer = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
        }
        val btnContainerParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(12)
        }

        val retry = createActionButton("", primary = true).apply {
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
        btnContainer.addView(retry, matchWrap(bottom = 10))

        val switchBack = createActionButton("", primary = false).apply {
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
        btnContainer.addView(switchBack, matchWrap(bottom = 10))

        val copyLogs = createActionButton("", primary = false).apply {
            setOnClickListener { LogExporter.copyToClipboard(this@SplashController.context) }
        }
        btnContainer.addView(copyLogs, matchWrap(bottom = 10))

        val saveLogs = createActionButton("", primary = false).apply {
            setOnClickListener { LogExporter.saveAndShare(this@SplashController.context) }
        }
        btnContainer.addView(saveLogs, matchWrap(bottom = 0))

        overlay.addView(btnContainer, btnContainerParams)

        scroll.addView(
            overlay,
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
        overlayContent = overlay
        titleView = title
        messageView = message
        nextStepView = nextStep
        detailsToggle = detailsBtn
        detailsView = details
        buttonContainer = btnContainer
        retryButton = retry
        switchEngineButton = switchBack
        copyLogsButton = copyLogs
        saveLogsButton = saveLogs
        appliedOverlayDark = null
        bindActionCopy()
        applyOverlayLayout()
    }

    private fun createActionButton(label: String, primary: Boolean): Button = Button(context).apply {
        text = label
        isAllCaps = false
        isSingleLine = false
        maxLines = 3
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
        typeface = Typeface.DEFAULT_BOLD
        val minTouchHeight = dp(48)
        minHeight = minTouchHeight
        minimumHeight = minTouchHeight
        minWidth = dp(48)
        minimumWidth = dp(48)
        setPadding(dp(20), dp(12), dp(20), dp(12))
        stateListAnimator = null
        gravity = Gravity.CENTER
        TouchMotionHelper.attachTactilePress(this)
        if (!primary) {
            setBackgroundColor(Color.TRANSPARENT)
        }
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
        applyLoadingLayout()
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
            applyLoadingLayout()
            showLoadingViews()
        }
    }

    /**
     * Updates preparation status under the logo. Copy stays hidden for the first
     * few seconds so a fast launch still looks like the original splash.
     */
    fun updatePreparation(
        snapshot: StartupProgress.Snapshot?,
        showPreparing: Boolean,
        showLonger: Boolean,
    ) {
        if (destroyed || fatalShown || mode == MODE_ERROR) {
            return
        }
        if (mode != MODE_LOADING && mode != MODE_TRANSIENT) {
            return
        }
        if (!showPreparing) {
            hidePreparationCopy()
            return
        }
        val lang = NativeCopy.languageOf(context)
        preparingView.visibility = View.VISIBLE
        preparingView.text = NativeCopy.text(context, "splash_preparing")
        preparingView.contentDescription = NativeCopy.text(context, "splash_preparing_a11y")
        val phase = snapshot?.phase ?: StartupProgress.Phase.IDLE
        val phaseLabel = SplashErrorCopy.phaseLabel(lang, phase)
        phaseView.visibility = View.VISIBLE
        phaseView.text = if (snapshot != null && snapshot.percent in 0..100 &&
            phase != StartupProgress.Phase.IDLE
        ) {
            "$phaseLabel · ${snapshot.percent}%"
        } else {
            phaseLabel
        }
        progressBar.visibility = View.VISIBLE
        progressBar.contentDescription = NativeCopy.text(context, "splash_progress_a11y")
        if (snapshot != null && snapshot.percent in 0..100 && phase != StartupProgress.Phase.IDLE) {
            progressBar.isIndeterminate = false
            progressBar.progress = snapshot.percent
        } else {
            progressBar.isIndeterminate = true
        }
        if (showLonger) {
            longerView.visibility = View.VISIBLE
            longerView.text = NativeCopy.text(context, "splash_longer")
        } else {
            longerView.visibility = View.GONE
        }
        announcePhase(phaseView.text?.toString())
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
        lastTechnicalDetail = message
        applyThemeColors()
        showOverlayViews(
            title = NativeCopy.text(context, "splash_restarting_title"),
            message = NativeCopy.text(context, "splash_restarting_body"),
            nextStep = null,
            technical = message,
            showActions = false,
        )
    }

    /** Fail-closed startup failure: plain language, next step, expandable details. */
    fun showFatalError(message: String?) {
        if (destroyed || fatalShown) {
            return
        }
        fatalShown = true
        mode = MODE_ERROR
        lastTransientMsg = null
        lastTechnicalDetail = message
        detailsExpanded = false
        setVisible()
        ensureOverlayViews()
        applyThemeColors()
        val presented = SplashErrorCopy.present(NativeCopy.languageOf(context), message)
        showOverlayViews(
            title = presented.title,
            message = presented.body,
            nextStep = presented.nextStep,
            technical = presented.technicalDetail,
            showActions = true,
        )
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
        applyLoadingLayout()
        applyOverlayLayout()
        bindActionCopy()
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
        overlayContent = null
        titleView = null
        messageView = null
        nextStepView = null
        detailsToggle = null
        detailsView = null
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
        loadingColumn.visibility = View.VISIBLE
        loadingView.visibility = View.VISIBLE
        loadingView.startAnimation()
    }

    private fun hidePreparationCopy() {
        preparingView.visibility = View.GONE
        phaseView.visibility = View.GONE
        progressBar.visibility = View.GONE
        longerView.visibility = View.GONE
    }

    private fun showOverlayViews(
        title: String?,
        message: String?,
        nextStep: String?,
        technical: String?,
        showActions: Boolean,
    ) {
        ensureOverlayViews()
        loadingView.stopAnimation()
        loadingColumn.visibility = View.GONE
        titleView?.text = title ?: NativeCopy.text(context, "splash_failed_title")
        titleView?.contentDescription = titleView?.text
        messageView?.text = message ?: NativeCopy.text(context, "splash_failed_body")
        if (nextStep.isNullOrEmpty()) {
            nextStepView?.visibility = View.GONE
        } else {
            nextStepView?.visibility = View.VISIBLE
            nextStepView?.text = nextStep
        }
        lastTechnicalDetail = technical
        bindDetails()
        if (showActions) {
            buttonContainer?.visibility = View.VISIBLE
            retryButton?.visibility = if (retryListener != null) View.VISIBLE else View.GONE
            val openCodeActive = try {
                OpenCodePrefs.getActiveEngine(context) == OpenCodePrefs.ENGINE_OPENCODE
            } catch (_: Throwable) {
                false
            }
            switchEngineButton?.visibility = if (openCodeActive && retryListener != null) View.VISIBLE else View.GONE
            copyLogsButton?.visibility = View.VISIBLE
            saveLogsButton?.visibility = View.VISIBLE
        } else {
            buttonContainer?.visibility = View.GONE
        }
        overlayScroll?.visibility = View.VISIBLE
        overlayScroll?.scrollTo(0, 0)
        applyOverlayLayout()
        bindActionCopy()
    }

    private fun bindDetails() {
        val technical = lastTechnicalDetail?.trim().orEmpty()
        val toggle = detailsToggle
        val details = detailsView
        if (toggle == null || details == null) {
            return
        }
        if (technical.isEmpty() || mode != MODE_ERROR) {
            toggle.visibility = View.GONE
            details.visibility = View.GONE
            return
        }
        toggle.visibility = View.VISIBLE
        details.text = technical
        if (detailsExpanded) {
            details.visibility = View.VISIBLE
            toggle.text = NativeCopy.text(context, "splash_details_hide")
            toggle.contentDescription = NativeCopy.text(context, "splash_details_hide_a11y")
        } else {
            details.visibility = View.GONE
            toggle.text = NativeCopy.text(context, "splash_details_show")
            toggle.contentDescription = NativeCopy.text(context, "splash_details_show_a11y")
        }
    }

    private fun toggleDetails() {
        detailsExpanded = !detailsExpanded
        bindDetails()
        detailsToggle?.sendAccessibilityEvent(AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED)
    }

    private fun bindActionCopy() {
        retryButton?.text = NativeCopy.text(context, "splash_retry")
        retryButton?.contentDescription = NativeCopy.text(context, "splash_retry_a11y")
        switchEngineButton?.text = NativeCopy.text(context, "splash_switch_engine")
        switchEngineButton?.contentDescription = NativeCopy.text(context, "splash_switch_engine_a11y")
        copyLogsButton?.text = NativeCopy.text(context, "splash_copy_logs")
        copyLogsButton?.contentDescription = NativeCopy.text(context, "splash_copy_logs_a11y")
        saveLogsButton?.text = NativeCopy.text(context, "splash_save_logs")
        saveLogsButton?.contentDescription = NativeCopy.text(context, "splash_save_logs_a11y")
        bindDetails()
    }

    private fun applyLoadingLayout() {
        val landscape = context.resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        val pad = dp(if (landscape) 12 else 24)
        loadingColumn.setPadding(pad, pad, pad, pad)
        val width = dp(if (landscape) 280 else 220)
        val params = progressBar.layoutParams
        if (params != null) {
            params.width = width
            progressBar.layoutParams = params
        }
    }

    private fun applyOverlayLayout() {
        val overlay = overlayContent ?: return
        val landscape = context.resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        val fontScale = context.resources.configuration.fontScale
        val padH = dp(if (landscape) 20 else 24)
        val padV = dp(if (landscape) 12 else 24)
        overlay.setPadding(padH, padV, padH, padV)
        overlay.gravity = if (landscape || fontScale >= 1.3f) {
            Gravity.CENTER_HORIZONTAL or Gravity.TOP
        } else {
            Gravity.CENTER
        }
        retryButton?.maxLines = 3
        switchEngineButton?.maxLines = 3
        copyLogsButton?.maxLines = 3
        saveLogsButton?.maxLines = 3
        detailsToggle?.maxLines = 3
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
        val fg = if (dark) FG_DARK else FG_LIGHT
        val fgMuted = if (dark) FG_MUTED_DARK else FG_MUTED_LIGHT
        preparingView.setTextColor(fg)
        phaseView.setTextColor(fgMuted)
        longerView.setTextColor(fgMuted)

        if (overlayScroll == null || appliedOverlayDark == dark) {
            appliedOverlayDark = dark
            titleView?.setTextColor(fg)
            messageView?.setTextColor(fg)
            nextStepView?.setTextColor(fgMuted)
            detailsView?.setTextColor(fgMuted)
            paintButtons(dark)
            return
        }
        appliedOverlayDark = dark
        titleView?.setTextColor(fg)
        messageView?.setTextColor(fg)
        nextStepView?.setTextColor(fgMuted)
        detailsView?.setTextColor(fgMuted)
        paintButtons(dark)
    }

    private fun paintButtons(dark: Boolean) {
        val fg = if (dark) FG_DARK else FG_LIGHT
        val primaryBg = if (dark) PRIMARY_DARK else PRIMARY_LIGHT
        val primaryFg = if (dark) ON_PRIMARY_DARK else ON_PRIMARY_LIGHT
        val outlineStroke = if (dark) BORDER_DARK else BORDER_LIGHT
        val radius = dp(24).toFloat()
        retryButton?.let { btn ->
            btn.background = GradientDrawable().apply {
                setColor(primaryBg)
                cornerRadius = radius
            }
            btn.setTextColor(primaryFg)
        }
        switchEngineButton?.let { applyOutlinedButton(it, primaryBg, primaryBg, radius) }
        detailsToggle?.let { applyOutlinedButton(it, fg, outlineStroke, radius) }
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

    private fun announcePhase(label: String?) {
        if (label.isNullOrEmpty() || label == lastAnnouncedPhase) {
            return
        }
        lastAnnouncedPhase = label
        try {
            phaseView.announceForAccessibility(label)
        } catch (_: Throwable) {
        }
    }

    private fun statusText(sizeSp: Float, bold: Boolean): TextView = TextView(context).apply {
        setTextSize(TypedValue.COMPLEX_UNIT_SP, sizeSp)
        gravity = Gravity.CENTER_HORIZONTAL
        if (bold) {
            typeface = Typeface.DEFAULT_BOLD
        }
        visibility = View.GONE
        if (Build.VERSION.SDK_INT >= 19) {
            accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        }
    }

    private fun wrapCenter(top: Int): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            topMargin = dp(top)
            gravity = Gravity.CENTER_HORIZONTAL
        }

    private fun matchWrap(bottom: Int): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            bottomMargin = dp(bottom)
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
        private const val FG_MUTED_DARK = 0xFFBDC1C6.toInt()
        private const val FG_MUTED_LIGHT = 0xFF3C4043.toInt()
        private const val PRIMARY_DARK = 0xFF8AB4F8.toInt()
        private const val ON_PRIMARY_DARK = 0xFF062E6F.toInt()
        private const val PRIMARY_LIGHT = 0xFF1A73E8.toInt()
        private const val ON_PRIMARY_LIGHT = 0xFFFFFFFF.toInt()
        private const val BORDER_DARK = 0xFF3C4043.toInt()
        private const val BORDER_LIGHT = 0xFFDAD7D3.toInt()
    }
}
