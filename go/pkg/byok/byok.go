// Package byok is the public façade over agy/internal/byok so external Go
// modules in this workspace (such as desktop/) can reuse Paragrav's
// zero-dependency BYOK store, crypto bundle, health tracker, wire translator,
// ACL helpers, and Hybrid CloudCode proxy without duplicating logic.
package byok

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	ib "agy/internal/byok"
)

// Bundle and local storage format constants.
const (
	BundleFormat            = ib.BundleFormat
	BundleVersion           = ib.BundleVersion
	BundleKDF               = ib.BundleKDF
	BundleCipher            = ib.BundleCipher
	DefaultPBKDF2Iterations = ib.DefaultPBKDF2Iterations
	MinPBKDF2Iterations     = ib.MinPBKDF2Iterations
	MaxPBKDF2Iterations     = ib.MaxPBKDF2Iterations
	MaxBundleBytes          = ib.MaxBundleBytes
	SaltBytes               = ib.SaltBytes
	IVBytes                 = ib.IVBytes
	TagBytes                = ib.TagBytes
	KeyBytes                = ib.KeyBytes
	LocalStateFormat        = ib.LocalStateFormat
)

// Health status categories.
const (
	StatusHealthy      = ib.StatusHealthy
	StatusExhausted    = ib.StatusExhausted
	StatusRateLimited  = ib.StatusRateLimited
	StatusAuthError    = ib.StatusAuthError
	StatusServerError  = ib.StatusServerError
	StatusModelError   = ib.StatusModelError
	StatusNetworkError = ib.StatusNetworkError
	StatusClientError  = ib.StatusClientError
)

// Server defaults, service identifiers, and payload caps.
const (
	DefaultProxyPort    = ib.DefaultProxyPort
	ProxyVersion        = ib.ProxyVersion
	ServiceDesktop      = ib.ServiceDesktop
	ServiceRemote       = ib.ServiceRemote
	MaxRequestBodyBytes = ib.MaxRequestBodyBytes
	MaxErrorBodyBytes   = ib.MaxErrorBodyBytes
)

// Schema, prefix, effort, and placeholder slot constants.
const (
	CurrentSchemaVersion      = ib.CurrentSchemaVersion
	DefaultCooldownSeconds    = ib.DefaultCooldownSeconds
	ByokModelPrefix           = ib.ByokModelPrefix
	AutoProfileID             = ib.AutoProfileID
	ByokEffortMarker          = ib.ByokEffortMarker
	ByokPlaceholderStart      = ib.ByokPlaceholderStart
	ByokPlaceholderMax        = ib.ByokPlaceholderMax
	ByokOrchestratorSlot      = ib.ByokOrchestratorSlot
	ByokOrchestratorModelID   = ib.ByokOrchestratorModelID
	ByokSetupError            = ib.ByokSetupError
	ByokRemoteSetupError      = ib.ByokRemoteSetupError
	MaxJSONNestingDepth       = ib.MaxJSONNestingDepth
	CapabilitiesSchemaVersion = ib.CapabilitiesSchemaVersion
)

// Wire translation limits.
const (
	MaxSSELineBytes                   = ib.MaxSSELineBytes
	MaxSchemaNestingDepth             = ib.MaxSchemaNestingDepth
	LocalHFProfileID                  = ib.LocalHFProfileID
	CompactLocalCatalogMaxTokensFloor = ib.CompactLocalCatalogMaxTokensFloor
	MinEvergreenCatalogMaxTokens      = ib.MinEvergreenCatalogMaxTokens
)

// Exported slices and sentinel errors.
var (
	CanonicalEffortOrder  = ib.CanonicalEffortOrder
	DefaultCloudCodeHosts = ib.DefaultCloudCodeHosts
	ProviderOrder         = ib.ProviderOrder

	ErrBodyTooLarge       = ib.ErrBodyTooLarge
	ErrBundleTooLarge     = ib.ErrBundleTooLarge
	ErrInvalidUpstreamURL = ib.ErrInvalidUpstreamURL
)

// Type aliases re-exported directly from agy/internal/byok.
type (
	ActiveByokEntry       = ib.ActiveByokEntry
	AiProfileHealth       = ib.AiProfileHealth
	CatalogRuntimeState   = ib.CatalogRuntimeState
	ContextOverflowInfo   = ib.ContextOverflowInfo
	DecryptedPayload      = ib.DecryptedPayload
	EncryptBundleOptions  = ib.EncryptBundleOptions
	EncryptedBundle       = ib.EncryptedBundle
	EventEmitter          = ib.EventEmitter
	FailoverDecision      = ib.FailoverDecision
	HealthResponse        = ib.HealthResponse
	HealthStatusJSON      = ib.HealthStatusJSON
	HybridProxyServer     = ib.HybridProxyServer
	ImportResult          = ib.ImportResult
	LocalStateEnvelope    = ib.LocalStateEnvelope
	Logger                = ib.Logger
	PlainBundle           = ib.PlainBundle
	ProfileHealthState    = ib.ProfileHealthState
	TelemetryStore        = ib.TelemetryStore
	TelemetryQuery        = ib.TelemetryQuery
	TelemetryRecord       = ib.TelemetryRecord
	TelemetrySnapshot     = ib.TelemetrySnapshot
	ProfileSpec           = ib.ProfileSpec
	ProfileStatusSnapshot = ib.ProfileStatusSnapshot
	SaveResult            = ib.SaveResult
	SecurityCheckResult   = ib.SecurityCheckResult
	ServerOptions         = ib.ServerOptions
	StartInfo             = ib.StartInfo
	StoredState           = ib.StoredState
	StreamOptions         = ib.StreamOptions
	SwitchEvent           = ib.SwitchEvent
)

