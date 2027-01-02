package localai

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// GPUInfo describes locally detected Windows desktop GPU hardware, live VRAM
// telemetry (via nvidia-smi when available), and GPU driver APIs.
type GPUInfo struct {
	Detected          bool     `json:"detected"`
	Name              string   `json:"name,omitempty"`
	Vendor            string   `json:"vendor"`
	VRAMMB            int64    `json:"vramMb,omitempty"`
	VRAMTotalMB       int64    `json:"vramTotalMb,omitempty"`
	VRAMFreeMB        int64    `json:"vramFreeMb,omitempty"`
	VRAMUsedMB        int64    `json:"vramUsedMb,omitempty"`
	CUDADriverVersion string   `json:"cudaDriverVersion,omitempty"`
	CUDA              bool     `json:"cuda"`
	Vulkan            bool     `json:"vulkan"`
	OpenCL            bool     `json:"opencl"`
	ROCm              bool     `json:"rocm,omitempty"`
	SYCL              bool     `json:"sycl,omitempty"`
	Adapters          []string `json:"adapters"`
	StatusMessage     string   `json:"statusMessage"`
}

// NvidiaSMISnapshot holds one parsed GPU row from `nvidia-smi`.
type NvidiaSMISnapshot struct {
	Name          string
	VRAMTotalMB   int64
	VRAMFreeMB    int64
	VRAMUsedMB    int64
	DriverVersion string
}

type rawGPUAdapter struct {
	Name      string
	VRAMBytes uint64
}

// ParseNvidiaSMICSV parses output of:
// `nvidia-smi --query-gpu=name,memory.total,memory.free,memory.used,driver_version --format=csv,noheader,nounits`
// and selects the GPU with the most available free VRAM.
func ParseNvidiaSMICSV(rawOutput string) (NvidiaSMISnapshot, bool) {
	var best NvidiaSMISnapshot
	found := false

	for _, line := range strings.Split(rawOutput, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		parts := strings.Split(trimmed, ",")
		if len(parts) < 5 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		totalMB, err1 := parseRoundedInt64(parts[1])
		freeMB, err2 := parseRoundedInt64(parts[2])
		usedMB, err3 := parseRoundedInt64(parts[3])
		driver := strings.TrimSpace(parts[4])
		if name == "" || err1 != nil || totalMB <= 0 {
			continue
		}
		if err2 != nil || freeMB < 0 {
			freeMB = 0
		}
		if err3 != nil || usedMB < 0 {
			usedMB = 0
		}
		cand := NvidiaSMISnapshot{
			Name:          name,
			VRAMTotalMB:   totalMB,
			VRAMFreeMB:    freeMB,
			VRAMUsedMB:    usedMB,
			DriverVersion: driver,
		}
		if !found || cand.VRAMFreeMB > best.VRAMFreeMB || (cand.VRAMFreeMB == best.VRAMFreeMB && cand.VRAMTotalMB > best.VRAMTotalMB) {
			best = cand
			found = true
		}
	}
	return best, found
}

func parseRoundedInt64(s string) (int64, error) {
	t := strings.TrimSpace(s)
	if i, err := strconv.ParseInt(t, 10, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, err
	}
	return int64(math.Round(f)), nil
}

// ApplyNvidiaSMISnapshot merges live nvidia-smi telemetry into a GPUInfo struct.
func ApplyNvidiaSMISnapshot(base GPUInfo, snap NvidiaSMISnapshot) GPUInfo {
	out := base
	out.Detected = true
	out.Vendor = "nvidia"
	out.CUDA = true
	if snap.Name != "" {
		out.Name = snap.Name
	}
	if snap.VRAMTotalMB > 0 {
		out.VRAMMB = snap.VRAMTotalMB
		out.VRAMTotalMB = snap.VRAMTotalMB
	}
	out.VRAMFreeMB = snap.VRAMFreeMB
	out.VRAMUsedMB = snap.VRAMUsedMB
	if snap.DriverVersion != "" {
		out.CUDADriverVersion = snap.DriverVersion
	}
	out.StatusMessage = formatGPUStatusMessage(out)
	return out
}

