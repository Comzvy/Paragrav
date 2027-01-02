package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agy/pkg/byok"
)

const aiStreamTimeout = 300 * time.Second
const aiNonStreamTimeout = 300 * time.Second

func (s *Server) newAIUpstreamClient() (*http.Transport, *http.Client) {
	tr := byok.NewSSRFGuardedTransport(s.Port, true, aiStreamTimeout)
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return byok.CheckSSRFRedirect(req, via, 10, s.Port())
		},
	}
	return tr, client
}

// ---------------------------------------------------------------------------
// Model Discovery Endpoints (/v1/models, /models, /v1beta/models)
// ---------------------------------------------------------------------------

func (s *Server) handleGetOpenAIModels(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetAIConfig()
	if enabled, _ := cfg["enabled"].(bool); enabled {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		s.ensureCapabilitiesSyncedOnce(ctx)
		cancel()
		cfg = s.GetAIConfig()
	}
	writeGatewayJSON(w, http.StatusOK, buildOpenAIModelsList(cfg))
}

func (s *Server) handleGetGenAIModels(w http.ResponseWriter, r *http.Request) {
	cfg := s.GetAIConfig()
	if enabled, _ := cfg["enabled"].(bool); enabled {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		s.ensureCapabilitiesSyncedOnce(ctx)
		cancel()
		cfg = s.GetAIConfig()
	}
	writeGatewayJSON(w, http.StatusOK, buildGenAIModelsList(cfg))
}

func buildOpenAIModelsList(cfg map[string]any) map[string]any {
	data := make([]any, 0)
	enabled, _ := cfg["enabled"].(bool)
	allSpecs := byok.ExtractSpecs(cfg)
	var usable []byok.ProfileSpec
	if enabled {
		usable = byok.FilterUsableSpecs(allSpecs)
	}

	multiMode := isMultiProviderConfig(cfg)
	if enabled && len(usable) > 0 {
		data = append(data, map[string]any{
			"id":       byok.ByokOrchestratorModelID,
			"object":   "model",
			"owned_by": "orchestrator",
		})
	}

	seen := map[string]bool{}
	appendModelsForSpec := func(spec *byok.ProfileSpec, prefix string) {
		if spec == nil || spec.RawJSON == nil {
			return
		}
		rawArr, _ := spec.RawJSON["models"].([]any)
		for _, rawM := range rawArr {
			m, ok := rawM.(map[string]any)
			if !ok {
				continue
			}
			if en, has := m["enabled"].(bool); has && !en {
				continue
			}
			rawID, _ := m["modelId"].(string)
			rawID = strings.TrimSpace(rawID)
			if rawID == "" {
				continue
			}
			efforts := byok.ExtractCanonicalEfforts(m)
			if len(efforts) >= 2 {
				for _, ef := range efforts {
					id := prefix + rawID + byok.ByokEffortMarker + ef
					if seen[id] {
						continue
					}
					seen[id] = true
					data = append(data, map[string]any{
						"id":       id,
						"object":   "model",
						"owned_by": spec.ProviderID,
					})
				}
			} else {
				id := prefix + rawID
				if seen[id] {
					continue
				}
				seen[id] = true
				data = append(data, map[string]any{
					"id":       id,
					"object":   "model",
					"owned_by": spec.ProviderID,
				})
			}
		}
	}

	if multiMode {
		for i := range usable {
			appendModelsForSpec(&usable[i], usable[i].ID+"::")
		}
	} else if len(usable) > 0 {
		activeID, _ := cfg["activeProfileId"].(string)
		activeSpec := byok.ResolveActiveSpec(usable, allSpecs, activeID)
		appendModelsForSpec(activeSpec, "")
	}

	if len(data) == 0 {
		data = append(data, map[string]any{
			"id":       BYOKSetupModelID,
			"object":   "model",
			"owned_by": "byok",
		})
	}

	return map[string]any{
		"object": "list",
		"data":   data,
	}
}

func buildGenAIModelsList(cfg map[string]any) map[string]any {
	models := make([]any, 0)
	enabled, _ := cfg["enabled"].(bool)
	allSpecs := byok.ExtractSpecs(cfg)
	var usable []byok.ProfileSpec
	if enabled && cfg != nil {
		usable = byok.FilterUsableSpecs(allSpecs)
	}
	if !enabled || len(usable) == 0 {
		models = append(models, map[string]any{
			"name":                       "models/" + BYOKSetupModelID,
			"displayName":                "Configure API Key (BYOK)",
			"inputTokenLimit":            131072,
			"outputTokenLimit":           32768,
			"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
		})
		return map[string]any{"models": models}
	}

	multiMode := isMultiProviderConfig(cfg)
	models = append(models, map[string]any{
		"name":                       "models/" + byok.ByokOrchestratorModelID,
		"displayName":                "Hybrid Orchestrator",
		"inputTokenLimit":            1048576,
		"outputTokenLimit":           32768,
		"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
	})

	activeID, _ := cfg["activeProfileId"].(string)
	activeSpec := byok.ResolveActiveSpec(usable, allSpecs, activeID)
	if activeSpec == nil {
		activeSpec = &usable[0]
	}

	appendProfTag := multiMode && len(usable) > 1
	seenNames := map[string]bool{}
	if multiMode {
		for i := range usable {
			models = appendGenAIProfileModels(models, &usable[i], usable[i].ID+"::", appendProfTag, seenNames)
		}
	} else {
		models = appendGenAIProfileModels(models, activeSpec, "", false, seenNames)
	}
	return map[string]any{"models": models}
}

func appendGenAIProfileModels(models []any, spec *byok.ProfileSpec, prefix string, appendProfTag bool, seenNames map[string]bool) []any {
	if spec == nil || spec.RawJSON == nil {
		return models
	}
	isLocal := byok.IsLocalProfile(spec)
	compactLocal := byok.ShouldCompactLocalPrompt(spec)
	defaultCtx := 128000
	if isLocal {
		defaultCtx = 8192
	}
	rawArr, _ := spec.RawJSON["models"].([]any)
	for _, rawM := range rawArr {
		m, ok := rawM.(map[string]any)
		if !ok {
			continue
		}
		if en, has := m["enabled"].(bool); has && !en {
			continue
		}
		rawID, _ := m["modelId"].(string)
		rawID = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawID), "models/"))
		if rawID == "" {
			continue
		}
		baseDisp, _ := m["displayName"].(string)
		baseDisp = strings.TrimSpace(baseDisp)
		if baseDisp == "" {
			baseDisp = rawID
		}
		if appendProfTag && spec.Name != "" && !strings.Contains(baseDisp, spec.Name) {
			baseDisp = baseDisp + " [" + spec.Name + "]"
		}
		realMaxTokens := jsonInt(m["maxTokens"])
		if realMaxTokens <= 0 {
			realMaxTokens = defaultCtx
		}
		inLimit := byok.ResolveCatalogMaxTokens(realMaxTokens, isLocal, compactLocal)
		if inLimit < 65536 {
			inLimit = 131072
		}
		outLimit := jsonInt(m["maxOutputTokens"])
		if outLimit <= 0 {
			if isLocal {
				outLimit = realMaxTokens / 2
				if outLimit < 512 {
					outLimit = 512
				}
				if outLimit > 4096 {
					outLimit = 4096
				}
			} else {
				outLimit = 16384
			}
		}
		if outLimit > inLimit {
			outLimit = inLimit
		}
		if outLimit > 32768 {
			outLimit = 32768
		}
		type variant struct {
			name string
			disp string
		}
		efforts := byok.ExtractCanonicalEfforts(m)
		var variants []variant
		if len(efforts) >= 2 {
			for _, ef := range efforts {
				variants = append(variants, variant{
					name: "models/" + prefix + rawID + byok.ByokEffortMarker + ef,
					disp: baseDisp + " (" + byok.FormatEffortDisplayName(ef) + ")",
				})
			}
		} else {
			variants = append(variants, variant{
				name: "models/" + prefix + rawID,
				disp: baseDisp,
			})
		}
		for _, v := range variants {
			if seenNames != nil {
				if seenNames[v.name] {
					continue
				}
				seenNames[v.name] = true
			}
			models = append(models, map[string]any{
				"name":                       v.name,
				"displayName":                v.disp,
				"inputTokenLimit":            inLimit,
				"outputTokenLimit":           outLimit,
				"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
			})
		}
	}
	return models
}

// ---------------------------------------------------------------------------
// Pure-BYOK & Local AI Inference Router
// ---------------------------------------------------------------------------

type aiAttemptOutcome int

const (
	aiAttemptSucceeded aiAttemptOutcome = iota
	aiAttemptFailoverRetryable
	aiAttemptTerminalError
	aiAttemptCommittedError
)

type aiAttemptResult struct {
	outcome     aiAttemptOutcome
	decision    *byok.FailoverDecision
	httpStatus  int
	contentType string
	errorBody   string
}

