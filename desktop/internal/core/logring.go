package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/contracts"
)

const (
	defaultLogRingCapacity = 1000
	maxCoreLogFileBytes    = 4 * 1024 * 1024
)

type logRing struct {
	mu       sync.Mutex
	entries  []contracts.LogEntry
	cap      int
	logPath  string
	secrets  []string
	file     *os.File
	fileSize int64
}

func newLogRing(capacity int, logPath string, secrets []string) *logRing {
	if capacity <= 0 {
		capacity = defaultLogRingCapacity
	}
	return &logRing{
		entries: make([]contracts.LogEntry, 0, capacity),
		cap:     capacity,
		logPath: strings.TrimSpace(logPath),
		secrets: nonEmptyStrings(secrets),
	}
}

func (r *logRing) openFileLocked() (*os.File, error) {
	if r.file != nil {
		return r.file, nil
	}
	if err := os.MkdirAll(filepath.Dir(r.logPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(r.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if info, sErr := f.Stat(); sErr == nil {
		r.fileSize = info.Size()
	} else {
		r.fileSize = 0
	}
	r.file = f
	return f, nil
}

func (r *logRing) closeFileLocked() {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	r.fileSize = 0
}

func (r *logRing) appendToFileLocked(tsMs int64, level, clean string) {
	if r.logPath == "" {
		return
	}
	if r.file != nil && r.fileSize > maxCoreLogFileBytes {
		r.closeFileLocked()
		prev := r.logPath + ".1"
		_ = os.Remove(prev)
		_ = os.Rename(r.logPath, prev)
	} else if r.file == nil {
		if info, err := os.Stat(r.logPath); err == nil && info.Size() > maxCoreLogFileBytes {
			prev := r.logPath + ".1"
			_ = os.Remove(prev)
			_ = os.Rename(r.logPath, prev)
		}
	}
	f, err := r.openFileLocked()
	if err != nil {
		return
	}
	ts := time.UnixMilli(tsMs).UTC().Format(time.RFC3339)
	n, wErr := fmt.Fprintf(f, "%s [%s] %s\n", ts, level, clean)
	if wErr != nil {
		r.closeFileLocked()
		return
	}
	r.fileSize += int64(n)
}

func (r *logRing) Append(level, message string) {
	if r == nil {
		return
	}
	clean := byok.RedactSecrets(strings.TrimRight(message, "\r\n"), r.secrets...)
	entry := contracts.LogEntry{
		TimestampMs: time.Now().UnixMilli(),
		Source:      "core",
		Level:       level,
		Message:     clean,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) >= r.cap {
		copy(r.entries, r.entries[1:])
		r.entries[len(r.entries)-1] = entry
	} else {
		r.entries = append(r.entries, entry)
	}
	r.appendToFileLocked(entry.TimestampMs, level, clean)
}

func (r *logRing) Recent(tail int) []contracts.LogEntry {
	if r == nil {
		return []contracts.LogEntry{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) == 0 {
		return []contracts.LogEntry{}
	}
	if tail <= 0 || tail >= len(r.entries) {
		out := make([]contracts.LogEntry, len(r.entries))
		copy(out, r.entries)
		return out
	}
	start := len(r.entries) - tail
	out := make([]contracts.LogEntry, tail)
	copy(out, r.entries[start:])
	return out
}

func (r *logRing) TailLines(n int) string {
	entries := r.Recent(n)
	if len(entries) == 0 {
		return ""
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.Message)
	}
	return strings.Join(lines, "\n")
}

func (r *logRing) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closeFileLocked()
	r.mu.Unlock()
}

func nonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
