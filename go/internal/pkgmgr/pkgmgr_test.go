package pkgmgr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompareVersionDpkgSemantics(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.0.1", "1.0.0", 1},
		{"2.0", "10.0", -1},
		{"1.0~rc1", "1.0", -1},
		{"1:1.0", "2.0", 1},
		{"1.0-1", "1.0-2", -1},
		{"1.0", "1.0-0", 0},
		{"1.0-1", "1.0-1", 0},
		{"1.2.3-4", "1.2.3-4build1", -1},
		{"1.0a", "1.0b", -1},
		{"1.0+really1.1", "1.0", 1},
		{"a1", "1", 1},
		{"1", "a1", -1},
		{"1.0+a1", "1.0+1", 1},
		{"1.0+1", "1.0+a1", -1},
		{"1.0~rc1", "1.0~1", 1},
		{"1.0~1", "1.0~rc1", -1},
		{"1.0~~", "1.0~~a", -1},
		{"1.0~~a", "1.0~", -1},
		{"1.0~", "1.0", -1},
		{"1.0~", "1.0~0", 0},
		{"1.0a", "1.0.1", -1},
		{"0:1.0", "1.0", 0},
		{"10:1.0", "2:9.9", 1},
		{"", "", 0},
		{"", "1.0", -1},
		{"~", "", -1},
	}
	for _, tc := range cases {
		if got := CompareVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestVersionSatisfies(t *testing.T) {
	if !VersionSatisfies("1.2.0", ">=", "1.0.0") {
		t.Fatal("expected 1.2.0 >= 1.0.0")
	}
	if VersionSatisfies("0.9", ">=", "1.0.0") {
		t.Fatal("expected 0.9 >= 1.0.0 to be false")
	}
	if !VersionSatisfies("1.0", "=", "1.0") {
		t.Fatal("expected 1.0 = 1.0")
	}
	if VersionSatisfies("1.0", ">>", "1.0") {
		t.Fatal("expected 1.0 >> 1.0 to be false")
	}
	if !VersionSatisfies("1:2.0", ">=", "2.0") {
		t.Fatal("expected 1:2.0 >= 2.0")
	}
}

func TestIndexAndDBAndResolver(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	packagesText := `Package: libhello
Version: 1.0.0
Architecture: aarch64
Filename: pool/main/l/libhello/libhello_1.0.0_aarch64.deb
Size: 100
SHA256: 0000000000000000000000000000000000000000000000000000000000000001

Package: world
Version: 1.0.0
Architecture: aarch64
Essential: yes
Provides: glob
Filename: pool/main/w/world/world_1.0.0_aarch64.deb
Size: 100
SHA256: 0000000000000000000000000000000000000000000000000000000000000002

Package: hello
Version: 1.0.0
Architecture: aarch64
Depends: libhello (>= 1.0),
 world | glob
Filename: pool/main/h/hello/hello_1.0.0_aarch64.deb
Size: 200
SHA256: 0000000000000000000000000000000000000000000000000000000000000003

Package: prebase
Version: 1.0.0
Architecture: aarch64
Filename: pool/main/p/prebase/prebase_1.0.0_aarch64.deb
Size: 100
SHA256: 1111111111111111111111111111111111111111111111111111111111111111

Package: bothdeps
Version: 2.0.0
Architecture: aarch64
Depends: libhello (>= 1.0)
Pre-Depends: prebase (>= 1.0)
Filename: pool/main/b/bothdeps/bothdeps_2.0.0_aarch64.deb
Size: 200
SHA256: 2222222222222222222222222222222222222222222222222222222222222222

Package: ssl3compat
Version: 3.6.5
Architecture: aarch64
Filename: pool/main/s/ssl3compat/ssl3compat_3.6.5_aarch64.deb
Size: 100
SHA256: 4444444444444444444444444444444444444444444444444444444444444444

Package: ssl4
Version: 1:4.1.1
Architecture: aarch64
Depends: ssl3compat
Pre-Depends: ssl3compat
Filename: pool/main/s/ssl4/ssl4_1:4.1.1_aarch64.deb
Size: 100
SHA256: 5555555555555555555555555555555555555555555555555555555555555555

Package: curllib
Version: 8.24.0-1
Architecture: aarch64
Depends: ssl4 (>= 1:4.1.1)
Pre-Depends: ssl4 (>= 1:4.1.1)
Filename: pool/main/c/curllib/curllib_8.24.0-1_aarch64.deb
Size: 100
SHA256: 6666666666666666666666666666666666666666666666666666666666666666

Package: curlcli
Version: 8.24.0-1
Architecture: aarch64
Depends: curllib (= 8.24.0-1)
Filename: pool/main/c/curlcli/curlcli_8.24.0-1_aarch64.deb
Size: 100
SHA256: 7777777777777777777777777777777777777777777777777777777777777777

Package: llamapp
Version: 1.1.1-4
Architecture: aarch64
Depends: curllib
Filename: pool/main/l/llamapp/llamapp_1.1.1-4_aarch64.deb
Size: 100
SHA256: 8888888888888888888888888888888888888888888888888888888888888888
`
	idxFile := filepath.Join(cfg.PkgIndex, "repo.1.Packages")
	if err := os.WriteFile(idxFile, []byte(packagesText), 0o644); err != nil {
		t.Fatalf("write Packages: %v", err)
	}
	if err := IndexRebuildAll(cfg); err != nil {
		t.Fatalf("IndexRebuildAll: %v", err)
	}

	e, err := IndexLookup(cfg, "hello")
	if err != nil || e == nil {
		t.Fatalf("IndexLookup(hello) failed: %v", err)
	}
	if e.Depends != "libhello (>= 1.0), world | glob" {
		t.Fatalf("unexpected continuation Depends: %q", e.Depends)
	}

	order, err := Resolve(cfg, false, []string{"hello"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("Resolve(hello): %v", err)
	}
	if strings.Join(order, ",") != "libhello,world,hello" {
		t.Fatalf("Resolve(hello) = %v, want [libhello world hello]", order)
	}

	provOrder, err := Resolve(cfg, false, []string{"glob"}, &bytes.Buffer{})
	if err != nil || strings.Join(provOrder, ",") != "world" {
		t.Fatalf("Resolve(glob) = %v, err=%v", provOrder, err)
	}

	if _, err := Resolve(cfg, false, []string{"missing-package"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error for missing-package")
	}

	bothOrder, err := Resolve(cfg, false, []string{"bothdeps"}, &bytes.Buffer{})
	if err != nil || strings.Join(bothOrder, ",") != "libhello,prebase,bothdeps" {
		t.Fatalf("Resolve(bothdeps) = %v, err=%v", bothOrder, err)
	}

	// Lockstep reverse-dep upgrade healing
	_ = DBPut(cfg, InstalledMeta{Name: "ssl4", Version: "1:3.6.5", Arch: "aarch64"}, nil)
	_ = DBPut(cfg, InstalledMeta{Name: "curllib", Version: "8.23.0", Arch: "aarch64", Depends: "ssl4 (>= 1:3.2.1-1)"}, nil)
	_ = DBPut(cfg, InstalledMeta{Name: "curlcli", Version: "8.23.0", Arch: "aarch64", Depends: "curllib (= 8.23.0)"}, nil)
	_ = DBPut(cfg, InstalledMeta{Name: "llamapp", Version: "1.1.1-4", Arch: "aarch64", Depends: "curllib"}, nil)

	healOrder, err := Resolve(cfg, false, []string{"llamapp"}, &bytes.Buffer{})
	if err != nil || strings.Join(healOrder, ",") != "ssl3compat,ssl4,curllib,curlcli" {
		t.Fatalf("lockstep heal = %v, err=%v", healOrder, err)
	}

	// DB owner + remove
	_ = DBPut(cfg, InstalledMeta{Name: "hello", Version: "1.0.0", Arch: "aarch64"}, []string{"bin/hello", "lib/libhello.so"})
	owners, err := DBOwner(cfg, "bin/hello")
	if err != nil || len(owners) != 1 || owners[0] != "hello" {
		t.Fatalf("DBOwner = %v, err=%v", owners, err)
	}
	DBRemove(cfg, "hello")
	if DBExists(cfg, "hello") {
		t.Fatal("expected hello removed")
	}
}

type synthTarEntry struct {
	name     string
	typeflag byte
	linkname string
	data     []byte
}

func makeSyntheticDeb(t *testing.T, outPath string, entries []synthTarEntry) {
	t.Helper()

	var ctrlBuf bytes.Buffer
	gzCtrl := gzip.NewWriter(&ctrlBuf)
	twCtrl := tar.NewWriter(gzCtrl)
	ctrlBody := []byte("Package: test\nVersion: 1.0\nArchitecture: aarch64\n")
	_ = twCtrl.WriteHeader(&tar.Header{Name: "./control", Mode: 0o644, Size: int64(len(ctrlBody)), Typeflag: tar.TypeReg})
	_, _ = twCtrl.Write(ctrlBody)
	_ = twCtrl.Close()
	_ = gzCtrl.Close()

	var dataBuf bytes.Buffer
	gzData := gzip.NewWriter(&dataBuf)
	twData := tar.NewWriter(gzData)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf == tar.TypeReg {
			hdr.Size = int64(len(e.data))
		}
		if err := twData.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader %s: %v", e.name, err)
		}
		if tf == tar.TypeReg && len(e.data) > 0 {
			_, _ = twData.Write(e.data)
		}
	}
	_ = twData.Close()
	_ = gzData.Close()

	arEntry := func(name string, data []byte) []byte {
		hdr := fmt.Sprintf("%-16s%-12s%-6s%-6s%-8s%-10d`\n", name, "0", "0", "0", "100644", len(data))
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
		t.Fatalf("write deb: %v", err)
	}
}

func TestDebSecurityValidation(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")

	validDeb := filepath.Join(tmp, "valid.deb")
	makeSyntheticDeb(t, validDeb, []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/bin/", typeflag: tar.TypeDir},
		{name: "./data/data/com.termux/files/usr/bin/app", data: []byte("#!/data/data/com.termux/files/usr/bin/sh\necho ok\n")},
		{name: "./data/data/com.termux/files/usr/bin/app2", typeflag: tar.TypeSymlink, linkname: "app"},
		{name: "./data/data/com.termux/files/usr/bin/app3", typeflag: tar.TypeSymlink, linkname: "/data/data/com.termux/files/usr/bin/app"},
	})
	if err := DebValidateData(validDeb, prefix); err != nil {
		t.Fatalf("expected valid.deb to pass, got: %v", err)
	}
	if ver, err := DebField(validDeb, "Version"); err != nil || ver != "1.0" {
		t.Fatalf("DebField(Version) = %q, err=%v", ver, err)
	}
	files, err := DebFiles(validDeb, prefix, 6)
	if err != nil || len(files) < 3 {
		t.Fatalf("DebFiles = %v, err=%v", files, err)
	}

	malicious := map[string][]synthTarEntry{
		"sym_escape_home.deb": {
			{name: "./data/data/com.termux/files/usr/evil", typeflag: tar.TypeSymlink, linkname: "/data/user/0/com.paragrav/files"},
			{name: "./data/data/com.termux/files/usr/evil/.bashrc", data: []byte("pwn")},
		},
		"sym_escape_rel.deb": {
			{name: "./data/data/com.termux/files/usr/bin/esc", typeflag: tar.TypeSymlink, linkname: "../../escape"},
		},
		"sym_parent.deb": {
			{name: "./data/data/com.termux/files/usr/sub", typeflag: tar.TypeSymlink, linkname: "bin"},
			{name: "./data/data/com.termux/files/usr/sub/pwn", data: []byte("pwn")},
		},
		"sym_chain_rel.deb": {
			{name: "./data/data/com.termux/files/usr/a/b/c/up", typeflag: tar.TypeSymlink, linkname: "../.."},
			{name: "./data/data/com.termux/files/usr/a/b/c/esc", typeflag: tar.TypeSymlink, linkname: "up/../../outside_prefix"},
		},
		"sym_chain_abs.deb": {
			{name: "./data/data/com.termux/files/usr/a/b/c/up", typeflag: tar.TypeSymlink, linkname: "../.."},
			{name: "./data/data/com.termux/files/usr/a/b/c/esc", typeflag: tar.TypeSymlink, linkname: "/data/data/com.termux/files/usr/a/b/c/up/../../outside_prefix"},
		},
		"dev_node.deb": {
			{name: "./data/data/com.termux/files/usr/dev/null", typeflag: tar.TypeChar},
		},
		"fifo.deb": {
			{name: "./data/data/com.termux/files/usr/tmp/pipe", typeflag: tar.TypeFifo},
		},
		"hardlink_escape.deb": {
			{name: "./data/data/com.termux/files/usr/bin/h", typeflag: tar.TypeLink, linkname: "/etc/passwd"},
		},
	}

	for name, entries := range malicious {
		p := filepath.Join(tmp, name)
		makeSyntheticDeb(t, p, entries)
		if err := DebValidateData(p, prefix); err == nil {
			t.Errorf("expected malicious deb %s to be rejected", name)
		}
	}
}

