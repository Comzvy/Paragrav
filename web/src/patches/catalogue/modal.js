/**
 * patches/catalogue/modal.js - Interactive Catalogue modal UI.
 */

function validateCatalogueSubPath(rawSubPath) {
  if (rawSubPath === undefined || rawSubPath === null || rawSubPath === '') {
    return { ok: true, subPath: '' };
  }
  var sp = String(rawSubPath).trim();
  if (!sp) return { ok: true, subPath: '' };
  if (sp.length > 512 || /[\u0000-\u001f\u007f]/.test(sp) || sp.indexOf('\\') !== -1) {
    return { ok: false, error: 'Subpath contains invalid characters.' };
  }
  if (sp.charAt(0) === '/' || sp.indexOf('..') !== -1 || /%2e%2e/i.test(sp)) {
    return { ok: false, error: 'Subpath must not contain path traversal.' };
  }
  var parts = sp.split('/');
  for (var i = 0; i < parts.length; i++) {
    var seg = parts[i];
    if (!seg || seg === '.' || seg === '..' || seg.indexOf('..') !== -1) {
      return { ok: false, error: 'Subpath contains an invalid path segment.' };
    }
  }
  return { ok: true, subPath: sp };
}

function validateCatalogueRepoUrl(rawUrl, rawSubPath) {
  if (typeof rawUrl !== 'string') {
    return { ok: false, error: 'Enter a valid HTTPS repository or ZIP URL.' };
  }
  var u = rawUrl.trim();
  if (!u) {
    return { ok: false, error: 'Enter a GitHub repository URL first.' };
  }
  if (u.length > 2048 || /[\u0000-\u001f\u007f\s]/.test(u) || u.indexOf('\\') !== -1) {
    return { ok: false, error: 'Repository URL contains invalid or control characters.' };
  }
  var schemeMatch = u.match(/^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/([^/?#]*)([^?#]*)/);
  if (!schemeMatch) {
    return { ok: false, error: 'Invalid repository URL format.' };
  }
  if (schemeMatch[1].toLowerCase() !== 'https') {
    return { ok: false, error: 'Only HTTPS repository or archive URLs are allowed.' };
  }
  var rawPath = schemeMatch[3] || '';
  if (rawPath.indexOf('..') !== -1 || /%2e%2e|\.%2e|%2e\./i.test(rawPath) || /(?:^|\/)\.(?:\/|$)/.test(rawPath)) {
    return { ok: false, error: 'Repository URL must not contain path traversal.' };
  }

  var parsed;
  try {
    parsed = new URL(u);
  } catch (_) {
    return { ok: false, error: 'Invalid repository URL.' };
  }
  if (parsed.protocol !== 'https:') {
    return { ok: false, error: 'Only HTTPS repository or archive URLs are allowed.' };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, error: 'Repository URL must not include embedded credentials.' };
  }
  var host = String(parsed.hostname || '').toLowerCase();
  if (!host || host.length > 253 || host.indexOf('..') !== -1
      || !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,63}$/.test(host)) {
    return { ok: false, error: 'Repository URL must use a valid public hostname.' };
  }
  if (parsed.port) {
    if (!/^[1-9][0-9]{0,4}$/.test(parsed.port)) {
      return { ok: false, error: 'Repository URL has an invalid port.' };
    }
    var portNum = Number(parsed.port);
    if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) {
      return { ok: false, error: 'Repository URL port out of range.' };
    }
  }

  var rawSegments = parsed.pathname.split('/').filter(Boolean);
  var decodedSegments = [];
  for (var i = 0; i < rawSegments.length; i++) {
    var dec;
    try {
      dec = decodeURIComponent(rawSegments[i]);
    } catch (_) {
      return { ok: false, error: 'Repository URL has malformed path encoding.' };
    }
    if (!dec || dec === '.' || dec === '..' || dec.indexOf('..') !== -1
        || dec.indexOf('/') !== -1 || dec.indexOf('\\') !== -1 || /[\u0000-\u001f\u007f]/.test(dec)) {
      return { ok: false, error: 'Repository URL path contains unsafe segments.' };
    }
    decodedSegments.push(dec);
  }

  if (host === 'github.com' && decodedSegments.length < 2) {
    return { ok: false, error: 'GitHub URL must include owner and repository name.' };
  }
  if (decodedSegments.length === 0) {
    return { ok: false, error: 'Repository URL must include a repository or archive path.' };
  }

  var subCheck = validateCatalogueSubPath(rawSubPath);
  if (!subCheck.ok) {
    return subCheck;
  }

  var tail;
  if (host === 'github.com' && decodedSegments.length >= 2) {
    tail = decodedSegments[1].replace(/\.git$/i, '');
  } else {
    tail = decodedSegments[decodedSegments.length - 1].replace(/\.(?:git|zip)$/i, '');
  }
  var cleanId = tail.toLowerCase().replace(/[^a-z0-9._-]/g, '-').replace(/^\.+/, '');
  if (!cleanId || cleanId === '.' || cleanId === '..' || cleanId.indexOf('..') !== -1
      || !/^[a-z0-9][a-z0-9._-]{0,63}$/.test(cleanId)) {
    return { ok: false, error: 'Derived package identifier is invalid.' };
  }

  return {
    ok: true,
    url: parsed.toString(),
    id: cleanId,
    name: tail,
    subPath: subCheck.subPath
  };
}

var activeCatalogueBackdrop = null;
var activeCatalogueHost = null;
var activeCatalogueRender = null;
var activeCatalogueCleanup = null;
var activeCatalogueEmbeddedCleanup = null;
var activeCatalogueEmbeddedSetTab = null;
var activeCatalogueSessionId = 0;
var activeCatalogueFilterBackdrop = null;
var activeCatalogueFilterCleanup = null;
var activeCatalogueFilterRender = null;
var catalogueJobsInFlight = {};
var catalogueChangesMade = false;
var catalogueStatus = { type: '', message: '' };

function createCatalogueSvg(width, height, viewBox, shapes) {
  var ns = 'http://www.w3.org/2000/svg';
  var createEl = function (tag) {
    return document.createElementNS ? document.createElementNS(ns, tag) : document.createElement(tag);
  };
  var svg = createEl('svg');
  svg.setAttribute('width', String(width));
  svg.setAttribute('height', String(height));
  svg.setAttribute('viewBox', viewBox);
  svg.setAttribute('fill', 'none');
  svg.setAttribute('aria-hidden', 'true');
  for (var i = 0; i < shapes.length; i++) {
    var def = shapes[i];
    var node = createEl(def.tag);
    var attrs = def.attrs || {};
    for (var k in attrs) {
      if (Object.prototype.hasOwnProperty.call(attrs, k)) {
        node.setAttribute(k, String(attrs[k]));
      }
    }
    svg.appendChild(node);
  }
  return svg;
}

function closeCatalogueFilterSheet(opts) {
  var hadOpenSheet = Boolean(activeCatalogueFilterBackdrop);
  var shouldRestoreFocus = hadOpenSheet && !(opts && opts.restoreFocus === false);
  if (typeof activeCatalogueFilterCleanup === 'function') {
    try { activeCatalogueFilterCleanup(); } catch (_) {}
  }
  activeCatalogueFilterCleanup = null;
  if (activeCatalogueFilterBackdrop && activeCatalogueFilterBackdrop.parentNode) {
    activeCatalogueFilterBackdrop.parentNode.removeChild(activeCatalogueFilterBackdrop);
  }
  activeCatalogueFilterBackdrop = null;
  activeCatalogueFilterRender = null;
  var filterOwner = activeCatalogueHost || activeCatalogueBackdrop;
  if (filterOwner && typeof filterOwner.querySelector === 'function') {
    var fBtn = filterOwner.querySelector('[data-agy-cat-filter-btn]');
    if (fBtn) {
      fBtn.setAttribute('aria-expanded', 'false');
      if (shouldRestoreFocus
          && fBtn.isConnected !== false
          && (!document.body || !document.body.contains || document.body.contains(fBtn))
          && typeof fBtn.focus === 'function') {
        try { fBtn.focus({ preventScroll: true }); } catch (_) {
          try { fBtn.focus(); } catch (__) {}
        }
      }
    }
  }
}

function clearElementChildren(el) {
  while (el && el.firstChild) {
    el.removeChild(el.firstChild);
  }
}

function installCatalogueEventListener() {
  if (window.__agCatalogueEventHooked) return;
  window.__agCatalogueEventHooked = true;
  var prev = window.__onAgCatalogueEvent;
  window.__onAgCatalogueEvent = function (ev) {
    if (typeof prev === 'function') {
      try { prev(ev); } catch (_) {}
    }
    if (!ev || !ev.id) return;
    var key = (ev.isPlugin ? 'plugin:' : 'skill:') + ev.id;
    if (ev.done) {
      delete catalogueJobsInFlight[key];
      if (ev.ok) {
        catalogueChangesMade = true;
        catalogueStatus = { type: 'ok', message: ev.message || (ev.id + ' installed successfully.') };
        syncCustomizationsStore();
      } else {
        catalogueStatus = { type: 'err', message: ev.message || ('Failed installing ' + ev.id) };
      }
    } else {
      catalogueJobsInFlight[key] = true;
      catalogueStatus = { type: 'info', message: ev.message || ('Installing ' + ev.id + '...') };
    }
    if (typeof activeCatalogueRender === 'function') {
      activeCatalogueRender();
    }
  };
}

function closeCatalogueModal() {
  if (!activeCatalogueBackdrop && !activeCatalogueCleanup) {
    return;
  }
  closeCatalogueFilterSheet({ restoreFocus: false });
  var closingBackdrop = activeCatalogueBackdrop;
  if (activeCatalogueHost === closingBackdrop) {
    activeCatalogueSessionId++;
    clearMcpPollTimers();
    activeCatalogueHost = null;
    activeCatalogueRender = null;
  }
  if (typeof activeCatalogueCleanup === 'function') {
    try { activeCatalogueCleanup(); } catch (_) {}
  }
  activeCatalogueCleanup = null;
  if (closingBackdrop && closingBackdrop.parentNode) {
    closingBackdrop.parentNode.removeChild(closingBackdrop);
  }
  activeCatalogueBackdrop = null;
}

function setCatalogueEmbeddedTab(tabId) {
  if (typeof activeCatalogueEmbeddedSetTab === 'function') {
    return activeCatalogueEmbeddedSetTab(tabId);
  }
  return false;
}

function mountCatalogueEmbedded(container, opts) {
  if (!container) return function () {};
  var initialTab = (opts && opts.initialTab) ? opts.initialTab : 'plugins';
  return mountCatalogueUi(initialTab, { embedded: true, container: container });
}

// Always open the full-featured Catalogue UI on both Android and Desktop so all
// curated plugins, skills, MCP servers, category filter sheets, custom GitHub
// repo/MCP forms, and live ConnectRPC states remain 100% intact. Full Catalogue
// CSS is lazily injected on first open inside mountCatalogueUi().
function openCatalogueModal(initialTab) {
  return mountCatalogueUi(initialTab, { embedded: false });
}

function getMcpEditableVariables(item) {
  if (item.variables && item.variables.length > 0) {
    return item.variables;
  }
  var derived = [];
  var i;
  if (Array.isArray(item.envKeys)) {
    for (i = 0; i < item.envKeys.length; i++) {
      derived.push({
        name: item.envKeys[i],
        target: 'env',
        label: item.envKeys[i],
        placeholder: '',
        required: false,
        isSecret: true
      });
    }
  }
  if (Array.isArray(item.headerKeys)) {
    for (i = 0; i < item.headerKeys.length; i++) {
      derived.push({
        name: item.headerKeys[i],
        target: 'header',
        label: item.headerKeys[i] + ' header',
        placeholder: '',
        required: false,
        isSecret: true
      });
    }
  }
  return derived;
}

