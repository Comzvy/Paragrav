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
      gpu.textContent = [
        'main, [data-testid="chat-container"], .scrollable {',
        '  -webkit-overflow-scrolling: touch;',
        '  overscroll-behavior-y: contain;',
        '}',
        '[data-sidebar-scroll-container="true"], [data-testid="conversation-list-sidebar"] {',
        '  -webkit-overflow-scrolling: touch;',
        '  touch-action: pan-y;',
        '  overscroll-behavior-y: contain;',
        '  contain: layout style;',
        '}',
        '[data-testid="settings-sidebar"] {',
        '  -webkit-overflow-scrolling: touch;',
        '  touch-action: pan-y;',
        '  overscroll-behavior-y: contain;',
        '  contain: layout style;',
        '}',
        '[data-testid="settings-main-scroller"] {',
        '  -webkit-overflow-scrolling: touch;',
        '  overscroll-behavior-y: contain;',
        '  contain: layout style;',
        '}',
        '[role="listitem"], .message-row, .artifact-viewer, [data-testid="agent-response"], [data-testid="user-input-step"] {',
        '  contain: layout style;',
        '}',
        '[data-testid="conversation-row-history"], .agy-sidebar-row {',
        '  contain: layout style paint;',
        '}',
        '.agy-cat-card, .agy-ga-card, .agy-remote-card {',
        '  contain: layout style;',
        '}',
        '@supports (content-visibility: auto) {',
        '  [data-testid="conversation-row-history"], .agy-sidebar-row {',
        '    content-visibility: auto;',
        '    contain-intrinsic-size: 48px;',
        '    contain-intrinsic-size: auto 48px;',
        '  }',
        '  html[data-agy-desktop-platform="windows"] [data-testid="conversation-row-history"],',
        '  html[data-agy-desktop-platform="windows"] .agy-sidebar-row {',
        '    contain-intrinsic-size: 36px;',
        '    contain-intrinsic-size: auto 36px;',
        '  }',
        '  .agy-cat-card {',
        '    content-visibility: auto;',
        '    contain-intrinsic-size: 96px;',
        '    contain-intrinsic-size: auto 96px;',
        '  }',
        '  html[data-agy-perf="lite"] [data-testid="user-input-step"],',
        '  html[data-agy-perf="lite"] .message-row {',
        '    content-visibility: auto;',
        '    contain-intrinsic-size: 72px;',
        '    contain-intrinsic-size: auto 72px;',
        '  }',
        '  html[data-agy-perf="lite"] [data-testid="agent-response"]:not(:last-child) {',
        '    content-visibility: auto;',
        '    contain-intrinsic-size: 160px;',
        '    contain-intrinsic-size: auto 160px;',
        '  }',
        '}',
        '* { -webkit-tap-highlight-color: transparent; }'
      ].join('\n');
      (doc.head || doc.documentElement).appendChild(gpu);
    }
  } catch (e) {}
}
