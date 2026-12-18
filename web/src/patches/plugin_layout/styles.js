/**
 * patches/plugin_layout/styles.js - Responsive layout fixes for Plugin &
 * Customizations views (OAuth/API key provider cards, Scopes/Domains/Usage
 * rows, Signed-in accounts, MCP server auth rows, Cloud connections, and
 * Plugin Detail headers/callouts).
 *
 * First fragment of patches/plugin_layout.js: owns CSS generation and style
 * tag installation. Uses layout-only rules (no hardcoded colors) so both
 * light and dark Paragrav themes remain intact.
 */
'use strict';

var PLUGIN_LAYOUT_STYLE_ID = 'agy-plugin-layout-styles';

function getPluginLayoutCss() {
  return [
    '/* === Plugin / Customizations Accounts cards (all viewports) === */',
    '/* Upstream uses `min-w-0 flex-1` (flex-basis: 0%, min-width: 0) inside',
    '   `flex flex-wrap items-center gap-3`, which prevents wrapping when controls',
    '   (e.g. Paste code + Submit) sit beside the info column and crushes the info',
    '   column to a few characters wide. Give the info column a realistic flex',
    '   basis so wide desktop stays side-by-side while narrow containers wrap. */',
    'section[aria-label="Accounts"] div.flex.flex-wrap > div.min-w-0.flex-1,',
    '.agy-pl-accounts-section div.flex.flex-wrap > div.min-w-0.flex-1 {',
    '  flex: 1 1 260px !important;',
    '  min-width: min(100%, 260px) !important;',
    '  max-width: 100% !important;',
    '}',
    'section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] > li > div.min-w-0.flex-1,',
    '.agy-pl-accounts-section .agy-pl-signed-in-list > li > div.min-w-0.flex-1 {',
    '  flex: 1 1 180px !important;',
    '  min-width: min(100%, 180px) !important;',
    '  max-width: 100% !important;',
    '}',
    'section[aria-label="Accounts"] div.min-w-0.flex-1 > div.flex.items-center.gap-2,',
    '.agy-pl-accounts-section div.min-w-0.flex-1 > div.flex.items-center.gap-2 {',
    '  flex-wrap: wrap !important;',
    '}',
    'section[aria-label="Accounts"] div.flex.flex-wrap > div.flex.items-center.gap-2,',
    'section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] > li > div.flex.items-center.gap-2,',
    'section[aria-label="Accounts"] > div > div > div.flex.items-center.gap-2,',
    '.agy-pl-accounts-section div.flex.flex-wrap > div.flex.items-center.gap-2,',
    '.agy-pl-accounts-section .agy-pl-signed-in-list > li > div.flex.items-center.gap-2,',
    '.agy-pl-accounts-section > div > div > div.flex.items-center.gap-2 {',
    '  flex-wrap: wrap !important;',
    '  max-width: 100% !important;',
    '  min-width: 0 !important;',
    '}',
    'section[aria-label="Accounts"] input[type="text"],',
    'section[aria-label="Accounts"] input[type="password"],',
    '.agy-pl-accounts-section input[type="text"],',
    '.agy-pl-accounts-section input[type="password"] {',
    '  min-width: 0 !important;',
    '  max-width: 100% !important;',
    '  box-sizing: border-box !important;',
    '}',
    'section[aria-label="Accounts"] ul:not([aria-label]) li.break-all,',
    '.agy-pl-accounts-section ul:not([aria-label]) li.break-all {',
    '  overflow-wrap: anywhere !important;',
    '  word-break: normal !important;',
    '  line-height: 1.45 !important;',
    '}',
    'section[aria-label="Accounts"] p,',
    '.agy-pl-accounts-section p {',
    '  overflow-wrap: break-word;',
    '}',
    '',
    '/* === MCP Server auth & error rows (all viewports) === */',
    '[data-testid="mcp-server-browser-sign-in"] {',
    '  flex-wrap: wrap !important;',
    '}',
    '[data-testid="mcp-server-browser-sign-in"] > span.flex-1 {',
    '  flex: 1 1 180px !important;',
    '  min-width: min(100%, 180px) !important;',
    '}',
    '[data-testid="mcp-server-row"] > div.flex.items-center.gap-2 {',
    '  flex-wrap: wrap !important;',
    '}',
    '[data-testid="mcp-server-row"] > div.flex.items-center.gap-2 > input {',
    '  flex: 1 1 160px !important;',
    '  min-width: 0 !important;',
    '  width: auto !important;',
    '  max-width: 100% !important;',
    '  box-sizing: border-box !important;',
    '}',
    '[data-testid="mcp-server-row"] > div.flex.items-center.gap-2 > button {',
    '  flex-shrink: 0 !important;',
    '}',
    '[data-testid="mcp-server-row"] > div.flex.flex-wrap > div.min-w-0.flex-1 {',
    '  flex: 1 1 180px !important;',
    '  min-width: min(100%, 180px) !important;',
    '}',
    '',
    '/* === v2.42.0 Plugin Caution / Shell-Hook Modal, Needs-Review Badge & Auto-Updates Popover === */',
    '[data-testid="plugin-source-caution-modal"] {',
    '  max-width: 100%;',
    '  min-width: 0;',
    '  box-sizing: border-box;',
    '}',
    '[data-testid="plugin-hooks-caution-list"] {',
    '  max-width: 100%;',
    '  -webkit-overflow-scrolling: touch;',
    '  overscroll-behavior: contain;',
    '}',
    '[data-testid="plugin-hooks-caution-list"] code,',
    '[data-testid="plugin-hooks-caution-list"] pre {',
    '  max-width: 100%;',
    '  box-sizing: border-box;',
    '  -webkit-overflow-scrolling: touch;',
    '}',
    '[data-testid="customization-needs-review-badge"] {',
    '  max-width: 100%;',
    '  white-space: nowrap;',
    '}',
    '[data-testid="plugin-auth-scopes-toggle"] {',
    '  max-width: 100%;',
    '  text-align: start;',
    '}',
    '[data-testid="plugin-updates-popover"] {',
    '  max-width: calc(100vw - 24px);',
    '  box-sizing: border-box;',
    '}',
    '',
    '/* === Mobile narrow viewport refinements (<= 640px) === */',
    '@media (max-width: 640px) {',
    '  /* Reclaim excessive double horizontal padding (px-8 + px-4 = 96px) on',
    '     Plugin Detail pages so cards have comfortable mobile reading width.',
    '     Helper classes (.agy-pl-page-wrap / .agy-pl-detail-wrap / .agy-pl-title-row)',
    '     are synced via dom-scheduler so Chromium <105 never drops selector blocks. */',
    '  div.max-w-4xl.px-8.agy-pl-page-wrap {',
    '    padding-inline: 4px !important;',
    '    padding-left: 4px !important;',
    '    padding-right: 4px !important;',
    '    padding-top: 12px !important;',
    '    padding-bottom: 16px !important;',
    '  }',
    '',
    '  /* Stack Accounts provider info full-width above auth controls */',
    '  section[aria-label="Accounts"] div.flex.flex-wrap,',
    '  .agy-pl-accounts-section div.flex.flex-wrap {',
    '    align-items: flex-start !important;',
    '    row-gap: 10px !important;',
    '  }',
    '  section[aria-label="Accounts"] div.flex.flex-wrap > div.min-w-0.flex-1,',
    '  section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] > li > div.min-w-0.flex-1,',
    '  .agy-pl-accounts-section div.flex.flex-wrap > div.min-w-0.flex-1,',
    '  .agy-pl-accounts-section .agy-pl-signed-in-list > li > div.min-w-0.flex-1 {',
    '    flex: 1 1 100% !important;',
    '    width: 100% !important;',
    '    min-width: 0 !important;',
    '  }',
    '',
    '  /* Do not ellipsis-truncate Used for, Domains, or account emails on mobile */',
    '  section[aria-label="Accounts"] p.truncate,',
    '  section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] span.truncate,',
    '  .agy-pl-accounts-section p.truncate,',
    '  .agy-pl-accounts-section .agy-pl-signed-in-list span.truncate {',
    '    white-space: normal !important;',
    '    overflow: visible !important;',
    '    text-overflow: clip !important;',
    '    overflow-wrap: anywhere !important;',
    '    word-break: normal !important;',
    '  }',
    '  section[aria-label="Accounts"] ul:not([aria-label]),',
    '  .agy-pl-accounts-section ul:not([aria-label]) {',
    '    margin-left: 10px !important;',
    '    margin-top: 2px !important;',
    '  }',
    '',
    '  /* Full-width responsive auth code / secret / label input rows */',
    '  section[aria-label="Accounts"] div.flex.flex-wrap > div.flex.items-center.gap-2,',
    '  section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] > li > div.flex.items-center.gap-2,',
    '  section[aria-label="Accounts"] > div > div > div.flex.items-center.gap-2,',
    '  .agy-pl-accounts-section div.flex.flex-wrap > div.flex.items-center.gap-2,',
    '  .agy-pl-accounts-section .agy-pl-signed-in-list > li > div.flex.items-center.gap-2,',
    '  .agy-pl-accounts-section > div > div > div.flex.items-center.gap-2 {',
    '    flex: 1 1 100% !important;',
    '    width: 100% !important;',
    '  }',
    '  section[aria-label="Accounts"] input[type="text"],',
    '  section[aria-label="Accounts"] input[type="password"],',
    '  .agy-pl-accounts-section input[type="text"],',
    '  .agy-pl-accounts-section input[type="password"] {',
    '    flex: 1 1 140px !important;',
    '    width: auto !important;',
    '    min-width: 0 !important;',
    '    max-width: 100% !important;',
    '  }',
    '  section[aria-label="Accounts"] div.flex.flex-wrap > div.flex.items-center.gap-2 > button,',
    '  section[aria-label="Accounts"] ul[aria-label="Signed-in accounts"] > li > div.flex.items-center.gap-2 > button,',
    '  section[aria-label="Accounts"] > div > div > div.flex.items-center.gap-2 > button,',
    '  .agy-pl-accounts-section div.flex.flex-wrap > div.flex.items-center.gap-2 > button,',
    '  .agy-pl-accounts-section .agy-pl-signed-in-list > li > div.flex.items-center.gap-2 > button,',
    '  .agy-pl-accounts-section > div > div > div.flex.items-center.gap-2 > button {',
    '    flex-shrink: 0 !important;',
    '  }',
    '',
    '  /* MCP browser sign-in banner full-width text above action buttons */',
    '  [data-testid="mcp-server-browser-sign-in"] > span.flex-1 {',
    '    flex: 1 1 100% !important;',
    '  }',
    '',
    '  /* Cloud connection card */',
    '  [data-testid="plugin-connection-cloud"] > div.flex-1 {',
    '    min-width: min(100%, 150px) !important;',
    '  }',
    '  [data-testid="plugin-connection-cloud"] > div.flex-1 > div.truncate {',
    '    white-space: normal !important;',
    '    overflow: visible !important;',
    '    text-overflow: clip !important;',
    '    overflow-wrap: anywhere !important;',
    '  }',
    '  [data-testid="plugin-connection-cloud"] > div.flex-shrink-0 {',
    '    max-width: 100% !important;',
    '  }',
    '',
    '  /* Plugin Detail header (logo, title, badges, action buttons) */',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 > div.flex.items-center.justify-between.gap-3.min-w-0 {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 10px !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 > div.flex.items-center.justify-between.gap-3.min-w-0 > div.flex.items-center.gap-3.min-w-0 {',
    '    flex: 1 1 200px !important;',
    '    min-width: 0 !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 div.flex.items-center.gap-3.min-w-0.agy-pl-title-row {',
    '    flex-wrap: wrap !important;',
    '    gap: 6px !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 div.agy-pl-title-row > span.shrink-0 {',
    '    flex-wrap: wrap !important;',
    '    max-width: 100% !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 h1.truncate {',
    '    white-space: normal !important;',
    '    overflow: visible !important;',
    '    text-overflow: clip !important;',
    '    overflow-wrap: break-word !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 > div.flex.items-center.justify-between.gap-3.min-w-0 > div.flex-shrink-0,',
    '  div.w-full.px-4.agy-pl-detail-wrap > div.flex.flex-col.gap-3 > div.flex.items-center.justify-between.gap-3.min-w-0 > div.flex-shrink-0 > div.flex.items-center {',
    '    flex-wrap: wrap !important;',
    '    max-width: 100% !important;',
    '    margin-right: 0 !important;',
    '  }',
    '',
    '  /* Plugin cards: allow Needs-review / paused / setup badges to wrap cleanly beside title on narrow phones */',
    '  [data-testid="customization-card"] > div > div.min-w-0.flex-1 > div.flex.items-center {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 4px !important;',
    '  }',
    '  [data-testid="customization-card"] > div > div.flex-shrink-0 {',
    '    align-self: center;',
    '  }',
    '  /* Plugin Updates & Auto-Updates rows + Shell-Hook confirmation dialog footer */',
    '  [data-testid="plugin-updates-row"],',
    '  [data-testid="plugin-auto-updates-row"] {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 6px !important;',
    '  }',
    '  [data-testid="plugin-source-caution-modal"] > div.flex.flex-wrap.items-center.justify-end {',
    '    gap: 8px !important;',
    '  }',
    '',
    '  /* Plugin Detail callouts & remote account rows */',
    '  div.w-full.px-4.agy-pl-detail-wrap div.p-3.rounded-md.border.flex.items-center.justify-between.gap-3 {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 8px !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap div.p-3.rounded-md.border.flex.items-center.justify-between.gap-3 > div.flex.items-center.gap-2 {',
    '    flex: 1 1 200px !important;',
    '    min-width: 0 !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap div.p-3.rounded-md.border.flex.flex-col.gap-2 > div.flex.items-center.justify-between.gap-3.min-w-0 {',
    '    flex-wrap: wrap !important;',
    '    row-gap: 8px !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap div.p-3.rounded-md.border.flex.flex-col.gap-2 > div.flex.items-center.justify-between.gap-3.min-w-0 > div.flex.items-center.gap-2.min-w-0 {',
    '    flex: 1 1 180px !important;',
    '    flex-wrap: wrap !important;',
    '  }',
    '  div.w-full.px-4.agy-pl-detail-wrap div.p-3.rounded-md.border.flex.flex-col.gap-2 > div.flex.items-center.justify-between.gap-3.min-w-0 > div.flex.items-center.gap-2.flex-shrink-0 {',
    '    flex-wrap: wrap !important;',
    '    max-width: 100% !important;',
    '  }',
    '',
    '  /* Context Providers & Permissions rows */',
    '  [data-testid="plugin-context-provider-list"] div.flex.items-center.justify-between.gap-2 {',
    '    flex-wrap: wrap !important;',
    '  }',
    '  [data-testid="plugin-permission-default-row"] {',
    '    white-space: normal !important;',
    '    overflow: visible !important;',
    '    text-overflow: clip !important;',
    '    overflow-wrap: anywhere !important;',
    '  }',
    '}'
  ].join('\n');
}

function installPluginLayoutStyles(doc) {
  if (!doc) return false;
  if (typeof doc.getElementById === 'function' && doc.getElementById(PLUGIN_LAYOUT_STYLE_ID)) {
    return false;
  }
  if (typeof doc.querySelector === 'function' && doc.querySelector('style[data-agy="plugin-layout-fixes"]')) {
    return false;
  }
  var host = doc.head || doc.documentElement;
  if (!host || typeof doc.createElement !== 'function') return false;
  var style = doc.createElement('style');
  style.id = PLUGIN_LAYOUT_STYLE_ID;
  style.setAttribute('data-agy', 'plugin-layout-fixes');
  style.textContent = getPluginLayoutCss();
  host.appendChild(style);
  return true;
}

var PL_PAGE_INNER_SEL = '#plugin-detail-tabpanel, section[aria-label="Accounts"], section[aria-label="Connections"], .agy-pl-accounts-section, .agy-pl-connections-section, [data-testid="plugin-connection-cloud"]';
var PL_DETAIL_INNER_SEL = '#plugin-detail-tabpanel, section[aria-label="Connections"], .agy-pl-connections-section';

function getPlI18nSet(englishFallbacks, ids) {
  var set = {};
  for (var i = 0; i < englishFallbacks.length; i++) set[englishFallbacks[i]] = true;
  try {
    if (typeof window !== 'undefined' && window.chrome && window.chrome.i18n &&
        typeof window.chrome.i18n.getMessage === 'function') {
      for (var j = 0; j < ids.length; j++) {
        var msg = String(window.chrome.i18n.getMessage(ids[j]) || '').trim();
        if (msg) set[msg] = true;
      }
    }
  } catch (_) {}
  return set;
}

function syncPluginLayoutClasses(doc) {
  if (!doc || typeof doc.querySelectorAll !== 'function') return 0;
  var tagged = 0;
  try {
    var acctLabels = getPlI18nSet(['Accounts'], ['1310208381104712286', '498604761972724125', '6510576530472642152']);
    var connLabels = getPlI18nSet(['Connections'], ['5601943959955104026', '6968623623862395638']);
    var signedInLabels = getPlI18nSet(['Signed-in accounts'], ['6571637480718417556']);
    var sections = doc.querySelectorAll('section[aria-label]');
    for (var si = 0; si < sections.length; si++) {
      var sec = sections[si];
      if (!sec || !sec.classList || typeof sec.getAttribute !== 'function') continue;
      var lbl = (sec.getAttribute('aria-label') || '').trim();
      if (acctLabels[lbl]) {
        sec.classList.add('agy-pl-accounts-section');
        var lists = typeof sec.querySelectorAll === 'function' ? sec.querySelectorAll('ul[aria-label]') : [];
        for (var li = 0; li < lists.length; li++) {
          var ul = lists[li];
          if (ul && ul.classList && typeof ul.getAttribute === 'function' && signedInLabels[(ul.getAttribute('aria-label') || '').trim()]) {
            ul.classList.add('agy-pl-signed-in-list');
          }
        }
      } else {
        sec.classList.remove('agy-pl-accounts-section');
      }
      if (connLabels[lbl]) {
        sec.classList.add('agy-pl-connections-section');
      } else {
        sec.classList.remove('agy-pl-connections-section');
      }
    }
    var pages = doc.querySelectorAll('div.max-w-4xl.px-8, .agy-pl-page-wrap');
    for (var i = 0; i < pages.length; i++) {
      var p = pages[i];
      if (!p || !p.classList) continue;
      var hasInner = typeof p.querySelector === 'function' && Boolean(p.querySelector(PL_PAGE_INNER_SEL));
      if (hasInner) {
        p.classList.add('agy-pl-page-wrap');
        tagged++;
      } else {
        p.classList.remove('agy-pl-page-wrap');
      }
    }
    var details = doc.querySelectorAll('div.w-full.px-4, .agy-pl-detail-wrap');
    for (var j = 0; j < details.length; j++) {
      var d = details[j];
      if (!d || !d.classList) continue;
      var hasDetail = typeof d.querySelector === 'function' && Boolean(d.querySelector(PL_DETAIL_INNER_SEL));
      if (hasDetail) {
        d.classList.add('agy-pl-detail-wrap');
        tagged++;
        var headings = typeof d.querySelectorAll === 'function' ? d.querySelectorAll('h1') : [];
        for (var h = 0; h < headings.length; h++) {
          var h1Parent = headings[h] && headings[h].parentElement;
          if (h1Parent && h1Parent.classList) {
            h1Parent.classList.add('agy-pl-title-row');
          }
        }
      } else {
        d.classList.remove('agy-pl-detail-wrap');
        if (typeof d.querySelectorAll === 'function') {
          var staleRows = d.querySelectorAll('.agy-pl-title-row');
          for (var s = 0; s < staleRows.length; s++) {
            if (staleRows[s] && staleRows[s].classList) staleRows[s].classList.remove('agy-pl-title-row');
          }
        }
      }
    }
  } catch (_) {}
  return tagged;
}
