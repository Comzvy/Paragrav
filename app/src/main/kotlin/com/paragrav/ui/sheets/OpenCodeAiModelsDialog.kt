package com.paragrav.ui.sheets

import android.annotation.SuppressLint
import android.app.Activity
import android.app.Dialog
import android.content.Context
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Build
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowManager
import android.webkit.ConsoleMessage
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import com.paragrav.bridge.AndroidBridge
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.engine.opencode.OpenCodeSupervisor
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeManager
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.File
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Isolated full-screen WebView dialog hosting the full-featured Paragrav
 * "AI Models & API Keys" modal (`ai_models_menu.js`) when the OpenCode engine
 * is active.
 *
 * Security & synchronization invariants:
 * - Binds the existing [AndroidBridge] instance (zero new `@JavascriptInterface`
 *   methods) ONLY inside this isolated dialog WebView, never in the OpenCode SPA.
 * - Blocks external network navigation and remote requests via `shouldInterceptRequest`.
 * - Supports Back-key dismissal and replays Light/Dark/System + Ambient theme CSS.
 * - On dismissal, immediately syncs `opencode.json` and triggers OpenCode upstream
 *   reload + OpenCode WebView card summary refresh.
 */
object OpenCodeAiModelsDialog {

    private const val MODAL_ORIGIN = "https://paragrav-ai-modal.local/"
    private const val SCRIPT_URL = MODAL_ORIGIN + "ai_models_menu.js"

    @Volatile
    private var activeDialog: Dialog? = null

    @JvmStatic
    fun isShowing(): Boolean = activeDialog?.isShowing == true

    @JvmStatic
    fun dismissActive() {
        try {
            activeDialog?.dismiss()
        } catch (_: Throwable) {
        }
        activeDialog = null
    }