// ---------------------------------------------------------------------------
// Store & Config Schema v2
// ---------------------------------------------------------------------------

func BuildDefaultConfig() map[string]any { return ib.BuildDefaultConfig() }
func MigrateAndNormalizeConfig(saved map[string]any) map[string]any {
	return ib.MigrateAndNormalizeConfig(saved)
}
func MigrateAndNormalizeConfigWithDefaults(saved, defaultsInput map[string]any) map[string]any {
	return ib.MigrateAndNormalizeConfigWithDefaults(saved, defaultsInput)
}
func SyncLegacyProvidersFromProfiles(cfg map[string]any) { ib.SyncLegacyProvidersFromProfiles(cfg) }
func ExtractSpecs(cfg map[string]any) []ProfileSpec      { return ib.ExtractSpecs(cfg) }
func FilterUsableSpecs(allSpecs []ProfileSpec) []ProfileSpec {
	return ib.FilterUsableSpecs(allSpecs)
}
func GetUsableProfilesForHybrid(cfg map[string]any, health *AiProfileHealth, nowMs int64) []ProfileSpec {
	return ib.GetUsableProfilesForHybrid(cfg, health, nowMs)
}
func ResolveActiveSpec(usable, allSpecs []ProfileSpec, activeProfileID string) *ProfileSpec {
	return ib.ResolveActiveSpec(usable, allSpecs, activeProfileID)
}
func SelectFirstHealthyProfile(usable []ProfileSpec, activeProfileID string, health *AiProfileHealth, nowMs int64) *ProfileSpec {
	return ib.SelectFirstHealthyProfile(usable, activeProfileID, health, nowMs)
}
func BuildCandidateChain(
	allProfiles []ProfileSpec,
	activeProfileID string,
	preferredProfileID string,
	preferredProviderID string,
	autoFailover bool,
	health *AiProfileHealth,
	nowMs int64,
) []ProfileSpec {
	return ib.BuildCandidateChain(allProfiles, activeProfileID, preferredProfileID, preferredProviderID, autoFailover, health, nowMs)
}
func BuildExhaustedPoolErrorMessage(usable []ProfileSpec, health *AiProfileHealth, nowMs int64, setupErr string) string {
	return ib.BuildExhaustedPoolErrorMessage(usable, health, nowMs, setupErr)
}
func IsUsableProfile(p *ProfileSpec) bool     { return ib.IsUsableProfile(p) }
func IsKeylessAllowed(providerID string) bool { return ib.IsKeylessAllowed(providerID) }
func IsReasoningModelID(id string) bool       { return ib.IsReasoningModelID(id) }
func DefaultEffortsForProtocol(wireProtocol string) []string {
	return ib.DefaultEffortsForProtocol(wireProtocol)
}
func IsValidModelID(modelID string, allowSlash bool) bool {
	return ib.IsValidModelID(modelID, allowSlash)
}
func IsOfficialAnthropicURL(rawURL string) bool { return ib.IsOfficialAnthropicURL(rawURL) }
func IsDangerousPropKey(key string) bool        { return ib.IsDangerousPropKey(key) }
func TrimTrailingSlashes(rawURL string) string  { return ib.TrimTrailingSlashes(rawURL) }
func NormalizeWireProtocol(rawProtocol, providerID string) string {
	return ib.NormalizeWireProtocol(rawProtocol, providerID)
}
func NormalizeEffortValue(raw string) string { return ib.NormalizeEffortValue(raw) }
func CanonicalizeEfforts(rawEfforts []string) []string {
	return ib.CanonicalizeEfforts(rawEfforts)
}
func PickDefaultEffort(canonicalEfforts []string, apiDefault string) string {
	return ib.PickDefaultEffort(canonicalEfforts, apiDefault)
}
func FormatEffortDisplayName(effort string) string { return ib.FormatEffortDisplayName(effort) }
func ClampEffortForSupported(requestedEffort string, supportedEfforts []string, hasSupported bool) string {
	return ib.ClampEffortForSupported(requestedEffort, supportedEfforts, hasSupported)
}
func ExtractCanonicalEfforts(modelJSON map[string]any) []string {
	return ib.ExtractCanonicalEfforts(modelJSON)
}
func FindModelSupportedEfforts(spec *ProfileSpec, modelID string) ([]string, bool) {
	return ib.FindModelSupportedEfforts(spec, modelID)
}
func MakeByokModelKey(profileID, rawModelID, effort string) string {
	return ib.MakeByokModelKey(profileID, rawModelID, effort)
}
func ParseByokModelEffort(key string) string { return ib.ParseByokModelEffort(key) }
func StripEffortSuffix(modelKey string) (cleanKey string, effort string) {
	return ib.StripEffortSuffix(modelKey)
}
func ParseByokModelKey(key string) (string, string, bool) {
	return ib.ParseByokModelKey(key)
}
func ParsePlaceholderSlot(model string) int { return ib.ParsePlaceholderSlot(model) }
func ResolvePlaceholderModelKey(model string, slotMap map[string]int) (string, bool) {
	return ib.ResolvePlaceholderModelKey(model, slotMap)
}
func AllocateStableByokSlot(slotMap map[string]int, modelKey string, activeKeys map[string]bool) (int, bool) {
	return ib.AllocateStableByokSlot(slotMap, modelKey, activeKeys)
}
func SanitizeSlotMap(rawSlotMap map[string]any) map[string]int {
	return ib.SanitizeSlotMap(rawSlotMap)
}
func SanitizeSlotMapInt(rawSlotMap map[string]int) map[string]int {
	return ib.SanitizeSlotMapInt(rawSlotMap)
}
func SanitizeJSONTree(val any, depth int) (any, error) { return ib.SanitizeJSONTree(val, depth) }
func ValidateGenAIModelID(modelID string) (string, error) {
	return ib.ValidateGenAIModelID(modelID)
}
func ValidateUpstreamURL(rawURL string, selfPort int) (*url.URL, error) {
	return ib.ValidateUpstreamURL(rawURL, selfPort)
}
func ResolveOpenAIChatURL(rawBaseURL, providerID, wireProtocol string) (string, error) {
	return ib.ResolveOpenAIChatURL(rawBaseURL, providerID, wireProtocol)
}
func ResolveAnthropicMessagesURL(rawBaseURL string) (string, error) {
	return ib.ResolveAnthropicMessagesURL(rawBaseURL)
}
func ResolveGenAIURL(rawBaseURL, actualModelID string, isStream bool) (string, error) {
	return ib.ResolveGenAIURL(rawBaseURL, actualModelID, isStream)
}
func ResolveModelForProfile(target *ProfileSpec, requestedModelID, originProviderID string, originalModelWasThinking bool) string {
	return ib.ResolveModelForProfile(target, requestedModelID, originProviderID, originalModelWasThinking)
}

