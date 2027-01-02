/**
 * patches/ambient_theme/settings-ui.js - Native-styled "Ambient Glass" custom
 * theme customizer card mounted inside Settings -> Appearance across Android,
 * Windows Desktop, and Remote Desktop sessions.
 */
'use strict';

var _ambientSettingsSyncTimer = 0;

function ambientIsAppearanceScreenOpen(doc) {
  if (!doc || typeof doc.querySelector !== 'function') return null;
  var scroller = doc.querySelector('[data-testid="settings-main-scroller"]');
  if (!scroller) return null;

  var themeSection = scroller.querySelector('#theme, #appearance-contrast, #appearance-font, #theme-dark-preset, #theme-light-preset');
  if (themeSection) {
    return { scroller: scroller, anchor: scroller.querySelector('#theme') || themeSection };
  }
  return null;
}

function ambientUpdateCardUi(cardRoot, state) {
  if (!cardRoot) return;
  var s = ambientNormalizeState(state);
  var pal = ambientDerivePalette(s.color);
  var glass = AMBIENT_GLASS_LEVELS[s.glass] || AMBIENT_GLASS_LEVELS.balanced;
  var glow = AMBIENT_GLOW_LEVELS[s.glow] || AMBIENT_GLOW_LEVELS.rich;

  var sw = cardRoot.querySelector('[data-testid="ambient-glass-toggle"]');
  if (sw) {
    sw.setAttribute('aria-checked', s.enabled ? 'true' : 'false');
  }

  var breatheSw = cardRoot.querySelector('[data-testid="ambient-glass-breathe-toggle"]');
  if (breatheSw) {
    breatheSw.setAttribute('aria-checked', s.breathe ? 'true' : 'false');
  }

  var preview = cardRoot.querySelector('[data-testid="ambient-glass-preview"]');
  if (preview) {
    var isLight = s.mode === 'light';
    var previewGlow = preview.querySelector('.agy-amb-preview-glow');
    var glowBg = isLight
      ? (
        'radial-gradient(64% 62% at 86% 84%, rgba(' + pal.baseRgb + ', ' + (glow.primaryAlpha * 0.44).toFixed(3) + ') 0%, ' +
        'rgba(' + pal.baseRgb + ', ' + (glow.secondaryAlpha * 0.40).toFixed(3) + ') 46%, rgba(246, 248, 252, 0) 100%), ' +
        'radial-gradient(125% 110% at 86% 84%, rgba(' + pal.baseRgb + ', ' + (glow.secondaryAlpha * 0.36).toFixed(3) + ') 0%, ' +
        'rgba(' + pal.baseRgb + ', ' + (glow.tertiaryAlpha * 0.34).toFixed(3) + ') 44%, rgba(246, 248, 252, 0) 80%)'
      )
      : (
        'radial-gradient(64% 62% at 86% 84%, rgba(' + pal.baseRgb + ', ' + glow.primaryAlpha + ') 0%, ' +
        'rgba(' + pal.bloomRgb + ', ' + glow.secondaryAlpha + ') 44%, rgba(2, 3, 8, 0) 100%), ' +
        'radial-gradient(125% 110% at 86% 84%, rgba(' + pal.baseRgb + ', ' + glow.secondaryAlpha + ') 0%, ' +
        'rgba(' + pal.bloomRgb + ', ' + glow.tertiaryAlpha + ') 42%, rgba(2, 3, 8, 0) 80%)'
      );
    var baseGrad = isLight
      ? 'linear-gradient(148deg, #F6F8FC 0%, #F6F8FC 48%, #EEF2F9 100%)'
      : 'linear-gradient(148deg, #03050C 0%, #03050C 48%, #050814 100%)';
    preview.setAttribute('data-mode', s.mode);
    preview.style.backgroundColor = isLight ? '#F6F8FC' : '#03050C';
    preview.style.backgroundImage = baseGrad;
    preview.style.borderColor = isLight ? 'rgba(15, 23, 42, 0.12)' : 'rgba(255, 255, 255, 0.14)';
    if (previewGlow) {
      previewGlow.style.backgroundImage = glowBg;
      previewGlow.setAttribute('data-breathing', (s.enabled && s.breathe) ? 'true' : 'false');
    } else {
      preview.style.backgroundImage = glowBg + ', ' + baseGrad;
    }
    var pCard = preview.querySelector('.agy-amb-preview-card');
    if (pCard) {
      pCard.style.backgroundColor = isLight
        ? ('rgba(255, 255, 255, ' + Math.min(0.84, glass.cardAlpha + 0.24).toFixed(2) + ')')
        : ('rgba(12, 15, 24, ' + glass.cardAlpha + ')');
      pCard.style.backgroundImage = isLight
        ? 'linear-gradient(160deg, rgba(255,255,255,0.62) 0%, rgba(255,255,255,0.16) 40%, rgba(255,255,255,0) 100%)'
        : ('linear-gradient(160deg, rgba(255,255,255,' + glass.sheenTopAlpha + ') 0%, rgba(255,255,255,0.022) 38%, rgba(255,255,255,0) 100%)');
      pCard.style.borderColor = isLight
        ? ('rgba(15, 23, 42, ' + glass.borderAlpha + ')')
        : ('rgba(255, 255, 255, ' + glass.borderAlpha + ')');
    }
    var orbs = preview.querySelectorAll('.agy-amb-preview-orb');
    for (var o = 0; o < orbs.length; o++) {
      orbs[o].style.backgroundColor = isLight
        ? 'rgba(255, 255, 255, 0.68)'
        : ('rgba(255, 255, 255, ' + glass.pillAlpha + ')');
      orbs[o].style.borderColor = isLight ? 'rgba(15, 23, 42, 0.14)' : 'rgba(255, 255, 255, 0.22)';
    }
  }

  var modeBtns = cardRoot.querySelectorAll('[data-agy-amb-mode]');
  for (var m = 0; m < modeBtns.length; m++) {
    modeBtns[m].setAttribute(
      'aria-pressed',
      modeBtns[m].getAttribute('data-agy-amb-mode') === s.mode ? 'true' : 'false'
    );
  }

  var swatches = cardRoot.querySelectorAll('[data-agy-amb-preset]');
  for (var i = 0; i < swatches.length; i++) {
    var presetHex = swatches[i].getAttribute('data-agy-amb-preset');
    swatches[i].setAttribute('aria-pressed', presetHex === s.color ? 'true' : 'false');
  }

  var colorPicker = cardRoot.querySelector('[data-testid="ambient-glass-color-picker"]');
  if (colorPicker && colorPicker.value.toUpperCase() !== s.color) {
    colorPicker.value = s.color;
  }

  var hexInput = cardRoot.querySelector('[data-testid="ambient-glass-hex-input"]');
  if (hexInput && docActiveEl(cardRoot.ownerDocument) !== hexInput) {
    hexInput.value = s.color;
  }

  var glassBtns = cardRoot.querySelectorAll('[data-agy-amb-glass]');
  for (var g = 0; g < glassBtns.length; g++) {
    glassBtns[g].setAttribute(
      'aria-pressed',
      glassBtns[g].getAttribute('data-agy-amb-glass') === s.glass ? 'true' : 'false'
    );
  }

  var glowBtns = cardRoot.querySelectorAll('[data-agy-amb-glow]');
  for (var w = 0; w < glowBtns.length; w++) {
    glowBtns[w].setAttribute(
      'aria-pressed',
      glowBtns[w].getAttribute('data-agy-amb-glow') === s.glow ? 'true' : 'false'
    );
  }

  var resetBtn = cardRoot.querySelector('[data-testid="ambient-glass-reset"]');
  if (resetBtn) {
    var isCustom =
      s.color !== AMBIENT_DEFAULT_STATE.color ||
      s.glass !== AMBIENT_DEFAULT_STATE.glass ||
      s.glow !== AMBIENT_DEFAULT_STATE.glow ||
      s.mode !== AMBIENT_DEFAULT_STATE.mode ||
      s.breathe !== AMBIENT_DEFAULT_STATE.breathe;
    resetBtn.style.display = isCustom ? '' : 'none';
  }
}

