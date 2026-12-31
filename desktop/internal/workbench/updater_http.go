package workbench

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"paragrav-desktop/internal/config"
)

const maxUpdaterBodyBytes = 64 * 1024

// handleUpdates serves Paragrav Desktop's built-in GitHub Releases auto-update
// endpoints under /__paragrav_updates/* on loopback with strict same-origin and
// constant-time X-Paragrav-Bridge-Token authentication.
func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request) {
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
			"error": "Unauthorized updater request",
		})
		return
	}
	if s.opts.Updater == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "Updater service unavailable",
		})
		return
	}

	action := strings.TrimPrefix(r.URL.Path, "/__paragrav_updates/")
	action = strings.TrimSuffix(action, "/")

	switch action {
	case "", "status":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.Updater.StatusJSON())
	case "check":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.Updater.CheckJSON(r.Context()))
	case "prefs":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		rawBody, err := readUpdaterBody(w, r)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "Request body too large"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid request body"})
			return
		}
		if len(strings.TrimSpace(string(rawBody))) == 0 || !json.Valid(rawBody) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Malformed updater preferences JSON"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.Updater.UpdatePrefsJSON(string(rawBody)))
	case "download":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.Updater.DownloadJSON(r.Context()))
	case "apply":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		writeRawJSON(w, http.StatusOK, s.opts.Updater.ApplyJSON(r.Context()))
	case "restart":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		if restarter, ok := s.opts.Updater.(interface{ RestartToApply() error }); ok {
			if err := restarter.RestartToApply(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "error": "Automatic restart unavailable"})
	case "open-folder":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		if err := s.opts.Updater.OpenUpdateFolder(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "open-release":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
			return
		}
		kind := "release"
		if rawBody, err := readUpdaterBody(w, r); err == nil && len(strings.TrimSpace(string(rawBody))) > 0 {
			var req struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal(rawBody, &req) == nil && strings.EqualFold(strings.TrimSpace(req.Kind), "releases") {
				kind = "releases"
			}
		}
		if err := s.opts.Updater.OpenReleasePage(kind); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Unknown updater endpoint"})
	}
}

func readUpdaterBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpdaterBodyBytes)
	return io.ReadAll(r.Body)
}

func writeRawJSON(w http.ResponseWriter, status int, raw string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControlNoStore)
	w.WriteHeader(status)
	if strings.TrimSpace(raw) == "" {
		_, _ = w.Write([]byte(`{"ok":false,"error":"empty response"}`))
		return
	}
	_, _ = w.Write([]byte(raw))
}