func (s *Server) handlePostChatCompletions(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := s.readRequestBodyLimited(w, r)
	if !ok {
		return
	}
	var baseReq map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(bodyBytes), &baseReq); err != nil || baseReq == nil {
		writeAIJSONError(w, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	cfg := s.GetAIConfig()
	enabled, _ := cfg["enabled"].(bool)
	allSpecs := byok.ExtractSpecs(cfg)
	requestedModel, _ := baseReq["model"].(string)
	requestedModel = strings.TrimSpace(requestedModel)

	if !enabled || requestedModel == BYOKSetupModelID || len(allSpecs) == 0 {
		writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
		return
	}

	usable := byok.FilterUsableSpecs(allSpecs)
	cleanRequestedModel, requestedEffort := byok.StripEffortSuffix(requestedModel)
	baseModelID := cleanRequestedModel
	var preferredProfileID, preferredProviderID string

	if isOrchestratorModelID(baseModelID) {
		orchModel := resolveOrchestratorModelID(cfg, allSpecs, usable)
		if orchModel == "" {
			writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
			return
		}
		baseModelID = orchModel
	}

	if idx := strings.Index(cleanRequestedModel, "::"); idx >= 0 {
		prefix := cleanRequestedModel[:idx]
		baseModelID = cleanRequestedModel[idx+2:]
		if findSpecByID(allSpecs, prefix) != nil {
			preferredProfileID = prefix
		} else {
			preferredProviderID = prefix
		}
	}

	activeProfileID, _ := cfg["activeProfileId"].(string)
	autoFailover := configBool(cfg, "autoFailover", true)
	cooldownMs := configCooldownMs(cfg)
	nowMs := time.Now().UnixMilli()

	explicitLocalHF := preferredProfileID == LocalHFProfileID
	var chain []byok.ProfileSpec
	if explicitLocalHF {
		if localSpec := findSpecByID(allSpecs, LocalHFProfileID); localSpec != nil && localSpec.Enabled {
			chain = []byok.ProfileSpec{*localSpec}
		}
	} else {
		chain = byok.BuildCandidateChain(
			allSpecs, activeProfileID, preferredProfileID, preferredProviderID,
			autoFailover, s.health, nowMs,
		)
	}

	if len(chain) == 0 {
		status := http.StatusTooManyRequests
		if len(usable) == 0 {
			status = http.StatusBadRequest
		}
		writeAIJSONError(w, status, byok.BuildExhaustedPoolErrorMessage(usable, s.health, nowMs, byok.ByokSetupError))
		return
	}

	byok.SanitizeOpenAIMessages(baseReq)
	primary := chain[0]
	configuredActive := findSpecByID(allSpecs, activeProfileID)
	originProviderID := preferredProviderID
	if originProviderID == "" {
		originProviderID = primary.ProviderID
	}
	requestedIsReasoning := (requestedEffort != "" && requestedEffort != "none") || byok.IsReasoningModelID(baseModelID)

	var failureParts []string
	lastReason := ""
	lastStatus := http.StatusBadGateway

	for i := range chain {
		cand := &chain[i]
		attemptReq := baseReq
		if len(chain) > 1 {
			attemptReq = cloneMap(baseReq)
		}
		actualModelID := byok.ResolveModelForProfile(cand, baseModelID, originProviderID, requestedIsReasoning)
		attemptReq["model"] = actualModelID
		if requestedEffort != "" {
			supported, hasSupported := byok.FindModelSupportedEfforts(cand, actualModelID)
			effectiveEffort := byok.ClampEffortForSupported(requestedEffort, supported, hasSupported)
			if effectiveEffort != "" {
				applyEffortToOpenAIRequest(attemptReq, effectiveEffort, cand.ProviderID, cand.WireProtocol)
			}
		}

		// Pure BYOK title-gen optimization on /v1/chat/completions.
		_, chatIsTitle := byok.RewriteConversationTitleRequest(attemptReq)

		var res aiAttemptResult
		if cand.WireProtocol == "anthropic" {
			res = s.attemptAnthropicViaOpenAI(r.Context(), cand, actualModelID, attemptReq, cooldownMs, w)
		} else if cand.WireProtocol == "commandcode" {
			res = s.attemptCommandCodeViaOpenAI(r.Context(), cand, actualModelID, attemptReq, cooldownMs, w)
		} else {
			if chatIsTitle && attemptReq != nil {
				if cheaper := byok.PickCheaperTitleModel(cand, actualModelID); cheaper != "" {
					actualModelID = cheaper
					attemptReq["model"] = actualModelID
				}
				if sup, has := byok.FindModelSupportedEfforts(cand, actualModelID); has && len(sup) > 0 {
					if eff := byok.ClampEffortForSupported("none", sup, has); eff == "none" {
						applyEffortToOpenAIRequest(attemptReq, "none", cand.ProviderID, cand.WireProtocol)
					}
				}
				if mt := jsonInt(attemptReq["max_completion_tokens"]); mt <= 0 || mt > 512 {
					attemptReq["max_completion_tokens"] = 512
				}
				if mt := jsonInt(attemptReq["max_tokens"]); mt <= 0 || mt > 512 {
					attemptReq["max_tokens"] = 512
				}
			}
			injectOpenRouterClaudeCaching(attemptReq, actualModelID, cand.ProviderID, cand.RawJSON)
			res = s.attemptOpenAIChat(r.Context(), cand, attemptReq, cooldownMs, w)
		}

		switch res.outcome {
		case aiAttemptSucceeded:
			s.health.RecordSuccess(cand.ID, time.Now().UnixMilli())
			isAutoSelection := preferredProfileID == "" || preferredProfileID == byok.AutoProfileID
			if !explicitLocalHF && (i > 0 || (isAutoSelection && cand.ID != activeProfileID)) {
				fromSpec := configuredActive
				if i > 0 {
					fromSpec = &primary
				}
				reason := lastReason
				if reason == "" {
					reason = "Previous active profile exhausted/blocked"
				}
				s.promoteActiveProfileOnFailover(fromSpec, cand, reason, actualModelID)
			}
			return

		case aiAttemptCommittedError:
			return

		case aiAttemptTerminalError:
			writeRawUpstreamError(w, res.httpStatus, res.contentType, res.errorBody)
			return

		default:
			if res.decision != nil {
				s.health.RecordFailure(cand.ID, *res.decision, time.Now().UnixMilli())
				lastReason = res.decision.ShortReason
			}
			if lastReason == "" {
				lastReason = fmt.Sprintf("HTTP %d", res.httpStatus)
			}
			if res.httpStatus > 0 {
				lastStatus = res.httpStatus
			}
			failureParts = append(failureParts, fmt.Sprintf("%s: %s", cand.Name, lastReason))
			s.logs.Append("byok", "WARN", fmt.Sprintf("BYOK profile %q failed (%s), trying next...", cand.Name, lastReason))
		}
	}

	writeAIJSONError(w, lastStatus, fmt.Sprintf("All %d BYOK profile(s) failed: %s", len(chain), strings.Join(failureParts, "; ")))
}

func (s *Server) isManagedLocalAIURL(rawURL string) bool {
	if s.localAIPort <= 0 || !byok.IsLoopbackBaseURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return false
	}
	return u.Port() == fmt.Sprintf("%d", s.localAIPort)
}

func (s *Server) attemptOpenAIChat(
	ctx context.Context,
	cand *byok.ProfileSpec,
	reqObj map[string]any,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	actualModelID, _ := reqObj["model"].(string)
	isManagedLocal := byok.IsManagedLocalProfile(cand) || s.isManagedLocalAIURL(cand.BaseURL)
	isLocal := isManagedLocal || byok.IsLocalProfile(cand)
	compactLocal := byok.ShouldCompactLocalPrompt(cand)
	if isManagedLocal && cand != nil && cand.RawJSON != nil {
		if _, explicit := cand.RawJSON["compactLocalPrompt"]; !explicit {
			compactLocal = true
		}
	}
	supportsImages := byok.ResolveModelSupportsImages(cand, actualModelID)

	if isManagedLocal {
		if err := s.ensureLocalAIForModel(ctx, actualModelID); err != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusServiceUnavailable,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusServiceUnavailable, "Local AI server failed to start: "+byok.RedactSecrets(err.Error(), cand.APIKey)),
			}
		}
	}

	targetURL, err := byok.ResolveOpenAIChatURL(cand.BaseURL, cand.ProviderID, cand.WireProtocol)
	if cand.WireProtocol == "openai_responses" {
		targetURL, err = byok.ResolveOpenAIResponsesURL(cand.BaseURL)
	}
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}
	if _, err := byok.ValidateUpstreamURL(targetURL, s.Port()); err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}

	if !supportsImages {
		byok.StripUnsupportedMediaForTextOnlyModel(reqObj)
	}
	currentLocalCtxBudget := 0
	if isLocal {
		configuredCtx := byok.ResolveConfiguredLocalContextTokens(cand, actualModelID)
		currentLocalCtxBudget = byok.QueryLiveLocalContextTokens(ctx, s.upstreamClient, cand.BaseURL, configuredCtx)
		byok.ClampLocalMaxTokens(reqObj, cand, actualModelID, currentLocalCtxBudget)
		if compactLocal {
			byok.CompactOpenAIRequestForLocal(reqObj, byok.ResolveMaxLocalTools(cand), currentLocalCtxBudget)
		}
	}

	isStream, _ := reqObj["stream"].(bool)
	outBytes, err := json.Marshal(reqObj)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, "Failed to serialize request JSON"),
		}
	}

	sanitizedCustom := sanitizeProfileCustomHeaders(cand)
	secrets := collectProfileSecrets(cand, sanitizedCustom)
	effectiveAPIKey := cand.APIKey
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "xai") {
		freshKey, refreshErr := byok.EnsureFreshXaiAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string) error {
			return s.persistXaiTokens(profileID, accessToken, refreshToken, expiresAt)
		})
		if refreshErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusUnauthorized, "xAI OAuth token refresh failed: "+byok.RedactSecrets(refreshErr.Error(), secrets...)),
			}
		}
		effectiveAPIKey = freshKey
		if effectiveAPIKey != cand.APIKey && effectiveAPIKey != "" {
			secrets = append(secrets, effectiveAPIKey)
		}
	}
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "chatgpt") {
		freshKey, refreshErr := byok.EnsureFreshChatGptAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error {
			return s.persistChatGptTokens(profileID, accessToken, refreshToken, expiresAt, earliestRefreshAt)
		})
		if refreshErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusUnauthorized, "ChatGPT OAuth token refresh failed: "+byok.RedactSecrets(refreshErr.Error(), secrets...)),
			}
		}
		effectiveAPIKey = freshKey
		if effectiveAPIKey != cand.APIKey && effectiveAPIKey != "" {
			secrets = append(secrets, effectiveAPIKey)
		}
	}

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json; charset=utf-8")
	reqHeaders.Set("User-Agent", "Paragrav-Desktop/1.0")
	if isStream {
		reqHeaders.Set("Accept", "text/event-stream")
	} else {
		reqHeaders.Set("Accept", "application/json")
	}
	if effectiveAPIKey != "" {
		switch cand.ProviderID {
		case "anthropic", "custom_anthropic":
			reqHeaders.Set("x-api-key", effectiveAPIKey)
			reqHeaders.Set("anthropic-version", "2023-06-01")
			if !byok.IsOfficialAnthropicURL(targetURL) {
				reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
			}
		case "openrouter":
			reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
			reqHeaders.Set("HTTP-Referer", "https://paragrav.app")
			reqHeaders.Set("X-Title", "Paragrav Desktop")
		default:
			reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
		}
	}
	if byok.IsOpenCodeHost(targetURL) {
		byok.ApplyOpenCodeCompatHeaders(reqHeaders, effectiveAPIKey)
	}
	for k, v := range sanitizedCustom {
		reqHeaders.Set(k, v)
	}

	maxLocalAttempts := 1
	if isLocal {
		maxLocalAttempts = 2
	}

	var resp *http.Response
	var cancel context.CancelFunc
	for localAttempt := 0; localAttempt < maxLocalAttempts; localAttempt++ {
		var postErr error
		resp, cancel, postErr = s.doUpstreamPost(ctx, targetURL, reqHeaders, outBytes, isStream)
		if postErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			if isManagedLocal {
				return aiAttemptResult{
					outcome:     aiAttemptTerminalError,
					httpStatus:  http.StatusServiceUnavailable,
					contentType: "application/json; charset=utf-8",
					errorBody:   marshalAIErrorJSON(http.StatusServiceUnavailable, "Local AI server unreachable: "+byok.RedactSensitiveTokens(postErr.Error(), secrets)),
				}
			}
			dec := byok.ClassifyNetworkFailure(postErr, cooldownMs, secrets)
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			break
		}

		ct := resp.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/json; charset=utf-8"
		}
		ce := resp.Header.Get("Content-Encoding")
		retryAfter := resp.Header.Get("Retry-After")
		statusCode := resp.StatusCode
		errBody := readAndDecodeErrorBody(resp.Body, ce)
		_ = resp.Body.Close()
		cancel()

		if localAttempt == 0 && maxLocalAttempts > 1 {
			if overflow := byok.ParseContextOverflowError(statusCode, errBody); overflow != nil {
				tighterCtx := byok.ComputeTighterRetryContextBudget(overflow, currentLocalCtxBudget)
				s.logs.Append("byok", "WARN", fmt.Sprintf(
					"Local AI context overflow (n_ctx=%d, n_prompt=%d); retrying once with tighter budget %d",
					overflow.NCtx, overflow.NPromptTokens, tighterCtx,
				))
				currentLocalCtxBudget = tighterCtx
				byok.ClampLocalMaxTokens(reqObj, cand, actualModelID, currentLocalCtxBudget)
				byok.CompactOpenAIRequestForLocal(reqObj, byok.ResolveMaxLocalTools(cand), currentLocalCtxBudget)
				if reBytes, mErr := json.Marshal(reqObj); mErr == nil {
					outBytes = reBytes
					continue
				}
			}
		}

		redactedBody := byok.RedactSensitiveTokens(errBody, secrets)
		dec := byok.ClassifyHTTPFailure(statusCode, errBody, retryAfter, cooldownMs, time.Now().UnixMilli(), secrets)
		if dec.ShouldFailover && !isManagedLocal {
			return aiAttemptResult{
				outcome:     aiAttemptFailoverRetryable,
				decision:    &dec,
				httpStatus:  statusCode,
				contentType: ct,
				errorBody:   redactedBody,
			}
		}
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  statusCode,
			contentType: ct,
			errorBody:   redactedBody,
		}
	}
	defer cancel()
	defer resp.Body.Close()

	return streamUpstreamResponseToClient(w, resp, isStream)
}

