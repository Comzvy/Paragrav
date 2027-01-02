/**
 * patches/gemini_ui/sheets.js - Paragrav Floating Model Picker Popover,
 * Bottom Sheet & Modal Transitions, Settings Fade-Through, New-Chat Halftone
 * Aura Wave, Active Thinking Shimmer/Sparkle, and Reduced-Motion Fallbacks.
 */

function getGeminiSheetsCss() {
  return [
    '/* === Floating Model Picker & Menu Popovers (28px Radius, Zero Scrim) === */',
    '[data-popover-backdrop] {',
    '  background: transparent !important;',
    '  background-color: transparent !important;',
    '}',
    '[data-popover-popup],',
    '[data-select-popup],',
    'body[data-agy-theme] .agy-overlay,',
    '.agy-overlay,',
    '.agy-gem-popover-card {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  border-radius: var(--radius-xl, 28px) !important;',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border: 1px solid var(--border, rgba(0, 0, 0, 0.06)) !important;',
    '  box-shadow: var(--gem-shadow-popover, 0 12px 32px rgba(0, 0, 0, 0.10), 0 2px 8px rgba(0, 0, 0, 0.04)) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '  padding: 10px 8px !important;',
    '  max-width: calc(100vw - 24px) !important;',
    '  box-sizing: border-box !important;',
    '}',
    '[data-hover-card-popup] {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  border-radius: 20px !important;',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border-color: var(--border, #EBEBEB) !important;',
    '  box-shadow: var(--gem-shadow-popover) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '}',
    'html.dark [data-popover-popup],',
    'body.theme-dark [data-popover-popup],',
    'body.dark [data-popover-popup],',
    'html.dark [data-select-popup],',
    'body.theme-dark [data-select-popup],',
    'body.dark [data-select-popup],',
    'html.dark [data-hover-card-popup],',
    'body.theme-dark [data-hover-card-popup],',
    'body.dark [data-hover-card-popup],',
    'html.dark body[data-agy-theme] .agy-overlay,',
    'body.theme-dark .agy-overlay,',
    'body.dark .agy-overlay,',
    'html.dark .agy-gem-popover-card,',
    'body.theme-dark .agy-gem-popover-card,',
    'body.dark .agy-gem-popover-card {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  background-color: var(--card, #1E1F20) !important;',
    '  border-color: var(--border, rgba(255, 255, 255, 0.09)) !important;',
    '  box-shadow: var(--gem-shadow-popover, 0 14px 36px rgba(0, 0, 0, 0.58), 0 0 0 1px rgba(255, 255, 255, 0.09)) !important;',
    '}',
    '[data-testid="chat-mention-menu"],',
    '[data-mention-menu] {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border-radius: 22px !important;',
    '  border-color: var(--border, #EBEBEB) !important;',
    '  box-shadow: var(--gem-shadow-popover) !important;',
    '}',
    'html.dark [data-testid="chat-mention-menu"],',
    'body.theme-dark [data-testid="chat-mention-menu"],',
    'body.dark [data-testid="chat-mention-menu"],',
    'html.dark [data-mention-menu],',
    'body.theme-dark [data-mention-menu],',
    'body.dark [data-mention-menu] {',
    '  background-color: var(--card, #1E1F20) !important;',
    '  border-color: var(--border, rgba(255, 255, 255, 0.09)) !important;',
    '}',
    '/* Consistent rounded option rows across ALL upstream menus, selects & bottom sheets */',
    '[data-popover-popup] [role="menuitem"],',
    '[data-popover-popup] [role="menuitemcheckbox"],',
    '[data-popover-popup] [role="menuitemradio"],',
    '[data-popover-popup] [role="option"],',
    '[data-select-popup] [role="option"],',
    '[data-bottom-sheet-popup] [role="menuitem"],',
    '[data-bottom-sheet-popup] [role="menuitemcheckbox"],',
    '[data-bottom-sheet-popup] [role="menuitemradio"],',
    '[data-bottom-sheet-popup] [role="option"],',
    '.agy-overlay .agy-overlay-item {',
    '  border-radius: 14px !important;',
    '}',
    '.agy-gem-popover-card {',
    '  min-width: min(274px, calc(100vw - 32px));',
    '}',
    '',
    '/* Clean 50px Model Picker & Permissions Option Rows (Full Unclipped Wrap on 360-411px) */',
    '[data-testid="model-selector-panel"] [role="menuitem"],',
    '[data-testid="model-selector-panel"] [role="option"],',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-effort-group-row"],',
    '[data-testid="model-selector-panel"] [data-testid="orchestrator-picker-row"],',
    '[data-testid="model-selector-panel"] .agy-overlay-item,',
    '[data-testid="permissions-menu"] [role="menuitem"],',
    '[data-testid="permissions-menu"] [role="option"],',
    '[data-testid="permissions-menu"] .agy-overlay-item {',
    '  min-height: 50px !important;',
    '  height: auto !important;',
    '  padding: 10px 14px !important;',
    '  gap: 10px !important;',
    '  border-radius: 16px !important;',
    '  font-size: 14.5px !important;',
    '  line-height: 1.35 !important;',
    '  min-width: 0 !important;',
    '  max-width: 100% !important;',
    '  box-sizing: border-box !important;',
    '  display: flex !important;',
    '  align-items: center !important;',
    '}',
    '[data-testid="model-selector-panel"] [role="menuitemradio"] {',
    '  min-height: 44px !important;',
    '  height: auto !important;',
    '  padding: 8px 14px !important;',
    '  gap: 10px !important;',
    '  border-radius: 14px !important;',
    '  font-size: 14.5px !important;',
    '  line-height: 1.35 !important;',
    '  box-sizing: border-box !important;',
    '  display: flex !important;',
    '  align-items: center !important;',
    '}',
    '/* Full multi-line wrapping for model labels so long BYOK / Local HF / Orchestrator IDs are never clipped */',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-row-label"] {',
    '  flex: 1 1 auto !important;',
    '  min-width: 0 !important;',
    '  max-width: 100% !important;',
    '  overflow: visible !important;',
    '  text-overflow: clip !important;',
    '  white-space: normal !important;',
    '  overflow-wrap: anywhere !important;',
    '  word-break: break-word !important;',
    '}',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-row-label-text"],',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-effort-group"],',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-orchestrator-model"],',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-plan-locked-item"] [data-testid="model-selector-row-label"],',
    '[data-testid="model-selector-panel"] [data-testid="orchestrator-picker-row"] span.min-w-0.flex-1 {',
    '  display: block !important;',
    '  flex: 1 1 auto !important;',
    '  min-width: 0 !important;',
    '  overflow: visible !important;',
    '  text-overflow: clip !important;',
    '  white-space: normal !important;',
    '  overflow-wrap: anywhere !important;',
    '  word-break: break-word !important;',
    '  -webkit-line-clamp: unset !important;',
    '  line-height: 1.35 !important;',
    '}',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-effort-group-row"] > span.truncate,',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-orchestrator"] > span.truncate,',
    '[data-testid="model-selector-panel"] [data-testid="orchestrator-picker-row"] > span.truncate,',
    '[data-testid="model-selector-panel"] [role="menuitem"] .truncate {',
    '  white-space: normal !important;',
    '  overflow: visible !important;',
    '  text-overflow: clip !important;',
    '  overflow-wrap: anywhere !important;',
    '  word-break: break-word !important;',
    '}',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-row-label"] > div.rounded-full,',
    '[data-testid="model-selector-panel"] [data-testid="model-selector-row-label"] > span:not([data-testid="model-selector-row-label-text"]),',
    '[data-testid="model-selector-panel"] .bg-secondary.rounded-full {',
    '  flex-shrink: 0 !important;',
    '  white-space: nowrap !important;',
    '}',
    '[data-testid="permissions-menu"] [role="menuitem"],',
    '[data-testid="permissions-menu"] [role="option"] {',
    '  white-space: normal !important;',
    '  overflow-wrap: break-word !important;',
    '}',
    '[data-bottom-sheet-popup] [data-testid="model-selector-panel"],',
    '[data-bottom-sheet-popup] [data-testid="permissions-menu"] {',
    '  padding-left: 8px !important;',
    '  padding-right: 8px !important;',
    '  padding-bottom: 14px !important;',
    '  box-sizing: border-box !important;',
    '}',
    '[data-testid="model-selector-panel"] [role="separator"],',
    '[data-testid="model-selector-panel"] hr,',
    '[data-testid="permissions-menu"] [role="separator"],',
    '[data-testid="permissions-menu"] hr {',
    '  border-color: var(--border, #EBEBEB) !important;',
    '  background-color: var(--border, #EBEBEB) !important;',
    '  margin: 6px 16px !important;',
    '}',
    'html.dark [data-testid="model-selector-panel"] [role="separator"],',
    'html.dark [data-testid="model-selector-panel"] hr,',
    'body.theme-dark [data-testid="model-selector-panel"] [role="separator"],',
    'body.dark [data-testid="model-selector-panel"] [role="separator"] {',
    '  border-color: var(--border, rgba(255, 255, 255, 0.10)) !important;',
    '  background-color: var(--border, rgba(255, 255, 255, 0.10)) !important;',
    '}',
    '[data-testid="model-selector-header"] {',
    '  padding: 8px 16px 6px 16px !important;',
    '  font-size: 13.5px !important;',
    '  color: var(--muted-foreground, #727272) !important;',
    '}',
    '',
    '/* Popover 140ms Pop-In & 100ms Dismiss Curves (GPU transform + opacity only) */',
    '[data-popover-popup].animate-slideIn,',
    '.agy-overlay.animate-slideIn {',
    '  contain: layout style;',
    '  transition: opacity var(--gem-dur-popover-open, 140ms) var(--gem-ease-enter, cubic-bezier(0.22, 1, 0.36, 1)),',
    '              transform var(--gem-dur-popover-open, 140ms) var(--gem-ease-enter, cubic-bezier(0.22, 1, 0.36, 1)) !important;',
    '}',
    '[data-popover-popup].animate-slideIn[data-starting-style],',
    '.agy-overlay.animate-slideIn[data-starting-style] {',
    '  will-change: transform, opacity;',
    '  opacity: 0 !important;',
    '  transform: translate3d(0, -6px, 0) scale3d(0.94, 0.94, 1) !important;',
    '}',
    '[data-popover-popup].animate-slideIn[data-side="top"][data-starting-style],',
    '.agy-overlay.animate-slideIn[data-side="top"][data-starting-style] {',
    '  will-change: transform, opacity;',
    '  opacity: 0 !important;',
    '  transform: translate3d(0, 6px, 0) scale3d(0.94, 0.94, 1) !important;',
    '}',
    '[data-popover-popup].animate-slideIn[data-ending-style],',
    '.agy-overlay.animate-slideIn[data-ending-style] {',
    '  will-change: transform, opacity;',
    '  transition: opacity var(--gem-dur-popover-close, 100ms) var(--gem-ease-exit, cubic-bezier(0.2, 0.9, 0.3, 1)),',
    '              transform var(--gem-dur-popover-close, 100ms) var(--gem-ease-exit, cubic-bezier(0.2, 0.9, 0.3, 1)) !important;',
    '  opacity: 0 !important;',
    '  transform: translate3d(0, 0, 0) scale3d(0.96, 0.96, 1) !important;',
    '}',
    '',
    '/* === Bottom Sheets & Full-Screen Modals (28px Corners, 0.21/0.52 Scrim) === */',
    '[data-testid="bottom-sheet-backdrop"],',
    '.aux-drawer-backdrop {',
    '  background-color: var(--scrim, rgba(0, 0, 0, 0.21)) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '  transition: opacity var(--gem-dur-sheet-open, 220ms) var(--gem-ease-enter, cubic-bezier(0.22, 1, 0.36, 1)) !important;',
    '}',
    'html.dark [data-testid="bottom-sheet-backdrop"],',
    'body.theme-dark [data-testid="bottom-sheet-backdrop"],',
    'body.dark [data-testid="bottom-sheet-backdrop"],',
    'html.dark .aux-drawer-backdrop,',
    'body.theme-dark .aux-drawer-backdrop,',
    'body.dark .aux-drawer-backdrop {',
    '  background-color: var(--scrim, rgba(0, 0, 0, 0.52)) !important;',
    '}',
    '.aux-drawer-backdrop[data-starting-style],',
    '.aux-drawer-backdrop[data-ending-style],',
    '.aux-drawer-backdrop[data-swiping],',
    '[data-testid="bottom-sheet-backdrop"][data-starting-style],',
    '[data-testid="bottom-sheet-backdrop"][data-ending-style],',
    '[data-testid="bottom-sheet-backdrop"][data-swiping] {',
    '  will-change: opacity;',
    '}',
    '.aux-drawer-backdrop[data-ending-style],',
    '[data-testid="bottom-sheet-backdrop"][data-ending-style] {',
    '  transition: opacity var(--gem-dur-sheet-close, 170ms) var(--gem-ease-exit, cubic-bezier(0.2, 0.9, 0.3, 1)) !important;',
    '}',
    '.aux-drawer-backdrop[data-swiping],',
    '[data-testid="bottom-sheet-backdrop"][data-swiping] {',
    '  transition-duration: 0ms !important;',
    '}',
    '',
    '[data-bottom-sheet-popup],',
    '.aux-drawer-popup {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  --shell: var(--card);',
    '  --shell-canvas: var(--card);',
    '  border-top-left-radius: 28px !important;',
    '  border-top-right-radius: 28px !important;',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border-color: var(--border, #EBEBEB) !important;',
    '  box-shadow: 0 -8px 28px rgba(0, 0, 0, 0.10) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '  padding-bottom: var(--agy-safe-bottom, env(safe-area-inset-bottom, 0px)) !important;',
    '  box-sizing: border-box;',
    '  contain: layout style;',
    '  transition: transform var(--gem-dur-sheet-open, 220ms) var(--gem-ease-enter, cubic-bezier(0.22, 1, 0.36, 1)) !important;',
    '}',
    'html.dark [data-bottom-sheet-popup],',
    'body.theme-dark [data-bottom-sheet-popup],',
    'body.dark [data-bottom-sheet-popup],',
    'html.dark .aux-drawer-popup,',
    'body.theme-dark .aux-drawer-popup,',
    'body.dark .aux-drawer-popup {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  --shell: var(--card);',
    '  --shell-canvas: var(--card);',
    '  background-color: var(--card, #1E1F20) !important;',
    '  border-color: var(--border, rgba(255, 255, 255, 0.09)) !important;',
    '  box-shadow: 0 -10px 36px rgba(0, 0, 0, 0.50) !important;',
    '}',
    '/* Seamless Bottom-Sheet Sticky Sub-View Headers (< Usage, < Model, < Connectors, etc.) */',
    '[data-bottom-sheet-popup] .sticky.top-0 {',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border-bottom-color: var(--border, #EBEBEB) !important;',
    '  min-height: 44px;',
    '  padding: 6px 12px 6px 8px !important;',
    '  gap: 6px !important;',
    '  box-sizing: border-box;',
    '}',
    'html.dark [data-bottom-sheet-popup] .sticky.top-0,',
    'body.theme-dark [data-bottom-sheet-popup] .sticky.top-0,',
    'body.dark [data-bottom-sheet-popup] .sticky.top-0 {',
    '  background-color: var(--card, #1E1F20) !important;',
    '  border-bottom-color: var(--border, rgba(255, 255, 255, 0.10)) !important;',
    '}',
    '[data-bottom-sheet-popup] .sticky.top-0 > button {',
    '  width: 34px !important;',
    '  height: 34px !important;',
    '  min-width: 34px !important;',
    '  min-height: 34px !important;',
    '  border-radius: 9999px !important;',
    '  color: var(--foreground) !important;',
    '}',
    '[data-bottom-sheet-popup] .sticky.top-0 > span {',
    '  font-size: 15.5px;',
    '  font-weight: 500;',
    '  line-height: 1.35;',
    '  color: var(--foreground) !important;',
    '}',
    '[data-bottom-sheet-popup] .sticky.bottom-0 {',
    '  background-color: var(--card, #FFFFFF) !important;',
    '}',
    'html.dark [data-bottom-sheet-popup] .sticky.bottom-0,',
    'body.theme-dark [data-bottom-sheet-popup] .sticky.bottom-0,',
    'body.dark [data-bottom-sheet-popup] .sticky.bottom-0 {',
    '  background-color: var(--card, #1E1F20) !important;',
    '}',
    '/* Prevent VNb scroll-fade mask from fading/clipping sticky < Submenu headers & give clean body inset */',
    '[data-bottom-sheet-popup] .scroll-pt-12 {',
    '  -webkit-mask-image: none !important;',
    '  mask-image: none !important;',
    '  scroll-padding-top: 48px !important;',
    '}',
    '[data-bottom-sheet-popup] .scroll-pt-12 > div > div:not(.sticky) {',
    '  padding: 6px 8px 12px 8px !important;',
    '  box-sizing: border-box;',
    '}',
    '/* Usage Sub-View: suppress redundant desktop-only "Usage" heading below "< Usage" sticky bar */',
    '[data-bottom-sheet-popup] .scroll-pt-12 [data-testid="model-quota-panel"] {',
    '  position: relative !important;',
    '  padding: 4px 4px 8px 4px !important;',
    '}',
    '[data-bottom-sheet-popup] .scroll-pt-12 [data-testid="model-quota-panel"] > div:first-child {',
    '  position: absolute !important;',
    '  top: 6px !important;',
    '  right: 10px !important;',
    '  padding: 0 !important;',
    '  margin: 0 !important;',
    '  pointer-events: none !important;',
    '}',
    '[data-bottom-sheet-popup] .scroll-pt-12 [data-testid="model-quota-panel"] > div:first-child > span:first-child {',
    '  display: none !important;',
    '}',
    '[data-bottom-sheet-popup] [data-testid="model-quota-panel"] .truncate {',
    '  overflow: visible !important;',
    '  text-overflow: clip !important;',
    '  white-space: normal !important;',
    '  overflow-wrap: anywhere !important;',
    '  word-break: break-word !important;',
    '  line-height: 1.4;',
    '}',
    '/* Unified Elevated Surface for Upstream Modal Dialogs, FastPick & Quick Input (Excluding Full-Page Settings) */',
    '[data-testid="modal-backdrop"] {',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '}',
    'body[data-agy-theme] .agy-dialog:not(.settings-modal-container),',
    '.agy-dialog:not(.settings-modal-container),',
    '[role="alertdialog"],',
    '[data-testid="fastpick"],',
    '.agy-fastpick,',
    '.quick-input-widget,',
    '[data-testid="webview-prompt-card"],',
    '[data-testid="webview-device-chooser-bubble"],',
    '[data-testid$="lightbox"] {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  background-color: var(--card, #FFFFFF) !important;',
    '  border-color: var(--border, #EBEBEB) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '}',
    'html.dark body[data-agy-theme] .agy-dialog:not(.settings-modal-container),',
    'html.dark .agy-dialog:not(.settings-modal-container),',
    'body.theme-dark .agy-dialog:not(.settings-modal-container),',
    'body.dark .agy-dialog:not(.settings-modal-container),',
    'html.dark [role="alertdialog"],',
    'body.theme-dark [role="alertdialog"],',
    'body.dark [role="alertdialog"],',
    'html.dark [data-testid="fastpick"],',
    'body.theme-dark [data-testid="fastpick"],',
    'body.dark [data-testid="fastpick"],',
    'html.dark .agy-fastpick,',
    'body.theme-dark .agy-fastpick,',
    'body.dark .agy-fastpick,',
    'html.dark .quick-input-widget,',
    'body.theme-dark .quick-input-widget,',
    'body.dark .quick-input-widget,',
    'html.dark [data-testid="webview-prompt-card"],',
    'body.theme-dark [data-testid="webview-prompt-card"],',
    'body.dark [data-testid="webview-prompt-card"],',
    'html.dark [data-testid="webview-device-chooser-bubble"],',
    'body.theme-dark [data-testid="webview-device-chooser-bubble"],',
    'body.dark [data-testid="webview-device-chooser-bubble"],',
    'html.dark [data-testid$="lightbox"],',
    'body.theme-dark [data-testid$="lightbox"],',
    'body.dark [data-testid$="lightbox"] {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  background-color: var(--card, #1E1F20) !important;',
    '  border-color: var(--border, rgba(255, 255, 255, 0.10)) !important;',
    '}',
    '[data-testid="fastpick"],',
    '.agy-fastpick,',
    '.quick-input-widget {',
    '  border-radius: 28px !important;',
    '  box-shadow: var(--gem-shadow-modal) !important;',
    '}',
    '[data-testid="fastpick"] .relative.flex.items-center.w-full {',
    '  min-width: 0 !important;',
    '  flex: 1 1 0% !important;',
    '}',
    '[data-testid="fastpick-input"] {',
    '  min-width: 0 !important;',
    '  text-overflow: ellipsis;',
    '}',
    '[data-testid="fastpick"] .bg-muted {',
    '  background-color: var(--card, #FFFFFF) !important;',
    '}',
    'html.dark [data-testid="fastpick"] .bg-muted,',
    'body.theme-dark [data-testid="fastpick"] .bg-muted,',
    'body.dark [data-testid="fastpick"] .bg-muted {',
    '  background-color: var(--card, #1E1F20) !important;',
    '}',
    '/* Consistent Gemini pill buttons & rounded inputs inside upstream modal dialogs */',
    '.agy-dialog:not(.settings-modal-container) button:not([role="switch"]):not([role="checkbox"]):not([role="radio"]):not([role="menuitem"]):not([role="option"]),',
    '[role="alertdialog"] button:not([role="switch"]):not([role="checkbox"]):not([role="radio"]):not([role="menuitem"]):not([role="option"]) {',
    '  border-radius: 9999px;',
    '}',
    '.agy-dialog:not(.settings-modal-container) input:not([type="checkbox"]):not([type="radio"]):not([type="range"]):not([type="color"]):not([type="search"]),',
    '[role="alertdialog"] input:not([type="checkbox"]):not([type="radio"]):not([type="range"]):not([type="color"]):not([type="search"]) {',
    '  border-radius: 14px;',
    '}',
    '.agy-dialog:not(.settings-modal-container) textarea,',
    '[role="alertdialog"] textarea {',
    '  border-radius: 16px;',
    '}',
    '.aux-drawer-popup[data-ending-style],',
    '[data-bottom-sheet-popup][data-ending-style] {',
    '  transition: transform var(--gem-dur-sheet-close, 170ms) var(--gem-ease-exit, cubic-bezier(0.2, 0.9, 0.3, 1)) !important;',
    '}',
    '.aux-drawer-popup[data-starting-style],',
    '.aux-drawer-popup[data-ending-style],',
    '.aux-drawer-popup[data-swiping],',
    '.aux-drawer-popup[data-agy-sheet-dragging="1"],',
    '[data-bottom-sheet-popup][data-starting-style],',
    '[data-bottom-sheet-popup][data-ending-style],',
    '[data-bottom-sheet-popup][data-swiping],',
    '[data-bottom-sheet-popup][data-agy-sheet-dragging="1"] {',
    '  will-change: transform;',
    '}',
    '.aux-drawer-popup[data-swiping],',
    '[data-bottom-sheet-popup][data-swiping] {',
    '  transition-duration: 0ms !important;',
    '}',
    '[data-testid="bottom-sheet-grabber"] {',
    '  width: 36px !important;',
    '  height: 4px !important;',
    '  border-radius: 9999px !important;',
    '  background-color: #D5D3D0 !important;',
    '}',
    'html.dark [data-testid="bottom-sheet-grabber"],',
    'body.theme-dark [data-testid="bottom-sheet-grabber"],',
    'body.dark [data-testid="bottom-sheet-grabber"] {',
    '  background-color: rgba(255, 255, 255, 0.24) !important;',
    '}',
    '[data-agy-custom-theme="true"] [data-testid="bottom-sheet-grabber"] {',
    '  background-color: var(--border, rgba(128, 128, 128, 0.36)) !important;',
    '  background-color: color-mix(in srgb, var(--foreground, #888888) 24%, transparent) !important;',
    '}',
    '',
    '/* Custom Paragrav Backdrops, Modals, Dialogs & Account Sheet Harmonization */',
    '.agy-ai-backdrop,',
    '.agy-ga-backdrop,',
    '.agy-cat-backdrop,',
    '.agy-remote-backdrop,',
    '.agy-picker-backdrop,',
    '.agy-ga-picker-backdrop,',
    '.agy-cat-filter-backdrop,',
    '.agy-term-copy-backdrop {',
    '  background-color: var(--scrim, rgba(0, 0, 0, 0.21));',
    '  isolation: isolate;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '}',
    'html.dark .agy-ai-backdrop,',
    'html.dark .agy-ga-backdrop,',
    'html.dark .agy-cat-backdrop,',
    'html.dark .agy-remote-backdrop,',
    'html.dark .agy-picker-backdrop,',
    'html.dark .agy-ga-picker-backdrop,',
    'html.dark .agy-cat-filter-backdrop,',
    'html.dark .agy-term-copy-backdrop,',
    'body.theme-dark .agy-ai-backdrop,',
    'body.theme-dark .agy-ga-backdrop,',
    'body.theme-dark .agy-cat-backdrop,',
    'body.theme-dark .agy-remote-backdrop,',
    'body.theme-dark .agy-picker-backdrop,',
    'body.theme-dark .agy-ga-picker-backdrop,',
    'body.theme-dark .agy-cat-filter-backdrop,',
    'body.theme-dark .agy-term-copy-backdrop,',
    'body.dark .agy-ai-backdrop,',
    'body.dark .agy-ga-backdrop,',
    'body.dark .agy-cat-backdrop,',
    'body.dark .agy-remote-backdrop,',
    'body.dark .agy-picker-backdrop,',
    'body.dark .agy-ga-picker-backdrop,',
    'body.dark .agy-cat-filter-backdrop,',
    'body.dark .agy-term-copy-backdrop {',
    '  background-color: var(--scrim, rgba(0, 0, 0, 0.52));',
    '}',
    '.agy-ai-modal,',
    '.agy-ga-modal,',
    '.agy-cat-modal,',
    '.agy-remote-modal,',
    '.agy-picker-sheet,',
    '.agy-ga-picker-sheet,',
    '.agy-cat-filter-sheet,',
    'body[data-agy-theme] .agy-dialog:not([class*="rounded-none"]):not(.settings-modal-container) {',
    '  border-radius: 28px !important;',
    '  box-shadow: var(--gem-shadow-popover, 0 12px 32px rgba(0, 0, 0, 0.12), 0 2px 8px rgba(0, 0, 0, 0.05)) !important;',
    '  -webkit-backdrop-filter: none !important;',
    '  backdrop-filter: none !important;',
    '}',
    '@media (max-width: 640px) {',
    '  .agy-ai-modal,',
    '  .agy-ga-modal,',
    '  .agy-cat-modal,',
    '  .agy-remote-modal,',
    '  .agy-picker-sheet,',
    '  .agy-ga-picker-sheet,',
    '  .agy-cat-filter-sheet {',
    '    border-radius: 28px 28px 0 0 !important;',
    '  }',
    '}',
    '',
    '/* Account Profile Sheet Harmonization (Seamless var(--card) in Light / Dark) */',
    '.agy-ga-modal {',
    '  background-color: var(--card, #FFFFFF);',
    '}',
    '.agy-ga-modal .agy-ga-section {',
    '  background-color: var(--card, #FFFFFF);',
    '  border-radius: 20px;',
    '  border: 1px solid var(--border, #EBEBEB);',
    '  padding: 14px 16px;',
    '}',
    '.agy-ga-modal .agy-ga-btn {',
    '  border-radius: 9999px;',
    '}',
    '.agy-ga-modal .agy-ga-btn:not(.agy-ga-btn-primary):not(.agy-ga-btn-danger) {',
    '  background-color: var(--gem-surface-pill, var(--secondary, #EAEEF6));',
    '}',
    'html.dark .agy-ga-modal,',
    'body.theme-dark .agy-ga-modal,',
    'body.dark .agy-ga-modal {',
    '  background-color: var(--card, #1E1F20);',
    '}',
    'html.dark .agy-ga-modal .agy-ga-section,',
    'body.theme-dark .agy-ga-modal .agy-ga-section,',
    'body.dark .agy-ga-modal .agy-ga-section {',
    '  background-color: var(--card, #1E1F20);',
    '  border-color: var(--border, rgba(255, 255, 255, 0.10));',
    '}',
    'html.dark .agy-ga-modal .agy-ga-btn:not(.agy-ga-btn-primary):not(.agy-ga-btn-danger),',
    'body.theme-dark .agy-ga-modal .agy-ga-btn:not(.agy-ga-btn-primary):not(.agy-ga-btn-danger),',
    'body.dark .agy-ga-modal .agy-ga-btn:not(.agy-ga-btn-primary):not(.agy-ga-btn-danger) {',
    '  background-color: var(--gem-surface-tonal, var(--secondary, #282A2C));',
    '}',
    '[data-agy-custom-theme="true"] .agy-ga-modal .agy-ga-btn:not(.agy-ga-btn-primary):not(.agy-ga-btn-danger) {',
    '  background-color: var(--secondary, var(--muted));',
    '}',
    '',
    '/* === Unified Hybrid-Orchestrator Bottom-Sheet Option Picker (Always Loaded) === */',
    '.agy-picker-backdrop {',
    '  position: fixed;',
    '  top: 0; right: 0; bottom: 0; left: 0;',
    '  inset: 0;',
    '  width: 100%;',
    '  height: 100%;',
    '  max-height: 100%;',
    '  overflow: hidden;',
    '  z-index: var(--agy-z-submodal, 100005);',
    '  background-color: var(--scrim, rgba(0, 0, 0, 0.21));',
    '  display: flex;',
    '  align-items: flex-end;',
    '  justify-content: center;',
    '  padding: 0;',
    '  pointer-events: auto;',
    '  box-sizing: border-box;',
    '}',
    '.agy-picker-sheet {',
    '  --background: var(--card);',
    '  --color-background: var(--card);',
    '  --sidebar: var(--card);',
    '  --color-sidebar: var(--card);',
    '  width: 100%;',
    '  max-width: 460px;',
    '  max-height: min(calc(100% - 24px), 600px);',
    '  background-color: var(--card, #FFFFFF);',
    '  color: var(--foreground, #000000);',
    '  border-top: 1px solid var(--card-border, var(--border, rgba(128, 128, 128, 0.22)));',
    '  border-left: none;',
    '  border-right: none;',
    '  border-bottom: none;',
    '  border-radius: 28px 28px 0 0;',
    '  box-shadow: var(--gem-shadow-modal, 0 18px 48px rgba(0, 0, 0, 0.22));',
    '  display: flex;',
    '  flex-direction: column;',
    '  overflow: hidden;',
    '  font-family: inherit;',
    '  outline: none;',
    '  contain: layout style;',
    '  box-sizing: border-box;',
    '}',
    '.agy-picker-sheet[data-agy-picker-searchable="1"] {',
    '  min-height: min(360px, calc(100% - 24px));',
    '}',
    'html.dark .agy-picker-sheet,',
    'body.theme-dark .agy-picker-sheet,',
    'body.dark .agy-picker-sheet {',
    '  background-color: var(--card, #1E1F20);',
    '  color: var(--foreground, #E3E3E3);',
    '  border-color: var(--card-border, var(--border, rgba(255, 255, 255, 0.10)));',
    '}',
    '@media (min-width: 641px) {',
    '  .agy-picker-backdrop {',
    '    align-items: center;',
    '    padding: 16px;',
    '  }',
    '  .agy-picker-sheet {',
    '    border-radius: 28px;',
    '    border: 1px solid var(--card-border, var(--border, rgba(128, 128, 128, 0.22)));',
    '  }',
    '}',
    '.agy-picker-sheet .agy-sheet-handle {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 100%;',
    '  height: 28px;',
    '  padding: 6px 0 4px 0;',
    '  flex-shrink: 0;',
    '  cursor: grab;',
    '  touch-action: none;',
    '  user-select: none;',
    '  -webkit-user-select: none;',
    '  background-color: var(--card);',
    '}',
    '.agy-picker-sheet .agy-sheet-handle-pill {',
    '  width: 40px;',
    '  height: 4px;',
    '  border-radius: 9999px;',
    '  background-color: var(--border, rgba(128, 128, 128, 0.42));',
    '  background-color: color-mix(in srgb, var(--foreground, #888888) 22%, transparent);',
    '}',
    '.agy-picker-head {',
    '  padding: 4px 16px 12px 16px;',
    '  border-bottom: 1px solid var(--border, rgba(128, 128, 128, 0.16));',
    '  background-color: var(--card);',
    '  flex-shrink: 0;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 6px;',
    '  box-sizing: border-box;',
    '}',
    '.agy-picker-head-row {',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 10px;',
    '  min-width: 0;',
    '}',
    '.agy-picker-title {',
    '  font-size: var(--text-base, 15px);',
    '  font-weight: 600;',
    '  line-height: 1.3;',
    '  color: var(--foreground);',
    '  min-width: 0;',
    '  overflow: hidden;',
    '  text-overflow: ellipsis;',
    '  white-space: nowrap;',
    '}',
    '.agy-picker-sub {',
    '  font-size: var(--text-xs, 11.5px);',
    '  color: var(--muted-foreground);',
    '  line-height: 1.35;',
    '}',
    '.agy-picker-done-btn {',
    '  flex-shrink: 0;',
    '  height: 30px;',
    '  padding: 0 12px;',
    '  border-radius: 9999px;',
    '  border: none;',
    '  background-color: var(--primary, #3185FF);',
    '  color: var(--primary-foreground, #FFFFFF);',
    '  font-family: inherit;',
    '  font-size: 12px;',
    '  font-weight: 600;',
    '  cursor: pointer;',
    '}',
    '.agy-picker-search {',
    '  width: 100%;',
    '  height: 38px;',
    '  padding: 0 36px 0 14px;',
    '  box-sizing: border-box;',
    '  border-radius: 9999px;',
    '  border: 1px solid var(--border, rgba(128, 128, 128, 0.18));',
    '  background-color: var(--gem-surface-tonal, var(--secondary, rgba(128, 128, 128, 0.10)));',
    '  color: var(--foreground);',
    '  font-size: var(--text-sm, 13px);',
    '  font-family: inherit;',
    '  outline: none;',
    '}',
    '.agy-picker-search:focus {',
    '  border-color: var(--primary, #3185FF);',
    '}',
    '.agy-picker-list {',
    '  position: relative;',
    '  flex: 1 1 auto;',
    '  min-height: 0;',
    '  overflow-y: auto;',
    '  -webkit-overflow-scrolling: touch;',
    '  overscroll-behavior: contain;',
    '  padding: 6px 10px calc(14px + var(--agy-safe-bottom, env(safe-area-inset-bottom, 0px))) 10px;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 2px;',
    '  border-radius: 0;',
    '  background-color: var(--card);',
    '  box-sizing: border-box;',
    '}',
    '@media (min-width: 641px) {',
    '  .agy-picker-list {',
    '    border-radius: 0 0 27px 27px;',
    '  }',
    '}',
    '.agy-picker-group {',
    '  flex-shrink: 0;',
    '  padding: 8px 10px 4px 10px;',
    '  font-size: var(--text-xs, 11.5px);',
    '  font-weight: 600;',
    '  color: var(--muted-foreground);',
    '  letter-spacing: 0.01em;',
    '}',
    '.agy-picker-sep {',
    '  flex-shrink: 0;',
    '  height: 1px;',
    '  background-color: var(--border, rgba(128, 128, 128, 0.16));',
    '  margin: 6px 8px;',
    '}',
    '.agy-picker-item {',
    '  flex-shrink: 0;',
    '  width: 100%;',
    '  min-height: 46px;',
    '  border: 1px solid transparent;',
    '  background: transparent;',
    '  color: var(--foreground);',
    '  font-family: inherit;',
    '  padding: 10px 12px;',
    '  border-radius: 14px;',
    '  cursor: pointer;',
    '  display: flex;',
    '  align-items: center;',
    '  justify-content: space-between;',
    '  gap: 10px;',
    '  text-align: left;',
    '  box-sizing: border-box;',
    '}',
    '.agy-picker-item.agy-touch-pressed {',
    '  transform: none;',
    '}',
    '@media (hover: hover) {',
    '  .agy-picker-item:hover:not(:disabled) {',
    '    background-color: var(--gem-surface-tonal, var(--secondary, rgba(128, 128, 128, 0.10)));',
    '  }',
    '}',
    '.agy-picker-item:active:not(:disabled) {',
    '  background-color: var(--gem-surface-tonal, var(--secondary, rgba(128, 128, 128, 0.14)));',
    '}',
    '.agy-picker-item.selected {',
    '  background-color: var(--gem-surface-pill, var(--secondary, rgba(128, 128, 128, 0.14)));',
    '  background-color: color-mix(in srgb, var(--primary, #3185FF) 12%, transparent);',
    '  border-color: var(--border, rgba(128, 128, 128, 0.24));',
    '  border-color: color-mix(in srgb, var(--primary, #3185FF) 28%, transparent);',
    '}',
    '.agy-picker-item:disabled,',
    '.agy-picker-item.disabled {',
    '  opacity: 0.45;',
    '  cursor: not-allowed;',
    '  pointer-events: none;',
    '}',
    '.agy-picker-item-main {',
    '  min-width: 0;',
    '  flex: 1;',
    '  display: flex;',
    '  flex-direction: column;',
    '  gap: 2px;',
    '}',
    '.agy-picker-item-label {',
    '  font-size: var(--text-sm, 13.5px);',
    '  font-weight: 500;',
    '  line-height: 1.35;',
    '  color: var(--foreground);',
    '  display: block;',
    '  white-space: normal;',
    '  overflow: visible;',
    '  overflow-wrap: anywhere;',
    '  word-break: break-word;',
    '}',
    '.agy-picker-item.selected .agy-picker-item-label {',
    '  font-weight: 600;',
    '  color: var(--primary, #3185FF);',
    '}',
    '.agy-picker-item-sub {',
    '  font-size: var(--text-xs, 11.5px);',
    '  color: var(--muted-foreground);',
    '  line-height: 1.35;',
    '  display: block;',
    '  white-space: normal;',
    '  overflow: visible;',
    '  overflow-wrap: anywhere;',
    '  word-break: break-word;',
    '}',
    '.agy-picker-item-right {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  gap: 6px;',
    '  flex-shrink: 0;',
    '  white-space: nowrap;',
    '}',
    '.agy-picker-item-right > * {',
    '  flex-shrink: 0;',
    '  white-space: nowrap;',
    '}',
    '.agy-picker-check {',
    '  display: inline-flex;',
    '  align-items: center;',
    '  justify-content: center;',
    '  width: 22px;',
    '  height: 22px;',
    '  border-radius: 9999px;',
    '  background-color: color-mix(in srgb, var(--primary, #3185FF) 14%, transparent);',
    '  color: var(--primary, #3185FF);',
    '  font-weight: 700;',
    '  font-size: 13px;',
    '  line-height: 1;',
    '}',
    '.agy-picker-empty {',
    '  flex-shrink: 0;',
    '  text-align: center;',
    '  padding: 22px 12px;',
    '  font-size: var(--text-sm, 12.5px);',
    '  color: var(--muted-foreground);',
    '}',
    '/* Clean theme-aware trigger styling for visible native <select> elements */',
    'select:not(.opacity-0):not([data-agy-native-select="true"]) {',
    '  border-radius: 14px;',
    '  cursor: pointer;',
    '}',
    '',
    '/* === Settings Screen 200ms GPU Fade-Through (pure translate3d + opacity, zero scale blur) === */',
    '@keyframes agyGeminiSettingsFadeThrough {',
    '  from {',
    '    opacity: 0;',
    '    transform: translate3d(0, 6px, 0);',
    '  }',
    '  to {',
    '    opacity: 1;',
    '    transform: translate3d(0, 0, 0);',
    '  }',
    '}',
    '[data-testid="settings-main-scroller"] {',
    '  animation: agyGeminiSettingsFadeThrough 170ms var(--gem-ease-enter, cubic-bezier(0.22, 1, 0.36, 1)) backwards;',
    '}',
    '',
    '/* === New-Chat Halftone Aura Wave (480ms Emerald -> Cyan -> Sky) === */',
    '#agy-gemini-halftone-wave {',
    '  position: absolute;',
    '  inset: 0;',
    '  pointer-events: none !important;',
    '  z-index: 0;',
    '  overflow: hidden;',
    '  contain: strict;',
    '  opacity: 0;',
    '  visibility: hidden;',
    '  transform: translate3d(0, 48px, 0);',
    '}',
    '#agy-gemini-halftone-wave::before,',
    '#agy-gemini-halftone-wave::after {',
    '  content: "";',
    '  position: absolute;',
    '  left: -8%;',
    '  right: -8%;',
    '  bottom: -10%;',
    '  height: 70%;',
    '  pointer-events: none;',
    '}',
    '#agy-gemini-halftone-wave::before {',
    '  background: radial-gradient(125% 68% at 50% 100%, #4EC6AA 0%, #42BDBF 30%, #66B5FA 56%, #B7DDFD 78%, rgba(251, 249, 247, 0) 100%);',
    '}',
    'html.dark #agy-gemini-halftone-wave::before,',
    'body.theme-dark #agy-gemini-halftone-wave::before,',
    'body.dark #agy-gemini-halftone-wave::before {',
    '  background: radial-gradient(125% 68% at 50% 100%, rgba(78, 198, 170, 0.44) 0%, rgba(66, 189, 191, 0.28) 34%, rgba(102, 181, 250, 0.16) 62%, rgba(19, 19, 20, 0) 100%);',
    '}',
    '[data-agy-custom-theme="true"] #agy-gemini-halftone-wave::before {',
    '  background: radial-gradient(125% 68% at 50% 100%, color-mix(in srgb, var(--primary, #3185FF) 38%, transparent) 0%, color-mix(in srgb, var(--primary, #3185FF) 18%, transparent) 48%, transparent 100%);',
    '}',
    '#agy-gemini-halftone-wave::after {',
    '  background-image: radial-gradient(circle, rgba(255, 255, 255, 0.56) 1.7px, transparent 1.8px);',
    '  background-size: 9px 9px;',
    '  -webkit-mask-image: radial-gradient(115% 64% at 50% 100%, #000000 0%, rgba(0, 0, 0, 0.72) 44%, transparent 82%);',
    '  mask-image: radial-gradient(115% 64% at 50% 100%, #000000 0%, rgba(0, 0, 0, 0.72) 44%, transparent 82%);',
    '}',
    'html.dark #agy-gemini-halftone-wave::after,',
    'body.theme-dark #agy-gemini-halftone-wave::after,',
    'body.dark #agy-gemini-halftone-wave::after {',
    '  background-image: radial-gradient(circle, rgba(183, 221, 253, 0.34) 1.6px, transparent 1.7px);',
    '}',
    '#agy-gemini-halftone-wave.agy-gem-wave-active {',
    '  visibility: visible;',
    '  will-change: transform, opacity;',
    '  animation: agyGeminiHalftoneWave 480ms var(--gem-ease-wave, cubic-bezier(0.22, 1, 0.36, 1)) forwards;',
    '}',
    '@keyframes agyGeminiHalftoneWave {',
    '  0% {',
    '    opacity: 0;',
    '    transform: translate3d(0, 48px, 0) scaleY(0.92);',
    '  }',
    '  32% {',
    '    opacity: 0.92;',
    '    transform: translate3d(0, 4px, 0) scaleY(1.02);',
    '  }',
    '  68% {',
    '    opacity: 0.68;',
    '    transform: translate3d(0, -6px, 0) scaleY(1);',
    '  }',
    '  100% {',
    '    opacity: 0;',
    '    transform: translate3d(0, -18px, 0) scaleY(1);',
    '  }',
    '}',
    '',
    '/* === Active Thinking Shimmer & Sparkle Pulse (GPU transform + opacity) === */',
    '@keyframes agyGeminiThinkingShimmer {',
    '  0%, 100% { opacity: 0.62; }',
    '  50% { opacity: 1; }',
    '}',
    '@keyframes agyGeminiSparklePulse {',
    '  0%, 100% {',
    '    opacity: 0.78;',
    '    transform: scale3d(0.94, 0.94, 1) rotate(0deg);',
    '  }',
    '  50% {',
    '    opacity: 1;',
    '    transform: scale3d(1.06, 1.06, 1) rotate(12deg);',
    '  }',
    '}',
    '[data-streaming="true"] .agy-thinking,',
    '.agy-thinking[data-streaming="true"],',
    '[data-testid="browser-subagent-thinking"] {',
    '  animation: agyGeminiThinkingShimmer 1.8s ease-in-out infinite;',
    '}',
    '[data-testid="send-button-loading"] svg,',
    '[data-testid="ephemeral-tool-status"] svg {',
    '  animation: agyGeminiSparklePulse 1.8s ease-in-out infinite;',
    '}',
    '',
    '/* === Lite Motion / Performance Mode (<= 100ms GPU popovers/sheets, zero decorative shimmer/wave) === */',
    'html[data-agy-perf="lite"] [data-testid="settings-main-scroller"],',
    'html[data-agy-perf="lite"] #agy-gemini-halftone-wave,',
    'html[data-agy-perf="lite"] #agy-gemini-halftone-wave.agy-gem-wave-active,',
    'html[data-agy-perf="lite"] [data-streaming="true"] .agy-thinking,',
    'html[data-agy-perf="lite"] .agy-thinking[data-streaming="true"],',
    'html[data-agy-perf="lite"] [data-testid="browser-subagent-thinking"],',
    'html[data-agy-perf="lite"] [data-testid="send-button-loading"] svg,',
    'html[data-agy-perf="lite"] [data-testid="ephemeral-tool-status"] svg,',
    'html[data-agy-perf="lite"] .animate-shimmer-text,',
    'html[data-agy-perf="lite"] .animate-pulse,',
    'html[data-agy-perf="lite"] .animate-bounce {',
    '  animation: none !important;',
    '}',
    'html[data-agy-perf="lite"] #agy-gemini-halftone-wave,',
    'html[data-agy-perf="lite"] #agy-gemini-halftone-wave.agy-gem-wave-active {',
    '  display: none !important;',
    '  opacity: 0 !important;',
    '  visibility: hidden !important;',
    '  transform: none !important;',
    '}',
    'html[data-agy-perf="lite"] [data-bottom-sheet-popup],',
    'html[data-agy-perf="lite"] .aux-drawer-popup {',
    '  box-shadow: 0 -4px 14px rgba(0, 0, 0, 0.12) !important;',
    '}',
    'html.dark[data-agy-perf="lite"] [data-bottom-sheet-popup],',
    'html[data-agy-perf="lite"] body.theme-dark [data-bottom-sheet-popup],',
    'html[data-agy-perf="lite"] body.dark [data-bottom-sheet-popup],',
    'html.dark[data-agy-perf="lite"] .aux-drawer-popup,',
    'html[data-agy-perf="lite"] body.theme-dark .aux-drawer-popup,',
    'html[data-agy-perf="lite"] body.dark .aux-drawer-popup {',
    '  box-shadow: 0 -4px 16px rgba(0, 0, 0, 0.34) !important;',
    '}',
    '',
    '/* === Complete Prefers-Reduced-Motion Fallback === */',
    '@media (prefers-reduced-motion: reduce) {',
    '  [data-popover-popup].animate-slideIn,',
    '  .agy-overlay.animate-slideIn,',
    '  [data-popover-popup].animate-slideIn[data-ending-style],',
    '  .agy-overlay.animate-slideIn[data-ending-style],',
    '  [data-testid="bottom-sheet-backdrop"],',
    '  .aux-drawer-backdrop,',
    '  [data-bottom-sheet-popup],',
    '  .aux-drawer-popup {',
    '    transition-duration: 0ms !important;',
    '  }',
    '  [data-popover-popup].animate-slideIn[data-starting-style],',
    '  .agy-overlay.animate-slideIn[data-starting-style],',
    '  [data-popover-popup].animate-slideIn[data-ending-style],',
    '  .agy-overlay.animate-slideIn[data-ending-style] {',
    '    transform: none !important;',
    '  }',
    '  [data-testid="settings-main-scroller"],',
    '  #agy-gemini-halftone-wave,',
    '  #agy-gemini-halftone-wave.agy-gem-wave-active,',
    '  [data-streaming="true"] .agy-thinking,',
    '  .agy-thinking[data-streaming="true"],',
    '  [data-testid="browser-subagent-thinking"],',
    '  [data-testid="send-button-loading"] svg,',
    '  [data-testid="ephemeral-tool-status"] svg {',
    '    animation: none !important;',
    '    transform: none !important;',
    '  }',
    '  #agy-gemini-halftone-wave.agy-gem-wave-active {',
    '    opacity: 0 !important;',
    '    visibility: hidden !important;',
    '  }',
    '}'
  ].join('\n');
}

