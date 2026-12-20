package core

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var sevenZipSignature = []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}

const (
	sevenZipStartHeaderSize = 32
	installerCoreRelPath    = "resources/bin/language_server.exe"
)

// installerCompanionRelPaths lists the sibling Desktop Remote Control & capture
// helper executables bundled beside language_server.exe in official Antigravity
// Windows x64 NSIS installers (`app-64.7z`).
var installerCompanionRelPaths = []string{
	"resources/bin/agy-desktop-rtc.exe",
	"resources/bin/agy-desktop-helper.exe",
}

// SevenZipSlice describes the exact byte offset and total length of an embedded
// `.7z` archive located inside an NSIS PE installer overlay.
type SevenZipSlice struct {
	Offset int64
	Size   int64
}

// LocateEmbedded7z scans installerPath (starting at the PE overlay end if it is
// a valid PE executable, or from offset 0 otherwise) for a valid 7z start header
// (`7z\xbc\xaf\x27\x1c` with verified IEEE CRC-32 over bytes 12..31) and computes
// its exact size (`32 + NextHeaderOffset + NextHeaderSize`).
func LocateEmbedded7z(installerPath string) (SevenZipSlice, error) {
	f, err := os.Open(installerPath)
	if err != nil {
		return SevenZipSlice{}, fmt.Errorf("open installer: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return SevenZipSlice{}, fmt.Errorf("stat installer: %w", err)
	}
	fileSize := info.Size()
	if fileSize < sevenZipStartHeaderSize {
		return SevenZipSlice{}, fmt.Errorf("file too small to contain 7z archive (%d bytes)", fileSize)
	}

	// Start after the last PE section when installerPath is a Windows PE executable.
	var scanStart int64
	if pf, peErr := pe.NewFile(f); peErr == nil {
		for _, sec := range pf.Sections {
			end := int64(sec.Offset) + int64(sec.Size)
			if end > scanStart {
				scanStart = end
			}
		}
		_ = pf.Close()
		if scanStart > fileSize {
			scanStart = 0
		}
	}

	const chunkSize = 256 * 1024
	const overlap = sevenZipStartHeaderSize
	buf := make([]byte, chunkSize+overlap)
	var pos = scanStart

	for pos < fileSize {
		readLen := int64(len(buf))
		if pos+readLen > fileSize {
			readLen = fileSize - pos
		}
		n, rErr := f.ReadAt(buf[:readLen], pos)
		if n < sevenZipStartHeaderSize && rErr != nil {
			break
		}
		window := buf[:n]
		searchFrom := 0
		for {
			idx := bytes.Index(window[searchFrom:], sevenZipSignature)
			if idx < 0 {
				break
			}
			absIdx := searchFrom + idx
			if absIdx+sevenZipStartHeaderSize <= len(window) {
				hdr := window[absIdx : absIdx+sevenZipStartHeaderSize]
				if sz, ok := validate7zStartHeader(hdr, pos+int64(absIdx), fileSize); ok {
					return SevenZipSlice{
						Offset: pos + int64(absIdx),
						Size:   sz,
					}, nil
				}
			}
			searchFrom = absIdx + 1
			if searchFrom >= len(window) {
				break
			}
		}
		if pos+int64(n) >= fileSize {
			break
		}
		pos += int64(n) - overlap
	}

	return SevenZipSlice{}, fmt.Errorf("no valid embedded .7z archive found in %s", installerPath)
}

func validate7zStartHeader(hdr []byte, offset, fileSize int64) (int64, bool) {
	if len(hdr) < sevenZipStartHeaderSize || !bytes.Equal(hdr[:6], sevenZipSignature) {
		return 0, false
	}
	if offset < 0 || fileSize <= offset || fileSize-offset < sevenZipStartHeaderSize {
		return 0, false
	}
	expectedCRC := binary.LittleEndian.Uint32(hdr[8:12])
	actualCRC := crc32.ChecksumIEEE(hdr[12:32])
	if expectedCRC != actualCRC {
		return 0, false
	}
	nextHeaderOffset := binary.LittleEndian.Uint64(hdr[12:20])
	nextHeaderSize := binary.LittleEndian.Uint64(hdr[20:28])
	availAfterHeader := uint64(fileSize-offset) - uint64(sevenZipStartHeaderSize)
	if nextHeaderSize == 0 || nextHeaderOffset > availAfterHeader || nextHeaderSize > availAfterHeader-nextHeaderOffset {
		return 0, false
	}
	totalSize := uint64(sevenZipStartHeaderSize) + nextHeaderOffset + nextHeaderSize
	return int64(totalSize), true
}

// ExtractCoreFromInstaller extracts `resources/bin/language_server.exe` AND its
// sibling desktop companion binaries (`resources/bin/agy-desktop-rtc.exe`,
// `resources/bin/agy-desktop-helper.exe`) from an official Antigravity Windows
// x64 NSIS installer without executing the installer. It slices the verbatim
// embedded `app-64.7z` archive from the PE overlay and unpacks the binaries in
// a single pass using Windows 11's built-in `tar.exe` (with optional `7z.exe`
// fallback), cleaning up all temporary files afterwards.
func ExtractCoreFromInstaller(ctx context.Context, installerPath, targetDir string) (string, error) {
	installerPath = strings.TrimSpace(installerPath)
	targetDir = strings.TrimSpace(targetDir)
	if installerPath == "" || targetDir == "" {
		return "", fmt.Errorf("installerPath and targetDir are required")
	}

	slice, err := LocateEmbedded7z(installerPath)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", targetDir, err)
	}

	tmpDir, err := os.MkdirTemp(targetDir, ".core-extract-*")
	if err != nil {
		return "", fmt.Errorf("create temp extract dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, "app-64.7z")
	if err := copyFileRange(installerPath, archivePath, slice.Offset, slice.Size); err != nil {
		return "", fmt.Errorf("slice embedded 7z archive: %w", err)
	}

	// Single-pass extraction over the solid .7z archive for language_server.exe + companions.
	allEntries := make([]string, 0, 1+len(installerCompanionRelPaths))
	allEntries = append(allEntries, installerCoreRelPath)
	allEntries = append(allEntries, installerCompanionRelPaths...)

	extracted := filepath.Join(tmpDir, filepath.FromSlash(installerCoreRelPath))
	batchErr := extractArchiveEntries(ctx, archivePath, tmpDir, allEntries)
	if info, sErr := os.Lstat(extracted); sErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		// Fall back to extracting language_server.exe alone in case a minimal/older
		// installer lacks one of the optional companion binaries.
		if singleErr := extractArchiveEntries(ctx, archivePath, tmpDir, []string{installerCoreRelPath}); singleErr != nil {
			if batchErr != nil {
				return "", batchErr
			}
			return "", singleErr
		}
		info, sErr = os.Lstat(extracted)
		if sErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return "", fmt.Errorf("extracted language_server.exe missing, symlink, or empty at %s", extracted)
		}
	}

	finalPath := filepath.Join(targetDir, "language_server.exe")
	if err := installExtractedFile(extracted, finalPath); err != nil {
		return "", fmt.Errorf("install extracted binary: %w", err)
	}

	// Install extracted sibling companions (agy-desktop-rtc.exe, agy-desktop-helper.exe)
	// right alongside language_server.exe so Desktop Remote Control can locate them.
	for _, relCompanion := range installerCompanionRelPaths {
		src := filepath.Join(tmpDir, filepath.FromSlash(relCompanion))
		if info, sErr := os.Lstat(src); sErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			dst := filepath.Join(targetDir, filepath.Base(relCompanion))
			if err := installExtractedFile(src, dst); err != nil {
				return "", fmt.Errorf("install companion binary %s: %w", filepath.Base(relCompanion), err)
			}
		}
	}

	return finalPath, nil
}

