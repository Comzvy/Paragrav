package releasenotes

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agy/internal/agycommon"
)

const (
	repoURL    = "https://github.com/Comzvy/Paragrav"
	certSHA256 = "08:06:EC:BC:F5:22:95:65:F3:E3:0C:0C:55:6D:9E:4F:84:39:4D:61:C9:FF:F5:1C:C9:28:28:ED:52:7A:D3:BE"
)

var (
	detailsOpenRe  = regexp.MustCompile(`(?i)<details([\s>]|$)`)
	detailsCloseRe = regexp.MustCompile(`(?i)</details\s*>`)
	rcIntroRe      = regexp.MustCompile("^Paragrav `v[0-9]+\\.[0-9]+\\.[0-9]+-[^`]+`.*(pre-release|Upgrades seamlessly)")
	htmlTagRe      = regexp.MustCompile(`<[^>]*>`)
	wsCollapseRe   = regexp.MustCompile(`\s+`)
	catChunkRe     = regexp.MustCompile(`<span class="rn-cat-title">[^<]*<span class="rn-count">\([0-9]+\)</span></span>`)
	digitsRe       = regexp.MustCompile(`^[0-9]+$`)
)

func detectRoot() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	dir := cwd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "RELEASE_NOTES.md")); err == nil {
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

func readEnvKey(p, key string) string {
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return readEnvKeyFromText(string(raw), key)
}

func readEnvKeyFromText(text, key string) string {
	prefix := key + "="
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return ""
}

func lookupSHA256Sums(distDir, filename string) string {
	if distDir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(distDir, "SHA256SUMS.txt"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name == filename {
			return fields[0]
		}
	}
	return ""
}

func resolveArtifactSHA(distDir, filename, fallbackArg string) string {
	if s := lookupSHA256Sums(distDir, filename); s != "" {
		return s
	}
	if fallbackArg != "" {
		return fallbackArg
	}
	if distDir != "" {
		cand := filepath.Join(distDir, filename)
		if info, err := os.Stat(cand); err == nil && info.Mode().IsRegular() {
			if sum, err := agycommon.SHA256File1M(cand); err == nil {
				return sum
			}
		}
	}
	return ""
}

func isLegacySigning(v string) bool {
	base := v
	if i := strings.IndexAny(base, "-+"); i >= 0 {
		base = base[:i]
	}
	parts := strings.Split(base, ".")
	if len(parts) < 3 || !digitsRe.MatchString(parts[0]) || !digitsRe.MatchString(parts[1]) || !digitsRe.MatchString(parts[2]) {
		return false
	}
	maj, _ := strconv.Atoi(parts[0])
	min, _ := strconv.Atoi(parts[1])
	pat, _ := strconv.Atoi(parts[2])
	return maj == 2 && (min < 38 || (min == 38 && pat <= 2))
}

func findPrevTag(repoRoot, v string) string {
	cmd := exec.Command("git", "-c", "safe.directory="+repoRoot, "-C", repoRoot, "tag", "-l", "v*", "--sort=v:refname")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	documented := make(map[string]bool)
	if rn, err := os.ReadFile(filepath.Join(repoRoot, "RELEASE_NOTES.md")); err == nil {
		for _, line := range strings.Split(string(rn), "\n") {
			t := strings.TrimRight(line, " \t\r")
			if strings.HasPrefix(t, "## v") {
				documented[t[3:]] = true
			}
		}
	}
	cur := "v" + v
	var prevDoc, prevAny string
	found := false
	for _, raw := range strings.Split(string(out), "\n") {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if tag == cur {
			found = true
			if prevDoc != "" {
				return prevDoc
			}
			return prevAny
		}
		prevAny = tag
		if documented[tag] {
			prevDoc = tag
		}
	}
	if !found {
		if prevDoc != "" && prevDoc != cur {
			return prevDoc
		}
		if prevAny != "" && prevAny != cur {
			return prevAny
		}
	}
	return ""
}

func extractSection(rnText, v string) string {
	allLines := strings.Split(strings.ReplaceAll(rnText, "\r\n", "\n"), "\n")
	target := "## v" + v
	inSec := false
	inFence := false
	depth := 0
	var lines []string
	for _, line := range allLines {
		trimmed := strings.TrimRight(line, " \t")
		if !inSec {
			if trimmed == target {
				inSec = true
				depth = 0
				inFence = false
			}
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "```") {
			inFence = !inFence
			lines = append(lines, line)
			continue
		}
		if !inFence {
			if depth == 0 && (strings.HasPrefix(line, "## ") || (strings.HasPrefix(line, "---") && strings.TrimSpace(line) == "---")) {
				break
			}
			opens := len(detailsOpenRe.FindAllStringIndex(line, -1))
			closes := len(detailsCloseRe.FindAllStringIndex(line, -1))
			if closes > 0 && opens == 0 && depth == 0 {
				break
			}
			if depth+opens-closes < 0 {
				break
			}
			depth = depth + opens - closes
		}
		lines = append(lines, line)
	}

	var out []string
	for i := 0; i < len(lines); {
		if strings.HasPrefix(lines[i], ">") && strings.TrimSpace(strings.TrimPrefix(lines[i], ">")) == "[!IMPORTANT]" {
			j := i
			hasFP := false
			for j < len(lines) && strings.HasPrefix(lines[j], ">") {
				low := strings.ToLower(lines[j])
				if strings.Contains(low, "08:06:ec:bc") || strings.Contains(low, "bf:13:2f:22") {
					hasFP = true
				}
				j++
			}
			if hasFP {
				i = j
				for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
					i++
				}
				continue
			}
		}
		out = append(out, lines[i])
		i++
	}
	start := 0
	for start < len(out) && strings.TrimSpace(out[start]) == "" {
		start++
	}
	end := len(out)
	for end > start && strings.TrimSpace(out[end-1]) == "" {
		end--
	}
	return strings.Join(out[start:end], "\n")
}