// ---------------------------------------------------------------------------
// Health & Redaction
// ---------------------------------------------------------------------------

func NewAiProfileHealth() *AiProfileHealth { return ib.NewAiProfileHealth() }

func NewTelemetryStore(filePath string) *TelemetryStore { return ib.NewTelemetryStore(filePath) }
func ClassifyHTTPFailure(
	statusCode int,
	responseBody string,
	retryAfterHeader string,
	configuredCooldownMs int64,
	nowMs int64,
	extraSecrets []string,
) FailoverDecision {
	return ib.ClassifyHTTPFailure(statusCode, responseBody, retryAfterHeader, configuredCooldownMs, nowMs, extraSecrets)
}
func ClassifyNetworkFailure(err error, configuredCooldownMs int64, extraSecrets []string) FailoverDecision {
	return ib.ClassifyNetworkFailure(err, configuredCooldownMs, extraSecrets)
}
func ParseResetDurationMs(retryAfterHeader, responseBody string, nowMs int64) int64 {
	return ib.ParseResetDurationMs(retryAfterHeader, responseBody, nowMs)
}
func ExtractJSONStringField(rawJSON, field string) string {
	return ib.ExtractJSONStringField(rawJSON, field)
}
func FormatDurationHuman(ms int64) string { return ib.FormatDurationHuman(ms) }
func RedactSecrets(text string, extraSecrets ...string) string {
	return ib.RedactSecrets(text, extraSecrets...)
}
func RedactSensitiveTokens(text string, extraSecrets []string) string {
	return ib.RedactSensitiveTokens(text, extraSecrets)
}

// ---------------------------------------------------------------------------
// Wire Translation (Gemini <-> OpenAI <-> Anthropic <-> CloudCode)
// ---------------------------------------------------------------------------