// ParseGPUAdapters filters virtual display adapters and selects the strongest
// physical desktop GPU (prioritizing discrete NVIDIA/AMD/Intel Arc over integrated).
func ParseGPUAdapters(raw []rawGPUAdapter, hasCUDADLL, hasVulkanDLL, hasOpenCLDLL bool) GPUInfo {
	type scored struct {
		name   string
		vendor string
		vramMB int64
		rank   int
	}

	var physical []scored
	seen := make(map[string]bool, len(raw))
	for _, a := range raw {
		name := strings.TrimSpace(a.Name)
		if name == "" || isVirtualDisplayAdapter(name) {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true

		vendor, rank := classifyGPUAdapter(name)
		vramMB := int64(a.VRAMBytes / (1024 * 1024))
		physical = append(physical, scored{
			name:   name,
			vendor: vendor,
			vramMB: vramMB,
			rank:   rank,
		})
	}

	if len(physical) == 0 {
		return GPUInfo{
			Detected:      false,
			Vendor:        "none",
			Adapters:      []string{},
			StatusMessage: fmt.Sprintf("Windows %s CPU inference ready (no dedicated GPU detected).", desktopArchLabel()),
		}
	}

	sort.SliceStable(physical, func(i, j int) bool {
		if physical[i].rank != physical[j].rank {
			return physical[i].rank < physical[j].rank
		}
		return physical[i].vramMB > physical[j].vramMB
	})

	adapters := make([]string, 0, len(physical))
	hasNVIDIA := false
	for _, p := range physical {
		adapters = append(adapters, p.name)
		if p.vendor == "nvidia" {
			hasNVIDIA = true
		}
	}

	best := physical[0]
	info := GPUInfo{
		Detected:    true,
		Name:        best.name,
		Vendor:      best.vendor,
		VRAMMB:      best.vramMB,
		VRAMTotalMB: best.vramMB,
		CUDA:        hasNVIDIA && hasCUDADLL,
		Vulkan:      hasVulkanDLL,
		OpenCL:      hasOpenCLDLL,
		Adapters:    adapters,
	}
	info.StatusMessage = formatGPUStatusMessage(info)
	return info
}

func formatGPUStatusMessage(info GPUInfo) string {
	if !info.Detected || info.Name == "" {
		return fmt.Sprintf("Windows %s CPU inference ready.", desktopArchLabel())
	}
	var apis []string
	if info.CUDA {
		apis = append(apis, "CUDA")
	}
	if info.Vulkan {
		apis = append(apis, "Vulkan")
	}
	if info.OpenCL {
		apis = append(apis, "OpenCL")
	}
	msg := info.Name
	totalMB := info.VRAMTotalMB
	if totalMB <= 0 {
		totalMB = info.VRAMMB
	}
	if info.VRAMFreeMB > 0 && totalMB >= 512 {
		msg += fmt.Sprintf(" (%.1f / %.1f GB VRAM free)", float64(info.VRAMFreeMB)/1024.0, float64(totalMB)/1024.0)
	} else if totalMB >= 512 {
		msg += fmt.Sprintf(" (%.1f GB VRAM)", float64(totalMB)/1024.0)
	}
	if len(apis) > 0 {
		msg += " · " + strings.Join(apis, " / ")
	}
	return msg
}

// RecommendedBackend selects the best local inference accelerator for this PC.
func RecommendedBackend(gpu GPUInfo) string {
	if gpu.CUDA {
		return "cuda"
	}
	if gpu.Detected && gpu.Vulkan {
		return "vulkan"
	}
	return "cpu"
}

// RecommendedGPULayers computes optimal `--n-gpu-layers` from model file size
// and available GPU VRAM (reserving headroom for DWM, KV cache, and compute buffers).
// Returns 99 (full offload) when the model comfortably fits in free VRAM,
// partial offload layers when larger than VRAM, or 0 on CPU-only hosts.
func RecommendedGPULayers(modelSizeBytes int64, gpu GPUInfo) int {
	if !gpu.Detected || (!gpu.CUDA && !gpu.Vulkan && !gpu.OpenCL) {
		return 0
	}
	availVRAM := gpu.VRAMFreeMB
	if availVRAM <= 0 {
		// Fall back to ~80% of total VRAM when live free VRAM isn't reported.
		total := gpu.VRAMTotalMB
		if total <= 0 {
			total = gpu.VRAMMB
		}
		if total > 0 {
			availVRAM = int64(float64(total) * 0.80)
		}
	}
	if availVRAM <= 0 {
		// GPU detected without VRAM size -> attempt full offload.
		return 99
	}
	// Reserve VRAM for Windows compositor + dynamic KV cache + CUDA workspace (scale with VRAM/model size).
	modelMB := bytesToMB(modelSizeBytes)
	reserveMB := int64(768)
	if modelMB > 8192 {
		reserveMB = 1536
	} else if modelMB > 4096 {
		reserveMB = 1024
	}
	usableMB := availVRAM - reserveMB
	if usableMB < 512 {
		return 0
	}
	if modelSizeBytes <= 0 {
		return 99
	}
	// Account for ~15% runtime weight overhead.
	neededMB := int64(math.Round(float64(modelMB) * 1.15))
	if neededMB <= usableMB {
		return 99
	}
	// Partial offload proportional to available VRAM (scale typical layer count by model size).
	estLayers := 32.0
	switch {
	case modelMB >= 18000:
		estLayers = 64.0
	case modelMB >= 10000:
		estLayers = 48.0
	case modelMB >= 5000:
		estLayers = 40.0
	case modelMB >= 2500:
		estLayers = 32.0
	default:
		estLayers = 28.0
	}
	ratio := float64(usableMB) / float64(neededMB)
	layers := int(math.Floor(ratio * estLayers))
	if layers < 4 {
		layers = 4
	}
	if layers > int(estLayers) {
		layers = int(estLayers)
	}
	return layers
}

// RecommendedContextSize picks a desktop-optimal context window given VRAM & RAM.
func RecommendedContextSize(gpu GPUInfo, totalRAMMB int64) int {
	if gpu.Detected && (gpu.CUDA || gpu.Vulkan) {
		vram := gpu.VRAMFreeMB
		if vram <= 0 {
			vram = gpu.VRAMTotalMB
		}
		if vram <= 0 {
			vram = gpu.VRAMMB
		}
		switch {
		case vram >= 10000:
			return 16384
		case vram >= 4000:
			return 8192
		case vram > 0:
			return 4096
		}
	}
	if totalRAMMB > 0 && totalRAMMB <= 9000 {
		return 4096
	}
	return 8192
}

// RecommendedBatchSizes computes optimal llama-server prompt batch and micro-batch sizes
// from GPU VRAM and host RAM.
func RecommendedBatchSizes(gpu GPUInfo, totalRAMMB int64) (batch int, ubatch int) {
	vram := gpu.VRAMTotalMB
	if vram <= 0 {
		vram = gpu.VRAMMB
	}
	if gpu.Detected && vram >= 8000 {
		return 1024, 512
	}
	if (gpu.Detected && vram >= 3500) || totalRAMMB >= 16000 {
		return 512, 512
	}
	return 512, 256
}

func isVirtualDisplayAdapter(name string) bool {
	low := strings.ToLower(name)
	for _, marker := range []string{
		"microsoft basic display",
		"microsoft remote display",
		"virtual display",
		"mumuplayer",
		"parsec virtual",
		"citrix indirect",
		"vmware svga",
		"vbox",
		"virtualbox",
		"spacedesk",
		"luminoncore",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

func classifyGPUAdapter(name string) (vendor string, rank int) {
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "nvidia") || strings.Contains(low, "geforce") || strings.Contains(low, "rtx") || strings.Contains(low, "gtx") || strings.Contains(low, "quadro"):
		return "nvidia", 0
	case strings.Contains(low, "amd") || strings.Contains(low, "radeon"):
		if strings.Contains(low, "rx ") || strings.Contains(low, "pro ") {
			return "amd", 1
		}
		return "amd", 2
	case strings.Contains(low, "intel") && strings.Contains(low, "arc"):
		return "intel", 2
	case strings.Contains(low, "intel"):
		return "intel", 4
	default:
		return "other", 5
	}
}

func desktopArchLabel() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "x86"
	case "arm64":
		return "ARM64"
	default:
		return runtime.GOARCH
	}
}
