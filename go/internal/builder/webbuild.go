package builder

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agy/internal/builder/webpatch"
)

// WebBuildOptions configures web/build.sh bundle assembly and main.js patching.
type WebBuildOptions struct {
	WebDir           string
	AllowMissingNode bool
	SkipMainPatch    bool
}

// WebBundleInfo summarizes a single emitted bundle in web/generated/.
type WebBundleInfo struct {
	Output string
	Size   int
	IIFE   bool
}

// WebBuildResult summarizes the outcome of BuildWebBundles.
type WebBuildResult struct {
	Bundles       []WebBundleInfo
	FragmentCount int
	MainJSPath    string
}

var (
	reIIFEClose1 = regexp.MustCompile(`\)\(\);?$`)
	reIIFEClose2 = regexp.MustCompile(`\}\)\(\);?$`)
	reIIFEClose3 = regexp.MustCompile(`\}\(\);?$`)

	// cosmeticPatchBundles lists non-critical UI overlay patches that can be
	// cleanly bypassed when Safe Mode (?safeMode=1 / sessionStorage.ag_safe_mode=1)
	// is active after an upstream Antigravity UI break.
	cosmeticPatchBundles = map[string]bool{
		"patches/ambient_theme.js":     true,
		"patches/gemini_ui.js":         true,
		"patches/media_zoom.js":        true,
		"patches/plugin_layout.js":     true,
		"patches/context_indicator.js": true,
		"patches/touch_model_menu.js":  true,
		"patches/app_updates.js":       true,
	}
)

// IsAlreadyIIFE ports web/build.sh's awk detector verbatim: strips /* */ block
// comments and // line comments, then inspects the first and last non-empty code
// lines to avoid double-wrapping already-IIFE fragments.
func IsAlreadyIIFE(content string) bool {
	first := ""
	last := ""
	inBlock := false

	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if inBlock {
			if cend := strings.Index(line, "*/"); cend >= 0 {
				line = line[cend+2:]
				inBlock = false
			} else {
				continue
			}
		}
		for {
			cstart := strings.Index(line, "/*")
			if cstart < 0 {
				break
			}
			rest := line[cstart+2:]
			if cend := strings.Index(rest, "*/"); cend >= 0 {
				line = line[:cstart] + rest[cend+2:]
			} else {
				line = line[:cstart]
				inBlock = true
				break
			}
		}
		line = strings.Trim(line, " \t")
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if first == "" {
			first = line
		}
		last = line
	}

	startsIIFE := strings.HasPrefix(first, "(function") ||
		strings.HasPrefix(first, "!function") ||
		strings.HasPrefix(first, "(()")
	endsIIFE := reIIFEClose1.MatchString(last) || reIIFEClose2.MatchString(last) ||
		(strings.HasPrefix(first, "!function") && reIIFEClose3.MatchString(last))
	return startsIIFE && endsIIFE
}

// WebManifestBundle represents a parsed bundle entry from web/src.manifest.
type WebManifestBundle struct {
	Output  string
	IIFE    bool
	Sources []string
}

// ParseWebManifest parses web/src.manifest with exact web/build.sh semantics.
func ParseWebManifest(manifestPath string) ([]WebManifestBundle, error) {
	f, err := os.Open(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("manifest not found: %s", manifestPath)
	}
	defer f.Close()

	var bundles []WebManifestBundle
	var current *WebManifestBundle

	flush := func() {
		if current != nil {
			bundles = append(bundles, *current)
			current = nil
		}
	}

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if line == "bundle" || strings.HasPrefix(line, "bundle ") || strings.HasPrefix(line, "bundle\t") {
			flush()
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return nil, fmt.Errorf("bundle line missing output: %s", line)
			}
			b := WebManifestBundle{}
			if fields[1] == "iife" {
				if len(fields) < 3 || fields[2] == "" {
					return nil, fmt.Errorf("bundle line missing output: %s", line)
				}
				b.IIFE = true
				b.Output = fields[2]
			} else {
				b.Output = fields[1]
			}
			current = &b
			continue
		}
		if strings.HasPrefix(line, "src/") {
			if current == nil {
				return nil, fmt.Errorf("src line before any bundle: %s", line)
			}
			current.Sources = append(current.Sources, line)
			continue
		}
		return nil, fmt.Errorf("unrecognized manifest line: %s", line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	flush()

	if len(bundles) == 0 {
		return nil, fmt.Errorf("no bundles emitted from %s", manifestPath)
	}
	return bundles, nil
}

