package bridge

import (
	"strings"
	"sync"
	"testing"
	"time"

	"paragrav-desktop/internal/contracts"
)

func TestEventHubSSESubscribePublishAndScriptSink(t *testing.T) {
	var sinkMu sync.Mutex
	var scripts []string
	hub := NewEventHub(func(js string) {
		sinkMu.Lock()
		scripts = append(scripts, js)
		sinkMu.Unlock()
	})

	ch1, unsub1 := hub.Subscribe()
	ch2, unsub2 := hub.Subscribe()
	if hub.SubscriberCount() != 2 {
		t.Fatalf("expected 2 subscribers, got %d", hub.SubscriberCount())
	}

	// Verify all 26 canonical callbacks are registered in AllCallbacks.
	if len(AllCallbacks) != 26 {
		t.Fatalf("expected 26 canonical callbacks, got %d", len(AllCallbacks))
	}
	foundWinState, foundShortcut, foundAmbient := false, false, false
	foundCcQuota, foundXaiQuota, foundUsage := false, false, false
	foundChatGpt, foundClaude := false, false
	for _, cb := range AllCallbacks {
		if cb == CallbackChatGptLoginResult {
			foundChatGpt = true
		}
		if cb == CallbackClaudeLoginResult {
			foundClaude = true
		}
		if cb == CallbackWindowStateChanged {
			foundWinState = true
		}
		if cb == CallbackDesktopShortcut {
			foundShortcut = true
		}
		if cb == CallbackAmbientThemeChanged {
			foundAmbient = true
		}
		if cb == CallbackCommandCodeQuotaResult {
			foundCcQuota = true
		}
		if cb == CallbackXaiQuotaResult {
			foundXaiQuota = true
		}
		if cb == CallbackAiProfileUsageResult {
			foundUsage = true
		}
	}
	if !foundWinState || !foundShortcut || !foundAmbient || !foundCcQuota || !foundXaiQuota || !foundUsage || !foundChatGpt || !foundClaude {
		t.Fatalf("missing canonical callbacks in AllCallbacks: winState=%v shortcut=%v ambient=%v ccQuota=%v xaiQuota=%v usage=%v chatgpt=%v claude=%v", foundWinState, foundShortcut, foundAmbient, foundCcQuota, foundXaiQuota, foundUsage, foundChatGpt, foundClaude)
	}

	hub.PublishArgs(CallbackAiProfileTestResult, "req-1", map[string]any{
		"ok":    true,
		"label": "line\u2028sep\u2029</script>",
	})

	for idx, ch := range []<-chan contracts.BridgeEvent{ch1, ch2} {
		select {
		case ev := <-ch:
			if ev.Callback != CallbackAiProfileTestResult {
				t.Fatalf("sub %d: got callback %q", idx, ev.Callback)
			}
			if len(ev.Args) != 2 || ev.Args[0] != "req-1" {
				t.Fatalf("sub %d: unexpected args %#v", idx, ev.Args)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub %d timed out waiting for event", idx)
		}
	}

	sinkMu.Lock()
	if len(scripts) != 1 {
		t.Fatalf("expected 1 script emitted, got %d", len(scripts))
	}
	js := scripts[0]
	sinkMu.Unlock()

	if !strings.Contains(js, "window.__onAgAiProfileTestResult") {
		t.Fatalf("script missing callback name: %s", js)
	}
	if strings.Contains(js, "\u2028") || strings.Contains(js, "\u2029") || strings.Contains(js, "</script>") {
		t.Fatalf("script did not escape unsafe JS characters: %s", js)
	}

	// Idempotent unsubscribe closes channel cleanly.
	unsub1()
	unsub1()
	if hub.SubscriberCount() != 1 {
		t.Fatalf("expected 1 subscriber after unsub1, got %d", hub.SubscriberCount())
	}
	if _, open := <-ch1; open {
		t.Fatalf("expected ch1 to be closed after unsubscribe")
	}

	// Verify slow subscriber never blocks Publish when exceeding buffer size.
	for i := 0; i < defaultSubscriberBuffer+20; i++ {
		hub.PublishArgs(CallbackSystemThemeChanged)
	}
	unsub2()
	if hub.SubscriberCount() != 0 {
		t.Fatalf("expected 0 subscribers, got %d", hub.SubscriberCount())
	}
}

func TestFormatCallbackJSRejectsInvalidIdentifier(t *testing.T) {
	if _, err := FormatCallbackJS(contracts.BridgeEvent{Callback: "bad;alert(1)"}); err == nil {
		t.Fatalf("expected invalid callback identifier to fail")
	}
}

func TestNewDesktopCallbacksPublishCleanly(t *testing.T) {
	var sinkScripts []string
	hub := NewEventHub(func(js string) {
		sinkScripts = append(sinkScripts, js)
	})
	ch, unsub := hub.Subscribe()
	defer unsub()

	hub.PublishArgs(CallbackWindowStateChanged, contracts.WindowState{
		Maximized:      true,
		Fullscreen:     false,
		ZoomFactor:     1.25,
		NativeTitlebar: false,
		MinimizeToTray: true,
	})
	hub.PublishArgs(CallbackDesktopShortcut, "toggle-sidebar")

	ev1 := <-ch
	if ev1.Callback != CallbackWindowStateChanged || len(ev1.Args) != 1 {
		t.Fatalf("unexpected window state event: %#v", ev1)
	}
	ev2 := <-ch
	if ev2.Callback != CallbackDesktopShortcut || len(ev2.Args) != 1 || ev2.Args[0] != "toggle-sidebar" {
		t.Fatalf("unexpected desktop shortcut event: %#v", ev2)
	}
	if len(sinkScripts) != 2 ||
		!strings.Contains(sinkScripts[0], "window.__onAgWindowStateChanged") ||
		!strings.Contains(sinkScripts[1], "window.__agDesktopShortcut") {
		t.Fatalf("unexpected sink scripts: %#v", sinkScripts)
	}
}
