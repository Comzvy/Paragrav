// Package localai implements Paragrav Desktop's Local AI subsystem (port 45272):
// Ollama and llama-server.exe discovery & supervision, local .gguf model
// management/scanning/import, Hugging Face Hub search & resumable downloads,
// and synchronization of the managed `local-huggingface` BYOK profile.
package localai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	DefaultPort            = config.DefaultLocalAIPort
	DefaultIdleTimeoutSec  = 300
	DefaultMaxLocalTools   = 24
	DefaultReasoningBudget = 0
	DefaultKVCacheQuant    = "q8_0"
	DefaultBackend         = "cpu"
	DefaultLiteRTBackend   = "cpu"
	DefaultGPULayers       = -1 // -1 = auto-compute optimal offload from model size vs live VRAM
	DefaultFlashAttn       = true
	DefaultPerfPreset      = "auto"
	DefaultThreadsBatch    = 0
	DefaultBatchSize       = 512
	DefaultUBatchSize      = 512
	DefaultCacheReuse      = 256
	DefaultMmapMode        = "auto"
	DefaultMlock           = false
	DefaultStrataShape     = "q4_lite"
	DefaultStrataAPIKeyEnv = "STRATA_API_KEY"

	SourceHuggingFace  = "huggingface"
	SourceLocalStorage = "local_storage"
	SourceImportedCopy = "imported_copy"

	LocalProfileID   = "local-huggingface"
	LocalProfileName = "Local (llama.cpp)"

	mbBytes = 1024 * 1024
)

var (
	nonSlugRe     = regexp.MustCompile(`[^a-z0-9._-]+`)
	multiDotRe    = regexp.MustCompile(`\.{2,}`)
	multiDashRe   = regexp.MustCompile(`-{2,}`)
	edgePunctRe   = regexp.MustCompile(`^[._-]+|[._-]+$`)
	safeModelIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// LocalConfig is persisted in <GeminiDir>/config/local_llm_config.json.
type LocalConfig struct {
	Port               int           `json:"port"`
	ContextSize        int           `json:"contextSize"`
	Threads            int           `json:"threads"`
	KVCacheQuant       string        `json:"kvCacheQuant"`
	Backend            string        `json:"backend"`
	LiteRTBackend      string        `json:"liteRtBackend"`
	GPULayers          int           `json:"gpuLayers"`
	FlashAttn          bool          `json:"flashAttn"`
	PerfPreset         string        `json:"perfPreset,omitempty"`
	ThreadsBatch       int           `json:"threadsBatch,omitempty"`
	BatchSize          int           `json:"batchSize,omitempty"`
	UBatchSize         int           `json:"ubatchSize,omitempty"`
	FlashAttnMode      string        `json:"flashAttnMode,omitempty"`
	CacheReuse         int           `json:"cacheReuse,omitempty"`
	MmapMode           string        `json:"mmapMode,omitempty"`
	Mlock              bool          `json:"mlock,omitempty"`
	IdleTimeoutSec     int           `json:"idleTimeoutSec"`
	CompactLocalPrompt bool          `json:"compactLocalPrompt"`
	MaxLocalTools      int           `json:"maxLocalTools"`
	ReasoningBudget    int           `json:"reasoningBudget"`
	ActiveModelID      string        `json:"activeModelId"`
	HFToken            string        `json:"hfToken"`
	StrataBaseURL      string        `json:"strataBaseUrl,omitempty"`
	StrataShape        string        `json:"strataShape,omitempty"`
	ExtraScanDirs      []string      `json:"extraScanDirs,omitempty"`
	Models             []ModelRecord `json:"models"`
}

// ModelRecord describes a locally registered .gguf model (managed or zero-copy linked).
type ModelRecord struct {
	ID               string `json:"id"`
	RepoID           string `json:"repoId"`
	Filename         string `json:"filename"`
	DisplayName      string `json:"displayName"`
	FilePath         string `json:"filePath"`
	ExternalPath     string `json:"externalPath,omitempty"`
	Source           string `json:"source"`
	ManagedFile      bool   `json:"managedFile"`
	Format           string `json:"format"`
	Engine           string `json:"engine"`
	TargetLabel      string `json:"targetLabel"`
	SizeBytes        int64  `json:"sizeBytes"`
	SizeMB           int64  `json:"sizeMb"`
	Quantization     string `json:"quantization"`
	SupportsThinking bool   `json:"supportsThinking"`
	SupportsImages   bool   `json:"supportsImages"`
	Disabled         bool   `json:"disabled,omitempty"`
	DownloadedAt     int64  `json:"downloadedAt,omitempty"`
	ImportedAt       int64  `json:"importedAt,omitempty"`
}

// DeviceResources captures host RAM, disk, CPU, and GPU telemetry used for model
// compatibility calculations and Windows Desktop Local AI presentation.
type DeviceResources struct {
	Platform              string   `json:"platform"`
	Arch                  string   `json:"arch"`
	GoArch                string   `json:"goArch"`
	CPUArchLabel          string   `json:"cpuArchLabel"`
	CPUName               string   `json:"cpuName,omitempty"`
	TotalRAMMB            int64    `json:"totalRamMb"`
	AvailRAMMB            int64    `json:"availRamMb"`
	FreeStorageMB         int64    `json:"freeStorageMb"`
	CPUCores              int      `json:"cpuCores"`
	LogicalCores          int      `json:"logicalCores,omitempty"`
	PhysicalCores         int      `json:"physicalCores,omitempty"`
	CPUFeatures           []string `json:"cpuFeatures,omitempty"`
	GPUDetected           bool     `json:"gpuDetected"`
	GPUName               string   `json:"gpuName,omitempty"`
	GPUVendor             string   `json:"gpuVendor,omitempty"`
	GPUVRAMMB             int64    `json:"gpuVramMb,omitempty"`
	VRAMTotalMB           int64    `json:"vramTotalMb,omitempty"`
	VRAMFreeMB            int64    `json:"vramFreeMb,omitempty"`
	VRAMUsedMB            int64    `json:"vramUsedMb,omitempty"`
	CUDADriverVersion     string   `json:"cudaDriverVersion,omitempty"`
	CUDAReady             bool     `json:"cudaReady"`
	VulkanReady           bool     `json:"vulkanReady"`
	OpenCLReady           bool     `json:"openclReady"`
	ROCmReady             bool     `json:"rocmReady,omitempty"`
	SYCLReady             bool     `json:"syclReady,omitempty"`
	RecommendedBackend    string   `json:"recommendedBackend,omitempty"`
	RecommendedGPULayers  int      `json:"recommendedGpuLayers"`
	RecommendedCtxSize    int      `json:"recommendedCtxSize"`
	RecommendedThreads    int      `json:"recommendedThreads"`
	RecommendedBatchSize  int      `json:"recommendedBatchSize"`
	RecommendedUBatchSize int      `json:"recommendedUbatchSize"`
	HardwareSummary       string   `json:"hardwareSummary"`
	NPUDetected           bool     `json:"npuDetected"`
	NPUName               string   `json:"npuName"`
	NPUVendor             string   `json:"npuVendor"`
	NPUKind               string   `json:"npuKind"`
	SOCModel              string   `json:"socModel"`
}

// DeleteResult describes the outcome of removing a local model record.
type DeleteResult struct {
	OK                    bool   `json:"ok"`
	RemovedFromRegistry   bool   `json:"removedFromRegistry"`
	DeletedManagedFile    bool   `json:"deletedManagedFile"`
	PreservedExternalFile bool   `json:"preservedExternalFile"`
	ExternalPath          string `json:"externalPath,omitempty"`
}

// ModelStore provides thread-safe atomic persistence and validation for local
// LLM settings and registered .gguf model files.
type ModelStore struct {
	mu          sync.Mutex
	configFile  string
	modelsDir   string
	defaultPort int
}

// NewModelStore constructs a ModelStore anchored at configFile and modelsDir.
func NewModelStore(configFile, modelsDir string, defaultPort int) *ModelStore {
	if defaultPort < 1024 || defaultPort > 65535 {
		defaultPort = DefaultPort
	}
	return &ModelStore{
		configFile:  configFile,
		modelsDir:   modelsDir,
		defaultPort: defaultPort,
	}
}

// ModelsDir returns the managed models directory (<DataDir>/models), ensuring it exists.
func (s *ModelStore) ModelsDir() string {
	if s.modelsDir != "" {
		_ = os.MkdirAll(s.modelsDir, 0o755)
	}
	return s.modelsDir
}

// DefaultContextSizeForRAM selects a safe default context window based on host RAM.
func DefaultContextSizeForRAM(totalRAMMB int64) int {
	return RecommendedContextSize(DetectGPU(), totalRAMMB)
}

// DefaultThreads chooses a desktop-friendly inference thread count (~physical / half logical cores)
// to avoid SMT contention in llama.cpp.
func DefaultThreads() int {
	procs := runtime.NumCPU()
	t := procs / 2
	if t < 2 {
		t = 2
	}
	if t > 8 {
		t = 8
	}
	return t
}

// ClampGPULayers clamps GPU offload layer count to [-1, 99] (-1 = auto, 0 = CPU only, 99 = full).
func ClampGPULayers(layers int) int {
	if layers < -1 {
		return -1
	}
	if layers > 99 {
		return 99
	}
	return layers
}

// IsValidPerfPreset validates local AI performance preset names.
func IsValidPerfPreset(preset string) bool {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "auto", "fast", "balanced", "low_ram", "quality", "custom":
		return true
	default:
		return false
	}
}

