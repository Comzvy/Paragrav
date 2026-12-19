package updater

import (
	"bufio"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ParseSHA256Sums parses GNU/BSD sha256sum manifest text (e.g. SHA256SUMS.txt)
// into a filename -> lowercase 64-hex digest map.
func ParseSHA256Sums(content string) map[string]string {
	out := make(map[string]string)
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		if !isHexSHA256(digest) {
			continue
		}
		// Preserve filenames containing spaces by slicing after the digest.
		rest := strings.TrimSpace(line[len(fields[0]):])
		rest = strings.TrimPrefix(rest, "*")
		rest = strings.TrimPrefix(rest, "./")
		rest = filepath.Base(strings.ReplaceAll(rest, "\\", "/"))
		if rest == "" || rest == "." || rest == "/" {
			continue
		}
		out[rest] = digest
	}
	return out
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ComputeFileSHA256 streams filePath and returns its lowercase hex SHA-256 digest.
func ComputeFileSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", filePath, err)
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", filePath, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyFileSHA256 computes filePath's SHA-256 and checks it in constant time
// against expectedHex. Returns the actual digest and nil on match.
func VerifyFileSHA256(filePath, expectedHex string) (string, error) {
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if !isHexSHA256(want) {
		return "", fmt.Errorf("invalid expected SHA-256 digest %q", expectedHex)
	}
	got, err := ComputeFileSHA256(filePath)
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return got, fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", filepath.Base(filePath), got, want)
	}
	return got, nil
}
