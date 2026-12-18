// Package core supervises the optional Windows language_server.exe child
// process for Paragrav Desktop, handling binary discovery, onboarding state
// seeding in an isolated directory, dynamic CLI flag probing, strict Windows
// environment isolation, readiness probing, log streaming, external URL
// detection, Job Object teardown, and graceful standalone fallback.
package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"paragrav-desktop/internal/config"
)

// DiscoveryCandidate records one candidate location checked during binary discovery.
type DiscoveryCandidate struct {
	Source string
	Path   string
}

// DiscoveryCandidates returns the ordered list of language_server.exe locations
// per the Paragrav Desktop discovery contract:
//  1. Explicit CLI flag (--core-bin)
//  2. Persisted desktop preference (CoreBinaryPath)
//  3. Managed app-local core path (paths.CoreBinaryFile: %LOCALAPPDATA%\Paragrav\core\v2.42.0\language_server.exe)
//  4. Sibling to running executable (<exeDir>\core\language_server.exe)
//  5. Host Antigravity installation (%LOCALAPPDATA%\Programs\antigravity\resources\bin\language_server.exe)
func DiscoveryCandidates(explicitPath, prefsPath string, paths *config.Paths, exeDir, localAppData string) []DiscoveryCandidate {
	out := make([]DiscoveryCandidate, 0, 5)
	add := func(source, p string) {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return
		}
		out = append(out, DiscoveryCandidate{Source: source, Path: trimmed})
	}

	add("cli", explicitPath)
	add("prefs", prefsPath)
	if paths != nil {
		add("managed", paths.CoreBinaryFile)
	}
	if strings.TrimSpace(exeDir) != "" {
		add("exe-sibling", filepath.Join(exeDir, "core", "language_server.exe"))
	}
	if strings.TrimSpace(localAppData) != "" {
		add("host-install", filepath.Join(localAppData, "Programs", "antigravity", "resources", "bin", "language_server.exe"))
	}
	return out
}

// DiscoverBinary finds the first existing regular file among the canonical
// language_server.exe discovery candidates.
func DiscoverBinary(explicitPath, prefsPath string, paths *config.Paths) (string, error) {
	exeDir := ""
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		exeDir = filepath.Dir(exe)
	}
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	return discoverBinaryFromCandidates(DiscoveryCandidates(explicitPath, prefsPath, paths, exeDir, localAppData))
}

func discoverBinaryFromCandidates(candidates []DiscoveryCandidate) (string, error) {
	seen := make(map[string]bool, len(candidates))
	checked := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand.Path)
		if err != nil {
			abs = cand.Path
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			continue
		}
		seen[key] = true
		checked = append(checked, fmt.Sprintf("%s=%s", cand.Source, abs))
		if info, err := os.Stat(abs); err == nil && !info.IsDir() && info.Size() > 0 {
			return abs, nil
		}
	}
	return "", fmt.Errorf("language_server.exe not found (checked: %s)", strings.Join(checked, "; "))
}

// ParseStampVersion extracts a concise human-readable version/stamp summary
// from `language_server.exe --stamp` output, falling back to a path version
// hint (e.g. "v2.42.0") when stamp output is unavailable.
func ParseStampVersion(stampOutput, binPath string) string {
	var cl, builtOn string
	for _, rawLine := range strings.Split(stampOutput, "\n") {
		line := strings.TrimSpace(rawLine)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "built at cl:"):
			cl = strings.TrimSpace(line[len("built at cl:"):])
		case strings.HasPrefix(lower, "cl:"):
			cl = strings.TrimSpace(line[len("cl:"):])
		case strings.HasPrefix(lower, "built on:"):
			builtOn = strings.TrimSpace(line[len("built on:"):])
		}
	}

	pathHint := extractVersionHintFromPath(binPath)
	switch {
	case pathHint != "" && cl != "":
		return fmt.Sprintf("%s (CL %s)", pathHint, cl)
	case cl != "" && builtOn != "":
		return fmt.Sprintf("CL %s (%s)", cl, builtOn)
	case cl != "":
		return "CL " + cl
	case pathHint != "":
		return pathHint
	case strings.TrimSpace(stampOutput) != "":
		first := strings.TrimSpace(strings.Split(stampOutput, "\n")[0])
		if len(first) > 80 {
			first = first[:80]
		}
		return first
	default:
		return ""
	}
}

func extractVersionHintFromPath(binPath string) string {
	norm := strings.ReplaceAll(binPath, "\\", "/")
	for _, part := range strings.Split(norm, "/") {
		trimmed := strings.TrimSpace(part)
		if len(trimmed) >= 4 && (trimmed[0] == 'v' || trimmed[0] == 'V') && trimmed[1] >= '0' && trimmed[1] <= '9' && strings.Contains(trimmed, ".") {
			return "v" + trimmed[1:]
		}
	}
	return ""
}

// ProbeBinaryVersion invokes `<binPath> --stamp` with a short timeout and
// returns a concise version string.
func ProbeBinaryVersion(ctx context.Context, binPath string) string {
	if strings.TrimSpace(binPath) == "" {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binPath, "--stamp")
	applyHiddenWindowAttr(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return extractVersionHintFromPath(binPath)
	}
	return ParseStampVersion(string(out), binPath)
}
