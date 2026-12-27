//go:build windows

package localai

import (
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	hklmCPURegPath = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`

	relationProcessorCore = 0

	procInfoExHeaderSize = 8 // Relationship (DWORD) + Size (DWORD)
)

var (
	cpuDetectOnce   sync.Once
	cpuDetectCached CPUInfo

	modKernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetLogicalProcessorInfoEx  = modKernel32.NewProc("GetLogicalProcessorInformationEx")
)

func DetectCPU() CPUInfo {
	cpuDetectOnce.Do(func() {
		logical := runtime.NumCPU()
		if logical < 1 {
			logical = 1
		}
		name := readWindowsCPUName()
		physical := readWindowsPhysicalCoreCount(logical)
		features := detectCPUFeatures()
		cpuDetectCached = CPUInfo{
			Name:               name,
			LogicalCores:       logical,
			PhysicalCores:      physical,
			Features:           features,
			RecommendedThreads: computeRecommendedCPUThreads(logical, physical),
		}
	})
	out := cpuDetectCached
	out.Features = append([]string(nil), cpuDetectCached.Features...)
	return out
}

func readWindowsCPUName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, hklmCPURegPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	name, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}

func readWindowsPhysicalCoreCount(logicalFallback int) int {
	// Query required buffer size with RelationProcessorCore (0).
	var returned uint32
	r, _, _ := procGetLogicalProcessorInfoEx.Call(
		uintptr(relationProcessorCore),
		0,
		0,
		uintptr(unsafe.Pointer(&returned)),
	)
	if r == 0 && returned == 0 {
		return fallbackPhysicalCores(logicalFallback)
	}
	buf := make([]byte, returned)
	r, _, _ = procGetLogicalProcessorInfoEx.Call(
		uintptr(relationProcessorCore),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&returned)),
	)
	if r == 0 || returned <= uint32(procInfoExHeaderSize) {
		return fallbackPhysicalCores(logicalFallback)
	}
	count := 0
	offset := uint32(0)
	limit := returned
	if int(limit) > len(buf) {
		limit = uint32(len(buf))
	}
	for offset+procInfoExHeaderSize <= limit {
		size := *(*uint32)(unsafe.Pointer(&buf[offset+4]))
		if size < procInfoExHeaderSize {
			break
		}
		count++
		offset += size
	}
	if count <= 0 || count > logicalFallback {
		return fallbackPhysicalCores(logicalFallback)
	}
	return count
}

func fallbackPhysicalCores(logical int) int {
	if logical <= 1 {
		return 1
	}
	phys := logical / 2
	if phys < 1 {
		phys = 1
	}
	return phys
}
