package pkgmgr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func requireGPG(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Fatal("gpg is required for repository signature tests")
	}
	if _, err := exec.LookPath("gpgv"); err != nil {
		t.Fatal("gpgv is required for repository signature tests")
	}
}

type testSigner struct {
	home    string
	keyFile string
}

func newTestSigner(t *testing.T) *testSigner {
	t.Helper()
	requireGPG(t)
	home := t.TempDir()
	cmd := exec.Command("gpg", "--batch", "--passphrase", "", "--quick-gen-key", "pkg-test@paragrav.local", "rsa2048", "sign", "never")
	cmd.Env = append(os.Environ(), "GNUPGHOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg keygen: %v\n%s", err, out)
	}
	keyFile := filepath.Join(home, "pub.gpg")
	exp := exec.Command("gpg", "--batch", "--export", "pkg-test@paragrav.local")
	exp.Env = append(os.Environ(), "GNUPGHOME="+home)
	pub, err := exp.Output()
	if err != nil {
		t.Fatalf("gpg export: %v", err)
	}
	if err := os.WriteFile(keyFile, pub, 0o644); err != nil {
		t.Fatal(err)
	}
	return &testSigner{home: home, keyFile: keyFile}
}

func (s *testSigner) clearsign(t *testing.T, body []byte) []byte {
	t.Helper()
	in := filepath.Join(s.home, "Release")
	out := filepath.Join(s.home, "InRelease")
	if err := os.WriteFile(in, body, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("gpg", "--batch", "--yes", "--digest-algo", "SHA256", "--clearsign", "-o", out, in)
	cmd.Env = append(os.Environ(), "GNUPGHOME="+s.home)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg clearsign: %v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type localRepo struct {
	packagesGz []byte
	inRelease  []byte
	release    []byte
	deb        []byte
	debName    string
}

func (r *localRepo) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/dists/stable/InRelease", func(w http.ResponseWriter, req *http.Request) {
		if len(r.inRelease) == 0 {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(r.inRelease)
	})
	mux.HandleFunc("/dists/stable/Release", func(w http.ResponseWriter, req *http.Request) {
		if len(r.release) == 0 {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(r.release)
	})
	mux.HandleFunc("/dists/stable/main/binary-aarch64/Packages.gz", func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write(r.packagesGz)
	})
	mux.HandleFunc("/"+r.debName, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write(r.deb)
	})
	return mux
}

func makeReleaseBody(packagesGz []byte, date, validUntil string) []byte {
	var b strings.Builder
	b.WriteString("Suite: stable\n")
	b.WriteString("Codename: stable\n")
	if date != "" {
		fmt.Fprintf(&b, "Date: %s\n", date)
	}
	if validUntil != "" {
		fmt.Fprintf(&b, "Valid-Until: %s\n", validUntil)
	}
	b.WriteString("SHA256:\n")
	fmt.Fprintf(&b, " %s %d main/binary-aarch64/Packages.gz\n", sha256Hex(packagesGz), len(packagesGz))
	return []byte(b.String())
}