func extractRCRollup(rnText, baseVer, curTag string) (labels string, body string) {
	allLines := strings.Split(strings.ReplaceAll(rnText, "\r\n", "\n"), "\n")
	target := "## v" + baseVer + "-"
	var labelList []string
	var bodyParts []string
	inSec := false
	inFence := false
	curLbl := ""
	var secLines []string

	flush := func() {
		if !inSec {
			return
		}
		start := 0
		for start < len(secLines) && (strings.TrimSpace(secLines[start]) == "" || rcIntroRe.MatchString(secLines[start])) {
			start++
		}
		end := len(secLines)
		for end > start && strings.TrimSpace(secLines[end-1]) == "" {
			end--
		}
		if start < end {
			part := "#### " + curLbl + "\n" + strings.Join(secLines[start:end], "\n")
			bodyParts = append(bodyParts, part)
		}
		inSec = false
		secLines = nil
	}

	for _, line := range allLines {
		trimmed := strings.TrimRight(line, " \t")
		if !inFence && strings.HasPrefix(trimmed, target) {
			flush()
			lbl := trimmed[3:]
			if lbl == curTag {
				continue
			}
			labelList = append(labelList, lbl)
			inSec = true
			curLbl = lbl
			continue
		}
		if inSec {
			if strings.HasPrefix(strings.TrimLeft(line, " \t"), "```") {
				inFence = !inFence
				secLines = append(secLines, line)
				continue
			}
			if !inFence && (strings.HasPrefix(line, "## ") || (strings.HasPrefix(line, "---") && strings.TrimSpace(line) == "---")) {
				flush()
				continue
			}
			secLines = append(secLines, line)
		}
	}
	flush()
	return formatRCLabels(labelList), strings.Join(bodyParts, "\n\n")
}

func formatRCLabels(labelList []string) string {
	switch len(labelList) {
	case 0:
		return ""
	case 1, 2:
		return strings.Join(labelList, ", ")
	default:
		newest := labelList[0]
		oldest := labelList[len(labelList)-1]
		return fmt.Sprintf("%s–%s, %d releases", oldest, newest, len(labelList))
	}
}