func EstimateApproxPromptTokens(payload any) int { return ib.EstimateApproxPromptTokens(payload) }
func NormalizeJSONSchemaType(rawType string) string {
	return ib.NormalizeJSONSchemaType(rawType)
}
func NormalizeSchemaTypes(node any, depth int) (any, error) {
	return ib.NormalizeSchemaTypes(node, depth)
}
func MapEffortToAnthropicBudget(effort string, maxTokens int) int {
	return ib.MapEffortToAnthropicBudget(effort, maxTokens)
}
func IsAnthropicAdaptiveThinkingModel(modelID string) bool {
	return ib.IsAnthropicAdaptiveThinkingModel(modelID)
}
func MapEffortToAnthropicOutputEffort(effort, modelID string) string {
	return ib.MapEffortToAnthropicOutputEffort(effort, modelID)
}
func MapEffortToGeminiLevel(effort string) string { return ib.MapEffortToGeminiLevel(effort) }
func OpenAIUsageToGemini(usage map[string]any) map[string]any {
	return ib.OpenAIUsageToGemini(usage)
}
func MapOpenAIFinishReason(reason string) string  { return ib.MapOpenAIFinishReason(reason) }
func MapAnthropicStopReason(reason string) string { return ib.MapAnthropicStopReason(reason) }
func BuildCloudCodeResponseObject(parts []any, finishReason string, usage map[string]any) map[string]any {
	return ib.BuildCloudCodeResponseObject(parts, finishReason, usage)
}
func GeminiToOpenAIRequest(
	geminiReq map[string]any,
	actualModelID string,
	stream bool,
	reasoningEffort string,
	providerID string,
) (map[string]any, error) {
	return ib.GeminiToOpenAIRequest(geminiReq, actualModelID, stream, reasoningEffort, providerID)
}
func ConvertOpenAIJSONToCloudCode(openAIResp map[string]any, approxPromptTokens int) map[string]any {
	return ib.ConvertOpenAIJSONToCloudCode(openAIResp, approxPromptTokens)
}
func StreamOpenAISSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	return ib.StreamOpenAISSEToCloudCode(upstream, emit, opts)
}
func GeminiToAnthropicRequest(
	geminiReq map[string]any,
	actualModelID string,
	profileJSON map[string]any,
	stream bool,
	reasoningEffort string,
) (map[string]any, error) {
	return ib.GeminiToAnthropicRequest(geminiReq, actualModelID, profileJSON, stream, reasoningEffort)
}
func ConvertAnthropicJSONToCloudCode(anthResp map[string]any, approxPromptTokens int) map[string]any {
	return ib.ConvertAnthropicJSONToCloudCode(anthResp, approxPromptTokens)
}
func StreamAnthropicSSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	return ib.StreamAnthropicSSEToCloudCode(upstream, emit, opts)
}
func ApplyGenAIThinkingEffort(innerGeminiReq map[string]any, effectiveEffort string) map[string]any {
	return ib.ApplyGenAIThinkingEffort(innerGeminiReq, effectiveEffort)
}
func ApplyGenAIThinkingEffortForModel(innerGeminiReq map[string]any, effectiveEffort string, actualModelID string) map[string]any {
	return ib.ApplyGenAIThinkingEffortForModel(innerGeminiReq, effectiveEffort, actualModelID)
}
func WrapGenAISSEToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	return ib.WrapGenAISSEToCloudCode(upstream, emit, opts)
}

// ---------------------------------------------------------------------------
// CommandCode Auth & Wire Adapter
// ---------------------------------------------------------------------------

type CommandCodeCredentials = ib.CommandCodeCredentials
type CommandCodeUser = ib.CommandCodeUser
type CommandCodeLoginOptions = ib.CommandCodeLoginOptions
type CommandCodeWindowLimit = ib.CommandCodeWindowLimit
type CommandCodeQuota = ib.CommandCodeQuota

const (
	CommandCodeAPIBaseURL        = ib.CommandCodeAPIBaseURL
	CommandCodeStudioURL         = ib.CommandCodeStudioURL
	CommandCodeCreditsPath       = ib.CommandCodeCreditsPath
	CommandCodeSubscriptionsPath = ib.CommandCodeSubscriptionsPath
	CommandCodeUsageSummaryPath  = ib.CommandCodeUsageSummaryPath
	CommandCodeCLIVersion        = ib.CommandCodeCLIVersion
	CommandCodeSurfaceVersion    = ib.CommandCodeSurfaceVersion
)

func ResolveCommandCodeAuthFilePath(homeDir string) string {
	return ib.ResolveCommandCodeAuthFilePath(homeDir)
}
func ReadCommandCodeAuthFile(path string) (*CommandCodeCredentials, error) {
	return ib.ReadCommandCodeAuthFile(path)
}
func BuildCommandCodeLoginURL(studioBaseURL string, port int, state string) string {
	return ib.BuildCommandCodeLoginURL(studioBaseURL, port, state)
}
func ValidateCommandCodeAPIKey(ctx context.Context, baseURL, apiKey string) (*CommandCodeUser, error) {
	return ib.ValidateCommandCodeAPIKey(ctx, baseURL, apiKey)
}
func FetchCommandCodeQuota(ctx context.Context, baseURL, apiKey, orgID string) *CommandCodeQuota {
	return ib.FetchCommandCodeQuota(ctx, baseURL, apiKey, orgID)
}
func RunCommandCodeBrowserLogin(ctx context.Context, opts CommandCodeLoginOptions) (*CommandCodeCredentials, error) {
	return ib.RunCommandCodeBrowserLogin(ctx, opts)
}
func ResolveCommandCodeGenerateURL(rawBaseURL string) (string, error) {
	return ib.ResolveCommandCodeGenerateURL(rawBaseURL)
}
func GeminiToCommandCodeRequest(geminiReq map[string]any, actualModelID string, reasoningEffort string) map[string]any {
	return ib.GeminiToCommandCodeRequest(geminiReq, actualModelID, reasoningEffort)
}
func StreamCommandCodeNDJSONToCloudCode(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	return ib.StreamCommandCodeNDJSONToCloudCode(upstream, emit, opts)
}
func ConvertCommandCodeNDJSONToCloudCode(ndjsonBytes []byte, approxPromptTokens int) (map[string]any, error) {
	return ib.ConvertCommandCodeNDJSONToCloudCode(ndjsonBytes, approxPromptTokens)
}

// ---------------------------------------------------------------------------
// OpenCode Auth
// ---------------------------------------------------------------------------

type OpenCodeCredentials = ib.OpenCodeCredentials