function docActiveEl(doc) {
  try { return doc ? doc.activeElement : null; } catch (_) { return null; }
}

function ambientParseLiteBool(val) {
  if (val === true || val === 'true' || val === '1' || val === 1) return true;
  if (val === false || val === 'false' || val === '0' || val === 0) return false;
  return null;
}

function ambientReadLiteMotion(doc) {
  try {
    if (typeof window !== 'undefined' &&
        typeof window.__agLiteMotionEnabled === 'function' &&
        !window.__agLiteMotionEnabled.__ambientFallback) {
      return Boolean(window.__agLiteMotionEnabled());
    }
  } catch (_) {}
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  try {
    if (targetDoc && targetDoc.documentElement && typeof targetDoc.documentElement.getAttribute === 'function') {
      if (targetDoc.documentElement.getAttribute(AMBIENT_LITE_PERF_ATTR) === AMBIENT_LITE_PERF_VALUE) {
        return true;
      }
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_LITE_MOTION__ === 'boolean') {
      return window.__AG_LITE_MOTION__;
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      return ambientParseLiteBool(window.localStorage.getItem(AMBIENT_LITE_STORAGE_KEY)) === true;
    }
  } catch (_) {}
  return false;
}

function ambientWriteLiteMotion(enabled, doc, opts) {
  var next = Boolean(enabled);
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  try {
    if (typeof window !== 'undefined' && typeof window.__agSetLiteMotionEnabled === 'function' &&
        !window.__agSetLiteMotionEnabled.__ambientFallback) {
      var res = Boolean(window.__agSetLiteMotionEnabled(next, opts));
      if (typeof ambientSyncAiActivityTracker === 'function') {
        ambientSyncAiActivityTracker(targetDoc);
      }
      return res;
    }
  } catch (_) {}

  var prev = ambientReadLiteMotion(targetDoc);
  try {
    if (typeof window !== 'undefined') {
      window.__AG_LITE_MOTION__ = next;
      if ((!opts || opts.persist !== false) && window.localStorage) {
        window.localStorage.setItem(AMBIENT_LITE_STORAGE_KEY, next ? 'true' : 'false');
      }
    }
  } catch (_) {}
  if (targetDoc && targetDoc.documentElement) {
    try {
      if (next) {
        targetDoc.documentElement.setAttribute(AMBIENT_LITE_PERF_ATTR, AMBIENT_LITE_PERF_VALUE);
      } else {
        targetDoc.documentElement.removeAttribute(AMBIENT_LITE_PERF_ATTR);
      }
    } catch (_) {}
  }
  if (typeof ambientSyncAiActivityTracker === 'function') {
    ambientSyncAiActivityTracker(targetDoc);
  }
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
      var ev = typeof CustomEvent === 'function'
        ? new CustomEvent(AMBIENT_LITE_EVENT_NAME, { detail: { enabled: next, previous: prev } })
        : { type: AMBIENT_LITE_EVENT_NAME, detail: { enabled: next, previous: prev } };
      window.dispatchEvent(ev);
    }
  } catch (_) {}
  return next;
}

