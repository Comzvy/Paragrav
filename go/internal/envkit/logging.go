package envkit

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var logColors = map[string]string{
	"DEBUG": "\033[0;90m",
	"INFO":  "\033[0;34m",
	"OK":    "\033[0;32m",
	"WARN":  "\033[0;33m",
	"ERROR": "\033[0;31m",
	"RESET": "\033[0m",
}

// Log writes a structured colored log line and optionally appends a JSONL record.
func Log(level, tag, message string, meta map[string]any, jsonlFile string, stdout, stderr io.Writer) {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	now := time.Now()
	lvl := strings.ToUpper(level)
	_, hasNoColor := os.LookupEnv("NO_COLOR")
	noColor := hasNoColor || os.Getenv("TERM") == "dumb"
	color := ""
	reset := ""
	if !noColor {
		color = logColors[lvl]
		reset = logColors["RESET"]
	}

	out := stdout
	if lvl == "ERROR" {
		out = stderr
	}
	fmt.Fprintf(out, "%s[%s] [%s] [%s]%s %s\n", color, now.Format("15:04:05"), lvl, tag, reset, message)

	if jsonlFile != "" {
		if meta == nil {
			meta = map[string]any{}
		}
		rec := map[string]any{
			"ts":    now.UnixMilli(),
			"level": lvl,
			"tag":   tag,
			"msg":   message,
			"meta":  meta,
		}
		if encoded, err := json.Marshal(rec); err == nil {
			if absPath, aerr := filepath.Abs(jsonlFile); aerr == nil {
				_ = os.MkdirAll(filepath.Dir(absPath), 0o755)
				if f, err := os.OpenFile(absPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
					_, _ = f.Write(append(encoded, '\n'))
					_ = f.Close()
				}
			}
		}
	}
}

// RecordCrashSnapshot writes an emergency post-mortem JSON crash snapshot.
func RecordCrashSnapshot(errorMsg, dumpPath string, extraContext map[string]any) (string, error) {
	now := time.Now().UTC()
	if extraContext == nil {
		extraContext = map[string]any{}
	}
	snapshot := map[string]any{
		"timestamp":     now.UnixMilli(),
		"iso_time":      now.Format("2006-01-02T15:04:05Z"),
		"error":         errorMsg,
		"platform":      runtime.GOOS + "-" + runtime.GOARCH,
		"arch":          runtime.GOARCH,
		"runtime":       runtime.Version(),
		"pid":           os.Getpid(),
		"extra_context": extraContext,
	}

	absOut, err := filepath.Abs(dumpPath)
	if err != nil {
		return "", err
	}
	checkDir := filepath.Dir(absOut)
	if err := os.MkdirAll(checkDir, 0o755); err != nil {
		return "", err
	}
	if total, used, free, err := getDiskUsage(checkDir); err == nil {
		snapshot["disk"] = map[string]uint64{
			"total": total,
			"used":  used,
			"free":  free,
		}
	}

	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return "", err
	}
	encoded = append(encoded, '\n')
	tmpF, err := os.CreateTemp(checkDir, ".crash_tmp_*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpF.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmpF.Write(encoded); err != nil {
		_ = tmpF.Close()
		return "", err
	}
	if err := tmpF.Chmod(0o644); err != nil && runtime.GOOS != "windows" {
		_ = tmpF.Close()
		return "", err
	}
	if err := tmpF.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, absOut); err != nil {
		return "", err
	}
	cleanupTmp = false
	return absOut, nil
}
