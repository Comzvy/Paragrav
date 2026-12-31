(function () {
  "use strict";
  if (window.__OC_ANDROID_BOOTED__) return;
  window.__OC_ANDROID_BOOTED__ = true;

  var boot = (window.__PARAGRAV_OC_BOOT__ && typeof window.__PARAGRAV_OC_BOOT__ === "object")
    ? window.__PARAGRAV_OC_BOOT__
    : {};
  var isDesktopHost = boot.platform === "windows";

  // Seed host system/resolved theme from buildBootJson() and shim matchMedia('(prefers-color-scheme: ...)')
  // so Android WebView on targetSdk 28 follows real OS night mode.
  var bootSystemTheme = (boot.systemTheme === "dark" || boot.systemTheme === "light")
    ? boot.systemTheme
    : ((boot.resolvedTheme === "dark" || boot.resolvedTheme === "light") ? boot.resolvedTheme : "light");
  var bootResolvedTheme = (boot.resolvedTheme === "dark" || boot.resolvedTheme === "light")
    ? boot.resolvedTheme
    : bootSystemTheme;
  window.__AG_SYSTEM_THEME__ = window.__AG_SYSTEM_THEME__ || bootSystemTheme;
  window.__AG_RESOLVED_THEME__ = window.__AG_RESOLVED_THEME__ || bootResolvedTheme;

  var ocSystemThemeListeners = [];
  var origMatchMedia = window.matchMedia ? window.matchMedia.bind(window) : null;
  function getOcSystemDark() {
    return window.__AG_SYSTEM_THEME__ === "dark";
  }
  function removeOcSystemThemeListener(entry) {
    var idx = ocSystemThemeListeners.indexOf(entry);
    if (idx !== -1) ocSystemThemeListeners.splice(idx, 1);
  }
  function findOcSystemThemeListener(mql, cb) {
    for (var i = 0; i < ocSystemThemeListeners.length; i++) {
      var entry = ocSystemThemeListeners[i];
      if (!entry.isOnchange && entry.mql === mql && entry.cb === cb) return i;
    }
    return -1;
  }
  function makeSchemeMql(query, wantsDark) {
    var mediaStr = String(query || "");
    var onchangeHandler = null;
    var onchangeEntry = null;
    var mql = {
      media: mediaStr,
      get matches() {
        var dark = getOcSystemDark();
        return wantsDark ? dark : !dark;
      },
      get onchange() {
        return onchangeHandler;
      },
      set onchange(fn) {
        if (onchangeEntry) {
          removeOcSystemThemeListener(onchangeEntry);
          onchangeEntry = null;
        }
        onchangeHandler = typeof fn === "function" ? fn : null;
        if (onchangeHandler) {
          onchangeEntry = { mql: mql, wantsDark: wantsDark, cb: onchangeHandler, isOnchange: true };
          ocSystemThemeListeners.push(onchangeEntry);
        }
      },
      addListener: function (cb) {
        if (typeof cb === "function" && findOcSystemThemeListener(mql, cb) === -1) {
          ocSystemThemeListeners.push({ mql: mql, wantsDark: wantsDark, cb: cb, isOnchange: false });
        }
      },
      removeListener: function (cb) {
        var idx = findOcSystemThemeListener(mql, cb);
        if (idx !== -1) ocSystemThemeListeners.splice(idx, 1);
      },
      addEventListener: function (type, cb) {
        if (type === "change") mql.addListener(cb);
      },
      removeEventListener: function (type, cb) {
        if (type === "change") mql.removeListener(cb);
      },
      dispatchEvent: function () { return true; }
    };
    return mql;
  }
  window.matchMedia = function (query) {
    var q = String(query || "").toLowerCase();
    if (q.indexOf("prefers-color-scheme") !== -1) {
      if (q.indexOf("dark") !== -1) return makeSchemeMql(query, true);
      if (q.indexOf("light") !== -1) return makeSchemeMql(query, false);
    }
    if (origMatchMedia) return origMatchMedia(query);
    return {
      media: String(query || ""),
      matches: false,
      onchange: null,
      addListener: function () {},
      removeListener: function () {},
      addEventListener: function () {},
      removeEventListener: function () {},
      dispatchEvent: function () { return true; }
    };
  };

  function enginePost(action, payload) {
    var headers = { "Content-Type": "application/json" };
    if (boot.bridgeToken) {
      headers["X-Paragrav-Bridge-Token"] = String(boot.bridgeToken);
    }
    return fetch("/__paragrav_engine/" + action, {
      method: "POST",
      credentials: "include",
      cache: "no-store",
      headers: headers,
      body: JSON.stringify(payload || {})
    }).then(function (r) {
      return r.json().catch(function () {
        return { ok: r.ok, status: r.status };
      }).then(function (data) {
        if (!data || typeof data !== "object") data = {};
        if (typeof data.status !== "number") data.status = r.status;
        if (!r.ok && typeof data.ok !== "boolean") data.ok = false;
        return data;
      });
    }).catch(function (err) {
      return { ok: false, error: (err && err.message) ? String(err.message) : "network_error" };
    });
  }

  function loadScriptOnce(src, attrName) {
    return new Promise(function (resolve, reject) {
      var existing = document.querySelector("script[" + attrName + '="1"]');
      if (existing) {
        if (existing.getAttribute("data-loaded") === "1") {
          resolve();
          return;
        }
        existing.addEventListener("load", function () { resolve(); }, { once: true });
        existing.addEventListener("error", function () { reject(new Error("Failed to load " + src)); }, { once: true });
        return;
      }
      var s = document.createElement("script");
      s.src = src;
      s.setAttribute(attrName, "1");
      s.addEventListener("load", function () {
        s.setAttribute("data-loaded", "1");
        resolve();
      }, { once: true });
      s.addEventListener("error", function () {
        reject(new Error("Failed to load " + src));
      }, { once: true });
      (document.head || document.documentElement).appendChild(s);
    });
  }

  function ensureDesktopParagravScripts(kind) {
    var bridgeReady = (window.Android && typeof window.Android.desktopMinimize === "function")
      ? Promise.resolve()
      : loadScriptOnce("/__paragrav_assets/desktop-bridge.js", "data-oc-desktop-bridge");
    return bridgeReady.then(function () {
      if (kind === "aiModels") {
        if (typeof window.__agOpenAiModelsModal === "function") return;
        return loadScriptOnce("/__paragrav_opencode/ai_models_menu.js", "data-oc-ai-models-script");
      }
      if (kind === "engine") {
        if (window.__agEngineSwitcher && typeof window.__agEngineSwitcher.openModal === "function") return;
        return loadScriptOnce("/__paragrav_opencode/engine_switcher.js", "data-oc-engine-switcher-script");
      }
    });
  }

  function openDesktopParagravModal(kind) {
    return ensureDesktopParagravScripts(kind).then(function () {
      if (kind === "engine") {
        if (window.__agEngineSwitcher && typeof window.__agEngineSwitcher.openModal === "function") {
          window.__agEngineSwitcher.openModal();
          return true;
        }
      } else if (kind === "aiModels") {
        if (typeof window.__agOpenAiModelsModal === "function") {
          window.__agOpenAiModelsModal();
          return true;
        }
      }
      return false;
    }).catch(function (err) {
      showOcToast(tr("Failed to open panel", "Gagal membuka panel") + (err && err.message ? " (" + err.message + ")" : ""));
      return false;
    });
  }

  // Unregister & neutralize any Workbox ServiceWorker so WebView always gets fresh local assets
  try {
    if (navigator.serviceWorker) {
      if (typeof navigator.serviceWorker.getRegistrations === "function") {
        navigator.serviceWorker.getRegistrations().then(function (regs) {
          regs.forEach(function (r) { r.unregister(); });
        }).catch(function () {});
      }
      navigator.serviceWorker.register = function () {
        return Promise.resolve({
          scope: "/",
          active: null,
          installing: null,
          waiting: null,
          unregister: function () { return Promise.resolve(true); },
          update: function () { return Promise.resolve(); },
          addEventListener: function () {},
          removeEventListener: function () {}
        });
      };
    }
    if (window.caches && typeof window.caches.keys === "function") {
      window.caches.keys().then(function (keys) {
        keys.forEach(function (k) { window.caches.delete(k); });
      }).catch(function () {});
    }
  } catch (e) {}

  // Bidirectional RTL writing & LTR code/terminal isolation stylesheet
  function installBidiRtlStyles() {
    try {
      if (document.getElementById("oc-android-bidi-styles")) return;
      var style = document.createElement("style");
      style.id = "oc-android-bidi-styles";
      style.textContent = [
        'textarea, [contenteditable="true"], [role="textbox"], [data-slot="composer-input"], .composer textarea {',
        "  unicode-bidi: plaintext;",
        "  text-align: start;",
        "}",
        '.markdown p, .markdown li, .markdown blockquote, [data-component="markdown"] p, [data-component="markdown"] li, [data-slot="message-text"] p {',
        "  unicode-bidi: plaintext;",
        "  text-align: start;",
        "}",
        'pre, code, .xterm, .xterm-screen, .xterm-viewport, [data-component="code"], [data-component="diff"], input.directory-picker-input {',
        "  direction: ltr;",
        "  unicode-bidi: isolate;",
        "}",
        ".paragrav-oc-settings-card {",
        "  margin-top: 12px;",
        "  padding: 12px 14px;",
        "  border-radius: 10px;",
        "  border: 1px solid var(--v2-border-border-base, rgba(128,128,128,0.22));",
        "  background: var(--v2-surface-surface-base, rgba(128,128,128,0.06));",
        "  display: flex;",
        "  flex-direction: column;",
        "  gap: 8px;",
        "}",
        ".paragrav-oc-settings-row {",
        "  display: flex;",
        "  flex-wrap: wrap;",
        "  align-items: center;",
        "  gap: 8px;",
        "}",
        ".paragrav-oc-ai-card {",
        "  margin-top: 12px;",
        "  padding: 14px 16px;",
        "  border-radius: 16px;",
        "  border: 1px solid var(--v2-border-border-base, rgba(128,128,128,0.22));",
        "  background: var(--v2-surface-surface-base, rgba(128,128,128,0.06));",
        "  display: flex;",
        "  flex-direction: column;",
        "  align-items: flex-start;",
        "  gap: 8px;",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "}",
        ".paragrav-oc-ai-title {",
        "  font-size: 15px;",
        "  font-weight: 700;",
        "  line-height: 1.25;",
        "  color: var(--v2-text-text-base, #f2f2f7);",
        "}",
        ".paragrav-oc-ai-desc {",
        "  font-size: 12.5px;",
        "  line-height: 1.4;",
        "  color: var(--v2-text-text-secondary, rgba(235,235,245,0.72));",
        "}",
        ".paragrav-oc-ai-btn {",
        "  appearance: none;",
        "  border: 0;",
        "  border-radius: 999px;",
        "  background: #3185ff;",
        "  color: #ffffff;",
        "  font: inherit;",
        "  font-size: 13px;",
        "  font-weight: 600;",
        "  padding: 9px 16px;",
        "  cursor: pointer;",
        "  line-height: 1.2;",
        "}",
        ".paragrav-oc-ai-btn:active { transform: scale(0.97); }",
        "html[data-color-scheme='light'] .paragrav-oc-ai-card {",
        "  background: rgba(255,255,255,0.92);",
        "  border-color: rgba(0,0,0,0.12);",
        "}",
        "html[data-color-scheme='light'] .paragrav-oc-ai-title {",
        "  color: #111111;",
        "}",
        "html[data-color-scheme='light'] .paragrav-oc-ai-desc {",
        "  color: #6E6E73;",
        "}",
        "html[data-color-scheme='light'] .paragrav-oc-ai-btn {",
        "  background: #3185ff;",
        "  color: #ffffff;",
        "}",
        ".paragrav-oc-manage-btn {",
        "  appearance: none;",
        "  border: 0;",
        "  background: transparent;",
        "  color: #3185ff;",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "  font-size: 13px;",
        "  font-weight: 600;",
        "  line-height: 1.2;",
        "  padding: 6px 10px;",
        "  margin-left: auto;",
        "  border-radius: 8px;",
        "  flex-shrink: 0;",
        "  cursor: pointer;",
        "  white-space: nowrap;",
        "  user-select: none;",
        "  -webkit-user-select: none;",
        "  touch-action: manipulation;",
        "  -webkit-tap-highlight-color: transparent;",
        "  pointer-events: auto !important;",
        "  position: relative;",
        "  z-index: 10;",
        "}",
        ".paragrav-oc-manage-btn:active { background: rgba(49,133,255,0.14); }",
        "html[data-color-scheme='light'] .paragrav-oc-manage-btn { color: #2563eb; }",
        ".paragrav-oc-toast {",
        "  position: fixed;",
        "  left: 50%;",
        "  bottom: calc(env(safe-area-inset-bottom, 0px) + 28px);",
        "  transform: translateX(-50%);",
        "  z-index: 2147483647;",
        "  background: rgba(24,24,27,0.94);",
        "  color: #f4f4f5;",
        "  padding: 9px 14px;",
        "  border-radius: 10px;",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "  font-size: 12.5px;",
        "  font-weight: 500;",
        "  max-width: calc(100vw - 32px);",
        "  text-align: center;",
        "  pointer-events: none;",
        "  box-shadow: 0 6px 20px rgba(0,0,0,0.3);",
        "}",
        "#agy-oc-win-controls {",
        "  position: fixed;",
        "  top: 0;",
        "  right: 0;",
        "  height: 36px;",
        "  display: flex;",
        "  align-items: stretch;",
        "  z-index: 2147483000;",
        "  -webkit-app-region: no-drag;",
        "}",
        "#agy-oc-switch-bar {",
        "  position: fixed;",
        "  top: 5px;",
        "  right: 140px;",
        "  height: 26px;",
        "  display: flex;",
        "  align-items: center;",
        "  gap: 6px;",
        "  z-index: 2147483000;",
        "  -webkit-app-region: no-drag;",
        "}",
        "#agy-oc-switch-bar.agy-oc-switch-native {",
        "  right: 12px;",
        "}",
        ".agy-oc-switch-btn {",
        "  appearance: none;",
        "  display: inline-flex;",
        "  align-items: center;",
        "  gap: 5px;",
        "  height: 26px;",
        "  padding: 0 10px;",
        "  border-radius: 999px;",
        "  border: 1px solid rgba(255,255,255,0.16);",
        "  background: rgba(39,39,42,0.88);",
        "  color: #f4f4f5;",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "  font-size: 11.5px;",
        "  font-weight: 600;",
        "  line-height: 1;",
        "  cursor: pointer;",
        "  white-space: nowrap;",
        "  box-shadow: 0 1px 4px rgba(0,0,0,0.16);",
        "}",
        ".agy-oc-switch-btn:hover { background: rgba(63,63,70,0.96); border-color: rgba(49,133,255,0.6); }",
        ".agy-oc-switch-btn:disabled { opacity: 0.6; cursor: wait; }",
        "html[data-color-scheme='light'] .agy-oc-switch-btn {",
        "  background: rgba(255,255,255,0.94);",
        "  color: #18181b;",
        "  border-color: rgba(0,0,0,0.14);",
        "  box-shadow: 0 1px 3px rgba(0,0,0,0.08);",
        "}",
        "html[data-color-scheme='light'] .agy-oc-switch-btn:hover { background: #ffffff; border-color: rgba(49,133,255,0.65); color: #1d4ed8; }",
        ".paragrav-oc-picker-switch {",
        "  display: flex;",
        "  align-items: center;",
        "  justify-content: space-between;",
        "  gap: 8px;",
        "  margin-top: 10px;",
        "  padding: 10px 12px;",
        "  border-top: 1px solid var(--v2-border-border-base, rgba(128,128,128,0.22));",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "}",
        ".paragrav-oc-picker-switch-label {",
        "  font-size: 12px;",
        "  color: var(--v2-text-text-secondary, rgba(128,128,128,0.9));",
        "}",
        ".paragrav-oc-picker-switch-actions {",
        "  display: flex;",
        "  align-items: center;",
        "  gap: 6px;",
        "  flex-shrink: 0;",
        "}",
        "#agy-oc-win-controls .agy-oc-win-btn {",
        "  width: 44px;",
        "  border: 0;",
        "  background: transparent;",
        "  color: rgba(244,244,245,0.88);",
        "  display: inline-flex;",
        "  align-items: center;",
        "  justify-content: center;",
        "  cursor: pointer;",
        "  padding: 0;",
        "}",
        "#agy-oc-win-controls .agy-oc-win-btn:hover { background: rgba(255,255,255,0.1); }",
        "#agy-oc-win-controls .agy-oc-win-btn-close:hover { background: #e81123; color: #ffffff; }",
        "html[data-color-scheme='light'] #agy-oc-win-controls .agy-oc-win-btn { color: rgba(24,24,27,0.88); }",
        "html[data-color-scheme='light'] #agy-oc-win-controls .agy-oc-win-btn:hover { background: rgba(0,0,0,0.08); }",
        "html[data-color-scheme='light'] #agy-oc-win-controls .agy-oc-win-btn-close:hover { background: #e81123; color: #ffffff; }",
        "#agy-oc-win-drag-strip {",
        "  position: fixed;",
        "  top: 0;",
        "  left: 0;",
        "  right: 132px;",
        "  height: 8px;",
        "  z-index: 2147482999;",
        "  cursor: default;",
        "}"
      ].join("\n");
      (document.head || document.documentElement).appendChild(style);
    } catch (e) {}
  }

  var RTL_LOCALES = { ar: 1, he: 1, ur: 1, pa: 1, fa: 1, dv: 1 };

  function seedInitialHostLocaleOnce() {
    try {
      var stored = localStorage.getItem("opencode.global.dat:language");
      if (stored) {
        var parsed = JSON.parse(stored);
        if (parsed && typeof parsed.locale === "string" && parsed.locale) {
          if (RTL_LOCALES[parsed.locale]) {
            document.documentElement.lang = parsed.locale;
            document.documentElement.dir = "rtl";
          }
          return;
        }
      }
      var hostLoc = typeof boot.hostLocale === "string" ? boot.hostLocale.trim() : "";
      if (!hostLoc) return;
      localStorage.setItem("opencode.global.dat:language", JSON.stringify({ locale: hostLoc }));
      document.cookie = "oc_locale=" + encodeURIComponent(hostLoc) + "; Path=/; Max-Age=31536000; SameSite=Lax";
      document.documentElement.lang = hostLoc;
      document.documentElement.dir = RTL_LOCALES[hostLoc] ? "rtl" : "ltr";
    } catch (e) {}
  }

  installBidiRtlStyles();
  seedInitialHostLocaleOnce();

  // Touch Menu -> Modal Dialog Ghost-Click Shield for Android WebView + Kobalte
  (function installMenuToDialogGhostClickShield() {
    var lastMenuReleaseTs = 0;
    var armedOverlays = typeof WeakSet === "function" ? new WeakSet() : null;
    var MENU_ITEM_SEL =
      '[data-component="menu-v2-item"], [role="menuitem"], [role="menuitemcheckbox"], [role="menuitemradio"]';

    function isMenuItemTarget(target) {
      var el = target && target.nodeType === 1 ? target : target && target.parentElement;
      return !!(el && typeof el.closest === "function" && el.closest(MENU_ITEM_SEL));
    }

    function getDirectOverlayTarget(target) {
      var el = target && target.nodeType === 1 ? target : target && target.parentElement;
      if (!el || typeof el.matches !== "function") return null;
      return el.matches('[data-component="dialog-overlay"], [data-dialog-backdrop]') ? el : null;
    }

    document.addEventListener("pointerup", function (ev) {
      if (isMenuItemTarget(ev.target)) lastMenuReleaseTs = Date.now();
    }, true);

    document.addEventListener("pointerdown", function (ev) {
      var overlay = getDirectOverlayTarget(ev.target);
      if (!overlay) return;
      if (Date.now() - lastMenuReleaseTs < 420) {
        if (ev.cancelable) ev.preventDefault();
        ev.stopPropagation();
        if (typeof ev.stopImmediatePropagation === "function") ev.stopImmediatePropagation();
        return;
      }
      if (armedOverlays) armedOverlays.add(overlay);
      else overlay.setAttribute("data-oc-backdrop-armed", "1");
    }, true);

    ["mousedown", "mouseup", "click"].forEach(function (type) {
      document.addEventListener(type, function (ev) {
        var overlay = getDirectOverlayTarget(ev.target);
        if (!overlay) return;
        var isMenuGhostWindow = Date.now() - lastMenuReleaseTs < 450;
        var sawPressOnOverlay = armedOverlays
          ? armedOverlays.has(overlay)
          : overlay.getAttribute("data-oc-backdrop-armed") === "1";
        if (isMenuGhostWindow || !sawPressOnOverlay) {
          ev.preventDefault();
          ev.stopPropagation();
          if (typeof ev.stopImmediatePropagation === "function") ev.stopImmediatePropagation();
        }
      }, true);
    });
  })();

  // Route guard & default workspace seeding (matching OpenCode Android v2.6.4)
  var origReplaceState = history.replaceState;
  var origPushState = history.pushState;

  function isRecognizedOpenCodeV2Route(pathname) {
    var segs = String(pathname || "/").split("/").filter(Boolean);
    if (segs.length === 0) return true;
    var first = segs[0];
    if (
      first === "settings" ||
      first === "connect" ||
      first === "components" ||
      first === "new-session" ||
      first === "automations"
    ) {
      return true;
    }
    if (first === "server" && segs.length >= 4 && (segs[2] === "session" || segs[2] === "automations")) {
      return true;
    }
    if (segs.length >= 2 && (segs[1] === "session" || segs[1] === "automations")) {
      return true;
    }
    return false;
  }

  function normalizeInvalidRouteBeforeMount() {
    try {
      var curPath = window.location.pathname || "/";
      if (!isRecognizedOpenCodeV2Route(curPath)) {
        origReplaceState.call(history, null, "", "/");
      }
    } catch (e) {}
  }

  function makeDraftUuid() {
    try {
      if (window.crypto && typeof window.crypto.randomUUID === "function") {
        return window.crypto.randomUUID();
      }
      if (window.crypto && typeof window.crypto.getRandomValues === "function") {
        var b = new Uint8Array(16);
        window.crypto.getRandomValues(b);
        b[6] = (b[6] & 0x0f) | 0x40;
        b[8] = (b[8] & 0x3f) | 0x80;
        var hex = [];
        for (var i = 0; i < 16; i++) {
          hex.push((b[i] < 16 ? "0" : "") + b[i].toString(16));
        }
        return (
          hex.slice(0, 4).join("") + "-" +
          hex.slice(4, 6).join("") + "-" +
          hex.slice(6, 8).join("") + "-" +
          hex.slice(8, 10).join("") + "-" +
          hex.slice(10, 16).join("")
        );
      }
    } catch (e) {}
    return "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(/[xy]/g, function (c) {
      var r = (Math.random() * 16) | 0;
      var v = c === "x" ? r : (r & 0x3) | 0x8;
      return v.toString(16);
    });
  }

  function isLoopbackOrigin(url) {
    return typeof url === "string" && /^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(url);
  }

  function seedDefaultWorkspaceOnce() {
    try {
      var workspaceDir = (typeof boot.activeWorkspace === "string" && boot.activeWorkspace.trim())
        || (typeof boot.defaultWorkspace === "string" && boot.defaultWorkspace.trim())
        || (isDesktopHost ? "" : "/storage/emulated/0/Documents/Paragrav");
      if (!workspaceDir) return;
      var fallbackFrom = (typeof boot.fallbackFromWorkspace === "string" && boot.fallbackFromWorkspace.trim())
        ? boot.fallbackFromWorkspace.trim()
        : "";
      var currentOrigin = window.location.origin;

      // Keep persisted local loopback tabs aligned with current proxy port and migrate missing workspace paths
      var rawTabs = localStorage.getItem("opencode.window.browser.dat:tabs");
      var parsedTabs = null;
      if (rawTabs) {
        try { parsedTabs = JSON.parse(rawTabs); } catch (e) { parsedTabs = null; }
        if (Array.isArray(parsedTabs) && parsedTabs.length > 0) {
          var tabsRewritten = false;
          parsedTabs.forEach(function (t) {
            if (!t) return;
            if (isLoopbackOrigin(t.server) && t.server !== currentOrigin) {
              t.server = currentOrigin;
              tabsRewritten = true;
            }
            if (fallbackFrom && t.directory === fallbackFrom) {
              t.directory = workspaceDir;
              tabsRewritten = true;
            }
          });
          if (tabsRewritten) {
            localStorage.setItem("opencode.window.browser.dat:tabs", JSON.stringify(parsedTabs));
          }
        }
      }
      var rawRecent = localStorage.getItem("opencode.window.browser.dat:tabs.recent");
      if (rawRecent) {
        try {
          var parsedRecent = JSON.parse(rawRecent);
          var recentRewritten = false;
          if (parsedRecent && parsedRecent.target) {
            if (isLoopbackOrigin(parsedRecent.target.server) && parsedRecent.target.server !== currentOrigin) {
              parsedRecent.target.server = currentOrigin;
              recentRewritten = true;
            }
            if (fallbackFrom && parsedRecent.target.directory === fallbackFrom) {
              parsedRecent.target.directory = workspaceDir;
              recentRewritten = true;
            }
          }
          if (recentRewritten) {
            localStorage.setItem("opencode.window.browser.dat:tabs.recent", JSON.stringify(parsedRecent));
          }
        } catch (e) {}
      }

      // Register default workspace and prune missing fallback workspace so New Session opens cleanly
      var seededKey = "__paragrav_oc_ws_seeded_v1:" + workspaceDir;
      if (localStorage.getItem(seededKey) !== "1" || fallbackFrom) {
        var rawServer = localStorage.getItem("opencode.global.dat:server");
        var serverObj = null;
        try { serverObj = rawServer ? JSON.parse(rawServer) : null; } catch (e) { serverObj = null; }
        if (!serverObj || typeof serverObj !== "object") {
          serverObj = {
            list: [],
            hidden: {},
            lastProjectID: {},
            usedProjectIDs: {},
            closedProjectIDs: {},
            hostnames: {},
            projects: {}
          };
        }
        serverObj.projects = serverObj.projects || {};
        var legacyLocal = Array.isArray(serverObj.projects.local)
          ? serverObj.projects.local.slice()
          : [];
        if (fallbackFrom) {
          legacyLocal = legacyLocal.filter(function (p) { return !(p && p.worktree === fallbackFrom); });
        }
        if (!legacyLocal.some(function (p) { return p && p.worktree === workspaceDir; })) {
          legacyLocal.push({ worktree: workspaceDir });
        }
        serverObj.projects.local = legacyLocal;
        localStorage.setItem("opencode.global.dat:server", JSON.stringify(serverObj));
        localStorage.setItem(seededKey, "1");
        fetch("/api/location?location%5Bdirectory%5D=" + encodeURIComponent(workspaceDir), {
          credentials: "include"
        }).catch(function () {});
      }

      // First launch: open straight into the classic New Session screen
      if (localStorage.getItem("__paragrav_oc_first_chat_v1") !== "1") {
        localStorage.setItem("__paragrav_oc_first_chat_v1", "1");
        if (!Array.isArray(parsedTabs) || parsedTabs.length === 0) {
          var draftId = makeDraftUuid();
          var initialDraft = {
            type: "draft",
            draftID: draftId,
            server: currentOrigin,
            directory: workspaceDir
          };
          localStorage.setItem("opencode.window.browser.dat:tabs", JSON.stringify([initialDraft]));
          localStorage.setItem(
            "opencode.window.browser.dat:tabs.recent",
            JSON.stringify({
              key: "draft:" + draftId,
              target: { server: currentOrigin, directory: workspaceDir }
            })
          );
          var draftRoute = "/new-session?draftId=" + encodeURIComponent(draftId);
          localStorage.setItem("opencode.pwa.last-route", draftRoute);
          if ((window.location.pathname || "/") === "/" && !window.location.search) {
            origReplaceState.call(history, null, "", draftRoute);
          }
        }
      }
    } catch (e) {}
  }

  history.replaceState = function () {
    var r = origReplaceState.apply(this, arguments);
    scheduleNativeUiSync();
    return r;
  };
  history.pushState = function () {
    var r = origPushState.apply(this, arguments);
    scheduleNativeUiSync();
    return r;
  };
  window.addEventListener("popstate", function () {
    normalizeInvalidRouteBeforeMount();
    scheduleNativeUiSync();
  });

  normalizeInvalidRouteBeforeMount();
  seedDefaultWorkspaceOnce();

  // Seed initial host theme before SolidJS mounts to avoid flash
  var initialSchemePref = "";
  try {
    var existingScheme = localStorage.getItem("opencode-color-scheme") || "";
    initialSchemePref = existingScheme;
    var hostHint = boot.hostTheme;
    if (!existingScheme && (hostHint === "dark" || hostHint === "light")) {
      localStorage.setItem("opencode-color-scheme", hostHint);
      initialSchemePref = hostHint;
    }
    var effectiveScheme = (existingScheme === "dark" || existingScheme === "light")
      ? existingScheme
      : ((hostHint === "dark" || hostHint === "light") ? hostHint : window.__AG_SYSTEM_THEME__);
    if (effectiveScheme !== "dark" && effectiveScheme !== "light") {
      effectiveScheme = getOcSystemDark() ? "dark" : "light";
    }
    document.documentElement.dataset.colorScheme = effectiveScheme;
    document.documentElement.style.colorScheme = effectiveScheme;
    document.documentElement.style.backgroundColor = effectiveScheme === "dark" ? "#080808" : "#fafafa";
  } catch (e) {}

  // Dismiss Paragrav native splash once OpenCode's SolidJS #root mounts
  var uiSignaled = false;
  var safetyReadyTimer = null;
  function signalUiReady() {
    if (uiSignaled) return;
    uiSignaled = true;
    if (safetyReadyTimer !== null) {
      clearTimeout(safetyReadyTimer);
      safetyReadyTimer = null;
    }
    enginePost("ready", {});
  }

  function checkRootReady() {
    var root = document.getElementById("root");
    if (root && root.childNodes && root.childNodes.length > 0) {
      if (safetyReadyTimer !== null) {
        clearTimeout(safetyReadyTimer);
        safetyReadyTimer = null;
      }
      requestAnimationFrame(function () {
        requestAnimationFrame(signalUiReady);
      });
      return true;
    }
    return false;
  }

  // Bi-directional theme sync (OpenCode <-> Paragrav Android status/nav bars)
  var lastSyncedVisual = window.__AG_RESOLVED_THEME__ || "";
  var lastSyncedPref = initialSchemePref || boot.hostTheme || "system";
  function syncHostTheme() {
    try {
      var visual = document.documentElement.dataset.colorScheme;
      if (visual !== "dark" && visual !== "light") {
        visual = window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
      }
      var pref = localStorage.getItem("opencode-color-scheme") || "system";
      if (visual !== lastSyncedVisual || pref !== lastSyncedPref) {
        lastSyncedVisual = visual;
        lastSyncedPref = pref;
        enginePost("theme", { mode: pref, visual: visual });
      }
    } catch (e) {}
  }

  window.__agOnSystemThemeChanged = function () {
    try {
      var dark = getOcSystemDark();
      var snapshot = ocSystemThemeListeners.slice();
      for (var i = 0; i < snapshot.length; i++) {
        var entry = snapshot[i];
        if (ocSystemThemeListeners.indexOf(entry) === -1) continue;
        var matches = entry.wantsDark ? dark : !dark;
        var ev = {
          type: "change",
          matches: matches,
          media: entry.mql.media,
          target: entry.mql,
          currentTarget: entry.mql
        };
        try {
          entry.cb.call(entry.mql, ev);
        } catch (e) {}
      }
      var pref = "";
      try { pref = localStorage.getItem("opencode-color-scheme") || ""; } catch (e) {}
      if (!pref || pref === "system") {
        var nextScheme = dark ? "dark" : "light";
        document.documentElement.dataset.colorScheme = nextScheme;
        document.documentElement.style.colorScheme = nextScheme;
        document.documentElement.style.backgroundColor = nextScheme === "dark" ? "#080808" : "#fafafa";
      }
      syncHostTheme();
    } catch (e) {}
  };

  try {
    var themeObs = new MutationObserver(syncHostTheme);
    themeObs.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-color-scheme", "data-theme", "class", "lang", "dir"]
    });
  } catch (e) {}

  // Background resume guard (reconnects /api/event SSE & /api/pty WS after Android Doze)
  function refreshAiModelsCard() {
    enginePost("aiSummary", {}).then(function (res) {
      if (!res || typeof res.summaryText !== "string") return;
      var nodes = document.querySelectorAll('[data-paragrav-oc-ai-summary="1"]');
      for (var i = 0; i < nodes.length; i++) {
        if (nodes[i].textContent !== res.summaryText) {
          nodes[i].textContent = res.summaryText;
        }
      }
    });
  }

  window.__agRefreshOpenCodeAiCard = function () {
    refreshAiModelsCard();
    var reload = function () {
      try {
        fetch("/api/location/reload", {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/json" },
          body: "{}"
        }).catch(function () {});
      } catch (e) {}
    };
    if (isDesktopHost) {
      enginePost("syncConfig", {}).then(reload, reload);
      return;
    }
    reload();
  };

  function onHostResume() {
    try {
      window.dispatchEvent(new Event("online"));
      window.dispatchEvent(new Event("focus"));
      syncHostTheme();
      refreshAiModelsCard();
    } catch (e) {}
  }
  window.addEventListener("oc:host-resume", onHostResume);
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "visible") onHostResume();
  });

  // Android back press handler: dismiss open OpenCode dialogs/menus first
  window.__agHandleBackPress = function () {
    try {
      var closeBtn = document.querySelector(
        '[data-component="dialog"] [data-slot="dialog-close-button"], ' +
        '[role="dialog"] button[aria-label="Close"], ' +
        '[role="dialog"] button[aria-label="Tutup"]'
      );
      if (closeBtn) {
        closeBtn.click();
        return true;
      }
      var overlay = document.querySelector('[data-component="dialog-overlay"], [data-dialog-backdrop]');
      if (overlay) {
        document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true }));
        return true;
      }
      if (window.location.pathname && window.location.pathname.indexOf("/settings") === 0) {
        window.history.back();
        return true;
      }
    } catch (e) {}
    return false;
  };

  function detectUiLang() {
    try {
      var docLang = (document.documentElement.lang || "").toLowerCase();
      if (docLang.indexOf("id") === 0) return "id";
      if (docLang.indexOf("ar") === 0) return "ar";
      if (docLang.indexOf("es") === 0) return "es";
      var rawStored = localStorage.getItem("opencode.global.dat:language");
      if (rawStored) {
        var loc = String((JSON.parse(rawStored) || {}).locale || "").toLowerCase();
        if (loc === "id" || loc === "ar" || loc === "es") return loc;
      }
      var navLang = (navigator.language || "").toLowerCase();
      if (navLang.indexOf("id") === 0) return "id";
      if (navLang.indexOf("ar") === 0) return "ar";
      if (navLang.indexOf("es") === 0) return "es";
    } catch (e) {}
    return "en";
  }

  function tr(en, id) {
    return detectUiLang() === "id" ? id : en;
  }

  function createNativeButton(label, variant, size, disabled, onClick) {
    var btn = document.createElement("button");
    btn.type = "button";
    btn.setAttribute("data-component", "button-v2");
    btn.setAttribute("data-size", size || "small");
    btn.setAttribute("data-variant", variant || "secondary");
    if (disabled) {
      btn.disabled = true;
      btn.setAttribute("aria-busy", "true");
    }
    var span = document.createElement("span");
    span.textContent = label;
    btn.appendChild(span);
    btn.addEventListener("click", onClick);
    return btn;
  }

  function buildAiModelsCardNode() {
    var aiCard = document.createElement("div");
    aiCard.className = "paragrav-oc-ai-card";
    aiCard.setAttribute("data-paragrav-ai-card", "1");

    var aiTitle = document.createElement("div");
    aiTitle.className = "paragrav-oc-ai-title";
    aiTitle.textContent = "AI Models & API Keys";
    aiCard.appendChild(aiTitle);

    var aiDesc = document.createElement("div");
    aiDesc.className = "paragrav-oc-ai-desc";
    aiDesc.setAttribute("data-paragrav-oc-ai-summary", "1");
    aiDesc.textContent = "Loading AI profiles…";
    aiCard.appendChild(aiDesc);

    var manageKeysBtn = document.createElement("button");
    manageKeysBtn.type = "button";
    manageKeysBtn.className = "paragrav-oc-ai-btn";
    manageKeysBtn.textContent = tr("Manage Keys", "Kelola API Key");
    manageKeysBtn.addEventListener("click", function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      if (isDesktopHost) {
        openDesktopParagravModal("aiModels").then(function () {
          refreshAiModelsCard();
        });
        return;
      }
      enginePost("openAiModelsSheet", {}).then(function () {
        refreshAiModelsCard();
      });
    });
    aiCard.appendChild(manageKeysBtn);
    return aiCard;
  }

  // Native Paragrav Engine card inside OpenCode Settings (zero foreign floating buttons)
  function mountParagravSettingsCard() {
    var target = document.querySelector(".settings-about-details")
      || document.querySelector(".settings-tab-header");
    if (!target) return;
    var parent = target.classList && target.classList.contains("settings-about-details")
      ? target
      : (target.parentElement || target);

    if (!parent.querySelector('[data-paragrav-ai-card="1"]')) {
      var aiCard = buildAiModelsCardNode();
      if (target.classList && target.classList.contains("settings-about-details")) {
        target.appendChild(aiCard);
      } else if (target.nextSibling) {
        parent.insertBefore(aiCard, target.nextSibling);
      } else {
        parent.appendChild(aiCard);
      }
      refreshAiModelsCard();
    }

    if (parent.querySelector('[data-paragrav-engine-card="1"]')) return;

    var card = document.createElement("div");
    card.className = "paragrav-oc-settings-card";
    card.setAttribute("data-paragrav-engine-card", "1");

    var title = document.createElement("div");
    title.style.fontWeight = "600";
    title.style.fontSize = "13px";
    title.textContent = "Paragrav Engine";
    card.appendChild(title);

    var desc = document.createElement("div");
    desc.style.fontSize = "12px";
    desc.style.opacity = "0.75";
    desc.textContent = tr(
      "Running OpenCode native UI inside Paragrav. Switch back to Antigravity or re-sync BYOK/MCP anytime.",
      "Menjalankan UI asli OpenCode di dalam Paragrav. Beralih kembali ke Antigravity atau sinkronkan ulang BYOK/MCP kapan saja."
    );
    card.appendChild(desc);

    var row = document.createElement("div");
    row.className = "paragrav-oc-settings-row";

    var switchBtn = createNativeButton(
      tr("Switch to Antigravity", "Pindah ke Antigravity"),
      "submit",
      "small",
      false,
      function () {
        switchBtn.disabled = true;
        enginePost("switch", { engine: "antigravity" }).then(function (res) {
          if (isDesktopHost) {
            if (res && res.ok) {
              window.location.href = "/";
            } else {
              switchBtn.disabled = false;
              showOcToast((res && res.error) || tr("Switch failed", "Gagal berpindah engine"));
            }
          }
        });
      }
    );
    row.appendChild(switchBtn);

    var syncBtn = createNativeButton(
      tr("Sync BYOK & MCP", "Sinkron BYOK & MCP"),
      "secondary",
      "small",
      false,
      function () {
        var oldText = syncBtn.textContent;
        syncBtn.disabled = true;
        enginePost("syncConfig", {}).then(function (res) {
          syncBtn.disabled = false;
          var span = syncBtn.querySelector("span") || syncBtn;
          span.textContent = res && res.ok ? tr("Synced", "Tersinkron") : tr("Sync failed", "Gagal sinkron");
          setTimeout(function () { span.textContent = oldText; }, 2200);
        });
      }
    );
    row.appendChild(syncBtn);

    var manageBtn = createNativeButton(
      tr("Engine Sheet", "Panel Engine"),
      "ghost",
      "small",
      false,
      function () {
        if (isDesktopHost) {
          openDesktopParagravModal("engine");
          return;
        }
        enginePost("openEngineSheet", {});
      }
    );
    row.appendChild(manageBtn);

    card.appendChild(row);
    if (target.classList && target.classList.contains("settings-about-details")) {
      target.appendChild(card);
    } else if (target.nextSibling) {
      parent.insertBefore(card, target.nextSibling);
    } else {
      parent.appendChild(card);
    }
  }

  // Enhanced OpenCode DirectoryPickerDialog: quick jump to /storage/emulated/0
  function navigateDirectoryPickerTo(picker, targetPath) {
    if (!picker || !targetPath) return false;
    var inp = picker.querySelector("input.directory-picker-input") || picker.querySelector('input[role="combobox"]');
    if (!inp) return false;
    try {
      var normalized = targetPath;
      if (isDesktopHost && /^[a-zA-Z]:[\\/]/.test(targetPath)) {
        normalized = targetPath.replace(/[\\/]+$/, "") + "\\";
      } else {
        normalized = targetPath === "/" ? "/" : targetPath.replace(/\/+$/, "") + "/";
      }
      var setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value");
      if (setter && setter.set) setter.set.call(inp, normalized);
      else inp.value = normalized;
      inp.dispatchEvent(new Event("input", { bubbles: true }));
      inp.dispatchEvent(new KeyboardEvent("keydown", {
        key: "Enter",
        code: "Enter",
        keyCode: 13,
        which: 13,
        bubbles: true,
        cancelable: true
      }));
      return true;
    } catch (e) {
      return false;
    }
  }

  function mountDirectoryPickerAndroidActions() {
    var picker = document.querySelector(".directory-picker");
    if (!picker) return;
    var submitBtn = picker.querySelector('button[data-variant="contrast"]');
    if (submitBtn && /archivo|file|ملف/i.test(submitBtn.textContent || "")) return;
    var actions =
      picker.querySelector(".directory-picker-actions") ||
      picker.querySelector('[data-slot="dialog-footer"]') ||
      (submitBtn && submitBtn.parentElement);
    if (!actions || actions.querySelector('[data-oc-android-dir-btn="1"]')) return;

    var extPath = isDesktopHost
      ? ((typeof boot.activeWorkspace === "string" && boot.activeWorkspace.trim()) || (typeof boot.defaultWorkspace === "string" && boot.defaultWorkspace.trim()) || "")
      : "/storage/emulated/0";
    if (!extPath) return;
    var storageBtn = createNativeButton(
      isDesktopHost ? tr("Workspace", "Workspace") : tr("Storage", "Penyimpanan"),
      "ghost",
      "normal",
      false,
      function (ev) {
        ev.preventDefault();
        navigateDirectoryPickerTo(picker, extPath);
      }
    );
    storageBtn.setAttribute("data-oc-android-dir-btn", "1");
    actions.insertBefore(storageBtn, actions.firstChild);

    if (!isDesktopHost && !picker.hasAttribute("data-oc-storage-defaulted")) {
      picker.setAttribute("data-oc-storage-defaulted", "1");
      setTimeout(function () {
        var curPicker = document.querySelector(".directory-picker");
        if (!curPicker) return;
        var inp = curPicker.querySelector("input.directory-picker-input") || curPicker.querySelector('input[role="combobox"]');
        var sel =
          curPicker.querySelector(".directory-picker-selection-text") ||
          curPicker.querySelector('.directory-picker-breadcrumb[aria-current="location"]');
        var selTxt = sel ? (sel.textContent || "").trim() : "";
        if ((!inp || !inp.value) && (!selTxt || selTxt === "~" || selTxt.indexOf("/data/user/") === 0)) {
          navigateDirectoryPickerTo(curPicker, extPath);
        }
      }, 180);
    }
  }

  function dismissOpenCodeNativeDialog() {
    try {
      var closeBtn = document.querySelector(
        '[data-component="dialog"] [data-slot="dialog-close-button"], ' +
        '[role="dialog"] button[aria-label="Close"], ' +
        '[role="dialog"] button[aria-label="Tutup"]'
      );
      if (closeBtn) {
        closeBtn.click();
        return;
      }
      var overlay = document.querySelector('[data-component="dialog-overlay"], [data-dialog-backdrop]');
      if (overlay) {
        document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true }));
      }
    } catch (e) {}
  }

  var toastTimer = null;
  function showOcToast(msg) {
    try {
      var existing = document.querySelector('[data-paragrav-oc-toast="1"]');
      if (existing && existing.parentNode) existing.parentNode.removeChild(existing);
      var el = document.createElement("div");
      el.className = "paragrav-oc-toast";
      el.setAttribute("data-paragrav-oc-toast", "1");
      el.textContent = String(msg || "");
      (document.body || document.documentElement).appendChild(el);
      if (toastTimer !== null) clearTimeout(toastTimer);
      toastTimer = setTimeout(function () {
        if (el.parentNode) el.parentNode.removeChild(el);
        toastTimer = null;
      }, 2800);
    } catch (e) {}
  }

  var lastManageActivateTs = 0;
  function activateManageTrigger(btn) {
    var now = Date.now();
    if (now - lastManageActivateTs < 500) return;
    lastManageActivateTs = now;

    var baseLabel = tr("Manage", "Kelola");
    if (btn && btn.isConnected) {
      btn.style.opacity = "";
      btn.textContent = tr("Opening…", "Membuka…");
    }

    if (isDesktopHost) {
      dismissOpenCodeNativeDialog();
      openDesktopParagravModal("engine").then(function () {
        if (btn && btn.isConnected) btn.textContent = baseLabel;
      });
      return;
    }

    enginePost("openEngineSheet", {}).then(function (res) {
      if (btn && btn.isConnected) {
        btn.textContent = baseLabel;
      }
      if (res && res.ok) {
        dismissOpenCodeNativeDialog();
        return;
      }
      var detail = "";
      if (res && typeof res.status === "number" && res.status > 0) detail = "HTTP " + res.status;
      else if (res && res.error) detail = String(res.error);
      showOcToast(
        tr("Failed to open Engine menu", "Gagal membuka menu Engine") +
        (detail ? " (" + detail + ")" : "")
      );
    });
  }

  function findManageBtnAtEvent(ev) {
    try {
      var t = ev && ev.target;
      var el = t && t.nodeType === 1 ? t : (t && t.parentElement);
      if (el && typeof el.closest === "function") {
        var direct = el.closest('[data-paragrav-manage-btn="1"]');
        if (direct) return direct;
      }
      var pt = null;
      if (ev && ev.changedTouches && ev.changedTouches.length > 0) {
        pt = ev.changedTouches[0];
      } else if (ev && ev.touches && ev.touches.length > 0) {
        pt = ev.touches[0];
      } else if (ev && typeof ev.clientX === "number" && typeof ev.clientY === "number") {
        pt = ev;
      }
      if (!pt) return null;
      var x = pt.clientX;
      var y = pt.clientY;
      var btns = document.querySelectorAll('[data-paragrav-manage-btn="1"]');
      var pad = 12;
      for (var i = 0; i < btns.length; i++) {
        var b = btns[i];
        var r = b.getBoundingClientRect();
        if (!r || r.width <= 0 || r.height <= 0) continue;
        if (x >= r.left - pad && x <= r.right + pad && y >= r.top - pad && y <= r.bottom + pad) {
          return b;
        }
      }
    } catch (e) {}
    return null;
  }

  function getEventPoint(ev) {
    if (ev && ev.changedTouches && ev.changedTouches.length > 0) {
      return { x: ev.changedTouches[0].clientX, y: ev.changedTouches[0].clientY };
    }
    if (ev && ev.touches && ev.touches.length > 0) {
      return { x: ev.touches[0].clientX, y: ev.touches[0].clientY };
    }
    if (ev && typeof ev.clientX === "number" && typeof ev.clientY === "number") {
      return { x: ev.clientX, y: ev.clientY };
    }
    return null;
  }

  function stopEventHard(e) {
    if (!e) return;
    if (e.cancelable) e.preventDefault();
    e.stopPropagation();
    if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
  }

  var manageCaptureInstalled = false;
  function installManageCaptureInterceptor() {
    if (manageCaptureInstalled) return;
    manageCaptureInstalled = true;
    var pending = null;

    function clearPending() {
      if (pending && pending.btn) {
        try { pending.btn.style.opacity = ""; } catch (e) {}
      }
      pending = null;
    }

    function onPressStart(e) {
      var btn = findManageBtnAtEvent(e);
      if (!btn) return;
      var pt = getEventPoint(e);
      pending = {
        btn: btn,
        x: pt ? pt.x : 0,
        y: pt ? pt.y : 0,
        moved: false,
        ts: Date.now()
      };
      try { btn.style.opacity = "0.45"; } catch (err) {}
      e.stopPropagation();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
    }

    function onPressMove(e) {
      if (!pending) return;
      var pt = getEventPoint(e);
      if (!pt) return;
      var dx = pt.x - pending.x;
      var dy = pt.y - pending.y;
      if (dx * dx + dy * dy > 16 * 16) {
        pending.moved = true;
        try { pending.btn.style.opacity = ""; } catch (err) {}
      }
    }

    function onPressEnd(e) {
      if (pending && pending.moved) {
        clearPending();
        return;
      }
      var match = pending && (Date.now() - pending.ts < 800) ? pending.btn : null;
      var targetBtn = match || findManageBtnAtEvent(e);
      if (!targetBtn) {
        clearPending();
        return;
      }
      stopEventHard(e);
      clearPending();
      activateManageTrigger(targetBtn);
    }

    function onClickCapture(e) {
      var btn = findManageBtnAtEvent(e);
      if (!btn) return;
      stopEventHard(e);
      activateManageTrigger(btn);
    }

    window.addEventListener("touchstart", onPressStart, true);
    window.addEventListener("touchmove", onPressMove, true);
    window.addEventListener("touchend", onPressEnd, true);
    window.addEventListener("touchcancel", clearPending, true);
    window.addEventListener("pointerdown", onPressStart, true);
    window.addEventListener("pointermove", onPressMove, true);
    window.addEventListener("pointerup", onPressEnd, true);
    window.addEventListener("pointercancel", clearPending, true);
    window.addEventListener("mousedown", onPressStart, true);
    window.addEventListener("mouseup", onPressEnd, true);
    window.addEventListener("click", onClickCapture, true);
  }

  function buildManageTrigger(isInsideButton) {
    installManageCaptureInterceptor();
    var btn = document.createElement(isInsideButton ? "span" : "button");
    if (!isInsideButton) btn.type = "button";
    btn.className = "paragrav-oc-manage-btn";
    btn.setAttribute("data-paragrav-manage-btn", "1");
    btn.setAttribute("role", "button");
    btn.setAttribute("tabindex", "0");
    btn.textContent = tr("Manage", "Kelola");
    btn.addEventListener("keydown", function (e) {
      if (e && (e.key === "Enter" || e.key === " ")) {
        stopEventHard(e);
        activateManageTrigger(btn);
      }
    });
    return btn;
  }

  function findParagravByokHeaderRow(container) {
    if (!container || typeof container.querySelectorAll !== "function") return null;
    var candidates = container.querySelectorAll("span, div, button, p, h1, h2, h3, h4, label");
    var labelEl = null;
    for (var i = 0; i < candidates.length; i++) {
      var el = candidates[i];
      if (!el || isInsideInjectedNode(el)) continue;
      if (el.querySelector && el.querySelector('[data-paragrav-manage-btn="1"]')) return null;
      var txt = (el.textContent || "").trim();
      if (txt === "Paragrav BYOK") {
        // Pick the deepest (smallest) element holding exact text "Paragrav BYOK"
        var hasExactChild = false;
        if (el.children) {
          for (var j = 0; j < el.children.length; j++) {
            if (((el.children[j].textContent || "").trim()) === "Paragrav BYOK") {
              hasExactChild = true;
              break;
            }
          }
        }
        if (!hasExactChild) {
          labelEl = el;
          break;
        }
      }
    }
    if (!labelEl) return null;

    var headerBtn = labelEl.closest && labelEl.closest('button, [role="button"]');
    var row = (headerBtn && container.contains(headerBtn)) ? headerBtn : labelEl.parentElement;
    if (!row || !container.contains(row)) return null;
    if (row.querySelector && row.querySelector('[data-paragrav-manage-btn="1"]')) return null;
    return {
      row: row,
      isInsideButton: !!(row.matches && row.matches('button, [role="button"]'))
    };
  }

  function switchBackToAntigravity(triggerBtn) {
    if (triggerBtn) {
      triggerBtn.disabled = true;
      var lbl = triggerBtn.querySelector("span") || triggerBtn;
      lbl.textContent = tr("Switching…", "Beralih…");
    }
    enginePost("switch", { engine: "antigravity" }).then(function (res) {
      if (res && res.ok) {
        if (isDesktopHost) {
          window.location.href = "/";
        }
        return;
      }
      if (triggerBtn && triggerBtn.isConnected) {
        triggerBtn.disabled = false;
        var restoreLbl = triggerBtn.querySelector("span") || triggerBtn;
        restoreLbl.textContent = tr("Antigravity", "Antigravity");
      }
      showOcToast((res && res.error) || tr("Failed to switch back to Antigravity", "Gagal beralih kembali ke Antigravity"));
    });
  }

  function buildAntigravitySwitchBarButton() {
    var btn = document.createElement("button");
    btn.type = "button";
    btn.className = "agy-oc-switch-btn";
    btn.setAttribute("data-paragrav-switch-ag", "1");
    btn.setAttribute("data-testid", "opencode-switch-antigravity-btn");
    btn.title = tr("Switch back to Antigravity engine", "Beralih kembali ke engine Antigravity");
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("width", "12");
    svg.setAttribute("height", "12");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "2.2");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    var path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("d", "M12 2L14.8 9.2L22 12L14.8 14.8L12 22L9.2 14.8L2 12L9.2 9.2Z");
    svg.appendChild(path);
    var span = document.createElement("span");
    span.textContent = tr("Antigravity", "Antigravity");
    btn.appendChild(svg);
    btn.appendChild(span);
    btn.addEventListener("click", function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      switchBackToAntigravity(btn);
    });
    return btn;
  }

  function isModelPickerDialog(container) {
    if (!container) return false;
    var text = container.textContent || "";
    if (text.indexOf("Select model") !== -1 || text.indexOf("Pilih model") !== -1) return true;
    if (text.indexOf("Free models provided by OpenCode") !== -1) return true;
    if (container.querySelector('input[placeholder*="Search models" i], input[placeholder*="Cari model" i]')) return true;
    return false;
  }

  function mountModelPickerEngineSection() {
    if (!document.body) return;
    var containers = document.querySelectorAll(
      '[data-slot="dialog-content"], [data-slot="popover-content"], ' +
      '[data-component="popover-content"], [role="dialog"], [data-component="dialog"]'
    );
    for (var i = 0; i < containers.length; i++) {
      var container = containers[i];
      if (!container || isInsideInjectedNode(container)) continue;
      if (container.querySelector(".directory-picker")) continue;
      if (container.querySelector('[data-paragrav-manage-btn="1"], [data-paragrav-picker-switch="1"]')) continue;
      var hasByok = (container.textContent || "").indexOf("Paragrav BYOK") !== -1;
      var isPicker = isModelPickerDialog(container);
      if (!hasByok && !isPicker) continue;

      var found = hasByok ? findParagravByokHeaderRow(container) : null;
      if (found) {
        var row = found.row;
        if (row.style && !row.style.display) {
          row.style.display = "flex";
          row.style.alignItems = "center";
        }
        row.appendChild(buildManageTrigger(found.isInsideButton));
        continue;
      }

      if (isPicker && (isDesktopHost || !hasByok)) {
        var footer = document.createElement("div");
        footer.className = "paragrav-oc-picker-switch";
        footer.setAttribute("data-paragrav-picker-switch", "1");

        var label = document.createElement("span");
        label.className = "paragrav-oc-picker-switch-label";
        label.textContent = tr("Engine: OpenCode", "Engine: OpenCode");
        footer.appendChild(label);

        var actWrap = document.createElement("div");
        actWrap.className = "paragrav-oc-picker-switch-actions";

        var agBtn = createNativeButton(
          tr("Switch to Antigravity", "Pindah ke Antigravity"),
          "submit",
          "small",
          false,
          function (ev) {
            ev.preventDefault();
            ev.stopPropagation();
            dismissOpenCodeNativeDialog();
            switchBackToAntigravity(agBtn);
          }
        );
        agBtn.setAttribute("data-paragrav-switch-ag", "1");
        actWrap.appendChild(agBtn);

        if (isDesktopHost) {
          var engBtn = createNativeButton(
            tr("Manage", "Kelola"),
            "secondary",
            "small",
            false,
            function (ev) {
              ev.preventDefault();
              ev.stopPropagation();
              dismissOpenCodeNativeDialog();
              openDesktopParagravModal("engine");
            }
          );
          actWrap.appendChild(engBtn);
        }

        footer.appendChild(actWrap);
        container.appendChild(footer);
      }
    }
  }

  var syncScheduled = false;
  function scheduleNativeUiSync() {
    if (syncScheduled) return;
    syncScheduled = true;
    requestAnimationFrame(function () {
      syncScheduled = false;
      installBidiRtlStyles();
      mountModelPickerEngineSection();
      if (document.querySelector(".settings-about-details") || document.querySelector(".settings-tab-header")) {
        mountParagravSettingsCard();
      }
      if (document.querySelector(".directory-picker")) {
        mountDirectoryPickerAndroidActions();
      }
    });
  }

  function isInsideInjectedNode(node) {
    if (!node) return false;
    var el = node.nodeType === 1 ? node : node.parentElement;
    if (!el || typeof el.closest !== "function") return false;
    return !!el.closest("[data-paragrav-engine-card], [data-paragrav-ai-card], [data-paragrav-manage-btn], [data-paragrav-picker-switch], [data-oc-android-dir-btn], #agy-oc-switch-bar");
  }

  function hasActionableMutation(mutations) {
    for (var i = 0; i < mutations.length; i++) {
      var m = mutations[i];
      if (!m || isInsideInjectedNode(m.target)) continue;
      if (m.type === "childList" && m.addedNodes && m.addedNodes.length > 0) {
        for (var j = 0; j < m.addedNodes.length; j++) {
          var node = m.addedNodes[j];
          if (node && node.nodeType === 1 && !isInsideInjectedNode(node)) {
            var cls = typeof node.className === "string" ? node.className : "";
            if (
              cls.indexOf("settings") !== -1 ||
              cls.indexOf("dialog") !== -1 ||
              cls.indexOf("directory-picker") !== -1 ||
              (node.matches && node.matches('[role="dialog"], [data-component="dialog"], [data-slot="dialog-content"], [data-component="popover-content"], [data-slot="popover-content"], input[placeholder*="Search models" i], input[placeholder*="Cari model" i]')) ||
              (node.querySelector && node.querySelector('.settings-about-details, .settings-tab-header, .directory-picker, [role="dialog"], [data-component="dialog"], [data-slot="dialog-content"], [data-component="popover-content"], [data-slot="popover-content"], input[placeholder*="Search models" i], input[placeholder*="Cari model" i]'))
            ) {
              return true;
            }
          }
        }
      }
    }
    return false;
  }

  function mountDesktopWindowControls() {
    if (!isDesktopHost) return;
    if (window.top !== window.self) return;
    if (!document.body) return;

    if (!document.getElementById("agy-oc-switch-bar")) {
      var switchBar = document.createElement("div");
      switchBar.id = "agy-oc-switch-bar";
      if (boot.nativeTitlebar) switchBar.className = "agy-oc-switch-native";
      switchBar.setAttribute("data-paragrav-switch-bar", "1");
      switchBar.appendChild(buildAntigravitySwitchBarButton());
      document.body.appendChild(switchBar);
    }

    if (boot.nativeTitlebar) return;
    if (document.getElementById("agy-oc-win-controls")) return;

    ensureDesktopParagravScripts().catch(function () {});

    var dragStrip = document.createElement("div");
    dragStrip.id = "agy-oc-win-drag-strip";
    dragStrip.setAttribute("aria-hidden", "true");
    dragStrip.addEventListener("mousedown", function (ev) {
      if (ev.button !== 0) return;
      if (ev.detail >= 2) {
        if (window.Android && typeof window.Android.desktopToggleMaximize === "function") {
          window.Android.desktopToggleMaximize(String(boot.bridgeToken || ""));
        }
        return;
      }
      if (typeof window.__agDesktopStartDrag === "function") {
        window.__agDesktopStartDrag();
      } else if (window.Android && typeof window.Android.desktopStartDrag === "function") {
        window.Android.desktopStartDrag(String(boot.bridgeToken || ""));
      }
    });
    document.body.appendChild(dragStrip);

    var bar = document.createElement("div");
    bar.id = "agy-oc-win-controls";
    bar.setAttribute("role", "group");
    bar.setAttribute("aria-label", "Window controls");

    function mkWinBtn(cls, label, svgInner, onClick) {
      var b = document.createElement("button");
      b.type = "button";
      b.className = "agy-oc-win-btn " + cls;
      b.title = label;
      b.setAttribute("aria-label", label);
      b.innerHTML = '<svg width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" stroke-width="1.1" aria-hidden="true">' + svgInner + "</svg>";
      b.addEventListener("click", function (ev) {
        ev.stopPropagation();
        onClick();
      });
      return b;
    }

    bar.appendChild(mkWinBtn("agy-oc-win-btn-min", "Minimize", '<line x1="0" y1="5" x2="10" y2="5"/>', function () {
      if (window.Android && typeof window.Android.desktopMinimize === "function") {
        window.Android.desktopMinimize(String(boot.bridgeToken || ""));
      }
    }));
    bar.appendChild(mkWinBtn("agy-oc-win-btn-max", "Maximize", '<rect x="0.6" y="0.6" width="8.8" height="8.8"/>', function () {
      if (window.Android && typeof window.Android.desktopToggleMaximize === "function") {
        window.Android.desktopToggleMaximize(String(boot.bridgeToken || ""));
      }
    }));
    bar.appendChild(mkWinBtn("agy-oc-win-btn-close", "Close", '<line x1="1" y1="1" x2="9" y2="9"/><line x1="9" y1="1" x2="1" y2="9"/>', function () {
      if (window.Android && typeof window.Android.desktopClose === "function") {
        window.Android.desktopClose(String(boot.bridgeToken || ""));
      }
    }));
    document.body.appendChild(bar);
  }

  function initOnDomReady() {
    installBidiRtlStyles();
    mountDesktopWindowControls();
    if (!checkRootReady()) {
      var readyObs = new MutationObserver(function () {
        if (checkRootReady()) readyObs.disconnect();
      });
      readyObs.observe(document.documentElement, { childList: true, subtree: true });
    }
    syncHostTheme();
    scheduleNativeUiSync();

    var uiObs = new MutationObserver(function (mutations) {
      if (hasActionableMutation(mutations)) scheduleNativeUiSync();
    });
    if (document.body) {
      uiObs.observe(document.body, { childList: true, subtree: true });
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initOnDomReady);
  } else {
    initOnDomReady();
  }

  safetyReadyTimer = setTimeout(signalUiReady, 6000);
})();
