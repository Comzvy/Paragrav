package builder

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildSyntheticDeb(t *testing.T, debPath, pkgName, version string) {
	t.Helper()

	makeTarGz := func(files map[string]string, symlinks map[string]string) []byte {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for name, content := range files {
			if err := tw.WriteHeader(&tar.Header{
				Name:     name,
				Typeflag: tar.TypeReg,
				Mode:     0o755,
				Size:     int64(len(content)),
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		for name, target := range symlinks {
			if err := tw.WriteHeader(&tar.Header{
				Name:     name,
				Typeflag: tar.TypeSymlink,
				Linkname: target,
				Mode:     0o777,
			}); err != nil {
				t.Fatal(err)
			}
		}
		_ = tw.Close()
		_ = gz.Close()
		return buf.Bytes()
	}

	ctrlTar := makeTarGz(map[string]string{
		"./control": fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: aarch64\nSection: vcs\nDescription: Test pkg\n", pkgName, version),
	}, nil)
	dataTar := makeTarGz(map[string]string{
		"./data/data/com.termux/files/usr/bin/mytool":          "#!/bin/sh\necho ok\n",
		"./data/data/com.termux/files/usr/share/man/man1/m.1":  "manual page",
	}, map[string]string{
		"./data/data/com.termux/files/usr/bin/mytool-link": "mytool",
	})

	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	writeArMember := func(name string, payload []byte) {
		hdr := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", name, 0, 0, 0, 0o100644, len(payload))
		ar.WriteString(hdr)
		ar.Write(payload)
		if len(payload)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	writeArMember("debian-binary", []byte("2.0\n"))
	writeArMember("control.tar.gz", ctrlTar)
	writeArMember("data.tar.gz", dataTar)

	if err := os.WriteFile(debPath, ar.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackBootstrapTrimAndExtraDeb(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "bootstrap-aarch64.zip")
	debPath := filepath.Join(tmp, "extra.deb")
	outTrimmed := filepath.Join(tmp, "bootstrap.tar.gz")
	outFull := filepath.Join(tmp, "bootstrap-full.tar.gz")

	createTestZip(t, zipPath, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"bin/bash", []byte("#!/bin/sh\n"), zip.Deflate},
		{"share/man/man1/bash.1", []byte("man page content"), zip.Deflate},
		{"share/doc/bash/README", []byte("doc content"), zip.Deflate},
		{"SYMLINKS.txt", []byte("bash←./bin/sh\nman.1←./share/man/man1/sh.1\n"), zip.Deflate},
	})
	buildSyntheticDeb(t, debPath, "mygit", "2.45.0")

	if err := PackBootstrap(PackBootstrapOptions{
		ZipPath:   zipPath,
		OutTarGz:  outTrimmed,
		NoTrim:    false,
		ExtraDebs: []string{debPath},
	}); err != nil {
		t.Fatalf("PackBootstrap trimmed failed: %v", err)
	}

	inspectTar := func(tarGzPath string) (map[string]byte, map[string]string) {
		f, err := os.Open(tarGzPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		kinds := make(map[string]byte)
		contents := make(map[string]string)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			kinds[hdr.Name] = hdr.Typeflag
			if hdr.Typeflag == tar.TypeReg {
				raw, _ := io.ReadAll(tr)
				contents[hdr.Name] = string(raw)
			}
		}
		return kinds, contents
	}

	kinds, contents := inspectTar(outTrimmed)
	if kinds["./bin/bash"] != tar.TypeReg {
		t.Fatalf("expected ./bin/bash regular file")
	}
	if kinds["./bin/sh"] != tar.TypeSymlink {
		t.Fatalf("expected ./bin/sh symlink")
	}
	if kinds["./bin/mytool"] != tar.TypeReg || kinds["./bin/mytool-link"] != tar.TypeSymlink {
		t.Fatalf("expected ingested deb bin/mytool and bin/mytool-link")
	}
	if _, exists := kinds["./share/man/man1/bash.1"]; exists {
		t.Fatalf("trimmed bootstrap should not include share/man/")
	}
	if _, exists := kinds["./share/doc/bash/README"]; exists {
		t.Fatalf("trimmed bootstrap should not include share/doc/")
	}
	if !strings.Contains(contents["./var/lib/dpkg/status"], "Package: mygit\n") {
		t.Fatalf("dpkg/status missing ingested package mygit")
	}
	if !strings.Contains(contents["./var/lib/pkg/installed/mygit.meta"], "version=2.45.0\n") {
		t.Fatalf("pkg installed meta missing version")
	}
	if !strings.Contains(contents["./SYMLINKS.txt"], "bash←./bin/sh") || strings.Contains(contents["./SYMLINKS.txt"], "share/man/") {
		t.Fatalf("SYMLINKS.txt unexpected contents: %q", contents["./SYMLINKS.txt"])
	}

	// Verify NoTrim retains doc/man files
	if err := PackBootstrap(PackBootstrapOptions{
		ZipPath:  zipPath,
		OutTarGz: outFull,
		NoTrim:   true,
	}); err != nil {
		t.Fatalf("PackBootstrap no-trim failed: %v", err)
	}
	fullKinds, _ := inspectTar(outFull)
	if fullKinds["./share/man/man1/bash.1"] != tar.TypeReg {
		t.Fatalf("--no-trim should keep share/man/man1/bash.1")
	}
}

func TestMakeAndVerifyEnvManifestCanonicalHash(t *testing.T) {
	tmp := t.TempDir()
	envRoot := filepath.Join(tmp, "env")
	_ = os.MkdirAll(filepath.Join(envRoot, "bootstrap"), 0o755)
	_ = os.MkdirAll(filepath.Join(envRoot, "overlay", "etc"), 0o755)
	_ = os.MkdirAll(filepath.Join(envRoot, "pkg"), 0o755)

	// Build a minimal bootstrap.tar.gz with 2 symlinks
	zipPath := filepath.Join(tmp, "boot.zip")
	createTestZip(t, zipPath, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"bin/busybox", []byte("elf"), zip.Store},
		{"SYMLINKS.txt", []byte("busybox←./bin/sh\nbusybox←./bin/ls\n"), zip.Store},
	})
	if err := PackBootstrap(PackBootstrapOptions{
		ZipPath:  zipPath,
		OutTarGz: filepath.Join(envRoot, "bootstrap", "bootstrap.tar.gz"),
	}); err != nil {
		t.Fatal(err)
	}

	_ = os.WriteFile(filepath.Join(envRoot, "overlay", "etc", "motd"), []byte("welcome\n"), 0o644)
	_ = os.WriteFile(filepath.Join(envRoot, "pkg", "pkg"), []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(filepath.Join(envRoot, "seed-packages.txt"), []byte("# comment\nzsh\ngit # inline\ngit\n"), 0o644)

	m, err := WriteManifest(envRoot)
	if err != nil {
		t.Fatalf("WriteManifest failed: %v", err)
	}
	if m.Schema != 1 || m.BootstrapSymlinkCount != 2 {
		t.Fatalf("unexpected manifest schema=%d symlinks=%d", m.Schema, m.BootstrapSymlinkCount)
	}
	if len(m.SeedPackages) != 2 || m.SeedPackages[0] != "git" || m.SeedPackages[1] != "zsh" {
		t.Fatalf("unexpected seedPackages: %v", m.SeedPackages)
	}

	// Independently verify canonical compact sorted JSON hash for bundleId
	canonical := fmt.Sprintf(
		`{"bootstrapSha256":%q,"bootstrapSymlinkCount":%d,"overlaySha256":%q,"pkgSha256":%q,"schema":1,"seedPackages":["git","zsh"]}`,
		m.BootstrapSha256, m.BootstrapSymlinkCount, m.OverlaySha256, m.PkgSha256,
	)
	sum := sha256.Sum256([]byte(canonical))
	wantBundleID := hex.EncodeToString(sum[:])
	if m.BundleId != wantBundleID {
		t.Fatalf("bundleId mismatch: got %s, want %s (canonical=%s)", m.BundleId, wantBundleID, canonical)
	}

	// Verify exact JSON round-trip & VerifyManifest pass
	if err := VerifyManifest(envRoot); err != nil {
		t.Fatalf("VerifyManifest failed on fresh manifest: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(envRoot, "manifest.json"))
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("manifest.json invalid JSON: %v", err)
	}

	// Mutating overlay must cause VerifyManifest to fail as stale
	_ = os.WriteFile(filepath.Join(envRoot, "overlay", "etc", "motd"), []byte("changed\n"), 0o644)
	if err := VerifyManifest(envRoot); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("expected stale manifest error, got: %v", err)
	}

	// Invalid seed package name rejected
	_ = os.WriteFile(filepath.Join(envRoot, "seed-packages.txt"), []byte("bad pkg;rm -rf\n"), 0o644)
	if _, err := ReadSeedPackages(envRoot); err == nil {
		t.Fatalf("expected invalid seed package name to be rejected")
	}
}

func TestParseWebManifestAndBuildBundles(t *testing.T) {
	if !IsAlreadyIIFE("/* header\ncomment */\n// line\n(function(){\n  var x = 1;\n})();\n") {
		t.Errorf("expected comment-prefixed IIFE to be detected as already IIFE")
	}
	if !IsAlreadyIIFE("!function(){window.x=1;}();") {
		t.Errorf("expected !function IIFE to be detected")
	}
	if !IsAlreadyIIFE("(() => { const a = 1; })();") {
		t.Errorf("expected arrow IIFE to be detected")
	}
	if IsAlreadyIIFE("/* c */ var a = 1;\nvar b = 2;\n") {
		t.Errorf("plain statements must not be treated as already IIFE")
	}

	tmp := t.TempDir()
	webDir := filepath.Join(tmp, "web")
	_ = os.MkdirAll(filepath.Join(webDir, "src", "core"), 0o755)
	_ = os.WriteFile(filepath.Join(webDir, "src", "core", "a.js"), []byte("var a = 1;"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "src", "core", "b.js"), []byte("var b = a + 1;"), 0o644)
	_ = os.WriteFile(filepath.Join(webDir, "src", "core", "already.js"), []byte("/* doc */\n(function(){ var c = 3; })();"), 0o644)

	manifest := `
# comment line
; semicolon comment

bundle iife core.js
src/core/a.js
src/core/b.js

bundle iife already.js
src/core/already.js

bundle plain.js
src/core/a.js
`
	_ = os.WriteFile(filepath.Join(webDir, "src.manifest"), []byte(manifest), 0o644)

	res, err := BuildWebBundles(WebBuildOptions{
		WebDir:           webDir,
		AllowMissingNode: true,
		SkipMainPatch:    true,
	})
	if err != nil {
		t.Fatalf("BuildWebBundles failed: %v", err)
	}
	if len(res.Bundles) != 3 || res.FragmentCount != 4 {
		t.Fatalf("unexpected build result: %+v", res)
	}

	coreOut, _ := os.ReadFile(filepath.Join(webDir, "generated", "core.js"))
	if !strings.HasPrefix(string(coreOut), "(function(){\n") || !strings.HasSuffix(string(coreOut), "\n})();\n") {
		t.Errorf("core.js should be wrapped in IIFE, got: %q", string(coreOut))
	}

	alreadyOut, _ := os.ReadFile(filepath.Join(webDir, "generated", "already.js"))
	if strings.Count(string(alreadyOut), "(function(") != 1 {
		t.Errorf("already.js must not be double-wrapped in IIFE, got: %q", string(alreadyOut))
	}

	plainOut, _ := os.ReadFile(filepath.Join(webDir, "generated", "plain.js"))
	if strings.Contains(string(plainOut), "(function(){") {
		t.Errorf("plain.js should not be IIFE-wrapped, got: %q", string(plainOut))
	}

	// Path traversal in manifest bundle output must be rejected.
	badManifest := "bundle ../escape.js\nsrc/core/a.js\n"
	_ = os.WriteFile(filepath.Join(webDir, "src.manifest"), []byte(badManifest), 0o644)
	if _, err := BuildWebBundles(WebBuildOptions{WebDir: webDir, AllowMissingNode: true, SkipMainPatch: true}); err == nil {
		t.Fatal("expected BuildWebBundles to reject escaping output path")
	}
}

func TestPackBootstrapPreservesDotfiles(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "dot.zip")
	outTar := filepath.Join(tmp, "dot.tar.gz")
	createTestZip(t, zipPath, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"./.bashrc", []byte("export OK=1\n"), zip.Deflate},
		{"etc/.hidden", []byte("hidden\n"), zip.Deflate},
		{"SYMLINKS.txt", []byte(".bashrc←./.profile\n"), zip.Deflate},
	})
	if err := PackBootstrap(PackBootstrapOptions{ZipPath: zipPath, OutTarGz: outTar}); err != nil {
		t.Fatalf("PackBootstrap dotfiles: %v", err)
	}
	f, err := os.Open(outTar)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := make(map[string]byte)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		seen[hdr.Name] = hdr.Typeflag
	}
	if seen["./.bashrc"] != tar.TypeReg {
		t.Fatalf("expected ./.bashrc regular file preserved, got entries: %v", seen)
	}
	if seen["./.profile"] != tar.TypeSymlink {
		t.Fatalf("expected ./.profile symlink preserved, got entries: %v", seen)
	}
}