func setupPrefix(t *testing.T, repoURL string, allowHTTP bool, keyFile string) *Config {
	t.Helper()
	prefix := filepath.Join(t.TempDir(), "usr")
	if err := os.MkdirAll(filepath.Join(prefix, "etc", "pkg", "trusted.gpg.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if keyFile != "" {
		data, err := os.ReadFile(keyFile)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(prefix, "etc", "pkg", "trusted.gpg.d", "test.gpg"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	conf := fmt.Sprintf("PKG_REPOS=(\n    %q\n)\nPKG_CHANNEL=stable\nPKG_COMPONENT=main\nPKG_ARCH=aarch64\n", repoURL)
	if allowHTTP {
		conf += "PKG_ALLOW_HTTP=1\n"
	}
	if err := os.WriteFile(filepath.Join(prefix, "etc", "pkg", "repo.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", prefix)
	t.Setenv("PKG_ROOT", "")
	t.Setenv("PKG_REPOS", "")
	t.Setenv("PKG_ALLOW_HTTP", "")
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestHTTPRepoRejectedUnlessAllowed(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "usr")
	if err := os.MkdirAll(filepath.Join(prefix, "etc", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	conf := "PKG_REPOS=(\"http://127.0.0.1:9/termux-main\")\n"
	if err := os.WriteFile(filepath.Join(prefix, "etc", "pkg", "repo.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(prefix)
	if err == nil || !strings.Contains(err.Error(), "http://") {
		t.Fatalf("expected http repo to be rejected, got %v", err)
	}
	if !strings.Contains(err.Error(), "PKG_ALLOW_HTTP=1") {
		t.Fatalf("expected safe-path hint in error, got %v", err)
	}
}

func TestSignedUnsignedExpiredTamperedRepos(t *testing.T) {
	signer := newTestSigner(t)
	packages := []byte("Package: hello\nVersion: 1.0.0\nArchitecture: aarch64\nFilename: pool/hello.deb\nSize: 4\nSHA256: " + strings.Repeat("a", 64) + "\n")
	gz := gzipBytes(t, packages)
	now := time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 MST")

	t.Run("signed", func(t *testing.T) {
		body := makeReleaseBody(gz, now, "")
		repo := &localRepo{packagesGz: gz, inRelease: signer.clearsign(t, body), debName: "pool/hello.deb", deb: []byte("deb")}
		srv := httptest.NewServer(repo.handler())
		defer srv.Close()
		cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
		var stdout, stderr bytes.Buffer
		if err := cmdUpdate(cfg, &stdout, &stderr); err != nil {
			t.Fatalf("signed update failed: %v\nstderr=%s", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), "All packages are up to date.") && !strings.Contains(stdout.String(), "can be upgraded") {
			t.Fatalf("unexpected update output: %s", stdout.String())
		}
		if _, err := os.Stat(filepath.Join(cfg.PkgIndex, "repo.1.Packages")); err != nil {
			t.Fatal("expected signed index to be stored")
		}
	})

	t.Run("unsigned", func(t *testing.T) {
		body := makeReleaseBody(gz, now, "")
		repo := &localRepo{packagesGz: gz, release: body, debName: "pool/hello.deb"}
		srv := httptest.NewServer(repo.handler())
		defer srv.Close()
		cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
		err := cmdUpdate(cfg, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected unsigned repo to fail closed")
		}
		if !strings.Contains(err.Error(), "no verified repository index") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("expired", func(t *testing.T) {
		body := makeReleaseBody(gz, now, "Thu, 01 Jan 1970 00:00:00 UTC")
		repo := &localRepo{packagesGz: gz, inRelease: signer.clearsign(t, body), debName: "pool/hello.deb"}
		srv := httptest.NewServer(repo.handler())
		defer srv.Close()
		cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
		var stderr bytes.Buffer
		err := cmdUpdate(cfg, &bytes.Buffer{}, &stderr)
		if err == nil {
			t.Fatal("expected expired repo to fail closed")
		}
		if !strings.Contains(stderr.String(), "expired") && !strings.Contains(err.Error(), "expired") {
			t.Fatalf("expected expiry error, err=%v stderr=%s", err, stderr.String())
		}
	})

	t.Run("tampered", func(t *testing.T) {
		body := makeReleaseBody(gz, now, "")
		signed := signer.clearsign(t, body)
		tampered := bytes.Replace(signed, []byte("Suite: stable"), []byte("Suite: evilxx"), 1)
		repo := &localRepo{packagesGz: gz, inRelease: tampered, debName: "pool/hello.deb"}
		srv := httptest.NewServer(repo.handler())
		defer srv.Close()
		cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
		if err := cmdUpdate(cfg, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Fatal("expected tampered InRelease to fail closed")
		}
	})
}

func TestRejectOlderIndex(t *testing.T) {
	signer := newTestSigner(t)
	packages := []byte("Package: hello\nVersion: 1.0.0\nArchitecture: aarch64\nFilename: pool/hello.deb\nSize: 4\nSHA256: " + strings.Repeat("a", 64) + "\n")
	gz := gzipBytes(t, packages)
	newer := time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 MST")
	older := time.Now().UTC().Add(-48 * time.Hour).Format("Mon, 02 Jan 2006 15:04:05 MST")

	repo := &localRepo{packagesGz: gz, inRelease: signer.clearsign(t, makeReleaseBody(gz, newer, "")), debName: "pool/hello.deb"}
	srv := httptest.NewServer(repo.handler())
	defer srv.Close()
	cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
	if err := cmdUpdate(cfg, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("first update: %v", err)
	}
	repo.inRelease = signer.clearsign(t, makeReleaseBody(gz, older, ""))
	var stderr bytes.Buffer
	if err := cmdUpdate(cfg, &bytes.Buffer{}, &stderr); err == nil {
		t.Fatal("expected older index to be rejected")
	}
	if !strings.Contains(stderr.String(), "older than the last accepted") {
		t.Fatalf("expected rollback warning, stderr=%s", stderr.String())
	}
}

func TestDropStaleMirrorIndexes(t *testing.T) {
	signer := newTestSigner(t)
	packages := []byte("Package: hello\nVersion: 1.0.0\nArchitecture: aarch64\nFilename: pool/hello.deb\nSize: 4\nSHA256: " + strings.Repeat("a", 64) + "\n")
	gz := gzipBytes(t, packages)
	now := time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 MST")
	repo := &localRepo{packagesGz: gz, inRelease: signer.clearsign(t, makeReleaseBody(gz, now, "")), debName: "pool/hello.deb"}
	srv := httptest.NewServer(repo.handler())
	defer srv.Close()

	prefix := filepath.Join(t.TempDir(), "usr")
	if err := os.MkdirAll(filepath.Join(prefix, "etc", "pkg", "trusted.gpg.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	key, _ := os.ReadFile(signer.keyFile)
	_ = os.WriteFile(filepath.Join(prefix, "etc", "pkg", "trusted.gpg.d", "test.gpg"), key, 0o644)
	conf := fmt.Sprintf("PKG_ALLOW_HTTP=1\nPKG_REPOS=(\n    %q\n    %q\n)\n", srv.URL, srv.URL)
	_ = os.WriteFile(filepath.Join(prefix, "etc", "pkg", "repo.conf"), []byte(conf), 0o644)
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.EnsureDirs()
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.2.Packages"), []byte("stale"), 0o644)
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.2.tsv"), []byte("stale"), 0o644)
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.2.url"), []byte("http://removed.example\n"), 0o644)
	if err := cmdUpdate(cfg, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.PkgIndex, "repo.2.url")); !os.IsNotExist(err) {
		t.Fatal("expected stale repo.2 index to be removed after successful update")
	}
}

func TestLiveDefaultMirrorsVerify(t *testing.T) {
	requireGPG(t)
	keySrc := filepath.Join("..", "..", "..", "env", "overlay", "etc", "pkg", "trusted.gpg.d")
	if _, err := os.Stat(filepath.Join(keySrc, "termux-autobuilds.gpg")); err != nil {
		t.Fatalf("bundled keyring missing: %v", err)
	}
	mirrors := []string{
		"https://packages-cf.termux.dev/apt/termux-main",
		"https://mirrors.bfsu.edu.cn/termux/apt/termux-main",
		"https://mirrors.tuna.tsinghua.edu.cn/termux/apt/termux-main",
		"https://packages.termux.dev/apt/termux-main",
	}
	verified := 0
	for _, mirror := range mirrors {
		t.Run(mirror, func(t *testing.T) {
			prefix := filepath.Join(t.TempDir(), "usr")
			dst := filepath.Join(prefix, "etc", "pkg", "trusted.gpg.d")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(keySrc)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".gpg") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(keySrc, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dst, e.Name()), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			conf := fmt.Sprintf("PKG_REPOS=(%q)\nPKG_CHANNEL=stable\nPKG_COMPONENT=main\nPKG_ARCH=aarch64\n", mirror)
			if err := os.WriteFile(filepath.Join(prefix, "etc", "pkg", "repo.conf"), []byte(conf), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig(prefix)
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if err := cmdUpdate(cfg, &stdout, &stderr); err != nil {
				errOut := strings.TrimSpace(stderr.String())
				if isMirrorUnreachableOnly(errOut, mirror) {
					t.Skipf("live mirror %s unreachable from this runner: %s", mirror, errOut)
				}
				t.Fatalf("live mirror %s failed verification: %v\nstderr=%s", mirror, err, errOut)
			}
			verified++
		})
	}
	if verified == 0 {
		t.Fatalf("no live default mirror could be verified (0/%d reachable)", len(mirrors))
	}
}

func isMirrorUnreachableOnly(stderr, mirror string) bool {
	trimmed := strings.TrimSpace(stderr)
	return trimmed == "pkg: warn: unreachable signed InRelease/Release: "+mirror ||
		trimmed == "pkg: warn: unreachable: "+mirror
}

func TestIsMirrorUnreachableOnly(t *testing.T) {
	const mirror = "https://mirrors.tuna.tsinghua.edu.cn/termux/apt/termux-main"
	if !isMirrorUnreachableOnly("pkg: warn: unreachable signed InRelease/Release: "+mirror+"\n", mirror) {
		t.Fatal("expected unreachable InRelease/Release warning to match")
	}
	if !isMirrorUnreachableOnly("pkg: warn: unreachable: "+mirror+"\n", mirror) {
		t.Fatal("expected unreachable Packages.gz warning to match")
	}
	for _, bad := range []string{
		"",
		"pkg: warn: " + mirror + ": unsigned repository index rejected",
		"pkg: warn: " + mirror + ": invalid signature",
		"pkg: warn: " + mirror + ": rollback rejected",
		"pkg: warn: unreachable signed InRelease/Release: https://other.example/apt",
		"pkg: warn: unreachable signed InRelease/Release: " + mirror + "\npkg: warn: invalid signature",
	} {
		if isMirrorUnreachableOnly(bad, mirror) {
			t.Fatalf("unexpected match for %q", bad)
		}
	}
}

func TestSharedFileGuardAndConflicts(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.EnsureDirs()
	_ = os.MkdirAll(filepath.Join(prefix, "lib"), 0o755)
	_ = os.WriteFile(filepath.Join(prefix, "lib", "shared.so"), []byte("shared"), 0o644)
	_ = DBPut(cfg, InstalledMeta{Name: "aaa", Version: "1.0", Arch: "aarch64"}, []string{"lib/shared.so"})
	_ = DBPut(cfg, InstalledMeta{Name: "bbb", Version: "1.0", Arch: "aarch64"}, []string{"lib/shared.so"})
	if err := cmdRemove(cfg, []string{"aaa"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("remove aaa: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prefix, "lib", "shared.so")); err != nil {
		t.Fatal("shared file was deleted while bbb still owns it")
	}
	if !DBExists(cfg, "bbb") {
		t.Fatal("bbb should remain installed")
	}

	packagesText := `Package: nodejs
Version: 2.0.0
Architecture: aarch64
Conflicts: nodejs-lts
Filename: pool/nodejs.deb
Size: 10
SHA256: 0000000000000000000000000000000000000000000000000000000000000001

Package: nodejs-lts
Version: 1.0.0
Architecture: aarch64
Conflicts: nodejs
Filename: pool/nodejs-lts.deb
Size: 10
SHA256: 0000000000000000000000000000000000000000000000000000000000000002
`
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.1.Packages"), []byte(packagesText), 0o644)
	if err := IndexRebuildAll(cfg); err != nil {
		t.Fatal(err)
	}
	_ = DBPut(cfg, InstalledMeta{Name: "nodejs", Version: "2.0.0", Arch: "aarch64"}, []string{"bin/node"})
	idx, err := LoadIndexCache(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkInstallConflicts(cfg, idx, []string{"nodejs-lts"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected conflict between nodejs and nodejs-lts")
	}
}

func TestDpkgImportedRemoveAndUpgradeCleanup(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.EnsureDirs()
	_ = os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(prefix, "var", "lib", "dpkg", "info"), 0o755)
	_ = os.WriteFile(filepath.Join(prefix, "bin", "nano"), []byte("nano"), 0o755)
	status := "Package: nano\nStatus: install ok installed\nVersion: 1.0\nArchitecture: aarch64\n"
	_ = os.WriteFile(filepath.Join(prefix, "var", "lib", "dpkg", "status"), []byte(status), 0o644)
	list := filepath.ToSlash(filepath.Join(prefix, "bin", "nano")) + "\n"
	_ = os.WriteFile(filepath.Join(prefix, "var", "lib", "dpkg", "info", "nano.list"), []byte(list), 0o644)
	if err := DBSyncDpkg(cfg); err != nil {
		t.Fatal(err)
	}
	files, _ := DBReadFiles(cfg, "nano")
	if len(files) == 0 {
		t.Fatal("expected dpkg file list to be imported")
	}
	if err := cmdRemove(cfg, []string{"nano"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("remove nano: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prefix, "bin", "nano")); !os.IsNotExist(err) {
		t.Fatal("expected imported nano binary to be removed")
	}
	if err := DBSyncDpkg(cfg); err != nil {
		t.Fatal(err)
	}
	if DBExists(cfg, "nano") {
		t.Fatal("removed dpkg package was re-imported")
	}

	// Upgrade leftover + conffile preservation
	_ = os.MkdirAll(filepath.Join(prefix, "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(prefix, "etc", "cc.conf"), []byte("user-edit\n"), 0o644)
	_ = os.WriteFile(filepath.Join(prefix, "lib", "old.so"), []byte("old"), 0o644)
	_ = DBPut(cfg, InstalledMeta{Name: "tool", Version: "1.0", Arch: "aarch64"}, []string{"etc/cc.conf", "lib/old.so", "bin/tool"})
	_ = saveConffileHashes(cfg, "tool", []string{"etc/cc.conf"})
	// Pretend the installed hash is the original packaged content, so the edit is kept.
	_ = writeAtomicFile(conffileHashPath(cfg, "tool"), []byte(sha256Hex([]byte("original\n"))+" etc/cc.conf\n"), 0o644)

	debPath := filepath.Join(tmp, "tool.deb")
	makeSyntheticDebWithControl(t, debPath, "Package: tool\nVersion: 2.0\nArchitecture: aarch64\n", "etc/cc.conf\n", []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/etc/cc.conf", data: []byte("new-default\n")},
		{name: "./data/data/com.termux/files/usr/bin/tool", data: []byte("tool2")},
	})
	cache := filepath.Join(cfg.PkgCache, "tool.deb")
	data, _ := os.ReadFile(debPath)
	_ = os.WriteFile(cache, data, 0o644)
	sum := sha256Hex(data)
	pkgText := fmt.Sprintf("Package: tool\nVersion: 2.0\nArchitecture: aarch64\nFilename: tool.deb\nSize: %d\nSHA256: %s\n", len(data), sum)
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.1.Packages"), []byte(pkgText), 0o644)
	_ = IndexRebuildAll(cfg)
	idx, _ := LoadIndexCache(cfg)
	var stdout, stderr bytes.Buffer
	if err := unpackOne(cfg, idx, "tool", &stdout, &stderr); err != nil {
		t.Fatalf("upgrade unpack: %v\nstderr=%s", err, stderr.String())
	}
	got, _ := os.ReadFile(filepath.Join(prefix, "etc", "cc.conf"))
	if string(got) != "user-edit\n" {
		t.Fatalf("user config was overwritten: %q", got)
	}
	if _, err := os.Stat(filepath.Join(prefix, "etc", "cc.conf.pkgnew")); err != nil {
		t.Fatal("expected new config to be saved as .pkgnew")
	}
	if _, err := os.Stat(filepath.Join(prefix, "lib", "old.so")); !os.IsNotExist(err) {
		t.Fatal("expected leftover old library to be removed on upgrade")
	}
}

func makeSyntheticDebWithControl(t *testing.T, outPath, control, conffiles string, entries []synthTarEntry) {
	t.Helper()
	var ctrlBuf bytes.Buffer
	gzCtrl := gzip.NewWriter(&ctrlBuf)
	twCtrl := tar.NewWriter(gzCtrl)
	ctrlBody := []byte(control)
	_ = twCtrl.WriteHeader(&tar.Header{Name: "./control", Mode: 0o644, Size: int64(len(ctrlBody)), Typeflag: tar.TypeReg})
	_, _ = twCtrl.Write(ctrlBody)
	if conffiles != "" {
		cf := []byte(conffiles)
		_ = twCtrl.WriteHeader(&tar.Header{Name: "./conffiles", Mode: 0o644, Size: int64(len(cf)), Typeflag: tar.TypeReg})
		_, _ = twCtrl.Write(cf)
	}
	post := []byte("#!/bin/sh\n")
	_ = twCtrl.WriteHeader(&tar.Header{Name: "./postinst", Mode: 0o755, Size: int64(len(post)), Typeflag: tar.TypeReg})
	_, _ = twCtrl.Write(post)
	_ = twCtrl.Close()
	_ = gzCtrl.Close()

	var dataBuf bytes.Buffer
	gzData := gzip.NewWriter(&dataBuf)
	twData := tar.NewWriter(gzData)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(e.data))}
		if err := twData.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		_, _ = twData.Write(e.data)
	}
	_ = twData.Close()
	_ = gzData.Close()

	arEntry := func(name string, data []byte) []byte {
		hdr := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", name+"/", 0, 0, 0, 0o100644, len(data))
		var b bytes.Buffer
		b.WriteString(hdr)
		b.Write(data)
		if len(data)%2 == 1 {
			b.WriteByte('\n')
		}
		return b.Bytes()
	}
	var deb bytes.Buffer
	deb.WriteString("!<arch>\n")
	deb.Write(arEntry("debian-binary", []byte("2.0\n")))
	deb.Write(arEntry("control.tar.gz", ctrlBuf.Bytes()))
	deb.Write(arEntry("data.tar.gz", dataBuf.Bytes()))
	if err := os.WriteFile(outPath, deb.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateReportsUpgradableCount(t *testing.T) {
	signer := newTestSigner(t)
	packages := []byte("Package: hello\nVersion: 2.0.0\nArchitecture: aarch64\nFilename: pool/hello.deb\nSize: 4\nSHA256: " + strings.Repeat("a", 64) + "\n")
	gz := gzipBytes(t, packages)
	now := time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 MST")
	repo := &localRepo{packagesGz: gz, inRelease: signer.clearsign(t, makeReleaseBody(gz, now, "")), debName: "pool/hello.deb"}
	srv := httptest.NewServer(repo.handler())
	defer srv.Close()
	cfg := setupPrefix(t, srv.URL, true, signer.keyFile)
	_ = DBPut(cfg, InstalledMeta{Name: "hello", Version: "1.0.0", Arch: "aarch64"}, nil)
	var stdout bytes.Buffer
	if err := cmdUpdate(cfg, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "All packages are up to date.") {
		t.Fatalf("update claimed everything was current while an upgrade exists: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "1 package can be upgraded") {
		t.Fatalf("expected upgradable count, got %s", stdout.String())
	}
}
