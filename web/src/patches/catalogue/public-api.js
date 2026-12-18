/**
 * patches/catalogue/public-api.js - Public API for opening and inspecting
 * the Skills, Plugins & MCP Catalogue.
 */

window.__agCatalogue = {
  __installed: true,
  openModal: openCatalogueModal,
  closeModal: closeCatalogueModal,
  mountEmbedded: mountCatalogueEmbedded,
  setEmbeddedTab: setCatalogueEmbeddedTab,
  closeFilterSheet: closeCatalogueFilterSheet,
  syncInstalled: syncCustomizationsStore,
  getSyncedState: buildSyncedCatalogueState,
  validateRepoUrl: validateCatalogueRepoUrl,
  validateMcpConfig: validateCatalogueMcpConfig,
  validateMcpUrl: validateCatalogueMcpUrl,
  detectCategory: detectCatalogueCategory,
  buildFilterChips: buildCatalogueFilterChips,
  matchesFilter: matchesCatalogueFilter,
  refreshMcpStates: fetchLiveMcpStates,
  refreshMcpServers: refreshLiveMcpServers,
  toggleMcpServer: toggleLiveMcpServer,
  isMarketplaceExcludedPlugin: isMarketplaceExcludedPlugin,
  MARKETPLACE_PLUGIN_EXCLUSIONS: MARKETPLACE_PLUGIN_EXCLUSIONS,
  CANONICAL_CATEGORIES: CATALOGUE_CANONICAL_CATEGORIES,
  MCP_KEEP_EXISTING_SENTINEL: MCP_KEEP_EXISTING_SENTINEL,
  PLUGINS: CATALOGUE_PLUGINS,
  SKILLS: CATALOGUE_SKILLS,
  MCPS: CATALOGUE_MCPS
};

window.__agOpenCatalogueModal = openCatalogueModal;
