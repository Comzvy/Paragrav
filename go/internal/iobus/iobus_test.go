package iobus

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEnvelopeRoundtripAndValidation(t *testing.T) {
	ev, err := CreateEvent("agent.started", "hub", map[string]any{"agent_id": 42})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	raw, err := SerializeEvent(ev)
	if err != nil {
		t.Fatalf("SerializeEvent: %v", err)
	}
	dec, err := DeserializeEvent(raw)
	if err != nil {
		t.Fatalf("DeserializeEvent: %v", err)
	}
	if dec.Event != "agent.started" || dec.Source != "hub" {
		t.Fatalf("unexpected decoded envelope: %+v", dec)
	}

	if _, err := CreateEvent("", "src", nil); err == nil {
		t.Fatal("expected error for empty event type")
	}
	if _, err := DeserializeEvent(`{"event":"test"}`); err == nil {
		t.Fatal("expected error for incomplete envelope")
	}
}

func TestRouterWildcardsAndBrokerDispatch(t *testing.T) {
	router := NewSubscriberRouter("", false)
	router.Subscribe("core.*", []string{"out1.sh"})
	router.Subscribe("core.url.*", []string{"out2.sh"})
	router.Subscribe("*", []string{"out3.sh"})

	dest1 := router.GetDestinations("core.url.open")
	if strings.Join(dest1, ",") != "out1.sh,out2.sh,out3.sh" {
		t.Fatalf("dest1 = %v", dest1)
	}
	dest2 := router.GetDestinations("agent.task")
	if strings.Join(dest2, ",") != "out3.sh" {
		t.Fatalf("dest2 = %v", dest2)
	}

	broker := NewEventBroker("", "", time.Second)
	broker.UseBuiltins = false
	var received []string
	broker.RegisterHandler("agent.*", "rec", func(ev *Envelope) {
		received = append(received, ev.Event)
	})
	ev1, _ := CreateEvent("agent.started", "source", nil)
	ev2, _ := CreateEvent("system.boot", "source", nil)
	_, _ = broker.Publish(ev1, 0)
	_, _ = broker.Publish(ev2, 0)
	if strings.Join(received, ",") != "agent.started" {
		t.Fatalf("received = %v", received)
	}
}

func TestStreamSplitterAndFilters(t *testing.T) {
	broker := NewEventBroker("", "", time.Second)
	broker.UseBuiltins = false
	var mu sync.Mutex
	var events []*Envelope
	broker.RegisterHandler("*", "cap", func(ev *Envelope) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	input := strings.Join([]string{
		"Starting Paragrav core",
		"ANTIGRAVITY_OPEN_URL: https://accounts.google.com/o/oauth2/auth?client_id=123",
		"[task:start] 123 Initializing task",
		"[task:done] 123 Task complete",
		"[lse_compat] INIT: installing kernel SIGILL handler",
		"[lse_compat] SUCCESS: SIGILL handler active in Linux kernel",
		"[lse_compat] SKIP: CPU natively supports all emulated ARMv8.1-v8.4 features (skipping SIGILL handler)",
		"[lse_compat] FATAL: unhandled SIGILL at PC=0x1234 INSN=0x5678",
	}, "\n") + "\n"

	var out bytes.Buffer
	lines, emitted := ProcessStream(strings.NewReader(input), &out, broker, 0)
	if lines != 8 {
		t.Fatalf("lines = %d, want 8", lines)
	}
	if emitted != 4 {
		t.Fatalf("emitted = %d, want 4", emitted)
	}
	if out.String() != input {
		t.Fatal("tee output did not match input verbatim")
	}
	if len(events) != 4 || events[0].Event != "core.url.open" || events[1].Event != "agent.task.started" ||
		events[2].Event != "agent.task.completed" || events[3].Event != "system.error" {
		t.Fatalf("unexpected events: %+v", events)
	}

	if _, ok := FormatAlertJSON("[lse_compat] INIT: installing kernel SIGILL handler\n"); ok {
		t.Fatal("expected benign lse_compat boot message to be ignored")
	}
	encoded, ok := FormatAlertJSON("panic: unexpected \"quote\" \\ path\tline\n")
	if !ok {
		t.Fatal("expected panic line to produce alert")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(encoded), &parsed); err != nil || parsed["event"] != "system.error" {
		t.Fatalf("invalid alert JSON: %v / %s", err, encoded)
	}
}

func TestFifoFuseRedirectionAndUnixPipe(t *testing.T) {
	safe := GetSafePipePath("/storage/emulated/0/Documents/test_fuse.pipe")
	if strings.HasPrefix(filepath.ToSlash(safe), "/storage/") || !strings.HasSuffix(safe, "test_fuse.pipe") {
		t.Fatalf("FUSE path was not redirected: %q", safe)
	}

	if runtime.GOOS == "windows" {
		return
	}

	fifoPath := filepath.Join(t.TempDir(), "test.pipe")
	broker := NewEventBroker("", "", time.Second)
	broker.UseBuiltins = false
	var mu sync.Mutex
	var got []*Envelope
	broker.RegisterHandler("test.*", "cap", func(ev *Envelope) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan int, 1)
	go func() {
		n, _ := RunFifoListener(ctx, fifoPath, broker, 1)
		done <- n
	}()

	time.Sleep(100 * time.Millisecond)
	ev, _ := CreateEvent("test.nonblocking", "test_source", map[string]any{"msg": "ok"})
	raw, _ := SerializeEvent(ev)
	if !WriteFifoNonBlocking(fifoPath, raw) {
		t.Fatal("expected non-blocking FIFO write to succeed with active reader")
	}
	if n := <-done; n != 1 {
		t.Fatalf("listener read %d events, want 1", n)
	}
	if len(got) != 1 || got[0].Event != "test.nonblocking" {
		t.Fatalf("unexpected received events: %+v", got)
	}
}
