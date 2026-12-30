package com.paragrav.ui.sheets

import android.annotation.TargetApi
import android.app.Activity
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.InsetDrawable
import android.graphics.drawable.RippleDrawable
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.text.InputType
import android.text.TextUtils
import android.text.method.PasswordTransformationMethod
import android.util.TypedValue
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.VelocityTracker
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewGroup
import android.view.ViewTreeObserver
import android.view.WindowInsets
import android.view.animation.PathInterpolator
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Switch
import android.widget.TextView
import com.paragrav.ui.Api28Views
import com.paragrav.ui.touch.TouchHapticsPrefs
import com.paragrav.ui.touch.TouchMotionHelper
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt

/**
 * Minimal lifecycle handle implemented by [NativeBottomSheet] so
 * [NativeSheetRouter] and pure-JVM tests can manage active sheets cleanly.
 */
interface NativeSheetHandle {
    fun isShowing(): Boolean
    fun dismiss(animated: Boolean = true)
    fun addOnDismissListener(listener: () -> Unit)
    fun setOnDismissListener(listener: (() -> Unit)?)
    fun applyTheme(newPalette: NativeSheetPalette) {}
}

/**
 * Pure Android Framework (zero AndroidX/Material/Compose) 60/120Hz modal bottom
 * sheet with:
 * - Grab handle pill + header + scrollable body + optional sticky footer
 * - True 1:1 finger-tracking vertical drag-to-dismiss using screen `rawY`
 *   powered by [TouchMotionHelper] and [TouchHapticsPrefs]
 * - GPU-backed hardware-layer entrance/exit animations with
 *   `PathInterpolator(0.22f, 1f, 0.36f, 1f)`
 * - Dimmed scrim fade + outside-tap & Back-key dismissal
 * - Safe navigation-bar, display-cutout, and IME inset padding (API 24–34 safe,
 *   zero double-padding regardless of host container)
 * - Cohesive reusable view builders (cards, tactile pill buttons, badges,
 *   switches, inputs, tabs, progress bars, dividers, status banners).
 */
