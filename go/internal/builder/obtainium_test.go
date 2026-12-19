package builder

import (
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRootForObtainiumTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cur := wd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(cur, "obtainium.json")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	t.Fatalf("could not locate obtainium.json from %s", wd)
	return ""
}

func jsEncodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '!' || c == '~' || c == '*' || c == '\'' || c == '(' || c == ')' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String()
}

func TestObtainiumConfigSchemaRegexAndCrossDocParity(t *testing.T) {
	root := repoRootForObtainiumTest(t)

	cfg, err := ParseAppEnv(filepath.Join(root, "config", "app.env"))
	if err != nil {
		t.Fatalf("ParseAppEnv: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(root, "obtainium.json"))
	if err != nil {
		t.Fatalf("read obtainium.json: %v", err)
	}

	var doc struct {
		Apps []map[string]any `json:"apps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse obtainium.json: %v", err)
	}
	if len(doc.Apps) != 1 {
		t.Fatalf("expected 1 app entry in obtainium.json, got %d", len(doc.Apps))
	}
	app := doc.Apps[0]

	if app["id"] != cfg["PKG"] {
		t.Fatalf("obtainium.json id = %v, want %q", app["id"], cfg["PKG"])
	}
	if app["name"] != cfg["APP_NAME"] {
		t.Fatalf("obtainium.json name = %v, want %q", app["name"], cfg["APP_NAME"])
	}
	if app["url"] != "https://github.com/Comzvy/Paragrav" {
		t.Fatalf("obtainium.json url = %v, want https://github.com/Comzvy/Paragrav", app["url"])
	}
	if app["author"] != "Comzvy" {
		t.Fatalf("obtainium.json author = %v, want Comzvy", app["author"])
	}
	if idx, ok := app["preferredApkIndex"].(float64); !ok || int(idx) != 0 {
		t.Fatalf("obtainium.json preferredApkIndex = %v, want 0", app["preferredApkIndex"])
	}

	addStr, ok := app["additionalSettings"].(string)
	if !ok || strings.TrimSpace(addStr) == "" {
		t.Fatalf("obtainium.json additionalSettings must be a non-empty JSON string")
	}
	var additional map[string]any
	if err := json.Unmarshal([]byte(addStr), &additional); err != nil {
		t.Fatalf("additionalSettings is not valid JSON string: %v", err)
	}
	if additional["includePrereleases"] != false {
		t.Fatalf("expected includePrereleases=false, got %v", additional["includePrereleases"])
	}
	if additional["fallbackToOlderReleases"] != true {
		t.Fatalf("expected fallbackToOlderReleases=true, got %v", additional["fallbackToOlderReleases"])
	}
	if additional["versionDetection"] != true {
		t.Fatalf("expected versionDetection=true, got %v", additional["versionDetection"])
	}
	apkFilter, _ := additional["apkFilterRegEx"].(string)
	re, err := regexp.Compile(apkFilter)
	if err != nil {
		t.Fatalf("invalid apkFilterRegEx %q: %v", apkFilter, err)
	}
	for _, wantMatch := range []string{
		"paragrav-v1.0.0-arm64.apk",
		"paragrav-v1.2.3-arm64.apk",
		"paragrav-v2.0.0-rc.1-arm64.apk",
	} {
		if !re.MatchString(wantMatch) {
			t.Errorf("apkFilterRegEx %q failed to match %q", apkFilter, wantMatch)
		}
	}
	for _, wantReject := range []string{
		"paragrav-desktop-v1.0.0-windows-amd64.zip",
		"paragrav-desktop-v1.0.0-windows-amd64.exe",
		"SHA256SUMS.txt",
		"paragrav-dev.apk",
		"paragrav-v1.0.0-x86_64.apk",
	} {
		if re.MatchString(wantReject) {
			t.Errorf("apkFilterRegEx %q should NOT match %q", apkFilter, wantReject)
		}
	}

	// Verify canonical compact app JSON & redirect link parity across README, docs/usage.md, and release_notes.sh.
	var ordered struct {
		Apps []json.RawMessage `json:"apps"`
	}
	if err := json.Unmarshal(raw, &ordered); err != nil {
		t.Fatal(err)
	}
	var compactBuf strings.Builder
	compactBytes, err := compactJSON(ordered.Apps[0])
	if err != nil {
		t.Fatal(err)
	}
	compactBuf.Write(compactBytes)
	expectedRedirect := "https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/" + jsEncodeURIComponent(compactBuf.String())

	for _, relPath := range []string{"README.md", filepath.Join("docs", "usage.md"), filepath.Join(".github", "scripts", "release_notes.sh")} {
		docBytes, err := os.ReadFile(filepath.Join(root, relPath))
		if err != nil {
			t.Fatalf("read %s: %v", relPath, err)
		}
		if !strings.Contains(string(docBytes), expectedRedirect) {
			t.Errorf("%s does not contain exact canonical Obtainium redirect URL:\nwant: %s", relPath, expectedRedirect)
		}
	}

	// Verify URL decodes cleanly back to the identical app entry.
	encodedPayload := strings.TrimPrefix(expectedRedirect, "https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/")
	decoded, err := url.PathUnescape(encodedPayload)
	if err != nil {
		t.Fatalf("PathUnescape failed: %v", err)
	}
	if decoded != compactBuf.String() {
		t.Fatalf("decoded redirect payload mismatch")
	}

	// Verify web/src/patches/app_updates/config.js produces byte-identical JSON & redirect URL via Node.
	if nodeBin, err := exec.LookPath("node"); err == nil {
		cfgJS := filepath.Join(root, "web", "src", "patches", "app_updates", "config.js")
		script := `const fs=require('fs'), vm=require('vm');` +
			`const ctx={}; vm.createContext(ctx);` +
			`vm.runInContext(fs.readFileSync(process.argv[1],'utf8'), ctx);` +
			`const expected=JSON.parse(fs.readFileSync(process.argv[2],'utf8'));` +
			`const got=JSON.parse(ctx.getObtainiumExportJson());` +
			`if(JSON.stringify(got)!==JSON.stringify(expected)) { console.error('export mismatch'); process.exit(2); }` +
			`if(ctx.getObtainiumRedirectUrl()!==process.argv[3]) { console.error('redirect mismatch:\ngot: '+ctx.getObtainiumRedirectUrl()+'\nwant:'+process.argv[3]); process.exit(3); }`
		cmd := exec.Command(nodeBin, "-e", script, cfgJS, filepath.Join(root, "obtainium.json"), expectedRedirect)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("web/src/patches/app_updates/config.js parity check failed: %v\n%s", err, string(out))
		}
	}
}

func compactJSON(raw json.RawMessage) ([]byte, error) {
	var buf strings.Builder
	var dst []byte
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	_ = dec
	var tmp any
	if err := json.Unmarshal(raw, &tmp); err != nil {
		return nil, err
	}
	_ = tmp
	_ = buf
	dst = make([]byte, 0, len(raw))
	inStr := false
	esc := false
	for _, b := range raw {
		if inStr {
			dst = append(dst, b)
			if esc {
				esc = false
			} else if b == '\\' {
				esc = true
			} else if b == '"' {
				inStr = false
			}
			continue
		}
		if b == '"' {
			inStr = true
			dst = append(dst, b)
			continue
		}
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		dst = append(dst, b)
	}
	return dst, nil
}
