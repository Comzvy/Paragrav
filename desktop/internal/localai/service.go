package localai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

var _ contracts.LocalAIService = (*Service)(nil)

const (
	defaultServerStartTimeout = 60 * time.Second
	maxLlamaLogFileBytes      = 2 * 1024 * 1024
	recentLogTailBytes        = 16 * 1024
	idleCheckInterval         = 30 * time.Second
)

// Options configures a LocalAIService instance.
type Options struct {
	Paths                        *config.Paths
	Ports                        config.PortPlan
	Gateway                      contracts.GatewayService
	Events                       contracts.EventPublisher
	Win32                        contracts.Win32Host
	HFBaseURL                    string
	GitHubAPIBaseURL             string
	OllamaBaseURL                string
	StrataBaseURL                string
	StrataBinaryOverride         string
	StrataAPIKey                 string
	HTTPClient                   *http.Client
	AllowInsecureDownloadForTest bool
	LlamaServerBinaryOverride    string
	DefaultScanDirsOverride      []string
	ServerStartTimeout           time.Duration
}

type activeDownload struct {
	cancel   context.CancelFunc
	snapshot map[string]any
}

type managedLlamaServer struct {
	cmd  *exec.Cmd
	job  *processJob
	done chan struct{}
	mu   sync.Mutex
	dead bool
}

func (m *managedLlamaServer) isAlive() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.dead
}

type cachedLlamaFlagCaps struct {
	path    string
	size    int64
	modTime int64
	caps    LlamaFlagCaps
}

// Service implements contracts.LocalAIService for Windows Desktop:
// discovering llama-server.exe / Ollama, managing local .gguf files,
// searching/downloading from Hugging Face, installing official CUDA/Vulkan
// llama.cpp binaries, supervising llama-server.exe, and synchronizing the
// `local-huggingface` BYOK profile.
type Service struct {
	opts            Options
	store           *ModelStore
	hf              *HFClient
	installer       *RuntimeInstaller
	strataInstaller *StrataInstaller
	httpClient      *http.Client

	dlMu               sync.Mutex
	downloads          map[string]*activeDownload
	lastDownloadResult map[string]any

	capsMu    sync.Mutex
	capsCache cachedLlamaFlagCaps

	srvMu               sync.Mutex
	proc                *managedLlamaServer
	starting            atomic.Bool
	startDoneCh         chan struct{}
	installing          atomic.Bool
	installMu           sync.Mutex
	installCancel       context.CancelFunc
	installStatus       map[string]any
	serverState         string // stopped | starting | running | error
	loadedModelID       string
	loadedEngine        string
	loadedFormat        string
	loadedBackend       string
	requestedBackend    string
	activeDevice        string
	activePort          int
	effectiveCtxSize    int
	requestedCtxSize    int
	loadedThreads       int
	loadedThreadsBatch  int
	loadedBatchSize     int
	loadedUBatchSize    int
	loadedFlashAttnMode string
	loadedCacheReuse    int
	loadedKVQuant       string
	loadedGPULayers     int
	requestedGPULayers  int
	loadedFlashAttn     bool
	loadedMmapMode      string
	loadedMlock         bool
	loadedReasoningBudg int
	lastError           string
	lastActivityMs      int64
	startedAtMs         int64
	inFlightRequests    atomic.Int64
	idleStopCh          chan struct{}

	logMu       sync.Mutex
	recentLogs  []string
	logFile     string
	logHandle   *os.File
	logFileSize int64

	strataInstalling    atomic.Bool
	strataInstallMu     sync.Mutex
	strataInstallCancel context.CancelFunc
	strataInstallStatus map[string]any
	strataSrvMu         sync.Mutex
	strataProc          *managedLlamaServer
	strataActivePort    int
	strataLoadedShape   string
	strataServerState   string
	strataLastError     string
}

// NewService constructs a LocalAIService backed by isolated desktop paths.
func NewService(opts Options) *Service {
	if opts.ServerStartTimeout <= 0 {
		opts.ServerStartTimeout = defaultServerStartTimeout
	}
	cfgFile := ""
	modelsDir := ""
	logFile := ""
	if opts.Paths != nil {
		cfgFile = opts.Paths.LocalLLMConfigFile
		modelsDir = opts.Paths.ModelsDir
		logFile = filepath.Join(opts.Paths.LogsDir, "llama-server.log")
	}
	port := opts.Ports.LocalAIPort
	if port < 1024 || port > 65535 {
		port = DefaultPort
	}

	loopbackClient := opts.HTTPClient
	if loopbackClient == nil {
		loopbackClient = &http.Client{
			Timeout:   2 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		}
	}

	return &Service{
		opts:  opts,
		store: NewModelStore(cfgFile, modelsDir, port),
		hf: &HFClient{
			BaseURL:                opts.HFBaseURL,
			HTTPClient:             opts.HTTPClient,
			AllowInsecureRedirects: opts.AllowInsecureDownloadForTest,
		},
		installer: &RuntimeInstaller{
			GitHubAPIBase:          opts.GitHubAPIBaseURL,
			HTTPClient:             opts.HTTPClient,
			AllowInsecureDownloads: opts.AllowInsecureDownloadForTest,
		},
		strataInstaller: &StrataInstaller{
			GitHubAPIBase:          opts.GitHubAPIBaseURL,
			HTTPClient:             opts.HTTPClient,
			AllowInsecureDownloads: opts.AllowInsecureDownloadForTest,
		},
		httpClient:        loopbackClient,
		downloads:         make(map[string]*activeDownload),
		serverState:       "stopped",
		strataServerState: "stopped",
		activePort:        port,
		logFile:           logFile,
	}
}

// Store returns the underlying ModelStore (useful for tests and inspection).
func (s *Service) Store() *ModelStore { return s.store }

// DiscoverRuntimes probes installed llama-server.exe, ollama.exe, running Ollama,
// and headless Strata binaries/server.
func (s *Service) DiscoverRuntimes(ctx context.Context) RuntimeDiscovery {
	return DiscoverRuntimesFull(
		ctx,
		s.opts.LlamaServerBinaryOverride,
		s.opts.StrataBinaryOverride,
		s.opts.Paths,
		s.opts.OllamaBaseURL,
		s.effectiveStrataBaseURL(),
		s.strataAPIKey(),
		s.httpClient,
	)
}

func (s *Service) readDeviceResources() (DeviceResources, GPUInfo) {
	arch := desktopArchLabel()
	gpu := DetectGPU()
	cpuInfo := DetectCPU()
	cores := maxInt(1, runtime.NumCPU())
	logicalCores := cpuInfo.LogicalCores
	if logicalCores <= 0 {
		logicalCores = cores
	}
	physicalCores := cpuInfo.PhysicalCores
	if physicalCores <= 0 {
		physicalCores = maxInt(1, cores/2)
	}
	recThreads := cpuInfo.RecommendedThreads
	if recThreads <= 0 {
		recThreads = computeRecommendedCPUThreads(logicalCores, physicalCores)
	}
	vramTotal := gpu.VRAMTotalMB
	if vramTotal <= 0 {
		vramTotal = gpu.VRAMMB
	}
	var totalRAMMB int64
	dev := DeviceResources{
		Platform:          runtime.GOOS,
		Arch:              arch,
		GoArch:            runtime.GOARCH,
		CPUArchLabel:      arch + " CPU",
		CPUName:           cpuInfo.Name,
		CPUCores:          cores,
		LogicalCores:      logicalCores,
		PhysicalCores:     physicalCores,
		CPUFeatures:       append([]string(nil), cpuInfo.Features...),
		GPUDetected:       gpu.Detected,
		GPUName:           gpu.Name,
		GPUVendor:         gpu.Vendor,
		GPUVRAMMB:         vramTotal,
		VRAMTotalMB:       vramTotal,
		VRAMFreeMB:        gpu.VRAMFreeMB,
		VRAMUsedMB:        gpu.VRAMUsedMB,
		CUDADriverVersion: gpu.CUDADriverVersion,
		CUDAReady:         gpu.CUDA,
		VulkanReady:       gpu.Vulkan,
		OpenCLReady:       gpu.OpenCL,
		ROCmReady:         gpu.ROCm,
		SYCLReady:         gpu.SYCL,
		NPUDetected:       false,
		NPUName:           "",
		NPUVendor:         "",
		NPUKind:           "none",
	}
	if s.opts.Win32 != nil {
		storagePath := ""
		if s.opts.Paths != nil {
			storagePath = s.opts.Paths.ModelsDir
		}
		snap := s.opts.Win32.SystemInfo(storagePath)
		if snap.TotalRAMMB > 0 {
			dev.TotalRAMMB = snap.TotalRAMMB
			totalRAMMB = snap.TotalRAMMB
		}
		if snap.AvailRAMMB > 0 {
			dev.AvailRAMMB = snap.AvailRAMMB
		} else if snap.MemoryFreeMB > 0 {
			dev.AvailRAMMB = snap.MemoryFreeMB
		}
		if snap.StorageFreeMB > 0 {
			dev.FreeStorageMB = snap.StorageFreeMB
		}
		if snap.CPUCores > 0 {
			dev.CPUCores = snap.CPUCores
		}
	}
	recBatch, recUbatch := RecommendedBatchSizes(gpu, totalRAMMB)
	dev.RecommendedBackend = RecommendedBackend(gpu)
	dev.RecommendedCtxSize = RecommendedContextSize(gpu, dev.TotalRAMMB)
	dev.RecommendedGPULayers = RecommendedGPULayers(0, gpu)
	dev.RecommendedThreads = recThreads
	dev.RecommendedBatchSize = recBatch
	dev.RecommendedUBatchSize = recUbatch
	cpuLabel := arch
	if totalRAMMB > 0 && dev.PhysicalCores > 0 {
		cpuLabel = fmt.Sprintf("%dP/%dT %s", dev.PhysicalCores, dev.LogicalCores, arch)
	}
	if gpu.Detected && gpu.Name != "" {
		dev.HardwareSummary = fmt.Sprintf("Windows %s · %s cores · %s", arch, cpuLabel, gpu.StatusMessage)
	} else {
		dev.HardwareSummary = fmt.Sprintf("Windows %s · %s · %s CPU", arch, cpuLabel, arch)
	}
	return dev, gpu
}