function buildMcpPayloadFromForm(item, draftValues) {
  var isReconfigure = Boolean(item.isInstalled && item.isDiskConfigured);
  var vars = getMcpEditableVariables(item);
  var transport = item.transport || (item.serverUrl ? 'remote' : 'stdio');
  var spec = {
    id: item.id,
    transport: transport
  };

  if (transport === 'remote') {
    spec.serverUrl = item.serverUrl;
    var headers = {};
    for (var h = 0; h < vars.length; h++) {
      var hv = vars[h];
      if (hv.target !== 'header') continue;
      var rawH = String(draftValues[hv.name] || '').trim();
      if (!rawH) {
        if (isReconfigure && item.headerKeys && item.headerKeys.indexOf(hv.name) !== -1) {
          headers[hv.name] = MCP_KEEP_EXISTING_SENTINEL;
        } else if (hv.required) {
          return { ok: false, error: (hv.label || hv.name) + ' is required.' };
        }
      } else {
        headers[hv.name] = rawH;
      }
    }
    if (Object.keys(headers).length > 0) {
      spec.headers = headers;
    }
    return { ok: true, spec: spec };
  }

  spec.command = item.command || 'npx';
  var baseTemplateArgs = (item.templateArgs && item.templateArgs.length > 0)
    ? item.templateArgs.slice()
    : (Array.isArray(item.args) ? item.args.slice() : []);
  var resolvedArgs = [];
  var env = {};

  var argVarByName = {};
  for (var v = 0; v < vars.length; v++) {
    if (vars[v].target === 'arg') {
      argVarByName[vars[v].name] = vars[v];
    }
  }

  for (var a = 0; a < baseTemplateArgs.length; a++) {
    var argToken = String(baseTemplateArgs[a]);
    var phMatch = argToken.match(/^\$\{([A-Za-z0-9_]+)\}$/);
    if (phMatch && argVarByName[phMatch[1]]) {
      var av = argVarByName[phMatch[1]];
      var rawArgVal = String(draftValues[av.name] !== undefined ? draftValues[av.name] : '').trim();
      if (!rawArgVal) {
        if (isReconfigure && av.isSecret) {
          resolvedArgs.push(MCP_KEEP_EXISTING_SENTINEL);
        } else if (av.defaultValue) {
          resolvedArgs.push(String(av.defaultValue));
        } else if (av.required) {
          return { ok: false, error: (av.label || av.name) + ' is required.' };
        }
      } else {
        resolvedArgs.push(rawArgVal);
      }
    } else if (isReconfigure && (argToken === '***' || argToken.indexOf('***') !== -1 || argToken.indexOf('<redacted>') !== -1)) {
      resolvedArgs.push(MCP_KEEP_EXISTING_SENTINEL);
    } else {
      resolvedArgs.push(argToken);
    }
  }
  spec.args = resolvedArgs;

  for (var e = 0; e < vars.length; e++) {
    var ev = vars[e];
    if (ev.target !== 'env') continue;
    var rawEnvVal = String(draftValues[ev.name] !== undefined ? draftValues[ev.name] : '').trim();
    if (!rawEnvVal) {
      if (isReconfigure && (ev.isSecret || (item.envKeys && item.envKeys.indexOf(ev.name) !== -1))) {
        env[ev.name] = MCP_KEEP_EXISTING_SENTINEL;
      } else if (ev.defaultValue) {
        env[ev.name] = String(ev.defaultValue);
      } else if (ev.required) {
        return { ok: false, error: (ev.label || ev.name) + ' is required.' };
      }
    } else {
      env[ev.name] = rawEnvVal;
    }
  }
  if (Object.keys(env).length > 0) {
    spec.env = env;
  }

  return { ok: true, spec: spec };
}

