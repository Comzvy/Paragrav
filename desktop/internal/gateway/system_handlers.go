package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy/pkg/byok"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

const (
	DefaultExecTimeout = 30 * time.Second
	MaxExecTimeout     = 120 * time.Second
	minExecTimeout     = 50 * time.Millisecond
	MaxExecOutputBytes = 512 * 1024

	wakeLockMaxTags       = 64
	wakeLockMaxTagLength  = 64
	wakeLockDefaultMs     = int64(300_000)
	wakeLockMinTimeoutMs  = int64(5_000)
	wakeLockMaxTimeoutMs  = int64(3_600_000)
)

type gatewayCommandEnvelope struct {
	Command string         `json:"command"`
	Payload map[string]any `json:"payload"`
}

func (s *Server) handlePostGatewayCommand(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := s.readRequestBodyLimited(w, r)
	if !ok {
		return
	}

	var env gatewayCommandEnvelope
	trimmed := bytes.TrimSpace(bodyBytes)
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &env); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"error": "invalid JSON payload",
			})
			return
		}
	}
	if env.Payload == nil {
		env.Payload = map[string]any{}
	}

	status, resp := s.dispatchGatewayCommand(r.Context(), strings.TrimSpace(env.Command), env.Payload)
	writeGatewayJSON(w, status, resp)
}

func (s *Server) dispatchGatewayCommand(ctx context.Context, cmd string, payload map[string]any) (int, any) {
	switch cmd {
	case "exec":
		return s.handleExecGatewayCommand(ctx, payload)

	case "system_info":
		return http.StatusOK, s.handleSystemInfo()

	case "clipboard":
		return http.StatusOK, s.handleClipboard(payload, "set")

	case "clipboard_set":
		return http.StatusOK, s.handleClipboard(payload, "set")

	case "open_url":
		return http.StatusOK, s.handleOpenURL(payload)

	case "notify":
		return http.StatusOK, s.handleNotify(payload)

	case "wakelock":
		return s.handleWakeLock(payload)

	case "toast":
		msg := strField(payload, "message", "")
		if msg != "" {
			s.logs.Append("gateway", "INFO", "[toast] "+byok.RedactSecrets(msg))
		}
		return http.StatusOK, map[string]any{"ok": true}

	case "vibrate":
		// Desktop no-op returning ok:true for Android parity.
		return http.StatusOK, map[string]any{"ok": true}

	case "logs":
		tail := intFieldDefault(payload, "tail", 50)
		return http.StatusOK, map[string]any{
			"ok":   true,
			"logs": s.RecentLogs(tail),
		}

	case "commands":
		limit := intFieldDefault(payload, "limit", 20)
		return http.StatusOK, map[string]any{
			"ok":       true,
			"commands": s.RecentCommands(limit),
		}

	case "command_get":
		id := strings.TrimSpace(strField(payload, "id", ""))
		rec, found := s.GetCommandByID(id)
		if !found {
			return http.StatusOK, map[string]any{
				"ok":      false,
				"command": nil,
			}
		}
		return http.StatusOK, map[string]any{
			"ok":      true,
			"command": rec,
		}

	case "crash":
		return http.StatusOK, map[string]any{
			"ok":    true,
			"crash": s.getLatestCrash(),
		}

	case "open_agent_browser":
		return http.StatusOK, s.handleOpenAgentBrowser(payload)

	case "browser_status":
		s.browserMu.RLock()
		cdpPort := s.browserCDPPort
		cdpMode := s.browserCDPMode
		s.browserMu.RUnlock()
		return http.StatusOK, map[string]any{
			"ok":       cdpPort > 0,
			"cdp_port": cdpPort,
			"mode":     cdpMode,
		}

	case "remote_host_status":
		return http.StatusOK, s.handleRemoteHostCommand(ctx, "status")

	case "remote_host_start":
		return http.StatusOK, s.handleRemoteHostCommand(ctx, "start")

	case "remote_host_stop":
		return http.StatusOK, s.handleRemoteHostCommand(ctx, "stop")

	case "remote_host_rotate_token":
		return http.StatusOK, s.handleRemoteHostCommand(ctx, "rotate")

	default:
		return http.StatusOK, map[string]any{
			"ok":    false,
			"error": "unknown command: " + cmd,
		}
	}
}

