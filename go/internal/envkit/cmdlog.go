package envkit

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxCommandsLogFileBytes = 1 << 20  // rotate commands.jsonl at 1 MiB
	maxCommandsLogBackups   = 2        // keep commands.jsonl.1 and .2
	maxLoggedFieldBytes     = 64 << 10 // cap cmd/stdout/stderr stored per record
	maxLoggedLineBytes      = 256 << 10
	maxJSONLScanLineBytes   = 1 << 20 // skip leftover oversized lines instead of aborting history
)

var (
	cmdLogURLUserInfoRe = regexp.MustCompile(`(?i)(https?://)([^/@\s?#]+)@`)
	cmdLogBearerRe      = regexp.MustCompile(`(?i)((?:Bearer|Basic)\s+)[A-Za-z0-9._~+/-]+=*`)
	cmdLogHeaderKeyRe   = regexp.MustCompile(`(?i)((?:x-api-key|x-goog-api-key|anthropic-api-key|api[-_]?key|authorization)\s*[:=]\s*["']?)[^\s"']{4,}`)
	cmdLogQueryKeyRe    = regexp.MustCompile(`(?i)([?&](?:key|api_key|apikey|token|access_token|password)=)[^&\s'"}\]]+`)
	cmdLogAssignRe      = regexp.MustCompile(`(?i)\b((?:api[_-]?key|access[_-]?token|auth[_-]?token|gateway[_-]?token|secret|password|passwd|token)\s*[=:]\s*)([^\s]+)`)
	cmdLogFlagSecretRe  = regexp.MustCompile(`(?i)((?:--?(?:api[-_]?key|token|password|secret|passphrase))\s+)(\S+)`)
	cmdLogKnownTokenRe  = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{8,}|AIza[0-9A-Za-z_-]{16,}|ya29\.[0-9A-Za-z._-]{10,}|gsk_[0-9A-Za-z_-]{10,}|xai-[0-9A-Za-z_-]{10,}|hf_[0-9A-Za-z_-]{10,}|r8_[0-9A-Za-z_-]{10,})\b`)
)

func commandLogExtraSecrets() []string {
	var extra []string
	for _, key := range []string{"AGY_GATEWAY_TOKEN", "AGY_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(key)); len(v) >= 6 {
			extra = append(extra, v)
		}
	}
	return extra
}

func redactCommandLogText(text string) string {
	if text == "" {
		return ""
	}
	out := cmdLogURLUserInfoRe.ReplaceAllString(text, "${1}[REDACTED]@")
	out = cmdLogBearerRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cmdLogHeaderKeyRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cmdLogQueryKeyRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cmdLogAssignRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cmdLogFlagSecretRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = cmdLogKnownTokenRe.ReplaceAllString(out, "[REDACTED]")
	for _, secret := range commandLogExtraSecrets() {
		if secret != "" && strings.Contains(out, secret) {
			out = strings.ReplaceAll(out, secret, "[REDACTED]")
		}
	}
	return out
}

func sanitizeLogText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteByte('?')
			i++
			continue
		}
		switch r {
		case '\n', '\t', '\r':
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f || unicode.Is(unicode.Cc, r) {
				b.WriteByte('?')
			} else {
				b.WriteRune(r)
			}
		}
		i += size
	}
	return b.String()
}

func capLogField(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n...[truncated]"
}

func recordForCommandLog(rec CommandRecord) CommandRecord {
	out := rec
	out.Cmd = capLogField(sanitizeLogText(redactCommandLogText(rec.Cmd)), maxLoggedFieldBytes)
	out.Cwd = capLogField(sanitizeLogText(rec.Cwd), maxLoggedFieldBytes)
	out.Stdout = capLogField(sanitizeLogText(redactCommandLogText(rec.Stdout)), maxLoggedFieldBytes)
	out.Stderr = capLogField(sanitizeLogText(redactCommandLogText(rec.Stderr)), maxLoggedFieldBytes)
	out.Source = capLogField(sanitizeLogText(rec.Source), 256)
	out.Status = capLogField(sanitizeLogText(rec.Status), 64)
	out.ID = capLogField(sanitizeLogText(rec.ID), 128)
	return out
}

func marshalCommandLogLine(rec CommandRecord) ([]byte, error) {
	logged := recordForCommandLog(rec)
	line, err := json.Marshal(logged)
	if err != nil {
		return nil, err
	}
	if len(line) <= maxLoggedLineBytes {
		return line, nil
	}
	logged.Stdout = "...[truncated]"
	logged.Stderr = "...[truncated]"
	line, err = json.Marshal(logged)
	if err != nil {
		return nil, err
	}
	if len(line) <= maxLoggedLineBytes {
		return line, nil
	}
	logged.Cmd = capLogField(logged.Cmd, 1024)
	return json.Marshal(logged)
}

func commandsLogPath(logDir string) string {
	return filepath.Join(logDir, "commands.jsonl")
}

func rotateCommandsLog(logDir string) error {
	base := commandsLogPath(logDir)
	oldest := base + "." + itoaBackup(maxCommandsLogBackups)
	_ = os.Remove(oldest)
	for i := maxCommandsLogBackups - 1; i >= 1; i-- {
		src := base + "." + itoaBackup(i)
		dst := base + "." + itoaBackup(i+1)
		if _, err := os.Stat(src); err == nil {
			_ = os.Rename(src, dst)
		}
	}
	if _, err := os.Stat(base); err == nil {
		return os.Rename(base, base+".1")
	}
	return nil
}

func itoaBackup(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func appendCommandLog(logDir string, rec CommandRecord) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return
	}
	line, err := marshalCommandLogLine(rec)
	if err != nil {
		return
	}
	path := commandsLogPath(logDir)
	if info, statErr := os.Stat(path); statErr == nil && info.Size()+int64(len(line)+1) > maxCommandsLogFileBytes {
		_ = rotateCommandsLog(logDir)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
}

func commandLogFilesNewestLast(logDir string) []string {
	var files []string
	for i := maxCommandsLogBackups; i >= 1; i-- {
		p := commandsLogPath(logDir) + "." + itoaBackup(i)
		if _, err := os.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	files = append(files, commandsLogPath(logDir))
	return files
}

func forEachJSONLLine(path string, maxLine int, fn func(line []byte)) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64*1024)
	for {
		line, skip, err := readBoundedJSONLLine(r, maxLine)
		if len(line) > 0 && !skip {
			fn(line)
		}
		if err != nil {
			return
		}
	}
}

func readBoundedJSONLLine(r *bufio.Reader, maxLine int) (line []byte, skip bool, err error) {
	var buf []byte
	tooLong := false
	for {
		chunk, readErr := r.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > maxLine {
				tooLong = true
				buf = nil
			} else if len(chunk) > 0 {
				buf = append(buf, chunk...)
			}
		}
		if readErr == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			if readErr == io.EOF && len(chunk) == 0 && len(buf) == 0 {
				return nil, true, io.EOF
			}
			return nil, true, readErr
		}
		if len(buf) == 0 && readErr != nil {
			return nil, false, readErr
		}
		return buf, false, readErr
	}
}

func loadRecentCommandsFromDir(logDir string, limit int) []CommandRecord {
	if limit <= 0 {
		limit = 20
	}
	ring := make([]CommandRecord, limit)
	count := 0
	for _, path := range commandLogFilesNewestLast(logDir) {
		forEachJSONLLine(path, maxJSONLScanLineBytes, func(raw []byte) {
			line := strings.TrimSpace(string(raw))
			if line == "" {
				return
			}
			var rec CommandRecord
			if err := json.Unmarshal([]byte(line), &rec); err == nil {
				ring[count%limit] = rec
				count++
			}
		})
	}
	if count == 0 {
		return nil
	}
	if count <= limit {
		out := make([]CommandRecord, count)
		copy(out, ring[:count])
		return out
	}
	start := count % limit
	out := make([]CommandRecord, 0, limit)
	out = append(out, ring[start:]...)
	out = append(out, ring[:start]...)
	return out
}

func findCommandRecord(logDir, cmdID string) (CommandRecord, bool) {
	var found CommandRecord
	ok := false
	for _, path := range commandLogFilesNewestLast(logDir) {
		forEachJSONLLine(path, maxJSONLScanLineBytes, func(raw []byte) {
			if ok {
				return
			}
			line := strings.TrimSpace(string(raw))
			if line == "" || !strings.Contains(line, cmdID) {
				return
			}
			var rec CommandRecord
			if json.Unmarshal([]byte(line), &rec) == nil && rec.ID == cmdID {
				found = rec
				ok = true
			}
		})
		if ok {
			return found, true
		}
	}
	return CommandRecord{}, false
}