func (s *Server) attemptAnthropicViaOpenAI(
	ctx context.Context,
	cand *byok.ProfileSpec,
	actualModelID string,
	openAIReq map[string]any,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	targetURL, err := byok.ResolveAnthropicMessagesURL(cand.BaseURL)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}
	if _, err := byok.ValidateUpstreamURL(targetURL, s.Port()); err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}

	isStream, _ := openAIReq["stream"].(bool)
	anthReq := convertOpenAIToAnthropicRequest(openAIReq, actualModelID, cand.RawJSON)
	outBytes, err := json.Marshal(anthReq)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, "Failed to serialize Anthropic request JSON"),
		}
	}

	sanitizedCustom := sanitizeProfileCustomHeaders(cand)
	secrets := collectProfileSecrets(cand, sanitizedCustom)

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json; charset=utf-8")
	reqHeaders.Set("User-Agent", "Paragrav-Desktop/1.0")
	reqHeaders.Set("anthropic-version", "2023-06-01")
	if isStream {
		reqHeaders.Set("Accept", "text/event-stream")
	} else {
		reqHeaders.Set("Accept", "application/json")
	}
	if cand.APIKey != "" {
		reqHeaders.Set("x-api-key", cand.APIKey)
		if !byok.IsOfficialAnthropicURL(targetURL) {
			reqHeaders.Set("Authorization", "Bearer "+cand.APIKey)
		}
	}
	if byok.IsOpenCodeHost(targetURL) {
		byok.ApplyOpenCodeCompatHeaders(reqHeaders, cand.APIKey)
	}
	for k, v := range sanitizedCustom {
		reqHeaders.Set(k, v)
	}

	resp, cancel, err := s.doUpstreamPost(ctx, targetURL, reqHeaders, outBytes, isStream)
	if err != nil {
		if ctx.Err() != nil {
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
		dec := byok.ClassifyNetworkFailure(err, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}
	defer cancel()
	defer resp.Body.Close()

	ce := resp.Header.Get("Content-Encoding")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody := readAndDecodeErrorBody(resp.Body, ce)
		redacted := byok.RedactSensitiveTokens(errBody, secrets)
		dec := byok.ClassifyHTTPFailure(resp.StatusCode, errBody, resp.Header.Get("Retry-After"), cooldownMs, time.Now().UnixMilli(), secrets)
		if dec.ShouldFailover {
			return aiAttemptResult{
				outcome:     aiAttemptFailoverRetryable,
				decision:    &dec,
				httpStatus:  resp.StatusCode,
				contentType: "application/json; charset=utf-8",
				errorBody:   redacted,
			}
		}
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  resp.StatusCode,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(resp.StatusCode, fmt.Sprintf("Anthropic endpoint error (%d): %s", resp.StatusCode, truncatePreview(redacted, 200))),
		}
	}

	decoded, decErr := byok.NewDecodedReadCloser(resp.Body, ce, s.maxBodyBytes)
	if decErr != nil {
		dec := byok.ClassifyNetworkFailure(decErr, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}
	defer decoded.Close()

	upstreamIsSSE := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	if isStream && upstreamIsSSE {
		if sErr := streamAnthropicSSEToOpenAI(ctx, w, decoded, actualModelID); sErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			s.logs.Append("byok", "WARN", "Anthropic->OpenAI stream interrupted: "+byok.RedactSensitiveTokens(sErr.Error(), secrets))
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
		return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: http.StatusOK}
	}

	bodyBuf, readErr := io.ReadAll(io.LimitReader(decoded, s.maxBodyBytes+1))
	if readErr != nil || int64(len(bodyBuf)) > s.maxBodyBytes {
		dec := byok.ClassifyNetworkFailure(errors.New("failed reading Anthropic response"), cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}

	if isStream {
		writeAnthropicJSONAsOpenAISSE(w, bodyBuf, actualModelID)
		return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: http.StatusOK}
	}

	var anthResp map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(bodyBuf), &anthResp); err != nil {
		dec := byok.ClassifyNetworkFailure(err, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}
	writeGatewayJSON(w, http.StatusOK, convertAnthropicToOpenAIResponse(anthResp, actualModelID))
	return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: http.StatusOK}
}

