(function (global) {
  'use strict';

  function stripAnsi(text) {
    return String(text || '')
      .replace(/\x1b\[[0-9;?]*[A-Za-z]/g, '')
      .replace(/\x1b\][^\x07]*\x07/g, '')
      .replace(/\x1b[=>]/g, '');
  }

  function createTerminalPanel(hostEl, opts) {
    var client = opts.client;
    var toast = opts.toast || function () {};
    var tabs = [];
    var activeId = null;
    var fallbackMode = false;
    var lastReconnectAt = 0;

    var bar = document.createElement('div');
    bar.className = 'oc-term-bar';
    var newBtn = document.createElement('button');
    newBtn.className = 'oc-btn oc-btn-xs oc-btn-primary';
    newBtn.textContent = '+ New Terminal';
    bar.appendChild(newBtn);

    var screen = document.createElement('pre');
    screen.className = 'oc-term-screen';
    screen.setAttribute('tabindex', '0');
    screen.setAttribute('dir', 'ltr');

    var keysBar = document.createElement('div');
    keysBar.className = 'oc-term-keys';
    var quickKeys = [
      ['Tab', '\t'], ['Ctrl+C', '\x03'], ['Ctrl+D', '\x04'], ['Esc', '\x1b'],
      ['↑', '\x1b[A'], ['↓', '\x1b[B'], ['←', '\x1b[D'], ['→', '\x1b[C'],
    ];
    var inputLine = document.createElement('input');
    inputLine.type = 'text';
    inputLine.className = 'oc-input';
    inputLine.setAttribute('dir', 'ltr');
    inputLine.placeholder = 'Type command & press Enter (terminal buffer)';
    inputLine.style.display = 'none';

    hostEl.innerHTML = '';
    hostEl.appendChild(bar);
    hostEl.appendChild(screen);
    hostEl.appendChild(inputLine);
    hostEl.appendChild(keysBar);

    quickKeys.forEach(function (pair) {
      var btn = document.createElement('button');
      btn.className = 'oc-term-key';
      btn.textContent = pair[0];
      btn.addEventListener('click', function () {
        sendRaw(pair[1]);
        screen.focus();
      });
      keysBar.appendChild(btn);
    });

    function renderTabs() {
      Array.prototype.slice.call(bar.querySelectorAll('.oc-term-tab')).forEach(function (n) {
        n.remove();
      });
      tabs.forEach(function (t) {
        var b = document.createElement('button');
        b.className = 'oc-term-tab' + (t.id === activeId ? ' is-active' : '');
        b.textContent = t.title;
        b.addEventListener('click', function () {
          activeId = t.id;
          renderTabs();
          renderScreen();
        });
        var close = document.createElement('span');
        close.textContent = '×';
        close.title = 'Close tab';
        close.addEventListener('click', function (ev) {
          ev.stopPropagation();
          destroyTab(t);
        });
        b.appendChild(close);
        bar.appendChild(b);
      });
    }

    function activeTab() {
      for (var i = 0; i < tabs.length; i++) {
        if (tabs[i].id === activeId) return tabs[i];
      }
      return null;
    }

    function renderScreen() {
      var t = activeTab();
      if (!t) {
        screen.textContent = fallbackMode
          ? 'OpenCode PTY unavailable. Fallback shell exec mode active.\n'
          : 'No terminal session. Click "+ New Terminal" to start.\n';
        inputLine.style.display = fallbackMode ? 'block' : 'none';
        return;
      }
      screen.textContent = t.buffer;
      screen.scrollTop = screen.scrollHeight;
    }

    function sendRaw(data) {
      var t = activeTab();
      if (!t || !t.ws || t.ws.readyState !== WebSocket.OPEN) {
        if (fallbackMode && t && data === '\n') {
          var cmd = inputLine.value.trim();
          inputLine.value = '';
          if (cmd) {
            t.buffer += '$ ' + cmd + '\n';
            renderScreen();
            client.engineAction('shellExec', { cmd: cmd }).then(function (res) {
              t.buffer += (res && res.stdout ? res.stdout : '') + (res && res.stderr ? res.stderr : '') + '\n';
              renderScreen();
            }).catch(function (err) {
              t.buffer += '[error] ' + (err && err.message ? err.message : String(err)) + '\n';
              renderScreen();
            });
          }
        }
        return;
      }
      try { t.ws.send(data); } catch (_) {}
    }

    function destroyTab(t) {
      t.closedByUser = true;
      if (t.ws) {
        try { t.ws.close(); } catch (_) {}
      }
      client.deletePty(t.id).catch(function () {});
      tabs = tabs.filter(function (x) { return x.id !== t.id; });
      if (activeId === t.id) {
        activeId = tabs.length ? tabs[0].id : null;
      }
      renderTabs();
      renderScreen();
    }

    function attachWs(tab, ws) {
      tab.ws = ws;
      tab.reconnecting = false;
      ws.binaryType = 'arraybuffer';
      ws.onmessage = function (ev) {
        var text = '';
        if (typeof ev.data === 'string') text = ev.data;
        else if (ev.data instanceof ArrayBuffer) text = new TextDecoder('utf-8').decode(ev.data);
        tab.buffer += stripAnsi(text);
        if (tab.buffer.length > 120000) tab.buffer = tab.buffer.slice(-100000);
        if (activeId === tab.id) renderScreen();
      };
      ws.onclose = function () {
        if (tab.closedByUser) return;
        tab.buffer += '\n[connection closed]\n';
        if (activeId === tab.id) renderScreen();
      };
    }

    function openWs(id, title, existingTab) {
      var ws = new WebSocket(client.buildPtyWsUrl(id));
      if (existingTab) {
        attachWs(existingTab, ws);
        activeId = id;
        renderTabs();
        renderScreen();
        return existingTab;
      }
      var tab = { id: id, title: title, buffer: '', ws: null, closedByUser: false, reconnecting: false };
      attachWs(tab, ws);
      tabs.push(tab);
      activeId = id;
      renderTabs();
      renderScreen();
      return tab;
    }

    function createNew() {
      if (fallbackMode) {
        var id = 'shell-' + Date.now();
        tabs.push({ id: id, title: 'Shell', buffer: '$ ', ws: null, closedByUser: false, reconnecting: false });
        activeId = id;
        renderTabs();
        renderScreen();
        inputLine.focus();
        return;
      }
      client.createPty({ title: 'Terminal' }).then(function (created) {
        var id = (created && (created.id || created.ptyID)) || ('pty-' + Date.now());
        openWs(id, (created && created.title) || 'Terminal');
      }).catch(function () {
        fallbackMode = true;
        toast('PTY endpoint unavailable; using fallback shell', true);
        createNew();
      });
    }

    function reconnectAll() {
      if (fallbackMode) return;
      var now = Date.now();
      if (now - lastReconnectAt < 1500) return;
      lastReconnectAt = now;
      var snapshot = tabs.slice();
      snapshot.forEach(function (t) {
        if (t.closedByUser || t.reconnecting) return;
        if (!t.ws || t.ws.readyState === WebSocket.CLOSED || t.ws.readyState === WebSocket.CLOSING) {
          t.reconnecting = true;
          openWs(t.id, t.title, t);
        }
      });
    }

    newBtn.addEventListener('click', createNew);

    screen.addEventListener('keydown', function (ev) {
      var t = activeTab();
      if (t && t.ws && t.ws.readyState === WebSocket.OPEN) {
        if (ev.key === 'Enter') { ev.preventDefault(); sendRaw('\r'); }
        else if (ev.key === 'Backspace') { ev.preventDefault(); sendRaw('\x7f'); }
        else if (ev.key === 'Tab') { ev.preventDefault(); sendRaw('\t'); }
        else if (ev.key === 'ArrowUp') { ev.preventDefault(); sendRaw('\x1b[A'); }
        else if (ev.key === 'ArrowDown') { ev.preventDefault(); sendRaw('\x1b[B'); }
        else if (ev.key === 'ArrowLeft') { ev.preventDefault(); sendRaw('\x1b[D'); }
        else if (ev.key === 'ArrowRight') { ev.preventDefault(); sendRaw('\x1b[C'); }
        else if (ev.ctrlKey && (ev.key === 'c' || ev.key === 'C')) { ev.preventDefault(); sendRaw('\x03'); }
        else if (ev.ctrlKey && (ev.key === 'd' || ev.key === 'D')) { ev.preventDefault(); sendRaw('\x04'); }
        else if (ev.key === 'Escape') { ev.preventDefault(); sendRaw('\x1b'); }
        else if (ev.key.length === 1 && !ev.ctrlKey && !ev.metaKey && !ev.altKey) {
          ev.preventDefault();
          sendRaw(ev.key);
        }
      }
    });

    inputLine.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter') {
        ev.preventDefault();
        sendRaw('\n');
      }
    });

    renderScreen();

    return {
      ensureRunning: function () {
        if (tabs.length === 0) createNew();
      },
      sendRaw: sendRaw,
      reconnectAll: reconnectAll,
      isFallback: function () { return fallbackMode; },
    };
  }

  global.OCTerminal = { createPanel: createTerminalPanel, stripAnsi: stripAnsi };
})(window);
