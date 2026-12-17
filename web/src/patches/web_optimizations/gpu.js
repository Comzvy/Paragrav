/**
 * patches/web_optimizations/gpu.js - GPU-accelerate scroll/animation surfaces
 * and isolate layout for lists.
 */
function installGpu(doc) {
  try {
    if (!doc.querySelector('style[data-agy="gpu-acceleration"]')) {
      var gpu = doc.createElement('style');
      gpu.setAttribute('data-agy', 'gpu-acceleration');
      // Promote ONLY lightweight scroll hints and isolate layout/paint on
      // repeating rows. Never force permanent translateZ(0) on huge containers
      // or inline <code>/<pre>: extra nested layers exhaust Mali/Adreno VRAM.
      gpu.textContent =
        'main, [data-testid="chat-container"], .scrollable {' +
        ' -webkit-overflow-scrolling: touch; }' +
        '[data-sidebar-scroll-container="true"], [data-testid="conversation-list-sidebar"] {' +
        ' -webkit-overflow-scrolling: touch;' +
        ' touch-action: pan-y;' +
        ' contain: layout style; }' +
        '[data-testid="settings-sidebar"] {' +
        ' contain: layout style; }' +
        '[role="listitem"], .message-row, .artifact-viewer, [data-testid="agent-response"], [data-testid="user-input-step"] {' +
        ' contain: layout style; }' +
        '[data-testid="conversation-row-history"], .agy-sidebar-row {' +
        ' contain: layout style paint; }' +
        '*{ -webkit-tap-highlight-color: transparent; }';
      (doc.head || doc.documentElement).appendChild(gpu);
    }
  } catch (e) {}
}