func (s *Server) handlePostAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := s.readRequestBodyLimited(w, r)
	if !ok {
		return
	}
	var baseReq map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(bodyBytes), &baseReq); err != nil || baseReq == nil {
		writeAIJSONError(w, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	cfg := s.GetAIConfig()
	if enabled, _ := cfg["enabled"].(bool); !enabled {
		writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
		return
	}
	allSpecs := byok.ExtractSpecs(cfg)
	anthSpecs := make([]byok.ProfileSpec, 0, len(allSpecs))
	for _, sp := range allSpecs {
		if sp.WireProtocol == "anthropic" {
			anthSpecs = append(anthSpecs, sp)
		}
	}

	requestedModel, _ := baseReq["model"].(string)
	requestedModel = strings.TrimSpace(requestedModel)
	cleanRequestedModel, requestedEffort := byok.StripEffortSuffix(requestedModel)
	baseModelID := cleanRequestedModel
	var preferredProfileID, preferredProviderID string

	anthUsable := byok.FilterUsableSpecs(anthSpecs)
	if isOrchestratorModelID(baseModelID) {
		orchModel := resolveOrchestratorModelID(cfg, allSpecs, anthUsable)
		if orchModel == "" {
			writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
			return
		}
		baseModelID = orchModel
	}
	if idx := strings.Index(cleanRequestedModel, "::"); idx >= 0 {
		prefix := cleanRequestedModel[:idx]
		baseModelID = cleanRequestedModel[idx+2:]
		if findSpecByID(allSpecs, prefix) != nil {
			preferredProfileID = prefix
		} else {
			preferredProviderID = prefix
		}
	}

	activeProfileID, _ := cfg["activeProfileId"].(string)
	autoFailover := configBool(cfg, "autoFailover", true)
	cooldownMs := configCooldownMs(cfg)
	nowMs := time.Now().UnixMilli()

	prefProv := preferredProviderID
	if prefProv == "" {
		prefProv = "anthropic"
	}
	chain := byok.BuildCandidateChain(anthSpecs, activeProfileID, preferredProfileID, prefProv, autoFailover, s.health, nowMs)
	if len(chain) == 0 {
		if len(anthUsable) == 0 {
			writeAIJSONError(w, http.StatusBadRequest, "No Anthropic profile configured")
		} else {
			writeAIJSONError(w, http.StatusTooManyRequests, byok.BuildExhaustedPoolErrorMessage(anthUsable, s.health, nowMs, byok.ByokSetupError))
		}
		return
	}

	primary := chain[0]
	configuredActive := findSpecByID(anthSpecs, activeProfileID)
	originProviderID := preferredProviderID
	if originProviderID == "" {
		originProviderID = primary.ProviderID
	}
	isReasoning := (requestedEffort != "" && requestedEffort != "none") || byok.IsReasoningModelID(baseModelID)

	var failureParts []string
	lastReason := ""
	lastStatus := http.StatusBadGateway

	for i := range chain {
		cand := &chain[i]
		attemptReq := baseReq
		if len(chain) > 1 {
			attemptReq = cloneMap(baseReq)
		}
		targetModel := byok.ResolveModelForProfile(cand, baseModelID, originProviderID, isReasoning)
		if targetModel != "" {
			attemptReq["model"] = targetModel
		}
		if requestedEffort != "" {
			supported, hasSupported := byok.FindModelSupportedEfforts(cand, targetModel)
			effectiveEffort := byok.ClampEffortForSupported(requestedEffort, supported, hasSupported)
			if effectiveEffort != "" {
				applyEffortToAnthropicRequest(attemptReq, effectiveEffort, targetModel, cand.RawJSON)
			}
		}

		res := s.attemptNativeAnthropic(r.Context(), cand, attemptReq, cooldownMs, w)
		switch res.outcome {
		case aiAttemptSucceeded:
			s.health.RecordSuccess(cand.ID, time.Now().UnixMilli())
			isAutoSelection := preferredProfileID == "" || preferredProfileID == byok.AutoProfileID
			if i > 0 || (isAutoSelection && cand.ID != activeProfileID) {
				fromSpec := configuredActive
				if i > 0 {
					fromSpec = &primary
				}
				reason := lastReason
				if reason == "" {
					reason = "Previous active profile exhausted/blocked"
				}
				s.promoteActiveProfileOnFailover(fromSpec, cand, reason, targetModel)
			}
			return
		case aiAttemptCommittedError:
			return
		case aiAttemptTerminalError:
			writeRawUpstreamError(w, res.httpStatus, res.contentType, res.errorBody)
			return
		default:
			if res.decision != nil {
				s.health.RecordFailure(cand.ID, *res.decision, time.Now().UnixMilli())
				lastReason = res.decision.ShortReason
			}
			if lastReason == "" {
				lastReason = fmt.Sprintf("HTTP %d", res.httpStatus)
			}
			if res.httpStatus > 0 {
				lastStatus = res.httpStatus
			}
			failureParts = append(failureParts, fmt.Sprintf("%s: %s", cand.Name, lastReason))
		}
	}

	writeAIJSONError(w, lastStatus, fmt.Sprintf("All Anthropic profile(s) failed: %s", strings.Join(failureParts, "; ")))
}

func (s *Server) attemptNativeAnthropic(
	ctx context.Context,
	cand *byok.ProfileSpec,
	reqObj map[string]any,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	targetURL, err := byok.ResolveAnthropicMessagesURL(cand.BaseURL)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}
	if _, err := byok.ValidateUpstreamURL(targetURL, s.Port()); err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}

	isStream, _ := reqObj["stream"].(bool)
	outBytes, err := json.Marshal(reqObj)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, "Failed to serialize request JSON"),
		}
	}

	sanitizedCustom := sanitizeProfileCustomHeaders(cand)
	secrets := collectProfileSecrets(cand, sanitizedCustom)

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json; charset=utf-8")
	reqHeaders.Set("User-Agent", "Paragrav-Desktop/1.0")
	reqHeaders.Set("anthropic-version", "2023-06-01")
	if isStream {
		reqHeaders.Set("Accept", "text/event-stream")
	} else {
		reqHeaders.Set("Accept", "application/json")
	}
	if cand.APIKey != "" {
		reqHeaders.Set("x-api-key", cand.APIKey)
		if !byok.IsOfficialAnthropicURL(targetURL) {
			reqHeaders.Set("Authorization", "Bearer "+cand.APIKey)
		}
	}
	if byok.IsOpenCodeHost(targetURL) {
		byok.ApplyOpenCodeCompatHeaders(reqHeaders, cand.APIKey)
	}
	for k, v := range sanitizedCustom {
		reqHeaders.Set(k, v)
	}

	resp, cancel, err := s.doUpstreamPost(ctx, targetURL, reqHeaders, outBytes, isStream)
	if err != nil {
		if ctx.Err() != nil {
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
		dec := byok.ClassifyNetworkFailure(err, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}
	defer cancel()
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	ce := resp.Header.Get("Content-Encoding")

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody := readAndDecodeErrorBody(resp.Body, ce)
		redacted := byok.RedactSensitiveTokens(errBody, secrets)
		dec := byok.ClassifyHTTPFailure(resp.StatusCode, errBody, resp.Header.Get("Retry-After"), cooldownMs, time.Now().UnixMilli(), secrets)
		if dec.ShouldFailover {
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: resp.StatusCode, contentType: ct, errorBody: redacted}
		}
		return aiAttemptResult{outcome: aiAttemptTerminalError, httpStatus: resp.StatusCode, contentType: ct, errorBody: redacted}
	}

	return streamUpstreamResponseToClient(w, resp, isStream)
}

func (s *Server) handlePostGenAI(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := s.readRequestBodyLimited(w, r)
	if !ok {
		return
	}

	cfg := s.GetAIConfig()
	if enabled, _ := cfg["enabled"].(bool); !enabled {
		writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
		return
	}
	allSpecs := byok.ExtractSpecs(cfg)

	rawURI := r.URL.RequestURI()
	cleanPath := stripGenAIKeyQueryParam(rawURI)
	genAIAction := extractGatewayGenAIActionFromPath(cleanPath)
	isStream := strings.EqualFold(genAIAction, "streamGenerateContent") || strings.Contains(cleanPath, "alt=sse")
	isCountTokens := strings.EqualFold(genAIAction, "countTokens")
	rawModel := extractGatewayGenAIModelFromPath(cleanPath)
	if rawModel == BYOKSetupModelID {
		writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
		return
	}
	cleanRequestedModel, requestedEffort := byok.StripEffortSuffix(rawModel)
	requestedModel := cleanRequestedModel
	var preferredProfileID, preferredProviderID string

	if idx := strings.Index(cleanRequestedModel, "::"); idx >= 0 {
		prefix := cleanRequestedModel[:idx]
		requestedModel = cleanRequestedModel[idx+2:]
		if findSpecByID(allSpecs, prefix) != nil {
			preferredProfileID = prefix
		} else {
			preferredProviderID = prefix
		}
	}

	usable := byok.FilterUsableSpecs(allSpecs)
	if isOrchestratorModelID(requestedModel) {
		orchModel := resolveOrchestratorModelID(cfg, allSpecs, usable)
		if orchModel == "" {
			writeAIJSONError(w, http.StatusBadRequest, byok.ByokSetupError)
			return
		}
		requestedModel = orchModel
	}

	if isCountTokens {
		var parsedReq map[string]any
		if trimmed := bytes.TrimSpace(bodyBytes); len(trimmed) > 0 {
			_ = json.Unmarshal(trimmed, &parsedReq)
		}
		if parsedReq == nil {
			parsedReq = map[string]any{}
		}
		var probeSpec *byok.ProfileSpec
		if preferredProfileID != "" {
			probeSpec = findSpecByID(allSpecs, preferredProfileID)
		}
		if probeSpec == nil {
			activeID, _ := cfg["activeProfileId"].(string)
			if strings.TrimSpace(activeID) != "" {
				probeSpec = findSpecByID(allSpecs, strings.TrimSpace(activeID))
			}
		}
		if probeSpec == nil && len(usable) > 0 {
			probeSpec = &usable[0]
		}
		estimate := 0
		if probeSpec != nil && byok.IsLocalProfile(probeSpec) && byok.ShouldCompactLocalPrompt(probeSpec) {
			configuredCtx := byok.ResolveConfiguredLocalContextTokens(probeSpec, requestedModel)
			localCtx := byok.QueryLiveLocalContextTokens(r.Context(), s.upstreamClient, probeSpec.BaseURL, configuredCtx)
			estimate = byok.EstimateCompactedLocalGeminiTokens(parsedReq, localCtx)
		} else {
			estimate = byok.EstimateApproxPromptTokens(parsedReq)
		}
		if estimate < 0 {
			estimate = 0
		}
		writeGatewayJSON(w, http.StatusOK, map[string]any{"totalTokens": estimate})
		return
	}

	activeProfileID, _ := cfg["activeProfileId"].(string)
	autoFailover := configBool(cfg, "autoFailover", true)
	cooldownMs := configCooldownMs(cfg)
	nowMs := time.Now().UnixMilli()

	explicitLocalHF := preferredProfileID == LocalHFProfileID
	var chain []byok.ProfileSpec
	if explicitLocalHF {
		if localSpec := findSpecByID(allSpecs, LocalHFProfileID); localSpec != nil && localSpec.Enabled {
			chain = []byok.ProfileSpec{*localSpec}
		}
	} else {
		chain = byok.BuildCandidateChain(allSpecs, activeProfileID, preferredProfileID, preferredProviderID, autoFailover, s.health, nowMs)
	}
	if len(chain) == 0 {
		if len(usable) == 0 {
			writeAIJSONError(w, http.StatusBadRequest, "No BYOK profile configured")
		} else {
			writeAIJSONError(w, http.StatusTooManyRequests, byok.BuildExhaustedPoolErrorMessage(usable, s.health, nowMs, byok.ByokSetupError))
		}
		return
	}

	primary := chain[0]
	originProviderID := preferredProviderID
	if originProviderID == "" {
		originProviderID = primary.ProviderID
	}
	configuredActive := findSpecByID(allSpecs, activeProfileID)
	isReasoning := (requestedEffort != "" && requestedEffort != "none") || byok.IsReasoningModelID(requestedModel)

	var innerGeminiReq map[string]any
	if trimmed := bytes.TrimSpace(bodyBytes); len(trimmed) > 0 {
		_ = json.Unmarshal(trimmed, &innerGeminiReq)
	}
	if innerGeminiReq == nil {
		innerGeminiReq = map[string]any{}
	}

	isTitleReq := false
	if rewrittenTitleReq, ok := byok.RewriteConversationTitleRequest(innerGeminiReq); ok {
		innerGeminiReq = rewrittenTitleReq
		isTitleReq = true
		tw := byok.NewTitleSanitizingResponseWriter(w, isStream, byok.MaxConversationTitleRunes)
		defer tw.Finish()
		w = tw
	}

	var failureParts []string
	lastReason := ""
	lastStatus := http.StatusBadGateway

	for i := range chain {
		cand := &chain[i]
		targetModel := requestedModel
		candPath := cleanPath
		if requestedModel != "" {
			targetModel = byok.ResolveModelForProfile(cand, requestedModel, originProviderID, isReasoning)
			candPath = rewriteGatewayGenAIModelInPath(cleanPath, targetModel)
		}
		effectiveEffort := requestedEffort
		if requestedEffort != "" {
			supported, hasSupported := byok.FindModelSupportedEfforts(cand, targetModel)
			effectiveEffort = byok.ClampEffortForSupported(requestedEffort, supported, hasSupported)
		}

		var res aiAttemptResult
		if cand.WireProtocol == "genai" {
			attemptBody := bodyBytes
			if isTitleReq || effectiveEffort != "" {
				reqForAttempt := innerGeminiReq
				if effectiveEffort != "" {
					reqForAttempt = byok.ApplyGenAIThinkingEffortForModel(innerGeminiReq, effectiveEffort, targetModel)
				}
				if b, mErr := json.Marshal(reqForAttempt); mErr == nil {
					attemptBody = b
				}
			}
			res = s.attemptNativeGenAI(r.Context(), cand, candPath, attemptBody, cooldownMs, w)
		} else {
			res = s.attemptTranslatedGenAI(r.Context(), cand, targetModel, effectiveEffort, innerGeminiReq, isStream, cooldownMs, w)
		}

		switch res.outcome {
		case aiAttemptSucceeded:
			s.health.RecordSuccess(cand.ID, time.Now().UnixMilli())
			isAutoSelection := preferredProfileID == "" || preferredProfileID == byok.AutoProfileID
			if !explicitLocalHF && (i > 0 || (isAutoSelection && cand.ID != activeProfileID)) {
				fromSpec := configuredActive
				if i > 0 {
					fromSpec = &primary
				}
				reason := lastReason
				if reason == "" {
					reason = "Previous active profile exhausted/blocked"
				}
				s.promoteActiveProfileOnFailover(fromSpec, cand, reason, targetModel)
			}
			return
		case aiAttemptCommittedError:
			return
		case aiAttemptTerminalError:
			writeRawUpstreamError(w, res.httpStatus, res.contentType, res.errorBody)
			return
		default:
			if res.decision != nil {
				s.health.RecordFailure(cand.ID, *res.decision, time.Now().UnixMilli())
				lastReason = res.decision.ShortReason
			}
			if lastReason == "" {
				lastReason = fmt.Sprintf("HTTP %d", res.httpStatus)
			}
			if res.httpStatus > 0 {
				lastStatus = res.httpStatus
			}
			failureParts = append(failureParts, fmt.Sprintf("%s: %s", cand.Name, lastReason))
			s.logs.Append("byok", "WARN", fmt.Sprintf("BYOK profile %q failed (%s), trying next...", cand.Name, lastReason))
		}
	}

	writeAIJSONError(w, lastStatus, fmt.Sprintf("All %d BYOK profile(s) failed: %s", len(chain), strings.Join(failureParts, "; ")))
}

