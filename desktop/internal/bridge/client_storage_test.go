package bridge

import (
	"context"
	"encoding/json"
	"testing"

	"paragrav-desktop/internal/config"
)

func rawJSONArg(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func TestClientStorageBridgeParityAndPersistence(t *testing.T) {
	dir := t.TempDir()
	paths := &config.Paths{ConfigDir: dir}
	tokens := &config.SessionTokens{
		BridgeToken:   "tok-secret",
		GatewayToken:  "gw-secret",
		CSRFToken:     "csrf-secret",
		HubAuthSecret: "hub-secret",
	}

	d1 := NewDispatcher(Options{Paths: paths, Tokens: tokens})

	// Unauthorized calls must be rejected.
	res := d1.Dispatch(context.Background(), "getClientStorageItems", []json.RawMessage{rawJSONArg("wrong")}, "")
	if res.OK || res.Value != "{}" {
		t.Fatalf("expected unauthorized getClientStorageItems to fail with {}, got %+v", res)
	}
	res = d1.Dispatch(context.Background(), "updateClientStorageItems", []json.RawMessage{rawJSONArg("wrong"), rawJSONArg(`{"k":"v"}`)}, "")
	if res.OK || res.Value != false {
		t.Fatalf("expected unauthorized updateClientStorageItems to fail with false, got %+v", res)
	}

	// Authorized update should store strings, ignore non-strings, and delete null keys.
	updatePayload := `{"agy_model_mode_presets_v1":"{\"fast\":{\"model\":\"m1\"}}","num":123,"to_delete":"x"}`
	res = d1.Dispatch(context.Background(), "updateClientStorageItems", []json.RawMessage{rawJSONArg("tok-secret"), rawJSONArg(updatePayload)}, "")
	if !res.OK || res.Value != true {
		t.Fatalf("updateClientStorageItems failed: %+v", res)
	}

	res = d1.Dispatch(context.Background(), "updateClientStorageItems", []json.RawMessage{rawJSONArg("tok-secret"), rawJSONArg(`{"to_delete":null}`)}, "")
	if !res.OK || res.Value != true {
		t.Fatalf("delete updateClientStorageItems failed: %+v", res)
	}

	// Fresh dispatcher instance should reload persisted client-storage.json.
	d2 := NewDispatcher(Options{Paths: paths, Tokens: tokens})
	res = d2.Dispatch(context.Background(), "getClientStorageItems", []json.RawMessage{rawJSONArg("tok-secret")}, "")
	if !res.OK {
		t.Fatalf("getClientStorageItems failed: %+v", res)
	}
	gotStr, _ := res.Value.(string)
	var got map[string]string
	if err := json.Unmarshal([]byte(gotStr), &got); err != nil {
		t.Fatalf("invalid JSON from getClientStorageItems (%q): %v", gotStr, err)
	}
	if got["agy_model_mode_presets_v1"] != `{"fast":{"model":"m1"}}` {
		t.Fatalf("unexpected persisted value: %+v", got)
	}
	if _, exists := got["to_delete"]; exists {
		t.Fatalf("expected null key to be deleted, got: %+v", got)
	}
	if _, exists := got["num"]; exists {
		t.Fatalf("expected non-string key to be ignored, got: %+v", got)
	}
}
