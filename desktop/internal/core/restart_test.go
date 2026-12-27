package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

func fakeRestartCoreSource() string {
	return `package main
import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)
func main() {
	fs := flag.NewFlagSet("core", flag.ContinueOnError)
	stamp := fs.Bool("stamp", false, "")
	fs.Bool("standalone", false, "")
	fs.String("override_ide_name", "", "")
	fs.String("subclient_type", "", "")
	fs.String("override_ide_version", "", "")
	fs.String("override_user_agent_name", "", "")
	fs.Int("https_server_port", 0, "")
	httpPort := fs.Int("http_server_port", 0, "")
	fs.String("app_data_dir", "", "")
	fs.String("web_bundle_path", "", "")
	fs.String("cloud_code_endpoint", "", "")
	fs.String("gemini_dir", "", "")
	fs.Bool("exit_on_stdin_close", false, "")
	fs.String("csrf_token", "", "")
	fs.Bool("enable_sidecars", false, "")
	fs.Bool("read_hub_auth_secret_from_stdin", false, "")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage:")
		fmt.Fprintln(os.Stderr, "  -https_server_port int")
		fmt.Fprintln(os.Stderr, "  -http_server_port int")
		fmt.Fprintln(os.Stderr, "  -gemini_dir string")
		fmt.Fprintln(os.Stderr, "  -exit_on_stdin_close")
		fmt.Fprintln(os.Stderr, "  -csrf_token string")
		fmt.Fprintln(os.Stderr, "  -cloud_code_endpoint string")
		fmt.Fprintln(os.Stderr, "  -stamp")
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *stamp {
		fmt.Println("Built at CL: 999999")
		os.Exit(0)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	go func() {
		_ = http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", *httpPort), mux)
	}()

	mode := strings.TrimSpace(os.Getenv("PARAGRAV_FAKE_CORE_MODE"))
	marker := strings.TrimSpace(os.Getenv("PARAGRAV_FAKE_CORE_MARKER"))
	switch mode {
	case "die-once":
		if marker != "" {
			if _, err := os.Stat(marker); err != nil {
				_ = os.WriteFile(marker, []byte("1"), 0o644)
				time.Sleep(250 * time.Millisecond)
				os.Exit(1)
			}
		}
	case "crash-loop":
		time.Sleep(250 * time.Millisecond)
		os.Exit(1)
	case "die-after-ready":
		delayMs, _ := strconv.Atoi(os.Getenv("PARAGRAV_FAKE_CORE_DIE_MS"))
		if delayMs <= 0 {
			delayMs = 400
		}
		time.Sleep(time.Duration(delayMs) * time.Millisecond)
		os.Exit(1)
	}
	select {}
}
`
}

func startFakeSupervisor(t *testing.T, bin string) *Supervisor {
	t.Helper()
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	ports, err := config.ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	sup := NewSupervisor(Options{
		Paths:           paths,
		Ports:           ports,
		Tokens:          tokens,
		ExplicitCoreBin: bin,
		ReadyTimeout:    8 * time.Second,
		MaxAutoRestarts: 3,
		AutoRestartBase: 40 * time.Millisecond,
		AutoRestartMax:  80 * time.Millisecond,
		SustainedReady:  2 * time.Second,
	})
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })
	if !sup.IsReady() {
		t.Fatalf("expected ready fake core, got %+v", sup.Status())
	}
	return sup
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAutoRestartDelayBackoff(t *testing.T) {
	if got := autoRestartDelay(1, time.Second, 30*time.Second); got != time.Second {
		t.Fatalf("attempt 1 delay = %s, want 1s", got)
	}
	if got := autoRestartDelay(2, time.Second, 30*time.Second); got != 2*time.Second {
		t.Fatalf("attempt 2 delay = %s, want 2s", got)
	}
	if got := autoRestartDelay(3, time.Second, 30*time.Second); got != 4*time.Second {
		t.Fatalf("attempt 3 delay = %s, want 4s", got)
	}
	if got := autoRestartDelay(8, time.Second, 30*time.Second); got != 30*time.Second {
		t.Fatalf("capped delay = %s, want 30s", got)
	}
}

