// Package bridge implements Paragrav Desktop's 132-method window.Android bridge
// dispatcher, Google OAuth multi-account vault, Remote Desktop preferences store,
// and thread-safe native-to-JS SSE / ExecuteScript EventHub.
package bridge

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"paragrav-desktop/internal/contracts"
)

// All 26 canonical native-to-JS callback names expected on window by web/src/**.
const (
	CallbackDirectoryPicked              = "__onDirectoryPicked"
	CallbackSystemThemeChanged           = "__agOnSystemThemeChanged"
	CallbackAiProfileTestResult          = "__onAgAiProfileTestResult"
	CallbackAiProfileUsageResult         = "__onAgAiProfileUsageResult"
	CallbackAiProfileSwitched            = "__onAgAiProfileSwitched"
	CallbackCommandCodeLoginResult       = "__onAgCommandCodeLoginResult"
	CallbackCommandCodeQuotaResult       = "__onAgCommandCodeQuotaResult"
	CallbackOpenCodeLoginResult          = "__onAgOpenCodeLoginResult"
	CallbackXaiLoginResult               = "__onAgXaiLoginResult"
	CallbackXaiQuotaResult               = "__onAgXaiQuotaResult"
	CallbackChatGptLoginResult           = "__onAgChatGptLoginResult"
	CallbackClaudeLoginResult            = "__onAgClaudeLoginResult"
	CallbackLocalLlmEvent                = "__onAgLocalLlmEvent"
	CallbackLocalLlmSearchResult         = "__onAgLocalLlmSearchResult"
	CallbackLocalLlmFilesResult          = "__onAgLocalLlmFilesResult"
	CallbackLocalLlmScanResult           = "__onAgLocalLlmScanResult"
	CallbackCatalogueEvent               = "__onAgCatalogueEvent"
	CallbackRemoteInstancesResult        = "__onAgRemoteInstancesResult"
	CallbackRemoteConnectResult          = "__onAgRemoteConnectResult"
	CallbackWorkspaceState               = "__onAgWorkspaceState"
	CallbackVoiceEvent                   = "__onAgVoiceEvent"
	CallbackNotificationClick            = "__onAgNotificationClick"
	CallbackNotificationPermissionResult = "__onAgNotificationPermissionResult"
	CallbackWindowStateChanged           = "__onAgWindowStateChanged"
	CallbackDesktopShortcut              = "__agDesktopShortcut"
	CallbackAmbientThemeChanged          = "__onAgAmbientThemeChanged"
)

// AllCallbacks lists all 26 canonical native-to-JS callback names.
var AllCallbacks = []string{
	CallbackDirectoryPicked,
	CallbackSystemThemeChanged,
	CallbackAiProfileTestResult,
	CallbackAiProfileUsageResult,
	CallbackAiProfileSwitched,
	CallbackCommandCodeLoginResult,
	CallbackCommandCodeQuotaResult,
	CallbackOpenCodeLoginResult,
	CallbackXaiLoginResult,
	CallbackXaiQuotaResult,
	CallbackChatGptLoginResult,
	CallbackClaudeLoginResult,
	CallbackLocalLlmEvent,
	CallbackLocalLlmSearchResult,
	CallbackLocalLlmFilesResult,
	CallbackLocalLlmScanResult,
	CallbackCatalogueEvent,
	CallbackRemoteInstancesResult,
	CallbackRemoteConnectResult,
	CallbackWorkspaceState,
	CallbackVoiceEvent,
	CallbackNotificationClick,
	CallbackNotificationPermissionResult,
	CallbackWindowStateChanged,
	CallbackDesktopShortcut,
	CallbackAmbientThemeChanged,
}

const defaultSubscriberBuffer = 64

var validCallbackNameRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]{0,127}$`)

// EventHub is a thread-safe SSE subscriber registry and optional WebView2
// ExecuteScript fan-out hub implementing contracts.EventPublisher.
type EventHub struct {
	mu          sync.RWMutex
	nextID      uint64
	eventSeq    atomic.Uint64
	subscribers map[uint64]chan contracts.BridgeEvent
	scriptSink  func(js string)
}

var _ contracts.EventPublisher = (*EventHub)(nil)

// NewEventHub creates an EventHub with an optional ScriptSink (for WebView2 ExecuteScript).
func NewEventHub(scriptSink func(js string)) *EventHub {
	return &EventHub{
		subscribers: make(map[uint64]chan contracts.BridgeEvent),
		scriptSink:  scriptSink,
	}
}

// SetScriptSink attaches or replaces the optional WebView2 ExecuteScript sink.
func (h *EventHub) SetScriptSink(fn func(js string)) {
	h.mu.Lock()
	h.scriptSink = fn
	h.mu.Unlock()
}

// SubscriberCount returns the number of active SSE subscribers.
func (h *EventHub) SubscriberCount() int {
	h.mu.RLock()
	n := len(h.subscribers)
	h.mu.RUnlock()
	return n
}

// Subscribe registers a new event channel and returns an idempotent unsubscribe closure.
func (h *EventHub) Subscribe() (<-chan contracts.BridgeEvent, func()) {
	ch := make(chan contracts.BridgeEvent, defaultSubscriberBuffer)
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.subscribers[id] = ch
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if existing, ok := h.subscribers[id]; ok {
				delete(h.subscribers, id)
				close(existing)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

// Publish fans out ev to all SSE subscribers (non-blocking if a slow subscriber
// fills its buffer) and invokes the optional ScriptSink with safe JS.
func (h *EventHub) Publish(ev contracts.BridgeEvent) {
	if h == nil || strings.TrimSpace(ev.Callback) == "" {
		return
	}
	if ev.EventID == 0 {
		ev.EventID = h.eventSeq.Add(1)
	}

	h.mu.RLock()
	sink := h.scriptSink
	for _, ch := range h.subscribers {
		select {
		case ch <- ev:
		default:
			// Drop oldest event to keep SSE subscribers fresh without blocking producers.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
	h.mu.RUnlock()

	if sink != nil {
		if script, err := FormatCallbackJS(ev); err == nil && script != "" {
			sink(script)
		}
	}
}

// PublishArgs is a convenience helper wrapping Publish(BridgeEvent{Callback, Args}).
func (h *EventHub) PublishArgs(callback string, args ...any) {
	h.Publish(contracts.BridgeEvent{
		Callback: callback,
		Args:     args,
	})
}

// FormatCallbackJS renders a safe WebView2 ExecuteScript call invoking
// window.<callback>(...args), escaping U+2028, U+2029, and </ sequences.
func FormatCallbackJS(ev contracts.BridgeEvent) (string, error) {
	cb := strings.TrimSpace(ev.Callback)
	if !validCallbackNameRe.MatchString(cb) {
		return "", fmt.Errorf("invalid callback identifier: %q", cb)
	}
	encodedArgs := make([]string, 0, len(ev.Args))
	for _, arg := range ev.Args {
		b, err := json.Marshal(arg)
		if err != nil {
			return "", fmt.Errorf("marshal arg for %s: %w", cb, err)
		}
		encodedArgs = append(encodedArgs, EscapeJSONForEvalJS(string(b)))
	}
	directCall := fmt.Sprintf(
		"window.%s && typeof window.%s === 'function' && window.%s(%s);",
		cb, cb, cb, strings.Join(encodedArgs, ", "),
	)
	if ev.EventID == 0 {
		return directCall, nil
	}
	evPayload, err := json.Marshal(ev)
	if err != nil {
		return directCall, nil
	}
	return fmt.Sprintf(
		"(window.__agDesktopBridge && typeof window.__agDesktopBridge.dispatchEvent === 'function' ? window.__agDesktopBridge.dispatchEvent(%s) : (%s));",
		EscapeJSONForEvalJS(string(evPayload)),
		strings.TrimSuffix(directCall, ";"),
	), nil
}

// EscapeJSONForEvalJS escapes JSON text for safe embedding inside WebView ExecuteScript.
func EscapeJSONForEvalJS(jsonPayload string) string {
	s := strings.TrimSpace(jsonPayload)
	if s == "" {
		return "{}"
	}
	s = strings.ReplaceAll(s, "\u2028", `\u2028`)
	s = strings.ReplaceAll(s, "\u2029", `\u2029`)
	s = strings.ReplaceAll(s, "</", `<\/`)
	return s
}

// parseJSONObjectArg converts a JSON string (e.g. returned by Gateway/LocalAI)
// into a json.RawMessage value suitable for BridgeEvent.Args so both SSE and
// ExecuteScript pass a JS object rather than a double-encoded JSON string.
func parseJSONObjectArg(rawJSON string) json.RawMessage {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	return json.RawMessage(`{"ok":false,"error":"Empty response"}`)
}
