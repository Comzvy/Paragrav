//go:build !windows

package localai

import "runtime"

// DetectCPU returns host CPU topology and capabilities on non-Windows systems.
func DetectCPU() CPUInfo {
	logical := runtime.NumCPU()
	if logical < 1 {
		logical = 1
	}
	physical := logical / 2
	if physical < 1 {
		physical = 1
	}
	return CPUInfo{
		LogicalCores:       logical,
		PhysicalCores:      physical,
		Features:           detectCPUFeatures(),
		RecommendedThreads: computeRecommendedCPUThreads(logical, physical),
	}
}
