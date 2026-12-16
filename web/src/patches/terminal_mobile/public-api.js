/**
 * patches/terminal_mobile/public-api.js - Frozen public API for mobile terminal
 * UX (resize guard, extra-keys toolbar, touch scroll, native in-place selection,
 * Select & Copy sheet, clipboard, and Android ActionMode bridge hooks).
 */

var terminalMobileApi = Object.freeze({
  __installed: true,
  registerTerminal: registerTerminal,
  unregisterTerminal: unregisterTerminal,
  getActiveTerminal: getActiveTerminal,
  sendKey: sendKeyToTerminal,
  setStickyCtrl: setStickyCtrl,
  isStickyCtrlArmed: function () { return stickyCtrlArmed; },
  openSelectModal: openSelectCopyModal,
  closeSelectModal: closeSelectCopyModal,
  copyText: copyText,
  readClipboardText: readClipboardText,
  copySelectionOrVisible: copySelectionOrVisible,
  pasteFromClipboard: pasteClipboardToTerminal,
  scrollByLines: scrollTerminalByLines,
  extractBufferText: extractBufferText,
  extractVisibleRows: extractVisibleRows,
  extractQuickChips: extractQuickChips,
  isTerminalSelectionActive: isAnyTerminalSelectionActive,
  getTerminalSelectionText: getActiveOverlaySelectionText,
  clearTerminalSelection: clearActiveTerminalSelection,
  syncSelectionOverlay: function (term) {
    var target = term || getActiveTerminal();
    var entry = target ? findEntryByTerm(target) : null;
    if (entry && entry.selectionController && typeof entry.selectionController.syncNow === 'function') {
      entry.selectionController.syncNow();
      return true;
    }
    return false;
  },
  getKeySequence: getKeySequence,
  mapCtrlChar: mapCtrlChar,
  isValidResizeContainer: isValidResizeContainer,
  setCollapsed: setToolbarCollapsed,
  setToolbarEnabled: setToolbarEnabled,
  shouldShowMobileToolbar: shouldShowMobileToolbar
});

window.__agTerminalMobile = terminalMobileApi;
window.AGY = window.AGY || {};
window.AGY.terminalMobile = terminalMobileApi;