var agySelectPickerCleanup = null;
var agySelectPrevOptionClose = null;
var agySelectLastOpenMs = 0;
var agySelectLastOpenEl = null;

function triggerSelectPickerHaptic(kind) {
  try {
    if (typeof window === 'undefined') return;
    if (typeof window.__agTouchHapticsEnabled === 'function' && !window.__agTouchHapticsEnabled()) {
      return;
    }
    var k = String(kind || 'clock_tick');
    if (typeof window.__agTriggerTouchHaptic === 'function') {
      window.__agTriggerTouchHaptic(k);
      return;
    }
    if (window.AndroidBridge && typeof window.AndroidBridge.performTouchHaptic === 'function') {
      window.AndroidBridge.performTouchHaptic(k);
      return;
    }
    if (window.Android && typeof window.Android.performTouchHaptic === 'function') {
      window.Android.performTouchHaptic(k);
    }
  } catch (_) {}
}

function createSelectCheckSvg(doc) {
  var ns = 'http://www.w3.org/2000/svg';
  if (typeof doc.createElementNS === 'function') {
    var svg = doc.createElementNS(ns, 'svg');
    svg.setAttribute('width', '14');
    svg.setAttribute('height', '14');
    svg.setAttribute('viewBox', '0 0 16 16');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.3');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    var path = doc.createElementNS(ns, 'path');
    path.setAttribute('d', 'M3.25 8.5L6.5 11.75L12.75 4.75');
    svg.appendChild(path);
    return svg;
  }
  var fallback = doc.createElement('span');
  fallback.textContent = '\u2713';
  return fallback;
}