function ambientUpdatePerfCardUi(perfRoot, doc) {
  if (!perfRoot) return;
  var sw = perfRoot.querySelector('[data-testid="lite-motion-toggle"]');
  if (sw) {
    sw.setAttribute('aria-checked', ambientReadLiteMotion(doc) ? 'true' : 'false');
  }
}

function ambientBuildPerfSettingsCard(doc) {
  var wrap = doc.createElement('section');
  wrap.id = AMBIENT_PERF_CARD_ID;
  wrap.setAttribute('data-testid', 'lite-motion-settings-section');
  wrap.setAttribute('data-agy-perf-settings', '1');

  var title = doc.createElement('h3');
  title.className = 'agy-amb-section-title';
  title.textContent = ambientText('Performance & Motion', 'Performa & Animasi');
  wrap.appendChild(title);

  var card = doc.createElement('div');
  card.className = 'agy-amb-card';
  wrap.appendChild(card);

  var row = doc.createElement('div');
  row.className = 'agy-amb-row';
  row.setAttribute('data-testid', 'lite-motion-setting-row');

  var copy = doc.createElement('div');
  copy.className = 'agy-amb-row-copy';
  var lbl = doc.createElement('div');
  lbl.className = 'agy-amb-row-label';
  lbl.textContent = ambientText('Lite Motion Mode', 'Mode Performa Ringan');
  var desc = doc.createElement('div');
  desc.className = 'agy-amb-row-desc';
  desc.textContent = ambientText(
    'Disable backdrop blur, decorative shimmers, and breathing glow while using ultra-fast GPU transitions for smoother low-overhead rendering',
    'Nonaktifkan blur kaca, shimmer dekoratif, dan cahaya bernapas dengan transisi GPU super cepat untuk performa lebih ringan'
  );
  copy.appendChild(lbl);
  copy.appendChild(desc);

  var sw = doc.createElement('button');
  sw.type = 'button';
  sw.className = 'agy-amb-switch';
  sw.setAttribute('role', 'switch');
  sw.setAttribute('data-testid', 'lite-motion-toggle');
  sw.setAttribute('aria-label', ambientText('Enable Lite Motion performance mode', 'Aktifkan Mode Performa Ringan'));
  var knob = doc.createElement('span');
  knob.className = 'agy-amb-switch-knob';
  sw.appendChild(knob);
  sw.addEventListener('click', function () {
    var next = !ambientReadLiteMotion(doc);
    ambientWriteLiteMotion(next, doc);
    ambientUpdatePerfCardUi(wrap, doc);
  });

  row.appendChild(copy);
  row.appendChild(sw);
  card.appendChild(row);

  ambientUpdatePerfCardUi(wrap, doc);
  return wrap;
}

function ambientMountPerfSettingsCard(doc, ambientCardEl, fallbackContainer) {
  if (!doc) return null;
  var existingPerf = doc.getElementById(AMBIENT_PERF_CARD_ID);
  if (existingPerf) {
    ambientUpdatePerfCardUi(existingPerf, doc);
    return existingPerf;
  }
  var perfEl = ambientBuildPerfSettingsCard(doc);
  var host = (ambientCardEl && ambientCardEl.parentNode) ? ambientCardEl.parentNode : fallbackContainer;
  if (!host) return null;
  if (ambientCardEl && ambientCardEl.parentNode === host && ambientCardEl.nextSibling &&
      typeof host.insertBefore === 'function') {
    host.insertBefore(perfEl, ambientCardEl.nextSibling);
  } else {
    host.appendChild(perfEl);
  }
  return perfEl;
}

function ambientParseBarPosition(val) {
  if (val === null || val === undefined) return 'top';
  return String(val).trim().toLowerCase() === 'bottom' ? 'bottom' : 'top';
}

function ambientReadBarPosition(doc) {
  try {
    if (typeof window !== 'undefined' &&
        typeof window.__agGetBarPosition === 'function') {
      return ambientParseBarPosition(window.__agGetBarPosition());
    }
  } catch (_) {}
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  try {
    if (targetDoc && targetDoc.documentElement && typeof targetDoc.documentElement.getAttribute === 'function') {
      var attr = targetDoc.documentElement.getAttribute(AMBIENT_BAR_POS_ATTR);
      if (attr !== null && attr !== undefined) {
        return ambientParseBarPosition(attr);
      }
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && typeof window.__AG_BAR_POSITION__ === 'string') {
      return ambientParseBarPosition(window.__AG_BAR_POSITION__);
    }
  } catch (_) {}
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      var stored = window.localStorage.getItem(AMBIENT_BAR_POS_STORAGE_KEY);
      if (stored !== null && stored !== undefined && String(stored).trim() !== '') {
        return ambientParseBarPosition(stored);
      }
    }
  } catch (_) {}
  return 'top';
}