const (
	OpenCodeAPIBaseURL   = ib.OpenCodeAPIBaseURL
	OpenCodeModelsURL    = ib.OpenCodeModelsURL
	OpenCodeConsoleURL   = ib.OpenCodeConsoleURL
	OpenCodeCLIUserAgent = ib.OpenCodeCLIUserAgent
	OpenCodeClientName   = ib.OpenCodeClientName
)

func ResolveOpenCodeAuthFilePath(homeDir string) string {
	return ib.ResolveOpenCodeAuthFilePath(homeDir)
}
func ReadOpenCodeAuthFile(path string) (*OpenCodeCredentials, error) {
	return ib.ReadOpenCodeAuthFile(path)
}
func ValidateOpenCodeAPIKey(ctx context.Context, modelsURL, apiKey string) (*OpenCodeCredentials, error) {
	return ib.ValidateOpenCodeAPIKey(ctx, modelsURL, apiKey)
}
func IsOpenCodeHost(rawURL string) bool {
	return ib.IsOpenCodeHost(rawURL)
}
func ApplyOpenCodeCompatHeaders(h http.Header, apiKey string) {
	ib.ApplyOpenCodeCompatHeaders(h, apiKey)
}
func OpenCodeSessionID() string {
	return ib.OpenCodeSessionID()
}
func OpenCodeDefaultModels() []any {
	return ib.OpenCodeDefaultModels()
}

// ---------------------------------------------------------------------------
// xAI (Grok Build) Auth & Token Refresh
// ---------------------------------------------------------------------------

type XaiCredentials = ib.XaiCredentials
type XaiOAuthEndpoints = ib.XaiOAuthEndpoints
type XaiOAuthLoginOptions = ib.XaiOAuthLoginOptions
type XaiTokenRefreshResult = ib.XaiTokenRefreshResult
type XaiQuota = ib.XaiQuota

const (
	XaiAPIBaseURL           = ib.XaiAPIBaseURL
	XaiModelsURL            = ib.XaiModelsURL
	XaiConsoleURL           = ib.XaiConsoleURL
	XaiManagementAPIBaseURL = ib.XaiManagementAPIBaseURL
	XaiOAuthIssuer          = ib.XaiOAuthIssuer
	XaiDefaultOAuthScopes   = ib.XaiDefaultOAuthScopes
)

func XaiDefaultModels() []any {
	return ib.XaiDefaultModels()
}
func ValidateXaiCallbackPort(raw string) (int, error) {
	return ib.ValidateXaiCallbackPort(raw)
}
func ValidateXaiTeamID(raw string) (string, error) {
	return ib.ValidateXaiTeamID(raw)
}
func FetchXaiQuota(ctx context.Context, managementBaseURL, managementKey, teamID string) *XaiQuota {
	return ib.FetchXaiQuota(ctx, managementBaseURL, managementKey, teamID)
}

// ---------------------------------------------------------------------------
// Provider usage / quota lookups
// ---------------------------------------------------------------------------

type OpenRouterQuota = ib.OpenRouterQuota
type DeepSeekBalanceInfo = ib.DeepSeekBalanceInfo
type DeepSeekQuota = ib.DeepSeekQuota
type ProfileUsageResult = ib.ProfileUsageResult

const (
	OpenRouterAPIBaseURL = ib.OpenRouterAPIBaseURL
	DeepSeekAPIBaseURL   = ib.DeepSeekAPIBaseURL
)

func IsProfileUsageSupported(providerID string) bool {
	return ib.IsProfileUsageSupported(providerID)
}
func ResolveOpenRouterQuotaURLs(rawBaseURL string) (string, string, error) {
	return ib.ResolveOpenRouterQuotaURLs(rawBaseURL)
}
func ResolveDeepSeekBalanceURL(rawBaseURL string) (string, error) {
	return ib.ResolveDeepSeekBalanceURL(rawBaseURL)
}
func FetchOpenRouterQuota(ctx context.Context, baseURL, apiKey string) *OpenRouterQuota {
	return ib.FetchOpenRouterQuota(ctx, baseURL, apiKey)
}
func FetchDeepSeekQuota(ctx context.Context, baseURL, apiKey string) *DeepSeekQuota {
	return ib.FetchDeepSeekQuota(ctx, baseURL, apiKey)
}
func FetchProfileUsage(ctx context.Context, spec *ProfileSpec) *ProfileUsageResult {
	return ib.FetchProfileUsage(ctx, spec)
}
func GeneratePKCEPair() (verifier string, challenge string, err error) {
	return ib.GeneratePKCEPair()
}
func DiscoverXaiOAuthEndpoints(ctx context.Context, issuer string) (*XaiOAuthEndpoints, error) {
	return ib.DiscoverXaiOAuthEndpoints(ctx, issuer)
}
func ValidateXaiAPIKey(ctx context.Context, modelsURL, apiKey string) (*XaiCredentials, error) {
	return ib.ValidateXaiAPIKey(ctx, modelsURL, apiKey)
}
func RunXaiOAuthBrowserLogin(ctx context.Context, opts XaiOAuthLoginOptions) (*XaiCredentials, error) {
	return ib.RunXaiOAuthBrowserLogin(ctx, opts)
}
func NeedsXaiTokenRefresh(profileRaw map[string]any, now time.Time) bool {
	return ib.NeedsXaiTokenRefresh(profileRaw, now)
}
func RefreshXaiOAuthToken(ctx context.Context, profileRaw map[string]any) (*XaiTokenRefreshResult, error) {
	return ib.RefreshXaiOAuthToken(ctx, profileRaw)
}
func EnsureFreshXaiAccessToken(
	ctx context.Context,
	cand *ProfileSpec,
	persist func(profileID, accessToken, refreshToken, expiresAt string) error,
) (string, error) {
	return ib.EnsureFreshXaiAccessToken(ctx, cand, persist)
}