// GetStateJSON returns the complete Local AI state JSON consumed by web/src/patches/ai_models_menu/local_hf.js
// and Windows Desktop ergonomics overlays.
func (s *Service) GetStateJSON(ctx context.Context) string {
	dev, gpu := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	models := s.store.ListValidModels(dev.TotalRAMMB)
	rtDisc := s.DiscoverRuntimes(ctx)

	// Estimate recommended GPU layers using the active (or largest local) GGUF model size.
	var refModelBytes int64
	for _, m := range models {
		if cfg.ActiveModelID != "" && m.ID == cfg.ActiveModelID {
			refModelBytes = m.SizeBytes
			break
		}
		if m.SizeBytes > refModelBytes {
			refModelBytes = m.SizeBytes
		}
	}
	recGPULayers := RecommendedGPULayers(refModelBytes, gpu)
	recCtxSize := RecommendedContextSize(gpu, dev.TotalRAMMB)
	recBackend := RecommendedBackend(gpu)
	dev.RecommendedBackend = recBackend
	dev.RecommendedGPULayers = recGPULayers
	dev.RecommendedCtxSize = recCtxSize

	fallbackBackend := recBackend
	if fallbackBackend == "cpu" && gpu.OpenCL && gpu.Detected {
		fallbackBackend = "opencl"
	}

	backends := map[string]any{
		"cpu":    true,
		"gpu":    gpu.Detected,
		"cuda":   gpu.CUDA,
		"vulkan": gpu.Vulkan && gpu.Detected,
		"opencl": gpu.OpenCL && gpu.Detected,
		"npu":    false,
	}

	accelSummary := fmt.Sprintf("Windows %s CPU", dev.Arch)
	if gpu.Detected && gpu.StatusMessage != "" {
		accelSummary = fmt.Sprintf("Windows %s CPU / %s", dev.Arch, gpu.StatusMessage)
	}

	scanDirs := s.resolveScanDirs(cfg.ExtraScanDirs)
	modelsDir := ""
	if s.opts.Paths != nil {
		modelsDir = s.opts.Paths.ModelsDir
	}

	strataSrvState, strataLoadedShape, strataLastErr := s.strataServerSnapshot()
	runtimeObj := map[string]any{
		"platform":              dev.Platform,
		"arch":                  dev.Arch,
		"cpuArchLabel":          dev.CPUArchLabel,
		"acceleratorSummary":    accelSummary,
		"installed":             rtDisc.LlamaServerInstalled,
		"llamaInstalled":        rtDisc.LlamaServerInstalled,
		"llamaBackend":          rtDisc.LlamaBackend,
		"llamaVersion":          rtDisc.LlamaVersion,
		"installing":            s.installing.Load(),
		"installStatus":         s.installStatusSnapshot(),
		"binaryPath":            rtDisc.LlamaServerPath,
		"managedDir":            ManagedLlamaDir(s.opts.Paths),
		"cudaReady":             gpu.CUDA,
		"cudaDriverVersion":     gpu.CUDADriverVersion,
		"vramTotalMb":           dev.VRAMTotalMB,
		"vramFreeMb":            dev.VRAMFreeMB,
		"vramUsedMb":            dev.VRAMUsedMB,
		"recommendedBackend":    recBackend,
		"recommendedGpuLayers":  recGPULayers,
		"recommendedCtxSize":    recCtxSize,
		"recommendedThreads":    dev.RecommendedThreads,
		"recommendedBatchSize":  dev.RecommendedBatchSize,
		"recommendedUbatchSize": dev.RecommendedUBatchSize,
		"ollamaInstalled":       rtDisc.OllamaInstalled,
		"ollamaBinaryPath":      rtDisc.OllamaBinaryPath,
		"ollamaRunning":         rtDisc.OllamaRunning,
		"ollamaBaseUrl":         rtDisc.OllamaBaseURL,
		"ollamaModels":          rtDisc.OllamaModels,
		"strataInstalled":       rtDisc.StrataInstalled,
		"strataBinaryPath":      rtDisc.StrataBinaryPath,
		"strataVersion":         rtDisc.StrataVersion,
		"strataRunning":         rtDisc.StrataRunning,
		"strataAuthRequired":    rtDisc.StrataAuthRequired,
		"strataBaseUrl":         rtDisc.StrataBaseURL,
		"strataModels":          rtDisc.StrataModels,
		"strataShapes":          rtDisc.StrataShapes,
		"strataInstalling":      s.strataInstalling.Load(),
		"strataInstallStatus":   s.strataInstallStatusSnapshot(),
		"strataServerState":     strataSrvState,
		"strataLoadedShape":     strataLoadedShape,
		"strataLastError":       strataLastErr,
		"gpu":                   gpu,
		"backends":              backends,
		"scanDirs":              scanDirs,
		"modelsDir":             modelsDir,
		"linkerError":           "",
		"needsRepair":           false,
		"npu": map[string]any{
			"hardwareDetected": false,
			"name":             "",
			"vendor":           "",
			"kind":             "none",
			"nativeSupported":  false,
			"liteRtInstalled":  false,
			"liteRtNpuReady":   false,
			"fallbackBackend":  fallbackBackend,
			"statusMessage":    accelSummary,
		},
		"litert": map[string]any{
			"supported":     false,
			"installed":     false,
			"installing":    false,
			"gpuReady":      false,
			"npuReady":      false,
			"npuVendors":    []string{},
			"statusMessage": "Windows Desktop uses GGUF (llama-server.exe with CUDA/Vulkan/CPU) and Ollama.",
		},
	}

	type modelStateView struct {
		ModelRecord
		Enabled bool `json:"enabled"`
	}
	modelViews := make([]modelStateView, 0, len(models))
	for _, m := range models {
		modelViews = append(modelViews, modelStateView{
			ModelRecord: m,
			Enabled:     !m.Disabled,
		})
	}

	recentLog := s.readRecentLogTail()
	serverObj := s.serverStatusMap()
	serverObj["recentLog"] = recentLog

	state := map[string]any{
		"ok":                 true,
		"platform":           dev.Platform,
		"arch":               dev.Arch,
		"modelsDir":          modelsDir,
		"runtime":            runtimeObj,
		"server":             serverObj,
		"recentLog":          recentLog,
		"settings":           RedactedSettingsMap(cfg),
		"device":             dev,
		"catalog":            CuratedCatalogItems(dev),
		"models":             modelViews,
		"activeDownloads":    s.activeDownloadsSnapshot(),
		"lastDownloadResult": s.lastDownloadResultSnapshot(),
	}
	return marshalJSONString(state)
}

func (s *Service) resolveScanDirs(extraDirs []string) []string {
	if len(s.opts.DefaultScanDirsOverride) > 0 {
		dirs := make([]string, 0, len(extraDirs)+len(s.opts.DefaultScanDirsOverride)+1)
		if s.opts.Paths != nil && s.opts.Paths.ModelsDir != "" {
			dirs = append(dirs, s.opts.Paths.ModelsDir)
		}
		dirs = append(dirs, extraDirs...)
		dirs = append(dirs, s.opts.DefaultScanDirsOverride...)
		return dirs
	}
	return DefaultWindowsScanDirs(s.opts.Paths, extraDirs)
}

// SearchHuggingFace searches Hugging Face Hub for GGUF models and returns JSON.
func (s *Service) SearchHuggingFace(ctx context.Context, query, format string) string {
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	res := s.hf.SearchModels(ctx, query, format, cfg.HFToken)
	return marshalJSONString(res)
}

// ListHuggingFaceRepoFiles lists `.gguf` files in a Hugging Face repo with compatibility metadata.
func (s *Service) ListHuggingFaceRepoFiles(ctx context.Context, repoID string) string {
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	res := s.hf.ListRepoFiles(ctx, repoID, cfg.HFToken, dev)
	return marshalJSONString(res)
}

// ScanLocalModels scans `<DataDir>/models` and configured/standard directories for valid `.gguf` files.
func (s *Service) ScanLocalModels(ctx context.Context) string {
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	registered := s.store.ListValidModels(dev.TotalRAMMB)
	regCanon := make(map[string]bool, len(registered))
	for _, m := range registered {
		p := m.ExternalPath
		if p == "" {
			p = m.FilePath
		}
		if p == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil && resolved != "" {
			p = resolved
		}
		if abs, err := filepath.Abs(p); err == nil {
			regCanon[strings.ToLower(filepath.Clean(abs))] = true
		}
	}

	scanDirs := s.resolveScanDirs(cfg.ExtraScanDirs)
	files := ScanGGUFDirectories(scanDirs, regCanon, dev, 3, 60)
	rtDisc := s.DiscoverRuntimes(ctx)

	scannedRoot := ""
	if s.opts.Paths != nil {
		scannedRoot = s.opts.Paths.ModelsDir
	}
	return marshalJSONString(map[string]any{
		"ok":                 true,
		"scannedRoot":        scannedRoot,
		"scannedDirs":        scanDirs,
		"files":              files,
		"ollamaRunning":      rtDisc.OllamaRunning,
		"ollamaModels":       rtDisc.OllamaModels,
		"strataInstalled":    rtDisc.StrataInstalled,
		"strataRunning":      rtDisc.StrataRunning,
		"strataAuthRequired": rtDisc.StrataAuthRequired,
		"strataBaseUrl":      rtDisc.StrataBaseURL,
		"strataModels":       rtDisc.StrataModels,
		"strataShapes":       rtDisc.StrataShapes,
	})
}

// ImportLocalModelPath validates and registers a `.gguf` file zero-copy and syncs the BYOK profile.
func (s *Service) ImportLocalModelPath(filePath string) string {
	dev, _ := s.readDeviceResources()
	rec, linkedZeroCopy, err := s.store.ImportLocalModelPath(filePath, false, dev.TotalRAMMB)
	if err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
	}
	_ = s.SyncBYOKProfile()
	return marshalJSONString(map[string]any{
		"ok":             true,
		"linkedZeroCopy": linkedZeroCopy,
		"modelId":        rec.ID,
		"model":          rec,
	})
}

