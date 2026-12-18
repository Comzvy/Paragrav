package builder

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func createTestZip(t *testing.T, zipPath string, entries []struct {
	name   string
	data   []byte
	method uint16
}) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip %s: %v", zipPath, err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:   e.name,
			Method: e.method,
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create entry %s: %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("write entry %s: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
}

func readZipAll(t *testing.T, zipPath string) map[string][]byte {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip %s: %v", zipPath, err)
	}
	defer zr.Close()
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read entry %s (CRC check): %v", f.Name, err)
		}
		out[f.Name] = raw
	}
	return out
}

func TestAlignNative4Byte(t *testing.T) {
	tmp := t.TempDir()
	rawZip := filepath.Join(tmp, "raw.zip")
	alignedZip := filepath.Join(tmp, "aligned.zip")

	createTestZip(t, rawZip, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"test1.txt", []byte("123"), zip.Store},
		{"test2.bin", []byte("1234567"), zip.Store},
		{"compressed.dat", []byte("Hello world compressed content"), zip.Deflate},
	})

	if err := AlignNative(rawZip, alignedZip, 4); err != nil {
		t.Fatalf("AlignNative failed: %v", err)
	}

	got := readZipAll(t, alignedZip)
	if string(got["test1.txt"]) != "123" || string(got["test2.bin"]) != "1234567" || string(got["compressed.dat"]) != "Hello world compressed content" {
		t.Fatalf("aligned payloads corrupted: %+v", got)
	}

	ok, problems := VerifyAlignment(alignedZip, 4)
	if !ok {
		t.Fatalf("VerifyAlignment failed: %v", problems)
	}
}

func TestAlignNativeDataDescriptor(t *testing.T) {
	tmp := t.TempDir()
	rawZip := filepath.Join(tmp, "dd_raw.zip")
	alignedZip := filepath.Join(tmp, "dd_aligned.zip")

	storedPayload := []byte("stored-dd-payload-123")
	deflatedRaw := bytes.Repeat([]byte("deflated data descriptor payload "), 10)
	var defBuf bytes.Buffer
	fw, err := flate.NewWriter(&defBuf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	if _, err := fw.Write(deflatedRaw); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}
	deflatedPayload := defBuf.Bytes()

	type ddEntry struct {
		name      []byte
		method    uint16
		rawBytes  []byte
		compBytes []byte
	}
	entries := []ddEntry{
		{[]byte("stored.bin"), zip.Store, storedPayload, storedPayload},
		{[]byte("deflated.txt"), zip.Deflate, deflatedRaw, deflatedPayload},
	}

	var buf bytes.Buffer
	type cdRec struct {
		name   []byte
		method uint16
		crc    uint32
		csize  uint32
		usize  uint32
		offset uint32
	}
	var cds []cdRec

	for _, e := range entries {
		off := uint32(buf.Len())
		sum := crc32.ChecksumIEEE(e.rawBytes)
		var lfh [30]byte
		binary.LittleEndian.PutUint32(lfh[0:4], zipSigLFH)
		binary.LittleEndian.PutUint16(lfh[4:6], 20)
		binary.LittleEndian.PutUint16(lfh[6:8], zipFlagDataDescriptor)
		binary.LittleEndian.PutUint16(lfh[8:10], e.method)
		binary.LittleEndian.PutUint16(lfh[26:28], uint16(len(e.name)))
		buf.Write(lfh[:])
		buf.Write(e.name)
		buf.Write(e.compBytes)
		// Trailing Data Descriptor (PK\x07\x08 + crc + csize + usize)
		var dd [16]byte
		binary.LittleEndian.PutUint32(dd[0:4], 0x08074b50)
		binary.LittleEndian.PutUint32(dd[4:8], sum)
		binary.LittleEndian.PutUint32(dd[8:12], uint32(len(e.compBytes)))
		binary.LittleEndian.PutUint32(dd[12:16], uint32(len(e.rawBytes)))
		buf.Write(dd[:])
		cds = append(cds, cdRec{e.name, e.method, sum, uint32(len(e.compBytes)), uint32(len(e.rawBytes)), off})
	}

	cdStart := uint32(buf.Len())
	for _, c := range cds {
		var cdh [46]byte
		binary.LittleEndian.PutUint32(cdh[0:4], zipSigCDH)
		binary.LittleEndian.PutUint16(cdh[4:6], 20)
		binary.LittleEndian.PutUint16(cdh[6:8], 20)
		binary.LittleEndian.PutUint16(cdh[8:10], zipFlagDataDescriptor)
		binary.LittleEndian.PutUint16(cdh[10:12], c.method)
		binary.LittleEndian.PutUint32(cdh[16:20], c.crc)
		binary.LittleEndian.PutUint32(cdh[20:24], c.csize)
		binary.LittleEndian.PutUint32(cdh[24:28], c.usize)
		binary.LittleEndian.PutUint16(cdh[28:30], uint16(len(c.name)))
		binary.LittleEndian.PutUint32(cdh[42:46], c.offset)
		buf.Write(cdh[:])
		buf.Write(c.name)
	}
	cdSize := uint32(buf.Len()) - cdStart
	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], zipSigEOCD)
	binary.LittleEndian.PutUint16(eocd[8:10], uint16(len(cds)))
	binary.LittleEndian.PutUint16(eocd[10:12], uint16(len(cds)))
	binary.LittleEndian.PutUint32(eocd[12:16], cdSize)
	binary.LittleEndian.PutUint32(eocd[16:20], cdStart)
	buf.Write(eocd[:])

	if err := os.WriteFile(rawZip, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write raw dd zip: %v", err)
	}

	if err := AlignNative(rawZip, alignedZip, 4); err != nil {
		t.Fatalf("AlignNative on data-descriptor zip failed: %v", err)
	}

	got := readZipAll(t, alignedZip)
	if !bytes.Equal(got["stored.bin"], storedPayload) {
		t.Fatalf("stored.bin payload mismatch")
	}
	if !bytes.Equal(got["deflated.txt"], deflatedRaw) {
		t.Fatalf("deflated.txt payload mismatch")
	}

	// Verify bit-3 cleared in both CD and LFH and sizes populated in LFH.
	f, err := os.Open(alignedZip)
	if err != nil {
		t.Fatalf("open aligned zip: %v", err)
	}
	defer f.Close()
	cdEntries, err := readZipCentralDirectory(f)
	if err != nil {
		t.Fatalf("read CD: %v", err)
	}
	for _, ce := range cdEntries {
		if ce.flags&zipFlagDataDescriptor != 0 {
			t.Fatalf("bit-3 still set in CD for %s", string(ce.name))
		}
		var hdr [30]byte
		if _, err := f.ReadAt(hdr[:], int64(ce.headerOffset)); err != nil {
			t.Fatalf("read LFH: %v", err)
		}
		lfhFlags := binary.LittleEndian.Uint16(hdr[6:8])
		lfhCRC := binary.LittleEndian.Uint32(hdr[14:18])
		lfhCSize := binary.LittleEndian.Uint32(hdr[18:22])
		lfhUSize := binary.LittleEndian.Uint32(hdr[22:26])
		if lfhFlags&zipFlagDataDescriptor != 0 {
			t.Fatalf("bit-3 still set in LFH for %s", string(ce.name))
		}
		if lfhCRC != ce.crc32 || lfhCSize != ce.compSize || lfhUSize != ce.uncompSize {
			t.Fatalf("LFH metadata mismatch for %s", string(ce.name))
		}
	}
}