func stripTags(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(wsCollapseRe.ReplaceAllString(s, " "))
	return html.UnescapeString(s)
}

func betweenTag(src, startTag, endTag string) string {
	idx := strings.Index(src, startTag)
	if idx < 0 {
		return ""
	}
	rest := src[idx+len(startTag):]
	epos := strings.Index(rest, endTag)
	if epos < 0 {
		return ""
	}
	return rest[:epos]
}

func extractUpstreamChangelog(htmlText, coreVer, link string) string {
	needle := fmt.Sprintf(`id="rel-hub-%s"`, coreVer)
	idx := strings.Index(htmlText, needle)
	if idx < 0 {
		return ""
	}
	art := htmlText[idx:]
	if end := strings.Index(art, "</article>"); end >= 0 {
		art = art[:end]
	}
	dateTxt := stripTags(betweenTag(art, `<time class="rn-date-text">`, "</time>"))
	headline := stripTags(betweenTag(art, `<h3 class="rn-headline">`, "</h3>"))
	summary := stripTags(betweenTag(art, `<div class="rn-summary">`, "</div>"))
	if headline == "" && summary == "" {
		return ""
	}
	var cats []string
	for _, chunk := range catChunkRe.FindAllString(art, -1) {
		lbl := strings.ReplaceAll(stripTags(chunk), " (", " (")
		if lbl != "" {
			cats = append(cats, lbl)
		}
	}
	var sb strings.Builder
	if dateTxt != "" {
		fmt.Fprintf(&sb, "### Upstream Antigravity Hub `v%s` (%s)\n\n", coreVer, dateTxt)
	} else {
		fmt.Fprintf(&sb, "### Upstream Antigravity Hub `v%s`\n\n", coreVer)
	}
	if headline != "" {
		fmt.Fprintf(&sb, "**%s**\n\n", headline)
	}
	if summary != "" {
		fmt.Fprintf(&sb, "%s\n\n", summary)
	}
	if len(cats) > 0 {
		fmt.Fprintf(&sb, "*%s · [Full official changelog →](%s)*", strings.Join(cats, " · "), link)
	} else {
		fmt.Fprintf(&sb, "*[Full official changelog →](%s)*", link)
	}
	return sb.String()
}