// IsPathInAllowedScanDirs verifies that filePath resolves to an existing regular
// `.gguf` file strictly inside one of Desktop's configured scan directories
// (preventing arbitrary filesystem probing or symlink escapes from remote clients).
func (s *Service) IsPathInAllowedScanDirs(filePath string) bool {
	raw := strings.TrimSpace(filePath)
	if raw == "" || strings.IndexByte(raw, 0) >= 0 {
		return false
	}
	absPath, err := filepath.Abs(raw)
	if err != nil {
		return false
	}
	if resolved, evalErr := filepath.EvalSymlinks(absPath); evalErr == nil && resolved != "" {
		absPath = resolved
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() || info.Size() < 4 {
		return false
	}
	if !isGGUFFilename(filepath.Base(absPath)) {
		return false
	}
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	scanDirs := s.resolveScanDirs(cfg.ExtraScanDirs)
	cleanTarget := strings.ToLower(filepath.Clean(absPath))
	for _, dir := range scanDirs {
		trimmed := strings.TrimSpace(dir)
		if trimmed == "" {
			continue
		}
		absDir, dErr := filepath.Abs(trimmed)
		if dErr != nil {
			continue
		}
		if resolvedDir, rErr := filepath.EvalSymlinks(absDir); rErr == nil && resolvedDir != "" {
			absDir = resolvedDir
		}
		cleanDir := strings.ToLower(filepath.Clean(absDir))
		rel, rErr := filepath.Rel(cleanDir, cleanTarget)
		if rErr != nil {
			continue
		}
		if rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// SetModelEnabledJSON toggles whether modelID is enabled in local_llm_config.json,
// immediately re-syncs the managed `local-huggingface` BYOK profile, and returns JSON.
func (s *Service) SetModelEnabledJSON(modelID string, enabled bool) string {
	cleanID := strings.TrimSpace(modelID)
	if !IsSafeModelID(cleanID) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid local model ID",
		})
	}
	dev, _ := s.readDeviceResources()
	rec, found, err := s.store.SetModelEnabled(cleanID, enabled, dev.TotalRAMMB)
	if err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
	}
	if !found {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Model not found: %s", cleanID),
		})
	}
	_ = s.SyncBYOKProfile()
	s.emitLocalEvent(map[string]any{
		"type":    "state_changed",
		"modelId": cleanID,
		"enabled": enabled,
	})
	return marshalJSONString(map[string]any{
		"ok":      true,
		"modelId": rec.ID,
		"enabled": !rec.Disabled,
		"model":   rec,
	})
}

// DeleteModelSync synchronously stops llama-server if modelID is loaded, deletes
// the managed file (or unlinks external files safely), re-syncs BYOK, and returns JSON.
func (s *Service) DeleteModelSync(modelID string) string {
	cleanID := strings.TrimSpace(modelID)
	if !IsSafeModelID(cleanID) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid local model ID",
		})
	}
	s.CancelDownload(cleanID)
	if s.loadedModel() == cleanID {
		_ = s.Stop()
		s.emitLocalEvent(map[string]any{
			"type": "server_stopped",
			"ok":   true,
		})
	}
	dev, _ := s.readDeviceResources()
	res := s.store.DeleteModel(cleanID, dev.TotalRAMMB)
	_ = s.SyncBYOKProfile()

	ev := map[string]any{
		"type":                  "model_deleted",
		"ok":                    res.OK,
		"modelId":               cleanID,
		"preservedExternalFile": res.PreservedExternalFile,
	}
	if res.ExternalPath != "" {
		ev["externalPath"] = res.ExternalPath
	}
	if !res.OK {
		ev["error"] = "Model file not found or could not be removed"
	}
	s.emitLocalEvent(ev)
	return marshalJSONString(ev)
}

// DownloadModelAsync starts a resumable Hugging Face `.gguf` download in the
// background, streaming throttled progress & completion events to EventPublisher.
func (s *Service) DownloadModelAsync(ctx context.Context, specJSON string) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil || spec == nil {
		s.emitLocalEvent(map[string]any{
			"type":  "download_error",
			"error": "Invalid download spec JSON",
		})
		return
	}

	repoID, _ := spec["repoId"].(string)
	filename, _ := spec["filename"].(string)
	repoID = strings.TrimSpace(repoID)
	filename = strings.TrimSpace(filename)

	if !ValidateGGUFFilename(filename) {
		s.emitLocalEvent(map[string]any{
			"type":  "download_error",
			"error": fmt.Sprintf("Unsupported or invalid GGUF filename: %s", filename),
		})
		return
	}
	modelID, err := MakeLocalModelID(repoID, filename)
	if err != nil {
		s.emitLocalEvent(map[string]any{
			"type":  "download_error",
			"error": err.Error(),
		})
		return
	}

	targetFile, err := s.store.ManagedModelPath(modelID)
	if err != nil {
		s.emitLocalEvent(map[string]any{
			"type":    "download_error",
			"modelId": modelID,
			"error":   err.Error(),
		})
		return
	}
	dlURL, err := s.hf.buildDownloadURL(repoID, filename)
	if err != nil {
		s.emitLocalEvent(map[string]any{
			"type":    "download_error",
			"modelId": modelID,
			"error":   err.Error(),
		})
		return
	}

	dlCtx, cancel := context.WithCancel(ctx)
	s.dlMu.Lock()
	if _, exists := s.downloads[modelID]; exists {
		s.dlMu.Unlock()
		cancel()
		s.emitLocalEvent(map[string]any{
			"type":    "download_error",
			"modelId": modelID,
			"error":   fmt.Sprintf("Download already in progress for %s", modelID),
		})
		return
	}
	entry := &activeDownload{
		cancel: cancel,
		snapshot: map[string]any{
			"modelId":         modelID,
			"repoId":          repoID,
			"filename":        filename,
			"format":          "gguf",
			"downloadedBytes": int64(0),
			"totalBytes":      int64(-1),
			"bytesPerSec":     float64(0),
		},
	}
	s.downloads[modelID] = entry
	s.dlMu.Unlock()

	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	hfToken := cfg.HFToken

	go func() {
		defer func() {
			cancel()
			s.dlMu.Lock()
			if s.downloads[modelID] == entry {
				delete(s.downloads, modelID)
			}
			s.dlMu.Unlock()
		}()

		totalBytes, dlErr := s.hf.DownloadToFile(dlCtx, dlURL, targetFile, hfToken, func(got, total int64, bps float64) {
			snap := map[string]any{
				"modelId":         modelID,
				"repoId":          repoID,
				"filename":        filename,
				"format":          "gguf",
				"downloadedBytes": got,
				"totalBytes":      total,
				"bytesPerSec":     bps,
			}
			s.dlMu.Lock()
			entry.snapshot = snap
			s.dlMu.Unlock()

			s.emitLocalEvent(map[string]any{
				"type":            "download_progress",
				"modelId":         modelID,
				"repoId":          repoID,
				"filename":        filename,
				"downloadedBytes": got,
				"totalBytes":      total,
				"bytesPerSec":     bps,
			})
		})

		if dlErr != nil {
			if errors.Is(dlErr, ErrDownloadCancelled) || errors.Is(dlErr, context.Canceled) {
				s.recordDownloadResult(map[string]any{
					"modelId": modelID,
					"status":  "cancelled",
					"error":   "Download cancelled",
					"atMs":    time.Now().UnixMilli(),
				})
				s.emitLocalEvent(map[string]any{
					"type":    "download_cancelled",
					"modelId": modelID,
					"error":   "Download cancelled",
				})
				return
			}
			safeErr := redactSecret(dlErr.Error(), hfToken, "Download failed")
			s.recordDownloadResult(map[string]any{
				"modelId": modelID,
				"status":  "error",
				"error":   safeErr,
				"atMs":    time.Now().UnixMilli(),
			})
			s.emitLocalEvent(map[string]any{
				"type":    "download_error",
				"modelId": modelID,
				"error":   safeErr,
			})
			return
		}

		displayName, _ := spec["displayName"].(string)
		displayName = strings.TrimSpace(displayName)
		if displayName == "" {
			if curated := findCuratedByRepo(repoID); curated != nil {
				displayName = curated.DisplayName
			} else {
				displayName = stripGGUFExt(filepath.Base(filename))
			}
		}

		supportsThinking := InferThinkingSupport(repoID, filename)
		if v, ok := mapBool(spec, "thinking"); ok {
			supportsThinking = v
		}
		supportsImages := InferVisionSupport(repoID, filename)
		if v, ok := mapBool(spec, "vision"); ok {
			supportsImages = v
		}

		rec := ModelRecord{
			ID:               modelID,
			RepoID:           repoID,
			Filename:         filename,
			DisplayName:      displayName,
			FilePath:         targetFile,
			Source:           SourceHuggingFace,
			ManagedFile:      true,
			Format:           "gguf",
			Engine:           "llama.cpp",
			TargetLabel:      "GGUF",
			SizeBytes:        totalBytes,
			SizeMB:           bytesToMB(totalBytes),
			Quantization:     ExtractQuantizationTag(filename),
			SupportsThinking: supportsThinking,
			SupportsImages:   supportsImages,
			DownloadedAt:     time.Now().UnixMilli(),
		}

		_ = s.store.UpsertModel(rec, dev.TotalRAMMB)
		_ = s.SyncBYOKProfile()

		s.recordDownloadResult(map[string]any{
			"modelId":     modelID,
			"displayName": rec.DisplayName,
			"status":      "complete",
			"error":       "",
			"atMs":        time.Now().UnixMilli(),
		})
		s.emitLocalEvent(map[string]any{
			"type":    "download_complete",
			"modelId": modelID,
			"model":   rec,
		})
	}()
}

// CancelDownload cancels an active download for modelID.
func (s *Service) CancelDownload(modelID string) bool {
	clean := strings.TrimSpace(modelID)
	if clean == "" {
		return false
	}
	s.dlMu.Lock()
	entry := s.downloads[clean]
	s.dlMu.Unlock()
	if entry == nil {
		return false
	}
	entry.cancel()
	return true
}

// DeleteModelAsync stops the server if modelID is currently loaded, removes the
// registry entry (and deletes managed files only), re-syncs BYOK, and emits
// a `model_deleted` event.
func (s *Service) DeleteModelAsync(modelID string) string {
	cleanID := strings.TrimSpace(modelID)
	if !IsSafeModelID(cleanID) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid local model ID",
		})
	}

	go func() {
		s.CancelDownload(cleanID)
		if s.loadedModel() == cleanID {
			_ = s.Stop()
			s.emitLocalEvent(map[string]any{
				"type": "server_stopped",
				"ok":   true,
			})
		}

		dev, _ := s.readDeviceResources()
		res := s.store.DeleteModel(cleanID, dev.TotalRAMMB)
		_ = s.SyncBYOKProfile()

		ev := map[string]any{
			"type":                  "model_deleted",
			"ok":                    res.OK,
			"modelId":               cleanID,
			"preservedExternalFile": res.PreservedExternalFile,
		}
		if res.ExternalPath != "" {
			ev["externalPath"] = res.ExternalPath
		}
		if !res.OK {
			ev["error"] = "Model file not found or could not be removed"
		}
		s.emitLocalEvent(ev)
	}()

	return marshalJSONString(map[string]any{
		"ok":       true,
		"deleting": true,
		"modelId":  cleanID,
	})
}

// LlamaFlagCaps records which CLI flags a specific llama-server.exe build advertises via `--help`.
type LlamaFlagCaps struct {
	Probed             bool
	HasNGPULayersLong  bool
	HasCacheTypeLong   bool
	HasBatchSize       bool
	HasUBatchSize      bool
	HasThreadsBatch    bool
	HasCacheReuse      bool
	HasMlock           bool
	HasNoMmap          bool
	HasMmap            bool
	HasJinja           bool
	HasFlashAttn       bool
	FlashAttnTakesArg  bool
	HasReasoningBudget bool
	HasParallel        bool
	HasReasoningFormat bool
}