// IsValidFlashAttnMode validates --flash-attn mode strings.
func IsValidFlashAttnMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto", "on", "off":
		return true
	default:
		return false
	}
}

// IsValidMmapMode validates mmap mode strings.
func IsValidMmapMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto", "mmap", "no_mmap":
		return true
	default:
		return false
	}
}

// ClampBatchSize clamps llama-server prompt batch size (-b) to [64, 4096].
func ClampBatchSize(size int) int {
	if size < 64 {
		return 64
	}
	if size > 4096 {
		return 4096
	}
	return size
}

// ClampUBatchSize clamps llama-server micro-batch size (-ub) to [32, 2048] and <= batchSize.
func ClampUBatchSize(size, batchSize int) int {
	safeBatch := ClampBatchSize(batchSize)
	if size < 32 {
		size = 32
	}
	if size > 2048 {
		size = 2048
	}
	if size > safeBatch {
		size = safeBatch
	}
	return size
}

// ClampCacheReuse clamps --cache-reuse chunk token count to [0, 4096].
func ClampCacheReuse(reuse int) int {
	if reuse < 0 {
		return 0
	}
	if reuse > 4096 {
		return 4096
	}
	return reuse
}

// IsSafeModelID validates that modelID cannot escape paths or inject control chars.
func IsSafeModelID(modelID string) bool {
	s := strings.TrimSpace(modelID)
	if s == "" || len(s) > 160 {
		return false
	}
	if strings.Contains(s, "..") || strings.Contains(s, "/") || strings.Contains(s, `\`) || strings.IndexByte(s, 0) >= 0 {
		return false
	}
	return safeModelIDRe.MatchString(s)
}

// MakeLocalModelID derives a safe slug from a Hugging Face repo ID and GGUF filename.
func MakeLocalModelID(repoID, filename string) (string, error) {
	if !ValidateRepoID(repoID) {
		return "", fmt.Errorf("invalid Hugging Face repo ID: %q", repoID)
	}
	if !ValidateGGUFFilename(filename) {
		return "", fmt.Errorf("invalid GGUF filename: %q", filename)
	}
	base := stripGGUFExt(strings.ReplaceAll(strings.TrimSpace(filename), "/", "-"))
	raw := strings.ToLower(strings.TrimSpace(repoID) + "--" + base)
	return sanitizeSlug(raw)
}

// MakeExternalModelID derives a deterministic safe slug for a local filesystem model.
func MakeExternalModelID(canonicalPath, filename string) (string, error) {
	if !isGGUFFilename(filename) {
		return "", fmt.Errorf("unsupported model file (expected .gguf): %q", filename)
	}
	base := stripGGUFExt(strings.TrimSpace(filename))
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(canonicalPath))))
	shortHash := hex.EncodeToString(sum[:])[:8]
	raw := strings.ToLower("local--" + base + "-gguf-" + shortHash)
	return sanitizeSlug(raw)
}

func sanitizeSlug(raw string) (string, error) {
	slug := nonSlugRe.ReplaceAllString(raw, "-")
	slug = multiDotRe.ReplaceAllString(slug, ".")
	slug = multiDashRe.ReplaceAllString(slug, "-")
	slug = edgePunctRe.ReplaceAllString(slug, "")
	if slug == "" || strings.Contains(slug, "..") || strings.Contains(slug, "/") || strings.Contains(slug, `\`) {
		return "", fmt.Errorf("could not derive safe model ID")
	}
	if len(slug) > 140 {
		slug = slug[:140]
		slug = edgePunctRe.ReplaceAllString(slug, "")
	}
	if !IsSafeModelID(slug) {
		return "", fmt.Errorf("derived unsafe model ID %q", slug)
	}
	return slug, nil
}

func isGGUFFilename(name string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), ".gguf")
}

func stripGGUFExt(name string) string {
	trimmed := strings.TrimSpace(name)
	if isGGUFFilename(trimmed) && len(trimmed) > 5 {
		return trimmed[:len(trimmed)-5]
	}
	return trimmed
}

// IsValidGGUFHeader inspects the first 4 bytes of filePath for the "GGUF" magic header.
func IsValidGGUFHeader(filePath string) bool {
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return IsValidGGUFHeaderBytes(hdr[:])
}

// IsValidGGUFHeaderBytes reports whether header starts with the 4-byte "GGUF" magic.
func IsValidGGUFHeaderBytes(header []byte) bool {
	return len(header) >= 4 && header[0] == 'G' && header[1] == 'G' && header[2] == 'U' && header[3] == 'F'
}

// IsValidBackend validates a llama.cpp backend mode string.
func IsValidBackend(backend string) bool {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "cpu", "gpu", "vulkan", "opencl", "cuda", "npu":
		return true
	default:
		return false
	}
}

// IsValidLiteRTBackend validates a LiteRT backend mode string.
func IsValidLiteRTBackend(backend string) bool {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "npu", "gpu", "cpu":
		return true
	default:
		return false
	}
}

// ClampContextSize clamps a context window to safe llama.cpp bounds.
func ClampContextSize(ctx int) int {
	if ctx < 1024 {
		return 1024
	}
	if ctx > 131072 {
		return 131072
	}
	return ctx
}

// ClampReasoningBudget clamps a llama-server reasoning token budget.
func ClampReasoningBudget(budget int) int {
	if budget < -1 {
		return -1
	}
	if budget > 32768 {
		return 32768
	}
	return budget
}

// LoadConfig reads local_llm_config.json and applies defaults/normalization.
func (s *ModelStore) LoadConfig(totalRAMMB int64) LocalConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadConfigLocked(totalRAMMB)
}

func (s *ModelStore) loadConfigLocked(totalRAMMB int64) LocalConfig {
	cfg := s.defaultConfig(totalRAMMB)
	raw, err := os.ReadFile(s.configFile)
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return cfg
	}
	// Preserve desktop defaults if omitted from older local_llm_config.json files.
	var parsed LocalConfig
	parsed.CompactLocalPrompt = true
	parsed.GPULayers = DefaultGPULayers
	parsed.FlashAttn = DefaultFlashAttn
	parsed.PerfPreset = DefaultPerfPreset
	parsed.ThreadsBatch = DefaultThreadsBatch
	parsed.BatchSize = DefaultBatchSize
	parsed.UBatchSize = DefaultUBatchSize
	parsed.CacheReuse = DefaultCacheReuse
	parsed.MmapMode = DefaultMmapMode
	parsed.Mlock = DefaultMlock
	if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
		return cfg
	}
	return s.normalizeConfig(parsed, totalRAMMB)
}

func (s *ModelStore) defaultConfig(totalRAMMB int64) LocalConfig {
	gpu := DetectGPU()
	cpuInfo := DetectCPU()
	recThreads := cpuInfo.RecommendedThreads
	if recThreads <= 0 {
		recThreads = DefaultThreads()
	}
	recBatch, recUBatch := RecommendedBatchSizes(gpu, totalRAMMB)
	return LocalConfig{
		Port:               s.defaultPort,
		ContextSize:        RecommendedContextSize(gpu, totalRAMMB),
		Threads:            recThreads,
		KVCacheQuant:       DefaultKVCacheQuant,
		Backend:            RecommendedBackend(gpu),
		LiteRTBackend:      DefaultLiteRTBackend,
		GPULayers:          DefaultGPULayers,
		FlashAttn:          DefaultFlashAttn,
		PerfPreset:         DefaultPerfPreset,
		ThreadsBatch:       recThreads,
		BatchSize:          recBatch,
		UBatchSize:         recUBatch,
		CacheReuse:         DefaultCacheReuse,
		MmapMode:           DefaultMmapMode,
		Mlock:              DefaultMlock,
		IdleTimeoutSec:     DefaultIdleTimeoutSec,
		CompactLocalPrompt: true,
		MaxLocalTools:      DefaultMaxLocalTools,
		ReasoningBudget:    DefaultReasoningBudget,
		StrataBaseURL:      DefaultStrataBaseURL,
		StrataShape:        DefaultStrataShape,
		Models:             []ModelRecord{},
	}
}

func (s *ModelStore) normalizeConfig(cfg LocalConfig, totalRAMMB int64) LocalConfig {
	if cfg.Port < 1024 || cfg.Port > 65535 {
		cfg.Port = s.defaultPort
	}
	if cfg.ContextSize <= 0 {
		cfg.ContextSize = DefaultContextSizeForRAM(totalRAMMB)
	}
	cfg.ContextSize = ClampContextSize(cfg.ContextSize)

	if cfg.Threads <= 0 {
		if rec := DetectCPU().RecommendedThreads; rec > 0 {
			cfg.Threads = rec
		} else {
			cfg.Threads = DefaultThreads()
		}
	}
	if cfg.Threads > 32 {
		cfg.Threads = 32
	}
	if cfg.ThreadsBatch < 0 {
		cfg.ThreadsBatch = DefaultThreadsBatch
	}
	if cfg.ThreadsBatch > 32 {
		cfg.ThreadsBatch = 32
	}
	cfg.BatchSize = ClampBatchSize(cfg.BatchSize)
	cfg.UBatchSize = ClampUBatchSize(cfg.UBatchSize, cfg.BatchSize)
	cfg.CacheReuse = ClampCacheReuse(cfg.CacheReuse)
	if cfg.IdleTimeoutSec < 0 {
		cfg.IdleTimeoutSec = 0
	}
	if cfg.MaxLocalTools <= 0 {
		cfg.MaxLocalTools = DefaultMaxLocalTools
	}
	if cfg.MaxLocalTools < 4 {
		cfg.MaxLocalTools = 4
	}
	if cfg.MaxLocalTools > 128 {
		cfg.MaxLocalTools = 128
	}
	cfg.ReasoningBudget = ClampReasoningBudget(cfg.ReasoningBudget)

	cfg.PerfPreset = strings.ToLower(strings.TrimSpace(cfg.PerfPreset))
	if !IsValidPerfPreset(cfg.PerfPreset) {
		cfg.PerfPreset = DefaultPerfPreset
	}
	cfg.FlashAttnMode = strings.ToLower(strings.TrimSpace(cfg.FlashAttnMode))
	if cfg.FlashAttnMode == "" {
		if cfg.FlashAttn {
			cfg.FlashAttnMode = "on"
		} else {
			cfg.FlashAttnMode = "off"
		}
	} else if !IsValidFlashAttnMode(cfg.FlashAttnMode) {
		if cfg.FlashAttn {
			cfg.FlashAttnMode = "on"
		} else {
			cfg.FlashAttnMode = "off"
		}
	} else {
		cfg.FlashAttn = cfg.FlashAttnMode != "off"
	}
	cfg.MmapMode = strings.ToLower(strings.TrimSpace(cfg.MmapMode))
	if !IsValidMmapMode(cfg.MmapMode) {
		cfg.MmapMode = DefaultMmapMode
	}

	cfg.Backend = strings.ToLower(strings.TrimSpace(cfg.Backend))
	if !IsValidBackend(cfg.Backend) {
		cfg.Backend = RecommendedBackend(DetectGPU())
	}
	cfg.GPULayers = ClampGPULayers(cfg.GPULayers)
	cfg.LiteRTBackend = strings.ToLower(strings.TrimSpace(cfg.LiteRTBackend))
	if !IsValidLiteRTBackend(cfg.LiteRTBackend) {
		cfg.LiteRTBackend = DefaultLiteRTBackend
	}
	cfg.KVCacheQuant = strings.ToLower(strings.TrimSpace(cfg.KVCacheQuant))
	if cfg.KVCacheQuant != "f16" && cfg.KVCacheQuant != "q8_0" && cfg.KVCacheQuant != "q4_0" {
		cfg.KVCacheQuant = DefaultKVCacheQuant
	}
	cfg.ActiveModelID = strings.TrimSpace(cfg.ActiveModelID)
	if cfg.ActiveModelID != "" && !IsSafeModelID(cfg.ActiveModelID) {
		cfg.ActiveModelID = ""
	}
	cfg.HFToken = strings.TrimSpace(cfg.HFToken)
	cfg.StrataBaseURL = SanitizeStrataBaseURL(cfg.StrataBaseURL)
	cfg.StrataShape = NormalizeStrataShape(cfg.StrataShape)
	if cfg.Models == nil {
		cfg.Models = []ModelRecord{}
	}
	return cfg
}

// SaveConfig normalizes and atomically persists local_llm_config.json with secret ACLs.
func (s *ModelStore) SaveConfig(cfg LocalConfig, totalRAMMB int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveConfigLocked(cfg, totalRAMMB)
}

func (s *ModelStore) saveConfigLocked(cfg LocalConfig, totalRAMMB int64) error {
	norm := s.normalizeConfig(cfg, totalRAMMB)
	data, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal local llm config: %w", err)
	}
	data = append(data, '\n')
	return config.WriteSecretFileAtomic(s.configFile, data)
}

// UpdateSettings applies a JSON patch map (preserving hfToken on blank unless
// clearHfToken=true) and returns the previous and updated configs.
func (s *ModelStore) UpdateSettings(patch map[string]any, totalRAMMB int64) (prev LocalConfig, updated LocalConfig, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prev = s.loadConfigLocked(totalRAMMB)
	next := prev
	next.Models = append([]ModelRecord(nil), prev.Models...)
	next.ExtraScanDirs = append([]string(nil), prev.ExtraScanDirs...)

	if v, ok := mapInt(patch, "port"); ok {
		next.Port = v
	}
	if v, ok := mapInt(patch, "contextSize"); ok {
		next.ContextSize = v
	}
	if v, ok := mapInt(patch, "threads"); ok {
		next.Threads = v
	}
	if v, ok := mapString(patch, "kvCacheQuant"); ok {
		next.KVCacheQuant = v
	}
	if v, ok := mapString(patch, "backend"); ok {
		next.Backend = v
	}
	if v, ok := mapInt(patch, "gpuLayers"); ok {
		next.GPULayers = v
	}
	if v, ok := mapBool(patch, "flashAttn"); ok {
		next.FlashAttn = v
		hasModePatch := false
		if ms, okS := mapString(patch, "flashAttnMode"); okS && IsValidFlashAttnMode(ms) {
			hasModePatch = true
		}
		if !hasModePatch {
			next.FlashAttnMode = "on"
			if !v {
				next.FlashAttnMode = "off"
			}
		}
	}
	if v, ok := mapString(patch, "perfPreset"); ok {
		next.PerfPreset = v
	}
	if v, ok := mapInt(patch, "threadsBatch"); ok {
		next.ThreadsBatch = v
	}
	if v, ok := mapInt(patch, "batchSize"); ok {
		next.BatchSize = v
	}
	if v, ok := mapInt(patch, "ubatchSize"); ok {
		next.UBatchSize = v
	}
	if v, ok := mapInt(patch, "cacheReuse"); ok {
		next.CacheReuse = v
	}
	if v, ok := mapString(patch, "flashAttnMode"); ok && IsValidFlashAttnMode(v) {
		next.FlashAttnMode = v
		next.FlashAttn = strings.ToLower(strings.TrimSpace(v)) != "off"
	}
	if v, ok := mapString(patch, "mmapMode"); ok {
		next.MmapMode = v
	}
	if v, ok := mapBool(patch, "mlock"); ok {
		next.Mlock = v
	}
	if v, ok := mapString(patch, "liteRtBackend"); ok {
		next.LiteRTBackend = v
	}
	if v, ok := mapInt(patch, "idleTimeoutSec"); ok {
		next.IdleTimeoutSec = v
	}
	if v, ok := mapBool(patch, "compactLocalPrompt"); ok {
		next.CompactLocalPrompt = v
	}
	if v, ok := mapInt(patch, "maxLocalTools"); ok {
		next.MaxLocalTools = v
	}
	if v, ok := mapInt(patch, "reasoningBudget"); ok {
		next.ReasoningBudget = v
	}
	if v, ok := mapString(patch, "activeModelId"); ok {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || IsSafeModelID(trimmed) {
			next.ActiveModelID = trimmed
		}
	}
	if clearTok, ok := mapBool(patch, "clearHfToken"); ok && clearTok {
		next.HFToken = ""
	} else if rawTok, ok := mapString(patch, "hfToken"); ok {
		cand := strings.TrimSpace(rawTok)
		if cand != "" && isSafeHeaderValue(cand) {
			next.HFToken = cand
		}
	}
	if v, ok := mapString(patch, "strataBaseUrl"); ok {
		next.StrataBaseURL = SanitizeStrataBaseURL(v)
	}
	if v, ok := mapString(patch, "strataShape"); ok {
		next.StrataShape = NormalizeStrataShape(v)
	}
	if rawDirs, exists := patch["extraScanDirs"]; exists {
		if arr, ok := rawDirs.([]any); ok {
			dirs := make([]string, 0, len(arr))
			for _, item := range arr {
				if str, ok := item.(string); ok {
					if clean := strings.TrimSpace(str); clean != "" {
						dirs = append(dirs, clean)
					}
				}
			}
			next.ExtraScanDirs = dirs
		}
	}

	if err = s.saveConfigLocked(next, totalRAMMB); err != nil {
		return prev, prev, err
	}
	updated = s.loadConfigLocked(totalRAMMB)
	return prev, updated, nil
}

// RedactedSettingsMap produces the UI-facing settings object without ever
// exposing the raw hfToken secret.
func RedactedSettingsMap(cfg LocalConfig) map[string]any {
	out := map[string]any{
		"port":               cfg.Port,
		"contextSize":        cfg.ContextSize,
		"threads":            cfg.Threads,
		"kvCacheQuant":       cfg.KVCacheQuant,
		"backend":            cfg.Backend,
		"gpuLayers":          cfg.GPULayers,
		"flashAttn":          cfg.FlashAttn,
		"perfPreset":         cfg.PerfPreset,
		"threadsBatch":       cfg.ThreadsBatch,
		"batchSize":          cfg.BatchSize,
		"ubatchSize":         cfg.UBatchSize,
		"flashAttnMode":      cfg.FlashAttnMode,
		"cacheReuse":         cfg.CacheReuse,
		"mmapMode":           cfg.MmapMode,
		"mlock":              cfg.Mlock,
		"liteRtBackend":      cfg.LiteRTBackend,
		"idleTimeoutSec":     cfg.IdleTimeoutSec,
		"compactLocalPrompt": cfg.CompactLocalPrompt,
		"maxLocalTools":      cfg.MaxLocalTools,
		"reasoningBudget":    cfg.ReasoningBudget,
		"activeModelId":      cfg.ActiveModelID,
		"strataBaseUrl":      SanitizeStrataBaseURL(cfg.StrataBaseURL),
		"strataShape":        NormalizeStrataShape(cfg.StrataShape),
		"hasHfToken":         strings.TrimSpace(cfg.HFToken) != "",
	}
	if len(cfg.ExtraScanDirs) > 0 {
		out["extraScanDirs"] = append([]string(nil), cfg.ExtraScanDirs...)
	}
	return out
}

// SanitizeStrataBaseURL validates a user-supplied Strata endpoint URL and falls
// back to DefaultStrataBaseURL for blank or unsafe URLs. Only http/https URLs
// without embedded credentials are accepted.
func SanitizeStrataBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || len(trimmed) > 512 {
		return DefaultStrataBaseURL
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return DefaultStrataBaseURL
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return DefaultStrataBaseURL
	}
	if strings.ContainsAny(trimmed, "\r\n\t ") {
		return DefaultStrataBaseURL
	}
	return trimmed
}

// ManagedModelPath returns the canonical path inside ModelsDir for modelID.
func (s *ModelStore) ManagedModelPath(modelID string) (string, error) {
	if !IsSafeModelID(modelID) {
		return "", fmt.Errorf("unsafe modelId: %q", modelID)
	}
	return filepath.Join(s.ModelsDir(), strings.TrimSpace(modelID)+".gguf"), nil
}

// ResolveModelFile locates the on-disk .gguf file for rec, returning "" if missing.
func (s *ModelStore) ResolveModelFile(rec ModelRecord) string {
	if !IsSafeModelID(rec.ID) {
		return ""
	}
	if isExternalLinked(rec) {
		p := strings.TrimSpace(rec.ExternalPath)
		if p == "" {
			p = strings.TrimSpace(rec.FilePath)
		}
		if p == "" {
			return ""
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
		return ""
	}
	managed, err := s.ManagedModelPath(rec.ID)
	if err == nil {
		if info, sErr := os.Stat(managed); sErr == nil && !info.IsDir() && info.Size() > 0 {
			return managed
		}
	}
	if p := strings.TrimSpace(rec.FilePath); p != "" {
		if info, sErr := os.Stat(p); sErr == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
	}
	return ""
}

func isExternalLinked(rec ModelRecord) bool {
	src := strings.ToLower(strings.TrimSpace(rec.Source))
	if src == SourceLocalStorage {
		return true
	}
	return !rec.ManagedFile && src != SourceHuggingFace && src != SourceImportedCopy
}

// ListValidModels returns all registered models whose backing .gguf file still
// exists on disk, refreshing live file sizes.
func (s *ModelStore) ListValidModels(totalRAMMB int64) []ModelRecord {
	cfg := s.LoadConfig(totalRAMMB)
	out := make([]ModelRecord, 0, len(cfg.Models))
	for _, rec := range cfg.Models {
		if !IsSafeModelID(rec.ID) {
			continue
		}
		filePath := s.ResolveModelFile(rec)
		if filePath == "" {
			continue
		}
		info, err := os.Stat(filePath)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		cp := rec
		cp.FilePath = filePath
		cp.Format = "gguf"
		cp.Engine = "llama.cpp"
		if cp.TargetLabel == "" {
			cp.TargetLabel = "GGUF"
		}
		linked := isExternalLinked(cp)
		cp.ManagedFile = !linked
		if cp.Source == "" {
			if linked {
				cp.Source = SourceLocalStorage
			} else {
				cp.Source = SourceHuggingFace
			}
		}
		cp.SizeBytes = info.Size()
		cp.SizeMB = bytesToMB(info.Size())
		out = append(out, cp)
	}
	return out
}

// FindModel looks up a registered, on-disk model by ID.
func (s *ModelStore) FindModel(modelID string, totalRAMMB int64) (ModelRecord, bool) {
	if !IsSafeModelID(modelID) {
		return ModelRecord{}, false
	}
	clean := strings.TrimSpace(modelID)
	for _, m := range s.ListValidModels(totalRAMMB) {
		if m.ID == clean {
			return m, true
		}
	}
	return ModelRecord{}, false
}

// UpsertModel adds or replaces a model record in local_llm_config.json.
func (s *ModelStore) UpsertModel(rec ModelRecord, totalRAMMB int64) error {
	if !IsSafeModelID(rec.ID) {
		return fmt.Errorf("unsafe modelId: %q", rec.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.loadConfigLocked(totalRAMMB)
	replaced := false
	nextModels := make([]ModelRecord, 0, len(cfg.Models)+1)
	for _, m := range cfg.Models {
		if m.ID == rec.ID {
			nextModels = append(nextModels, rec)
			replaced = true
		} else {
			nextModels = append(nextModels, m)
		}
	}
	if !replaced {
		nextModels = append(nextModels, rec)
	}
	cfg.Models = nextModels
	if strings.TrimSpace(cfg.ActiveModelID) == "" {
		cfg.ActiveModelID = rec.ID
	}
	return s.saveConfigLocked(cfg, totalRAMMB)
}

// ImportLocalModelPath registers an existing .gguf file on disk zero-copy
// (without copying multi-GB weights) after validating its extension and GGUF header.
func (s *ModelStore) ImportLocalModelPath(filePath string, copyIntoManaged bool, totalRAMMB int64) (ModelRecord, bool, error) {
	raw := strings.TrimSpace(filePath)
	if raw == "" {
		return ModelRecord{}, false, fmt.Errorf("model file path is empty")
	}
	absPath, err := filepath.Abs(raw)
	if err != nil {
		return ModelRecord{}, false, fmt.Errorf("resolve path: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(absPath); evalErr == nil && resolved != "" {
		absPath = resolved
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return ModelRecord{}, false, fmt.Errorf("model file not found: %s", raw)
	}
	if info.Size() <= 0 {
		return ModelRecord{}, false, fmt.Errorf("model file is empty: %s", filepath.Base(absPath))
	}
	name := filepath.Base(absPath)
	if !isGGUFFilename(name) {
		return ModelRecord{}, false, fmt.Errorf("unsupported file type %q (expected .gguf)", name)
	}
	if !IsValidGGUFHeader(absPath) {
		return ModelRecord{}, false, fmt.Errorf("file %q failed GGUF header validation (missing GGUF magic)", name)
	}

	modelID, err := MakeExternalModelID(absPath, name)
	if err != nil {
		return ModelRecord{}, false, err
	}

	displayName := stripGGUFExt(name)
	linkedZeroCopy := !copyIntoManaged
	finalPath := absPath
	source := SourceLocalStorage
	managedFile := false
	externalPath := absPath

	if copyIntoManaged {
		managedTarget, mErr := s.ManagedModelPath(modelID)
		if mErr != nil {
			return ModelRecord{}, false, mErr
		}
		if err := copyFileAtomic(absPath, managedTarget); err != nil {
			return ModelRecord{}, false, fmt.Errorf("copy model into managed storage: %w", err)
		}
		finalPath = managedTarget
		source = SourceImportedCopy
		managedFile = true
		externalPath = ""
	}

	rec := ModelRecord{
		ID:               modelID,
		RepoID:           "local-storage",
		Filename:         name,
		DisplayName:      displayName,
		FilePath:         finalPath,
		ExternalPath:     externalPath,
		Source:           source,
		ManagedFile:      managedFile,
		Format:           "gguf",
		Engine:           "llama.cpp",
		TargetLabel:      "GGUF",
		SizeBytes:        info.Size(),
		SizeMB:           bytesToMB(info.Size()),
		Quantization:     ExtractQuantizationTag(name),
		SupportsThinking: InferThinkingSupport(displayName, name),
		SupportsImages:   InferVisionSupport(displayName, name),
		ImportedAt:       time.Now().UnixMilli(),
	}
	if copyIntoManaged {
		rec.RepoID = "imported"
	}

	if err := s.UpsertModel(rec, totalRAMMB); err != nil {
		return ModelRecord{}, false, err
	}
	return rec, linkedZeroCopy, nil
}

// SetModelEnabled toggles whether a registered local model is enabled for BYOK
// routing & chat model picker display, persisting the change atomically.
func (s *ModelStore) SetModelEnabled(modelID string, enabled bool, totalRAMMB int64) (ModelRecord, bool, error) {
	cleanID := strings.TrimSpace(modelID)
	if !IsSafeModelID(cleanID) {
		return ModelRecord{}, false, fmt.Errorf("unsafe modelId: %q", modelID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.loadConfigLocked(totalRAMMB)
	found := false
	var updated ModelRecord
	for i := range cfg.Models {
		if cfg.Models[i].ID == cleanID {
			cfg.Models[i].Disabled = !enabled
			updated = cfg.Models[i]
			found = true
			break
		}
	}
	if !found {
		return ModelRecord{}, false, nil
	}
	if err := s.saveConfigLocked(cfg, totalRAMMB); err != nil {
		return ModelRecord{}, false, err
	}
	return updated, true, nil
}

// DeleteModel removes modelID from the registry and deletes backing files ONLY
// for app-managed files strictly inside ModelsDir (never deleting zero-copy
// externally linked user files).
func (s *ModelStore) DeleteModel(modelID string, totalRAMMB int64) DeleteResult {
	if !IsSafeModelID(modelID) {
		return DeleteResult{}
	}
	cleanID := strings.TrimSpace(modelID)

	var existing *ModelRecord
	removed := false

	s.mu.Lock()
	cfg := s.loadConfigLocked(totalRAMMB)
	nextModels := make([]ModelRecord, 0, len(cfg.Models))
	nextActive := ""
	for _, m := range cfg.Models {
		if m.ID == cleanID {
			cp := m
			existing = &cp
			removed = true
		} else {
			nextModels = append(nextModels, m)
			if nextActive == "" {
				nextActive = m.ID
			}
		}
	}
	cfg.Models = nextModels
	if cfg.ActiveModelID == cleanID {
		cfg.ActiveModelID = nextActive
	}
	_ = s.saveConfigLocked(cfg, totalRAMMB)
	s.mu.Unlock()

	if existing != nil && isExternalLinked(*existing) {
		extPath := strings.TrimSpace(existing.ExternalPath)
		if extPath == "" {
			extPath = strings.TrimSpace(existing.FilePath)
		}
		return DeleteResult{
			OK:                    removed,
			RemovedFromRegistry:   removed,
			DeletedManagedFile:    false,
			PreservedExternalFile: true,
			ExternalPath:          extPath,
		}
	}

	deletedAny := false
	if managedPath, err := s.ManagedModelPath(cleanID); err == nil {
		if safeDeleteManagedChild(s.ModelsDir(), managedPath) {
			deletedAny = true
		}
		if safeDeleteManagedChild(s.ModelsDir(), managedPath+".part") {
			deletedAny = true
		}
	}

	return DeleteResult{
		OK:                    deletedAny || removed,
		RemovedFromRegistry:   removed,
		DeletedManagedFile:    deletedAny,
		PreservedExternalFile: false,
	}
}

func safeDeleteManagedChild(modelsDir, candidate string) bool {
	linfo, err := os.Lstat(candidate)
	if err != nil {
		return false
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	absBase, err := filepath.Abs(modelsDir)
	if err != nil {
		return false
	}
	absCand, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absBase, absCand)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return false
	}
	return os.Remove(absCand) == nil
}

func copyFileAtomic(srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmpPath := fmt.Sprintf("%s.tmp.%d", dstPath, time.Now().UnixNano())
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	_ = os.Remove(dstPath)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// EstimateKVCacheMB mirrors LocalLlmManager.estimateKvCacheMb.
func EstimateKVCacheMB(modelSizeBytes int64, ctxSize int, kvCacheQuant string) int64 {
	safeCtx := float64(maxInt(1024, ctxSize))
	modelMB := float64(bytesToMB(modelSizeBytes))
	kbPerTokF16 := 88.0 + math.Min(200.0, modelMB*0.028)
	quantRatio := 0.53125
	switch strings.ToLower(strings.TrimSpace(kvCacheQuant)) {
	case "f16":
		quantRatio = 1.0
	case "q4_0":
		quantRatio = 0.28125
	}
	kvMB := math.Round((kbPerTokF16 * quantRatio * safeCtx) / 1024.0)
	if kvMB < 16 {
		return 16
	}
	return int64(kvMB)
}

// EstimateRequiredRAMMB mirrors LocalLlmManager.estimateRequiredRamMb.
func EstimateRequiredRAMMB(modelSizeBytes int64, ctxSize int, kvCacheQuant string) int64 {
	modelMB := bytesToMB(modelSizeBytes)
	weightsMB := int64(math.Round(float64(modelMB) * 1.05))
	kvMB := EstimateKVCacheMB(modelSizeBytes, ctxSize, kvCacheQuant)
	return weightsMB + kvMB + 350
}

// ComputeCompatibility mirrors HuggingFaceCatalog.computeCompatibility.
func ComputeCompatibility(fileBytes, totalRAMMB, availRAMMB, freeStorageMB int64) map[string]any {
	ctxSize := DefaultContextSizeForRAM(totalRAMMB)
	fileMB := bytesToMB(fileBytes)
	kvCacheMB := EstimateKVCacheMB(fileBytes, ctxSize, DefaultKVCacheQuant)
	estimatedRAMMB := EstimateRequiredRAMMB(fileBytes, ctxSize, DefaultKVCacheQuant)
	requiredStorageMB := fileMB + 512
	storageOK := freeStorageMB <= 0 || freeStorageMB >= requiredStorageMB

	var availHardCeiling int64 = math.MaxInt64
	if availRAMMB > 0 {
		a := availRAMMB + 1024
		b := int64(math.Round(float64(availRAMMB) * 1.45))
		if b > a {
			availHardCeiling = b
		} else {
			availHardCeiling = a
		}
	}

	level := "compatible"
	warning := ""
	switch {
	case !storageOK:
		level = "too_large"
		warning = fmt.Sprintf("Not enough free storage (need ~%d MB, have %d MB).", requiredStorageMB, freeStorageMB)
	case totalRAMMB > 0 && estimatedRAMMB > int64(float64(totalRAMMB)*0.72):
		level = "too_large"
		warning = fmt.Sprintf("Estimated RAM (~%d MB incl. %d MB KV @%d) exceeds safe capacity for %d MB RAM.", estimatedRAMMB, kvCacheMB, ctxSize, totalRAMMB)
	case availRAMMB > 0 && estimatedRAMMB > availHardCeiling:
		level = "too_large"
		warning = fmt.Sprintf("Estimated RAM (~%d MB incl. %d MB KV @%d) exceeds available RAM (%d MB).", estimatedRAMMB, kvCacheMB, ctxSize, availRAMMB)
	case (totalRAMMB > 0 && estimatedRAMMB > int64(float64(totalRAMMB)*0.55)) || (availRAMMB > 0 && estimatedRAMMB > availRAMMB):
		level = "tight"
		warning = fmt.Sprintf("Memory will be tight (~%d MB incl. %d MB KV @%d). Close background apps or lower context size.", estimatedRAMMB, kvCacheMB, ctxSize)
	}

	return map[string]any{
		"level":          level,
		"estimatedRamMb": estimatedRAMMB,
		"kvCacheMb":      kvCacheMB,
		"contextSize":    ctxSize,
		"storageOk":      storageOK,
		"warning":        warning,
	}
}

func bytesToMB(b int64) int64 {
	if b <= 0 {
		return 1
	}
	mb := (b + mbBytes - 1) / mbBytes
	if mb < 1 {
		return 1
	}
	return mb
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func isSafeHeaderValue(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] == '\r' || v[i] == '\n' || v[i] == 0 {
			return false
		}
	}
	return true
}

func redactSecret(msg, secret, fallback string) string {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return fallback
	}
	s := strings.TrimSpace(secret)
	if s != "" {
		trimmed = strings.ReplaceAll(trimmed, s, "[REDACTED]")
	}
	return trimmed
}

func mapInt(m map[string]any, key string) (int, bool) {
	v, exists := m[key]
	if !exists || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func mapString(m map[string]any, key string) (string, bool) {
	v, exists := m[key]
	if !exists || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func mapBool(m map[string]any, key string) (bool, bool) {
	v, exists := m[key]
	if !exists || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}
