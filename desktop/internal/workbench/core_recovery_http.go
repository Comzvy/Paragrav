package workbench

import (
	"net/http"

	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
)

// CoreRecoveryResponse is the JSON payload for GET /__paragrav_core_recovery.
// It exposes truthful core liveness plus redacted recent logs for the desktop
// recovery overlay after an unexpected language_server exit.
type CoreRecoveryResponse struct {
	OK                bool                   `json:"ok"`
	Mode              contracts.CoreMode     `json:"mode"`
	Running           bool                   `json:"running"`
	Ready             bool                   `json:"ready"`
	Restarting        bool                   `json:"restarting"`
	RecoveryExhausted bool                   `json:"recoveryExhausted"`
	RestartAttempt    int                    `json:"restartAttempt,omitempty"`
	LastError         string                 `json:"lastError,omitempty"`
	Logs              []contracts.LogEntry   `json:"logs"`
}

func (s *Server) handleCoreRecovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Method not allowed"})
		return
	}
	if !s.hasUISession(r) && !config.ConstantTimeEqual(s.bridgeToken(), r.Header.Get("X-Paragrav-Bridge-Token")) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Workbench session required"})
		return
	}

	resp := CoreRecoveryResponse{
		OK:   true,
		Mode: s.effectiveMode(),
		Logs: []contracts.LogEntry{},
	}
	if s.opts.Core != nil {
		st := s.opts.Core.Status()
		resp.Mode = st.Mode
		resp.Running = st.Running
		resp.Ready = st.Ready
		resp.Restarting = st.Restarting
		resp.RecoveryExhausted = st.RecoveryExhausted
		resp.RestartAttempt = st.RestartAttempt
		resp.LastError = st.LastError
		if logs := s.opts.Core.RecentLogs(80); len(logs) > 0 {
			resp.Logs = logs
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
