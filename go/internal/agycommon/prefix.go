package agycommon

import (
	"bytes"
	"io"
	"os"
	"syscall"
)

const (
	// MaxTextFileBytes is the 16 MiB cap for text files processed by agy-fix-paths.
	MaxTextFileBytes int64 = 16 * 1024 * 1024
	// BinaryProbeBytes is the initial probe window checked for NUL bytes.
	BinaryProbeBytes = 8192
)

// ReadTextFromReader reads a bounded text stream, rejecting empty, oversized
// (>16 MiB), or binary (NUL byte in initial 8 KiB) inputs without reading more.
func ReadTextFromReader(r io.Reader, metaLen int64) ([]byte, bool) {
	if metaLen <= 0 || metaLen > MaxTextFileBytes {
		return nil, false
	}
	var probe [BinaryProbeBytes]byte
	probeLen := 0
	for probeLen < BinaryProbeBytes {
		n, err := r.Read(probe[probeLen:])
		if n > 0 {
			probeLen += n
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
	}
	if probeLen == 0 || bytes.IndexByte(probe[:probeLen], 0) >= 0 {
		return nil, false
	}
	capSize := metaLen
	if capSize < int64(probeLen) {
		capSize = int64(probeLen)
	}
	buf := make([]byte, probeLen, capSize)
	copy(buf, probe[:probeLen])
	if probeLen == BinaryProbeBytes {
		remainingLimit := MaxTextFileBytes - int64(probeLen) + 1
		rest, err := io.ReadAll(io.LimitReader(r, remainingLimit))
		if err != nil {
			return nil, false
		}
		buf = append(buf, rest...)
		if int64(len(buf)) > MaxTextFileBytes {
			return nil, false
		}
	}
	return buf, true
}

// ReadTextFileBounded opens path without following symlinks and reads bounded text.
func ReadTextFileBounded(path string, metaLen int64) ([]byte, bool) {
	if metaLen <= 0 || metaLen > MaxTextFileBytes {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxTextFileBytes {
		return nil, false
	}
	return ReadTextFromReader(f, info.Size())
}

// IsAndroidPrefixAt reports whether data begins with
// /data/(data|user/<digits>)/<pkg>/files/usr and returns the matched length.
func IsAndroidPrefixAt(data []byte) (int, bool) {
	if !bytes.HasPrefix(data, []byte("/data/")) {
		return 0, false
	}
	rest := data[6:]
	prefixLen := 6
	if bytes.HasPrefix(rest, []byte("data/")) {
		prefixLen += 5
		rest = rest[5:]
	} else if bytes.HasPrefix(rest, []byte("user/")) {
		afterUser := rest[5:]
		digits := 0
		for digits < len(afterUser) && afterUser[digits] >= '0' && afterUser[digits] <= '9' {
			digits++
		}
		if digits > 0 && digits < len(afterUser) && afterUser[digits] == '/' {
			prefixLen += 5 + digits + 1
			rest = afterUser[digits+1:]
		} else {
			return 0, false
		}
	} else {
		return 0, false
	}
	pkgLen := 0
	for pkgLen < len(rest) {
		b := rest[pkgLen]
		if b == '/' || b == '\n' || b == '\r' || b == 0 || b == ' ' || b == '\t' || b == '"' || b == '\'' {
			break
		}
		pkgLen++
	}
	const tail = "/files/usr"
	if pkgLen > 0 && bytes.HasPrefix(rest[pkgLen:], []byte(tail)) {
		return prefixLen + pkgLen + len(tail), true
	}
	return 0, false
}

// RewriteAndroidPrefixes replaces /data/(data|user/<digits>)/<pkg>/files/usr
// with targetPrefix. Returns (nil, false) when nothing changed.
func RewriteAndroidPrefixes(data, targetPrefix []byte) ([]byte, bool) {
	needle := []byte("/data/")
	var out []byte
	copiedUntil := 0
	scan := 0
	for scan <= len(data)-len(needle) {
		rel := bytes.Index(data[scan:], needle)
		if rel < 0 {
			break
		}
		hit := scan + rel
		if fullLen, ok := IsAndroidPrefixAt(data[hit:]); ok {
			found := data[hit : hit+fullLen]
			if !bytes.Equal(found, targetPrefix) {
				if out == nil {
					out = make([]byte, 0, len(data))
				}
				out = append(out, data[copiedUntil:hit]...)
				out = append(out, targetPrefix...)
				copiedUntil = hit + fullLen
			}
			scan = hit + fullLen
		} else {
			scan = hit + 1
		}
	}
	if out == nil {
		return nil, false
	}
	out = append(out, data[copiedUntil:]...)
	return out, true
}

// RewriteEnvShebang rewrites line 1 `#! */usr/bin/env <prog>` to
// `#!<targetPrefix>/bin/<prog>`, preserving `env` when flags (`-S`), `KEY=VAL`,
// or absolute paths follow `/usr/bin/env`.
func RewriteEnvShebang(data, targetPrefix []byte) ([]byte, bool) {
	if !bytes.HasPrefix(data, []byte("#!")) {
		return nil, false
	}
	lineEnd := bytes.IndexByte(data, '\n')
	if lineEnd < 0 {
		lineEnd = len(data)
	}
	firstLine := data[2:lineEnd]
	ws := 0
	for ws < len(firstLine) && (firstLine[ws] == ' ' || firstLine[ws] == '\t') {
		ws++
	}
	afterWS := firstLine[ws:]
	const envPath = "/usr/bin/env"
	if !bytes.HasPrefix(afterWS, []byte(envPath)) {
		return nil, false
	}
	afterEnv := afterWS[len(envPath):]
	if len(afterEnv) == 0 || (afterEnv[0] != ' ' && afterEnv[0] != '\t') {
		return nil, false
	}
	progStart := 0
	for progStart < len(afterEnv) && (afterEnv[progStart] == ' ' || afterEnv[progStart] == '\t') {
		progStart++
	}
	if progStart >= len(afterEnv) {
		return nil, false
	}
	tail := afterEnv[progStart:]
	firstTokEnd := 0
	for firstTokEnd < len(tail) && tail[firstTokEnd] != ' ' && tail[firstTokEnd] != '\t' && tail[firstTokEnd] != '\r' {
		firstTokEnd++
	}
	firstTok := tail[:firstTokEnd]
	if len(firstTok) == 0 {
		return nil, false
	}
	preserveEnv := firstTok[0] == '-' || bytes.IndexByte(firstTok, '=') >= 0 || firstTok[0] == '/'
	out := make([]byte, 0, len(data)+len(targetPrefix)+8)
	out = append(out, "#!"...)
	out = append(out, targetPrefix...)
	if preserveEnv {
		out = append(out, "/bin/env "...)
	} else {
		out = append(out, "/bin/"...)
	}
	out = append(out, tail...)
	out = append(out, data[lineEnd:]...)
	return out, true
}