function mountCatalogueUi(initialTab, mountOpts) {
  ensureCatalogueStyles();
  installCatalogueEventListener();
  var isEmbedded = Boolean(mountOpts && mountOpts.embedded && mountOpts.container);
  var embeddedContainer = isEmbedded ? mountOpts.container : null;

  if (isEmbedded) {
    if (typeof activeCatalogueEmbeddedCleanup === 'function') {
      try { activeCatalogueEmbeddedCleanup(); } catch (_) {}
    }
    clearElementChildren(embeddedContainer);
  } else {
    closeCatalogueModal();
  }

  var activeTab = 'plugins';
  if (initialTab === 'skills' || initialTab === 'installed' || initialTab === 'mcp' || initialTab === 'plugins') {
    activeTab = initialTab;
  }
  var selectedFilterKey = 'all';
  var currentFilterChips = [];
  var searchQuery = '';
  var customRepoUrl = '';
  var pendingResetBodyScroll = false;

  // MCP inline & custom form state (preserved across background re-renders)
  var openMcpConfigId = '';
  var mcpFormDrafts = {};
  var showCustomMcpForm = false;
  var customMcpDraft = {
    transport: 'remote',
    id: '',
    serverUrl: '',
    headerName: '',
    headerValue: '',
    npxPackage: '',
    npxArgs: '',
    envName: '',
    envValue: ''
  };

  var swipeCtrl = null;
  var backdrop = null;
  var modal = null;
  var handle = null;
  var shell = document.createElement('div');
  shell.className = isEmbedded ? 'agy-cat-shell agy-cat-embedded' : 'agy-cat-shell';
  if (isEmbedded) {
    shell.setAttribute('data-agy-catalogue-embedded', '1');
  } else {
    backdrop = document.createElement('div');
    backdrop.className = 'agy-cat-backdrop';
    backdrop.addEventListener('click', function (ev) {
      if (ev.target === backdrop) {
        if (swipeCtrl) swipeCtrl.dismissAnimated();
        else closeCatalogueModal();
      }
    });

    modal = document.createElement('div');
    modal.className = 'agy-cat-modal';
    modal.setAttribute('role', 'dialog');
    modal.setAttribute('aria-modal', 'true');
    modal.setAttribute('aria-label', 'Catalogue');

    handle = document.createElement('div');
    handle.className = 'agy-sheet-handle';
    handle.title = 'Swipe down to dismiss';
    var handlePill = document.createElement('div');
    handlePill.className = 'agy-sheet-handle-pill';
    handle.appendChild(handlePill);
    modal.appendChild(handle);
    modal.appendChild(shell);
    backdrop.appendChild(modal);
    activeCatalogueBackdrop = backdrop;
  }

  var hostRoot = isEmbedded ? shell : backdrop;
  activeCatalogueHost = hostRoot;
  var modalSessionId = ++activeCatalogueSessionId;

  function isModalSessionActive() {
    return !sessionDisposed &&
      modalSessionId === activeCatalogueSessionId &&
      activeCatalogueHost === hostRoot &&
      activeCatalogueRender === render;
  }

  function safeRender() {
    if (!isModalSessionActive()) return;
    render();
  }

  var storeUnsub = null;
  function attachStoreSubscription() {
    if (storeUnsub) {
      try { storeUnsub(); } catch (_) {}
      storeUnsub = null;
    }
    var st = getCustomizationsStore();
    if (st && typeof st.subscribe === 'function') {
      storeUnsub = st.subscribe(function () {
        if (typeof activeCatalogueRender === 'function') {
          activeCatalogueRender();
        }
      });
    }
  }
  function onStoreReady() {
    attachStoreSubscription();
    if (typeof activeCatalogueRender === 'function') {
      activeCatalogueRender();
    }
  }
  window.addEventListener('agy:customizations-store-ready', onStoreReady);
  attachStoreSubscription();

  var modalA11y = (!isEmbedded && typeof window !== 'undefined' && window.__agModalA11y && typeof window.__agModalA11y.attach === 'function')
    ? window.__agModalA11y.attach(backdrop, modal, function () {
        if (swipeCtrl) swipeCtrl.dismissAnimated();
        else closeCatalogueModal();
      }, { label: 'Catalogue' })
    : null;
  var modalEscFallback = null;
  if (!isEmbedded && !modalA11y) {
    modalEscFallback = function (ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && !ev.isComposing && !activeCatalogueFilterBackdrop) {
        if (swipeCtrl) swipeCtrl.dismissAnimated();
        else closeCatalogueModal();
      }
    };
    document.addEventListener('keydown', modalEscFallback, true);
  }

  var sessionDisposed = false;
  function disposeSession() {
    if (sessionDisposed) return;
    sessionDisposed = true;
    if (modalA11y) {
      try { modalA11y.detach(); } catch (_) {}
      modalA11y = null;
    }
    if (modalEscFallback) {
      try { document.removeEventListener('keydown', modalEscFallback, true); } catch (_) {}
      modalEscFallback = null;
    }
    if (swipeCtrl) {
      try { swipeCtrl.destroy(); } catch (_) {}
      swipeCtrl = null;
    }
    window.removeEventListener('agy:customizations-store-ready', onStoreReady);
    if (storeUnsub) {
      try { storeUnsub(); } catch (_) {}
      storeUnsub = null;
    }
    if (isEmbedded) {
      if (activeCatalogueHost === hostRoot) {
        closeCatalogueFilterSheet({ restoreFocus: false });
      }
      if (shell.parentNode) {
        shell.parentNode.removeChild(shell);
      }
      if (modalSessionId === activeCatalogueSessionId) {
        activeCatalogueSessionId++;
        clearMcpPollTimers();
        if (activeCatalogueHost === hostRoot) activeCatalogueHost = null;
        if (activeCatalogueRender === render) activeCatalogueRender = null;
      }
      if (activeCatalogueEmbeddedCleanup === disposeSession) {
        activeCatalogueEmbeddedCleanup = null;
      }
      if (activeCatalogueEmbeddedSetTab === setTabExternal) {
        activeCatalogueEmbeddedSetTab = null;
      }
    }
  }

  if (isEmbedded) {
    activeCatalogueEmbeddedCleanup = disposeSession;
  } else {
    activeCatalogueCleanup = disposeSession;
  }

  var initialStore = getCustomizationsStore();
  if (initialStore && typeof initialStore.refresh === 'function') {
    try { initialStore.refresh(); } catch (_) {}
  }
  fetchLiveMcpStates();

  function initMcpDraft(item) {
    if (!mcpFormDrafts[item.id]) {
      var draft = {};
      var vars = getMcpEditableVariables(item);
      var templateArgs = (item.templateArgs && item.templateArgs.length > 0) ? item.templateArgs : [];
      for (var i = 0; i < vars.length; i++) {
        var v = vars[i];
        if (item.isInstalled && v.isSecret) {
          draft[v.name] = '';
        } else if (item.isInstalled && v.target === 'arg' && templateArgs.length > 0 && Array.isArray(item.args)) {
          var existingVal = '';
          for (var a = 0; a < templateArgs.length; a++) {
            if (templateArgs[a] === '${' + v.name + '}' && item.args[a]) {
              existingVal = String(item.args[a]);
              break;
            }
          }
          draft[v.name] = existingVal || v.defaultValue || '';
        } else {
          draft[v.name] = v.defaultValue || '';
        }
      }
      mcpFormDrafts[item.id] = draft;
    }
    return mcpFormDrafts[item.id];
  }

  function handleMcpInstallSubmit(item, spec, isReconfigure) {
    var jobKey = 'mcp:' + item.id;
    catalogueJobsInFlight[jobKey] = true;
    catalogueStatus = { type: 'info', message: (isReconfigure ? 'Updating ' : 'Installing ') + item.name + '...' };
    render();

    var bridgeRes = installMcpViaBridge(spec);
    if (!bridgeRes || !bridgeRes.ok) {
      delete catalogueJobsInFlight[jobKey];
      catalogueStatus = { type: 'err', message: (bridgeRes && bridgeRes.error) || ('Failed configuring ' + item.name) };
      render();
      return;
    }

    openMcpConfigId = '';
    delete mcpFormDrafts[item.id];

    refreshLiveMcpServers(spec.id).then(function (rpcRes) {
      delete catalogueJobsInFlight[jobKey];
      if (!rpcRes || !rpcRes.liveSynced) {
        catalogueChangesMade = true;
        catalogueStatus = {
          type: 'ok',
          message: item.name + ' saved to mcp_config.json. Tap Reload Core to connect.'
        };
      } else if (item.auth === 'oauth' && !item.hasAuthToken) {
        catalogueStatus = {
          type: 'ok',
          message: item.name + ' installed. Open Installed tab to complete OAuth sign-in.'
        };
      } else {
        catalogueStatus = {
          type: 'ok',
          message: item.name + (isReconfigure ? ' updated and refreshed.' : ' installed and synced live.')
        };
      }
      safeRender();
    }).catch(function (err) {
      delete catalogueJobsInFlight[jobKey];
      catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed refreshing ' + item.name) };
      safeRender();
    });
  }

  function renderMcpCard(item, store) {
    var key = 'mcp:' + item.id;
    var isBusy = Boolean(catalogueJobsInFlight[key]);
    var isInstalled = Boolean(item.isInstalled);
    var editableVars = getMcpEditableVariables(item);
    var hasConfigFields = editableVars.length > 0;
    var isFormOpen = openMcpConfigId === item.id;

    var card = document.createElement('div');
    card.className = 'agy-cat-card';
    card.setAttribute('data-agy-mcp-id', item.id);

    var top = document.createElement('div');
    top.className = 'agy-cat-card-top';

    var info = document.createElement('div');
    info.style.flex = '1 1 200px';
    info.style.minWidth = '0';

    var nameRow = document.createElement('div');
    nameRow.className = 'agy-cat-name-row';

    var nameEl = document.createElement('span');
    nameEl.className = 'agy-cat-name';
    nameEl.textContent = item.displayName || item.name;
    nameRow.appendChild(nameEl);

    if (item.category) {
      var catPill = document.createElement('span');
      catPill.className = 'agy-cat-pill';
      catPill.textContent = item.category;
      nameRow.appendChild(catPill);
    }

    var transportPill = document.createElement('span');
    transportPill.className = 'agy-cat-pill transport';
    transportPill.textContent = item.transport === 'remote' ? 'Remote' : (item.command === 'npx' ? 'Local npx' : 'Local');
    nameRow.appendChild(transportPill);

    if (!isInstalled && item.auth === 'oauth') {
      var oauthPill = document.createElement('span');
      oauthPill.className = 'agy-cat-pill';
      oauthPill.textContent = 'OAuth';
      nameRow.appendChild(oauthPill);
    } else if (!isInstalled && item.auth === 'vars') {
      var varPill = document.createElement('span');
      varPill.className = 'agy-cat-pill';
      varPill.textContent = 'Config';
      nameRow.appendChild(varPill);
    }

    if (item.viaPlugin) {
      var viaBtn = document.createElement('button');
      viaBtn.type = 'button';
      viaBtn.className = 'agy-cat-pill plugin-link';
      viaBtn.textContent = 'Via plugin: ' + item.viaPlugin;
      viaBtn.addEventListener('click', function () {
        if (store && typeof store.navigateToPlugin === 'function') {
          closeCatalogueModal();
          store.navigateToPlugin(item.viaPlugin);
        } else {
          activeTab = 'plugins';
          selectedFilterKey = 'all';
          setSearchQueryProgrammatically(item.viaPlugin);
          pendingResetBodyScroll = true;
          render();
        }
      });
      nameRow.appendChild(viaBtn);
    } else if (isInstalled) {
      var stPill = document.createElement('span');
      if (item.forceDisabled) {
        stPill.className = 'agy-cat-pill error';
        stPill.textContent = 'Blocked';
      } else if (item.disabled) {
        stPill.className = 'agy-cat-pill disabled';
        stPill.textContent = 'Disabled';
      } else if (item.needsAuth) {
        stPill.className = 'agy-cat-pill disabled';
        stPill.textContent = 'Needs sign-in';
      } else if (item.liveStatus === 'ready') {
        stPill.className = 'agy-cat-pill installed';
        stPill.textContent = item.toolCount > 0 ? ('Ready · ' + item.toolCount + ' tools') : 'Ready';
      } else if (item.liveStatus === 'pending') {
        stPill.className = 'agy-cat-pill disabled';
        stPill.textContent = 'Connecting...';
      } else if (item.liveStatus === 'error') {
        stPill.className = 'agy-cat-pill error';
        stPill.textContent = 'Error';
      } else {
        stPill.className = 'agy-cat-pill installed';
        stPill.textContent = 'Installed';
      }
      nameRow.appendChild(stPill);
    }

    info.appendChild(nameRow);

    var actions = document.createElement('div');
    actions.className = 'agy-cat-row';

    if (isInstalled && item.needsAuth) {
      var signInBtn = document.createElement('button');
      signInBtn.type = 'button';
      signInBtn.className = 'agy-cat-btn agy-cat-btn-primary';
      signInBtn.textContent = 'Sign in -> Installed';
      signInBtn.addEventListener('click', function () {
        if (store && typeof store.navigateToInstalled === 'function') {
          closeCatalogueModal();
          store.navigateToInstalled();
        } else {
          catalogueStatus = { type: 'info', message: 'Open Customizations -> Installed to sign in to ' + item.name + '.' };
          render();
        }
      });
      actions.appendChild(signInBtn);
    }

    if (isInstalled && item.isDiskConfigured) {
      if (!item.forceDisabled) {
        var toggleBtn = document.createElement('button');
        toggleBtn.type = 'button';
        toggleBtn.className = 'agy-cat-btn';
        toggleBtn.disabled = isBusy;
        toggleBtn.textContent = item.disabled ? 'Enable' : 'Disable';
        toggleBtn.addEventListener('click', function () {
          var nextEnabled = Boolean(item.disabled);
          catalogueJobsInFlight[key] = true;
          catalogueStatus = { type: 'info', message: (nextEnabled ? 'Enabling ' : 'Disabling ') + item.name + '...' };
          render();
          var bRes = toggleMcpViaBridge(item.id, nextEnabled);
          if (!bRes || !bRes.ok) {
            delete catalogueJobsInFlight[key];
            catalogueStatus = { type: 'err', message: (bRes && bRes.error) || ('Failed toggling ' + item.name) };
            render();
            return;
          }
          toggleLiveMcpServer(item.id, nextEnabled).then(function (rpcRes) {
            delete catalogueJobsInFlight[key];
            if (!rpcRes || !rpcRes.liveSynced) {
              catalogueChangesMade = true;
              catalogueStatus = { type: 'ok', message: item.name + (nextEnabled ? ' enabled' : ' disabled') + ' on disk. Tap Reload Core to apply.' };
            } else {
              catalogueStatus = { type: 'ok', message: item.name + (nextEnabled ? ' enabled.' : ' disabled.') };
            }
            safeRender();
          }).catch(function (err) {
            delete catalogueJobsInFlight[key];
            catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed toggling ' + item.name) };
            safeRender();
          });
        });
        actions.appendChild(toggleBtn);
      }

      if (hasConfigFields) {
        var cfgBtn = document.createElement('button');
        cfgBtn.type = 'button';
        cfgBtn.className = 'agy-cat-btn';
        cfgBtn.disabled = isBusy;
        cfgBtn.textContent = isFormOpen ? 'Close' : 'Configure';
        cfgBtn.addEventListener('click', function () {
          if (isFormOpen) {
            openMcpConfigId = '';
          } else {
            openMcpConfigId = item.id;
            initMcpDraft(item);
          }
          render();
        });
        actions.appendChild(cfgBtn);
      }

      var rmBtn = document.createElement('button');
      rmBtn.type = 'button';
      rmBtn.className = 'agy-cat-btn agy-cat-btn-danger';
      rmBtn.disabled = isBusy;
      rmBtn.textContent = 'Remove';
      rmBtn.addEventListener('click', function () {
        catalogueJobsInFlight[key] = true;
        catalogueStatus = { type: 'info', message: 'Removing ' + item.name + '...' };
        render();
        var bRes = uninstallMcpViaBridge(item.id);
        if (!bRes || !bRes.ok) {
          delete catalogueJobsInFlight[key];
          catalogueStatus = { type: 'err', message: (bRes && bRes.error) || ('Failed removing ' + item.name) };
          render();
          return;
        }
        if (openMcpConfigId === item.id) openMcpConfigId = '';
        delete mcpFormDrafts[item.id];
        refreshLiveMcpServers(item.id).then(function (rpcRes) {
          delete catalogueJobsInFlight[key];
          if (!rpcRes || !rpcRes.liveSynced) {
            catalogueChangesMade = true;
            catalogueStatus = { type: 'ok', message: 'Removed ' + item.name + ' from mcp_config.json. Tap Reload Core to apply.' };
          } else {
            catalogueStatus = { type: 'ok', message: 'Removed ' + item.name + '.' };
          }
          safeRender();
        }).catch(function (err) {
          delete catalogueJobsInFlight[key];
          catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed refreshing after removing ' + item.name) };
          safeRender();
        });
      });
      actions.appendChild(rmBtn);
    } else if (isInstalled && item.viaPlugin) {
      var activeVia = document.createElement('span');
      activeVia.className = 'agy-cat-pill installed';
      activeVia.textContent = 'Active via plugin';
      actions.appendChild(activeVia);
    } else if (!isInstalled) {
      if (hasConfigFields) {
        var openCfgBtn = document.createElement('button');
        openCfgBtn.type = 'button';
        openCfgBtn.className = 'agy-cat-btn ' + (isFormOpen ? '' : 'agy-cat-btn-primary');
        openCfgBtn.disabled = isBusy;
        openCfgBtn.textContent = isFormOpen ? 'Cancel' : 'Configure';
        openCfgBtn.addEventListener('click', function () {
          if (isFormOpen) {
            openMcpConfigId = '';
          } else {
            openMcpConfigId = item.id;
            initMcpDraft(item);
          }
          render();
        });
        actions.appendChild(openCfgBtn);
      } else {
        var instMcpBtn = document.createElement('button');
        instMcpBtn.type = 'button';
        instMcpBtn.className = 'agy-cat-btn agy-cat-btn-primary';
        instMcpBtn.disabled = isBusy;
        instMcpBtn.textContent = isBusy ? 'Installing...' : 'Install';
        instMcpBtn.addEventListener('click', function () {
          var spec = item.transport === 'remote'
            ? { id: item.id, transport: 'remote', serverUrl: item.serverUrl }
            : { id: item.id, transport: 'stdio', command: item.command || 'npx', args: (item.args || []).slice() };
          handleMcpInstallSubmit(item, spec, false);
        });
        actions.appendChild(instMcpBtn);
      }
    }

    top.appendChild(info);
    top.appendChild(actions);
    card.appendChild(top);

    if (item.description) {
      var desc = document.createElement('div');
      desc.className = 'agy-cat-desc';
      desc.textContent = item.description;
      card.appendChild(desc);
    }

    if (item.liveError && !item.disabled && !item.needsAuth) {
      var errEl = document.createElement('div');
      errEl.className = 'agy-cat-error-text';
      var errMsg = item.liveError.length > 220 ? (item.liveError.slice(0, 217) + '...') : item.liveError;
      errEl.textContent = 'Error: ' + errMsg;
      card.appendChild(errEl);
    }

    var metaText = '';
    if (item.transport === 'remote' && item.serverUrl) {
      metaText = scrubSensitiveUri(item.serverUrl);
    } else if (item.command) {
      var safeMetaArgs = redactMcpArgs(item.args, item.templateArgs, item.variables);
      metaText = item.command + (safeMetaArgs.length > 0 ? (' ' + safeMetaArgs.join(' ')) : '');
    }
    if (metaText) {
      var metaEl = document.createElement('div');
      metaEl.className = 'agy-cat-meta';
      metaEl.textContent = metaText;
      card.appendChild(metaEl);
    }

    if (isInstalled && ((item.envKeys && item.envKeys.length > 0) || (item.headerKeys && item.headerKeys.length > 0))) {
      var secMeta = document.createElement('div');
      secMeta.className = 'agy-cat-hint';
      var parts = [];
      if (item.envKeys && item.envKeys.length > 0) {
        parts.push('Env: ' + item.envKeys.join(', '));
      }
      if (item.headerKeys && item.headerKeys.length > 0) {
        parts.push('Headers: ' + item.headerKeys.join(', '));
      }
      secMeta.textContent = 'Configured ' + parts.join(' · ');
      card.appendChild(secMeta);
    }

    // Inline variable / secret configuration form
    if (isFormOpen && hasConfigFields) {
      var draft = initMcpDraft(item);
      var form = document.createElement('div');
      form.className = 'agy-cat-form';
      form.setAttribute('data-agy-mcp-config-form', item.id);

      var isReconfig = Boolean(item.isInstalled && item.isDiskConfigured);
      editableVars.forEach(function (v) {
        var field = document.createElement('div');
        field.className = 'agy-cat-field';

        var lbl = document.createElement('label');
        lbl.className = 'agy-cat-label';
        lbl.textContent = (v.label || v.name) + (v.required && !isReconfig ? ' *' : '');
        field.appendChild(lbl);

        var inp = document.createElement('input');
        inp.type = v.isSecret ? 'password' : 'text';
        inp.className = 'agy-cat-input';
        inp.autocomplete = 'off';
        inp.setAttribute('data-agy-mcp-var', v.name);
        inp.setAttribute('data-agy-focus-id', 'mcp-var:' + item.id + ':' + v.name);
        if (isReconfig && v.isSecret) {
          inp.placeholder = 'Configured — leave blank to keep';
        } else {
          inp.placeholder = v.placeholder || v.defaultValue || '';
        }
        inp.value = draft[v.name] || '';
        inp.addEventListener('input', function (ev) {
          draft[v.name] = ev.target.value || '';
        });
        field.appendChild(inp);

        if (isReconfig && v.isSecret) {
          var hint = document.createElement('div');
          hint.className = 'agy-cat-hint';
          hint.textContent = 'Configured — leave blank to keep existing secret.';
          field.appendChild(hint);
        }
        form.appendChild(field);
      });

      var formBtns = document.createElement('div');
      formBtns.className = 'agy-cat-row';

      var saveBtn = document.createElement('button');
      saveBtn.type = 'button';
      saveBtn.className = 'agy-cat-btn agy-cat-btn-primary';
      saveBtn.disabled = isBusy;
      saveBtn.textContent = isReconfig ? 'Save Changes' : 'Save & Install';
      saveBtn.addEventListener('click', function () {
        var built = buildMcpPayloadFromForm(item, draft);
        if (!built.ok) {
          catalogueStatus = { type: 'err', message: built.error || 'Missing required MCP fields.' };
          render();
          return;
        }
        handleMcpInstallSubmit(item, built.spec, isReconfig);
      });

      var cancelBtn = document.createElement('button');
      cancelBtn.type = 'button';
      cancelBtn.className = 'agy-cat-btn';
      cancelBtn.textContent = 'Cancel';
      cancelBtn.addEventListener('click', function () {
        openMcpConfigId = '';
        render();
      });

      formBtns.appendChild(saveBtn);
      formBtns.appendChild(cancelBtn);
      form.appendChild(formBtns);
      card.appendChild(form);
    }

    return card;
  }

  function renderCustomMcpForm() {
    var form = document.createElement('div');
    form.className = 'agy-cat-form';
    form.setAttribute('data-agy-custom-mcp-form', '1');

    var topRow = document.createElement('div');
    topRow.className = 'agy-cat-row';
    topRow.style.justifyContent = 'space-between';

    var formTitle = document.createElement('span');
    formTitle.className = 'agy-cat-label';
    formTitle.textContent = 'Add Custom MCP Server';

    var seg = document.createElement('div');
    seg.className = 'agy-cat-seg';

    var btnRemote = document.createElement('button');
    btnRemote.type = 'button';
    btnRemote.className = 'agy-cat-seg-btn' + (customMcpDraft.transport === 'remote' ? ' active' : '');
    btnRemote.textContent = 'Remote URL';
    btnRemote.addEventListener('click', function () {
      customMcpDraft.transport = 'remote';
      render();
    });

    var btnLocal = document.createElement('button');
    btnLocal.type = 'button';
    btnLocal.className = 'agy-cat-seg-btn' + (customMcpDraft.transport === 'stdio' ? ' active' : '');
    btnLocal.textContent = 'Local npx';
    btnLocal.addEventListener('click', function () {
      customMcpDraft.transport = 'stdio';
      render();
    });

    seg.appendChild(btnRemote);
    seg.appendChild(btnLocal);
    topRow.appendChild(formTitle);
    topRow.appendChild(seg);
    form.appendChild(topRow);

    if (customMcpDraft.transport === 'remote') {
      var urlField = document.createElement('div');
      urlField.className = 'agy-cat-field';
      var urlLbl = document.createElement('label');
      urlLbl.className = 'agy-cat-label';
      urlLbl.textContent = 'Server URL (HTTPS) *';
      var urlInp = document.createElement('input');
      urlInp.type = 'text';
      urlInp.className = 'agy-cat-input';
      urlInp.placeholder = 'https://mcp.example.com/mcp';
      urlInp.value = customMcpDraft.serverUrl;
      urlInp.setAttribute('data-agy-custom-mcp-url', '1');
      urlInp.setAttribute('data-agy-focus-id', 'custom-mcp:serverUrl');
      urlInp.addEventListener('input', function (e) { customMcpDraft.serverUrl = e.target.value || ''; });
      urlField.appendChild(urlLbl);
      urlField.appendChild(urlInp);
      form.appendChild(urlField);

      var idFieldR = document.createElement('div');
      idFieldR.className = 'agy-cat-field';
      var idLblR = document.createElement('label');
      idLblR.className = 'agy-cat-label';
      idLblR.textContent = 'Server ID (optional)';
      var idInpR = document.createElement('input');
      idInpR.type = 'text';
      idInpR.className = 'agy-cat-input';
      idInpR.placeholder = 'Auto from hostname (e.g. example)';
      idInpR.value = customMcpDraft.id;
      idInpR.setAttribute('data-agy-custom-mcp-id', '1');
      idInpR.setAttribute('data-agy-focus-id', 'custom-mcp:id');
      idInpR.addEventListener('input', function (e) { customMcpDraft.id = e.target.value || ''; });
      idFieldR.appendChild(idLblR);
      idFieldR.appendChild(idInpR);
      form.appendChild(idFieldR);

      var hdrRow = document.createElement('div');
      hdrRow.className = 'agy-cat-row';
      var hNameInp = document.createElement('input');
      hNameInp.type = 'text';
      hNameInp.className = 'agy-cat-input';
      hNameInp.placeholder = 'Optional Header (e.g. Authorization)';
      hNameInp.value = customMcpDraft.headerName;
      hNameInp.setAttribute('data-agy-focus-id', 'custom-mcp:headerName');
      hNameInp.addEventListener('input', function (e) { customMcpDraft.headerName = e.target.value || ''; });

      var hValInp = document.createElement('input');
      hValInp.type = 'password';
      hValInp.className = 'agy-cat-input';
      hValInp.autocomplete = 'off';
      hValInp.placeholder = 'Optional Header Value (secret)';
      hValInp.value = customMcpDraft.headerValue;
      hValInp.setAttribute('data-agy-focus-id', 'custom-mcp:headerValue');
      hValInp.addEventListener('input', function (e) { customMcpDraft.headerValue = e.target.value || ''; });

      hdrRow.appendChild(hNameInp);
      hdrRow.appendChild(hValInp);
      form.appendChild(hdrRow);
    } else {
      var pkgField = document.createElement('div');
      pkgField.className = 'agy-cat-field';
      var pkgLbl = document.createElement('label');
      pkgLbl.className = 'agy-cat-label';
      pkgLbl.textContent = 'npm Package (run via npx -y) *';
      var pkgInp = document.createElement('input');
      pkgInp.type = 'text';
      pkgInp.className = 'agy-cat-input';
      pkgInp.placeholder = '@scope/mcp-server or my-mcp@latest';
      pkgInp.value = customMcpDraft.npxPackage;
      pkgInp.setAttribute('data-agy-custom-mcp-pkg', '1');
      pkgInp.setAttribute('data-agy-focus-id', 'custom-mcp:npxPackage');
      pkgInp.addEventListener('input', function (e) { customMcpDraft.npxPackage = e.target.value || ''; });
      pkgField.appendChild(pkgLbl);
      pkgField.appendChild(pkgInp);
      form.appendChild(pkgField);

      var argsField = document.createElement('div');
      argsField.className = 'agy-cat-field';
      var argsLbl = document.createElement('label');
      argsLbl.className = 'agy-cat-label';
      argsLbl.textContent = 'Extra CLI Args (optional, space-separated)';
      var argsInp = document.createElement('input');
      argsInp.type = 'text';
      argsInp.className = 'agy-cat-input';
      argsInp.placeholder = 'Optional args (e.g. --mcp /path)';
      argsInp.value = customMcpDraft.npxArgs;
      argsInp.setAttribute('data-agy-focus-id', 'custom-mcp:npxArgs');
      argsInp.addEventListener('input', function (e) { customMcpDraft.npxArgs = e.target.value || ''; });
      argsField.appendChild(argsLbl);
      argsField.appendChild(argsInp);
      form.appendChild(argsField);

      var idFieldL = document.createElement('div');
      idFieldL.className = 'agy-cat-field';
      var idLblL = document.createElement('label');
      idLblL.className = 'agy-cat-label';
      idLblL.textContent = 'Server ID (optional)';
      var idInpL = document.createElement('input');
      idInpL.type = 'text';
      idInpL.className = 'agy-cat-input';
      idInpL.placeholder = 'Auto-derived from package name';
      idInpL.value = customMcpDraft.id;
      idInpL.setAttribute('data-agy-custom-mcp-id', '1');
      idInpL.setAttribute('data-agy-focus-id', 'custom-mcp:id');
      idInpL.addEventListener('input', function (e) { customMcpDraft.id = e.target.value || ''; });
      idFieldL.appendChild(idLblL);
      idFieldL.appendChild(idInpL);
      form.appendChild(idFieldL);

      var envRow = document.createElement('div');
      envRow.className = 'agy-cat-row';
      var eNameInp = document.createElement('input');
      eNameInp.type = 'text';
      eNameInp.className = 'agy-cat-input';
      eNameInp.placeholder = 'Optional Env Var (e.g. API_KEY)';
      eNameInp.value = customMcpDraft.envName;
      eNameInp.setAttribute('data-agy-focus-id', 'custom-mcp:envName');
      eNameInp.addEventListener('input', function (e) { customMcpDraft.envName = e.target.value || ''; });

      var eValInp = document.createElement('input');
      eValInp.type = 'password';
      eValInp.className = 'agy-cat-input';
      eValInp.autocomplete = 'off';
      eValInp.placeholder = 'Optional Env Value (secret)';
      eValInp.value = customMcpDraft.envValue;
      eValInp.setAttribute('data-agy-focus-id', 'custom-mcp:envValue');
      eValInp.addEventListener('input', function (e) { customMcpDraft.envValue = e.target.value || ''; });

      envRow.appendChild(eNameInp);
      envRow.appendChild(eValInp);
      form.appendChild(envRow);
    }

    var btnRow = document.createElement('div');
    btnRow.className = 'agy-cat-row';

    var addBtn = document.createElement('button');
    addBtn.type = 'button';
    addBtn.className = 'agy-cat-btn agy-cat-btn-primary';
    addBtn.textContent = 'Add MCP Server';
    addBtn.addEventListener('click', function () {
      var spec;
      var derivedId = customMcpDraft.id.trim();
      if (customMcpDraft.transport === 'remote') {
        var uCheck = validateCatalogueMcpUrl(customMcpDraft.serverUrl);
        if (!uCheck.ok) {
          catalogueStatus = { type: 'err', message: uCheck.error };
          render();
          return;
        }
        if (!derivedId) derivedId = deriveMcpIdFromSource('remote', uCheck.url);
        spec = { id: derivedId, transport: 'remote', serverUrl: uCheck.url };
        var hKey = customMcpDraft.headerName.trim();
        var hVal = customMcpDraft.headerValue;
        if (hKey) {
          spec.headers = {};
          spec.headers[hKey] = hVal;
        }
      } else {
        var pkgCheck = validateCustomNpxPackage(customMcpDraft.npxPackage);
        if (!pkgCheck.ok) {
          catalogueStatus = { type: 'err', message: pkgCheck.error };
          render();
          return;
        }
        if (!derivedId) derivedId = deriveMcpIdFromSource('stdio', pkgCheck.pkg);
        var args = ['-y', pkgCheck.pkg];
        var extraRaw = customMcpDraft.npxArgs.trim();
        if (extraRaw) {
          var parts = extraRaw.split(/\s+/).filter(Boolean);
          for (var p = 0; p < parts.length; p++) args.push(parts[p]);
        }
        spec = { id: derivedId, transport: 'stdio', command: 'npx', args: args };
        var eKey = customMcpDraft.envName.trim();
        var eVal = customMcpDraft.envValue;
        if (eKey) {
          spec.env = {};
          spec.env[eKey] = eVal;
        }
      }

      var fullCheck = validateCatalogueMcpConfig(spec);
      if (!fullCheck.ok) {
        catalogueStatus = { type: 'err', message: fullCheck.error };
        render();
        return;
      }

      var bRes = installMcpViaBridge(spec);
      if (!bRes || !bRes.ok) {
        catalogueStatus = { type: 'err', message: (bRes && bRes.error) || 'Failed adding custom MCP server.' };
        render();
        return;
      }

      showCustomMcpForm = false;
      customMcpDraft = {
        transport: customMcpDraft.transport,
        id: '',
        serverUrl: '',
        headerName: '',
        headerValue: '',
        npxPackage: '',
        npxArgs: '',
        envName: '',
        envValue: ''
      };
      catalogueStatus = { type: 'info', message: 'Connecting ' + spec.id + '...' };
      render();
      refreshLiveMcpServers(spec.id).then(function (rpcRes) {
        if (!rpcRes || !rpcRes.liveSynced) {
          catalogueChangesMade = true;
          catalogueStatus = { type: 'ok', message: spec.id + ' added to mcp_config.json. Tap Reload Core to connect.' };
        } else {
          catalogueStatus = { type: 'ok', message: 'Added custom MCP server ' + spec.id + '.' };
        }
        safeRender();
      }).catch(function (err) {
        catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed connecting ' + spec.id) };
        safeRender();
      });
    });

    var cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'agy-cat-btn';
    cancelBtn.textContent = 'Cancel';
    cancelBtn.addEventListener('click', function () {
      showCustomMcpForm = false;
      render();
    });

    btnRow.appendChild(addBtn);
    btnRow.appendChild(cancelBtn);
    form.appendChild(btnRow);
    return form;
  }

  function renderItemCard(item, store) {
    if (item.isMcp) {
      return renderMcpCard(item, store);
    }

    var key = (item.isPlugin ? 'plugin:' : 'skill:') + item.id;
    var isBusy = Boolean(catalogueJobsInFlight[key]);
    var isInstalled = Boolean(item.isInstalled);

    var card = document.createElement('div');
    card.className = 'agy-cat-card';

    var top = document.createElement('div');
    top.className = 'agy-cat-card-top';

    var info = document.createElement('div');
    info.style.flex = '1 1 200px';
    info.style.minWidth = '0';

    var nameRow = document.createElement('div');
    nameRow.className = 'agy-cat-name-row';
    var nameEl = document.createElement('span');
    nameEl.className = 'agy-cat-name';
    nameEl.textContent = item.displayName || item.name;
    nameRow.appendChild(nameEl);

    if (item.category) {
      var catPill = document.createElement('span');
      catPill.className = 'agy-cat-pill';
      catPill.textContent = item.category;
      nameRow.appendChild(catPill);
    }

    if (item.isPlugin) {
      if (isInstalled) {
        var instPill = document.createElement('span');
        instPill.className = 'agy-cat-pill ' + (item.disabled ? 'disabled' : 'installed');
        instPill.textContent = item.forceDisabled ? 'Blocked' : (item.disabled ? 'Disabled' : (item.isBuiltin ? 'Built In' : 'Installed'));
        nameRow.appendChild(instPill);
      }
    } else {
      if (item.viaPlugin) {
        var viaBtn = document.createElement('button');
        viaBtn.type = 'button';
        viaBtn.className = 'agy-cat-pill plugin-link';
        viaBtn.textContent = 'Via plugin: ' + item.viaPlugin;
        viaBtn.addEventListener('click', function () {
          if (store && item.viaPluginId && typeof store.navigateToPlugin === 'function') {
            closeCatalogueModal();
            store.navigateToPlugin(item.viaPluginId);
          } else {
            activeTab = 'plugins';
            selectedFilterKey = 'all';
            setSearchQueryProgrammatically(item.viaPluginId || item.viaPlugin);
            pendingResetBodyScroll = true;
            render();
          }
        });
        nameRow.appendChild(viaBtn);
      } else if (isInstalled) {
        var sPill = document.createElement('span');
        sPill.className = 'agy-cat-pill installed';
        sPill.textContent = item.isBuiltin ? 'Built In' : 'Installed';
        nameRow.appendChild(sPill);
      }
    }

    info.appendChild(nameRow);

    var actions = document.createElement('div');
    actions.className = 'agy-cat-row';

    if (item.isPlugin) {
      if (isInstalled && item.livePlugin && store && !item.forceDisabled && typeof store.togglePlugin === 'function') {
        var toggleBtn = document.createElement('button');
        toggleBtn.type = 'button';
        toggleBtn.className = 'agy-cat-btn';
        toggleBtn.disabled = isBusy;
        toggleBtn.textContent = item.disabled ? 'Enable' : 'Disable';
        toggleBtn.addEventListener('click', function () {
          Promise.resolve().then(function () {
            return store.togglePlugin(item.livePlugin, Boolean(item.disabled));
          }).then(function (res) {
            if (res && res.ok === false) {
              catalogueStatus = { type: 'err', message: res.error || ('Failed to toggle ' + (item.displayName || item.name)) };
            } else {
              catalogueStatus = { type: 'ok', message: (item.displayName || item.name) + (item.disabled ? ' enabled.' : ' disabled.') };
            }
            safeRender();
          }).catch(function (err) {
            catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed to toggle ' + (item.displayName || item.name)) };
            safeRender();
          });
        });
        actions.appendChild(toggleBtn);
      }

      if (isInstalled && item.livePlugin && store && typeof store.navigateToPlugin === 'function') {
        var openBtn = document.createElement('button');
        openBtn.type = 'button';
        openBtn.className = 'agy-cat-btn';
        openBtn.textContent = 'Open';
        openBtn.addEventListener('click', function () {
          closeCatalogueModal();
          store.navigateToPlugin(item.pluginId);
        });
        actions.appendChild(openBtn);
      }

      if (item.isInCatalogue) {
        var pInstBtn = document.createElement('button');
        pInstBtn.type = 'button';
        pInstBtn.className = 'agy-cat-btn ' + (isInstalled ? '' : 'agy-cat-btn-primary');
        pInstBtn.disabled = isBusy;
        pInstBtn.textContent = isBusy ? 'Installing...' : (isInstalled ? 'Reinstall' : 'Install');
        pInstBtn.addEventListener('click', function () {
          catalogueJobsInFlight[key] = true;
          catalogueStatus = { type: 'info', message: 'Starting installation of ' + item.name + '...' };
          var res = installCatalogueItemViaBridge(item);
          if (!res.ok) {
            delete catalogueJobsInFlight[key];
            catalogueStatus = { type: 'err', message: res.error || 'Failed to start installation' };
          }
          render();
        });
        actions.appendChild(pInstBtn);
      }

      if (isInstalled && !item.isBuiltin && !isBusy) {
        var pUninstBtn = document.createElement('button');
        pUninstBtn.type = 'button';
        pUninstBtn.className = 'agy-cat-btn agy-cat-btn-danger';
        pUninstBtn.textContent = 'Remove';
        pUninstBtn.addEventListener('click', function () {
          var removeViaStore = (item.livePlugin && store && typeof store.uninstallPlugin === 'function')
            ? Promise.resolve().then(function () {
                return store.uninstallPlugin(item.pluginId);
              }).catch(function (err) {
                return { ok: false, error: (err && err.message) || ('Failed to remove ' + item.name) };
              })
            : Promise.resolve({ ok: false });
          removeViaStore.then(function (sRes) {
            var diskRes = uninstallCatalogueItemViaBridge(item.id, true);
            if ((sRes && sRes.ok) || diskRes.ok) {
              catalogueChangesMade = true;
              catalogueStatus = { type: 'ok', message: 'Removed ' + (item.displayName || item.name) + '.' };
              syncCustomizationsStore();
            } else {
              catalogueStatus = { type: 'err', message: (sRes && sRes.error) || diskRes.error || ('Failed to remove ' + item.name) };
            }
            safeRender();
          }).catch(function (err) {
            catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed to remove ' + item.name) };
            safeRender();
          });
        });
        actions.appendChild(pUninstBtn);
      }
    } else {
      if (item.isInCatalogue && (!item.viaPlugin || item.isStandalone)) {
        var sInstBtn = document.createElement('button');
        sInstBtn.type = 'button';
        sInstBtn.className = 'agy-cat-btn ' + (isInstalled ? '' : 'agy-cat-btn-primary');
        sInstBtn.disabled = isBusy;
        sInstBtn.textContent = isBusy ? 'Installing...' : (item.isStandalone ? 'Reinstall' : 'Install');
        sInstBtn.addEventListener('click', function () {
          catalogueJobsInFlight[key] = true;
          catalogueStatus = { type: 'info', message: 'Starting installation of ' + item.name + '...' };
          var res = installCatalogueItemViaBridge(item);
          if (!res.ok) {
            delete catalogueJobsInFlight[key];
            catalogueStatus = { type: 'err', message: res.error || 'Failed to start installation' };
          }
          render();
        });
        actions.appendChild(sInstBtn);
      } else if (item.viaPlugin && !item.isStandalone) {
        var activePill = document.createElement('span');
        activePill.className = 'agy-cat-pill installed';
        activePill.textContent = 'Active via plugin';
        actions.appendChild(activePill);
      }

      if (item.isStandalone && !item.isBuiltin && !isBusy) {
        var sUninstBtn = document.createElement('button');
        sUninstBtn.type = 'button';
        sUninstBtn.className = 'agy-cat-btn agy-cat-btn-danger';
        sUninstBtn.textContent = 'Remove';
        sUninstBtn.addEventListener('click', function () {
          var removeViaStore = (item.liveSkillId && store && typeof store.uninstallSkill === 'function')
            ? Promise.resolve().then(function () {
                return store.uninstallSkill(item.liveSkillId);
              }).catch(function (err) {
                return { ok: false, error: (err && err.message) || ('Failed to remove ' + item.name) };
              })
            : Promise.resolve({ ok: false });
          removeViaStore.then(function (sRes) {
            var diskRes = uninstallCatalogueItemViaBridge(item.id, false);
            if ((sRes && sRes.ok) || diskRes.ok) {
              catalogueChangesMade = true;
              catalogueStatus = { type: 'ok', message: 'Removed ' + item.name + '.' };
              syncCustomizationsStore();
            } else {
              catalogueStatus = { type: 'err', message: (sRes && sRes.error) || diskRes.error || ('Failed to remove ' + item.name) };
            }
            safeRender();
          }).catch(function (err) {
            catalogueStatus = { type: 'err', message: (err && err.message) || ('Failed to remove ' + item.name) };
            safeRender();
          });
        });
        actions.appendChild(sUninstBtn);
      }
    }

    top.appendChild(info);
    top.appendChild(actions);
    card.appendChild(top);

    if (item.description) {
      var desc = document.createElement('div');
      desc.className = 'agy-cat-desc';
      desc.textContent = item.description;
      card.appendChild(desc);
    }

    if (item.isPlugin && item.providedSkills && item.providedSkills.length > 0) {
      var skMeta = document.createElement('div');
      skMeta.className = 'agy-cat-meta';
      var preview = item.providedSkills.slice(0, 6).join(', ');
      if (item.providedSkills.length > 6) {
        preview += ' +' + (item.providedSkills.length - 6) + ' more';
      }
      skMeta.textContent = 'Provides ' + item.providedSkills.length + ' skill(s): ' + preview;
      card.appendChild(skMeta);
    }

    if (item.repoUrl || item.subPath) {
      var meta = document.createElement('div');
      meta.className = 'agy-cat-meta';
      meta.textContent = item.repoUrl + (item.subPath ? ' (' + item.subPath + ')' : '');
      card.appendChild(meta);
    } else if (!item.isPlugin && item.isBuiltin) {
      var builtMeta = document.createElement('div');
      builtMeta.className = 'agy-cat-meta';
      builtMeta.textContent = 'Built-in Paragrav system skill';
      card.appendChild(builtMeta);
    }

    return card;
  }

  function buildFilterOptionEl(fcObj) {
    var isSelected = selectedFilterKey === fcObj.key;
    var opt = document.createElement('button');
    opt.type = 'button';
    opt.setAttribute('role', 'option');
    opt.setAttribute('data-agy-filter-key', fcObj.key);
    opt.setAttribute('aria-selected', isSelected ? 'true' : 'false');
    opt.className = 'agy-cat-filter-option' + (isSelected ? ' active' : '');

    var lbl = document.createElement('span');
    lbl.className = 'agy-cat-filter-option-label';
    lbl.textContent = fcObj.label;

    var right = document.createElement('span');
    right.className = 'agy-cat-filter-option-right';
    var cnt = document.createElement('span');
    cnt.className = 'agy-cat-filter-option-count';
    cnt.textContent = String(fcObj.count);
    right.appendChild(cnt);

    if (isSelected) {
      var chk = document.createElement('span');
      chk.className = 'agy-cat-filter-check';
      chk.appendChild(createCatalogueSvg(16, 16, '0 0 20 20', [
        { tag: 'path', attrs: { d: 'M4.5 10.5l3.5 3.5L15.5 6.5', stroke: 'currentColor', 'stroke-width': '2.2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' } }
      ]));
      right.appendChild(chk);
    }

    opt.appendChild(lbl);
    opt.appendChild(right);
    opt.addEventListener('click', function () {
      selectedFilterKey = fcObj.key;
      pendingResetBodyScroll = true;
      closeCatalogueFilterSheet({ restoreFocus: false });
      safeRender();
    });
    return opt;
  }

  function computeFilterSheetSignature() {
    var parts = [String(selectedFilterKey || 'all')];
    for (var i = 0; i < currentFilterChips.length; i++) {
      var c = currentFilterChips[i];
      parts.push(c.key + ':' + c.label + ':' + c.count);
    }
    return parts.join('|');
  }

  function renderFilterSheetOptions(listEl, force) {
    var nextSig = computeFilterSheetSignature();
    if (!force && listEl.__agyFilterSig === nextSig) {
      return;
    }
    var prevFilterScroll = listEl.scrollTop || 0;
    listEl.__agyFilterSig = nextSig;
    clearElementChildren(listEl);
    var allItem = null;
    var quickItems = [];
    var categoryItems = [];
    for (var i = 0; i < currentFilterChips.length; i++) {
      var fcObj = currentFilterChips[i];
      if (fcObj.kind === 'all') {
        allItem = fcObj;
      } else if (fcObj.kind === 'type' || fcObj.kind === 'status') {
        quickItems.push(fcObj);
      } else if (fcObj.kind === 'category') {
        categoryItems.push(fcObj);
      }
    }

    if (quickItems.length > 0) {
      var filterSec = document.createElement('div');
      filterSec.className = 'agy-cat-filter-section';
      filterSec.textContent = 'Filter';
      listEl.appendChild(filterSec);
      if (allItem) listEl.appendChild(buildFilterOptionEl(allItem));
      for (var q = 0; q < quickItems.length; q++) {
        listEl.appendChild(buildFilterOptionEl(quickItems[q]));
      }
      var divider = document.createElement('div');
      divider.className = 'agy-cat-filter-divider';
      listEl.appendChild(divider);
      var catSec = document.createElement('div');
      catSec.className = 'agy-cat-filter-section';
      catSec.textContent = 'Category';
      listEl.appendChild(catSec);
      for (var c1 = 0; c1 < categoryItems.length; c1++) {
        listEl.appendChild(buildFilterOptionEl(categoryItems[c1]));
      }
    } else {
      var catOnlySec = document.createElement('div');
      catOnlySec.className = 'agy-cat-filter-section';
      catOnlySec.textContent = 'Category';
      listEl.appendChild(catOnlySec);
      if (allItem) listEl.appendChild(buildFilterOptionEl(allItem));
      for (var c2 = 0; c2 < categoryItems.length; c2++) {
        listEl.appendChild(buildFilterOptionEl(categoryItems[c2]));
      }
    }
    if (prevFilterScroll > 0) {
      listEl.scrollTop = prevFilterScroll;
    }
  }

  function openCatalogueFilterSheet() {
    closeCatalogueFilterSheet({ restoreFocus: false });

    var blurredEditable = false;
    try {
      var ae = document.activeElement;
      if (ae && ae !== document.body && typeof ae.blur === 'function') {
        var tag = (ae.tagName || '').toLowerCase();
        if (tag === 'input' || tag === 'textarea' || tag === 'select') {
          ae.blur();
          blurredEditable = true;
        }
      }
    } catch (_) {}

    var filterSwipe = null;
    var isClosingFilter = false;
    var filterBackdrop = document.createElement('div');
    filterBackdrop.className = 'agy-cat-filter-backdrop';
    filterBackdrop.setAttribute('data-agy-cat-filter-backdrop', '1');
    filterBackdrop.addEventListener('click', function (ev) {
      if (ev.target === filterBackdrop && !isClosingFilter) {
        isClosingFilter = true;
        if (filterSwipe && typeof filterSwipe.dismissAnimated === 'function') {
          filterSwipe.dismissAnimated();
        } else {
          closeCatalogueFilterSheet({ restoreFocus: false });
        }
      }
    });

    var filterSheet = document.createElement('div');
    filterSheet.className = 'agy-cat-filter-sheet';
    filterSheet.setAttribute('data-agy-cat-filter-sheet', '1');
    filterSheet.setAttribute('role', 'dialog');
    filterSheet.setAttribute('aria-label', 'Category');
    filterSheet.tabIndex = -1;
    filterSheet.setAttribute('tabindex', '-1');

    var filterHeader = document.createElement('div');
    filterHeader.className = 'agy-cat-filter-header';
    var filterHandle = document.createElement('div');
    filterHandle.className = 'agy-sheet-handle';
    filterHandle.title = 'Swipe down to dismiss';
    var filterHandlePill = document.createElement('div');
    filterHandlePill.className = 'agy-sheet-handle-pill';
    filterHandle.appendChild(filterHandlePill);
    filterHeader.appendChild(filterHandle);
    filterSheet.appendChild(filterHeader);

    var filterList = document.createElement('div');
    filterList.className = 'agy-cat-filter-list';
    filterList.setAttribute('role', 'listbox');
    filterSheet.appendChild(filterList);

    filterBackdrop.appendChild(filterSheet);

    function finishFilterClose() {
      closeCatalogueFilterSheet({ restoreFocus: false });
    }

    function onKeyDown(ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && activeCatalogueFilterBackdrop === filterBackdrop) {
        ev.preventDefault();
        ev.stopPropagation();
        if (typeof ev.stopImmediatePropagation === 'function') {
          ev.stopImmediatePropagation();
        }
        if (!isClosingFilter) {
          isClosingFilter = true;
          closeCatalogueFilterSheet();
        }
      }
    }
    if (typeof document.addEventListener === 'function') {
      document.addEventListener('keydown', onKeyDown, true);
    }

    activeCatalogueFilterBackdrop = filterBackdrop;
    activeCatalogueFilterRender = function () {
      if (activeCatalogueFilterBackdrop === filterBackdrop) {
        renderFilterSheetOptions(filterList, false);
      }
    };
    activeCatalogueFilterCleanup = function () {
      if (typeof document.removeEventListener === 'function') {
        document.removeEventListener('keydown', onKeyDown, true);
      }
      if (filterSwipe) {
        try { filterSwipe.destroy(); } catch (_) {}
        filterSwipe = null;
      }
    };

    renderFilterSheetOptions(filterList, true);
    document.body.appendChild(filterBackdrop);
    if (typeof window.__agAttachSwipeDismiss === 'function') {
      filterSwipe = window.__agAttachSwipeDismiss(filterBackdrop, filterSheet, finishFilterClose, {
        scrollSelector: '.agy-cat-filter-list',
        headerSelector: '.agy-cat-filter-header',
        handleEl: filterHandle
      });
    }
    var fBtn = shell.querySelector('[data-agy-cat-filter-btn]');
    if (fBtn) fBtn.setAttribute('aria-expanded', 'true');
    if (!blurredEditable && typeof filterSheet.focus === 'function') {
      try { filterSheet.focus({ preventScroll: true }); } catch (_) {
        try { filterSheet.focus(); } catch (__) {}
      }
    }
  }

  // Persistent modal chrome & search bar: NEVER torn down across keystrokes or
  // background store/MCP refreshes so Android IME composition & focus stay rock-solid.
  var cachedStore = null;
  var cachedItems = [];
  var lastCardsRenderSig = '';
  var mountedCustomMcpTransport = '';

  function syncSearchClearForInput(inp) {
    try {
      if (inp && window.__agSearchClear && typeof window.__agSearchClear.syncInput === 'function') {
        window.__agSearchClear.syncInput(inp);
      }
    } catch (_) {}
  }

  function setSearchQueryProgrammatically(val) {
    searchQuery = String(val || '');
    if (searchInput && searchInput.value !== searchQuery) {
      searchInput.value = searchQuery;
    }
    syncSearchClearForInput(searchInput);
  }

  // Header (modal) or compact live sync subtitle (embedded Settings screen)
  var sub = document.createElement('div');
  if (isEmbedded) {
    sub.className = 'agy-cat-embedded-sub';
    shell.appendChild(sub);
  } else {
    var header = document.createElement('div');
    header.className = 'agy-cat-header';
    var titleWrap = document.createElement('div');
    titleWrap.style.minWidth = '0';
    titleWrap.style.flex = '1';
    var h2 = document.createElement('h2');
    h2.className = 'agy-cat-title';
    h2.textContent = 'Catalogue';
    sub.className = 'agy-cat-subtitle';
    titleWrap.appendChild(h2);
    titleWrap.appendChild(sub);
    header.appendChild(titleWrap);
    shell.appendChild(header);
  }

  // Body (persistent)
  var body = document.createElement('div');
  body.className = isEmbedded ? 'agy-cat-body agy-cat-body-embedded' : 'agy-cat-body';

  // Tabs (persistent 4 buttons: Installed, Plugins, Skills, MCP)
  var tabs = document.createElement('div');
  tabs.className = 'agy-cat-tabs';
  var tabIds = ['installed', 'plugins', 'skills', 'mcp'];
  var tabButtonsById = {};
  tabIds.forEach(function (tabId) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'agy-cat-tab';
    btn.setAttribute('data-agy-cat-tab', tabId);
    btn.addEventListener('click', function () {
      if (activeTab === tabId) return;
      closeCatalogueFilterSheet({ restoreFocus: false });
      activeTab = tabId;
      selectedFilterKey = 'all';
      openMcpConfigId = '';
      pendingResetBodyScroll = true;
      if (tabId === 'mcp' || tabId === 'installed') {
        fetchLiveMcpStates();
      }
      render(true);
    });
    tabButtonsById[tabId] = btn;
    tabs.appendChild(btn);
  });
  body.appendChild(tabs);

  // Status banner (persistent, toggled in place)
  var statusEl = document.createElement('div');
  statusEl.className = 'agy-cat-status info';
  statusEl.style.display = 'none';
  body.appendChild(statusEl);

  // Search bar + filter button row (persistent — input NEVER unmounts while modal is open)
  var searchRow = document.createElement('div');
  searchRow.className = 'agy-cat-search-row';
  var searchBox = document.createElement('div');
  searchBox.className = 'agy-cat-search-box';
  var searchIcon = document.createElement('span');
  searchIcon.className = 'agy-cat-search-icon';
  searchIcon.appendChild(createCatalogueSvg(15, 15, '0 0 24 24', [
    { tag: 'circle', attrs: { cx: '11', cy: '11', r: '7', stroke: 'currentColor', 'stroke-width': '2' } },
    { tag: 'path', attrs: { d: 'M20 20l-3.5-3.5', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' } }
  ]));
  var searchInput = document.createElement('input');
  searchInput.type = 'text';
  searchInput.className = 'agy-cat-input agy-cat-search-input';
  searchInput.value = searchQuery;
  searchInput.autocomplete = 'off';
  searchInput.spellcheck = false;
  searchInput.setAttribute('autocorrect', 'off');
  searchInput.setAttribute('autocapitalize', 'off');
  searchInput.setAttribute('enterkeyhint', 'search');
  searchInput.setAttribute('aria-label', 'Search catalogue');
  searchInput.setAttribute('data-agy-cat-search', '1');
  searchInput.setAttribute('data-agy-focus-id', 'search');
  searchInput.addEventListener('input', function (e) {
    var nextVal = (e && e.target && typeof e.target.value === 'string') ? e.target.value : '';
    if (nextVal === searchQuery) return;
    searchQuery = nextVal;
    renderCardsList(cachedItems, cachedStore, true);
  });
  searchInput.addEventListener('keydown', function (e) {
    if (!e) return;
    if ((e.key === 'Escape' || e.keyCode === 27) && !e.isComposing && searchQuery) {
      e.preventDefault();
      e.stopPropagation();
      if (typeof e.stopImmediatePropagation === 'function') {
        e.stopImmediatePropagation();
      }
      setSearchQueryProgrammatically('');
      renderCardsList(cachedItems, cachedStore, true);
    } else if ((e.key === 'Enter' || e.keyCode === 13) && !e.isComposing) {
      e.preventDefault();
    }
  });
  searchBox.appendChild(searchIcon);
  searchBox.appendChild(searchInput);

  var filterBtn = document.createElement('button');
  filterBtn.type = 'button';
  filterBtn.className = 'agy-cat-filter-btn';
  filterBtn.setAttribute('data-agy-cat-filter-btn', '1');
  filterBtn.setAttribute('data-agy-focus-id', 'cat-filter-btn');
  filterBtn.setAttribute('aria-label', 'Filter by category');
  filterBtn.setAttribute('aria-haspopup', 'dialog');
  filterBtn.setAttribute('aria-expanded', 'false');
  filterBtn.appendChild(createCatalogueSvg(18, 18, '0 0 24 24', [
    { tag: 'path', attrs: { d: 'M4 7h16', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round' } },
    { tag: 'path', attrs: { d: 'M7 12h10', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round' } },
    { tag: 'path', attrs: { d: 'M10 17h4', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round' } }
  ]));
  var filterDot = document.createElement('span');
  filterDot.className = 'agy-cat-filter-dot';
  filterDot.style.display = 'none';
  filterBtn.appendChild(filterDot);
  filterBtn.addEventListener('click', function () {
    openCatalogueFilterSheet();
  });

  searchRow.appendChild(searchBox);
  searchRow.appendChild(filterBtn);
  body.appendChild(searchRow);

  // Active filter pill row (persistent, toggled in place)
  var activeFilterRow = document.createElement('div');
  activeFilterRow.className = 'agy-cat-active-filter-row';
  activeFilterRow.style.display = 'none';
  var activePill = document.createElement('div');
  activePill.className = 'agy-cat-active-filter-pill';
  activePill.setAttribute('data-agy-cat-active-filter', '1');
  var activeLabelBtn = document.createElement('button');
  activeLabelBtn.type = 'button';
  activeLabelBtn.className = 'agy-cat-active-filter-label';
  activeLabelBtn.addEventListener('click', function () {
    openCatalogueFilterSheet();
  });
  var activeClearBtn = document.createElement('button');
  activeClearBtn.type = 'button';
  activeClearBtn.className = 'agy-cat-active-filter-clear';
  activeClearBtn.setAttribute('data-agy-cat-filter-clear', '1');
  activeClearBtn.setAttribute('aria-label', 'Clear filter');
  activeClearBtn.textContent = '×';
  activeClearBtn.addEventListener('click', function () {
    selectedFilterKey = 'all';
    pendingResetBodyScroll = true;
    safeRender();
  });
  activePill.appendChild(activeLabelBtn);
  activePill.appendChild(activeClearBtn);
  activeFilterRow.appendChild(activePill);
  body.appendChild(activeFilterRow);

  // Custom GitHub URL install row (persistent on plugins/skills tabs so typing never blurs)
  var customRow = document.createElement('div');
  customRow.className = 'agy-cat-row';
  customRow.style.flexWrap = 'nowrap';
  customRow.style.display = 'none';
  var urlInput = document.createElement('input');
  urlInput.type = 'text';
  urlInput.className = 'agy-cat-input';
  urlInput.placeholder = 'GitHub repo URL...';
  urlInput.value = customRepoUrl;
  urlInput.setAttribute('data-agy-focus-id', 'custom-url');
  urlInput.addEventListener('input', function (e) {
    customRepoUrl = (e && e.target && typeof e.target.value === 'string') ? e.target.value : '';
  });
  var urlBtn = document.createElement('button');
  urlBtn.type = 'button';
  urlBtn.className = 'agy-cat-btn agy-cat-btn-primary';
  urlBtn.textContent = 'Install URL';
  urlBtn.addEventListener('click', function () {
    var check = validateCatalogueRepoUrl(customRepoUrl, '');
    if (!check.ok) {
      catalogueStatus = { type: 'err', message: check.error || 'Invalid repository URL.' };
      render();
      return;
    }
    var detectedCat = detectCatalogueCategory({
      id: check.id,
      name: check.name,
      repoUrl: check.url,
      subPath: check.subPath
    });
    var res = installCatalogueItemViaBridge({
      id: check.id,
      name: check.name,
      description: 'Custom ' + (activeTab === 'plugins' ? 'plugin' : 'skill') + ' from ' + check.url,
      category: detectedCat,
      isPlugin: activeTab === 'plugins',
      repoUrl: check.url,
      subPath: check.subPath
    });
    if (!res.ok) {
      catalogueStatus = { type: 'err', message: res.error || 'Failed starting installation' };
      render();
    } else {
      customRepoUrl = '';
      urlInput.value = '';
      catalogueJobsInFlight[(activeTab === 'plugins' ? 'plugin:' : 'skill:') + check.id] = true;
      catalogueStatus = { type: 'info', message: 'Installing ' + check.name + '...' };
      render();
    }
  });
  customRow.appendChild(urlInput);
  customRow.appendChild(urlBtn);
  body.appendChild(customRow);

  // MCP controls & custom form slot (persistent on mcp tab)
  var mcpCtrlRow = document.createElement('div');
  mcpCtrlRow.className = 'agy-cat-row';
  mcpCtrlRow.style.justifyContent = 'space-between';
  mcpCtrlRow.style.display = 'none';

  var addCustomMcpBtn = document.createElement('button');
  addCustomMcpBtn.type = 'button';
  addCustomMcpBtn.className = 'agy-cat-btn agy-cat-btn-primary';
  addCustomMcpBtn.setAttribute('data-agy-toggle-custom-mcp', '1');
  addCustomMcpBtn.addEventListener('click', function () {
    showCustomMcpForm = !showCustomMcpForm;
    render();
  });

  var refreshMcpBtn = document.createElement('button');
  refreshMcpBtn.type = 'button';
  refreshMcpBtn.className = 'agy-cat-btn';
  refreshMcpBtn.textContent = 'Sync Live Status';
  refreshMcpBtn.addEventListener('click', function () {
    catalogueStatus = { type: 'info', message: 'Refreshing live MCP server states...' };
    render();
    fetchLiveMcpStates().then(function (r) {
      if (r && r.ok) {
        catalogueStatus = { type: 'ok', message: 'Synced ' + r.states.length + ' live MCP server state(s).' };
      } else {
        catalogueStatus = { type: 'info', message: 'Showing saved mcp_config.json entries (Core RPC unavailable).' };
      }
      safeRender();
    }).catch(function () {
      catalogueStatus = { type: 'info', message: 'Showing saved mcp_config.json entries (Core RPC unavailable).' };
      safeRender();
    });
  });

  mcpCtrlRow.appendChild(addCustomMcpBtn);
  mcpCtrlRow.appendChild(refreshMcpBtn);
  body.appendChild(mcpCtrlRow);

  var customMcpFormSlot = document.createElement('div');
  customMcpFormSlot.style.display = 'none';
  body.appendChild(customMcpFormSlot);

  // Cards list container (persistent; only its children update on search/data change)
  var list = document.createElement('div');
  list.className = 'agy-cat-list';
  body.appendChild(list);
  shell.appendChild(body);

  // Footer (persistent)
  var footer = document.createElement('div');
  footer.className = isEmbedded ? 'agy-cat-footer agy-cat-footer-embedded' : 'agy-cat-footer';
  var countHint = document.createElement('div');
  countHint.className = 'agy-cat-subtitle';
  var footerBtns = document.createElement('div');
  footerBtns.className = 'agy-cat-row';

  var openInstBtn = document.createElement('button');
  openInstBtn.type = 'button';
  openInstBtn.className = 'agy-cat-btn';
  openInstBtn.textContent = 'Open Installed Tab';
  openInstBtn.style.display = 'none';
  openInstBtn.addEventListener('click', function () {
    var stNow = getCustomizationsStore();
    closeCatalogueModal();
    if (stNow && typeof stNow.navigateToInstalled === 'function') {
      stNow.navigateToInstalled();
    }
  });
  footerBtns.appendChild(openInstBtn);

  var reloadBtn = document.createElement('button');
  reloadBtn.type = 'button';
  reloadBtn.className = 'agy-cat-btn agy-cat-btn-primary';
  reloadBtn.textContent = 'Reload Core';
  reloadBtn.style.display = 'none';
  reloadBtn.addEventListener('click', function () {
    if (restartCoreViaBridge()) {
      catalogueChangesMade = false;
      catalogueStatus = { type: 'ok', message: 'Core Engine restarting to index updated skills, plugins & MCP...' };
      render();
    }
  });
  footerBtns.appendChild(reloadBtn);

  footer.appendChild(countHint);
  footer.appendChild(footerBtns);
  shell.appendChild(footer);

  function computeCardsSignature(filtered, qLower, store) {
    var parts = [
      activeTab,
      selectedFilterKey,
      qLower,
      openMcpConfigId,
      (store && typeof store.togglePlugin === 'function') ? 'T1' : 'T0',
      (store && typeof store.navigateToPlugin === 'function') ? 'N1' : 'N0',
      String(filtered.length)
    ];
    for (var k in catalogueJobsInFlight) {
      if (Object.prototype.hasOwnProperty.call(catalogueJobsInFlight, k) && catalogueJobsInFlight[k]) {
        parts.push('job:' + k);
      }
    }
    for (var i = 0; i < filtered.length; i++) {
      var it = filtered[i];
      parts.push([
        it.id || it.name || '',
        it.isPlugin ? 'P' : (it.isMcp ? 'M' : 'S'),
        it.isInstalled ? '1' : '0',
        it.isBuiltin ? '1' : '0',
        it.disabled ? '1' : '0',
        it.forceDisabled ? '1' : '0',
        it.viaPlugin || '',
        it.liveStatus || '',
        it.liveError || '',
        it.needsAuth ? '1' : '0',
        it.hasAuthToken ? '1' : '0',
        it.isDiskConfigured ? '1' : '0'
      ].join(':'));
    }
    return parts.join('|');
  }

  function renderCardsList(items, store, forceRebuild) {
    var qLower = searchQuery.trim().toLowerCase();
    var filtered = items.filter(function (it) {
      if (!matchesCatalogueFilter(it, selectedFilterKey)) return false;
      if (qLower) {
        var safeSearchArgs = redactMcpArgs(it.args, it.templateArgs, it.variables);
        var hay = (
          (it.displayName || '') + ' ' +
          (it.name || '') + ' ' +
          (it.id || '') + ' ' +
          (it.category || '') + ' ' +
          (it.viaPlugin || '') + ' ' +
          (it.transport || '') + ' ' +
          scrubSensitiveUri(it.serverUrl || '') + ' ' +
          (it.command || '') + ' ' +
          (safeSearchArgs.length > 0 ? safeSearchArgs.join(' ') : '') + ' ' +
          (it.description || '')
        ).toLowerCase();
        if (hay.indexOf(qLower) === -1) return false;
      }
      return true;
    });

    var nextSig = computeCardsSignature(filtered, qLower, store);
    if (!forceRebuild && list.firstChild && nextSig === lastCardsRenderSig) {
      return;
    }

    // Preserve focus only if an input inside the cards list itself (e.g. inline MCP form) is focused.
    // Search bar & GitHub URL bar live outside `list`, so they are NEVER detached or blurred!
    var listFocusId = '';
    var listSelStart = null;
    var listSelEnd = null;
    try {
      var ae = document.activeElement;
      if (ae && list.contains && list.contains(ae) && typeof ae.getAttribute === 'function') {
        var fid = ae.getAttribute('data-agy-focus-id');
        if (fid && /^[a-zA-Z0-9_.:-]+$/.test(fid)) {
          listFocusId = fid;
          if (typeof ae.selectionStart === 'number') listSelStart = ae.selectionStart;
          if (typeof ae.selectionEnd === 'number') listSelEnd = ae.selectionEnd;
        }
      }
    } catch (_) {}

    lastCardsRenderSig = nextSig;
    clearElementChildren(list);

    if (filtered.length === 0) {
      var empty = document.createElement('div');
      empty.className = 'agy-cat-desc';
      empty.style.padding = '16px 0';
      empty.style.textAlign = 'center';
      empty.textContent = activeTab === 'installed'
        ? 'No installed plugins, skills, or MCP servers match your filter.'
        : (activeTab === 'mcp' ? 'No MCP servers match your filter.' : ('No ' + activeTab + ' match your search.'));
      list.appendChild(empty);
    } else if (activeTab === 'installed') {
      var instPlugins = filtered.filter(function (it) { return it.isPlugin; });
      var instSkills = filtered.filter(function (it) { return !it.isPlugin && !it.isMcp; });
      var instMcps = filtered.filter(function (it) { return it.isMcp; });
      if (instPlugins.length > 0) {
        var pHdr = document.createElement('div');
        pHdr.className = 'agy-cat-section-label';
        pHdr.textContent = 'Plugins (' + instPlugins.length + ')';
        list.appendChild(pHdr);
        instPlugins.forEach(function (it) { list.appendChild(renderItemCard(it, store)); });
      }
      if (instSkills.length > 0) {
        var sHdr = document.createElement('div');
        sHdr.className = 'agy-cat-section-label';
        sHdr.textContent = 'Skills (' + instSkills.length + ')';
        list.appendChild(sHdr);
        instSkills.forEach(function (it) { list.appendChild(renderItemCard(it, store)); });
      }
      if (instMcps.length > 0) {
        var mHdr = document.createElement('div');
        mHdr.className = 'agy-cat-section-label';
        mHdr.textContent = 'MCP Servers (' + instMcps.length + ')';
        list.appendChild(mHdr);
        instMcps.forEach(function (it) { list.appendChild(renderMcpCard(it, store)); });
      }
    } else {
      filtered.forEach(function (item) {
        list.appendChild(renderItemCard(item, store));
      });
    }

    if (listFocusId && !activeCatalogueFilterBackdrop) {
      try {
        var restoreEl = list.querySelector('[data-agy-focus-id="' + listFocusId + '"]');
        if (restoreEl && typeof restoreEl.focus === 'function') {
          try { restoreEl.focus({ preventScroll: true }); } catch (_) { restoreEl.focus(); }
          if (listSelStart !== null && typeof restoreEl.setSelectionRange === 'function') {
            restoreEl.setSelectionRange(listSelStart, listSelEnd !== null ? listSelEnd : listSelStart);
          }
        }
      } catch (_) {}
    }
  }

  function render(forceListRebuild) {
    if (!isModalSessionActive()) return;

    var store = getCustomizationsStore();
    var synced = buildSyncedCatalogueState();
    var items;
    if (activeTab === 'installed') {
      items = synced.installedPlugins.concat(synced.installedSkills, synced.installedMcps);
    } else if (activeTab === 'plugins') {
      items = synced.plugins;
    } else if (activeTab === 'skills') {
      items = synced.skills;
    } else {
      items = synced.mcps;
    }
    cachedStore = store;
    cachedItems = items;

    var filterChips = buildCatalogueFilterChips(activeTab, items);
    var hasSelectedChip = false;
    var activeFilterObj = null;
    for (var fc = 0; fc < filterChips.length; fc++) {
      if (filterChips[fc].key === selectedFilterKey) {
        hasSelectedChip = true;
        if (filterChips[fc].key !== 'all') {
          activeFilterObj = filterChips[fc];
        }
        break;
      }
    }
    if (!hasSelectedChip) {
      selectedFilterKey = 'all';
      activeFilterObj = null;
    }
    currentFilterChips = filterChips;

    // Header subtitle (in-place)
    sub.textContent = (synced.hasLiveStore || synced.hasLiveMcpStates)
      ? 'Synced with Customizations -> Installed (' + synced.counts.installedPlugins + ' plugins, ' + synced.counts.installedSkills + ' skills, ' + synced.counts.installedMcps + ' MCP)'
      : 'Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config';

    // Tabs (in-place)
    var tabLabels = {
      installed: 'Installed (' + synced.counts.totalInstalled + ')',
      plugins: 'Plugins (' + synced.plugins.length + ')',
      skills: 'Skills (' + synced.skills.length + ')',
      mcp: 'MCP (' + synced.mcps.length + ')'
    };
    for (var t = 0; t < tabIds.length; t++) {
      var tid = tabIds[t];
      var tBtn = tabButtonsById[tid];
      if (!tBtn) continue;
      var nextCls = 'agy-cat-tab' + (activeTab === tid ? ' active' : '');
      if (tBtn.className !== nextCls) tBtn.className = nextCls;
      if (tBtn.textContent !== tabLabels[tid]) tBtn.textContent = tabLabels[tid];
    }

    // Status banner (in-place)
    if (catalogueStatus.message) {
      statusEl.className = 'agy-cat-status ' + (catalogueStatus.type || 'info');
      statusEl.textContent = catalogueStatus.message;
      statusEl.style.display = '';
    } else {
      statusEl.style.display = 'none';
    }

    // Search input placeholder & non-intrusive value sync (never disturbs active typing/IME)
    var nextPlaceholder = activeTab === 'mcp'
      ? 'Search MCP servers...'
      : (activeTab === 'installed'
          ? 'Search installed...'
          : (activeTab === 'plugins' ? 'Search plugins...' : 'Search skills...'));
    if (searchInput.placeholder !== nextPlaceholder) {
      searchInput.placeholder = nextPlaceholder;
    }
    if (document.activeElement !== searchInput && searchInput.value !== searchQuery) {
      searchInput.value = searchQuery;
      syncSearchClearForInput(searchInput);
    }

    // Filter button state (in-place)
    filterBtn.className = 'agy-cat-filter-btn' + (activeFilterObj ? ' active' : '');
    filterBtn.setAttribute('aria-expanded', activeCatalogueFilterBackdrop ? 'true' : 'false');
    filterBtn.title = activeFilterObj ? activeFilterObj.label : 'Filter by category';
    filterDot.style.display = activeFilterObj ? '' : 'none';

    // Active filter pill (in-place)
    if (activeFilterObj) {
      var pillText = activeFilterObj.label + ' (' + activeFilterObj.count + ')';
      activeLabelBtn.textContent = pillText;
      activeLabelBtn.title = pillText;
      activeFilterRow.style.display = '';
    } else {
      activeFilterRow.style.display = 'none';
    }

    // Tab-specific controls (in-place)
    if (activeTab === 'plugins' || activeTab === 'skills') {
      customRow.style.display = '';
      if (document.activeElement !== urlInput && urlInput.value !== customRepoUrl) {
        urlInput.value = customRepoUrl;
      }
      mcpCtrlRow.style.display = 'none';
      customMcpFormSlot.style.display = 'none';
      if (customMcpFormSlot.firstChild) {
        clearElementChildren(customMcpFormSlot);
        mountedCustomMcpTransport = '';
      }
    } else if (activeTab === 'mcp') {
      customRow.style.display = 'none';
      mcpCtrlRow.style.display = '';
      addCustomMcpBtn.className = 'agy-cat-btn ' + (showCustomMcpForm ? '' : 'agy-cat-btn-primary');
      addCustomMcpBtn.textContent = showCustomMcpForm ? 'Hide Custom MCP Form' : '+ Custom MCP';
      if (showCustomMcpForm) {
        customMcpFormSlot.style.display = '';
        if (!customMcpFormSlot.firstChild || mountedCustomMcpTransport !== customMcpDraft.transport) {
          clearElementChildren(customMcpFormSlot);
          customMcpFormSlot.appendChild(renderCustomMcpForm());
          mountedCustomMcpTransport = customMcpDraft.transport;
        }
      } else {
        customMcpFormSlot.style.display = 'none';
        if (customMcpFormSlot.firstChild) {
          clearElementChildren(customMcpFormSlot);
          mountedCustomMcpTransport = '';
        }
      }
    } else {
      customRow.style.display = 'none';
      mcpCtrlRow.style.display = 'none';
      customMcpFormSlot.style.display = 'none';
      if (customMcpFormSlot.firstChild) {
        clearElementChildren(customMcpFormSlot);
        mountedCustomMcpTransport = '';
      }
    }

    // Cards list (rebuilt only when filtered cards/state actually change)
    renderCardsList(items, store, Boolean(forceListRebuild));

    if (pendingResetBodyScroll) {
      pendingResetBodyScroll = false;
      if (isEmbedded) {
        try {
          var scrollHost = (typeof shell.closest === 'function')
            ? (shell.closest('[data-testid="settings-main-scroller"]') || shell.closest('.overflow-y-auto'))
            : null;
          if (scrollHost && scrollHost.scrollTop > 0) {
            scrollHost.scrollTop = 0;
          }
        } catch (_) {}
      } else {
        body.scrollTop = 0;
      }
    }

    // Footer (in-place)
    countHint.textContent = 'Synced: ' + synced.counts.installedPlugins + ' plugin(s), ' + synced.counts.installedSkills + ' skill(s), ' + synced.counts.installedMcps + ' MCP';
    openInstBtn.style.display = (store && typeof store.navigateToInstalled === 'function') ? '' : 'none';
    reloadBtn.style.display = catalogueChangesMade ? '' : 'none';

    if (typeof activeCatalogueFilterRender === 'function') {
      activeCatalogueFilterRender();
    }
  }

  function setTabExternal(nextTab) {
    if (!isModalSessionActive()) return false;
    if (nextTab !== 'installed' && nextTab !== 'plugins' && nextTab !== 'skills' && nextTab !== 'mcp') {
      return false;
    }
    if (activeTab === nextTab) return true;
    closeCatalogueFilterSheet({ restoreFocus: false });
    activeTab = nextTab;
    selectedFilterKey = 'all';
    openMcpConfigId = '';
    pendingResetBodyScroll = true;
    if (nextTab === 'mcp' || nextTab === 'installed') {
      fetchLiveMcpStates();
    }
    render(true);
    return true;
  }

  if (isEmbedded) {
    activeCatalogueEmbeddedSetTab = setTabExternal;
  }

  activeCatalogueRender = render;
  if (isEmbedded) {
    embeddedContainer.appendChild(shell);
    render(true);
    return disposeSession;
  }

  render(true);
  document.body.appendChild(backdrop);
  if (typeof window.__agAttachSwipeDismiss === 'function') {
    swipeCtrl = window.__agAttachSwipeDismiss(backdrop, modal, closeCatalogueModal, {
      scrollSelector: '.agy-cat-body',
      headerSelector: '.agy-cat-header',
      handleEl: handle
    });
  }
}
