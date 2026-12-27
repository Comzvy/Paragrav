package opencode

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == "serve" {
		os.Exit(runFakeOpenCode(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func runFakeOpenCode(args []string) int {
	port := 0
	for i := 0; i < len(args); i++ {
		if args[i] == "--port" && i+1 < len(args) {
			port, _ = strconv.Atoi(args[i+1])
			i++
		}
	}
	if port <= 0 {
		fmt.Fprintln(os.Stderr, "missing --port")
		return 2
	}
	mode := strings.TrimSpace(os.Getenv("FAKE_OC_MODE"))
	if mode == "exit" {
		return 1
	}
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"healthy":true}`))
	}
	mux.HandleFunc("/global/health", ok)
	mux.HandleFunc("/api/info", ok)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()

	switch mode {
	case "crash":
		time.Sleep(400 * time.Millisecond)
		_ = srv.Close()
		return 1
	case "crash_once":
		state := strings.TrimSpace(os.Getenv("FAKE_OC_STATE"))
		if state != "" {
			if _, err := os.Stat(state); err != nil {
				_ = os.WriteFile(state, []byte("crashed"), 0o600)
				time.Sleep(400 * time.Millisecond)
				_ = srv.Close()
				return 1
			}
		}
		select {}
	default:
		select {}
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestSupervisorDetectsCrashAndRestarts(t *testing.T) {
	state := t.TempDir() + "/crash-once"
	t.Setenv("FAKE_OC_MODE", "crash_once")
	t.Setenv("FAKE_OC_STATE", state)

	sup := NewSupervisor(SupervisorOptions{
		BinaryPath:       os.Args[0],
		Port:             freeTCPPort(t),
		HomeDir:          t.TempDir(),
		ReadyTimeout:     5 * time.Second,
		MaxRestarts:      3,
		RestartBaseDelay: 50 * time.Millisecond,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sup.Stop()

	deadline := time.Now().Add(6 * time.Second)
	sawDown := false
	for time.Now().Before(deadline) {
		st := sup.Status()
		if !st.Running || !st.Ready {
			sawDown = true
		}
		if sawDown && st.Running && st.Ready && st.Restarts >= 1 {
			if sup.Port() <= 0 {
				t.Fatal("expected live port after restart")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("OpenCode did not restart after crash: %+v", sup.Status())
}

func TestSupervisorCrashRestartLimit(t *testing.T) {
	t.Setenv("FAKE_OC_MODE", "crash")

	sup := NewSupervisor(SupervisorOptions{
		BinaryPath:       os.Args[0],
		Port:             freeTCPPort(t),
		HomeDir:          t.TempDir(),
		ReadyTimeout:     5 * time.Second,
		MaxRestarts:      2,
		RestartBaseDelay: 40 * time.Millisecond,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sup.Stop()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		st := sup.Status()
		if !st.Running && strings.Contains(st.LastError, "restart limit reached") {
			if sup.Port() != 0 {
				t.Fatalf("expected port cleared after crash limit, got %d", sup.Port())
			}
			if err := sup.Start(context.Background()); err != nil {
				t.Fatalf("explicit Start after limit should be allowed: %v", err)
			}
			sup.Stop()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("expected crash restart limit, got %+v", sup.Status())
}

func TestSupervisorStartAfterCrashClearsRunningFlag(t *testing.T) {
	t.Setenv("FAKE_OC_MODE", "crash")
	sup := NewSupervisor(SupervisorOptions{
		BinaryPath:       os.Args[0],
		Port:             freeTCPPort(t),
		HomeDir:          t.TempDir(),
		ReadyTimeout:     5 * time.Second,
		MaxRestarts:      1,
		RestartBaseDelay: 30 * time.Millisecond,
	})
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer sup.Stop()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		st := sup.Status()
		if !st.Running && st.LastError != "" {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("status stayed healthy after crash: %+v", sup.Status())
}