// ---------------------------------------------------------------------------
// Exec Command (Windows PowerShell / cmd.exe)
// ---------------------------------------------------------------------------

func (s *Server) handleExecGatewayCommand(ctx context.Context, payload map[string]any) (int, any) {
	req := contracts.ExecRequest{
		Cmd:       strings.TrimSpace(strField(payload, "cmd", "")),
		Shell:     strings.TrimSpace(strField(payload, "shell", "")),
		Cwd:       strings.TrimSpace(strField(payload, "cwd", "")),
		Source:    strings.TrimSpace(strField(payload, "source", "agent")),
		TimeoutMs: int64FieldDefault(payload, "timeout_ms", DefaultExecTimeout.Milliseconds()),
	}
	if req.Cmd == "" {
		return http.StatusOK, map[string]any{
			"ok":    false,
			"error": "empty command",
		}
	}
	rec := s.ExecCommand(ctx, req)
	return http.StatusOK, rec
}

// ExecCommand runs a Windows PowerShell (default) or cmd.exe command in a safe
// working directory with bounded timeout and output cap, recording the result in
// the gateway command history.
func (s *Server) ExecCommand(ctx context.Context, req contracts.ExecRequest) contracts.CommandRecord {
	startTime := time.Now()
	startMs := startTime.UnixMilli()

	suffix, err := config.GenerateHexToken(2)
	if err != nil {
		suffix = "0000"
	}
	cmdID := fmt.Sprintf("cmd_%d_%s", startMs, suffix)
	cmdText := strings.TrimSpace(req.Cmd)
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "agent"
	}

	if cmdText == "" {
		rec := contracts.CommandRecord{
			OK:        false,
			ID:        cmdID,
			Timestamp: startMs,
			Cmd:       "",
			ExitCode:  -1,
			Stderr:    "empty command",
			Status:    "ERROR",
			Source:    source,
		}
		s.recordSanitizedCommand(rec)
		return rec
	}

	shellName, shellArgs, shellErr := resolveExecShell(req.Shell, cmdText)
	if shellErr != nil {
		rec := contracts.CommandRecord{
			OK:         false,
			ID:         cmdID,
			Timestamp:  startMs,
			Cmd:        cmdText,
			ExitCode:   -1,
			DurationMs: time.Since(startTime).Milliseconds(),
			Stderr:     shellErr.Error(),
			Status:     "ERROR",
			Source:     source,
		}
		s.recordSanitizedCommand(rec)
		return rec
	}

	workDir, cwdErr := s.resolveSafeExecCwd(req.Cwd)
	if cwdErr != nil {
		rec := contracts.CommandRecord{
			OK:         false,
			ID:         cmdID,
			Timestamp:  startMs,
			Cmd:        cmdText,
			ExitCode:   -1,
			DurationMs: time.Since(startTime).Milliseconds(),
			Stderr:     cwdErr.Error(),
			Status:     "ERROR",
			Source:     source,
		}
		s.recordSanitizedCommand(rec)
		return rec
	}

	timeout := clampExecTimeout(req.TimeoutMs)
	if ctx == nil {
		ctx = context.Background()
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, shellName, shellArgs...)
	cmd.Dir = workDir
	cmd.WaitDelay = 2 * time.Second
	applyHiddenWindowAttr(cmd)

	stdoutBuf := newCappedBuffer(MaxExecOutputBytes)
	stderrBuf := newCappedBuffer(MaxExecOutputBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	job, _ := createKillOnCloseJob()
	defer func() {
		if job != nil {
			_ = job.Close()
		}
	}()

	var runErr error
	if startErr := cmd.Start(); startErr != nil {
		runErr = startErr
	} else {
		if job != nil && cmd.Process != nil {
			_ = job.AssignPID(cmd.Process.Pid)
		}
		waitDone := make(chan struct{})
		go func() {
			select {
			case <-execCtx.Done():
				if job != nil {
					_ = job.Close()
				}
			case <-waitDone:
			}
		}()
		runErr = cmd.Wait()
		close(waitDone)
		if job != nil {
			_ = job.Close()
		}
	}

	exitCode := 0
	status := "SUCCESS"
	stderrStr := strings.TrimSpace(stderrBuf.String())
	stdoutStr := strings.TrimSpace(stdoutBuf.String())

	if runErr != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			status = "TIMEOUT"
			exitCode = -1
			timeoutNote := fmt.Sprintf("[Process timed out after %dms]", timeout.Milliseconds())
			if stderrStr != "" {
				stderrStr += "\n" + timeoutNote
			} else {
				stderrStr = timeoutNote
			}
		} else {
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				exitCode = exitErr.ExitCode()
				status = "FAILED"
			} else {
				exitCode = -1
				status = "ERROR"
				errMsg := "Execution exception: " + runErr.Error()
				if stderrStr != "" {
					stderrStr += "\n" + errMsg
				} else {
					stderrStr = errMsg
				}
			}
		}
	}

	durationMs := time.Since(startTime).Milliseconds()
	rec := contracts.CommandRecord{
		OK:         status == "SUCCESS",
		ID:         cmdID,
		Timestamp:  startMs,
		Cmd:        cmdText,
		ExitCode:   exitCode,
		DurationMs: durationMs,
		Stdout:     stdoutStr,
		Stderr:     stderrStr,
		Status:     status,
		Source:     source,
	}
	s.recordSanitizedCommand(rec)

	lvl := "INFO"
	if exitCode != 0 {
		lvl = "WARN"
	}
	s.logs.Append("exec", lvl, fmt.Sprintf("[EXEC] DONE [%s] (exit=%d, %dms, status=%s)", cmdID, exitCode, durationMs, status))
	return rec
}