// LlamaLaunchOptions captures the full set of desktop-optimized llama-server.exe parameters.
type LlamaLaunchOptions struct {
	ModelPath       string
	Port            int
	ContextSize     int
	ModelID         string
	Threads         int
	ThreadsBatch    int
	KVCacheQuant    string
	Backend         string
	GPULayers       int // >=0 explicit; <0 falls back to 99 for GPU backends or 0 for CPU
	FlashAttn       bool
	FlashAttnMode   string
	BatchSize       int
	UBatchSize      int
	CacheReuse      int
	MmapMode        string
	Mlock           bool
	ReasoningBudget int
}

// ParseLlamaHelpFlags inspects `llama-server.exe --help` output to determine which
// desktop performance flags are supported safely by this binary build.
func ParseLlamaHelpFlags(helpText string) LlamaFlagCaps {
	low := strings.ToLower(helpText)
	caps := LlamaFlagCaps{
		Probed:             true,
		HasNGPULayersLong:  strings.Contains(low, "--n-gpu-layers"),
		HasCacheTypeLong:   strings.Contains(low, "--cache-type-k") && strings.Contains(low, "--cache-type-v"),
		HasBatchSize:       strings.Contains(low, "--batch-size"),
		HasUBatchSize:      strings.Contains(low, "--ubatch-size"),
		HasThreadsBatch:    strings.Contains(low, "--threads-batch"),
		HasCacheReuse:      strings.Contains(low, "--cache-reuse"),
		HasMlock:           strings.Contains(low, "--mlock"),
		HasNoMmap:          strings.Contains(low, "--no-mmap"),
		HasMmap:            strings.Contains(low, "--mmap"),
		HasJinja:           strings.Contains(low, "--jinja"),
		HasFlashAttn:       strings.Contains(low, "--flash-attn"),
		HasReasoningBudget: strings.Contains(low, "--reasoning-budget"),
		HasParallel:        strings.Contains(low, "--parallel") || strings.Contains(low, "-np"),
		HasReasoningFormat: strings.Contains(low, "--reasoning-format"),
	}
	if caps.HasFlashAttn {
		for _, line := range strings.Split(low, "\n") {
			if strings.Contains(line, "--flash-attn") {
				if strings.Contains(line, "on|off") || strings.Contains(line, "[on|off") || strings.Contains(line, "auto") {
					caps.FlashAttnTakesArg = true
					break
				}
			}
		}
	}
	return caps
}

func (s *Service) probeLlamaFlags(llamaBin string) LlamaFlagCaps {
	info, err := os.Stat(llamaBin)
	if err == nil {
		s.capsMu.Lock()
		if s.capsCache.caps.Probed &&
			strings.EqualFold(s.capsCache.path, llamaBin) &&
			s.capsCache.size == info.Size() &&
			s.capsCache.modTime == info.ModTime().UnixNano() {
			cached := s.capsCache.caps
			s.capsMu.Unlock()
			return cached
		}
		s.capsMu.Unlock()
	}

	probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, llamaBin, "--help")
	cmd.Dir = filepath.Dir(llamaBin)
	applyHiddenWindowAttr(cmd)
	out, _ := cmd.CombinedOutput()
	if len(out) == 0 {
		return LlamaFlagCaps{}
	}
	caps := ParseLlamaHelpFlags(string(out))
	if err == nil {
		s.capsMu.Lock()
		s.capsCache = cachedLlamaFlagCaps{
			path:    llamaBin,
			size:    info.Size(),
			modTime: info.ModTime().UnixNano(),
			caps:    caps,
		}
		s.capsMu.Unlock()
	}
	return caps
}

// BuildOptimizedLlamaServerArgs builds the CUDA/Vulkan/CPU-optimized llama-server.exe
// argument vector using probed binary capabilities so unsupported flags are never emitted.
func BuildOptimizedLlamaServerArgs(opts LlamaLaunchOptions, caps LlamaFlagCaps) []string {
	backend := strings.ToLower(strings.TrimSpace(opts.Backend))
	ngl := opts.GPULayers
	if backend == "cpu" {
		ngl = 0
	} else if ngl < 0 {
		switch backend {
		case "gpu", "vulkan", "opencl", "cuda", "npu":
			ngl = 99
		default:
			ngl = 0
		}
	}
	if ngl > 99 {
		ngl = 99
	}

	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 512
	}
	ubatchSize := opts.UBatchSize
	if ubatchSize <= 0 {
		ubatchSize = 512
	}

	args := []string{
		"--model", opts.ModelPath,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(opts.Port),
		"--ctx-size", strconv.Itoa(ClampContextSize(opts.ContextSize)),
	}
	if strings.TrimSpace(opts.ModelID) != "" {
		args = append(args, "--alias", strings.TrimSpace(opts.ModelID))
	}
	if opts.Threads > 0 {
		args = append(args, "--threads", strconv.Itoa(opts.Threads))
	}
	if opts.ThreadsBatch > 0 && (!caps.Probed || caps.HasThreadsBatch) {
		args = append(args, "--threads-batch", strconv.Itoa(opts.ThreadsBatch))
	}
	if !caps.Probed || caps.HasBatchSize {
		args = append(args, "--batch-size", strconv.Itoa(batchSize))
	}
	if !caps.Probed || caps.HasUBatchSize {
		args = append(args, "--ubatch-size", strconv.Itoa(ubatchSize))
	}
	if opts.CacheReuse > 0 && (!caps.Probed || caps.HasCacheReuse) {
		args = append(args, "--cache-reuse", strconv.Itoa(ClampCacheReuse(opts.CacheReuse)))
	}
	// Always pin --parallel 1 so a single slot reuses its KV cache across turns and never starves RAM.
	if !caps.Probed || caps.HasParallel {
		args = append(args, "--parallel", "1")
	}
	// V-cache quantization (q8_0/q4_0) requires Flash Attention enabled on many llama.cpp builds.
	allowVQuant := strings.EqualFold(strings.TrimSpace(opts.KVCacheQuant), "") || opts.KVCacheQuant == "f16" || opts.FlashAttn
	if opts.KVCacheQuant != "" {
		if !caps.Probed || caps.HasCacheTypeLong {
			if allowVQuant {
				args = append(args, "--cache-type-k", opts.KVCacheQuant, "--cache-type-v", opts.KVCacheQuant)
			} else {
				args = append(args, "--cache-type-k", opts.KVCacheQuant)
			}
		} else {
			if allowVQuant {
				args = append(args, "-ctk", opts.KVCacheQuant, "-ctv", opts.KVCacheQuant)
			} else {
				args = append(args, "-ctk", opts.KVCacheQuant)
			}
		}
	}
	if !caps.Probed || caps.HasNGPULayersLong {
		args = append(args, "--n-gpu-layers", strconv.Itoa(ngl))
	} else {
		args = append(args, "-ngl", strconv.Itoa(ngl))
	}
	faMode := strings.ToLower(strings.TrimSpace(opts.FlashAttnMode))
	if faMode == "" {
		if opts.FlashAttn {
			faMode = "on"
		} else {
			faMode = "off"
		}
	}
	if (!caps.Probed || caps.HasFlashAttn) && faMode != "off" {
		if !caps.Probed || caps.FlashAttnTakesArg {
			args = append(args, "--flash-attn", faMode)
		} else {
			args = append(args, "--flash-attn")
		}
	} else if caps.Probed && caps.HasFlashAttn && caps.FlashAttnTakesArg && faMode == "off" {
		args = append(args, "--flash-attn", "off")
	}
	mmapMode := strings.ToLower(strings.TrimSpace(opts.MmapMode))
	if mmapMode == "no_mmap" && (!caps.Probed || caps.HasNoMmap) {
		args = append(args, "--no-mmap")
	} else if mmapMode == "mmap" && (!caps.Probed || caps.HasMmap) {
		args = append(args, "--mmap")
	}
	if opts.Mlock && (!caps.Probed || caps.HasMlock) {
		args = append(args, "--mlock")
	}
	if !caps.Probed || caps.HasJinja {
		args = append(args, "--jinja")
	}
	if (!caps.Probed || caps.HasReasoningBudget) && opts.ReasoningBudget >= -1 {
		args = append(args, "--reasoning-budget", strconv.Itoa(ClampReasoningBudget(opts.ReasoningBudget)))
	}
	if !caps.Probed || caps.HasReasoningFormat {
		args = append(args, "--reasoning-format", "none")
	}
	return args
}

// BuildLlamaServerArgs builds the canonical llama-server.exe CLI argument vector.
func BuildLlamaServerArgs(modelPath string, port, ctxSize int, modelID string, threads int, kvQuant, backend string, reasoningBudget int) []string {
	return BuildOptimizedLlamaServerArgs(LlamaLaunchOptions{
		ModelPath:       modelPath,
		Port:            port,
		ContextSize:     ctxSize,
		ModelID:         modelID,
		Threads:         threads,
		KVCacheQuant:    kvQuant,
		Backend:         backend,
		GPULayers:       -1,
		FlashAttn:       true,
		BatchSize:       512,
		UBatchSize:      512,
		ReasoningBudget: reasoningBudget,
	}, LlamaFlagCaps{})
}

