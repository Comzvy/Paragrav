package agycommon

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// SHA256Bytes returns the lowercase hex SHA-256 digest of data.
func SHA256Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SHA256Reader streams r through SHA-256 using a buffer of at least 4 KiB.
func SHA256Reader(r io.Reader, bufSize int) (string, error) {
	if bufSize < 4096 {
		bufSize = 4096
	}
	h := sha256.New()
	buf := make([]byte, bufSize)
	if _, err := io.CopyBuffer(h, r, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SHA256File streams a file through SHA-256 using a 128 KiB buffer.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return SHA256Reader(f, 128*1024)
}

// SHA256File1M streams a file through SHA-256 using a 1 MiB buffer.
func SHA256File1M(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return SHA256Reader(f, 1024*1024)
}
