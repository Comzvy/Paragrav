//go:build !windows

package localai

// DetectGPU returns a clean CPU fallback summary on non-Windows hosts.
func DetectGPU() GPUInfo {
	return GPUInfo{
		Vendor:        "none",
		StatusMessage: "Desktop CPU inference ready.",
	}
}