// StartServerAsync validates inputs and launches `llama-server.exe` in the
// background, polling `http://127.0.0.1:<port>/health` until ready and emitting
// `server_starting` -> `server_started` / `server_error` events.
func (s *Service) StartServerAsync(ctx context.Context, modelID, runtimeMode string, ctxOverride int) string {
	dev, gpu := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)

	targetID := strings.TrimSpace(modelID)
	if targetID == "" {
		targetID = cfg.ActiveModelID
	}
	if !IsSafeModelID(targetID) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "No valid local model selected.",
		})
	}

	rec, found := s.store.FindModel(targetID, dev.TotalRAMMB)
	if !found {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Model not found on disk: %s", targetID),
		})
	}
	if !IsValidGGUFHeader(rec.FilePath) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Model file is corrupted (invalid GGUF header): %s", rec.Filename),
		})
	}

	llamaBin := DiscoverLlamaServerBinary(s.opts.LlamaServerBinaryOverride, s.opts.Paths)
	if llamaBin == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Standalone llama-server.exe not installed yet. Click 'Install llama.cpp' to download the official CUDA/Vulkan runtime automatically.",
		})
	}

	reqBackend := strings.ToLower(strings.TrimSpace(runtimeMode))
	if reqBackend == "" {
		reqBackend = cfg.Backend
	} else if !IsValidBackend(reqBackend) {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("Unsupported runtime mode: %s", reqBackend),
		})
	}

	// Resolve GPU offload layers: 0 for CPU, user override if >=0, else auto-computed from live VRAM.
	resolvedGPULayers := 0
	if reqBackend != "cpu" {
		if cfg.GPULayers >= 0 {
			resolvedGPULayers = ClampGPULayers(cfg.GPULayers)
		} else {
			resolvedGPULayers = RecommendedGPULayers(rec.SizeBytes, gpu)
		}
	}
	activeDevice := dev.CPUArchLabel
	if resolvedGPULayers > 0 && gpu.Detected && gpu.Name != "" {
		activeDevice = gpu.Name
	}

	targetCtx := cfg.ContextSize
	if ctxOverride > 0 {
		targetCtx = ClampContextSize(ctxOverride)
	}
	port := cfg.Port
	if port < 1024 || port > 65535 {
		port = s.opts.Ports.LocalAIPort
	}
	if port < 1024 || port > 65535 {
		port = DefaultPort
	}

	// Reuse running server if already serving identical model & parameters.
	s.srvMu.Lock()
	alreadyMatch := s.proc != nil && s.proc.isAlive() &&
		s.serverState == "running" &&
		s.loadedModelID == targetID &&
		s.activePort == port &&
		s.loadedBackend == reqBackend &&
		(s.effectiveCtxSize == targetCtx || s.requestedCtxSize == targetCtx) &&
		s.loadedThreads == cfg.Threads &&
		s.loadedThreadsBatch == cfg.ThreadsBatch &&
		s.loadedBatchSize == ClampBatchSize(cfg.BatchSize) &&
		s.loadedUBatchSize == ClampUBatchSize(cfg.UBatchSize, cfg.BatchSize) &&
		s.loadedGPULayers == resolvedGPULayers &&
		s.loadedFlashAttn == cfg.FlashAttn &&
		strings.EqualFold(s.loadedFlashAttnMode, cfg.FlashAttnMode) &&
		s.loadedCacheReuse == ClampCacheReuse(cfg.CacheReuse) &&
		strings.EqualFold(s.loadedMmapMode, cfg.MmapMode) &&
		s.loadedMlock == cfg.Mlock &&
		strings.EqualFold(s.loadedKVQuant, cfg.KVCacheQuant) &&
		s.loadedReasoningBudg == cfg.ReasoningBudget
	if alreadyMatch {
		s.lastActivityMs = time.Now().UnixMilli()
		status := s.serverStatusMapLocked()
		s.srvMu.Unlock()
		return marshalJSONString(map[string]any{
			"ok":             true,
			"alreadyRunning": true,
			"status":         status,
		})
	}
	s.srvMu.Unlock()

	doneCh, acquired := s.tryBeginStartup()
	if !acquired {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Local LLM server startup is already in progress.",
		})
	}

	s.emitLocalEvent(map[string]any{
		"type":        "server_starting",
		"modelId":     targetID,
		"runtimeMode": reqBackend,
		"gpuLayers":   resolvedGPULayers,
		"port":        port,
	})

	launchOpts := LlamaLaunchOptions{
		ModelPath:       rec.FilePath,
		Port:            port,
		ContextSize:     targetCtx,
		ModelID:         rec.ID,
		Threads:         cfg.Threads,
		ThreadsBatch:    cfg.ThreadsBatch,
		KVCacheQuant:    cfg.KVCacheQuant,
		Backend:         reqBackend,
		GPULayers:       resolvedGPULayers,
		FlashAttn:       cfg.FlashAttn,
		FlashAttnMode:   cfg.FlashAttnMode,
		BatchSize:       ClampBatchSize(cfg.BatchSize),
		UBatchSize:      ClampUBatchSize(cfg.UBatchSize, cfg.BatchSize),
		CacheReuse:      ClampCacheReuse(cfg.CacheReuse),
		MmapMode:        cfg.MmapMode,
		Mlock:           cfg.Mlock,
		ReasoningBudget: cfg.ReasoningBudget,
	}

	go func() {
		defer s.finishStartup(doneCh)
		s.runStartServer(ctx, llamaBin, rec, launchOpts, cfg.GPULayers, activeDevice, cfg.IdleTimeoutSec, dev.TotalRAMMB)
	}()

	return marshalJSONString(map[string]any{
		"ok":        true,
		"starting":  true,
		"modelId":   targetID,
		"gpuLayers": resolvedGPULayers,
		"port":      port,
	})
}