func (s *Server) recordSanitizedCommand(rec contracts.CommandRecord) {
	const maxHistoryFieldBytes = 8192
	truncHist := func(raw string) string {
		r := byok.RedactSecrets(raw)
		if len(r) > maxHistoryFieldBytes {
			return r[:maxHistoryFieldBytes] + "...[truncated]"
		}
		return r
	}
	histRec := rec
	histRec.Cmd = truncHist(rec.Cmd)
	histRec.Stdout = truncHist(rec.Stdout)
	histRec.Stderr = truncHist(rec.Stderr)
	s.cmdHistory.Record(histRec)
}

func resolveExecShell(rawShell, cmdText string) (string, []string, error) {
	sh := strings.ToLower(strings.TrimSpace(rawShell))
	if runtime.GOOS == "windows" {
		switch sh {
		case "", "powershell", "powershell.exe", "pwsh":
			return "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", cmdText}, nil
		case "cmd", "cmd.exe":
			return "cmd.exe", []string{"/C", cmdText}, nil
		default:
			return "", nil, fmt.Errorf("unsupported shell %q (allowed: powershell, cmd)", rawShell)
		}
	}
	// Non-Windows fallback for portability.
	switch sh {
	case "", "sh", "powershell", "cmd":
		return "/bin/sh", []string{"-c", cmdText}, nil
	default:
		return "", nil, fmt.Errorf("unsupported shell %q", rawShell)
	}
}

func (s *Server) resolveSafeExecCwd(requested string) (string, error) {
	trimmed := strings.TrimSpace(requested)
	if trimmed != "" {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid working directory: %w", err)
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("working directory does not exist or is not a directory: %s", abs)
		}
		return abs, nil
	}

	if s.paths != nil && strings.TrimSpace(s.paths.WorkspaceDir) != "" {
		ws := s.paths.WorkspaceDir
		if err := os.MkdirAll(ws, 0o755); err == nil {
			return ws, nil
		}
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd, nil
	}
	return os.TempDir(), nil
}

