(function () {
  "use strict";

  var THEME_KEY = "paragrav-site-theme";

  /* ---------- 1. Theme Controller (System / Light / Dark) ---------- */
  var mediaQuery = window.matchMedia
    ? window.matchMedia("(prefers-color-scheme: dark)")
    : null;
  var themeButtons = Array.prototype.slice.call(
    document.querySelectorAll("[data-theme-set]")
  );
  var metaTheme = document.getElementById("meta-theme-color");

  function getSavedTheme() {
    try {
      return localStorage.getItem(THEME_KEY) || "system";
    } catch (e) {
      return "system";
    }
  }

  function applyTheme(mode, persist) {
    var normalized =
      mode === "light" || mode === "dark" || mode === "system"
        ? mode
        : "system";
    var prefersDark = mediaQuery ? mediaQuery.matches : false;
    var isDark =
      normalized === "dark" || (normalized === "system" && prefersDark);

    document.documentElement.classList.toggle("dark", isDark);
    document.documentElement.setAttribute("data-theme-mode", normalized);
    if (metaTheme) {
      metaTheme.setAttribute("content", isDark ? "#131314" : "#FBF9F7");
    }

    themeButtons.forEach(function (btn) {
      var active = btn.getAttribute("data-theme-set") === normalized;
      btn.setAttribute("aria-pressed", active ? "true" : "false");
    });

    if (persist) {
      try {
        localStorage.setItem(THEME_KEY, normalized);
      } catch (e) {}
    }
  }

  applyTheme(getSavedTheme(), false);

  themeButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      applyTheme(btn.getAttribute("data-theme-set"), true);
    });
  });

  if (mediaQuery) {
    var onSchemeChange = function () {
      if (getSavedTheme() === "system") {
        applyTheme("system", false);
      }
    };
    if (mediaQuery.addEventListener) {
      mediaQuery.addEventListener("change", onSchemeChange);
    } else if (mediaQuery.addListener) {
      mediaQuery.addListener(onSchemeChange);
    }
  }

  /* ---------- 2. Mobile Navigation Drawer ---------- */
  var menuToggle = document.getElementById("menu-toggle");
  var mobileDrawer = document.getElementById("mobile-drawer");

  function setDrawerOpen(open) {
    if (!menuToggle || !mobileDrawer) return;
    mobileDrawer.classList.toggle("is-open", open);
    mobileDrawer.setAttribute("aria-hidden", open ? "false" : "true");
    menuToggle.setAttribute("aria-expanded", open ? "true" : "false");
    document.body.style.overflow = open ? "hidden" : "";
  }

  if (menuToggle && mobileDrawer) {
    menuToggle.addEventListener("click", function () {
      setDrawerOpen(!mobileDrawer.classList.contains("is-open"));
    });

    mobileDrawer.addEventListener("click", function (ev) {
      if (ev.target === mobileDrawer) {
        setDrawerOpen(false);
      }
    });

    Array.prototype.slice
      .call(mobileDrawer.querySelectorAll("a"))
      .forEach(function (link) {
        link.addEventListener("click", function () {
          setDrawerOpen(false);
        });
      });

    document.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape" && mobileDrawer.classList.contains("is-open")) {
        setDrawerOpen(false);
      }
    });
  }

  /* ---------- 3. Interactive Hero Workbench Preview ---------- */
  var previewStage = document.getElementById("preview-stage");
  var platformButtons = Array.prototype.slice.call(
    document.querySelectorAll("[data-preview-platform]")
  );
  var modeButtons = Array.prototype.slice.call(
    document.querySelectorAll("[data-preview-mode]")
  );
  var sideItems = Array.prototype.slice.call(
    document.querySelectorAll("[data-side-item]")
  );

  var PREVIEW_CONTENT = {
    hybrid: {
      desktop: {
        prompt:
          "Run unit tests across the Go gateway and summarize any failover bottlenecks.",
        route: "Hybrid · Planner: Claude Sonnet → Executor: DeepSeek V3",
        meta: "Gateway 127.0.0.1:45260 · OK",
        summary:
          "Verified priority failover across 3 active BYOK profiles with automatic 429 fallback and full-context bypass beyond the 256k clamp.",
        terminal:
          '<span class="t-accent">$</span> (cd go &amp;&amp; go test ./pkg/byok/...)<br/>' +
          '<span class="t-ok">ok</span>  agy/pkg/byok  0.14s  [10 provider presets · AES-256-GCM bundle]<br/>' +
          '<span class="t-ok">ok</span>  agy/internal/byok  0.22s  [priority failover · zero secret leaks]',
        pillPrimary: "Hybrid Orchestrator",
        pillSecondary: "No Google Login Required",
        statusThird: "Local AI :45272"
      },
      android: {
        badge: "BYOK · 10 Presets",
        prompt:
          "Switch to OpenRouter primary profile and export an encrypted backup bundle.",
        route: "Hybrid · OpenRouter → Groq Executor",
        summary:
          "Priority failover active without Google login. Bundle encrypted with PBKDF2-SHA256 + AES-256-GCM.",
        terminal:
          '<span class="t-accent">$</span> agy-byok-proxy --host 127.0.0.1 --port 45269<br/>' +
          '<span class="t-ok">ready</span>   127.0.0.1:45269 (3 healthy profiles)<br/>' +
          '<span class="t-ok">saved</span>   keys.agy-byok.json (0600 vault)'
      }
    },
    local: {
      desktop: {
        prompt:
          "Detect available GPU VRAM and serve Qwen2.5-Coder locally without internet access.",
        route: "Local AI · CUDA llama-server.exe + Ollama",
        meta: "127.0.0.1:45272 · 8.4 GB VRAM Free",
        summary:
          "Auto-detected RTX GPU via nvidia-smi and loaded GGUF weights on demand. Idle auto-unload armed after 30s.",
        terminal:
          '<span class="t-accent">$</span> llama-server.exe --host 127.0.0.1 --port 45272 --jinja<br/>' +
          '<span class="t-ok">cuda0</span>   RTX 4070 · 12288 MiB VRAM · 94.2 tok/s<br/>' +
          '<span class="t-ok">ollama</span>  auto-discovered at 127.0.0.1:11434 (4 local models)',
        pillPrimary: "100% Offline Local AI",
        pillSecondary: "CUDA / Vulkan / Ollama",
        statusThird: "Local AI :45272 (Active)"
      },
      android: {
        badge: "LiteRT-LM · NPU",
        prompt:
          "Check offline model acceleration and run nightly cleanup task.",
        route: "LiteRT-LM · NPU → GPU → CPU",
        summary:
          "Zero-copy model mounted from /storage/emulated/0/. Idle auto-unload active (30s).",
        terminal:
          '<span class="t-accent">$</span> agy-daemon status<br/>' +
          '<span class="t-ok">active</span>  2.4 MB RAM · 0 idle wakeups<br/>' +
          '<span class="t-ok">ready</span>   127.0.0.1:45272 (LiteRT-LM)'
      }
    },
    remote: {
      desktop: {
        prompt:
          "Enable opt-in LAN Remote Control Host so Android can pair via QR code.",
        route: "Remote Host · 0.0.0.0:45263 (Opt-In)",
        meta: "64-Hex Pairing Token · SameSite=Strict",
        summary:
          "Generated one-time QR pairing link with HttpOnly session cookie. Android BYOK Mode A loopback bridge ready.",
        terminal:
          '<span class="t-ok">listen</span>  0.0.0.0:45263 (opt-in LAN Remote Host)<br/>' +
          '<span class="t-ok">paired</span>  Pixel 9 Pro (Android ⇄ Desktop dual-WebView)<br/>' +
          '<span class="t-ok">bridge</span>  127.0.0.1:45269 (Mode A BYOK loopback tunnel)',
        pillPrimary: "LAN Remote Host",
        pillSecondary: "QR Pairing · 64-Hex Auth",
        statusThird: "Remote Host :45263"
      },
      android: {
        badge: "Android ⇄ Desktop",
        prompt:
          "Pair with Windows 11 workstation and share Android BYOK keys over Tailscale.",
        route: "Remote Relay · Mode A / Mode B",
        summary:
          "Dual-WebView switcher live. Desktop receives Android BYOK profiles with zero files written on host.",
        terminal:
          '<span class="t-ok">relay</span>   127.0.0.1:45262 → Desktop :45263<br/>' +
          '<span class="t-ok">auth</span>    constant-time 64-hex token verified<br/>' +
          '<span class="t-ok">cookie</span>  HttpOnly; SameSite=Strict active'
      }
    }
  };

  function setPreviewPlatform(platform) {
    var isAndroid = platform === "android";
    if (previewStage) {
      previewStage.classList.toggle("is-android", isAndroid);
      previewStage.setAttribute("aria-labelledby", isAndroid ? "preview-platform-android" : "preview-platform-desktop");
    }
    platformButtons.forEach(function (btn) {
      var active = btn.getAttribute("data-preview-platform") === platform;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-selected", active ? "true" : "false");
    });
  }

  function setPreviewMode(mode) {
    var data = PREVIEW_CONTENT[mode] || PREVIEW_CONTENT.hybrid;
    modeButtons.forEach(function (btn) {
      var active = btn.getAttribute("data-preview-mode") === mode;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-selected", active ? "true" : "false");
    });
    sideItems.forEach(function (item) {
      item.classList.toggle(
        "is-selected",
        item.getAttribute("data-side-item") === mode
      );
    });

    var setText = function (id, text) {
      var el = document.getElementById(id);
      if (el) el.textContent = text;
    };
    var setHtml = function (id, html) {
      var el = document.getElementById(id);
      if (el) el.innerHTML = html;
    };

    setText("wb-prompt", data.desktop.prompt);
    setText("wb-route", data.desktop.route);
    setText("wb-meta", data.desktop.meta);
    setText("wb-summary", data.desktop.summary);
    setHtml("wb-terminal", data.desktop.terminal);
    setText("wb-pill-primary", data.desktop.pillPrimary);
    setText("wb-pill-secondary", data.desktop.pillSecondary);
    setText("wb-status-third", data.desktop.statusThird);

    setText("phone-badge", data.android.badge);
    setText("phone-prompt", data.android.prompt);
    setText("phone-route", data.android.route);
    setText("phone-summary", data.android.summary);
    setHtml("phone-terminal", data.android.terminal);
  }

  platformButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      setPreviewPlatform(btn.getAttribute("data-preview-platform"));
    });
  });

  modeButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      setPreviewMode(btn.getAttribute("data-preview-mode"));
    });
  });

  sideItems.forEach(function (item) {
    item.style.cursor = "pointer";
    item.addEventListener("click", function () {
      setPreviewMode(item.getAttribute("data-side-item"));
    });
  });

  /* ---------- 4. Port Contract Filter ---------- */
  var portFilterButtons = Array.prototype.slice.call(
    document.querySelectorAll("[data-port-filter]")
  );
  var portRows = Array.prototype.slice.call(
    document.querySelectorAll("#ports-table tbody tr")
  );

  portFilterButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      var filter = btn.getAttribute("data-port-filter");
      portFilterButtons.forEach(function (b) {
        b.classList.toggle("is-active", b === btn);
      });
      portRows.forEach(function (row) {
        var platforms = (row.getAttribute("data-platforms") || "").split(" ");
        var show = filter === "all" || platforms.indexOf(filter) !== -1;
        row.classList.toggle("is-hidden", !show);
      });
    });
  });

  /* ---------- 5. Quick-Start Code Tabs & Clipboard ---------- */
  var tabButtons = Array.prototype.slice.call(
    document.querySelectorAll("[data-code-tab]")
  );
  var tabPanels = Array.prototype.slice.call(
    document.querySelectorAll("[data-code-panel]")
  );

  tabButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      var id = btn.getAttribute("data-code-tab");
      tabButtons.forEach(function (b) {
        var active = b === btn;
        b.classList.toggle("is-active", active);
        b.setAttribute("aria-selected", active ? "true" : "false");
      });
      tabPanels.forEach(function (panel) {
        panel.classList.toggle(
          "is-active",
          panel.getAttribute("data-code-panel") === id
        );
      });
    });
  });

  function writeClipboard(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      try {
        var ta = document.createElement("textarea");
        ta.value = text;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        document.body.removeChild(ta);
        resolve();
      } catch (err) {
        reject(err);
      }
    });
  }

  function flashCopied(btn, originalLabel) {
    var span = btn.querySelector("span");
    btn.classList.add("is-copied");
    if (span) span.textContent = "Copied!";
    window.setTimeout(function () {
      btn.classList.remove("is-copied");
      if (span) span.textContent = originalLabel;
    }, 1800);
  }

  function bindTablistArrowNav(tablist) {
    if (!tablist) return;
    tablist.addEventListener("keydown", function (ev) {
      if (!ev || (ev.key !== "ArrowLeft" && ev.key !== "ArrowRight" && ev.key !== "Home" && ev.key !== "End")) return;
      var tabs = Array.prototype.slice.call(tablist.querySelectorAll('[role="tab"]'));
      if (tabs.length === 0) return;
      var idx = tabs.indexOf(document.activeElement);
      if (idx === -1) return;
      ev.preventDefault();
      var nextIdx = idx;
      if (ev.key === "ArrowRight") nextIdx = (idx + 1) % tabs.length;
      else if (ev.key === "ArrowLeft") nextIdx = (idx - 1 + tabs.length) % tabs.length;
      else if (ev.key === "Home") nextIdx = 0;
      else if (ev.key === "End") nextIdx = tabs.length - 1;
      var nextTab = tabs[nextIdx];
      if (nextTab) {
        nextTab.focus();
        nextTab.click();
      }
    });
  }

  Array.prototype.slice
    .call(document.querySelectorAll('[role="tablist"]'))
    .forEach(bindTablistArrowNav);

  var copyCodeBtn = document.getElementById("copy-code-tab");
  if (copyCodeBtn) {
    copyCodeBtn.addEventListener("click", function () {
      var activePanel = document.querySelector(".code-panel.is-active");
      if (!activePanel) return;
      writeClipboard(activePanel.textContent.trim()).then(function () {
        flashCopied(copyCodeBtn, "Copy");
      }).catch(function () {});
    });
  }

  Array.prototype.slice
    .call(document.querySelectorAll("[data-copy-target]"))
    .forEach(function (btn) {
      var span = btn.querySelector("span");
      var orig = span ? span.textContent : "Copy";
      btn.addEventListener("click", function () {
        var target = document.getElementById(
          btn.getAttribute("data-copy-target")
        );
        if (!target) return;
        writeClipboard(target.textContent.trim()).then(function () {
          flashCopied(btn, orig);
        }).catch(function () {});
      });
    });

  /* ---------- 6. Live GitHub Releases & Repo Metadata Hydration ---------- */
  function setTextAll(selector, value) {
    if (!value) return;
    Array.prototype.slice
      .call(document.querySelectorAll(selector))
      .forEach(function (el) {
        el.textContent = value;
      });
  }

  function extractCoreVersion(text) {
    if (!text) return "";
    var m = text.match(/language_server[`'"\s]*v?(\d+\.\d+\.\d+)/i) ||
      text.match(/\bCore\s+v?(\d+\.\d+\.\d+)/i);
    return m ? "v" + m[1] : "";
  }

  function extractReleaseHighlights(markdown) {
    if (!markdown) return [];
    var lines = String(markdown).split(/\r?\n/);
    var items = [];
    for (var i = 0; i < lines.length && items.length < 6; i++) {
      var line = lines[i].trim();
      var bulletMatch = line.match(/^[-*]\s+(.+)$/);
      if (!bulletMatch) continue;
      var text = bulletMatch[1]
        .replace(/`([^`]+)`/g, "$1")
        .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
        .replace(/\*\*([^*]+)\*\*/g, "$1")
        .replace(/\*([^*]+)\*/g, "$1")
        .replace(/\s+/g, " ")
        .trim();
      if (text.length >= 12) {
        if (text.charAt(text.length - 1) === ":" && i + 1 < lines.length) {
          var subMatch = lines[i + 1].match(/^\s+[-*]\s+(.+)$/);
          if (subMatch) {
            var subText = subMatch[1]
              .replace(/`([^`]+)`/g, "$1")
              .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
              .replace(/\*\*([^*]+)\*\*/g, "$1")
              .replace(/\*([^*]+)\*/g, "$1")
              .replace(/\s+/g, " ")
              .trim();
            if (subText) {
              text = text + " " + subText;
            }
            while (i + 1 < lines.length && /^\s+[-*]\s+/.test(lines[i + 1])) {
              i++;
            }
          }
        }
        items.push(text.replace(/:\s*$/, ""));
      }
    }
    return items;
  }

  function renderHighlights(title, meta, items) {
    var box = document.getElementById("release-highlights");
    var titleEl = document.getElementById("release-highlights-title");
    var metaEl = document.getElementById("release-highlights-meta");
    var listEl = document.getElementById("release-highlights-list");
    if (!box || !listEl || !items || !items.length) return;

    if (titleEl && title) titleEl.textContent = title;
    if (metaEl) metaEl.textContent = meta || "";

    while (listEl.firstChild) {
      listEl.removeChild(listEl.firstChild);
    }
    items.slice(0, 6).forEach(function (entry) {
      var li = document.createElement("li");
      var colonIdx = entry.indexOf(":");
      if (colonIdx > 0 && colonIdx <= 60) {
        var strong = document.createElement("strong");
        strong.textContent = entry.slice(0, colonIdx + 1);
        li.appendChild(strong);
        li.appendChild(document.createTextNode(entry.slice(colonIdx + 1)));
      } else {
        li.textContent = entry;
      }
      listEl.appendChild(li);
    });
    box.hidden = false;
  }

  function applyStaticMetaFallback() {
    if (!window.fetch) return;
    fetch("./release-meta.json", { cache: "no-store" })
      .then(function (res) {
        return res.ok ? res.json() : null;
      })
      .then(function (meta) {
        if (!meta) return;
        if (meta.version) {
          var tag = meta.version.charAt(0) === "v" ? meta.version : "v" + meta.version;
          setTextAll("[data-release-version]", tag);
          setTextAll("[data-release-apk]", "Paragrav-" + tag + "-arm64.apk");
        }
        if (meta.core_version) {
          var coreTag = meta.core_version.charAt(0) === "v" ? meta.core_version : "v" + meta.core_version;
          setTextAll("[data-core-version]", coreTag);
        }
        if (Array.isArray(meta.highlights) && meta.highlights.length) {
          renderHighlights(
            "What’s New in " + (meta.version || "Latest Release"),
            "Synced from RELEASE_NOTES.md",
            meta.highlights
          );
        }
      })
      .catch(function () {});
  }

  function hydrateLatestRelease() {
    if (!window.fetch) return;
    fetch("https://api.github.com/repos/Comzvy/Paragrav/releases/latest", {
      headers: { Accept: "application/vnd.github+json" }
    })
      .then(function (res) {
        if (!res.ok) return null;
        return res.json();
      })
      .then(function (release) {
        if (!release || !release.tag_name) {
          applyStaticMetaFallback();
          return;
        }

        var tag = release.tag_name;
        setTextAll("[data-release-version]", tag);
        setTextAll("[data-release-apk]", "Paragrav-" + tag + "-arm64.apk");

        var coreEl = document.querySelector("[data-core-version]");
        var detectedCore = extractCoreVersion(release.body);
        var coreTag = detectedCore || (coreEl ? coreEl.textContent.trim() : "");
        if (detectedCore) {
          setTextAll("[data-core-version]", detectedCore);
        }

        var releaseNotesLink = document.getElementById("release-notes-link");
        if (releaseNotesLink && release.html_url) {
          releaseNotesLink.href = release.html_url;
        }

        var statusText = document.getElementById("release-status-text");
        if (statusText && release.published_at) {
          var dateStr = release.published_at.slice(0, 10);
          statusText.textContent =
            "Latest GitHub Release (" +
            dateStr +
            ")" +
            (coreTag ? " · Upstream Core " + coreTag : "") +
            " · Android ARM64 & Windows 11 x64";
        }

        var highlights = extractReleaseHighlights(release.body);
        if (highlights.length) {
          var dateLabel = release.published_at ? "Published " + release.published_at.slice(0, 10) : "";
          renderHighlights("What’s New in " + tag, dateLabel, highlights);
        } else {
          applyStaticMetaFallback();
        }

        var assets = Array.isArray(release.assets) ? release.assets : [];
        var androidAsset = assets.find(function (a) {
          return /^paragrav-v.*-arm64\.apk$/i.test(a.name || "");
        });
        var windowsInstallerAsset = assets.find(function (a) {
          return /^paragrav-setup-v.*-windows-amd64\.exe$/i.test(a.name || "");
        });
        var windowsPortableAsset =
          assets.find(function (a) {
            return /^paragrav-desktop-portable-v.*-windows-amd64\.zip$/i.test(
              a.name || ""
            );
          }) ||
          assets.find(function (a) {
            return /^paragrav-desktop-v.*-windows-amd64\.(zip|exe)$/i.test(
              a.name || ""
            );
          });

        var androidBtn = document.getElementById("btn-download-android");
        if (androidBtn && androidAsset && androidAsset.browser_download_url) {
          androidBtn.href = androidAsset.browser_download_url;
        }

        var windowsBtn = document.getElementById("btn-download-windows");
        var windowsFallback = windowsPortableAsset || windowsInstallerAsset;
        if (
          windowsBtn &&
          windowsFallback &&
          windowsFallback.browser_download_url
        ) {
          windowsBtn.href = windowsFallback.browser_download_url;
        }

        var windowsSetupBtn = document.getElementById(
          "btn-download-windows-setup"
        );
        var windowsSetupFallback = windowsInstallerAsset || windowsPortableAsset;
        if (
          windowsSetupBtn &&
          windowsSetupFallback &&
          windowsSetupFallback.browser_download_url
        ) {
          windowsSetupBtn.href = windowsSetupFallback.browser_download_url;
        }
      })
      .catch(function () {
        applyStaticMetaFallback();
      });
  }

  hydrateLatestRelease();

  /* ---------- 7. Scroll Reveal & Nav Scroll-Spy ---------- */
  var revealEls = Array.prototype.slice.call(
    document.querySelectorAll(".reveal")
  );
  if (
    "IntersectionObserver" in window &&
    !(
      window.matchMedia &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    )
  ) {
    document.documentElement.classList.add("js-ready");
    var revealObserver = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            entry.target.classList.add("is-visible");
            revealObserver.unobserve(entry.target);
          }
        });
      },
      { threshold: 0.08, rootMargin: "0px 0px -24px 0px" }
    );
    revealEls.forEach(function (el) {
      revealObserver.observe(el);
    });
  }

  var navLinks = Array.prototype.slice.call(
    document.querySelectorAll(".site-nav .nav-link")
  );
  var sections = navLinks
    .map(function (link) {
      var id = (link.getAttribute("href") || "").replace(/^#/, "");
      return id ? document.getElementById(id) : null;
    })
    .filter(Boolean);

  if ("IntersectionObserver" in window && sections.length) {
    var navObserver = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (entry) {
          if (!entry.isIntersecting) return;
          var activeHref = "#" + entry.target.id;
          navLinks.forEach(function (link) {
            link.classList.toggle(
              "is-active",
              link.getAttribute("href") === activeHref
            );
          });
        });
      },
      { rootMargin: "-25% 0px -65% 0px" }
    );
    sections.forEach(function (sec) {
      navObserver.observe(sec);
    });
  }
})();
