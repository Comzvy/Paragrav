(function () {
  'use strict';

  var client = window.OCClient;
  var md = window.OCMarkdown;

  var boot = (window.__PARAGRAV_OPENCODE_BOOT__ && typeof window.__PARAGRAV_OPENCODE_BOOT__ === 'object')
    ? window.__PARAGRAV_OPENCODE_BOOT__
    : {};

  var state = {
    sessions: [],
    activeSessionId: null,
    messages: [],
    providers: [],
    models: [],
    selectedProvider: '',
    selectedModel: '',
    selectedVariant: '',
    selectedAgent: '',
    agents: [],
    commands: [],
    sessionStatuses: {},
    questions: [],
    todos: [],
    todoCollapsed: false,
    childSessions: [],
    parentSessionId: '',
    streaming: false,
    pendingPermissions: [],
    mcp: {},
    config: null,
    fileSearchMode: 'files',
    diffItems: [],
    toolTab: 'files',
    sse: null,
    terminal: null,
    modelPicker: null,
    extras: null,
    workspace: null,
    rightPanelOpen: false,
    drawerOpen: window.innerWidth > 768,
    engineStatus: { activeEngine: 'opencode' },
    themeMode: boot.theme || 'system',
    ambientTheme: boot.ambientTheme || {},
    liteMotion: false,
  };

  function $(id) { return document.getElementById(id); }

  function toast(msg, isErr) {
    var host = $('oc-toast-host');
    var el = document.createElement('div');
    el.className = 'oc-toast' + (isErr ? ' oc-toast-err' : '');
    el.textContent = String(msg || '');
    host.appendChild(el);
    setTimeout(function () {
      try { host.removeChild(el); } catch (_) {}
    }, 3400);
  }

  // ---- Theme, Ambient Glass, Lite Motion (never echoes back to native bridge) ----
  function applyTheme(mode) {
    state.themeMode = mode || 'system';
    var resolved = state.themeMode;
    if (resolved === 'system') {
      resolved = (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) ? 'dark' : 'light';
    }
    var html = document.documentElement;
    var body = document.body;
    if (resolved === 'dark') {
      html.classList.add('dark'); html.classList.remove('light');
      body.classList.add('dark', 'theme-dark'); body.classList.remove('theme-light');
      html.setAttribute('data-theme', 'dark');
    } else {
      html.classList.remove('dark'); html.classList.add('light');
      body.classList.remove('dark', 'theme-dark'); body.classList.add('theme-light');
      html.setAttribute('data-theme', 'light');
    }
    body.setAttribute('data-agy-theme', resolved);

    var amb = state.ambientTheme || {};
    if (amb && amb.enabled) {
      html.setAttribute('data-agy-ambient', 'true');
      html.setAttribute('data-agy-ambient-mode', amb.mode === 'light' ? 'light' : 'dark');
      html.setAttribute('data-agy-ambient-breathe', amb.breathe ? 'true' : 'false');
      if (amb.color) html.style.setProperty('--agy-amb-color', amb.color);
    } else {
      html.removeAttribute('data-agy-ambient');
      html.removeAttribute('data-agy-ambient-mode');
      html.removeAttribute('data-agy-ambient-breathe');
    }
    syncAppearanceButtons();
  }

  function applyLiteMotion(enabled) {
    state.liteMotion = Boolean(enabled);
    if (state.liteMotion) {
      document.documentElement.setAttribute('data-agy-perf', 'lite');
    } else {
      document.documentElement.removeAttribute('data-agy-perf');
    }
    try { localStorage.setItem('paragrav.liteMotion', state.liteMotion ? 'true' : 'false'); } catch (_) {}
    var cb = $('oc-toggle-lite-motion');
    if (cb) cb.checked = state.liteMotion;
  }

  function readInitialLiteMotion() {
    try {
      var saved = localStorage.getItem('paragrav.liteMotion');
      if (saved === 'true' || saved === '1') return true;
      if (saved === 'false' || saved === '0') return false;
    } catch (_) {}
    return false;
  }

  function setAiWorking(working) {
    if (working) document.documentElement.setAttribute('data-agy-ai-working', 'true');
    else document.documentElement.removeAttribute('data-agy-ai-working');
  }

  function syncAppearanceButtons() {
    Array.prototype.forEach.call(document.querySelectorAll('[data-theme-pick]'), function (b) {
      b.classList.toggle('is-active', b.getAttribute('data-theme-pick') === state.themeMode);
    });
  }

  // ---- Drawers & Right Side Panel ----
  function setDrawerOpen(open) {
    state.drawerOpen = Boolean(open);
    var shell = $('oc-shell');
    if (window.innerWidth <= 768) {
      shell.classList.toggle('drawer-open', state.drawerOpen);
    } else {
      shell.classList.toggle('left-collapsed', !state.drawerOpen);
    }
  }

  function setRightPanel(open, tab) {
    state.rightPanelOpen = Boolean(open);
    $('oc-shell').classList.toggle('right-open', state.rightPanelOpen);
    if (tab) setToolTab(tab);
    if (state.rightPanelOpen) {
      if (state.toolTab === 'terminal' && state.terminal) state.terminal.ensureRunning();
      if (state.toolTab === 'diff') refreshDiff();
    }
  }

  function setToolTab(tab) {
    state.toolTab = tab;
    Array.prototype.forEach.call(document.querySelectorAll('[data-tool-tab]'), function (b) {
      b.classList.toggle('is-active', b.getAttribute('data-tool-tab') === tab);
    });
    Array.prototype.forEach.call(document.querySelectorAll('.oc-tool-pane'), function (p) {
      p.classList.toggle('is-active', p.id === 'oc-tool-' + tab);
    });
  }

  $('oc-btn-menu').addEventListener('click', function () {
    setDrawerOpen(!state.drawerOpen);
  });
  $('oc-btn-close-drawer').addEventListener('click', function () {
    setDrawerOpen(false);
  });
  $('oc-btn-side-panel').addEventListener('click', function () {
    setRightPanel(!state.rightPanelOpen);
  });
  $('oc-btn-close-panel').addEventListener('click', function () {
    setRightPanel(false);
  });

  Array.prototype.forEach.call(document.querySelectorAll('[data-tool-tab]'), function (btn) {
    btn.addEventListener('click', function () {
      setToolTab(btn.getAttribute('data-tool-tab'));
    });
  });

  // ---- Modals & Popovers ----
  function openModal(title, bodyNode) {
    $('oc-modal-title').textContent = title;
    var body = $('oc-modal-body');
    body.innerHTML = '';
    if (bodyNode) body.appendChild(bodyNode);
    $('oc-modal-backdrop').hidden = false;
  }
  function closeModal() { $('oc-modal-backdrop').hidden = true; }
  $('oc-modal-close').addEventListener('click', closeModal);
  $('oc-modal-backdrop').addEventListener('click', function (ev) {
    if (ev.target === $('oc-modal-backdrop')) closeModal();
  });

  function closePopovers() {
    $('oc-plus-popover').hidden = true;
    $('oc-model-popover').hidden = true;
  }

  $('oc-btn-plus').addEventListener('click', function (ev) {
    ev.stopPropagation();
    var pop = $('oc-plus-popover');
    var willShow = pop.hidden;
    closePopovers();
    if (willShow) {
      var rect = $('oc-btn-plus').getBoundingClientRect();
      pop.style.left = Math.max(12, rect.left) + 'px';
      pop.style.bottom = (window.innerHeight - rect.top + 8) + 'px';
      pop.style.top = 'auto';
      pop.hidden = false;
    }
  });

  $('oc-model-pill').addEventListener('click', function (ev) {
    ev.stopPropagation();
    closePopovers();
    if (state.modelPicker) state.modelPicker.open();
  });

  document.addEventListener('click', function (ev) {
    if (!ev.target.closest || (!ev.target.closest('.oc-popover') && !ev.target.closest('#oc-btn-plus') && !ev.target.closest('#oc-model-pill'))) {
      closePopovers();
    }
  });

  Array.prototype.forEach.call(document.querySelectorAll('[data-plus-action]'), function (btn) {
    btn.addEventListener('click', function () {
      var action = btn.getAttribute('data-plus-action');
      closePopovers();
      if (action === 'files') setRightPanel(true, 'files');
      else if (action === 'diff') setRightPanel(true, 'diff');
      else if (action === 'terminal') setRightPanel(true, 'terminal');
      else if (action === 'compact') compactSession();
      else if (action === 'sync') syncByokConfig();
      else if (action === 'settings') openSettings('engine');
      else if (action === 'attach') { if (state.extras) state.extras.triggerAttach(); }
      else if (action === 'workspaces') { if (state.workspace) state.workspace.openSwitcher(); }
      else if (action === 'undo') { if (state.extras) state.extras.undoLastTurn(); }
      else if (action === 'redo') { if (state.extras) state.extras.redoLastTurn(); }
      else if (action === 'fork') { if (state.extras) state.extras.forkActiveSession(); }
      else if (action === 'share') {
        if (state.activeSessionId) {
          client.shareSession(state.activeSessionId).then(function (res) {
            var url = res && (res.share && res.share.url ? res.share.url : res.url);
            if (url) { try { navigator.clipboard && navigator.clipboard.writeText(url); } catch (_) {} toast('Share link copied'); }
            else toast('Session shared');
          }).catch(function (err) { toast('Share failed: ' + (err.message || err), true); });
        } else toast('Select a conversation first', true);
      } else if (action === 'handoff') { if (state.extras) state.extras.openHandoffModal(); }
    });
  });

  // ---- Sessions ----
  function renderSessions() {
    var list = $('oc-session-list');
    var q = ($('oc-session-search').value || '').trim().toLowerCase();
    list.innerHTML = '';
    var filtered = state.sessions.filter(function (s) {
      if (!q) return true;
      return (s.title || s.id || '').toLowerCase().indexOf(q) >= 0;
    });
    if (filtered.length === 0) {
      var d = document.createElement('div');
      d.className = 'oc-hello-sub';
      d.style.padding = '16px 12px';
      d.textContent = 'No conversations yet.';
      list.appendChild(d);
      return;
    }
    filtered.forEach(function (s) {
      var row = document.createElement('button');
      row.className = 'oc-session-row' + (s.id === state.activeSessionId ? ' is-active' : '');
      var title = document.createElement('span');
      title.className = 'oc-session-title';
      title.textContent = s.title || 'New conversation';
      var meta = document.createElement('span');
      meta.className = 'oc-session-meta';
      var st = state.sessionStatuses && state.sessionStatuses[s.id];
      var stType = st && (st.type || (typeof st === 'string' ? st : ''));
      if (stType === 'busy' || stType === 'retry') {
        var sdot = document.createElement('span');
        sdot.className = 'oc-session-status-dot is-' + stType;
        sdot.title = stType;
        sdot.textContent = '● ';
        meta.appendChild(sdot);
      }
      var ts = (s.time && s.time.updated) || s.updated;
      var tsTxt = document.createElement('span');
      tsTxt.textContent = ts ? new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '';
      meta.appendChild(tsTxt);
      row.appendChild(title);
      row.appendChild(meta);
      row.addEventListener('click', function () {
        selectSession(s.id);
        if (window.innerWidth <= 768) setDrawerOpen(false);
      });
      row.addEventListener('dblclick', function (ev) {
        ev.stopPropagation();
        renameSession(s);
      });
      row.addEventListener('contextmenu', function (ev) {
        ev.preventDefault();
        renameSession(s);
      });
      list.appendChild(row);
    });
  }

  function loadSessions() {
    return client.listSessions().then(function (items) {
      state.sessions = items.slice().sort(function (a, b) {
        return ((b.time && b.time.updated) || b.updated || 0) - ((a.time && a.time.updated) || a.updated || 0);
      });
      renderSessions();
      if (!state.activeSessionId && state.sessions.length > 0) {
        selectSession(state.sessions[0].id);
      }
    }).catch(function (err) {
      toast('Failed to load sessions: ' + (err.message || err), true);
    });
  }

  $('oc-session-search').addEventListener('input', renderSessions);

  $('oc-btn-new-session').addEventListener('click', function () {
    createNewSession('New conversation').then(function (id) {
      state.activeSessionId = id;
      state.messages = [];
      renderMessages();
      if (window.innerWidth <= 768) setDrawerOpen(false);
      $('oc-prompt-input').focus();
    });
  });

  function createNewSession(title) {
    return client.createSession({ title: title || 'New conversation' }).then(function (created) {
      var id = (created && created.id) || ('s-' + Date.now());
      var rec = created && created.id ? created : { id: id, title: title || 'New conversation' };
      state.sessions.unshift(rec);
      state.activeSessionId = id;
      renderSessions();
      updateTopTitle();
      return id;
    });
  }

  function updateTopTitle() {
    var s = state.sessions.find(function (x) { return x.id === state.activeSessionId; });
    $('oc-session-title').textContent = s ? (s.title || 'New conversation') : 'New conversation';
  }

  function renameSession(s) {
    var box = document.createElement('div');
    box.style.display = 'flex';
    box.style.flexDirection = 'column';
    box.style.gap = '10px';
    var label = document.createElement('label');
    label.className = 'oc-card-desc';
    label.textContent = 'Conversation title';
    var input = document.createElement('input');
    input.className = 'oc-input';
    input.value = s.title || '';
    var row = document.createElement('div');
    row.className = 'oc-perm-actions';
    var save = document.createElement('button');
    save.className = 'oc-btn oc-btn-primary';
    save.textContent = 'Save';
    var del = document.createElement('button');
    del.className = 'oc-btn oc-btn-danger';
    del.textContent = 'Delete';
    row.appendChild(save);
    row.appendChild(del);
    box.appendChild(label);
    box.appendChild(input);
    box.appendChild(row);
    if (state.extras) {
      box.appendChild(state.extras.renderSessionActionsModal(s));
    }
    openModal('Conversation', box);
    save.addEventListener('click', function () {
      var val = input.value.trim() || s.title || 'Conversation';
      client.updateSession(s.id, { title: val }).then(function () {
        s.title = val;
        renderSessions();
        updateTopTitle();
        closeModal();
      }).catch(function (err) { toast(err.message || String(err), true); });
    });
    del.addEventListener('click', function () {
      client.deleteSession(s.id).then(function () {
        state.sessions = state.sessions.filter(function (x) { return x.id !== s.id; });
        if (state.activeSessionId === s.id) {
          state.activeSessionId = null;
          state.messages = [];
          renderMessages();
          if (state.sessions.length > 0) selectSession(state.sessions[0].id);
          else updateTopTitle();
        }
        renderSessions();
        closeModal();
      }).catch(function (err) { toast(err.message || String(err), true); });
    });
  }

  function selectSession(id) {
    state.activeSessionId = id;
    state.pendingPermissions = [];
    state.todos = [];
    state.childSessions = [];
    state.parentSessionId = '';
    renderSessions();
    updateTopTitle();
    if (state.extras) {
      state.extras.renderTodos();
      state.extras.renderChildBar();
    }
    client.getMessages(id).then(function (list) {
      state.messages = list || [];
      renderMessages();
      refreshDiff();
    }).catch(function (err) {
      toast('Failed to load messages: ' + (err.message || err), true);
    });
    client.getSessionTodos(id).then(function (todos) {
      if (state.activeSessionId !== id) return;
      state.todos = Array.isArray(todos) ? todos : [];
      if (state.extras) state.extras.renderTodos();
    }).catch(function () {});
    client.getSessionChildren(id).then(function (children) {
      if (state.activeSessionId !== id) return;
      state.childSessions = Array.isArray(children) ? children : [];
      if (state.extras) state.extras.renderChildBar();
    }).catch(function () {});
  }

  // ---- Messages Rendering (Paragrav bubble / flat prose parity) ----
  function enhanceCodeBlocks(container) {
    var blocks = container.querySelectorAll('.oc-code-block');
    Array.prototype.forEach.call(blocks, function (blk) {
      if (blk.getAttribute('data-enhanced') === '1') return;
      blk.setAttribute('data-enhanced', '1');
      var pre = blk.querySelector('pre');
      var codeText = pre ? pre.textContent : '';
      var head = document.createElement('div');
      head.className = 'oc-code-head';
      var lang = blk.getAttribute('data-lang') || 'code';
      var label = document.createElement('span');
      label.textContent = lang;
      var copy = document.createElement('button');
      copy.className = 'oc-code-copy';
      copy.textContent = 'Copy';
      copy.addEventListener('click', function () {
        try {
          if (navigator.clipboard) navigator.clipboard.writeText(codeText);
          copy.textContent = 'Copied';
          setTimeout(function () { copy.textContent = 'Copy'; }, 1400);
        } catch (_) {}
      });
      head.appendChild(label);
      head.appendChild(copy);
      blk.insertBefore(head, pre);
    });
  }

  function renderMarkdownHtml(text) {
    var wrap = document.createElement('div');
    wrap.innerHTML = md.render(text);
    var pres = wrap.querySelectorAll('pre');
    Array.prototype.forEach.call(pres, function (pre) {
      var code = pre.querySelector('code');
      var cls = code ? (code.className || '') : '';
      var lang = cls.replace(/^lang-/, '') || 'code';
      if (pre.parentElement && pre.parentElement.classList.contains('oc-code-block')) return;
      var origPre = pre.cloneNode(true);
      var box = document.createElement('div');
      box.className = 'oc-code-block';
      box.setAttribute('data-lang', lang);
      box.appendChild(origPre);
      pre.parentNode.replaceChild(box, pre);
    });
    return wrap;
  }

  function renderMessages() {
    var host = $('oc-messages');
    host.innerHTML = '';
    $('oc-chat-empty').hidden = state.messages.length > 0 || state.streaming;

    state.messages.forEach(function (msg) {
      var role = (msg.role || (msg.info && msg.info.role) || 'assistant').toLowerCase();
      if (role === 'user') {
        var bubble = document.createElement('div');
        bubble.className = 'oc-turn-user';
        var parts = msg.parts || (Array.isArray(msg.content) ? msg.content : null);
        var txt = '';
        if (parts && parts.length) {
          txt = parts.map(function (p) { return (p && (p.text || p.content)) || ''; }).join('\n');
        } else if (typeof msg.content === 'string') {
          txt = msg.content;
        } else if (typeof msg.text === 'string') {
          txt = msg.text;
        }
        bubble.textContent = txt;
        host.appendChild(bubble);
        return;
      }

      var turn = document.createElement('div');
      turn.className = 'oc-turn-assistant';
      var body = document.createElement('div');
      body.className = 'oc-msg-body';
      var parts = msg.parts || (Array.isArray(msg.content) ? msg.content : null);
      if (parts && parts.length) {
        parts.forEach(function (p) {
          if (!p) return;
          if (p.type === 'reasoning' || p.type === 'thinking') {
            var det = document.createElement('details');
            det.className = 'oc-thinking';
            var sum = document.createElement('summary');
            sum.textContent = 'Thinking';
            var inner = document.createElement('div');
            inner.textContent = p.text || p.content || '';
            det.appendChild(sum);
            det.appendChild(inner);
            body.appendChild(det);
          } else if (p.type === 'tool' || p.type === 'tool-invocation' || p.tool) {
            var tc = document.createElement('div');
            tc.className = 'oc-tool-card';
            var th = document.createElement('div');
            th.className = 'oc-tool-head';
            th.textContent = p.tool || p.name || 'tool';
            var badge = document.createElement('span');
            badge.className = 'oc-tool-badge';
            badge.textContent = (p.state && p.state.status) || p.status || 'done';
            th.appendChild(badge);
            tc.appendChild(th);
            var payload = p.state && (p.state.input || p.state.output) ? (p.state.input || p.state.output) : (p.input || p.args || '');
            if (payload) {
              var preInput = document.createElement('pre');
              preInput.className = 'oc-tool-pre';
              preInput.textContent = typeof payload === 'string' ? payload : JSON.stringify(payload, null, 2);
              tc.appendChild(preInput);
            }
            body.appendChild(tc);
          } else {
            var txt2 = p.text || p.content || '';
            if (txt2) body.appendChild(renderMarkdownHtml(txt2));
          }
        });
      } else {
        var plain = (typeof msg.content === 'string') ? msg.content : (typeof msg.text === 'string' ? msg.text : '');
        if (plain) body.appendChild(renderMarkdownHtml(plain));
      }
      enhanceCodeBlocks(body);
      turn.appendChild(body);
      host.appendChild(turn);
    });

    state.pendingPermissions.forEach(function (perm) {
      host.appendChild(buildPermissionCard(perm));
    });

    if (state.extras) {
      state.extras.renderTodos();
      state.extras.renderChildBar();
      state.extras.renderQuestions();
      state.extras.applyBidi(host);
    }

    var scroller = $('oc-chat-scroll');
    scroller.scrollTop = scroller.scrollHeight;
  }

  function buildPermissionCard(perm) {
    var card = document.createElement('div');
    card.className = 'oc-perm-card';
    var title = document.createElement('div');
    title.className = 'oc-perm-title';
    title.textContent = 'Permission required: ' + (perm.title || perm.permission || perm.type || 'tool');
    var detail = document.createElement('div');
    detail.className = 'oc-perm-detail';
    detail.textContent = typeof perm.pattern === 'string' ? perm.pattern : JSON.stringify(perm.pattern || perm.input || perm.metadata || {});
    var actions = document.createElement('div');
    actions.className = 'oc-perm-actions';

    function reply(response, remember) {
      client.replyPermission({
        sessionId: perm.sessionId || state.activeSessionId,
        permissionId: perm.permissionId || perm.id,
        requestId: perm.requestId || perm.id,
        response: response,
        remember: remember,
      }).then(function () {
        state.pendingPermissions = state.pendingPermissions.filter(function (x) { return x !== perm; });
        renderMessages();
      }).catch(function (err) {
        toast('Permission reply failed: ' + (err.message || err), true);
      });
    }

    [['Allow Once', 'allow', false, 'oc-btn-primary'],
     ['Always Allow', 'allow', true, ''],
     ['Deny', 'deny', false, 'oc-btn-danger']].forEach(function (spec) {
      var b = document.createElement('button');
      b.className = 'oc-btn oc-btn-xs ' + spec[3];
      b.textContent = spec[0];
      b.addEventListener('click', function () { reply(spec[1], spec[2]); });
      actions.appendChild(b);
    });
    card.appendChild(title);
    card.appendChild(detail);
    card.appendChild(actions);
    return card;
  }

  // ---- Providers / Models ----
  function populateSelectors() {
    var provSel = $('oc-provider-select');
    var modelSel = $('oc-model-select');
    provSel.innerHTML = '';
    modelSel.innerHTML = '';
    var provs = state.providers || [];
    if (provs.length === 0) {
      var o = document.createElement('option');
      o.value = ''; o.textContent = 'No providers reported';
      provSel.appendChild(o);
      var m = document.createElement('option');
      m.value = ''; m.textContent = 'Default model';
      modelSel.appendChild(m);
      updateModelPill();
      return;
    }
    provs.forEach(function (p) {
      var o = document.createElement('option');
      o.value = p.id;
      o.textContent = p.name || p.id;
      provSel.appendChild(o);
    });
    if (!state.selectedProvider || !provs.some(function (p) { return p.id === state.selectedProvider; })) {
      var pref = provs.find(function (p) { return p.id === 'paragrav-byok' || p.id === 'paragrav-local'; }) || provs[0];
      state.selectedProvider = pref ? pref.id : '';
    }
    provSel.value = state.selectedProvider;
    var curProv = provs.find(function (p) { return p.id === state.selectedProvider; });
    var models = curProv && curProv.models ? Object.keys(curProv.models) : [];
    state.models = models;
    if (!state.selectedModel || models.indexOf(state.selectedModel) < 0) {
      state.selectedModel = models[0] || '';
    }
    models.forEach(function (mid) {
      var o = document.createElement('option');
      o.value = mid;
      o.textContent = (curProv && curProv.models && curProv.models[mid] && curProv.models[mid].name) || mid;
      modelSel.appendChild(o);
    });
    modelSel.value = state.selectedModel;
    updateModelPill();
  }

  function updateModelPill() {
    var label = state.selectedModel
      ? (state.selectedProvider ? (state.selectedProvider + '/' + state.selectedModel) : state.selectedModel)
      : 'Select model';
    $('oc-model-pill-text').textContent = label;
  }

  $('oc-provider-select').addEventListener('change', function () {
    state.selectedProvider = $('oc-provider-select').value;
    state.selectedModel = '';
    populateSelectors();
  });
  $('oc-model-select').addEventListener('change', function () {
    state.selectedModel = $('oc-model-select').value;
    updateModelPill();
  });
  $('oc-agent-select').addEventListener('change', function () {
    state.selectedAgent = $('oc-agent-select').value;
  });

  function loadProviders() {
    return client.getProviders().then(function (data) {
      var list = (data && (data.all || data.providers || data.data)) || [];
      if (!Array.isArray(list) && list && typeof list === 'object') {
        list = Object.keys(list).map(function (k) { return Object.assign({ id: k }, list[k]); });
      }
      state.providers = Array.isArray(list) ? list : [];
      populateSelectors();
      if (state.modelPicker && state.modelPicker.refresh) state.modelPicker.refresh();
    }).catch(function () {
      state.providers = [];
      populateSelectors();
      if (state.modelPicker && state.modelPicker.refresh) state.modelPicker.refresh();
    });
  }

  // ---- Composer ----
  function autoResizeComposer() {
    var ta = $('oc-prompt-input');
    ta.style.height = 'auto';
    var next = Math.min(ta.scrollHeight, 180);
    ta.style.height = Math.max(24, next) + 'px';
    var pill = $('oc-composer');
    pill.classList.toggle('is-multiline', next > 36 || ta.value.indexOf('\n') >= 0);
  }

  $('oc-prompt-input').addEventListener('input', autoResizeComposer);

  function sendPrompt() {
    if (state.streaming) return;
    var input = $('oc-prompt-input');
    var text = input.value.trim();
    if (!text) return;

    // Built-in slash commands (never sent to LLM)
    if (text.charAt(0) === '/' && text.indexOf(' ') < 0) {
      var cmd = text.slice(1).toLowerCase();
      if (cmd === 'compact') { input.value = ''; autoResizeComposer(); compactSession(); return; }
      if (cmd === 'undo') { input.value = ''; autoResizeComposer(); if (state.extras) state.extras.undoLastTurn(); return; }
      if (cmd === 'redo') { input.value = ''; autoResizeComposer(); if (state.extras) state.extras.redoLastTurn(); return; }
      if (cmd === 'fork') { input.value = ''; autoResizeComposer(); if (state.extras) state.extras.forkActiveSession(); return; }
      if (cmd === 'share') {
        input.value = ''; autoResizeComposer();
        if (state.activeSessionId) {
          client.shareSession(state.activeSessionId).then(function (res) {
            var url = res && (res.share && res.share.url ? res.share.url : res.url);
            if (url) { try { navigator.clipboard && navigator.clipboard.writeText(url); } catch (_) {} toast('Share link copied'); }
            else toast('Session shared');
          }).catch(function (err) { toast('Share failed: ' + (err.message || err), true); });
        } else toast('Select a conversation first', true);
        return;
      }
      if (cmd === 'new') {
        input.value = ''; autoResizeComposer();
        createNewSession('New conversation').then(function (id) {
          state.activeSessionId = id; state.messages = []; renderMessages();
          if (window.innerWidth <= 768) setDrawerOpen(false);
          $('oc-prompt-input').focus();
        });
        return;
      }
      if (cmd === 'files') { input.value = ''; autoResizeComposer(); setRightPanel(true, 'files'); return; }
      if (cmd === 'diff') { input.value = ''; autoResizeComposer(); setRightPanel(true, 'diff'); return; }
      if (cmd === 'terminal') { input.value = ''; autoResizeComposer(); setRightPanel(true, 'terminal'); return; }
      if (cmd === 'handoff') { input.value = ''; autoResizeComposer(); if (state.extras) state.extras.openHandoffModal(); return; }
      if (cmd === 'settings') { input.value = ''; autoResizeComposer(); openSettings('engine'); return; }
    }

    var fileParts = (state.extras && typeof state.extras.consumeAttachments === 'function')
      ? state.extras.consumeAttachments()
      : [];
    var promptParts = [{ type: 'text', text: text }].concat(fileParts);

    var doSend = function (sid) {
      input.value = '';
      autoResizeComposer();
      state.streaming = true;
      setAiWorking(true);
      $('oc-btn-stop').hidden = false;
      $('oc-btn-send').disabled = true;

      state.messages.push({ role: 'user', parts: promptParts });
      state.messages.push({ role: 'assistant', parts: [{ type: 'text', text: '' }] });
      renderMessages();

      var payload = {
        parts: promptParts,
        model: state.selectedProvider && state.selectedModel
          ? { providerID: state.selectedProvider, modelID: state.selectedModel }
          : undefined,
        variant: state.selectedVariant || undefined,
        agent: state.selectedAgent || undefined,
      };
      client.promptAsync(sid, payload).catch(function (err) {
        state.streaming = false;
        setAiWorking(false);
        $('oc-btn-stop').hidden = true;
        $('oc-btn-send').disabled = false;
        toast('Prompt failed: ' + (err.message || err), true);
      });
    };

    if (!state.activeSessionId) {
      createNewSession(text.slice(0, 48)).then(doSend).catch(function (err) {
        toast('Create session failed: ' + (err.message || err), true);
      });
    } else {
      doSend(state.activeSessionId);
    }
  }

  $('oc-btn-send').addEventListener('click', sendPrompt);
  $('oc-prompt-input').addEventListener('keydown', function (ev) {
    if (ev.key === 'Enter' && !ev.shiftKey) {
      ev.preventDefault();
      sendPrompt();
    }
  });

  $('oc-btn-stop').addEventListener('click', function () {
    if (state.activeSessionId) client.abortSession(state.activeSessionId).catch(function () {});
    state.streaming = false;
    setAiWorking(false);
    $('oc-btn-stop').hidden = true;
    $('oc-btn-send').disabled = false;
  });

  function compactSession() {
    if (!state.activeSessionId) {
      toast('Select a conversation first', true);
      return;
    }
    client.compactSession(state.activeSessionId).then(function () {
      toast('Context compaction started');
    }).catch(function (err) {
      toast('Compact failed: ' + (err.message || err), true);
    });
  }

  // ---- SSE Events ----
  function handleServerEvent(ev) {
    if (!ev || typeof ev !== 'object') return;
    var type = ev.type || ev.event || '';
    if (type === 'session.updated' && ev.properties && ev.properties.info) {
      var info = ev.properties.info;
      var idx = state.sessions.findIndex(function (s) { return s.id === info.id; });
      if (idx >= 0) state.sessions[idx] = info;
      else state.sessions.unshift(info);
      renderSessions();
      if (info.id === state.activeSessionId) updateTopTitle();
      return;
    }
    if (type === 'session.deleted' && ev.properties && ev.properties.info) {
      var did = ev.properties.info.id;
      state.sessions = state.sessions.filter(function (s) { return s.id !== did; });
      renderSessions();
      return;
    }
    if (type === 'message.updated' || type === 'message.created') {
      var msgInfo = ev.properties && (ev.properties.info || ev.properties.message);
      if (msgInfo && (!state.activeSessionId || msgInfo.sessionID === state.activeSessionId || !msgInfo.sessionID)) {
        var mid = msgInfo.id;
        var existing = state.messages.findIndex(function (m) { return m.id === mid; });
        if (existing >= 0) state.messages[existing] = Object.assign({}, state.messages[existing], msgInfo, { parts: state.messages[existing].parts });
        else state.messages.push(msgInfo);
        renderMessages();
      }
      return;
    }
    if (type === 'message.part.updated' || type === 'message.part.delta' || type === 'message.part.removed') {
      var part = ev.properties && ev.properties.part;
      var sid = part && part.sessionID;
      if (state.activeSessionId && sid && sid !== state.activeSessionId) return;
      var mid2 = part && part.messageID;
      var target = state.messages.find(function (m) { return m.id === mid2; });
      if (!target && type !== 'message.part.removed') {
        target = { id: mid2 || ('m-' + Date.now()), role: 'assistant', parts: [] };
        state.messages.push(target);
      }
      if (target) {
        if (!Array.isArray(target.parts)) target.parts = [];
        if (type === 'message.part.removed') {
          target.parts = target.parts.filter(function (p) { return p.id !== (part && part.id); });
        } else {
          var pi = target.parts.findIndex(function (p) { return p.id === (part && part.id); });
          if (pi >= 0) {
            if (ev.properties.delta && part && typeof part.text === 'string') {
              target.parts[pi] = Object.assign({}, target.parts[pi], part, { text: (target.parts[pi].text || '') + ev.properties.delta });
            } else {
              target.parts[pi] = part;
            }
          } else if (part) {
            target.parts.push(part);
          }
        }
        renderMessages();
      }
      return;
    }
    if (type === 'session.idle' || (type === 'session.status' && ev.properties && ev.properties.status && ev.properties.status.type === 'idle')) {
      state.streaming = false;
      setAiWorking(false);
      $('oc-btn-stop').hidden = true;
      $('oc-btn-send').disabled = false;
      if (state.activeSessionId && state.messages.length > 0) {
        client.getMessages(state.activeSessionId).then(function (list) {
          if (list && list.length) { state.messages = list; renderMessages(); }
        }).catch(function () {});
      }
      return;
    }
    if (type === 'permission.updated' || type === 'permission.asked' || type === 'permission.created') {
      state.pendingPermissions.push(ev.properties || {});
      renderMessages();
      return;
    }
    if (type === 'permission.replied') {
      var rep = ev.properties || {};
      state.pendingPermissions = state.pendingPermissions.filter(function (p) {
        return (p.id !== rep.requestID && p.id !== rep.permissionID && p.permissionId !== rep.permissionID);
      });
      renderMessages();
      return;
    }
    if (type === 'question.asked' || type === 'question.created') {
      var qInfo = ev.properties && (ev.properties.info || ev.properties.question || ev.properties);
      if (qInfo && (qInfo.id || qInfo.requestID)) {
        var qid = qInfo.id || qInfo.requestID;
        if (!state.questions.some(function (x) { return (x.id || x.requestID) === qid; })) {
          state.questions.push(qInfo);
        }
        if (state.extras) state.extras.renderQuestions();
      }
      return;
    }
    if (type === 'question.replied' || type === 'question.rejected') {
      var qr = ev.properties || {};
      var rid = qr.requestID || qr.questionID || qr.id;
      state.questions = state.questions.filter(function (x) {
        var xid = x.id || x.requestID;
        return xid !== rid;
      });
      if (state.extras) state.extras.renderQuestions();
      return;
    }
    if (type === 'todo.updated') {
      var tp = ev.properties || {};
      if (!tp.sessionID || !state.activeSessionId || tp.sessionID === state.activeSessionId) {
        state.todos = Array.isArray(tp.todos) ? tp.todos : (Array.isArray(tp) ? tp : []);
        if (state.extras) state.extras.renderTodos();
      }
      return;
    }
    if (type === 'session.status') {
      var sp = ev.properties || {};
      var ssid = sp.sessionID || (sp.info && sp.info.id);
      if (ssid) {
        state.sessionStatuses[ssid] = sp.status || sp;
        renderSessions();
        if (ssid === state.activeSessionId) {
          var stype = state.sessionStatuses[ssid] && state.sessionStatuses[ssid].type;
          if (stype === 'busy' || stype === 'retry') {
            state.streaming = true;
            setAiWorking(true);
          } else if (stype === 'idle') {
            state.streaming = false;
            setAiWorking(false);
          }
        }
      }
      return;
    }
    if (type === 'session.error') {
      state.streaming = false;
      setAiWorking(false);
      $('oc-btn-stop').hidden = true;
      $('oc-btn-send').disabled = false;
      var errObj = ev.properties && (ev.properties.error || ev.properties);
      var errMsg = errObj && (errObj.message || errObj.name || errObj.data && errObj.data.message) || 'Session error';
      toast(String(errMsg), true);
      return;
    }
    if (type === 'file.watcher.updated') {
      if (state.workspace) state.workspace.refreshVcsMeta();
      return;
    }
  }

  var resumeTimer = null;
  function refreshAfterResume() {
    if (resumeTimer) clearTimeout(resumeTimer);
    resumeTimer = setTimeout(function () {
      resumeTimer = null;
      if (state.sse && typeof state.sse.reconnect === 'function') state.sse.reconnect();
      if (state.terminal && typeof state.terminal.reconnectAll === 'function') state.terminal.reconnectAll();
      if (state.activeSessionId) {
        client.getMessages(state.activeSessionId).then(function (list) {
          if (Array.isArray(list) && list.length) { state.messages = list; renderMessages(); }
        }).catch(function () {});
        client.getSessionTodos(state.activeSessionId).then(function (todos) {
          if (Array.isArray(todos)) { state.todos = todos; if (state.extras) state.extras.renderTodos(); }
        }).catch(function () {});
      }
      client.listQuestions().then(function (qs) {
        if (Array.isArray(qs)) { state.questions = qs; if (state.extras) state.extras.renderQuestions(); }
      }).catch(function () {});
      client.getSessionStatuses().then(function (map) {
        if (map && typeof map === 'object') { state.sessionStatuses = map; renderSessions(); }
      }).catch(function () {});
    }, 1000);
  }

  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) refreshAfterResume();
  });
  window.addEventListener('online', refreshAfterResume);

  function startEvents() {
    if (state.sse) state.sse.close();
    state.sse = client.subscribeEvents(handleServerEvent, function (live) {
      var dot = $('oc-sse-dot');
      dot.className = 'oc-sse-dot' + (live ? ' is-live' : ' is-err');
    });
  }

  // ---- Right Panel: Files / Diff / Terminal ----
  function loadFiles(query) {
    var host = $('oc-file-list');
    host.innerHTML = '';
    var p = state.fileSearchMode === 'text' && query
      ? client.findText(query)
      : client.findFiles(query || '');
    p.then(function (items) {
      if (!Array.isArray(items) || items.length === 0) {
        var d = document.createElement('div');
        d.className = 'oc-hello-sub';
        d.style.padding = '12px';
        d.textContent = 'No matching files.';
        host.appendChild(d);
        return;
      }
      items.slice(0, 200).forEach(function (entry) {
        var fpath = typeof entry === 'string' ? entry : (entry.path || entry.name || JSON.stringify(entry));
        var lineHint = entry && entry.line ? (':' + entry.line) : '';
        var b = document.createElement('button');
        b.className = 'oc-file-row';
        b.setAttribute('data-path', fpath);
        b.setAttribute('dir', 'ltr');
        b.textContent = fpath + lineHint;
        b.addEventListener('click', function () {
          openFilePreview(fpath, entry && entry.line);
        });
        host.appendChild(b);
      });
      if (state.workspace) state.workspace.applyFileBadges();
    }).catch(function (err) {
      toast('File search failed: ' + (err.message || err), true);
    });
  }

  $('oc-file-search').addEventListener('input', function () {
    loadFiles($('oc-file-search').value.trim());
  });
  $('oc-btn-search-files').addEventListener('click', function () {
    state.fileSearchMode = 'files';
    $('oc-btn-search-files').classList.add('is-active');
    $('oc-btn-search-text').classList.remove('is-active');
    loadFiles($('oc-file-search').value.trim());
  });
  $('oc-btn-search-text').addEventListener('click', function () {
    state.fileSearchMode = 'text';
    $('oc-btn-search-text').classList.add('is-active');
    $('oc-btn-search-files').classList.remove('is-active');
    loadFiles($('oc-file-search').value.trim());
  });
  $('oc-btn-file-back').addEventListener('click', function () {
    $('oc-file-preview-view').classList.add('oc-hidden');
    $('oc-files-browser-view').classList.remove('oc-hidden');
  });

  function openFilePreview(filePath, line) {
    $('oc-files-browser-view').classList.add('oc-hidden');
    $('oc-file-preview-view').classList.remove('oc-hidden');
    $('oc-file-path-label').textContent = filePath;
    client.readFile(filePath).then(function (data) {
      var text = '';
      if (typeof data === 'string') text = data;
      else if (data && typeof data === 'object') {
        if (Array.isArray(data.content)) text = data.content.map(function (l) { return (l && l.text) || ''; }).join('\n');
        else if (typeof data.content === 'string') text = data.content;
        else text = JSON.stringify(data, null, 2);
      }
      $('oc-file-content').textContent = text;
      $('oc-btn-copy-file').onclick = function () {
        try { navigator.clipboard && navigator.clipboard.writeText(text); toast('Copied file content'); } catch (_) {}
      };
      if (line) toast('Opened ' + filePath + ':' + line);
    }).catch(function (err) {
      $('oc-file-content').textContent = 'Failed to load file: ' + (err.message || err);
    });
  }

  function renderDiff() {
    var host = $('oc-diff-content');
    host.innerHTML = '';
    var sel = $('oc-diff-file-select').value;
    var item = state.diffItems.find(function (d) { return (d.file || d.path || d.filePath) === sel; }) || state.diffItems[0];
    if (!item) {
      host.textContent = 'No diff available for this conversation.';
      return;
    }
    var patch = item.patch || item.diff || item.after || '';
    if (typeof patch === 'string') {
      var frag = document.createDocumentFragment();
      patch.split('\n').forEach(function (ln) {
        var row = document.createElement('div');
        row.className = 'oc-diff-line';
        if (ln.indexOf('@@') === 0) row.classList.add('oc-diff-hunk');
        else if (ln.indexOf('+') === 0) row.classList.add('oc-diff-add');
        else if (ln.indexOf('-') === 0) row.classList.add('oc-diff-del');
        row.textContent = ln || ' ';
        frag.appendChild(row);
      });
      host.appendChild(frag);
    } else {
      host.textContent = JSON.stringify(item, null, 2);
    }
  }

  function refreshDiff() {
    var sid = state.activeSessionId;
    (sid ? client.getSessionDiff(sid) : Promise.resolve([])).then(function (diffs) {
      state.diffItems = Array.isArray(diffs) ? diffs : [];
      var sel = $('oc-diff-file-select');
      sel.innerHTML = '';
      state.diffItems.forEach(function (d) {
        var pth = d.file || d.path || d.filePath || 'file';
        var o = document.createElement('option');
        o.value = pth; o.textContent = pth;
        sel.appendChild(o);
      });
      renderDiff();
    });
  }

  $('oc-diff-file-select').addEventListener('change', renderDiff);
  $('oc-btn-refresh-diff').addEventListener('click', refreshDiff);

  // ---- Settings Overlay ----
  function openSettings(tab) {
    closePopovers();
    $('oc-settings-backdrop').hidden = false;
    loadConfig();
    loadMcp();
    renderProvidersTab();
    renderEngineTab();
    if (state.workspace) {
      state.workspace.enhanceMcpPane();
      state.workspace.renderSkillsSettings();
      state.workspace.renderPluginsSettings();
    }
    switchSettingsTab(tab || 'engine');
  }
  function closeSettings() { $('oc-settings-backdrop').hidden = true; }

  function switchSettingsTab(tab) {
    Array.prototype.forEach.call(document.querySelectorAll('[data-settings-tab]'), function (b) {
      b.classList.toggle('is-active', b.getAttribute('data-settings-tab') === tab);
    });
    Array.prototype.forEach.call(document.querySelectorAll('.oc-set-pane'), function (p) {
      p.classList.toggle('is-active', p.id === 'oc-set-' + tab);
    });
    if (state.workspace) {
      if (tab === 'mcp') state.workspace.enhanceMcpPane();
      else if (tab === 'skills') state.workspace.renderSkillsSettings();
      else if (tab === 'plugins') state.workspace.renderPluginsSettings();
    }
  }

  $('oc-btn-settings-fab').addEventListener('click', function () { openSettings('engine'); });
  $('oc-engine-pill').addEventListener('click', function () { openSettings('engine'); });
  $('oc-settings-close').addEventListener('click', closeSettings);
  $('oc-settings-backdrop').addEventListener('click', function (ev) {
    if (ev.target === $('oc-settings-backdrop')) closeSettings();
  });
  Array.prototype.forEach.call(document.querySelectorAll('[data-settings-tab]'), function (b) {
    b.addEventListener('click', function () { switchSettingsTab(b.getAttribute('data-settings-tab')); });
  });
  Array.prototype.forEach.call(document.querySelectorAll('[data-theme-pick]'), function (b) {
    b.addEventListener('click', function () { applyTheme(b.getAttribute('data-theme-pick')); });
  });
  $('oc-toggle-lite-motion').addEventListener('change', function () {
    applyLiteMotion($('oc-toggle-lite-motion').checked);
  });

  var aiSummaryTimer = null;
  function refreshAiSummaryCard() {
    if (aiSummaryTimer) {
      clearTimeout(aiSummaryTimer);
      aiSummaryTimer = null;
    }
    client.engineAction('aiSummary', {}).then(function (res) {
      if (!res || typeof res.summaryText !== 'string') return;
      var nodes = document.querySelectorAll('[data-oc-ai-summary="1"]');
      Array.prototype.forEach.call(nodes, function (n) {
        if (n.textContent !== res.summaryText) n.textContent = res.summaryText;
      });
    }).catch(function () {});
  }

  function resolveManagedAiSummaryFallback() {
    var list = Array.isArray(state.providers) ? state.providers : [];
    var byok = list.find(function (p) { return p && (p.id === 'paragrav-byok' || p.id === 'paragrav-local'); });
    if (byok) {
      var mc = byok.models ? Object.keys(byok.models).length : 0;
      return 'Active: ' + (byok.name || byok.id) + ' (' + mc + ' model(s))';
    }
    return 'Multi-profile BYOK & Local AI (' + list.length + ' provider(s))';
  }

  function openManagedAiModal() {
    if (boot.platform === 'android') {
      client.engineAction('openAiModelsSheet', {}).then(function () {
        setTimeout(refreshAiSummaryCard, 250);
      }).catch(function (err) {
        toast('Failed to open AI Models: ' + (err.message || err), true);
      });
      return;
    }
    if (typeof window.__agOpenAiModelsModal === 'function') {
      window.__agOpenAiModelsModal();
      return;
    }
    var script = document.querySelector('script[data-oc-ai-models-script="1"]');
    if (!script) {
      script = document.createElement('script');
      script.src = '/__paragrav_opencode/ai_models_menu.js';
      script.setAttribute('data-oc-ai-models-script', '1');
      script.addEventListener('load', function () {
        if (typeof window.__agOpenAiModelsModal === 'function') {
          window.__agOpenAiModelsModal();
        } else {
          toast('AI Models & API Keys UI unavailable', true);
        }
      });
      script.addEventListener('error', function () {
        toast('Failed to load AI Models & API Keys UI', true);
      });
      document.head.appendChild(script);
    } else {
      toast('AI Models & API Keys UI is loading…');
    }
  }

  window.__agRefreshOpenCodeAiCard = function () {
    refreshAiSummaryCard();
    client.engineAction('syncConfig', {}).then(function () {
      client.reloadLocation().catch(function () {});
      loadProviders();
    }).catch(function () {});
  };

  if (typeof window.addEventListener === 'function') {
    window.addEventListener('agy:ai-config-changed', function () {
      window.__agRefreshOpenCodeAiCard();
    });
  }

  function renderProvidersTab() {
    var pane = $('oc-set-providers');
    pane.innerHTML = '';

    var summaryCard = document.createElement('div');
    summaryCard.className = 'oc-ai-summary-card';
    var sTitle = document.createElement('div');
    sTitle.className = 'oc-ai-summary-title';
    sTitle.textContent = 'AI Models & API Keys';
    var sDesc = document.createElement('div');
    sDesc.className = 'oc-ai-summary-desc';
    sDesc.setAttribute('data-oc-ai-summary', '1');
    sDesc.textContent = resolveManagedAiSummaryFallback();
    var sBtn = document.createElement('button');
    sBtn.type = 'button';
    sBtn.className = 'oc-btn-pill-primary';
    sBtn.textContent = 'Manage Keys';
    sBtn.addEventListener('click', openManagedAiModal);
    summaryCard.appendChild(sTitle);
    summaryCard.appendChild(sDesc);
    summaryCard.appendChild(sBtn);
    pane.appendChild(summaryCard);
    refreshAiSummaryCard();

    var card = document.createElement('div');
    card.className = 'oc-card';
    card.innerHTML = '<div class="oc-card-title">Paragrav BYOK &amp; Local AI</div>'
      + '<div class="oc-card-desc">Automatically syncs enabled BYOK profiles and Local AI models into opencode.json using {env:PARAGRAV_GATEWAY_TOKEN}.</div>';
    var btn = document.createElement('button');
    btn.className = 'oc-btn oc-btn-primary';
    btn.textContent = 'Sync BYOK & Local AI';
    btn.addEventListener('click', syncByokConfig);
    card.appendChild(btn);
    pane.appendChild(card);

    var pCard = document.createElement('div');
    pCard.className = 'oc-card';
    pCard.innerHTML = '<div class="oc-card-title">Active Providers (' + state.providers.length + ')</div>';
    state.providers.slice(0, 12).forEach(function (p) {
      var row = document.createElement('div');
      row.className = 'oc-card-desc';
      var mcount = p.models ? Object.keys(p.models).length : 0;
      row.textContent = (p.name || p.id) + ' (' + p.id + ') · ' + mcount + ' model(s)';
      pCard.appendChild(row);
    });
    pane.appendChild(pCard);
  }

  function renderEngineTab() {
    var pane = $('oc-set-engine');
    pane.innerHTML = '';
    var active = state.engineStatus.activeEngine || 'opencode';
    var installed = state.engineStatus.installed !== false;

    var antCard = document.createElement('div');
    antCard.className = 'oc-card oc-engine-card' + (active !== 'opencode' ? ' is-active' : '');
    antCard.innerHTML = '<div class="oc-card-title">Antigravity Engine</div>'
      + '<div class="oc-card-desc">Google Antigravity patched language_server core.</div>';
    var antBtn = document.createElement('button');
    antBtn.className = 'oc-btn';
    antBtn.textContent = 'Switch to Antigravity';
    antBtn.addEventListener('click', function () { switchEngine('antigravity'); });
    antCard.appendChild(antBtn);
    pane.appendChild(antCard);

    var ocCard = document.createElement('div');
    ocCard.className = 'oc-card oc-engine-card' + (active === 'opencode' ? ' is-active' : '');
    ocCard.innerHTML = '<div class="oc-card-title">OpenCode Engine'
      + (state.engineStatus.version ? (' · v' + state.engineStatus.version) : '') + '</div>'
      + '<div class="oc-card-desc">Open-source coding agent runtime with LSP, MCP, PTY, and Paragrav seamless shell.</div>';
    var urlIn = document.createElement('input');
    urlIn.className = 'oc-input';
    urlIn.placeholder = 'Optional custom HTTPS .tar.gz / .zip URL (blank = GitHub Releases)';
    var shaIn = document.createElement('input');
    shaIn.className = 'oc-input';
    shaIn.placeholder = 'Optional expected SHA-256 hex';
    var row = document.createElement('div');
    row.className = 'oc-perm-actions';
    var dlBtn = document.createElement('button');
    dlBtn.className = 'oc-btn oc-btn-primary';
    dlBtn.textContent = 'Download OpenCode';
    dlBtn.addEventListener('click', function () { downloadOpenCode(urlIn.value.trim(), shaIn.value.trim()); });
    var impBtn = document.createElement('button');
    impBtn.className = 'oc-btn';
    impBtn.textContent = 'Import Binary';
    impBtn.addEventListener('click', importOpenCode);
    var swBtn = document.createElement('button');
    swBtn.className = 'oc-btn';
    swBtn.textContent = 'Reload OpenCode';
    swBtn.addEventListener('click', function () { switchEngine('opencode'); });
    row.appendChild(dlBtn);
    row.appendChild(impBtn);
    row.appendChild(swBtn);
    ocCard.appendChild(urlIn);
    ocCard.appendChild(shaIn);
    ocCard.appendChild(row);
    pane.appendChild(ocCard);
  }

  function loadMcp() {
    client.listMcp().then(function (data) {
      state.mcp = (data && typeof data === 'object') ? data : {};
      var pane = $('oc-set-mcp');
      pane.innerHTML = '';
      var head = document.createElement('div');
      head.className = 'oc-set-pane-head';
      var hspan = document.createElement('span');
      hspan.textContent = 'MCP Servers (' + Object.keys(state.mcp).length + ')';
      var addBtn = document.createElement('button');
      addBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      addBtn.textContent = '+ Add MCP';
      addBtn.addEventListener('click', openAddMcpModal);
      head.appendChild(hspan);
      head.appendChild(addBtn);
      pane.appendChild(head);

      var keys = Object.keys(state.mcp);
      if (keys.length === 0) {
        var empty = document.createElement('div');
        empty.className = 'oc-card-desc';
        empty.textContent = 'No MCP servers configured.';
        pane.appendChild(empty);
      }
      keys.forEach(function (name) {
        var info = state.mcp[name] || {};
        var card = document.createElement('div');
        card.className = 'oc-card';
        card.innerHTML = '<div class="oc-card-title">' + md.escapeHtml(name) + '</div>'
          + '<div class="oc-card-desc">Status: ' + md.escapeHtml(info.status || info.state || 'configured') + '</div>';
        var row = document.createElement('div');
        row.className = 'oc-perm-actions';
        [['Connect', function () { client.connectMcp(name).then(loadMcp); }],
         ['Disconnect', function () { client.disconnectMcp(name).then(loadMcp); }],
         ['Remove', function () { client.removeMcp(name).then(loadMcp); }]].forEach(function (pair) {
          var b = document.createElement('button');
          b.className = 'oc-btn oc-btn-xs';
          b.textContent = pair[0];
          b.addEventListener('click', pair[1]);
          row.appendChild(b);
        });
        card.appendChild(row);
        pane.appendChild(card);
      });
    }).catch(function () {});
  }

  function openAddMcpModal() {
    var box = document.createElement('div');
    box.style.display = 'flex';
    box.style.flexDirection = 'column';
    box.style.gap = '8px';
    box.innerHTML = ''
      + '<div class="oc-field"><label>MCP Name</label><input id="oc-mcp-name" class="oc-input" placeholder="filesystem" /></div>'
      + '<div class="oc-field"><label>Type</label><select id="oc-mcp-type" class="oc-input"><option value="local">local</option><option value="remote">remote</option></select></div>'
      + '<div class="oc-field"><label>Command or URL</label><input id="oc-mcp-cmd" class="oc-input" placeholder="npx -y @modelcontextprotocol/server-filesystem ." /></div>'
      + '<button id="oc-mcp-submit" class="oc-btn oc-btn-primary">Add MCP Server</button>';
    openModal('Add MCP Server', box);
    box.querySelector('#oc-mcp-submit').addEventListener('click', function () {
      var name = box.querySelector('#oc-mcp-name').value.trim();
      var type = box.querySelector('#oc-mcp-type').value;
      var val = box.querySelector('#oc-mcp-cmd').value.trim();
      if (!name || !val) { toast('Name and command/URL required', true); return; }
      var payload = { name: name, type: type };
      if (type === 'remote') payload.url = val;
      else payload.command = val.split(/\s+/);
      client.addMcp(payload).then(function () {
        closeModal();
        loadMcp();
      }).catch(function (err) {
        toast('Add MCP failed: ' + (err.message || err), true);
      });
    });
  }

  function loadConfig() {
    client.getConfig().then(function (cfg) {
      state.config = cfg || {};
      try { $('oc-config-json').value = JSON.stringify(state.config, null, 2); } catch (_) {}
    }).catch(function () {
      $('oc-config-json').value = '{}';
    });
  }

  $('oc-btn-save-json').addEventListener('click', function () {
    try {
      var parsed = JSON.parse($('oc-config-json').value || '{}');
      client.patchConfig(parsed).then(function () {
        toast('opencode.json saved');
        loadConfig();
      }).catch(function (err) {
        toast('Save failed: ' + (err.message || err), true);
      });
    } catch (e) {
      toast('Invalid JSON: ' + (e.message || e), true);
    }
  });

  function syncByokConfig() {
    client.engineAction('syncConfig', {}).then(function (res) {
      toast((res && res.ok) ? 'BYOK & Local AI synced' : ('Sync failed: ' + ((res && res.error) || 'unknown')), !(res && res.ok));
      loadConfig();
      loadProviders();
    }).catch(function (err) {
      toast('Sync failed: ' + (err.message || err), true);
    });
  }

  function switchEngine(engineId) {
    client.engineAction('switch', { engine: engineId }).then(function (res) {
      if (res && res.ok) {
        toast('Switching to ' + engineId + '…');
        if (boot && boot.platform === 'android') return;
        if (engineId === 'opencode') setTimeout(function () { location.reload(); }, 350);
        else setTimeout(function () { location.href = '/'; }, 350);
      } else {
        toast((res && res.error) || 'Engine switch failed', true);
      }
    }).catch(function (err) {
      toast('Engine switch failed: ' + (err.message || err), true);
    });
  }

  function downloadOpenCode(customUrl, sha) {
    client.engineAction('install', { url: customUrl || '', sha256: sha || '' }).then(function (res) {
      toast((res && res.ok) ? 'OpenCode download started' : ((res && res.error) || 'Download failed'), !(res && res.ok));
    }).catch(function (err) {
      toast('Download failed: ' + (err.message || err), true);
    });
  }

  function importOpenCode() {
    if (boot.platform === 'android' && window.Android && typeof window.Android.importOpenCodeBinary === 'function') {
      var ok = window.Android.importOpenCodeBinary(boot.bridgeToken || '');
      toast(ok ? 'Choose OpenCode binary file…' : 'Import request failed', !ok);
      return;
    }
    toast('On Windows Desktop, place opencode.exe in engines/opencode/', false);
  }

  // ---- Workspace Picker ----
  $('oc-workspace-pill').addEventListener('click', function () {
    if (state.workspace) {
      state.workspace.openSwitcher();
      return;
    }
    if (boot.platform === 'android' && window.Android && typeof window.Android.openDirectoryPicker === 'function') {
      window.__onDirectoryPicked = function (p) {
        window.__onDirectoryPicked = null;
        if (p) {
          $('oc-hello-sub').textContent = p;
          toast('Workspace selected: ' + p);
          loadFiles('');
          loadSessions();
        }
      };
      window.Android.openDirectoryPicker(boot.bridgeToken || '');
    } else {
      toast('Workspace: ' + (boot.workspaceRoot || 'Default'));
    }
  });

  // ---- Back Handling & Keyboard Shortcuts ----
  window.__agHandleBackPress = function () {
    if (state.extras && state.extras.isAutocompleteOpen && state.extras.isAutocompleteOpen()) {
      state.extras.hideAutocomplete();
      return true;
    }
    if (state.modelPicker && state.modelPicker.isOpen && state.modelPicker.isOpen()) {
      if (state.modelPicker.isInSubview && state.modelPicker.isInSubview()) {
        // Let the subview back button handle it or close sheet cleanly
      }
      state.modelPicker.close();
      return true;
    }
    if (!$('oc-settings-backdrop').hidden) { closeSettings(); return true; }
    if (!$('oc-modal-backdrop').hidden) { closeModal(); return true; }
    if (!$('oc-plus-popover').hidden || !$('oc-model-popover').hidden) { closePopovers(); return true; }
    if (state.rightPanelOpen) { setRightPanel(false); return true; }
    if (state.drawerOpen) { setDrawerOpen(false); return true; }
    return false;
  };

  window.__onOpenCodeEngineEvent = function (ev) {
    if (!ev) return;
    if (ev.message || ev.state) {
      toast((ev.message || ev.state) + (ev.percent ? (' (' + ev.percent + '%)') : ''), ev.state === 'error');
    }
  };

  document.addEventListener('keydown', function (ev) {
    var mod = ev.ctrlKey || ev.metaKey;
    if (mod && ev.key.toLowerCase() === 'k') {
      ev.preventDefault();
      setDrawerOpen(true);
      $('oc-session-search').focus();
    } else if (mod && ev.key.toLowerCase() === 'b') {
      ev.preventDefault();
      setDrawerOpen(!state.drawerOpen);
    } else if (mod && ev.key === '\\') {
      ev.preventDefault();
      setRightPanel(!state.rightPanelOpen);
    } else if (mod && ev.key.toLowerCase() === 'j') {
      ev.preventDefault();
      setRightPanel(true, 'terminal');
    } else if (mod && ev.key === ',') {
      ev.preventDefault();
      openSettings('engine');
    } else if (ev.key === 'Escape') {
      window.__agHandleBackPress();
    }
  });

  window.addEventListener('resize', function () {
    setDrawerOpen(state.drawerOpen);
  });

  // ---- Boot ----
  function bootApp() {
    applyLiteMotion(readInitialLiteMotion());
    applyTheme(boot.theme || 'system');
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches !== undefined) {
      try {
        window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', function () {
          if (state.themeMode === 'system') applyTheme('system');
        });
      } catch (_) {}
    }
    if (window.innerWidth <= 768) {
      $('oc-shell').classList.add('drawer-open', 'left-collapsed');
      state.drawerOpen = false;
    }
    if (boot.workspaceRoot) {
      $('oc-hello-sub').textContent = boot.workspaceRoot;
    }
    state.terminal = window.OCTerminal.createPanel($('oc-terminal-host'), {
      client: client,
      toast: toast,
    });

    // Initialize modular feature controllers
    var refreshAllData = function () {
      loadSessions();
      loadProviders();
      loadFiles('');
      loadMcp();
      loadConfig();
      if (state.workspace) state.workspace.refreshVcsMeta();
    };

    state.workspace = window.OCWorkspace.create({
      state: state,
      client: client,
      boot: boot,
      toast: toast,
      openModal: openModal,
      closeModal: closeModal,
      escapeHtml: md.escapeHtml,
      onWorkspaceChanged: function (newPath) {
        state.activeSessionId = null;
        state.messages = [];
        state.todos = [];
        state.childSessions = [];
        state.parentSessionId = '';
        refreshAllData();
      },
      onRefreshMcp: function () {
        loadMcp();
      },
    });
    client.setDirectory(state.workspace.currentWorkspace());

    state.extras = window.OCExtras.create({
      state: state,
      client: client,
      toast: toast,
      openModal: openModal,
      closeModal: closeModal,
      escapeHtml: md.escapeHtml,
      onSelectSession: function (sid) {
        selectSession(sid);
        if (window.innerWidth <= 768) setDrawerOpen(false);
      },
      onSessionCreated: function (created) {
        if (created && created.id) {
          state.sessions.unshift(created);
          state.activeSessionId = created.id;
          renderSessions();
          updateTopTitle();
          selectSession(created.id);
        }
      },
      onImportHandoff: function (markdown) {
        createNewSession('Imported context').then(function (sid) {
          state.activeSessionId = sid;
          state.messages = [];
          renderMessages();
          var ta = $('oc-prompt-input');
          if (ta) {
            ta.value = markdown;
            ta.dispatchEvent(new Event('input'));
          }
          toast('New session created with Antigravity context');
        });
      },
      refreshSession: function () {
        if (state.activeSessionId) selectSession(state.activeSessionId);
      },
    });

    state.modelPicker = window.OCModelPicker.create({
      state: state,
      client: client,
      toast: toast,
      escapeHtml: md.escapeHtml,
      onSelect: function (providerId, modelId, variant) {
        state.selectedProvider = providerId;
        state.selectedModel = modelId;
        state.selectedVariant = variant || '';
        populateSelectors();
        updateModelPill();
      },
      onAgentChange: function (agentName) {
        state.selectedAgent = agentName;
        var sel = $('oc-agent-select');
        if (sel) sel.value = agentName;
      },
      onRefresh: function () {
        loadProviders();
      },
    });

    startEvents();
    loadSessions();
    loadProviders();
    loadFiles('');
    loadMcp();
    loadConfig();
    if (state.workspace) state.workspace.refreshVcsMeta();

    client.getAgents().then(function (list) {
      state.agents = Array.isArray(list) ? list : [];
      if (state.modelPicker && state.modelPicker.refresh) state.modelPicker.refresh();
    }).catch(function () {});
    client.getCommands().then(function (list) {
      state.commands = Array.isArray(list) ? list : [];
    }).catch(function () {});
    client.getSessionStatuses().then(function (map) {
      if (map && typeof map === 'object') {
        state.sessionStatuses = map;
        renderSessions();
      }
    }).catch(function () {});
    client.listQuestions().then(function (qs) {
      if (Array.isArray(qs)) {
        state.questions = qs;
        if (state.extras) state.extras.renderQuestions();
      }
    }).catch(function () {});
    client.getEngineStatus().then(function (st) {
      if (st && typeof st === 'object') {
        state.engineStatus = st;
      }
    }).catch(function () {});

    client.health().then(function (h) {
      $('oc-sse-dot').className = 'oc-sse-dot is-live';
      if (h && h.version) {
        $('oc-engine-pill-label').textContent = 'OpenCode';
        $('oc-engine-pill').title = 'OpenCode v' + h.version;
      }
    }).catch(function () {
      $('oc-sse-dot').className = 'oc-sse-dot is-err';
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bootApp);
  } else {
    bootApp();
  }
})();