func TestFetchReleaseParserAndRemoveGuards(t *testing.T) {
	inRelease := `-----BEGIN PGP SIGNED MESSAGE-----
Hash: SHA512

Suite: stable
SHA256:
 AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA 737427 main/binary-aarch64/Packages.gz
 bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 100 main/binary-arm/Packages.gz
SHA512:
 cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc 737427 main/binary-aarch64/Packages.gz
-----BEGIN PGP SIGNATURE-----
`
	got := ParseReleaseSHA256(strings.NewReader(inRelease), "main/binary-aarch64/Packages.gz")
	if got != strings.Repeat("a", 64) {
		t.Fatalf("ParseReleaseSHA256 = %q", got)
	}
	if missing := ParseReleaseSHA256(strings.NewReader(inRelease), "main/binary-riscv64/Packages.gz"); missing != "" {
		t.Fatalf("expected empty for missing entry, got %q", missing)
	}

	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	cfg, _ := LoadConfig(prefix)
	_ = cfg.EnsureDirs()

	// Reject empty/invalid sha256
	outPath := filepath.Join(tmp, "cached.deb")
	if err := Fetch(cfg, "https://example.invalid/x.deb", "", outPath, 0, 1, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected fetch to reject empty sha256")
	}
	payload := []byte("cached-payload")
	_ = os.WriteFile(outPath, payload, 0o644)
	sum := sha256.Sum256(payload)
	if err := Fetch(cfg, "https://example.invalid/x.deb", strings.ToUpper(hex.EncodeToString(sum[:])), outPath, 0, 1, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("expected cache hit with uppercase sha256: %v", err)
	}

	// Remove guards + bridge cleanup + path traversal rejection
	_ = os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(prefix, "var", "lib", "dpkg"), 0o755)
	_ = os.MkdirAll(filepath.Join(tmp, "runtime", "bin"), 0o755)
	dpkgStatus := `Package: bash
Essential: yes
Status: install ok installed
Architecture: aarch64
Version: 5.3.20
Depends: libcore

Package: libcore
Status: install ok installed
Architecture: aarch64
Version: 1.0.0
`
	_ = os.WriteFile(filepath.Join(prefix, "var", "lib", "dpkg", "status"), []byte(dpkgStatus), 0o644)
	_ = os.WriteFile(filepath.Join(prefix, "bin", "leafbin"), []byte("x"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "runtime", "bin", "leafbin"), []byte("x"), 0o755)
	_ = DBPut(cfg, InstalledMeta{Name: "leafpkg", Version: "1.0.0", Arch: "aarch64", Depends: "libbase", PreDepends: "predep"}, []string{"bin/leafbin"})
	_ = DBPut(cfg, InstalledMeta{Name: "libbase", Version: "1.0.0", Arch: "aarch64"}, nil)
	_ = DBPut(cfg, InstalledMeta{Name: "predep", Version: "1.0.0", Arch: "aarch64"}, nil)

	if err := cmdRemove(cfg, []string{"../escape"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if err := cmdRemove(cfg, []string{"--force", "../escape"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected traversal rejection even with --force")
	}
	if err := cmdRemove(cfg, []string{"bash"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected Essential guard to block bash removal")
	}
	if err := cmdRemove(cfg, []string{"libbase"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected Depends rdep guard to block libbase removal")
	}
	if err := cmdRemove(cfg, []string{"predep"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected Pre-Depends rdep guard to block predep removal")
	}
	if err := cmdRemove(cfg, []string{"leafpkg"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("expected leafpkg removal to succeed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "runtime", "bin", "leafbin")); !os.IsNotExist(err) {
		t.Fatal("expected orphaned runtime/bin/leafbin bridge to be deleted")
	}
	if err := cmdRemove(cfg, []string{"--force", "bash"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("expected --force bash removal to succeed: %v", err)
	}
}

func TestBridgeCreateInjectionGuardAndPrefixRewrite(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	_ = os.MkdirAll(filepath.Join(prefix, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(tmp, "runtime", "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(prefix, "bin", "new_bin"), []byte("#!/data/data/com.termux/files/usr/bin/sh\n"), 0o755)
	_ = os.WriteFile(filepath.Join(prefix, "bin", "elf_bin"), []byte("\x7fELF/data/data/com.termux/files/usr"), 0o755)

	BridgeCreate(prefix, []string{"bin/new_bin", "bin/evil$(touch pwned)", "bin/bad;cmd", "bin/.."}, &bytes.Buffer{})
	bridgeFile := filepath.Join(tmp, "runtime", "bin", "new_bin")
	if data, err := os.ReadFile(bridgeFile); err != nil || !strings.Contains(string(data), "exec '"+filepath.Join(prefix, "bin", "new_bin")+"' \"$@\"") || !strings.Contains(string(data), "unset GODEBUG") {
		t.Fatalf("unexpected bridge file: err=%v, data=%q", err, string(data))
	}
	if _, err := os.Stat(filepath.Join(tmp, "runtime", "bin", "bad;cmd")); !os.IsNotExist(err) {
		t.Fatal("unsafe bridge name was created")
	}

	_ = RewritePrefix(prefix, filepath.Join(prefix, "bin", "new_bin"), filepath.Join(prefix, "bin", "elf_bin"))
	gotText, _ := os.ReadFile(filepath.Join(prefix, "bin", "new_bin"))
	if !strings.Contains(string(gotText), filepath.ToSlash(prefix)+"/bin/sh") {
		t.Fatalf("prefix rewrite failed: %q", string(gotText))
	}
	gotElf, _ := os.ReadFile(filepath.Join(prefix, "bin", "elf_bin"))
	if !strings.Contains(string(gotElf), "/data/data/com.termux/files/usr") {
		t.Fatalf("ELF binary should not have been rewritten")
	}
}

func TestParseResolvConfNameservers(t *testing.T) {
	tmp := t.TempDir()
	resolvPath := filepath.Join(tmp, "resolv.conf")
	content := strings.Join([]string{
		"# generated",
		"options timeout:1 attempts:1",
		"nameserver 9.9.9.9",
		"nameserver not-an-ip",
		"nameserver 1.1.1.1",
		"nameserver 9.9.9.9",
		"nameserver 2606:4700:4700::1111",
	}, "\n") + "\n"
	if err := os.WriteFile(resolvPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got := parseResolvConfNameservers(filepath.Join(tmp, "missing.conf"), resolvPath)
	want := []string{"9.9.9.9", "1.1.1.1", "2606:4700:4700::1111"}
	if len(got) != len(want) {
		t.Fatalf("parseResolvConfNameservers() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("nameserver[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDebArBoundsAndTarDirFileCollision(t *testing.T) {
	tmp := t.TempDir()
	// Malformed .deb ar member claiming huge size beyond EOF must fail cleanly without overflow.
	badDeb := filepath.Join(tmp, "bad.deb")
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	ar.WriteString(fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", "data.tar.gz/", 0, 0, 0, 0o100644, 9999999999))
	if err := os.WriteFile(badDeb, ar.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ArMembers(badDeb); err == nil {
		t.Fatalf("expected truncated/out-of-bounds ar member to be rejected")
	}

	// Directory colliding with prior regular file must be rejected by ValidateTarStream.
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	hdrFile := &tar.Header{
		Name:     "./data/data/com.termux/files/usr/bin/foo",
		Mode:     0o755,
		Size:     2,
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdrFile); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte("hi"))
	hdrDir := &tar.Header{
		Name:     "./data/data/com.termux/files/usr/bin/foo/",
		Mode:     0o755,
		Typeflag: tar.TypeDir,
	}
	if err := tw.WriteHeader(hdrDir); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	if err := ValidateTarStream(tar.NewReader(&tarBuf), "/data/user/0/com.paragrav/files/usr"); err == nil {
		t.Fatalf("expected directory colliding with prior regular file to be rejected")
	}
}

func TestIndexCacheVersionedProvidesAndSecurityGuards(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "usr")
	cfg, err := LoadConfig(prefix)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	// Versioned Provides ("virt-sh (= 2.0)") must match in IndexProvider & LoadIndexCache.
	pkgText := `Package: dash-shell
Version: 2.0
Architecture: aarch64
Provides: virt-sh (= 2.0), posix-shell
Filename: pool/main/d/dash/dash_2.0_aarch64.deb
Size: 42
SHA256: 0000000000000000000000000000000000000000000000000000000000000009
`
	_ = os.WriteFile(filepath.Join(cfg.PkgIndex, "repo.1.Packages"), []byte(pkgText), 0o644)
	if err := IndexRebuildAll(cfg); err != nil {
		t.Fatalf("IndexRebuildAll: %v", err)
	}
	prov, err := IndexProvider(cfg, "virt-sh")
	if err != nil || prov == nil || prov.Name != "dash-shell" {
		t.Fatalf("IndexProvider(virt-sh) = %+v, err=%v", prov, err)
	}
	order, err := Resolve(cfg, false, []string{"virt-sh"}, &bytes.Buffer{})
	if err != nil || strings.Join(order, ",") != "dash-shell" {
		t.Fatalf("Resolve(virt-sh) = %v, err=%v", order, err)
	}

	// safeCacheArchivePath must reject traversal / backslash / NUL.
	for _, bad := range []string{"", "../evil.deb", `pool\evil.deb`, "pool/a\x00b.deb", "pool/.."} {
		if _, _, err := safeCacheArchivePath(cfg, bad); err == nil {
			t.Fatalf("expected safeCacheArchivePath(%q) to fail", bad)
		}
	}

	// DBPut / DBExists / DBReadMeta must reject traversal names.
	if err := DBPut(cfg, InstalledMeta{Name: "../escape", Version: "1.0"}, nil); err == nil {
		t.Fatal("expected DBPut to reject traversal package name")
	}
	if DBExists(cfg, "../escape") {
		t.Fatal("expected DBExists to reject traversal package name")
	}

	// DBSyncDpkg handles tab-separated Status and skips invalid package names.
	_ = os.MkdirAll(filepath.Join(prefix, "var", "lib", "dpkg"), 0o755)
	status := "Package: ../bad\nStatus: install ok installed\nVersion: 1.0\n\nPackage: goodpkg\nStatus:\tinstall ok\tinstalled\nVersion: 1.2.3\n"
	_ = os.WriteFile(filepath.Join(prefix, "var", "lib", "dpkg", "status"), []byte(status), 0o644)
	if err := DBSyncDpkg(cfg); err != nil {
		t.Fatalf("DBSyncDpkg: %v", err)
	}
	if !DBExists(cfg, "goodpkg") || DBGet(cfg, "goodpkg", "version") != "1.2.3" {
		t.Fatal("expected goodpkg synced from tab-separated dpkg status")
	}
}

func createDirLinkForTest(target, link string) error {
	if err := os.Symlink(target, link); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		return err
	}
	return exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
}

func TestDebExtractDataSymlinkContainmentFailClosed(t *testing.T) {
	tmp := t.TempDir()

	// 1. Legitimate hardlink + directory extraction always runs on every OS.
	cleanDest := filepath.Join(tmp, "clean_prefix")
	debValidHL := filepath.Join(tmp, "valid_hl.deb")
	makeSyntheticDeb(t, debValidHL, []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/bin/", typeflag: tar.TypeDir},
		{name: "./data/data/com.termux/files/usr/bin/orig", data: []byte("hello-hl")},
		{name: "./data/data/com.termux/files/usr/bin/hard", typeflag: tar.TypeLink, linkname: "./data/data/com.termux/files/usr/bin/orig"},
	})
	extracted, err := DebExtractData(debValidHL, cleanDest, cleanDest, 6)
	if err != nil {
		t.Fatalf("valid hardlink deb failed to extract: %v", err)
	}
	if len(extracted) < 2 {
		t.Fatalf("unexpected extracted list: %v", extracted)
	}
	if got, err := os.ReadFile(filepath.Join(cleanDest, "bin", "hard")); err != nil || string(got) != "hello-hl" {
		t.Fatalf("hardlink content mismatch: %q (%v)", string(got), err)
	}

	destDir := filepath.Join(tmp, "prefix")
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	escapeLink := filepath.Join(destDir, "escape")
	if err := createDirLinkForTest(outsideDir, escapeLink); err != nil {
		t.Skipf("directory symlink/junction unavailable on host: %v", err)
	}

	// 2. Pre-existing escaping symlink/junction ancestor must be rejected BEFORE Mkdir creates outsideDir/sub.
	debSub := filepath.Join(tmp, "sub_escape.deb")
	makeSyntheticDeb(t, debSub, []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/escape/sub/pwn.txt", data: []byte("owned")},
	})
	if _, err := DebExtractData(debSub, destDir, destDir, 6); err == nil {
		t.Fatal("expected DebExtractData to reject extraction through escaping symlink ancestor")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "sub")); !os.IsNotExist(err) {
		t.Fatal("Mkdir escaped outside destDir through symlink before rejecting")
	}

	// 3. tar.TypeDir targeting an escaping symlink/junction directly must fail closed.
	debDir := filepath.Join(tmp, "dir_escape.deb")
	makeSyntheticDeb(t, debDir, []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/escape/", typeflag: tar.TypeDir},
	})
	if _, err := DebExtractData(debDir, destDir, destDir, 6); err == nil {
		t.Fatal("expected DebExtractData to reject TypeDir onto escaping symlink")
	}

	// 4. Dangling symlink/junction ancestor must fail closed (EvalSymlinks error must not fail open).
	goneDir := filepath.Join(tmp, "gone_target")
	if err := os.MkdirAll(goneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	brokenLink := filepath.Join(destDir, "broken")
	if err := createDirLinkForTest(goneDir, brokenLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(goneDir); err != nil {
		t.Fatal(err)
	}
	debBroken := filepath.Join(tmp, "broken_sym.deb")
	makeSyntheticDeb(t, debBroken, []synthTarEntry{
		{name: "./data/data/com.termux/files/usr/broken/sub/file.txt", data: []byte("x")},
	})
	if _, err := DebExtractData(debBroken, destDir, destDir, 6); err == nil {
		t.Fatal("expected DebExtractData to fail closed on dangling symlink ancestor")
	}
}
