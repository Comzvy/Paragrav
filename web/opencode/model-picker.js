(function (global) {
  'use strict';

  var PREFS_KEY = 'paragrav.oc.modelPrefs.v1';

  function readPrefs() {
    try {
      var raw = localStorage.getItem(PREFS_KEY);
      if (!raw) return { hidden: {}, pinned: {} };
      var parsed = JSON.parse(raw);
      return {
        hidden: parsed && parsed.hidden && typeof parsed.hidden === 'object' ? parsed.hidden : {},
        pinned: parsed && parsed.pinned && typeof parsed.pinned === 'object' ? parsed.pinned : {},
      };
    } catch (_) {
      return { hidden: {}, pinned: {} };
    }
  }

  function writePrefs(prefs) {
    try { localStorage.setItem(PREFS_KEY, JSON.stringify(prefs)); } catch (_) {}
  }

  function modelKey(providerId, modelId) {
    return providerId + '::' + modelId;
  }

  function isFreeModel(provider, model) {
    var m = model || {};
    if (m.cost && typeof m.cost.input === 'number' && typeof m.cost.output === 'number') {
      if (m.cost.input === 0 && m.cost.output === 0) return true;
    }
    var name = String(m.name || '');
    var id = String(m.id || m.modelID || '');
    if (/\bfree\b/i.test(name) || /(?:^|[\s:/-])free(?:$|[\s:/-])/i.test(id)) return true;
    var pid = String((provider && provider.id) || '').toLowerCase();
    if (pid.indexOf('opencode') >= 0 && /\bfree\b/i.test(String((provider && provider.name) || ''))) {
      return true;
    }
    return false;
  }

  function normalizeModels(provider) {
    var raw = provider && provider.models;
    if (!raw) return [];
    if (Array.isArray(raw)) {
      return raw.map(function (m) {
        return typeof m === 'string' ? { id: m, name: m } : Object.assign({}, m, { id: m.id || m.modelID || '' });
      }).filter(function (m) { return !!m.id; });
    }
    if (typeof raw === 'object') {
      return Object.keys(raw).map(function (key) {
        var val = raw[key] && typeof raw[key] === 'object' ? raw[key] : {};
        return Object.assign({ id: key }, val);
      });
    }
    return [];
  }

  function createModelPicker(opts) {
    var state = opts.state;
    var client = opts.client;
    var toast = opts.toast || function () {};
    var escapeHtml = opts.escapeHtml || function (s) {
      return String(s == null ? '' : s)
        .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
    };

    var prefs = readPrefs();
    var backdrop = document.getElementById('oc-model-sheet-backdrop');
    var sheet = document.getElementById('oc-model-sheet');
    var searchInput = document.getElementById('oc-model-search');
    var listHost = document.getElementById('oc-model-list');
    var subView = document.getElementById('oc-model-subview');
    var mainView = document.getElementById('oc-model-mainview');
    var closeBtn = document.getElementById('oc-model-close');
    var agentWrap = document.getElementById('oc-model-agent-wrap');
    var variantWrap = document.getElementById('oc-model-variant-wrap');
    var collapsedProviders = {};
    var isOpen = false;
    var lastSheetOpenAt = 0;
    var lastPointerUpAt = 0;
    var activeSubview = '';

    if (!backdrop || !sheet || !searchInput || !listHost) {
      return {
        open: function () {},
        close: function () {},
        isOpen: function () { return false; },
        refresh: function () {},
      };
    }

    function isFreeProvider(providerData) {
      var pid = String((providerData.provider && providerData.provider.id) || '').toLowerCase();
      if (pid.indexOf('opencode') >= 0 && /free/i.test(String(providerData.provider.name || ''))) return true;
      return providerData.models.some(function (m) { return isFreeModel(providerData.provider, m); });
    }

    function buildProviderList() {
      var list = Array.isArray(state.providers) ? state.providers : [];
      var out = list.map(function (p) {
        var pid = p.id || p.providerID || '';
        var models = normalizeModels(p).filter(function (m) {
          return !prefs.hidden[modelKey(pid, m.id)];
        });
        return { provider: p, id: pid, models: models };
      }).filter(function (item) { return item.id && item.models.length > 0; });

      out.sort(function (a, b) {
        var aFree = isFreeProvider(a) ? 0 : 1;
        var bFree = isFreeProvider(b) ? 0 : 1;
        if (aFree !== bFree) return aFree - bFree;
        if (aFree === 0) {
          var aOC = /opencode/i.test(a.id + ' ' + (a.provider.name || '')) ? 0 : 1;
          var bOC = /opencode/i.test(b.id + ' ' + (b.provider.name || '')) ? 0 : 1;
          if (aOC !== bOC) return aOC - bOC;
        }
        return String(a.provider.name || a.id).localeCompare(String(b.provider.name || b.id));
      });
      return out;
    }

    function displayProviderName(item) {
      return (item.provider && item.provider.name) || item.id;
    }

    function renderVariants() {
      if (!variantWrap) return;
      variantWrap.innerHTML = '';
      var item = buildProviderList().find(function (x) { return x.id === state.selectedProvider; });
      var model = item && item.models.find(function (m) { return m.id === state.selectedModel; });
      var variants = model && model.variants && typeof model.variants === 'object' ? Object.keys(model.variants) : [];
      if (model && Array.isArray(model.variants)) {
        variants = model.variants.map(function (v) { return typeof v === 'string' ? v : (v && v.id); }).filter(Boolean);
      }
      if (variants.length === 0) {
        variantWrap.hidden = true;
        return;
      }
      variantWrap.hidden = false;
      var label = document.createElement('span');
      label.className = 'oc-mp-variant-label';
      label.textContent = 'Reasoning / Variant';
      variantWrap.appendChild(label);
      var row = document.createElement('div');
      row.className = 'oc-mp-variant-row';
      ['default'].concat(variants).forEach(function (v) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'oc-mp-chip' + ((state.selectedVariant || 'default') === v ? ' is-active' : '');
        btn.textContent = v;
        btn.addEventListener('click', function () {
          state.selectedVariant = v === 'default' ? '' : v;
          renderVariants();
        });
        row.appendChild(btn);
      });
      variantWrap.appendChild(row);
    }

    function renderAgents() {
      if (!agentWrap) return;
      agentWrap.innerHTML = '';
      var list = Array.isArray(state.agents) && state.agents.length
        ? state.agents
        : [{ name: 'build' }, { name: 'plan' }];
      var label = document.createElement('span');
      label.className = 'oc-mp-variant-label';
      label.textContent = 'Agent';
      agentWrap.appendChild(label);
      var row = document.createElement('div');
      row.className = 'oc-mp-variant-row';
      list.slice(0, 12).forEach(function (ag) {
        var name = typeof ag === 'string' ? ag : (ag.name || ag.id || 'build');
        if (!name) return;
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'oc-mp-chip' + (state.selectedAgent === name ? ' is-active' : '');
        btn.textContent = name;
        btn.addEventListener('click', function () {
          state.selectedAgent = name;
          renderAgents();
          if (typeof opts.onAgentChange === 'function') opts.onAgentChange(name);
        });
        row.appendChild(btn);
      });
      agentWrap.appendChild(row);
    }

    function selectModel(providerId, modelId) {
      state.selectedProvider = providerId;
      state.selectedModel = modelId;
      if (typeof opts.onSelect === 'function') opts.onSelect(providerId, modelId, state.selectedVariant || '');
      close();
    }

    function renderList() {
      if (!listHost) return;
      listHost.innerHTML = '';
      var q = (searchInput.value || '').trim().toLowerCase();
      var providers = buildProviderList();
      var rendered = 0;

      providers.forEach(function (item) {
        var filteredModels = item.models.filter(function (m) {
          if (!q) return true;
          var hay = [m.name || '', m.id, item.id, displayProviderName(item)].join(' ').toLowerCase();
          if (q === 'free') return isFreeModel(item.provider, m) || /free/i.test(item.provider.name || '');
          return hay.indexOf(q) >= 0;
        });
        filteredModels.sort(function (a, b) {
          var aPinned = prefs.pinned[modelKey(item.id, a.id)] ? 1 : 0;
          var bPinned = prefs.pinned[modelKey(item.id, b.id)] ? 1 : 0;
          if (aPinned !== bPinned) return bPinned - aPinned;
          var aFree = isFreeModel(item.provider, a) ? 0 : 1;
          var bFree = isFreeModel(item.provider, b) ? 0 : 1;
          if (aFree !== bFree) return aFree - bFree;
          return String(a.name || a.id).localeCompare(String(b.name || b.id));
        });
        if (filteredModels.length === 0) return;
        rendered++;

        var group = document.createElement('div');
        group.className = 'oc-mp-group';

        var head = document.createElement('button');
        head.type = 'button';
        head.className = 'oc-mp-group-head';
        var collapsed = !q && !!collapsedProviders[item.id];
        head.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
        var caret = document.createElement('span');
        caret.className = 'oc-mp-caret';
        caret.textContent = collapsed ? '▸' : '▾';
        var title = document.createElement('span');
        title.className = 'oc-mp-group-title';
        title.textContent = displayProviderName(item);
        var count = document.createElement('span');
        count.className = 'oc-mp-group-count';
        count.textContent = isFreeProvider(item) && !providerHasOrPrefix(item) ? 'OpenCode Free' : String(filteredModels.length);
        head.appendChild(caret);
        head.appendChild(title);
        head.appendChild(count);
        head.addEventListener('click', function () {
          collapsedProviders[item.id] = !collapsedProviders[item.id];
          renderList();
        });
        group.appendChild(head);

        if (!collapsed) {
          var ul = document.createElement('div');
          ul.className = 'oc-mp-items';
          filteredModels.forEach(function (m) {
            var key = modelKey(item.id, m.id);
            var active = state.selectedProvider === item.id && state.selectedModel === m.id;
            var row = document.createElement('button');
            row.type = 'button';
            row.className = 'oc-mp-item' + (active ? ' is-selected' : '');
            var label = document.createElement('span');
            label.className = 'oc-mp-item-label';
            label.textContent = m.name || m.id;
            row.appendChild(label);
            if (isFreeModel(item.provider, m)) {
              var badge = document.createElement('span');
              badge.className = 'oc-free-badge';
              badge.textContent = 'Free';
              row.appendChild(badge);
            }
            if (prefs.pinned[key]) {
              var pin = document.createElement('span');
              pin.className = 'oc-mp-pin';
              pin.textContent = '★';
              row.appendChild(pin);
            }
            if (active) {
              var chk = document.createElement('span');
              chk.className = 'oc-mp-check';
              chk.textContent = '✓';
              row.appendChild(chk);
            }
            row.addEventListener('click', function () { selectModel(item.id, m.id); });
            ul.appendChild(row);
          });
          group.appendChild(ul);
        }
        listHost.appendChild(group);
      });

      if (rendered === 0) {
        var empty = document.createElement('div');
        empty.className = 'oc-mp-empty';
        empty.textContent = q ? 'No models match "' + q + '".' : 'No providers discovered yet. Connect an integration or sync BYOK.';
        listHost.appendChild(empty);
      }
    }

    function providerHasOrPrefix(item) {
      return /opencode/i.test(item.id) && /free/i.test(String(item.provider.name || ''));
    }

    function openSubview(mode) {
      activeSubview = mode;
      mainView.hidden = true;
      subView.hidden = false;
      subView.innerHTML = '';
      var head = document.createElement('div');
      head.className = 'oc-mp-subhead';
      var back = document.createElement('button');
      back.type = 'button';
      back.className = 'oc-btn oc-btn-xs';
      back.textContent = '← Back';
      back.addEventListener('click', function () {
        activeSubview = '';
        subView.hidden = true;
        mainView.hidden = false;
        renderList();
      });
      var h = document.createElement('span');
      h.className = 'oc-mp-subtitle';
      h.textContent = mode === 'manage' ? 'Manage models' : 'Connect an integration';
      head.appendChild(back);
      head.appendChild(h);
      subView.appendChild(head);

      if (mode === 'manage') {
        renderManageView();
      } else {
        renderIntegrationView();
      }
    }

    function renderManageView() {
      var panel = document.createElement('div');
      panel.className = 'oc-mp-subbody';

      var syncRow = document.createElement('div');
      syncRow.className = 'oc-mp-manage-bar';
      var syncBtn = document.createElement('button');
      syncBtn.type = 'button';
      syncBtn.className = 'oc-btn oc-btn-xs oc-btn-primary';
      syncBtn.textContent = 'Sync BYOK & Local AI';
      syncBtn.addEventListener('click', function () {
        client.engineAction('syncConfig', {}).then(function (res) {
          toast(res && res.ok ? 'BYOK, Local AI & MCP synced' : 'Sync failed', !(res && res.ok));
          if (typeof opts.onRefresh === 'function') opts.onRefresh();
        });
      });
      syncRow.appendChild(syncBtn);
      panel.appendChild(syncRow);

      var providers = Array.isArray(state.providers) ? state.providers : [];
      providers.forEach(function (p) {
        var pid = p.id || p.providerID || '';
        var models = normalizeModels(p);
        if (!pid || models.length === 0) return;
        var g = document.createElement('div');
        g.className = 'oc-mp-manage-group';
        var title = document.createElement('div');
        title.className = 'oc-mp-manage-title';
        title.textContent = (p.name || pid) + ' (' + models.length + ')';
        g.appendChild(title);
        models.forEach(function (m) {
          var key = modelKey(pid, m.id);
          var row = document.createElement('div');
          row.className = 'oc-mp-manage-row';
          var nm = document.createElement('span');
          nm.className = 'oc-mp-manage-name';
          nm.textContent = m.name || m.id;
          row.appendChild(nm);

          var isHidden = !!prefs.hidden[key];
          var visBtn = document.createElement('button');
          visBtn.type = 'button';
          visBtn.className = 'oc-btn oc-btn-xs';
          visBtn.textContent = isHidden ? 'Show' : 'Hide';
          visBtn.addEventListener('click', function () {
            if (prefs.hidden[key]) delete prefs.hidden[key];
            else prefs.hidden[key] = true;
            writePrefs(prefs);
            renderManageView();
            if (typeof opts.onRefresh === 'function') opts.onRefresh();
          });
          row.appendChild(visBtn);

          var isPinned = !!prefs.pinned[key];
          var pinBtn = document.createElement('button');
          pinBtn.type = 'button';
          pinBtn.className = 'oc-btn oc-btn-xs';
          pinBtn.textContent = isPinned ? 'Unpin' : 'Pin';
          pinBtn.addEventListener('click', function () {
            if (prefs.pinned[key]) delete prefs.pinned[key];
            else prefs.pinned[key] = true;
            writePrefs(prefs);
            renderManageView();
          });
          row.appendChild(pinBtn);
          g.appendChild(row);
        });
        panel.appendChild(g);
      });
      subView.appendChild(panel);
    }

    function renderIntegrationView() {
      var panel = document.createElement('div');
      panel.className = 'oc-mp-subbody';

      client.getProviderAuthMethods().then(function (methods) {
        var allProviders = Array.isArray(state.providers) ? state.providers.slice() : [];
        if (methods && typeof methods === 'object') {
          Object.keys(methods).forEach(function (pid) {
            if (!allProviders.some(function (p) { return p.id === pid; })) {
              allProviders.push({ id: pid, name: pid, models: {} });
            }
          });
        }
        allProviders.sort(function (a, b) { return String(a.id).localeCompare(String(b.id)); });

        var form = document.createElement('div');
        form.className = 'oc-mp-auth-form';
        var sel = document.createElement('select');
        sel.className = 'oc-input';
        allProviders.forEach(function (p) {
          var o = document.createElement('option');
          o.value = p.id || p.providerID;
          o.textContent = (p.name || p.id) + ' (' + (p.id || p.providerID) + ')';
          sel.appendChild(o);
        });
        form.appendChild(sel);

        var keyInput = document.createElement('input');
        keyInput.type = 'password';
        keyInput.className = 'oc-input';
        keyInput.placeholder = 'API key (stored via OpenCode auth endpoint)';
        keyInput.autocomplete = 'off';
        form.appendChild(keyInput);

        var btnRow = document.createElement('div');
        btnRow.className = 'oc-perm-actions';

        var saveKeyBtn = document.createElement('button');
        saveKeyBtn.type = 'button';
        saveKeyBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
        saveKeyBtn.textContent = 'Save API Key';
        saveKeyBtn.addEventListener('click', function () {
          var pid = sel.value;
          var key = keyInput.value.trim();
          if (!pid || !key) { toast('Provider and API key required', true); return; }
          client.setAuth(pid, { type: 'api', key: key }).then(function () {
            keyInput.value = '';
            toast('Connected ' + pid);
            client.reloadLocation().catch(function () {});
            if (typeof opts.onRefresh === 'function') opts.onRefresh();
          }).catch(function (err) {
            toast('Auth failed: ' + (err.message || err), true);
          });
        });
        btnRow.appendChild(saveKeyBtn);

        var oauthBtn = document.createElement('button');
        oauthBtn.type = 'button';
        oauthBtn.className = 'oc-btn oc-btn-xs';
        oauthBtn.textContent = 'Start OAuth';
        oauthBtn.addEventListener('click', function () {
          var pid = sel.value;
          if (!pid) return;
          client.oauthAuthorize(pid, 'auto').then(function (res) {
            var url = res && (res.url || res.verification_uri || res.verificationUrl);
            if (url) {
              try { window.open(url, '_blank', 'noopener'); } catch (_) {}
              toast('Open the OAuth URL, then paste the code below');
            }
            var codeIn = document.createElement('input');
            codeIn.className = 'oc-input';
            codeIn.placeholder = 'Paste OAuth code';
            form.appendChild(codeIn);
            var finish = document.createElement('button');
            finish.type = 'button';
            finish.className = 'oc-btn oc-btn-primary oc-btn-xs';
            finish.textContent = 'Finish OAuth';
            finish.addEventListener('click', function () {
              client.oauthCallback(pid, 'auto', codeIn.value.trim()).then(function () {
                toast('OAuth connected');
                client.reloadLocation().catch(function () {});
                if (typeof opts.onRefresh === 'function') opts.onRefresh();
                openSubview('connect');
              }).catch(function (err) {
                toast('OAuth callback failed: ' + (err.message || err), true);
              });
            });
            form.appendChild(finish);
          }).catch(function (err) {
            toast('OAuth unavailable for ' + pid + ': ' + (err.message || err), true);
          });
        });
        btnRow.appendChild(oauthBtn);

        var delBtn = document.createElement('button');
        delBtn.type = 'button';
        delBtn.className = 'oc-btn oc-btn-xs oc-btn-danger';
        delBtn.textContent = 'Disconnect';
        delBtn.addEventListener('click', function () {
          var pid = sel.value;
          if (!pid) return;
          client.deleteAuth(pid).then(function () {
            toast('Disconnected ' + pid);
            client.reloadLocation().catch(function () {});
            if (typeof opts.onRefresh === 'function') opts.onRefresh();
          }).catch(function (err) {
            toast('Disconnect failed: ' + (err.message || err), true);
          });
        });
        btnRow.appendChild(delBtn);

        form.appendChild(btnRow);
        panel.appendChild(form);
      }).catch(function () {
        panel.textContent = 'Provider auth discovery unavailable.';
      });

      subView.appendChild(panel);
    }

    function open() {
      isOpen = true;
      lastSheetOpenAt = Date.now();
      backdrop.hidden = false;
      searchInput.value = '';
      activeSubview = '';
      mainView.hidden = false;
      subView.hidden = true;
      renderAgents();
      renderVariants();
      renderList();
      document.body.classList.add('oc-modal-open');
      setTimeout(function () { try { searchInput.focus(); } catch (_) {} }, 40);
    }

    function close() {
      if (!isOpen) return;
      isOpen = false;
      backdrop.hidden = true;
      document.body.classList.remove('oc-modal-open');
    }

    searchInput.addEventListener('input', renderList);
    closeBtn && closeBtn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      close();
    });
    backdrop.addEventListener('click', function (ev) {
      if (ev.target === backdrop && !activeSubview) close();
    });

    // Ghost-click shield for mobile WebView menu -> sheet transitions (no non-passive touch listeners).
    backdrop.addEventListener('pointerup', function () { lastPointerUpAt = Date.now(); });
    var manageBtn = document.getElementById('oc-mp-manage-btn');
    var connectBtn = document.getElementById('oc-mp-connect-btn');
    if (manageBtn) {
      manageBtn.addEventListener('click', function () { openSubview('manage'); });
    }
    if (connectBtn) {
      connectBtn.addEventListener('click', function () { openSubview('connect'); });
    }
    return {
      open: open,
      close: close,
      isOpen: function () { return isOpen; },
      isInSubview: function () { return !!activeSubview; },
      refresh: function () {
        if (isOpen) {
          renderAgents();
          renderVariants();
          if (activeSubview === 'manage') renderManageView();
          else if (activeSubview === 'connect') renderIntegrationView();
          else renderList();
        }
      },
      shouldIgnoreClick: function (now) {
        var t = now || Date.now();
        return (t - lastSheetOpenAt < 350 && t - lastPointerUpAt > 350) || (t - lastPointerUpAt < 50);
      },
    };
  }

  global.OCModelPicker = {
    create: createModelPicker,
    isFreeModel: isFreeModel,
  };
})(window);