func unwrapCloudCodeEnvelope(obj map[string]any) map[string]any {
	if obj == nil {
		return map[string]any{}
	}
	if inner, ok := obj["response"].(map[string]any); ok && inner != nil {
		return inner
	}
	return obj
}

func (s *Server) attemptTranslatedGenAI(
	ctx context.Context,
	cand *byok.ProfileSpec,
	actualModelID string,
	effectiveEffort string,
	innerGeminiReq map[string]any,
	isStream bool,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	isManagedLocal := byok.IsManagedLocalProfile(cand) || s.isManagedLocalAIURL(cand.BaseURL)
	isLocal := isManagedLocal || byok.IsLocalProfile(cand)
	compactLocal := byok.ShouldCompactLocalPrompt(cand)
	if isManagedLocal && cand != nil && cand.RawJSON != nil {
		if _, explicit := cand.RawJSON["compactLocalPrompt"]; !explicit {
			compactLocal = true
		}
	}
	supportsImages := byok.ResolveModelSupportsImages(cand, actualModelID)

	if isManagedLocal {
		if err := s.ensureLocalAIForModel(ctx, actualModelID); err != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusServiceUnavailable,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusServiceUnavailable, "Local AI server failed to start: "+byok.RedactSecrets(err.Error(), cand.APIKey)),
			}
		}
	}

	var targetURL string
	var outPayload map[string]any
	var buildErr error
	currentLocalCtxBudget := 0

	switch cand.WireProtocol {
	case "anthropic":
		targetURL, buildErr = byok.ResolveAnthropicMessagesURL(cand.BaseURL)
		if buildErr == nil {
			outPayload, buildErr = byok.GeminiToAnthropicRequest(innerGeminiReq, actualModelID, cand.RawJSON, isStream, effectiveEffort)
		}
	case "openai_responses":
		targetURL, buildErr = byok.ResolveOpenAIResponsesURL(cand.BaseURL)
		if buildErr == nil {
			outPayload, buildErr = byok.GeminiToOpenAIResponsesRequest(innerGeminiReq, actualModelID, effectiveEffort, "")
		}
	case "commandcode":
		targetURL, buildErr = byok.ResolveCommandCodeGenerateURL(cand.BaseURL)
		if buildErr == nil {
			outPayload = byok.GeminiToCommandCodeRequest(innerGeminiReq, actualModelID, effectiveEffort)
		}
	default:
		targetURL, buildErr = byok.ResolveOpenAIChatURL(cand.BaseURL, cand.ProviderID, cand.WireProtocol)
		if buildErr == nil {
			outPayload, buildErr = byok.GeminiToOpenAIRequestWithProfile(innerGeminiReq, actualModelID, cand.RawJSON, isStream, effectiveEffort, cand.ProviderID)
		}
		if buildErr == nil {
			byok.SanitizeOpenAIMessages(outPayload)
			if !supportsImages {
				byok.StripUnsupportedMediaForTextOnlyModel(outPayload)
			}
			if isLocal {
				configuredCtx := byok.ResolveConfiguredLocalContextTokens(cand, actualModelID)
				currentLocalCtxBudget = byok.QueryLiveLocalContextTokens(ctx, s.upstreamClient, cand.BaseURL, configuredCtx)
				byok.ClampLocalMaxTokens(outPayload, cand, actualModelID, currentLocalCtxBudget)
				if compactLocal {
					byok.CompactOpenAIRequestForLocal(outPayload, byok.ResolveMaxLocalTools(cand), currentLocalCtxBudget)
				}
			}
		}
	}

	if buildErr == nil {
		_, buildErr = byok.ValidateUpstreamURL(targetURL, s.Port())
	}
	if buildErr != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(buildErr.Error(), cand.APIKey)),
		}
	}

	outBytes, err := json.Marshal(outPayload)
	if err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, "Failed to serialize request JSON"),
		}
	}

	sanitizedCustom := sanitizeProfileCustomHeaders(cand)
	secrets := collectProfileSecrets(cand, sanitizedCustom)
	effectiveAPIKey := cand.APIKey
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "xai") {
		freshKey, refreshErr := byok.EnsureFreshXaiAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string) error {
			return s.persistXaiTokens(profileID, accessToken, refreshToken, expiresAt)
		})
		if refreshErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusUnauthorized, "xAI OAuth token refresh failed: "+byok.RedactSecrets(refreshErr.Error(), secrets...)),
			}
		}
		effectiveAPIKey = freshKey
		if effectiveAPIKey != cand.APIKey && effectiveAPIKey != "" {
			secrets = append(secrets, effectiveAPIKey)
		}
	}
	if strings.EqualFold(strings.TrimSpace(cand.ProviderID), "chatgpt") {
		freshKey, refreshErr := byok.EnsureFreshChatGptAccessToken(ctx, cand, func(profileID, accessToken, refreshToken, expiresAt string, earliestRefreshAt int64) error {
			return s.persistChatGptTokens(profileID, accessToken, refreshToken, expiresAt, earliestRefreshAt)
		})
		if refreshErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			return aiAttemptResult{
				outcome:     aiAttemptTerminalError,
				httpStatus:  http.StatusUnauthorized,
				contentType: "application/json; charset=utf-8",
				errorBody:   marshalAIErrorJSON(http.StatusUnauthorized, "ChatGPT OAuth token refresh failed: "+byok.RedactSecrets(refreshErr.Error(), secrets...)),
			}
		}
		effectiveAPIKey = freshKey
		if effectiveAPIKey != cand.APIKey && effectiveAPIKey != "" {
			secrets = append(secrets, effectiveAPIKey)
		}
	}

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json; charset=utf-8")
	reqHeaders.Set("User-Agent", "Paragrav-Desktop/1.0")
	if isStream {
		reqHeaders.Set("Accept", "text/event-stream")
	} else {
		reqHeaders.Set("Accept", "application/json")
	}

	switch cand.WireProtocol {
	case "anthropic":
		reqHeaders.Set("anthropic-version", "2023-06-01")
		if effectiveAPIKey != "" {
			reqHeaders.Set("x-api-key", effectiveAPIKey)
			if !byok.IsOfficialAnthropicURL(targetURL) {
				reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
			}
		}
	case "openai_responses":
		reqHeaders.Set("Accept", "text/event-stream")
		if effectiveAPIKey != "" {
			reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
		}
	case "commandcode":
		if effectiveAPIKey != "" {
			reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
		}
		reqHeaders.Set("User-Agent", "cli")
		reqHeaders.Set("x-command-code-version", byok.CommandCodeCLIVersion)
		reqHeaders.Set("x-cli-environment", "production")
		reqHeaders.Set("x-cli-surface", "desktop")
		reqHeaders.Set("x-cli-surface-version", byok.CommandCodeSurfaceVersion)
	default:
		if effectiveAPIKey != "" {
			switch cand.ProviderID {
			case "anthropic", "custom_anthropic":
				reqHeaders.Set("x-api-key", effectiveAPIKey)
				reqHeaders.Set("anthropic-version", "2023-06-01")
				reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
			case "openrouter":
				reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
				reqHeaders.Set("HTTP-Referer", "https://paragrav.app")
				reqHeaders.Set("X-Title", "Paragrav Desktop")
			default:
				reqHeaders.Set("Authorization", "Bearer "+effectiveAPIKey)
			}
		}
	}
	if byok.IsOpenCodeHost(targetURL) {
		byok.ApplyOpenCodeCompatHeaders(reqHeaders, effectiveAPIKey)
	}
	for k, v := range sanitizedCustom {
		reqHeaders.Set(k, v)
	}

	maxLocalAttempts := 1
	if isLocal && cand.WireProtocol != "anthropic" && cand.WireProtocol != "commandcode" {
		maxLocalAttempts = 2
	}

	var resp *http.Response
	var cancel context.CancelFunc
	for localAttempt := 0; localAttempt < maxLocalAttempts; localAttempt++ {
		var postErr error
		resp, cancel, postErr = s.doUpstreamPost(ctx, targetURL, reqHeaders, outBytes, isStream)
		if postErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			if isManagedLocal {
				return aiAttemptResult{
					outcome:     aiAttemptTerminalError,
					httpStatus:  http.StatusServiceUnavailable,
					contentType: "application/json; charset=utf-8",
					errorBody:   marshalAIErrorJSON(http.StatusServiceUnavailable, "Local AI server unreachable: "+byok.RedactSensitiveTokens(postErr.Error(), secrets)),
				}
			}
			dec := byok.ClassifyNetworkFailure(postErr, cooldownMs, secrets)
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			break
		}

		ct := resp.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/json; charset=utf-8"
		}
		ce := resp.Header.Get("Content-Encoding")
		retryAfter := resp.Header.Get("Retry-After")
		statusCode := resp.StatusCode
		errBody := readAndDecodeErrorBody(resp.Body, ce)
		_ = resp.Body.Close()
		cancel()

		if localAttempt == 0 && maxLocalAttempts > 1 {
			if overflow := byok.ParseContextOverflowError(statusCode, errBody); overflow != nil {
				tighterCtx := byok.ComputeTighterRetryContextBudget(overflow, currentLocalCtxBudget)
				s.logs.Append("byok", "WARN", fmt.Sprintf(
					"Local AI context overflow (n_ctx=%d, n_prompt=%d); retrying once with tighter budget %d",
					overflow.NCtx, overflow.NPromptTokens, tighterCtx,
				))
				currentLocalCtxBudget = tighterCtx
				byok.ClampLocalMaxTokens(outPayload, cand, actualModelID, currentLocalCtxBudget)
				byok.CompactOpenAIRequestForLocal(outPayload, byok.ResolveMaxLocalTools(cand), currentLocalCtxBudget)
				if reBytes, mErr := json.Marshal(outPayload); mErr == nil {
					outBytes = reBytes
					continue
				}
			}
		}

		redactedBody := byok.RedactSensitiveTokens(errBody, secrets)
		dec := byok.ClassifyHTTPFailure(statusCode, errBody, retryAfter, cooldownMs, time.Now().UnixMilli(), secrets)
		if dec.ShouldFailover && !isManagedLocal {
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: statusCode, contentType: ct, errorBody: redactedBody}
		}
		return aiAttemptResult{outcome: aiAttemptTerminalError, httpStatus: statusCode, contentType: ct, errorBody: redactedBody}
	}
	defer cancel()
	defer resp.Body.Close()

	approxPromptTokens := byok.EstimateApproxPromptTokens(innerGeminiReq)
	if isLocal && compactLocal && cand.WireProtocol != "anthropic" && cand.WireProtocol != "commandcode" {
		if est := byok.EstimateApproxPromptTokens(outPayload); est > 0 {
			approxPromptTokens = est
		}
	}
	streamOpts := byok.StreamOptions{
		ApproxPromptTokens: approxPromptTokens,
		MaxLineBytes:       byok.MaxSSELineBytes,
	}

	if isStream {
		hdr := w.Header()
		hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
		hdr.Set("Cache-Control", "no-cache")
		hdr.Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		flusher, hasFlusher := w.(http.Flusher)
		if hasFlusher {
			flusher.Flush()
		}
		var frameBuf bytes.Buffer
		emit := func(wrapper map[string]any) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			unwrapped := unwrapCloudCodeEnvelope(wrapper)
			lineBytes, mErr := json.Marshal(unwrapped)
			if mErr != nil {
				return mErr
			}
			frameBuf.Reset()
			frameBuf.Grow(len(lineBytes) + 8)
			frameBuf.WriteString("data: ")
			frameBuf.Write(lineBytes)
			frameBuf.WriteString("\n\n")
			if _, wErr := w.Write(frameBuf.Bytes()); wErr != nil {
				return wErr
			}
			if hasFlusher {
				flusher.Flush()
			}
			return nil
		}

		streamBody := io.Reader(resp.Body)
		if ce := resp.Header.Get("Content-Encoding"); ce != "" {
			if dec, decErr := byok.NewDecodedReadCloser(resp.Body, ce, int64(byok.MaxRequestBodyBytes)); decErr == nil {
				defer dec.Close()
				streamBody = dec
			}
		}
		var streamErr error
		switch cand.WireProtocol {
		case "anthropic":
			streamErr = byok.StreamAnthropicSSEToCloudCode(streamBody, emit, streamOpts)
		case "openai_responses":
			streamErr = byok.StreamOpenAIResponsesToGemini(streamBody, emit, streamOpts)
		case "commandcode":
			streamErr = byok.StreamCommandCodeNDJSONToCloudCode(streamBody, emit, streamOpts)
		default:
			streamErr = byok.StreamOpenAISSEToCloudCode(streamBody, emit, streamOpts)
		}
		if streamErr != nil {
			if ctx.Err() != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			dec := byok.ClassifyNetworkFailure(streamErr, cooldownMs, secrets)
			return aiAttemptResult{outcome: aiAttemptCommittedError, decision: &dec, httpStatus: http.StatusBadGateway}
		}
		return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: http.StatusOK}
	}

	nonStreamReader := io.Reader(resp.Body)
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		decoded, decErr := byok.NewDecodedReadCloser(resp.Body, ce, int64(byok.MaxRequestBodyBytes))
		if decErr != nil {
			dec := byok.ClassifyNetworkFailure(decErr, cooldownMs, secrets)
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
		}
		defer decoded.Close()
		nonStreamReader = decoded
	}
	bodyBuf, readErr := io.ReadAll(io.LimitReader(nonStreamReader, int64(byok.MaxRequestBodyBytes)+1))
	if readErr != nil {
		if ctx.Err() != nil {
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
		dec := byok.ClassifyNetworkFailure(readErr, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}

	var unwrappedResp map[string]any
	switch cand.WireProtocol {
	case "anthropic":
		var parsed map[string]any
		if trimmed := bytes.TrimSpace(bodyBuf); len(trimmed) > 0 {
			if uErr := json.Unmarshal(trimmed, &parsed); uErr != nil {
				dec := byok.ClassifyNetworkFailure(uErr, cooldownMs, secrets)
				return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
			}
		}
		if parsed == nil {
			parsed = map[string]any{}
		}
		unwrappedResp = unwrapCloudCodeEnvelope(byok.ConvertAnthropicJSONToCloudCode(parsed, approxPromptTokens))
	case "openai_responses":
		ccObj, convErr := byok.CollectOpenAIResponsesToGemini(bytes.NewReader(bodyBuf), streamOpts)
		if convErr != nil {
			dec := byok.ClassifyNetworkFailure(convErr, cooldownMs, secrets)
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
		}
		unwrappedResp = unwrapCloudCodeEnvelope(ccObj)
	default:
		var parsed map[string]any
		if trimmed := bytes.TrimSpace(bodyBuf); len(trimmed) > 0 {
			if uErr := json.Unmarshal(trimmed, &parsed); uErr != nil {
				dec := byok.ClassifyNetworkFailure(uErr, cooldownMs, secrets)
				return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
			}
		}
		if parsed == nil {
			parsed = map[string]any{}
		}
		unwrappedResp = unwrapCloudCodeEnvelope(byok.ConvertOpenAIJSONToCloudCode(parsed, approxPromptTokens))
	}

	writeGatewayJSON(w, http.StatusOK, unwrappedResp)
	return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: http.StatusOK}
}

