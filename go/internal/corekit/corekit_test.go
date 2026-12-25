package corekit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func makeSyntheticELF() []byte {
	buf := make([]byte, 64)
	copy(buf[:4], "\x7fELF")
	buf[4] = 2 // ELFCLASS64
	buf[5] = 1 // LE
	buf[6] = 1 // EI_VERSION = EV_CURRENT
	binary.LittleEndian.PutUint16(buf[16:18], 3)   // ET_DYN
	binary.LittleEndian.PutUint16(buf[18:20], 183) // EM_AARCH64
	binary.LittleEndian.PutUint32(buf[20:24], 1)   // e_version = EV_CURRENT
	return buf
}

func TestDetectExtractAndValidate(t *testing.T) {
	tmp := t.TempDir()
	elfData := makeSyntheticELF()

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	tw := tar.NewWriter(gzw)
	_ = tw.WriteHeader(&tar.Header{Name: "release/bin/language_server", Typeflag: tar.TypeReg, Size: int64(len(elfData)), Mode: 0o755})
	_, _ = tw.Write(elfData)
	_ = tw.Close()
	_ = gzw.Close()

	archive := filepath.Join(tmp, "core.tar.gz")
	if err := os.WriteFile(archive, gzBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DetectType(archive); got != TypeTarGz {
		t.Fatalf("got %s, want %s", got, TypeTarGz)
	}

	dest := filepath.Join(tmp, "out", "language_server")
	ok, err := ExtractCore(archive, dest, DefaultBinaryName)
	if err != nil || !ok {
		t.Fatalf("ExtractCore failed: ok=%v err=%v", ok, err)
	}
	if got := DetectType(dest); got != TypeELF {
		t.Fatalf("got %s, want %s", got, TypeELF)
	}
	if typ, err := ValidateELF(dest); err != nil || typ != "ET_DYN" {
		t.Fatalf("ValidateELF: %q %v", typ, err)
	}

	// Self-copy must not truncate.
	if ok, err := ExtractCore(dest, dest, DefaultBinaryName); err != nil || !ok {
		t.Fatalf("self-copy failed: %v", err)
	}
}

func TestManifestBuildAndVerify(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	f1 := filepath.Join(dir, "test1.txt")
	_ = os.WriteFile(f1, []byte("Paragrav Core Test 1"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "sub", "test2.bin"), []byte{0, 1, 2, 3}, 0o644)
	mpath := filepath.Join(dir, "manifest.json")

	m, err := BuildManifest(dir, mpath)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != 1 || len(m.Files) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if errs, err := VerifyManifestDetailed(mpath, dir); err != nil || len(errs) != 0 {
		t.Fatalf("verify failed: %v %v", errs, err)
	}

	// Tamper file.
	_ = os.WriteFile(f1, []byte("tampered"), 0o644)
	if errs, err := VerifyManifestDetailed(mpath, dir); err != nil || len(errs) != 1 {
		t.Fatalf("expected 1 error, got %v %v", errs, err)
	}
}