function blurActiveInputForPicker(doc) {
  try {
    var ae = doc && doc.activeElement;
    if (!ae || ae === doc.body || typeof ae.blur !== 'function') return;
    var tag = (ae.tagName || '').toLowerCase();
    if (tag === 'input' || tag === 'textarea' || tag === 'select' || ae.isContentEditable) {
      ae.blur();
    }
  } catch (_) {}
}

function cleanSelectText(raw) {
  return String(raw || '').replace(/\s+/g, ' ').trim();
}

function isGenericSelectTitle(txt) {
  var low = cleanSelectText(txt).toLowerCase().replace(/[.:\u2026]+$/g, '');
  return !low || low === 'select an option' || low === 'select option' ||
    low === 'select' || low === 'choose an option' || low === 'choose option' ||
    low === 'select a value' || low === 'pilih opsi' || low === 'pilih';
}

function resolveAriaIdText(doc, idList, excludeValText) {
  if (!doc || !idList || typeof doc.getElementById !== 'function') return '';
  var ids = String(idList).trim().split(/\s+/);
  var out = [];
  var seen = {};
  var exclLow = cleanSelectText(excludeValText).toLowerCase();
  for (var i = 0; i < ids.length; i++) {
    var id = ids[i];
    if (!id || id.indexOf('dropdown-value-') !== -1) continue;
    var el = doc.getElementById(id);
    if (!el) continue;
    var txt = cleanSelectText(el.textContent);
    if (!txt) continue;
    var low = txt.toLowerCase();
    if (exclLow && low === exclLow) continue;
    if (!seen[low]) {
      seen[low] = true;
      out.push(txt);
    }
  }
  return out.join(' \u00b7 ');
}