func clampExecTimeout(timeoutMs int64) time.Duration {
	if timeoutMs <= 0 {
		return DefaultExecTimeout
	}
	d := time.Duration(timeoutMs) * time.Millisecond
	if d < minExecTimeout {
		return minExecTimeout
	}
	if d > MaxExecTimeout {
		return MaxExecTimeout
	}
	return d
}

type cappedBuffer struct {
	mu        sync.Mutex
	maxBytes  int
	truncated bool
	buf       bytes.Buffer
}

func newCappedBuffer(maxBytes int) *cappedBuffer {
	return &cappedBuffer{maxBytes: maxBytes}
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	origLen := len(p)
	if c.maxBytes <= 0 || c.truncated {
		return origLen, nil
	}
	remain := c.maxBytes - c.buf.Len()
	if remain <= 0 {
		c.truncated = true
		c.buf.WriteString("\n[output truncated]")
		return origLen, nil
	}
	if len(p) > remain {
		c.buf.Write(p[:remain])
		c.truncated = true
		c.buf.WriteString("\n[output truncated]")
		return origLen, nil
	}
	c.buf.Write(p)
	return origLen, nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// ---------------------------------------------------------------------------
// Win32-Delegated OS Actions (Graceful when Win32Host is nil)
// ---------------------------------------------------------------------------

func (s *Server) handleSystemInfo() contracts.SystemInfoSnapshot {
	storagePath := "."
	if s.paths != nil && strings.TrimSpace(s.paths.DataDir) != "" {
		storagePath = s.paths.DataDir
	}
	if s.win32 != nil {
		snap := s.win32.SystemInfo(storagePath)
		snap.OK = true
		if snap.OS == "" {
			snap.OS = runtime.GOOS
		}
		if snap.Arch == "" {
			snap.Arch = runtime.GOARCH
		}
		if snap.CPUCores <= 0 {
			snap.CPUCores = runtime.NumCPU()
		}
		if snap.Network == "" {
			snap.Network = "online"
		}
		return snap
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	return contracts.SystemInfoSnapshot{
		OK:           true,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Battery:      -1,
		Charging:     false,
		Network:      "online",
		MemoryFreeMB: int64((mem.Sys - mem.Alloc) / (1024 * 1024)),
		CPUCores:     runtime.NumCPU(),
	}
}

func (s *Server) handleClipboard(payload map[string]any, defaultAction string) map[string]any {
	action := strings.ToLower(strings.TrimSpace(strField(payload, "action", defaultAction)))
	if action == "" {
		action = defaultAction
	}
	if s.win32 == nil {
		return map[string]any{
			"ok":    false,
			"error": "clipboard unavailable in headless mode",
		}
	}
	if action == "get" {
		txt, err := s.win32.ReadClipboard()
		if err != nil {
			return map[string]any{
				"ok":    false,
				"error": err.Error(),
			}
		}
		return map[string]any{
			"ok":   true,
			"text": txt,
		}
	}
	text := strField(payload, "text", "")
	if err := s.win32.WriteClipboard(text); err != nil {
		return map[string]any{
			"ok":    false,
			"error": err.Error(),
		}
	}
	return map[string]any{
		"ok":     true,
		"length": len(text),
	}
}

func (s *Server) handleOpenURL(payload map[string]any) map[string]any {
	rawURL := strings.TrimSpace(strField(payload, "url", ""))
	if rawURL == "" {
		return map[string]any{
			"ok":    false,
			"error": "missing or empty 'url'",
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u == nil {
		return map[string]any{
			"ok":    false,
			"error": "invalid url",
		}
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" && scheme != "mailto" {
		return map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("unsupported url scheme: %s", u.Scheme),
		}
	}
	if s.win32 == nil {
		return map[string]any{
			"ok":    false,
			"error": "win32 host unavailable in headless mode",
			"url":   rawURL,
		}
	}
	if err := s.win32.OpenExternalURL(rawURL); err != nil {
		return map[string]any{
			"ok":    false,
			"error": err.Error(),
			"url":   rawURL,
		}
	}
	return map[string]any{
		"ok":  true,
		"url": rawURL,
	}
}

func (s *Server) handleNotify(payload map[string]any) map[string]any {
	action := strings.ToLower(strings.TrimSpace(strField(payload, "action", "post")))
	tag := strings.TrimSpace(strField(payload, "tag", "agy_task"))
	if tag == "" {
		tag = "agy_task"
	}
	id := intFieldDefault(payload, "id", int(time.Now().UnixMilli()%100_000))

	if action == "cancel" {
		if s.win32 != nil {
			_ = s.win32.CancelNotification(tag)
		}
		return map[string]any{
			"ok":        true,
			"cancelled": true,
		}
	}

	if s.win32 == nil {
		return map[string]any{
			"ok":    false,
			"error": "notifications unavailable in headless mode",
		}
	}
	title := strField(payload, "title", "Paragrav")
	message := strField(payload, "message", "")
	if message == "" {
		message = strField(payload, "body", "")
	}
	silent, _ := payload["silent"].(bool)
	if err := s.win32.ShowNotification(tag, title, message, silent); err != nil {
		return map[string]any{
			"ok":    false,
			"error": err.Error(),
		}
	}
	return map[string]any{
		"ok":  true,
		"tag": tag,
		"id":  id,
	}
}

func (s *Server) handleOpenAgentBrowser(payload map[string]any) map[string]any {
	rawURL := strings.TrimSpace(strField(payload, "url", ""))
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || u == nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
			return map[string]any{
				"ok":    false,
				"error": "invalid browser url",
			}
		}
		if s.win32 != nil {
			if err := s.win32.OpenExternalURL(rawURL); err != nil {
				return map[string]any{
					"ok":    false,
					"error": err.Error(),
				}
			}
			return map[string]any{"ok": true, "url": rawURL}
		}
		return map[string]any{"ok": false, "error": "win32 host unavailable in headless mode", "url": rawURL}
	}
	if s.win32 == nil {
		return map[string]any{"ok": true, "mode": "headless"}
	}
	return map[string]any{"ok": true, "mode": "desktop"}
}

func (s *Server) handleRemoteHostCommand(ctx context.Context, action string) map[string]any {
	rh := s.RemoteHost()
	if rh == nil {
		return map[string]any{
			"ok":    false,
			"error": "remote host service not configured",
		}
	}
	switch action {
	case "status":
		return map[string]any{
			"ok":    true,
			"state": rh.State(),
		}
	case "start":
		if err := rh.Start(ctx); err != nil {
			return map[string]any{
				"ok":    false,
				"error": err.Error(),
				"state": rh.State(),
			}
		}
		return map[string]any{
			"ok":    true,
			"state": rh.State(),
		}
	case "stop":
		if err := rh.Stop(ctx); err != nil {
			return map[string]any{
				"ok":    false,
				"error": err.Error(),
				"state": rh.State(),
			}
		}
		return map[string]any{
			"ok":    true,
			"state": rh.State(),
		}
	case "rotate":
		st, err := rh.RotateToken()
		if err != nil {
			return map[string]any{
				"ok":    false,
				"error": err.Error(),
				"state": st,
			}
		}
		return map[string]any{
			"ok":    true,
			"state": st,
		}
	default:
		return map[string]any{
			"ok":    false,
			"error": "unknown remote host action",
		}
	}
}

// ---------------------------------------------------------------------------
// WakeLock Lease Manager (Windows SetThreadExecutionState via Win32Host)
// ---------------------------------------------------------------------------

type wakeLockManager struct {
	mu          sync.Mutex
	win32       contracts.Win32Host
	leases      map[string]time.Time
	active      bool
	expiryTimer *time.Timer
}

func newWakeLockManager(w contracts.Win32Host) *wakeLockManager {
	return &wakeLockManager{
		win32:  w,
		leases: make(map[string]time.Time),
	}
}

func (m *wakeLockManager) rescheduleTimerLocked(now time.Time) {
	if m.expiryTimer != nil {
		m.expiryTimer.Stop()
		m.expiryTimer = nil
	}
	if len(m.leases) == 0 {
		return
	}
	var earliest time.Time
	for _, exp := range m.leases {
		if earliest.IsZero() || exp.Before(earliest) {
			earliest = exp
		}
	}
	wait := earliest.Sub(now)
	if wait < 50*time.Millisecond {
		wait = 50 * time.Millisecond
	}
	m.expiryTimer = time.AfterFunc(wait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.purgeExpiredLocked(time.Now())
	})
}

