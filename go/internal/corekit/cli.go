package corekit

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"agy/internal/agycommon"
)

const mainHelp = `agy-core-kit - Paragrav ARM64 Core archive, ELF validator, bundle assembler & manifest CLI

USAGE:
  agy-core-kit <SUBCOMMAND> [OPTIONS]

SUBCOMMANDS:
  detect <file>
      Detect artifact format: tar_gz | elf | unknown | not_found (exit 0 for tar_gz/elf, 1 else)

  unpack | extract <src> <dest> [binary_name=language_server]
      Extract target binary from a .tar.gz archive or copy a raw ELF binary

  chmod [--exec|--read] <path>
      Set POSIX executable (| 0o555) or readable (| 0o444) permissions (default: --exec)

  validate | validate-elf <binary> [--checksums <checksums.json>] [--archive <tar.gz>]
      Validate ELF64 LE + AArch64 + ET_EXEC|ET_DYN, plus optional checksums/size verification

  checksum <file> [expected_sha256]
      Print 1 MiB streaming SHA-256 (1 arg) or verify against expected digest (2 args)

  assemble --core-bin <bin> [--module-root <dir>] --out-dir <dir> [--dry-run]
      Assemble full runtime asset bundle and manifest.json (or dry-run input validation)

  manifest-build <runtime_dir> [out_manifest]
      Generate schema-1 manifest.json (defaults to <runtime_dir>/manifest.json)

  verify | manifest-verify <manifest_json> <target_dir>
      Verify every file in target_dir against manifest.json SHA-256 digests

  verify-pipeline [--core-dir <dir>]
      Run full 5-step Core module verification pipeline

OPTIONS:
  -h, --help, help    Print this help message
  -V, --version       Print version information`

func defaultCoreDir() string {
	cand := filepath.Join("modules", "core")
	if info, err := os.Stat(cand); err == nil && info.IsDir() {
		return cand
	}
	return "."
}