function getLabelTextWithoutControl(labelEl, controlEl) {
  if (!labelEl) return '';
  if (!controlEl || !labelEl.contains || !labelEl.contains(controlEl)) {
    return cleanSelectText(labelEl.textContent);
  }
  var parts = [];
  var kids = labelEl.childNodes || [];
  for (var i = 0; i < kids.length; i++) {
    var n = kids[i];
    if (!n || n === controlEl) continue;
    if (n.nodeType === 1 && n.contains && n.contains(controlEl)) continue;
    var t = cleanSelectText(n.textContent);
    if (t) parts.push(t);
  }
  return cleanSelectText(parts.join(' '));
}

function humanizeSelectTestId(tid) {
  var s = cleanSelectText(tid);
  if (!s) return '';
  s = s.replace(/^(project-customizations-|cloud-trigger-editor-|url-security-|credential-|mcp-server-)/i, '');
  s = s.replace(/(-select|-dropdown|-picker)$/i, '');
  s = s.replace(/[-_]+/g, ' ').trim();
  if (!s) return '';
  return s.replace(/\b[a-z]/g, function (c) { return c.toUpperCase(); });
}

function resolveSelectMeta(selectEl, doc) {
  var title = '';
  var subtitle = '';
  if (!selectEl) return { title: 'Select option', subtitle: '' };

  var curSelectedText = '';
  try {
    if (selectEl.selectedIndex >= 0 && selectEl.options && selectEl.options[selectEl.selectedIndex]) {
      curSelectedText = cleanSelectText(selectEl.options[selectEl.selectedIndex].textContent);
    }
  } catch (_) {}

  var explicitTitle = cleanSelectText(selectEl.getAttribute && selectEl.getAttribute('data-picker-title'));
  var explicitSub = cleanSelectText(selectEl.getAttribute && selectEl.getAttribute('data-picker-subtitle'));
  var prevSib = selectEl.previousElementSibling || null;

  if (explicitTitle) {
    title = explicitTitle;
  }

  // 1. aria-labelledby on <select> or sibling .agy-select-trigger
  if (!title && selectEl.getAttribute) {
    var lb = selectEl.getAttribute('aria-labelledby');
    if (lb) {
      var lbTxt = resolveAriaIdText(doc, lb, curSelectedText);
      if (lbTxt && !isGenericSelectTitle(lbTxt)) title = lbTxt;
    }
  }
  if (!title && prevSib && prevSib.getAttribute) {
    var sibLb = prevSib.getAttribute('aria-labelledby');
    if (sibLb) {
      var sibLbTxt = resolveAriaIdText(doc, sibLb, curSelectedText);
      if (sibLbTxt && !isGenericSelectTitle(sibLbTxt)) title = sibLbTxt;
    }
  }

  // 2. Non-generic aria-label on <select> or sibling trigger
  var genericFallback = '';
  var selAria = cleanSelectText(selectEl.getAttribute && selectEl.getAttribute('aria-label'));
  if (selAria) {
    if (!title && !isGenericSelectTitle(selAria)) {
      title = selAria;
    } else if (!genericFallback) {
      genericFallback = selAria;
    }
  }
  var sibAria = cleanSelectText(prevSib && prevSib.getAttribute && prevSib.getAttribute('aria-label'));
  if (!title && sibAria && !isGenericSelectTitle(sibAria)) {
    title = sibAria;
  }

  // 3. Associated <label for="..."> or enclosing <label>
  if (!title) {
    try {
      if (selectEl.labels && selectEl.labels.length > 0) {
        var lblTxt = getLabelTextWithoutControl(selectEl.labels[0], selectEl);
        if (lblTxt && !isGenericSelectTitle(lblTxt)) title = lblTxt;
      }
    } catch (_) {}
  }
  if (!title && selectEl.id && doc && typeof doc.querySelector === 'function') {
    try {
      var safeId = selectEl.id.replace(/["\\]/g, '\\$&');
      var forLbl = doc.querySelector('label[for="' + safeId + '"]');
      if (forLbl) {
        var forTxt = getLabelTextWithoutControl(forLbl, selectEl);
        if (forTxt && !isGenericSelectTitle(forTxt)) title = forTxt;
      }
    } catch (_) {}
  }
  if (!title && typeof selectEl.closest === 'function') {
    var wrapLbl = selectEl.closest('label');
    if (wrapLbl) {
      var wrapTxt = getLabelTextWithoutControl(wrapLbl, selectEl);
      if (wrapTxt && !isGenericSelectTitle(wrapTxt)) title = wrapTxt;
    }
  }

  // 4. Immediate preceding label/strong/hint sibling in parent
  if (!title && prevSib) {
    var prevTag = (prevSib.tagName || '').toLowerCase();
    if (prevTag === 'label' || prevTag === 'strong' || prevTag === 'span') {
      var pTxt = cleanSelectText(prevSib.textContent);
      if (pTxt && pTxt.length <= 64 && !isGenericSelectTitle(pTxt) && pTxt.toLowerCase() !== curSelectedText.toLowerCase()) {
        title = pTxt;
      }
    }
  }

  // 5. Closest Settings / Card row left-column label (e.g. #theme-light-preset -> "Preset")
  if (!title && typeof selectEl.closest === 'function') {
    var rowHost = selectEl.closest('.agy-hf-field, .agy-cat-field, [id^="theme-"], .agy-card > div, .flex.justify-between');
    if (rowHost && typeof rowHost.querySelector === 'function') {
      var rowLbl = rowHost.querySelector('[id^="dropdown-label-"], label, strong, h3, h4');
      if (rowLbl && (!rowLbl.contains || !rowLbl.contains(selectEl))) {
        var rTxt = cleanSelectText(rowLbl.textContent);
        if (rTxt && rTxt.length <= 72 && !isGenericSelectTitle(rTxt)) {
          title = rTxt;
        }
      }
      if (!title && rowHost.firstElementChild && (!rowHost.firstElementChild.contains || !rowHost.firstElementChild.contains(selectEl))) {
        var leftCol = rowHost.firstElementChild;
        var primaryTextEl = (leftCol.firstElementChild && leftCol.firstElementChild.tagName !== 'SVG')
          ? leftCol.firstElementChild
          : leftCol;
        var colTxt = cleanSelectText(primaryTextEl.textContent);
        if (colTxt && colTxt.length <= 64 && !isGenericSelectTitle(colTxt)) {
          title = colTxt;
        }
      }
    }
  }

  // 6. title attr, humanized data-testid, placeholder <option>, generic aria-label, fallback
  if (!title) {
    var attrTitle = cleanSelectText(selectEl.getAttribute && selectEl.getAttribute('title'));
    if (attrTitle && !isGenericSelectTitle(attrTitle)) title = attrTitle;
  }
  if (!title && selectEl.getAttribute) {
    var tid = selectEl.getAttribute('data-testid') || (prevSib && prevSib.getAttribute ? prevSib.getAttribute('data-testid') : '');
    var hTid = humanizeSelectTestId(tid);
    if (hTid) title = hTid;
  }
  if (!title && selectEl.options && selectEl.options.length > 0) {
    var firstOpt = selectEl.options[0];
    if (firstOpt && firstOpt.disabled && firstOpt.value === '') {
      var phTxt = cleanSelectText(firstOpt.textContent);
      if (phTxt) title = phTxt;
    }
  }
  if (!title) {
    title = genericFallback || 'Select option';
  }

  // Subtitle inference
  if (explicitSub) {
    subtitle = explicitSub;
  } else {
    var descBy = (selectEl.getAttribute && selectEl.getAttribute('aria-describedby')) ||
      (prevSib && prevSib.getAttribute && prevSib.getAttribute('aria-describedby')) || '';
    if (descBy) {
      var dTxt = resolveAriaIdText(doc, descBy, title);
      if (dTxt && dTxt.length <= 160 && dTxt.toLowerCase() !== title.toLowerCase()) {
        subtitle = dTxt;
      }
    }
  }

  return { title: title, subtitle: subtitle };
}

function extractGroupsFromSelect(selectEl) {
  var groups = [];
  var looseItems = [];
  var totalOptions = selectEl && selectEl.options ? selectEl.options.length : 0;

  function flushLoose() {
    if (looseItems.length > 0) {
      groups.push({ label: '', items: looseItems });
      looseItems = [];
    }
  }

  function makeOptItem(opt, groupDisabled) {
    if (!opt || !opt.tagName || opt.tagName.toUpperCase() !== 'OPTION') return null;
    var isDisabled = Boolean(opt.disabled || groupDisabled);
    var val = opt.value !== undefined && opt.value !== null ? String(opt.value) : '';
    var label = cleanSelectText(opt.label || opt.textContent || val);
    // Skip pure empty placeholder option (index 0, value "", disabled, not selected) when other options exist
    if (isDisabled && val === '' && opt.index === 0 && !opt.selected && totalOptions > 1) {
      return null;
    }
    var sub = cleanSelectText(
      (opt.getAttribute && opt.getAttribute('data-picker-sub')) ||
      (opt.getAttribute && opt.getAttribute('title')) ||
      ''
    );
    if (sub && sub.toLowerCase() === label.toLowerCase()) sub = '';
    var badge = cleanSelectText(opt.getAttribute && opt.getAttribute('data-picker-badge'));
    return {
      value: val,
      label: label || val || '(Empty)',
      sub: sub,
      badge: badge,
      disabled: isDisabled,
      selected: Boolean(opt.selected),
      optionIndex: typeof opt.index === 'number' ? opt.index : -1
    };
  }

  var kids = (selectEl && selectEl.children) ? selectEl.children : [];
  for (var i = 0; i < kids.length; i++) {
    var node = kids[i];
    if (!node || !node.tagName) continue;
    var tag = node.tagName.toUpperCase();
    if (tag === 'OPTGROUP') {
      flushLoose();
      var gDisabled = Boolean(node.disabled);
      var gLabel = cleanSelectText(node.label || (node.getAttribute && node.getAttribute('label')) || '');
      var gItems = [];
      var gKids = node.children || [];
      for (var j = 0; j < gKids.length; j++) {
        var gItem = makeOptItem(gKids[j], gDisabled);
        if (gItem) gItems.push(gItem);
      }
      if (gItems.length > 0) {
        groups.push({ label: gLabel, items: gItems });
      }
    } else if (tag === 'OPTION') {
      var item = makeOptItem(node, false);
      if (item) looseItems.push(item);
    }
  }
  flushLoose();
  return groups;
}

function commitNativeSelectValue(selectEl, item, isMultiple) {
  if (!selectEl || !item) return false;
  var opts = selectEl.options || [];
  var targetOpt = (typeof item.optionIndex === 'number' && item.optionIndex >= 0 && opts[item.optionIndex])
    ? opts[item.optionIndex]
    : null;

  if (isMultiple) {
    if (!targetOpt) {
      for (var i = 0; i < opts.length; i++) {
        if (opts[i] && String(opts[i].value) === String(item.value)) {
          targetOpt = opts[i];
          break;
        }
      }
    }
    if (!targetOpt || targetOpt.disabled) return false;
    targetOpt.selected = !targetOpt.selected;
    try { selectEl.dispatchEvent(new Event('input', { bubbles: true })); } catch (_) {}
    try { selectEl.dispatchEvent(new Event('change', { bubbles: true })); } catch (_) {}
    return true;
  }

  var prevVal = String(selectEl.value !== undefined && selectEl.value !== null ? selectEl.value : '');
  var prevIdx = typeof selectEl.selectedIndex === 'number' ? selectEl.selectedIndex : -1;
  var nextVal = String(item.value !== undefined && item.value !== null ? item.value : '');

  if (targetOpt && prevIdx === targetOpt.index && prevVal === nextVal) {
    return false;
  }
  if (!targetOpt && prevVal === nextVal) {
    return false;
  }

  // Use native prototype setters so React controlled <select> elements always detect value changes.
  var proto = (typeof HTMLSelectElement !== 'undefined' && HTMLSelectElement.prototype)
    ? HTMLSelectElement.prototype
    : null;
  var valDesc = proto ? Object.getOwnPropertyDescriptor(proto, 'value') : null;
  var idxDesc = proto ? Object.getOwnPropertyDescriptor(proto, 'selectedIndex') : null;

  if (targetOpt && idxDesc && typeof idxDesc.set === 'function') {
    try { idxDesc.set.call(selectEl, targetOpt.index); } catch (_) {}
  }
  if (valDesc && typeof valDesc.set === 'function') {
    valDesc.set.call(selectEl, nextVal);
  } else {
    selectEl.value = nextVal;
  }

  // Ensure React's internal _valueTracker retains prevVal so React fires onChange reliably.
  try {
    var tracker = selectEl._valueTracker;
    if (tracker && typeof tracker.setValue === 'function') {
      tracker.setValue(prevVal);
    }
  } catch (_) {}

  try { selectEl.dispatchEvent(new Event('input', { bubbles: true })); } catch (_) {}
  try { selectEl.dispatchEvent(new Event('change', { bubbles: true })); } catch (_) {}
  return true;
}

function closeSelectPicker(opts) {
  if (typeof agySelectPickerCleanup === 'function') {
    var fn = agySelectPickerCleanup;
    try { fn(opts); } catch (_) {}
    return true;
  }
  return false;
}

function openSelectPicker(configOrSelectEl) {
  if (typeof document === 'undefined' || !document.body) return null;
  var doc = document;

  var isSelectEl = Boolean(
    configOrSelectEl &&
    configOrSelectEl.nodeType === 1 &&
    configOrSelectEl.tagName &&
    configOrSelectEl.tagName.toUpperCase() === 'SELECT'
  );

  var selectEl = isSelectEl ? configOrSelectEl : null;
  if (selectEl && (selectEl.disabled || selectEl.getAttribute('aria-disabled') === 'true')) {
    return null;
  }

  // Ensure sheets CSS is injected so picker styles are always ready.
  if (typeof injectGeminiStyle === 'function' && typeof GEMINI_IDS !== 'undefined') {
    if (!doc.getElementById(GEMINI_IDS.STYLE_SHEETS)) {
      injectGeminiStyle(GEMINI_IDS.STYLE_SHEETS, getGeminiSheetsCss());
    }
  }

  // Close any open picker (either ours or ai_models_menu's openOptionSheet) before opening.
  closeSelectPicker({ force: true });
  if (typeof agySelectPrevOptionClose === 'function') {
    try { agySelectPrevOptionClose({ force: true }); } catch (_) {}
  }

  blurActiveInputForPicker(doc);

  var config;
  if (selectEl) {
    var meta = resolveSelectMeta(selectEl, doc);
    var extractedGroups = extractGroupsFromSelect(selectEl);
    var selValues = {};
    if (selectEl.multiple && selectEl.options) {
      for (var si = 0; si < selectEl.options.length; si++) {
        if (selectEl.options[si] && selectEl.options[si].selected) {
          selValues[String(selectEl.options[si].value)] = true;
        }
      }
    }
    config = {
      title: meta.title,
      subtitle: meta.subtitle,
      value: selectEl.value,
      selectedIndex: typeof selectEl.selectedIndex === 'number' ? selectEl.selectedIndex : -1,
      multiple: Boolean(selectEl.multiple),
      selectedValues: selValues,
      groups: extractedGroups,
      searchable: false,
      searchPlaceholder: 'Filter options...',
      onSelect: function (val, item) {
        commitNativeSelectValue(selectEl, item, Boolean(selectEl.multiple));
      }
    };
  } else {
    config = configOrSelectEl || {};
  }

  var groups = [];
  if (Array.isArray(config.groups)) {
    groups = config.groups;
  } else if (Array.isArray(config.items)) {
    groups = [{ label: '', items: config.items }];
  }

  var totalItems = 0;
  for (var gi = 0; gi < groups.length; gi++) {
    if (groups[gi] && Array.isArray(groups[gi].items)) {
      totalItems += groups[gi].items.length;
    }
  }

  var isMultiple = Boolean(config.multiple);
  var curValStr = (config.value !== undefined && config.value !== null) ? String(config.value) : '';
  var curIdx = typeof config.selectedIndex === 'number' ? config.selectedIndex : -1;
  var multiSelected = {};
  if (isMultiple) {
    if (config.selectedValues && typeof config.selectedValues === 'object') {
      Object.keys(config.selectedValues).forEach(function (k) {
        if (config.selectedValues[k]) multiSelected[String(k)] = true;
      });
    } else if (Array.isArray(config.values)) {
      config.values.forEach(function (v) { multiSelected[String(v)] = true; });
    }
  }

  var pBackdrop = doc.createElement('div');
  pBackdrop.className = 'agy-picker-backdrop';
  pBackdrop.setAttribute('data-agy-select-picker', '1');

  var pSheet = doc.createElement('div');
  pSheet.className = 'agy-picker-sheet';
  pSheet.setAttribute('role', 'dialog');
  pSheet.setAttribute('aria-modal', 'true');
  pSheet.setAttribute('aria-label', config.title || 'Select option');
  pSheet.tabIndex = -1;
  pSheet.setAttribute('tabindex', '-1');

  var pHandle = doc.createElement('div');
  pHandle.className = 'agy-sheet-handle';
  pHandle.setAttribute('aria-label', 'Swipe down to dismiss');
  var pPill = doc.createElement('div');
  pPill.className = 'agy-sheet-handle-pill';
  pHandle.appendChild(pPill);
  pSheet.appendChild(pHandle);

  var pHead = doc.createElement('div');
  pHead.className = 'agy-picker-head';

  var headRow = doc.createElement('div');
  headRow.className = 'agy-picker-head-row';
  var pTitle = doc.createElement('div');
  pTitle.className = 'agy-picker-title';
  pTitle.textContent = config.title || 'Select option';
  headRow.appendChild(pTitle);

  if (isMultiple) {
    var doneBtn = doc.createElement('button');
    doneBtn.type = 'button';
    doneBtn.className = 'agy-picker-done-btn';
    doneBtn.textContent = 'Done';
    doneBtn.addEventListener('click', function () {
      dismissPicker();
    });
    headRow.appendChild(doneBtn);
  }
  pHead.appendChild(headRow);

  if (config.subtitle) {
    var pSub = doc.createElement('div');
    pSub.className = 'agy-picker-sub';
    pSub.textContent = config.subtitle;
    pHead.appendChild(pSub);
  }

  var query = '';
  if (config.searchable || totalItems >= 10) {
    pSheet.setAttribute('data-agy-picker-searchable', '1');
    var sInput = doc.createElement('input');
    sInput.type = 'search';
    sInput.className = 'agy-picker-search';
    sInput.placeholder = config.searchPlaceholder || 'Filter options...';
    sInput.setAttribute('aria-label', 'Filter options');
    sInput.autocomplete = 'off';
    sInput.spellcheck = false;
    sInput.setAttribute('autocorrect', 'off');
    sInput.setAttribute('autocapitalize', 'off');
    sInput.setAttribute('enterkeyhint', 'search');
    sInput.addEventListener('input', function (ev) {
      query = cleanSelectText(ev.target && ev.target.value).toLowerCase();
      renderList(false);
    });
    sInput.addEventListener('keydown', function (ev) {
      if (ev && (ev.key === 'Escape' || ev.keyCode === 27) && !ev.isComposing && sInput.value) {
        ev.preventDefault();
        ev.stopPropagation();
        if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
        sInput.value = '';
        query = '';
        renderList(false);
        try {
          if (typeof window !== 'undefined' && window.__agSearchClear && typeof window.__agSearchClear.syncInput === 'function') {
            window.__agSearchClear.syncInput(sInput);
          }
        } catch (_) {}
      }
    });
    pHead.appendChild(sInput);
  }
  pSheet.appendChild(pHead);

  var pList = doc.createElement('div');
  pList.className = 'agy-picker-list';
  pList.setAttribute('role', 'listbox');
  if (isMultiple) {
    pList.setAttribute('aria-multiselectable', 'true');
  }
  pSheet.appendChild(pList);
  pBackdrop.appendChild(pSheet);

  var pSwipe = null;
  var closed = false;
  var dismissing = false;

  function onPickerKeyDown(ev) {
    if (!ev || closed) return;
    if (ev.key === 'Escape' || ev.keyCode === 27) {
      ev.preventDefault();
      ev.stopPropagation();
      if (typeof ev.stopImmediatePropagation === 'function') {
        ev.stopImmediatePropagation();
      }
      dismissPicker();
    }
  }
  if (typeof doc.addEventListener === 'function') {
    doc.addEventListener('keydown', onPickerKeyDown, true);
  }

  function finishClose() {
    if (closed) return;
    closed = true;
    if (typeof doc.removeEventListener === 'function') {
      doc.removeEventListener('keydown', onPickerKeyDown, true);
    }
    if (pSwipe && typeof pSwipe.destroy === 'function') {
      try { pSwipe.destroy(); } catch (_) {}
    }
    if (pBackdrop.parentNode) {
      pBackdrop.parentNode.removeChild(pBackdrop);
    }
    if (agySelectPickerCleanup === handlePickerClose) {
      agySelectPickerCleanup = null;
    }
    if (typeof config.onClose === 'function') {
      try { config.onClose(); } catch (_) {}
    }
  }

  function dismissPicker() {
    if (closed || dismissing) return;
    dismissing = true;
    if (pSwipe && typeof pSwipe.dismissAnimated === 'function') {
      pSwipe.dismissAnimated();
    } else {
      finishClose();
    }
  }

  function handlePickerClose(opts) {
    if (opts && opts.force) {
      finishClose();
      return;
    }
    dismissPicker();
  }

  agySelectPickerCleanup = handlePickerClose;
  pSwipe = (typeof window !== 'undefined' && typeof window.__agAttachSwipeDismiss === 'function')
    ? window.__agAttachSwipeDismiss(pBackdrop, pSheet, finishClose, {
        scrollSelector: '.agy-picker-list',
        headerSelector: '.agy-picker-head',
        handleEl: pHandle
      })
    : null;

  pBackdrop.addEventListener('click', function (ev) {
    if (ev.target === pBackdrop) {
      dismissPicker();
    }
  });

  function isItemSelected(it) {
    if (!it) return false;
    if (isMultiple) {
      return Boolean(multiSelected[String(it.value)]);
    }
    if (selectEl && typeof it.optionIndex === 'number' && it.optionIndex >= 0 && curIdx >= 0) {
      return it.optionIndex === curIdx;
    }
    return String(it.value) === curValStr;
  }

  function renderList(scrollActiveIntoView) {
    while (pList.firstChild) {
      pList.removeChild(pList.firstChild);
    }
    var renderedGroups = 0;
    var firstSelectedBtn = null;

    for (var i = 0; i < groups.length; i++) {
      var g = groups[i];
      if (!g || !Array.isArray(g.items)) continue;
      var gLabelLow = cleanSelectText(g.label).toLowerCase();
      var filtered = !query
        ? g.items
        : g.items.filter(function (it) {
            if (!it) return false;
            var hay = (cleanSelectText(it.label) + ' ' + cleanSelectText(it.sub) + ' ' + gLabelLow).toLowerCase();
            return hay.indexOf(query) !== -1;
          });
      if (filtered.length === 0) continue;

      if (renderedGroups > 0) {
        var sep = doc.createElement('div');
        sep.className = 'agy-picker-sep';
        pList.appendChild(sep);
      }
      renderedGroups++;

      if (g.label) {
        var gHdr = doc.createElement('div');
        gHdr.className = 'agy-picker-group';
        gHdr.textContent = g.label;
        pList.appendChild(gHdr);
      }

      for (var j = 0; j < filtered.length; j++) {
        (function (it) {
          var isSel = isItemSelected(it);
          var isDis = Boolean(it.disabled);

          var rowBtn = doc.createElement('button');
          rowBtn.type = 'button';
          rowBtn.className = 'agy-picker-item' + (isSel ? ' selected' : '') + (isDis ? ' disabled' : '');
          rowBtn.setAttribute('role', 'option');
          rowBtn.setAttribute('aria-selected', isSel ? 'true' : 'false');
          if (isDis) {
            rowBtn.disabled = true;
            rowBtn.setAttribute('aria-disabled', 'true');
          }

          var main = doc.createElement('div');
          main.className = 'agy-picker-item-main';
          var lbl = doc.createElement('div');
          lbl.className = 'agy-picker-item-label';
          lbl.textContent = it.label || '';
          if (it.label) lbl.title = it.label;
          main.appendChild(lbl);

          if (it.sub) {
            var subEl = doc.createElement('div');
            subEl.className = 'agy-picker-item-sub';
            subEl.textContent = it.sub;
            subEl.title = it.sub;
            main.appendChild(subEl);
          }
          rowBtn.appendChild(main);

          if (it.badge || isSel) {
            var rWrap = doc.createElement('div');
            rWrap.className = 'agy-picker-item-right';
            if (it.badge) {
              var bdg = doc.createElement('span');
              bdg.className = it.badgeCls || 'agy-orch-src-badge';
              bdg.textContent = it.badge;
              bdg.title = it.badge;
              rWrap.appendChild(bdg);
            }
            if (isSel) {
              var chk = doc.createElement('span');
              chk.className = 'agy-picker-check';
              chk.appendChild(createSelectCheckSvg(doc));
              rWrap.appendChild(chk);
            }
            rowBtn.appendChild(rWrap);
          }

          rowBtn.addEventListener('click', function () {
            if (isDis) return;
            triggerSelectPickerHaptic('clock_tick');
            if (isMultiple) {
              var k = String(it.value);
              multiSelected[k] = !multiSelected[k];
              if (typeof config.onSelect === 'function') {
                config.onSelect(it.value, it);
              }
              renderList(false);
              return;
            }
            dismissPicker();
            if (typeof config.onSelect === 'function') {
              config.onSelect(it.value, it);
            }
          });

          if (isSel && !firstSelectedBtn) {
            firstSelectedBtn = rowBtn;
          }
          pList.appendChild(rowBtn);
        })(filtered[j]);
      }
    }

    if (renderedGroups === 0) {
      var emptyEl = doc.createElement('div');
      emptyEl.className = 'agy-picker-empty';
      emptyEl.textContent = 'No matching options';
      pList.appendChild(emptyEl);
    }

    if (scrollActiveIntoView && firstSelectedBtn && typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
      window.requestAnimationFrame(function () {
        try {
          if (closed || !pList.contains(firstSelectedBtn)) return;
          var listHeight = pList.clientHeight || 0;
          var itemTop = firstSelectedBtn.offsetTop || 0;
          var itemHeight = firstSelectedBtn.offsetHeight || 0;
          if (listHeight > 0 && (itemTop + itemHeight > listHeight || itemTop < pList.scrollTop)) {
            pList.scrollTop = Math.max(0, itemTop - Math.round((listHeight - itemHeight) / 2));
          }
        } catch (_) {}
      });
    }
  }

  renderList(true);
  doc.body.appendChild(pBackdrop);
  triggerSelectPickerHaptic('clock_tick');

  return {
    close: dismissPicker,
    backdrop: pBackdrop,
    sheet: pSheet
  };
}

function isInterceptableSelect(el) {
  if (!el || el.nodeType !== 1 || !el.tagName || el.tagName.toUpperCase() !== 'SELECT') {
    return false;
  }
  if (el.disabled) return false;
  if (el.getAttribute && (
    el.getAttribute('aria-disabled') === 'true' ||
    el.getAttribute('data-agy-native-select') === 'true'
  )) {
    return false;
  }
  // Inline multi-row listbox (<select size="4">) does not open a native popup.
  if (!el.multiple && Number(el.size || 0) > 1) {
    return false;
  }
  return true;
}

function findInterceptableSelect(rawTarget, includeLabel) {
  if (!rawTarget) return null;
  var el = rawTarget.nodeType === 1 ? rawTarget : rawTarget.parentElement;
  if (!el || typeof el.closest !== 'function') return null;
  var sel = el.closest('select');
  if (sel) {
    return isInterceptableSelect(sel) ? sel : null;
  }
  if (includeLabel) {
    var lbl = el.closest('label');
    if (lbl && lbl.control && isInterceptableSelect(lbl.control)) {
      return lbl.control;
    }
  }
  return null;
}

function installGlobalSelectInterceptor(doc) {
  if (typeof window === 'undefined' || !doc) return false;
  var global = window;

  global.__agOpenSelectPicker = openSelectPicker;
  global.__agCloseSelectPicker = closeSelectPicker;

  if (global.__agSelectInterceptorInstalled) {
    return true;
  }
  global.__agSelectInterceptorInstalled = true;

  // Chain __agCloseOptionPicker so mobile-ux.js Android Back closes whichever picker is active.
  if (typeof global.__agCloseOptionPicker === 'function' && global.__agCloseOptionPicker !== agyChainedCloseOptionPicker) {
    agySelectPrevOptionClose = global.__agCloseOptionPicker;
  }
  function agyChainedCloseOptionPicker(opts) {
    if (closeSelectPicker(opts)) return true;
    if (typeof agySelectPrevOptionClose === 'function') {
      try { return agySelectPrevOptionClose(opts); } catch (_) {}
    }
    return false;
  }
  global.__agCloseOptionPicker = agyChainedCloseOptionPicker;

  // Wrap __agHandleAndroidBack at top priority so select picker always dismisses before any modal underneath.
  if (!global.__agSelectPickerBackHookInstalled) {
    global.__agSelectPickerBackHookInstalled = true;
    var prevBack = global.__agHandleAndroidBack;
    global.__agHandleAndroidBack = function () {
      if (closeSelectPicker()) return true;
      return typeof prevBack === 'function' ? !!prevBack() : false;
    };
  }

  // Track touch drag threshold (10px) passively so scrolling over a <select> never opens the picker.
  var touchState = null;
  var lastDragMs = 0;
  var lastDragSelect = null;
  var DRAG_SLOP_SQ = 100; // 10px

  function wasRecentDrag(sel) {
    if (touchState && touchState.moved && touchState.select === sel) return true;
    return Boolean(lastDragSelect === sel && (Date.now() - lastDragMs) < 450);
  }

  function openForSelectGuarded(sel) {
    var now = Date.now();
    if (agySelectLastOpenEl === sel && (now - agySelectLastOpenMs) < 220 && agySelectPickerCleanup) {
      return;
    }
    agySelectLastOpenMs = now;
    agySelectLastOpenEl = sel;
    openSelectPicker(sel);
  }

  doc.addEventListener('touchstart', function (ev) {
    try {
      lastDragMs = 0;
      lastDragSelect = null;
      if (!ev.touches || ev.touches.length !== 1) {
        touchState = null;
        return;
      }
      var sel = findInterceptableSelect(ev.target, true);
      if (!sel) {
        touchState = null;
        return;
      }
      var t = ev.touches[0];
      touchState = { select: sel, x: t.clientX, y: t.clientY, moved: false };
    } catch (_) {}
  }, { passive: true, capture: true });

  doc.addEventListener('touchmove', function (ev) {
    try {
      if (!touchState || touchState.moved) return;
      if (!ev.touches || ev.touches.length !== 1) {
        touchState.moved = true;
        return;
      }
      var t = ev.touches[0];
      var dx = t.clientX - touchState.x;
      var dy = t.clientY - touchState.y;
      if ((dx * dx + dy * dy) > DRAG_SLOP_SQ) {
        touchState.moved = true;
      }
    } catch (_) {}
  }, { passive: true, capture: true });

  function finishTouchTrack() {
    if (touchState && touchState.moved) {
      lastDragMs = Date.now();
      lastDragSelect = touchState.select;
    }
    touchState = null;
  }

  doc.addEventListener('touchend', finishTouchTrack, { passive: true, capture: true });
  doc.addEventListener('touchcancel', finishTouchTrack, { passive: true, capture: true });

  // Block native black Android WebView <select> AlertDialog on mousedown (without blocking touch scroll).
  doc.addEventListener('mousedown', function (ev) {
    try {
      if (ev.button !== undefined && ev.button !== 0) return;
      var sel = findInterceptableSelect(ev.target, false);
      if (!sel) return;
      ev.preventDefault();
    } catch (_) {}
  }, { passive: false, capture: true });

  // Open unified Hybrid Orchestrator bottom sheet on clean tap/click (including <label for="...">).
  doc.addEventListener('click', function (ev) {
    try {
      var sel = findInterceptableSelect(ev.target, true);
      if (!sel) return;
      ev.preventDefault();
      ev.stopPropagation();
      if (wasRecentDrag(sel)) return;
      openForSelectGuarded(sel);
    } catch (_) {}
  }, { passive: false, capture: true });

  // Keyboard accessibility: intercept Enter / Space / ArrowDown / ArrowUp / F4 on focused <select>.
  doc.addEventListener('keydown', function (ev) {
    try {
      var key = ev.key || '';
      if (key !== 'Enter' && key !== ' ' && key !== 'Spacebar' && key !== 'ArrowDown' && key !== 'ArrowUp' && key !== 'F4') {
        return;
      }
      var sel = findInterceptableSelect(ev.target, false);
      if (!sel) return;
      ev.preventDefault();
      ev.stopPropagation();
      openForSelectGuarded(sel);
    } catch (_) {}
  }, { passive: false, capture: true });

  // Also intercept programmatic HTMLSelectElement.prototype.showPicker().
  try {
    if (typeof HTMLSelectElement !== 'undefined' && HTMLSelectElement.prototype &&
        typeof HTMLSelectElement.prototype.showPicker === 'function') {
      var origShowPicker = HTMLSelectElement.prototype.showPicker;
      HTMLSelectElement.prototype.showPicker = function () {
        if (isInterceptableSelect(this)) {
          openForSelectGuarded(this);
          return;
        }
        return origShowPicker.apply(this, arguments);
      };
    }
  } catch (_) {}

  return true;
}

function installGeminiSheets() {
  var styled = false;
  if (typeof injectGeminiStyle === 'function' && typeof GEMINI_IDS !== 'undefined') {
    styled = Boolean(injectGeminiStyle(GEMINI_IDS.STYLE_SHEETS, getGeminiSheetsCss()));
  }
  if (typeof document !== 'undefined') {
    installGlobalSelectInterceptor(document);
  }
  return styled;
}