// EnsureRunning guarantees that llama-server.exe is running and healthy on its
// loopback port before an inference request is forwarded to Local AI.
//
// Safe for concurrent callers (singleflight serialized via startDoneCh):
//   - Fast-path: if already running and `/health` responds HTTP 200 for the
//     requested (or active) model, touches lastActivityMs and returns nil.
//   - Cold-start / switch: resolves modelHint -> active model -> first valid
//     downloaded .gguf model, launches llama-server.exe with optimal desktop
//     CUDA/Vulkan/CPU settings, and blocks until `/health` returns HTTP 200 or
//     ctx is cancelled.
func (s *Service) EnsureRunning(ctx context.Context, modelHint string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	for attempt := 0; attempt < 2; attempt++ {
		// If another caller (or UI) is currently starting llama-server, await completion.
		s.srvMu.Lock()
		waitCh := s.startDoneCh
		s.srvMu.Unlock()
		if waitCh != nil {
			select {
			case <-waitCh:
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		dev, gpu := s.readDeviceResources()
		cfg := s.store.LoadConfig(dev.TotalRAMMB)
		models := s.store.ListValidModels(dev.TotalRAMMB)
		if len(models) == 0 {
			return fmt.Errorf("no local GGUF models are available on disk")
		}

		target, explicitHintMatch := resolveModelForEnsure(modelHint, cfg.ActiveModelID, models)

		// Fast path: if already running & healthy for the right model, return immediately.
		s.srvMu.Lock()
		running := s.isRunningLocked()
		curModel := s.loadedModelID
		curPort := s.activePort
		s.srvMu.Unlock()

		if running && (!explicitHintMatch || strings.EqualFold(curModel, target.ID)) {
			if s.probeHealthOnce(ctx, curPort) {
				s.srvMu.Lock()
				s.lastActivityMs = time.Now().UnixMilli()
				s.srvMu.Unlock()
				return nil
			}
		}

		if !IsValidGGUFHeader(target.FilePath) {
			return fmt.Errorf("model file is corrupted (invalid GGUF header): %s", target.Filename)
		}

		llamaBin := DiscoverLlamaServerBinary(s.opts.LlamaServerBinaryOverride, s.opts.Paths)
		if llamaBin == "" {
			return fmt.Errorf("llama-server.exe is not installed (install llama.cpp in Local AI settings first)")
		}

		reqBackend := strings.ToLower(strings.TrimSpace(cfg.Backend))
		if !IsValidBackend(reqBackend) {
			reqBackend = RecommendedBackend(gpu)
		}
		resolvedGPULayers := 0
		if reqBackend != "cpu" {
			if cfg.GPULayers >= 0 {
				resolvedGPULayers = ClampGPULayers(cfg.GPULayers)
			} else {
				resolvedGPULayers = RecommendedGPULayers(target.SizeBytes, gpu)
			}
		}
		activeDevice := dev.CPUArchLabel
		if resolvedGPULayers > 0 && gpu.Detected && gpu.Name != "" {
			activeDevice = gpu.Name
		}

		port := cfg.Port
		if port < 1024 || port > 65535 {
			port = s.opts.Ports.LocalAIPort
		}
		if port < 1024 || port > 65535 {
			port = DefaultPort
		}

		doneCh, acquired := s.tryBeginStartup()
		if !acquired {
			// Another goroutine won startup acquisition; loop to await its startDoneCh.
			continue
		}

		s.emitLocalEvent(map[string]any{
			"type":        "server_starting",
			"modelId":     target.ID,
			"runtimeMode": reqBackend,
			"gpuLayers":   resolvedGPULayers,
			"port":        port,
			"autoStarted": true,
		})

		launchOpts := LlamaLaunchOptions{
			ModelPath:       target.FilePath,
			Port:            port,
			ContextSize:     ClampContextSize(cfg.ContextSize),
			ModelID:         target.ID,
			Threads:         cfg.Threads,
			ThreadsBatch:    cfg.ThreadsBatch,
			KVCacheQuant:    cfg.KVCacheQuant,
			Backend:         reqBackend,
			GPULayers:       resolvedGPULayers,
			FlashAttn:       cfg.FlashAttn,
			FlashAttnMode:   cfg.FlashAttnMode,
			BatchSize:       ClampBatchSize(cfg.BatchSize),
			UBatchSize:      ClampUBatchSize(cfg.UBatchSize, cfg.BatchSize),
			CacheReuse:      ClampCacheReuse(cfg.CacheReuse),
			MmapMode:        cfg.MmapMode,
			Mlock:           cfg.Mlock,
			ReasoningBudget: cfg.ReasoningBudget,
		}

		go func() {
			defer s.finishStartup(doneCh)
			startCtx, cancel := context.WithTimeout(context.Background(), s.opts.ServerStartTimeout+5*time.Second)
			defer cancel()
			s.runStartServer(startCtx, llamaBin, target, launchOpts, cfg.GPULayers, activeDevice, cfg.IdleTimeoutSec, dev.TotalRAMMB)
		}()

		select {
		case <-doneCh:
		case <-ctx.Done():
			return ctx.Err()
		}

		s.srvMu.Lock()
		okNow := s.isRunningLocked() && strings.EqualFold(s.loadedModelID, target.ID)
		errMsg := s.lastError
		if okNow {
			s.lastActivityMs = time.Now().UnixMilli()
		}
		s.srvMu.Unlock()

		if okNow {
			return nil
		}
		if errMsg == "" {
			errMsg = "llama-server failed to become healthy"
		}
		return fmt.Errorf("auto-start local AI failed: %s", errMsg)
	}

	// Final post-wait verification if another goroutine completed startup during CAS retry.
	s.srvMu.Lock()
	okNow := s.isRunningLocked()
	curPort := s.activePort
	errMsg := s.lastError
	s.srvMu.Unlock()
	if okNow && s.probeHealthOnce(ctx, curPort) {
		s.srvMu.Lock()
		s.lastActivityMs = time.Now().UnixMilli()
		s.srvMu.Unlock()
		return nil
	}
	if errMsg != "" {
		return fmt.Errorf("auto-start local AI failed: %s", errMsg)
	}
	return fmt.Errorf("local AI server is not running")
}

// EffectiveContextTokens returns the live llama-server n_ctx when running, or
// the configured contextSize from local_llm_config.json otherwise.
func (s *Service) EffectiveContextTokens() int {
	s.srvMu.Lock()
	eff := s.effectiveCtxSize
	running := s.isRunningLocked()
	s.srvMu.Unlock()
	if running && eff > 0 {
		return eff
	}
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	return ClampContextSize(cfg.ContextSize)
}

func (s *Service) tryBeginStartup() (chan struct{}, bool) {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	if s.startDoneCh != nil || !s.starting.CompareAndSwap(false, true) {
		return nil, false
	}
	doneCh := make(chan struct{})
	s.serverState = "starting"
	s.lastError = ""
	s.startDoneCh = doneCh
	return doneCh, true
}

func (s *Service) finishStartup(doneCh chan struct{}) {
	s.srvMu.Lock()
	if s.startDoneCh == doneCh {
		s.startDoneCh = nil
	}
	s.srvMu.Unlock()
	s.starting.Store(false)
	close(doneCh)
}

func resolveModelForEnsure(modelHint, activeModelID string, models []ModelRecord) (ModelRecord, bool) {
	hint := strings.TrimSpace(modelHint)
	if idx := strings.LastIndex(hint, "::"); idx >= 0 {
		hint = strings.TrimSpace(hint[idx+2:])
	}
	if at := strings.IndexByte(hint, '@'); at > 0 {
		hint = strings.TrimSpace(hint[:at])
	}
	hint = strings.TrimPrefix(hint, "models/")
	hint = strings.TrimSpace(hint)

	if hint != "" {
		for _, m := range models {
			if strings.EqualFold(m.ID, hint) {
				return m, true
			}
		}
		for _, m := range models {
			if strings.EqualFold(m.DisplayName, hint) ||
				strings.EqualFold(m.Filename, hint) ||
				strings.EqualFold(stripGGUFExt(m.Filename), hint) {
				return m, true
			}
		}
	}
	if active := strings.TrimSpace(activeModelID); active != "" {
		for _, m := range models {
			if strings.EqualFold(m.ID, active) {
				return m, false
			}
		}
	}
	return models[0], false
}

func (s *Service) probeHealthOnce(ctx context.Context, port int) bool {
	if port < 1024 || port > 65535 {
		return false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/health", port), nil)
	if err != nil {
		return false
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (s *Service) runStartServer(
	ctx context.Context,
	llamaBin string,
	rec ModelRecord,
	launchOpts LlamaLaunchOptions,
	requestedGPULayers int,
	activeDevice string,
	idleTimeoutSec int,
	totalRAMMB int64,
) {
	s.srvMu.Lock()
	s.stopLocked()
	s.srvMu.Unlock()

	caps := s.probeLlamaFlags(llamaBin)
	args := BuildOptimizedLlamaServerArgs(launchOpts, caps)
	cmd := exec.Command(llamaBin, args...)
	binDir := filepath.Dir(llamaBin)
	cmd.Dir = binDir
	// Prepend llamaBin's directory to PATH so sibling CUDA/Vulkan DLLs (cudart64_*, cublas64_*, ggml-cuda.dll) resolve first.
	cmd.Env = prependPathEnv(os.Environ(), binDir)
	applyHiddenWindowAttr(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		s.recordServerError(rec.ID, fmt.Sprintf("open llama-server stdout: %v", err))
		return
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdoutPipe.Close()
		s.recordServerError(rec.ID, fmt.Sprintf("open llama-server stderr: %v", err))
		return
	}

	job, _ := createKillOnCloseJob()
	s.appendLogLine(fmt.Sprintf("starting %s %s", llamaBin, strings.Join(args, " ")))

	if err := cmd.Start(); err != nil {
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		if job != nil {
			_ = job.Close()
		}
		s.recordServerError(rec.ID, fmt.Sprintf("failed to launch llama-server: %v", err))
		return
	}
	if job != nil && cmd.Process != nil {
		_ = job.AssignPID(cmd.Process.Pid)
	}

	mp := &managedLlamaServer{
		cmd:  cmd,
		job:  job,
		done: make(chan struct{}),
	}

	s.openLogHandle()

	var wg sync.WaitGroup
	wg.Add(2)
	drain := func(r io.ReadCloser) {
		defer wg.Done()
		defer r.Close()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 32*1024), 256*1024)
		for scanner.Scan() {
			s.appendLogLine(scanner.Text())
		}
	}
	go drain(stdoutPipe)
	go drain(stderrPipe)

	go func() {
		wg.Wait()
		_ = cmd.Wait()
		mp.mu.Lock()
		mp.dead = true
		mp.mu.Unlock()
		close(mp.done)

		s.srvMu.Lock()
		if s.proc == mp && s.serverState == "running" {
			s.serverState = "stopped"
			s.clearLoadedLocked()
		}
		if s.proc == nil || s.proc == mp {
			s.closeLogHandle()
		}
		s.srvMu.Unlock()
	}()

	s.srvMu.Lock()
	s.proc = mp
	s.activePort = launchOpts.Port
	s.srvMu.Unlock()

	if err := s.waitForHealth(ctx, mp, launchOpts.Port); err != nil {
		s.srvMu.Lock()
		owned := s.proc == mp
		if owned {
			s.stopLocked()
		}
		s.srvMu.Unlock()
		if owned {
			s.recordServerError(rec.ID, err.Error())
		}
		return
	}

	effCtx := s.readEffectiveContext(launchOpts.Port)
	if effCtx <= 0 {
		effCtx = launchOpts.ContextSize
	}

	nowMs := time.Now().UnixMilli()
	s.srvMu.Lock()
	if s.proc != mp {
		// Stop() or a newer startup superseded this process while reading /props.
		s.srvMu.Unlock()
		return
	}
	s.serverState = "running"
	s.loadedModelID = rec.ID
	s.loadedEngine = "llama.cpp"
	s.loadedFormat = "gguf"
	s.loadedBackend = launchOpts.Backend
	s.requestedBackend = launchOpts.Backend
	s.activeDevice = activeDevice
	s.activePort = launchOpts.Port
	s.effectiveCtxSize = effCtx
	s.requestedCtxSize = launchOpts.ContextSize
	s.loadedThreads = launchOpts.Threads
	s.loadedThreadsBatch = launchOpts.ThreadsBatch
	s.loadedBatchSize = launchOpts.BatchSize
	s.loadedUBatchSize = launchOpts.UBatchSize
	s.loadedKVQuant = launchOpts.KVCacheQuant
	s.loadedGPULayers = launchOpts.GPULayers
	s.requestedGPULayers = requestedGPULayers
	s.loadedFlashAttn = launchOpts.FlashAttn
	s.loadedFlashAttnMode = launchOpts.FlashAttnMode
	s.loadedCacheReuse = launchOpts.CacheReuse
	s.loadedMmapMode = launchOpts.MmapMode
	s.loadedMlock = launchOpts.Mlock
	s.loadedReasoningBudg = launchOpts.ReasoningBudget
	s.lastError = ""
	s.lastActivityMs = nowMs
	s.startedAtMs = nowMs
	status := s.serverStatusMapLocked()
	s.startIdleWatcherLocked(idleTimeoutSec)
	s.srvMu.Unlock()

	// Persist activeModelId and synchronize the managed BYOK profile.
	_, _, _ = s.store.UpdateSettings(map[string]any{"activeModelId": rec.ID}, totalRAMMB)
	_ = s.SyncBYOKProfile()

	s.emitLocalEvent(map[string]any{
		"type":    "server_started",
		"ok":      true,
		"modelId": rec.ID,
		"status":  status,
	})
}

func prependPathEnv(baseEnv []string, dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return baseEnv
	}
	out := make([]string, 0, len(baseEnv)+1)
	replaced := false
	sep := string(os.PathListSeparator)
	for _, kv := range baseEnv {
		if idx := strings.IndexByte(kv, '='); idx > 0 && strings.EqualFold(kv[:idx], "PATH") {
			key := kv[:idx]
			val := kv[idx+1:]
			out = append(out, key+"="+dir+sep+val)
			replaced = true
		} else {
			out = append(out, kv)
		}
	}
	if !replaced {
		out = append(out, "PATH="+dir)
	}
	return out
}

func (s *Service) waitForHealth(ctx context.Context, mp *managedLlamaServer, port int) error {
	deadline := time.Now().Add(s.opts.ServerStartTimeout)
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/health", port)

	for {
		if ctx.Err() != nil {
			return fmt.Errorf("llama-server startup cancelled: %w", ctx.Err())
		}
		select {
		case <-mp.done:
			return fmt.Errorf("llama-server exited before /health became ready")
		default:
		}

		reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, healthURL, nil)
		if err == nil {
			resp, doErr := s.httpClient.Do(req)
			if doErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				cancel()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					return nil
				}
			} else {
				cancel()
			}
		} else {
			cancel()
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for llama-server /health on port %d", port)
		}

		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-mp.done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("llama-server startup cancelled: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func (s *Service) readEffectiveContext(port int) int {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/props", port), nil)
	if err != nil {
		return 0
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return 0
	}
	var props map[string]any
	if json.Unmarshal(body, &props) != nil {
		return 0
	}
	if gen, ok := props["default_generation_settings"].(map[string]any); ok {
		if nCtx, ok := mapInt(gen, "n_ctx"); ok && nCtx > 0 {
			return nCtx
		}
	}
	if nCtx, ok := mapInt(props, "n_ctx"); ok && nCtx > 0 {
		return nCtx
	}
	return 0
}

func (s *Service) recordServerError(modelID, errMsg string) {
	s.srvMu.Lock()
	s.serverState = "error"
	s.lastError = errMsg
	s.clearLoadedLocked()
	s.srvMu.Unlock()

	s.appendLogLine("ERROR: " + errMsg)
	s.emitLocalEvent(map[string]any{
		"type":    "server_error",
		"ok":      false,
		"modelId": modelID,
		"error":   errMsg,
	})
}

// BeginRequest increments the active inference counter and returns a release closure
// so the idle watcher never terminates llama-server during an active request.
func (s *Service) BeginRequest() func() {
	s.inFlightRequests.Add(1)
	s.srvMu.Lock()
	s.lastActivityMs = time.Now().UnixMilli()
	s.srvMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.inFlightRequests.Add(-1)
			s.srvMu.Lock()
			s.lastActivityMs = time.Now().UnixMilli()
			s.srvMu.Unlock()
		})
	}
}

func (s *Service) startIdleWatcherLocked(idleTimeoutSec int) {
	if s.idleStopCh != nil {
		close(s.idleStopCh)
		s.idleStopCh = nil
	}
	if idleTimeoutSec <= 0 {
		return
	}
	stopCh := make(chan struct{})
	s.idleStopCh = stopCh
	go func() {
		ticker := time.NewTicker(idleCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.srvMu.Lock()
				if s.proc == nil || !s.proc.isAlive() {
					s.srvMu.Unlock()
					return
				}
				if s.inFlightRequests.Load() > 0 {
					s.lastActivityMs = time.Now().UnixMilli()
					s.srvMu.Unlock()
					continue
				}
				idleMs := time.Now().UnixMilli() - s.lastActivityMs
				if s.lastActivityMs > 0 && idleMs >= int64(idleTimeoutSec)*1000 {
					s.appendLogLine(fmt.Sprintf("unloading idle llama-server after %ds", idleTimeoutSec))
					s.stopLocked()
					s.serverState = "stopped"
					s.srvMu.Unlock()
					s.emitLocalEvent(map[string]any{
						"type": "server_stopped",
						"ok":   true,
					})
					return
				}
				s.srvMu.Unlock()
			}
		}
	}()
}