// ---------------------------------------------------------------------------
// ChatGPT (Sign in with ChatGPT OAuth + API Key) & Claude Console Auth
// ---------------------------------------------------------------------------

type ChatGptCredentials = ib.ChatGptCredentials
type ChatGptOAuthLoginOptions = ib.ChatGptOAuthLoginOptions
type ChatGptTokenRefreshResult = ib.ChatGptTokenRefreshResult
type ClaudeCredentials = ib.ClaudeCredentials

const (
	ChatGptAPIBaseURL      = ib.ChatGptAPIBaseURL
	ChatGptModelsURL       = ib.ChatGptModelsURL
	ChatGptResponsesURL    = ib.ChatGptResponsesURL
	ChatGptConsoleURL      = ib.ChatGptConsoleURL
	ChatGptOAuthIssuer     = ib.ChatGptOAuthIssuer
	ChatGptAuthorizeURL    = ib.ChatGptAuthorizeURL
	ChatGptTokenURL        = ib.ChatGptTokenURL
	ChatGptDynamicClientID = ib.ChatGptDynamicClientID
	ChatGptAgentNameHint   = ib.ChatGptAgentNameHint
	ChatGptOAuthScopes     = ib.ChatGptOAuthScopes
	ChatGptOAuthResource   = ib.ChatGptOAuthResource
	ClaudeAPIBaseURL       = ib.ClaudeAPIBaseURL
	ClaudeModelsURL        = ib.ClaudeModelsURL
	ClaudeConsoleURL       = ib.ClaudeConsoleURL
)

