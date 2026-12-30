package win32

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const maxBlobBytes = 64 * 1024 * 1024 // 64 MiB decoded cap

// SaveBlob decodes base64Data (optionally prefixed with data:<mime>;base64,),
// enforces a 64 MiB decoded cap, sanitizes filename for Windows, and writes the
// file into targetDir (or %USERPROFILE%\Downloads when targetDir is empty).
// On name collision, appends " (1)", " (2)", etc., and returns the saved path.
func SaveBlob(base64Data, filename, mimeType, targetDir string) (string, error) {
	payload := strings.TrimSpace(base64Data)
	if strings.HasPrefix(strings.ToLower(payload), "data:") {
		if comma := strings.IndexByte(payload, ','); comma >= 0 {
			header := payload[5:comma]
			if mimeType == "" {
				if semi := strings.IndexByte(header, ';'); semi >= 0 {
					mimeType = header[:semi]
				} else {
					mimeType = header
				}
			}
			payload = payload[comma+1:]
		}
	}

	// Strip whitespace newlines commonly emitted by chunked base64 encoders.
	payload = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, payload)

	// Guard memory before decoding.
	maxEncoded := ((maxBlobBytes + 2) / 3) * 4
	if len(payload) > maxEncoded+4 {
		return "", fmt.Errorf("win32: blob exceeds %d MiB limit", maxBlobBytes/(1024*1024))
	}

	decoded, err := decodeFlexibleBase64(payload)
	if err != nil {
		return "", fmt.Errorf("win32: invalid base64 blob: %w", err)
	}
	if len(decoded) > maxBlobBytes {
		return "", fmt.Errorf("win32: decoded blob exceeds %d MiB limit", maxBlobBytes/(1024*1024))
	}

	dir := strings.TrimSpace(targetDir)
	if dir == "" {
		dir = defaultDownloadsDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("win32: create download dir %q: %w", dir, err)
	}

	safeName := sanitizeBlobFilename(filename, mimeType)
	outPath := resolveUniqueFilePath(dir, safeName)

	f, err := os.CreateTemp(dir, ".paragrav-blob-*.tmp")
	if err != nil {
		return "", fmt.Errorf("win32: create blob temp file: %w", err)
	}
	tmpPath := f.Name()
	_, wErr := f.Write(decoded)
	cErr := f.Close()
	if wErr != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("win32: write blob temp file: %w", wErr)
	}
	if cErr != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("win32: close blob temp file: %w", cErr)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("win32: finalize blob file: %w", err)
	}
	return outPath, nil
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	if s == "" {
		return []byte{}, nil
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "=")); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func defaultDownloadsDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads")
	}
	return os.TempDir()
}

var windowsReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {}, "COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {}, "LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

func sanitizeBlobFilename(name, mimeType string) string {
	// Normalize both Windows and POSIX path separators before extracting base name.
	n := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if idx := strings.LastIndexByte(n, '/'); idx >= 0 {
		n = n[idx+1:]
	}

	var b strings.Builder
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), " .")
	if clean == "" || clean == "." || clean == ".." {
		clean = "paragrav-download"
	}

	ext := filepath.Ext(clean)
	stem := strings.TrimSuffix(clean, ext)
	if stem == "" {
		stem = "paragrav-download"
	}
	if _, reserved := windowsReservedNames[strings.ToUpper(stem)]; reserved {
		stem = "_" + stem
	}
	if ext == "" {
		ext = extensionForMIME(mimeType)
	}
	if len(stem) > 120 {
		stem = stem[:120]
	}
	return stem + ext
}

func extensionForMIME(mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch mt {
	case "text/plain":
		return ".txt"
	case "text/markdown":
		return ".md"
	case "text/html":
		return ".html"
	case "text/csv":
		return ".csv"
	case "application/json":
		return ".json"
	case "application/pdf":
		return ".pdf"
	case "application/zip":
		return ".zip"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	default:
		return ".bin"
	}
}

func resolveUniqueFilePath(dir, filename string) string {
	candidate := filepath.Join(dir, filename)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	for i := 1; i <= 9999; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); errors.Is(err, os.ErrNotExist) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, os.Getpid(), ext))
}