func TestAiModelsMenuRemoteControlUI(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	// Resolve repo root's web/ directory from go/internal/builder.
	webDir, err := filepath.Abs(filepath.Join("..", "..", "..", "web"))
	if err != nil {
		t.Fatalf("resolve web dir: %v", err)
	}
	bundlePath := filepath.Join(webDir, "generated", "patches", "ai_models_menu.js")
	if _, err := os.Stat(bundlePath); err != nil {
		if _, bErr := BuildWebBundles(WebBuildOptions{WebDir: webDir, SkipMainPatch: true}); bErr != nil {
			t.Fatalf("build web bundles: %v", bErr)
		}
	}

	script := `
const fs = require('fs');
const assert = require('assert');
const bundleCode = fs.readFileSync(process.argv[1], 'utf8');

class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'DIV').toUpperCase();
    this.nodeType = 1;
    this.children = [];
    this.childNodes = this.children;
    this.parentNode = null;
    this.parentElement = null;
    this.attrs = Object.create(null);
    this.style = {};
    this.className = '';
    this.listeners = Object.create(null);
    this._text = '';
    this.value = '';
    this.checked = false;
    this.disabled = false;
    this.type = '';
    this.id = '';
    this.classList = {
      add: (...c) => { this.className = (this.className + ' ' + c.join(' ')).trim(); },
      remove: () => {}
    };
  }
  get childElementCount() { return this.children.length; }
  get firstChild() { return this.children[0] || null; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
  }
  get textContent() {
    if (this.children.length === 0) return this._text;
    return this._text + this.children.map(c => c.textContent).join('');
  }
  set textContent(v) {
    this._text = String(v == null ? '' : v);
    this.children.length = 0;
  }
  set innerHTML(v) {
    this._text = String(v || '');
    this.children.length = 0;
  }
  get innerHTML() { return this._text; }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'id') this.id = String(v); }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  removeAttribute(k) { delete this.attrs[k]; }
  appendChild(c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this;
    c.parentElement = this;
    this.children.push(c);
    return c;
  }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this;
    c.parentElement = this;
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx >= 0) this.children.splice(idx, 0, c);
    else this.children.push(c);
    return c;
  }
  removeChild(c) {
    const idx = this.children.indexOf(c);
    if (idx >= 0) {
      this.children.splice(idx, 1);
      c.parentNode = null;
      c.parentElement = null;
    }
    return c;
  }
  contains(node) {
    let cur = node;
    while (cur) { if (cur === this) return true; cur = cur.parentNode; }
    return false;
  }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener(ev, fn) {
    const arr = this.listeners[ev];
    if (!arr) return;
    const idx = arr.indexOf(fn);
    if (idx >= 0) arr.splice(idx, 1);
  }
  click() {
    const arr = (this.listeners.click || []).slice();
    arr.forEach(fn => fn({ target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} }));
  }
  _matches(sel) {
    const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
    return parts.some(p => {
      if (p.startsWith('#')) return this.id === p.slice(1);
      if (p.startsWith('.')) return (' ' + this.className + ' ').includes(' ' + p.slice(1) + ' ');
      const segs = p.match(/\[[^\]]+\]/g);
      if (segs && segs.length > 0) {
        const tagPrefix = p.slice(0, p.indexOf('[')).trim();
        if (tagPrefix && this.tagName.toLowerCase() !== tagPrefix.toLowerCase()) return false;
        return segs.every(s => {
          const inner = s.slice(1, -1);
          const eq = inner.indexOf('=');
          if (eq === -1) return this.getAttribute(inner) !== null;
          const k = inner.slice(0, eq).replace(/\*$/, '');
          const want = inner.slice(eq + 1).replace(/^["']|["']$/g, '');
          const val = k === 'class' ? this.className : (this.getAttribute(k) || '');
          return inner.includes('*=') ? val.includes(want) : val === want;
        });
      }
      return this.tagName.toLowerCase() === p.toLowerCase();
    });
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (node) => {
      for (const ch of node.children) {
        if (ch._matches(sel)) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  closest(sel) {
    let cur = this;
    while (cur) { if (cur._matches(sel)) return cur; cur = cur.parentElement; }
    return null;
  }
}

const head = new FakeEl('head');
const body = new FakeEl('body');
// Mount a realistic Settings -> Account DOM and a Welcome Google Sign-in button
const scroller = new FakeEl('div');
scroller.setAttribute('data-testid', 'settings-main-scroller');
const col = new FakeEl('div');
col.className = 'flex flex-col max-w-2xl gap-8';
const desc = new FakeEl('p');
desc.textContent = 'Manage your plan, credentials, and general preferences.';
col.appendChild(desc);
scroller.appendChild(col);
body.appendChild(scroller);

const authWrap = new FakeEl('div');
const googleLoginBtn = new FakeEl('button');
googleLoginBtn.textContent = 'Continue with Google';
authWrap.appendChild(googleLoginBtn);
body.appendChild(authWrap);

const storageMap = new Map();
const localStorage = {
  getItem: (k) => storageMap.has(k) ? storageMap.get(k) : null,
  setItem: (k, v) => { storageMap.set(k, String(v)); },
  removeItem: (k) => { storageMap.delete(k); }
};

const BRIDGE_TOKEN = 'test-remote-token-xyz';
let loadCount = 0;
let savePayload = null;
let userStatusRefreshes = 0;
let openByokSettingsCalls = 0;

const desktopCfg = {
  schemaVersion: 2,
  enabled: true,
  activeProfileId: 'prof_desk_1',
  profiles: [{
    id: 'prof_desk_1',
    name: 'Desktop Gemini Key',
    providerId: 'gemini',
    apiKey: 'AIzaSySecretDesktopKey1234567890',
    baseUrl: 'https://generativelanguage.googleapis.com',
    wireProtocol: 'genai',
    enabled: true,
    models: [{ modelId: 'gemini-2.5-pro', displayName: 'Gemini 2.5 Pro', enabled: true }]
  }]
};
let mockSupported = true;

const windowObj = {
  __APP_CONFIG__: { productName: 'Paragrav', isRemoteControl: true },
  __AG_REMOTE_TARGET__: { uuid: 'pc-1', name: 'Office Windows PC' },
  __AG_REMOTE_BRIDGE_TOKEN__: BRIDGE_TOKEN,
  __agUserStatusRefresh: () => { userStatusRefreshes++; },
  __agRemoteDesktop: { openByokSettings: () => { openByokSettingsCalls++; } },
  AgyRemoteBridge: {
    getCachedRemoteDesktopAiConfig: (tok) => {
      assert.strictEqual(tok, BRIDGE_TOKEN);
      return JSON.stringify({ ok: true, loaded: false, supported: true });
    },
    loadRemoteDesktopAiConfigAsync: (tok, reqId) => {
      assert.strictEqual(tok, BRIDGE_TOKEN);
      loadCount++;
      setImmediate(() => {
        if (mockSupported) {
          windowObj.__onAgRemoteDesktopAiConfigResult(reqId, {
            ok: true,
            loaded: true,
            supported: true,
            source: 'paragrav_desktop',
            desktopProduct: 'Paragrav Desktop',
            desktopName: 'Office Windows PC',
            gatewayPort: 45260,
            hybridMode: true,
            config: desktopCfg,
            slotMap: { 'prof_desk_1::gemini-2.5-pro': 1502 }
          }, false);
        } else {
          windowObj.__onAgRemoteDesktopAiConfigResult(reqId, {
            ok: true,
            loaded: true,
            supported: false,
            source: 'upstream_desktop',
            error: 'Upstream Desktop does not expose Paragrav Desktop BYOK.'
          }, false);
        }
      });
    },
    saveRemoteDesktopAiConfigAsync: (tok, reqId, cfgStr, slotsStr) => {
      assert.strictEqual(tok, BRIDGE_TOKEN);
      savePayload = { cfg: JSON.parse(cfgStr), slots: JSON.parse(slotsStr) };
      setImmediate(() => {
        windowObj.__onAgRemoteDesktopAiConfigResult(reqId, {
          ok: true,
          loaded: true,
          saved: true,
          supported: true,
          cloudCodeSynced: true,
          config: savePayload.cfg,
          slotMap: savePayload.slots
        }, true);
      });
    },
    fetchRemoteDesktopAiModelsAsync: () => {},
    testRemoteDesktopAiProfileAsync: () => {}
  },
  addEventListener: () => {},
  removeEventListener: () => {},
  dispatchEvent: () => {},
  localStorage
};

global.window = windowObj;
global.localStorage = localStorage;
global.MutationObserver = class { observe() {} disconnect() {} };
global.document = {
  readyState: 'complete',
  head,
  body,
  getElementById: (id) => head.querySelector('#' + id) || body.querySelector('#' + id),
  createElement: (tag) => new FakeEl(tag),
  querySelectorAll: (sel) => body.querySelectorAll(sel),
  querySelector: (sel) => body.querySelector(sel),
  addEventListener: () => {},
  removeEventListener: () => {}
};

// Execute real generated ai_models_menu.js bundle!
eval(bundleCode);

assert.strictEqual(windowObj.__agAiModels && windowObj.__agAiModels.__installed, true, 'ai_models_menu must install in isRemoteControl mode');
assert.strictEqual(typeof windowObj.__agOpenAiModelsModal, 'function', '__agOpenAiModelsModal must be defined');
assert.strictEqual(windowObj.__agMcpPluginsFallback, undefined, '__agMcpPluginsFallback must remain disabled in remote mode');

// Verify Settings card injected, and "Without Account" login button NOT injected in remote mode
const card = body.querySelector('[data-agy-ai-models-card]');
assert.ok(card, 'Settings -> Account AI Models & API Keys card must be injected in remote mode');
assert.strictEqual(body.querySelector('[data-agy-ai-login-btn]'), null, 'Without Account button must NOT be injected in remote mode');

// Open modal, wait for async load from Desktop, verify profile renders & Save works without leaking secrets to localStorage
windowObj.__agOpenAiModelsModal();
setTimeout(() => {
  assert.ok(loadCount >= 1, 'loadRemoteDesktopAiConfigAsync must be invoked');
  assert.strictEqual(storageMap.size, 0, 'Desktop API keys must NEVER be written to localStorage');
  const modal = body.querySelector('.agy-ai-modal');
  assert.ok(modal, 'AI Models modal must be mounted');
  assert.ok(modal.textContent.includes('Desktop Gemini Key'), 'Loaded Desktop profile must render in modal');
  assert.ok(modal.textContent.includes('Office Windows PC'), 'Desktop target name must appear in modal subtitle');
  assert.strictEqual(modal.querySelector('[data-testid="byok-remote-open-android-sync-btn"]'), null, 'Sync Android Keys button must be removed from Profiles tab');
  assert.ok(!modal.textContent.includes('Sync Android Keys'), 'Modal must not mention Sync Android Keys');

  // Click Save & Apply button in footer
  const saveBtn = modal.querySelectorAll('button').find(b => b.textContent === 'Save & Apply');
  assert.ok(saveBtn, 'Save & Apply button must exist');
  saveBtn.click();

  setTimeout(() => {
    assert.ok(savePayload && savePayload.cfg && savePayload.cfg.activeProfileId === 'prof_desk_1', 'saveRemoteDesktopAiConfigAsync must receive edited Desktop config');
    assert.strictEqual(savePayload.slots['prof_desk_1::gemini-2.5-pro'], 1502, 'existing slotMap must be preserved on save');
    assert.ok(userStatusRefreshes >= 1, '__agUserStatusRefresh must be triggered after save');
    assert.strictEqual(storageMap.size, 0, 'localStorage must remain empty after save');

    // Now verify unsupported upstream Desktop fallback UI (clean Retry, zero Android Keys sync remnants)
    mockSupported = false;
    windowObj.__agOpenAiModelsModal();
    setTimeout(() => {
      const unsup = body.querySelector('[data-testid="agy-ai-remote-unsupported"]');
      assert.ok(unsup, 'Unsupported upstream Desktop fallback panel must render');
      assert.strictEqual(body.querySelector('[data-testid="agy-ai-remote-sync-android-btn"]'), null, 'Sync Android API Keys button must be removed');
      const modalText = (body.querySelector('.agy-ai-modal') || body).textContent;
      assert.ok(!modalText.includes('Sync Android API Keys'), 'Unsupported UI must not show Sync Android API Keys');
      assert.ok(!modalText.includes('SYNC MODE'), 'Unsupported UI must not show SYNC MODE pill');
      assert.ok(!modalText.includes('Upstream Desktop — use Android Keys sync'), 'Footer must not mention Android Keys sync');
      const retryBtn = unsup.querySelectorAll('button').find(b => b.textContent === 'Retry');
      assert.ok(retryBtn, 'Retry button must render for unsupported Desktop fallback');
      const loadsBeforeRetry = loadCount;
      mockSupported = true;
      retryBtn.click();
      setTimeout(() => {
        assert.ok(loadCount > loadsBeforeRetry, 'Clicking Retry must trigger a fresh Desktop BYOK load');
        const recovered = body.querySelector('.agy-ai-modal');
        assert.ok(recovered && recovered.textContent.includes('Desktop Gemini Key'), 'Retry must recover cleanly into Desktop profiles when Desktop becomes available');
        assert.strictEqual(openByokSettingsCalls, 0, 'openByokSettings must never be called');
        console.log('REMOTE_AI_MODELS_MENU_OK');
        process.exit(0);
      }, 40);
    }, 40);
  }, 40);
}, 40);
`
	cmd := exec.Command(nodeBin, "-e", script, bundlePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node Remote Control ai_models_menu test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "REMOTE_AI_MODELS_MENU_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}

func TestRemoteDesktopModalRemovesAndroidByokSyncUI(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping remote_desktop modal UI test")
	}
	repoRoot := filepath.Join("..", "..", "..")
	bundlePath := filepath.Join(repoRoot, "web", "generated", "patches", "remote_desktop.js")
	if _, err := os.Stat(bundlePath); err != nil {
		t.Skipf("generated remote_desktop.js not present (%v); run agy-build web build first", err)
	}

	script := `
const fs = require('fs');
const assert = require('assert');
const bundleCode = fs.readFileSync(process.argv[1], 'utf8');

// Executable bundle source (excluding CSS/JS block comments in styles.js) must not contain any removed Android-to-Desktop BYOK sync strings
const bundleCodeNoBlockComments = bundleCode.replace(/\/\*[\s\S]*?\*\//g, '');
for (const forbidden of [
  'Android API Keys (BYOK)',
  'enabled BYOK models configured on Android',
  'Desktop Loopback (5G / Any)',
  'Direct LAN / Tailscale',
  'Auto-enable when connecting to Desktop',
  'Sync Android API Keys to Desktop',
  'openByokSettings',
  'getByokState'
]) {
  assert.ok(!bundleCodeNoBlockComments.includes(forbidden), 'generated remote_desktop.js must not contain removed string: ' + forbidden);
}

class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'div').toUpperCase();
    this.children = [];
    this.attrs = {};
    this.style = {};
    this.listeners = {};
    this.parentElement = null;
    this.className = '';
    this.id = '';
    this.type = '';
    this.value = '';
    this.placeholder = '';
    this.disabled = false;
    this.checked = false;
    this.title = '';
    this._text = '';
    this.classList = {
      add: (...cls) => {
        const set = new Set((this.className || '').split(/\s+/).filter(Boolean));
        cls.forEach(c => set.add(c));
        this.className = Array.from(set).join(' ');
      },
      remove: (...cls) => {
        const set = new Set((this.className || '').split(/\s+/).filter(Boolean));
        cls.forEach(c => set.delete(c));
        this.className = Array.from(set).join(' ');
      },
      contains: (c) => (this.className || '').split(/\s+/).includes(c)
    };
  }
  get parentNode() { return this.parentElement; }
  get textContent() {
    return this._text + this.children.map(c => c.textContent).join('');
  }
  set textContent(v) {
    this._text = v == null ? '' : String(v);
    this.children = [];
  }
  set innerHTML(v) {
    this._text = v == null ? '' : String(v);
    this.children = [];
  }
  appendChild(ch) {
    if (ch.parentElement) {
      const idx = ch.parentElement.children.indexOf(ch);
      if (idx >= 0) ch.parentElement.children.splice(idx, 1);
    }
    ch.parentElement = this;
    this.children.push(ch);
    return ch;
  }
  removeChild(ch) {
    const idx = this.children.indexOf(ch);
    if (idx >= 0) { this.children.splice(idx, 1); ch.parentElement = null; }
    return ch;
  }
  remove() { if (this.parentElement) this.parentElement.removeChild(this); }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'id') this.id = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener(ev, fn) {
    if (!this.listeners[ev]) return;
    this.listeners[ev] = this.listeners[ev].filter(f => f !== fn);
  }
  click() {
    const fns = this.listeners.click || [];
    for (const fn of fns) fn({ target: this, currentTarget: this, stopPropagation() {}, preventDefault() {} });
  }
  contains(node) {
    let cur = node;
    while (cur) { if (cur === this) return true; cur = cur.parentElement; }
    return false;
  }
  _matches(sel) {
    return sel.split(',').some(part => {
      const p = part.trim();
      if (!p) return false;
      if (p.startsWith('#')) return this.id === p.slice(1);
      if (p.startsWith('.')) return (this.className || '').split(/\s+/).includes(p.slice(1));
      if (p.startsWith('[')) {
        const m = /^\[([^=\]]+)(?:="([^"]*)")?\]$/.exec(p);
        if (!m) return false;
        const val = this.getAttribute(m[1]);
        return m[2] !== undefined ? val === m[2] : val !== null;
      }
      return this.tagName.toLowerCase() === p.toLowerCase();
    });
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (node) => {
      for (const ch of node.children) {
        if (ch._matches(sel)) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  closest(sel) {
    let cur = this;
    while (cur) { if (cur._matches(sel)) return cur; cur = cur.parentElement; }
    return null;
  }
}

const head = new FakeEl('head');
const body = new FakeEl('body');
let openAiModelsCalls = 0;

const storageMap = new Map();
const mockStorage = {
  getItem: (k) => storageMap.has(k) ? storageMap.get(k) : null,
  setItem: (k, v) => { storageMap.set(k, String(v)); },
  removeItem: (k) => { storageMap.delete(k); }
};

const windowObj = {
  __APP_CONFIG__: { productName: 'Paragrav', isRemoteControl: true },
  __AG_REMOTE_TARGET__: { uuid: 'desktop-uuid-1', name: 'desktop-bugkgo7-mighty-vertex' },
  __AG_REMOTE_BRIDGE_TOKEN__: 'tok-remote-modal',
  __agOpenAiModelsModal: () => { openAiModelsCalls++; },
  localStorage: mockStorage,
  AgyRemoteBridge: {
    getWorkspaceState: () => JSON.stringify({
      ok: true,
      activeWorkspace: 'desktop',
      connected: true,
      uuid: 'desktop-uuid-1',
      name: 'desktop-bugkgo7-mighty-vertex'
    }),
    getRemoteConfig: () => JSON.stringify({ openInApp: true, lastUuid: 'desktop-uuid-1', desktops: [] }),
    fetchRemoteInstancesAsync: (tok, reqId) => {
      setImmediate(() => {
        if (typeof windowObj.__onAgRemoteInstancesResult === 'function') {
          windowObj.__onAgRemoteInstancesResult(reqId, {
            ok: true,
            instances: [{
              uuid: 'desktop-uuid-1',
              name: 'desktop-bugkgo7-mighty-vertex',
              version: 'v2.42.0-v2',
              status: 'online'
            }]
          });
        }
      });
    },
    switchToLocal: () => {},
    connectDesktop: () => true,
    disconnectDesktop: () => {},
    saveRemoteDesktop: () => '{"ok":true}',
    deleteRemoteDesktop: () => '{"ok":true}'
  },
  location: { href: 'http://127.0.0.1:45261/', pathname: '/', search: '', hash: '' },
  addEventListener: () => {},
  removeEventListener: () => {},
  dispatchEvent: () => {},
  requestAnimationFrame: (cb) => setImmediate(cb),
  cancelAnimationFrame: () => {},
  navigator: { userAgent: 'Mozilla/5.0 Android' }
};

global.window = windowObj;
global.localStorage = mockStorage;
global.navigator = windowObj.navigator;
global.MutationObserver = class { observe() {} disconnect() {} };
global.document = {
  readyState: 'complete',
  head,
  body,
  documentElement: new FakeEl('html'),
  getElementById: (id) => head.querySelector('#' + id) || body.querySelector('#' + id),
  createElement: (tag) => new FakeEl(tag),
  querySelectorAll: (sel) => body.querySelectorAll(sel),
  querySelector: (sel) => body.querySelector(sel),
  addEventListener: () => {},
  removeEventListener: () => {}
};

eval(bundleCode);

assert.ok(windowObj.__agRemoteDesktop, '__agRemoteDesktop public API must be installed');
assert.strictEqual(windowObj.__agRemoteDesktop.openByokSettings, undefined, 'openByokSettings must be removed from public API');
assert.strictEqual(windowObj.__agRemoteDesktop.getByokState, undefined, 'getByokState must be removed from public API');

windowObj.__agRemoteDesktop.openModal();
setTimeout(() => {
  const modal = body.querySelector('.agy-remote-modal');
  assert.ok(modal, 'Remote Desktop modal must render');
  const deskCard = modal.querySelector('[data-testid="agy-remote-desktop-byok-card"]');
  assert.ok(deskCard, 'Desktop API Keys (BYOK) card must remain present');
  const manageBtn = modal.querySelector('[data-testid="agy-remote-desktop-byok-open-btn"]');
  assert.ok(manageBtn, 'Manage Desktop Keys button must remain present');
  assert.strictEqual(manageBtn.textContent, 'Manage Desktop Keys');

  const fullText = modal.textContent;
  assert.ok(fullText.includes('Desktop API Keys (BYOK)'), 'Desktop API Keys (BYOK) heading must be visible');
  assert.ok(fullText.includes('desktop-bugkgo7-mighty-vertex'), 'Connected Desktop must be listed');
  for (const removed of [
    'Android API Keys (BYOK)',
    'enabled BYOK models configured on Android',
    'Desktop Loopback (5G / Any)',
    'Direct LAN / Tailscale',
    'Auto-enable when connecting to Desktop',
    'Enable on Desktop'
  ]) {
    assert.ok(!fullText.includes(removed), 'Remote modal must NOT render removed Android BYOK sync UI: ' + removed);
  }

  manageBtn.click();
  assert.strictEqual(openAiModelsCalls, 1, 'Clicking Manage Desktop Keys must open Desktop AI Models modal');
  console.log('REMOTE_DESKTOP_MODAL_CLEAN_OK');
  process.exit(0);
}, 40);
`
	cmd := exec.Command(nodeBin, "-e", script, bundlePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node Remote Desktop modal test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "REMOTE_DESKTOP_MODAL_CLEAN_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}

func TestByokOnlySaveAndApplyNoReloadAndLoginGateTransition(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found on PATH")
	}

	webDir, err := filepath.Abs(filepath.Join("..", "..", "..", "web"))
	if err != nil {
		t.Fatalf("resolve web dir: %v", err)
	}
	aiBundlePath := filepath.Join(webDir, "generated", "patches", "ai_models_menu.js")
	gaBundlePath := filepath.Join(webDir, "generated", "patches", "google_accounts.js")
	if _, err1 := os.Stat(aiBundlePath); err1 != nil {
		if _, bErr := BuildWebBundles(WebBuildOptions{WebDir: webDir, SkipMainPatch: true}); bErr != nil {
			t.Fatalf("BuildWebBundles: %v", bErr)
		}
	} else if _, err2 := os.Stat(gaBundlePath); err2 != nil {
		if _, bErr := BuildWebBundles(WebBuildOptions{WebDir: webDir, SkipMainPatch: true}); bErr != nil {
			t.Fatalf("BuildWebBundles: %v", bErr)
		}
	}

	script := `
const fs = require('fs');
const assert = require('assert');
const aiBundleCode = fs.readFileSync(process.argv[1], 'utf8');
const gaBundleCode = fs.readFileSync(process.argv[2], 'utf8');

class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'DIV').toUpperCase();
    this.children = [];
    this.parentNode = null;
    this.parentElement = null;
    this.attrs = Object.create(null);
    this.style = {};
    this._text = '';
    this._html = '';
    this.className = '';
    this.id = '';
    this.value = '';
    this.checked = false;
    this.disabled = false;
    this.type = '';
    this.listeners = Object.create(null);
    this.classList = {
      add: (...cls) => {
        const set = new Set((this.className || '').split(/\s+/).filter(Boolean));
        cls.forEach(c => set.add(c));
        this.className = Array.from(set).join(' ');
      },
      remove: (...cls) => {
        const set = new Set((this.className || '').split(/\s+/).filter(Boolean));
        cls.forEach(c => set.delete(c));
        this.className = Array.from(set).join(' ');
      },
      contains: (c) => (this.className || '').split(/\s+/).includes(c)
    };
  }
  appendChild(child) {
    if (!child) return child;
    if (child.parentNode && child.parentNode.removeChild) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.parentElement = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, ref) {
    if (!child) return child;
    if (child.parentNode && child.parentNode.removeChild) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.parentElement = this;
    const idx = this.children.indexOf(ref);
    if (idx >= 0) this.children.splice(idx, 0, child);
    else this.children.push(child);
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) this.children.splice(idx, 1);
    child.parentNode = null;
    child.parentElement = null;
    return child;
  }
  remove() {
    if (this.parentNode) this.parentNode.removeChild(this);
  }
  contains(node) {
    let cur = node;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'id') this.id = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener(ev, fn) {
    if (!this.listeners[ev]) return;
    this.listeners[ev] = this.listeners[ev].filter(f => f !== fn);
  }
  click() {
    const fns = this.listeners['click'] || [];
    for (const fn of fns) fn({ preventDefault(){}, stopPropagation(){}, currentTarget: this, target: this });
  }
  get nextSibling() {
    if (!this.parentNode) return null;
    const i = this.parentNode.children.indexOf(this);
    return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
  }
  set textContent(v) { this._text = String(v == null ? '' : v); this.children = []; }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
  set innerHTML(v) { this._html = String(v == null ? '' : v); if (this._html === '') { this.children = []; this._text = ''; } }
  get innerHTML() { return this._html; }
  matches(sel) {
    const s = sel.trim();
    if (s.startsWith('#')) return this.id === s.slice(1);
    if (s.startsWith('.')) return (this.className || '').split(/\s+/).includes(s.slice(1));
    const am = /^\[([^=\]]+)(?:="([^"]*)")?\]$/.exec(s);
    if (am) {
      const val = this.getAttribute(am[1]);
      return am[2] !== undefined ? val === am[2] : val !== null;
    }
    return this.tagName === s.toUpperCase();
  }
  querySelectorAll(sel) {
    const parts = sel.split(',').map(p => p.trim()).filter(Boolean);
    const out = [];
    const walk = (n) => {
      for (const ch of n.children) {
        if (parts.some(p => ch.matches(p))) out.push(ch);
        walk(ch);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

const BRIDGE_TOKEN = 'test-byok-no-reload-token';
const head = new FakeEl('head');
const body = new FakeEl('body');
const summaryEl = new FakeEl('div');
summaryEl.setAttribute('data-agy-ai-summary', '1');
summaryEl.textContent = 'Initial';
body.appendChild(summaryEl);

let isHybrid = false;
let pendingAddAccount = false;
let reloadCalls = 0;
let saveCalls = 0;
let userStatusRefreshCalls = 0;
let orchEventCount = 0;
let storedCfg = {
  schemaVersion: 2,
  enabled: true,
  activeProfileId: 'prof_oai',
  multiProviderMode: false,
  autoFailover: true,
  profiles: [{
    id: 'prof_oai',
    name: 'OpenAI Key',
    providerId: 'openai',
    baseUrl: 'https://api.openai.com/v1',
    apiKey: 'sk-byok-only-secret',
    wireProtocol: 'openai',
    enabled: true,
    priority: 0,
    models: [
      { modelId: 'gpt-4o', displayName: 'GPT-4o Initial', enabled: true, maxTokens: 128000, maxOutputTokens: 16384 }
    ]
  }]
};

const storageMap = new Map();
const localStorage = {
  getItem: (k) => storageMap.has(k) ? storageMap.get(k) : null,
  setItem: (k, v) => storageMap.set(k, String(v)),
  removeItem: (k) => storageMap.delete(k)
};

class FakeCustomEvent {
  constructor(type, init) { this.type = type; this.detail = init && init.detail; }
}
global.CustomEvent = FakeCustomEvent;

const windowObj = {
  __AG_NATIVE_BRIDGE_TOKEN__: BRIDGE_TOKEN,
  __AG_BRIDGE_TOKEN__: BRIDGE_TOKEN,
  __APP_CONFIG__: { isRemoteControl: false },
  location: {
    reload: () => { reloadCalls++; }
  },
  __agUserStatusRefresh: () => {
    userStatusRefreshCalls++;
    return Promise.resolve();
  },
  Android: {
    isHybridAiMode: (tok) => { assert.strictEqual(tok, BRIDGE_TOKEN); return isHybrid; },
    getAiConfig: (tok) => { assert.strictEqual(tok, BRIDGE_TOKEN); return JSON.stringify(storedCfg); },
    saveAiConfig: (tok, raw) => {
      assert.strictEqual(tok, BRIDGE_TOKEN);
      saveCalls++;
      storedCfg = JSON.parse(raw);
      return true;
    },
    getAiProfileHealth: (tok) => { assert.strictEqual(tok, BRIDGE_TOKEN); return JSON.stringify({ ok: true, profiles: {}, recentSwitches: [] }); },
    getGoogleAccounts: (tok) => {
      assert.strictEqual(tok, BRIDGE_TOKEN);
      return JSON.stringify({
        ok: true,
        activeAccountId: isHybrid ? 'acc_1' : '',
        pendingAddAccount: pendingAddAccount,
        accounts: []
      });
    },
    checkEngineReady: (tok) => { assert.strictEqual(tok, BRIDGE_TOKEN); return true; }
  },
  addEventListener: () => {},
  removeEventListener: () => {},
  dispatchEvent: (ev) => {
    if (ev && ev.type === 'agy:hybrid-orch-changed') orchEventCount++;
  },
  localStorage
};

global.window = windowObj;
global.localStorage = localStorage;
global.MutationObserver = class { observe() {} disconnect() {} };
global.document = {
  readyState: 'complete',
  head,
  body,
  getElementById: (id) => head.querySelector('#' + id) || body.querySelector('#' + id),
  createElement: (tag) => new FakeEl(tag),
  querySelectorAll: (sel) => body.querySelectorAll(sel),
  querySelector: (sel) => body.querySelector(sel),
  addEventListener: () => {},
  removeEventListener: () => {}
};

// Load both google_accounts.js and ai_models_menu.js generated bundles
eval(gaBundleCode);
eval(aiBundleCode);

// 1. BYOK-only inside Workbench (isHybrid=false, pendingAddAccount=false) -> ZERO reload!
assert.strictEqual(windowObj.__agIsByokOnlyMode(), true, 'Must detect BYOK-only mode');
assert.strictEqual(windowObj.__agFormatModelLabel('gpt-4o', 'gpt-4o'), 'GPT-4o Initial');

windowObj.__agOpenAiModelsModal();
let modal = body.querySelector('.agy-ai-modal');
assert.ok(modal, 'Modal must open in BYOK-only mode');

// Mutate saved model display name so we verify post-save display cache invalidation
storedCfg.profiles[0].models[0].displayName = 'GPT-4o Renamed';
// Re-open with updated config & save
windowObj.__agOpenAiModelsModal();
modal = body.querySelector('.agy-ai-modal');
let saveBtn = modal.querySelectorAll('button').find(b => b.textContent === 'Save & Apply');
assert.ok(saveBtn, 'Save & Apply button must exist in BYOK-only mode');
saveBtn.click();

assert.strictEqual(saveCalls, 1, 'saveAiConfig must be called once');
assert.strictEqual(reloadCalls, 0, 'BYOK-only Save & Apply inside workbench must NOT call location.reload synchronously');
assert.ok(userStatusRefreshCalls >= 1, '__agUserStatusRefresh must be triggered via refreshCatalog fallback');
assert.ok(orchEventCount >= 1, 'agy:hybrid-orch-changed must be dispatched for live label/orchestrator update');
assert.strictEqual(body.querySelector('.agy-ai-modal'), null, 'Modal must dismiss smoothly after BYOK-only Save & Apply');
assert.strictEqual(windowObj.__agFormatModelLabel('gpt-4o', 'gpt-4o'), 'GPT-4o Renamed', 'Display label cache must refresh immediately');
assert.ok(summaryEl.textContent.includes('OpenAI Key'), 'Inline AI summary must update immediately');

// Wait past waitForCoreRestart's 900ms timer to prove NO delayed reload was scheduled!
setTimeout(() => {
  assert.strictEqual(reloadCalls, 0, 'BYOK-only Save & Apply must trigger ZERO delayed location.reload() calls');

  // 2. Direct __agUserStatusRefresh fallback when __agGoogleAccounts is absent
  const prevGA = windowObj.__agGoogleAccounts;
  delete windowObj.__agGoogleAccounts;
  const refreshBeforeFallback = userStatusRefreshCalls;
  windowObj.__agOpenAiModelsModal();
  modal = body.querySelector('.agy-ai-modal');
  saveBtn = modal.querySelectorAll('button').find(b => b.textContent === 'Save & Apply');
  saveBtn.click();
  assert.strictEqual(userStatusRefreshCalls, refreshBeforeFallback + 1, 'Direct __agUserStatusRefresh fallback must fire when __agGoogleAccounts is absent');
  assert.strictEqual(reloadCalls, 0, 'Fallback BYOK-only Save & Apply must NOT reload');
  windowObj.__agGoogleAccounts = prevGA;

  // 3. Google Account Hybrid mode still saves without reload
  isHybrid = true;
  const refreshBeforeHybrid = userStatusRefreshCalls;
  windowObj.__agOpenAiModelsModal();
  modal = body.querySelector('.agy-ai-modal');
  saveBtn = modal.querySelectorAll('button').find(b => b.textContent === 'Save & Apply');
  saveBtn.click();
  assert.strictEqual(userStatusRefreshCalls, refreshBeforeHybrid + 1, 'Google Account Hybrid mode must refresh catalog');
  assert.strictEqual(reloadCalls, 0, 'Google Account Hybrid mode must NOT reload');

  // 4. Initial Login / Onboarding gate (isHybrid=false, pendingAddAccount=true) -> DOES wait & reload cleanly into workbench
  isHybrid = false;
  pendingAddAccount = true;
  windowObj.__agOpenAiModelsModal();
  modal = body.querySelector('.agy-ai-modal');
  saveBtn = modal.querySelectorAll('button').find(b => b.textContent === 'Save & Apply');
  saveBtn.click();
  assert.strictEqual(reloadCalls, 0, 'Login-gate transition waits for core restart before reloading');
  setTimeout(() => {
    assert.strictEqual(reloadCalls, 1, 'Login-gate Save & Apply must reload once after core restarts to enter BYOK workbench');
    console.log('BYOK_ONLY_NO_RELOAD_WEB_OK');
    process.exit(0);
  }, 1150);
}, 1150);
`
	cmd := exec.Command(nodeBin, "-e", script, aiBundlePath, gaBundlePath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node BYOK-only no-reload test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "BYOK_ONLY_NO_RELOAD_WEB_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
