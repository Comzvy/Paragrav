package envkit

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
)

// PortCheckResult reports loopback port availability.
type PortCheckResult struct {
	Port      int     `json:"port"`
	Available bool    `json:"available"`
	Error     *string `json:"error"`
}

// CheckPortAvailable tests binding a TCP socket to host:port (default host 127.0.0.1).
func CheckPortAvailable(port int, host string) PortCheckResult {
	if host == "" {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		msg := err.Error()
		return PortCheckResult{Port: port, Available: false, Error: &msg}
	}
	_ = ln.Close()
	return PortCheckResult{Port: port, Available: true, Error: nil}
}

// PreflightResult summarizes host architecture, storage, and writability checks.
type PreflightResult struct {
	OK         bool   `json:"ok"`
	Arch       string `json:"arch"`
	IsAarch64  bool   `json:"is_aarch64"`
	FreeDiskMB int64  `json:"free_disk_mb"`
	SpaceOK    bool   `json:"space_ok"`
	WriteOK    bool   `json:"write_ok"`
	AppRoot    string `json:"app_root"`
}

// RunPreflight checks ARM64 architecture, disk space >= minMBFree, and write access on appRoot.
func RunPreflight(appRoot string, minMBFree int64) PreflightResult {
	if appRoot == "" {
		if paths, err := LoadPaths("", ""); err == nil && paths["app_root"] != "" {
			appRoot = paths["app_root"]
		} else if h := os.Getenv("HOME"); h != "" {
			appRoot = h
		} else {
			appRoot = "/data/user/0/com.paragrav/files"
		}
	}
	if minMBFree <= 0 {
		minMBFree = 250
	}

	arch := strings.ToLower(runtime.GOARCH)
	isAarch64 := arch == "arm64" || arch == "aarch64"

	var freeMB int64
	writeOK := false
	if info, err := os.Stat(appRoot); err == nil && info.IsDir() {
		if _, _, freeBytes, err := getDiskUsage(appRoot); err == nil {
			freeMB = int64(freeBytes / (1024 * 1024))
		}
		writeOK = isDirWritable(appRoot)
	}
	spaceOK := freeMB >= minMBFree
	ok := isAarch64 && spaceOK && writeOK

	return PreflightResult{
		OK:         ok,
		Arch:       arch,
		IsAarch64:  isAarch64,
		FreeDiskMB: freeMB,
		SpaceOK:    spaceOK,
		WriteOK:    writeOK,
		AppRoot:    appRoot,
	}
}
