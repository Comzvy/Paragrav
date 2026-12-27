package com.paragrav.ui.storage

import android.content.Context
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import com.paragrav.ui.Api28Views
import com.paragrav.ui.NativeCopy
import com.paragrav.ui.touch.TouchMotionHelper

/**
 * Full-screen explanation shown before All files access Settings. The user can
 * continue, postpone, or retry after returning without granting access.
 */
class StorageAccessScreen(
    private val context: Context,
    private val theme: ThemeManager?,
) {

    enum class Mode {
        EXPLAIN,
        REFUSED,
    }

    interface Listener {
        fun onContinue()
        fun onPostpone()
    }

    private val density: Float = context.resources.displayMetrics.density
    private val container: FrameLayout
    private val scroll: ScrollView
    private val content: LinearLayout
    private val titleView: TextView
    private val bodyView: TextView
    private val withoutView: TextView
    private val primaryButton: Button
    private val secondaryButton: Button

    private var listener: Listener? = null
    private var mode: Mode = Mode.EXPLAIN
    private var legacyRuntimePermission: Boolean = false
    private var visible: Boolean = false

    init {
        container = FrameLayout(context).apply {
            isClickable = true
            isFocusable = true
            visibility = View.GONE
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_YES
        }
        scroll = ScrollView(context).apply {
            isFillViewport = true
            overScrollMode = View.OVER_SCROLL_IF_CONTENT_SCROLLS
        }
        content = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
        }
        titleView = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 22f)
            typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER_HORIZONTAL
            Api28Views.setHeading(this)
        }
        bodyView = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            gravity = Gravity.START
            setLineSpacing(0f, 1.25f)
        }
        withoutView = TextView(context).apply {
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            gravity = Gravity.START
            setLineSpacing(0f, 1.25f)
        }
        primaryButton = actionButton(primary = true)
        secondaryButton = actionButton(primary = false)
        primaryButton.setOnClickListener { listener?.onContinue() }
        secondaryButton.setOnClickListener { listener?.onPostpone() }

        content.addView(titleView, matchWrap(bottom = 12))
        content.addView(bodyView, matchWrap(bottom = 10))
        content.addView(withoutView, matchWrap(bottom = 24))
        content.addView(primaryButton, matchWrap(bottom = 10))
        content.addView(secondaryButton, matchWrap(bottom = 0))
        scroll.addView(
            content,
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
        applyLayout()
        applyThemeColors()
        bindCopy()
    }

    fun view(): View = container

    fun isVisible(): Boolean = visible

    fun mode(): Mode = mode

    fun setListener(listener: Listener?) {
        this.listener = listener
    }

    fun setLegacyRuntimePermission(legacy: Boolean) {
        legacyRuntimePermission = legacy
        bindCopy()
    }

    fun show(mode: Mode) {
        this.mode = mode
        visible = true
        bindCopy()
        applyLayout()
        applyThemeColors()
        container.visibility = View.VISIBLE
        container.bringToFront()
        titleView.requestFocus()
    }

    fun hide() {
        visible = false
        container.visibility = View.GONE
    }

    fun refresh() {
        applyLayout()
        applyThemeColors()
        bindCopy()
    }

    private fun bindCopy() {
        if (mode == Mode.REFUSED) {
            titleView.text = NativeCopy.text(context, "storage_denied_title")
            bodyView.text = NativeCopy.text(context, "storage_denied_body")
            withoutView.visibility = View.GONE
            primaryButton.text = NativeCopy.text(context, "storage_retry")
            primaryButton.contentDescription = NativeCopy.text(context, "storage_retry_a11y")
            secondaryButton.text = NativeCopy.text(context, "storage_skip")
            secondaryButton.contentDescription = NativeCopy.text(context, "storage_skip_a11y")
        } else {
            val titleKey = if (legacyRuntimePermission) "storage_legacy_title" else "storage_title"
            val bodyKey = if (legacyRuntimePermission) "storage_legacy_body" else "storage_body"
            titleView.text = NativeCopy.text(context, titleKey)
            bodyView.text = NativeCopy.text(context, bodyKey)
            withoutView.visibility = View.VISIBLE
            withoutView.text = NativeCopy.text(context, "storage_without")
            primaryButton.text = NativeCopy.text(context, "storage_continue")
            primaryButton.contentDescription = NativeCopy.text(context, "storage_continue_a11y")
            secondaryButton.text = NativeCopy.text(context, "storage_later")
            secondaryButton.contentDescription = NativeCopy.text(context, "storage_later_a11y")
        }
        container.contentDescription = titleView.text
        titleView.contentDescription = titleView.text
    }

    private fun applyLayout() {
        val landscape = context.resources.configuration.orientation == Configuration.ORIENTATION_LANDSCAPE
        val fontScale = context.resources.configuration.fontScale
        val padH = dp(if (landscape) 20 else 24)
        val padV = dp(if (landscape) 12 else 28)
        content.setPadding(padH, padV, padH, padV)
        content.gravity = if (landscape) Gravity.CENTER_HORIZONTAL or Gravity.TOP else Gravity.CENTER
        val maxWidth = dp(if (landscape) 640 else 520)
        val params = content.layoutParams
        if (params != null) {
            params.width = ViewGroup.LayoutParams.MATCH_PARENT
            content.layoutParams = params
        }
        content.minimumWidth = 0
        titleView.maxWidth = maxWidth
        bodyView.maxWidth = maxWidth
        withoutView.maxWidth = maxWidth
        val stacked = landscape || fontScale >= 1.3f
        primaryButton.maxLines = if (stacked) 3 else 2
        secondaryButton.maxLines = if (stacked) 3 else 2
        primaryButton.isSingleLine = false
        secondaryButton.isSingleLine = false
    }

    private fun applyThemeColors() {
        val ambient = AmbientThemePrefs.load(context)
        val dark = if (ambient.enabled) ambient.isDarkSurface else (theme == null || theme.isDark())
        val bg = if (ambient.enabled) {
            ambient.surfaceColor()
        } else if (dark) {
            ThemeColors.COLOR_DARK
        } else {
            ThemeColors.COLOR_LIGHT
        }
        val fg = if (dark) 0xFFE3E3E3.toInt() else 0xFF000000.toInt()
        val muted = if (dark) 0xFFBDC1C6.toInt() else 0xFF3C4043.toInt()
        val primaryBg = if (dark) 0xFF8AB4F8.toInt() else 0xFF1A73E8.toInt()
        val primaryFg = if (dark) 0xFF062E6F.toInt() else 0xFFFFFFFF.toInt()
        val outline = if (dark) 0xFF3C4043.toInt() else 0xFFDAD7D3.toInt()
        container.setBackgroundColor(bg)
        titleView.setTextColor(fg)
        bodyView.setTextColor(fg)
        withoutView.setTextColor(muted)
        paintPrimary(primaryButton, primaryBg, primaryFg)
        paintOutlined(secondaryButton, fg, outline)
    }

    private fun actionButton(primary: Boolean): Button = Button(context).apply {
        isAllCaps = false
        isSingleLine = false
        maxLines = 2
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
        typeface = Typeface.DEFAULT_BOLD
        minHeight = dp(48)
        minimumHeight = dp(48)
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

    private fun paintPrimary(button: Button, bg: Int, fg: Int) {
        button.background = GradientDrawable().apply {
            setColor(bg)
            cornerRadius = dp(24).toFloat()
        }
        button.setTextColor(fg)
    }

    private fun paintOutlined(button: Button, fg: Int, stroke: Int) {
        button.background = GradientDrawable().apply {
            setColor(Color.TRANSPARENT)
            setStroke(maxOf(1, dp(1)), stroke)
            cornerRadius = dp(24).toFloat()
        }
        button.setTextColor(fg)
    }

    private fun matchWrap(bottom: Int): LinearLayout.LayoutParams =
        LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.WRAP_CONTENT,
        ).apply {
            bottomMargin = dp(bottom)
        }

    private fun dp(value: Int): Int = Math.round(value * density)
}