function ambientWriteBarPosition(position, doc, opts) {
  var next = ambientParseBarPosition(position);
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  try {
    if (typeof window !== 'undefined' &&
        typeof window.__agSetBarPosition === 'function' &&
        !window.__agSetBarPosition.__ambientFallback) {
      return ambientParseBarPosition(window.__agSetBarPosition(next, opts));
    }
  } catch (_) {}

  var prev = ambientReadBarPosition(targetDoc);
  try {
    if (typeof window !== 'undefined') {
      window.__AG_BAR_POSITION__ = next;
      if ((!opts || opts.persist !== false) && window.localStorage) {
        window.localStorage.setItem(AMBIENT_BAR_POS_STORAGE_KEY, next);
      }
    }
  } catch (_) {}
  if (targetDoc && targetDoc.documentElement) {
    try {
      if (next === 'bottom') {
        targetDoc.documentElement.setAttribute(AMBIENT_BAR_POS_ATTR, 'bottom');
      } else {
        targetDoc.documentElement.removeAttribute(AMBIENT_BAR_POS_ATTR);
      }
    } catch (_) {}
  }
  try {
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
      var ev = typeof CustomEvent === 'function'
        ? new CustomEvent(AMBIENT_BAR_POS_EVENT_NAME, { detail: { position: next, previous: prev } })
        : { type: AMBIENT_BAR_POS_EVENT_NAME, detail: { position: next, previous: prev } };
      window.dispatchEvent(ev);
    }
  } catch (_) {}
  return next;
}

function ambientUpdateBarPosCardUi(cardRoot, doc) {
  if (!cardRoot) return;
  var current = ambientReadBarPosition(doc);
  var btns = cardRoot.querySelectorAll('[data-agy-bar-pos-opt]');
  for (var i = 0; i < btns.length; i++) {
    btns[i].setAttribute(
      'aria-pressed',
      btns[i].getAttribute('data-agy-bar-pos-opt') === current ? 'true' : 'false'
    );
  }
}

function ambientBuildBarPosSettingsCard(doc) {
  var wrap = doc.createElement('section');
  wrap.id = AMBIENT_BAR_POS_CARD_ID;
  wrap.setAttribute('data-testid', 'bar-position-settings-section');
  wrap.setAttribute('data-agy-bar-pos-settings', '1');

  var title = doc.createElement('h3');
  title.className = 'agy-amb-section-title';
  title.textContent = ambientText('Navigation & Layout', 'Navigasi & Tata Letak');
  wrap.appendChild(title);

  var card = doc.createElement('div');
  card.className = 'agy-amb-card';
  wrap.appendChild(card);

  var row = doc.createElement('div');
  row.className = 'agy-amb-row';
  row.setAttribute('data-testid', 'bar-position-setting-row');

  var copy = doc.createElement('div');
  copy.className = 'agy-amb-row-copy';
  var lbl = doc.createElement('div');
  lbl.className = 'agy-amb-row-label';
  lbl.textContent = ambientText('Bar Position', 'Posisi Bar');
  var desc = doc.createElement('div');
  desc.className = 'agy-amb-row-desc';
  desc.textContent = ambientText(
    'Place mobile header, drawer, and Settings bars at the top or bottom of the screen',
    'Pindahkan bar atas, header laci, dan bar Pengaturan di mobile ke atas atau bawah layar'
  );
  copy.appendChild(lbl);
  copy.appendChild(desc);

  var seg = doc.createElement('div');
  seg.className = 'agy-amb-seg';
  seg.setAttribute('role', 'group');
  seg.setAttribute('aria-label', ambientText('Bar position', 'Posisi bar'));

  var options = [
    { id: 'top', labelEn: 'Top', labelId: 'Atas' },
    { id: 'bottom', labelEn: 'Bottom', labelId: 'Bawah' }
  ];
  for (var i = 0; i < options.length; i++) {
    (function (opt) {
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-amb-seg-btn';
      b.setAttribute('data-agy-bar-pos-opt', opt.id);
      b.setAttribute('data-testid', 'bar-position-' + opt.id);
      b.textContent = ambientText(opt.labelEn, opt.labelId);
      b.addEventListener('click', function () {
        ambientWriteBarPosition(opt.id, doc);
        ambientUpdateBarPosCardUi(wrap, doc);
      });
      seg.appendChild(b);
    })(options[i]);
  }

  row.appendChild(copy);
  row.appendChild(seg);
  card.appendChild(row);

  ambientUpdateBarPosCardUi(wrap, doc);
  return wrap;
}

function ambientMountBarPosSettingsCard(doc, perfCardEl, fallbackContainer) {
  if (!doc) return null;
  var existingBarPos = doc.getElementById(AMBIENT_BAR_POS_CARD_ID);
  if (existingBarPos) {
    ambientUpdateBarPosCardUi(existingBarPos, doc);
    return existingBarPos;
  }
  var barPosEl = ambientBuildBarPosSettingsCard(doc);
  var host = (perfCardEl && perfCardEl.parentNode) ? perfCardEl.parentNode : fallbackContainer;
  if (!host) return null;
  if (perfCardEl && perfCardEl.parentNode === host && perfCardEl.nextSibling &&
      typeof host.insertBefore === 'function') {
    host.insertBefore(barPosEl, perfCardEl.nextSibling);
  } else {
    host.appendChild(barPosEl);
  }
  return barPosEl;
}

