/**
 * patches/ai_models_menu/modal.js - Multi-Profile AI Models, Auto-Failover & Hybrid Orchestrator Sheet.
 */

var activeModalEl = null;
var activeModalCleanup = null;
var activePickerCleanup = null;

function closeOptionPicker(opts) {
  if (typeof activePickerCleanup === 'function') {
    var fn = activePickerCleanup;
    try { fn(opts); } catch (_) {}
  }
}

window.__agCloseOptionPicker = closeOptionPicker;

function createPickerButton(opts) {
  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'agy-ai-picker-btn'
    + (opts.compact ? ' sm' : '')
    + (opts.fullWidth ? ' full' : '');
  if (opts.title) btn.title = opts.title;

  var valSpan = document.createElement('span');
  valSpan.className = 'agy-ai-picker-val';
  valSpan.textContent = opts.label || '';
  if (opts.label) valSpan.title = opts.label;
  btn.appendChild(valSpan);

  if (opts.badge) {
    var bSpan = document.createElement('span');
    bSpan.className = opts.badgeCls || 'agy-orch-src-badge';
    bSpan.textContent = opts.badge;
    bSpan.title = opts.badge;
    btn.appendChild(bSpan);
  }

  var chev = document.createElement('span');
  chev.className = 'agy-ai-picker-chev';
  chev.innerHTML = '<svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5L6 7.5L9 4.5"/></svg>';
  btn.appendChild(chev);

  if (typeof opts.onClick === 'function') {
    btn.addEventListener('click', opts.onClick);
  }
  return btn;
}

function createPickerCheckSvg() {
  var ns = 'http://www.w3.org/2000/svg';
  if (typeof document.createElementNS === 'function') {
    var svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('width', '14');
    svg.setAttribute('height', '14');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.3');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    var path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M3.25 8.5L6.5 11.75L12.75 4.75');
    svg.appendChild(path);
    return svg;
  }
  var fallback = document.createElement('span');
  fallback.textContent = '\u2713';
  return fallback;
}

function isEditableFocusTarget(el) {
  if (!el || el === document.body || el === document.documentElement) return false;
  var tag = (el.tagName || '').toLowerCase();
  if (tag === 'textarea' || tag === 'select') return true;
  if (tag === 'input') {
    var type = String(el.type || 'text').toLowerCase();
    return type !== 'checkbox' && type !== 'radio' && type !== 'button' &&
      type !== 'submit' && type !== 'reset' && type !== 'range' && type !== 'color';
  }
  if (el.isContentEditable === true) return true;
  if (typeof el.getAttribute === 'function') {
    var ce = el.getAttribute('contenteditable');
    if (ce === '' || ce === 'true' || ce === 'plaintext-only') return true;
    if (el.getAttribute('role') === 'textbox') return true;
  }
  return false;
}

function blurEditableActiveElement() {
  try {
    var ae = document.activeElement;
    if (ae && typeof ae.blur === 'function' && isEditableFocusTarget(ae)) {
      ae.blur();
    }
  } catch (_) {}
}

function blurBackgroundEditableElement(containerEl) {
  try {
    var ae = document.activeElement;
    if (!ae || typeof ae.blur !== 'function' || !isEditableFocusTarget(ae)) return;
    if (containerEl && typeof containerEl.contains === 'function' && containerEl.contains(ae)) return;
    ae.blur();
  } catch (_) {}
}

function blurActiveElementForNonTextAction() {
  try {
    var ae = document.activeElement;
    if (!ae || ae === document.body || ae === document.documentElement || typeof ae.blur !== 'function') return;
    var tag = (ae.tagName || '').toLowerCase();
    if (isEditableFocusTarget(ae) || tag === 'input' || tag === 'button') {
      ae.blur();
    }
  } catch (_) {}
}

function acquireModelSelectFocusSuppression(containerEl) {
  if (typeof window !== 'undefined') {
    window.__agSuppressModelSelectFocus = (Number(window.__agSuppressModelSelectFocus) || 0) + 1;
  }
  var released = false;
  return function releaseModelSelectFocusSuppression() {
    if (released) return;
    released = true;
    if (typeof window !== 'undefined') {
      window.__agSuppressModelSelectFocus = Math.max(0, (Number(window.__agSuppressModelSelectFocus) || 1) - 1);
    }
    blurBackgroundEditableElement(containerEl);
    if (typeof Promise === 'function') {
      Promise.resolve().then(function () {
        blurBackgroundEditableElement(containerEl);
      });
    }
  };
}

function openOptionSheet(config) {
  ensureStyles();
  closeOptionPicker({ force: true });
  if (typeof window.__agCloseSelectPicker === 'function') {
    try { window.__agCloseSelectPicker({ force: true }); } catch (_) {}
  }

  blurEditableActiveElement();

  var pBackdrop = document.createElement('div');
  pBackdrop.className = 'agy-picker-backdrop no-focus-agent-input';

  var pSheet = document.createElement('div');
  pSheet.className = 'agy-picker-sheet';
  pSheet.setAttribute('role', 'dialog');
  pSheet.setAttribute('aria-label', config.title || 'Select option');
  pSheet.tabIndex = -1;
  pSheet.setAttribute('tabindex', '-1');

  var pHandle = document.createElement('div');
  pHandle.className = 'agy-sheet-handle';
  pHandle.setAttribute('aria-label', 'Swipe down to dismiss');
  var pPill = document.createElement('div');
  pPill.className = 'agy-sheet-handle-pill';
  pHandle.appendChild(pPill);
  pSheet.appendChild(pHandle);

  var pHead = document.createElement('div');
  pHead.className = 'agy-picker-head';
  var pTitle = document.createElement('div');
  pTitle.className = 'agy-picker-title';
  pTitle.textContent = config.title || 'Select option';

  var groups = Array.isArray(config.groups) ? config.groups : [];
  var totalItems = 0;
  groups.forEach(function (g) {
    if (g && Array.isArray(g.items)) totalItems += g.items.length;
  });

  var activeDrill = null;
  var query = '';
  var sInput = null;
  if (config.searchable || totalItems >= 8) {
    pSheet.setAttribute('data-agy-picker-searchable', '1');
    sInput = document.createElement('input');
    sInput.type = 'text';
    sInput.className = 'agy-picker-search';
    sInput.placeholder = config.searchPlaceholder || 'Filter options...';
    sInput.autocomplete = 'off';
    sInput.spellcheck = false;
    sInput.setAttribute('autocorrect', 'off');
    sInput.setAttribute('autocapitalize', 'off');
    sInput.setAttribute('enterkeyhint', 'search');
    sInput.addEventListener('input', function (e) {
      query = (e.target.value || '').trim().toLowerCase();
      renderList();
    });
    sInput.addEventListener('keydown', function (e) {
      if (e && (e.key === 'Escape' || e.keyCode === 27) && !e.isComposing && sInput.value) {
        e.preventDefault();
        e.stopPropagation();
        if (typeof e.stopImmediatePropagation === 'function') e.stopImmediatePropagation();
        sInput.value = '';
        query = '';
        renderList();
        try {
          if (window.__agSearchClear && typeof window.__agSearchClear.syncInput === 'function') {
            window.__agSearchClear.syncInput(sInput);
          }
        } catch (_) {}
      }
    });
  }

  function renderHeader() {
    pHead.innerHTML = '';
    if (activeDrill) {
      var backRow = document.createElement('div');
      backRow.className = 'agy-picker-back-row';

      var backBtn = document.createElement('button');
      backBtn.type = 'button';
      backBtn.className = 'agy-picker-back-btn';
      backBtn.innerHTML = '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 3.5L5.5 8L10 12.5"/></svg>';
      var backTxt = document.createElement('span');
      backTxt.style.overflow = 'hidden';
      backTxt.style.textOverflow = 'ellipsis';
      backTxt.style.whiteSpace = 'nowrap';
      backTxt.textContent = activeDrill.childTitle || activeDrill.label || 'Options';
      backBtn.appendChild(backTxt);
      backBtn.addEventListener('click', function () {
        activeDrill = null;
        renderSheet();
      });
      backRow.appendChild(backBtn);

      if (activeDrill.badge) {
        var hdrBadge = document.createElement('span');
        hdrBadge.className = activeDrill.badgeCls || 'agy-orch-src-badge';
        hdrBadge.textContent = activeDrill.badge;
        backRow.appendChild(hdrBadge);
      }
      pHead.appendChild(backRow);
      return;
    }

    pHead.appendChild(pTitle);
    if (config.subtitle) {
      var pSub = document.createElement('div');
      pSub.className = 'agy-picker-sub';
      pSub.textContent = config.subtitle;
      pHead.appendChild(pSub);
    }
    if (sInput) {
      pHead.appendChild(sInput);
    }
  }
  pSheet.appendChild(pHead);

  var pList = document.createElement('div');
  pList.className = 'agy-picker-list';
  pSheet.appendChild(pList);

  pBackdrop.appendChild(pSheet);

  var pSwipe = null;
  var closed = false;
  var dismissing = false;
  function onPickerKeyDown(ev) {
    if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && !closed) {
      ev.preventDefault();
      ev.stopPropagation();
      if (typeof ev.stopImmediatePropagation === 'function') {
        ev.stopImmediatePropagation();
      }
      handlePickerClose();
    }
  }
  if (typeof document.addEventListener === 'function') {
    document.addEventListener('keydown', onPickerKeyDown, true);
  }
  function finishClose() {
    if (closed) return;
    closed = true;
    if (typeof document.removeEventListener === 'function') {
      document.removeEventListener('keydown', onPickerKeyDown, true);
    }
    if (pSwipe && typeof pSwipe.destroy === 'function') {
      try { pSwipe.destroy(); } catch (_) {}
    }
    if (pBackdrop.parentNode) {
      pBackdrop.parentNode.removeChild(pBackdrop);
    }
    if (activePickerCleanup === handlePickerClose) {
      activePickerCleanup = null;
    }
  }

  function dismissPicker() {
    if (closed || dismissing) return;
    dismissing = true;
    if (pSwipe && typeof pSwipe.dismissAnimated === 'function') {
      pSwipe.dismissAnimated();
    } else {
      finishClose();
    }
  }

  function handlePickerClose(opts) {
    if (!(opts && opts.force) && activeDrill && !closed) {
      activeDrill = null;
      renderSheet();
      return;
    }
    if (opts && opts.force) {
      finishClose();
      return;
    }
    dismissPicker();
  }

  activePickerCleanup = handlePickerClose;
  pSwipe = (typeof window.__agAttachSwipeDismiss === 'function')
    ? window.__agAttachSwipeDismiss(pBackdrop, pSheet, finishClose, {
        scrollSelector: '.agy-picker-list',
        headerSelector: '.agy-picker-head',
        handleEl: pHandle
      })
    : null;

  pBackdrop.addEventListener('click', function (ev) {
    if (ev.target === pBackdrop) {
      dismissPicker();
    }
  });

  var curStr = config.value !== undefined && config.value !== null ? String(config.value) : '';

  function renderList() {
    pList.innerHTML = '';
    if (activeDrill && Array.isArray(activeDrill.children)) {
      activeDrill.children.forEach(function (ch) {
        var isChildSel = String(ch.value) === curStr;
        var cBtn = document.createElement('button');
        cBtn.type = 'button';
        cBtn.className = 'agy-picker-item agy-picker-effort-item' + (isChildSel ? ' selected' : '');

        var main = document.createElement('div');
        main.className = 'agy-picker-item-main';
        var lbl = document.createElement('div');
        lbl.className = 'agy-picker-item-label';
        lbl.textContent = ch.label || '';
        if (ch.label) lbl.title = ch.label;
        main.appendChild(lbl);
        if (ch.sub) {
          var subEl = document.createElement('div');
          subEl.className = 'agy-picker-item-sub';
          subEl.textContent = ch.sub;
          subEl.title = ch.sub;
          main.appendChild(subEl);
        }
        cBtn.appendChild(main);

        if (isChildSel) {
          var chk = document.createElement('span');
          chk.className = 'agy-picker-check';
          chk.appendChild(createPickerCheckSvg());
          cBtn.appendChild(chk);
        }

        cBtn.addEventListener('click', function () {
          dismissPicker();
          if (typeof config.onSelect === 'function') {
            config.onSelect(ch.value, ch);
          }
        });
        pList.appendChild(cBtn);
      });
      return;
    }

    var renderedGroups = 0;
    groups.forEach(function (g) {
      if (!g || !Array.isArray(g.items)) return;
      var filtered = !query
        ? g.items
        : g.items.filter(function (it) {
            var childHay = Array.isArray(it.children)
              ? it.children.map(function (c) { return c.label || ''; }).join(' ')
              : '';
            var hay = ((it.label || '') + ' ' + (it.sub || '') + ' ' + childHay).toLowerCase();
            return hay.indexOf(query) !== -1;
          });
      if (filtered.length === 0) return;

      if (renderedGroups > 0) {
        var sep = document.createElement('div');
        sep.className = 'agy-picker-sep';
        pList.appendChild(sep);
      }
      renderedGroups++;

      if (g.label) {
        var gHdr = document.createElement('div');
        gHdr.className = 'agy-picker-group';
        gHdr.textContent = g.label;
        pList.appendChild(gHdr);
      }

      filtered.forEach(function (it) {
        var hasChildren = Array.isArray(it.children) && it.children.length >= 2;
        var matchedChild = hasChildren
          ? it.children.find(function (c) { return String(c.value) === curStr; })
          : null;
        var isSel = hasChildren ? Boolean(matchedChild) : (String(it.value) === curStr);

        var rowBtn = document.createElement('button');
        rowBtn.type = 'button';
        rowBtn.className = 'agy-picker-item' + (isSel ? ' selected' : '') + (it.disabled ? ' disabled' : '') + (it.danger ? ' danger' : '');
        if (it.testId) rowBtn.setAttribute('data-testid', String(it.testId));
        if (it.disabled) {
          rowBtn.disabled = true;
          rowBtn.setAttribute('aria-disabled', 'true');
        }

        var main = document.createElement('div');
        main.className = 'agy-picker-item-main';
        var lbl = document.createElement('div');
        lbl.className = 'agy-picker-item-label';
        lbl.textContent = it.label || '';
        if (it.label) lbl.title = it.label;
        main.appendChild(lbl);
        if (it.sub) {
          var subEl = document.createElement('div');
          subEl.className = 'agy-picker-item-sub';
          subEl.textContent = it.sub;
          subEl.title = it.sub;
          main.appendChild(subEl);
        }
        rowBtn.appendChild(main);

        var rightHint = hasChildren ? ((matchedChild && matchedChild.label) || it.effortHint || '') : '';
        if (rightHint || it.badge || isSel || hasChildren) {
          var rWrap = document.createElement('div');
          rWrap.className = 'agy-picker-item-right';
          if (rightHint) {
            var eSpan = document.createElement('span');
            eSpan.className = 'agy-picker-effort-hint';
            eSpan.textContent = rightHint;
            eSpan.title = rightHint;
            rWrap.appendChild(eSpan);
          }
          if (it.badge) {
            var bdg = document.createElement('span');
            bdg.className = it.badgeCls || 'agy-orch-src-badge';
            bdg.textContent = it.badge;
            bdg.title = it.badge;
            rWrap.appendChild(bdg);
          }
          if (hasChildren) {
            var arr = document.createElement('span');
            arr.className = 'agy-picker-arrow';
            arr.textContent = '›';
            rWrap.appendChild(arr);
          } else if (isSel) {
            var chk = document.createElement('span');
            chk.className = 'agy-picker-check';
            chk.appendChild(createPickerCheckSvg());
            rWrap.appendChild(chk);
          }
          rowBtn.appendChild(rWrap);
        }

        rowBtn.addEventListener('click', function () {
          if (it.disabled) return;
          if (hasChildren) {
            activeDrill = it;
            renderSheet();
            return;
          }
          dismissPicker();
          if (typeof config.onSelect === 'function') {
            config.onSelect(it.value, it);
          }
        });
        pList.appendChild(rowBtn);
      });
    });

    if (renderedGroups === 0) {
      var emptyEl = document.createElement('div');
      emptyEl.className = 'agy-picker-empty';
      emptyEl.textContent = 'No matching options';
      pList.appendChild(emptyEl);
    }
  }

  function renderSheet() {
    renderHeader();
    renderList();
    pList.scrollTop = 0;
  }

  renderSheet();
  document.body.appendChild(pBackdrop);
}

function closeAiModelsModal() {
  closeOptionPicker({ force: true });
  if (typeof window.__agCloseSelectPicker === 'function') {
    try { window.__agCloseSelectPicker({ force: true }); } catch (_) {}
  }
  activeModalSwitchListener = null;
  if (typeof activeModalCleanup === 'function') {
    try { activeModalCleanup(); } catch (_) {}
    activeModalCleanup = null;
  }
  if (activeModalEl && activeModalEl.parentNode) {
    activeModalEl.parentNode.removeChild(activeModalEl);
  }
  activeModalEl = null;
}

// Always open the full-featured BYOK / Hybrid Orchestrator / Local AI modal on
// both Android and Desktop so every feature (464-model filter/toggle, custom
// HTTP headers, encrypted PBKDF2/AES export-import, and HuggingFace Local AI
// catalog/NPU/RAM estimator) stays 100% intact. Full modal CSS is still lazily
// injected on first open via ensureStyles() rather than at cold start.
function classifyModelFamily(model) {
  var rawId = (model && model.modelId ? String(model.modelId) : '').trim().toLowerCase();
  var rawName = (model && model.displayName ? String(model.displayName) : '').trim().toLowerCase();
  var prefix = rawId.indexOf('/') !== -1 ? rawId.split('/')[0].trim() : '';
  var hay = rawId + ' ' + rawName;

  if (prefix === 'deepseek' || prefix === 'deepseek-ai' || hay.indexOf('deepseek') !== -1) {
    return { key: 'deepseek', label: 'DeepSeek', order: 10 };
  }
  if (prefix === 'z-ai' || prefix === 'zhipu' || prefix === 'zhipuai' || /(?:^|[^a-z])(glm|chatglm)/.test(rawId) || /(?:^|[^a-z])(glm|chatglm)/.test(rawName)) {
    return { key: 'glm', label: 'GLM / Z-AI', order: 20 };
  }
  if (prefix === 'google' || prefix === 'google-ai' || hay.indexOf('gemini') !== -1 || hay.indexOf('gemma') !== -1) {
    return { key: 'gemini', label: 'Gemini / Google', order: 30 };
  }
  if (prefix === 'anthropic' || hay.indexOf('claude') !== -1) {
    return { key: 'claude', label: 'Claude / Anthropic', order: 40 };
  }
  if (
    prefix === 'openai' ||
    hay.indexOf('gpt-') !== -1 ||
    hay.indexOf('gpt4') !== -1 ||
    hay.indexOf('chatgpt') !== -1 ||
    /(?:^|[^a-z0-9])o[134](?:$|[^a-z0-9])/.test(rawId) ||
    /(?:^|[^a-z0-9])o[134](?:$|[^a-z0-9])/.test(rawName)
  ) {
    return { key: 'openai', label: 'OpenAI', order: 50 };
  }
  if (prefix === 'qwen' || prefix === 'alibaba' || prefix === 'dashscope' || hay.indexOf('qwen') !== -1) {
    return { key: 'qwen', label: 'Qwen', order: 60 };
  }
  if (prefix === 'meta' || prefix === 'meta-llama' || hay.indexOf('llama') !== -1) {
    return { key: 'llama', label: 'Llama / Meta', order: 70 };
  }
  if (prefix === 'moonshot' || prefix === 'moonshotai' || hay.indexOf('kimi') !== -1) {
    return { key: 'kimi', label: 'Kimi / Moonshot', order: 80 };
  }
  if (prefix === 'mistral' || prefix === 'mistralai' || /(?:^|[^a-z])(mistral|codestral|pixtral)/.test(hay)) {
    return { key: 'mistral', label: 'Mistral', order: 90 };
  }
  if (prefix === 'x-ai' || prefix === 'xai' || hay.indexOf('grok') !== -1) {
    return { key: 'grok', label: 'Grok / xAI', order: 100 };
  }
  if (prefix === 'minimax' || prefix === 'minimax-ai' || hay.indexOf('minimax') !== -1) {
    return { key: 'minimax', label: 'MiniMax', order: 110 };
  }
  if (prefix === 'cohere' || hay.indexOf('command-') !== -1) {
    return { key: 'cohere', label: 'Cohere', order: 120 };
  }
  if (prefix === 'nvidia' || hay.indexOf('nemotron') !== -1) {
    return { key: 'nvidia', label: 'Nvidia', order: 130 };
  }
  if (prefix) {
    var vendorLabel = prefix.replace(/^[-_]+/, '').replace(/[-_]+/g, ' ');
    vendorLabel = vendorLabel.replace(/\b([a-z])/g, function (ch) { return ch.toUpperCase(); });
    return { key: 'vendor:' + prefix, label: vendorLabel || 'Other Models', order: 200 };
  }
  return { key: 'other', label: 'Other Models', order: 999 };
}

