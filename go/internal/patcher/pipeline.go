package patcher

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"agy/internal/agycommon"
)

// Version matches the legacy Rust crate version.
const Version = "1.0.0"

// ActiveModuleNames lists all 12 core binary patch modules in execution order.
var ActiveModuleNames = []string{
	"cli_gate",
	"enterprise_auth",
	"faccessat",
	"fchmodat",
	"pidfd",
	"sigill_handler",
	"resolv_redirect",
	"crash_suppressor",
	"pty_shell",
	"nosandbox",
	"plugin_cli",
	"checkpoint_cap",
}

const usageText = `Paragrav modular core binary patcher.

Usage:
  agy-patcher <target> [OPTIONS]

Arguments:
  <target>                       Path to staged core binary

Options:
  --verify                       Verify presence of patches without modifying
  --dry-run                      Compute patches without writing
  --allow-missing                Tolerate missing signatures
  --manifest <path>              Optional path to output manifest JSON report
  --skip-gates, --no-bypass, --no-gates
                                 Disable region and auth gates bypass
  -h, --help                     Show this help message and exit
  -V, --version                  Show version information and exit`

var atomicTmpSeq uint64

// PipelineConfig configures a patcher CLI invocation.
type PipelineConfig struct {
	Target       string
	Verify       bool
	DryRun       bool
	AllowMissing bool
	Manifest     string
	SkipGates    bool
}

// PipelineRunResult summarizes one in-memory pipeline run.
type PipelineRunResult struct {
	OK            bool
	SHA256Initial string
	SHA256Final   string
	GroupResults  []map[string]any
	Report        map[string]any
}

// ParseArgs parses CLI arguments (excluding argv[0]).
func ParseArgs(args []string) (cfg PipelineConfig, showHelp, showVersion bool, err error) {
	endOfOpts := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !endOfOpts {
			switch {
			case arg == "-h" || arg == "--help":
				return cfg, true, false, nil
			case arg == "-V" || arg == "--version":
				return cfg, false, true, nil
			case arg == "--verify":
				cfg.Verify = true
				continue
			case arg == "--dry-run":
				cfg.DryRun = true
				continue
			case arg == "--allow-missing":
				cfg.AllowMissing = true
				continue
			case arg == "--skip-gates" || arg == "--no-bypass" || arg == "--no-gates":
				cfg.SkipGates = true
				continue
			case arg == "--manifest":
				if i+1 >= len(args) {
					return cfg, false, false, fmt.Errorf("Option --manifest requires a path argument")
				}
				i++
				if args[i] == "" {
					return cfg, false, false, fmt.Errorf("Option --manifest requires a non-empty path")
				}
				cfg.Manifest = args[i]
				continue
			case arg == "--":
				endOfOpts = true
				continue
			case strings.HasPrefix(arg, "--manifest="):
				val := strings.TrimPrefix(arg, "--manifest=")
				if val == "" {
					return cfg, false, false, fmt.Errorf("Option --manifest requires a non-empty path")
				}
				cfg.Manifest = val
				continue
			case strings.HasPrefix(arg, "-"):
				return cfg, false, false, fmt.Errorf("Unknown argument: %s", arg)
			}
		}
		if cfg.Target != "" {
			return cfg, false, false, fmt.Errorf("Unexpected positional argument: %s", arg)
		}
		cfg.Target = arg
	}
	if cfg.Target == "" {
		return cfg, false, false, fmt.Errorf("Missing required argument: <target>")
	}
	return cfg, false, false, nil
}

