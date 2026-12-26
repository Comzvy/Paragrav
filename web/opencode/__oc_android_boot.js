(function () {
  "use strict";
  if (window.__OC_ANDROID_BOOTED__) return;
  window.__OC_ANDROID_BOOTED__ = true;

  var boot = (window.__PARAGRAV_OC_BOOT__ && typeof window.__PARAGRAV_OC_BOOT__ === "object")
    ? window.__PARAGRAV_OC_BOOT__
    : {};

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
    return fetch("/__paragrav_engine/" + action, {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload || {})
    }).then(function (r) {
      return r.json().catch(function () { return {}; });
    }).catch(function () {
      return { ok: false };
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
        ".paragrav-oc-model-engine-panel {",
        "  position: relative;",
        "  z-index: 2;",
        "  flex-shrink: 0;",
        "  width: calc(100% - 24px);",
        "  max-width: 100%;",
        "  margin: 8px 12px 6px;",
        "  padding: 4px;",
        "  border-radius: 12px;",
        "  border: 1px solid var(--v2-border-border-base, rgba(160,160,160,0.24));",
        "  background: var(--v2-surface-surface-raised-base, #1c1c1e);",
        "  color: var(--v2-text-text-base, #f4f4f5);",
        "  display: flex;",
        "  flex-direction: column;",
        "  gap: 0;",
        "  font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;",
        "  box-sizing: border-box;",
        "  overflow: hidden;",
        "}",
        "html[data-color-scheme='light'] .paragrav-oc-model-engine-panel {",
        "  background: #f5f5f7;",
        "  color: #18181b;",
        "  border-color: rgba(0,0,0,0.1);",
        "}",
        ".paragrav-oc-model-engine-header {",
        "  font-size: 11px;",
        "  font-weight: 600;",
        "  letter-spacing: 0.02em;",
        "  text-transform: uppercase;",
        "  opacity: 0.55;",
        "  padding: 6px 10px 4px;",
        "  line-height: 1.2;",
        "  user-select: none;",
        "}",
        ".paragrav-oc-model-engine-item {",
        "  appearance: none;",
        "  width: 100%;",
        "  min-height: 36px;",
        "  border: 0;",
        "  background: transparent;",
        "  color: inherit;",
        "  font: inherit;",
        "  font-size: 13px;",
        "  font-weight: 500;",
        "  line-height: 1.25;",
        "  text-align: left;",
        "  padding: 8px 10px;",
        "  border-radius: 8px;",
        "  cursor: pointer;",
        "  display: flex;",
        "  align-items: center;",
        "  justify-content: space-between;",
        "  gap: 8px;",
        "  box-sizing: border-box;",
        "  -webkit-tap-highlight-color: transparent;",
        "}",
        ".paragrav-oc-model-engine-item:active { background: rgba(128,128,128,0.16); }",
        ".paragrav-oc-model-engine-item:disabled { opacity: 0.6; cursor: default; }",
        ".paragrav-oc-model-engine-item-primary {",
        "  color: #ffffff;",
        "  background: #3185ff;",
        "  font-weight: 600;",
        "  margin: 2px 2px 4px;",
        "  width: calc(100% - 4px);",
        "}",
        ".paragrav-oc-model-engine-item-primary:active { background: #1d6fe8; }",
        "html[data-color-scheme='light'] .paragrav-oc-model-engine-item-primary {",
        "  color: #ffffff;",
        "  background: #2563eb;",
        "}",
        ".paragrav-oc-model-engine-sep {",
        "  height: 1px;",
        "  background: rgba(128,128,128,0.16);",
        "  margin: 0 10px;",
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
        || "/storage/emulated/0/Documents/Paragrav";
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
    try {
      fetch("/api/location/reload", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: "{}"
      }).catch(function () {});
    } catch (e) {}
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
        enginePost("switch", { engine: "antigravity" });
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
      var normalized = targetPath === "/" ? "/" : targetPath.replace(/\/+$/, "") + "/";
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

    var extPath = "/storage/emulated/0";
    var storageBtn = createNativeButton(
      tr("Storage", "Penyimpanan"),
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

    if (!picker.hasAttribute("data-oc-storage-defaulted")) {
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

  function buildModelEnginePanel() {
    var panel = document.createElement("div");
    panel.className = "paragrav-oc-model-engine-panel";
    panel.setAttribute("data-paragrav-model-engine-panel", "1");
    panel.setAttribute("role", "menu");

    // Prevent bottom-sheet drag/focus/dismiss handlers from stealing button taps.
    ["pointerdown", "mousedown"].forEach(function (evtName) {
      panel.addEventListener(evtName, function (e) {
        e.stopPropagation();
      });
    });

    var header = document.createElement("div");
    header.className = "paragrav-oc-model-engine-header";
    header.textContent = "Paragrav Engine";
    panel.appendChild(header);

    var switchItem = document.createElement("button");
    switchItem.type = "button";
    switchItem.className = "paragrav-oc-model-engine-item paragrav-oc-model-engine-item-primary";
    switchItem.setAttribute("role", "menuitem");
    var switchLabel = tr("Switch to Antigravity", "Pindah ke Antigravity");
    switchItem.textContent = switchLabel;
    switchItem.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      if (switchItem.disabled) return;
      switchItem.disabled = true;
      switchItem.textContent = tr("Switching…", "Beralih…");
      enginePost("switch", { engine: "antigravity" }).then(function (res) {
        if (res && res.ok) {
          dismissOpenCodeNativeDialog();
          return;
        }
        switchItem.textContent = tr("Switch failed", "Gagal beralih");
        setTimeout(function () {
          switchItem.disabled = false;
          if (switchItem.isConnected) {
            switchItem.textContent = switchLabel;
          }
        }, 1600);
      });
    });
    panel.appendChild(switchItem);

    var panelItem = document.createElement("button");
    panelItem.type = "button";
    panelItem.className = "paragrav-oc-model-engine-item";
    panelItem.setAttribute("role", "menuitem");
    panelItem.textContent = tr("Engine Settings", "Pengaturan Engine");
    panelItem.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      dismissOpenCodeNativeDialog();
      enginePost("openEngineSheet", {});
    });
    panel.appendChild(panelItem);

    var sep1 = document.createElement("div");
    sep1.className = "paragrav-oc-model-engine-sep";
    panel.appendChild(sep1);

    var aiModelsItem = document.createElement("button");
    aiModelsItem.type = "button";
    aiModelsItem.className = "paragrav-oc-model-engine-item";
    aiModelsItem.setAttribute("role", "menuitem");
    aiModelsItem.textContent = tr("AI Models & API Keys", "AI Models & API Keys");
    aiModelsItem.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      dismissOpenCodeNativeDialog();
      enginePost("openAiModelsSheet", {}).then(function () {
        refreshAiModelsCard();
      });
    });
    panel.appendChild(aiModelsItem);

    var sep2 = document.createElement("div");
    sep2.className = "paragrav-oc-model-engine-sep";
    panel.appendChild(sep2);

    var syncItem = document.createElement("button");
    syncItem.type = "button";
    syncItem.className = "paragrav-oc-model-engine-item";
    syncItem.setAttribute("role", "menuitem");
    syncItem.textContent = tr("Sync BYOK & MCP", "Sinkron BYOK & MCP");
    syncItem.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      if (syncItem.disabled) return;
      syncItem.disabled = true;
      enginePost("syncConfig", {}).then(function (res) {
        syncItem.textContent = res && res.ok ? tr("Synced", "Tersinkron") : tr("Sync failed", "Gagal sinkron");
        setTimeout(function () {
          syncItem.disabled = false;
          if (syncItem.isConnected) {
            syncItem.textContent = tr("Sync BYOK & MCP", "Sinkron BYOK & MCP");
          }
        }, 1400);
      });
    });
    panel.appendChild(syncItem);

    return panel;
  }

  function findModelPickerContainers() {
    var nodes = document.querySelectorAll(
      '[data-slot="dialog-content"], [data-slot="popover-content"], ' +
      '[data-component="popover-content"], [role="dialog"], [data-component="dialog"]'
    );
    var out = [];
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      if (!el || isInsideInjectedNode(el)) continue;
      if (el.querySelector('[data-paragrav-model-engine-panel="1"]')) continue;
      if (el.closest && el.closest('[data-paragrav-model-engine-panel="1"]')) continue;
      if (el.querySelector(".directory-picker")) continue;
      var hasSearch = !!el.querySelector('input[placeholder*="Search models" i], input[placeholder*="Cari model" i]');
      var txt = hasSearch ? "" : (el.textContent || "");
      var isModelPicker = hasSearch ||
        txt.indexOf("Paragrav BYOK") !== -1 ||
        /Manage models|Kelola model|Connect an integration/i.test(txt) ||
        /Search models|Cari model/i.test(txt);
      if (!isModelPicker) continue;

      // Prefer the innermost matching dialog/sheet content container so we never
      // insert the panel as a sibling of an overlaid dialog-content wrapper.
      var replaced = false;
      var nested = false;
      for (var k = 0; k < out.length; k++) {
        var existing = out[k];
        if (existing.contains && existing.contains(el)) {
          out[k] = el;
          replaced = true;
          break;
        }
        if (el.contains && el.contains(existing)) {
          nested = true;
          break;
        }
      }
      if (!replaced && !nested) {
        out.push(el);
      }
    }
    return out;
  }

  function isSmallFooterWrapper(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.querySelector("input, textarea, select")) return false;
    var actionCount = el.querySelectorAll('button, [role="menuitem"], [role="option"], a').length;
    return actionCount > 0 && actionCount <= 3;
  }

  function mountModelPickerEngineSection() {
    if (!document.body) return;
    var containers = findModelPickerContainers();
    for (var i = 0; i < containers.length; i++) {
      var container = containers[i];
      if (!container || container.querySelector('[data-paragrav-model-engine-panel="1"]')) continue;
      var panel = buildModelEnginePanel();

      var anchor = null;
      var buttons = container.querySelectorAll('button, [role="menuitem"], [role="option"], a');
      for (var j = 0; j < buttons.length; j++) {
        var b = buttons[j];
        if (b.closest && b.closest('[data-paragrav-model-engine-panel="1"]')) continue;
        var label = (b.textContent || "").trim();
        if (/^(?:\+\s*|[^\w\s]\s*)?(?:Manage models|Kelola model|Connect an integration|Hubungkan integrasi)/i.test(label)) {
          var candidate = b;
          while (
            candidate.parentElement &&
            candidate.parentElement !== container &&
            isSmallFooterWrapper(candidate.parentElement)
          ) {
            candidate = candidate.parentElement;
          }
          anchor = candidate;
          break;
        }
      }

      if (anchor && anchor.parentNode && anchor.parentNode !== document.body) {
        anchor.parentNode.insertBefore(panel, anchor);
      } else {
        container.appendChild(panel);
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
    return !!el.closest("[data-paragrav-engine-card], [data-paragrav-ai-card], [data-paragrav-model-engine-panel], [data-oc-android-dir-btn]");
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

  function initOnDomReady() {
    installBidiRtlStyles();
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