    @JvmStatic
    @SuppressLint("SetJavaScriptEnabled")
    fun show(
        activity: Activity,
        bridge: AndroidBridge,
        themeManager: ThemeManager?,
        onClosed: (() -> Unit)? = null
    ): Boolean {
        if (activity.isFinishing || activity.isDestroyed) return false
        if (isShowing()) {
            return true
        }
        val appCtx = activity.applicationContext ?: activity
        val isDark = resolveIsDark(appCtx, themeManager)
        val bgColor = if (isDark) Color.parseColor("#131314") else Color.parseColor("#FBF9F7")

        val dialog = Dialog(activity, android.R.style.Theme_Black_NoTitleBar_Fullscreen)
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setCancelable(true)
        dialog.setCanceledOnTouchOutside(false)

        val root = FrameLayout(activity).apply {
            setBackgroundColor(bgColor)
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
        }

        val webView = WebView(activity)
        webView.setBackgroundColor(bgColor)
        webView.layoutParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT,
            ViewGroup.LayoutParams.MATCH_PARENT
        )
        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            cacheMode = WebSettings.LOAD_NO_CACHE
            databaseEnabled = true
            setSupportZoom(false)
            builtInZoomControls = false
            displayZoomControls = false
        }
        webView.isFocusable = true
        webView.isFocusableInTouchMode = true

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.KITKAT && com.paragrav.BuildConfig.DEBUG) {
            WebView.setWebContentsDebuggingEnabled(true)
        }

        webView.addJavascriptInterface(bridge, "Android")

        val changed = AtomicBoolean(false)
        val dismissedOnce = AtomicBoolean(false)
        fun finalizeDismiss() {
            if (dismissedOnce.compareAndSet(false, true)) {
                try { webView.stopLoading() } catch (_: Throwable) {}
                try { webView.removeJavascriptInterface("Android") } catch (_: Throwable) {}
                try { webView.destroy() } catch (_: Throwable) {}
                if (activeDialog === dialog) activeDialog = null
                try {
                    Thread({
                        if (OpenCodePrefs.isAutoSyncByok(appCtx) || changed.get()) {
                            try {
                                OpenCodeSupervisor.syncConfigForContext(appCtx)
                            } catch (_: Throwable) {}
                        }
                        EngineManager.reloadOpenCodeUpstreamAsync()
                    }, "OpenCodeAiSync").apply {
                        isDaemon = true
                        start()
                    }
                } catch (_: Throwable) {}
                try { onClosed?.invoke() } catch (_: Throwable) {}
            }
        }
        dialog.setOnDismissListener { finalizeDismiss() }

        val aiScriptBytes: ByteArray? = loadAiModelsScript(appCtx)
        val ambient = AmbientThemePrefs.load(appCtx)
        val isAmbient = ambient.enabled

        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                return true
            }

            @Suppress("OverridingDeprecatedMember")
            override fun shouldOverrideUrlLoading(view: WebView?, url: String?): Boolean {
                return true
            }

            override fun shouldInterceptRequest(
                view: WebView?,
                request: WebResourceRequest?
            ): WebResourceResponse? {
                val url = request?.url?.toString().orEmpty()
                if (url.startsWith(SCRIPT_URL)) {
                    val bytes = aiScriptBytes ?: ByteArray(0)
                    return WebResourceResponse(
                        "application/javascript",
                        "UTF-8",
                        200,
                        "OK",
                        mapOf(
                            "Cache-Control" to "no-store",
                            "Access-Control-Allow-Origin" to "*"
                        ),
                        ByteArrayInputStream(bytes)
                    )
                }
                if (url.startsWith(MODAL_ORIGIN) || url.startsWith("data:")) {
                    return null
                }
                return WebResourceResponse(
                    "text/plain",
                    "UTF-8",
                    403,
                    "Blocked",
                    emptyMap(),
                    ByteArrayInputStream(ByteArray(0))
                )
            }
        }

        webView.webChromeClient = object : WebChromeClient() {
            override fun onCloseWindow(window: WebView?) {
                dialog.dismiss()
            }

            override fun onConsoleMessage(consoleMessage: ConsoleMessage?): Boolean {
                val msg = consoleMessage?.message().orEmpty()
                if (msg.startsWith("__PARAGRAV_AI_MODAL_SAVED__")) {
                    changed.set(true)
                    return true
                }
                if (msg.startsWith("__PARAGRAV_AI_MODAL_CLOSE__")) {
                    dialog.dismiss()
                    return true
                }
                return super.onConsoleMessage(consoleMessage)
            }
        }

        val html = buildModalHtml(
            bridgeToken = bridge.getBlobBridgeToken(),
            isDark = isDark,
            ambientEnabled = isAmbient,
            ambientLight = ambient.isLightMode,
            ambientColor = if (isAmbient) ambient.color else "",
            scriptUrl = SCRIPT_URL
        )

        dialog.setOnKeyListener { _, keyCode, event ->
            if (keyCode == KeyEvent.KEYCODE_BACK && event.action == KeyEvent.ACTION_UP) {
                val js = "(function(){try{" +
                    "if(window.__agAiModels&&typeof window.__agAiModels.closeModal==='function'){" +
                    "var m=document.querySelector('.agy-ai-backdrop,.agy-ai-modal');" +
                    "if(m){window.__agAiModels.closeModal();return 'closed';}" +
                    "}if(typeof window.__agHandleBackPress==='function'&&window.__agHandleBackPress()){return 'handled';}" +
                    "}catch(e){}return 'dismiss';})()"
                webView.evaluateJavascript(js) { res ->
                    val clean = res?.trim()?.trim('"') ?: ""
                    if (clean == "dismiss") {
                        dialog.dismiss()
                    }
                }
                return@setOnKeyListener true
            }
            false
        }

        root.addView(webView)
        dialog.setContentView(root)
        dialog.window?.apply {
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                setDecorFitsSystemWindows(false)
            }
        }
        activeDialog = dialog
        dialog.show()
        webView.loadDataWithBaseURL(MODAL_ORIGIN, html, "text/html", "UTF-8", null)
        return true
    }

    private fun resolveIsDark(context: Context, themeManager: ThemeManager?): Boolean {
        val ambient = AmbientThemePrefs.load(context)
        if (ambient.enabled) return !ambient.isLightMode
        val tm = themeManager ?: ThemeManager(context.applicationContext)
        return tm.isDark() || tm.getTheme() != "light"
    }

    private fun loadAiModelsScript(appCtx: android.content.Context): ByteArray? {
        try {
            appCtx.assets.open("web/generated/patches/ai_models_menu.js").use { return it.readBytes() }
        } catch (_: Throwable) {
        }
        try {
            val f1 = File(appCtx.filesDir, "web/generated/patches/ai_models_menu.js")
            if (f1.isFile) return f1.readBytes()
            val f2 = File(appCtx.filesDir, "web/patches/ai_models_menu.js")
            if (f2.isFile) return f2.readBytes()
        } catch (_: Throwable) {
        }
        return null
    }

    private fun buildModalHtml(
        bridgeToken: String,
        isDark: Boolean,
        ambientEnabled: Boolean,
        ambientLight: Boolean,
        ambientColor: String,
        scriptUrl: String
    ): String {
        val safeToken = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(bridgeToken))
        val safeAmbientColor = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(ambientColor))
        val themeAttr = if (isDark) "dark" else "light"
        val ambientAttr = if (ambientEnabled) {
            val modeAttr = if (ambientLight) "light" else "dark"
            " data-agy-ambient=\"true\" data-agy-ambient-mode=\"$modeAttr\" style=\"--agy-amb-color:${escapeAttr(ambientColor)}\""
        } else {
            ""
        }
        return """
<!doctype html>
<html lang="en" class="$themeAttr" data-theme="$themeAttr" data-agy-theme="$themeAttr" data-agy-custom-theme="false"$ambientAttr>
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover, maximum-scale=1.0, interactive-widget=resizes-content" />
  <meta http-equiv="Content-Security-Policy" content="default-src 'self' data: blob: 'unsafe-inline' 'unsafe-eval'; img-src 'self' data: blob: https:; connect-src 'none'; frame-src 'none'; object-src 'none';" />
  <style>
    :root, html.light {
      --background: #FBF9F7;
      --card: #FFFFFF;
      --card-border: #E5E5EA;
      --border: #E5E5EA;
      --foreground: #111111;
      --muted-foreground: #6E6E73;
      --primary: #3185FF;
      --primary-foreground: #FFFFFF;
      --secondary: rgba(17, 17, 17, 0.06);
      --secondary-foreground: #18181B;
      --text-xs: 11.5px;
      --text-sm: 13px;
      --text-base: 14.5px;
      color-scheme: light;
      background-color: #FBF9F7;
      color: #111111;
    }
    html.dark, html[data-theme="dark"] {
      --background: #131314;
      --card: #1E1F20;
      --card-border: rgba(255, 255, 255, 0.12);
      --border: rgba(255, 255, 255, 0.12);
      --foreground: #E3E3E3;
      --muted-foreground: #9AA0A6;
      --primary: #8AB4F8;
      --primary-foreground: #062E6F;
      --secondary: rgba(255, 255, 255, 0.08);
      --secondary-foreground: #F2F2F2;
      color-scheme: dark;
      background-color: #131314;
      color: #E3E3E3;
    }
    html[data-agy-ambient="true"] {
      --background: #03050C;
      --card: rgba(13, 19, 44, 0.72);
      --card-border: rgba(170, 190, 255, 0.18);
      --border: rgba(170, 190, 255, 0.18);
      --foreground: #F5F7FF;
      --muted-foreground: rgba(214, 224, 248, 0.72);
      --primary: var(--agy-amb-color, #3185FF);
      --primary-foreground: #FFFFFF;
      --secondary: rgba(80, 120, 255, 0.16);
      --secondary-foreground: #EAF0FF;
      background-color: #03050C;
      color: #F5F7FF;
    }
    html[data-agy-ambient="true"][data-agy-ambient-mode="light"] {
      --background: #F6F8FC;
      --card: rgba(255, 255, 255, 0.86);
      --card-border: rgba(38, 74, 217, 0.16);
      --border: rgba(38, 74, 217, 0.16);
      --foreground: #0B132B;
      --muted-foreground: rgba(45, 58, 92, 0.72);
      --primary: var(--agy-amb-color, #3185FF);
      --primary-foreground: #FFFFFF;
      --secondary: rgba(38, 74, 217, 0.08);
      --secondary-foreground: #0B132B;
      background-color: #F6F8FC;
      color: #0B132B;
    }
    html, body {
      margin: 0; padding: 0; width: 100%; height: 100%;
      background: var(--background); color: var(--foreground);
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, system-ui, sans-serif;
      overflow: hidden;
      -webkit-font-smoothing: antialiased;
    }
    #paragrav-ai-modal-root { width: 100%; height: 100%; overflow: auto; }
  </style>
</head>
<body data-agy-theme="$themeAttr">
  <div id="paragrav-ai-modal-root"></div>
  <script>
    (function () {
      window.__AG_NATIVE_BRIDGE_TOKEN__ = $safeToken;
      window.__AG_AMBIENT_THEME__ = { enabled: $ambientEnabled, mode: "${if (ambientLight) "light" else "dark"}", color: $safeAmbientColor };
      window.__APP_CONFIG__ = { isRemoteControl: false, theme: "$themeAttr" };
      window.__AG_HOST_THEME__ = "$themeAttr";
      window.__AG_RESOLVED_THEME__ = "$themeAttr";
      window.__AG_SYSTEM_THEME__ = "$themeAttr";
      window.AndroidBridge = window.Android;
      window.__agCloseSelectPicker = window.__agCloseSelectPicker || function () {};
    })();
  </script>
  <script src="$scriptUrl"></script>
  <script>
    (function () {
      if (!window.__agOrchestratorBridge) {
        var ORCH_KEY = 'paragrav.opencode.orchestrator.v1';
        function readOrchPrefs() {
          try {
            var raw = localStorage.getItem(ORCH_KEY);
            if (!raw) return { enabled: false, plannerValue: 0, executorValue: 0 };
            var p = JSON.parse(raw);
            return {
              enabled: !!p.enabled,
              plannerValue: Number(p.plannerValue || 0),
              executorValue: Number(p.executorValue || 0)
            };
          } catch (_) { return { enabled: false, plannerValue: 0, executorValue: 0 }; }
        }
        function writeOrchPrefs(next) {
          try { localStorage.setItem(ORCH_KEY, JSON.stringify(next)); } catch (_) {}
        }
        function readCfgSafe() {
          try {
            var tok = window.__AG_NATIVE_BRIDGE_TOKEN__ || '';
            if (window.Android && typeof window.Android.getAiConfig === 'function') {
              var raw = window.Android.getAiConfig(tok);
              if (raw) return JSON.parse(raw);
            }
          } catch (_) {}
          return { enabled: false, profiles: [], providers: [] };
        }
        window.__agOrchestratorBridge = {
          getState: function () {
            var prefs = readOrchPrefs();
            var cfg = readCfgSafe();
            var list = [];
            var seen = {};
            var src = Array.isArray(cfg.profiles) ? cfg.profiles : [];
            src.forEach(function (p) {
              if (!p || p.enabled === false) return;
              var pid = p.id || p.name || '';
              if (!pid || seen[pid]) return;
              seen[pid] = true;
              var isByok = true;
              var nm = p.name || p.providerId || pid;
              list.push({
                value: 1000 + list.length,
                label: nm,
                modelId: pid,
                isByok: isByok,
                effort: '',
                defaultEffort: ''
              });
            });
            var pick = list[0] || null;
            return {
              available: list.length > 0,
              hybridEnabled: prefs.enabled,
              isOrchestratorSelected: prefs.enabled,
              selectedModelId: pick ? pick.modelId : '',
              selectedModelLabel: prefs.enabled ? (pick ? pick.label : 'Hybrid Orchestrator') : '',
              planners: list,
              executors: list,
              plannerValue: prefs.plannerValue,
              executorValue: prefs.executorValue,
              effectivePlanner: list.find(function (o) { return o.value === prefs.plannerValue; }) || pick,
              effectiveExecutor: list.find(function (o) { return o.value === prefs.executorValue; }) || pick,
              savedHybrid: prefs.enabled ? { plannerValue: prefs.plannerValue, executorValue: prefs.executorValue } : null
            };
          },
          setHybridEnabled: function (enabled, plannerValue, executorValue) {
            var cur = readOrchPrefs();
            cur.enabled = !!enabled;
            if (plannerValue !== undefined) cur.plannerValue = Number(plannerValue || 0);
            if (executorValue !== undefined) cur.executorValue = Number(executorValue || 0);
            writeOrchPrefs(cur);
            try { console.log('__PARAGRAV_AI_MODAL_SAVED__' + JSON.stringify(cur)); } catch (_) {}
            return Promise.resolve(true);
          },
          setDefault: function () { return window.__agOrchestratorBridge.setHybridEnabled(false, 0, 0); },
          setModels: function (pv, ev) { return window.__agOrchestratorBridge.setHybridEnabled(true, pv, ev); },
          selectOrchestrator: function () { return true; }
        };
      }

      // Watch for Save & Apply or Close inside the modal to mark dirty & notify native.
      var savedMarked = false;
      window.addEventListener('agy:ai-config-changed', function () {
        savedMarked = true;
        try { console.log('__PARAGRAV_AI_MODAL_SAVED__'); } catch (_) {}
      });
      document.addEventListener('click', function (ev) {
        var t = ev && ev.target;
        if (!t || typeof t.closest !== 'function') return;
        var saveBtn = t.closest('button');
        if (saveBtn && /save\s*&\s*apply/i.test((saveBtn.textContent || '').trim())) {
          savedMarked = true;
          setTimeout(function () {
            try { console.log('__PARAGRAV_AI_MODAL_SAVED__'); } catch (_) {}
          }, 120);
        }
      }, true);

      function openModalNow() {
        if (typeof window.__agOpenAiModelsModal === 'function') {
          window.__agOpenAiModelsModal();
          var closeWatch = setInterval(function () {
            var modal = document.querySelector('.agy-ai-backdrop,.agy-ai-modal');
            if (!modal) {
              clearInterval(closeWatch);
              setTimeout(function () {
                if (!document.querySelector('.agy-ai-backdrop,.agy-ai-modal')) {
                  try { console.log('__PARAGRAV_AI_MODAL_CLOSE__' + (savedMarked ? '1' : '0')); } catch (_) {}
                }
              }, 600);
            }
          }, 350);
        } else {
          var root = document.getElementById('paragrav-ai-modal-root');
          if (root) root.textContent = 'Unable to load AI Models & API Keys interface.';
        }
      }
      if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', openModalNow, { once: true });
      } else {
        openModalNow();
      }
    })();
  </script>
</body>
</html>
        """.trimIndent()
    }

    private fun escapeAttr(s: String): String {
        return s.replace("&", "&amp;").replace("\"", "&quot;").replace("<", "&lt;").replace(">", "&gt;")
    }
}
