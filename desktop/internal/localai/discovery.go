package localai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	DefaultOllamaBaseURL          = "http://127.0.0.1:11434"
	DefaultStrataBaseURL          = "http://127.0.0.1:8080"
	ollamaProbeTimeout            = 750 * time.Millisecond
	strataProbeTimeout            = 750 * time.Millisecond
	maxOllamaTagsBytes            = 2 * 1024 * 1024
	maxStrataModelsBytes          = 2 * 1024 * 1024
	minStandaloneLlamaServerBytes = 1024 * 1024 // Real llama-server.exe is >1 MiB; rejects Ollama's 24 KB shim
)

// StrataModel describes one model reported by a running Strata instance's /v1/models.
type StrataModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"ownedBy,omitempty"`
	Created int64  `json:"created,omitempty"`
}

// OllamaModel describes one model reported by a running Ollama instance's /api/tags.
type OllamaModel struct {
	Name              string `json:"name"`
	Model             string `json:"model,omitempty"`
	SizeBytes         int64  `json:"sizeBytes"`
	SizeMB            int64  `json:"sizeMb"`
	ModifiedAt        string `json:"modifiedAt,omitempty"`
	ParameterSize     string `json:"parameterSize,omitempty"`
	QuantizationLevel string `json:"quantizationLevel,omitempty"`
	Family            string `json:"family,omitempty"`
}

// RuntimeDiscovery summarizes locally discovered llama-server.exe, Ollama,
// and headless Strata runtimes.
type RuntimeDiscovery struct {
	LlamaServerInstalled bool          `json:"llamaServerInstalled"`
	LlamaServerPath      string        `json:"llamaServerPath,omitempty"`
	LlamaBackend         string        `json:"llamaBackend,omitempty"`
	LlamaVersion         string        `json:"llamaVersion,omitempty"`
	OllamaInstalled      bool          `json:"ollamaInstalled"`
	OllamaBinaryPath     string        `json:"ollamaBinaryPath,omitempty"`
	OllamaRunning        bool          `json:"ollamaRunning"`
	OllamaBaseURL        string        `json:"ollamaBaseUrl,omitempty"`
	OllamaModels         []OllamaModel `json:"ollamaModels"`
	StrataInstalled      bool          `json:"strataInstalled"`
	StrataBinaryPath     string        `json:"strataBinaryPath,omitempty"`
	StrataVersion        string        `json:"strataVersion,omitempty"`
	StrataRunning        bool          `json:"strataRunning"`
	StrataAuthRequired   bool          `json:"strataAuthRequired,omitempty"`
	StrataBaseURL        string        `json:"strataBaseUrl,omitempty"`
	StrataModels         []StrataModel `json:"strataModels"`
	StrataShapes         []string      `json:"strataShapes"`
}

// ScannedModelFile represents a .gguf file discovered on local disk during scanning.
type ScannedModelFile struct {
	Path          string         `json:"path"`
	Filename      string         `json:"filename"`
	DisplayName   string         `json:"displayName"`
	ParentDir     string         `json:"parentDir"`
	Format        string         `json:"format"`
	Engine        string         `json:"engine"`
	TargetLabel   string         `json:"targetLabel"`
	Quantization  string         `json:"quantization"`
	SizeBytes     int64          `json:"sizeBytes"`
	SizeMB        int64          `json:"sizeMb"`
	AlreadyAdded  bool           `json:"alreadyAdded"`
	Compatibility map[string]any `json:"compatibility"`
}

// isOllamaShimPath returns true for Ollama's tiny internal llama-server.exe shim
// (e.g. %LOCALAPPDATA%\Programs\Ollama\lib\ollama\llama-server.exe, ~24 KB),
// which is NOT a standalone llama.cpp OpenAI-compatible HTTP server.
func isOllamaShimPath(p string) bool {
	norm := strings.ToLower(filepath.ToSlash(filepath.Clean(p)))
	return strings.Contains(norm, "/lib/ollama/") || strings.Contains(norm, "/ollama/lib/")
}

// hasSiblingLlamaRuntimeDLLs reports whether dir contains real shared llama.cpp
// runtime libraries (modern official ggml-org/llama.cpp Windows releases ship a
// thin ~10 KB llama-server.exe launcher backed by llama-server-impl.dll + llama.dll).
func hasSiblingLlamaRuntimeDLLs(dir string) bool {
	for _, dll := range []string{"llama-server-impl.dll", "llama.dll"} {
		if info, err := os.Stat(filepath.Join(dir, dll)); err == nil && !info.IsDir() && info.Size() >= 256*1024 {
			return true
		}
	}
	return false
}

// isValidStandaloneLlamaServer verifies that cand points to a real standalone
// llama-server.exe binary and NOT Ollama's internal 24 KB shim:
//   - Rejects any binary inside Ollama's `lib/ollama` shim folder.
//   - Accepts static builds (>= 1 MiB) or official modular shared-DLL builds
//     (thin launcher next to llama-server-impl.dll / llama.dll >= 256 KiB).
func isValidStandaloneLlamaServer(cand string) bool {
	if isOllamaShimPath(cand) {
		return false
	}
	info, err := os.Stat(cand)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	if info.Size() >= minStandaloneLlamaServerBytes {
		return true
	}
	return hasSiblingLlamaRuntimeDLLs(filepath.Dir(cand))
}

// DiscoverLlamaServerBinary locates a real standalone llama-server.exe following
// the Windows desktop discovery order:
//  1. Explicit override (if set and non-empty)
//  2. <DataDir>\bin\llama-cpp\llama-server.exe (managed CUDA/Vulkan/CPU runtime)
//  3. <DataDir>\bin\llama-server.exe
//  4. PATH (llama-server.exe / llama-server)
//  5. <exeDir>\bin\llama-cpp\llama-server.exe and <exeDir>\bin\llama-server.exe
//
// Auto-discovered candidates MUST be >= 1 MiB and outside Ollama's `lib/ollama`
// shim directory so Ollama's 23.9 KB shim is never mistaken for llama.cpp.
func DiscoverLlamaServerBinary(override string, paths *config.Paths) string {
	if ov := strings.TrimSpace(override); ov != "" {
		if info, err := os.Stat(ov); err == nil && !info.IsDir() && info.Size() > 0 {
			if abs, aErr := filepath.Abs(ov); aErr == nil {
				return abs
			}
			return ov
		}
	}

	var candidates []string
	add := func(p string) {
		if t := strings.TrimSpace(p); t != "" {
			candidates = append(candidates, t)
		}
	}

	if managed := ManagedLlamaServerPath(paths); managed != "" {
		add(managed)
	}
	if paths != nil && strings.TrimSpace(paths.DataDir) != "" {
		add(filepath.Join(paths.DataDir, "bin", "llama-server.exe"))
	}
	if p, err := exec.LookPath("llama-server.exe"); err == nil {
		add(p)
	} else if p, err := exec.LookPath("llama-server"); err == nil {
		add(p)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		add(filepath.Join(exeDir, "bin", "llama-cpp", "llama-server.exe"))
		add(filepath.Join(exeDir, "bin", "llama-server.exe"))
	}

	for _, cand := range candidates {
		if isValidStandaloneLlamaServer(cand) {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				return abs
			}
			return cand
		}
	}
	return ""
}

// DiscoverOllamaBinary locates ollama.exe on PATH or in %LOCALAPPDATA%\Programs\Ollama.
func DiscoverOllamaBinary() string {
	var candidates []string
	if p, err := exec.LookPath("ollama.exe"); err == nil {
		candidates = append(candidates, p)
	} else if p, err := exec.LookPath("ollama"); err == nil {
		candidates = append(candidates, p)
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Programs", "Ollama", "ollama.exe"))
	}
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Size() > 0 {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				return abs
			}
			return cand
		}
	}
	return ""
}

// ProbeRunningOllama checks GET <baseURL>/api/tags with a short timeout and
// returns whether Ollama is responsive along with its available models.
func ProbeRunningOllama(ctx context.Context, client *http.Client, baseURL string) (bool, []OllamaModel) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultOllamaBaseURL
	}
	if client == nil {
		client = &http.Client{
			Timeout:   ollamaProbeTimeout,
			Transport: &http.Transport{Proxy: nil},
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, ollamaProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, base+"/api/tags", nil)
	if err != nil {
		return false, []OllamaModel{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, []OllamaModel{}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, []OllamaModel{}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaTagsBytes))
	if err != nil {
		return true, []OllamaModel{}
	}

	var payload struct {
		Models []struct {
			Name       string `json:"name"`
			Model      string `json:"model"`
			Size       int64  `json:"size"`
			ModifiedAt string `json:"modified_at"`
			Details    struct {
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
				Family            string `json:"family"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return true, []OllamaModel{}
	}

	models := make([]OllamaModel, 0, len(payload.Models))
	for _, m := range payload.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = strings.TrimSpace(m.Model)
		}
		if name == "" {
			continue
		}
		models = append(models, OllamaModel{
			Name:              name,
			Model:             strings.TrimSpace(m.Model),
			SizeBytes:         m.Size,
			SizeMB:            bytesToMB(m.Size),
			ModifiedAt:        m.ModifiedAt,
			ParameterSize:     m.Details.ParameterSize,
			QuantizationLevel: m.Details.QuantizationLevel,
			Family:            m.Details.Family,
		})
	}
	return true, models
}

