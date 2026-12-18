package localai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHFBaseURL      = "https://huggingface.co"
	maxHubResponseBytes   = 4 * 1024 * 1024
	maxDownloadRedirects  = 5
	downloadProgressGap   = 250 * time.Millisecond
	hubRequestTimeout     = 15 * time.Second
	downloadReadChunkSize = 64 * 1024
)

var (
	// ErrDownloadCancelled is returned when a model download is explicitly cancelled.
	ErrDownloadCancelled = errors.New("download cancelled")

	repoIDRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}/[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
	safePathSegRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,180}$`)
	quantTagRe     = regexp.MustCompile(`(?i)(?:^|[-_.])(IQ[1-4]_[A-Z0-9]+|Q[2-8]_[A-Z0-9_]+|Q[48]|DYNAMIC_INT[48]|DYN_INT[48]|INT[48]|F16|F32|FP16|FP32|BF16|MXFP4)(?:$|[-_.])`)
	allowedHFExact = map[string]bool{
		"huggingface.co":         true,
		"www.huggingface.co":     true,
		"hf.co":                  true,
		"cdn-lfs.huggingface.co": true,
		"cdn-lfs.hf.co":          true,
		"cas-bridge.xethub.hf.co": true,
		"xethub.hf.co":           true,
	}
	allowedHFSuffix = []string{
		".huggingface.co",
		".hf.co",
		".xethub.hf.co",
		".cloudfront.net",
		".amazonaws.com",
	}
)

// CatalogEntry describes a curated GGUF model offered in the Local AI gallery.
type CatalogEntry struct {
	RepoID       string
	Filename     string
	DisplayName  string
	Description  string
	SizeMB       int64
	MinRAMMB     int64
	Thinking     bool
	Vision       bool
	Recommended  bool
	Quantization string
}

var curatedCatalog = []CatalogEntry{
	{
		RepoID:       "unsloth/Qwen3-1.7B-GGUF",
		Filename:     "Qwen3-1.7B-Q4_K_M.gguf",
		DisplayName:  "Qwen3 1.7B",
		Description:  "Fast lightweight reasoning model ideal for lower-memory Windows PCs.",
		SizeMB:       1110,
		MinRAMMB:     4096,
		Thinking:     true,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "unsloth/Qwen3-4B-GGUF",
		Filename:     "Qwen3-4B-Q4_K_M.gguf",
		DisplayName:  "Qwen3 4B",
		Description:  "Balanced local reasoning, coding, and memory footprint.",
		SizeMB:       2500,
		MinRAMMB:     6144,
		Thinking:     true,
		Recommended:  true,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "bartowski/Qwen2.5-Coder-3B-Instruct-GGUF",
		Filename:     "Qwen2.5-Coder-3B-Instruct-Q4_K_M.gguf",
		DisplayName:  "Qwen2.5 Coder 3B",
		Description:  "Compact coding specialist tuned for tool calls and edits.",
		SizeMB:       1930,
		MinRAMMB:     6144,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "unsloth/gemma-3-4b-it-GGUF",
		Filename:     "gemma-3-4b-it-Q4_K_M.gguf",
		DisplayName:  "Gemma 3 4B Instruct",
		Description:  "Strong general desktop assistant with clean instruction following.",
		SizeMB:       2490,
		MinRAMMB:     8192,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "bartowski/Llama-3.2-3B-Instruct-GGUF",
		Filename:     "Llama-3.2-3B-Instruct-Q4_K_M.gguf",
		DisplayName:  "Llama 3.2 3B Instruct",
		Description:  "Responsive everyday chat and summarization model.",
		SizeMB:       2020,
		MinRAMMB:     6144,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "bartowski/Qwen2.5-Coder-7B-Instruct-GGUF",
		Filename:     "Qwen2.5-Coder-7B-Instruct-Q4_K_M.gguf",
		DisplayName:  "Qwen2.5 Coder 7B",
		Description:  "High-quality local code generation for 12 GB+ PCs.",
		SizeMB:       4680,
		MinRAMMB:     12288,
		Recommended:  true,
		Quantization: "Q4_K_M",
	},
	{
		RepoID:       "unsloth/Qwen3-8B-GGUF",
		Filename:     "Qwen3-8B-Q4_K_M.gguf",
		DisplayName:  "Qwen3 8B",
		Description:  "Top local reasoning quality for 12 GB+ desktop machines.",
		SizeMB:       5030,
		MinRAMMB:     12288,
		Thinking:     true,
		Quantization: "Q4_K_M",
	},
}

// CuratedCatalogItems converts the curated GGUF catalog into JSON-ready objects
// annotated with host RAM/storage compatibility badges.
func CuratedCatalogItems(dev DeviceResources) []map[string]any {
	out := make([]map[string]any, 0, len(curatedCatalog))
	for _, entry := range curatedCatalog {
		fileBytes := entry.SizeMB * mbBytes
		compat := ComputeCompatibility(fileBytes, dev.TotalRAMMB, dev.AvailRAMMB, dev.FreeStorageMB)
		compatLevel, _ := compat["level"].(string)
		out = append(out, map[string]any{
			"id":                entry.RepoID,
			"repoId":            entry.RepoID,
			"filename":          entry.Filename,
			"displayName":       entry.DisplayName,
			"description":       entry.Description,
			"sizeMb":            entry.SizeMB,
			"sizeBytes":         fileBytes,
			"minRamMb":          entry.MinRAMMB,
			"thinking":          entry.Thinking,
			"vision":            entry.Vision,
			"format":            "gguf",
			"engine":            "llama.cpp",
			"npuReady":          false,
			"targetLabel":       "GGUF",
			"targetVendor":      "any",
			"acceleratorHint":   "multi",
			"androidCompatible": true,
			"recommended":       entry.Recommended && compatLevel == "compatible",
			"quantization":      entry.Quantization,
			"curated":           true,
			"compatibility":     compat,
		})
	}
	return out
}

func findCuratedByRepo(repoID string) *CatalogEntry {
	norm := strings.TrimSpace(repoID)
	for i := range curatedCatalog {
		if strings.EqualFold(curatedCatalog[i].RepoID, norm) {
			return &curatedCatalog[i]
		}
	}
	return nil
}

// ValidateRepoID checks that repoID is a strict `owner/repo` identifier.
func ValidateRepoID(repoID string) bool {
	s := strings.TrimSpace(repoID)
	if s == "" || strings.Contains(s, "..") || strings.Contains(s, `\`) || strings.Contains(s, "//") {
		return false
	}
	return repoIDRe.MatchString(s)
}

// ValidateGGUFFilename checks that rfilename is a safe relative `.gguf` path
// (allowing up to 3 safe subdirectories with no traversal or backslashes).
func ValidateGGUFFilename(rfilename string) bool {
	s := strings.TrimSpace(rfilename)
	if s == "" || len(s) > 240 ||
		strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") ||
		strings.Contains(s, "..") || strings.Contains(s, `\`) ||
		strings.Contains(s, "//") || strings.IndexByte(s, 0) >= 0 {
		return false
	}
	if !isGGUFFilename(s) {
		return false
	}
	segs := strings.Split(s, "/")
	if len(segs) == 0 || len(segs) > 4 {
		return false
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || !safePathSegRe.MatchString(seg) {
			return false
		}
	}
	return true
}

// ExtractQuantizationTag extracts quantization tags such as Q4_K_M, Q8_0, IQ4_XS.
func ExtractQuantizationTag(filename string) string {
	trimmed := strings.TrimSpace(filename)
	if trimmed == "" {
		return "UNKNOWN"
	}
	base := stripGGUFExt(path.Base(strings.ReplaceAll(trimmed, `\`, "/")))
	matches := quantTagRe.FindAllStringSubmatch(base, -1)
	if len(matches) == 0 {
		return "UNKNOWN"
	}
	tag := strings.ToUpper(matches[len(matches)-1][1])
	switch tag {
	case "DYNAMIC_INT4":
		return "DYN_INT4"
	case "DYNAMIC_INT8":
		return "DYN_INT8"
	default:
		return tag
	}
}

// InferThinkingSupport predicts whether a model emits reasoning traces.
func InferThinkingSupport(repoID, filename string) bool {
	if c := findCuratedByRepo(repoID); c != nil {
		return c.Thinking
	}
	low := strings.ToLower(repoID + " " + filename)
	return strings.Contains(low, "qwen3") ||
		strings.Contains(low, "r1") ||
		strings.Contains(low, "thinking") ||
		strings.Contains(low, "reasoning") ||
		strings.Contains(low, "qwq") ||
		strings.Contains(low, "gemma-4")
}

// InferVisionSupport predicts whether a model supports image inputs.
func InferVisionSupport(repoID, filename string) bool {
	if c := findCuratedByRepo(repoID); c != nil {
		return c.Vision
	}
	low := strings.ToLower(repoID + " " + filename)
	return strings.Contains(low, "mmproj") ||
		strings.Contains(low, "vision") ||
		strings.Contains(low, "-vl") ||
		strings.Contains(low, "_vl") ||
		strings.Contains(low, "llava")
}

// IsAllowedDownloadRedirectURL strictly allows HTTPS URLs on allowlisted
// Hugging Face / CDN hosts and blocks non-HTTPS, userinfo, non-443 ports,
// loopback/local domains, and literal IP addresses.
func IsAllowedDownloadRedirectURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > 4096 {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x1f || trimmed[i] == 0x7f || trimmed[i] == '\\' {
			return false
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if u.User != nil {
		return false
	}
	if p := u.Port(); p != "" && p != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.Contains(host, ":") {
		return false
	}
	if net.ParseIP(host) != nil {
		return false
	}
	if allowedHFExact[host] {
		return true
	}
	for _, suf := range allowedHFSuffix {
		if strings.HasSuffix(host, suf) && len(host) > len(suf) {
			return true
		}
	}
	return false
}

// HFClient performs Hugging Face Hub search, repo file tree listing, and
// resumable GGUF downloads.
type HFClient struct {
	BaseURL                string
	HTTPClient             *http.Client
	AllowInsecureRedirects bool // Unit-test only (for httptest.NewServer)
}

func (c *HFClient) baseURL() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		return DefaultHFBaseURL
	}
	return b
}

func (c *HFClient) httpClient(timeout time.Duration) *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *HFClient) buildDownloadURL(repoID, filename string) (string, error) {
	if !ValidateRepoID(repoID) {
		return "", fmt.Errorf("invalid Hugging Face repo ID: %s", repoID)
	}
	if !ValidateGGUFFilename(filename) {
		return "", fmt.Errorf("invalid GGUF filename: %s", filename)
	}
	return fmt.Sprintf("%s/%s/resolve/main/%s?download=true", c.baseURL(), strings.TrimSpace(repoID), strings.TrimSpace(filename)), nil
}

func (c *HFClient) fetchJSON(ctx context.Context, targetURL, hfToken string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, hubRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
	req.Header.Set("Accept", "application/json")
	tok := strings.TrimSpace(hfToken)
	if tok != "" && isSafeHeaderValue(tok) {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := c.httpClient(hubRequestTimeout)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHubResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxHubResponseBytes {
		return nil, fmt.Errorf("Hugging Face API response exceeded size limit")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("access denied (HTTP %d); check your Hugging Face token", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Hugging Face API returned HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// SearchModels queries Hugging Face Hub for GGUF repositories matching query.
func (c *HFClient) SearchModels(ctx context.Context, query, format, hfToken string) map[string]any {
	q := strings.TrimSpace(query)
	normFmt := "gguf"
	if strings.EqualFold(strings.TrimSpace(format), "all") {
		normFmt = "gguf"
	}

	merged := make(map[string]map[string]any)
	anySucceeded := false
	var lastErr error

	// Exact owner/repo lookup when user pastes a full repo ID.
	if ValidateRepoID(q) {
		directURL := fmt.Sprintf("%s/api/models/%s", c.baseURL(), q)
		if body, err := c.fetchJSON(ctx, directURL, hfToken); err == nil {
			var item map[string]any
			if json.Unmarshal(body, &item) == nil {
				if parsed := parseSearchRepoItem(item, "gguf"); parsed != nil {
					if id, _ := parsed["repoId"].(string); id != "" {
						merged[id] = parsed
						anySucceeded = true
					}
				}
			}
		}
	}

	searchURL := fmt.Sprintf("%s/api/models?filter=gguf&sort=downloads&direction=-1&limit=25", c.baseURL())
	if q != "" {
		searchURL += "&search=" + url.QueryEscape(q)
	}

	body, err := c.fetchJSON(ctx, searchURL, hfToken)
	if err != nil {
		lastErr = err
	} else {
		var rawList []map[string]any
		if uErr := json.Unmarshal(body, &rawList); uErr != nil {
			lastErr = fmt.Errorf("invalid JSON response from Hugging Face API")
		} else {
			anySucceeded = true
			for _, item := range rawList {
				parsed := parseSearchRepoItem(item, "gguf")
				if parsed == nil {
					continue
				}
				id, _ := parsed["repoId"].(string)
				if _, exists := merged[id]; !exists {
					merged[id] = parsed
				}
			}
		}
	}

	if !anySucceeded && lastErr != nil {
		return map[string]any{
			"ok":     false,
			"error":  redactSecret(lastErr.Error(), hfToken, "Search failed"),
			"models": []any{},
		}
	}

	models := make([]map[string]any, 0, len(merged))
	for _, m := range merged {
		models = append(models, m)
	}
	sort.Slice(models, func(i, j int) bool {
		idA, _ := models[i]["repoId"].(string)
		idB, _ := models[j]["repoId"].(string)
		exactA := ValidateRepoID(q) && strings.EqualFold(idA, q)
		exactB := ValidateRepoID(q) && strings.EqualFold(idB, q)
		if exactA != exactB {
			return exactA
		}
		dlA := toInt64(models[i]["downloads"])
		dlB := toInt64(models[j]["downloads"])
		if dlA != dlB {
			return dlA > dlB
		}
		return strings.ToLower(idA) < strings.ToLower(idB)
	})

	return map[string]any{
		"ok":     true,
		"query":  q,
		"format": normFmt,
		"models": models,
	}
}

func parseSearchRepoItem(item map[string]any, sourceTag string) map[string]any {
	if item == nil {
		return nil
	}
	id, _ := item["id"].(string)
	if strings.TrimSpace(id) == "" {
		id, _ = item["modelId"].(string)
	}
	id = strings.TrimSpace(id)
	if !ValidateRepoID(id) {
		return nil
	}
	libName, _ := item["library_name"].(string)
	libName = strings.ToLower(strings.TrimSpace(libName))

	hasGGUF := libName == "gguf" || sourceTag == "gguf"
	if tags, ok := item["tags"].([]any); ok {
		for _, t := range tags {
			if ts, ok := t.(string); ok && strings.EqualFold(strings.TrimSpace(ts), "gguf") {
				hasGGUF = true
			}
		}
	}
	formatHint := ""
	if hasGGUF {
		formatHint = "gguf"
	}

	gated := false
	switch g := item["gated"].(type) {
	case bool:
		gated = g
	case string:
		gated = strings.TrimSpace(g) != "" && !strings.EqualFold(strings.TrimSpace(g), "false")
	}
	privateRepo, _ := item["private"].(bool)
	lastMod, _ := item["lastModified"].(string)

	return map[string]any{
		"repoId":       id,
		"id":           id,
		"downloads":    toInt64(item["downloads"]),
		"likes":        toInt64(item["likes"]),
		"gated":        gated,
		"private":      privateRepo,
		"lastModified": lastMod,
		"libraryName":  libName,
		"formatHint":   formatHint,
		"npuReady":     false,
		"curated":      findCuratedByRepo(id) != nil,
	}
}

// ListRepoFiles lists all `.gguf` files in repoID with quantization, size, and
// host RAM/storage compatibility metadata.
func (c *HFClient) ListRepoFiles(ctx context.Context, repoID, hfToken string, dev DeviceResources) map[string]any {
	if !ValidateRepoID(repoID) {
		return map[string]any{
			"ok":    false,
			"error": "Invalid Hugging Face repository ID.",
			"files": []any{},
		}
	}
	cleanRepo := strings.TrimSpace(repoID)
	apiURL := fmt.Sprintf("%s/api/models/%s?blobs=true", c.baseURL(), cleanRepo)
	body, err := c.fetchJSON(ctx, apiURL, hfToken)
	if err != nil {
		return map[string]any{
			"ok":    false,
			"error": redactSecret(err.Error(), hfToken, "Failed to list repo files"),
			"files": []any{},
		}
	}

	var repo map[string]any
	if err := json.Unmarshal(body, &repo); err != nil {
		return map[string]any{
			"ok":    false,
			"error": "Invalid JSON response from Hugging Face API.",
			"files": []any{},
		}
	}

	files := make([]map[string]any, 0, 16)
	if siblings, ok := repo["siblings"].([]any); ok {
		for _, rawSib := range siblings {
			sib, ok := rawSib.(map[string]any)
			if !ok {
				continue
			}
			rfilename, _ := sib["rfilename"].(string)
			rfilename = strings.TrimSpace(rfilename)
			if !ValidateGGUFFilename(rfilename) {
				continue
			}
			baseLower := strings.ToLower(path.Base(rfilename))
			if strings.HasPrefix(baseLower, "mmproj") {
				continue
			}
			sizeBytes := toInt64(sib["size"])
			if sizeBytes <= 0 {
				if lfs, ok := sib["lfs"].(map[string]any); ok {
					sizeBytes = toInt64(lfs["size"])
				}
			}
			if sizeBytes < 0 {
				sizeBytes = 0
			}
			sizeMB := int64(0)
			if sizeBytes > 0 {
				sizeMB = bytesToMB(sizeBytes)
			}
			dlURL, _ := c.buildDownloadURL(cleanRepo, rfilename)
			files = append(files, map[string]any{
				"repoId":            cleanRepo,
				"filename":          rfilename,
				"format":            "gguf",
				"engine":            "llama.cpp",
				"npuReady":          false,
				"targetLabel":       "GGUF",
				"targetVendor":      "any",
				"acceleratorHint":   "multi",
				"androidCompatible": true,
				"sizeBytes":         sizeBytes,
				"sizeMb":            sizeMB,
				"quantization":      ExtractQuantizationTag(rfilename),
				"thinking":          InferThinkingSupport(cleanRepo, rfilename),
				"vision":            InferVisionSupport(cleanRepo, rfilename),
				"downloadUrl":       dlURL,
				"compatibility":     ComputeCompatibility(sizeBytes, dev.TotalRAMMB, dev.AvailRAMMB, dev.FreeStorageMB),
			})
		}
	}

	sort.Slice(files, func(i, j int) bool {
		qA, _ := files[i]["quantization"].(string)
		qB, _ := files[j]["quantization"].(string)
		rA := quantRank(qA)
		rB := quantRank(qB)
		if rA != rB {
			return rA < rB
		}
		return toInt64(files[i]["sizeBytes"]) < toInt64(files[j]["sizeBytes"])
	})

	gated := false
	switch g := repo["gated"].(type) {
	case bool:
		gated = g
	case string:
		gated = strings.TrimSpace(g) != "" && !strings.EqualFold(strings.TrimSpace(g), "false")
	}

	return map[string]any{
		"ok":     true,
		"repoId": cleanRepo,
		"gated":  gated,
		"files":  files,
	}
}

func quantRank(q string) int {
	switch strings.ToUpper(q) {
	case "Q4_K_M":
		return 0
	case "Q4_K_S":
		return 1
	case "Q5_K_M":
		return 2
	case "IQ4_XS":
		return 3
	case "Q8_0":
		return 4
	default:
		return 10
	}
}

// DownloadProgressCallback receives throttled resumable download progress snapshots.
type DownloadProgressCallback func(downloadedBytes, totalBytes int64, bytesPerSec float64)

// DownloadToFile performs a resumable `.part` download into targetFile with
// manual redirect allowlisting, cross-host Authorization header stripping,
// cancellation support, GGUF magic header verification, and atomic rename.
func (c *HFClient) DownloadToFile(
	ctx context.Context,
	initialURL string,
	targetFile string,
	hfToken string,
	onProgress DownloadProgressCallback,
) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
		return 0, fmt.Errorf("create models dir: %w", err)
	}
	partFile := targetFile + ".part"
	var offset int64
	if info, err := os.Stat(partFile); err == nil && !info.IsDir() {
		offset = info.Size()
	}

	currentURL := initialURL
	initialHost := extractHostLower(initialURL)
	cleanToken := strings.TrimSpace(hfToken)
	sendAuth := cleanToken != "" && isSafeHeaderValue(cleanToken)

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if c.HTTPClient != nil && c.HTTPClient.Transport != nil {
		client.Transport = c.HTTPClient.Transport
	}

	var resp *http.Response
	for hop := 0; hop <= maxDownloadRedirects; hop++ {
		if ctx.Err() != nil {
			return 0, ErrDownloadCancelled
		}
		if !c.AllowInsecureRedirects && !IsAllowedDownloadRedirectURL(currentURL) {
			return 0, fmt.Errorf("blocked disallowed download URL")
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentURL, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Paragrav-Desktop/1.0")
		if sendAuth && initialHost != "" && extractHostLower(currentURL) == initialHost {
			req.Header.Set("Authorization", "Bearer "+cleanToken)
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}

		r, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ErrDownloadCancelled
			}
			return 0, err
		}

		if isRedirectStatus(r.StatusCode) {
			loc := strings.TrimSpace(r.Header.Get("Location"))
			_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1024))
			_ = r.Body.Close()
			if hop == maxDownloadRedirects {
				return 0, fmt.Errorf("too many redirects while downloading model")
			}
			if loc == "" || !isSafeHeaderValue(loc) {
				return 0, fmt.Errorf("redirect missing or invalid Location header")
			}
			baseParsed, bErr := url.Parse(currentURL)
			locParsed, lErr := url.Parse(loc)
			if bErr != nil || lErr != nil {
				return 0, fmt.Errorf("invalid redirect Location header")
			}
			nextURL := baseParsed.ResolveReference(locParsed).String()
			if !c.AllowInsecureRedirects && !IsAllowedDownloadRedirectURL(nextURL) {
				return 0, fmt.Errorf("blocked disallowed redirect URL")
			}
			if extractHostLower(nextURL) != initialHost {
				sendAuth = false
			}
			currentURL = nextURL
			continue
		}

		resp = r
		break
	}
	if resp == nil {
		return 0, fmt.Errorf("download connection unavailable")
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("access denied (HTTP %d): model may be gated on Hugging Face — configure a valid HF token and accept its license", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		if IsValidGGUFHeader(partFile) {
			_ = os.Remove(targetFile)
			if err := os.Rename(partFile, targetFile); err != nil {
				return 0, err
			}
			if info, err := os.Stat(targetFile); err == nil {
				return info.Size(), nil
			}
			return offset, nil
		}
		_ = os.Remove(partFile)
		return 0, fmt.Errorf("existing partial file was corrupted and removed; please retry download")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}

	appendMode := resp.StatusCode == http.StatusPartialContent && offset > 0
	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		offset = 0
		flags |= os.O_TRUNC
	}

	totalBytes := int64(-1)
	if resp.ContentLength > 0 {
		totalBytes = offset + resp.ContentLength
	} else if cr := resp.Header.Get("Content-Range"); cr != "" {
		if slash := strings.LastIndexByte(cr, '/'); slash >= 0 {
			if total, pErr := strconv.ParseInt(strings.TrimSpace(cr[slash+1:]), 10, 64); pErr == nil && total > 0 {
				totalBytes = total
			}
		}
	}

	f, err := os.OpenFile(partFile, flags, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open partial file: %w", err)
	}

	buf := make([]byte, downloadReadChunkSize)
	downloaded := offset
	var bytesSinceStart int64
	start := time.Now()
	var lastEmit time.Time

	for {
		if ctx.Err() != nil {
			_ = f.Close()
			return 0, ErrDownloadCancelled
		}
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Close()
				return 0, wErr
			}
			downloaded += int64(n)
			bytesSinceStart += int64(n)
			now := time.Now()
			if onProgress != nil && (lastEmit.IsZero() || now.Sub(lastEmit) >= downloadProgressGap) {
				elapsedSec := now.Sub(start).Seconds()
				if elapsedSec < 0.001 {
					elapsedSec = 0.001
				}
				onProgress(downloaded, totalBytes, float64(bytesSinceStart)/elapsedSec)
				lastEmit = now
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = f.Close()
			if ctx.Err() != nil {
				return 0, ErrDownloadCancelled
			}
			return 0, rErr
		}
	}

	_ = f.Sync()
	if err := f.Close(); err != nil {
		return 0, err
	}

	if onProgress != nil {
		elapsedSec := time.Since(start).Seconds()
		if elapsedSec < 0.001 {
			elapsedSec = 0.001
		}
		onProgress(downloaded, totalBytes, float64(bytesSinceStart)/elapsedSec)
	}

	if !IsValidGGUFHeader(partFile) {
		_ = os.Remove(partFile)
		return 0, fmt.Errorf("downloaded file is not a valid GGUF binary (missing GGUF magic header)")
	}

	_ = os.Remove(targetFile)
	if err := os.Rename(partFile, targetFile); err != nil {
		return 0, fmt.Errorf("finalize downloaded model: %w", err)
	}
	if info, err := os.Stat(targetFile); err == nil {
		return info.Size(), nil
	}
	return downloaded, nil
}

func isRedirectStatus(code int) bool {
	return code == http.StatusMovedPermanently ||
		code == http.StatusFound ||
		code == http.StatusSeeOther ||
		code == http.StatusTemporaryRedirect ||
		code == http.StatusPermanentRedirect
}

func extractHostLower(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}
