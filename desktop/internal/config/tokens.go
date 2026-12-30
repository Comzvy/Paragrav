package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"agy/pkg/byok"
)

// SessionTokens holds cryptographically random per-boot secrets for one
// Paragrav Desktop session.
type SessionTokens struct {
	BridgeToken   string // 64-hex (256-bit) token gating window.Android / /__paragrav_bridge/*
	GatewayToken  string // 64-hex (256-bit) token written to logs/gateway.token (0600/ACL)
	CSRFToken     string // RFC 4122 UUID v4 for language_server CSRF validation
	HubAuthSecret string // 64-hex (256-bit) hub auth secret written to language_server stdin
}

// GenerateSessionTokens generates a fresh set of random per-boot session tokens.
func GenerateSessionTokens() (*SessionTokens, error) {
	bridgeTok, err := GenerateHexToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate bridge token: %w", err)
	}
	gwTok, err := GenerateHexToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate gateway token: %w", err)
	}
	csrfTok, err := GenerateUUIDv4()
	if err != nil {
		return nil, fmt.Errorf("generate csrf token: %w", err)
	}
	hubSecret, err := GenerateHexToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate hub secret: %w", err)
	}
	return &SessionTokens{
		BridgeToken:   bridgeTok,
		GatewayToken:  gwTok,
		CSRFToken:     csrfTok,
		HubAuthSecret: hubSecret,
	}, nil
}

// GenerateHexToken returns a lowercase hex string encoding byteCount random bytes.
func GenerateHexToken(byteCount int) (string, error) {
	if byteCount <= 0 {
		return "", fmt.Errorf("byteCount must be > 0")
	}
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// GenerateUUIDv4 generates a random RFC 4122 version 4 UUID string.
func GenerateUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ConstantTimeEqual compares two non-empty secret strings in constant time.
// Always returns false if expected is empty (fail-closed).
func ConstantTimeEqual(expected, actual string) bool {
	if expected == "" || actual == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

// WriteSecretFileAtomic atomically writes sensitive content (such as tokens or
// credentials) with 0600 mode on Unix and owner-only NTFS ACLs on Windows
// applied before AND after atomic rename.
func WriteSecretFileAtomic(targetPath string, content []byte) error {
	return writeFileAtomic(targetPath, content, true)
}

// WriteTextFileAtomic atomically writes a non-secret config/state file.
func WriteTextFileAtomic(targetPath string, content []byte) error {
	return writeFileAtomic(targetPath, content, false)
}

func writeFileAtomic(targetPath string, content []byte, secret bool) error {
	absPath, err := filepath.Abs(targetPath)
	if err != nil {
		absPath = targetPath
	}
	dir := filepath.Dir(absPath)
	dirMode := os.FileMode(0o755)
	fileMode := os.FileMode(0o644)
	if secret {
		dirMode = 0o700
		fileMode = 0o600
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	suffix, err := GenerateHexToken(8)
	if err != nil {
		return fmt.Errorf("temp suffix: %w", err)
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d.%s", absPath, os.Getpid(), suffix)
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}

	if secret {
		_ = os.Chmod(tmpPath, 0o600)
		if ok := byok.EnforceWindowsUserOnlyACL(tmpPath, false); !ok && runtime.GOOS == "windows" {
			return fmt.Errorf("enforce owner-only ACL on temp secret file %s", tmpPath)
		}
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	if secret {
		_ = os.Chmod(absPath, 0o600)
		if ok := byok.EnforceWindowsUserOnlyACL(absPath, false); !ok && runtime.GOOS == "windows" {
			return fmt.Errorf("enforce owner-only ACL on secret file %s", absPath)
		}
	}
	return nil
}