// Run executes agy-release-notes and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || args[0] == "" {
		_, _ = fmt.Fprintln(stderr, "Usage: agy-release-notes <version-without-v> [dist_dir] [apk_size_bytes] [sha256]")
		return 1
	}
	v := strings.TrimPrefix(args[0], "v")
	distDir := ""
	sizeArg := ""
	argSHA := ""
	if len(args) >= 2 {
		distDir = args[1]
	}
	if len(args) >= 3 {
		sizeArg = args[2]
	}
	if len(args) >= 4 {
		argSHA = args[3]
	}

	repoRoot := detectRoot()
	apk := fmt.Sprintf("Paragrav-v%s-arm64.apk", v)
	desktopZip := fmt.Sprintf("Paragrav-desktop-portable-v%s-windows-amd64.zip", v)
	desktopInstaller := fmt.Sprintf("Paragrav-setup-v%s-windows-amd64.exe", v)

	appEnvPath := filepath.Join(repoRoot, "config", "app.env")
	appVer := readEnvKey(appEnvPath, "APP_VERSION_NAME")
	coreVer := ""
	if v == appVer {
		coreVer = readEnvKey(appEnvPath, "CORE_VERSION")
	} else {
		cmd := exec.Command("git", "-c", "safe.directory="+repoRoot, "-C", repoRoot, "show", "v"+v+":config/app.env")
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.Output(); err == nil {
			coreVer = readEnvKeyFromText(string(out), "CORE_VERSION")
		}
		if coreVer == "" {
			coreVer = readEnvKey(appEnvPath, "CORE_VERSION")
		}
	}

	sha := resolveArtifactSHA(distDir, apk, argSHA)
	desktopSHA := resolveArtifactSHA(distDir, desktopZip, "")
	desktopInstSHA := resolveArtifactSHA(distDir, desktopInstaller, "")

	sizeBytes := int64(0)
	if n, err := strconv.ParseInt(sizeArg, 10, 64); err == nil && n > 0 {
		sizeBytes = n
	} else if distDir != "" {
		if info, err := os.Stat(filepath.Join(distDir, apk)); err == nil && info.Mode().IsRegular() {
			sizeBytes = info.Size()
		}
	}
	sizeLabel := ""
	if sizeBytes > 0 {
		sizeLabel = fmt.Sprintf("%.1f MB", float64(sizeBytes)/1048576.0)
	}

	prev := findPrevTag(repoRoot, v)
	legacy := isLegacySigning(v)

	rnText := ""
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "RELEASE_NOTES.md")); err == nil {
		rnText = string(raw)
	}
	defaultNotes := fmt.Sprintf("See [RELEASE_NOTES.md](%s/blob/main/RELEASE_NOTES.md).", repoURL)
	notes := extractSection(rnText, v)
	if notes == "" {
		notes = defaultNotes
	}

	rcTitle := "Included Pre-release Changes"
	baseVer := v
	if dash := strings.IndexByte(v, '-'); dash >= 0 {
		baseVer = v[:dash]
		rcTitle = "Previous Pre-release Changes"
	}
	if rcLabels, rcBody := extractRCRollup(rnText, baseVer, "v"+v); rcLabels != "" && rcBody != "" {
		if notes == defaultNotes {
			notes = fmt.Sprintf("See [RELEASE_NOTES.md](%s/blob/main/RELEASE_NOTES.md) for the full release summary.\n\n<details>\n<summary><strong>%s (%s)</strong></summary>\n\n%s\n\n</details>", repoURL, rcTitle, rcLabels, rcBody)
		} else {
			notes = fmt.Sprintf("%s\n\n<details>\n<summary><strong>%s (%s)</strong></summary>\n\n%s\n\n</details>", notes, rcTitle, rcLabels, rcBody)
		}
	}

	var header strings.Builder
	fmt.Fprintf(&header, "**Paragrav v%s**", v)
	if coreVer != "" {
		fmt.Fprintf(&header, " · Upstream `language_server` v%s", coreVer)
	}
	fmt.Fprintf(&header, " · Android 7.0+ ARM64 (`%s`", apk)
	if sizeLabel != "" {
		fmt.Fprintf(&header, ", %s", sizeLabel)
	}
	fmt.Fprintf(&header, ") & Windows 11 x64 (`%s` / `%s`)", desktopInstaller, desktopZip)

	_, _ = fmt.Fprintf(stdout, "%s\n\n", header.String())
	_, _ = fmt.Fprintf(stdout, "[Usage Guide](%s/blob/main/docs/usage.md) · [Architecture](%s/blob/main/docs/ARCHITECTURE.md) · [Security & Signing](%s/blob/main/.github/SECURITY.md#apk-signing--provenance) · [All Release Notes](%s/blob/main/RELEASE_NOTES.md)\n\n", repoURL, repoURL, repoURL, repoURL)
	if legacy {
		_, _ = fmt.Fprintf(stdout, "> [!IMPORTANT]\n> **Historical legacy release (`<= v2.38.2`):** This legacy release used the pre-rotation debug signing key. To move to the [latest Paragrav release](%s/releases/latest), run `agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`, uninstall, install the latest APK, then `agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`.\n\n", repoURL)
	}
	_, _ = fmt.Fprintf(stdout, "### What's Changed\n\n%s\n", notes)

	if coreVer != "" && os.Getenv("SKIP_UPSTREAM_CHANGELOG") != "1" {
		changelogURL := os.Getenv("UPSTREAM_CHANGELOG_URL")
		if changelogURL == "" {
			changelogURL = "https://antigravity.google/docs/changelog/?tab=hub"
		}
		anchor := changelogURL + "#rel-hub-" + coreVer
		htmlText := ""
		if f := os.Getenv("UPSTREAM_CHANGELOG_HTML_FILE"); f != "" {
			if raw, err := os.ReadFile(f); err == nil {
				htmlText = string(raw)
			}
		} else {
			client := &http.Client{Timeout: 15 * time.Second}
			if resp, err := client.Get(changelogURL); err == nil {
				if resp.StatusCode == http.StatusOK {
					if raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024)); err == nil {
						htmlText = string(raw)
					}
				}
				_ = resp.Body.Close()
			}
		}
		_, _ = fmt.Fprintln(stdout)
		if md := extractUpstreamChangelog(htmlText, coreVer, anchor); md != "" {
			_, _ = fmt.Fprintln(stdout, md)
		} else {
			_, _ = fmt.Fprintf(stdout, "### Upstream Antigravity Hub `v%s`\n\n[View official Antigravity Hub changelog →](%s)\n", coreVer, anchor)
		}
	}

	_, _ = fmt.Fprint(stdout, "\n<details>\n<summary><strong>Verification, Checksums &amp; Upgrade Notes</strong></summary>\n\n")
	if sha != "" {
		_, _ = fmt.Fprintf(stdout, "- **Android APK SHA-256 (`%s`):** `%s`\n", apk, sha)
	} else {
		_, _ = fmt.Fprintln(stdout, "- **Android APK SHA-256:** See `SHA256SUMS.txt` in the release assets.")
	}
	if desktopInstSHA != "" {
		_, _ = fmt.Fprintf(stdout, "- **Windows Desktop Installer SHA-256 (`%s`):** `%s`\n", desktopInstaller, desktopInstSHA)
	}
	if desktopSHA != "" {
		_, _ = fmt.Fprintf(stdout, "- **Windows Desktop ZIP SHA-256 (`%s`):** `%s`\n", desktopZip, desktopSHA)
	}
	_, _ = fmt.Fprintln(stdout, "- **Auto-Updates:** Paragrav Android and Windows 11 Desktop automatically check `Comzvy/Paragrav` GitHub Releases and verify `SHA256SUMS.txt` in-app (**Settings ➔ General ➔ Updates**; Desktop also supports `paragrav-desktop.exe --check-update`).")
	if legacy {
		_, _ = fmt.Fprintf(stdout, "- **Production Signing Cert SHA-256 (`v2.38.3+`):** `%s` *(this legacy release used the pre-`v2.38.3` debug key)*\n", certSHA256)
	} else {
		_, _ = fmt.Fprintf(stdout, "- **Signing Cert SHA-256 (RSA-4096):** `%s`\n", certSHA256)
	}
	_, _ = fmt.Fprintf(stdout, "\n```bash\nsha256sum -c SHA256SUMS.txt\ngh attestation verify %s --repo Comzvy/Paragrav\napksigner verify --print-certs %s\n```\n\n", apk, apk)
	_, _ = fmt.Fprintf(stdout, "**Requirements & License:** Android 7.0+ (API 24) ARM64 (`aarch64` / ARMv8.0-A+ via `liblse_compat.so`, **All Files Access** required) or Windows 11 x64 (Edge WebView2 Runtime). Paragrav code licensed under [Apache-2.0](%s/blob/main/LICENSE) — see [NOTICE](%s/blob/main/NOTICE) (upstream Google `language_server` and web assets are proprietary; unofficial community project).\n\n</details>\n\n", repoURL, repoURL)
	if prev != "" {
		_, _ = fmt.Fprintf(stdout, "**Full Changelog:** [%s...v%s](%s/compare/%s...v%s)\n", prev, v, repoURL, prev, v)
	} else {
		_, _ = fmt.Fprintf(stdout, "**Full Changelog:** [RELEASE_NOTES.md](%s/blob/main/RELEASE_NOTES.md)\n", repoURL)
	}
	return 0
}
