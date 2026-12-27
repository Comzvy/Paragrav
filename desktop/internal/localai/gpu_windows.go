//go:build windows

package localai

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

const (
	displayClassRegPath = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	nvidiaSMITimeout    = 4 * time.Second // NVIDIA Optimus laptop dGPUs waking from D3cold can take ~1.7-2.5s
	nvidiaSMICacheTTL   = 30 * time.Second
)

var (
	gpuRegOnce   sync.Once
	gpuRegCached GPUInfo

	smiMu        sync.Mutex
	smiLastQuery time.Time
	smiCached    NvidiaSMISnapshot
	smiHasSnap   bool
	smiInFlight  chan struct{}
)

// DetectGPU inspects Windows display adapter registry entries, System32 GPU
// runtime DLLs (nvcuda.dll, vulkan-1.dll, OpenCL.dll), and live NVIDIA VRAM
// telemetry via `nvidia-smi` (cached 30s with singleflight + stale-while-revalidate
// so Optimus laptops never stutter on UI state polls).
func DetectGPU() GPUInfo {
	gpuRegOnce.Do(func() {
		gpuRegCached = detectWindowsRegistryGPU()
	})
	info := gpuRegCached
	info.Adapters = append([]string(nil), gpuRegCached.Adapters...)

	if info.Vendor == "nvidia" || info.CUDA {
		if snap, ok := queryNvidiaSMICached(); ok {
			info = ApplyNvidiaSMISnapshot(info, snap)
		}
	}
	return info
}

func queryNvidiaSMICached() (NvidiaSMISnapshot, bool) {
	smiMu.Lock()
	hasCompletedOnce := !smiLastQuery.IsZero()
	fresh := hasCompletedOnce && time.Since(smiLastQuery) < nvidiaSMICacheTTL
	if fresh {
		snap, ok := smiCached, smiHasSnap
		smiMu.Unlock()
		return snap, ok
	}

	// After the first query completes, serve the cached snapshot immediately and
	// refresh asynchronously so Optimus D3cold wakes never stall UI calls.
	if hasCompletedOnce {
		snap, ok := smiCached, smiHasSnap
		if smiInFlight == nil {
			done := make(chan struct{})
			smiInFlight = done
			prevSnap, prevOK := smiCached, smiHasSnap
			go refreshNvidiaSMIAsync(done, prevSnap, prevOK)
		}
		smiMu.Unlock()
		return snap, ok
	}

	// Cold start: coalesce concurrent callers via singleflight so only one
	// nvidia-smi.exe process is spawned.
	if smiInFlight != nil {
		waitCh := smiInFlight
		smiMu.Unlock()
		<-waitCh
		smiMu.Lock()
		snap, ok := smiCached, smiHasSnap
		smiMu.Unlock()
		return snap, ok
	}
	done := make(chan struct{})
	smiInFlight = done
	prevSnap, prevOK := smiCached, smiHasSnap
	smiMu.Unlock()

	return refreshNvidiaSMIAsync(done, prevSnap, prevOK)
}

func refreshNvidiaSMIAsync(done chan struct{}, prevSnap NvidiaSMISnapshot, prevOK bool) (NvidiaSMISnapshot, bool) {
	snap, ok := runNvidiaSMI()

	smiMu.Lock()
	smiLastQuery = time.Now()
	if ok {
		smiCached = snap
		smiHasSnap = true
	} else if prevOK {
		// Preserve last known live telemetry on transient nvidia-smi hiccup.
		snap = prevSnap
		ok = true
	}
	if smiInFlight == done {
		smiInFlight = nil
	}
	close(done)
	smiMu.Unlock()
	return snap, ok
}

func runNvidiaSMI() (NvidiaSMISnapshot, bool) {
	smiBin, err := exec.LookPath("nvidia-smi.exe")
	if err != nil {
		sysRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
		if sysRoot == "" {
			sysRoot = `C:\Windows`
		}
		var fallbacks []string
		fallbacks = append(fallbacks, filepath.Join(sysRoot, "System32", "nvidia-smi.exe"))
		if pf := strings.TrimSpace(os.Getenv("ProgramFiles")); pf != "" {
			fallbacks = append(fallbacks, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe"))
		}
		for _, cand := range fallbacks {
			if fileExistsNonEmpty(cand) {
				smiBin = cand
				break
			}
		}
		if smiBin == "" {
			return NvidiaSMISnapshot{}, false
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), nvidiaSMITimeout)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		smiBin,
		"--query-gpu=name,memory.total,memory.free,memory.used,driver_version",
		"--format=csv,noheader,nounits",
	)
	applyHiddenWindowAttr(cmd)
	out, err := cmd.Output()
	if err != nil {
		return NvidiaSMISnapshot{}, false
	}
	return ParseNvidiaSMICSV(string(out))
}

func detectWindowsRegistryGPU() GPUInfo {
	var raw []rawGPUAdapter

	key, err := registry.OpenKey(registry.LOCAL_MACHINE, displayClassRegPath, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		subkeys, _ := key.ReadSubKeyNames(-1)
		for _, sub := range subkeys {
			if len(sub) != 4 || sub[0] < '0' || sub[0] > '9' {
				continue
			}
			sk, sErr := registry.OpenKey(key, sub, registry.QUERY_VALUE)
			if sErr != nil {
				continue
			}
			desc, _, _ := sk.GetStringValue("DriverDesc")
			var vramBytes uint64
			if qw, _, qErr := sk.GetIntegerValue("HardwareInformation.qwMemorySize"); qErr == nil && qw > 0 {
				vramBytes = qw
			} else if dw, _, dErr := sk.GetIntegerValue("HardwareInformation.MemorySize"); dErr == nil && dw > 0 {
				vramBytes = dw
			} else if bin, _, bErr := sk.GetBinaryValue("HardwareInformation.MemorySize"); bErr == nil {
				switch {
				case len(bin) >= 8:
					vramBytes = binary.LittleEndian.Uint64(bin[:8])
				case len(bin) >= 4:
					vramBytes = uint64(binary.LittleEndian.Uint32(bin[:4]))
				}
			}
			_ = sk.Close()

			if strings.TrimSpace(desc) != "" {
				raw = append(raw, rawGPUAdapter{
					Name:      strings.TrimSpace(desc),
					VRAMBytes: vramBytes,
				})
			}
		}
	}

	sysRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	sys32 := filepath.Join(sysRoot, "System32")
	hasCUDA := fileExistsNonEmpty(filepath.Join(sys32, "nvcuda.dll"))
	hasVulkan := fileExistsNonEmpty(filepath.Join(sys32, "vulkan-1.dll"))
	hasOpenCL := fileExistsNonEmpty(filepath.Join(sys32, "OpenCL.dll"))
	hasROCm := fileExistsNonEmpty(filepath.Join(sys32, "amdhip64.dll")) || fileExistsNonEmpty(filepath.Join(sys32, "amdhip64_6.dll"))
	hasSYCL := fileExistsNonEmpty(filepath.Join(sys32, "ze_loader.dll"))

	info := ParseGPUAdapters(raw, hasCUDA, hasVulkan, hasOpenCL)
	if info.Detected {
		if info.Vendor == "amd" && hasROCm {
			info.ROCm = true
		}
		if info.Vendor == "intel" && hasSYCL {
			info.SYCL = true
		}
	}
	return info
}

func fileExistsNonEmpty(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}