func (s *Server) attemptNativeGenAI(
	ctx context.Context,
	cand *byok.ProfileSpec,
	cleanPath string,
	bodyBytes []byte,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	baseURL := byok.TrimTrailingSlashes(cand.BaseURL)
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}
	if strings.HasSuffix(baseURL, "/v1beta") && strings.HasPrefix(cleanPath, "/v1beta") {
		baseURL = strings.TrimSuffix(baseURL, "/v1beta")
	}
	if !strings.HasPrefix(cleanPath, "/") {
		cleanPath = "/" + cleanPath
	}
	targetURL := baseURL + cleanPath
	if _, err := byok.ValidateUpstreamURL(targetURL, s.Port()); err != nil {
		return aiAttemptResult{
			outcome:     aiAttemptTerminalError,
			httpStatus:  http.StatusBadRequest,
			contentType: "application/json; charset=utf-8",
			errorBody:   marshalAIErrorJSON(http.StatusBadRequest, byok.RedactSecrets(err.Error(), cand.APIKey)),
		}
	}

	isStream := strings.Contains(cleanPath, "streamGenerateContent") || strings.Contains(cleanPath, "alt=sse")
	sanitizedCustom := sanitizeProfileCustomHeaders(cand)
	secrets := collectProfileSecrets(cand, sanitizedCustom)

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json; charset=utf-8")
	reqHeaders.Set("User-Agent", "Paragrav-Desktop/1.0")
	if isStream {
		reqHeaders.Set("Accept", "text/event-stream")
	} else {
		reqHeaders.Set("Accept", "application/json")
	}
	if cand.APIKey != "" {
		reqHeaders.Set("x-goog-api-key", cand.APIKey)
	}
	if byok.IsOpenCodeHost(targetURL) {
		byok.ApplyOpenCodeCompatHeaders(reqHeaders, cand.APIKey)
	}
	for k, v := range sanitizedCustom {
		reqHeaders.Set(k, v)
	}

	resp, cancel, err := s.doUpstreamPost(ctx, targetURL, reqHeaders, bodyBytes, isStream)
	if err != nil {
		if ctx.Err() != nil {
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
		dec := byok.ClassifyNetworkFailure(err, cooldownMs, secrets)
		return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: http.StatusBadGateway}
	}
	defer cancel()
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	ce := resp.Header.Get("Content-Encoding")

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody := readAndDecodeErrorBody(resp.Body, ce)
		redacted := byok.RedactSensitiveTokens(errBody, secrets)
		dec := byok.ClassifyHTTPFailure(resp.StatusCode, errBody, resp.Header.Get("Retry-After"), cooldownMs, time.Now().UnixMilli(), secrets)
		if dec.ShouldFailover {
			return aiAttemptResult{outcome: aiAttemptFailoverRetryable, decision: &dec, httpStatus: resp.StatusCode, contentType: ct, errorBody: redacted}
		}
		return aiAttemptResult{outcome: aiAttemptTerminalError, httpStatus: resp.StatusCode, contentType: ct, errorBody: redacted}
	}

	return streamUpstreamResponseToClient(w, resp, isStream)
}