// StopServerAsync stops llama-server asynchronously and emits `server_stopped`.
func (s *Service) StopServerAsync() string {
	go func() {
		_ = s.Stop()
		s.emitLocalEvent(map[string]any{
			"type": "server_stopped",
			"ok":   true,
		})
	}()
	return marshalJSONString(map[string]any{
		"ok":       true,
		"stopping": true,
	})
}

// Stop terminates any running llama-server process and cancels active downloads.
func (s *Service) Stop() error {
	// Cancel any in-flight downloads cleanly on shutdown.
	s.dlMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.downloads))
	for _, dl := range s.downloads {
		cancels = append(cancels, dl.cancel)
	}
	s.dlMu.Unlock()
	for _, c := range cancels {
		c()
	}

	// Cancel any in-flight runtime installation cleanly on shutdown.
	s.installMu.Lock()
	instCancel := s.installCancel
	s.installCancel = nil
	s.installMu.Unlock()
	if instCancel != nil {
		instCancel()
	}

	// Cancel any in-flight Strata installation and stop managed Strata process.
	s.strataInstallMu.Lock()
	strataCancel := s.strataInstallCancel
	s.strataInstallCancel = nil
	s.strataInstallMu.Unlock()
	if strataCancel != nil {
		strataCancel()
	}
	s.StopStrataServer()

	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	s.stopLocked()
	s.closeLogHandle()
	s.serverState = "stopped"
	s.lastError = ""
	return nil
}

func (s *Service) stopLocked() {
	if s.idleStopCh != nil {
		close(s.idleStopCh)
		s.idleStopCh = nil
	}
	mp := s.proc
	s.proc = nil
	s.clearLoadedLocked()
	if mp != nil {
		if mp.job != nil {
			_ = mp.job.Close()
			mp.job = nil
		}
		if mp.isAlive() && mp.cmd != nil && mp.cmd.Process != nil {
			_ = mp.cmd.Process.Kill()
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-mp.done:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *Service) clearLoadedLocked() {
	s.loadedModelID = ""
	s.loadedEngine = ""
	s.loadedFormat = ""
	s.loadedBackend = ""
	s.requestedBackend = ""
	s.activeDevice = ""
	s.effectiveCtxSize = 0
	s.requestedCtxSize = 0
	s.loadedThreads = 0
	s.loadedThreadsBatch = 0
	s.loadedBatchSize = 0
	s.loadedUBatchSize = 0
	s.loadedKVQuant = ""
	s.loadedGPULayers = 0
	s.requestedGPULayers = DefaultGPULayers
	s.loadedFlashAttn = false
	s.loadedFlashAttnMode = ""
	s.loadedCacheReuse = 0
	s.loadedMmapMode = ""
	s.loadedMlock = false
}

// SaveSettingsJSON validates and persists settings changes, re-syncs BYOK,
// computes restartRequired, and returns the refreshed state JSON.
func (s *Service) SaveSettingsJSON(settingsJSON string) string {
	var patch map[string]any
	if err := json.Unmarshal([]byte(settingsJSON), &patch); err != nil {
		// Never include err.Error() which could echo raw JSON containing hfToken.
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Invalid settings JSON",
		})
	}
	dev, _ := s.readDeviceResources()
	wasRunning := s.IsServerRunning()
	prevLoaded := s.loadedModel()

	prevCfg, updatedCfg, err := s.store.UpdateSettings(patch, dev.TotalRAMMB)
	if err != nil {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Failed to save local LLM settings",
		})
	}

	s.srvMu.Lock()
	runningNow := s.isRunningLocked()
	if !runningNow {
		s.activePort = updatedCfg.Port
	}
	liveMismatch := runningNow && ((s.effectiveCtxSize > 0 && s.effectiveCtxSize != updatedCfg.ContextSize) ||
		(s.loadedThreads > 0 && s.loadedThreads != updatedCfg.Threads) ||
		s.loadedThreadsBatch != updatedCfg.ThreadsBatch ||
		s.loadedBatchSize != updatedCfg.BatchSize ||
		s.loadedUBatchSize != updatedCfg.UBatchSize ||
		(s.activePort > 0 && s.activePort != updatedCfg.Port) ||
		s.loadedReasoningBudg != updatedCfg.ReasoningBudget ||
		s.requestedGPULayers != updatedCfg.GPULayers ||
		s.loadedFlashAttn != updatedCfg.FlashAttn ||
		!strings.EqualFold(s.loadedFlashAttnMode, updatedCfg.FlashAttnMode) ||
		s.loadedCacheReuse != updatedCfg.CacheReuse ||
		!strings.EqualFold(s.loadedMmapMode, updatedCfg.MmapMode) ||
		s.loadedMlock != updatedCfg.Mlock ||
		(s.loadedKVQuant != "" && !strings.EqualFold(s.loadedKVQuant, updatedCfg.KVCacheQuant)) ||
		(s.loadedBackend != "" && !strings.EqualFold(s.loadedBackend, updatedCfg.Backend)))
	s.srvMu.Unlock()

	_ = s.SyncBYOKProfile()

	launchParamChanged := liveMismatch ||
		prevCfg.ContextSize != updatedCfg.ContextSize ||
		prevCfg.Threads != updatedCfg.Threads ||
		prevCfg.ThreadsBatch != updatedCfg.ThreadsBatch ||
		prevCfg.BatchSize != updatedCfg.BatchSize ||
		prevCfg.UBatchSize != updatedCfg.UBatchSize ||
		prevCfg.Port != updatedCfg.Port ||
		prevCfg.GPULayers != updatedCfg.GPULayers ||
		prevCfg.FlashAttn != updatedCfg.FlashAttn ||
		prevCfg.FlashAttnMode != updatedCfg.FlashAttnMode ||
		prevCfg.CacheReuse != updatedCfg.CacheReuse ||
		prevCfg.MmapMode != updatedCfg.MmapMode ||
		prevCfg.Mlock != updatedCfg.Mlock ||
		prevCfg.ReasoningBudget != updatedCfg.ReasoningBudget ||
		!strings.EqualFold(prevCfg.KVCacheQuant, updatedCfg.KVCacheQuant) ||
		!strings.EqualFold(prevCfg.Backend, updatedCfg.Backend) ||
		!strings.EqualFold(prevCfg.LiteRTBackend, updatedCfg.LiteRTBackend)
	restartRequired := wasRunning && launchParamChanged

	autoRestart, _ := mapBool(patch, "autoRestart")
	if restartRequired && autoRestart && prevLoaded != "" {
		_ = s.StartServerAsync(context.Background(), prevLoaded, "", 0)
		restartRequired = false
	}

	var state map[string]any
	rawState := s.GetStateJSON(context.Background())
	if json.Unmarshal([]byte(rawState), &state) == nil && state != nil {
		state["restartRequired"] = restartRequired
		return marshalJSONString(state)
	}
	return rawState
}

// resolveInstallBackend selects the best official Windows x64 llama.cpp release
// build ("cuda", "vulkan", or "cpu") given the requested backend and live GPU.
func resolveInstallBackend(requested string, gpu GPUInfo) string {
	norm := strings.ToLower(strings.TrimSpace(requested))
	switch norm {
	case "cuda":
		return "cuda"
	case "vulkan":
		return "vulkan"
	case "cpu":
		return "cpu"
	case "", "auto", "gpu", "opencl", "npu":
		return RecommendedBackend(gpu)
	default:
		return RecommendedBackend(gpu)
	}
}

// InstallRuntime synchronously downloads, extracts, verifies, and installs the
// official Windows x64 llama.cpp runtime (CUDA / Vulkan / CPU) into
// `<DataDir>\bin\llama-cpp\`.
func (s *Service) InstallRuntime(ctx context.Context, backend string, onProgress func(RuntimeInstallProgress)) (LlamaRuntimeMeta, error) {
	targetDir := ManagedLlamaDir(s.opts.Paths)
	if targetDir == "" {
		return LlamaRuntimeMeta{}, fmt.Errorf("local AI data directory is not configured")
	}
	dev, gpu := s.readDeviceResources()
	chosenBackend := resolveInstallBackend(backend, gpu)

	// Stop any running llama-server.exe before swapping binaries on Windows.
	if s.IsServerRunning() {
		_ = s.Stop()
	}

	meta, err := s.installer.Install(ctx, chosenBackend, targetDir, onProgress)
	if err != nil {
		return LlamaRuntimeMeta{}, err
	}
	// Reset cached flag capabilities so the newly installed binary is freshly probed.
	s.capsMu.Lock()
	s.capsCache = cachedLlamaFlagCaps{}
	s.capsMu.Unlock()

	// Persist the installed accelerator backend as active default.
	_, _, _ = s.store.UpdateSettings(map[string]any{"backend": meta.Backend}, dev.TotalRAMMB)
	return meta, nil
}

