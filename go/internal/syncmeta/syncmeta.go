package syncmeta

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	jsInterfaceRe      = regexp.MustCompile(`(?m)^\s*@JavascriptInterface\b`)
	codeSpanRe         = regexp.MustCompile("`([^`]+)`")
	mdLinkRe           = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdBoldRe           = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdItalicRe         = regexp.MustCompile(`\*([^*]+)\*`)
	wsRe               = regexp.MustCompile(`\s+`)
	subBulletRe        = regexp.MustCompile(`^\s+[-*]\s+`)
	htmlRelVerRe       = regexp.MustCompile(`(<[^>]*\bdata-release-version\b[^>]*>)[^<]*(</[^>]+>)`)
	htmlCoreVerRe      = regexp.MustCompile(`(<[^>]*\bdata-core-version\b[^>]*>)[^<]*(</[^>]+>)`)
	htmlRelAPKRe       = regexp.MustCompile(`(<[^>]*\bdata-release-apk\b[^>]*>)[^<]*(</[^>]+>)`)
	htmlBridgeCountRe  = regexp.MustCompile(`(<[^>]*\bdata-android-bridge-count\b[^>]*>)[^<]*(</[^>]+>)`)
	archHeaderRe       = regexp.MustCompile(`\*\*Paragrav\*\* \(` + "`" + `v[0-9A-Za-z.+-]+` + "`" + ` / ` + "`" + `versionCode [0-9]+` + "`" + `, upstream ` + "`" + `language_server` + "`" + ` ` + "`" + `v[0-9A-Za-z.+-]+` + "`" + ` / ` + "`" + `[^` + "`" + `]+` + "`" + `\)`)
	archAndroid1Re     = regexp.MustCompile(`AndroidBridge \(\d+\)`)
	archAndroid2Re     = regexp.MustCompile(`window\.Android` + "`" + ` \(\*\*\d+\*\* methods`)
	archAndroid3Re     = regexp.MustCompile(`\*\*` + "`" + `AndroidBridge` + "`" + `\*\*: \*\*\d+\*\* ` + "`" + `@JavascriptInterface` + "`")
	archRemoteRe       = regexp.MustCompile(`window\.AgyRemoteBridge` + "`" + ` \(\d+\)`)
	archSplashRe       = regexp.MustCompile(`SplashRetryBridge` + "`" + ` \(\d+\)`)
)

func detectRoot() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	dir := cwd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "config", "app.env")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return cwd
}

func parseEnvFile(p string) (map[string]string, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	env := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		env[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return env, nil
}

func countJSInterfaces(p string) int {
	raw, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	return len(jsInterfaceRe.FindAllIndex(raw, -1))
}

func cleanMD(s string) string {
	s = strings.TrimSpace(s)
	s = codeSpanRe.ReplaceAllString(s, "$1")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdBoldRe.ReplaceAllString(s, "$1")
	s = mdItalicRe.ReplaceAllString(s, "$1")
	return strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
}

func extractHighlights(rnPath string, limit int) []string {
	raw, err := os.ReadFile(rnPath)
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	highlights := []string{}
	inLatest := false
	for i := 0; i < len(lines) && len(highlights) < limit; i++ {
		line := lines[i]
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "## ") {
			if inLatest {
				break
			}
			inLatest = true
			continue
		}
		if inLatest && strings.HasPrefix(line, "- ") {
			head := cleanMD(line[2:])
			if strings.HasSuffix(head, ":") && i+1 < len(lines) && subBulletRe.MatchString(lines[i+1]) {
				detail := cleanMD(subBulletRe.ReplaceAllString(lines[i+1], ""))
				if detail != "" {
					head = head + " " + detail
				}
				for i+1 < len(lines) && subBulletRe.MatchString(lines[i+1]) {
					i++
				}
			}
			if head != "" {
				highlights = append(highlights, strings.TrimRight(head, ": "))
			}
		}
	}
	return highlights
}

type releaseMeta struct {
	Version              string   `json:"version"`
	VersionCode          any      `json:"version_code"`
	CoreVersion          string   `json:"core_version"`
	BuildID              string   `json:"build_id"`
	AndroidBridgeMethods int      `json:"android_bridge_methods"`
	RemoteBridgeMethods  int      `json:"remote_bridge_methods"`
	SplashBridgeMethods  int      `json:"splash_bridge_methods"`
	Highlights           []string `json:"highlights"`
}

func updateFile(root, rel, newText string, checkOnly bool, changed *[]string) error {
	full := filepath.Join(root, filepath.FromSlash(rel))
	oldBytes, err := os.ReadFile(full)
	if err == nil && string(oldBytes) == newText {
		return nil
	}
	*changed = append(*changed, rel)
	if !checkOnly {
		return os.WriteFile(full, []byte(newText), 0o644)
	}
	return nil
}

