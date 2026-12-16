/**
 * patches/plugin_layout/public-api.js - Install and expose Plugin &
 * Customizations responsive layout fixes.
 */
var global = window;

if (global.__AG_PLUGIN_LAYOUT__) return;
global.__AG_PLUGIN_LAYOUT__ = true;

var doc = global.document;
if (doc) {
  try {
    installPluginLayoutStyles(doc);
    if (global.__agDomScheduler && typeof global.__agDomScheduler.subscribe === 'function') {
      global.__agDomScheduler.subscribe('plugin_layout', function () {
        syncPluginLayoutClasses(doc);
      }, {
        contexts: ['customizations'],
        debounceMs: 16,
        maxWaitMs: 100,
        runOnStart: true
      });
    } else {
      syncPluginLayoutClasses(doc);
    }
  } catch (_) {}
}

global.__agPluginLayout = {
  installed: true,
  styleId: PLUGIN_LAYOUT_STYLE_ID,
  getStylesCss: getPluginLayoutCss,
  install: installPluginLayoutStyles,
  syncClasses: syncPluginLayoutClasses
};