func TestAlignNativeSO16KPages(t *testing.T) {
	if SoAlignment != 16384 {
		t.Fatalf("SoAlignment must be 16384, got %d", SoAlignment)
	}
	tmp := t.TempDir()
	rawZip := filepath.Join(tmp, "raw16k.apk")
	alignedZip := filepath.Join(tmp, "aligned16k.apk")

	createTestZip(t, rawZip, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"lib/arm64-v8a/libagy_native.so", append([]byte("\x7fELF"), bytes.Repeat([]byte("A"), 100001)...), zip.Store},
		{"lib/arm64-v8a/libother.so", append([]byte("\x7fELF"), bytes.Repeat([]byte("B"), 3333)...), zip.Store},
		{"assets/plain.txt", bytes.Repeat([]byte("hello"), 7), zip.Store},
	})

	if err := AlignNative(rawZip, alignedZip, 4); err != nil {
		t.Fatalf("AlignNative 16k failed: %v", err)
	}
	ok, problems := VerifyAlignment(alignedZip, 4)
	if !ok {
		t.Fatalf("VerifyAlignment failed: %v", problems)
	}
	_ = readZipAll(t, alignedZip)
}

func TestVerifyAlignmentFailsClosedOnMisalignedAndCorrupt(t *testing.T) {
	tmp := t.TempDir()
	misaligned := filepath.Join(tmp, "misaligned.apk")
	createTestZip(t, misaligned, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"lib/arm64-v8a/libagy_native.so", append([]byte("\x7fELF"), bytes.Repeat([]byte("A"), 5000)...), zip.Store},
	})

	ok, problems := VerifyAlignment(misaligned, 4)
	if ok {
		t.Fatalf("expected misaligned .so to fail VerifyAlignment")
	}
	found16k := false
	for _, p := range problems {
		if strings.Contains(p, "not aligned to 16384") {
			found16k = true
		}
	}
	if !found16k {
		t.Fatalf("expected 16384 violation message, got: %v", problems)
	}

	bogus := filepath.Join(tmp, "not-a-zip.apk")
	if err := os.WriteFile(bogus, []byte("this is not a zip file"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, problems = VerifyAlignment(bogus, 4)
	if ok || len(problems) == 0 {
		t.Fatalf("expected corrupt archive to fail closed")
	}
}

func TestGenConfigStandardDevAndFailClosedManifest(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	manifestDir := filepath.Join(tmp, "app", "src", "main")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		t.Fatal(err)
	}

	appEnv := `
PKG=com.paragrav
PKG_DEV=com.paragrav.dev
APP_NAME=Paragrav
APP_NAME_DEV="Paragrav Dev"
PORT=45257
PORT_DEV=45258
GATEWAY_PORT=45260
GATEWAY_PORT_DEV=45261
OAUTH_SCHEME=antigravity
APP_VERSION_NAME=2.41.1
APP_VERSION_CODE=50
CORE_VERSION=2.41.1
MIN_API=24
TARGET_SDK=28
`
	if err := os.WriteFile(filepath.Join(cfgDir, "app.env"), []byte(appEnv), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestTemplate := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="com.paragrav"
    android:versionCode="17"
    android:versionName="2.4.1">
    <permission android:name="com.paragrav.permission.INTERNAL_BROADCAST" />
    <application android:label="@string/app_name">
        <provider android:authorities="${applicationId}.fileprovider" />
    </application>
</manifest>
`
	srcManifest := filepath.Join(manifestDir, "AndroidManifest.xml")
	if err := os.WriteFile(srcManifest, []byte(manifestTemplate), 0o644); err != nil {
		t.Fatal(err)
	}

	// Standard release config
	buildRel := filepath.Join(tmp, "build_rel")
	res, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    buildRel,
		DevMode:     false,
		IgnoreEnv:   true,
	})
	if err != nil {
		t.Fatalf("GenConfig release failed: %v", err)
	}
	bcBytes, err := os.ReadFile(res.BuildConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	bcStr := string(bcBytes)
	for _, want := range []string{
		`APPLICATION_ID = "com.paragrav";`,
		`PORT = 45257;`,
		`GATEWAY_PORT = 45260;`,
		`APP_VERSION_NAME = "2.41.1";`,
		`APP_VERSION_CODE = 50;`,
		`DEBUG = false;`,
	} {
		if !strings.Contains(bcStr, want) {
			t.Errorf("BuildConfig.java missing %q", want)
		}
	}
	mBytes, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	mStr := string(mBytes)
	if !strings.Contains(mStr, `android:versionCode="50"`) || !strings.Contains(mStr, `android:versionName="2.41.1"`) {
		t.Fatalf("manifest versions not rewritten: %s", mStr)
	}
	if strings.Contains(mStr, `android:versionCode="17"`) || strings.Contains(mStr, `android:versionName="2.4.1"`) {
		t.Fatalf("placeholder versions survived into generated manifest")
	}
	if !strings.Contains(mStr, `android:authorities="com.paragrav.fileprovider"`) {
		t.Fatalf("${applicationId} was not substituted")
	}

	// Dev mode config
	buildDev := filepath.Join(tmp, "build_dev")
	resDev, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    buildDev,
		DevMode:     true,
		IgnoreEnv:   true,
	})
	if err != nil {
		t.Fatalf("GenConfig dev failed: %v", err)
	}
	devBCBytes, err := os.ReadFile(resDev.BuildConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	devBCStr := string(devBCBytes)
	for _, want := range []string{
		`APPLICATION_ID = "com.paragrav.dev";`,
		`PORT = 45258;`,
		`GATEWAY_PORT = 45261;`,
		`DEBUG = true;`,
	} {
		if !strings.Contains(devBCStr, want) {
			t.Errorf("dev BuildConfig.java missing %q", want)
		}
	}
	devManifest, err := os.ReadFile(resDev.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	devMStr := string(devManifest)
	for _, want := range []string{
		`package="com.paragrav.dev"`,
		`com.paragrav.dev.permission.INTERNAL_BROADCAST`,
		`android:debuggable="true"`,
		`android:authorities="com.paragrav.dev.fileprovider"`,
	} {
		if !strings.Contains(devMStr, want) {
			t.Errorf("dev manifest missing %q", want)
		}
	}

	// AGP 8+ package-less manifest template must inject package="<appID>" for standalone aapt/aapt2
	agpManifest := strings.ReplaceAll(manifestTemplate, "    package=\"com.paragrav\"\n", "")
	agpManifestPath := filepath.Join(tmp, "agp_manifest.xml")
	if err := os.WriteFile(agpManifestPath, []byte(agpManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	resAgpStd, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    filepath.Join(tmp, "build_agp_std"),
		SrcManifest: agpManifestPath,
		DevMode:     false,
		IgnoreEnv:   true,
	})
	if err != nil {
		t.Fatalf("GenConfig AGP standard failed: %v", err)
	}
	if b, err := os.ReadFile(resAgpStd.ManifestPath); err != nil || !strings.Contains(string(b), `package="com.paragrav"`) {
		t.Fatalf("expected package=\"com.paragrav\" injected into AGP standard manifest: %s (%v)", string(b), err)
	}
	resAgpDev, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    filepath.Join(tmp, "build_agp_dev"),
		SrcManifest: agpManifestPath,
		DevMode:     true,
		IgnoreEnv:   true,
	})
	if err != nil {
		t.Fatalf("GenConfig AGP dev failed: %v", err)
	}
	if b, err := os.ReadFile(resAgpDev.ManifestPath); err != nil || !strings.Contains(string(b), `package="com.paragrav.dev"`) {
		t.Fatalf("expected package=\"com.paragrav.dev\" injected into AGP dev manifest: %s (%v)", string(b), err)
	}

	// Fail closed when version attributes are stripped
	stripped := strings.ReplaceAll(manifestTemplate, `android:versionCode="17"`, "")
	stripped = strings.ReplaceAll(stripped, `android:versionName="2.4.1"`, "")
	badManifest := filepath.Join(tmp, "bad_manifest.xml")
	if err := os.WriteFile(badManifest, []byte(stripped), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    filepath.Join(tmp, "build_bad"),
		SrcManifest: badManifest,
		IgnoreEnv:   true,
	})
	if err == nil || !strings.Contains(err.Error(), "expected exactly one android:versionName") {
		t.Fatalf("expected fail-closed version error, got: %v", err)
	}
}

func TestVerifyWebGeneratedParityGate(t *testing.T) {
	tmp := t.TempDir()
	webSrc := filepath.Join(tmp, "web_src")
	webDst := filepath.Join(tmp, "web_dst")
	if err := os.MkdirAll(filepath.Join(webSrc, "generated", "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(webDst, "generated", "patches"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, root := range []string{webSrc, webDst} {
		_ = os.WriteFile(filepath.Join(root, "generated", "main.js"), []byte("main bundle v2"), 0o644)
		_ = os.WriteFile(filepath.Join(root, "generated", "patches", "catalogue.js"), []byte("catalogue v2"), 0o644)
	}

	n, err := VerifyWebGeneratedParity(webSrc, webDst)
	if err != nil || n != 2 {
		t.Fatalf("expected 2 verified bundles, got n=%d err=%v", n, err)
	}

	// SHA-256 mismatch
	_ = os.WriteFile(filepath.Join(webDst, "generated", "patches", "catalogue.js"), []byte("catalogue v1"), 0o644)
	if _, err := VerifyWebGeneratedParity(webSrc, webDst); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got: %v", err)
	}

	// Missing file in staging
	_ = os.Remove(filepath.Join(webDst, "generated", "patches", "catalogue.js"))
	if _, err := VerifyWebGeneratedParity(webSrc, webDst); err == nil || !strings.Contains(err.Error(), "missing from staging") {
		t.Fatalf("expected missing from staging error, got: %v", err)
	}

	// Stale extra file in staging
	_ = os.WriteFile(filepath.Join(webDst, "generated", "patches", "catalogue.js"), []byte("catalogue v2"), 0o644)
	_ = os.WriteFile(filepath.Join(webDst, "generated", "orphan.js"), []byte("no longer built"), 0o644)
	if _, err := VerifyWebGeneratedParity(webSrc, webDst); err == nil || !strings.Contains(err.Error(), "stale in staging") {
		t.Fatalf("expected stale in staging error, got: %v", err)
	}
}

func TestStageAppAssets(t *testing.T) {
	tmp := t.TempDir()

	// Missing source directory returns 0 without error
	n, err := StageAppAssets(filepath.Join(tmp, "missing_dst"), filepath.Join(tmp, "does_not_exist"))
	if err != nil || n != 0 {
		t.Fatalf("expected 0, nil for missing src; got %d, %v", n, err)
	}

	src := filepath.Join(tmp, "app_assets")
	dst := filepath.Join(tmp, "staging_assets")
	_ = os.MkdirAll(filepath.Join(src, "remote", "__pycache__"), 0o755)
	_ = os.MkdirAll(filepath.Join(src, "__pycache__"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "remote", "byok-proxy.mjs"), []byte("export const ok = true;\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "remote", "junk.pyc"), []byte{0, 'p', 'y', 'c'}, 0o644)
	_ = os.WriteFile(filepath.Join(src, "remote", "junk.pyo"), []byte{0, 'p', 'y', 'o'}, 0o644)
	_ = os.WriteFile(filepath.Join(src, "remote", ".DS_Store"), []byte("ds"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "remote", "__pycache__", "nested.pyc"), []byte{0}, 0o644)
	_ = os.WriteFile(filepath.Join(src, "__pycache__", "top.pyc"), []byte{0}, 0o644)
	_ = os.WriteFile(filepath.Join(src, ".DS_Store"), []byte("ds"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "top.txt"), []byte("hello\n"), 0o644)

	// Pre-seed stale file in dst/remote
	_ = os.MkdirAll(filepath.Join(dst, "remote"), 0o755)
	_ = os.WriteFile(filepath.Join(dst, "remote", "stale.txt"), []byte("stale\n"), 0o644)

	count, err := StageAppAssets(dst, src)
	if err != nil || count != 2 {
		t.Fatalf("expected 2 staged files, got %d (err=%v)", count, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "remote", "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale.txt was not cleaned")
	}
	if _, err := os.Stat(filepath.Join(dst, "remote", "__pycache__")); !os.IsNotExist(err) {
		t.Fatalf("__pycache__ should not be staged")
	}

	// Reserved top-level names must fail without touching existing staged trees
	for _, reserved := range []string{"runtime", "web", "env"} {
		rSrc := filepath.Join(tmp, "bad_src_"+reserved)
		rDst := filepath.Join(tmp, "bad_dst_"+reserved)
		_ = os.MkdirAll(filepath.Join(rSrc, reserved), 0o755)
		_ = os.MkdirAll(filepath.Join(rDst, reserved), 0o755)
		sentinel := filepath.Join(rDst, reserved, "keep.txt")
		_ = os.WriteFile(sentinel, []byte("precious\n"), 0o644)

		if _, err := StageAppAssets(rDst, rSrc); err == nil || !strings.Contains(err.Error(), "Reserved asset name") {
			t.Fatalf("expected reserved asset error for %q, got: %v", reserved, err)
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("reserved dir %q sentinel was modified", reserved)
		}
	}
}

func writeMinimalELF64(t *testing.T, path string, pAlign uint64) {
	t.Helper()
	var buf [64 + 56]byte
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2 // ELFCLASS64
	buf[5] = 1 // ELFDATA2LSB
	buf[6] = 1 // EV_CURRENT
	binary.LittleEndian.PutUint16(buf[18:20], elfMachineAArch64)
	binary.LittleEndian.PutUint64(buf[32:40], 64) // e_phoff
	binary.LittleEndian.PutUint16(buf[54:56], 56) // e_phentsize
	binary.LittleEndian.PutUint16(buf[56:58], 1)  // e_phnum

	binary.LittleEndian.PutUint32(buf[64:68], elfPTLoad)
	binary.LittleEndian.PutUint64(buf[64+48:64+56], pAlign)
	if err := os.WriteFile(path, buf[:], 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStagedELFAlignmentGate(t *testing.T) {
	tmp := t.TempDir()
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(filepath.Join(runtimeDir, "lib"), 0o755)
	_ = os.WriteFile(filepath.Join(runtimeDir, "lib", "notes.txt"), []byte("not an elf\n"), 0o644)

	// Empty runtime (0 ELFs) must fail closed
	if _, err := VerifyStagedELFAlignment(runtimeDir, GlibcELFAlignment); err == nil {
		t.Fatalf("expected error on runtime with 0 ELFs")
	}

	elfPath := filepath.Join(runtimeDir, "lib", "libc.so.6")
	writeMinimalELF64(t, elfPath, 0x10000)
	if n, err := VerifyStagedELFAlignment(runtimeDir, GlibcELFAlignment); err != nil || n != 1 {
		t.Fatalf("expected 1 valid ELF, got n=%d err=%v", n, err)
	}

	// 4 KiB alignment must be rejected
	writeMinimalELF64(t, elfPath, 0x1000)
	if _, err := VerifyStagedELFAlignment(runtimeDir, GlibcELFAlignment); err == nil || !strings.Contains(err.Error(), "16 KiB") {
		t.Fatalf("expected 16 KiB error for 0x1000 alignment, got: %v", err)
	}

	// Truncated ELF must fail closed
	_ = os.WriteFile(elfPath, append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 8)...), 0o644)
	if _, err := VerifyStagedELFAlignment(runtimeDir, GlibcELFAlignment); err == nil {
		t.Fatalf("expected truncated ELF to fail closed")
	}
}

func TestDecodeAArch64LSEAndVerifyELFArtifact(t *testing.T) {
	// Positive LSE encodings:
	cases := []struct {
		name string
		insn uint32
		want string
	}{
		{"ldaddal_64", 0xf8e10040, "ldaddal"}, // sz=3, 0x38, A=1, R=1, op=0, Rt=0
		{"staddl_32", 0xb861005f, "staddl"},   // sz=2, 0x38, A=0, R=1, op=0, Rt=31
		{"swpa_64", 0xf8a18040, "swpa"},       // sz=3, 0x38, A=1, R=0, op=8
		{"casal_64", 0xc8e1fc40, "casal"},     // sz=3, 0x08, bit23=1, L=1, bit21=1, o0=1, 14..10=11111
		{"caspal_64", 0x4862fc40, "caspal"},   // bit31=0, sz=1, 0x08, bit23=0, L=1, bit21=1, o0=1, 14..10=11111
		{"ldsetab_8", 0x38a13040, "ldsetab"},  // sz=0, 0x38, A=1, R=0, op=3
	}
	for _, tc := range cases {
		mnem, ok := DecodeAArch64LSE(tc.insn)
		if !ok || mnem != tc.want {
			t.Errorf("%s (0x%08x): got (%q, %v), want (%q, true)", tc.name, tc.insn, mnem, ok, tc.want)
		}
	}

	// Negative non-LSE encodings (must NOT false-flag!):
	nonLSE := []struct {
		name string
		insn uint32
	}{
		{"nop", 0xd503201f},
		{"ret", 0xd65f03c0},
		{"ldxp_xzr", 0xc87ffc40},   // bit 31 = 1 (ARMv8.0 LDXP with Rt2=31)
		{"ldaprb_83", 0x38bfc108},  // ARMv8.3 LDAPR (opBits=12)
		{"ldr_reg", 0xf8616840},    // bits 11..10 = 10
		{"ldaxr_64", 0xc85ffc40},   // bit 23 = 0, bit 21 = 0
	}
	for _, tc := range nonLSE {
		if mnem, ok := DecodeAArch64LSE(tc.insn); ok {
			t.Errorf("%s (0x%08x) falsely flagged as LSE %q", tc.name, tc.insn, mnem)
		}
	}

	// Build a synthetic sectionless AArch64 ELF64 with PT_LOAD (0x4000, PF_X),
	// PT_GNU_STACK (non-exec), PT_GNU_RELRO, PT_DYNAMIC (DT_NEEDED=libc.so, BIND_NOW),
	// and 2 clean instructions (NOP, RET).
	tmp := t.TempDir()
	buildSyntheticRustELF := func(path string, codeInsn uint32, addRunpath bool, bindNow bool) {
		var buf bytes.Buffer
		phoff := uint64(64)
		phnum := uint16(4)
		codeOff := uint64(64 + 4*56) // 288 (4-byte aligned)
		strtab := []byte("\x00libc.so\x00/bad/rpath\x00")
		strtabOff := codeOff + 8
		dynOff := (strtabOff + uint64(len(strtab)) + 7) &^ 7

		var dyn bytes.Buffer
		writeDyn := func(tag int64, val uint64) {
			var e [16]byte
			binary.LittleEndian.PutUint64(e[0:8], uint64(tag))
			binary.LittleEndian.PutUint64(e[8:16], val)
			dyn.Write(e[:])
		}
		writeDyn(elfDTStrtab, strtabOff)
		writeDyn(elfDTStrsz, uint64(len(strtab)))
		writeDyn(elfDTNeeded, 1) // "libc.so"
		if addRunpath {
			writeDyn(elfDTRunpath, 9) // "/bad/rpath"
		}
		if bindNow {
			writeDyn(elfDTFlags, elfDFBindNow)
		}
		writeDyn(elfDTNull, 0)

		totalSize := dynOff + uint64(dyn.Len())

		var ehdr [64]byte
		copy(ehdr[0:4], []byte{0x7f, 'E', 'L', 'F'})
		ehdr[4] = 2
		ehdr[5] = 1
		ehdr[6] = 1
		binary.LittleEndian.PutUint16(ehdr[18:20], elfMachineAArch64)
		binary.LittleEndian.PutUint64(ehdr[32:40], phoff)
		binary.LittleEndian.PutUint16(ehdr[54:56], 56)
		binary.LittleEndian.PutUint16(ehdr[56:58], phnum)
		buf.Write(ehdr[:])

		writePhdr := func(pType, pFlags uint32, pOff, pVaddr, pFilesz, pAlign uint64) {
			var p [56]byte
			binary.LittleEndian.PutUint32(p[0:4], pType)
			binary.LittleEndian.PutUint32(p[4:8], pFlags)
			binary.LittleEndian.PutUint64(p[8:16], pOff)
			binary.LittleEndian.PutUint64(p[16:24], pVaddr)
			binary.LittleEndian.PutUint64(p[32:40], pFilesz)
			binary.LittleEndian.PutUint64(p[40:48], pFilesz)
			binary.LittleEndian.PutUint64(p[48:56], pAlign)
			buf.Write(p[:])
		}
		writePhdr(elfPTLoad, 5, 0, 0, totalSize, RustELFAlignment) // PF_R|PF_X
		writePhdr(elfPTDynamic, 6, dynOff, dynOff, uint64(dyn.Len()), 8)
		writePhdr(elfPTGnuStack, 6, 0, 0, 0, 16) // RW (non-exec)
		writePhdr(elfPTGnuRelro, 4, 0, 0, 0, 1)

		var insns [8]byte
		binary.LittleEndian.PutUint32(insns[0:4], codeInsn)
		binary.LittleEndian.PutUint32(insns[4:8], 0xd65f03c0) // RET
		buf.Write(insns[:])
		buf.Write(strtab)
		for uint64(buf.Len()) < dynOff {
			buf.WriteByte(0)
		}
		buf.Write(dyn.Bytes())

		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cleanPath := filepath.Join(tmp, "clean_rust")
	buildSyntheticRustELF(cleanPath, 0xd503201f, false, true)
	if v := VerifyELFArtifact(cleanPath, ELFClassRust, ""); len(v) != 0 {
		t.Fatalf("expected clean synthetic Rust ELF to pass, got violations: %v", v)
	}

	dirtyPath := filepath.Join(tmp, "dirty_rust")
	buildSyntheticRustELF(dirtyPath, 0xf8e10040, true, false) // LDADDAL + RUNPATH + missing BIND_NOW
	v := VerifyELFArtifact(dirtyPath, ELFClassRust, "")
	if len(v) < 3 {
		t.Fatalf("expected >= 3 violations (RUNPATH, LSE, BIND_NOW), got: %v", v)
	}

	// Static Go GOARM64=v8.0 binary (no PT_DYNAMIC, runtime-guarded LSE fast path) must pass ELFClassGo
	goPath := filepath.Join(tmp, "clean_go")
	var gbuf bytes.Buffer
	var gehdr [64]byte
	copy(gehdr[0:4], []byte{0x7f, 'E', 'L', 'F'})
	gehdr[4] = 2
	gehdr[5] = 1
	gehdr[6] = 1
	binary.LittleEndian.PutUint16(gehdr[18:20], elfMachineAArch64)
	binary.LittleEndian.PutUint64(gehdr[32:40], 64)
	binary.LittleEndian.PutUint16(gehdr[54:56], 56)
	binary.LittleEndian.PutUint16(gehdr[56:58], 1)
	gbuf.Write(gehdr[:])
	var gphdr [56]byte
	binary.LittleEndian.PutUint32(gphdr[0:4], elfPTLoad)
	binary.LittleEndian.PutUint32(gphdr[4:8], 5) // PF_R|PF_X
	binary.LittleEndian.PutUint64(gphdr[32:40], 64+56+8)
	binary.LittleEndian.PutUint64(gphdr[40:48], 64+56+8)
	binary.LittleEndian.PutUint64(gphdr[48:56], GoELFAlignment)
	gbuf.Write(gphdr[:])
	var ginsns [8]byte
	binary.LittleEndian.PutUint32(ginsns[0:4], 0xf8e10040) // runtime-guarded LDADDAL
	binary.LittleEndian.PutUint32(ginsns[4:8], 0xd65f03c0) // RET
	gbuf.Write(ginsns[:])
	if err := os.WriteFile(goPath, gbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if gv := VerifyELFArtifact(goPath, ELFClassGo, ""); len(gv) != 0 {
		t.Fatalf("expected GOARM64=v8.0 static ELFClassGo binary with runtime-guarded LSE to pass, got: %v", gv)
	}
}

func TestInjectAPKEntriesAndReleaseSignPolicy(t *testing.T) {
	tmp := t.TempDir()
	baseAPK := filepath.Join(tmp, "unaligned.apk")
	createTestZip(t, baseAPK, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"AndroidManifest.xml", []byte("manifest-bin"), zip.Deflate},
	})

	dexPath := filepath.Join(tmp, "classes.dex")
	_ = os.WriteFile(dexPath, []byte("dex\n035\x00"), 0o644)

	stageAssets := filepath.Join(tmp, "staging", "assets")
	_ = os.MkdirAll(filepath.Join(stageAssets, "web"), 0o755)
	_ = os.WriteFile(filepath.Join(stageAssets, "web", "app.js"), []byte("console.log(1);"), 0o644)
	_ = os.WriteFile(filepath.Join(stageAssets, "web", "icon.png"), []byte("PNGDATA"), 0o644)

	jniDir := filepath.Join(tmp, "jniLibs")
	_ = os.MkdirAll(filepath.Join(jniDir, "arm64-v8a"), 0o755)
	_ = os.WriteFile(filepath.Join(jniDir, "arm64-v8a", "libagy_native.so"), append([]byte("\x7fELF"), make([]byte, 128)...), 0o644)

	if err := InjectAPKEntries(baseAPK, dexPath, stageAssets, jniDir); err != nil {
		t.Fatalf("InjectAPKEntries failed: %v", err)
	}

	zr, err := zip.OpenReader(baseAPK)
	if err != nil {
		t.Fatal(err)
	}
	methods := make(map[string]uint16)
	for _, f := range zr.File {
		methods[f.Name] = f.Method
	}
	zr.Close()

	if methods["classes.dex"] != zip.Deflate {
		t.Errorf("classes.dex method=%d, want Deflate", methods["classes.dex"])
	}
	if methods["assets/web/icon.png"] != zip.Store {
		t.Errorf("icon.png method=%d, want Store", methods["assets/web/icon.png"])
	}
	if methods["lib/arm64-v8a/libagy_native.so"] != zip.Store {
		t.Errorf("libagy_native.so method=%d, want Store", methods["lib/arm64-v8a/libagy_native.so"])
	}

	// Align injected APK and verify 16 KiB .so alignment
	alignedAPK := filepath.Join(tmp, "aligned.apk")
	if err := AlignNative(baseAPK, alignedAPK, 4); err != nil {
		t.Fatalf("AlignNative after InjectAPKEntries failed: %v", err)
	}

	// Test fail-closed release signing policy
	debugKS := filepath.Join(tmp, "debug.keystore")
	_ = os.WriteFile(debugKS, []byte("ks"), 0o644)
	if err := ValidateReleaseSignPolicy("release", debugKS, "prod", "secret", "secret", "abcdef", tmp); err == nil || !strings.Contains(err.Error(), "forbids signing with debug.keystore") {
		t.Fatalf("expected debug.keystore rejection in release mode, got: %v", err)
	}
	prodKS := filepath.Join(tmp, "release.jks")
	_ = os.WriteFile(prodKS, []byte("ks"), 0o644)
	if err := ValidateReleaseSignPolicy("release", prodKS, "prod", "secret", "secret", "", tmp); err == nil || !strings.Contains(err.Error(), "AGY_EXPECTED_CERT_SHA256") {
		t.Fatalf("expected missing cert pin rejection in release mode, got: %v", err)
	}
	if err := ValidateReleaseSignPolicy("release", prodKS, "prod", "secret", "secret", "aa:bb:cc", tmp); err != nil {
		t.Fatalf("expected valid release signing policy to pass, got: %v", err)
	}

	// Test apksigner scheme assertions
	goodOut := "Verifies\nVerified using v1 scheme (JAR signing): false\nVerified using v2 scheme (APK Signature Scheme v2): true\nVerified using v3 scheme (APK Signature Scheme v3): true\n"
	if err := AssertApksignerSchemes(goodOut); err != nil {
		t.Fatalf("expected valid v2/v3 output to pass: %v", err)
	}
	badV1 := strings.Replace(goodOut, "JAR signing): false", "JAR signing): true", 1)
	if err := AssertApksignerSchemes(badV1); err == nil {
		t.Fatalf("expected v1=true to be rejected")
	}
}

func TestRestoreGradleCompressedAssets(t *testing.T) {
	tmp := t.TempDir()
	stagedAssets := filepath.Join(tmp, "staging", "assets")
	bootDir := filepath.Join(stagedAssets, "env", "bootstrap")
	if err := os.MkdirAll(bootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pristineGz := []byte("\x1f\x8b\x08\x00pristine-gzipped-bootstrap-payload")
	if err := os.WriteFile(filepath.Join(bootDir, "bootstrap.tar.gz"), pristineGz, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagedAssets, "env", "manifest.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate AGP mergeAssets stripping .gz and decompressing bootstrap.tar.gz -> bootstrap.tar
	gradleAPK := filepath.Join(tmp, "app-standard-release.apk")
	createTestZip(t, gradleAPK, []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"AndroidManifest.xml", []byte("manifest-bin"), zip.Deflate},
		{"classes.dex", []byte("dex\n035\x00"), zip.Deflate},
		{"assets/env/bootstrap/bootstrap.tar", []byte("UNCOMPRESSED-AGP-MUTATED-TAR"), zip.Deflate},
		{"assets/env/manifest.json", []byte(`{"schema":1}`), zip.Deflate},
		{"lib/arm64-v8a/libagy_native.so", append([]byte("\x7fELF"), make([]byte, 128)...), zip.Store},
	})

	outAPK := filepath.Join(tmp, "unaligned.apk")
	restored, err := RestoreGradleCompressedAssets(gradleAPK, outAPK, stagedAssets)
	if err != nil {
		t.Fatalf("RestoreGradleCompressedAssets failed: %v", err)
	}
	if restored != 1 {
		t.Fatalf("restored=%d, want 1", restored)
	}

	zr, err := zip.OpenReader(outAPK)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	entries := make(map[string]*zip.File)
	for _, f := range zr.File {
		entries[f.Name] = f
	}
	if _, exists := entries["assets/env/bootstrap/bootstrap.tar"]; exists {
		t.Fatalf("AGP-stripped assets/env/bootstrap/bootstrap.tar must be removed")
	}
	gzEntry, ok := entries["assets/env/bootstrap/bootstrap.tar.gz"]
	if !ok {
		t.Fatalf("pristine assets/env/bootstrap/bootstrap.tar.gz missing after restoration")
	}
	if gzEntry.Method != zip.Store {
		t.Fatalf("assets/env/bootstrap/bootstrap.tar.gz method=%d, want zip.Store (%d)", gzEntry.Method, zip.Store)
	}
	rc, err := gzEntry.Open()
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(gotBytes, pristineGz) {
		t.Fatalf("restored bootstrap.tar.gz bytes mismatch: got %x want %x", gotBytes, pristineGz)
	}
	if _, ok := entries["assets/env/manifest.json"]; !ok {
		t.Fatalf("unrelated asset manifest.json lost")
	}
	if so, ok := entries["lib/arm64-v8a/libagy_native.so"]; !ok || so.Method != zip.Store {
		t.Fatalf("libagy_native.so missing or compressed")
	}

	if outStd, _ := ResolveAPKOutput("/dist", false, true, "", ""); filepath.Base(outStd) != "paragrav.apk" {
		t.Fatalf("expected default release APK name paragrav.apk, got %s", outStd)
	}
	if outDev, _ := ResolveAPKOutput("/dist", true, true, "", ""); filepath.Base(outDev) != "paragrav-dev.apk" {
		t.Fatalf("expected default dev APK name paragrav-dev.apk, got %s", outDev)
	}

	// Verify AlignNative + VerifyAlignment pass on the restored APK
	alignedAPK := filepath.Join(tmp, "aligned.apk")
	if err := AlignNative(outAPK, alignedAPK, DefaultAlignment); err != nil {
		t.Fatalf("AlignNative after restoration failed: %v", err)
	}
	if ok, problems := VerifyAlignment(alignedAPK, DefaultAlignment); !ok {
		t.Fatalf("VerifyAlignment after restoration failed: %v", problems)
	}
}

func TestDiscoverHostEnvUsesCurrentPrefixAndReadArBounds(t *testing.T) {
	tmp := t.TempDir()
	prefixBin := filepath.Join(tmp, "usr", "bin")
	if err := os.MkdirAll(prefixBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", filepath.Join(tmp, "usr"))
	t.Setenv("PATH", "/system/bin")
	t.Setenv("JAVA_HOME", os.Getenv("JAVA_HOME"))
	DiscoverHostEnv()
	if runtime.GOOS != "windows" {
		parts := filepath.SplitList(os.Getenv("PATH"))
		foundPrefixBin := false
		for _, p := range parts {
			if filepath.Clean(p) == filepath.Clean(prefixBin) {
				foundPrefixBin = true
				break
			}
		}
		if !foundPrefixBin {
			t.Fatalf("DiscoverHostEnv() did not add $PREFIX/bin (%s) to PATH=%q", prefixBin, os.Getenv("PATH"))
		}
	}

	// ReadArMembers must reject an out-of-bounds ar member size without allocating huge buffers.
	badDeb := filepath.Join(tmp, "oom.deb")
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	ar.WriteString(fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", "data.tar.gz/", 0, 0, 0, 0o100644, 9999999999))
	if err := os.WriteFile(badDeb, ar.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadArMembers(badDeb); err == nil {
		t.Fatalf("expected ReadArMembers to reject out-of-bounds size")
	}
}

func TestIsInsideDirRelativeAndCorruptELFBounds(t *testing.T) {
	if !isInsideDir(".", "sub/file.txt") {
		t.Fatal("expected sub/file.txt to be inside relative root '.'")
	}
	if isInsideDir(".", "../escape.txt") {
		t.Fatal("expected ../escape.txt to be rejected outside '.'")
	}
	if isInsideDir(".", ".") {
		t.Fatal("expected root '.' itself not to be strictly inside '.'")
	}

	tmp := t.TempDir()
	// Corrupt sectionless ELF claiming giant PT_LOAD p_filesz must return error, never panic.
	corruptELF := filepath.Join(tmp, "corrupt.elf")
	var buf [64 + 56]byte
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2
	buf[5] = 1
	binary.LittleEndian.PutUint16(buf[18:20], elfMachineAArch64)
	binary.LittleEndian.PutUint64(buf[32:40], 64)
	binary.LittleEndian.PutUint16(buf[54:56], 56)
	binary.LittleEndian.PutUint16(buf[56:58], 1)
	binary.LittleEndian.PutUint32(buf[64:68], elfPTLoad)
	binary.LittleEndian.PutUint32(buf[68:72], 5) // PF_R|PF_X
	binary.LittleEndian.PutUint64(buf[64+32:64+40], 0xFFFFFFFFFFFF)
	if err := os.WriteFile(corruptELF, buf[:], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ScanAArch64LSENative(corruptELF); err == nil {
		t.Fatal("expected corrupt sectionless ELF to return error")
	}

	// Case-insensitive Debug.Keystore rejection in release signing policy.
	ks := filepath.Join(tmp, "Debug.Keystore")
	_ = os.WriteFile(ks, []byte("dummy"), 0o600)
	if err := ValidateReleaseSignPolicy("release", ks, "prod", "secret1", "secret2", strings.Repeat("a", 64), ""); err == nil {
		t.Fatal("expected Debug.Keystore to be rejected case-insensitively in release mode")
	}

	// GenConfig rejects non-numeric port and does not duplicate android:debuggable in dev mode.
	cfgDir := filepath.Join(tmp, "cfg_bad")
	_ = os.MkdirAll(cfgDir, 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "app.env"), []byte("PORT=notanumber\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "AndroidManifest.xml"), []byte(`<manifest package="com.paragrav" android:versionCode="1" android:versionName="1.0"><application android:debuggable="true"/></manifest>`), 0o644)
	if _, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    filepath.Join(tmp, "out_bad"),
		EnvFile:     filepath.Join(cfgDir, "app.env"),
		SrcManifest: filepath.Join(cfgDir, "AndroidManifest.xml"),
		IgnoreEnv:   true,
	}); err == nil {
		t.Fatal("expected GenConfig to reject non-numeric PORT")
	}
	_ = os.WriteFile(filepath.Join(cfgDir, "app.env"), []byte("PORT=45257\n"), 0o644)
	res, err := GenConfig(ConfigOptions{
		ProjectRoot: tmp,
		BuildDir:    filepath.Join(tmp, "out_dev_dup"),
		EnvFile:     filepath.Join(cfgDir, "app.env"),
		SrcManifest: filepath.Join(cfgDir, "AndroidManifest.xml"),
		DevMode:     true,
		IgnoreEnv:   true,
	})
	if err != nil {
		t.Fatalf("GenConfig dev with existing debuggable: %v", err)
	}
	rawM, _ := os.ReadFile(res.ManifestPath)
	if strings.Count(string(rawM), `android:debuggable=`) != 1 {
		t.Fatalf("expected single android:debuggable attribute, got: %s", string(rawM))
	}
}
