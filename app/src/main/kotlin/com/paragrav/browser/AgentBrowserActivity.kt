package com.paragrav.browser

import android.annotation.SuppressLint
import android.annotation.TargetApi
import android.app.Activity
import android.content.Intent
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.text.InputType
import android.util.TypedValue
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsAnimation
import android.view.WindowManager
import android.view.animation.DecelerateInterpolator
import android.view.inputmethod.EditorInfo
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import com.paragrav.theme.ActivityPainter
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemePrefs
import com.paragrav.theme.ThemeResolver
import com.paragrav.ui.touch.TouchHapticsPrefs
import kotlin.math.abs

/**
 * Interactive viewer/controller for the active isolated `:browser` tab.
 * Reparents the live WebView onto screen while visible and moves it back
 * offscreen on stop so CDP sessions stay alive.
 *
 * Uses stock dark/light chrome colors matching Paragrav's native theme,
 * `>= 48dp` tactile toolbar buttons with immediate press feedback, and
 * 1:1 IME/keyboard inset animation on API 30+ (with API 24–29 fallback).
 */
class AgentBrowserActivity : Activity(), AgentBrowserTabManager.UiListener {

    private var tabManager: AgentBrowserTabManager? = null
    private var rootLayout: LinearLayout? = null
    private var toolbar: LinearLayout? = null
    private var webContainer: FrameLayout? = null
    private var urlInput: EditText? = null
    private var backBtn: Button? = null
    private var fwdBtn: Button? = null
    private var reloadBtn: Button? = null
    private var newTabBtn: Button? = null
    private var closeBtn: Button? = null
    private var filePathCallback: ValueCallback<Array<Uri>>? = null
    private var updatingUrlProgrammatically: Boolean = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        BrowserProcessInit.ensureInit(this)
        val tm = AgentBrowserTabManager.getInstance(this)
        tabManager = tm

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
        }
        rootLayout = root

        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            val pad = dp(6)
            setPadding(pad, pad, pad, pad)
        }
        toolbar = bar

        val bBack = makeNavButton("\u2190", "Back") { tm.goBackActive() }
        val bFwd = makeNavButton("\u2192", "Forward") { tm.goForwardActive() }
        val bReload = makeNavButton("\u21bb", "Reload") { tm.reloadActive() }
        backBtn = bBack
        fwdBtn = bFwd
        reloadBtn = bReload

        val input = EditText(this).apply {
            isSingleLine = true
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            imeOptions = EditorInfo.IME_ACTION_GO
            hint = "https://..."
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            minHeight = dp(48)
            val inPad = dp(10)
            setPadding(inPad, dp(8), inPad, dp(8))
            setOnEditorActionListener { _, actionId, _ ->
                if (actionId == EditorInfo.IME_ACTION_GO || actionId == EditorInfo.IME_ACTION_DONE) {
                    tm.navigateActive(text?.toString())
                    true
                } else {
                    false
                }
            }
        }
        urlInput = input

        val urlLp = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
            setMargins(dp(4), 0, dp(4), 0)
        }

        val bNewTab = makeNavButton("+", "New tab") { tm.createTabSync("about:blank") }
        val bClose = makeNavButton("\u00d7", "Close browser") { finish() }
        newTabBtn = bNewTab
        closeBtn = bClose

        bar.addView(bBack)
        bar.addView(bFwd)
        bar.addView(bReload)
        bar.addView(input, urlLp)
        bar.addView(bNewTab)
        bar.addView(bClose)

        val container = FrameLayout(this)
        webContainer = container

        root.addView(
            bar,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )
        root.addView(
            container,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                0,
                1f,
            ),
        )

        title = WINDOW_TITLE
        applyThemeChrome()
        installImeInsetTracking(root)
        setContentView(root)
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applyThemeChrome()
    }

    private fun applyThemeChrome() {
        val dark = ThemeResolver.isDark(ThemePrefs.load(this), this)
        val bgColor = if (dark) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT
        val barColor = if (dark) 0xFF1E2228.toInt() else 0xFFEBECEE.toInt()
        val fgColor = if (dark) 0xFFE8EAED.toInt() else 0xFF202124.toInt()
        val inputBg = if (dark) 0xFF2B3038.toInt() else 0xFFFFFFFF.toInt()
        val hintColor = if (dark) 0xFF8E918F.toInt() else 0xFF5F6368.toInt()

        ActivityPainter.apply(this, dark)
        rootLayout?.setBackgroundColor(bgColor)
        toolbar?.setBackgroundColor(barColor)
        webContainer?.setBackgroundColor(bgColor)
        urlInput?.let { input ->
            input.setTextColor(fgColor)
            input.setHintTextColor(hintColor)
            input.setBackgroundColor(inputBg)
        }
        backBtn?.setTextColor(fgColor)
        fwdBtn?.setTextColor(fgColor)
        reloadBtn?.setTextColor(fgColor)
        newTabBtn?.setTextColor(fgColor)
        closeBtn?.setTextColor(fgColor)
    }

    private fun makeNavButton(label: String, description: String, onClick: () -> Unit): Button {
        val minTouch = dp(48)
        return Button(this).apply {
            text = label
            contentDescription = description
            setBackgroundColor(0x00000000)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            minimumWidth = minTouch
            minWidth = minTouch
            minimumHeight = minTouch
            minHeight = minTouch
            setPadding(dp(6), dp(4), dp(6), dp(4))
            isHapticFeedbackEnabled = TouchHapticsPrefs.isEnabled(this@AgentBrowserActivity)
            setOnClickListener { onClick() }
            attachTactilePress(this)
        }
    }

    @SuppressLint("ClickableViewAccessibility")
    private fun attachTactilePress(view: View) {
        val touchSlop = ViewConfiguration.get(view.context).scaledTouchSlop.toFloat()
        var downX = 0f
        var downY = 0f
        var pressed = false

        fun releaseScale() {
            if (!pressed) return
            pressed = false
            view.animate().cancel()
            view.animate()
                .scaleX(1f)
                .scaleY(1f)
                .setDuration(RELEASE_ANIM_MS)
                .setInterpolator(RELEASE_INTERPOLATOR)
                .start()
        }

        view.setOnTouchListener { v, event ->
            if (!v.isEnabled) {
                releaseScale()
                return@setOnTouchListener false
            }
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.x
                    downY = event.y
                    pressed = true
                    v.animate().cancel()
                    v.animate()
                        .scaleX(PRESSED_SCALE)
                        .scaleY(PRESSED_SCALE)
                        .setDuration(PRESS_ANIM_MS)
                        .setInterpolator(RELEASE_INTERPOLATOR)
                        .start()
                    if (TouchHapticsPrefs.isEnabled(v.context)) {
                        try {
                            v.performHapticFeedback(HapticFeedbackConstants.KEYBOARD_TAP)
                        } catch (_: Throwable) {
                        }
                    }
                }
                MotionEvent.ACTION_MOVE -> {
                    if (pressed) {
                        val movedFar = abs(event.x - downX) > touchSlop || abs(event.y - downY) > touchSlop
                        val outOfBounds = event.x < -touchSlop || event.y < -touchSlop ||
                            event.x > v.width + touchSlop || event.y > v.height + touchSlop
                        if (movedFar || outOfBounds) {
                            releaseScale()
                        }
                    }
                }
                MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                    releaseScale()
                }
            }
            false
        }
    }

    @Suppress("DEPRECATION")
    private fun installImeInsetTracking(root: View) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING)
            Api30ImeInsets.install(root)
        } else {
            window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
            root.setOnApplyWindowInsetsListener { v, insets ->
                v.onApplyWindowInsets(insets)
            }
        }
    }

    @TargetApi(Build.VERSION_CODES.R)
    private object Api30ImeInsets {
        fun install(root: View) {
            fun applyBottomInset(insets: WindowInsets) {
                val imeBottom = insets.getInsets(WindowInsets.Type.ime()).bottom
                val navBottom = insets.getInsets(WindowInsets.Type.systemBars()).bottom
                val extraBottom = maxOf(0, imeBottom - navBottom)
                if (root.paddingBottom != extraBottom) {
                    root.setPadding(root.paddingLeft, root.paddingTop, root.paddingRight, extraBottom)
                }
            }

            root.setOnApplyWindowInsetsListener { _, insets ->
                applyBottomInset(insets)
                insets
            }

            root.setWindowInsetsAnimationCallback(
                object : WindowInsetsAnimation.Callback(DISPATCH_MODE_STOP) {
                    override fun onProgress(
                        insets: WindowInsets,
                        runningAnimations: MutableList<WindowInsetsAnimation>,
                    ): WindowInsets {
                        applyBottomInset(insets)
                        return insets
                    }

                    override fun onEnd(animation: WindowInsetsAnimation) {
                        root.rootWindowInsets?.let { applyBottomInset(it) }
                    }
                },
            )
        }
    }

    private fun dp(v: Int): Int =
        Math.round(TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics))

    override fun onStart() {
        super.onStart()
        applyThemeChrome()
        val tm = tabManager
        val container = webContainer
        if (tm != null && container != null) {
            tm.attachActivityHost(container, this)
        }
    }

    override fun onStop() {
        val tm = tabManager
        val container = webContainer
        if (tm != null && container != null) {
            tm.detachActivityHost(container)
        }
        super.onStop()
    }

    override fun onDestroy() {
        filePathCallback?.onReceiveValue(null)
        filePathCallback = null
        super.onDestroy()
    }

    override fun onActiveTabChanged(url: String?, title: String?, canGoBack: Boolean, canGoForward: Boolean) {
        val cleanTitle = title?.trim().orEmpty()
        this.title = if (cleanTitle.isNotEmpty()) "$cleanTitle \u2014 $WINDOW_TITLE" else WINDOW_TITLE
        backBtn?.let { b ->
            b.isEnabled = canGoBack
            b.alpha = if (canGoBack) 1.0f else 0.4f
        }
        fwdBtn?.let { b ->
            b.isEnabled = canGoForward
            b.alpha = if (canGoForward) 1.0f else 0.4f
        }
        val input = urlInput
        if (input != null && !input.hasFocus() && !updatingUrlProgrammatically) {
            updatingUrlProgrammatically = true
            try {
                input.setText(url ?: "")
            } finally {
                updatingUrlProgrammatically = false
            }
        }
    }

    override fun onShowFileChooser(
        callback: ValueCallback<Array<Uri>>?,
        params: WebChromeClient.FileChooserParams?,
    ): Boolean {
        filePathCallback?.onReceiveValue(null)
        filePathCallback = callback
        return try {
            val intent = params?.createIntent() ?: Intent(Intent.ACTION_GET_CONTENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type = "*/*"
            }
            @Suppress("DEPRECATION")
            startActivityForResult(intent, REQUEST_FILE_CHOOSER)
            true
        } catch (_: Exception) {
            filePathCallback = null
            false
        }
    }

    @Deprecated("Deprecated in Android API 30")
    @Suppress("OVERRIDE_DEPRECATION", "DEPRECATION")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode == REQUEST_FILE_CHOOSER) {
            val cb = filePathCallback
            filePathCallback = null
            if (cb != null) {
                val results = WebChromeClient.FileChooserParams.parseResult(resultCode, data)
                cb.onReceiveValue(results)
            }
            return
        }
        @Suppress("DEPRECATION")
        super.onActivityResult(requestCode, resultCode, data)
    }

    companion object {
        const val WINDOW_TITLE = "Paragrav Browser"
        private const val REQUEST_FILE_CHOOSER = 2001
        private const val PRESSED_SCALE = 0.94f
        private const val PRESS_ANIM_MS = 60L
        private const val RELEASE_ANIM_MS = 140L
        private val RELEASE_INTERPOLATOR = DecelerateInterpolator()
    }
}
