(function (global) {
  'use strict';

  var MAX_ATTACH_BYTES = 8 * 1024 * 1024;
  var MAX_HANDOFF_BYTES = 64 * 1024;

  function createExtras(opts) {
    var state = opts.state;
    var client = opts.client;
    var toast = opts.toast || function () {};
    var openModal = opts.openModal || function () {};
    var closeModal = opts.closeModal || function () {};
    var escapeHtml = opts.escapeHtml || function (s) {
      return String(s == null ? '' : s)
        .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
    };

    var attachments = [];
    var activePopup = null; // { type: 'slash'|'mention', items: [], index: 0, start: 0, end: 0 }
    var mentionDebounce = null;

    // ---- RTL / LTR auto-isolation ----
    function applyBidi(root) {
      if (!root) return;
      var proseSel = '.oc-msg-text, .oc-user-bubble, .oc-prose-p, .oc-prose-li, .oc-question-title';
      Array.prototype.forEach.call(root.querySelectorAll(proseSel), function (el) {
        el.setAttribute('dir', 'auto');
      });
      var ltrSel = 'pre, code, .oc-code-block, .oc-diff-view, .oc-term-screen, .oc-file-row, .oc-path-label';
      Array.prototype.forEach.call(root.querySelectorAll(ltrSel), function (el) {
        el.setAttribute('dir', 'ltr');
      });
    }

    // ---- Attachments ----
    function renderAttachments() {
      var host = document.getElementById('oc-attach-chips');
      if (!host) return;
      host.innerHTML = '';
      host.hidden = attachments.length === 0;
      attachments.forEach(function (item, idx) {
        var chip = document.createElement('span');
        chip.className = 'oc-attach-chip';
        var label = document.createElement('span');
        label.className = 'oc-attach-name';
        label.textContent = item.filename;
        var rm = document.createElement('button');
        rm.type = 'button';
        rm.className = 'oc-attach-rm';
        rm.textContent = '×';
        rm.setAttribute('aria-label', 'Remove attachment');
        rm.addEventListener('click', function () {
          attachments.splice(idx, 1);
          renderAttachments();
        });
        chip.appendChild(label);
        chip.appendChild(rm);
        host.appendChild(chip);
      });
    }

    function handleFiles(fileList) {
      var files = Array.prototype.slice.call(fileList || []);
      if (files.length === 0) return;
      files.forEach(function (file) {
        if (file.size > MAX_ATTACH_BYTES) {
          toast(file.name + ' exceeds 8 MiB limit', true);
          return;
        }
        var reader = new FileReader();
        reader.onload = function () {
          var dataUrl = typeof reader.result === 'string' ? reader.result : '';
          if (!dataUrl) return;
          attachments.push({
            filename: file.name || 'attachment',
            mime: file.type || 'application/octet-stream',
            url: dataUrl,
            size: file.size,
          });
          renderAttachments();
        };
        reader.onerror = function () {
          toast('Failed to read ' + file.name, true);
        };
        reader.readAsDataURL(file);
      });
    }

    function consumeAttachments() {
      var parts = attachments.map(function (a) {
        return {
          type: 'file',
          mime: a.mime,
          filename: a.filename,
          url: a.url,
        };
      });
      attachments = [];
      renderAttachments();
      return parts;
    }

    var attachInput = document.getElementById('oc-attach-input');
    if (attachInput) {
      attachInput.addEventListener('change', function () {
        handleFiles(attachInput.files);
        attachInput.value = '';
      });
    }

    function triggerAttach() {
      if (attachInput) attachInput.click();
    }

    // ---- Autocomplete (Slash commands & @file mentions) ----
    var BUILTIN_SLASH = [
      { name: 'compact', description: 'Compact context' },
      { name: 'undo', description: 'Undo last turn' },
      { name: 'redo', description: 'Redo last undone turn' },
      { name: 'fork', description: 'Fork current session' },
      { name: 'share', description: 'Share current session' },
      { name: 'new', description: 'Start a new conversation' },
      { name: 'files', description: 'Open Files panel' },
      { name: 'diff', description: 'Open Diff panel' },
      { name: 'terminal', description: 'Open Terminal panel' },
      { name: 'handoff', description: 'Context handoff Antigravity <-> OpenCode' },
      { name: 'settings', description: 'Open Settings' },
    ];

    function getPopup() {
      return document.getElementById('oc-autocomplete');
    }

    function hideAutocomplete() {
      activePopup = null;
      var p = getPopup();
      if (p) { p.hidden = true; p.innerHTML = ''; }
    }

    function renderAutocomplete() {
      var p = getPopup();
      if (!p || !activePopup) return;
      p.innerHTML = '';
      if (!activePopup.items.length) {
        p.hidden = true;
        return;
      }
      p.hidden = false;
      activePopup.items.slice(0, 10).forEach(function (item, idx) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'oc-ac-item' + (idx === activePopup.index ? ' is-active' : '');
        var title = document.createElement('span');
        title.className = 'oc-ac-title';
        title.textContent = (activePopup.type === 'slash' ? '/' : '@') + item.name;
        var desc = document.createElement('span');
        desc.className = 'oc-ac-desc';
        desc.textContent = item.description || '';
        btn.appendChild(title);
        btn.appendChild(desc);
        btn.addEventListener('pointerdown', function (ev) {
          ev.preventDefault();
          applyAutocompleteItem(item);
        });
        p.appendChild(btn);
      });
    }

    function applyAutocompleteItem(item) {
      var ta = document.getElementById('oc-prompt-input');
      if (!ta || !activePopup) return;
      var val = ta.value;
      var before = val.slice(0, activePopup.start);
      var after = val.slice(activePopup.end);
      var insertion = (activePopup.type === 'slash' ? '/' : '@') + item.name + (activePopup.type === 'mention' ? ' ' : '');
      ta.value = before + insertion + after;
      var caret = (before + insertion).length;
      try { ta.selectionStart = ta.selectionEnd = caret; } catch (_) {}
      var wasSlash = activePopup.type === 'slash';
      hideAutocomplete();
      ta.dispatchEvent(new Event('input'));
      if (wasSlash && typeof opts.onBuiltinSlash === 'function') {
        // Leave command text in composer for server slash commands; built-ins triggered on send or direct.
      }
    }

    function updateAutocomplete() {
      var ta = document.getElementById('oc-prompt-input');
      if (!ta) return;
      var val = ta.value;
      var pos = typeof ta.selectionStart === 'number' ? ta.selectionStart : val.length;
      var prefix = val.slice(0, pos);

      // Slash command only at very start of composer
      if (prefix.charAt(0) === '/' && prefix.indexOf(' ') < 0) {
        var sq = prefix.slice(1).toLowerCase();
        var serverCmds = Array.isArray(state.commands) ? state.commands.map(function (c) {
          return {
            name: c.name || c.id || '',
            description: c.description || '',
            server: true,
            command: c,
          };
        }).filter(function (c) { return !!c.name; }) : [];
        var all = BUILTIN_SLASH.concat(serverCmds);
        var seen = {};
        var items = [];
        all.forEach(function (c) {
          if (seen[c.name]) return;
          if (!sq || c.name.toLowerCase().indexOf(sq) >= 0) {
            seen[c.name] = true;
            items.push(c);
          }
        });
        if (items.length > 0) {
          activePopup = { type: 'slash', items: items, index: 0, start: 0, end: pos };
          renderAutocomplete();
          return;
        }
      }

      // @ file mention
      var m = prefix.match(/(?:^|\s)@([^\s@]*)$/);
      if (m) {
        var tokenStart = pos - m[1].length - 1;
        var mq = m[1].trim();
        if (mentionDebounce) clearTimeout(mentionDebounce);
        mentionDebounce = setTimeout(function () {
          client.findFiles(mq).then(function (list) {
            var items = (Array.isArray(list) ? list : []).slice(0, 20).map(function (item) {
              var pth = typeof item === 'string' ? item : (item.path || item.name || '');
              return { name: pth, description: '' };
            }).filter(function (x) { return !!x.name; });
            if (items.length > 0) {
              activePopup = { type: 'mention', items: items, index: 0, start: tokenStart, end: pos };
              renderAutocomplete();
            } else {
              hideAutocomplete();
            }
          }).catch(function () { hideAutocomplete(); });
        }, 140);
        return;
      }

      hideAutocomplete();
    }

    var promptInput = document.getElementById('oc-prompt-input');
    if (promptInput) {
      promptInput.addEventListener('input', updateAutocomplete);
      promptInput.addEventListener('keydown', function (ev) {
        if (!activePopup || activePopup.items.length === 0) return;
        var p = getPopup();
        if (!p || p.hidden) return;
        if (ev.key === 'ArrowDown') {
          ev.preventDefault();
          activePopup.index = (activePopup.index + 1) % activePopup.items.length;
          renderAutocomplete();
        } else if (ev.key === 'ArrowUp') {
          ev.preventDefault();
          activePopup.index = (activePopup.index - 1 + activePopup.items.length) % activePopup.items.length;
          renderAutocomplete();
        } else if (ev.key === 'Tab' || ev.key === 'Enter') {
          ev.preventDefault();
          ev.stopImmediatePropagation();
          applyAutocompleteItem(activePopup.items[activePopup.index]);
        } else if (ev.key === 'Escape') {
          ev.preventDefault();
          hideAutocomplete();
        }
      }, true);
    }

    // ---- Question Prompt Cards ----
    function renderQuestions() {
      var host = document.getElementById('oc-questions-host');
      if (!host) return;
      host.innerHTML = '';
      var qs = Array.isArray(state.questions) ? state.questions : [];
      host.hidden = qs.length === 0;
      qs.forEach(function (q) {
        var qid = q.id || q.requestID || '';
        if (!qid) return;
        var card = document.createElement('div');
        card.className = 'oc-question-card';

        var items = Array.isArray(q.questions) && q.questions.length
          ? q.questions
          : [{ question: q.question || q.text || q.title || 'Question', options: q.options || [], multiple: !!q.multiple }];

        var selections = items.map(function () { return []; });

        items.forEach(function (item, idx) {
          var title = document.createElement('div');
          title.className = 'oc-question-title';
          title.textContent = item.question || item.text || item.header || 'Question';
          card.appendChild(title);

          var opts = Array.isArray(item.options) ? item.options : [];
          if (opts.length > 0) {
            var optRow = document.createElement('div');
            optRow.className = 'oc-question-opts';
            opts.forEach(function (opt) {
              var val = typeof opt === 'string' ? opt : (opt.label || opt.value || opt.title || '');
              var desc = typeof opt === 'object' ? (opt.description || '') : '';
              var chip = document.createElement('button');
              chip.type = 'button';
              chip.className = 'oc-question-opt';
              chip.textContent = val;
              if (desc) chip.title = desc;
              chip.addEventListener('click', function () {
                if (item.multiple) {
                  var arr = selections[idx];
                  var pos = arr.indexOf(val);
                  if (pos >= 0) arr.splice(pos, 1);
                  else arr.push(val);
                  chip.classList.toggle('is-selected', arr.indexOf(val) >= 0);
                } else {
                  selections[idx] = [val];
                  Array.prototype.forEach.call(optRow.querySelectorAll('.oc-question-opt'), function (b) {
                    b.classList.toggle('is-selected', b === chip);
                  });
                }
              });
              optRow.appendChild(chip);
            });
            card.appendChild(optRow);
          }

          var custom = document.createElement('input');
          custom.type = 'text';
          custom.className = 'oc-input oc-question-custom';
          custom.placeholder = 'Or type a custom answer…';
          custom.setAttribute('dir', 'auto');
          card.appendChild(custom);
          card._customInputs = card._customInputs || [];
          card._customInputs.push({ idx: idx, input: custom });
        });

        var actions = document.createElement('div');
        actions.className = 'oc-perm-actions';
        var submit = document.createElement('button');
        submit.type = 'button';
        submit.className = 'oc-btn oc-btn-primary oc-btn-xs';
        submit.textContent = 'Submit';
        submit.addEventListener('click', function () {
          var answers = items.map(function (_, idx) {
            var c = (card._customInputs || []).find(function (x) { return x.idx === idx; });
            var typed = c && c.input.value.trim() ? [c.input.value.trim()] : [];
            return typed.length ? typed : (selections[idx] || []);
          });
          client.replyQuestion(qid, answers).then(function () {
            state.questions = (state.questions || []).filter(function (x) { return (x.id || x.requestID) !== qid; });
            renderQuestions();
          }).catch(function (err) {
            toast('Reply failed: ' + (err.message || err), true);
          });
        });
        var dismiss = document.createElement('button');
        dismiss.type = 'button';
        dismiss.className = 'oc-btn oc-btn-xs';
        dismiss.textContent = 'Dismiss';
        dismiss.addEventListener('click', function () {
          client.rejectQuestion(qid).catch(function () {}).then(function () {
            state.questions = (state.questions || []).filter(function (x) { return (x.id || x.requestID) !== qid; });
            renderQuestions();
          });
        });
        actions.appendChild(submit);
        actions.appendChild(dismiss);
        card.appendChild(actions);
        host.appendChild(card);
      });
    }

    // ---- Todo / Plan Dock ----
    function renderTodos() {
      var dock = document.getElementById('oc-todo-dock');
      if (!dock) return;
      var todos = Array.isArray(state.todos) ? state.todos : [];
      if (todos.length === 0) {
        dock.hidden = true;
        dock.innerHTML = '';
        return;
      }
      dock.hidden = false;
      dock.innerHTML = '';
      var done = todos.filter(function (t) {
        var st = String(t.status || '').toLowerCase();
        return st === 'completed' || st === 'done';
      }).length;
      var head = document.createElement('button');
      head.type = 'button';
      head.className = 'oc-todo-head';
      var title = document.createElement('span');
      title.className = 'oc-todo-title';
      title.textContent = 'Plan checklist (' + done + '/' + todos.length + ')';
      var caret = document.createElement('span');
      caret.className = 'oc-todo-caret';
      caret.textContent = state.todoCollapsed ? '▸' : '▾';
      head.appendChild(title);
      head.appendChild(caret);
      head.addEventListener('click', function () {
        state.todoCollapsed = !state.todoCollapsed;
        renderTodos();
      });
      dock.appendChild(head);
      if (!state.todoCollapsed) {
        var list = document.createElement('div');
        list.className = 'oc-todo-list';
        todos.forEach(function (t) {
          var st = String(t.status || 'pending').toLowerCase();
          var row = document.createElement('div');
          row.className = 'oc-todo-row oc-todo-' + st.replace(/[^a-z]/g, '');
          var icon = st === 'completed' || st === 'done' ? '✓' : (st === 'in_progress' ? '◐' : '○');
          var icSpan = document.createElement('span');
          icSpan.className = 'oc-todo-icon';
          icSpan.textContent = icon;
          var txt = document.createElement('span');
          txt.className = 'oc-todo-text';
          txt.setAttribute('dir', 'auto');
          txt.textContent = t.content || t.title || t.id || '';
          row.appendChild(icSpan);
          row.appendChild(txt);
          list.appendChild(row);
        });
        dock.appendChild(list);
      }
    }

    // ---- Child Sessions / Subagent Bar ----
    function renderChildBar() {
      var bar = document.getElementById('oc-child-bar');
      if (!bar) return;
      bar.innerHTML = '';
      var children = Array.isArray(state.childSessions) ? state.childSessions : [];
      var parentId = state.parentSessionId || '';
      if (children.length === 0 && !parentId) {
        bar.hidden = true;
        return;
      }
      bar.hidden = false;
      if (parentId) {
        var back = document.createElement('button');
        back.type = 'button';
        back.className = 'oc-chip is-active';
        back.textContent = '← Parent session';
        back.addEventListener('click', function () {
          if (typeof opts.onSelectSession === 'function') opts.onSelectSession(parentId);
        });
        bar.appendChild(back);
      }
      children.forEach(function (ch) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'oc-chip';
        btn.textContent = '↳ ' + (ch.title || ch.id);
        btn.addEventListener('click', function () {
          if (typeof opts.onSelectSession === 'function') opts.onSelectSession(ch.id);
        });
        bar.appendChild(btn);
      });
    }

    // ---- Context Handoff ----
    function buildHandoffMarkdown(title) {
      var lines = [];
      lines.push('# Context Handoff: ' + (title || 'OpenCode Session'));
      var ws = client.getDirectory() || (global.__PARAGRAV_OPENCODE_BOOT__ && global.__PARAGRAV_OPENCODE_BOOT__.activeWorkspace) || '';
      if (ws) lines.push('- Workspace: `' + ws + '`');
      lines.push('- Updated: ' + new Date().toISOString());
      lines.push('');
      var msgs = Array.isArray(state.messages) ? state.messages : [];
      var slice = msgs.slice(-40);
      slice.forEach(function (m) {
        var role = m.role || (m.info && m.info.role) || 'user';
        var parts = Array.isArray(m.parts) ? m.parts : [];
        var text = parts.filter(function (p) { return p && p.type === 'text' && p.text; })
          .map(function (p) { return p.text; }).join('\n').trim();
        if (!text) return;
        lines.push('### ' + (role === 'assistant' ? 'Assistant' : 'User'));
        lines.push(text);
        lines.push('');
      });
      var out = lines.join('\n');
      if (out.length > MAX_HANDOFF_BYTES) {
        out = out.slice(0, MAX_HANDOFF_BYTES) + '\n\n...[truncated]';
      }
      return out;
    }

    function openHandoffModal() {
      var box = document.createElement('div');
      box.className = 'oc-handoff-box';

      var desc = document.createElement('div');
      desc.className = 'oc-card-desc';
      desc.textContent = 'Antigravity and OpenCode use different internal session formats. Use context handoff to carry a bounded Markdown summary of this conversation to the other engine.';
      box.appendChild(desc);

      var currentTitle = (state.sessions.find(function (s) { return s.id === state.activeSessionId; }) || {}).title || 'OpenCode Session';
      var card = document.createElement('div');
      card.className = 'oc-card';
      var ctitle = document.createElement('div');
      ctitle.className = 'oc-card-title';
      ctitle.textContent = 'OpenCode → Antigravity';
      var exportBtn = document.createElement('button');
      exportBtn.type = 'button';
      exportBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      exportBtn.textContent = 'Save for Antigravity';
      exportBtn.addEventListener('click', function () {
        var md = buildHandoffMarkdown(currentTitle);
        client.engineAction('saveHandoff', {
          source: 'opencode',
          title: currentTitle,
          workspace: client.getDirectory() || '',
          markdown: md,
        }).then(function (res) {
          if (res && res.ok) {
            try { navigator.clipboard && navigator.clipboard.writeText(md); } catch (_) {}
            toast('Handoff saved & copied to clipboard');
          } else {
            try { navigator.clipboard && navigator.clipboard.writeText(md); } catch (_) {}
            toast('Copied handoff summary to clipboard');
          }
        }).catch(function () {
          try { navigator.clipboard && navigator.clipboard.writeText(md); } catch (_) {}
          toast('Copied handoff summary to clipboard');
        });
      });
      card.appendChild(ctitle);
      card.appendChild(exportBtn);
      box.appendChild(card);

      var importCard = document.createElement('div');
      importCard.className = 'oc-card';
      var ititle = document.createElement('div');
      ititle.className = 'oc-card-title';
      ititle.textContent = 'Antigravity → OpenCode';
      var preview = document.createElement('pre');
      preview.className = 'oc-handoff-preview';
      preview.setAttribute('dir', 'auto');
      preview.textContent = 'Click "Load from Antigravity" to fetch the latest saved handoff.';
      var btnRow = document.createElement('div');
      btnRow.className = 'oc-perm-actions';
      var loadBtn = document.createElement('button');
      loadBtn.type = 'button';
      loadBtn.className = 'oc-btn oc-btn-xs';
      loadBtn.textContent = 'Load from Antigravity';
      var insertBtn = document.createElement('button');
      insertBtn.type = 'button';
      insertBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      insertBtn.textContent = 'Insert into Composer';
      insertBtn.disabled = true;
      var newSessBtn = document.createElement('button');
      newSessBtn.type = 'button';
      newSessBtn.className = 'oc-btn oc-btn-xs';
      newSessBtn.textContent = 'Start New Session With Context';
      newSessBtn.disabled = true;

      var loadedMarkdown = '';
      loadBtn.addEventListener('click', function () {
        client.engineAction('readHandoff', {}).then(function (res) {
          if (!res || !res.ok || !res.markdown) {
            preview.textContent = (res && res.error) || 'No handoff context found.';
            insertBtn.disabled = true;
            newSessBtn.disabled = true;
            return;
          }
          loadedMarkdown = String(res.markdown);
          preview.textContent = '[' + (res.source || 'antigravity') + '] ' + (res.title || '') + ' (' + (res.updatedAt || '') + ')\n\n' + loadedMarkdown;
          insertBtn.disabled = false;
          newSessBtn.disabled = false;
        }).catch(function (err) {
          preview.textContent = 'Failed to load handoff: ' + (err.message || err);
        });
      });
      insertBtn.addEventListener('click', function () {
        if (!loadedMarkdown) return;
        var ta = document.getElementById('oc-prompt-input');
        if (ta) {
          ta.value = (ta.value ? ta.value + '\n\n' : '') + loadedMarkdown;
          ta.dispatchEvent(new Event('input'));
        }
        closeModal();
        toast('Handoff inserted into composer');
      });
      newSessBtn.addEventListener('click', function () {
        if (!loadedMarkdown) return;
        closeModal();
        if (typeof opts.onImportHandoff === 'function') opts.onImportHandoff(loadedMarkdown);
      });
      btnRow.appendChild(loadBtn);
      btnRow.appendChild(insertBtn);
      btnRow.appendChild(newSessBtn);
      importCard.appendChild(ititle);
      importCard.appendChild(preview);
      importCard.appendChild(btnRow);
      box.appendChild(importCard);

      openModal('Context Handoff', box);
    }

    function renderSessionActionsModal(session) {
      var box = document.createElement('div');
      box.className = 'oc-handoff-box';
      var row = document.createElement('div');
      row.className = 'oc-perm-actions';
      var shareBtn = document.createElement('button');
      shareBtn.type = 'button';
      shareBtn.className = 'oc-btn oc-btn-xs';
      shareBtn.textContent = 'Share';
      shareBtn.addEventListener('click', function () {
        client.shareSession(session.id).then(function (res) {
          var url = res && (res.share && res.share.url ? res.share.url : res.url);
          if (url) {
            try { navigator.clipboard && navigator.clipboard.writeText(url); } catch (_) {}
            toast('Share link copied');
          } else {
            toast('Session shared');
          }
        }).catch(function (err) {
          toast('Share failed: ' + (err.message || err), true);
        });
      });
      var unshareBtn = document.createElement('button');
      unshareBtn.type = 'button';
      unshareBtn.className = 'oc-btn oc-btn-xs';
      unshareBtn.textContent = 'Unshare';
      unshareBtn.addEventListener('click', function () {
        client.unshareSession(session.id).then(function () {
          toast('Session unshared');
        }).catch(function (err) {
          toast('Unshare failed: ' + (err.message || err), true);
        });
      });
      var forkBtn = document.createElement('button');
      forkBtn.type = 'button';
      forkBtn.className = 'oc-btn oc-btn-xs';
      forkBtn.textContent = 'Fork Session';
      forkBtn.addEventListener('click', function () {
        client.forkSession(session.id).then(function (created) {
          closeModal();
          if (created && typeof opts.onSessionCreated === 'function') {
            opts.onSessionCreated(created);
          }
          toast('Session forked');
        }).catch(function (err) {
          toast('Fork failed: ' + (err.message || err), true);
        });
      });
      var handoffBtn = document.createElement('button');
      handoffBtn.type = 'button';
      handoffBtn.className = 'oc-btn oc-btn-xs';
      handoffBtn.textContent = 'Context Handoff…';
      handoffBtn.addEventListener('click', function () {
        closeModal();
        openHandoffModal();
      });
      row.appendChild(shareBtn);
      row.appendChild(unshareBtn);
      row.appendChild(forkBtn);
      row.appendChild(handoffBtn);
      box.appendChild(row);
      return box;
    }

    function firstUserMessageId() {
      var msgs = Array.isArray(state.messages) ? state.messages : [];
      var m = msgs.find(function (x) { return (x.role || (x.info && x.info.role)) === 'user'; });
      return m ? (m.id || (m.info && m.info.id) || '') : '';
    }

    function undoLastTurn() {
      if (!state.activeSessionId) { toast('No active session', true); return; }
      var mid = firstUserMessageId();
      if (!mid) { toast('No user turn to undo', true); return; }
      client.revertSession(state.activeSessionId, mid, '').then(function () {
        toast('Turn reverted');
        if (typeof opts.refreshSession === 'function') opts.refreshSession();
      }).catch(function (err) {
        toast('Undo failed: ' + (err.message || err), true);
      });
    }

    function redoLastTurn() {
      if (!state.activeSessionId) { toast('No active session', true); return; }
      client.unrevertSession(state.activeSessionId).then(function () {
        toast('Turn restored');
        if (typeof opts.refreshSession === 'function') opts.refreshSession();
      }).catch(function (err) {
        toast('Redo failed: ' + (err.message || err), true);
      });
    }

    function forkActiveSession() {
      if (!state.activeSessionId) { toast('No active session', true); return; }
      client.forkSession(state.activeSessionId).then(function (created) {
        if (created && typeof opts.onSessionCreated === 'function') opts.onSessionCreated(created);
        toast('Session forked');
      }).catch(function (err) {
        toast('Fork failed: ' + (err.message || err), true);
      });
    }

    return {
      applyBidi: applyBidi,
      triggerAttach: triggerAttach,
      consumeAttachments: consumeAttachments,
      renderAttachments: renderAttachments,
      hideAutocomplete: hideAutocomplete,
      isAutocompleteOpen: function () {
        var p = getPopup();
        return !!(activePopup && p && !p.hidden);
      },
      renderQuestions: renderQuestions,
      renderTodos: renderTodos,
      renderChildBar: renderChildBar,
      openHandoffModal: openHandoffModal,
      renderSessionActionsModal: renderSessionActionsModal,
      undoLastTurn: undoLastTurn,
      redoLastTurn: redoLastTurn,
      forkActiveSession: forkActiveSession,
    };
  }

  global.OCExtras = { create: createExtras };
})(window);