// DiscoverStrataBinary locates a headless `strata` CLI/control binary following:
//  1. Explicit override (if set and non-empty)
//  2. <DataDir>\bin\strata\control\strata.exe (managed headless install)
//  3. <DataDir>\bin\strata\strata.exe
//  4. PATH (strata.exe / strata)
//  5. %LOCALAPPDATA%\Strata\strata.exe
func DiscoverStrataBinary(override string, paths *config.Paths) string {
	if ov := strings.TrimSpace(override); ov != "" {
		if info, err := os.Stat(ov); err == nil && !info.IsDir() && info.Size() > 0 {
			if abs, aErr := filepath.Abs(ov); aErr == nil {
				return abs
			}
			return ov
		}
		return ""
	}
	var candidates []string
	if strataDir := ManagedStrataDir(paths); strataDir != "" {
		candidates = append(candidates,
			filepath.Join(strataDir, "control", "strata.exe"),
			filepath.Join(strataDir, "control", "strata"),
			filepath.Join(strataDir, "strata.exe"),
			filepath.Join(strataDir, "strata"),
		)
	}
	if p, err := exec.LookPath("strata.exe"); err == nil {
		candidates = append(candidates, p)
	} else if p, err := exec.LookPath("strata"); err == nil {
		candidates = append(candidates, p)
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		candidates = append(candidates,
			filepath.Join(localAppData, "Strata", "strata.exe"),
			filepath.Join(localAppData, "Programs", "Strata", "strata.exe"),
		)
	}
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Size() > 0 {
			if abs, aErr := filepath.Abs(cand); aErr == nil {
				return abs
			}
			return cand
		}
	}
	// If strata-control was extracted with nested subfolder layout, scan one level deep.
	if ctrlDir := ManagedStrataControlDir(paths); ctrlDir != "" {
		if entries, err := os.ReadDir(ctrlDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				for _, exe := range []string{"strata.exe", "strata"} {
					cand := filepath.Join(ctrlDir, e.Name(), exe)
					if info, sErr := os.Stat(cand); sErr == nil && !info.IsDir() && info.Size() > 0 {
						if abs, aErr := filepath.Abs(cand); aErr == nil {
							return abs
						}
						return cand
					}
				}
			}
		}
	}
	return ""
}

