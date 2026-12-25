(function (global) {
  'use strict';

  function createWorkspacePanel(opts) {
    var state = opts.state;
    var client = opts.client;
    var boot = opts.boot || {};
    var toast = opts.toast || function () {};
    var openModal = opts.openModal || function () {};
    var closeModal = opts.closeModal || function () {};
    var escapeHtml = opts.escapeHtml || function (s) {
      return String(s == null ? '' : s)
        .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
    };
    var onWorkspaceChanged = opts.onWorkspaceChanged || function () {};

    var activeWorkspace = boot.activeWorkspace || boot.workspaceRoot || boot.defaultWorkspace || '';
    var defaultWorkspace = boot.defaultWorkspace || activeWorkspace;
    var recentWorkspaces = Array.isArray(boot.recentWorkspaces) ? boot.recentWorkspaces.slice() : [];
    var lastVcsInfo = null;
    var lastFileStatus = [];

    function currentWorkspace() {
      return activeWorkspace || defaultWorkspace;
    }

    function setWorkspaceLocal(path, recent) {
      activeWorkspace = path || activeWorkspace;
      client.setDirectory(activeWorkspace);
      if (Array.isArray(recent)) recentWorkspaces = recent;
      var sub = document.getElementById('oc-hello-sub');
      if (sub && activeWorkspace) sub.textContent = activeWorkspace;
    }

    function applyWorkspace(path) {
      return client.engineAction('setWorkspace', { path: path }).then(function (res) {
        if (!res || !res.ok) {
          toast((res && res.error) || 'Failed to set workspace', true);
          return false;
        }
        setWorkspaceLocal(res.active || path, res.recent);
        client.reloadLocation().catch(function () {});
        onWorkspaceChanged(activeWorkspace);
        toast('Workspace: ' + activeWorkspace);
        return true;
      }).catch(function (err) {
        toast('Workspace switch failed: ' + (err.message || err), true);
        return false;
      });
    }

    // ---- Multi-project / Workspace Switcher Modal ----
    function openSwitcher() {
      client.engineAction('workspaces', {}).then(function (res) {
        if (res && res.ok) {
          if (res.active) activeWorkspace = res.active;
          if (res.defaultDir) defaultWorkspace = res.defaultDir;
          if (Array.isArray(res.recent)) recentWorkspaces = res.recent;
          client.setDirectory(activeWorkspace);
        }
        renderSwitcherModal();
      }).catch(function () {
        renderSwitcherModal();
      });
    }

    function renderSwitcherModal() {
      var box = document.createElement('div');
      box.className = 'oc-ws-box';

      var listWrap = document.createElement('div');
      listWrap.className = 'oc-ws-list';

      var allPaths = [];
      var seen = {};
      [currentWorkspace(), defaultWorkspace].concat(recentWorkspaces).forEach(function (p) {
        p = String(p || '').trim();
        if (!p || seen[p]) return;
        seen[p] = true;
        allPaths.push(p);
      });

      allPaths.forEach(function (p) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'oc-ws-row' + (p === currentWorkspace() ? ' is-active' : '');
        var txt = document.createElement('span');
        txt.className = 'oc-ws-path';
        txt.setAttribute('dir', 'ltr');
        txt.textContent = p;
        btn.appendChild(txt);
        if (p === defaultWorkspace) {
          var tag = document.createElement('span');
          tag.className = 'oc-free-badge';
          tag.textContent = 'Default';
          btn.appendChild(tag);
        }
        btn.addEventListener('click', function () {
          if (p === currentWorkspace()) { closeModal(); return; }
          applyWorkspace(p).then(function (ok) { if (ok) closeModal(); });
        });
        listWrap.appendChild(btn);
      });
      box.appendChild(listWrap);

      var customRow = document.createElement('div');
      customRow.className = 'oc-ws-custom';
      var input = document.createElement('input');
      input.type = 'text';
      input.className = 'oc-input';
      input.placeholder = 'Absolute workspace folder path…';
      input.setAttribute('dir', 'ltr');
      customRow.appendChild(input);

      var useBtn = document.createElement('button');
      useBtn.type = 'button';
      useBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      useBtn.textContent = 'Use Path';
      useBtn.addEventListener('click', function () {
        var val = input.value.trim();
        if (!val) { toast('Enter a workspace path', true); return; }
        applyWorkspace(val).then(function (ok) { if (ok) closeModal(); });
      });
      customRow.appendChild(useBtn);
      box.appendChild(customRow);

      if (boot.platform === 'android' && global.Android && typeof global.Android.openDirectoryPicker === 'function') {
        var pickBtn = document.createElement('button');
        pickBtn.type = 'button';
        pickBtn.className = 'oc-btn oc-btn-xs';
        pickBtn.textContent = 'Pick Folder (Android)';
        pickBtn.addEventListener('click', function () {
          global.__onDirectoryPicked = function (p) {
            global.__onDirectoryPicked = null;
            if (p) {
              applyWorkspace(p).then(function (ok) { if (ok) closeModal(); });
            }
          };
          global.Android.openDirectoryPicker(boot.bridgeToken || '');
        });
        box.appendChild(pickBtn);
      }

      openModal('Workspaces & Projects', box);
    }

    // ---- Git / VCS Status + File Badges ----
    function refreshVcsMeta() {
      client.getVcsInfo().then(function (info) {
        lastVcsInfo = info && typeof info === 'object' ? info : null;
        renderVcsBranchPill();
      }).catch(function () {
        lastVcsInfo = null;
        renderVcsBranchPill();
      });
      client.fileStatus().then(function (list) {
        lastFileStatus = Array.isArray(list) ? list : [];
        applyFileBadges();
      }).catch(function () {
        lastFileStatus = [];
      });
    }

    function renderVcsBranchPill() {
      var bar = document.querySelector('#oc-tool-files .oc-tool-bar');
      if (!bar) return;
      var existing = document.getElementById('oc-vcs-branch-pill');
      if (!lastVcsInfo || !lastVcsInfo.branch) {
        if (existing) existing.remove();
        return;
      }
      if (!existing) {
        existing = document.createElement('span');
        existing.id = 'oc-vcs-branch-pill';
        existing.className = 'oc-vcs-pill';
        bar.appendChild(existing);
      }
      existing.textContent = '⎇ ' + lastVcsInfo.branch;
      existing.setAttribute('dir', 'ltr');
      existing.title = 'Git branch: ' + lastVcsInfo.branch;
    }

    function statusCodeFor(filePath) {
      var clean = String(filePath || '').replace(/^\.\//, '');
      for (var i = 0; i < lastFileStatus.length; i++) {
        var it = lastFileStatus[i];
        if (!it) continue;
        var p = it.path || it.file || it.filePath || '';
        if (p === clean || clean.endsWith('/' + p)) {
          return String(it.status || it.code || 'M').charAt(0).toUpperCase();
        }
      }
      return '';
    }

    function applyFileBadges() {
      var rows = document.querySelectorAll('#oc-file-list .oc-file-row');
      Array.prototype.forEach.call(rows, function (row) {
        var baseText = row.getAttribute('data-path') || row.textContent || '';
        row.setAttribute('data-path', baseText);
        var code = statusCodeFor(baseText);
        var oldBadge = row.querySelector('.oc-vcs-badge');
        if (oldBadge) oldBadge.remove();
        if (code) {
          var badge = document.createElement('span');
          badge.className = 'oc-vcs-badge oc-vcs-' + code;
          badge.textContent = code;
          row.appendChild(badge);
        }
      });
    }

    // ---- Settings: Skills & Rules + Plugins & LSP + MCP upgrades ----
    function addAgentOption(name) {
      var sel = document.getElementById('oc-agent-select');
      if (!sel) return;
      for (var i = 0; i < sel.options.length; i++) {
        if (sel.options[i].value === name) return;
      }
      var o = document.createElement('option');
      o.value = name;
      o.textContent = name;
      sel.appendChild(o);
    }

    function renderSkillsSettings() {
      var pane = document.getElementById('oc-set-skills');
      if (!pane) return;
      pane.innerHTML = '';

      if (Array.isArray(state.agents)) {
        state.agents.forEach(function (a) {
          var n = typeof a === 'string' ? a : (a.name || a.id || '');
          if (n) addAgentOption(n);
        });
      }

      // 1. Workspace AGENTS.md editor
      var rulesCard = document.createElement('div');
      rulesCard.className = 'oc-card';
      var rTitle = document.createElement('div');
      rTitle.className = 'oc-card-title';
      rTitle.textContent = 'Workspace Rules (AGENTS.md)';
      var rPath = document.createElement('div');
      rPath.className = 'oc-card-desc';
      rPath.setAttribute('dir', 'ltr');
      rPath.textContent = currentWorkspace() + '/AGENTS.md';
      var rArea = document.createElement('textarea');
      rArea.className = 'oc-code-input oc-rules-input';
      rArea.placeholder = 'Loading AGENTS.md…';
      rArea.setAttribute('dir', 'auto');
      var rSave = document.createElement('button');
      rSave.type = 'button';
      rSave.className = 'oc-btn oc-btn-primary oc-btn-xs';
      rSave.textContent = 'Save AGENTS.md';
      rSave.addEventListener('click', function () {
        client.engineAction('writeRules', { content: rArea.value }).then(function (res) {
          toast(res && res.ok ? 'AGENTS.md saved' : ((res && res.error) || 'Save failed'), !(res && res.ok));
        }).catch(function (err) { toast('Save failed: ' + (err.message || err), true); });
      });
      rulesCard.appendChild(rTitle);
      rulesCard.appendChild(rPath);
      rulesCard.appendChild(rArea);
      rulesCard.appendChild(rSave);
      pane.appendChild(rulesCard);

      client.engineAction('readRules', {}).then(function (res) {
        if (res && res.ok) {
          rPath.textContent = res.path || rPath.textContent;
          rArea.value = res.content || '';
        } else {
          rArea.value = '';
        }
      }).catch(function () { rArea.value = ''; });

      // 2. OpenCode Skills
      var skCard = document.createElement('div');
      skCard.className = 'oc-card';
      var sTitle = document.createElement('div');
      sTitle.className = 'oc-card-title';
      sTitle.textContent = 'OpenCode Skills';
      skCard.appendChild(sTitle);
      var sList = document.createElement('div');
      sList.className = 'oc-skill-list';
      skCard.appendChild(sList);

      var skName = document.createElement('input');
      skName.className = 'oc-input';
      skName.placeholder = 'Skill name (a-z, 0-9, -, _)';
      var skBody = document.createElement('textarea');
      skBody.className = 'oc-code-input oc-rules-input';
      skBody.placeholder = '# SKILL.md content';
      skBody.setAttribute('dir', 'auto');
      var skSave = document.createElement('button');
      skSave.type = 'button';
      skSave.className = 'oc-btn oc-btn-primary oc-btn-xs';
      skSave.textContent = 'Save Skill';
      skSave.addEventListener('click', function () {
        var nm = skName.value.trim();
        if (!nm) { toast('Skill name required', true); return; }
        client.engineAction('saveSkill', { name: nm, content: skBody.value }).then(function (res) {
          if (res && res.ok) {
            toast('Skill saved: ' + nm);
            loadSkillsList();
            client.reloadLocation().catch(function () {});
          } else {
            toast((res && res.error) || 'Failed to save skill', true);
          }
        }).catch(function (err) { toast('Save failed: ' + (err.message || err), true); });
      });
      skCard.appendChild(skName);
      skCard.appendChild(skBody);
      skCard.appendChild(skSave);
      pane.appendChild(skCard);

      var pgCard = document.createElement('div');
      pgCard.className = 'oc-card';
      pgCard.innerHTML = '<div class="oc-card-title">Paragrav Skills (read-only)</div>';
      var pgList = document.createElement('div');
      pgList.className = 'oc-skill-list';
      pgCard.appendChild(pgList);
      pane.appendChild(pgCard);

      function loadSkillsList() {
        client.engineAction('listSkills', {}).then(function (res) {
          sList.innerHTML = '';
          pgList.innerHTML = '';
          var ocList = (res && Array.isArray(res.openCodeSkills)) ? res.openCodeSkills : [];
          if (ocList.length === 0) {
            var e1 = document.createElement('div');
            e1.className = 'oc-card-desc';
            e1.textContent = 'No custom OpenCode skills yet.';
            sList.appendChild(e1);
          }
          ocList.forEach(function (sk) {
            var row = document.createElement('button');
            row.type = 'button';
            row.className = 'oc-ws-row';
            row.textContent = sk.name;
            row.addEventListener('click', function () {
              skName.value = sk.name;
              toast('Selected skill ' + sk.name + ' (use opencode.json or panel to edit)');
            });
            sList.appendChild(row);
          });
          var pg = (res && Array.isArray(res.paragravSkills)) ? res.paragravSkills : [];
          if (pg.length === 0) {
            var e2 = document.createElement('div');
            e2.className = 'oc-card-desc';
            e2.textContent = 'No Paragrav skills found.';
            pgList.appendChild(e2);
          }
          pg.forEach(function (sk) {
            var d = document.createElement('div');
            d.className = 'oc-card-desc';
            d.textContent = '• ' + sk.name;
            pgList.appendChild(d);
          });
        }).catch(function () {});
      }
      loadSkillsList();
    }

    function renderPluginsSettings() {
      var pane = document.getElementById('oc-set-plugins');
      if (!pane) return;
      pane.innerHTML = '';

      var reloadCard = document.createElement('div');
      reloadCard.className = 'oc-card';
      var rHead = document.createElement('div');
      rHead.className = 'oc-card-title';
      rHead.textContent = 'OpenCode Runtime State';
      var rDesc = document.createElement('div');
      rDesc.className = 'oc-card-desc';
      rDesc.textContent = 'Reload MCP servers, plugins, and skills in OpenCode immediately.';
      var reloadBtn = document.createElement('button');
      reloadBtn.type = 'button';
      reloadBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      reloadBtn.textContent = 'Reload OpenCode State';
      reloadBtn.addEventListener('click', function () {
        client.reloadLocation().then(function () {
          toast('OpenCode state reloaded');
        }).catch(function (err) { toast('Reload failed: ' + (err.message || err), true); });
      });
      reloadCard.appendChild(rHead);
      reloadCard.appendChild(rDesc);
      reloadCard.appendChild(reloadBtn);
      pane.appendChild(reloadCard);

      var lspCard = document.createElement('div');
      lspCard.className = 'oc-card';
      lspCard.innerHTML = '<div class="oc-card-title">LSP Servers</div>';
      var lspHost = document.createElement('div');
      lspCard.appendChild(lspHost);
      pane.appendChild(lspCard);

      var fmtCard = document.createElement('div');
      fmtCard.className = 'oc-card';
      fmtCard.innerHTML = '<div class="oc-card-title">Formatters</div>';
      var fmtHost = document.createElement('div');
      fmtCard.appendChild(fmtHost);
      pane.appendChild(fmtCard);

      var plugCard = document.createElement('div');
      plugCard.className = 'oc-card';
      plugCard.innerHTML = '<div class="oc-card-title">Plugins</div>';
      var plugHost = document.createElement('div');
      plugCard.appendChild(plugHost);
      pane.appendChild(plugCard);

      client.getLspStatus().then(function (list) {
        lspHost.innerHTML = '';
        if (!Array.isArray(list) || list.length === 0) {
          lspHost.textContent = 'No LSP servers reported.';
          return;
        }
        list.forEach(function (item) {
          var d = document.createElement('div');
          d.className = 'oc-card-desc';
          d.textContent = (item.name || item.id || 'LSP') + ' — ' + (item.status || (item.running ? 'running' : 'idle'));
          lspHost.appendChild(d);
        });
      }).catch(function () { lspHost.textContent = 'LSP status unavailable.'; });

      client.getFormatterStatus().then(function (list) {
        fmtHost.innerHTML = '';
        if (!Array.isArray(list) || list.length === 0) {
          fmtHost.textContent = 'No formatters reported.';
          return;
        }
        list.forEach(function (item) {
          var d = document.createElement('div');
          d.className = 'oc-card-desc';
          d.textContent = (item.name || item.id || 'Formatter') + ' — ' + (item.status || 'ready');
          fmtHost.appendChild(d);
        });
      }).catch(function () { fmtHost.textContent = 'Formatter status unavailable.'; });

      client.engineAction('listPlugins', {}).then(function (res) {
        plugHost.innerHTML = '';
        var ocP = (res && Array.isArray(res.openCodePlugins)) ? res.openCodePlugins : [];
        var pgP = (res && Array.isArray(res.paragravPlugins)) ? res.paragravPlugins : [];
        var oh = document.createElement('div');
        oh.className = 'oc-card-desc';
        oh.textContent = 'OpenCode plugins: ' + (ocP.length ? ocP.join(', ') : 'none configured');
        plugHost.appendChild(oh);
        var ph = document.createElement('div');
        ph.className = 'oc-card-desc';
        ph.textContent = 'Paragrav plugins: ' + (pgP.length ? pgP.join(', ') : 'none installed');
        plugHost.appendChild(ph);
      }).catch(function () { plugHost.textContent = 'Plugin list unavailable.'; });
    }

    function enhanceMcpPane() {
      var pane = document.getElementById('oc-set-mcp');
      if (!pane) return;
      var existing = document.getElementById('oc-mcp-sync-actions');
      if (existing) {
        if (pane.firstChild !== existing) pane.insertBefore(existing, pane.firstChild);
        return;
      }
      var row = document.createElement('div');
      row.id = 'oc-mcp-sync-actions';
      row.className = 'oc-perm-actions';
      var syncBtn = document.createElement('button');
      syncBtn.type = 'button';
      syncBtn.className = 'oc-btn oc-btn-primary oc-btn-xs';
      syncBtn.textContent = 'Sync from Paragrav';
      syncBtn.addEventListener('click', function () {
        client.engineAction('syncConfig', {}).then(function (res) {
          toast(res && res.ok ? 'Synced MCP from Paragrav' : 'Sync failed', !(res && res.ok));
          client.reloadLocation().catch(function () {});
          if (typeof opts.onRefreshMcp === 'function') opts.onRefreshMcp();
        });
      });
      var impBtn = document.createElement('button');
      impBtn.type = 'button';
      impBtn.className = 'oc-btn oc-btn-xs';
      impBtn.textContent = 'Import to Paragrav';
      impBtn.addEventListener('click', function () {
        client.engineAction('importMcp', {}).then(function (res) {
          if (res && res.ok) {
            toast('Imported ' + (res.imported || 0) + ' MCP server(s) to Paragrav');
          } else {
            toast((res && res.error) || 'Import failed', true);
          }
        }).catch(function (err) { toast('Import failed: ' + (err.message || err), true); });
      });
      row.appendChild(syncBtn);
      row.appendChild(impBtn);
      pane.insertBefore(row, pane.firstChild);
    }

    function refreshFreshFileListBadges() {
      applyFileBadges();
    }

    return {
      currentWorkspace: currentWorkspace,
      openSwitcher: openSwitcher,
      refreshVcsMeta: refreshVcsMeta,
      applyFileBadges: applyFileBadges,
      renderSkillsSettings: renderSkillsSettings,
      renderPluginsSettings: renderPluginsSettings,
      enhanceMcpPane: enhanceMcpPane,
      refreshFreshFileListBadges: refreshFreshFileListBadges,
    };
  }

  global.OCWorkspace = { create: createWorkspacePanel };
})(window);
