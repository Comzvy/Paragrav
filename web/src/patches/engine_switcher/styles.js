/**
 * patches/engine_switcher/styles.js - Lazy-injected modal and card CSS for the
 * Engine Switcher (Paragrav Light/Dark/Ambient compatible, Chromium-safe selectors).
 */
'use strict';

function ensureEngineSwitcherStyles() {
  if (typeof document === 'undefined') return;
  if (document.getElementById(ENGINE_SWITCHER_STYLE_ID)) return;
  var style = document.createElement('style');
  style.id = ENGINE_SWITCHER_STYLE_ID;
  style.setAttribute('data-agy', 'engine-switcher-styles');
  style.textContent = [
    '.agy-eng-card { background: var(--card, rgba(128,128,128,0.08)); border: 1px solid var(--border, rgba(128,128,128,0.24)); border-radius: 12px; padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; color: var(--foreground, inherit); }',
    '.agy-eng-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }',
    '.agy-eng-title { font-size: var(--text-sm, 13px); font-weight: 600; }',
    '.agy-eng-desc { font-size: var(--text-xs, 12px); color: var(--muted-foreground, #8e9299); line-height: 1.45; }',
    '.agy-eng-pill { display: inline-flex; align-items: center; font-size: 11px; font-weight: 600; padding: 3px 9px; border-radius: 999px; background: rgba(49,133,255,0.16); color: var(--primary, #3185FF); border: 1px solid rgba(49,133,255,0.38); }',
    '.agy-eng-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }',
    '.agy-eng-btn { appearance: none; display: inline-flex; align-items: center; justify-content: center; gap: 6px; padding: 7px 12px; border-radius: 8px; font-size: 12px; font-weight: 500; cursor: pointer; border: 1px solid var(--border, rgba(128,128,128,0.28)); background: var(--secondary, rgba(128,128,128,0.14)); color: var(--foreground, inherit); font-family: inherit; }',
    '.agy-eng-btn-primary { background: var(--primary, #3185FF); border-color: transparent; color: var(--primary-foreground, #FFFFFF); }',
    '.agy-eng-btn-danger { background: rgba(239,68,68,0.14); border-color: rgba(239,68,68,0.36); color: #ef4444; }',
    '.agy-eng-backdrop { position: fixed; inset: 0; background: rgba(0,0,0,0.52); display: flex; align-items: center; justify-content: center; padding: 16px; z-index: 9999; }',
    '.agy-eng-modal { width: 100%; max-width: 560px; max-height: 86vh; overflow-y: auto; background: var(--background, #18191B); color: var(--foreground, #EEF0F3); border: 1px solid var(--border, rgba(255,255,255,0.16)); border-radius: 14px; padding: 16px; display: flex; flex-direction: column; gap: 12px; }',
    '.agy-eng-modal-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }',
    '.agy-eng-modal-title { font-size: 15px; font-weight: 600; margin: 0; }',
    '.agy-eng-modal-close { appearance: none; border: 0; background: transparent; color: inherit; font-size: 16px; cursor: pointer; padding: 4px 8px; border-radius: 6px; }',
    '.agy-eng-engine-box { padding: 12px; border-radius: 10px; border: 1px solid var(--border, rgba(128,128,128,0.24)); background: var(--card, rgba(128,128,128,0.08)); display: flex; flex-direction: column; gap: 8px; }',
    '.agy-eng-engine-box.is-active { border-color: var(--primary, #3185FF); background: rgba(49,133,255,0.10); }',
    '.agy-eng-input { width: 100%; padding: 7px 10px; border-radius: 8px; border: 1px solid var(--border, rgba(128,128,128,0.28)); background: var(--background, #131314); color: var(--foreground, #EEF0F3); font-size: 12px; font-family: inherit; box-sizing: border-box; }',
    '.agy-eng-progress-track { width: 100%; height: 6px; border-radius: 999px; background: rgba(128,128,128,0.22); overflow: hidden; }',
    '.agy-eng-progress-fill { height: 100%; border-radius: 999px; background: var(--primary, #3185FF); width: 0%; transition: width 140ms ease; }',
    '.agy-eng-status { font-size: 12px; padding: 8px 10px; border-radius: 8px; background: rgba(128,128,128,0.12); border: 1px solid var(--border, rgba(128,128,128,0.24)); word-break: break-word; }'
  ].join('\n');
  (document.head || document.documentElement).appendChild(style);
}