func (s *Server) doUpstreamPost(
	ctx context.Context,
	targetURL string,
	headers http.Header,
	body []byte,
	isStream bool,
) (*http.Response, context.CancelFunc, error) {
	reqCtx := ctx
	var cancel context.CancelFunc = func() {}
	if !isStream {
		reqCtx, cancel = context.WithTimeout(ctx, aiNonStreamTimeout)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	for k, vals := range headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		req.Header[k] = copied
	}
	req.ContentLength = int64(len(body))
	resp, err := s.upstreamClient.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return resp, cancel, nil
}

func streamUpstreamResponseToClient(w http.ResponseWriter, resp *http.Response, isStream bool) aiAttemptResult {
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		if isStream {
			ct = "text/event-stream; charset=utf-8"
		} else {
			ct = "application/json; charset=utf-8"
		}
	}
	ce := resp.Header.Get("Content-Encoding")

	hdr := w.Header()
	hdr.Set("Content-Type", ct)
	hdr.Set("Cache-Control", "no-cache")
	if ce != "" {
		hdr.Set("Content-Encoding", ce)
	}
	w.WriteHeader(resp.StatusCode)

	flusher, hasFlusher := w.(http.Flusher)
	if isStream && hasFlusher {
		flusher.Flush()
	}

	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				return aiAttemptResult{outcome: aiAttemptCommittedError}
			}
			if (isStream || strings.Contains(strings.ToLower(ct), "text/event-stream")) && hasFlusher {
				flusher.Flush()
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return aiAttemptResult{outcome: aiAttemptSucceeded, httpStatus: resp.StatusCode}
			}
			return aiAttemptResult{outcome: aiAttemptCommittedError}
		}
	}
}

func readAndDecodeErrorBody(r io.Reader, ce string) string {
	raw, err := io.ReadAll(io.LimitReader(r, byok.MaxErrorBodyBytes))
	if err != nil || len(raw) == 0 {
		return ""
	}
	if decoded, dErr := byok.DecodeEncodedBuffer(raw, ce, byok.MaxErrorBodyBytes); dErr == nil {
		return string(decoded)
	}
	return string(raw)
}

func sanitizeProfileCustomHeaders(cand *byok.ProfileSpec) map[string]string {
	if cand == nil || cand.RawJSON == nil {
		return nil
	}
	rawCustom, _ := cand.RawJSON["customHeaders"].(map[string]any)
	return byok.SanitizeCustomHeaders(rawCustom)
}

func collectProfileSecrets(cand *byok.ProfileSpec, custom map[string]string) []string {
	var secrets []string
	if cand != nil && strings.TrimSpace(cand.APIKey) != "" {
		secrets = append(secrets, strings.TrimSpace(cand.APIKey))
	}
	if cand != nil && cand.RawJSON != nil {
		for _, k := range []string{"xaiRefreshToken", "xaiOAuthClientSecret", "xaiManagementKey"} {
			if s := strings.TrimSpace(asStringValue(cand.RawJSON[k])); s != "" {
				secrets = append(secrets, s)
			}
		}
	}
	for k, v := range custom {
		kl := strings.ToLower(k)
		if strings.Contains(kl, "auth") || strings.Contains(kl, "key") || strings.Contains(kl, "token") || strings.Contains(kl, "secret") {
			if tv := strings.TrimSpace(v); tv != "" {
				secrets = append(secrets, tv)
			}
		}
	}
	return secrets
}

func writeAIJSONError(w http.ResponseWriter, status int, message string) {
	if message == "" {
		message = "Gateway proxy error"
	}
	writeGatewayJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "gateway_error",
			"code":    status,
		},
	})
}

func marshalAIErrorJSON(status int, message string) string {
	b, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "gateway_error",
			"code":    status,
		},
	})
	if err != nil {
		return `{"error":{"message":"gateway error","type":"gateway_error"}}`
	}
	return string(b)
}

func writeRawUpstreamError(w http.ResponseWriter, status int, contentType, body string) {
	if status <= 0 {
		status = http.StatusBadGateway
	}
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	data := []byte(body)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// ---------------------------------------------------------------------------
// Helpers (Config, Model IDs, GenAI Path Parsing)
// ---------------------------------------------------------------------------

func isMultiProviderConfig(cfg map[string]any) bool {
	if cfg == nil {
		return false
	}
	if b, ok := cfg["multiProviderMode"].(bool); ok && b {
		return true
	}
	ap, _ := cfg["activeProvider"].(string)
	return ap == "multi"
}

func configBool(cfg map[string]any, key string, def bool) bool {
	if cfg == nil {
		return def
	}
	if b, ok := cfg[key].(bool); ok {
		return b
	}
	return def
}

func configCooldownMs(cfg map[string]any) int64 {
	cd := byok.DefaultCooldownSeconds
	if cfg != nil {
		if n := jsonInt(cfg["failoverCooldownSeconds"]); n > 0 {
			cd = n
		}
	}
	if cd < 30 {
		cd = 30
	}
	return int64(cd) * 1000
}

func isOrchestratorModelID(modelID string) bool {
	low := strings.ToLower(strings.TrimSpace(modelID))
	return low == byok.ByokOrchestratorModelID ||
		low == "gemini-pro-orchestrator" ||
		low == "gemini-pro-coordinator" ||
		strings.HasPrefix(low, "gemini-pro-orchestrator-")
}

func resolveOrchestratorModelID(cfg map[string]any, allSpecs, usable []byok.ProfileSpec) string {
	activeID, _ := cfg["activeProfileId"].(string)
	active := byok.ResolveActiveSpec(usable, allSpecs, activeID)
	if active != nil && len(active.EnabledModelIDs) > 0 {
		return active.EnabledModelIDs[0]
	}
	for _, sp := range usable {
		if len(sp.EnabledModelIDs) > 0 {
			return sp.EnabledModelIDs[0]
		}
	}
	return ""
}

func findSpecByID(specs []byok.ProfileSpec, id string) *byok.ProfileSpec {
	if id == "" {
		return nil
	}
	for i := range specs {
		if specs[i].ID == id {
			return &specs[i]
		}
	}
	return nil
}

func stripGenAIKeyQueryParam(rawPath string) string {
	qIdx := strings.IndexByte(rawPath, '?')
	if qIdx < 0 {
		return rawPath
	}
	pathPart := rawPath[:qIdx]
	queryPart := rawPath[qIdx+1:]
	vals, err := url.ParseQuery(queryPart)
	if err != nil {
		return rawPath
	}
	vals.Del("key")
	encoded := vals.Encode()
	if encoded == "" {
		return pathPart
	}
	return pathPart + "?" + encoded
}

func findGenAIActionColon(segment string) int {
	if segment == "" {
		return -1
	}
	lastColon := strings.LastIndexByte(segment, ':')
	if lastColon <= 0 {
		return -1
	}
	if segment[lastColon-1] == ':' {
		return -1
	}
	return lastColon
}

func extractGatewayGenAIModelFromPath(cleanPath string) string {
	idx := strings.Index(cleanPath, "/models/")
	if idx < 0 {
		return ""
	}
	rest := cleanPath[idx+len("/models/"):]
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx]
	}
	if actionColon := findGenAIActionColon(rest); actionColon >= 0 {
		rest = rest[:actionColon]
	} else if sIdx := strings.IndexByte(rest, '/'); sIdx >= 0 {
		rest = rest[:sIdx]
	}
	trimmed := strings.TrimSpace(rest)
	if strings.ContainsRune(trimmed, '%') {
		if unescaped, err := url.PathUnescape(trimmed); err == nil {
			return unescaped
		}
	}
	return trimmed
}

func extractGatewayGenAIActionFromPath(cleanPath string) string {
	idx := strings.Index(cleanPath, "/models/")
	if idx < 0 {
		return ""
	}
	rest := cleanPath[idx+len("/models/"):]
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx]
	}
	actionColon := findGenAIActionColon(rest)
	if actionColon < 0 {
		return ""
	}
	action := strings.TrimSpace(rest[actionColon+1:])
	if strings.ContainsRune(action, '%') {
		if unescaped, err := url.PathUnescape(action); err == nil {
			return unescaped
		}
	}
	return action
}

