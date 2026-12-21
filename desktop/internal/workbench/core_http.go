package workbench

import (
	"net/http"
	"strings"

	"paragrav-desktop/internal/config"
)

// handleCoreDownload serves Paragrav Desktop's 1-click official Core
// downloader endpoints under /__paragrav_core/* on loopback with strict
// same-origin and constant-time X-Paragrav-Bridge-Token authentication.
func (s *Server) handleCoreDownload(w http.ResponseWriter, r *http.Request) {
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
			"error": "Unauthorized core downloader request",
		})
		return
	}
	if s.opts.CoreDownloader == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Core downloader service unavailable",
		})
		return
	}

	action := strings.TrimPrefix(r.URL.Path, "/__paragrav_core/")
	action = strings.TrimSuffix(action, "/")

	switch action {
	case "", "status":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.CoreDownloader.StatusJSON())
	case "download", "start":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.CoreDownloader.StartJSON())
	case "cancel":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.CoreDownloader.CancelJSON())
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Unknown core downloader endpoint"})
	}
}