function openAiModelsModal(initialProvider, initialTab) {
  ensureStyles();
  closeAiModelsModal();
  blurEditableActiveElement();

  var cfg = loadAiConfig();
  var health = getAiProfileHealthFromBridge();
  var defaults = getDefaultConfig();
  var hybridMode = isHybridModeViaBridge();
  var isRemote = typeof isRemoteControlMode === 'function' && isRemoteControlMode();
  var remoteLoading = false;
  var remoteLoadError = '';

  if (!Array.isArray(cfg.profiles)) {
    cfg.profiles = [];
  }

  function ensureAtLeastOneProfile() {
    if (cfg.profiles.length === 0) {
      var seedPid = (initialProvider && PROVIDER_META[initialProvider]) ? initialProvider : 'gemini';
      var draft = createProfileFromProvider(seedPid, cfg.profiles, defaults);
      cfg.profiles.push(draft);
      cfg.activeProfileId = draft.id;
    }
  }

  if (!hybridMode && !cfg.enabled) {
    // No-Login BYOK: go straight to key setup instead of a misleading "Google Account" state.
    cfg.enabled = true;
  }

  if (cfg.enabled) {
    ensureAtLeastOneProfile();
  }

  var editingProfileId = cfg.activeProfileId || (cfg.profiles[0] ? cfg.profiles[0].id : '');
  if (initialProvider && PROVIDER_META[initialProvider]) {
    var matchInitial = cfg.profiles.find(function (p) { return p && p.providerId === initialProvider; });
    if (matchInitial) {
      editingProfileId = matchInitial.id;
    } else if (cfg.enabled) {
      var addedInit = createProfileFromProvider(initialProvider, cfg.profiles, defaults);
      cfg.profiles.push(addedInit);
      editingProfileId = addedInit.id;
    }
  }

  var activeTab = 'profiles';
  if (initialTab === 'orchestrator') {
    activeTab = 'orchestrator';
  } else if (initialTab === 'local') {
    activeTab = 'local';
  } else if (initialTab === 'edit' || (initialProvider && PROVIDER_META[initialProvider])) {
    activeTab = 'edit';
  }

  var showKey = false;
  var showCustomHeaders = false;
  var showProviderPicker = false;
  var modelFilterQuery = '';
  var statusMsg = '';
  var statusType = '';
  var isSaving = false;
  var pendingLoginExitOnSave = false;
  var isFetching = false;
  var isTestingAll = false;
  var isApplyingOrch = false;
  var profilesDirty = false;
  var editSubTab = 'connection';
  var modelFilterChip = 'all';
  var modelCollapsedGroups = {};
  var modelGroupsInitKey = '';
  var modelExpandedKey = '';
  var showModelAddDrawer = false;
  var showModelBulkMenu = false;

  function ensureModelGroupDefaults() {
    var cur = getEditedProfile();
    var pid = (cur && cur.id) ? String(cur.id) : 'default';
    if (modelGroupsInitKey === pid) return;
    modelGroupsInitKey = pid;
    modelCollapsedGroups = {};
    var modelsArr = (cur && Array.isArray(cur.models)) ? cur.models : [];
    if (modelsArr.length > 12) {
      modelCollapsedGroups.__enabled__ = false;
      modelsArr.forEach(function (m) {
        if (!m) return;
        var fam = classifyModelFamily(m);
        if (fam && fam.key) {
          modelCollapsedGroups[fam.key] = true;
        }
      });
    }
  }
  var orchDirty = false;
  var pendingOrchApply = null;
  var pendingOrchHybridOn = false;
  var isDraggingProfile = false;
  var suppressProfileCardClickUntil = 0;
  var activeProfileDragCleanup = null;
  var orchDraft = { initialized: false, plannerVal: 0, executorVal: 0 };
  var transferMode = ''; // '' | 'export' | 'import'
  var exportPassphrase = '';
  var exportPreviewText = '';
  var showExportPass = false;
  var isExporting = false;
  var importRawText = '';
  var importPassphrase = '';
  var showImportPass = false;
  var importStrategy = 'replace'; // 'replace' | 'merge'
  var isImporting = false;
  var openProfileLogsId = '';
  var openProfileUsageId = '';
  var profileUsageState = {};
  var pendingResetBodyScroll = false;
  var modalClosed = false;

  var backdrop = document.createElement('div');
  backdrop.className = 'agy-ai-backdrop no-focus-agent-input';

  var modal = document.createElement('div');
  modal.className = 'agy-ai-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-label', 'AI Models & API Keys');

  var handle = document.createElement('div');
  handle.className = 'agy-sheet-handle';
  handle.setAttribute('aria-label', 'Swipe down to dismiss');
  var handlePill = document.createElement('div');
  handlePill.className = 'agy-sheet-handle-pill';
  handle.appendChild(handlePill);
  modal.appendChild(handle);

  var shell = document.createElement('div');
  shell.className = 'agy-ai-shell';
  modal.appendChild(shell);

  backdrop.appendChild(modal);
  activeModalEl = backdrop;

  var swipeCtrl = (typeof window.__agAttachSwipeDismiss === 'function')
    ? window.__agAttachSwipeDismiss(backdrop, modal, closeAiModelsModal, {
        canDismiss: function () { return !isSaving && !isDraggingProfile; },
        scrollSelector: '.agy-ai-body',
        headerSelector: '.agy-ai-header',
        handleEl: handle
      })
    : null;

  function dismissSheet() {
    if (isSaving) return;
    if (swipeCtrl) {
      swipeCtrl.dismissAnimated();
    } else {
      closeAiModelsModal();
    }
  }

  function createSvgIcon(kind) {
    if (kind === 'pencil') {
      return '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11.3 2.7a1.4 1.4 0 0 1 2 2L5.5 12.5 2.5 13.5l1-3L11.3 2.7z"/></svg>';
    }
    if (kind === 'more') {
      return '<svg width="15" height="15" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><circle cx="3.5" cy="8" r="1.4"/><circle cx="8" cy="8" r="1.4"/><circle cx="12.5" cy="8" r="1.4"/></svg>';
    }
    if (kind === 'eye') {
      return '<svg width="16" height="16" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M1.8 10S5.2 4.5 10 4.5 18.2 10 18.2 10 14.8 15.5 10 15.5 1.8 10 1.8 10z"/><circle cx="10" cy="10" r="2.4"/></svg>';
    }
    if (kind === 'eyeOff') {
      return '<svg width="16" height="16" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 3l14 14"/><path d="M8.2 5C8.8 4.8 9.4 4.5 10 4.5c4.8 0 8.2 5.5 8.2 5.5a14 14 0 0 1-2.5 3.1M12.4 15.1c-.8.3-1.6.4-2.4.4-4.8 0-8.2-5.5-8.2-5.5a14 14 0 0 1 3.6-3.9"/></svg>';
    }
    if (kind === 'swapV') {
      return '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5.5 13V3M3 5.5L5.5 3L8 5.5"/><path d="M10.5 3v10M8 10.5l2.5 2.5L13 10.5"/></svg>';
    }
    return '';
  }

  function createToggleSwitch(checked, opts) {
    opts = opts || {};
    var label = document.createElement('label');
    label.className = 'agy-ai-switch' + (opts.compact ? ' sm' : '') + (checked ? ' is-on' : '') + (opts.disabled ? ' is-disabled' : '');
    if (opts.stopPropagation) {
      label.addEventListener('click', function (ev) { ev.stopPropagation(); });
    }

    var input = document.createElement('input');
    input.type = 'checkbox';
    input.className = 'agy-ai-switch-input';
    input.checked = !!checked;
    if (opts.disabled) input.disabled = true;
    if (opts.ariaLabel) input.setAttribute('aria-label', opts.ariaLabel);
    if (opts.title) {
      input.title = opts.title;
      label.title = opts.title;
    }
    if (opts.testId) input.setAttribute('data-testid', opts.testId);
    if (typeof opts.onChange === 'function') {
      input.addEventListener('change', function (ev) {
        opts.onChange(!!ev.target.checked);
      });
    }

    var track = document.createElement('span');
    track.className = 'agy-ai-switch-track';
    var thumb = document.createElement('span');
    thumb.className = 'agy-ai-switch-thumb';
    thumb.textContent = '✓';
    track.appendChild(thumb);
    label.appendChild(input);
    label.appendChild(track);

    if (opts.label) {
      var txt = document.createElement('span');
      txt.className = 'agy-ai-switch-text';
      txt.textContent = opts.label;
      label.appendChild(txt);
    }
    return label;
  }

  function getProfileMonogram(name, providerId) {
    var src = String(name || providerId || 'AI').trim();
    var parts = src.split(/[\s._\-/]+/).filter(Boolean);
    if (parts.length >= 2) {
      return (parts[0].charAt(0) + parts[1].charAt(0)).toUpperCase();
    }
    return src.slice(0, 2).toUpperCase() || 'AI';
  }

  backdrop.addEventListener('click', function (ev) {
    if (ev.target === backdrop) {
      dismissSheet();
    }
  });

  function onOrchBridgeReady() {
    if (activeTab === 'orchestrator') {
      render();
    }
  }
  window.addEventListener('agy:orchestrator-bridge-ready', onOrchBridgeReady);
  window.addEventListener('agy:hybrid-orch-changed', onOrchBridgeReady);

  var cdTimer = setInterval(function () {
    if (!activeModalEl || !document.body.contains(backdrop)) return;
    var els = shell.querySelectorAll('[data-agy-cd-until]');
    if (!els || els.length === 0) return;
    var now = Date.now();
    var needsRefresh = false;
    for (var i = 0; i < els.length; i++) {
      var el = els[i];
      var until = Number(el.getAttribute('data-agy-cd-until') || 0);
      if (!until || until <= 0) continue;
      var rem = until - now;
      if (rem <= 0) {
        needsRefresh = true;
        break;
      }
      var prefix = el.getAttribute('data-agy-cd-prefix') || '';
      el.textContent = (prefix === 'EXHAUSTED')
        ? ('EXHAUSTED (' + formatDurationHuman(rem) + ')')
        : ('COOLDOWN ' + formatDurationHuman(rem));
    }
    if (needsRefresh) {
      health = getAiProfileHealthFromBridge();
      render();
    }
  }, 1000);

  var modalA11y = (typeof window !== 'undefined' && window.__agModalA11y && typeof window.__agModalA11y.attach === 'function')
    ? window.__agModalA11y.attach(backdrop, modal, dismissSheet, {
        canClose: function () { return !isSaving && !isDraggingProfile; },
        label: 'AI Models & API Keys'
      })
    : null;
  var modalEscFallback = null;
  if (!modalA11y) {
    modalEscFallback = function (ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && !ev.isComposing && !isSaving && !isDraggingProfile) {
        dismissSheet();
      }
    };
    document.addEventListener('keydown', modalEscFallback, true);
  }

  activeModalCleanup = function () {
    modalClosed = true;
    if (modalA11y) {
      try { modalA11y.detach(); } catch (_) {}
      modalA11y = null;
    }
    if (modalEscFallback) {
      try { document.removeEventListener('keydown', modalEscFallback, true); } catch (_) {}
      modalEscFallback = null;
    }
    exportPassphrase = '';
    importPassphrase = '';
    importRawText = '';
    activeModalRemoteStateListener = null;
    if (typeof activeProfileDragCleanup === 'function') {
      activeProfileDragCleanup();
      activeProfileDragCleanup = null;
    }
    clearInterval(cdTimer);
    window.removeEventListener('agy:orchestrator-bridge-ready', onOrchBridgeReady);
    window.removeEventListener('agy:hybrid-orch-changed', onOrchBridgeReady);
    if (typeof cleanupLocalHfTab === 'function') {
      cleanupLocalHfTab();
    }
    if (swipeCtrl && typeof swipeCtrl.destroy === 'function') {
      swipeCtrl.destroy();
    }
  };

  function refreshRemoteDesktopConfig(forceFull) {
    if (!isRemote || typeof loadRemoteDesktopAiConfigAsync !== 'function') return;
    if (forceFull && !remoteDesktopAiState.supported) {
      remoteDesktopAiState.loaded = false;
      remoteDesktopAiState.supported = true;
      remoteDesktopAiState.error = '';
    }
    remoteLoading = true;
    remoteLoadError = '';
    render();
    loadRemoteDesktopAiConfigAsync().then(function (res) {
      if (modalClosed || activeModalEl !== backdrop) return;
      remoteLoading = false;
      if (res && res.ok === false && res.error) {
        remoteLoadError = String(res.error);
      } else {
        remoteLoadError = '';
      }
      if (res && res.ok !== false && res.supported !== false && (forceFull || !profilesDirty)) {
        reloadFreshConfigFromBridge(true);
        if (forceFull) {
          profilesDirty = false;
        }
      }
      render();
    }, function (err) {
      if (modalClosed || activeModalEl !== backdrop) return;
      remoteLoading = false;
      remoteLoadError = String(err && err.message ? err.message : err);
      render();
    });
  }

  activeModalRemoteStateListener = function () {
    if (modalClosed || activeModalEl !== backdrop || !isRemote) return;
    if (!profilesDirty && remoteDesktopAiState.supported) {
      reloadFreshConfigFromBridge(true);
    }
    render();
  };

  activeModalSwitchListener = function (ev) {
    if (ev && ev.toId) {
      cfg.activeProfileId = ev.toId;
    }
    health = getAiProfileHealthFromBridge();
    render();
  };

  function setStatus(type, msg) {
    if (modalClosed || activeModalEl !== backdrop) return;
    statusType = type;
    statusMsg = msg;
    render();
  }

  function isProfileUsable(p) {
    if (!p) return false;
    if (isManagedLocalProfile(p)) {
      return Boolean(p.baseUrl && p.baseUrl.trim());
    }
    var hasKey = Boolean(p.apiKey && p.apiKey.trim());
    var hasCh = hasCustomHeadersConfigured(p);
    if (hasKey || hasCh) return true;
    return isKeylessProviderId(p.providerId) && Boolean(p.baseUrl && p.baseUrl.trim());
  }

  function syncManagedLocalProfilesFromFresh(targetCfg, freshCfg) {
    if (!targetCfg || !Array.isArray(targetCfg.profiles)) return;
    var freshProfiles = (freshCfg && Array.isArray(freshCfg.profiles)) ? freshCfg.profiles : [];
    var freshLocalMap = {};
    var freshLocalOrder = [];
    freshProfiles.forEach(function (fp) {
      if (isManagedLocalProfile(fp)) {
        freshLocalMap[fp.id] = fp;
        freshLocalOrder.push(fp.id);
      }
    });
    var seen = {};
    var merged = [];
    targetCfg.profiles.forEach(function (p) {
      if (!p) return;
      if (isManagedLocalProfile(p)) {
        var fresh = freshLocalMap[p.id];
        if (!fresh) return;
        seen[p.id] = true;
        var updated = JSON.parse(JSON.stringify(fresh));
        if (profilesDirty && typeof p.enabled === 'boolean') {
          updated.enabled = p.enabled;
        }
        merged.push(updated);
      } else {
        merged.push(p);
      }
    });
    freshLocalOrder.forEach(function (fid) {
      if (!seen[fid]) {
        merged.push(JSON.parse(JSON.stringify(freshLocalMap[fid])));
      }
    });
    targetCfg.profiles = merged;
  }

  function reloadFreshConfigFromBridge(forceFull) {
    invalidateModelDisplayCache();
    var fresh = loadAiConfig();
    if (!Array.isArray(fresh.profiles)) fresh.profiles = [];
    if (forceFull || !profilesDirty) {
      cfg = fresh;
      if (!hybridMode && !cfg.enabled) {
        cfg.enabled = true;
      }
      if (!editingProfileId || !cfg.profiles.some(function (p) { return p && p.id === editingProfileId; })) {
        editingProfileId = cfg.activeProfileId || (cfg.profiles[0] ? cfg.profiles[0].id : '');
      }
    } else {
      syncManagedLocalProfilesFromFresh(cfg, fresh);
    }
    health = getAiProfileHealthFromBridge();
  }

  function hasCustomHeadersConfigured(p) {
    return Boolean(p && p.customHeaders && typeof p.customHeaders === 'object' && Object.keys(p.customHeaders).length > 0);
  }

  function formatCustomHeadersText(headersObj) {
    if (!headersObj || typeof headersObj !== 'object') return '';
    return Object.keys(headersObj).map(function (k) {
      return k + ': ' + headersObj[k];
    }).join('\n');
  }

  function parseCustomHeadersText(rawText) {
    var trimmed = String(rawText || '').trim();
    if (!trimmed) return {};
    if (trimmed.charAt(0) === '{') {
      try {
        var parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          var clean = {};
          Object.keys(parsed).forEach(function (k) {
            if (k && parsed[k] !== undefined && parsed[k] !== null) {
              var ck = String(k).trim();
              var cv = String(parsed[k]).trim();
              if (isValidCustomHeaderEntry(ck, cv)) {
                clean[ck] = cv;
              }
            }
          });
          return clean;
        }
      } catch (_) {}
    }
    var out = {};
    trimmed.split(/\r?\n/).forEach(function (line) {
      var idx = line.indexOf(':');
      if (idx > 0) {
        var k = line.slice(0, idx).trim();
        var v = line.slice(idx + 1).trim();
        if (k && v && isValidCustomHeaderEntry(k, v)) out[k] = v;
      }
    });
    return out;
  }

  function formatTokenCount(tokens) {
    var n = Number(tokens || 0);
    if (!n || n <= 0) return '';
    if (n >= 1000000) return (n / 1048576 >= 1 ? Math.round(n / 1048576) : (n / 1000000).toFixed(1)) + 'M ctx';
    if (n >= 1000) return Math.round(n / 1000) + 'K ctx';
    return n + ' ctx';
  }

  function parseMaxCtxInput(raw) {
    var s = String(raw == null ? '' : raw).trim().replace(/[,_\s]/g, '');
    if (!/^\d+$/.test(s)) return 0;
    var n = Number(s);
    if (!isFinite(n) || !Number.isInteger(n) || n <= 0 || n > 100000000) return 0;
    return n;
  }

  function getEditedProfile() {
    for (var i = 0; i < cfg.profiles.length; i++) {
      if (cfg.profiles[i] && cfg.profiles[i].id === editingProfileId) {
        return cfg.profiles[i];
      }
    }
    if (cfg.profiles.length > 0) {
      editingProfileId = cfg.profiles[0].id;
      return cfg.profiles[0];
    }
    return null;
  }

  function getProfilePillInfo(p) {
    if (!p || p.enabled === false) {
      return { cls: 'off', label: 'DISABLED', err: '', hardBlocked: false, untilMs: 0, prefix: '' };
    }
    var st = (health && health.profiles && health.profiles[p.id]) ? health.profiles[p.id] : null;
    if (st && st.status === 'exhausted') {
      var exPermanent = Boolean(st.permanent);
      var exRem = Number(st.cooldownRemainingMs || 0);
      var exLabel = exPermanent || exRem <= 0
        ? 'EXHAUSTED'
        : ('EXHAUSTED (' + formatDurationHuman(exRem) + ')');
      return {
        cls: 'err',
        label: exLabel,
        err: st.lastError || '',
        hardBlocked: true,
        untilMs: (!exPermanent && exRem > 0) ? (Date.now() + exRem) : 0,
        prefix: 'EXHAUSTED'
      };
    }
    if (st && st.status === 'auth_error') {
      return {
        cls: 'err',
        label: 'AUTH ERR',
        err: st.lastError || '',
        hardBlocked: true,
        untilMs: 0,
        prefix: ''
      };
    }
    if (st && st.inCooldown && Number(st.cooldownRemainingMs || 0) > 0) {
      var rem = Number(st.cooldownRemainingMs || 0);
      return {
        cls: 'warn',
        label: 'COOLDOWN ' + formatDurationHuman(rem),
        err: st.lastError || '',
        hardBlocked: false,
        untilMs: Date.now() + rem,
        prefix: 'COOLDOWN'
      };
    }
    if (!isProfileUsable(p)) {
      return { cls: 'off', label: 'NO KEY', err: '', hardBlocked: false, untilMs: 0, prefix: '' };
    }
    if (p.id === cfg.activeProfileId) {
      return { cls: 'active', label: 'ACTIVE', err: '', hardBlocked: false, untilMs: 0, prefix: '' };
    }
    return { cls: 'ok', label: 'READY', err: '', hardBlocked: false, untilMs: 0, prefix: '' };
  }

  function hasAnyCooldownOrError() {
    if (!health || !health.profiles) return false;
    var keys = Object.keys(health.profiles);
    for (var i = 0; i < keys.length; i++) {
      var st = health.profiles[keys[i]];
      if (st && (st.inCooldown || st.consecutiveFailures > 0 || st.status === 'exhausted' || st.status === 'auth_error')) {
        return true;
      }
    }
    return Boolean(health.recentSwitches && health.recentSwitches.length > 0);
  }

  var savedThinkingEfforts = (typeof WeakMap === 'function') ? new WeakMap() : null;

  function isLocalProfileObj(prof) {
    if (!prof) return false;
    if (prof.managedLocalLlm === true || prof.id === 'local-huggingface') return true;
    var url = String(prof.baseUrl || '').trim();
    return /^https?:\/\/(127\.0\.0\.1|localhost|\[::1\])(?:\:\d+)?(\/|$)/i.test(url);
  }

  function defaultEffortsForProfile(prof) {
    if (isLocalProfileObj(prof)) return [];
    if (prof && (prof.wireProtocol === 'anthropic' || prof.wireProtocol === 'genai')) {
      return ['none', 'low', 'medium', 'high'];
    }
    return ['low', 'medium', 'high'];
  }

  function isReasoningModelIdJs(idVal) {
    var low = String(idVal || '').toLowerCase();
    if (!low) return false;
    return low.indexOf('o1') !== -1 || low.indexOf('o3') !== -1 || low.indexOf('o4') !== -1
      || low.indexOf('reasoner') !== -1 || low.indexOf('-r1') !== -1 || low.indexOf('/r1') !== -1
      || low.indexOf('qwq') !== -1 || low.indexOf('qwen3') !== -1 || low.indexOf('thinking') !== -1
      || low.indexOf('claude-3-7') !== -1 || low.indexOf('claude-sonnet-4') !== -1
      || low.indexOf('claude-opus-4') !== -1 || low.indexOf('claude-4') !== -1
      || low.indexOf('claude-sonnet-5') !== -1 || low.indexOf('claude-opus-5') !== -1
      || low.indexOf('claude-5') !== -1 || low.indexOf('claude-fable') !== -1
      || low.indexOf('gemini-2.5') !== -1 || low.indexOf('gemini-3') !== -1
      || low.indexOf('grok-3-mini') !== -1 || low.indexOf('grok-4') !== -1
      || low.indexOf('gpt-5') !== -1 || low.indexOf('gpt-6') !== -1
      || low.indexOf('deepseek-v4') !== -1 || low.indexOf('kimi-k3') !== -1
      || low.indexOf('glm-4.5') !== -1 || low.indexOf('glm-5') !== -1
      || low.indexOf('magistral') !== -1 || low.indexOf('2.5') !== -1;
  }

  function formatEffortLabelJs(ef) {
    var s = String(ef || '').trim().toLowerCase();
    if (s === 'none' || s === 'off') return 'Off';
    if (s === 'minimal') return 'Minimal';
    if (s === 'low') return 'Low';
    if (s === 'medium') return 'Medium';
    if (s === 'high') return 'High';
    if (s === 'xhigh' || s === 'extra high' || s === 'extra') return 'Extra High';
    if (s === 'max') return 'Max';
    return ef ? String(ef) : '';
  }

  function applyTestResultToProfile(targetProf, res) {
    if (!targetProf || !res || !res.ok) return 0;
    if (targetProf.capabilitiesSchemaVersion !== 2) {
      targetProf.capabilitiesSchemaVersion = 2;
      profilesDirty = true;
    }
    var existingMap = {};
    (targetProf.models || []).forEach(function (m) {
      if (m && m.modelId) existingMap[m.modelId] = m;
    });
    var added = 0;
    var fetchedList = Array.isArray(res.models) ? res.models : [];
    fetchedList.forEach(function (m) {
      if (!m || !m.modelId) return;
      var ex = existingMap[m.modelId];
      if (!ex) {
        targetProf.models = targetProf.models || [];
        targetProf.models.push(m);
        existingMap[m.modelId] = m;
        added++;
      } else {
        if (Array.isArray(m.supportedEfforts)) {
          ex.supportedEfforts = m.supportedEfforts;
          profilesDirty = true;
        }
        if (m.defaultEffort && ex.defaultEffort !== m.defaultEffort) {
          ex.defaultEffort = m.defaultEffort;
          profilesDirty = true;
        }
        if (Array.isArray(m.supportedEfforts) && m.supportedEfforts.length === 0 && !m.defaultEffort && ex.defaultEffort) {
          delete ex.defaultEffort;
          profilesDirty = true;
        }
        if (typeof m.supportsThinking === 'boolean' && ex.supportsThinking !== m.supportsThinking) {
          ex.supportsThinking = m.supportsThinking;
          profilesDirty = true;
        }
        if (m.maxTokens > 0 && ex.maxTokens !== m.maxTokens) {
          ex.maxTokens = m.maxTokens;
          profilesDirty = true;
        }
        if (m.maxOutputTokens > 0 && ex.maxOutputTokens !== m.maxOutputTokens) {
          ex.maxOutputTokens = m.maxOutputTokens;
          profilesDirty = true;
        }
      }
    });
    if (added > 0) profilesDirty = true;
    return added;
  }

  function saveProfilesConfig() {
    if (isSaving) return;

    // Reconcile fresh managed local profiles (e.g. written by LocalLlmManager.syncAiProfile)
    // so saving Profiles/Edit never overwrites downloaded Local models or flags with a stale snapshot.
    syncManagedLocalProfilesFromFresh(cfg, loadAiConfig());

    var validProfiles = cfg.profiles.filter(isProfileUsable);
    if (cfg.enabled && validProfiles.length === 0) {
      setStatus('err', 'Configure at least 1 profile with an API Key (or Base URL for Custom endpoints) first.');
      return;
    }
    if (validProfiles.length > 0 && validProfiles.length < cfg.profiles.length) {
      cfg.profiles = cfg.profiles.filter(function (p) { return isProfileUsable(p); });
    }
    cfg.profiles.forEach(function (p, i) {
      if (p) p.priority = i;
    });

    var enabledValid = cfg.profiles.filter(function (p) {
      return p && p.enabled !== false && isProfileUsable(p);
    });
    if (cfg.enabled && enabledValid.length === 0) {
      setStatus('err', 'Enable at least 1 configured API profile before saving.');
      return;
    }

    var activeOk = enabledValid.some(function (p) { return p.id === cfg.activeProfileId; });
    if (!activeOk && enabledValid.length > 0) {
      cfg.activeProfileId = enabledValid[0].id;
    }

    syncLegacyProvidersFromProfiles(cfg);

    isSaving = true;
    if (isRemote) {
      setStatus('ok', 'Saving API keys to Desktop & refreshing models...');
      saveRemoteDesktopAiConfigAsync(cfg, loadAiSlotMapFromBridge()).then(function (res) {
        if (modalClosed || activeModalEl !== backdrop) return;
        isSaving = false;
        if (!res || !res.ok) {
          setStatus('err', (res && res.error) ? String(res.error) : 'Failed to save configuration to Desktop.');
          return;
        }
        profilesDirty = false;
        refreshInlineAiSummaries();
        if (res.cloudCodeSynced === false && res.syncNote) {
          setStatus('ok', String(res.syncNote));
          return;
        }
        dismissSheet();
      }, function (err) {
        if (modalClosed || activeModalEl !== backdrop) return;
        isSaving = false;
        setStatus('err', String(err && err.message ? err.message : err));
      });
      return;
    }

    var needsLoginExitReload = !hybridMode && isPendingAddAccountViaBridge();
    pendingLoginExitOnSave = needsLoginExitReload;
    setStatus('ok', needsLoginExitReload
      ? 'Saving API Profiles & entering BYOK mode...'
      : 'Saving & refreshing models seamlessly...');
    var ok = saveAiConfigToBridge(cfg);
    if (!ok) {
      isSaving = false;
      pendingLoginExitOnSave = false;
      setStatus('err', 'Failed to save configuration to Android Bridge.');
      return;
    }
    profilesDirty = false;
    if (needsLoginExitReload) {
      waitForCoreRestart(12000).then(function () {
        reloadHostApp();
      });
    } else {
      isSaving = false;
      pendingLoginExitOnSave = false;
      triggerLiveAiCatalogRefresh();
      dismissSheet();
    }
  }

  function renderHeaderAndTabs() {
    var header = document.createElement('div');
    header.className = 'agy-ai-header';

    var titleRow = document.createElement('div');
    titleRow.className = 'agy-ai-row';
    titleRow.style.justifyContent = 'space-between';
    titleRow.style.flexWrap = 'nowrap';
    titleRow.style.alignItems = 'center';

    var titleWrap = document.createElement('div');
    titleWrap.style.minWidth = '0';
    titleWrap.style.flex = '1';
    var h2 = document.createElement('h2');
    h2.className = 'agy-ai-title';
    h2.textContent = 'AI Models & API Keys';
    var sub = document.createElement('div');
    sub.className = 'agy-ai-subtitle';
    sub.textContent = isRemote
      ? ('Desktop (' + getRemoteTargetName() + ') — Multi-profile BYOK & Hybrid Orchestrator')
      : 'Multi-profile BYOK, auto-failover & Hybrid Orchestrator';
    titleWrap.appendChild(h2);
    titleWrap.appendChild(sub);

    var byokReady = cfg.enabled && cfg.profiles.some(function (p) {
      return p && p.enabled !== false && isProfileUsable(p);
    });
    var coexPill = document.createElement('span');
    if (isRemote && !remoteDesktopAiState.loaded) {
      coexPill.className = 'agy-ai-pill off';
      coexPill.textContent = remoteLoading ? 'LOADING' : 'DESKTOP';
    } else if (isRemote && !remoteDesktopAiState.supported) {
      coexPill.className = 'agy-ai-pill off';
      coexPill.textContent = 'UNAVAILABLE';
    } else {
      coexPill.className = 'agy-ai-pill ' + ((hybridMode ? cfg.enabled : byokReady) ? 'active' : 'off');
      coexPill.textContent = hybridMode
        ? (cfg.enabled ? 'BYOK ON' : 'GOOGLE ONLY')
        : (byokReady ? 'BYOK READY' : 'BYOK SETUP');
    }

    titleRow.appendChild(titleWrap);
    titleRow.appendChild(coexPill);
    header.appendChild(titleRow);

    if (isRemote && remoteDesktopAiState.loaded && !remoteDesktopAiState.supported) {
      shell.appendChild(header);
      return;
    }

    var tabs = document.createElement('div');
    tabs.className = 'agy-ai-tabs';

    var tabDefs = [
      { id: 'profiles', label: 'Profiles (' + cfg.profiles.length + ')' },
      { id: 'edit', label: 'Edit', title: 'Edit Profile' },
      { id: 'orchestrator', label: 'Orchestrator' },
      { id: 'local', label: 'Local' }
    ];

    tabDefs.forEach(function (td) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-ai-tab' + (activeTab === td.id ? ' active' : '');
      btn.textContent = td.label;
      btn.title = td.title || td.label;
      btn.addEventListener('click', function () {
        if (activeTab === td.id) return;
        blurEditableActiveElement();
        closeOptionPicker({ force: true });
        activeTab = td.id;
        statusMsg = '';
        pendingResetBodyScroll = true;
        if (td.id !== 'local') {
          reloadFreshConfigFromBridge(false);
        }
        if (td.id === 'edit' && cfg.profiles.length === 0) {
          ensureAtLeastOneProfile();
          profilesDirty = true;
        }
        if (td.id === 'edit') {
          editSubTab = 'connection';
        }
        render();
      });
      tabs.appendChild(btn);
    });

    header.appendChild(tabs);
    shell.appendChild(header);
  }

  function renderModeBanner(body) {
    if (hybridMode) {
      var coexSec = document.createElement('div');
      coexSec.className = 'agy-ai-section';
      var coexRow = document.createElement('div');
      coexRow.className = 'agy-ai-row';
      coexRow.style.justifyContent = 'space-between';

      var coexInfo = document.createElement('div');
      coexInfo.style.flex = '1 1 200px';
      var coexTitle = document.createElement('div');
      coexTitle.style.fontWeight = '600';
      coexTitle.style.fontSize = 'var(--text-sm, 12px)';
      coexTitle.textContent = 'Coexist with Google Account';
      var coexHint = document.createElement('div');
      coexHint.className = 'agy-ai-hint';
      coexHint.textContent = isRemote
        ? 'Custom API Key profiles edited here are saved directly to Desktop and coexist with Desktop Google Account models.'
        : 'Custom API Key models appear in their own Model Picker section while Google Account stays active.';
      coexInfo.appendChild(coexTitle);
      coexInfo.appendChild(coexHint);

      var coexToggle = createToggleSwitch(!!cfg.enabled, {
        label: cfg.enabled ? 'On' : 'Off',
        ariaLabel: 'Coexist with Google Account',
        onChange: function (isChecked) {
          blurActiveElementForNonTextAction();
          cfg.enabled = isChecked;
          profilesDirty = true;
          if (cfg.enabled) {
            ensureAtLeastOneProfile();
            if (!editingProfileId && cfg.profiles[0]) editingProfileId = cfg.profiles[0].id;
          }
          statusMsg = '';
          render();
        }
      });

      coexRow.appendChild(coexInfo);
      coexRow.appendChild(coexToggle);
      coexSec.appendChild(coexRow);

      if (isRemote) {
        var remoteActions = document.createElement('div');
        remoteActions.className = 'agy-ai-row';
        remoteActions.style.marginTop = '8px';

        var reloadDeskBtn = document.createElement('button');
        reloadDeskBtn.type = 'button';
        reloadDeskBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        reloadDeskBtn.setAttribute('data-testid', 'byok-remote-reload-desktop-btn');
        reloadDeskBtn.disabled = remoteLoading || isSaving;
        reloadDeskBtn.textContent = remoteLoading ? 'Reloading...' : 'Reload from Desktop';
        reloadDeskBtn.addEventListener('click', function () {
          refreshRemoteDesktopConfig(true);
        });
        remoteActions.appendChild(reloadDeskBtn);
        coexSec.appendChild(remoteActions);
      }
      body.appendChild(coexSec);
      return;
    }

    var byokSec = document.createElement('div');
    byokSec.className = 'agy-ai-section';
    var byokRow = document.createElement('div');
    byokRow.className = 'agy-ai-row';
    byokRow.style.justifyContent = 'space-between';

    var byokInfo = document.createElement('div');
    byokInfo.style.flex = '1 1 200px';
    var byokTitle = document.createElement('div');
    byokTitle.style.fontWeight = '600';
    byokTitle.style.fontSize = 'var(--text-sm, 12px)';
    byokTitle.textContent = 'No-Login BYOK Mode';
    var byokHint = document.createElement('div');
    byokHint.className = 'agy-ai-hint';
    byokHint.textContent = 'Using your own API keys without a Google account.';
    byokInfo.appendChild(byokTitle);
    byokInfo.appendChild(byokHint);

    var googleBtn = document.createElement('button');
    googleBtn.type = 'button';
    googleBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    googleBtn.textContent = 'Sign in with Google';
    googleBtn.addEventListener('click', function () {
      beginGoogleSignInViaBridge();
      dismissSheet();
    });

    byokRow.appendChild(byokInfo);
    byokRow.appendChild(googleBtn);
    byokSec.appendChild(byokRow);
    body.appendChild(byokSec);
  }

  function resetTransferState() {
    transferMode = '';
    exportPassphrase = '';
    exportPreviewText = '';
    showExportPass = false;
    isExporting = false;
    importRawText = '';
    importPassphrase = '';
    showImportPass = false;
    isImporting = false;
  }

  function makeBundleFilename(encrypted) {
    var d = new Date();
    var pad = function (n) { return n < 10 ? ('0' + n) : String(n); };
    var stamp = d.getFullYear() + pad(d.getMonth() + 1) + pad(d.getDate());
    return 'agy-byok-profiles-' + stamp + (encrypted ? '.enc.json' : '.json');
  }

  function renderTransferPanel(container) {
    if (!transferMode) return;
    var panel = document.createElement('div');
    panel.className = 'agy-ai-transfer-panel';
    panel.setAttribute('data-testid', 'byok-transfer-panel');
    panel.setAttribute('data-mode', transferMode);

    if (transferMode === 'export') {
      var exHead = document.createElement('div');
      exHead.className = 'agy-ai-transfer-head';
      var exTitle = document.createElement('span');
      exTitle.className = 'agy-ai-label';
      exTitle.style.margin = '0';
      exTitle.textContent = 'Export BYOK Profiles';
      var exBadge = document.createElement('span');
      exBadge.className = 'agy-ai-transfer-badge' + (exportPassphrase ? ' enc' : '');
      exBadge.textContent = exportPassphrase ? 'AES-256-GCM Encrypted' : 'Plaintext JSON';
      exHead.appendChild(exTitle);
      exHead.appendChild(exBadge);
      panel.appendChild(exHead);

      var exHint = document.createElement('div');
      exHint.className = 'agy-ai-hint';
      exHint.textContent = 'Exports agy-byok-bundle-v1 compatible with Desktop Companion Hybrid Proxy and Android backups. Enter a passphrase to encrypt with PBKDF2-SHA256 + AES-256-GCM (recommended).';
      panel.appendChild(exHint);

      var passRow = document.createElement('div');
      passRow.className = 'agy-ai-row';
      var passInput = document.createElement('input');
      passInput.type = showExportPass ? 'text' : 'password';
      passInput.className = 'agy-ai-input';
      passInput.setAttribute('data-testid', 'byok-export-passphrase');
      passInput.autocomplete = 'off';
      passInput.spellcheck = false;
      passInput.placeholder = 'Passphrase (optional, encrypts bundle)';
      passInput.value = exportPassphrase;
      passInput.addEventListener('input', function (e) {
        exportPassphrase = e.target.value || '';
        exBadge.className = 'agy-ai-transfer-badge' + (exportPassphrase ? ' enc' : '');
        exBadge.textContent = exportPassphrase ? 'AES-256-GCM Encrypted' : 'Plaintext JSON';
      });
      var togglePassBtn = document.createElement('button');
      togglePassBtn.type = 'button';
      togglePassBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      togglePassBtn.textContent = showExportPass ? 'Hide' : 'Show';
      togglePassBtn.addEventListener('click', function () {
        showExportPass = !showExportPass;
        render();
      });
      passRow.appendChild(passInput);
      passRow.appendChild(togglePassBtn);
      panel.appendChild(passRow);

      var exBtns = document.createElement('div');
      exBtns.className = 'agy-ai-row';

      function buildExportBundle(onReady) {
        if (isExporting) return;
        var validCount = (cfg.profiles || []).filter(isProfileUsable).length;
        if (validCount === 0 && (cfg.profiles || []).length === 0) {
          setStatus('err', 'Add at least 1 API profile before exporting.');
          return;
        }
        isExporting = true;
        render();
        var passCopy = exportPassphrase;
        var currentSlotMap = loadAiSlotMapFromBridge();
        exportByokBundle(cfg, { passphrase: passCopy, slotMap: currentSlotMap }).then(function (bundleObj) {
          isExporting = false;
          var jsonStr = JSON.stringify(bundleObj, null, 2);
          onReady(bundleObj, jsonStr);
        }, function (err) {
          isExporting = false;
          setStatus('err', 'Export failed: ' + String(err && err.message ? err.message : err));
        });
      }

      var dlBtn = document.createElement('button');
      dlBtn.type = 'button';
      dlBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
      dlBtn.setAttribute('data-testid', 'byok-export-download');
      dlBtn.disabled = isExporting;
      dlBtn.textContent = isExporting ? 'Encrypting...' : 'Download .json';
      dlBtn.addEventListener('click', function () {
        buildExportBundle(function (bundleObj, jsonStr) {
          var fname = makeBundleFilename(Boolean(bundleObj.encrypted));
          var res = downloadJsonBundleFile(jsonStr, fname);
          if (res && res.ok) {
            exportPassphrase = '';
            showExportPass = false;
            setStatus('ok', (bundleObj.encrypted ? 'Encrypted' : 'Plaintext') + ' bundle saved as ' + fname + ' (' + cfg.profiles.length + ' profile(s)).');
          } else {
            setStatus('err', 'Download failed: ' + (res && res.error ? res.error : 'Unknown error'));
          }
        });
      });

      var copyJsonBtn = document.createElement('button');
      copyJsonBtn.type = 'button';
      copyJsonBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      copyJsonBtn.setAttribute('data-testid', 'byok-export-copy');
      copyJsonBtn.disabled = isExporting;
      copyJsonBtn.textContent = 'Copy JSON';
      copyJsonBtn.addEventListener('click', function () {
        buildExportBundle(function (bundleObj, jsonStr) {
          var prettyStr = jsonStr || JSON.stringify(bundleObj, null, 2);
          var compactStr = JSON.stringify(bundleObj);
          var tryCopy = function () {
            return copyBundleTextToClipboard(prettyStr).then(function (copied) {
              if (!copied && compactStr.length < prettyStr.length) {
                return copyBundleTextToClipboard(compactStr).then(function (copiedCompact) {
                  if (copiedCompact) {
                    exportPreviewText = compactStr;
                    return true;
                  }
                  exportPreviewText = prettyStr;
                  return false;
                });
              }
              exportPreviewText = prettyStr;
              return copied;
            });
          };
          tryCopy().then(function (copied) {
            if (copied) {
              exportPassphrase = '';
              showExportPass = false;
              setStatus('ok', (bundleObj.encrypted ? 'Encrypted' : 'Plaintext') + ' bundle JSON copied to clipboard (' + cfg.profiles.length + ' profile(s)).');
            } else {
              render();
              setStatus('err', 'Clipboard access unavailable — JSON shown below for manual copy or use Download .json.');
            }
          });
        });
      });

      var closeExBtn = document.createElement('button');
      closeExBtn.type = 'button';
      closeExBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      closeExBtn.textContent = 'Close';
      closeExBtn.addEventListener('click', function () {
        resetTransferState();
        statusMsg = '';
        render();
      });

      exBtns.appendChild(dlBtn);
      exBtns.appendChild(copyJsonBtn);
      exBtns.appendChild(closeExBtn);
      panel.appendChild(exBtns);

      if (exportPreviewText) {
        var exPrevHint = document.createElement('div');
        exPrevHint.className = 'agy-ai-hint';
        exPrevHint.textContent = 'Manual clipboard fallback — tap the JSON box below to select all:'; 
        panel.appendChild(exPrevHint);
        var exPrevArea = document.createElement('textarea');
        exPrevArea.className = 'agy-ai-transfer-textarea';
        exPrevArea.setAttribute('readonly', '');
        exPrevArea.setAttribute('data-testid', 'byok-export-preview');
        exPrevArea.value = exportPreviewText;
        exPrevArea.addEventListener('click', function () {
          try { exPrevArea.select(); exPrevArea.setSelectionRange(0, exPrevArea.value.length); } catch (_) {}
        });
        panel.appendChild(exPrevArea);
      }

      container.appendChild(panel);
      return;
    }

    // Import panel
    var imHead = document.createElement('div');
    imHead.className = 'agy-ai-transfer-head';
    var imTitle = document.createElement('span');
    imTitle.className = 'agy-ai-label';
    imTitle.style.margin = '0';
    imTitle.textContent = 'Import BYOK Profiles';
    var inspection = inspectByokBundleText(importRawText);
    var imBadge = document.createElement('span');
    imBadge.setAttribute('data-testid', 'byok-import-detected');
    if (inspection.empty) {
      imBadge.className = 'agy-ai-transfer-badge';
      imBadge.textContent = 'agy-byok-bundle-v1';
    } else if (!inspection.ok) {
      imBadge.className = 'agy-ai-transfer-badge err';
      imBadge.textContent = inspection.error || 'Invalid JSON';
    } else if (inspection.encrypted) {
      imBadge.className = 'agy-ai-transfer-badge enc';
      imBadge.textContent = 'Encrypted (AES-256-GCM)';
    } else {
      imBadge.className = 'agy-ai-transfer-badge ok';
      imBadge.textContent = 'Plaintext (' + (inspection.profileCount || 0) + ' profile(s))';
    }
    imHead.appendChild(imTitle);
    imHead.appendChild(imBadge);
    panel.appendChild(imHead);

    var srcRow = document.createElement('div');
    srcRow.className = 'agy-ai-row';

    var fileInput = document.createElement('input');
    fileInput.type = 'file';
    fileInput.accept = '.json,application/json';
    fileInput.style.display = 'none';
    fileInput.setAttribute('data-testid', 'byok-import-file-input');
    fileInput.addEventListener('change', function (ev) {
      var files = ev.target && ev.target.files;
      if (!files || !files[0]) return;
      var file = files[0];
      if (file.size > BYOK_BUNDLE_MAX_BYTES) {
        setStatus('err', 'Selected file exceeds 2 MB limit.');
        return;
      }
      var reader = new FileReader();
      reader.onload = function () {
        importRawText = typeof reader.result === 'string' ? reader.result : '';
        statusMsg = '';
        render();
      };
      reader.onerror = function () {
        setStatus('err', 'Failed to read selected JSON file.');
      };
      reader.readAsText(file, 'utf-8');
    });
    panel.appendChild(fileInput);

    var pickFileBtn = document.createElement('button');
    pickFileBtn.type = 'button';
    pickFileBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    pickFileBtn.setAttribute('data-testid', 'byok-import-file-btn');
    pickFileBtn.textContent = 'Choose .json File';
    pickFileBtn.addEventListener('click', function () {
      fileInput.click();
    });

    var pasteBtn = document.createElement('button');
    pasteBtn.type = 'button';
    pasteBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    pasteBtn.setAttribute('data-testid', 'byok-import-paste-btn');
    pasteBtn.textContent = 'Paste Clipboard';
    pasteBtn.addEventListener('click', function () {
      readBundleTextFromClipboard().then(function (txt) {
        if (!txt || !txt.trim()) {
          try { imArea.focus(); } catch (_) {}
          setStatus('err', 'Clipboard is empty or unreadable — tap the box below and choose Paste.');
          return;
        }
        importRawText = txt;
        statusMsg = '';
        render();
      });
    });

    srcRow.appendChild(pickFileBtn);
    srcRow.appendChild(pasteBtn);
    panel.appendChild(srcRow);

    var imArea = document.createElement('textarea');
    imArea.className = 'agy-ai-transfer-textarea';
    imArea.setAttribute('data-testid', 'byok-import-textarea');
    imArea.placeholder = 'Paste agy-byok-bundle-v1 JSON here or choose a .json file above...';
    imArea.value = importRawText;

    function syncImportBadge(nextText, forceRenderOnEncChange) {
      var prevEnc = Boolean(inspectByokBundleText(importRawText).encrypted);
      importRawText = typeof nextText === 'string' ? nextText : (imArea.value || '');
      var nextInsp = inspectByokBundleText(importRawText);
      if (forceRenderOnEncChange && Boolean(nextInsp.encrypted) !== prevEnc) {
        render();
        return;
      }
      if (nextInsp.empty) {
        imBadge.className = 'agy-ai-transfer-badge';
        imBadge.textContent = 'agy-byok-bundle-v1';
      } else if (!nextInsp.ok) {
        imBadge.className = 'agy-ai-transfer-badge err';
        imBadge.textContent = nextInsp.error || 'Invalid JSON';
      } else if (nextInsp.encrypted) {
        imBadge.className = 'agy-ai-transfer-badge enc';
        imBadge.textContent = 'Encrypted (AES-256-GCM)';
      } else {
        imBadge.className = 'agy-ai-transfer-badge ok';
        imBadge.textContent = 'Plaintext (' + (nextInsp.profileCount || 0) + ' profile(s))';
      }
    }

    imArea.addEventListener('input', function (e) {
      syncImportBadge(e.target.value || '', true);
    });
    imArea.addEventListener('paste', function (ev) {
      var pasted = '';
      try {
        if (ev && ev.clipboardData && typeof ev.clipboardData.getData === 'function') {
          pasted = ev.clipboardData.getData('text') || '';
        }
      } catch (_) {}
      if (pasted) {
        syncImportBadge(pasted, true);
        return;
      }
      setTimeout(function () {
        if (!imArea || !imArea.parentNode) return;
        syncImportBadge(imArea.value || '', true);
      }, 0);
    });
    panel.appendChild(imArea);

    if (inspection.encrypted) {
      var imPassRow = document.createElement('div');
      imPassRow.className = 'agy-ai-row';
      var imPassInput = document.createElement('input');
      imPassInput.type = showImportPass ? 'text' : 'password';
      imPassInput.className = 'agy-ai-input';
      imPassInput.setAttribute('data-testid', 'byok-import-passphrase');
      imPassInput.autocomplete = 'off';
      imPassInput.spellcheck = false;
      imPassInput.placeholder = 'Enter bundle passphrase to decrypt';
      imPassInput.value = importPassphrase;
      imPassInput.addEventListener('input', function (e) {
        importPassphrase = e.target.value || '';
      });
      var imTogglePass = document.createElement('button');
      imTogglePass.type = 'button';
      imTogglePass.className = 'agy-ai-btn agy-ai-btn-sm';
      imTogglePass.textContent = showImportPass ? 'Hide' : 'Show';
      imTogglePass.addEventListener('click', function () {
        showImportPass = !showImportPass;
        render();
      });
      imPassRow.appendChild(imPassInput);
      imPassRow.appendChild(imTogglePass);
      panel.appendChild(imPassRow);
    }

    var modeRow = document.createElement('div');
    modeRow.className = 'agy-ai-row';
    var modeHint = document.createElement('span');
    modeHint.className = 'agy-ai-hint';
    modeHint.textContent = 'Import mode:';
    var repBtn = document.createElement('button');
    repBtn.type = 'button';
    repBtn.className = 'agy-ai-preset-chip' + (importStrategy === 'replace' ? ' active' : '');
    repBtn.textContent = 'Replace all';
    repBtn.addEventListener('click', function () {
      importStrategy = 'replace';
      render();
    });
    var mrgBtn = document.createElement('button');
    mrgBtn.type = 'button';
    mrgBtn.className = 'agy-ai-preset-chip' + (importStrategy === 'merge' ? ' active' : '');
    mrgBtn.textContent = 'Merge';
    mrgBtn.addEventListener('click', function () {
      importStrategy = 'merge';
      render();
    });
    modeRow.appendChild(modeHint);
    modeRow.appendChild(repBtn);
    modeRow.appendChild(mrgBtn);
    panel.appendChild(modeRow);

    var imBtns = document.createElement('div');
    imBtns.className = 'agy-ai-row';

    var applyImportBtn = document.createElement('button');
    applyImportBtn.type = 'button';
    applyImportBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    applyImportBtn.setAttribute('data-testid', 'byok-import-apply');
    applyImportBtn.disabled = isImporting;
    applyImportBtn.textContent = isImporting ? 'Importing...' : 'Import & Apply';
    applyImportBtn.addEventListener('click', function () {
      if (isImporting) return;
      isImporting = true;
      render();
      importByokBundle(importRawText, importPassphrase).then(function (res) {
        isImporting = false;
        if (!res || !res.ok) {
          setStatus('err', (res && res.error) ? res.error : 'Import validation failed.');
          return;
        }
        var nextCfg = mergeImportedProfilesIntoConfig(cfg, res.config, importStrategy);
        if (isRemote) {
          isImporting = true;
          render();
          var mergedSlots = Object.assign({}, loadAiSlotMapFromBridge(), (res.slotMap && typeof res.slotMap === 'object') ? res.slotMap : {});
          saveRemoteDesktopAiConfigAsync(nextCfg, mergedSlots).then(function (saveRes) {
            if (modalClosed || activeModalEl !== backdrop) return;
            isImporting = false;
            if (!saveRes || !saveRes.ok) {
              setStatus('err', (saveRes && saveRes.error) ? String(saveRes.error) : 'Validated bundle, but failed to save to Desktop.');
              return;
            }
            cfg = nextCfg;
            editingProfileId = cfg.activeProfileId || (cfg.profiles[0] ? cfg.profiles[0].id : '');
            profilesDirty = false;
            resetTransferState();
            refreshInlineAiSummaries();
            setStatus('ok', 'Imported ' + res.profileCount + ' profile(s) (' + (res.encrypted ? 'decrypted AES-256-GCM' : 'plaintext') + ') and saved to Desktop.');
          }, function (err) {
            if (modalClosed || activeModalEl !== backdrop) return;
            isImporting = false;
            setStatus('err', 'Import save error: ' + String(err && err.message ? err.message : err));
          });
          return;
        }
        var needsImportLoginExitReload = !hybridMode && isPendingAddAccountViaBridge();
        var saved = saveAiConfigToBridge(nextCfg);
        if (!saved) {
          setStatus('err', 'Validated bundle, but failed to save to Android Bridge.');
          return;
        }
        if (res.slotMap && Object.keys(res.slotMap).length > 0) {
          saveAiSlotMapToBridge(res.slotMap);
        }
        cfg = nextCfg;
        editingProfileId = cfg.activeProfileId || (cfg.profiles[0] ? cfg.profiles[0].id : '');
        profilesDirty = false;
        resetTransferState();
        if (needsImportLoginExitReload) {
          setStatus('ok', 'Imported ' + res.profileCount + ' profile(s) and entering BYOK mode...');
          waitForCoreRestart(12000).then(function () {
            reloadHostApp();
          });
        } else {
          triggerLiveAiCatalogRefresh();
          setStatus('ok', 'Imported ' + res.profileCount + ' profile(s) (' + (res.encrypted ? 'decrypted AES-256-GCM' : 'plaintext') + ') and saved.');
        }
      }, function (err) {
        isImporting = false;
        setStatus('err', 'Import error: ' + String(err && err.message ? err.message : err));
      });
    });

    var cancelImBtn = document.createElement('button');
    cancelImBtn.type = 'button';
    cancelImBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    cancelImBtn.textContent = 'Cancel';
    cancelImBtn.addEventListener('click', function () {
      resetTransferState();
      statusMsg = '';
      render();
    });

    imBtns.appendChild(applyImportBtn);
    imBtns.appendChild(cancelImBtn);
    panel.appendChild(imBtns);
    container.appendChild(panel);
  }

  function ensureProfileUsageState(id) {
    if (!profileUsageState[id]) {
      profileUsageState[id] = {
        loading: false,
        res: null,
        error: '',
        editingBilling: false,
        teamDraft: '',
        billingErr: ''
      };
    }
    return profileUsageState[id];
  }

  function supportsProfileUsage(p) {
    return Boolean(
      p &&
      !isManagedLocalProfile(p) &&
      typeof isUsageSupportedProviderId === 'function' &&
      isUsageSupportedProviderId(p.providerId) &&
      p.apiKey &&
      String(p.apiKey).trim()
    );
  }

  function getProfileUsageSubtitle(p) {
    var pid = String((p && p.providerId) || '').toLowerCase();
    if (pid === 'commandcode') return 'Check credits & rolling quota';
    if (pid === 'xai') return 'Prepaid balance & monthly spend';
    if (pid === 'openrouter') return 'Key limits & credit balance';
    if (pid === 'deepseek') return 'Remaining account balance';
    return 'Remaining usage & quota';
  }

  function formatUsageUsd(n) {
    var v = Number(n);
    if (!isFinite(v)) v = 0;
    var abs = Math.abs(v);
    var digits = abs > 0 && abs < 0.01 ? 4 : 2;
    var text = '$' + abs.toFixed(digits);
    return v < 0 ? ('-' + text) : text;
  }

  function formatUsageAmount(currency, rawStr) {
    var code = String(currency || '').trim();
    var raw = String(rawStr == null ? '' : rawStr).trim();
    if (!raw) return code || '—';
    var n = Number(raw.replace(/,/g, ''));
    if (isFinite(n)) {
      var abs = Math.abs(n);
      var digits = abs > 0 && abs < 0.01 ? 4 : 2;
      raw = abs.toFixed(digits);
      if (n < 0) raw = '-' + raw;
    }
    return code ? (code + ' ' + raw) : raw;
  }

  function requestProfileUsage(profileId) {
    var st = ensureProfileUsageState(profileId);
    st.loading = true;
    st.error = '';
    render();
    fetchAiProfileUsageAsyncViaBridge(profileId).then(function (res) {
      if (modalClosed || activeModalEl !== backdrop) return;
      var next = ensureProfileUsageState(profileId);
      next.loading = false;
      next.res = res || { ok: false, supported: true, error: 'Empty usage response' };
      next.error = (res && res.error) ? String(res.error) : '';
      if (res && res.teamId && !next.teamDraft) {
        next.teamDraft = String(res.teamId);
      }
      render();
    });
  }

  function usageStatusBadge(st, pid) {
    var res = st && st.res;
    if (st && st.loading && !(res && res.ok)) return { cls: 'enc', text: 'CHECKING' };
    if (st && st.loading) return { cls: 'enc', text: 'REFRESHING' };
    if ((res && res.needsBillingConfig) || (st && st.editingBilling)) return { cls: 'enc', text: 'SETUP' };
    if (!res || !res.ok) return { cls: 'err', text: 'ERROR' };
    var q = res.quota || {};
    if (pid === 'commandcode') {
      if (q.limited) return { cls: 'err', text: 'LIMITED' };
      if (q.belowThreshold) return { cls: 'err', text: 'LOW' };
      if (q.planId) return { cls: 'ok', text: String(q.planId) };
      return { cls: 'ok', text: 'OK' };
    }
    if (pid === 'xai') {
      var bal = Number(q.prepaidBalanceUsd || 0);
      if (bal <= 0) return { cls: 'err', text: 'LOW' };
      if (bal < 5) return { cls: 'enc', text: 'LOW' };
      return { cls: 'ok', text: 'OK' };
    }
    if (pid === 'openrouter') {
      if (q.hasLimit && Number(q.remainingPercent) <= 0) return { cls: 'err', text: 'LIMITED' };
      if (q.hasLimit && Number(q.remainingPercent) < 20) return { cls: 'enc', text: 'LOW' };
      return { cls: 'ok', text: 'OK' };
    }
    if (pid === 'deepseek') {
      return q.isAvailable ? { cls: 'ok', text: 'OK' } : { cls: 'err', text: 'UNAVAILABLE' };
    }
    return { cls: 'ok', text: 'OK' };
  }

  function addUsageRow(parent, label, value, valCls) {
    var row = document.createElement('div');
    row.className = 'agy-ai-usage-row';
    var lbl = document.createElement('span');
    lbl.className = 'agy-ai-usage-lbl';
    lbl.textContent = label;
    var val = document.createElement('span');
    val.className = 'agy-ai-usage-val' + (valCls ? (' ' + valCls) : '');
    val.textContent = value;
    row.appendChild(lbl);
    row.appendChild(val);
    parent.appendChild(row);
  }

  function addUsageBar(parent, label, pct, extra, toneOverride) {
    var row = document.createElement('div');
    row.className = 'agy-ai-usage-bar-row';
    var lbl = document.createElement('span');
    lbl.className = 'agy-ai-usage-lbl';
    lbl.textContent = label;
    var track = document.createElement('div');
    track.className = 'agy-ai-usage-bar-track';
    var fill = document.createElement('div');
    var clamped = Math.max(0, Math.min(100, Number(pct) || 0));
    var tone = toneOverride || (clamped <= 0 ? 'low' : (clamped < 50 ? 'mid' : 'high'));
    fill.className = 'agy-ai-usage-bar-fill ' + tone;
    fill.style.width = clamped + '%';
    track.appendChild(fill);
    var val = document.createElement('span');
    val.className = 'agy-ai-usage-val';
    val.textContent = extra || (clamped + '% left');
    row.appendChild(lbl);
    row.appendChild(track);
    row.appendChild(val);
    parent.appendChild(row);
  }

  function appendProfileUsagePanel(card, p) {
    var pid = String((p && p.providerId) || '').toLowerCase();
    var st = ensureProfileUsageState(p.id);
    var res = st.res;
    var panel = document.createElement('div');
    panel.className = 'agy-ai-prof-logs';
    panel.setAttribute('data-testid', 'byok-profile-usage-panel');
    panel.addEventListener('click', function (ev) { ev.stopPropagation(); });

    var head = document.createElement('div');
    head.className = 'agy-ai-transfer-head';
    var title = document.createElement('span');
    title.className = 'agy-ai-label';
    title.style.margin = '0';
    title.textContent = 'Usage: ' + (p.name || p.providerId || p.id);
    var badgeInfo = usageStatusBadge(st, pid);
    var badge = document.createElement('span');
    badge.className = 'agy-ai-transfer-badge ' + badgeInfo.cls;
    badge.textContent = badgeInfo.text;
    head.appendChild(title);
    head.appendChild(badge);
    panel.appendChild(head);

    var grid = document.createElement('div');
    grid.className = 'agy-ai-usage-grid';

    if (st.loading && !res) {
      var loadingNote = document.createElement('div');
      loadingNote.className = 'agy-ai-usage-note';
      loadingNote.textContent = 'Fetching usage & quota...';
      grid.appendChild(loadingNote);
    }

    var showBilling = pid === 'xai' && ((res && res.needsBillingConfig) || st.editingBilling);
    if (showBilling) {
      var billNote = document.createElement('div');
      billNote.className = 'agy-ai-usage-note';
      billNote.textContent = 'xAI prepaid balance uses the official Management API (management-api.x.ai). Add the Team ID and a Management API Key. The key is sent only to save billing settings and is not kept in this screen.';
      grid.appendChild(billNote);
      if (!st.teamDraft && res && res.teamId) st.teamDraft = String(res.teamId);
      var teamIn = document.createElement('input');
      teamIn.type = 'text';
      teamIn.className = 'agy-ai-input';
      teamIn.placeholder = 'xAI Team ID (from console.x.ai)';
      teamIn.value = st.teamDraft || '';
      teamIn.autocomplete = 'off';
      teamIn.addEventListener('input', function () { st.teamDraft = teamIn.value; });
      teamIn.addEventListener('click', function (ev) { ev.stopPropagation(); });
      var keyIn = document.createElement('input');
      keyIn.type = 'password';
      keyIn.className = 'agy-ai-input';
      keyIn.placeholder = (res && res.needsBillingConfig) ? 'Management API Key' : 'Management API Key (leave blank to keep saved)';
      keyIn.autocomplete = 'off';
      keyIn.addEventListener('click', function (ev) { ev.stopPropagation(); });
      grid.appendChild(teamIn);
      grid.appendChild(keyIn);
      if (st.billingErr) {
        var billErr = document.createElement('div');
        billErr.className = 'agy-ai-usage-note err';
        billErr.textContent = st.billingErr;
        grid.appendChild(billErr);
      }
      var billActions = document.createElement('div');
      billActions.className = 'agy-ai-row';
      var saveBill = document.createElement('button');
      saveBill.type = 'button';
      saveBill.className = 'agy-ai-btn agy-ai-btn-sm';
      saveBill.textContent = 'Save & Check';
      saveBill.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var teamVal = String(teamIn.value || '').trim();
        var keyVal = String(keyIn.value || '').trim();
        keyIn.value = '';
        st.teamDraft = teamVal;
        if (!teamVal || ((res && res.needsBillingConfig) && !keyVal)) {
          st.billingErr = 'Enter both Team ID and Management API Key first.';
          render();
          return;
        }
        var ok = false;
        try {
          if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
            ok = Boolean(window.Android.saveXaiBillingConfig(getBridgeToken(), p.id, keyVal, teamVal));
          }
        } catch (_) {}
        if (ok) {
          st.editingBilling = false;
          st.billingErr = '';
          requestProfileUsage(p.id);
        } else {
          st.billingErr = 'Could not save xAI billing settings.';
          render();
        }
      });
      billActions.appendChild(saveBill);
      if (res && (res.teamId || !res.needsBillingConfig)) {
        var clearBill = document.createElement('button');
        clearBill.type = 'button';
        clearBill.className = 'agy-ai-btn agy-ai-btn-sm';
        clearBill.textContent = 'Clear';
        clearBill.addEventListener('click', function (ev) {
          ev.stopPropagation();
          keyIn.value = '';
          st.teamDraft = '';
          st.editingBilling = false;
          st.billingErr = '';
          try {
            if (window.Android && typeof window.Android.saveXaiBillingConfig === 'function') {
              window.Android.saveXaiBillingConfig(getBridgeToken(), p.id, '', '');
            }
          } catch (_) {}
          requestProfileUsage(p.id);
        });
        billActions.appendChild(clearBill);
      }
      grid.appendChild(billActions);
    } else if (!st.loading && res && !res.ok && !res.needsBillingConfig) {
      var errNote = document.createElement('div');
      errNote.className = 'agy-ai-usage-note err';
      errNote.textContent = res.error || st.error || 'Unable to load usage.';
      grid.appendChild(errNote);
    } else if (res && res.ok && res.quota) {
      var q = res.quota;
      if (pid === 'commandcode') {
        var metaParts = [];
        if (q.planId) metaParts.push('Plan ' + q.planId);
        if (q.subscriptionStatus) metaParts.push(String(q.subscriptionStatus));
        if (q.periodEnd && !q.monthly) metaParts.push('Renews ' + q.periodEnd);
        if (metaParts.length) {
          var meta = document.createElement('div');
          meta.className = 'agy-ai-usage-meta';
          meta.textContent = metaParts.join(' · ');
          grid.appendChild(meta);
        }
        var ccUsedPct = function (w) {
          if (!w) return -1;
          if (w.exceeded) return 100;
          if (typeof w.usedPercent === 'number' && w.usedPercent >= 0) {
            return Math.max(0, Math.min(100, Math.round(w.usedPercent)));
          }
          if (typeof w.cap === 'number' && w.cap > 0) {
            var used = typeof w.used === 'number' ? w.used : 0;
            return Math.max(0, Math.min(100, Math.round((used / w.cap) * 100)));
          }
          if (typeof w.remainingPercent === 'number' && w.remainingPercent >= 0) {
            return Math.max(0, Math.min(100, 100 - Math.round(w.remainingPercent)));
          }
          return -1;
        };
        [
          { key: 'fiveHour', label: '5-Hour Limit', isMonthly: false },
          { key: 'weekly', label: 'Weekly Limit', isMonthly: false },
          { key: 'monthly', label: 'Monthly Limit', isMonthly: true }
        ].forEach(function (win) {
          var w = q[win.key];
          if (!w) return;
          var usedPct = ccUsedPct(w);
          var barPct = usedPct >= 0 ? usedPct : 0;
          var tone = (w.exceeded || usedPct >= 100) ? 'low' : (usedPct >= 80 ? 'mid' : 'high');
          var extra;
          if (usedPct < 0 && !w.exceeded) {
            extra = 'Ready';
            tone = 'high';
          } else {
            extra = usedPct + '%';
            if (win.isMonthly) {
              var dateStr = '';
              if (w.resetAtMs && w.resetAtMs > 0) {
                try {
                  dateStr = new Date(w.resetAtMs).toLocaleString('en-US', {
                    month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit'
                  });
                } catch (_) {}
              }
              if (dateStr) {
                extra += ' · Renews ' + dateStr;
              } else if (!(w.resetRemainingMs > 0) && q.periodEnd) {
                extra += ' · Renews ' + String(q.periodEnd).trim();
              }
              if (w.resetRemainingMs > 0 && typeof formatDurationHuman === 'function') {
                extra += ' · in ' + formatDurationHuman(w.resetRemainingMs);
              }
            } else if (w.resetRemainingMs > 0 && typeof formatDurationHuman === 'function') {
              extra += ' · Resets in ' + formatDurationHuman(w.resetRemainingMs);
            }
          }
          addUsageBar(grid, win.label, barPct, extra, tone);
        });
        addUsageRow(grid, 'Monthly', formatUsageUsd(q.monthlyCredits));
        if (Number(q.purchasedCredits) > 0) addUsageRow(grid, 'Purchased', formatUsageUsd(q.purchasedCredits));
        if (Number(q.freeCredits) > 0) addUsageRow(grid, 'Free', formatUsageUsd(q.freeCredits));
        if (Number(q.totalMonthlyCredits) > 0) addUsageRow(grid, 'Monthly Usage', formatUsageUsd(q.totalMonthlyCredits));
        if (q.limited || q.belowThreshold) {
          var warn = document.createElement('div');
          warn.className = 'agy-ai-usage-note err';
          warn.textContent = q.limited ? 'A rolling quota window is currently limited.' : 'Credits are below the provider threshold.';
          grid.appendChild(warn);
        }
      } else if (pid === 'xai') {
        var balUsd = typeof q.prepaidBalanceUsd === 'number' ? q.prepaidBalanceUsd : 0;
        var balCls = balUsd <= 0 ? 'err' : (balUsd < 5 ? 'warn' : 'ok');
        addUsageRow(grid, 'Prepaid Balance', formatUsageUsd(balUsd), balCls);
        if (q.hasMonthSpend) {
          addUsageRow(grid, 'Month Spend', formatUsageUsd(q.monthSpendUsd) + (q.periodLabel ? (' · ' + q.periodLabel) : ''));
        }
        if (q.usageError) {
          var uErr = document.createElement('div');
          uErr.className = 'agy-ai-usage-note err';
          uErr.textContent = q.usageError;
          grid.appendChild(uErr);
        }
      } else if (pid === 'openrouter') {
        if (q.label) addUsageRow(grid, 'Key Label', String(q.label));
        if (q.hasLimit) {
          var remPct = typeof q.remainingPercent === 'number' && q.remainingPercent >= 0 ? q.remainingPercent : 0;
          var limitExtra = formatUsageUsd(q.limitRemaining) + ' / ' + formatUsageUsd(q.limit);
          if (q.limitReset) limitExtra += ' · Resets ' + q.limitReset;
          addUsageBar(grid, 'Key Limit', remPct, limitExtra);
        } else {
          addUsageRow(grid, 'Key Limit', 'Unlimited', 'ok');
        }
        addUsageRow(grid, 'Total Used', formatUsageUsd(q.usage));
        addUsageRow(grid, 'Today', formatUsageUsd(q.usageDaily));
        addUsageRow(grid, 'This Week', formatUsageUsd(q.usageWeekly));
        addUsageRow(grid, 'This Month', formatUsageUsd(q.usageMonthly));
        if (q.hasCredits) {
          addUsageRow(grid, 'Credits Remaining', formatUsageUsd(q.creditsRemaining), Number(q.creditsRemaining) <= 0 ? 'err' : 'ok');
          addUsageRow(grid, 'Credits Purchased', formatUsageUsd(q.totalCredits));
          addUsageRow(grid, 'Credits Used', formatUsageUsd(q.totalUsage));
        }
        if (q.isFreeTier) addUsageRow(grid, 'Free Tier', 'Yes', 'ok');
      } else if (pid === 'deepseek') {
        addUsageRow(grid, 'Status', q.isAvailable ? 'Available' : 'Unavailable', q.isAvailable ? 'ok' : 'err');
        var balances = Array.isArray(q.balances) ? q.balances : [];
        balances.forEach(function (row) {
          if (!row) return;
          var code = row.currency || '';
          addUsageRow(grid, (code ? code + ' ' : '') + 'Total Balance', formatUsageAmount('', row.totalBalance), 'ok');
          addUsageRow(grid, (code ? code + ' ' : '') + 'Granted', formatUsageAmount('', row.grantedBalance));
          addUsageRow(grid, (code ? code + ' ' : '') + 'Topped Up', formatUsageAmount('', row.toppedUpBalance));
        });
      }
    }

    var fetchedAt = Number((res && res.fetchedAtMs) || (res && res.quota && res.quota.fetchedAtMs) || 0);
    if (fetchedAt > 0) {
      var updated = document.createElement('div');
      updated.className = 'agy-ai-usage-meta';
      var updatedText = 'Updated';
      try { updatedText = 'Updated ' + new Date(fetchedAt).toLocaleTimeString(); } catch (_) {}
      updated.textContent = updatedText;
      grid.appendChild(updated);
    }
    panel.appendChild(grid);

    var actions = document.createElement('div');
    actions.className = 'agy-ai-row';
    var refreshBtn = document.createElement('button');
    refreshBtn.type = 'button';
    refreshBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    refreshBtn.textContent = 'Refresh';
    refreshBtn.disabled = !!st.loading;
    refreshBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (st.loading) return;
      requestProfileUsage(p.id);
    });
    actions.appendChild(refreshBtn);
    if (pid === 'xai' && window.Android && typeof window.Android.saveXaiBillingConfig === 'function' && !(res && res.needsBillingConfig)) {
      var editBill = document.createElement('button');
      editBill.type = 'button';
      editBill.className = 'agy-ai-btn agy-ai-btn-sm';
      editBill.textContent = st.editingBilling ? 'Close Billing' : 'Edit Billing';
      editBill.addEventListener('click', function (ev) {
        ev.stopPropagation();
        st.editingBilling = !st.editingBilling;
        st.billingErr = '';
        render();
      });
      actions.appendChild(editBill);
    }
    var closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    closeBtn.textContent = 'Close';
    closeBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      openProfileUsageId = '';
      render();
    });
    actions.appendChild(closeBtn);
    panel.appendChild(actions);
    card.appendChild(panel);
  }

  function renderProfilesTab(body) {
    renderModeBanner(body);

    if (!cfg.enabled) {
      var infoSec = document.createElement('div');
      infoSec.className = 'agy-ai-section';
      var infoText = document.createElement('div');
      infoText.className = 'agy-ai-hint';
      infoText.style.fontSize = 'var(--text-sm, 12px)';
      var savedCount = cfg.profiles.filter(isProfileUsable).length;
      infoText.innerHTML = hybridMode
        ? ('<b>Google Account (OAuth)</b> is active.<br><br>'
          + 'Enable <b>"Coexist with Google Account"</b> above to show Custom API Key models alongside Google models ('
          + savedCount + ' saved profile(s) ready).')
        : ('<b>Default Google Account (OAuth)</b> mode is currently active.<br><br>'
          + 'Switch to <b>"Custom API Key"</b> above to configure multiple API profiles with automatic credit/error failover ('
          + savedCount + ' saved profile(s) ready).');
      infoSec.appendChild(infoText);

      var offTransferRow = document.createElement('div');
      offTransferRow.className = 'agy-ai-row';
      if (savedCount > 0) {
        var offExpBtn = document.createElement('button');
        offExpBtn.type = 'button';
        offExpBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        offExpBtn.setAttribute('data-testid', 'byok-export-btn');
        offExpBtn.textContent = 'Export';
        offExpBtn.addEventListener('click', function () {
          var nextMode = (transferMode === 'export') ? '' : 'export';
          resetTransferState();
          transferMode = nextMode;
          statusMsg = '';
          render();
        });
        offTransferRow.appendChild(offExpBtn);
      }
      var offImpBtn = document.createElement('button');
      offImpBtn.type = 'button';
      offImpBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      offImpBtn.setAttribute('data-testid', 'byok-import-btn');
      offImpBtn.textContent = 'Import';
      offImpBtn.addEventListener('click', function () {
        var nextMode = (transferMode === 'import') ? '' : 'import';
        resetTransferState();
        transferMode = nextMode;
        statusMsg = '';
        render();
      });
      offTransferRow.appendChild(offImpBtn);
      infoSec.appendChild(offTransferRow);
      renderTransferPanel(infoSec);

      body.appendChild(infoSec);
      return;
    }

    ensureAtLeastOneProfile();
    var curProf = getEditedProfile();

    var profSec = document.createElement('div');
    profSec.className = 'agy-ai-section';

    var profHeader = document.createElement('div');
    profHeader.className = 'agy-ai-row';
    profHeader.style.justifyContent = 'space-between';

    var profLabel = document.createElement('label');
    profLabel.className = 'agy-ai-label';
    profLabel.style.margin = '0';
    profLabel.style.flex = '1 1 150px';
    var enabledProfCount = cfg.profiles.filter(function (p) { return p && p.enabled !== false; }).length;
    profLabel.textContent = 'Saved API Profiles (' + enabledProfCount + '/' + cfg.profiles.length + ' enabled)';

    var profHdrBtns = document.createElement('div');
    profHdrBtns.className = 'agy-ai-row';
    profHdrBtns.style.width = 'auto';

    var addProfBtn = document.createElement('button');
    addProfBtn.type = 'button';
    addProfBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
    addProfBtn.textContent = '+ Add Profile';
    addProfBtn.addEventListener('click', function () {
      var nextPid = curProf ? curProf.providerId : 'gemini';
      var np = createProfileFromProvider(nextPid, cfg.profiles, defaults);
      cfg.profiles.push(np);
      editingProfileId = np.id;
      profilesDirty = true;
      showKey = false;
      showCustomHeaders = false;
      showProviderPicker = true;
      modelFilterQuery = '';
      modelFilterChip = 'all';
      modelExpandedKey = '';
      showModelAddDrawer = false;
      showModelBulkMenu = false;
      modelGroupsInitKey = '';
      editSubTab = 'connection';
      activeTab = 'edit';
      setStatus('ok', 'Added profile "' + np.name + '". Enter its API key & test below.');
    });
    profHdrBtns.appendChild(addProfBtn);

    if (cfg.profiles.length > 0) {
      var testAllBtn = document.createElement('button');
      testAllBtn.type = 'button';
      testAllBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      testAllBtn.disabled = isTestingAll || isFetching;
      testAllBtn.textContent = isTestingAll ? 'Testing...' : 'Test All';
      testAllBtn.addEventListener('click', function () {
        if (isTestingAll) return;
        var targets = cfg.profiles.filter(function (p) {
          return p && p.enabled !== false && isProfileUsable(p) && !isManagedLocalProfile(p);
        });
        if (targets.length === 0) {
          var hasManagedLocal = cfg.profiles.some(function (p) { return p && p.enabled !== false && isManagedLocalProfile(p); });
          setStatus('err', hasManagedLocal
            ? 'No enabled cloud/API profiles to test (Local models are managed in the Local tab).'
            : 'No enabled profiles with an API key or Base URL to test.');
          return;
        }
        isTestingAll = true;
        setStatus('ok', 'Testing ' + targets.length + ' enabled profile(s)...');
        var okCount = 0;
        var failMsgs = [];
        var idx = 0;
        function runNext() {
          if (idx >= targets.length) {
            isTestingAll = false;
            health = getAiProfileHealthFromBridge();
            if (failMsgs.length === 0) {
              setStatus('ok', 'All ' + okCount + ' enabled profile(s) responded cleanly.');
            } else {
              setStatus('err', okCount + ' passed, ' + failMsgs.length + ' failed: ' + failMsgs.join(' | '));
            }
            return;
          }
          var tp = targets[idx++];
          testAiProfileAsyncViaBridge(tp.id, tp.providerId, tp.baseUrl, tp.apiKey, tp.wireProtocol).then(function (res) {
            if (res && res.ok) {
              okCount++;
              applyTestResultToProfile(tp, res);
            } else {
              failMsgs.push(tp.name + ': ' + (res && res.error ? res.error : 'Failed'));
            }
            runNext();
          });
        }
        runNext();
      });
      profHdrBtns.appendChild(testAllBtn);
    }

    if (!isRemote && hasAnyCooldownOrError()) {
      var resetHealthBtn = document.createElement('button');
      resetHealthBtn.type = 'button';
      resetHealthBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      resetHealthBtn.textContent = 'Reset Status';
      resetHealthBtn.title = 'Clear exhaustion, cooldowns, and failover history';
      resetHealthBtn.addEventListener('click', function () {
        resetAiProfileHealthViaBridge('');
        health = getAiProfileHealthFromBridge();
        setStatus('ok', 'Cleared all profile cooldowns, exhaustion flags, and error states.');
      });
      profHdrBtns.appendChild(resetHealthBtn);
    }

    var exportBtn = document.createElement('button');
    exportBtn.type = 'button';
    exportBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    exportBtn.setAttribute('data-testid', 'byok-export-btn');
    exportBtn.title = 'Export BYOK profiles bundle (agy-byok-bundle-v1) for Desktop Companion Proxy or backup';
    exportBtn.textContent = 'Export';
    exportBtn.addEventListener('click', function () {
      var nextMode = (transferMode === 'export') ? '' : 'export';
      resetTransferState();
      transferMode = nextMode;
      statusMsg = '';
      render();
    });
    profHdrBtns.appendChild(exportBtn);

    var importBtn = document.createElement('button');
    importBtn.type = 'button';
    importBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    importBtn.setAttribute('data-testid', 'byok-import-btn');
    importBtn.title = 'Import BYOK profiles bundle (agy-byok-bundle-v1)';
    importBtn.textContent = 'Import';
    importBtn.addEventListener('click', function () {
      var nextMode = (transferMode === 'import') ? '' : 'import';
      resetTransferState();
      transferMode = nextMode;
      statusMsg = '';
      render();
    });
    profHdrBtns.appendChild(importBtn);

    profHeader.appendChild(profLabel);
    profHeader.appendChild(profHdrBtns);
    profSec.appendChild(profHeader);

    renderTransferPanel(profSec);

    var failoverBar = document.createElement('div');
    failoverBar.className = 'agy-ai-failover-bar';

    var foToggle = createToggleSwitch(cfg.autoFailover !== false, {
      compact: true,
      label: 'Auto-Failover',
      ariaLabel: 'Auto-Failover',
      onChange: function (isChecked) {
        blurActiveElementForNonTextAction();
        cfg.autoFailover = isChecked;
        profilesDirty = true;
        render();
      }
    });
    failoverBar.appendChild(foToggle);

    var cdOptions = [
      { sec: 60, label: 'Cooldown: 1m', sub: 'Retry transient 429/5xx errors after 1 minute' },
      { sec: 300, label: 'Cooldown: 5m', sub: 'Balanced 5-minute pause for transient errors' },
      { sec: 900, label: 'Cooldown: 15m', sub: 'Wait 15 minutes before retrying throttled key' },
      { sec: 1800, label: 'Cooldown: 30m', sub: 'Wait 30 minutes before retrying' },
      { sec: 3600, label: 'Cooldown: 1h', sub: 'Long 1-hour backoff for repeatedly throttled keys' }
    ];
    var curCdSec = Number(cfg.failoverCooldownSeconds || 300);
    var curCdObj = cdOptions.find(function (o) { return o.sec === curCdSec; }) || cdOptions[1];
    var cdBtn = createPickerButton({
      label: curCdObj.label,
      title: 'Fallback cooldown duration for transient errors without Retry-After',
      compact: true,
      onClick: function () {
        openOptionSheet({
          title: 'Failover Cooldown',
          subtitle: 'Fallback cooldown duration for transient errors without a Retry-After header',
          value: curCdSec,
          groups: [{
            items: cdOptions.map(function (o) {
              return { value: o.sec, label: o.label, sub: o.sub };
            })
          }],
          onSelect: function (val) {
            cfg.failoverCooldownSeconds = Number(val) || 300;
            profilesDirty = true;
            render();
          }
        });
      }
    });
    failoverBar.appendChild(cdBtn);

    var scopeBtn = createPickerButton({
      label: cfg.multiProviderMode ? 'Models: Combine All' : 'Models: Active Pool',
      compact: true,
      onClick: function () {
        openOptionSheet({
          title: 'Model Picker Scope',
          subtitle: 'Choose how enabled API profiles appear in the Model Picker',
          value: cfg.multiProviderMode ? 'multi' : 'single',
          groups: [{
            items: [
              { value: 'single', label: 'Models: Active Pool', sub: 'Clean unified list using auto-failover across healthy keys' },
              { value: 'multi', label: 'Models: Combine All', sub: 'Show models from every enabled profile with profile tags' }
            ]
          }],
          onSelect: function (val) {
            cfg.multiProviderMode = (val === 'multi');
            profilesDirty = true;
            render();
          }
        });
      }
    });
    failoverBar.appendChild(scopeBtn);

    profSec.appendChild(failoverBar);

    var profList = document.createElement('div');
    profList.className = 'agy-ai-profiles-list';

    function triggerProfileHaptic(type) {
      try {
        if (window.__AG_DESKTOP_PLATFORM__ === 'windows' ||
            (document.documentElement && document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows')) {
          return;
        }
        var a = window.Android || window.AndroidBridge;
        if (a && typeof a.performHapticFeedback === 'function') {
          a.performHapticFeedback(getBridgeToken(), type || 'tap');
        }
      } catch (_) {}
    }

    function moveProfileByKeyboard(fromIdx, toIdx, profId) {
      if (fromIdx === toIdx || fromIdx < 0 || toIdx < 0 ||
          fromIdx >= cfg.profiles.length || toIdx >= cfg.profiles.length) {
        return;
      }
      var moved = cfg.profiles.splice(fromIdx, 1)[0];
      cfg.profiles.splice(toIdx, 0, moved);
      cfg.profiles.forEach(function (prof, i2) {
        if (prof) prof.priority = i2;
      });
      profilesDirty = true;
      triggerProfileHaptic('tap');
      render();
      try {
        var nextGrip = shell.querySelector(
          '.agy-ai-profile-card[data-agy-profile-id="' + String(profId).replace(/"/g, '\\"') + '"] [data-agy-prof-grip="1"]'
        );
        if (nextGrip && typeof nextGrip.focus === 'function') {
          nextGrip.focus();
        }
      } catch (_) {}
    }

    var canReorderProfiles = cfg.profiles.length > 1;

    cfg.profiles.forEach(function (p, idx) {
      if (!p) return;
      var isManagedLocal = isManagedLocalProfile(p);
      var pill = getProfilePillInfo(p);
      var isEditing = !isManagedLocal && curProf && curProf.id === p.id;
      var isActive = cfg.activeProfileId === p.id;

      var card = document.createElement('div');
      card.className = 'agy-ai-profile-card'
        + (isEditing ? ' editing' : '')
        + (isActive && !pill.hardBlocked ? ' active-prof' : '')
        + (pill.hardBlocked ? ' agy-ai-prof-card-exhausted' : '')
        + (p.enabled === false ? ' disabled-prof' : '');
      card.setAttribute('data-agy-profile-id', String(p.id || ''));
      card.setAttribute('data-agy-profile-idx', String(idx));
      if (isManagedLocal) {
        card.setAttribute('data-agy-managed-local-card', p.id);
      }
      card.addEventListener('click', function () {
        if (isDraggingProfile || Date.now() < suppressProfileCardClickUntil) return;
        if (isManagedLocal) {
          activeTab = 'local';
          statusMsg = '';
          render();
          return;
        }
        editingProfileId = p.id;
        showKey = false;
        showCustomHeaders = false;
        showProviderPicker = false;
        modelFilterQuery = '';
        modelFilterChip = 'all';
        modelExpandedKey = '';
        showModelAddDrawer = false;
        showModelBulkMenu = false;
        modelGroupsInitKey = '';
        editSubTab = 'connection';
        activeTab = 'edit';
        render();
      });

      var topRow = document.createElement('div');
      topRow.className = 'agy-ai-prof-top';

      var left = document.createElement('div');
      left.className = 'agy-ai-prof-left';

      if (canReorderProfiles) {
        var grip = document.createElement('span');
        grip.className = 'agy-ai-prof-grip';
        grip.setAttribute('data-agy-prof-grip', '1');
        grip.setAttribute('role', 'button');
        grip.tabIndex = 0;
        grip.title = 'Hold and drag to move profile up/down';
        grip.setAttribute('aria-label', 'Hold and drag to reorder ' + (p.name || p.providerId || 'profile'));
        grip.innerHTML = '<svg width="10" height="16" viewBox="0 0 10 16" fill="currentColor" aria-hidden="true">'
          + '<circle cx="2.5" cy="3" r="1.25"/><circle cx="7.5" cy="3" r="1.25"/>'
          + '<circle cx="2.5" cy="8" r="1.25"/><circle cx="7.5" cy="8" r="1.25"/>'
          + '<circle cx="2.5" cy="13" r="1.25"/><circle cx="7.5" cy="13" r="1.25"/>'
          + '</svg>';
        grip.addEventListener('click', function (ev) {
          ev.stopPropagation();
          ev.stopImmediatePropagation();
        });
        grip.addEventListener('keydown', function (ev) {
          if (ev.key === 'ArrowUp' && idx > 0) {
            ev.preventDefault();
            ev.stopPropagation();
            moveProfileByKeyboard(idx, idx - 1, p.id);
          } else if (ev.key === 'ArrowDown' && idx < cfg.profiles.length - 1) {
            ev.preventDefault();
            ev.stopPropagation();
            moveProfileByKeyboard(idx, idx + 1, p.id);
          }
        });
        left.appendChild(grip);
      }

      var enToggle = createToggleSwitch(p.enabled !== false, {
        compact: true,
        stopPropagation: true,
        ariaLabel: 'Enable ' + (p.name || p.providerId || 'profile'),
        title: isManagedLocal ? 'Enable Local models' : 'Include in auto-failover pool',
        onChange: function (isChecked) {
          blurActiveElementForNonTextAction();
          p.enabled = isChecked;
          profilesDirty = true;
          if (!p.enabled && cfg.activeProfileId === p.id) {
            var nextEn = cfg.profiles.find(function (x) { return x && x.enabled !== false; });
            if (nextEn) cfg.activeProfileId = nextEn.id;
          }
          render();
        }
      });

      var avatar = document.createElement('span');
      avatar.className = 'agy-ai-prof-avatar' + (p.enabled !== false ? ' enabled' : '');
      avatar.textContent = getProfileMonogram(p.name, p.providerId);
      left.appendChild(avatar);

      var prio = document.createElement('span');
      prio.className = 'agy-ai-prio';
      prio.textContent = '#' + (idx + 1);

      var metaBox = document.createElement('div');
      metaBox.className = 'agy-ai-prof-meta';

      var nameEl = document.createElement('div');
      nameEl.className = 'agy-ai-prof-name';
      nameEl.setAttribute('data-agy-prof-name', p.id);
      nameEl.textContent = p.name || p.providerId;
      nameEl.title = p.name || p.providerId || '';

      var provMeta = PROVIDER_META[p.providerId] || { shortName: p.providerId };
      var subEl = document.createElement('div');
      subEl.className = 'agy-ai-prof-sub';
      subEl.textContent = isManagedLocal
        ? 'Local • Managed by Local tab'
        : (provMeta.shortName + ' • ' + maskApiKey(p.apiKey));
      subEl.title = subEl.textContent;

      metaBox.appendChild(nameEl);
      metaBox.appendChild(subEl);

      left.appendChild(prio);
      left.appendChild(metaBox);

      var headRight = document.createElement('div');
      headRight.className = 'agy-ai-prof-head-right';
      headRight.appendChild(enToggle);

      topRow.appendChild(left);
      topRow.appendChild(headRight);
      card.appendChild(topRow);

      var pillSpan = document.createElement('span');
      pillSpan.className = 'agy-ai-pill ' + pill.cls;
      pillSpan.textContent = isManagedLocal && pill.cls === 'ready' ? 'Managed Local' : pill.label;
      if (pill.untilMs > 0) {
        pillSpan.setAttribute('data-agy-cd-until', String(pill.untilMs));
        pillSpan.setAttribute('data-agy-cd-prefix', pill.prefix);
      }

      var bottomRow = document.createElement('div');
      bottomRow.className = 'agy-ai-prof-bottom';
      bottomRow.appendChild(pillSpan);

      var right = document.createElement('div');
      right.className = 'agy-ai-prof-actions';

      if (!isActive && p.enabled !== false) {
        var setActBtn = document.createElement('button');
        setActBtn.type = 'button';
        setActBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        setActBtn.textContent = 'Set Active';
        if (pill.hardBlocked) {
          setActBtn.disabled = true;
          setActBtn.title = 'Key is exhausted or invalid — click Reset Status after topping up';
        }
        setActBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          if (pill.hardBlocked) return;
          cfg.activeProfileId = p.id;
          if (!isManagedLocal) editingProfileId = p.id;
          profilesDirty = true;
          render();
        });
        right.appendChild(setActBtn);
      }

      if (isManagedLocal) {
        var manageLocalBtn = document.createElement('button');
        manageLocalBtn.type = 'button';
        manageLocalBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        manageLocalBtn.setAttribute('data-agy-manage-local-hf', '1');
        manageLocalBtn.textContent = 'Local';
        manageLocalBtn.title = 'Manage downloaded GGUF models and local engine settings in the Local tab';
        manageLocalBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          activeTab = 'local';
          statusMsg = '';
          render();
        });
        right.appendChild(manageLocalBtn);
      } else {
        var editBtn = document.createElement('button');
        editBtn.type = 'button';
        editBtn.className = 'agy-ai-icon-btn';
        editBtn.innerHTML = createSvgIcon('pencil');
        editBtn.setAttribute('aria-label', 'Edit ' + (p.name || p.providerId || 'profile'));
        editBtn.title = 'Edit';
        editBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          editingProfileId = p.id;
          showKey = false;
          showCustomHeaders = false;
          showProviderPicker = false;
          modelFilterQuery = '';
          modelFilterChip = 'all';
          editSubTab = 'connection';
          activeTab = 'edit';
          render();
        });
        right.appendChild(editBtn);
      }

      var moreBtn = document.createElement('button');
      moreBtn.type = 'button';
      moreBtn.className = 'agy-ai-icon-btn';
      moreBtn.innerHTML = createSvgIcon('more');
      moreBtn.setAttribute('aria-label', 'More actions for ' + (p.name || p.providerId || 'profile'));
      moreBtn.title = 'More actions (Copy, Logs, Delete)';
      moreBtn.setAttribute('data-testid', 'byok-profile-more-btn');
      moreBtn.addEventListener('click', function (ev) {
        ev.stopPropagation();
        var items = [];
        if (!isManagedLocal) {
          items.push({
            value: 'edit',
            label: 'Edit Profile',
            sub: 'Configure key, endpoint & models'
          });
          items.push({
            value: 'copy',
            label: 'Duplicate Profile',
            sub: 'Create a copy of this profile'
          });
        }
        if (!isManagedLocal && hasAiProfileUsageBridge() && supportsProfileUsage(p)) {
          items.push({
            value: 'usage',
            label: openProfileUsageId === p.id ? 'Hide Usage' : 'View Usage',
            sub: getProfileUsageSubtitle(p),
            testId: 'byok-profile-usage-btn'
          });
        }
        items.push({
          value: 'logs',
          label: openProfileLogsId === p.id ? 'Hide Logs' : 'View Logs',
          sub: 'Health status & failover history',
          testId: 'byok-profile-logs-btn'
        });
        if (!isManagedLocal && cfg.profiles.length > 1) {
          items.push({
            value: 'delete',
            label: 'Delete Profile',
            sub: 'Remove from saved profiles',
            danger: true
          });
        }
        openOptionSheet({
          title: p.name || p.providerId || 'Profile',
          subtitle: 'Profile actions',
          value: '',
          groups: [{ items: items }],
          onSelect: function (actionVal) {
            if (actionVal === 'edit') {
              editingProfileId = p.id;
              showKey = false;
              showCustomHeaders = false;
              showProviderPicker = false;
              modelFilterQuery = '';
              modelFilterChip = 'all';
              modelExpandedKey = '';
              showModelAddDrawer = false;
              showModelBulkMenu = false;
              modelGroupsInitKey = '';
              editSubTab = 'connection';
              activeTab = 'edit';
              render();
            } else if (actionVal === 'copy') {
              var cloned = cloneProfile(p, cfg.profiles);
              cfg.profiles.push(cloned);
              editingProfileId = cloned.id;
              profilesDirty = true;
              activeTab = 'edit';
              render();
            } else if (actionVal === 'usage') {
              if (openProfileUsageId === p.id) {
                openProfileUsageId = '';
                render();
              } else {
                openProfileUsageId = p.id;
                var usageSt = profileUsageState[p.id];
                if (!usageSt || !usageSt.loading) {
                  requestProfileUsage(p.id);
                } else {
                  render();
                }
              }
            } else if (actionVal === 'logs') {
              openProfileLogsId = (openProfileLogsId === p.id) ? '' : p.id;
              health = getAiProfileHealthFromBridge();
              render();
            } else if (actionVal === 'delete') {
              cfg.profiles.splice(idx, 1);
              profilesDirty = true;
              if (cfg.activeProfileId === p.id) {
                var nextEn = cfg.profiles.find(function (x) { return x && x.enabled !== false; }) || cfg.profiles[0];
                cfg.activeProfileId = nextEn ? nextEn.id : '';
              }
              if (editingProfileId === p.id) {
                editingProfileId = cfg.profiles[0] ? cfg.profiles[0].id : '';
              }
              if (openProfileUsageId === p.id) openProfileUsageId = '';
              delete profileUsageState[p.id];
              render();
            }
          }
        });
      });
      right.appendChild(moreBtn);

      bottomRow.appendChild(right);
      card.appendChild(bottomRow);

      if (pill.err) {
        var errLine = document.createElement('div');
        errLine.className = 'agy-ai-prof-err';
        errLine.textContent = pill.err;
        card.appendChild(errLine);
      }

      if (!isManagedLocal && openProfileLogsId === p.id) {
        var hProfilesObj = (health && health.profiles && typeof health.profiles === 'object') ? health.profiles : {};
        var pSt = hProfilesObj[p.id] || {};
        var allSwitches = (health && Array.isArray(health.recentSwitches)) ? health.recentSwitches : [];
        var profSwitches = allSwitches.filter(function (evItem) {
          return evItem && (evItem.fromId === p.id || evItem.toId === p.id);
        });

        var fmtTs = function (ms) {
          var n = Number(ms || 0);
          if (!n || !isFinite(n) || n <= 0) return 'Never';
          try { return new Date(n).toLocaleString(); } catch (_) { return String(n); }
        };
        var fmtDur = function (ms) {
          var rem = Math.max(0, Math.round(Number(ms || 0) / 1000));
          if (rem >= 3600) return Math.floor(rem / 3600) + 'h ' + Math.floor((rem % 3600) / 60) + 'm';
          if (rem >= 60) return Math.floor(rem / 60) + 'm ' + (rem % 60) + 's';
          return rem + 's';
        };
        var statusLabel = String(pSt.status || 'healthy').toUpperCase();
        var logLines = [];
        logLines.push('Profile: ' + (p.name || p.providerId || p.id) + ' (' + String(p.id || '') + ')');
        logLines.push('Provider: ' + String(p.providerId || ''));
        logLines.push('Status: ' + statusLabel
          + (pSt.inCooldown ? ' (in cooldown' + (pSt.permanent ? ', permanent' : (pSt.cooldownRemainingMs ? ', ' + fmtDur(pSt.cooldownRemainingMs) + ' left' : '')) + ')' : ''));
        logLines.push('Consecutive failures: ' + Number(pSt.consecutiveFailures || 0));
        logLines.push('Last success: ' + fmtTs(pSt.lastSuccessAtMs));
        if (pSt.lastError || pSt.lastErrorCode) {
          var codePart = pSt.lastErrorCode ? ('[HTTP ' + pSt.lastErrorCode + '] ') : '';
          logLines.push('Last error: ' + codePart + String(pSt.lastError || 'Unknown error') + ' (' + fmtTs(pSt.failedAtMs) + ')');
        } else {
          logLines.push('Last error: None');
        }
        logLines.push('');
        logLines.push('Recent failover switches (' + profSwitches.length + '):');
        if (profSwitches.length === 0) {
          logLines.push('  • No failover switches recorded.');
        } else {
          profSwitches.forEach(function (sw) {
            var fromTxt = sw.fromName || sw.fromId || '?';
            var toTxt = sw.toName || sw.toId || '?';
            var modelTxt = sw.modelUsed ? (' | model: ' + sw.modelUsed) : '';
            var reasonTxt = sw.reason ? (' | reason: ' + sw.reason) : '';
            logLines.push('  • ' + fmtTs(sw.timestampMs) + ': ' + fromTxt + ' → ' + toTxt + modelTxt + reasonTxt);
          });
        }
        if (Array.isArray(pSt.logs) && pSt.logs.length > 0) {
          logLines.push('');
          logLines.push('Events (' + pSt.logs.length + '):');
          pSt.logs.forEach(function (evEntry) {
            logLines.push('  • ' + (typeof evEntry === 'string' ? evEntry : JSON.stringify(evEntry)));
          });
        }
        var logText = logLines.join('\n');

        var logsPanel = document.createElement('div');
        logsPanel.className = 'agy-ai-prof-logs';
        logsPanel.setAttribute('data-testid', 'byok-profile-logs-panel');
        logsPanel.addEventListener('click', function (ev) { ev.stopPropagation(); });

        var logsHead = document.createElement('div');
        logsHead.className = 'agy-ai-transfer-head';
        var logsTitle = document.createElement('span');
        logsTitle.className = 'agy-ai-label';
        logsTitle.style.margin = '0';
        logsTitle.textContent = 'Logs: ' + (p.name || p.providerId || p.id);
        var logsBadge = document.createElement('span');
        logsBadge.className = 'agy-ai-transfer-badge '
          + (pSt.hardBlocked || pSt.inCooldown ? 'err' : (pSt.consecutiveFailures > 0 ? 'enc' : 'ok'));
        logsBadge.textContent = statusLabel;
        logsHead.appendChild(logsTitle);
        logsHead.appendChild(logsBadge);
        logsPanel.appendChild(logsHead);

        var logsPre = document.createElement('pre');
        logsPre.className = 'agy-ai-prof-logs-pre';
        logsPre.setAttribute('data-testid', 'byok-profile-logs-pre');
        logsPre.textContent = logText;
        logsPanel.appendChild(logsPre);

        var logsActions = document.createElement('div');
        logsActions.className = 'agy-ai-row';

        var logsRefreshBtn = document.createElement('button');
        logsRefreshBtn.type = 'button';
        logsRefreshBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        logsRefreshBtn.textContent = 'Refresh';
        logsRefreshBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          health = getAiProfileHealthFromBridge();
          render();
        });
        logsActions.appendChild(logsRefreshBtn);

        var logsCopyBtn = document.createElement('button');
        logsCopyBtn.type = 'button';
        logsCopyBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        logsCopyBtn.textContent = 'Copy Logs';
        logsCopyBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          copyBundleTextToClipboard(logText).then(function (copied) {
            if (copied) {
              setStatus('ok', 'Copied logs for ' + (p.name || p.providerId || p.id) + '.');
            } else {
              setStatus('err', 'Clipboard access unavailable.');
            }
          });
        });
        logsActions.appendChild(logsCopyBtn);

        if (!isRemote && (pSt.inCooldown || pSt.lastError || pSt.consecutiveFailures > 0)) {
          var logsResetBtn = document.createElement('button');
          logsResetBtn.type = 'button';
          logsResetBtn.className = 'agy-ai-btn agy-ai-btn-sm';
          logsResetBtn.textContent = 'Reset Health';
          logsResetBtn.addEventListener('click', function (ev) {
            ev.stopPropagation();
            resetAiProfileHealthViaBridge(p.id);
            health = getAiProfileHealthFromBridge();
            setStatus('ok', 'Cleared health state for ' + (p.name || p.providerId || p.id) + '.');
            render();
          });
          logsActions.appendChild(logsResetBtn);
        }

        var logsCloseBtn = document.createElement('button');
        logsCloseBtn.type = 'button';
        logsCloseBtn.className = 'agy-ai-btn agy-ai-btn-sm';
        logsCloseBtn.textContent = 'Close';
        logsCloseBtn.addEventListener('click', function (ev) {
          ev.stopPropagation();
          openProfileLogsId = '';
          render();
        });
        logsActions.appendChild(logsCloseBtn);

        logsPanel.appendChild(logsActions);
        card.appendChild(logsPanel);
      }

      if (!isManagedLocal && openProfileUsageId === p.id) {
        appendProfileUsagePanel(card, p);
      }

      profList.appendChild(card);
    });

    function attachProfileListDragReorder(listEl) {
      if (!canReorderProfiles || !listEl) return;
      var holdTimer = null;
      var pending = null;
      var drag = null;
      var autoScrollRaf = 0;
      var destroyed = false;

      function isExcludedTarget(target) {
        var el = target && target.nodeType === 1 ? target : (target && target.parentElement ? target.parentElement : null);
        if (!el || typeof el.closest !== 'function') return false;
        if (el.closest('[data-agy-prof-grip="1"]')) return false;
        return Boolean(el.closest('button, input, select, textarea, a, label'));
      }

      function clearHoldTimer() {
        if (holdTimer !== null) {
          clearTimeout(holdTimer);
          holdTimer = null;
        }
      }

      function stopAutoScroll() {
        if (autoScrollRaf) {
          if (typeof cancelAnimationFrame === 'function') {
            cancelAnimationFrame(autoScrollRaf);
          } else {
            clearTimeout(autoScrollRaf);
          }
          autoScrollRaf = 0;
        }
      }

      function updateLiveOrderVisuals() {
        if (!drag) return;
        var cards = drag.cards;
        var sIdx = drag.startIdx;
        var tIdx = drag.targetIdx;
        var step = drag.stepPx;
        for (var i = 0; i < cards.length; i++) {
          var item = cards[i];
          var prioEl = item.prioEl;
          if (i === sIdx) {
            if (prioEl) prioEl.textContent = '#' + (tIdx + 1);
            continue;
          }
          var shift = 0;
          var visualIdx = i;
          if (tIdx < sIdx && i >= tIdx && i < sIdx) {
            shift = step;
            visualIdx = i + 1;
          } else if (tIdx > sIdx && i > sIdx && i <= tIdx) {
            shift = -step;
            visualIdx = i - 1;
          }
          item.el.style.transform = shift ? ('translate3d(0, ' + shift.toFixed(1) + 'px, 0)') : '';
          if (prioEl) prioEl.textContent = '#' + (visualIdx + 1);
        }
      }

      function applyDragPosition(clientY) {
        if (!drag) return;
        drag.lastClientY = clientY;
        var scrollTopNow = drag.bodyEl ? (drag.bodyEl.scrollTop || 0) : 0;
        var rawDy = (clientY - drag.startY) + (scrollTopNow - drag.startScrollTop);
        var clampedDy = Math.max(drag.minDy, Math.min(drag.maxDy, rawDy));
        drag.cardEl.style.transform = 'translate3d(0, ' + clampedDy.toFixed(1) + 'px, 0) scale(1.015)';

        var draggedCenterY = drag.cards[drag.startIdx].midY + clampedDy;
        var nextTarget = drag.startIdx;
        for (var i = 0; i < drag.cards.length; i++) {
          if (i < drag.startIdx && draggedCenterY < drag.cards[i].midY) {
            nextTarget = Math.min(nextTarget, i);
          } else if (i > drag.startIdx && draggedCenterY > drag.cards[i].midY) {
            nextTarget = Math.max(nextTarget, i);
          }
        }
        if (nextTarget !== drag.targetIdx) {
          drag.targetIdx = nextTarget;
          triggerProfileHaptic('tap');
          updateLiveOrderVisuals();
        }
      }

      function tickAutoScroll() {
        autoScrollRaf = 0;
        if (!drag || !drag.bodyEl || destroyed) return;
        var b = drag.bodyEl;
        if ((b.scrollHeight || 0) <= (b.clientHeight || 0) + 2) return;
        var rect = typeof b.getBoundingClientRect === 'function' ? b.getBoundingClientRect() : null;
        if (!rect || rect.height <= 0) return;
        var edge = 44;
        var dyScroll = 0;
        if (drag.lastClientY < rect.top + edge && b.scrollTop > 0) {
          dyScroll = -Math.max(2, Math.round(7 * (1 - Math.max(0, drag.lastClientY - rect.top) / edge)));
        } else if (drag.lastClientY > rect.bottom - edge && b.scrollTop + b.clientHeight < b.scrollHeight) {
          dyScroll = Math.max(2, Math.round(7 * (1 - Math.max(0, rect.bottom - drag.lastClientY) / edge)));
        }
        if (dyScroll !== 0) {
          b.scrollTop = Math.max(0, Math.min(b.scrollHeight - b.clientHeight, b.scrollTop + dyScroll));
          applyDragPosition(drag.lastClientY);
          autoScrollRaf = (typeof requestAnimationFrame === 'function')
            ? requestAnimationFrame(tickAutoScroll)
            : setTimeout(tickAutoScroll, 16);
        }
      }

      function scheduleAutoScroll() {
        if (!drag || autoScrollRaf || !drag.bodyEl) return;
        var b = drag.bodyEl;
        if ((b.scrollHeight || 0) <= (b.clientHeight || 0) + 2) return;
        var rect = typeof b.getBoundingClientRect === 'function' ? b.getBoundingClientRect() : null;
        if (!rect || rect.height <= 0) return;
        var edge = 44;
        if ((drag.lastClientY < rect.top + edge && b.scrollTop > 0) ||
            (drag.lastClientY > rect.bottom - edge && b.scrollTop + b.clientHeight < b.scrollHeight)) {
          autoScrollRaf = (typeof requestAnimationFrame === 'function')
            ? requestAnimationFrame(tickAutoScroll)
            : setTimeout(tickAutoScroll, 16);
        }
      }

      function beginActiveDrag() {
        if (!pending || destroyed) return;
        var pState = pending;
        pending = null;
        holdTimer = null;

        var cardNodes = Array.prototype.slice.call(listEl.querySelectorAll('.agy-ai-profile-card'));
        if (cardNodes.length < 2) return;
        var startIdx = cardNodes.indexOf(pState.cardEl);
        if (startIdx < 0) return;

        var cards = cardNodes.map(function (el, idx2) {
          var r = typeof el.getBoundingClientRect === 'function'
            ? el.getBoundingClientRect()
            : { top: idx2 * 80, height: 74, bottom: idx2 * 80 + 74 };
          var h = r.height || el.offsetHeight || 74;
          var top = typeof r.top === 'number' ? r.top : (idx2 * (h + 6));
          return {
            el: el,
            prioEl: el.querySelector('.agy-ai-prio'),
            top: top,
            height: h,
            midY: top + h / 2
          };
        });

        var stepPx = cards[startIdx].height + 6;
        if (cards.length > 1) {
          var gapSample = startIdx < cards.length - 1
            ? (cards[startIdx + 1].top - cards[startIdx].top)
            : (cards[startIdx].top - cards[startIdx - 1].top);
          if (gapSample > 10) stepPx = gapSample;
        }
        var minDy = (cards[0].top - cards[startIdx].top) - 10;
        var maxDy = (cards[cards.length - 1].top + cards[cards.length - 1].height - (cards[startIdx].top + cards[startIdx].height)) + 10;

        isDraggingProfile = true;
        listEl.classList.add('is-reordering');
        listEl.setAttribute('data-agy-no-swipe-dismiss', '1');
        pState.cardEl.classList.add('dragging');

        drag = {
          mode: pState.mode,
          cardEl: pState.cardEl,
          bodyEl: pState.bodyEl,
          startY: pState.startY,
          lastClientY: pState.lastClientY,
          startScrollTop: pState.bodyEl ? (pState.bodyEl.scrollTop || 0) : 0,
          startIdx: startIdx,
          targetIdx: startIdx,
          cards: cards,
          stepPx: stepPx,
          minDy: minDy,
          maxDy: maxDy
        };

        triggerProfileHaptic('long_press');
        applyDragPosition(pState.lastClientY);
      }

      function finishDrag(cancelled) {
        clearHoldTimer();
        pending = null;
        stopAutoScroll();
        if (!drag) return;

        var d = drag;
        drag = null;
        isDraggingProfile = false;
        suppressProfileCardClickUntil = Date.now() + 350;

        listEl.classList.remove('is-reordering');
        listEl.removeAttribute('data-agy-no-swipe-dismiss');
        d.cardEl.classList.remove('dragging');
        for (var i = 0; i < d.cards.length; i++) {
          d.cards[i].el.style.transform = '';
          if (d.cards[i].prioEl) {
            d.cards[i].prioEl.textContent = '#' + (i + 1);
          }
        }

        if (!cancelled && d.targetIdx !== d.startIdx &&
            d.startIdx >= 0 && d.startIdx < cfg.profiles.length &&
            d.targetIdx >= 0 && d.targetIdx < cfg.profiles.length) {
          var moved = cfg.profiles.splice(d.startIdx, 1)[0];
          cfg.profiles.splice(d.targetIdx, 0, moved);
          cfg.profiles.forEach(function (prof, i2) {
            if (prof) prof.priority = i2;
          });
          profilesDirty = true;
          render();
        }
      }

      function startPending(mode, clientX, clientY, target) {
        if (destroyed || isSaving || drag) return;
        if (isExcludedTarget(target)) return;
        var el = target && target.nodeType === 1 ? target : (target && target.parentElement ? target.parentElement : null);
        if (!el || typeof el.closest !== 'function') return;
        var cardEl = el.closest('.agy-ai-profile-card');
        if (!cardEl || !listEl.contains(cardEl)) return;

        clearHoldTimer();
        var fromGrip = Boolean(el.closest('[data-agy-prof-grip="1"]'));
        var bodyEl = shell.querySelector('.agy-ai-body');
        pending = {
          mode: mode,
          cardEl: cardEl,
          bodyEl: bodyEl,
          startX: clientX,
          startY: clientY,
          lastClientY: clientY,
          startScrollTop: bodyEl ? (bodyEl.scrollTop || 0) : 0
        };
        var delayMs = mode === 'touch'
          ? (fromGrip ? 170 : 240)
          : (fromGrip ? 120 : 180);
        holdTimer = setTimeout(beginActiveDrag, delayMs);
      }

      function onPointerMove(mode, clientX, clientY, ev) {
        if (drag && drag.mode === mode) {
          if (ev && ev.cancelable) ev.preventDefault();
          if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
          applyDragPosition(clientY);
          scheduleAutoScroll();
          return;
        }
        if (pending && pending.mode === mode) {
          pending.lastClientY = clientY;
          var dx = clientX - pending.startX;
          var dy = clientY - pending.startY;
          var scrollMoved = pending.bodyEl
            ? Math.abs((pending.bodyEl.scrollTop || 0) - pending.startScrollTop) > 2
            : false;
          if ((dx * dx + dy * dy) > 64 || scrollMoved) {
            clearHoldTimer();
            pending = null;
          }
        }
      }

      function onTouchStart(ev) {
        if (!ev.touches || ev.touches.length !== 1) {
          clearHoldTimer();
          pending = null;
          if (drag && drag.mode === 'touch') {
            finishDrag(true);
          }
          return;
        }
        startPending('touch', ev.touches[0].clientX, ev.touches[0].clientY, ev.target);
      }

      function onTouchMove(ev) {
        if (!ev.touches || ev.touches.length !== 1) return;
        onPointerMove('touch', ev.touches[0].clientX, ev.touches[0].clientY, ev);
      }

      function onTouchEnd(ev) {
        if (drag && drag.mode === 'touch') {
          if (ev && ev.cancelable) ev.preventDefault();
          if (ev && typeof ev.stopPropagation === 'function') ev.stopPropagation();
          finishDrag(false);
        } else {
          clearHoldTimer();
          pending = null;
        }
      }

      function onTouchCancel() {
        if (drag && drag.mode === 'touch') {
          finishDrag(true);
        } else {
          clearHoldTimer();
          pending = null;
        }
      }

      function onMouseDown(ev) {
        if (ev.button !== 0) return;
        startPending('mouse', ev.clientX, ev.clientY, ev.target);
      }

      function onMouseMove(ev) {
        onPointerMove('mouse', ev.clientX, ev.clientY, ev);
      }

      function onMouseUp() {
        if (drag && drag.mode === 'mouse') {
          finishDrag(false);
        } else if (pending && pending.mode === 'mouse') {
          clearHoldTimer();
          pending = null;
        }
      }

      function onContextMenu(ev) {
        if (pending || drag) {
          ev.preventDefault();
        }
      }

      listEl.addEventListener('touchstart', onTouchStart, { passive: true });
      listEl.addEventListener('touchmove', onTouchMove, { passive: false });
      listEl.addEventListener('touchend', onTouchEnd, { passive: false });
      listEl.addEventListener('touchcancel', onTouchCancel, { passive: true });
      listEl.addEventListener('mousedown', onMouseDown);
      listEl.addEventListener('contextmenu', onContextMenu);
      document.addEventListener('mousemove', onMouseMove);
      document.addEventListener('mouseup', onMouseUp);

      activeProfileDragCleanup = function () {
        if (destroyed) return;
        destroyed = true;
        finishDrag(true);
        if (typeof listEl.removeEventListener === 'function') {
          listEl.removeEventListener('touchstart', onTouchStart);
          listEl.removeEventListener('touchmove', onTouchMove);
          listEl.removeEventListener('touchend', onTouchEnd);
          listEl.removeEventListener('touchcancel', onTouchCancel);
          listEl.removeEventListener('mousedown', onMouseDown);
          listEl.removeEventListener('contextmenu', onContextMenu);
        }
        if (typeof document.removeEventListener === 'function') {
          document.removeEventListener('mousemove', onMouseMove);
          document.removeEventListener('mouseup', onMouseUp);
        }
      };
    }

    attachProfileListDragReorder(profList);

    profSec.appendChild(profList);

    if (health && Array.isArray(health.recentSwitches) && health.recentSwitches.length > 0) {
      var latestSw = health.recentSwitches[0];
      var swLog = document.createElement('div');
      swLog.className = 'agy-ai-switch-log';
      swLog.textContent = 'Last Auto-Failover: '
        + (latestSw.fromName || '?') + ' → ' + (latestSw.toName || '?')
        + (latestSw.reason ? ' (' + latestSw.reason + ')' : '');
      profSec.appendChild(swLog);
    }

    body.appendChild(profSec);
  }

  function renderEditProfileTab(body) {
    ensureAtLeastOneProfile();
    var curProf = getEditedProfile();
    if (!curProf) return;

    var selectedProv = curProf.providerId || 'gemini';
    if (!PROVIDER_META[selectedProv]) selectedProv = 'custom';
    var curMeta = PROVIDER_META[selectedProv] || PROVIDER_META.gemini;

    // Profile Switcher Bar
    var switcherRow = document.createElement('div');
    switcherRow.className = 'agy-ai-row' + (editSubTab === 'models' ? ' agy-ai-switcher-compact' : '');

    var curIdx = cfg.profiles.indexOf(curProf);
    var profPickBtn = createPickerButton({
      label: '#' + (curIdx + 1) + ' ' + (curProf.name || curMeta.shortName),
      badge: curMeta.shortName,
      badgeCls: 'agy-orch-src-badge',
      compact: editSubTab === 'models',
      onClick: function () {
        openOptionSheet({
          title: 'Switch API Profile',
          subtitle: 'Select an API profile to edit or configure models',
          value: curProf.id,
          groups: [{
            items: cfg.profiles.filter(Boolean).map(function (p, idx) {
              var pm = PROVIDER_META[p.providerId] || { shortName: p.providerId };
              var pPill = getProfilePillInfo(p);
              return {
                value: p.id,
                label: '#' + (idx + 1) + ' ' + (p.name || pm.shortName),
                sub: pm.shortName + ' • ' + maskApiKey(p.apiKey),
                badge: pPill.label,
                badgeCls: 'agy-ai-pill ' + pPill.cls
              };
            })
          }],
          onSelect: function (val) {
            editingProfileId = String(val || '');
            showKey = false;
            showCustomHeaders = false;
            showProviderPicker = false;
            modelFilterQuery = '';
            statusMsg = '';
            modelExpandedKey = '';
            showModelAddDrawer = false;
            showModelBulkMenu = false;
            modelGroupsInitKey = '';
            render();
          }
        });
      }
    });

      var newProfBtn = document.createElement('button');
      newProfBtn.type = 'button';
      newProfBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      newProfBtn.textContent = '+ New';
      if (editSubTab === 'models') {
        newProfBtn.classList.add('agy-ai-btn-sm');
        newProfBtn.style.height = '34px';
      }
    newProfBtn.addEventListener('click', function () {
      var np = createProfileFromProvider(selectedProv, cfg.profiles, defaults);
      cfg.profiles.push(np);
      editingProfileId = np.id;
      profilesDirty = true;
      showKey = false;
      showCustomHeaders = false;
      showProviderPicker = true;
      modelFilterQuery = '';
      modelFilterChip = 'all';
      modelExpandedKey = '';
      showModelAddDrawer = false;
      showModelBulkMenu = false;
      modelGroupsInitKey = '';
      editSubTab = 'connection';
      setStatus('ok', 'Created "' + np.name + '".');
    });

    switcherRow.appendChild(profPickBtn);
    switcherRow.appendChild(newProfBtn);
    body.appendChild(switcherRow);

    if (isManagedLocalProfile(curProf)) {
      var managedSec = document.createElement('div');
      managedSec.className = 'agy-ai-section';
      managedSec.setAttribute('data-agy-managed-local-edit-guard', '1');
      var mLbl = document.createElement('div');
      mLbl.className = 'agy-ai-label';
      mLbl.textContent = 'Managed by Local Tab';
      var mHint = document.createElement('div');
      mHint.className = 'agy-ai-hint';
      mHint.textContent = 'This profile is automatically synced by the local llama.cpp runtime. Manage models, context window, reasoning budget, and tool limits in the Local tab to avoid corrupting local settings.';
      var mBtnRow = document.createElement('div');
      mBtnRow.className = 'agy-ai-row';
      var openLocalBtn = document.createElement('button');
      openLocalBtn.type = 'button';
      openLocalBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      openLocalBtn.setAttribute('data-agy-open-local-hf-tab', '1');
      openLocalBtn.textContent = 'Open Local Tab';
      openLocalBtn.addEventListener('click', function () {
        activeTab = 'local';
        statusMsg = '';
        render();
      });
      mBtnRow.appendChild(openLocalBtn);
      managedSec.appendChild(mLbl);
      managedSec.appendChild(mHint);
      managedSec.appendChild(mBtnRow);
      body.appendChild(managedSec);
      return;
    }

    var editModels = curProf.models || [];
    var editActiveModelCount = editModels.filter(function (m) { return m && m.enabled !== false; }).length;
    if (editSubTab !== 'models') editSubTab = 'connection';

    var subTabs = document.createElement('div');
    subTabs.className = 'agy-ai-subtabs';
    [
      { id: 'connection', label: 'Connection' },
      { id: 'models', label: 'Models (' + editActiveModelCount + '/' + editModels.length + ')' }
    ].forEach(function (st) {
      var sBtn = document.createElement('button');
      sBtn.type = 'button';
      sBtn.className = 'agy-ai-subtab' + (editSubTab === st.id ? ' active' : '');
      sBtn.setAttribute('data-agy-edit-subtab', st.id);
      sBtn.textContent = st.label;
      sBtn.addEventListener('click', function () {
        if (editSubTab === st.id) return;
        editSubTab = st.id;
        render();
      });
      subTabs.appendChild(sBtn);
    });
    body.appendChild(subTabs);

    if (editSubTab === 'models') {
      ensureModelGroupDefaults();
      var modSec = document.createElement('div');
      modSec.className = 'agy-ai-section agy-ai-models-section';

      var allModels = curProf.models || [];
      var thinkingCount = allModels.filter(function (m) { return m && m.supportsThinking; }).length;
      var oneMCount = allModels.filter(function (m) { return m && (Number(m.maxTokens) || 0) >= 1000000; }).length;

      var toolbar = document.createElement('div');
      toolbar.className = 'agy-ai-models-toolbar';

      if (typeof statusMsg !== 'undefined' && statusMsg) {
        var stBanner = document.createElement('div');
        stBanner.className = 'agy-ai-status ' + (statusType === 'err' ? 'err' : 'ok');
        stBanner.style.display = 'block';
        stBanner.textContent = statusMsg;
        toolbar.appendChild(stBanner);
      }

      var modList = document.createElement('div');
      modList.className = 'agy-ai-models-list agy-ai-models-list-grouped';

      function buildModelCard(m, idx) {
        var expKey = m.modelId || ('idx:' + String(idx));
        var isExp = modelExpandedKey === expKey;

        var item = document.createElement('div');
        item.className = 'agy-ai-model-item agy-ai-model-item-compact' + (isExp ? ' is-expanded' : '');

        var rowHead = document.createElement('div');
        rowHead.className = 'agy-ai-model-row-head';

        var cb = createToggleSwitch(m.enabled !== false, {
          compact: true,
          ariaLabel: 'Enable ' + (m.displayName || m.modelId || 'model'),
          onChange: function (isChecked) {
            blurActiveElementForNonTextAction();
            m.enabled = isChecked;
            profilesDirty = true;
            render();
          }
        });
        var cbWrap = document.createElement('span');
        cbWrap.addEventListener('click', function (ev) { ev.stopPropagation(); });
        cbWrap.appendChild(cb);

        var summaryBtn = document.createElement('button');
        summaryBtn.type = 'button';
        summaryBtn.className = 'agy-ai-model-summary';
        summaryBtn.setAttribute('aria-expanded', isExp ? 'true' : 'false');

        var mName = document.createElement('div');
        mName.className = 'agy-ai-model-summary-name';
        mName.textContent = m.displayName || m.modelId || '';
        mName.title = m.displayName || m.modelId || '';

        var ctxLabel = formatTokenCount(m.maxTokens);
        var effortsText = (Array.isArray(m.supportedEfforts) && m.supportedEfforts.length > 0)
          ? ('Efforts: ' + m.supportedEfforts.map(formatEffortLabelJs).join(', '))
          : '';

        var mMeta = document.createElement('div');
        mMeta.className = 'agy-ai-model-summary-meta';
        var mMetaTxt = document.createElement('span');
        mMetaTxt.className = 'agy-ai-model-summary-meta-txt';
        var shortId = (m.modelId || '').indexOf('/') !== -1 ? m.modelId.split('/').slice(1).join('/') : (m.modelId || '');
        var rSummary = [ctxLabel, shortId].filter(Boolean).join(' • ');
        mMetaTxt.textContent = rSummary;
        mMetaTxt.title = m.modelId || '';
        mMeta.appendChild(mMetaTxt);
        if (m.supportsThinking) {
          var miniThink = document.createElement('span');
          miniThink.className = 'agy-ai-model-mini-badge';
          miniThink.textContent = 'Thinking';
          mMeta.appendChild(miniThink);
        }

        summaryBtn.appendChild(mName);
        summaryBtn.appendChild(mMeta);

        var toggleExpand = function () {
          blurActiveElementForNonTextAction();
          modelExpandedKey = (modelExpandedKey === expKey) ? '' : expKey;
          render();
        };
        summaryBtn.addEventListener('click', toggleExpand);

        var rowChev = document.createElement('button');
        rowChev.type = 'button';
        rowChev.className = 'agy-ai-model-row-chev';
        rowChev.setAttribute('aria-label', (isExp ? 'Collapse details for ' : 'Expand details for ') + (m.displayName || m.modelId || 'model'));
        rowChev.innerHTML = '<svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5L6 7.5L9 4.5"/></svg>';
        rowChev.addEventListener('click', toggleExpand);

        rowHead.appendChild(cbWrap);
        rowHead.appendChild(summaryBtn);
        rowHead.appendChild(rowChev);
        item.appendChild(rowHead);

        if (isExp) {
          var inspector = document.createElement('div');
          inspector.className = 'agy-ai-model-inspector';

          var mId = document.createElement('div');
          mId.className = 'agy-ai-model-inspector-id';
          var mIdTxt = document.createElement('bdi');
          mIdTxt.className = 'agy-ai-model-id-txt';
          mIdTxt.textContent = m.modelId || '';
          mId.appendChild(mIdTxt);
          mId.title = m.modelId || '';
          inspector.appendChild(mId);

          var fullMetaText = [ctxLabel, effortsText].filter(Boolean).join(' • ');
          if (fullMetaText) {
            var fullMeta = document.createElement('div');
            fullMeta.className = 'agy-ai-model-meta';
            fullMeta.textContent = fullMetaText;
            fullMeta.title = fullMetaText;
            inspector.appendChild(fullMeta);
          }

          var ctxEditor = document.createElement('div');
          ctxEditor.className = 'agy-ai-model-inspector-row';
          var ctxLbl = document.createElement('span');
          ctxLbl.className = 'agy-ai-ctx-label';
          ctxLbl.textContent = 'Max ctx';
          var ctxInput = document.createElement('input');
          ctxInput.type = 'text';
          ctxInput.inputMode = 'numeric';
          ctxInput.className = 'agy-ai-ctx-input';
          ctxInput.placeholder = 'e.g. 128000';
          ctxInput.value = m.maxTokens > 0 ? String(m.maxTokens) : '';
          var updateCtxHint = function (val) {
            var eff = val > 40000 ? (val - 40000) : 0;
            ctxInput.title = 'Manual maxTokens / context window (effective limit = maxTokens - 40000' +
              (eff > 0 ? ': ' + eff : '') + ')';
          };
          updateCtxHint(m.maxTokens);
          ctxInput.addEventListener('input', function (e) {
            var rawVal = e.target.value;
            var parsed = parseMaxCtxInput(rawVal);
            if (parsed > 0) {
              if (m.maxTokens !== parsed) {
                m.maxTokens = parsed;
                profilesDirty = true;
              }
              ctxInput.className = 'agy-ai-ctx-input';
              updateCtxHint(parsed);
              mMetaTxt.textContent = [formatTokenCount(m.maxTokens), shortId].filter(Boolean).join(' • ');
            } else {
              ctxInput.className = 'agy-ai-ctx-input invalid';
            }
          });
          var restoreCtxInput = function () {
            var cur = parseMaxCtxInput(ctxInput.value);
            if (!cur) {
              ctxInput.value = m.maxTokens > 0 ? String(m.maxTokens) : '';
              ctxInput.className = 'agy-ai-ctx-input';
              updateCtxHint(m.maxTokens);
            }
          };
          ctxInput.addEventListener('blur', restoreCtxInput);
          ctxInput.addEventListener('change', restoreCtxInput);

          var thinkTag = document.createElement('button');
          thinkTag.type = 'button';
          thinkTag.className = 'agy-ai-tag' + (m.supportsThinking ? '' : ' off');
          thinkTag.textContent = 'Thinking';
          thinkTag.title = 'Click to toggle Thinking/Reasoning support for this model';
          thinkTag.addEventListener('click', function () {
            m.supportsThinking = !m.supportsThinking;
            if (m.supportsThinking) {
              if (!isLocalProfileObj(curProf) && (!Array.isArray(m.supportedEfforts) || m.supportedEfforts.length === 0)) {
                var cached = savedThinkingEfforts ? savedThinkingEfforts.get(m) : null;
                if (cached && Array.isArray(cached.efforts) && cached.efforts.length > 0) {
                  m.supportedEfforts = cached.efforts.slice();
                  if (cached.defaultEffort) m.defaultEffort = cached.defaultEffort;
                  else if (!m.defaultEffort) m.defaultEffort = 'medium';
                } else {
                  var defEffs = defaultEffortsForProfile(curProf);
                  if (defEffs.length > 0) {
                    m.supportedEfforts = defEffs;
                    if (!m.defaultEffort) m.defaultEffort = 'medium';
                  }
                }
              }
            } else {
              if (savedThinkingEfforts && Array.isArray(m.supportedEfforts) && m.supportedEfforts.length > 0) {
                savedThinkingEfforts.set(m, { efforts: m.supportedEfforts.slice(), defaultEffort: m.defaultEffort || '' });
              }
              m.supportedEfforts = [];
              delete m.defaultEffort;
            }
            profilesDirty = true;
            render();
          });

          var delBtn = document.createElement('button');
          delBtn.type = 'button';
          delBtn.className = 'agy-ai-btn agy-ai-btn-sm';
          delBtn.textContent = 'Remove';
          delBtn.addEventListener('click', function () {
            curProf.models.splice(idx, 1);
            if (modelExpandedKey === expKey) modelExpandedKey = '';
            profilesDirty = true;
            render();
          });

          ctxEditor.appendChild(ctxLbl);
          ctxEditor.appendChild(ctxInput);
          ctxEditor.appendChild(thinkTag);
          ctxEditor.appendChild(delBtn);
          inspector.appendChild(ctxEditor);
          item.appendChild(inspector);
        }

        return item;
      }

      function renderModelListItems() {
        while (modList.firstChild) {
          modList.removeChild(modList.firstChild);
        }
        var qLower = (modelFilterQuery || '').trim().toLowerCase();
        var autoExpandFilter = Boolean(qLower) || modelFilterChip === 'enabled';
        var visibleModels = [];
        for (var vi = 0; vi < allModels.length; vi++) {
          var vm = allModels[vi];
          if (!vm) continue;
          if (modelFilterChip === 'enabled' && vm.enabled === false) continue;
          if (modelFilterChip === 'thinking' && !vm.supportsThinking) continue;
          if (modelFilterChip === '1m' && (Number(vm.maxTokens) || 0) < 1000000) continue;
          if (qLower) {
            var vhay = ((vm.displayName || '') + ' ' + (vm.modelId || '')).toLowerCase();
            if (vhay.indexOf(qLower) === -1) continue;
          }
          visibleModels.push({ m: vm, idx: vi });
        }
        visibleModels.sort(function (a, b) {
          var aEn = a.m.enabled !== false ? 0 : 1;
          var bEn = b.m.enabled !== false ? 0 : 1;
          if (aEn !== bEn) return aEn - bEn;
          return a.idx - b.idx;
        });
        if (visibleModels.length === 0) {
          var emptyMsg = document.createElement('div');
          emptyMsg.className = 'agy-ai-hint';
          emptyMsg.style.padding = '8px 2px';
          emptyMsg.textContent = 'No matching models for the current filter.';
          modList.appendChild(emptyMsg);
          return;
        }

        var createGroupBlock = function (groupKey, titleText, countText, items, pinned, forceOpen) {
          var wrap = document.createElement('div');
          wrap.className = 'agy-ai-models-group-list';

          var isCollapsed = !forceOpen && Boolean(modelCollapsedGroups[groupKey]);
          var hdr = document.createElement('button');
          hdr.type = 'button';
          hdr.className = 'agy-ai-models-group-header' + (pinned ? ' is-pinned' : '');
          hdr.setAttribute('data-agy-model-group', groupKey);
          hdr.setAttribute('aria-expanded', isCollapsed ? 'false' : 'true');

          var tEl = document.createElement('span');
          tEl.className = 'agy-ai-group-title';
          tEl.textContent = titleText;

          var metaEl = document.createElement('span');
          metaEl.className = 'agy-ai-group-meta';
          var cEl = document.createElement('span');
          cEl.className = 'agy-ai-group-count';
          cEl.textContent = countText;
          var chev = document.createElement('span');
          chev.className = 'agy-ai-group-chev' + (isCollapsed ? ' is-collapsed' : '');
          chev.innerHTML = '<svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5L6 7.5L9 4.5"/></svg>';
          metaEl.appendChild(cEl);
          metaEl.appendChild(chev);

          hdr.appendChild(tEl);
          hdr.appendChild(metaEl);
          hdr.addEventListener('click', function () {
            blurActiveElementForNonTextAction();
            modelCollapsedGroups[groupKey] = !Boolean(modelCollapsedGroups[groupKey]);
            render();
          });

          wrap.appendChild(hdr);
          if (!isCollapsed) {
            items.forEach(function (entry) {
              wrap.appendChild(buildModelCard(entry.m, entry.idx));
            });
          }
          modList.appendChild(wrap);
        };

        if (!qLower && modelFilterChip !== 'enabled') {
          var enabledItems = visibleModels.filter(function (e) { return e.m.enabled !== false; });
          if (enabledItems.length > 0) {
            createGroupBlock('__enabled__', '★ Enabled', String(enabledItems.length), enabledItems, true, false);
          }
        }

        var families = {};
        visibleModels.forEach(function (entry) {
          var fam = classifyModelFamily(entry.m);
          if (!families[fam.key]) {
            families[fam.key] = {
              key: fam.key,
              label: fam.label,
              order: fam.order,
              items: [],
              activeCount: 0
            };
          }
          families[fam.key].items.push(entry);
          if (entry.m.enabled !== false) families[fam.key].activeCount += 1;
        });

        var sortedFamilies = Object.keys(families).map(function (k) { return families[k]; });
        sortedFamilies.sort(function (a, b) {
          if (a.order !== b.order) return a.order - b.order;
          return a.label.localeCompare(b.label);
        });

        sortedFamilies.forEach(function (grp) {
          var countText = grp.activeCount + '/' + grp.items.length;
          createGroupBlock(grp.key, grp.label + ' (' + grp.items.length + ')', countText, grp.items, false, autoExpandFilter);
        });
      }

      if (allModels.length > 5) {
        var filterInput = document.createElement('input');
        filterInput.type = 'text';
        filterInput.className = 'agy-ai-input agy-ai-filter-input';
        filterInput.placeholder = 'Filter models...';
        filterInput.value = modelFilterQuery;
        filterInput.autocomplete = 'off';
        filterInput.spellcheck = false;
        filterInput.setAttribute('autocorrect', 'off');
        filterInput.setAttribute('autocapitalize', 'off');
        filterInput.setAttribute('enterkeyhint', 'search');
        filterInput.setAttribute('data-agy-model-filter', '1');
        filterInput.addEventListener('input', function (e) {
          modelFilterQuery = (e && e.target && typeof e.target.value === 'string') ? e.target.value : '';
          renderModelListItems();
        });
        filterInput.addEventListener('keydown', function (e) {
          if (e && (e.key === 'Escape' || e.keyCode === 27) && !e.isComposing && modelFilterQuery) {
            e.preventDefault();
            e.stopPropagation();
            if (typeof e.stopImmediatePropagation === 'function') e.stopImmediatePropagation();
            modelFilterQuery = '';
            filterInput.value = '';
            renderModelListItems();
            try {
              if (window.__agSearchClear && typeof window.__agSearchClear.syncInput === 'function') {
                window.__agSearchClear.syncInput(filterInput);
              }
            } catch (_) {}
          } else if (e && (e.key === 'Enter' || e.keyCode === 13) && !e.isComposing) {
            e.preventDefault();
          }
        });
        toolbar.appendChild(filterInput);

        var filterChips = document.createElement('div');
        filterChips.className = 'agy-ai-filter-chips agy-ai-filter-chips-scroll';
        var chipDefs = [
          { id: 'all', label: 'All (' + allModels.length + ')' },
          { id: 'enabled', label: 'Enabled (' + editActiveModelCount + ')' },
          { id: 'thinking', label: 'Thinking (' + thinkingCount + ')' }
        ];
        if (oneMCount > 0) {
          chipDefs.push({ id: '1m', label: '1M+ (' + oneMCount + ')' });
        }
        chipDefs.forEach(function (fc) {
          var fBtn = document.createElement('button');
          fBtn.type = 'button';
          fBtn.className = 'agy-ai-filter-chip' + (modelFilterChip === fc.id ? ' active' : '');
          fBtn.textContent = fc.label;
          fBtn.addEventListener('click', function () {
            modelFilterChip = fc.id;
            render();
          });
          filterChips.appendChild(fBtn);
        });
        toolbar.appendChild(filterChips);
      }

      modSec.appendChild(toolbar);
      renderModelListItems();
      modSec.appendChild(modList);

      body.appendChild(modSec);
      return;
    }

    // Connection Section
    var keySec = document.createElement('div');
    keySec.className = 'agy-ai-section';

    var nameField = document.createElement('div');
    nameField.className = 'agy-ai-field';
    var nameLbl = document.createElement('label');
    nameLbl.className = 'agy-ai-field-label';
    nameLbl.textContent = 'Profile Name';
    nameField.appendChild(nameLbl);
    var nameInput = document.createElement('input');
    nameInput.type = 'text';
    nameInput.className = 'agy-ai-input';
    nameInput.placeholder = 'Profile name (e.g. Gemini Key 1)';
    nameInput.value = curProf.name || '';
    nameInput.addEventListener('input', function (e) {
      curProf.name = e.target.value;
      profilesDirty = true;
    });
    nameField.appendChild(nameInput);
    keySec.appendChild(nameField);

    // Compact Provider Summary + Collapsible Grid
    var provSummary = document.createElement('div');
    provSummary.className = 'agy-ai-prof-summary';
    var provSummaryLeft = document.createElement('div');
    provSummaryLeft.style.minWidth = '0';
    provSummaryLeft.style.flex = '1';
    var provSummaryName = document.createElement('div');
    provSummaryName.style.fontSize = 'var(--text-sm, 12px)';
    provSummaryName.style.fontWeight = '600';
    provSummaryName.textContent = 'Provider: ' + curMeta.shortName + ' (' + curMeta.badge + ')';
    var provSummaryHelp = document.createElement('div');
    provSummaryHelp.className = 'agy-ai-hint';
    provSummaryHelp.textContent = curMeta.helpText;
    provSummaryLeft.appendChild(provSummaryName);
    provSummaryLeft.appendChild(provSummaryHelp);

    var provToggleBtn = document.createElement('button');
    provToggleBtn.type = 'button';
    provToggleBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    provToggleBtn.textContent = showProviderPicker ? 'Hide Providers' : 'Change Provider';
    provToggleBtn.addEventListener('click', function () {
      showProviderPicker = !showProviderPicker;
      render();
    });
    provSummary.appendChild(provSummaryLeft);
    provSummary.appendChild(provToggleBtn);
    keySec.appendChild(provSummary);

    if (showProviderPicker) {
      var provGrid = document.createElement('div');
      provGrid.className = 'agy-ai-providers-grid';

      PROVIDER_ORDER.forEach(function (pid) {
        var meta = PROVIDER_META[pid];
        var pBtn = document.createElement('button');
        pBtn.type = 'button';
        pBtn.className = 'agy-ai-prov-btn' + (selectedProv === pid ? ' active' : '');
        pBtn.addEventListener('click', function () {
          var oldMeta = PROVIDER_META[curProf.providerId] || { shortName: curProf.providerId };
          var tmpl = defaults.providers[pid];
          curProf.providerId = pid;
          profilesDirty = true;
          if (tmpl) {
            curProf.baseUrl = tmpl.baseUrl;
            curProf.wireProtocol = tmpl.wireProtocol;
            curProf.models = JSON.parse(JSON.stringify(tmpl.models || []));
          }
          if (!curProf.name || curProf.name.indexOf(oldMeta.shortName) === 0) {
            var sameCount = 0;
            cfg.profiles.forEach(function (x) {
              if (x && x !== curProf && x.providerId === pid) sameCount++;
            });
            curProf.name = meta.shortName + ' #' + (sameCount + 1);
          }
          showProviderPicker = false;
          modelFilterQuery = '';
          modelFilterChip = 'all';
          statusMsg = '';
          render();
        });

        var topR = document.createElement('div');
        topR.className = 'agy-ai-prov-name';
        var nSpan = document.createElement('span');
        nSpan.textContent = meta.shortName;
        topR.appendChild(nSpan);
        var bSpan = document.createElement('div');
        bSpan.className = 'agy-ai-prov-badge';
        bSpan.textContent = meta.badge;
        pBtn.appendChild(topR);
        pBtn.appendChild(bSpan);
        provGrid.appendChild(pBtn);
      });
      keySec.appendChild(provGrid);
    }

    // Quick Endpoint Presets
    var presets = ENDPOINT_PRESETS[selectedProv];
    if (Array.isArray(presets) && presets.length > 0) {
      var presetsRow = document.createElement('div');
      presetsRow.className = 'agy-ai-presets-row';
      var presetTitle = document.createElement('span');
      presetTitle.className = 'agy-ai-hint';
      presetTitle.style.fontWeight = '600';
      presetTitle.textContent = 'Presets:';
      presetsRow.appendChild(presetTitle);

      presets.forEach(function (pr) {
        var chip = document.createElement('button');
        chip.type = 'button';
        var isCur = (curProf.baseUrl || '').replace(/\/+$/, '') === pr.baseUrl.replace(/\/+$/, '')
          && (curProf.wireProtocol || 'openai') === pr.wireProtocol;
        chip.className = 'agy-ai-preset-chip' + (isCur ? ' active' : '');
        chip.textContent = pr.label;
        chip.addEventListener('click', function () {
          curProf.baseUrl = pr.baseUrl;
          curProf.wireProtocol = pr.wireProtocol;
          profilesDirty = true;
          render();
        });
        presetsRow.appendChild(chip);
      });
      keySec.appendChild(presetsRow);
    }

    // API Key Field with inline Show/Hide eye & separated Clear link
    var keyField = document.createElement('div');
    keyField.className = 'agy-ai-field';
    var keyFieldHead = document.createElement('div');
    keyFieldHead.className = 'agy-ai-field-head';
    var keyFieldLbl = document.createElement('label');
    keyFieldLbl.className = 'agy-ai-field-label';
    keyFieldLbl.textContent = 'API Key';
    keyFieldHead.appendChild(keyFieldLbl);
    if (curProf.apiKey) {
      var clearKeyBtn = document.createElement('button');
      clearKeyBtn.type = 'button';
      clearKeyBtn.className = 'agy-ai-link-btn danger';
      clearKeyBtn.textContent = 'Clear';
      clearKeyBtn.addEventListener('click', function () {
        curProf.apiKey = '';
        profilesDirty = true;
        render();
      });
      keyFieldHead.appendChild(clearKeyBtn);
    }
    keyField.appendChild(keyFieldHead);

    var keyWrap = document.createElement('div');
    keyWrap.className = 'agy-ai-key-wrap';

    var keyInput = document.createElement('input');
    keyInput.type = showKey ? 'text' : 'password';
    keyInput.className = 'agy-ai-input agy-ai-key-input';
    keyInput.placeholder = curMeta.placeholderKey || 'Enter API Key...';
    keyInput.value = curProf.apiKey || '';
    keyInput.autocomplete = 'off';
    keyInput.spellcheck = false;
    keyInput.addEventListener('input', function (e) {
      curProf.apiKey = e.target.value;
      profilesDirty = true;
    });

    var toggleShowBtn = document.createElement('button');
    toggleShowBtn.type = 'button';
    toggleShowBtn.className = 'agy-ai-key-eye';
    toggleShowBtn.innerHTML = createSvgIcon(showKey ? 'eyeOff' : 'eye');
    toggleShowBtn.setAttribute('aria-label', showKey ? 'Hide API Key' : 'Show API Key');
    toggleShowBtn.title = showKey ? 'Hide API Key' : 'Show API Key';
    toggleShowBtn.addEventListener('click', function () {
      showKey = !showKey;
      render();
    });

    keyWrap.appendChild(keyInput);
    keyWrap.appendChild(toggleShowBtn);
    keyField.appendChild(keyWrap);
    keySec.appendChild(keyField);

    // Base URL & Protocol Wrap
    var urlField = document.createElement('div');
    urlField.className = 'agy-ai-field';
    var urlLbl = document.createElement('label');
    urlLbl.className = 'agy-ai-field-label';
    urlLbl.textContent = 'Base URL';
    urlField.appendChild(urlLbl);

    var urlRow = document.createElement('div');
    urlRow.className = 'agy-ai-row';

    var urlInput = document.createElement('input');
    urlInput.type = 'text';
    urlInput.className = 'agy-ai-input';
    urlInput.placeholder = 'Base URL (https://...)';
    urlInput.value = curProf.baseUrl || '';

    var activeProto = curProf.wireProtocol || 'openai';
    if (activeProto !== 'genai' && activeProto !== 'anthropic') activeProto = 'openai';

    var endpointPreview = document.createElement('div');
    endpointPreview.className = 'agy-ai-endpoint-preview';
    function updateEndpointPreview() {
      endpointPreview.textContent = 'Target Endpoint: ' + resolveEndpointPreviewUrl(
        selectedProv,
        curProf.baseUrl,
        curProf.wireProtocol
      );
    }
    updateEndpointPreview();

    urlInput.addEventListener('input', function (e) {
      curProf.baseUrl = e.target.value;
      profilesDirty = true;
      updateEndpointPreview();
    });

    var testBtn = document.createElement('button');
    testBtn.type = 'button';
    testBtn.className = 'agy-ai-btn';
    testBtn.disabled = isFetching || isTestingAll;
    testBtn.textContent = isFetching ? 'Testing...' : 'Test Key & Fetch Models';
    testBtn.addEventListener('click', function () {
      if (isFetching) return;
      isFetching = true;
      setStatus('', '');
      testAiProfileAsyncViaBridge(
        curProf.id,
        selectedProv,
        curProf.baseUrl,
        curProf.apiKey,
        curProf.wireProtocol
      ).then(function (res) {
        isFetching = false;
        health = getAiProfileHealthFromBridge();
        if (res && res.ok) {
          var added = applyTestResultToProfile(curProf, res);
          var fetchedCount = Array.isArray(res.models) ? res.models.length : 0;
          if (res.verifiedViaProbe) {
            setStatus('ok', 'Endpoint & API Key verified via live probe! (' + (curProf.models || []).length + ' model(s) ready).');
          } else {
            setStatus('ok', 'API Key verified! Found ' + fetchedCount + ' model(s) (' + added + ' new added).');
          }
        } else {
          setStatus('err', 'Failed to verify endpoint: ' + (res && res.error ? res.error : 'Please verify your API Key and Base URL'));
        }
      });
    });

    urlRow.appendChild(urlInput);
    urlRow.appendChild(testBtn);
    urlField.appendChild(urlRow);
    keySec.appendChild(urlField);

    var protoField = document.createElement('div');
    protoField.className = 'agy-ai-field';
    var protoLbl = document.createElement('label');
    protoLbl.className = 'agy-ai-field-label';
    protoLbl.textContent = 'Protocol';
    protoField.appendChild(protoLbl);

    var protoSeg = document.createElement('div');
    protoSeg.className = 'agy-proto-seg';
    [
      { v: 'openai', name: 'OpenAI', path: '/v1/chat' },
      { v: 'anthropic', name: 'Anthropic', path: '/v1/messages' },
      { v: 'genai', name: 'Gemini', path: '/v1beta' }
    ].forEach(function (po) {
      var optBtn = document.createElement('button');
      optBtn.type = 'button';
      optBtn.className = 'agy-proto-opt' + (activeProto === po.v ? ' active' : '');
      var nEl = document.createElement('span');
      nEl.className = 'agy-proto-name';
      nEl.textContent = po.name;
      var pEl = document.createElement('span');
      pEl.className = 'agy-proto-path';
      pEl.textContent = po.path;
      optBtn.appendChild(nEl);
      optBtn.appendChild(pEl);
      optBtn.addEventListener('click', function () {
        if (curProf.wireProtocol === po.v) return;
        curProf.wireProtocol = po.v;
        profilesDirty = true;
        updateEndpointPreview();
        render();
      });
      protoSeg.appendChild(optBtn);
    });

    protoField.appendChild(protoSeg);
    keySec.appendChild(protoField);
    keySec.appendChild(endpointPreview);

    // Custom HTTP Headers
    var headersToggleRow = document.createElement('div');
    headersToggleRow.className = 'agy-ai-row';
    headersToggleRow.style.justifyContent = 'space-between';

    var hdrCount = curProf.customHeaders ? Object.keys(curProf.customHeaders).length : 0;
    var headersBtn = document.createElement('button');
    headersBtn.type = 'button';
    headersBtn.className = 'agy-ai-btn agy-ai-btn-sm';
    headersBtn.textContent = (showCustomHeaders ? '▾ Hide Custom Headers' : '▸ Custom HTTP Headers')
      + (hdrCount > 0 ? ' (' + hdrCount + ' active)' : ' (Optional)');
    headersBtn.addEventListener('click', function () {
      showCustomHeaders = !showCustomHeaders;
      render();
    });
    headersToggleRow.appendChild(headersBtn);
    keySec.appendChild(headersToggleRow);

    if (showCustomHeaders) {
      var headersArea = document.createElement('textarea');
      headersArea.className = 'agy-ai-textarea';
      headersArea.placeholder = 'Optional custom HTTP headers (one per line "Header-Name: value" or JSON):\nanthropic-beta: output-128k-2025-02-19\nX-Custom-Proxy-Token: secret';
      headersArea.value = formatCustomHeadersText(curProf.customHeaders);
      headersArea.spellcheck = false;
      headersArea.addEventListener('input', function (e) {
        curProf.customHeaders = parseCustomHeadersText(e.target.value);
        profilesDirty = true;
      });
      keySec.appendChild(headersArea);
    }

    body.appendChild(keySec);
  }

  function extractOrchFamilyMeta(o) {
    if (!o) return { groupKey: '', baseName: '', effortKey: '', effortLabel: '', defaultEffort: '' };
    var efKey = String(o.effort || '').toLowerCase();
    var efLabel = o.effortLabel ? formatEffortLabelJs(o.effortLabel) : formatEffortLabelJs(efKey);
    var base = o.baseName || '';
    var gk = o.groupKey || '';
    if (!efLabel && o.label) {
      var m = /^(.*?)\s*\((Off|None|Minimal|Low|Medium|High|Extra\s*High|Extra|XHigh|Max)(?:\s+thinking)?\)\s*$/i.exec(o.label);
      if (m) {
        base = m[1].trim();
        var rawE = m[2].toLowerCase().replace(/\s+/g, '');
        efKey = rawE === 'extra' || rawE === 'extrahigh' ? 'xhigh' : (rawE === 'off' ? 'none' : rawE);
        efLabel = formatEffortLabelJs(efKey);
      }
    }
    if (!base) base = o.label || o.modelId || String(o.value);
    if (!gk && efLabel) gk = (o.isByok ? 'byok:' : 'g:') + base;
    return {
      groupKey: gk,
      baseName: base,
      effortKey: efKey,
      effortLabel: efLabel,
      defaultEffort: String(o.defaultEffort || '').toLowerCase()
    };
  }

  function getOrchSelectedLabel(selectedVal, list, defaultOpt) {
    var chosen = (selectedVal && selectedVal !== 0)
      ? list.find(function (o) { return o && o.value === selectedVal; })
      : null;
    if (chosen) {
      var meta = extractOrchFamilyMeta(chosen);
      return meta.effortLabel ? (meta.baseName + ' (' + meta.effortLabel + ')') : chosen.label;
    }
    if (defaultOpt) {
      var dMeta = extractOrchFamilyMeta(defaultOpt);
      var dText = dMeta.effortLabel ? (dMeta.baseName + ' (' + dMeta.effortLabel + ')') : (defaultOpt.label || 'Auto');
      return 'Default (Auto — ' + dText + ')';
    }
    return 'Default (Auto)';
  }

  function groupOrchOptionsToSheetItems(optList, badgeText, badgeCls) {
    var EFFORT_ORDER = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];
    var out = [];
    var famByKey = {};
    optList.forEach(function (o) {
      if (!o) return;
      var meta = extractOrchFamilyMeta(o);
      if (!meta.groupKey || !meta.effortLabel) {
        out.push({ kind: 'single', opt: o, meta: meta });
        return;
      }
      var fam = famByKey[meta.groupKey];
      if (!fam) {
        fam = {
          kind: 'family',
          groupKey: meta.groupKey,
          baseName: meta.baseName,
          defaultEffort: meta.defaultEffort,
          entries: []
        };
        famByKey[meta.groupKey] = fam;
        out.push(fam);
      }
      fam.entries.push({ opt: o, meta: meta });
    });

    return out.map(function (node) {
      if (node.kind === 'single' || node.entries.length < 2) {
        var entry = node.kind === 'single' ? node : node.entries[0];
        return {
          value: entry.opt.value,
          label: entry.opt.label,
          badge: badgeText,
          badgeCls: badgeCls
        };
      }
      var sorted = node.entries.slice().sort(function (a, b) {
        var ia = EFFORT_ORDER.indexOf(a.meta.effortKey);
        var ib = EFFORT_ORDER.indexOf(b.meta.effortKey);
        if (ia === -1) ia = 99;
        if (ib === -1) ib = 99;
        return ia - ib;
      });
      var defLabel = formatEffortLabelJs(node.defaultEffort);
      return {
        value: sorted[0].opt.value,
        label: node.baseName,
        childTitle: node.baseName,
        effortHint: defLabel || sorted[0].meta.effortLabel,
        badge: badgeText,
        badgeCls: badgeCls,
        children: sorted.map(function (e) {
          var isDef = node.defaultEffort && e.meta.effortKey === node.defaultEffort;
          return {
            value: e.opt.value,
            label: e.meta.effortLabel,
            sub: isDef ? 'Default' : ''
          };
        })
      };
    });
  }

  function openOrchModelSheet(title, subtitle, list, selectedVal, defaultOpt, onSelectVal) {
    var gList = list.filter(function (o) { return o && !o.isByok; });
    var bList = list.filter(function (o) { return o && o.isByok; });
    var defMeta = defaultOpt ? extractOrchFamilyMeta(defaultOpt) : null;
    var defText = defaultOpt
      ? ('Default (Auto — ' + (defMeta && defMeta.effortLabel ? (defMeta.baseName + ' (' + defMeta.effortLabel + ')') : defaultOpt.label) + ')')
      : 'Default (Auto)';
    var sheetGroups = [{
      label: 'Default',
      items: [{
        value: 0,
        label: defText,
        sub: 'Automatically select Paragrav recommended model'
      }]
    }];
    if (gList.length > 0) {
      sheetGroups.push({
        label: 'Google Account',
        items: groupOrchOptionsToSheetItems(gList, 'Google', 'agy-orch-src-badge google')
      });
    }
    if (bList.length > 0) {
      sheetGroups.push({
        label: 'Custom API Key',
        items: groupOrchOptionsToSheetItems(bList, 'API Key', 'agy-orch-src-badge byok')
      });
    }
    var hasExact = selectedVal && list.some(function (o) { return o && o.value === selectedVal; });
    openOptionSheet({
      title: title,
      subtitle: subtitle,
      value: hasExact ? selectedVal : 0,
      searchable: true,
      searchPlaceholder: 'Search Google or API Key models...',
      groups: sheetGroups,
      onSelect: function (val) {
        onSelectVal(Number(val || 0));
      }
    });
  }

  function getOrchSourceBadge(val, list, fallbackOpt) {
    var chosen = (val && val !== 0)
      ? list.find(function (o) { return o && o.value === val; })
      : fallbackOpt;
    if (!chosen) return { text: 'Auto', cls: '' };
    return chosen.isByok
      ? { text: 'Custom API Key', cls: 'byok' }
      : { text: 'Google Account', cls: 'google' };
  }

  function renderOrchestratorTab(body) {
    pendingOrchApply = null;
    pendingOrchHybridOn = false;
    var bridge = window.__agOrchestratorBridge;
    var oState = (bridge && typeof bridge.getState === 'function') ? bridge.getState() : null;

    if (!oState || !oState.available || (!oState.planners.length && !oState.executors.length)) {
      var emptyCard = document.createElement('div');
      emptyCard.className = 'agy-orch-card';

      var emptyTitle = document.createElement('div');
      emptyTitle.style.fontWeight = '600';
      emptyTitle.style.fontSize = 'var(--text-sm, 12px)';
      emptyTitle.textContent = 'Hybrid Orchestrator Setup';

      var emptyHint = document.createElement('div');
      emptyHint.className = 'agy-ai-hint';
      emptyHint.textContent = !oState
        ? 'Open a chat conversation composer first so Orchestrator model options can be loaded from Paragrav.'
        : 'Enable Coexist with Google Account (or sign into Google + add an active API key profile) and tap Save & Apply so Orchestrator models appear.';

      var goBtnRow = document.createElement('div');
      goBtnRow.className = 'agy-ai-row';
      var goProfBtn = document.createElement('button');
      goProfBtn.type = 'button';
      goProfBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      goProfBtn.textContent = 'Go to Profiles';
      goProfBtn.addEventListener('click', function () {
        activeTab = 'profiles';
        render();
      });
      goBtnRow.appendChild(goProfBtn);

      emptyCard.appendChild(emptyTitle);
      emptyCard.appendChild(emptyHint);
      emptyCard.appendChild(goBtnRow);
      body.appendChild(emptyCard);
      return;
    }

    var hybridEnabled = !!oState.hybridEnabled;
    var savedHyb = oState.savedHybrid || null;

    function isValidOrchVal(val, list) {
      return !val || val === 0 || list.some(function (o) { return o && o.value === val; });
    }

    if (!orchDraft.initialized) {
      var seedP = hybridEnabled
        ? Number(oState.plannerValue || 0)
        : Number((savedHyb && savedHyb.plannerValue) || 0);
      var seedE = hybridEnabled
        ? Number(oState.executorValue || 0)
        : Number((savedHyb && savedHyb.executorValue) || 0);
      orchDraft.plannerVal = isValidOrchVal(seedP, oState.planners) ? seedP : 0;
      orchDraft.executorVal = isValidOrchVal(seedE, oState.executors) ? seedE : 0;
      orchDraft.initialized = true;
    }

    function pickPreferredOrchOption(list, wantByok) {
      var cand = list.filter(function (o) { return o && (!!o.isByok === wantByok); });
      if (cand.length === 0) return null;
      var byEffort = function (o) { return !o.effort || o.effort === 'none'; };
      if (!wantByok) {
        return cand.find(function (o) { return o.effort && o.defaultEffort && o.effort === o.defaultEffort; })
          || cand.find(function (o) { return o.effort === 'high'; })
          || cand.find(function (o) { return o.effort === 'medium'; })
          || cand.find(function (o) { return o.effort && o.effort !== 'none'; })
          || cand[0];
      }
      // BYOK: prefer the model actually in use, then a plain entry with no effort
      // variant, and only then effort variants (which would otherwise win just for
      // declaring a defaultEffort and silently replace the user's chosen model).
      var selectedId = oState.selectedModelId || '';
      var sel = selectedId
        ? cand.find(function (o) { return o.modelId === selectedId; })
        : null;
      if (sel) return sel;
      return cand.find(byEffort)
        || cand.find(function (o) { return o.effort && o.defaultEffort && o.effort === o.defaultEffort; })
        || cand.find(function (o) { return o.effort === 'high'; })
        || cand.find(function (o) { return o.effort === 'medium'; })
        || cand[0];
    }

    var firstGooglePlanner = pickPreferredOrchOption(oState.planners, false);
    var firstByokExecutor = pickPreferredOrchOption(oState.executors, true);
    var firstByokPlanner = pickPreferredOrchOption(oState.planners, true);
    var firstGoogleExecutor = pickPreferredOrchOption(oState.executors, false);

    function resolveEnablePair() {
      var dp = isValidOrchVal(orchDraft.plannerVal, oState.planners) ? Number(orchDraft.plannerVal || 0) : 0;
      var de = isValidOrchVal(orchDraft.executorVal, oState.executors) ? Number(orchDraft.executorVal || 0) : 0;
      if (dp !== 0 || de !== 0) return { pv: dp, ev: de };
      if (savedHyb) {
        var sp = Number(savedHyb.plannerValue || 0);
        var se = Number(savedHyb.executorValue || 0);
        sp = isValidOrchVal(sp, oState.planners) ? sp : 0;
        se = isValidOrchVal(se, oState.executors) ? se : 0;
        if (sp !== 0 || se !== 0) return { pv: sp, ev: se };
      }
      return { pv: 0, ev: firstByokExecutor ? firstByokExecutor.value : 0 };
    }

    function toggleHybrid(enable) {
      if (isApplyingOrch || typeof bridge.setHybridEnabled !== 'function') return;
      blurActiveElementForNonTextAction();
      isApplyingOrch = true;
      render();
      var pair = enable ? resolveEnablePair() : null;
      var releaseSuppress = acquireModelSelectFocusSuppression(modal);
      var op;
      try {
        op = enable ? bridge.setHybridEnabled(true, pair.pv, pair.ev) : bridge.setHybridEnabled(false);
      } catch (syncErr) {
        releaseSuppress();
        isApplyingOrch = false;
        setStatus('err', String(syncErr && syncErr.message ? syncErr.message : syncErr));
        return;
      }
      Promise.resolve(op).then(function (ok) {
        releaseSuppress();
        isApplyingOrch = false;
        if (!ok) {
          setStatus('err', 'Unable to update Hybrid Orchestrator preference. Try opening a chat first.');
          return;
        }
        if (enable && pair) {
          orchDraft.plannerVal = pair.pv;
          orchDraft.executorVal = pair.ev;
          orchDirty = false;
          setStatus('ok', 'Hybrid Orchestrator enabled and selected in chat.');
        } else {
          orchDirty = false;
          setStatus('ok', 'Hybrid Orchestrator turned OFF. Standard Google Orchestrator is now used.');
        }
      }, function (err) {
        releaseSuppress();
        isApplyingOrch = false;
        setStatus('err', String(err && err.message ? err.message : err));
      });
    }

    // Master ON / OFF Toggle Card
    var toggleSec = document.createElement('div');
    toggleSec.className = 'agy-ai-section';
    var toggleRow = document.createElement('div');
    toggleRow.className = 'agy-ai-row';
    toggleRow.style.justifyContent = 'space-between';

    var toggleInfo = document.createElement('div');
    toggleInfo.style.flex = '1 1 180px';
    toggleInfo.style.minWidth = '0';
    var toggleTitle = document.createElement('div');
    toggleTitle.style.fontWeight = '600';
    toggleTitle.style.fontSize = 'var(--text-sm, 12px)';
    toggleTitle.textContent = 'Hybrid Orchestrator';
    var toggleHint = document.createElement('div');
    toggleHint.className = 'agy-ai-hint';
    toggleHint.textContent = hybridEnabled
      ? 'Pairs a Planner and Executor across Google Account and Custom API Key pools.'
      : 'Disabled — standard Google Orchestrator / single-model selection is active.';
    toggleInfo.appendChild(toggleTitle);
    toggleInfo.appendChild(toggleHint);

    var toggleRight = document.createElement('div');
    toggleRight.className = 'agy-ai-row';
    toggleRight.style.width = 'auto';

    var statePill = document.createElement('span');
    statePill.className = 'agy-ai-pill ' + (!hybridEnabled ? 'off' : (oState.isOrchestratorSelected ? 'active' : 'ok'));
    statePill.textContent = !hybridEnabled ? 'OFF' : (oState.isOrchestratorSelected ? 'HYBRID ACTIVE' : 'HYBRID ON');

    var hybToggle = createToggleSwitch(hybridEnabled, {
      disabled: isApplyingOrch,
      ariaLabel: 'Hybrid Orchestrator',
      onChange: function (isChecked) {
        toggleHybrid(isChecked);
      }
    });

    toggleRight.appendChild(statePill);
    toggleRight.appendChild(hybToggle);
    toggleRow.appendChild(toggleInfo);
    toggleRow.appendChild(toggleRight);
    toggleSec.appendChild(toggleRow);
    body.appendChild(toggleSec);

    if (!hybridEnabled) {
      var offCard = document.createElement('div');
      offCard.className = 'agy-orch-disabled-note';
      var offText = document.createElement('div');
      offText.className = 'agy-ai-hint';
      offText.style.fontSize = 'var(--text-sm, 12px)';
      offText.textContent = 'Hybrid Orchestrator is OFF. Custom API Key models are hidden from the Orchestrator menu and native Google Orchestrator defaults are used.';
      offCard.appendChild(offText);

      if (savedHyb && ((savedHyb.plannerValue && savedHyb.plannerValue !== 0) || (savedHyb.executorValue && savedHyb.executorValue !== 0))) {
        var spVal = Number(savedHyb.plannerValue || 0);
        var seVal = Number(savedHyb.executorValue || 0);
        var spText = getOrchSelectedLabel(spVal, oState.planners, oState.effectivePlanner);
        var seText = getOrchSelectedLabel(seVal, oState.executors, oState.effectiveExecutor);
        var savedHint = document.createElement('div');
        savedHint.className = 'agy-ai-hint';
        savedHint.textContent = 'Saved pair: ' + spText + ' → ' + seText;
        offCard.appendChild(savedHint);
      }

      var offBtnRow = document.createElement('div');
      offBtnRow.className = 'agy-ai-row';
      var enableBtn = document.createElement('button');
      enableBtn.type = 'button';
      enableBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      enableBtn.disabled = isApplyingOrch;
      enableBtn.textContent = isApplyingOrch ? 'Enabling...' : 'Enable Hybrid Orchestrator';
      enableBtn.addEventListener('click', function () {
        toggleHybrid(true);
      });
      offBtnRow.appendChild(enableBtn);
      offCard.appendChild(offBtnRow);
      body.appendChild(offCard);
      return;
    }

    if (!oState.isOrchestratorSelected) {
      var notChatBar = document.createElement('div');
      notChatBar.className = 'agy-orch-not-chat';
      var notChatTxt = document.createElement('span');
      notChatTxt.style.flex = '1 1 180px';
      notChatTxt.textContent = 'Hybrid Orchestrator is ON, but chat is currently using "' + (oState.selectedModelLabel || 'another model') + '".';
      var useChatBtn = document.createElement('button');
      useChatBtn.type = 'button';
      useChatBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
      useChatBtn.textContent = 'Use Hybrid in Chat';
      useChatBtn.addEventListener('click', function () {
        blurActiveElementForNonTextAction();
        var releaseSuppress = acquireModelSelectFocusSuppression(modal);
        var switched = false;
        try {
          switched = typeof bridge.selectOrchestrator === 'function' && !!bridge.selectOrchestrator();
        } finally {
          releaseSuppress();
        }
        if (switched) {
          setStatus('ok', 'Switched active chat model to Hybrid Orchestrator.');
        } else {
          setStatus('err', 'Unable to switch chat model.');
        }
      });
      notChatBar.appendChild(notChatTxt);
      notChatBar.appendChild(useChatBtn);
      body.appendChild(notChatBar);
    }

    var card = document.createElement('div');
    card.className = 'agy-orch-card';

    var flow = document.createElement('div');
    flow.className = 'agy-orch-node-flow';

    // Node 1: Planner
    var pSlot = document.createElement('div');
    pSlot.className = 'agy-orch-node planner';
    var pHead = document.createElement('div');
    pHead.className = 'agy-orch-slot-head';
    var pTitle = document.createElement('span');
    pTitle.className = 'agy-ai-field-label';
    pTitle.textContent = 'Planner · Thinking & Planning';
    var pBadgeInfo = getOrchSourceBadge(orchDraft.plannerVal, oState.planners, oState.effectivePlanner);
    var pBadge = document.createElement('span');
    pBadge.className = 'agy-orch-src-badge' + (pBadgeInfo.cls ? (' ' + pBadgeInfo.cls) : '');
    pBadge.textContent = pBadgeInfo.text;
    pHead.appendChild(pTitle);
    pHead.appendChild(pBadge);

    var pPickBtn = createPickerButton({
      label: getOrchSelectedLabel(orchDraft.plannerVal, oState.planners, oState.effectivePlanner),
      fullWidth: true,
      onClick: function () {
        openOrchModelSheet(
          'Select Planner Model',
          'Handles deep reasoning, architecture & planning',
          oState.planners,
          orchDraft.plannerVal,
          oState.effectivePlanner,
          function (val) {
            orchDraft.plannerVal = val;
            orchDirty = true;
            statusMsg = '';
            render();
          }
        );
      }
    });
    pSlot.appendChild(pHead);
    pSlot.appendChild(pPickBtn);
    flow.appendChild(pSlot);

    // Connector with circular Swap button
    var swapRow = document.createElement('div');
    swapRow.className = 'agy-orch-connector';
    var swapBtn = document.createElement('button');
    swapBtn.type = 'button';
    swapBtn.className = 'agy-orch-swap-circle';
    swapBtn.innerHTML = createSvgIcon('swapV');
    swapBtn.setAttribute('aria-label', 'Swap Planner & Executor');
    swapBtn.title = 'Swap Planner & Executor';
    swapBtn.addEventListener('click', function () {
      var prevP = orchDraft.plannerVal;
      var prevE = orchDraft.executorVal;
      var nextP = (prevE === 0 || oState.planners.some(function (o) { return o && o.value === prevE; })) ? prevE : prevP;
      var nextE = (prevP === 0 || oState.executors.some(function (o) { return o && o.value === prevP; })) ? prevP : prevE;
      orchDraft.plannerVal = nextP;
      orchDraft.executorVal = nextE;
      orchDirty = true;
      setStatus('ok', 'Swapped roles. Tap "Save & Apply" to activate.');
      render();
    });
    swapRow.appendChild(swapBtn);
    flow.appendChild(swapRow);

    // Node 2: Executor
    var eSlot = document.createElement('div');
    eSlot.className = 'agy-orch-node executor';
    var eHead = document.createElement('div');
    eHead.className = 'agy-orch-slot-head';
    var eTitle = document.createElement('span');
    eTitle.className = 'agy-ai-field-label';
    eTitle.textContent = 'Executor · Fast Execution';
    var eBadgeInfo = getOrchSourceBadge(orchDraft.executorVal, oState.executors, oState.effectiveExecutor);
    var eBadge = document.createElement('span');
    eBadge.className = 'agy-orch-src-badge' + (eBadgeInfo.cls ? (' ' + eBadgeInfo.cls) : '');
    eBadge.textContent = eBadgeInfo.text;
    eHead.appendChild(eTitle);
    eHead.appendChild(eBadge);

    var ePickBtn = createPickerButton({
      label: getOrchSelectedLabel(orchDraft.executorVal, oState.executors, oState.effectiveExecutor),
      fullWidth: true,
      onClick: function () {
        openOrchModelSheet(
          'Select Executor Model',
          'Runs fast edits, tool steps & execution tasks',
          oState.executors,
          orchDraft.executorVal,
          oState.effectiveExecutor,
          function (val) {
            orchDraft.executorVal = val;
            orchDirty = true;
            statusMsg = '';
            render();
          }
        );
      }
    });
    eSlot.appendChild(eHead);
    eSlot.appendChild(ePickBtn);
    flow.appendChild(eSlot);

    card.appendChild(flow);

    // Quick Pair Presets
    var presetsWrap = document.createElement('div');
    presetsWrap.className = 'agy-orch-presets';
    var preLabel = document.createElement('span');
    preLabel.className = 'agy-ai-hint';
    preLabel.style.fontWeight = '600';
    preLabel.textContent = 'Quick Pair:';
    presetsWrap.appendChild(preLabel);

    var draftPVal = Number(orchDraft.plannerVal || 0);
    var draftEVal = Number(orchDraft.executorVal || 0);
    var draftPOpt = draftPVal ? oState.planners.find(function (o) { return o && o.value === draftPVal; }) : null;
    var draftEOpt = draftEVal ? oState.executors.find(function (o) { return o && o.value === draftEVal; }) : null;
    var draftPByok = draftPOpt ? !!draftPOpt.isByok : (!draftPVal && !!(oState.effectivePlanner && oState.effectivePlanner.isByok));
    var draftEByok = draftEOpt ? !!draftEOpt.isByok : (!draftEVal && !!(oState.effectiveExecutor && oState.effectiveExecutor.isByok));

    var p1Chip = document.createElement('button');
    p1Chip.type = 'button';
    p1Chip.className = 'agy-ai-preset-chip';
    p1Chip.textContent = 'Google → API Key';
    if (!draftPByok && draftEByok) p1Chip.classList.add('active');
    p1Chip.addEventListener('click', function () {
      if (!firstGooglePlanner || !firstByokExecutor) {
        setStatus('err', 'Need both a Google Account model and an active Custom API Key model for this preset.');
        return;
      }
      orchDraft.plannerVal = firstGooglePlanner.value;
      orchDraft.executorVal = firstByokExecutor.value;
      orchDirty = true;
      setStatus('ok', 'Preset selected: ' + firstGooglePlanner.label + ' → ' + firstByokExecutor.label + '. Tap "Save & Apply" to activate.');
      render();
    });
    presetsWrap.appendChild(p1Chip);

    var p2Chip = document.createElement('button');
    p2Chip.type = 'button';
    p2Chip.className = 'agy-ai-preset-chip';
    p2Chip.textContent = 'API Key → Google';
    if (draftPByok && !draftEByok) p2Chip.classList.add('active');
    p2Chip.addEventListener('click', function () {
      if (!firstByokPlanner || !firstGoogleExecutor) {
        setStatus('err', 'Need both an active Custom API Key model and a Google Account model for this preset.');
        return;
      }
      orchDraft.plannerVal = firstByokPlanner.value;
      orchDraft.executorVal = firstGoogleExecutor.value;
      orchDirty = true;
      setStatus('ok', 'Preset selected: ' + firstByokPlanner.label + ' → ' + firstGoogleExecutor.label + '. Tap "Save & Apply" to activate.');
      render();
    });
    presetsWrap.appendChild(p2Chip);

    var pDefChip = document.createElement('button');
    pDefChip.type = 'button';
    pDefChip.className = 'agy-ai-preset-chip';
    pDefChip.textContent = 'Default (Gemini Pro)';
    if (draftPVal === 0 && draftEVal === 0) pDefChip.classList.add('active');
    pDefChip.addEventListener('click', function () {
      orchDraft.plannerVal = 0;
      orchDraft.executorVal = 0;
      orchDirty = true;
      setStatus('ok', 'Reset pair to Default (Gemini Pro). Tap "Save & Apply" to activate.');
      render();
    });
    presetsWrap.appendChild(pDefChip);

    card.appendChild(presetsWrap);

    var recipeNote = document.createElement('div');
    recipeNote.className = 'agy-orch-recipe-note';
    if (draftPByok && !draftEByok) {
      recipeNote.textContent = 'Custom API Key plans the steps, Google Account finishes & executes.';
    } else if (!draftPByok && draftEByok) {
      recipeNote.textContent = 'Google Account handles deep reasoning; Custom API Key executes fast.';
    } else if (!draftPByok && !draftEByok) {
      recipeNote.textContent = 'Both stages run on Google Account models.';
    } else {
      recipeNote.textContent = 'Both stages run on Custom API Key models.';
    }
    card.appendChild(recipeNote);

    // Unified apply handler invoked by the single footer Save & Apply button
    pendingOrchHybridOn = true;
    pendingOrchApply = function () {
      if (isApplyingOrch) return Promise.resolve(false);
      blurActiveElementForNonTextAction();
      isApplyingOrch = true;
      render();
      var pv = Number(orchDraft.plannerVal || 0);
      var ev = Number(orchDraft.executorVal || 0);
      var releaseSuppress = acquireModelSelectFocusSuppression(modal);
      var op;
      try {
        op = (typeof bridge.setHybridEnabled === 'function')
          ? bridge.setHybridEnabled(true, pv, ev)
          : ((pv === 0 && ev === 0 && typeof bridge.setDefault === 'function')
              ? bridge.setDefault()
              : bridge.setModels(pv, ev));
      } catch (syncErr) {
        releaseSuppress();
        isApplyingOrch = false;
        setStatus('err', String(syncErr && syncErr.message ? syncErr.message : syncErr));
        return Promise.resolve(false);
      }
      return Promise.resolve(op).then(function (ok) {
        isApplyingOrch = false;
        if (!ok) {
          releaseSuppress();
          setStatus('err', 'Unable to save Orchestrator preference. Try opening a chat first.');
          return false;
        }
        try {
          if (typeof bridge.setHybridEnabled !== 'function' && typeof bridge.selectOrchestrator === 'function') {
            bridge.selectOrchestrator();
          }
        } finally {
          releaseSuppress();
        }
        orchDirty = false;
        setStatus('ok', 'Hybrid Orchestrator applied and selected as active chat model!');
        render();
        return true;
      }, function (err) {
        releaseSuppress();
        isApplyingOrch = false;
        setStatus('err', String(err && err.message ? err.message : err));
        return false;
      });
    };

    body.appendChild(card);
  }

  function renderRemoteDesktopLocalTab(body) {
    var sec = document.createElement('div');
    sec.className = 'agy-ai-section';
    sec.setAttribute('data-testid', 'agy-ai-remote-local-panel');

    var lbl = document.createElement('div');
    lbl.className = 'agy-ai-label';
    lbl.textContent = 'Desktop Local AI Models (llama.cpp)';
    sec.appendChild(lbl);

    var hint = document.createElement('div');
    hint.className = 'agy-ai-hint';
    hint.textContent = 'Local GGUF models run on your Desktop PC via Paragrav Desktop. Download models, configure GPU/CPU acceleration, or start/stop llama.cpp directly from Paragrav Desktop.';
    sec.appendChild(hint);

    var localProfiles = (cfg.profiles || []).filter(isManagedLocalProfile);
    var localModels = [];
    localProfiles.forEach(function (lp) {
      if (lp && Array.isArray(lp.models)) {
        lp.models.forEach(function (m) {
          if (m && m.modelId) {
            localModels.push({
              modelId: m.modelId,
              displayName: m.displayName || m.modelId,
              enabled: lp.enabled !== false && m.enabled !== false,
              maxTokens: m.maxTokens || 0
            });
          }
        });
      }
    });

    if (localModels.length === 0) {
      var emptyNote = document.createElement('div');
      emptyNote.className = 'agy-ai-hint';
      emptyNote.style.marginTop = '8px';
      emptyNote.textContent = 'No local GGUF models are currently synced in Desktop\'s BYOK configuration.';
      sec.appendChild(emptyNote);
    } else {
      var list = document.createElement('div');
      list.className = 'agy-ai-profiles-list';
      list.style.marginTop = '8px';
      localModels.forEach(function (lm) {
        var row = document.createElement('div');
        row.className = 'agy-ai-profile-card';
        var left = document.createElement('div');
        left.style.flex = '1 1 160px';
        left.style.minWidth = '0';
        var nameEl = document.createElement('div');
        nameEl.style.fontSize = 'var(--text-sm, 12px)';
        nameEl.style.fontWeight = '600';
        nameEl.textContent = lm.displayName;
        var subEl = document.createElement('div');
        subEl.className = 'agy-ai-hint';
        var ctxTxt = formatTokenCount(lm.maxTokens);
        subEl.textContent = lm.modelId + (ctxTxt ? (' • ' + ctxTxt) : '');
        left.appendChild(nameEl);
        left.appendChild(subEl);

        var pill = document.createElement('span');
        pill.className = 'agy-ai-pill ' + (lm.enabled ? 'ok' : 'off');
        pill.textContent = lm.enabled ? 'SYNCED' : 'DISABLED';

        row.appendChild(left);
        row.appendChild(pill);
        list.appendChild(row);
      });
      sec.appendChild(list);
    }
    body.appendChild(sec);
  }

  function renderModelsFloatingDock() {
    var curProf = getEditedProfile();
    if (!curProf) return;
    var selectedProv = curProf.providerId || 'gemini';
    if (!PROVIDER_META[selectedProv]) selectedProv = 'custom';
    var allModels = curProf.models || [];
    var activeCount = allModels.filter(function (m) { return m && m.enabled !== false; }).length;

    var dockWrap = document.createElement('div');
    dockWrap.className = 'agy-ai-floating-dock-wrap';

    if (showModelAddDrawer) {
      var addPop = document.createElement('div');
      addPop.className = 'agy-ai-dock-popover';
      addPop.setAttribute('data-agy-model-add-drawer', '1');

      var addTitle = document.createElement('div');
      addTitle.className = 'agy-ai-label';
      addTitle.style.margin = '0';
      addTitle.textContent = 'Add Custom Model';
      addPop.appendChild(addTitle);

      var newIdInput = document.createElement('input');
      newIdInput.type = 'text';
      newIdInput.className = 'agy-ai-input';
      newIdInput.style.height = '34px';
      newIdInput.placeholder = (curProf.wireProtocol === 'anthropic' || selectedProv === 'anthropic' || selectedProv === 'custom_anthropic')
        ? 'New Model ID (e.g. claude-sonnet-4-5-20250929 / glm-4.5)'
        : 'New Model ID (e.g. gpt-4.1-nano / gemini-2.5-pro)';
      addPop.appendChild(newIdInput);

      var addRow = document.createElement('div');
      addRow.className = 'agy-ai-add-model-row';

      var newNameInput = document.createElement('input');
      newNameInput.type = 'text';
      newNameInput.className = 'agy-ai-input';
      newNameInput.style.height = '34px';
      newNameInput.placeholder = 'Display Name (optional)';

      var addBtn = document.createElement('button');
      addBtn.type = 'button';
      addBtn.className = 'agy-ai-btn agy-ai-btn-sm agy-ai-btn-primary';
      addBtn.textContent = '+ Add Model';
      addBtn.addEventListener('click', function () {
        var idVal = (newIdInput.value || '').trim();
        if (!idVal) {
          setStatus('err', 'Please enter a Model ID first.');
          render();
          return;
        }
        var nameVal = (newNameInput.value || '').trim() || idVal;
        var isThink = isReasoningModelIdJs(idVal);
        var isClaude = idVal.indexOf('claude') !== -1 || curProf.wireProtocol === 'anthropic';
        curProf.models = curProf.models || [];
        var newModel = {
          modelId: idVal,
          displayName: nameVal,
          supportsThinking: isThink,
          enabled: true,
          maxTokens: isClaude ? 200000 : 128000,
          maxOutputTokens: isClaude ? 64000 : 32768
        };
        if (isThink && !isLocalProfileObj(curProf)) {
          var addEffs = defaultEffortsForProfile(curProf);
          if (addEffs.length > 0) {
            newModel.supportedEfforts = addEffs;
            newModel.defaultEffort = 'medium';
          }
        }
        curProf.models.unshift(newModel);
        profilesDirty = true;
        showModelAddDrawer = false;
        modelCollapsedGroups.__enabled__ = false;
        setStatus('ok', 'Model "' + nameVal + '" added to list.');
        render();
      });

      addRow.appendChild(newNameInput);
      addRow.appendChild(addBtn);
      addPop.appendChild(addRow);
      dockWrap.appendChild(addPop);
    }

    if (showModelBulkMenu) {
      var bulkPop = document.createElement('div');
      bulkPop.className = 'agy-ai-dock-popover';
      bulkPop.setAttribute('data-agy-model-bulk-menu', '1');

      var bulkTitle = document.createElement('div');
      bulkTitle.className = 'agy-ai-label';
      bulkTitle.style.margin = '0';
      bulkTitle.textContent = 'Bulk Actions';
      bulkPop.appendChild(bulkTitle);

      var bulkGrid = document.createElement('div');
      bulkGrid.className = 'agy-ai-bulk-grid';

      var allEnabled = activeCount === allModels.length && allModels.length > 0;
      var toggleAllBtn = document.createElement('button');
      toggleAllBtn.type = 'button';
      toggleAllBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      toggleAllBtn.textContent = allEnabled ? 'Disable All' : 'Enable All';
      toggleAllBtn.addEventListener('click', function () {
        var nextState = !allEnabled;
        (curProf.models || []).forEach(function (m) {
          if (m) m.enabled = nextState;
        });
        profilesDirty = true;
        render();
      });
      bulkGrid.appendChild(toggleAllBtn);

      var resetDefaultBtn = document.createElement('button');
      resetDefaultBtn.type = 'button';
      resetDefaultBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      resetDefaultBtn.textContent = 'Reset Defaults';
      resetDefaultBtn.addEventListener('click', function () {
        if (defaults.providers[selectedProv]) {
          curProf.models = JSON.parse(JSON.stringify(defaults.providers[selectedProv].models));
          curProf.baseUrl = defaults.providers[selectedProv].baseUrl;
          curProf.wireProtocol = defaults.providers[selectedProv].wireProtocol;
          curProf.customHeaders = {};
          profilesDirty = true;
          modelCollapsedGroups = {};
          modelGroupsInitKey = '';
          render();
        }
      });
      bulkGrid.appendChild(resetDefaultBtn);

      var expandAllBtn = document.createElement('button');
      expandAllBtn.type = 'button';
      expandAllBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      expandAllBtn.textContent = 'Expand All';
      expandAllBtn.addEventListener('click', function () {
        modelCollapsedGroups = {};
        render();
      });
      bulkGrid.appendChild(expandAllBtn);

      var collapseAllBtn = document.createElement('button');
      collapseAllBtn.type = 'button';
      collapseAllBtn.className = 'agy-ai-btn agy-ai-btn-sm';
      collapseAllBtn.textContent = 'Collapse Groups';
      collapseAllBtn.addEventListener('click', function () {
        modelCollapsedGroups = { __enabled__: false };
        (curProf.models || []).forEach(function (m) {
          if (!m) return;
          var fam = classifyModelFamily(m);
          if (fam && fam.key) modelCollapsedGroups[fam.key] = true;
        });
        render();
      });
      bulkGrid.appendChild(collapseAllBtn);

      bulkPop.appendChild(bulkGrid);
      dockWrap.appendChild(bulkPop);
    }

    var dock = document.createElement('div');
    dock.className = 'agy-ai-floating-dock';
    dock.setAttribute('data-agy-model-dock', '1');

    var addDockBtn = document.createElement('button');
    addDockBtn.type = 'button';
    addDockBtn.className = 'agy-ai-dock-btn' + (showModelAddDrawer ? ' active' : '');
    addDockBtn.textContent = '+ Add';
    addDockBtn.title = 'Add a custom model to this profile';
    addDockBtn.addEventListener('click', function () {
      showModelAddDrawer = !showModelAddDrawer;
      if (showModelAddDrawer) showModelBulkMenu = false;
      render();
    });
    dock.appendChild(addDockBtn);

    var bulkDockBtn = document.createElement('button');
    bulkDockBtn.type = 'button';
    bulkDockBtn.className = 'agy-ai-dock-btn' + (showModelBulkMenu ? ' active' : '');
    bulkDockBtn.textContent = 'Bulk';
    bulkDockBtn.title = 'Enable/disable all, reset defaults, expand/collapse groups';
    bulkDockBtn.addEventListener('click', function () {
      showModelBulkMenu = !showModelBulkMenu;
      if (showModelBulkMenu) showModelAddDrawer = false;
      render();
    });
    dock.appendChild(bulkDockBtn);

    if (profilesDirty) {
      var dot = document.createElement('span');
      dot.className = 'agy-ai-dock-dirty-dot';
      dot.title = 'Unsaved changes';
      dock.appendChild(dot);
    }

    var saveDockBtn = document.createElement('button');
    saveDockBtn.type = 'button';
    saveDockBtn.className = 'agy-ai-dock-btn agy-ai-dock-btn-primary';
    saveDockBtn.disabled = isSaving;
    saveDockBtn.textContent = isSaving ? 'Applying...' : 'Save & Apply';
    saveDockBtn.addEventListener('click', function () {
      if (isSaving) return;
      saveProfilesConfig();
    });
    dock.appendChild(saveDockBtn);

    dockWrap.appendChild(dock);
    shell.appendChild(dockWrap);
  }

  function renderFooter() {
    var isModelsSubTab = activeTab === 'edit' && editSubTab === 'models';
    var isEditManagedLocal = activeTab === 'edit' && isManagedLocalProfile(getEditedProfile());
    if (isModelsSubTab && !isEditManagedLocal && !(isRemote && (!remoteDesktopAiState.loaded || !remoteDesktopAiState.supported))) {
      renderModelsFloatingDock();
      return;
    }

    var footer = document.createElement('div');
    footer.className = 'agy-ai-footer';

    if (isRemote && (!remoteDesktopAiState.loaded || !remoteDesktopAiState.supported)) {
      var remoteFootHint = document.createElement('div');
      remoteFootHint.className = 'agy-ai-hint';
      remoteFootHint.textContent = remoteLoading
        ? 'Connecting to Desktop...'
        : (!remoteDesktopAiState.supported
            ? 'Desktop BYOK config unavailable'
            : ('Desktop (' + getRemoteTargetName() + ')'));
      footer.appendChild(remoteFootHint);

      var remoteFootBtns = document.createElement('div');
      remoteFootBtns.className = 'agy-ai-row';
      remoteFootBtns.style.width = 'auto';
      var closeOnlyBtn = document.createElement('button');
      closeOnlyBtn.type = 'button';
      closeOnlyBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      closeOnlyBtn.textContent = 'Close';
      closeOnlyBtn.addEventListener('click', dismissSheet);
      remoteFootBtns.appendChild(closeOnlyBtn);
      footer.appendChild(remoteFootBtns);
      shell.appendChild(footer);
      return;
    }

    var activeProfFooter = cfg.profiles.find(function (p) { return p && p.id === cfg.activeProfileId; }) || cfg.profiles[0];
    var footerHint = document.createElement('div');
    footerHint.className = 'agy-ai-hint agy-ai-footer-hint';

    if (activeTab === 'local') {
      var isWinDesktop = typeof document !== 'undefined' && document.documentElement && typeof document.documentElement.getAttribute === 'function' && document.documentElement.getAttribute('data-agy-desktop-platform') === 'windows';
      footerHint.textContent = isRemote
        ? 'Desktop GGUF via llama.cpp'
        : (isWinDesktop ? 'Local GGUF via llama.cpp (Windows)' : 'LiteRT-LM & llama.cpp');
      footer.appendChild(footerHint);

      var localFooterBtns = document.createElement('div');
      localFooterBtns.className = 'agy-ai-row';
      localFooterBtns.style.width = 'auto';

      var refreshBtn = document.createElement('button');
      refreshBtn.type = 'button';
      refreshBtn.className = 'agy-ai-btn';
      refreshBtn.setAttribute('data-agy-hf-refresh', '1');
      refreshBtn.textContent = 'Refresh';
      refreshBtn.addEventListener('click', function () {
        if (isRemote) {
          refreshRemoteDesktopConfig(true);
          if (typeof refreshLocalHfTab === 'function' && typeof hasRemoteDesktopLocalAiBridge === 'function' && hasRemoteDesktopLocalAiBridge()) {
            refreshLocalHfTab();
          }
        } else if (typeof refreshLocalHfTab === 'function') {
          refreshLocalHfTab();
        }
      });
      localFooterBtns.appendChild(refreshBtn);

      var closeBtn = document.createElement('button');
      closeBtn.type = 'button';
      closeBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      closeBtn.setAttribute('data-agy-hf-close', '1');
      closeBtn.textContent = 'Close';
      closeBtn.addEventListener('click', dismissSheet);
      localFooterBtns.appendChild(closeBtn);

      footer.appendChild(localFooterBtns);
      shell.appendChild(footer);
      return;
    }

    if (activeTab === 'orchestrator') {
      var bridge = window.__agOrchestratorBridge;
      var oState = (bridge && typeof bridge.getState === 'function') ? bridge.getState() : null;
      if (!oState) {
        footerHint.textContent = 'Swipe down to dismiss';
      } else if (!oState.hybridEnabled) {
        footerHint.textContent = 'Hybrid Orchestrator: OFF';
      } else if (oState.effectivePlanner && oState.effectiveExecutor) {
        footerHint.textContent = 'Hybrid: ' + (oState.effectivePlanner.label || 'Auto') + ' → ' + (oState.effectiveExecutor.label || 'Auto');
      } else {
        footerHint.textContent = 'Hybrid Orchestrator: ON';
      }
    } else {
      footerHint.textContent = isSaving
        ? (isRemote
            ? 'Saving API keys to Desktop...'
            : (pendingLoginExitOnSave
                ? 'Saving & entering BYOK mode...'
                : 'Saving & refreshing models seamlessly...'))
        : (!hybridMode && !(activeProfFooter && isProfileUsable(activeProfFooter))
            ? 'No-Login BYOK — add an API key and tap Save & Apply'
            : (cfg.enabled
                ? (isRemote ? 'Desktop Active: ' : 'Active: ') + (activeProfFooter ? activeProfFooter.name : 'BYOK')
                  + (cfg.autoFailover !== false ? ' · Failover ON' : '')
                : (isRemote ? 'Desktop Mode: Default Google Account' : 'Mode: Default Google Account')));
    }

    footerHint.style.minWidth = '0';
    footerHint.style.flex = '1 1 auto';
    footer.appendChild(footerHint);

    var hasPendingOrch = activeTab === 'orchestrator' && pendingOrchHybridOn;
    var showUnsavedPill = profilesDirty || (hasPendingOrch && orchDirty);
    var showSaveBtn = activeTab !== 'orchestrator' || profilesDirty || hasPendingOrch;
    var isOrchPrimary = hasPendingOrch && (orchDirty || !profilesDirty);

    if (showSaveBtn) {
      var footerBtns = document.createElement('div');
      footerBtns.className = 'agy-ai-footer-actions';

      if (showUnsavedPill) {
        var dirtyPill = document.createElement('span');
        dirtyPill.className = 'agy-ai-dirty-pill';
        dirtyPill.textContent = '● Unsaved';
        footerBtns.appendChild(dirtyPill);
      }

      var saveBtn = document.createElement('button');
      saveBtn.type = 'button';
      saveBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      saveBtn.disabled = isSaving || isApplyingOrch;
      saveBtn.textContent = (isSaving || (isApplyingOrch && isOrchPrimary))
        ? 'Applying...'
        : (isOrchPrimary ? 'Apply & Use Orchestrator' : 'Save & Apply');
      saveBtn.addEventListener('click', function () {
        if (activeTab === 'orchestrator') {
          if (isOrchPrimary && typeof pendingOrchApply === 'function') {
            pendingOrchApply().then(function (ok) {
              if (ok && profilesDirty) {
                saveProfilesConfig();
              }
            });
            return;
          }
          if (profilesDirty) {
            saveProfilesConfig();
          }
          return;
        }
        saveProfilesConfig();
      });

      footerBtns.appendChild(saveBtn);
      footer.appendChild(footerBtns);
    }

    shell.appendChild(footer);
  }

  function render() {
    if (modalClosed || activeModalEl !== backdrop) return;
    if (typeof activeProfileDragCleanup === 'function') {
      activeProfileDragCleanup();
      activeProfileDragCleanup = null;
    }
    var prevBodyEl = shell.querySelector('.agy-ai-body');
    var prevListEl = shell.querySelector('.agy-ai-models-list');
    var prevBodyScroll = prevBodyEl ? prevBodyEl.scrollTop : 0;
    var prevListScroll = prevListEl ? prevListEl.scrollTop : 0;

    shell.innerHTML = '';
    renderHeaderAndTabs();

    var body = document.createElement('div');
    body.className = 'agy-ai-body' + (activeTab === 'edit' && editSubTab === 'models' && !isManagedLocalProfile(getEditedProfile()) ? ' agy-ai-body-models' : '');

    if (isRemote && !remoteDesktopAiState.loaded) {
      var loadSec = document.createElement('div');
      loadSec.className = 'agy-ai-section';
      loadSec.setAttribute('data-testid', remoteLoadError ? 'agy-ai-remote-error' : 'agy-ai-remote-loading');
      var loadTitle = document.createElement('div');
      loadTitle.style.fontWeight = '600';
      loadTitle.style.fontSize = 'var(--text-sm, 12px)';
      loadTitle.textContent = remoteLoadError
        ? 'Could not load Desktop API Keys'
        : ('Loading API Keys from ' + getRemoteTargetName() + '...');
      var loadHint = document.createElement('div');
      loadHint.className = 'agy-ai-hint';
      loadHint.style.marginTop = '4px';
      loadHint.textContent = remoteLoadError
        ? remoteLoadError
        : 'Fetching your Desktop BYOK profile configuration securely over Remote Control.';
      loadSec.appendChild(loadTitle);
      loadSec.appendChild(loadHint);
      if (remoteLoadError) {
        var retryRow = document.createElement('div');
        retryRow.className = 'agy-ai-row';
        retryRow.style.marginTop = '10px';
        var retryBtn = document.createElement('button');
        retryBtn.type = 'button';
        retryBtn.className = 'agy-ai-btn agy-ai-btn-primary';
        retryBtn.textContent = 'Retry';
        retryBtn.addEventListener('click', function () {
          refreshRemoteDesktopConfig(true);
        });
        retryRow.appendChild(retryBtn);
        loadSec.appendChild(retryRow);
      }
      body.appendChild(loadSec);
    } else if (isRemote && !remoteDesktopAiState.supported) {
      var unsupSec = document.createElement('div');
      unsupSec.className = 'agy-ai-section';
      unsupSec.setAttribute('data-testid', 'agy-ai-remote-unsupported');
      var uTitle = document.createElement('div');
      uTitle.style.fontWeight = '600';
      uTitle.style.fontSize = 'var(--text-sm, 12px)';
      uTitle.textContent = 'Desktop Built-in BYOK Config Not Detected';
      var uHint = document.createElement('div');
      uHint.className = 'agy-ai-hint';
      uHint.style.marginTop = '4px';
      uHint.textContent = remoteDesktopAiState.error
        || 'Connected Desktop does not expose Paragrav Desktop\'s built-in BYOK config.';
      var uRow = document.createElement('div');
      uRow.className = 'agy-ai-row';
      uRow.style.marginTop = '10px';
      var recheckBtn = document.createElement('button');
      recheckBtn.type = 'button';
      recheckBtn.className = 'agy-ai-btn agy-ai-btn-primary';
      recheckBtn.textContent = 'Retry';
      recheckBtn.addEventListener('click', function () {
        refreshRemoteDesktopConfig(true);
      });
      uRow.appendChild(recheckBtn);
      unsupSec.appendChild(uTitle);
      unsupSec.appendChild(uHint);
      unsupSec.appendChild(uRow);
      body.appendChild(unsupSec);
    } else if (activeTab === 'profiles') {
      renderProfilesTab(body);
    } else if (activeTab === 'edit') {
      renderEditProfileTab(body);
    } else if (activeTab === 'local') {
      var canControlRemoteLocalAi = isRemote &&
        typeof hasRemoteDesktopLocalAiBridge === 'function' &&
        hasRemoteDesktopLocalAiBridge() &&
        remoteDesktopAiState.localAiCapable !== false &&
        (!localHfState || localHfState.remoteCapable !== false);
      if (isRemote && !canControlRemoteLocalAi) {
        renderRemoteDesktopLocalTab(body);
      } else {
        renderLocalHfTab(body, {
          isOpen: function () { return Boolean(activeModalEl && document.body.contains(backdrop)); },
          isActiveTab: function () { return activeTab === 'local'; },
          isRemote: isRemote,
          refreshRemoteConfig: isRemote ? function () { refreshRemoteDesktopConfig(false); } : null,
          renderFallback: isRemote ? renderRemoteDesktopLocalTab : null,
          render: render,
          close: dismissSheet
        });
      }
    } else {
      renderOrchestratorTab(body);
    }

    var skipExternalStatusBanner = activeTab === 'edit' && editSubTab === 'models' && !isManagedLocalProfile(getEditedProfile());
    if (statusMsg && !skipExternalStatusBanner) {
      var st = document.createElement('div');
      st.className = 'agy-ai-status ' + (statusType === 'err' ? 'err' : 'ok');
      st.textContent = statusMsg;
      body.appendChild(st);
    }

    shell.appendChild(body);
    renderFooter();

    if (pendingResetBodyScroll) {
      pendingResetBodyScroll = false;
      body.scrollTop = 0;
    } else if (prevBodyScroll > 0) {
      body.scrollTop = prevBodyScroll;
    }
    var newListEl = shell.querySelector('.agy-ai-models-list');
    if (newListEl && prevListScroll > 0) {
      newListEl.scrollTop = prevListScroll;
    }
  }

  render();
  document.body.appendChild(backdrop);
  if (isRemote) {
    refreshRemoteDesktopConfig(false);
  }
}

function escapeHtml(str) {
  return String(str || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}