// Run executes agy-sync-meta and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	checkOnly := false
	root := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--check":
			checkOnly = true
		case "--root":
			if i+1 < len(args) {
				i++
				root = args[i]
			}
		case "-h", "--help":
			_, _ = fmt.Fprintln(stdout, "Usage: agy-sync-meta [--check] [--root <dir>]")
			return 0
		}
	}
	if root == "" {
		root = detectRoot()
	}

	env, err := parseEnvFile(filepath.Join(root, "config", "app.env"))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] Failed to read config/app.env: %v\n", err)
		return 1
	}
	var lock struct {
		CoreVersion string `json:"core_version"`
		BuildID     string `json:"build_id"`
	}
	if lockRaw, err := os.ReadFile(filepath.Join(root, "config", "upstream.lock.json")); err == nil {
		_ = json.Unmarshal(lockRaw, &lock)
	}

	appVer := strings.TrimPrefix(env["APP_VERSION_NAME"], "v")
	versionCode := env["APP_VERSION_CODE"]
	coreVer := env["CORE_VERSION"]
	if coreVer == "" {
		coreVer = lock.CoreVersion
	}
	coreVer = strings.TrimPrefix(coreVer, "v")
	if appVer == "" || coreVer == "" {
		_, _ = fmt.Fprintln(stderr, "[ERROR] Missing APP_VERSION_NAME or CORE_VERSION in config/app.env")
		return 1
	}

	appTag := "v" + appVer
	coreTag := "v" + coreVer

	androidBridge := countJSInterfaces(filepath.Join(root, "app/src/main/kotlin/com/paragrav/bridge/AndroidBridge.kt"))
	remoteBridge := countJSInterfaces(filepath.Join(root, "app/src/main/kotlin/com/paragrav/remote/RemoteWorkspaceBridge.kt"))
	splashBridge := countJSInterfaces(filepath.Join(root, "app/src/main/kotlin/com/paragrav/ui/splash/SplashRetryBridge.kt"))
	highlights := extractHighlights(filepath.Join(root, "RELEASE_NOTES.md"), 6)

	var changed []string

	// 1. site/index.html
	htmlRel := "site/index.html"
	if raw, err := os.ReadFile(filepath.Join(root, htmlRel)); err == nil {
		html := string(raw)
		html = htmlRelVerRe.ReplaceAllString(html, "${1}"+appTag+"${2}")
		html = htmlCoreVerRe.ReplaceAllString(html, "${1}"+coreTag+"${2}")
		html = htmlRelAPKRe.ReplaceAllString(html, "${1}Paragrav-"+appTag+"-arm64.apk${2}")
		if androidBridge > 0 {
			html = htmlBridgeCountRe.ReplaceAllString(html, "${1}"+strconv.Itoa(androidBridge)+"${2}")
		}
		if err := updateFile(root, htmlRel, html, checkOnly, &changed); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
	}

	// 2. site/release-meta.json
	var vc any = versionCode
	if n, err := strconv.Atoi(versionCode); err == nil {
		vc = n
	}
	meta := releaseMeta{
		Version:              appTag,
		VersionCode:          vc,
		CoreVersion:          coreTag,
		BuildID:              lock.BuildID,
		AndroidBridgeMethods: androidBridge,
		RemoteBridgeMethods:  remoteBridge,
		SplashBridgeMethods:  splashBridge,
		Highlights:           highlights,
	}
	var metaBuf bytes.Buffer
	enc := json.NewEncoder(&metaBuf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
		return 1
	}
	if err := updateFile(root, "site/release-meta.json", metaBuf.String(), checkOnly, &changed); err != nil {
		_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
		return 1
	}

	// 3. docs/ARCHITECTURE.md
	archRel := "docs/ARCHITECTURE.md"
	if raw, err := os.ReadFile(filepath.Join(root, archRel)); err == nil {
		arch := string(raw)
		if versionCode != "" && lock.BuildID != "" {
			done := false
			arch = archHeaderRe.ReplaceAllStringFunc(arch, func(m string) string {
				if done {
					return m
				}
				done = true
				return fmt.Sprintf("**Paragrav** (`%s` / `versionCode %s`, upstream `language_server` `%s` / `%s`)", appTag, versionCode, coreTag, lock.BuildID)
			})
		}
		if androidBridge > 0 {
			n := strconv.Itoa(androidBridge)
			arch = archAndroid1Re.ReplaceAllString(arch, "AndroidBridge ("+n+")")
			arch = archAndroid2Re.ReplaceAllString(arch, "window.Android` (**"+n+"** methods")
			arch = archAndroid3Re.ReplaceAllString(arch, "**`AndroidBridge`**: **"+n+"** `@JavascriptInterface`")
		}
		if remoteBridge > 0 {
			arch = archRemoteRe.ReplaceAllString(arch, "window.AgyRemoteBridge` ("+strconv.Itoa(remoteBridge)+")")
		}
		if splashBridge > 0 {
			arch = archSplashRe.ReplaceAllString(arch, "SplashRetryBridge` ("+strconv.Itoa(splashBridge)+")")
		}
		if err := updateFile(root, archRel, arch, checkOnly, &changed); err != nil {
			_, _ = fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
	}

	if checkOnly {
		if len(changed) > 0 {
			_, _ = fmt.Fprintln(stdout, "[OUT OF SYNC] Run: (cd go && go run ./cmd/agy-sync-meta)")
			for _, rel := range changed {
				_, _ = fmt.Fprintf(stdout, "  - %s\n", rel)
			}
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "[OK] Metadata in sync: %s (core %s, AndroidBridge=%d, Remote=%d, Splash=%d)\n", appTag, coreTag, androidBridge, remoteBridge, splashBridge)
		return 0
	}

	status := "Already in sync"
	if len(changed) > 0 {
		status = "Updated"
	}
	_, _ = fmt.Fprintf(stdout, "[OK] %s: %s (code %s, core %s, AndroidBridge=%d, Remote=%d, Splash=%d, highlights=%d)\n", status, appTag, versionCode, coreTag, androidBridge, remoteBridge, splashBridge, len(highlights))
	for _, rel := range changed {
		_, _ = fmt.Fprintf(stdout, "  - %s\n", rel)
	}
	return 0
}
