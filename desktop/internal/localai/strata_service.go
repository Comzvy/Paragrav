package localai

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func (s *Service) strataServerSnapshot() (state, loadedShape, lastErr string) {
	s.strataSrvMu.Lock()
	defer s.strataSrvMu.Unlock()
	return s.strataServerState, s.strataLoadedShape, s.strataLastError
}

func (s *Service) effectiveStrataBaseURL() string {
	if ov := strings.TrimSpace(s.opts.StrataBaseURL); ov != "" {
		return SanitizeStrataBaseURL(ov)
	}
	dev, _ := s.readDeviceResources()
	cfg := s.store.LoadConfig(dev.TotalRAMMB)
	return SanitizeStrataBaseURL(cfg.StrataBaseURL)
}

func (s *Service) strataAPIKey() string {
	if k := strings.TrimSpace(s.opts.StrataAPIKey); k != "" {
		return k
	}
	return strings.TrimSpace(os.Getenv(DefaultStrataAPIKeyEnv))
}

func (s *Service) strataInstallStatusSnapshot() map[string]any {
	s.strataInstallMu.Lock()
	defer s.strataInstallMu.Unlock()
	if s.strataInstallStatus == nil {
		return nil
	}
	cp := make(map[string]any, len(s.strataInstallStatus))
	for k, v := range s.strataInstallStatus {
		cp[k] = v
	}
	return cp
}

func (s *Service) setStrataInstallStatus(status map[string]any) {
	s.strataInstallMu.Lock()
	defer s.strataInstallMu.Unlock()
	cp := make(map[string]any, len(status))
	for k, v := range status {
		cp[k] = v
	}
	s.strataInstallStatus = cp
}

// InstallStrataRuntime synchronously downloads, verifies SHA-256 fail-closed,
// and extracts headless Strata packages (`strata-control` + `strata-<shape>`
// engine) into `<DataDir>\bin\strata\`.
func (s *Service) InstallStrataRuntime(ctx context.Context, shape, backend string, onProgress func(RuntimeInstallProgress)) (StrataMeta, error) {
	targetDir := ManagedStrataDir(s.opts.Paths)
	if targetDir == "" {
		return StrataMeta{}, fmt.Errorf("local AI data directory is not configured")
	}
	dev, gpu := s.readDeviceResources()
	chosenShape := NormalizeStrataShape(shape)
	chosenBackend := NormalizeStrataBackend(backend)
	if chosenBackend == "" {
		chosenBackend = RecommendedStrataBackend(gpu)
	}
	if s.IsStrataServerRunning() {
		s.StopStrataServer()
	}
	meta, err := s.strataInstaller.Install(ctx, chosenShape, chosenBackend, targetDir, onProgress)
	if err != nil {
		return StrataMeta{}, err
	}
	_, _, _ = s.store.UpdateSettings(map[string]any{"strataShape": chosenShape}, dev.TotalRAMMB)
	return meta, nil
}