// BuildWebBundles ports web/build.sh natively in Go: parses web/src.manifest,
// rebuilds web/generated/ from scratch, copies web/main.js -> web/generated/main.js,
// runs native Go webpatch.PatchMainFile, and validates every output with `node --check`
// (failing closed if node is missing unless AllowMissingNode or ALLOW_MISSING_NODE=1).
func BuildWebBundles(opts WebBuildOptions) (*WebBuildResult, error) {
	webDir := opts.WebDir
	if webDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		webDir = filepath.Join(wd, "web")
	}

	manifestPath := filepath.Join(webDir, "src.manifest")
	genDir := filepath.Join(webDir, "generated")

	bundles, err := ParseWebManifest(manifestPath)
	if err != nil {
		return nil, err
	}

	if err := os.RemoveAll(genDir); err != nil {
		return nil, fmt.Errorf("clean %s: %w", genDir, err)
	}
	if err := os.MkdirAll(genDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", genDir, err)
	}

	res := &WebBuildResult{}
	for _, b := range bundles {
		if strings.ContainsRune(b.Output, 0) || strings.Contains(b.Output, "\\") {
			return nil, fmt.Errorf("invalid bundle output path %q", b.Output)
		}
		dest := filepath.Join(genDir, filepath.FromSlash(b.Output))
		if !isInsideDir(genDir, dest) {
			return nil, fmt.Errorf("bundle output %q escapes generated dir", b.Output)
		}

		var buf bytes.Buffer
		for _, srcRel := range b.Sources {
			if strings.ContainsRune(srcRel, 0) || strings.Contains(srcRel, "\\") {
				return nil, fmt.Errorf("invalid source path %q", srcRel)
			}
			srcPath := filepath.Join(webDir, filepath.FromSlash(srcRel))
			if !isInsideDir(webDir, srcPath) {
				return nil, fmt.Errorf("source path %q escapes web dir", srcRel)
			}
			raw, rErr := os.ReadFile(srcPath)
			if rErr != nil {
				return nil, fmt.Errorf("missing source: %s (%w)", srcRel, rErr)
			}
			buf.Write(raw)
			buf.WriteByte('\n')
			res.FragmentCount++
		}

		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, err
		}

		content := buf.Bytes()
		outSlash := filepath.ToSlash(b.Output)
		var outBytes []byte
		if b.IIFE && strings.HasPrefix(outSlash, "patches/") {
			isCosmetic := "false"
			if cosmeticPatchBundles[outSlash] {
				isCosmetic = "true"
			}
			var wrapped bytes.Buffer
			wrapped.WriteString("(function(){\nvar __agExec=function(){\n")
			wrapped.Write(content)
			wrapped.WriteString("\n};\nif(typeof window!==\"undefined\"&&typeof window.__AG_RUN_PATCH__===\"function\"){window.__AG_RUN_PATCH__(")
			wrapped.WriteString(fmt.Sprintf("%q", outSlash))
			wrapped.WriteString(",__agExec,")
			wrapped.WriteString(isCosmetic)
			wrapped.WriteString(");}else{__agExec();}\n})();\n")
			outBytes = wrapped.Bytes()
		} else if b.IIFE && !IsAlreadyIIFE(string(content)) {
			var wrapped bytes.Buffer
			wrapped.WriteString("(function(){\n")
			wrapped.Write(content)
			wrapped.WriteString("\n})();\n")
			outBytes = wrapped.Bytes()
		} else {
			outBytes = content
		}

		if err := os.WriteFile(dest, outBytes, 0o644); err != nil {
			return nil, fmt.Errorf("write bundle %s: %w", dest, err)
		}
		res.Bundles = append(res.Bundles, WebBundleInfo{
			Output: b.Output,
			Size:   len(outBytes),
			IIFE:   b.IIFE,
		})
	}

	if !opts.SkipMainPatch {
		srcMain := filepath.Join(webDir, "main.js")
		if info, stErr := os.Stat(srcMain); stErr != nil || info.IsDir() {
			return nil, fmt.Errorf("main.js not found: %s", srcMain)
		}
		dstMain := filepath.Join(genDir, "main.js")
		if _, err := copyFileWithMode(srcMain, dstMain, 0o644); err != nil {
			return nil, fmt.Errorf("copy main.js -> generated/main.js: %w", err)
		}
		if err := webpatch.PatchMainFile(dstMain); err != nil {
			return nil, fmt.Errorf("patch generated/main.js failed: %w", err)
		}
		res.MainJSPath = dstMain
	}

	fmt.Printf("web: generated %d bundle(s) from %d fragment(s)\n", len(res.Bundles), res.FragmentCount)
	for _, b := range res.Bundles {
		fmt.Printf("  %-42s %8d bytes\n", b.Output, b.Size)
	}

	allowMissingNode := opts.AllowMissingNode || os.Getenv("ALLOW_MISSING_NODE") == "1"
	nodeBin, nodeErr := exec.LookPath("node")
	if nodeErr == nil && nodeBin != "" {
		fmt.Println("node --check:")
		for _, b := range res.Bundles {
			dest := filepath.Join(genDir, filepath.FromSlash(b.Output))
			chkCtx, chkCancel := context.WithTimeout(context.Background(), 30*time.Second)
			cmd := exec.CommandContext(chkCtx, nodeBin, "--check", dest)
			cmd.Stderr = os.Stderr
			err := cmd.Run()
			chkCancel()
			if err != nil {
				return nil, fmt.Errorf("node --check failed: %s (%w)", b.Output, err)
			}
			fmt.Printf("  ok   %s\n", b.Output)
		}
		if res.MainJSPath != "" {
			chkCtx, chkCancel := context.WithTimeout(context.Background(), 30*time.Second)
			cmd := exec.CommandContext(chkCtx, nodeBin, "--check", res.MainJSPath)
			cmd.Stderr = os.Stderr
			err := cmd.Run()
			chkCancel()
			if err != nil {
				return nil, fmt.Errorf("node --check failed: generated/main.js (%w)", err)
			}
		}
	} else if allowMissingNode {
		fmt.Println("node not found; skipped node --check (ALLOW_MISSING_NODE=1)")
	} else {
		return nil, fmt.Errorf("node not found; refusing to ship unvalidated bundles (set ALLOW_MISSING_NODE=1 to override)")
	}

	return res, nil
}