func ChatGptDefaultModels() []any                          { return ib.ChatGptDefaultModels() }
func ValidateChatGptCallbackPort(raw string) (int, error)  { return ib.ValidateChatGptCallbackPort(raw) }
func ResolveOpenAIResponsesURL(rawBaseURL string) (string, error) {
	return ib.ResolveOpenAIResponsesURL(rawBaseURL)
}
func EnsureChatGptExtAgentHostID(configDir string) (string, error) {
	return ib.EnsureChatGptExtAgentHostID(configDir)
}
func DecodeJWTClaimsUnverified(token string) (map[string]any, error) {
	return ib.DecodeJWTClaimsUnverified(token)
}
func ValidateChatGptAccessToken(ctx context.Context, modelsURL, token string) (*ChatGptCredentials, []any, error) {
	return ib.ValidateChatGptAccessToken(ctx, modelsURL, token)
}
func RunChatGptOAuthLogin(ctx context.Context, opts ChatGptOAuthLoginOptions) (*ChatGptCredentials, []any, error) {
	return ib.RunChatGptOAuthLogin(ctx, opts)
}
func NeedsChatGptTokenRefresh(profileRaw map[string]any, accessToken string, now time.Time) bool {
	return ib.NeedsChatGptTokenRefresh(profileRaw, accessToken, now)
}
func RefreshChatGptOAuthToken(ctx context.Context, refreshToken, clientID string) (*ChatGptTokenRefreshResult, error) {
	return ib.RefreshChatGptOAuthToken(ctx, refreshToken, clientID)
}
func EnsureFreshChatGptAccessToken(
	ctx context.Context,
	cand *ProfileSpec,
	persist func(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error,
) (string, error) {
	return ib.EnsureFreshChatGptAccessToken(ctx, cand, persist)
}
func ValidateClaudeAPIKey(ctx context.Context, baseURL, apiKey string) (*ClaudeCredentials, []any, error) {
	return ib.ValidateClaudeAPIKey(ctx, baseURL, apiKey)
}
func GeminiToOpenAIResponsesRequest(geminiReq map[string]any, modelID, effort, sessionKey string) (map[string]any, error) {
	return ib.GeminiToOpenAIResponsesRequest(geminiReq, modelID, effort, sessionKey)
}
func StreamOpenAIResponsesToGemini(upstream io.Reader, emit EventEmitter, opts StreamOptions) error {
	return ib.StreamOpenAIResponsesToGemini(upstream, emit, opts)
}
func CollectOpenAIResponsesToGemini(upstream io.Reader, opts StreamOptions) (map[string]any, error) {
	return ib.CollectOpenAIResponsesToGemini(upstream, opts)
}

// ---------------------------------------------------------------------------
// Crypto, Bundle Import/Export, State Persistence & Windows ACLs
// ---------------------------------------------------------------------------

func PBKDF2SHA256(password, salt []byte, iter, keyLen int) []byte {
	return ib.PBKDF2SHA256(password, salt, iter, keyLen)
}
func CreatePlainBundle(config map[string]any, slotMap map[string]int, exportedAt string) (*PlainBundle, error) {
	return ib.CreatePlainBundle(config, slotMap, exportedAt)
}
func EncryptBundle(opts EncryptBundleOptions) (*EncryptedBundle, error) {
	return ib.EncryptBundle(opts)
}
func DecryptBundle(bundleObj map[string]any, passphrase string) (*DecryptedPayload, error) {
	return ib.DecryptBundle(bundleObj, passphrase)
}
func ParseImportInput(rawText, passphrase string) (*ImportResult, error) {
	return ib.ParseImportInput(rawText, passphrase)
}
func ParseImportObject(rawObj map[string]any, passphrase string) (*ImportResult, error) {
	return ib.ParseImportObject(rawObj, passphrase)
}
func IsEncryptedBundleObject(obj map[string]any) bool { return ib.IsEncryptedBundleObject(obj) }
func GetDefaultConfigPath() string                    { return ib.GetDefaultConfigPath() }
func LoadStoredState(filePath string) (*StoredState, error) {
	return ib.LoadStoredState(filePath)
}
func SaveStoredState(filePath string, config map[string]any, slotMap map[string]int) (*SaveResult, error) {
	return ib.SaveStoredState(filePath, config, slotMap)
}
func WriteSecretJSONFile(filePath string, obj any) (string, error) {
	return ib.WriteSecretJSONFile(filePath, obj)
}
func WindowsACLPrincipal() string { return ib.WindowsACLPrincipal() }
func EnforceWindowsUserOnlyACL(targetPath string, directory bool) bool {
	return ib.EnforceWindowsUserOnlyACL(targetPath, directory)
}

// ---------------------------------------------------------------------------
// Hybrid CloudCode Proxy Server & Security Helpers
// ---------------------------------------------------------------------------

func NewHybridProxyServer(opts ServerOptions) (*HybridProxyServer, error) {
	return ib.NewHybridProxyServer(opts)
}
func NewSSRFGuardedTransport(selfPortFn func() int, disableCompression bool, responseHeaderTimeout time.Duration) *http.Transport {
	return ib.NewSSRFGuardedTransport(selfPortFn, disableCompression, responseHeaderTimeout)
}
func CheckSSRFRedirect(req *http.Request, via []*http.Request, maxRedirects int, selfPort int) error {
	return ib.CheckSSRFRedirect(req, via, maxRedirects, selfPort)
}
func NormalizeLoopbackHost(host string) (string, error) { return ib.NormalizeLoopbackHost(host) }
func SanitizeURLForDisplay(rawURL string) string        { return ib.SanitizeURLForDisplay(rawURL) }
func ValidateIncomingRequestSecurity(r *http.Request, pathname string) SecurityCheckResult {
	return ib.ValidateIncomingRequestSecurity(r, pathname)
}
func SanitizeCustomHeaders(rawCustomHeaders map[string]any) map[string]string {
	return ib.SanitizeCustomHeaders(rawCustomHeaders)
}
func StripProxyEpochPrefix(subPath string) string { return ib.StripProxyEpochPrefix(subPath) }
func BuildActiveByokEntries(cfg map[string]any, slotMap map[string]int, health *AiProfileHealth, nowMs int64) ([]ActiveByokEntry, bool) {
	return ib.BuildActiveByokEntries(cfg, slotMap, health, nowMs)
}
func InjectHybridModelsIntoCatalog(
	root map[string]any,
	cfg map[string]any,
	slotMap map[string]int,
	health *AiProfileHealth,
	runtimeState *CatalogRuntimeState,
	nowMs int64,
) ([]string, bool) {
	return ib.InjectHybridModelsIntoCatalog(root, cfg, slotMap, health, runtimeState, nowMs)
}
func IsSupportedContentEncoding(ce string) bool { return ib.IsSupportedContentEncoding(ce) }
func DecodeEncodedBuffer(buf []byte, contentEncoding string, maxOutputLength int64) ([]byte, error) {
	return ib.DecodeEncodedBuffer(buf, contentEncoding, maxOutputLength)
}
func NewDecodedReadCloser(rc io.ReadCloser, contentEncoding string, maxOutputLength int64) (io.ReadCloser, error) {
	return ib.NewDecodedReadCloser(rc, contentEncoding, maxOutputLength)
}
func CheckProxyHealth(healthURL string, expectedService string, authToken string) (*HealthResponse, bool) {
	return ib.CheckProxyHealth(healthURL, expectedService, authToken)
}

func GenerateAuthToken() (string, error) { return ib.GenerateAuthToken() }
func DeriveByokPathToken(authToken string) string {
	return ib.DeriveByokPathToken(authToken)
}
func AttachByokAuth(req *http.Request, token string) { ib.AttachByokAuth(req, token) }

const HeaderByokToken = ib.HeaderByokToken
const AuthTokenEnv = ib.AuthTokenEnv

// ---------------------------------------------------------------------------
// Local AI & Small-Context Compaction Helpers
// ---------------------------------------------------------------------------

func IsLoopbackBaseURL(rawURL string) bool         { return ib.IsLoopbackBaseURL(rawURL) }
func IsManagedLocalProfile(spec *ProfileSpec) bool { return ib.IsManagedLocalProfile(spec) }
func IsLocalProfile(spec *ProfileSpec) bool        { return ib.IsLocalProfile(spec) }
func ShouldCompactLocalPrompt(spec *ProfileSpec) bool {
	return ib.ShouldCompactLocalPrompt(spec)
}
func ResolveMaxLocalTools(spec *ProfileSpec) int { return ib.ResolveMaxLocalTools(spec) }
func ResolveCatalogMaxTokens(modelMaxTokens int, isLocalProfile, compactLocalPrompt bool) int {
	return ib.ResolveCatalogMaxTokens(modelMaxTokens, isLocalProfile, compactLocalPrompt)
}
func FindModelEntry(spec *ProfileSpec, modelID string) map[string]any {
	return ib.FindModelEntry(spec, modelID)
}
func ResolveModelSupportsImages(spec *ProfileSpec, modelID string) bool {
	return ib.ResolveModelSupportsImages(spec, modelID)
}
func ResolveConfiguredLocalContextTokens(spec *ProfileSpec, modelID string) int {
	return ib.ResolveConfiguredLocalContextTokens(spec, modelID)
}
func QueryLiveLocalContextTokens(ctx context.Context, client *http.Client, baseURL string, fallbackCtx int) int {
	return ib.QueryLiveLocalContextTokens(ctx, client, baseURL, fallbackCtx)
}
func ClampLocalMaxTokens(oaiReq map[string]any, spec *ProfileSpec, modelID string, liveContextTokens int) {
	ib.ClampLocalMaxTokens(oaiReq, spec, modelID, liveContextTokens)
}
func ParseContextOverflowError(httpStatus int, errBody string) *ContextOverflowInfo {
	return ib.ParseContextOverflowError(httpStatus, errBody)
}
func ComputeTighterRetryContextBudget(info *ContextOverflowInfo, previousCtx int) int {
	return ib.ComputeTighterRetryContextBudget(info, previousCtx)
}
func StripUnsupportedMediaForTextOnlyModel(oaiReq map[string]any) {
	ib.StripUnsupportedMediaForTextOnlyModel(oaiReq)
}
func SanitizeOpenAIMessages(req map[string]any) { ib.SanitizeOpenAIMessages(req) }
func CompactOpenAIRequestForLocal(oaiReq map[string]any, maxTools, contextWindowTokens int) {
	ib.CompactOpenAIRequestForLocal(oaiReq, maxTools, contextWindowTokens)
}
func EstimateCompactedLocalGeminiTokens(reqObj map[string]any, localCtx int) int {
	return ib.EstimateCompactedLocalGeminiTokens(reqObj, localCtx)
}

// ---------------------------------------------------------------------------
// CloudCode Per-Boot Path Token Authentication Helpers
// ---------------------------------------------------------------------------

func DeriveCloudCodePathToken(gatewayToken string) string {
	return ib.DeriveCloudCodePathToken(gatewayToken)
}
func BuildCloudCodeEndpointURL(gwPort int, gatewayToken string, epoch int) string {
	return ib.BuildCloudCodeEndpointURL(gwPort, gatewayToken, epoch)
}
func StripAndValidateCloudCodePath(rawPath, rawEscapedPath, expectedPathToken string) (string, string, bool) {
	return ib.StripAndValidateCloudCodePath(rawPath, rawEscapedPath, expectedPathToken)
}

// ---------------------------------------------------------------------------
// Conversation Title Generation Policy Helpers
// ---------------------------------------------------------------------------

const (
	MaxConversationTitleRunes = ib.MaxConversationTitleRunes
	TitlePolicyMarker         = ib.TitlePolicyMarker
)

func IsConversationTitleRequest(req map[string]any) bool {
	return ib.IsConversationTitleRequest(req)
}

func PickCheaperTitleModel(spec *ib.ProfileSpec, currentModel string) string {
	return ib.PickCheaperTitleModel(spec, currentModel)
}
func GeminiToOpenAIRequestWithProfile(
	geminiReq map[string]any,
	actualModelID string,
	profileJSON map[string]any,
	stream bool,
	reasoningEffort string,
	providerID string,
) (map[string]any, error) {
	return ib.GeminiToOpenAIRequestWithProfile(geminiReq, actualModelID, profileJSON, stream, reasoningEffort, providerID)
}
func RewriteConversationTitleRequest(req map[string]any) (map[string]any, bool) {
	return ib.RewriteConversationTitleRequest(req)
}

func SanitizeGeneratedTitle(raw string, maxRunes int, workspaceHints ...string) string {
	return ib.SanitizeGeneratedTitle(raw, maxRunes, workspaceHints...)
}

func SanitizeGeminiTitleResponseJSON(body []byte, maxRunes int, workspaceHints ...string) []byte {
	return ib.SanitizeGeminiTitleResponseJSON(body, maxRunes, workspaceHints...)
}

func SanitizeGeminiTitleSSEBytes(body []byte, maxRunes int, workspaceHints ...string) []byte {
	return ib.SanitizeGeminiTitleSSEBytes(body, maxRunes, workspaceHints...)
}

// TitleSanitizingResponseWriter wraps http.ResponseWriter to sanitize 2xx
// conversation title-generation responses when Finish is called.
type TitleSanitizingResponseWriter interface {
	http.ResponseWriter
	http.Flusher
	Finish()
	Unwrap() http.ResponseWriter
}

func NewTitleSanitizingResponseWriter(w http.ResponseWriter, isStream bool, maxRunes int) TitleSanitizingResponseWriter {
	return ib.NewTitleSanitizingResponseWriter(w, isStream, maxRunes)
}