// InstallStrataAsync installs headless Strata (`strata-control` + shape engine)
// asynchronously and emits live `strata_install_*` events via EventPublisher.
func (s *Service) InstallStrataAsync(ctx context.Context, shape, backend string) {
	if !s.strataInstalling.CompareAndSwap(false, true) {
		s.emitLocalEvent(map[string]any{
			"type":  "strata_install_error",
			"ok":    false,
			"error": "Strata engine installation is already in progress.",
		})
		return
	}
	_, gpu := s.readDeviceResources()
	chosenShape := NormalizeStrataShape(shape)
	chosenBackend := NormalizeStrataBackend(backend)
	if chosenBackend == "" {
		chosenBackend = RecommendedStrataBackend(gpu)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	installCtx, cancel := context.WithCancel(ctx)
	s.strataInstallMu.Lock()
	s.strataInstallCancel = cancel
	s.strataInstallMu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.strataInstallMu.Lock()
			s.strataInstallCancel = nil
			s.strataInstallMu.Unlock()
			s.strataInstalling.Store(false)
		}()
		startMsg := fmt.Sprintf("Starting headless Strata engine installation (%s / %s)...", chosenShape, chosenBackend)
		s.setStrataInstallStatus(map[string]any{
			"installing":      true,
			"shape":           chosenShape,
			"backend":         chosenBackend,
			"phase":           "resolving",
			"message":         startMsg,
			"percent":         0,
			"downloadedBytes": int64(0),
			"totalBytes":      int64(0),
			"bytesPerSec":     float64(0),
			"error":           "",
			"updatedAtMs":     time.Now().UnixMilli(),
		})
		s.emitLocalEvent(map[string]any{
			"type":    "strata_install_start",
			"shape":   chosenShape,
			"backend": chosenBackend,
			"phase":   "resolving",
			"message": startMsg,
		})

		meta, err := s.InstallStrataRuntime(installCtx, chosenShape, chosenBackend, func(p RuntimeInstallProgress) {
			s.setStrataInstallStatus(map[string]any{
				"installing":      true,
				"shape":           chosenShape,
				"backend":         chosenBackend,
				"phase":           p.Phase,
				"message":         p.Message,
				"percent":         p.Percent,
				"downloadedBytes": p.DownloadedBytes,
				"totalBytes":      p.TotalBytes,
				"bytesPerSec":     p.BytesPerSec,
				"error":           "",
				"updatedAtMs":     time.Now().UnixMilli(),
			})
			s.emitLocalEvent(map[string]any{
				"type":            "strata_install_log",
				"shape":           chosenShape,
				"backend":         chosenBackend,
				"phase":           p.Phase,
				"message":         p.Message,
				"percent":         p.Percent,
				"downloadedBytes": p.DownloadedBytes,
				"totalBytes":      p.TotalBytes,
				"bytesPerSec":     p.BytesPerSec,
			})
		})
		if err != nil {
			s.setStrataInstallStatus(map[string]any{
				"installing":  false,
				"shape":       chosenShape,
				"backend":     chosenBackend,
				"phase":       "error",
				"message":     err.Error(),
				"percent":     0,
				"error":       err.Error(),
				"updatedAtMs": time.Now().UnixMilli(),
			})
			s.emitLocalEvent(map[string]any{
				"type":    "strata_install_error",
				"ok":      false,
				"shape":   chosenShape,
				"backend": chosenBackend,
				"error":   err.Error(),
			})
			return
		}

		doneMsg := fmt.Sprintf("Installed headless Strata %s (%s / %s).", meta.ControlVersion, chosenShape, chosenBackend)
		s.setStrataInstallStatus(map[string]any{
			"installing":  false,
			"shape":       chosenShape,
			"backend":     chosenBackend,
			"version":     meta.ControlVersion,
			"phase":       "done",
			"message":     doneMsg,
			"percent":     100,
			"error":       "",
			"updatedAtMs": time.Now().UnixMilli(),
		})
		s.emitLocalEvent(map[string]any{
			"type":       "strata_install_done",
			"ok":         true,
			"shape":      chosenShape,
			"backend":    chosenBackend,
			"version":    meta.ControlVersion,
			"binaryPath": meta.BinaryPath,
			"message":    doneMsg,
		})
	}()
}

// CheckStrataConnection performs a lightweight health/readiness check against a
// running Strata endpoint (`GET /v1/models`) and returns JSON describing status,
// latency, auth requirement, discovered models, and supported API paths.
func (s *Service) CheckStrataConnection(ctx context.Context, baseURL, apiKey string) string {
	target := SanitizeStrataBaseURL(baseURL)
	if strings.TrimSpace(baseURL) == "" {
		target = s.effectiveStrataBaseURL()
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		key = s.strataAPIKey()
	}
	start := time.Now()
	running, authReq, models := ProbeRunningStrata(ctx, s.httpClient, target, key)
	latencyMs := time.Since(start).Milliseconds()

	cleanBase := strings.TrimSuffix(strings.TrimRight(target, "/"), "/v1")
	return marshalJSONString(map[string]any{
		"ok":           running,
		"running":      running,
		"authRequired": authReq,
		"baseUrl":      cleanBase,
		"latencyMs":    latencyMs,
		"modelCount":   len(models),
		"models":       models,
		"endpoints": map[string]string{
			"openaiChat":        cleanBase + "/v1/chat/completions",
			"openaiResponses":   cleanBase + "/v1/responses",
			"anthropicMessages": cleanBase + "/v1/messages",
		},
	})
}

// IsStrataServerRunning reports whether Paragrav's supervised headless Strata
// process is currently alive.
func (s *Service) IsStrataServerRunning() bool {
	s.strataSrvMu.Lock()
	defer s.strataSrvMu.Unlock()
	return s.strataProc != nil && s.strataProc.isAlive()
}