open class NativeBottomSheet(
    val activity: Activity,
    initialPalette: NativeSheetPalette,
) : NativeSheetHandle {

    enum class BadgeTone {
        NEUTRAL,
        ACCENT,
        SUCCESS,
        WARNING,
        DANGER,
    }

    enum class ButtonStyle {
        PRIMARY,
        SECONDARY,
        DANGER,
    }

    data class SheetInsets(
        val left: Int,
        val top: Int,
        val right: Int,
        val bottom: Int,
    )

    val context: Context = activity
    val density: Float = activity.resources.displayMetrics.density
    var palette: NativeSheetPalette = initialPalette
        private set

    private val mainHandler: Handler = Handler(Looper.getMainLooper())
    private val touchSlop: Float = try {
        ViewConfiguration.get(activity).scaledTouchSlop.toFloat()
    } catch (_: Throwable) {
        24f * density
    }
    private val maxFlingVelocity: Float = try {
        ViewConfiguration.get(activity).scaledMaximumFlingVelocity.toFloat()
    } catch (_: Throwable) {
        8000f * density
    }

    private val overlayRoot: SheetOverlayLayout
    private val scrimView: View
    private val sheetCard: SheetCardLayout
    private val handleContainer: FrameLayout
    private val handlePill: View
    private val headerContainer: LinearLayout
    private val headerTitleView: TextView
    private val headerSubtitleView: TextView
    private val headerTrailingSlot: FrameLayout
    private val headerCloseButton: TextView
    private val headerDivider: View
    val bodyScrollView: ScrollView
    val bodyContainer: LinearLayout
    private val footerDivider: View
    val footerContainer: LinearLayout

    private var hostParent: ViewGroup? = null
    private var showing: Boolean = false
    private var dismissing: Boolean = false
    private var dismissed: Boolean = false
    private val dismissListeners = ArrayList<() -> Unit>(2)
    private var onThemeChangedListener: ((NativeSheetPalette) -> Unit)? = null

    private var lastAppliedInsets = SheetInsets(0, 0, 0, 0)
    private var baseSheetBottomPadPx: Int = dp(12)

    init {
        overlayRoot = SheetOverlayLayout(activity).apply {
            isClickable = true
            isFocusable = true
            isFocusableInTouchMode = true
            clipChildren = false
            clipToPadding = false
        }

        scrimView = View(activity).apply {
            alpha = 0f
            isClickable = true
            setOnClickListener { dismiss(animated = true) }
        }
        overlayRoot.addView(
            scrimView,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )

        val screenWidthPx = activity.resources.displayMetrics.widthPixels
        val maxWidthPx = computeMaxSheetWidthPx(screenWidthPx, density)

        sheetCard = SheetCardLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            isClickable = true
            isFocusable = true
            clipToOutline = true
            elevation = dpF(16f)
        }

        // Grab handle bar
        handleContainer = FrameLayout(activity).apply {
            setPadding(0, dp(10), 0, dp(6))
            contentDescription = "Drag down to dismiss"
        }
        handlePill = View(activity)
        handleContainer.addView(
            handlePill,
            FrameLayout.LayoutParams(dp(40), dp(4), Gravity.CENTER),
        )
        sheetCard.addView(
            handleContainer,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        // Header bar (title + subtitle + optional trailing slot + close button)
        headerContainer = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(20), dp(4), dp(14), dp(12))
        }

        val titleCol = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
        }
        headerTitleView = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 18f)
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 2
            ellipsize = TextUtils.TruncateAt.END
            Api28Views.setHeading(this)
        }
        headerSubtitleView = TextView(activity).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setLineSpacing(0f, 1.2f)
            visibility = View.GONE
        }
        titleCol.addView(
            headerTitleView,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        titleCol.addView(
            headerSubtitleView,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(2) },
        )
        headerContainer.addView(
            titleCol,
            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f),
        )

        headerTrailingSlot = FrameLayout(activity).apply {
            visibility = View.GONE
        }
        headerContainer.addView(
            headerTrailingSlot,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                marginStart = dp(8)
                marginEnd = dp(4)
            },
        )

        headerCloseButton = TextView(activity).apply {
            text = "\u2715"
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = Typeface.DEFAULT_BOLD
            contentDescription = "Close"
            val touchSize = dp(48)
            minWidth = touchSize
            minHeight = touchSize
            minimumWidth = touchSize
            minimumHeight = touchSize
            setOnClickListener { dismiss(animated = true) }
            TouchMotionHelper.attachTactilePress(this, pressedScale = 0.90f, haptic = true)
        }
        headerContainer.addView(
            headerCloseButton,
            LinearLayout.LayoutParams(dp(48), dp(48)).apply {
                marginStart = dp(2)
            },
        )
        sheetCard.addView(
            headerContainer,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        headerDivider = View(activity)
        sheetCard.addView(
            headerDivider,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, max(1, dp(1))),
        )

        // Scrollable body
        bodyScrollView = ScrollView(activity).apply {
            isFillViewport = false
            isVerticalScrollBarEnabled = true
            overScrollMode = View.OVER_SCROLL_IF_CONTENT_SCROLLS
            clipToPadding = false
        }
        bodyContainer = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(14), dp(18), dp(16))
        }
        bodyScrollView.addView(
            bodyContainer,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        sheetCard.addView(
            bodyScrollView,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                0,
                1f,
            ),
        )

        // Sticky footer (hidden until views are added)
        footerDivider = View(activity).apply {
            visibility = View.GONE
        }
        sheetCard.addView(
            footerDivider,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, max(1, dp(1))),
        )
        footerContainer = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(12), dp(18), dp(10))
            visibility = View.GONE
        }
        sheetCard.addView(
            footerContainer,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        val cardLp = FrameLayout.LayoutParams(
            maxWidthPx,
            ViewGroup.LayoutParams.WRAP_CONTENT,
            Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL,
        )
        overlayRoot.addView(sheetCard, cardLp)

        applyPaletteToChrome(palette)
        installInsetHandling()
    }

    /** Configures the sheet's title, optional subtitle, and optional header trailing view. */
    fun setHeader(title: String, subtitle: String? = null, trailingView: View? = null) {
        headerTitleView.text = title
        if (!subtitle.isNullOrBlank()) {
            headerSubtitleView.text = subtitle
            headerSubtitleView.visibility = View.VISIBLE
        } else {
            headerSubtitleView.text = ""
            headerSubtitleView.visibility = View.GONE
        }
        headerTrailingSlot.removeAllViews()
        if (trailingView != null) {
            headerTrailingSlot.addView(trailingView)
            headerTrailingSlot.visibility = View.VISIBLE
        } else {
            headerTrailingSlot.visibility = View.GONE
        }
    }

    fun clearBody() {
        bodyContainer.removeAllViews()
    }

    fun addBodyView(view: View, lp: LinearLayout.LayoutParams? = null) {
        if (lp != null) {
            bodyContainer.addView(view, lp)
        } else {
            bodyContainer.addView(
                view,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )
        }
    }

    fun setBodyContent(view: View) {
        clearBody()
        addBodyView(view)
    }

    fun clearFooter() {
        footerContainer.removeAllViews()
        footerDivider.visibility = View.GONE
        footerContainer.visibility = View.GONE
    }

    fun addFooterView(view: View, lp: LinearLayout.LayoutParams? = null) {
        if (lp != null) {
            footerContainer.addView(view, lp)
        } else {
            footerContainer.addView(
                view,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ),
            )
        }
        footerDivider.visibility = View.VISIBLE
        footerContainer.visibility = View.VISIBLE
    }

    fun setFooterViews(vararg views: View) {
        clearFooter()
        for (i in views.indices) {
            val lp = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply {
                if (i > 0) topMargin = dp(8)
            }
            addFooterView(views[i], lp)
        }
    }

    override fun addOnDismissListener(listener: () -> Unit) {
        if (dismissed) {
            try {
                listener()
            } catch (_: Throwable) {
            }
            return
        }
        dismissListeners.add(listener)
    }

    override fun setOnDismissListener(listener: (() -> Unit)?) {
        dismissListeners.clear()
        if (listener != null) {
            addOnDismissListener(listener)
        }
    }

    fun setOnThemeChangedListener(listener: ((NativeSheetPalette) -> Unit)?) {
        onThemeChangedListener = listener
    }

    override fun isShowing(): Boolean = showing && !dismissed

    fun isDismissed(): Boolean = dismissed

    /** Posts [action] on the Android UI thread if this sheet is still alive and Activity is valid. */
    fun postOnUi(action: () -> Unit) {
        if (dismissed || activity.isFinishing || activity.isDestroyed) return
        if (Looper.myLooper() === Looper.getMainLooper()) {
            if (!dismissed && !activity.isFinishing && !activity.isDestroyed) {
                action()
            }
        } else {
            mainHandler.post {
                if (!dismissed && !activity.isFinishing && !activity.isDestroyed) {
                    action()
                }
            }
        }
    }

    override fun applyTheme(newPalette: NativeSheetPalette) {
        palette = newPalette
        applyPaletteToChrome(newPalette)
        onThemeChangedListener?.invoke(newPalette)
    }

    private fun applyPaletteToChrome(p: NativeSheetPalette) {
        scrimView.setBackgroundColor(p.scrimColor)

        val topR = dpF(28f)
        sheetCard.background = GradientDrawable().apply {
            setColor(p.sheetBg)
            cornerRadii = floatArrayOf(topR, topR, topR, topR, 0f, 0f, 0f, 0f)
            setStroke(max(1, dp(1)), p.sheetBorder)
        }

        handlePill.background = GradientDrawable().apply {
            setColor(p.grabHandleColor)
            cornerRadius = dpF(99f)
        }

        headerTitleView.setTextColor(p.textPrimary)
        headerSubtitleView.setTextColor(p.textMuted)
        headerCloseButton.setTextColor(p.textSecondary)
        headerCloseButton.background = InsetDrawable(
            buildPillRipple(
                fillColor = p.secondaryButtonBg,
                strokeColor = Color.TRANSPARENT,
                strokeWidthPx = 0,
                radiusPx = dpF(99f),
                isDark = p.isDark,
            ),
            dp(6),
        )

        headerDivider.setBackgroundColor(p.dividerColor)
        footerDivider.setBackgroundColor(p.dividerColor)
    }

    /**
     * Attaches and animates this modal bottom sheet into [hostContainer] (or
     * `activity.findViewById(android.R.id.content)` when null).
     */
    fun show(hostContainer: ViewGroup? = null) {
        if (showing || dismissed || activity.isFinishing || activity.isDestroyed) {
            return
        }
        val targetHost: ViewGroup = hostContainer
            ?: activity.findViewById(android.R.id.content)
            ?: return

        // Pre-seed nav-bar clearance on frame 0 so there is zero layout pop before insets dispatch.
        val cachedBottomPx = (TouchMotionHelper.getLastSafeBottomCssPx() * density).roundToInt()
        val initialBottom = max(0, cachedBottomPx - targetHost.paddingBottom)
        applyInsetsToLayout(SheetInsets(0, 0, 0, initialBottom))

        hostParent = targetHost
        showing = true
        dismissing = false

        targetHost.addView(
            overlayRoot,
            ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )
        overlayRoot.bringToFront()
        overlayRoot.requestFocus()
        overlayRoot.requestApplyInsets()
        syncFromRootWindowInsets()

        val fallbackStartY = min(
            activity.resources.displayMetrics.heightPixels * 0.65f,
            dpF(480f),
        )
        scrimView.alpha = 0f
        sheetCard.alpha = 0.96f
        sheetCard.translationY = fallbackStartY

        var entered = false
        val startEntrance = {
            if (!entered && !dismissed && !dismissing) {
                entered = true
                val h = sheetCard.height.toFloat()
                val startY = if (h > 1f) h else fallbackStartY
                sheetCard.translationY = startY
                enableHardwareLayer(sheetCard)
                scrimView.animate().cancel()
                sheetCard.animate().cancel()
                scrimView.animate()
                    .alpha(1f)
                    .setDuration(ENTER_DURATION_MS)
                    .setInterpolator(EMPHASIZED_INTERPOLATOR)
                    .start()
                sheetCard.animate()
                    .translationY(0f)
                    .alpha(1f)
                    .setDuration(ENTER_DURATION_MS)
                    .setInterpolator(EMPHASIZED_INTERPOLATOR)
                    .withEndAction {
                        clearHardwareLayer(sheetCard)
                    }
                    .start()
            }
        }

        val vto = sheetCard.viewTreeObserver
        if (vto.isAlive) {
            vto.addOnPreDrawListener(
                object : ViewTreeObserver.OnPreDrawListener {
                    override fun onPreDraw(): Boolean {
                        val currentVto = sheetCard.viewTreeObserver
                        if (currentVto.isAlive) {
                            currentVto.removeOnPreDrawListener(this)
                        }
                        startEntrance()
                        return true
                    }
                },
            )
        } else {
            sheetCard.post(startEntrance)
        }
    }

    override fun dismiss(animated: Boolean) {
        dismissWithVelocity(animated = animated, velocityYPxPerSec = 0f)
    }

    internal fun dismissWithVelocity(animated: Boolean, velocityYPxPerSec: Float) {
        if (dismissed || (dismissing && animated)) {
            return
        }
        dismissing = true
        hideSoftKeyboard()

        // Release touch interception immediately on frame 0 so underlying WebView feels instantaneous.
        overlayRoot.isClickable = false
        overlayRoot.isFocusable = false
        scrimView.isClickable = false

        scrimView.animate().cancel()
        sheetCard.animate().cancel()

        if (!animated || !showing) {
            finishDismissImmediate()
            return
        }

        val sheetHeight = max(sheetCard.height.toFloat(), dpF(320f))
        val durationMs = computeSettleDurationMs(
            translationY = sheetCard.translationY,
            targetY = sheetHeight,
            velocityYPxPerSec = velocityYPxPerSec,
            dismissing = true,
        )
        enableHardwareLayer(sheetCard)
        scrimView.animate()
            .alpha(0f)
            .setDuration(durationMs)
            .setInterpolator(EMPHASIZED_INTERPOLATOR)
            .start()
        sheetCard.animate()
            .translationY(sheetHeight)
            .alpha(0.92f)
            .setDuration(durationMs)
            .setInterpolator(EMPHASIZED_INTERPOLATOR)
            .withEndAction {
                finishDismissImmediate()
            }
            .start()
    }

    private fun finishDismissImmediate() {
        if (dismissed) return
        dismissed = true
        dismissing = false
        showing = false
        clearHardwareLayer(sheetCard)
        scrimView.animate().cancel()
        sheetCard.animate().cancel()
        try {
            (overlayRoot.parent as? ViewGroup)?.removeView(overlayRoot)
        } catch (_: Throwable) {
        }
        hostParent = null
        val listeners = ArrayList(dismissListeners)
        dismissListeners.clear()
        onThemeChangedListener = null
        for (listener in listeners) {
            try {
                listener.invoke()
            } catch (_: Throwable) {
            }
        }
    }

    private fun hideSoftKeyboard() {
        try {
            val imm = activity.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
            val token = overlayRoot.windowToken ?: activity.window?.decorView?.windowToken
            if (imm != null && token != null) {
                imm.hideSoftInputFromWindow(token, 0)
            }
        } catch (_: Throwable) {
        }
    }

    private fun installInsetHandling() {
        overlayRoot.setOnApplyWindowInsetsListener { _, insets ->
            applyWindowInsets(insets)
            insets
        }
    }

    private fun syncFromRootWindowInsets() {
        try {
            val rootInsets = overlayRoot.rootWindowInsets
                ?: activity.window?.decorView?.rootWindowInsets
                ?: return
            applyWindowInsets(rootInsets)
        } catch (_: Throwable) {
        }
    }

    private fun applyWindowInsets(insets: WindowInsets) {
        val host = hostParent
        val hostPadL = host?.paddingLeft ?: 0
        val hostPadT = host?.paddingTop ?: 0
        val hostPadR = host?.paddingRight ?: 0
        val hostPadB = host?.paddingBottom ?: 0

        val resolved = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Api30.extractSheetInsets(insets, hostPadL, hostPadT, hostPadR, hostPadB)
        } else {
            @Suppress("DEPRECATION")
            computeSheetInsets(
                sysLeft = insets.systemWindowInsetLeft,
                sysTop = insets.systemWindowInsetTop,
                sysRight = insets.systemWindowInsetRight,
                sysBottom = insets.systemWindowInsetBottom,
                cutoutLeft = 0,
                cutoutTop = 0,
                cutoutRight = 0,
                cutoutBottom = 0,
                imeBottom = 0,
                hostPadLeft = hostPadL,
                hostPadTop = hostPadT,
                hostPadRight = hostPadR,
                hostPadBottom = hostPadB,
            )
        }
        applyInsetsToLayout(resolved)
    }

    private fun applyInsetsToLayout(insets: SheetInsets) {
        val cardLp = sheetCard.layoutParams as? FrameLayout.LayoutParams
        val topMarginPx = insets.top + dp(28)
        if (insets == lastAppliedInsets &&
            overlayRoot.paddingLeft == 0 &&
            overlayRoot.paddingTop == 0 &&
            overlayRoot.paddingRight == 0 &&
            cardLp != null &&
            cardLp.leftMargin == insets.left &&
            cardLp.topMargin == topMarginPx &&
            cardLp.rightMargin == insets.right
        ) {
            return
        }
        lastAppliedInsets = insets
        // Keep overlayRoot unpadded so scrimView covers the entire screen edge-to-edge to the very top.
        overlayRoot.setPadding(0, 0, 0, 0)
        if (cardLp != null) {
            if (cardLp.leftMargin != insets.left ||
                cardLp.topMargin != topMarginPx ||
                cardLp.rightMargin != insets.right
            ) {
                cardLp.leftMargin = insets.left
                cardLp.topMargin = topMarginPx
                cardLp.rightMargin = insets.right
                sheetCard.layoutParams = cardLp
            }
        }
        sheetCard.setPadding(0, 0, 0, baseSheetBottomPadPx + insets.bottom)
    }

    // -------------------------------------------------------------------------
    // Reusable Pure-Framework UI Builders (used by all 5 Native Sheets)
    // -------------------------------------------------------------------------

    fun dp(value: Int): Int = (value * density).roundToInt()

    fun dpF(value: Float): Float = value * density

    fun createSectionLabel(text: String): TextView = TextView(activity).apply {
        this.text = text.uppercase()
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
        typeface = Typeface.DEFAULT_BOLD
        letterSpacing = 0.06f
        setTextColor(palette.textMuted)
        setPadding(dp(4), dp(4), dp(4), dp(6))
        Api28Views.setHeading(this)
    }

    fun createCard(elevated: Boolean = false, accented: Boolean = false): LinearLayout =
        LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            val padH = dp(14)
            val padV = dp(13)
            setPadding(padH, padV, padH, padV)
            background = GradientDrawable().apply {
                setColor(if (elevated) palette.cardBgElevated else palette.cardBg)
                cornerRadius = dpF(18f)
                setStroke(
                    max(1, dp(1)),
                    if (accented) palette.accentBorder else palette.cardBorder,
                )
            }
        }

    fun createRow(gravity: Int = Gravity.CENTER_VERTICAL): LinearLayout =
        LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            this.gravity = gravity
        }

    fun createSpacer(heightDp: Int): View = View(activity).apply {
        layoutParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            dp(heightDp),
        )
    }

    fun createDivider(): View = View(activity).apply {
        setBackgroundColor(palette.dividerColor)
        layoutParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            max(1, dp(1)),
        )
    }

    fun createBadge(text: String, tone: BadgeTone = BadgeTone.NEUTRAL): TextView =
        TextView(activity).apply {
            this.text = text
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
            typeface = Typeface.DEFAULT_BOLD
            isSingleLine = true
            setPadding(dp(9), dp(4), dp(9), dp(4))
            val (fg, bg) = resolveBadgeColors(tone)
            setTextColor(fg)
            background = GradientDrawable().apply {
                setColor(bg)
                cornerRadius = dpF(99f)
            }
        }

    fun createStatusBanner(message: String, tone: BadgeTone = BadgeTone.ACCENT): TextView =
        TextView(activity).apply {
            text = message
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
            setLineSpacing(0f, 1.25f)
            setPadding(dp(13), dp(10), dp(13), dp(10))
            accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
            val (fg, bg) = resolveBadgeColors(tone)
            setTextColor(fg)
            background = GradientDrawable().apply {
                setColor(bg)
                cornerRadius = dpF(14f)
                setStroke(max(1, dp(1)), NativeSheetTheme.withAlpha(fg, 0x44))
            }
        }

    fun createPrimaryButton(label: String, onClick: () -> Unit): Button =
        createPillButton(label, ButtonStyle.PRIMARY, compact = false, onClick = onClick)

    fun createSecondaryButton(label: String, onClick: () -> Unit): Button =
        createPillButton(label, ButtonStyle.SECONDARY, compact = false, onClick = onClick)

    fun createDangerButton(label: String, onClick: () -> Unit): Button =
        createPillButton(label, ButtonStyle.DANGER, compact = false, onClick = onClick)

    fun createCompactButton(
        label: String,
        style: ButtonStyle = ButtonStyle.SECONDARY,
        onClick: () -> Unit,
    ): Button = createPillButton(label, style, compact = true, onClick = onClick)

    private fun createPillButton(
        label: String,
        style: ButtonStyle,
        compact: Boolean,
        onClick: () -> Unit,
    ): Button = Button(activity).apply {
        text = label
        isAllCaps = false
        isSingleLine = true
        ellipsize = TextUtils.TruncateAt.END
        typeface = Typeface.DEFAULT_BOLD
        setTextSize(TypedValue.COMPLEX_UNIT_SP, if (compact) 12.5f else 14f)
        val minH = dp(48)
        minHeight = minH
        minimumHeight = minH
        minWidth = dp(if (compact) 64 else 88)
        minimumWidth = dp(if (compact) 64 else 88)
        setPadding(
            dp(if (compact) 14 else 20),
            dp(if (compact) 10 else 11),
            dp(if (compact) 14 else 20),
            dp(if (compact) 10 else 11),
        )
        stateListAnimator = null
        val (fill, fg, stroke, strokeW) = when (style) {
            ButtonStyle.PRIMARY -> QuadColor(palette.accent, palette.onAccent, Color.TRANSPARENT, 0)
            ButtonStyle.SECONDARY -> QuadColor(
                palette.secondaryButtonBg,
                palette.secondaryButtonText,
                palette.secondaryButtonBorder,
                max(1, dp(1)),
            )
            ButtonStyle.DANGER -> QuadColor(
                palette.dangerBg,
                palette.danger,
                palette.dangerBorder,
                max(1, dp(1)),
            )
        }
        setTextColor(fg)
        val ripple = buildPillRipple(
            fillColor = fill,
            strokeColor = stroke,
            strokeWidthPx = strokeW,
            radiusPx = dpF(99f),
            isDark = palette.isDark,
        )
        background = if (compact) InsetDrawable(ripple, 0, dp(5), 0, dp(5)) else ripple
        setOnClickListener { onClick() }
        TouchMotionHelper.attachTactilePress(this, pressedScale = 0.96f, haptic = true)
    }

    @Suppress("UseSwitchCompatOrMaterialCode")
    fun createToggleRow(
        title: String,
        subtitle: String? = null,
        checked: Boolean,
        onToggle: (Boolean) -> Unit,
    ): LinearLayout {
        val row = createRow(Gravity.CENTER_VERTICAL).apply {
            setPadding(dp(2), dp(6), dp(2), dp(6))
        }
        val textCol = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
        }
        val titleTv = TextView(activity).apply {
            text = title
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            typeface = Typeface.DEFAULT_BOLD
            setTextColor(palette.textPrimary)
        }
        textCol.addView(titleTv)
        if (!subtitle.isNullOrBlank()) {
            val subTv = TextView(activity).apply {
                text = subtitle
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
                setTextColor(palette.textMuted)
                setLineSpacing(0f, 1.2f)
            }
            textCol.addView(
                subTv,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = dp(2) },
            )
        }
        row.addView(
            textCol,
            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                marginEnd = dp(12)
            },
        )
        val toggle = Switch(activity).apply {
            isChecked = checked
            val states = arrayOf(
                intArrayOf(android.R.attr.state_checked),
                intArrayOf(),
            )
            thumbTintList = ColorStateList(
                states,
                intArrayOf(palette.accent, palette.textMuted),
            )
            trackTintList = ColorStateList(
                states,
                intArrayOf(palette.accentSubtleBg, palette.chipBg),
            )
            setOnCheckedChangeListener { v, isNowChecked ->
                if (TouchHapticsPrefs.isEnabled(activity)) {
                    try {
                        v.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK)
                    } catch (_: Throwable) {
                    }
                }
                onToggle(isNowChecked)
            }
        }
        row.addView(
            toggle,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        return row
    }

    fun createTextInput(
        hint: String,
        initialValue: String = "",
        inputType: Int = InputType.TYPE_CLASS_TEXT,
        isPassword: Boolean = false,
    ): EditText = EditText(activity).apply {
        this.hint = hint
        if (initialValue.isNotEmpty()) {
            setText(initialValue)
        }
        this.inputType = inputType
        if (isPassword) {
            transformationMethod = PasswordTransformationMethod.getInstance()
        }
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
        setTextColor(palette.textPrimary)
        setHintTextColor(palette.textMuted)
        isSingleLine = (inputType and InputType.TYPE_TEXT_FLAG_MULTI_LINE) == 0
        minHeight = dp(44)
        setPadding(dp(14), dp(10), dp(14), dp(10))
        background = GradientDrawable().apply {
            setColor(palette.fieldBg)
            cornerRadius = dpF(14f)
            setStroke(max(1, dp(1)), palette.fieldBorder)
        }
    }

    /** Creates a horizontally scrollable pill tab bar suitable for multi-section sheets. */
    fun createTabBar(
        tabs: List<String>,
        selectedIndex: Int,
        onSelect: (Int) -> Unit,
    ): HorizontalScrollView {
        val hsv = HorizontalScrollView(activity).apply {
            isHorizontalScrollBarEnabled = false
            overScrollMode = View.OVER_SCROLL_NEVER
        }
        val strip = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        for (i in tabs.indices) {
            val active = i == selectedIndex
            val chip = TextView(activity).apply {
                text = tabs[i]
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                typeface = if (active) Typeface.DEFAULT_BOLD else Typeface.DEFAULT
                isSingleLine = true
                gravity = Gravity.CENTER
                minHeight = dp(48)
                minimumHeight = dp(48)
                setPadding(dp(14), dp(10), dp(14), dp(10))
                setTextColor(if (active) palette.chipActiveText else palette.chipText)
                background = InsetDrawable(
                    buildPillRipple(
                        fillColor = if (active) palette.chipActiveBg else palette.chipBg,
                        strokeColor = if (active) Color.TRANSPARENT else palette.cardBorder,
                        strokeWidthPx = if (active) 0 else max(1, dp(1)),
                        radiusPx = dpF(99f),
                        isDark = palette.isDark,
                    ),
                    0,
                    dp(6),
                    0,
                    dp(6),
                )
                setOnClickListener { onSelect(i) }
                TouchMotionHelper.attachTactilePress(this, pressedScale = 0.95f, haptic = true)
            }
            strip.addView(
                chip,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply {
                    if (i > 0) marginStart = dp(8)
                },
            )
        }
        hsv.addView(
            strip,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        return hsv
    }

    /** Custom rounded progress bar track + fill (percentage `0..100`). */
    fun createProgressBar(
        progressPercent: Int,
        fillColor: Int = palette.progressFill,
        heightDp: Int = 7,
        label: String? = null,
    ): FrameLayout {
        val pct = progressPercent.coerceIn(0, 100)
        val heightPx = max(dp(4), dp(heightDp))
        val track = FrameLayout(activity).apply {
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                heightPx,
            )
            background = GradientDrawable().apply {
                setColor(palette.progressTrack)
                cornerRadius = dpF(99f)
            }
            clipToOutline = true
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
            contentDescription = if (!label.isNullOrBlank()) "$label: $pct%" else "Progress: $pct%"
        }
        val fill = View(activity).apply {
            background = GradientDrawable().apply {
                setColor(fillColor)
                cornerRadius = dpF(99f)
            }
        }
        val fillHolder = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            weightSum = 100f
        }
        fillHolder.addView(
            fill,
            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, pct.toFloat()),
        )
        if (pct < 100) {
            fillHolder.addView(
                View(activity),
                LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, (100 - pct).toFloat()),
            )
        }
        track.addView(
            fillHolder,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            ),
        )
        return track
    }

    fun createEmptyState(title: String, subtitle: String): LinearLayout =
        createCard(elevated = false).apply {
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(20), dp(22), dp(20), dp(22))
            val t = TextView(activity).apply {
                text = title
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                typeface = Typeface.DEFAULT_BOLD
                gravity = Gravity.CENTER
                setTextColor(palette.textPrimary)
            }
            val s = TextView(activity).apply {
                text = subtitle
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                gravity = Gravity.CENTER
                setLineSpacing(0f, 1.3f)
                setTextColor(palette.textMuted)
            }
            addView(t)
            addView(
                s,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT,
                ).apply { topMargin = dp(6) },
            )
        }

    private fun resolveBadgeColors(tone: BadgeTone): Pair<Int, Int> = when (tone) {
        BadgeTone.NEUTRAL -> palette.chipText to palette.chipBg
        BadgeTone.ACCENT -> palette.accent to palette.accentSubtleBg
        BadgeTone.SUCCESS -> palette.success to palette.successBg
        BadgeTone.WARNING -> palette.warning to palette.warningBg
        BadgeTone.DANGER -> palette.danger to palette.dangerBg
    }

    private fun buildPillRipple(
        fillColor: Int,
        strokeColor: Int,
        strokeWidthPx: Int,
        radiusPx: Float,
        isDark: Boolean,
    ): RippleDrawable {
        val content = GradientDrawable().apply {
            setColor(fillColor)
            cornerRadius = radiusPx
            if (strokeWidthPx > 0 && strokeColor != Color.TRANSPARENT) {
                setStroke(strokeWidthPx, strokeColor)
            }
        }
        val mask = GradientDrawable().apply {
            setColor(Color.WHITE)
            cornerRadius = radiusPx
        }
        val rippleColor = if (isDark) 0x26FFFFFF else 0x1A000000
        return RippleDrawable(ColorStateList.valueOf(rippleColor), content, mask)
    }

    private fun enableHardwareLayer(view: View) {
        try {
            if (view.layerType != View.LAYER_TYPE_HARDWARE) {
                view.setLayerType(View.LAYER_TYPE_HARDWARE, null)
            }
        } catch (_: Throwable) {
        }
    }

    private fun clearHardwareLayer(view: View) {
        try {
            if (view.layerType != View.LAYER_TYPE_NONE) {
                view.setLayerType(View.LAYER_TYPE_NONE, null)
            }
        } catch (_: Throwable) {
        }
    }

    private data class QuadColor(
        val fill: Int,
        val fg: Int,
        val stroke: Int,
        val strokeW: Int,
    )

    // -------------------------------------------------------------------------
    // Internal View Subclasses (Back handling + 1:1 Vertical Drag-to-Dismiss)
    // -------------------------------------------------------------------------

    private inner class SheetOverlayLayout(ctx: Context) : FrameLayout(ctx) {
        override fun dispatchKeyEvent(event: KeyEvent): Boolean {
            if (event.keyCode == KeyEvent.KEYCODE_BACK) {
                if (event.action == KeyEvent.ACTION_UP && !event.isCanceled) {
                    dismiss(animated = true)
                    return true
                }
                if (event.action == KeyEvent.ACTION_DOWN) {
                    return true
                }
            }
            return super.dispatchKeyEvent(event)
        }
    }

    private inner class SheetCardLayout(ctx: Context) : LinearLayout(ctx) {
        private var activePointerId: Int = MotionEvent.INVALID_POINTER_ID
        private var downX: Float = 0f
        private var downY: Float = 0f
        private var dragStartRawY: Float = 0f
        private var dragStartedInChrome: Boolean = false
        private var isDragging: Boolean = false
        private var crossedDismissThreshold: Boolean = false
        private var velocityTracker: VelocityTracker? = null

        override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
            val availH = MeasureSpec.getSize(heightMeasureSpec)
            val modeH = MeasureSpec.getMode(heightMeasureSpec)
            val adjustedHeightSpec = if (availH > 0 && modeH != MeasureSpec.UNSPECIFIED) {
                val cappedH = computeMaxSheetHeightPx(availH, density)
                MeasureSpec.makeMeasureSpec(cappedH, MeasureSpec.AT_MOST)
            } else {
                heightMeasureSpec
            }
            super.onMeasure(widthMeasureSpec, adjustedHeightSpec)
        }

        private fun canBodyScrollUp(): Boolean = try {
            bodyScrollView.scrollY > 0 || bodyScrollView.canScrollVertically(-1)
        } catch (_: Throwable) {
            false
        }

        private fun recordScreenVelocityEvent(ev: MotionEvent) {
            val vt = velocityTracker ?: return
            // Translate to screen space so velocity isn't distorted as sheetCard translates.
            val copy = MotionEvent.obtain(ev)
            try {
                copy.setLocation(ev.rawX, ev.rawY)
                vt.addMovement(copy)
            } finally {
                copy.recycle()
            }
        }

        private fun releaseVelocityTracker() {
            try {
                velocityTracker?.recycle()
            } catch (_: Throwable) {
            }
            velocityTracker = null
        }

        override fun onInterceptTouchEvent(ev: MotionEvent): Boolean {
            if (dismissing || dismissed) return false
            when (ev.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    activePointerId = ev.getPointerId(0)
                    downX = ev.x
                    downY = ev.y
                    dragStartRawY = ev.rawY
                    dragStartedInChrome = ev.y < bodyScrollView.top.toFloat()
                    isDragging = false
                    crossedDismissThreshold = false
                    releaseVelocityTracker()
                    velocityTracker = VelocityTracker.obtain()
                    recordScreenVelocityEvent(ev)
                }
                MotionEvent.ACTION_MOVE -> {
                    val idx = ev.findPointerIndex(activePointerId)
                    if (idx < 0) return false
                    val dx = ev.getX(idx) - downX
                    val dy = ev.getY(idx) - downY
                    val verticalIntent = abs(dy) > touchSlop && abs(dy) > abs(dx) * 1.15f
                    if (verticalIntent) {
                        val canDragDown = dy > 0f && (dragStartedInChrome || !canBodyScrollUp())
                        val canRubberUp = dy < 0f && dragStartedInChrome
                        if (canDragDown || canRubberUp) {
                            isDragging = true
                            dragStartRawY = ev.rawY
                            scrimView.animate().cancel()
                            sheetCard.animate().cancel()
                            enableHardwareLayer(sheetCard)
                            parent?.requestDisallowInterceptTouchEvent(true)
                            return true
                        }
                    }
                }
                MotionEvent.ACTION_UP,
                MotionEvent.ACTION_CANCEL -> {
                    isDragging = false
                    activePointerId = MotionEvent.INVALID_POINTER_ID
                    releaseVelocityTracker()
                }
            }
            return super.onInterceptTouchEvent(ev)
        }

        override fun onTouchEvent(ev: MotionEvent): Boolean {
            if (dismissing || dismissed) return false
            when (ev.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    activePointerId = ev.getPointerId(0)
                    downX = ev.x
                    downY = ev.y
                    dragStartRawY = ev.rawY
                    dragStartedInChrome = ev.y < bodyScrollView.top.toFloat()
                    crossedDismissThreshold = false
                    releaseVelocityTracker()
                    velocityTracker = VelocityTracker.obtain()
                    recordScreenVelocityEvent(ev)
                    return true
                }
                MotionEvent.ACTION_MOVE -> {
                    recordScreenVelocityEvent(ev)
                    val rawDy = ev.rawY - dragStartRawY
                    if (!isDragging) {
                        if (abs(rawDy) > touchSlop && (dragStartedInChrome || (rawDy > 0f && !canBodyScrollUp()))) {
                            isDragging = true
                            dragStartRawY = ev.rawY
                            scrimView.animate().cancel()
                            sheetCard.animate().cancel()
                            enableHardwareLayer(sheetCard)
                        } else {
                            return true
                        }
                    }
                    val sheetH = max(height.toFloat(), dpF(320f))
                    val targetY = computeDragTranslationY(ev.rawY - dragStartRawY, sheetH)
                    translationY = targetY
                    scrimView.alpha = computeScrimAlpha(targetY, sheetH)

                    val threshold = computeDismissThresholdPx(sheetH, density)
                    val nowPast = targetY >= threshold
                    if (nowPast != crossedDismissThreshold) {
                        crossedDismissThreshold = nowPast
                        if (TouchHapticsPrefs.isEnabled(activity)) {
                            try {
                                performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK)
                            } catch (_: Throwable) {
                            }
                        }
                    }
                    return true
                }
                MotionEvent.ACTION_UP,
                MotionEvent.ACTION_CANCEL -> {
                    if (isDragging) {
                        recordScreenVelocityEvent(ev)
                        var velocityY = 0f
                        val vt = velocityTracker
                        if (vt != null) {
                            vt.computeCurrentVelocity(1000, maxFlingVelocity)
                            velocityY = vt.yVelocity
                        }
                        releaseVelocityTracker()
                        isDragging = false
                        activePointerId = MotionEvent.INVALID_POINTER_ID

                        val sheetH = max(height.toFloat(), dpF(320f))
                        val commitDismiss = ev.actionMasked == MotionEvent.ACTION_UP &&
                            shouldCommitDismiss(translationY, velocityY, sheetH, density)
                        if (commitDismiss) {
                            dismissWithVelocity(animated = true, velocityYPxPerSec = velocityY)
                        } else {
                            val settleMs = computeSettleDurationMs(
                                translationY = translationY,
                                targetY = 0f,
                                velocityYPxPerSec = velocityY,
                                dismissing = false,
                            )
                            scrimView.animate()
                                .alpha(1f)
                                .setDuration(settleMs)
                                .setInterpolator(EMPHASIZED_INTERPOLATOR)
                                .start()
                            animate()
                                .translationY(0f)
                                .setDuration(settleMs)
                                .setInterpolator(EMPHASIZED_INTERPOLATOR)
                                .withEndAction {
                                    clearHardwareLayer(this)
                                }
                                .start()
                        }
                        return true
                    }
                    releaseVelocityTracker()
                    activePointerId = MotionEvent.INVALID_POINTER_ID
                    return true
                }
            }
            return super.onTouchEvent(ev)
        }
    }

    /** Isolated API 30+ inset extraction so API 24–29 ART never resolves WindowInsets.Type. */
    @TargetApi(Build.VERSION_CODES.R)
    private object Api30 {
        fun extractSheetInsets(
            insets: WindowInsets,
            hostPadLeft: Int,
            hostPadTop: Int,
            hostPadRight: Int,
            hostPadBottom: Int,
        ): SheetInsets {
            val sys = insets.getInsets(WindowInsets.Type.systemBars())
            val cutout = insets.getInsets(WindowInsets.Type.displayCutout())
            val ime = insets.getInsets(WindowInsets.Type.ime())
            return computeSheetInsets(
                sysLeft = sys.left,
                sysTop = sys.top,
                sysRight = sys.right,
                sysBottom = sys.bottom,
                cutoutLeft = cutout.left,
                cutoutTop = cutout.top,
                cutoutRight = cutout.right,
                cutoutBottom = cutout.bottom,
                imeBottom = ime.bottom,
                hostPadLeft = hostPadLeft,
                hostPadTop = hostPadTop,
                hostPadRight = hostPadRight,
                hostPadBottom = hostPadBottom,
            )
        }
    }

    companion object {
        const val ENTER_DURATION_MS: Long = 220L
        const val EXIT_DURATION_MS: Long = 180L
        private const val TABLET_BREAKPOINT_DP: Float = 600f
        private const val TABLET_MAX_SHEET_WIDTH_DP: Float = 560f
        private const val FLING_DISMISS_VELOCITY_DP_PER_SEC: Float = 650f

        private val EMPHASIZED_INTERPOLATOR: PathInterpolator by lazy {
            PathInterpolator(0.22f, 1f, 0.36f, 1f)
        }

        /**
         * Pure-JVM inset computation for a modal bottom sheet, subtracting any
         * padding already applied by the host container so navigation bar and
         * IME heights are NEVER double-padded.
         */
        @JvmStatic
        fun computeSheetInsets(
            sysLeft: Int,
            sysTop: Int,
            sysRight: Int,
            sysBottom: Int,
            cutoutLeft: Int,
            cutoutTop: Int,
            cutoutRight: Int,
            cutoutBottom: Int,
            imeBottom: Int,
            hostPadLeft: Int = 0,
            hostPadTop: Int = 0,
            hostPadRight: Int = 0,
            hostPadBottom: Int = 0,
        ): SheetInsets {
            val rawLeft = maxOf(0, sysLeft, cutoutLeft)
            val rawTop = maxOf(0, sysTop, cutoutTop)
            val rawRight = maxOf(0, sysRight, cutoutRight)
            val rawBottom = maxOf(0, sysBottom, cutoutBottom, imeBottom)
            return SheetInsets(
                left = maxOf(0, rawLeft - maxOf(0, hostPadLeft)),
                top = maxOf(0, rawTop - maxOf(0, hostPadTop)),
                right = maxOf(0, rawRight - maxOf(0, hostPadRight)),
                bottom = maxOf(0, rawBottom - maxOf(0, hostPadBottom)),
            )
        }

        /**
         * Pure-JVM vertical drag mapping: 1:1 finger tracking downward (`rawDeltaY >= 0`)
         * and gentle [TouchMotionHelper.rubberBand] resistance upward (`rawDeltaY < 0`).
         */
        @JvmStatic
        fun computeDragTranslationY(rawDeltaY: Float, sheetHeightPx: Float): Float {
            if (!rawDeltaY.isFinite()) return 0f
            if (rawDeltaY >= 0f) return rawDeltaY
            val dim = if (sheetHeightPx.isFinite() && sheetHeightPx > 0f) sheetHeightPx else 400f
            return TouchMotionHelper.rubberBand(rawDeltaY, dim, coefficient = 0.22f)
        }

        /** Pure-JVM scrim alpha (`0f..1f`) coupled smoothly to vertical drag progress. */
        @JvmStatic
        fun computeScrimAlpha(translationY: Float, sheetHeightPx: Float): Float {
            if (!translationY.isFinite() || translationY <= 0f) return 1f
            val dim = if (sheetHeightPx.isFinite() && sheetHeightPx > 1f) sheetHeightPx else 400f
            val progress = (translationY / dim).coerceIn(0f, 1f)
            return (1f - progress * 0.85f).coerceIn(0f, 1f)
        }

        /** Pure-JVM dismiss distance threshold (`72dp..140dp` or 28% of sheet height). */
        @JvmStatic
        fun computeDismissThresholdPx(sheetHeightPx: Float, density: Float): Float {
            val d = if (density.isFinite() && density > 0f) density else 1f
            val h = if (sheetHeightPx.isFinite() && sheetHeightPx > 0f) sheetHeightPx else 400f * d
            val proportional = h * 0.28f
            return proportional.coerceIn(72f * d, 140f * d)
        }

        /** Pure-JVM velocity-aware dismiss commit decision backed by [TouchMotionHelper]. */
        @JvmStatic
        fun shouldCommitDismiss(
            translationY: Float,
            velocityYPxPerSec: Float,
            sheetHeightPx: Float,
            density: Float,
        ): Boolean {
            val d = if (density.isFinite() && density > 0f) density else 1f
            val threshold = computeDismissThresholdPx(sheetHeightPx, d)
            val fling = FLING_DISMISS_VELOCITY_DP_PER_SEC * d
            return TouchMotionHelper.shouldCommitGesture(
                displacementPx = translationY,
                velocityPxPerSec = velocityYPxPerSec,
                thresholdPx = threshold,
                flingVelocityPxPerSec = fling,
            )
        }

        /** Pure-JVM velocity-scaled settle duration backed by [TouchMotionHelper]. */
        @JvmStatic
        fun computeSettleDurationMs(
            translationY: Float,
            targetY: Float,
            velocityYPxPerSec: Float,
            dismissing: Boolean,
        ): Long = TouchMotionHelper.settleDurationMs(
            remainingPx = targetY - translationY,
            velocityPxPerSec = velocityYPxPerSec,
            minMs = if (dismissing) 130L else 140L,
            maxMs = if (dismissing) 240L else 280L,
        )

        /** Pure-JVM responsive sheet width (full-width on phones, capped at 560dp on tablets). */
        @JvmStatic
        fun computeMaxSheetWidthPx(screenWidthPx: Int, density: Float): Int {
            val d = if (density.isFinite() && density > 0f) density else 1f
            if (screenWidthPx <= 0) return ViewGroup.LayoutParams.MATCH_PARENT
            val widthDp = screenWidthPx / d
            return if (widthDp >= TABLET_BREAKPOINT_DP) {
                (TABLET_MAX_SHEET_WIDTH_DP * d).roundToInt()
            } else {
                ViewGroup.LayoutParams.MATCH_PARENT
            }
        }

        /** Pure-JVM max sheet height cap (`88%` of available height, leaving top scrim clearance). */
        @JvmStatic
        fun computeMaxSheetHeightPx(availableHeightPx: Int, density: Float): Int {
            if (availableHeightPx <= 0) return 0
            val d = if (density.isFinite() && density > 0f) density else 1f
            val pctCap = (availableHeightPx * 0.88f).roundToInt()
            val topGapCap = max(0, availableHeightPx - (24f * d).roundToInt())
            return min(pctCap, topGapCap).coerceAtLeast(min(availableHeightPx, (240f * d).roundToInt()))
        }
    }
}