// Run executes the agy-core-kit CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "Missing subcommand. Run 'agy-core-kit --help' for usage.")
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "-h", "--help", "help":
		_, _ = fmt.Fprintln(stdout, mainHelp)
		return 0
	case "-V", "--version":
		_, _ = fmt.Fprintf(stdout, "agy-core-kit %s\n", Version)
		return 0
	case "detect":
		if len(rest) != 1 {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit detect <file>")
			return 2
		}
		fmtType := DetectType(rest[0])
		_, _ = fmt.Fprintln(stdout, fmtType)
		if fmtType == TypeTarGz || fmtType == TypeELF {
			return 0
		}
		return 1
	case "unpack", "extract":
		if len(rest) < 2 || len(rest) > 3 {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit unpack <src> <dest> [binary_name=language_server]")
			return 2
		}
		binName := DefaultBinaryName
		if len(rest) == 3 {
			binName = rest[2]
		}
		ok, err := ExtractCore(rest[0], rest[1], binName)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		if !ok {
			_, _ = fmt.Fprintln(stderr, "[ERROR] Extracted file is empty or missing")
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "[OK] Extracted %s -> %s\n", binName, rest[1])
		return 0
	case "chmod":
		mode := "exec"
		var target string
		for _, a := range rest {
			switch a {
			case "--exec":
				mode = "exec"
			case "--read":
				mode = "read"
			default:
				if strings.HasPrefix(a, "-") {
					_, _ = fmt.Fprintf(stderr, "Unknown option %q\n", a)
					return 2
				}
				target = a
			}
		}
		if target == "" {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit chmod [--exec|--read] <path>")
			return 2
		}
		var err error
		if mode == "read" {
			err = MakeReadable(target)
		} else {
			err = MakeExecutable(target)
		}
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	case "validate", "validate-elf":
		var binPath, checksums, archive string
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "--checksums" && i+1 < len(rest):
				i++
				checksums = rest[i]
			case strings.HasPrefix(a, "--checksums="):
				checksums = strings.TrimPrefix(a, "--checksums=")
			case a == "--archive" && i+1 < len(rest):
				i++
				archive = rest[i]
			case strings.HasPrefix(a, "--archive="):
				archive = strings.TrimPrefix(a, "--archive=")
			case strings.HasPrefix(a, "-"):
				_, _ = fmt.Fprintf(stderr, "Unknown option %q\n", a)
				return 2
			default:
				binPath = a
			}
		}
		if binPath == "" {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit validate <binary> [--checksums <checksums.json>] [--archive <tar.gz>]")
			return 2
		}
		elfType, err := ValidateBinaryWithSpec(binPath, checksums, archive)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "[OK] Valid ELF64 AArch64 (%s): %s\n", elfType, binPath)
		return 0
	case "checksum":
		if len(rest) < 1 || len(rest) > 2 {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit checksum <file> [expected_sha256]")
			return 2
		}
		sum, err := agycommon.SHA256File1M(rest[0])
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		if len(rest) == 2 {
			exp := strings.ToLower(strings.TrimSpace(rest[1]))
			if sum != exp {
				_, _ = fmt.Fprintf(stderr, "[ERROR] SHA-256 mismatch: got %s, expected %s\n", sum, exp)
				return 1
			}
			_, _ = fmt.Fprintf(stdout, "[OK] SHA-256 verified: %s\n", sum)
			return 0
		}
		_, _ = fmt.Fprintln(stdout, sum)
		return 0
	case "assemble":
		var coreBin, moduleRoot, outDir string
		dryRun := false
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "--core-bin" && i+1 < len(rest):
				i++
				coreBin = rest[i]
			case strings.HasPrefix(a, "--core-bin="):
				coreBin = strings.TrimPrefix(a, "--core-bin=")
			case a == "--module-root" && i+1 < len(rest):
				i++
				moduleRoot = rest[i]
			case strings.HasPrefix(a, "--module-root="):
				moduleRoot = strings.TrimPrefix(a, "--module-root=")
			case a == "--out-dir" && i+1 < len(rest):
				i++
				outDir = rest[i]
			case strings.HasPrefix(a, "--out-dir="):
				outDir = strings.TrimPrefix(a, "--out-dir=")
			case a == "--dry-run":
				dryRun = true
			case strings.HasPrefix(a, "-"):
				_, _ = fmt.Fprintf(stderr, "Unknown option %q\n", a)
				return 2
			}
		}
		if coreBin == "" || outDir == "" {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit assemble --core-bin <bin> [--module-root <dir>] --out-dir <dir> [--dry-run]")
			return 2
		}
		if moduleRoot == "" {
			moduleRoot = defaultCoreDir()
		}
		if err := AssembleRuntime(coreBin, moduleRoot, outDir, dryRun, stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	case "manifest-build":
		if len(rest) < 1 || len(rest) > 2 {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit manifest-build <runtime_dir> [out_manifest]")
			return 2
		}
		outManifest := filepath.Join(rest[0], "manifest.json")
		if len(rest) == 2 {
			outManifest = rest[1]
		}
		m, err := BuildManifest(rest[0], outManifest)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "[OK] Generated manifest with %d file(s): %s\n", len(m.Files), outManifest)
		return 0
	case "verify", "manifest-verify":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "Usage: agy-core-kit verify <manifest_json> <target_dir>")
			return 2
		}
		errs, err := VerifyManifestDetailed(rest[0], rest[1])
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		if len(errs) > 0 {
			for _, e := range errs {
				_, _ = fmt.Fprintf(stderr, "[FAIL] %s\n", e)
			}
			return 1
		}
		_, _ = fmt.Fprintln(stdout, "[OK] Manifest verification passed")
		return 0
	case "verify-pipeline":
		coreDir := defaultCoreDir()
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "--core-dir" && i+1 < len(rest):
				i++
				coreDir = rest[i]
			case strings.HasPrefix(a, "--core-dir="):
				coreDir = strings.TrimPrefix(a, "--core-dir=")
			case strings.HasPrefix(a, "-"):
				_, _ = fmt.Fprintf(stderr, "Unknown option %q\n", a)
				return 2
			}
		}
		if err := RunVerifyPipeline(coreDir, stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "Unknown subcommand '%s'. Run 'agy-core-kit --help' for usage.\n", sub)
		return 2
	}
}
