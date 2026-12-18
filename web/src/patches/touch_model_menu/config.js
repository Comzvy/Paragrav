/**
 * patches/touch_model_menu/config.js - config, guard and bundle scope.
 *
 * First fragment: if the patch already installed, exit the whole IIFE.
 */
'use strict';

if (window.__agTouchModelMenu && window.__agTouchModelMenu.__installed) {
  return;
}

var CONFIG = {
  // selectors
  trigger: '[data-testid="model-selector-trigger"]',
  panel: '[data-testid="model-selector-panel"]',
  effortGroup: '[data-testid="model-selector-effort-group"]',
  effortGroupRow: '[data-testid="model-selector-effort-group-row"]',
  orchestratorRow: '[data-testid="model-selector-orchestrator"]',
  orchestratorFamilyRow: '[data-testid="orchestrator-picker-row"][data-model-base]',
  viewUsageRow: '[data-testid="model-selector-view-usage"]',
  effortOption: '[data-testid="model-selector-effort-option"]',
  orchestratorEffortOption: '[data-testid="orchestrator-picker-effort"]',
  orchestratorOption: '[data-testid="orchestrator-picker-row"], [data-testid="orchestrator-picker-default"], [data-testid="orchestrator-picker-effort"]',
  modelItem: '[data-testid="model-selector-item"]',
  menuItemRole: '[role="menuitem"]',
  mobileSheet: '[data-bottom-sheet-popup], [data-testid="bottom-sheet"]',
  // observer root
  root: '#root',
  // behaviour
  fallbackDelayMs: 90,
  retryDelayMs: 220,
  reopenGuardMs: 320,
  touchWindowMs: 500,
  tapMoveSlopPx: 12
};
