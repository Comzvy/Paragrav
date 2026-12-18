/**
 * patches/touch_model_menu/scan.js - debounced DOM scan for submenu triggers.
 */

// Trailing debounce for Model Picker open/update bursts (only scheduled for
// model-picker context when running under window.__agDomScheduler).
var SCAN_DEBOUNCE_MS = 60;
var STANDALONE_SCAN_DEBOUNCE_MS = 180;

function collectSubmenuTriggers() {
  var found = [];
  var seen = [];
  var selectors = [
    CONFIG.effortGroup,
    CONFIG.effortGroupRow,
    CONFIG.orchestratorRow,
    CONFIG.orchestratorFamilyRow,
    CONFIG.viewUsageRow
  ];
  for (var s = 0; s < selectors.length; s++) {
    var list = [];
    try {
      list = document.querySelectorAll(selectors[s]);
    } catch (_) {
      list = [];
    }
    for (var i = 0; i < list.length; i++) {
      var el = list[i];
      if (el && seen.indexOf(el) === -1) {
        seen.push(el);
        found.push(el);
      }
    }
  }
  return found;
}

function scan() {
  var groups = [];
  try {
    groups = document.querySelectorAll(CONFIG.effortGroup);
  } catch (_) {
    groups = [];
  }
  state.groups = groups.length;

  var triggers = collectSubmenuTriggers();
  var nativeMobileCount = 0;
  var seenRows = [];

  for (var i = 0; i < triggers.length; i++) {
    var el = triggers[i];
    if (isNativeMobileTrigger(el)) {
      var btn = (el.closest && el.closest('button')) || el;
      if (seenRows.indexOf(btn) === -1) {
        seenRows.push(btn);
        nativeMobileCount++;
      }
      continue;
    }

    var row = findMenuItem(el);
    if (!row || isNativeMobileTrigger(row)) continue;
    if (seenRows.indexOf(row) !== -1) continue;
    seenRows.push(row);
    registerRow(row);
  }

  state.nativeMobileRows = nativeMobileCount;
}

function scheduleScan() {
  if (state.scanTimer) return;
  state.scanTimer = setTimeout(function () {
    state.scanTimer = 0;
    scan();
  }, STANDALONE_SCAN_DEBOUNCE_MS);
}