function ambientBuildSettingsCard(doc) {
  var wrap = doc.createElement('section');
  wrap.id = AMBIENT_CARD_ID;
  wrap.setAttribute('data-testid', 'ambient-glass-settings-section');
  wrap.setAttribute('data-agy-ambient-settings', '1');

  var title = doc.createElement('h3');
  title.className = 'agy-amb-section-title';
  title.textContent = ambientText('Custom Ambient Theme', 'Tema Ambient Kustom');
  wrap.appendChild(title);

  var card = doc.createElement('div');
  card.className = 'agy-amb-card';
  wrap.appendChild(card);

  // Row 1: Enable Ambient Glass toggle
  var rowToggle = doc.createElement('div');
  rowToggle.className = 'agy-amb-row';
  rowToggle.setAttribute('data-testid', 'ambient-glass-enable-row');

  var toggleCopy = doc.createElement('div');
  toggleCopy.className = 'agy-amb-row-copy';
  var toggleLbl = doc.createElement('div');
  toggleLbl.className = 'agy-amb-row-label';
  toggleLbl.textContent = ambientText('Ambient Glass', 'Ambient Glass');
  var toggleDesc = doc.createElement('div');
  toggleDesc.className = 'agy-amb-row-desc';
  toggleDesc.textContent = ambientText(
    'Deep obsidian canvas with luminous ambient color glow and frosted glassy surfaces',
    'Latar gelap dengan cahaya warna ambient dan tampilan UI kaca transparan'
  );
  toggleCopy.appendChild(toggleLbl);
  toggleCopy.appendChild(toggleDesc);

  var sw = doc.createElement('button');
  sw.type = 'button';
  sw.className = 'agy-amb-switch';
  sw.setAttribute('role', 'switch');
  sw.setAttribute('data-testid', 'ambient-glass-toggle');
  sw.setAttribute('aria-label', ambientText('Enable Ambient Glass theme', 'Aktifkan tema Ambient Glass'));
  var knob = doc.createElement('span');
  knob.className = 'agy-amb-switch-knob';
  sw.appendChild(knob);
  sw.addEventListener('click', function () {
    var cur = ambientGetState();
    ambientSetState({ enabled: !cur.enabled });
  });

  rowToggle.appendChild(toggleCopy);
  rowToggle.appendChild(sw);
  card.appendChild(rowToggle);

  // Mini live preview card (echoing the reference image)
  var previewWrap = doc.createElement('div');
  previewWrap.className = 'agy-amb-preview-wrap';
  var preview = doc.createElement('div');
  preview.className = 'agy-amb-preview';
  preview.setAttribute('data-testid', 'ambient-glass-preview');
  preview.setAttribute('aria-hidden', 'true');

  var previewGlow = doc.createElement('div');
  previewGlow.className = 'agy-amb-preview-glow';
  preview.appendChild(previewGlow);

  var pCard = doc.createElement('div');
  pCard.className = 'agy-amb-preview-card';
  var l1 = doc.createElement('div');
  l1.className = 'agy-amb-preview-line';
  l1.style.width = '52%';
  var l2 = doc.createElement('div');
  l2.className = 'agy-amb-preview-line sub';
  var l3 = doc.createElement('div');
  l3.className = 'agy-amb-preview-line';
  l3.style.width = '78%';
  var div = doc.createElement('div');
  div.className = 'agy-amb-preview-divider';
  var l4 = doc.createElement('div');
  l4.className = 'agy-amb-preview-line';
  l4.style.width = '64%';
  pCard.appendChild(l1);
  pCard.appendChild(l2);
  pCard.appendChild(l3);
  pCard.appendChild(div);
  pCard.appendChild(l4);

  var orbsWrap = doc.createElement('div');
  orbsWrap.className = 'agy-amb-preview-orbs';
  for (var oi = 0; oi < 3; oi++) {
    var orb = doc.createElement('div');
    orb.className = 'agy-amb-preview-orb';
    orbsWrap.appendChild(orb);
  }
  preview.appendChild(pCard);
  preview.appendChild(orbsWrap);
  previewWrap.appendChild(preview);
  card.appendChild(previewWrap);

  // Row 1b: Ambient Mode (Night / Light)
  var rowMode = doc.createElement('div');
  rowMode.className = 'agy-amb-row';
  rowMode.setAttribute('data-testid', 'ambient-glass-mode-row');

  var modeCopy = doc.createElement('div');
  modeCopy.className = 'agy-amb-row-copy';
  var modeLbl = doc.createElement('div');
  modeLbl.className = 'agy-amb-row-label';
  modeLbl.textContent = ambientText('Ambient Mode', 'Mode Ambient');
  var modeDesc = doc.createElement('div');
  modeDesc.className = 'agy-amb-row-desc';
  modeDesc.textContent = ambientText(
    'Switch Ambient Glass between Night obsidian and Light daylight surfaces',
    'Pilih tampilan Ambient Glass mode Malam (gelap) atau Terang (cerah)'
  );
  modeCopy.appendChild(modeLbl);
  modeCopy.appendChild(modeDesc);

  var modeSeg = doc.createElement('div');
  modeSeg.className = 'agy-amb-seg';
  modeSeg.setAttribute('role', 'group');
  modeSeg.setAttribute('aria-label', ambientText('Ambient appearance mode', 'Mode tampilan ambient'));
  for (var mi = 0; mi < AMBIENT_MODES.length; mi++) {
    (function (mInfo) {
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-amb-seg-btn';
      b.setAttribute('data-agy-amb-mode', mInfo.id);
      b.setAttribute('data-testid', 'ambient-mode-' + mInfo.id);
      b.textContent = ambientText(mInfo.labelEn, mInfo.labelId);
      b.addEventListener('click', function () {
        ambientSetState({ enabled: true, mode: mInfo.id });
      });
      modeSeg.appendChild(b);
    })(AMBIENT_MODES[mi]);
  }
  rowMode.appendChild(modeCopy);
  rowMode.appendChild(modeSeg);
  card.appendChild(rowMode);

  // Row 2: Ambient Color Swatches + Custom Color Picker
  var rowColor = doc.createElement('div');
  rowColor.className = 'agy-amb-row';
  rowColor.setAttribute('data-testid', 'ambient-glass-color-row');

  var colorCopy = doc.createElement('div');
  colorCopy.className = 'agy-amb-row-copy';
  var colorLbl = doc.createElement('div');
  colorLbl.className = 'agy-amb-row-label';
  colorLbl.textContent = ambientText('Ambient Color', 'Warna Ambient');
  var colorDesc = doc.createElement('div');
  colorDesc.className = 'agy-amb-row-desc';
  colorDesc.textContent = ambientText(
    'Choose the radial glow color radiating behind translucent UI surfaces',
    'Pilih warna cahaya ambient yang berpendar di belakang UI kaca'
  );
  colorCopy.appendChild(colorLbl);
  colorCopy.appendChild(colorDesc);

  var swatches = doc.createElement('div');
  swatches.className = 'agy-amb-swatches';
  for (var pi = 0; pi < AMBIENT_PRESETS.length; pi++) {
    (function (preset) {
      var btn = doc.createElement('button');
      btn.type = 'button';
      btn.className = 'agy-amb-swatch';
      btn.setAttribute('data-agy-amb-preset', preset.color);
      btn.setAttribute('data-testid', 'ambient-preset-' + preset.id);
      btn.setAttribute('title', ambientText(preset.labelEn, preset.labelId));
      btn.setAttribute('aria-label', ambientText(preset.labelEn, preset.labelId));
      btn.style.backgroundColor = preset.color;
      btn.style.color = preset.color;
      btn.addEventListener('click', function () {
        ambientSetState({ enabled: true, color: preset.color });
      });
      swatches.appendChild(btn);
    })(AMBIENT_PRESETS[pi]);
  }

  var hexGroup = doc.createElement('div');
  hexGroup.className = 'agy-amb-hex-group';
  var colorInput = doc.createElement('input');
  colorInput.type = 'color';
  colorInput.className = 'agy-amb-color-picker';
  colorInput.setAttribute('data-testid', 'ambient-glass-color-picker');
  colorInput.setAttribute('aria-label', ambientText('Pick custom ambient color', 'Pilih warna ambient kustom'));
  colorInput.addEventListener('input', function () {
    ambientSetState({ enabled: true, color: colorInput.value });
  });

  var hexInput = doc.createElement('input');
  hexInput.type = 'text';
  hexInput.maxLength = 7;
  hexInput.className = 'agy-amb-hex-input';
  hexInput.setAttribute('data-testid', 'ambient-glass-hex-input');
  hexInput.setAttribute('aria-label', ambientText('Ambient hex color', 'Kode hex warna ambient'));
  hexInput.addEventListener('change', function () {
    var parsed = ambientNormalizeHex(hexInput.value, '');
    if (parsed) {
      ambientSetState({ enabled: true, color: parsed });
    } else {
      hexInput.value = ambientGetState().color;
    }
  });
  hexInput.addEventListener('blur', function () {
    var parsed = ambientNormalizeHex(hexInput.value, '');
    if (parsed) {
      ambientSetState({ enabled: true, color: parsed });
    } else {
      hexInput.value = ambientGetState().color;
    }
  });
  hexGroup.appendChild(colorInput);
  hexGroup.appendChild(hexInput);
  swatches.appendChild(hexGroup);

  var resetBtn = doc.createElement('button');
  resetBtn.type = 'button';
  resetBtn.className = 'agy-amb-reset-btn';
  resetBtn.setAttribute('data-testid', 'ambient-glass-reset');
  resetBtn.textContent = ambientText('Reset', 'Reset');
  resetBtn.addEventListener('click', function () {
    ambientSetState({
      color: AMBIENT_DEFAULT_STATE.color,
      glass: AMBIENT_DEFAULT_STATE.glass,
      glow: AMBIENT_DEFAULT_STATE.glow,
      mode: AMBIENT_DEFAULT_STATE.mode,
      breathe: AMBIENT_DEFAULT_STATE.breathe
    });
  });
  swatches.appendChild(resetBtn);

  rowColor.appendChild(colorCopy);
  rowColor.appendChild(swatches);
  card.appendChild(rowColor);

  // Row 3: Glass Translucency Level
  var rowGlass = doc.createElement('div');
  rowGlass.className = 'agy-amb-row';
  rowGlass.setAttribute('data-testid', 'ambient-glass-translucency-row');

  var glassCopy = doc.createElement('div');
  glassCopy.className = 'agy-amb-row-copy';
  var glassLbl = doc.createElement('div');
  glassLbl.className = 'agy-amb-row-label';
  glassLbl.textContent = ambientText('Glass Translucency', 'Transparansi Kaca');
  var glassDesc = doc.createElement('div');
  glassDesc.className = 'agy-amb-row-desc';
  glassDesc.textContent = ambientText(
    'Adjust frosted blur and surface transparency across menus and panels',
    'Atur tingkat blur kaca dan transparansi pada menu serta panel'
  );
  glassCopy.appendChild(glassLbl);
  glassCopy.appendChild(glassDesc);

  var glassSeg = doc.createElement('div');
  glassSeg.className = 'agy-amb-seg';
  glassSeg.setAttribute('role', 'group');
  glassSeg.setAttribute('aria-label', ambientText('Glass translucency', 'Transparansi kaca'));
  var glassKeys = ['subtle', 'balanced', 'crystal'];
  for (var gi = 0; gi < glassKeys.length; gi++) {
    (function (gKey) {
      var info = AMBIENT_GLASS_LEVELS[gKey];
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-amb-seg-btn';
      b.setAttribute('data-agy-amb-glass', gKey);
      b.setAttribute('data-testid', 'ambient-glass-level-' + gKey);
      b.textContent = ambientText(info.labelEn, info.labelId);
      b.addEventListener('click', function () {
        ambientSetState({ enabled: true, glass: gKey });
      });
      glassSeg.appendChild(b);
    })(glassKeys[gi]);
  }
  rowGlass.appendChild(glassCopy);
  rowGlass.appendChild(glassSeg);
  card.appendChild(rowGlass);

  // Row 4: Ambient Glow Intensity
  var rowGlow = doc.createElement('div');
  rowGlow.className = 'agy-amb-row';
  rowGlow.setAttribute('data-testid', 'ambient-glass-glow-row');

  var glowCopy = doc.createElement('div');
  glowCopy.className = 'agy-amb-row-copy';
  var glowLbl = doc.createElement('div');
  glowLbl.className = 'agy-amb-row-label';
  glowLbl.textContent = ambientText('Ambient Glow', 'Intensitas Cahaya');
  var glowDesc = doc.createElement('div');
  glowDesc.className = 'agy-amb-row-desc';
  glowDesc.textContent = ambientText(
    'Control how strongly the ambient radial light blooms behind the workspace',
    'Atur seberapa kuat pendaran warna ambient di latar belakang'
  );
  glowCopy.appendChild(glowLbl);
  glowCopy.appendChild(glowDesc);

  var glowSeg = doc.createElement('div');
  glowSeg.className = 'agy-amb-seg';
  glowSeg.setAttribute('role', 'group');
  glowSeg.setAttribute('aria-label', ambientText('Ambient glow intensity', 'Intensitas cahaya ambient'));
  var glowKeys = ['soft', 'rich', 'vivid'];
  for (var wi = 0; wi < glowKeys.length; wi++) {
    (function (wKey) {
      var info = AMBIENT_GLOW_LEVELS[wKey];
      var b = doc.createElement('button');
      b.type = 'button';
      b.className = 'agy-amb-seg-btn';
      b.setAttribute('data-agy-amb-glow', wKey);
      b.setAttribute('data-testid', 'ambient-glow-level-' + wKey);
      b.textContent = ambientText(info.labelEn, info.labelId);
      b.addEventListener('click', function () {
        ambientSetState({ enabled: true, glow: wKey });
      });
      glowSeg.appendChild(b);
    })(glowKeys[wi]);
  }
  rowGlow.appendChild(glowCopy);
  rowGlow.appendChild(glowSeg);
  card.appendChild(rowGlow);

  // Row 5: AI-Active Ambient Breathing ON/OFF toggle
  var rowBreathe = doc.createElement('div');
  rowBreathe.className = 'agy-amb-row';
  rowBreathe.setAttribute('data-testid', 'ambient-glass-breathe-row');

  var breatheCopy = doc.createElement('div');
  breatheCopy.className = 'agy-amb-row-copy';
  var breatheLbl = doc.createElement('div');
  breatheLbl.className = 'agy-amb-row-label';
  breatheLbl.textContent = ambientText('Ambient Breathing', 'Cahaya Bernapas');
  var breatheDesc = doc.createElement('div');
  breatheDesc.className = 'agy-amb-row-desc';
  breatheDesc.textContent = ambientText(
    'Gently dims and brightens the ambient glow only while the AI is working (zero idle load)',
    'Meredupkan dan menerangkan cahaya ambient secara halus hanya saat AI sedang bekerja (tanpa beban saat idle)'
  );
  breatheCopy.appendChild(breatheLbl);
  breatheCopy.appendChild(breatheDesc);

  var breatheSw = doc.createElement('button');
  breatheSw.type = 'button';
  breatheSw.className = 'agy-amb-switch';
  breatheSw.setAttribute('role', 'switch');
  breatheSw.setAttribute('data-testid', 'ambient-glass-breathe-toggle');
  breatheSw.setAttribute('aria-label', ambientText('Toggle ambient glow breathing while AI is working', 'Aktifkan cahaya ambient bernapas saat AI sedang bekerja'));
  var breatheKnob = doc.createElement('span');
  breatheKnob.className = 'agy-amb-switch-knob';
  breatheSw.appendChild(breatheKnob);
  breatheSw.addEventListener('click', function () {
    var cur = ambientGetState();
    var nextBreathe = !cur.breathe;
    ambientSetState(nextBreathe ? { enabled: true, breathe: true } : { breathe: false });
  });

  rowBreathe.appendChild(breatheCopy);
  rowBreathe.appendChild(breatheSw);
  card.appendChild(rowBreathe);

  ambientUpdateCardUi(wrap, ambientGetState());
  return wrap;
}

