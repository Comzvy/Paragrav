package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

type fakeEngineCore struct {
	starts int
	stops  int
}

func (f *fakeEngineCore) Start(context.Context) error {
	f.starts++
	return nil
}

func (f *fakeEngineCore) Stop() error {
	f.stops++
	return nil
}

func (f *fakeEngineCore) Status() contracts.CoreStatus {
	return contracts.CoreStatus{Mode: contracts.CoreModeStandalone}
}

func writeFakeOpenCodeBinary(t *testing.T, dir, body string) string {
	t.Helper()
	name := "opencode.exe"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestSwitchToOpenCodeUsesHomeDirAndSavesAfterStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("python fake binary is for non-Windows unit tests")
	}
	dataDir := t.TempDir()
	homeDir := filepath.Join(dataDir, "home")
	installDir := filepath.Join(dataDir, "engines", "opencode")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeOpenCodeBinary(t, installDir, `#!/usr/bin/env python3
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
port = 0
args = sys.argv[1:]
for i, a in enumerate(args):
    if a == "--port" and i + 1 < len(args):
        port = int(args[i + 1])
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"healthy":true}')
    def log_message(self, *args):
        return
HTTPServer(("127.0.0.1", port), H).serve_forever()
`)

	prefs, err := config.LoadPrefsStore(filepath.Join(dataDir, "prefs.json"))
	if err != nil {
		t.Fatal(err)
	}
	core := &fakeEngineCore{}
	sw := &openCodeEngineSwitcher{
		prefs:        prefs,
		coreSup:      core,
		ocInstallDir: installDir,
		homeDir:      homeDir,
		ocPort:       freePort(t),
		ctx:          context.Background(),
	}
	if err := sw.SwitchEngine("opencode"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	defer sw.StopOpenCode()
	if prefs.Get().ActiveEngineOrDefault() != "opencode" {
		t.Fatalf("expected engine saved after successful start, got %q", prefs.Get().ActiveEngine)
	}
	if sw.ocSup == nil {
		t.Fatal("expected live supervisor")
	}
	if got := sw.ocSup.HomeDir(); got != homeDir {
		t.Fatalf("HomeDir = %q, want %q", got, homeDir)
	}
	wrong := filepath.Dir(dataDir)
	if sw.ocSup.HomeDir() == wrong {
		t.Fatalf("HomeDir used parent of data dir %q", wrong)
	}
	if sw.OpenCode() == nil || sw.OpenCode().Port() <= 0 {
		t.Fatal("workbench getter should see the live supervisor")
	}
	if core.stops < 1 {
		t.Fatal("expected core to stop before OpenCode start")
	}
}

func TestSwitchToOpenCodeRollsBackWhenStartFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("python fake binary is for non-Windows unit tests")
	}
	dataDir := t.TempDir()
	homeDir := filepath.Join(dataDir, "home")
	installDir := filepath.Join(dataDir, "engines", "opencode")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeOpenCodeBinary(t, installDir, "#!/bin/sh\nexit 1\n")

	prefs, err := config.LoadPrefsStore(filepath.Join(dataDir, "prefs.json"))
	if err != nil {
		t.Fatal(err)
	}
	core := &fakeEngineCore{}
	sw := &openCodeEngineSwitcher{
		prefs:        prefs,
		coreSup:      core,
		ocInstallDir: installDir,
		homeDir:      homeDir,
		ocPort:       freePort(t),
		ctx:          context.Background(),
	}
	err = sw.SwitchEngine("opencode")
	if err == nil {
		sw.StopOpenCode()
		t.Fatal("expected start failure")
	}
	if prefs.Get().ActiveEngineOrDefault() != "antigravity" {
		t.Fatalf("engine choice saved before successful start: %q", prefs.Get().ActiveEngine)
	}
	if core.starts < 1 {
		t.Fatal("expected core restart after OpenCode start failure")
	}
	if core.stops < 1 {
		t.Fatal("expected core stop before failed OpenCode start")
	}
	_ = fmt.Sprintf("%v", err)
	_ = time.Second
}