func formatSizeWithCommas(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// RunPipelineOnBytes executes all 12 patch modules against data in-place.
func RunPipelineOnBytes(data []byte, targetLabel string, mode PipelineMode, stdout io.Writer) PipelineRunResult {
	shaInit := agycommon.SHA256Bytes(data)
	patchOpts := PatchOptions{
		Verify:       mode.Verify,
		DryRun:       mode.DryRun,
		AllowMissing: mode.AllowMissing,
	}

	_, _ = fmt.Fprintf(stdout, "[*] Core target: %s (%s bytes)\n", targetLabel, formatSizeWithCommas(len(data)))
	_, _ = fmt.Fprintf(stdout, "[*] Initial SHA-256: %s\n", shaInit)
	if mode.SkipGates {
		_, _ = fmt.Fprintln(stdout, "[*] Gate bypass disabled (--no-bypass/--skip-gates): skipping cli_gate & enterprise_auth")
	}

	groups := make([]map[string]any, 0, len(ActiveModuleNames))
	var elfCtx *ElfContext
	overallOK := true

	for _, modName := range ActiveModuleNames {
		if mode.SkipGates && (modName == "cli_gate" || modName == "enterprise_auth") {
			_, _ = fmt.Fprintf(stdout, "  [SKIP] %-20s: bypass disabled\n", modName)
			groups = append(groups, map[string]any{
				"name":   modName,
				"status": "skipped_no_bypass",
			})
			continue
		}

		var outcome PatchOutcome
		switch modName {
		case "cli_gate":
			outcome = applyCLIGate(data, patchOpts)
		case "enterprise_auth":
			outcome = applyEnterpriseAuth(data, patchOpts)
		case "faccessat":
			if elfCtx == nil {
				elfCtx = ScanELFContext(data)
			}
			outcome = applyMovzSyscallRetarget(data, elfCtx, patchOpts, "faccessat", "syscall.faccessat2", faccessat2Imm, faccessatImm)
		case "fchmodat":
			if elfCtx == nil {
				elfCtx = ScanELFContext(data)
			}
			outcome = applyMovzSyscallRetarget(data, elfCtx, patchOpts, "fchmodat", "syscall.fchmodat2", fchmodat2Imm, fchmodatImm)
		case "pidfd":
			if elfCtx == nil {
				elfCtx = ScanELFContext(data)
			}
			outcome = applyPidfd(data, elfCtx, patchOpts)
		case "sigill_handler":
			outcome = applySigillHandler(data, patchOpts)
		case "resolv_redirect":
			outcome = applyResolvRedirect(data, patchOpts)
		case "crash_suppressor":
			outcome = applyCrashSuppressor(data, patchOpts)
		case "pty_shell":
			outcome = applyPTYShell(data, patchOpts)
		case "nosandbox":
			outcome = applyNoSandbox(data, patchOpts)
		case "plugin_cli":
			if elfCtx == nil {
				elfCtx = ScanELFContext(data)
			}
			outcome = applyPluginCLI(data, elfCtx, patchOpts)
		case "checkpoint_cap":
			outcome = applyCheckpointCap(data, patchOpts)
		}

		tag := "FAIL"
		if outcome.OK {
			tag = "OK"
		}
		_, _ = fmt.Fprintf(stdout, "  [%s] %-20s: %s\n", tag, modName, outcome.Status())
		groups = append(groups, outcome.Info)
		if !outcome.OK {
			overallOK = false
			break
		}
	}

	if !overallOK {
		return PipelineRunResult{
			OK:            false,
			SHA256Initial: shaInit,
			SHA256Final:   shaInit,
			GroupResults:  groups,
		}
	}
	shaFinal := shaInit
	if !mode.Verify {
		shaFinal = agycommon.SHA256Bytes(data)
	}
	var report map[string]any
	if !mode.Verify {
		report = BuildReport(targetLabel, shaInit, shaFinal, len(data), groups, mode, true)
	}
	return PipelineRunResult{
		OK:            true,
		SHA256Initial: shaInit,
		SHA256Final:   shaFinal,
		GroupResults:  groups,
		Report:        report,
	}
}

func writeAtomic(targetPath string, data []byte, preserveModeFrom string) error {
	dir := filepath.Dir(targetPath)
	pid := os.Getpid()
	var tmpPath string
	var out *os.File
	for i := 0; i < 64; i++ {
		seq := atomic.AddUint64(&atomicTmpSeq, 1) - 1
		cand := filepath.Join(dir, fmt.Sprintf(".agy_patch.%d.%d.tmp", pid, seq))
		f, err := os.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			tmpPath = cand
			out = f
			break
		}
		if os.IsExist(err) {
			continue
		}
		return err
	}
	if out == nil {
		return fmt.Errorf("failed to allocate unique atomic temp file")
	}
	_, wErr := out.Write(data)
	if wErr == nil && preserveModeFrom != "" {
		if info, err := os.Stat(preserveModeFrom); err == nil {
			_ = out.Chmod(info.Mode().Perm())
		}
	}
	syncErr := out.Sync()
	closeErr := out.Close()
	if wErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if wErr != nil {
			return wErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// Run executes the agy-patcher CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	cfg, showHelp, showVersion, err := ParseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %v\n\n%s\n", err, usageText)
		return 2
	}
	if showHelp {
		_, _ = fmt.Fprintln(stdout, usageText)
		return 0
	}
	if showVersion {
		_, _ = fmt.Fprintf(stdout, "agy-patcher %s\n", Version)
		return 0
	}

	skipGates := cfg.SkipGates || os.Getenv("NO_BYPASS") == "1" || os.Getenv("SKIP_GATES") == "1"
	info, err := os.Stat(cfg.Target)
	if err != nil || !info.Mode().IsRegular() {
		_, _ = fmt.Fprintf(stderr, "[FATAL] Target binary not found: %s\n", cfg.Target)
		return 1
	}
	data, err := os.ReadFile(cfg.Target)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[FATAL] Failed to read %s: %v\n", cfg.Target, err)
		return 1
	}

	mode := PipelineMode{
		Verify:       cfg.Verify,
		DryRun:       cfg.DryRun,
		AllowMissing: cfg.AllowMissing,
		SkipGates:    skipGates,
	}
	res := RunPipelineOnBytes(data, cfg.Target, mode, stdout)
	if !res.OK {
		_, _ = fmt.Fprintln(stderr, "[FATAL] One or more patch modules failed! Aborting without write.")
		return 1
	}
	if mode.Verify {
		_, _ = fmt.Fprintln(stdout, "\n[OK] Verification PASSED: Core binary contains all required patch signatures.")
		return 0
	}
	_, _ = fmt.Fprintf(stdout, "[*] Final SHA-256:   %s\n", res.SHA256Final)

	if !mode.DryRun {
		if res.SHA256Initial != res.SHA256Final {
			if err := writeAtomic(cfg.Target, data, cfg.Target); err != nil {
				_, _ = fmt.Fprintf(stderr, "[FATAL] Failed to commit patches to %s: %v\n", cfg.Target, err)
				return 1
			}
			_, _ = fmt.Fprintf(stdout, "[OK] Patches committed to: %s\n", cfg.Target)
		} else {
			_, _ = fmt.Fprintln(stdout, "[OK] Binary was already patched. No bytes changed.")
		}
	}

	if cfg.Manifest != "" && res.Report != nil {
		if parent := filepath.Dir(cfg.Manifest); parent != "" && parent != "." {
			if err := os.MkdirAll(parent, 0o755); err != nil {
				_, _ = fmt.Fprintf(stderr, "[FATAL] Failed to create manifest dir: %v\n", err)
				return 1
			}
		}
		serialized, err := agycommon.MarshalPrettyJSON(res.Report)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[FATAL] Failed to serialize manifest: %v\n", err)
			return 1
		}
		if err := writeAtomic(cfg.Manifest, []byte(serialized+"\n"), ""); err != nil {
			_, _ = fmt.Fprintf(stderr, "[FATAL] Failed to write manifest %s: %v\n", cfg.Manifest, err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "[*] Report saved to: %s\n", cfg.Manifest)
	}
	return 0
}