function ambientMountSettingsCard(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc) return null;

  var found = ambientIsAppearanceScreenOpen(targetDoc);
  var existing = targetDoc.getElementById(AMBIENT_CARD_ID);
  var existingPerf = targetDoc.getElementById(AMBIENT_PERF_CARD_ID);
  var existingBarPos = targetDoc.getElementById(AMBIENT_BAR_POS_CARD_ID);
  if (!found) {
    if (existing && existing.parentNode) {
      try { existing.parentNode.removeChild(existing); } catch (_) {}
    }
    if (existingPerf && existingPerf.parentNode) {
      try { existingPerf.parentNode.removeChild(existingPerf); } catch (_) {}
    }
    if (existingBarPos && existingBarPos.parentNode) {
      try { existingBarPos.parentNode.removeChild(existingBarPos); } catch (_) {}
    }
    return null;
  }

  var container = found.scroller.querySelector('.max-w-2xl') || found.scroller;
  if (existing) {
    ambientUpdateCardUi(existing, ambientGetState());
    var mountedPerf = ambientMountPerfSettingsCard(targetDoc, existing, container);
    ambientMountBarPosSettingsCard(targetDoc, mountedPerf, container);
    return existing;
  }

  var cardEl = ambientBuildSettingsCard(targetDoc);
  var anchor = found.anchor;
  var parent = anchor && anchor.parentNode ? anchor.parentNode : null;

  // Insert right after the top Appearance section (#theme) so Ambient Glass is
  // visible regardless of whether Theme mode is System, Light, or Dark.
  if (parent && anchor.id === 'theme') {
    if (anchor.nextSibling) {
      parent.insertBefore(cardEl, anchor.nextSibling);
    } else {
      parent.appendChild(cardEl);
    }
    var perfAfterAnchor = ambientMountPerfSettingsCard(targetDoc, cardEl, parent);
    ambientMountBarPosSettingsCard(targetDoc, perfAfterAnchor, parent);
    return cardEl;
  }

  container.appendChild(cardEl);
  var perfFallback = ambientMountPerfSettingsCard(targetDoc, cardEl, container);
  ambientMountBarPosSettingsCard(targetDoc, perfFallback, container);
  return cardEl;
}

