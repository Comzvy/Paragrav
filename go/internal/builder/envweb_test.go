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
