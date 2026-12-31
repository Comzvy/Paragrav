package workbench

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"paragrav-desktop/assets"
	"paragrav-desktop/internal/bridge"
	"paragrav-desktop/internal/config"
)

func TestBridgeRegistryFullParity132(t *testing.T) {
	disp := bridge.NewDispatcher(bridge.Options{
		Tokens: &config.SessionTokens{BridgeToken: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
	})
	dispMethods := disp.RegisteredMethods()
	if len(dispMethods) != 134 {
		t.Fatalf("expected 134 dispatcher methods, got %d", len(dispMethods))
	}

	httpMethods := make(map[string]string, len(noTokenBridgeMethods)+len(tokenGatedMethodMeta))
	for m := range noTokenBridgeMethods {
		httpMethods[m] = "no-token"
	}
	for m, meta := range tokenGatedMethodMeta {
		httpMethods[m] = meta.returnKind
	}
	if len(httpMethods) != 134 {
		t.Fatalf("expected 134 bridge_http methods (5 no-token + 129 token-gated), got %d", len(httpMethods))
	}

	jsSrc := string(assets.DesktopBridgeJS)
	jsSection := strings.SplitN(jsSrc, "var ALLOWED_CALLBACKS", 2)[0]
	re := regexp.MustCompile(`(?m)^\s*([A-Za-z0-9_]+):\s*\{[^}]*kind:\s*'(void|bool|string|json)'`)
	matches := re.FindAllStringSubmatch(jsSection, -1)
	jsMethods := make(map[string]string, len(matches))
	for _, m := range matches {
		jsMethods[m[1]] = m[2]
	}
	if len(jsMethods) != 134 {
		t.Fatalf("expected 134 desktop-bridge.js methods, got %d", len(jsMethods))
	}

	for _, name := range dispMethods {
		httpKind, inHTTP := httpMethods[name]
		if !inHTTP {
			t.Errorf("method %q missing in bridge_http.go", name)
			continue
		}
		jsKind, inJS := jsMethods[name]
		if !inJS {
			t.Errorf("method %q missing in desktop-bridge.js", name)
			continue
		}

		// Verify unauth returnKind & payload match dispatcher for token-gated methods.
		if !noTokenBridgeMethods[name] {
			meta := tokenGatedMethodMeta[name]
			res := disp.Dispatch(context.Background(), name, nil, "wrong-token")
			if res.ReturnKind != meta.returnKind {
				t.Errorf("method %q returnKind mismatch: dispatcher=%q bridge_http=%q", name, res.ReturnKind, meta.returnKind)
			}
			if res.ReturnKind != jsKind {
				t.Errorf("method %q returnKind mismatch: dispatcher=%q desktop-bridge.js=%q", name, res.ReturnKind, jsKind)
			}
			if res.Value != meta.unauthResult {
				t.Errorf("method %q unauthResult mismatch: dispatcher=%#v bridge_http=%#v", name, res.Value, meta.unauthResult)
			}
			_ = httpKind
		}
	}
}