func installExtractedFile(srcPath, dstPath string) error {
	_ = os.Remove(dstPath)
	if err := os.Rename(srcPath, dstPath); err != nil {
		if cErr := copyWholeFile(srcPath, dstPath); cErr != nil {
			return cErr
		}
	}
	return nil
}

func copyFileRange(srcPath, dstPath string, offset, size int64) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	if _, err := src.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(dst, src, size)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyWholeFile(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func extractArchiveEntries(ctx context.Context, archivePath, destDir string, relEntries []string) error {
	if len(relEntries) == 0 {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	joined := strings.Join(relEntries, ", ")

	// Primary: Windows 11 built-in bsdtar (`C:\Windows\System32\tar.exe`).
	tarBin := `C:\Windows\System32\tar.exe`
	if _, err := os.Stat(tarBin); err != nil {
		if found, lErr := exec.LookPath("tar.exe"); lErr == nil {
			tarBin = found
		} else if found, lErr := exec.LookPath("tar"); lErr == nil {
			tarBin = found
		} else {
			tarBin = ""
		}
	}
	if tarBin != "" {
		tarArgs := append([]string{"-xf", archivePath, "-C", destDir}, relEntries...)
		cmd := exec.CommandContext(runCtx, tarBin, tarArgs...)
		applyHiddenWindowAttr(cmd)
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else {
			// Fall through to 7z.exe if available, otherwise return tar error.
			if sevenZ := find7zBinary(); sevenZ != "" {
				args7z := append([]string{"x", "-y", "-o" + destDir, archivePath}, relEntries...)
				cmd7z := exec.CommandContext(runCtx, sevenZ, args7z...)
				applyHiddenWindowAttr(cmd7z)
				if out7z, err7z := cmd7z.CombinedOutput(); err7z == nil {
					return nil
				} else {
					return fmt.Errorf("extract [%s] failed (tar: %v [%s]; 7z: %v [%s])",
						joined, err, strings.TrimSpace(string(out)), err7z, strings.TrimSpace(string(out7z)))
				}
			}
			return fmt.Errorf("tar extract [%s] failed: %v (%s)", joined, err, strings.TrimSpace(string(out)))
		}
	}

	if sevenZ := find7zBinary(); sevenZ != "" {
		args7z := append([]string{"x", "-y", "-o" + destDir, archivePath}, relEntries...)
		cmd7z := exec.CommandContext(runCtx, sevenZ, args7z...)
		applyHiddenWindowAttr(cmd7z)
		if out7z, err7z := cmd7z.CombinedOutput(); err7z == nil {
			return nil
		} else {
			return fmt.Errorf("7z extract [%s] failed: %v (%s)", joined, err7z, strings.TrimSpace(string(out7z)))
		}
	}

	return fmt.Errorf("no 7z-capable extractor (tar.exe or 7z.exe) found")
}

func find7zBinary() string {
	if p, err := exec.LookPath("7z.exe"); err == nil {
		return p
	}
	for _, cand := range []string{
		`C:\Program Files\7-Zip\7z.exe`,
		`C:\Program Files (x86)\7-Zip\7z.exe`,
	} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}