function scheduleAmbientSettingsMount(doc) {
  if (_ambientSettingsSyncTimer) return;
  var run = function () {
    _ambientSettingsSyncTimer = 0;
    try {
      ambientMountSettingsCard(doc || (typeof document !== 'undefined' ? document : null));
    } catch (_) {}
  };
  if (typeof setTimeout === 'function') {
    _ambientSettingsSyncTimer = setTimeout(run, 40);
  } else {
    run();
  }
}

function installAmbientSettingsObserver(doc) {
  var targetDoc = doc || (typeof document !== 'undefined' ? document : null);
  if (!targetDoc) return;

  ambientSubscribe(function (nextState) {
    var existing = targetDoc.getElementById(AMBIENT_CARD_ID);
    if (existing) ambientUpdateCardUi(existing, nextState);
  });

  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener(AMBIENT_LITE_EVENT_NAME, function () {
      var perfExisting = targetDoc.getElementById(AMBIENT_PERF_CARD_ID);
      if (perfExisting) ambientUpdatePerfCardUi(perfExisting, targetDoc);
    }, false);
    window.addEventListener(AMBIENT_BAR_POS_EVENT_NAME, function () {
      var barPosExisting = targetDoc.getElementById(AMBIENT_BAR_POS_CARD_ID);
      if (barPosExisting) ambientUpdateBarPosCardUi(barPosExisting, targetDoc);
    }, false);
  }

  // Subscribe cleanly to Paragrav's shared DOM scheduler scoped strictly to
  // Settings mutations so chat streaming never triggers DOM scans.
  var subscribed = false;
  try {
    if (typeof window !== 'undefined' &&
        window.__agDomScheduler &&
        typeof window.__agDomScheduler.subscribe === 'function') {
      window.__agDomScheduler.subscribe('ambient-theme-settings', function () {
        ambientMountSettingsCard(targetDoc);
      }, {
        contexts: ['settings'],
        debounceMs: 40,
        maxWaitMs: 250,
        runOnStart: true
      });
      subscribed = true;
    } else if (typeof MutationObserver === 'function' && targetDoc.body) {
      var obs = new MutationObserver(function () {
        scheduleAmbientSettingsMount(targetDoc);
      });
      obs.observe(targetDoc.body, { childList: true, subtree: true });
    }
  } catch (_) {}

  if (!subscribed) {
    scheduleAmbientSettingsMount(targetDoc);
  }
}
