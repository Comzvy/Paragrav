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

func TestEnvelopeNoHTMLEscapeAndNullRejection(t *testing.T) {
	ev, err := CreateEvent("core.url.open", "splitter", map[string]any{"url": "https://example.com/a?x=1&y=2"})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	raw, err := SerializeEvent(ev)
	if err != nil {
		t.Fatalf("SerializeEvent: %v", err)
	}
	if strings.Contains(raw, `\u0026`) || !strings.Contains(raw, "x=1&y=2") {
		t.Fatalf("SerializeEvent escaped HTML characters: %s", raw)
	}
	for _, bad := range []string{
		`{"event":"x","timestamp":null,"source":"s","data":{}}`,
		`{"event":"x","timestamp":1,"source":null,"data":{}}`,
		`{"event":"x","timestamp":1,"source":"s","data":null}`,
	} {
		if _, err := DeserializeEvent(bad); err == nil {
			t.Fatalf("expected error for null required field in %s", bad)
		}
	}
}

func TestRouterConcurrencyAndNilRouterPublish(t *testing.T) {
	r := NewSubscriberRouter("", false)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				r.Subscribe("core.*", []string{"a.sh", "b.sh"})
				_ = r.GetDestinations("core.url.open")
			}
		}(i)
	}
	wg.Wait()

	broker := &EventBroker{UseBuiltins: false}
	ev, _ := CreateEvent("core.ping", "test", nil)
	if _, err := broker.Publish(ev, time.Second); err != nil {
		t.Fatalf("Publish with nil Router returned error: %v", err)
	}
}

func TestProcessStreamOversizedLineAndNilInput(t *testing.T) {
	if lines, emitted := ProcessStream(nil, nil, nil, 0); lines != 0 || emitted != 0 {
		t.Fatalf("nil input: got (%d, %d), want (0, 0)", lines, emitted)
	}

	bigLine := strings.Repeat("A", maxFilterLineBytes+4096) + "\n"
	input := bigLine + "ANTIGRAVITY_OPEN_URL: https://example.com/ok?a=1&b=2\n"
	broker := NewEventBroker("", "", time.Second)
	broker.UseBuiltins = false
	var got []*Envelope
	broker.RegisterHandler("*", "cap", func(ev *Envelope) {
		got = append(got, ev)
	})
	var out bytes.Buffer
	lines, emitted := ProcessStream(strings.NewReader(input), &out, broker, 0)
	if lines != 2 || emitted != 1 {
		t.Fatalf("got lines=%d emitted=%d, want 2, 1", lines, emitted)
	}
	if out.String() != input {
		t.Fatalf("oversized tee output mismatch: len=%d want=%d", out.Len(), len(input))
	}
	if len(got) != 1 || got[0].Data["url"] != "https://example.com/ok?a=1&b=2" {
		t.Fatalf("unexpected captured events: %+v", got)
	}
}
