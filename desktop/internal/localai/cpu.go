package localai

import (
	"runtime"
	"strings"

	"golang.org/x/sys/cpu"
)

// CPUInfo describes host CPU topology and instruction-set capabilities used
// for local LLM threading recommendations and UI presentation.
type CPUInfo struct {
	Name               string   `json:"name,omitempty"`
	LogicalCores       int      `json:"logicalCores"`
	PhysicalCores      int      `json:"physicalCores"`
	Features           []string `json:"features"`
	RecommendedThreads int      `json:"recommendedThreads"`
}

func detectCPUFeatures() []string {
	out := make([]string, 0, 8)
	if cpu.X86.HasAVX2 {
		out = append(out, "avx2")
	}
	if cpu.X86.HasAVX512F {
		out = append(out, "avx512f")
	}
	if cpu.X86.HasAVX512VNNI {
		out = append(out, "avx512vnni")
	}
	if cpu.X86.HasFMA {
		out = append(out, "fma")
	}
	if cpu.X86.HasF16C {
		out = append(out, "f16c")
	}
	if cpu.X86.HasSSE42 {
		out = append(out, "sse4.2")
	}
	if runtime.GOARCH == "arm64" {
		if cpu.ARM64.HasASIMD {
			out = append(out, "neon")
		}
		if cpu.ARM64.HasASIMDDP {
			out = append(out, "dotprod")
		}
		if cpu.ARM64.HasI8MM {
			out = append(out, "i8mm")
		}
	}
	return out
}

// computeRecommendedCPUThreads chooses an optimal llama.cpp thread count.
// Prefers physical cores (avoiding SMT/hyperthread contention) clamped to [2, 24],
// or logical cores when the host has 2 or fewer logical CPUs.
func computeRecommendedCPUThreads(logical, physical int) int {
	if logical <= 0 {
		logical = runtime.NumCPU()
	}
	if logical < 1 {
		logical = 1
	}
	if logical <= 2 {
		return logical
	}
	if physical <= 0 || physical > logical {
		physical = logical / 2
	}
	if physical < 2 {
		physical = 2
	}
	if physical > 24 {
		physical = 24
	}
	return physical
}

func formatCPUFeatureString(features []string) string {
	if len(features) == 0 {
		return ""
	}
	upper := make([]string, len(features))
	for i, f := range features {
		upper[i] = strings.ToUpper(strings.TrimSpace(f))
	}
	return strings.Join(upper, " / ")
}