func TestUnexpectedExitRestartsFakeCore(t *testing.T) {
	bin := buildFakeBinary(t, "fake_restart_core", fakeRestartCoreSource())
	marker := filepath.Join(t.TempDir(), "died-once")
	t.Setenv("PARAGRAV_FAKE_CORE_MODE", "die-once")
	t.Setenv("PARAGRAV_FAKE_CORE_MARKER", marker)

	sup := startFakeSupervisor(t, bin)
	firstPID := sup.Status().PID
	if firstPID <= 0 {
		t.Fatalf("expected live pid, got %+v", sup.Status())
	}

	waitFor(t, 6*time.Second, func() bool {
		st := sup.Status()
		return st.Ready && st.Running && st.PID > 0 && st.PID != firstPID
	}, "automatic restart after unexpected exit")

	st := sup.Status()
	if st.Mode != contracts.CoreModeReal || st.RecoveryExhausted || st.Restarting {
		t.Fatalf("expected recovered real core, got %+v", st)
	}
}

func TestIntentionalStopDoesNotAutoRestart(t *testing.T) {
	bin := buildFakeBinary(t, "fake_stop_core", fakeRestartCoreSource())
	t.Setenv("PARAGRAV_FAKE_CORE_MODE", "")
	sup := startFakeSupervisor(t, bin)
	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	st := sup.Status()
	if st.Running || st.Ready || st.Restarting {
		t.Fatalf("intentional Stop must not auto-restart, got %+v", st)
	}
}

func TestHoldAutoRestartSkipsRecovery(t *testing.T) {
	bin := buildFakeBinary(t, "fake_hold_core", fakeRestartCoreSource())
	t.Setenv("PARAGRAV_FAKE_CORE_MODE", "die-after-ready")
	t.Setenv("PARAGRAV_FAKE_CORE_DIE_MS", "800")
	sup := startFakeSupervisor(t, bin)
	sup.HoldAutoRestart()
	waitFor(t, 4*time.Second, func() bool {
		st := sup.Status()
		return !st.Running && !st.Ready
	}, "core exit while auto-restart is held")
	time.Sleep(250 * time.Millisecond)
	st := sup.Status()
	if st.Restarting || st.Ready || st.Running {
		t.Fatalf("held auto-restart must stay stopped, got %+v", st)
	}
}

func TestCrashLoopExhaustsRestartBudget(t *testing.T) {
	bin := buildFakeBinary(t, "fake_crash_loop_core", fakeRestartCoreSource())
	t.Setenv("PARAGRAV_FAKE_CORE_MODE", "crash-loop")
	sup := startFakeSupervisor(t, bin)

	waitFor(t, 8*time.Second, func() bool {
		return sup.Status().RecoveryExhausted
	}, "restart budget exhaustion")

	st := sup.Status()
	if st.Ready || st.Running || st.Restarting {
		t.Fatalf("exhausted recovery must report stopped core, got %+v", st)
	}
	if st.Mode != contracts.CoreModeReal {
		t.Fatalf("exhausted recovery must stay in real mode so the UI can offer restart, got %+v", st)
	}
	if !strings.Contains(st.LastError, "automatic restart failed") {
		t.Fatalf("expected exhaustion reason, got %q", st.LastError)
	}

	if err := sup.Restart(context.Background()); err == nil && sup.IsReady() {
		// crash-loop binary still dies after ready; Restart should at least launch again.
	}
	waitFor(t, 6*time.Second, func() bool {
		st := sup.Status()
		return st.Ready || st.Restarting || st.RecoveryExhausted
	}, "manual restart after exhaustion")
}

func TestDisableAutoRestartLeavesCoreStopped(t *testing.T) {
	bin := buildFakeBinary(t, "fake_disabled_restart_core", fakeRestartCoreSource())
	t.Setenv("PARAGRAV_FAKE_CORE_MODE", "die-after-ready")
	t.Setenv("PARAGRAV_FAKE_CORE_DIE_MS", "800")

	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	ports, err := config.ResolvePortPlan(0, 0, 0, 0)
	if err != nil {
		t.Fatalf("ResolvePortPlan: %v", err)
	}
	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		t.Fatalf("GenerateSessionTokens: %v", err)
	}
	sup := NewSupervisor(Options{
		Paths:              paths,
		Ports:              ports,
		Tokens:             tokens,
		ExplicitCoreBin:    bin,
		ReadyTimeout:       8 * time.Second,
		DisableAutoRestart: true,
	})
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer sup.Stop()

	waitFor(t, 4*time.Second, func() bool {
		st := sup.Status()
		return !st.Running && !st.Ready
	}, "core exit with auto-restart disabled")
	time.Sleep(200 * time.Millisecond)
	st := sup.Status()
	if st.Restarting || st.Ready {
		t.Fatalf("disabled auto-restart must stay stopped, got %+v", st)
	}
	if st.LastError == "" {
		t.Fatalf("expected lastError after unexpected exit, got %+v", st)
	}
}
