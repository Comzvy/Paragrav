/**
 * patches/ai_models_menu/public-api.js - Minimal public UI facade for the AI Models & API Key menu.
 *
 * Intentionally does not expose getConfig/saveConfig or bridge mutators on window
 * so BYOK API keys and custom headers remain confined to AndroidBridge SharedPreferences
 * and this bundle's private closure.
 */

window.__agAiModels = Object.freeze({
  __installed: true,
  openModal: openAiModelsModal,
  closeModal: closeAiModelsModal,
  formatModelLabel: formatAiModelDisplayLabel
});

window.__agOpenAiModelsModal = openAiModelsModal;
window.__agFormatModelLabel = formatAiModelDisplayLabel;
window.__agIsByokOnlyMode = isByokOnlyMode;
window.__agIsLocalHfModel = isLocalHfGatewayModel;