func applyEffortToOpenAIRequest(req map[string]any, effectiveEffort, providerID, wireProtocol string) {
	eff := byok.NormalizeEffortValue(effectiveEffort)
	if eff == "" || req == nil {
		return
	}
	modelID, _ := req["model"].(string)
	lowModel := strings.ToLower(strings.TrimSpace(modelID))
	if eff == "none" && (strings.HasPrefix(lowModel, "o1") || strings.HasPrefix(lowModel, "o3") || strings.HasPrefix(lowModel, "o4") || (strings.HasPrefix(lowModel, "gpt-5") && !strings.Contains(lowModel, "gpt-5.1") && !strings.Contains(lowModel, "gpt-5.2")) || strings.Contains(lowModel, "deepseek-reasoner")) {
		delete(req, "reasoning_effort")
		delete(req, "reasoning")
		return
	}
	if strings.HasPrefix(lowModel, "o1") || strings.HasPrefix(lowModel, "o3") || strings.HasPrefix(lowModel, "o4") {
		if eff == "minimal" {
			eff = "low"
		} else if eff == "xhigh" || eff == "max" {
			eff = "high"
		}
	}
	// Official DeepSeek chat/reasoner endpoints reject reasoning_effort; keep it for OpenRouter and custom/proxy routes.
	if strings.EqualFold(strings.TrimSpace(providerID), "deepseek") &&
		(strings.Contains(lowModel, "deepseek-reasoner") || strings.Contains(lowModel, "deepseek-r1") || strings.Contains(lowModel, "deepseek-chat")) {
		return
	}
	if strings.EqualFold(strings.TrimSpace(providerID), "openrouter") &&
		wireProtocol != "anthropic" && wireProtocol != "commandcode" {
		delete(req, "reasoning_effort")
		req["reasoning"] = map[string]any{"effort": eff}
	} else {
		delete(req, "reasoning")
		req["reasoning_effort"] = eff
	}
}

func injectOpenRouterClaudeCaching(req map[string]any, modelID, providerID string, profileJSON map[string]any) {
	if req == nil || !strings.EqualFold(strings.TrimSpace(providerID), "openrouter") {
		return
	}
	if profileJSON != nil {
		if v, ok := profileJSON["disablePromptCaching"].(bool); ok && v {
			return
		}
	}
	low := strings.ToLower(strings.TrimSpace(modelID))
	if !strings.Contains(low, "anthropic/") && !strings.HasPrefix(low, "claude-") {
		return
	}
	cc := map[string]any{"type": "ephemeral"}
	markContent := func(content any) (any, bool) {
		switch c := content.(type) {
		case string:
			if c == "" {
				return content, false
			}
			return []any{map[string]any{"type": "text", "text": c, "cache_control": cc}}, true
		case []any:
			for i := len(c) - 1; i >= 0; i-- {
				if blk, ok := c[i].(map[string]any); ok {
					if typ, _ := blk["type"].(string); typ == "text" {
						blk["cache_control"] = cc
						return c, true
					}
				}
			}
		}
		return content, false
	}
	if msgs, ok := req["messages"].([]any); ok {
		for i := range msgs {
			if m, ok := msgs[i].(map[string]any); ok {
				if role, _ := m["role"].(string); role == "system" {
					if updated, okMark := markContent(m["content"]); okMark {
						m["content"] = updated
					}
					break
				}
			}
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			if m, ok := msgs[i].(map[string]any); ok {
				if role, _ := m["role"].(string); role == "system" {
					continue
				}
				if updated, okMark := markContent(m["content"]); okMark {
					m["content"] = updated
					break
				}
			}
		}
	}
	if tools, ok := req["tools"].([]any); ok && len(tools) > 0 {
		if lastTool, ok := tools[len(tools)-1].(map[string]any); ok {
			lastTool["cache_control"] = cc
		}
	}
}

func (s *Server) attemptCommandCodeViaOpenAI(
	ctx context.Context,
	cand *byok.ProfileSpec,
	actualModelID string,
	oaiReq map[string]any,
	cooldownMs int64,
	w http.ResponseWriter,
) aiAttemptResult {
	geminiReq := openAIToGeminiApprox(oaiReq)
	effort := byok.NormalizeEffortValue(safeStr(oaiReq["reasoning_effort"]))
	if effort == "" {
		if rObj, ok := oaiReq["reasoning"].(map[string]any); ok {
			effort = byok.NormalizeEffortValue(safeStr(rObj["effort"]))
		}
	}
	isStream, _ := oaiReq["stream"].(bool)
	return s.attemptTranslatedGenAI(ctx, cand, actualModelID, effort, geminiReq, isStream, cooldownMs, w)
}

func openAIToGeminiApprox(oaiReq map[string]any) map[string]any {
	out := map[string]any{}
	var sysParts []any
	var contents []any
	if msgs, ok := oaiReq["messages"].([]any); ok {
		for _, raw := range msgs {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			role, _ := m["role"].(string)
			text, _ := m["content"].(string)
			if role == "system" || role == "developer" {
				if text != "" {
					sysParts = append(sysParts, map[string]any{"text": text})
				}
				continue
			}
			gemRole := "user"
			if role == "assistant" {
				gemRole = "model"
			}
			var parts []any
			if text != "" {
				parts = append(parts, map[string]any{"text": text})
			}
			if role == "assistant" {
				if tcs, ok := m["tool_calls"].([]any); ok {
					for _, rtc := range tcs {
						if tc, ok := rtc.(map[string]any); ok {
							if fn, ok := tc["function"].(map[string]any); ok {
								args, _ := fn["arguments"].(string)
								var argsMap map[string]any
								_ = json.Unmarshal([]byte(args), &argsMap)
								if argsMap == nil {
									argsMap = map[string]any{}
								}
								parts = append(parts, map[string]any{"functionCall": map[string]any{
									"id":   safeStr(tc["id"]),
									"name": safeStr(fn["name"]),
									"args": argsMap,
								}})
							}
						}
					}
				}
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{"role": gemRole, "parts": parts})
			}
		}
	}
	if len(sysParts) > 0 {
		out["systemInstruction"] = map[string]any{"parts": sysParts}
	}
	out["contents"] = contents
	return out
}

func safeStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func anthropicModelMaxOutput(profileJSON map[string]any, modelID string) int {
	if profileJSON == nil || modelID == "" {
		return 0
	}
	if mArr, ok := profileJSON["models"].([]any); ok {
		for _, raw := range mArr {
			if m, ok := raw.(map[string]any); ok {
				if mid, _ := m["modelId"].(string); mid == modelID {
					if mt := jsonInt(m["maxOutputTokens"]); mt > 0 {
						return mt
					}
					return 16384
				}
			}
		}
	}
	return 0
}

func applyEffortToAnthropicRequest(req map[string]any, effectiveEffort, modelID string, profileJSON map[string]any) {
	eff := byok.NormalizeEffortValue(effectiveEffort)
	if eff == "" || req == nil {
		return
	}
	if eff == "none" {
		delete(req, "thinking")
		delete(req, "output_config")
		return
	}
	if byok.IsAnthropicAdaptiveThinkingModel(modelID) {
		if mapped := byok.MapEffortToAnthropicOutputEffort(eff, modelID); mapped != "" {
			req["thinking"] = map[string]any{"type": "adaptive"}
			req["output_config"] = map[string]any{"effort": mapped}
			delete(req, "temperature")
			delete(req, "top_p")
		}
		return
	}
	maxTokens := jsonInt(req["max_tokens"])
	if maxTokens <= 0 {
		maxTokens = 16384
	}
	desiredBudget := byok.MapEffortToAnthropicBudget(eff, 0)
	if desiredBudget <= 0 {
		return
	}
	ceiling := anthropicModelMaxOutput(profileJSON, modelID)
	if ceiling <= 0 {
		ceiling = 64000
	}
	headroom := 4096
	if desiredBudget >= 16384 && ceiling >= desiredBudget+8192 {
		headroom = 8192
	}
	if maxTokens < desiredBudget+headroom {
		rTarget := desiredBudget + headroom
		if rTarget <= ceiling {
			maxTokens = rTarget
		} else if desiredBudget+4096 <= ceiling {
			maxTokens = desiredBudget + 4096
		} else {
			maxTokens = ceiling
		}
	}
	budget := desiredBudget
	if maxTokens-budget < 4096 {
		maxHeadroom := maxTokens / 2
		if maxHeadroom > 4096 || maxHeadroom <= 0 {
			maxHeadroom = 4096
		}
		clamped := maxTokens - maxHeadroom
		if clamped < 1024 {
			clamped = 1024
		}
		budget = clamped
	}
	if budget > 0 {
		if maxTokens <= budget {
			maxTokens = budget + 4096
		}
		req["max_tokens"] = maxTokens
		req["thinking"] = map[string]any{
			"type":          "enabled",
			"budget_tokens": budget,
		}
		delete(req, "temperature")
		delete(req, "top_p")
	}
}

func rewriteGatewayGenAIModelInPath(cleanPath, newModelID string) string {
	trimmed := strings.TrimSpace(newModelID)
	if cleanPath == "" || trimmed == "" {
		return cleanPath
	}
	idx := strings.Index(cleanPath, "/models/")
	if idx < 0 {
		return cleanPath
	}
	modelStart := idx + len("/models/")
	segmentEnd := len(cleanPath)
	if qIdx := strings.IndexByte(cleanPath[modelStart:], '?'); qIdx >= 0 {
		if modelStart+qIdx < segmentEnd {
			segmentEnd = modelStart + qIdx
		}
	}
	segment := cleanPath[modelStart:segmentEnd]
	modelEnd := segmentEnd
	if actionColon := findGenAIActionColon(segment); actionColon >= 0 {
		modelEnd = modelStart + actionColon
	} else if sIdx := strings.IndexByte(segment, '/'); sIdx >= 0 {
		modelEnd = modelStart + sIdx
	}
	return cleanPath[:modelStart] + trimmed + cleanPath[modelEnd:]
}

func truncatePreview(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "..."
}
