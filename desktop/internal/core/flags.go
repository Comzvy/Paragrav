package core

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// FlagCapabilities captures which optional CLI flags a language_server binary
// accepts. Both `--help` output AND `--stamp --<flag>` probing are used so
// hidden flags omitted from `--help` (such as `--enable_sidecars` and
// `--read_hub_auth_secret_from_stdin` in v2.41.3 / v2.42.0) are detected
// accurately without crashing on unsupported flags.
type FlagCapabilities struct {
	Stamp                      bool   `json:"stamp"`
	EnableSidecars             bool   `json:"enableSidecars"`
	ReadHubAuthSecretFromStdin bool   `json:"readHubAuthSecretFromStdin"`
	GeminiDir                  bool   `json:"geminiDir"`
	ExitOnStdinClose           bool   `json:"exitOnStdinClose"`
	HTTPServerPort             bool   `json:"httpServerPort"`
	HTTPSServerPort            bool   `json:"httpsServerPort"`
	CSRFToken                  bool   `json:"csrfToken"`
	CloudCodeEndpoint          bool   `json:"cloudCodeEndpoint"`
	ParentPipePath             bool   `json:"parentPipePath"`
	StampOutput                string `json:"stampOutput,omitempty"`
	RawHelp                    string `json:"-"`
}

var helpFlagTokenRe = regexp.MustCompile(`(?m)(?:^|[\s,(])--?([A-Za-z][A-Za-z0-9_-]{1,63})(?:[\s=,:\[\)]|$)`)

type candidateFlagSpec struct {
	name     string
	probeArg string
	get      func(*FlagCapabilities) bool
	set      func(*FlagCapabilities, bool)
}

var candidateFlags = []candidateFlagSpec{
	{
		name:     "enable_sidecars",
		probeArg: "--enable_sidecars",
		get:      func(c *FlagCapabilities) bool { return c.EnableSidecars },
		set:      func(c *FlagCapabilities, v bool) { c.EnableSidecars = v },
	},
	{
		name:     "read_hub_auth_secret_from_stdin",
		probeArg: "--read_hub_auth_secret_from_stdin",
		get:      func(c *FlagCapabilities) bool { return c.ReadHubAuthSecretFromStdin },
		set:      func(c *FlagCapabilities, v bool) { c.ReadHubAuthSecretFromStdin = v },
	},
	{
		name:     "gemini_dir",
		probeArg: "--gemini_dir=",
		get:      func(c *FlagCapabilities) bool { return c.GeminiDir },
		set:      func(c *FlagCapabilities, v bool) { c.GeminiDir = v },
	},
	{
		name:     "exit_on_stdin_close",
		probeArg: "--exit_on_stdin_close",
		get:      func(c *FlagCapabilities) bool { return c.ExitOnStdinClose },
		set:      func(c *FlagCapabilities, v bool) { c.ExitOnStdinClose = v },
	},
	{
		name:     "http_server_port",
		probeArg: "--http_server_port=0",
		get:      func(c *FlagCapabilities) bool { return c.HTTPServerPort },
		set:      func(c *FlagCapabilities, v bool) { c.HTTPServerPort = v },
	},
	{
		name:     "https_server_port",
		probeArg: "--https_server_port=0",
		get:      func(c *FlagCapabilities) bool { return c.HTTPSServerPort },
		set:      func(c *FlagCapabilities, v bool) { c.HTTPSServerPort = v },
	},
	{
		name:     "csrf_token",
		probeArg: "--csrf_token=",
		get:      func(c *FlagCapabilities) bool { return c.CSRFToken },
		set:      func(c *FlagCapabilities, v bool) { c.CSRFToken = v },
	},
	{
		name:     "cloud_code_endpoint",
		probeArg: "--cloud_code_endpoint=",
		get:      func(c *FlagCapabilities) bool { return c.CloudCodeEndpoint },
		set:      func(c *FlagCapabilities, v bool) { c.CloudCodeEndpoint = v },
	},
	{
		name:     "parent_pipe_path",
		probeArg: "--parent_pipe_path=",
		get:      func(c *FlagCapabilities) bool { return c.ParentPipePath },
		set:      func(c *FlagCapabilities, v bool) { c.ParentPipePath = v },
	},
}

// ParseHelpFlags extracts advertised flag names from `--help` output.
func ParseHelpFlags(helpOutput string) map[string]bool {
	found := make(map[string]bool)
	matches := helpFlagTokenRe.FindAllStringSubmatch(helpOutput, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(m[1]))
		if name != "" {
			found[name] = true
		}
	}
	return found
}

// ProbeFlags runs `<binPath> --help` (10s timeout) and, when `--stamp` is
// supported, additionally probes any hidden candidate flags concurrently via
// `<binPath> --stamp <flag>` (exit 0 = supported).
func ProbeFlags(ctx context.Context, binPath string) (*FlagCapabilities, error) {
	if strings.TrimSpace(binPath) == "" {
		return nil, fmt.Errorf("core binary path is empty")
	}

	caps := &FlagCapabilities{}

	// Step 1: Run `--help` once (Go flag.FlagSet prints help to stderr and exits 0 or 2).
	helpOut, helpErr := runProbeCommand(ctx, 10*time.Second, binPath, "--help")
	caps.RawHelp = helpOut
	advertised := ParseHelpFlags(helpOut)
	for _, spec := range candidateFlags {
		if advertised[spec.name] {
			spec.set(caps, true)
		}
	}
	if advertised["stamp"] {
		caps.Stamp = true
	}

	// Step 2: Check whether `--stamp` exits 0 cleanly (never starts a server).
	stampOut, stampErr := runProbeCommand(ctx, 10*time.Second, binPath, "--stamp")
	if stampErr == nil {
		caps.Stamp = true
		caps.StampOutput = strings.TrimSpace(stampOut)

		// Step 3: Probe any candidate flags not already advertised in `--help`
		// concurrently so hidden flags (such as `--enable_sidecars` and
		// `--read_hub_auth_secret_from_stdin`) are detected without adding
		// sequential startup latency.
		var wg sync.WaitGroup
		results := make([]bool, len(candidateFlags))
		for i, spec := range candidateFlags {
			if spec.get(caps) {
				continue
			}
			wg.Add(1)
			go func(idx int, probeArg string) {
				defer wg.Done()
				if _, err := runProbeCommand(ctx, 6*time.Second, binPath, "--stamp", probeArg); err == nil {
					results[idx] = true
				}
			}(i, spec.probeArg)
		}
		wg.Wait()
		for i, supported := range results {
			if supported {
				candidateFlags[i].set(caps, true)
			}
		}
	} else if helpOut == "" && helpErr != nil {
		// Neither `--help` nor `--stamp` produced output or succeeded.
		return caps, fmt.Errorf("probe %s failed: %w", binPath, helpErr)
	}

	return caps, nil
}

func runProbeCommand(ctx context.Context, timeout time.Duration, binPath string, args ...string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binPath, args...)
	applyHiddenWindowAttr(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
