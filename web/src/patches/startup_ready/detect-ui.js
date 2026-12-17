/**
 * patches/startup_ready/detect-ui.js - has React mounted real UI content?
 */
function isUiRendered() {
  try {
    var root = global.document && global.document.getElementById('root');
    if (!root || (!root.firstElementChild && !(root.children && root.children.length > 0))) {
      return false;
    }

    // 1. Has real chat message turns or conversation content rendered?
    var hasMessages = !!root.querySelector('[data-role="user"], [data-role="assistant"], [data-turn-id], .message-row, .prose, [data-message-id]');
    if (hasMessages) {
      signal('messages-rendered');
      return true;
    }

    // 2. Has the input area appeared?
    var hasInput = !!root.querySelector('textarea, [contenteditable="true"], [role="textbox"], button[type="submit"]');
    if (hasInput) {
      signal('chat-input-ready');
      return true;
    }

    // 3. Any auth, landing, onboarding or welcome content has rendered.
    signal('root-has-content');
    return true;
  } catch (e) {}
  return false;
}