// ProbeRunningStrata checks GET <baseURL>/v1/models with a short timeout and
// returns whether Strata is reachable, whether authentication is required
// (HTTP 401/403), and any listed models.
func ProbeRunningStrata(ctx context.Context, client *http.Client, baseURL, apiKey string) (running bool, authRequired bool, models []StrataModel) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultStrataBaseURL
	}
	// Accept users supplying either http://127.0.0.1:8080 or http://127.0.0.1:8080/v1.
	base = strings.TrimSuffix(base, "/v1")
	if client == nil {
		client = &http.Client{
			Timeout:   strataProbeTimeout,
			Transport: &http.Transport{Proxy: nil},
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, strataProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, base+"/v1/models", nil)
	if err != nil {
		return false, false, []StrataModel{}
	}
	if key := strings.TrimSpace(apiKey); key != "" && isSafeHeaderValue(key) {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, false, []StrataModel{}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return true, true, []StrataModel{}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, false, []StrataModel{}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStrataModelsBytes))
	if err != nil {
		return true, false, []StrataModel{}
	}

	var payload struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
			Created int64  `json:"created"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return false, false, []StrataModel{}
	}

	models = make([]StrataModel, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		models = append(models, StrataModel{
			ID:      id,
			OwnedBy: strings.TrimSpace(m.OwnedBy),
			Created: m.Created,
		})
	}
	return true, false, models
}

// DiscoverRuntimes performs combined llama-server.exe, Ollama, and Strata discovery.
func DiscoverRuntimes(ctx context.Context, llamaOverride string, paths *config.Paths, ollamaBaseURL string, client *http.Client) RuntimeDiscovery {
	return DiscoverRuntimesFull(ctx, llamaOverride, "", paths, ollamaBaseURL, DefaultStrataBaseURL, "", client)
}

// DiscoverRuntimesFull performs combined llama-server.exe, Ollama, and headless Strata discovery.
func DiscoverRuntimesFull(
	ctx context.Context,
	llamaOverride string,
	strataOverride string,
	paths *config.Paths,
	ollamaBaseURL string,
	strataBaseURL string,
	strataAPIKey string,
	client *http.Client,
) RuntimeDiscovery {
	llamaBin := DiscoverLlamaServerBinary(llamaOverride, paths)
	llamaBackend, llamaVersion := "", ""
	if llamaBin != "" {
		llamaBackend, llamaVersion = DetectInstalledLlamaBackend(llamaBin)
	}
	ollamaBin := DiscoverOllamaBinary()
	ollamaURL := strings.TrimRight(strings.TrimSpace(ollamaBaseURL), "/")
	if ollamaURL == "" {
		ollamaURL = DefaultOllamaBaseURL
	}
	strataURL := SanitizeStrataBaseURL(strataBaseURL)

	var (
		wg            sync.WaitGroup
		ollamaRunning bool
		ollamaModels  []OllamaModel
		strataRunning bool
		strataAuthReq bool
		strataModels  []StrataModel
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		ollamaRunning, ollamaModels = ProbeRunningOllama(ctx, client, ollamaURL)
	}()
	go func() {
		defer wg.Done()
		strataRunning, strataAuthReq, strataModels = ProbeRunningStrata(ctx, client, strataURL, strataAPIKey)
	}()
	wg.Wait()

	strataBin := DiscoverStrataBinary(strataOverride, paths)
	strataVersion := ""
	if meta, ok := ReadStrataMeta(ManagedStrataDir(paths)); ok {
		strataVersion = strings.TrimSpace(meta.ControlVersion)
		if strataVersion == "" {
			strataVersion = strings.TrimSpace(meta.ReleaseTag)
		}
	}
	strataShapes := DetectInstalledStrataShapes(paths)

	return RuntimeDiscovery{
		LlamaServerInstalled: llamaBin != "",
		LlamaServerPath:      llamaBin,
		LlamaBackend:         llamaBackend,
		LlamaVersion:         llamaVersion,
		OllamaInstalled:      ollamaBin != "",
		OllamaBinaryPath:     ollamaBin,
		OllamaRunning:        ollamaRunning,
		OllamaBaseURL:        ollamaURL,
		OllamaModels:         ollamaModels,
		StrataInstalled:      strataBin != "",
		StrataBinaryPath:     strataBin,
		StrataVersion:        strataVersion,
		StrataRunning:        strataRunning,
		StrataAuthRequired:   strataAuthReq,
		StrataBaseURL:        strataURL,
		StrataModels:         strataModels,
		StrataShapes:         strataShapes,
	}
}

// DefaultWindowsScanDirs returns standard Windows folders commonly holding GGUF models
// (%LOCALAPPDATA%\Paragrav\models, Downloads, Documents, Models, and LM Studio cache).
func DefaultWindowsScanDirs(paths *config.Paths, extraDirs []string) []string {
	dirs := make([]string, 0, 12)
	if paths != nil && strings.TrimSpace(paths.ModelsDir) != "" {
		dirs = append(dirs, paths.ModelsDir)
	}
	dirs = append(dirs, extraDirs...)

	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dirs = append(dirs,
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Documents"),
			filepath.Join(home, "Models"),
			filepath.Join(home, ".cache", "lm-studio", "models"),
		)
	}
	return dirs
}

// ScanGGUFDirectories scans directories up to maxDepth for valid .gguf files
// (verifying the 4-byte "GGUF" magic header), deduplicating canonical paths.
func ScanGGUFDirectories(
	dirs []string,
	registeredCanonical map[string]bool,
	dev DeviceResources,
	maxDepth int,
	maxResults int,
) []ScannedModelFile {
	if maxDepth <= 0 {
		maxDepth = 3
	}
	if maxResults <= 0 {
		maxResults = 60
	}

	found := make([]ScannedModelFile, 0, 16)
	seenFiles := make(map[string]bool, 32)
	seenDirs := make(map[string]bool, 16)

	var scanDir func(dir string, depth int)
	scanDir = func(dir string, depth int) {
		if depth > maxDepth || len(found) >= maxResults {
			return
		}
		absDir, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		dirKey := strings.ToLower(filepath.Clean(absDir))
		if seenDirs[dirKey] {
			return
		}
		seenDirs[dirKey] = true

		entries, err := os.ReadDir(absDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if len(found) >= maxResults {
				return
			}
			name := entry.Name()
			full := filepath.Join(absDir, name)
			if entry.IsDir() {
				low := strings.ToLower(name)
				if depth > 0 && (strings.HasPrefix(low, ".") ||
					low == "node_modules" || low == ".git" || low == "appdata" ||
					low == "windows" || low == "program files" || low == "program files (x86)") {
					continue
				}
				scanDir(full, depth+1)
				continue
			}
			if !isGGUFFilename(name) {
				continue
			}
			info, sErr := entry.Info()
			if sErr != nil || info.IsDir() || info.Size() < 4 {
				continue
			}
			canon := full
			if resolved, rErr := filepath.EvalSymlinks(full); rErr == nil && resolved != "" {
				canon = resolved
			}
			canonKey := strings.ToLower(filepath.Clean(canon))
			if seenFiles[canonKey] {
				continue
			}
			seenFiles[canonKey] = true

			if !IsValidGGUFHeader(canon) {
				continue
			}

			found = append(found, ScannedModelFile{
				Path:          canon,
				Filename:      name,
				DisplayName:   stripGGUFExt(name),
				ParentDir:     filepath.Base(absDir),
				Format:        "gguf",
				Engine:        "llama.cpp",
				TargetLabel:   "GGUF",
				Quantization:  ExtractQuantizationTag(name),
				SizeBytes:     info.Size(),
				SizeMB:        bytesToMB(info.Size()),
				AlreadyAdded:  registeredCanonical[canonKey],
				Compatibility: ComputeCompatibility(info.Size(), dev.TotalRAMMB, dev.AvailRAMMB, dev.FreeStorageMB),
			})
		}
	}

	for _, d := range dirs {
		if len(found) >= maxResults {
			break
		}
		trimmed := strings.TrimSpace(d)
		if trimmed == "" {
			continue
		}
		if info, err := os.Stat(trimmed); err == nil && info.IsDir() {
			scanDir(trimmed, 0)
		}
	}

	sort.Slice(found, func(i, j int) bool {
		return strings.ToLower(found[i].Filename) < strings.ToLower(found[j].Filename)
	})
	return found
}