// InstallRuntimeAsync downloads and installs the official Windows x64 llama.cpp
// runtime (CUDA 12.x + cudart on NVIDIA GPUs, Vulkan on non-NVIDIA GPUs, or CPU)
// into `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`, streaming live progress events
// via EventPublisher (`__onAgLocalLlmEvent`).
func (s *Service) InstallRuntimeAsync(ctx context.Context, backend string) {
	if !s.installing.CompareAndSwap(false, true) {
		s.emitLocalEvent(map[string]any{
			"type":  "install_error",
			"error": "Runtime installation is already in progress.",
		})
		return
	}
	_, gpu := s.readDeviceResources()
	chosenBackend := resolveInstallBackend(backend, gpu)
	if ctx == nil {
		ctx = context.Background()
	}
	installCtx, cancel := context.WithCancel(ctx)
	s.installMu.Lock()
	s.installCancel = cancel
	s.installMu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.installMu.Lock()
			s.installCancel = nil
			s.installMu.Unlock()
			s.installing.Store(false)
		}()
		startMsg := fmt.Sprintf("Starting official llama.cpp (%s) runtime installation...", strings.ToUpper(chosenBackend))
		s.setInstallStatus(map[string]any{
			"installing":      true,
			"backend":         chosenBackend,
			"phase":           "resolving",
			"message":         startMsg,
			"percent":         0,
			"downloadedBytes": int64(0),
			"totalBytes":      int64(0),
			"bytesPerSec":     float64(0),
			"error":           "",
			"updatedAtMs":     time.Now().UnixMilli(),
		})
		s.emitLocalEvent(map[string]any{
			"type":    "install_start",
			"backend": chosenBackend,
			"phase":   "resolving",
			"line":    startMsg,
			"message": startMsg,
		})

		meta, err := s.InstallRuntime(installCtx, chosenBackend, func(p RuntimeInstallProgress) {
			s.setInstallStatus(map[string]any{
				"installing":      true,
				"backend":         chosenBackend,
				"phase":           p.Phase,
				"message":         p.Message,
				"percent":         p.Percent,
				"downloadedBytes": p.DownloadedBytes,
				"totalBytes":      p.TotalBytes,
				"bytesPerSec":     p.BytesPerSec,
				"error":           "",
				"updatedAtMs":     time.Now().UnixMilli(),
			})
			s.emitLocalEvent(map[string]any{
				"type":            "install_log",
				"backend":         chosenBackend,
				"phase":           p.Phase,
				"line":            p.Message,
				"message":         p.Message,
				"percent":         p.Percent,
				"downloadedBytes": p.DownloadedBytes,
				"totalBytes":      p.TotalBytes,
				"bytesPerSec":     p.BytesPerSec,
			})
		})
		if err != nil {
			s.setInstallStatus(map[string]any{
				"installing":  false,
				"backend":     chosenBackend,
				"phase":       "error",
				"message":     err.Error(),
				"percent":     0,
				"error":       err.Error(),
				"updatedAtMs": time.Now().UnixMilli(),
			})
			s.emitLocalEvent(map[string]any{
				"type":    "install_error",
				"ok":      false,
				"backend": chosenBackend,
				"error":   err.Error(),
			})
			return
		}

		doneMsg := fmt.Sprintf("Installed llama.cpp %s (%s) ready at %s", meta.ReleaseTag, strings.ToUpper(meta.Backend), meta.BinaryPath)
		s.setInstallStatus(map[string]any{
			"installing":  false,
			"backend":     meta.Backend,
			"version":     meta.ReleaseTag,
			"phase":       "done",
			"message":     doneMsg,
			"percent":     100,
			"error":       "",
			"updatedAtMs": time.Now().UnixMilli(),
		})
		s.emitLocalEvent(map[string]any{
			"type":       "install_done",
			"ok":         true,
			"backend":    meta.Backend,
			"version":    meta.ReleaseTag,
			"binaryPath": meta.BinaryPath,
			"message":    doneMsg,
		})
	}()
}

// SyncBYOKProfile synchronizes the managed `local-huggingface` BYOK profile in
// GatewayService so locally downloaded/imported models appear in the Model Picker.
func (s *Service) SyncBYOKProfile() error {
	if s.opts.Gateway == nil {
		return nil
	}
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	models := s.store.ListValidModels(dev.TotalRAMMB)

	s.srvMu.Lock()
	effCtx := s.effectiveCtxSize
	activePort := s.activePort
	s.srvMu.Unlock()

	ctxSize := effCtx
	if ctxSize <= 0 {
		ctxSize = cfg.ContextSize
	}
	ctxSize = ClampContextSize(ctxSize)
	maxOut := ctxSize / 2
	if maxOut > 4096 {
		maxOut = 4096
	}
	if maxOut < 512 {
		maxOut = 512
	}
	if activePort < 1024 || activePort > 65535 {
		activePort = cfg.Port
	}

	summaries := make([]contracts.LocalModelSummary, 0, len(models))
	for _, m := range models {
		disp := strings.TrimSpace(m.DisplayName)
		if disp == "" {
			disp = m.ID
		}
		summaries = append(summaries, contracts.LocalModelSummary{
			ModelID:          m.ID,
			DisplayName:      disp,
			SupportsThinking: m.SupportsThinking,
			MaxTokens:        ctxSize,
			MaxOutputTokens:  maxOut,
			Enabled:          !m.Disabled,
		})
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d/v1", activePort)
	return s.opts.Gateway.SyncLocalAIProfile(baseURL, summaries)
}

// IsServerRunning reports whether the supervised llama-server.exe process is live and ready.
func (s *Service) IsServerRunning() bool {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	return s.isRunningLocked()
}

func (s *Service) isRunningLocked() bool {
	return s.proc != nil && s.proc.isAlive() && s.serverState == "running"
}

// ActivePort returns the loopback port configured/used for llama-server.exe.
func (s *Service) ActivePort() int {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	if s.activePort > 0 {
		return s.activePort
	}
	return DefaultPort
}

func (s *Service) loadedModel() string {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	if s.proc != nil && s.proc.isAlive() {
		return s.loadedModelID
	}
	return ""
}

func (s *Service) serverStatusMap() map[string]any {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	return s.serverStatusMapLocked()
}

func (s *Service) serverStatusMapLocked() map[string]any {
	running := s.proc != nil && s.proc.isAlive()
	if !running && s.serverState == "running" {
		s.serverState = "stopped"
		s.clearLoadedLocked()
	}
	return map[string]any{
		"state":                s.serverState,
		"running":              running && s.serverState == "running",
		"port":                 s.activePort,
		"baseUrl":              fmt.Sprintf("http://127.0.0.1:%d/v1", s.activePort),
		"loadedModelId":        s.loadedModelID,
		"engine":               s.loadedEngine,
		"loadedFormat":         s.loadedFormat,
		"loadedBackend":        s.loadedBackend,
		"requestedBackend":     s.requestedBackend,
		"activeDevice":         s.activeDevice,
		"threads":              s.loadedThreads,
		"threadsBatch":         s.loadedThreadsBatch,
		"batchSize":            s.loadedBatchSize,
		"ubatchSize":           s.loadedUBatchSize,
		"gpuLayers":            s.loadedGPULayers,
		"flashAttn":            s.loadedFlashAttn,
		"flashAttnMode":        s.loadedFlashAttnMode,
		"cacheReuse":           s.loadedCacheReuse,
		"mmapMode":             s.loadedMmapMode,
		"mlock":                s.loadedMlock,
		"npuActive":            false,
		"npuName":              "",
		"fallbackReason":       "",
		"effectiveContextSize": s.effectiveCtxSize,
		"reasoningBudget":      s.loadedReasoningBudg,
		"inFlightRequests":     s.inFlightRequests.Load(),
		"lastActivityMs":       s.lastActivityMs,
		"startedAtMs":          s.startedAtMs,
		"lastError":            s.lastError,
		"warning":              "",
	}
}

func (s *Service) activeDownloadsSnapshot() []map[string]any {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	out := make([]map[string]any, 0, len(s.downloads))
	for _, dl := range s.downloads {
		cp := make(map[string]any, len(dl.snapshot))
		for k, v := range dl.snapshot {
			cp[k] = v
		}
		out = append(out, cp)
	}
	return out
}

func (s *Service) recordDownloadResult(res map[string]any) {
	s.dlMu.Lock()
	s.lastDownloadResult = res
	s.dlMu.Unlock()
}

func (s *Service) lastDownloadResultSnapshot() map[string]any {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	if s.lastDownloadResult == nil {
		return nil
	}
	cp := make(map[string]any, len(s.lastDownloadResult))
	for k, v := range s.lastDownloadResult {
		cp[k] = v
	}
	return cp
}

func (s *Service) setInstallStatus(st map[string]any) {
	s.installMu.Lock()
	s.installStatus = st
	s.installMu.Unlock()
}

func (s *Service) installStatusSnapshot() map[string]any {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if s.installStatus == nil {
		return nil
	}
	cp := make(map[string]any, len(s.installStatus))
	for k, v := range s.installStatus {
		cp[k] = v
	}
	return cp
}

func (s *Service) emitLocalEvent(ev map[string]any) {
	if s.opts.Events == nil || ev == nil {
		return
	}
	s.opts.Events.Publish(contracts.BridgeEvent{
		Callback: "__onAgLocalLlmEvent",
		Args:     []any{ev},
	})
}

func (s *Service) openLogHandle() {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if s.logFile == "" || s.logHandle != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.logFile), 0o700)
	if info, err := os.Stat(s.logFile); err == nil && info.Size() > maxLlamaLogFileBytes {
		prev := s.logFile + ".1"
		_ = os.Remove(prev)
		_ = os.Rename(s.logFile, prev)
	}
	if f, err := os.OpenFile(s.logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		var sz int64
		if st, sErr := f.Stat(); sErr == nil {
			sz = st.Size()
		}
		s.logHandle = f
		s.logFileSize = sz
	}
}

func (s *Service) closeLogHandle() {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if s.logHandle != nil {
		_ = s.logHandle.Close()
		s.logHandle = nil
		s.logFileSize = 0
	}
}

func (s *Service) appendLogLine(line string) {
	clean := strings.TrimRight(line, "\r\n")
	if clean == "" {
		return
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if len(s.recentLogs) >= 300 {
		copy(s.recentLogs, s.recentLogs[1:])
		s.recentLogs[len(s.recentLogs)-1] = clean
	} else {
		s.recentLogs = append(s.recentLogs, clean)
	}
	if s.logFile == "" {
		return
	}
	payload := clean + "\n"
	if s.logHandle != nil {
		if s.logFileSize+int64(len(payload)) > maxLlamaLogFileBytes {
			_ = s.logHandle.Close()
			s.logHandle = nil
			s.logFileSize = 0
			prev := s.logFile + ".1"
			_ = os.Remove(prev)
			_ = os.Rename(s.logFile, prev)
			if f, err := os.OpenFile(s.logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				s.logHandle = f
			}
		}
		if s.logHandle != nil {
			if n, err := s.logHandle.WriteString(payload); err == nil {
				s.logFileSize += int64(n)
			}
			return
		}
	}
	_ = os.MkdirAll(filepath.Dir(s.logFile), 0o700)
	if info, err := os.Stat(s.logFile); err == nil && info.Size() > maxLlamaLogFileBytes {
		prev := s.logFile + ".1"
		_ = os.Remove(prev)
		_ = os.Rename(s.logFile, prev)
	}
	if f, err := os.OpenFile(s.logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString(payload)
		_ = f.Close()
	}
}

func (s *Service) readRecentLogTail() string {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if len(s.recentLogs) == 0 {
		return ""
	}
	joined := strings.Join(s.recentLogs, "\n")
	if len(joined) > recentLogTailBytes {
		joined = joined[len(joined)-recentLogTailBytes:]
		if nl := strings.IndexByte(joined, '\n'); nl >= 0 && nl+1 < len(joined) {
			joined = joined[nl+1:]
		}
	}
	return joined
}

func marshalJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"error":"JSON serialization failed"}`
	}
	return string(b)
}
