package workbench

import (
	"net/http"
	"strings"

	"paragrav-desktop/internal/config"
)

// handleRemoteTunnel serves Paragrav Desktop's opt-in Cloudflare Quick Tunnel
// and Tailscale Serve auto-detection endpoints under /__paragrav_remote_tunnel/*
// on loopback with strict same-origin and constant-time X-Paragrav-Bridge-Token auth.
func (s *Server) handleRemoteTunnel(w http.ResponseWriter, r *http.Request) {
	if !s.isAllowedOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "Forbidden origin",
		})
		return
	}
	headerToken := r.Header.Get("X-Paragrav-Bridge-Token")
	if !config.ConstantTimeEqual(s.bridgeToken(), headerToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"ok":    false,
			"error": "Unauthorized remote tunnel request",
		})
		return
	}
	if s.opts.RemoteTunnel == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Remote tunnel service unavailable",
		})
		return
	}

	action := strings.TrimPrefix(r.URL.Path, "/__paragrav_remote_tunnel/")
	action = strings.TrimSuffix(action, "/")

	switch action {
	case "", "status":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.RemoteTunnel.StatusJSON(r.Context()))
	case "detect":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.RemoteTunnel.DetectJSON(r.Context()))
	case "start":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.RemoteTunnel.StartJSON(r.Context()))
	case "stop":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.RemoteTunnel.StopJSON())
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Unknown remote tunnel endpoint"})
	}
}