func (m *wakeLockManager) purgeExpiredLocked(now time.Time) {
	for tag, exp := range m.leases {
		if !now.Before(exp) {
			delete(m.leases, tag)
		}
	}
	m.syncHostLocked()
	m.rescheduleTimerLocked(now)
}

func (m *wakeLockManager) syncHostLocked() {
	want := len(m.leases) > 0
	if want == m.active {
		return
	}
	m.active = want
	if m.win32 != nil {
		_ = m.win32.SetKeepScreenOn(want)
	}
}

func (m *wakeLockManager) ReleaseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.expiryTimer != nil {
		m.expiryTimer.Stop()
		m.expiryTimer = nil
	}
	clear(m.leases)
	m.syncHostLocked()
}

func (s *Server) handleWakeLock(payload map[string]any) (int, map[string]any) {
	action := strings.ToLower(strings.TrimSpace(strField(payload, "action", "acquire")))
	if action == "" {
		action = "acquire"
	}
	if action != "acquire" && action != "release" && action != "status" {
		return http.StatusBadRequest, map[string]any{
			"ok":     false,
			"status": http.StatusBadRequest,
			"error":  "invalid action: " + action,
		}
	}

	tag := strings.TrimSpace(strField(payload, "tag", "agy_task"))
	if tag == "" {
		tag = "agy_task"
	}
	if len(tag) > wakeLockMaxTagLength {
		return http.StatusBadRequest, map[string]any{
			"ok":     false,
			"status": http.StatusBadRequest,
			"error":  fmt.Sprintf("tag exceeds max length of %d", wakeLockMaxTagLength),
		}
	}

	m := s.wakelocks
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.purgeExpiredLocked(now)

	switch action {
	case "release":
		delete(m.leases, tag)
		m.syncHostLocked()
		return http.StatusOK, map[string]any{
			"ok":   true,
			"held": false,
			"tag":  tag,
		}
	case "status":
		_, held := m.leases[tag]
		return http.StatusOK, map[string]any{
			"ok":   true,
			"held": held,
			"tag":  tag,
		}
	default:
		if _, exists := m.leases[tag]; !exists && len(m.leases) >= wakeLockMaxTags {
			return http.StatusBadRequest, map[string]any{
				"ok":     false,
				"status": http.StatusBadRequest,
				"error":  fmt.Sprintf("max active wakelock tags (%d) reached", wakeLockMaxTags),
			}
		}
		timeoutMs := int64FieldDefault(payload, "timeout_ms", wakeLockDefaultMs)
		if timeoutMs <= 0 {
			timeoutMs = wakeLockDefaultMs
		}
		if timeoutMs < wakeLockMinTimeoutMs {
			timeoutMs = wakeLockMinTimeoutMs
		}
		if timeoutMs > wakeLockMaxTimeoutMs {
			timeoutMs = wakeLockMaxTimeoutMs
		}
		m.leases[tag] = now.Add(time.Duration(timeoutMs) * time.Millisecond)
		m.syncHostLocked()
		m.rescheduleTimerLocked(now)
		return http.StatusOK, map[string]any{
			"ok":         true,
			"held":       true,
			"tag":        tag,
			"timeout_ms": timeoutMs,
		}
	}
}

// ---------------------------------------------------------------------------
// Payload & Query Parsing Helpers
// ---------------------------------------------------------------------------

func parsePositiveIntQuery(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func strField(m map[string]any, key, fallback string) string {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fallback
}

func intFieldDefault(m map[string]any, key string, fallback int) int {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return fallback
}

func int64FieldDefault(m map[string]any, key string, fallback int64) int64 {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	return fallback
}