// StopStrataServer terminates any managed headless Strata child process cleanly.
func (s *Service) StopStrataServer() {
	s.strataSrvMu.Lock()
	mp := s.strataProc
	s.strataProc = nil
	s.strataLoadedShape = ""
	s.strataServerState = "stopped"
	s.strataSrvMu.Unlock()
	if mp != nil {
		if mp.job != nil {
			_ = mp.job.Close()
			mp.job = nil
		}
		if mp.isAlive() && mp.cmd != nil && mp.cmd.Process != nil {
			_ = mp.cmd.Process.Kill()
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-mp.done:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// StartStrataServerAsync launches the managed headless `strata` CLI in loopback
// mode (`--access local`) under a Windows Job Object. Secrets are passed ONLY
// via `--api-key-env STRATA_API_KEY` environment variable, never as CLI args.
func (s *Service) StartStrataServerAsync(ctx context.Context, modelPath, shape string, port int) string {
	bin := DiscoverStrataBinary(s.opts.StrataBinaryOverride, s.opts.Paths)
	if bin == "" {
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Strata headless engine is not installed yet.",
		})
	}
	chosenShape := NormalizeStrataShape(shape)
	if port < 1024 || port > 65535 {
		port = 8080
	}

	s.StopStrataServer()

	args := []string{
		"launch",
		"--yes",
		"--no-tui",
		"--access", "local",
		"--port", strconv.Itoa(port),
		"--output", "json",
	}
	if mp := strings.TrimSpace(modelPath); mp != "" {
		args = append(args, "--model-path", mp)
	}
	apiKey := s.strataAPIKey()
	if apiKey != "" {
		args = append(args, "--api-key-env", DefaultStrataAPIKeyEnv)
	}

	// Use background lifetime (not short RPC/request ctx); termination is managed by StopStrataServer + Job Object.
	cmd := exec.Command(bin, args...)
	applyHiddenWindowAttr(cmd)
	if apiKey != "" {
		cmd.Env = append(os.Environ(), DefaultStrataAPIKeyEnv+"="+apiKey)
	}
	if ctrlDir := ManagedStrataControlDir(s.opts.Paths); ctrlDir != "" {
		if st, err := os.Stat(ctrlDir); err == nil && st.IsDir() {
			cmd.Dir = ctrlDir
		}
	}
	if err := cmd.Start(); err != nil {
		s.strataSrvMu.Lock()
		s.strataServerState = "error"
		s.strataLastError = err.Error()
		s.strataSrvMu.Unlock()
		return marshalJSONString(map[string]any{
			"ok":    false,
			"error": "Failed to launch headless Strata engine: " + err.Error(),
		})
	}

	job, _ := createKillOnCloseJob()
	if job != nil && cmd.Process != nil {
		if err := job.AssignPID(cmd.Process.Pid); err != nil {
			_ = job.Close()
			job = nil
		}
	}
	mp := &managedLlamaServer{
		cmd:  cmd,
		job:  job,
		done: make(chan struct{}),
	}
	s.strataSrvMu.Lock()
	s.strataProc = mp
	s.strataActivePort = port
	s.strataLoadedShape = chosenShape
	s.strataServerState = "starting"
	s.strataLastError = ""
	s.strataSrvMu.Unlock()

	go func(probePort int, proc *managedLlamaServer) {
		deadline := time.Now().Add(45 * time.Second)
		target := fmt.Sprintf("http://127.0.0.1:%d", probePort)
		for time.Now().Before(deadline) {
			if !proc.isAlive() {
				return
			}
			probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			running, _, _ := ProbeRunningStrata(probeCtx, s.httpClient, target, apiKey)
			cancel()
			if running {
				s.strataSrvMu.Lock()
				if s.strataProc == proc && s.strataServerState == "starting" {
					s.strataServerState = "running"
					s.strataLastError = ""
				}
				s.strataSrvMu.Unlock()
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}(port, mp)

	go func() {
		err := cmd.Wait()
		mp.mu.Lock()
		mp.dead = true
		mp.mu.Unlock()
		close(mp.done)
		s.strataSrvMu.Lock()
		if s.strataProc == mp {
			s.strataProc = nil
			s.strataLoadedShape = ""
			if err != nil {
				s.strataServerState = "error"
				s.strataLastError = err.Error()
			} else {
				s.strataServerState = "stopped"
			}
		}
		s.strataSrvMu.Unlock()
	}()

	return marshalJSONString(map[string]any{
		"ok":      true,
		"state":   "starting",
		"shape":   chosenShape,
		"port":    port,
		"baseUrl": fmt.Sprintf("http://127.0.0.1:%d", port),
	})
}
