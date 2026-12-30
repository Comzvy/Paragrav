package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"paragrav-desktop/internal/config"
)

const (
	googleSchemaVersion         = 1
	googleDefaultCooldownSec    = 1800
	googleMinCooldownSec        = 60
	googleMaxCooldownSec        = 86400
	googleMaxSwitchEvents       = 15
	googleStatusHealthy         = "healthy"
	googleStatusExhausted       = "exhausted"
	googleStatusAuthError       = "auth_error"
	maxOAuthTokenScanBytes      = 64 * 1024
)

// ModelQuota represents per-model quota state attached to a Google account.
type ModelQuota struct {
	Label            string `json:"label"`
	Family           string `json:"family"`
	RemainingPercent int    `json:"remainingPercent"`
	ResetTimeMs      int64  `json:"resetTimeMs"`
	Disabled         bool   `json:"disabled"`
}

// AccountEntry is a vaulted Google OAuth account record persisted in agy-google-accounts.json.
type AccountEntry struct {
	ID               string       `json:"id"`
	Email            string       `json:"email"`
	DisplayName      string       `json:"displayName"`
	PlanName         string       `json:"planName"`
	QuotaSummary     string       `json:"quotaSummary"`
	TokenJSON        string       `json:"tokenJson"`
	Enabled          bool         `json:"enabled"`
	Priority         int          `json:"priority"`
	Status           string       `json:"status"`
	CooldownUntilMs  int64        `json:"cooldownUntilMs"`
	ExhaustedModel   string       `json:"exhaustedModel"`
	LastError        string       `json:"lastError"`
	AddedAtMs        int64        `json:"addedAtMs"`
	LastUsedAtMs     int64        `json:"lastUsedAtMs"`
	QuotaUpdatedAtMs int64        `json:"quotaUpdatedAtMs"`
	QuotaModels      []ModelQuota `json:"quotaModels"`
}

// AccountSwitchEvent records a manual or automatic Google account switch.
type AccountSwitchEvent struct {
	TimestampMs int64  `json:"timestampMs"`
	FromID      string `json:"fromId"`
	FromEmail   string `json:"fromEmail"`
	ToID        string `json:"toId"`
	ToEmail     string `json:"toEmail"`
	Reason      string `json:"reason"`
	Automatic   bool   `json:"automatic"`
}

// PoolState is the on-disk vault schema for <GeminiDir>/agy-google-accounts.json.
type PoolState struct {
	SchemaVersion          int                  `json:"schemaVersion"`
	AutoSwitchEnabled      bool                 `json:"autoSwitchEnabled"`
	DefaultCooldownSeconds int                  `json:"defaultCooldownSeconds"`
	ActiveAccountID        string               `json:"activeAccountId"`
	PendingAddAccount      bool                 `json:"pendingAddAccount"`
	PreviousAccountID      string               `json:"previousAccountId"`
	LastAutoSwitchAtMs     int64                `json:"lastAutoSwitchAtMs"`
	Accounts               []*AccountEntry      `json:"accounts"`
	RecentSwitches         []AccountSwitchEvent `json:"recentSwitches"`
}

// GoogleAccountVault manages isolated Google OAuth accounts under paths.GeminiDir.
type GoogleAccountVault struct {
	paths *config.Paths
	mu    sync.Mutex
	state *PoolState
}

// NewGoogleAccountVault creates a vault scoped strictly to paths.GeminiDir.
func NewGoogleAccountVault(paths *config.Paths) *GoogleAccountVault {
	return &GoogleAccountVault{paths: paths}
}

// HasDiskToken reports whether a valid (non-placeholder) Google OAuth token
// exists on disk under paths.GeminiDir.
func (v *GoogleAccountVault) HasDiskToken() bool {
	if v == nil || v.paths == nil {
		return false
	}
	return v.activeDiskTokenFile() != ""
}

// IsPendingAddAccount reports whether an add-account OAuth flow is currently pending.
func (v *GoogleAccountVault) IsPendingAddAccount() bool {
	if v == nil || v.paths == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.loadStateLocked().PendingAddAccount
}

// ClearPendingAddAccount clears a pending add-account flag without touching tokens.
func (v *GoogleAccountVault) ClearPendingAddAccount() {
	if v == nil || v.paths == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	if st.PendingAddAccount {
		st.PendingAddAccount = false
		v.saveStateLocked(st)
	}
}

// SyncDiskToken imports/refreshes the active disk OAuth token into the vault.
func (v *GoogleAccountVault) SyncDiskToken() {
	if v == nil || v.paths == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, time.Now().UnixMilli())
}

// ObserveCoreLogLine inspects language_server stdout/stderr lines and immediately
// vaults the newly persisted OAuth token when login succeeds.
func (v *GoogleAccountVault) ObserveCoreLogLine(line string) {
	if v == nil || line == "" {
		return
	}
	if strings.Contains(line, "Auth succeeded") {
		v.SyncDiskToken()
	}
}

// GetAccountsStatusJSON returns the safe public status JSON (never exposing tokenJson).
func (v *GoogleAccountVault) GetAccountsStatusJSON(byokEnabled bool) string {
	if v == nil || v.paths == nil {
		return `{"ok":false,"error":"vault unavailable"}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, now)
	return marshalSafePublicPoolJSON(st, now, v.activeDiskTokenFile() != "", byokEnabled)
}

// BeginAddAccount snapshots the active account, removes disk OAuth token files
// without calling authLogout, and marks pendingAddAccount=true so core restart
// opens a clean Google login flow.
func (v *GoogleAccountVault) BeginAddAccount(byokEnabled bool) (string, bool) {
	if v == nil || v.paths == nil {
		return `{"ok":false,"error":"vault unavailable"}`, false
	}
	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, now)
	if active := strings.TrimSpace(st.ActiveAccountID); active != "" {
		st.PreviousAccountID = active
	}
	st.PendingAddAccount = true
	v.saveStateLocked(st)
	v.deleteDiskTokenFilesLocked()
	out := marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
	v.mu.Unlock()
	return out, true
}

// ResumeOrAddAccount switches back to the best saved Google account without fresh
// OAuth login, or starts BeginAddAccount when no valid saved account exists.
func (v *GoogleAccountVault) ResumeOrAddAccount(byokEnabled bool) (string, bool) {
	if v == nil || v.paths == nil {
		return `{"ok":false,"switched":false,"error":"vault unavailable"}`, false
	}
	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, now)
	target := selectRestoreAccount(st, now)
	targetID := ""
	if target != nil && IsValidOAuthTokenJSON(target.TokenJSON) {
		targetID = target.ID
	}
	v.mu.Unlock()

	if targetID != "" {
		res, _, needRestart := v.SwitchToAccount(targetID, "Resumed saved Google account", false, byokEnabled)
		return res, needRestart
	}
	return v.BeginAddAccount(byokEnabled)
}

// CancelAddAccount cancels a pending add-account flow and restores the previous account token.
func (v *GoogleAccountVault) CancelAddAccount(byokEnabled bool) (string, bool) {
	if v == nil || v.paths == nil {
		return `{"ok":false,"error":"vault unavailable"}`, false
	}
	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	wasPending := st.PendingAddAccount
	st.PendingAddAccount = false

	target := findAccountByID(st, st.PreviousAccountID)
	if target == nil || !IsValidOAuthTokenJSON(target.TokenJSON) {
		target = findAccountByID(st, st.ActiveAccountID)
	}
	if (target == nil || !IsValidOAuthTokenJSON(target.TokenJSON)) && len(st.Accounts) > 0 {
		target = st.Accounts[0]
	}
	st.PreviousAccountID = ""

	restored := false
	if target != nil && IsValidOAuthTokenJSON(target.TokenJSON) {
		if v.writeDiskTokenLocked(target.TokenJSON) {
			st.ActiveAccountID = target.ID
			target.LastUsedAtMs = now
			restored = true
		}
	}
	v.saveStateLocked(st)
	out := marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
	v.mu.Unlock()
	return out, restored || wasPending
}

// EnterLocalByokMode snapshots the active account, clears active session token files
// (keeping saved accounts in the vault), and returns true.
func (v *GoogleAccountVault) EnterLocalByokMode() bool {
	if v == nil || v.paths == nil {
		return false
	}
	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, now)
	if active := strings.TrimSpace(st.ActiveAccountID); active != "" {
		st.PreviousAccountID = active
	}
	st.ActiveAccountID = ""
	st.PendingAddAccount = false
	v.saveStateLocked(st)
	v.deleteDiskTokenFilesLocked()
	v.mu.Unlock()
	return true
}

// SwitchToAccount writes target's OAuth token atomically to disk and updates vault state.
func (v *GoogleAccountVault) SwitchToAccount(accountID, reason string, automatic, byokEnabled bool) (string, bool, bool) {
	if v == nil || v.paths == nil {
		return `{"ok":false,"switched":false,"error":"vault unavailable"}`, false, false
	}
	trimmedID := strings.TrimSpace(accountID)
	if trimmedID == "" {
		return `{"ok":false,"switched":false,"error":"invalid accountId"}`, false, false
	}

	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	v.syncActiveTokenLocked(st, now)

	switched := false
	errMsg := ""
	activeEmail := ""
	activeDisplayName := ""

	target := findAccountByID(st, trimmedID)
	if target == nil || !IsValidOAuthTokenJSON(target.TokenJSON) {
		errMsg = "Target Google account not found or missing token"
	} else {
		current := findAccountByID(st, st.ActiveAccountID)
		if v.writeDiskTokenLocked(target.TokenJSON) {
			fromID := ""
			fromEmail := ""
			if current != nil {
				fromID = current.ID
				fromEmail = current.Email
			}
			st.ActiveAccountID = target.ID
			st.PendingAddAccount = false
			st.PreviousAccountID = ""
			target.LastUsedAtMs = now
			if automatic {
				st.LastAutoSwitchAtMs = now
			}
			if reason == "" {
				if automatic {
					reason = "Quota exhausted"
				} else {
					reason = "Manual switch"
				}
			}
			recordSwitchEvent(st, AccountSwitchEvent{
				TimestampMs: now,
				FromID:      fromID,
				FromEmail:   fromEmail,
				ToID:        target.ID,
				ToEmail:     target.Email,
				Reason:      reason,
				Automatic:   automatic,
			})
			v.saveStateLocked(st)
			switched = true
			activeEmail = target.Email
			activeDisplayName = target.DisplayName
		} else {
			errMsg = "Failed to write OAuth token file"
		}
	}

	pub := buildSafePublicPoolMap(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
	v.mu.Unlock()

	pub["switched"] = switched
	pub["seamless"] = false
	if switched {
		pub["activeEmail"] = activeEmail
		pub["activeDisplayName"] = activeDisplayName
	}
	if errMsg != "" {
		pub["error"] = errMsg
		pub["ok"] = false
	}
	b, err := json.Marshal(pub)
	if err != nil {
		return `{"ok":false,"switched":false,"seamless":false}`, switched, switched
	}
	return string(b), switched, switched
}

// RemoveAccount removes an account from the vault, rotating to the next healthy account if active.
func (v *GoogleAccountVault) RemoveAccount(accountID string, byokEnabled bool) (string, bool) {
	if v == nil || v.paths == nil {
		return `{"ok":false}`, false
	}
	id := strings.TrimSpace(accountID)
	if id == "" {
		return `{"ok":false}`, false
	}
	v.mu.Lock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	wasActive := id == st.ActiveAccountID
	needRestart := false

	removedIdx := -1
	for i, e := range st.Accounts {
		if e.ID == id {
			removedIdx = i
			break
		}
	}
	if removedIdx >= 0 {
		st.Accounts = append(st.Accounts[:removedIdx], st.Accounts[removedIdx+1:]...)
		renumberPriorities(st)
		if wasActive {
			st.ActiveAccountID = ""
			var replacement *AccountEntry
			for _, cand := range st.Accounts {
				if cand.Enabled && IsValidOAuthTokenJSON(cand.TokenJSON) && !isInCooldown(cand, now) {
					replacement = cand
					break
				}
			}
			if replacement == nil {
				for _, cand := range st.Accounts {
					if cand.Enabled {
						replacement = cand
						break
					}
				}
			}
			if replacement == nil && len(st.Accounts) > 0 {
				replacement = st.Accounts[0]
			}
			if replacement != nil && v.writeDiskTokenLocked(replacement.TokenJSON) {
				st.ActiveAccountID = replacement.ID
				replacement.LastUsedAtMs = now
				needRestart = true
			} else {
				v.deleteDiskTokenFilesLocked()
				needRestart = true
			}
		}
		v.saveStateLocked(st)
	}
	out := marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
	v.mu.Unlock()
	return out, needRestart
}

// SetAccountEnabled enables or disables an account in the vault.
func (v *GoogleAccountVault) SetAccountEnabled(accountID string, enabled, byokEnabled bool) string {
	if v == nil || v.paths == nil || strings.TrimSpace(accountID) == "" {
		return `{"ok":false}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	if entry := findAccountByID(st, strings.TrimSpace(accountID)); entry != nil {
		entry.Enabled = enabled
		v.saveStateLocked(st)
	}
	return marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
}

// MoveAccountPriority shifts an account up (delta < 0) or down (delta > 0) in priority order.
func (v *GoogleAccountVault) MoveAccountPriority(accountID string, delta int, byokEnabled bool) string {
	if v == nil || v.paths == nil {
		return `{"ok":false}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	trimmedID := strings.TrimSpace(accountID)
	if trimmedID != "" && delta != 0 {
		renumberPriorities(st)
		idx := -1
		for i, e := range st.Accounts {
			if e.ID == trimmedID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			step := 1
			if delta < 0 {
				step = -1
			}
			targetIdx := idx + step
			if targetIdx >= 0 && targetIdx < len(st.Accounts) {
				st.Accounts[idx].Priority, st.Accounts[targetIdx].Priority = st.Accounts[targetIdx].Priority, st.Accounts[idx].Priority
				renumberPriorities(st)
				v.saveStateLocked(st)
			}
		}
	}
	return marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
}

// ResetAccountCooldown clears cooldown and error status for one account (or all when accountID is blank).
func (v *GoogleAccountVault) ResetAccountCooldown(accountID string, byokEnabled bool) string {
	if v == nil || v.paths == nil {
		return `{"ok":false}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	targetID := strings.TrimSpace(accountID)
	for _, entry := range st.Accounts {
		if targetID == "" || targetID == entry.ID {
			entry.Status = googleStatusHealthy
			entry.CooldownUntilMs = 0
			entry.ExhaustedModel = ""
			entry.LastError = ""
		}
	}
	v.saveStateLocked(st)
	return marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
}

// UpdateSettings updates defaultCooldownSeconds (keeping autoSwitchEnabled=false per Android parity).
func (v *GoogleAccountVault) UpdateSettings(_ bool, defaultCooldownSeconds int, byokEnabled bool) string {
	if v == nil || v.paths == nil {
		return `{"ok":false,"error":"vault unavailable"}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.loadStateLocked()
	st.AutoSwitchEnabled = false
	st.DefaultCooldownSeconds = clampGoogleCooldownSeconds(defaultCooldownSeconds)
	v.saveStateLocked(st)
	return marshalSafePublicPoolJSON(st, time.Now().UnixMilli(), v.activeDiskTokenFile() != "", byokEnabled)
}

// ReportQuotaExhausted returns current status with switched=false (auto-switch disabled per Android parity).
func (v *GoogleAccountVault) ReportQuotaExhausted(_, _, _ string, byokEnabled bool) string {
	if v == nil || v.paths == nil {
		return `{"ok":false,"switched":false}`
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	pub := buildSafePublicPoolMap(st, now, v.activeDiskTokenFile() != "", byokEnabled)
	pub["switched"] = false
	pub["claudeHasQuota"] = false
	pub["reason"] = "Auto-switch disabled"
	b, err := json.Marshal(pub)
	if err != nil {
		return `{"ok":true,"switched":false,"claudeHasQuota":false,"reason":"Auto-switch disabled"}`
	}
	return string(b)
}

// UpdateUserMetadata updates display/plan/quota metadata for the active account,
// rejecting stale updates belonging to a different email.
func (v *GoogleAccountVault) UpdateUserMetadata(email, displayName, planName, quotaSummary, quotaModelsJSON string) {
	if v == nil || v.paths == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().UnixMilli()
	st := v.loadStateLocked()
	target := resolveActiveMetadataTarget(st, email)
	if target == nil {
		return
	}
	changed := false
	if em := strings.TrimSpace(email); em != "" && target.Email == "" {
		target.Email = em
		changed = true
	}
	if dn := strings.TrimSpace(displayName); dn != "" && dn != target.DisplayName {
		target.DisplayName = dn
		changed = true
	}
	if pn := strings.TrimSpace(planName); pn != "" && pn != target.PlanName {
		target.PlanName = pn
		changed = true
	}
	if qs := strings.TrimSpace(quotaSummary); qs != "" && qs != target.QuotaSummary {
		target.QuotaSummary = qs
		changed = true
	}
	if qm := strings.TrimSpace(quotaModelsJSON); qm != "" {
		var rawArr []map[string]any
		if err := json.Unmarshal([]byte(qm), &rawArr); err == nil {
			parsed := make([]ModelQuota, 0, len(rawArr))
			for _, mo := range rawArr {
				lbl, _ := mo["label"].(string)
				lbl = strings.TrimSpace(lbl)
				if lbl == "" {
					continue
				}
				fam, _ := mo["family"].(string)
				fam = strings.ToLower(strings.TrimSpace(fam))
				if fam == "" {
					fam = detectModelFamily(lbl)
				}
				remPct := -1
				if v, ok := mo["remainingPercent"].(float64); ok {
					remPct = int(v)
				}
				var resetMs int64
				if v, ok := mo["resetTimeMs"].(float64); ok {
					resetMs = int64(v)
				}
				disabled, _ := mo["disabled"].(bool)
				parsed = append(parsed, ModelQuota{
					Label:            lbl,
					Family:           fam,
					RemainingPercent: remPct,
					ResetTimeMs:      resetMs,
					Disabled:         disabled,
				})
			}
			if !areQuotaModelsEqual(target.QuotaModels, parsed) {
				target.QuotaModels = parsed
				changed = true
			}
			target.QuotaUpdatedAtMs = now
			if target.Status == googleStatusExhausted && (hasRemainingClaudeQuota(target, now) || hasAnyModelAvailable(target, now)) {
				target.Status = googleStatusHealthy
				target.CooldownUntilMs = 0
				target.ExhaustedModel = ""
				target.LastError = ""
				changed = true
			}
		}
	}
	if changed {
		v.saveStateLocked(st)
	}
}

// ---------------------------------------------------------------------------
// Internal Vault & Disk Token Helpers
// ---------------------------------------------------------------------------

func (v *GoogleAccountVault) loadStateLocked() *PoolState {
	if v.state != nil {
		return v.state
	}
	fresh := &PoolState{
		SchemaVersion:          googleSchemaVersion,
		AutoSwitchEnabled:      false,
		DefaultCooldownSeconds: googleDefaultCooldownSec,
		Accounts:               []*AccountEntry{},
		RecentSwitches:         []AccountSwitchEvent{},
	}
	raw, err := os.ReadFile(v.paths.GoogleAccountsFile)
	if err == nil && strings.TrimSpace(string(raw)) != "" {
		var parsed PoolState
		if json.Unmarshal(raw, &parsed) == nil {
			parsed.SchemaVersion = googleSchemaVersion
			parsed.AutoSwitchEnabled = false
			parsed.DefaultCooldownSeconds = clampGoogleCooldownSeconds(parsed.DefaultCooldownSeconds)
			validAccts := make([]*AccountEntry, 0, len(parsed.Accounts))
			for _, e := range parsed.Accounts {
				if e == nil || strings.TrimSpace(e.ID) == "" || !IsValidOAuthTokenJSON(e.TokenJSON) {
					continue
				}
				if e.Status == "" {
					e.Status = googleStatusHealthy
				}
				if e.QuotaModels == nil {
					e.QuotaModels = []ModelQuota{}
				}
				validAccts = append(validAccts, e)
			}
			parsed.Accounts = validAccts
			if parsed.RecentSwitches == nil {
				parsed.RecentSwitches = []AccountSwitchEvent{}
			}
			if len(parsed.RecentSwitches) > googleMaxSwitchEvents {
				parsed.RecentSwitches = parsed.RecentSwitches[:googleMaxSwitchEvents]
			}
			renumberPriorities(&parsed)
			v.state = &parsed
			return v.state
		}
	}
	v.state = fresh
	return v.state
}

func (v *GoogleAccountVault) saveStateLocked(st *PoolState) {
	v.state = st
	if v.paths == nil || v.paths.GoogleAccountsFile == "" {
		return
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	_ = config.WriteSecretFileAtomic(v.paths.GoogleAccountsFile, data)
}

func (v *GoogleAccountVault) syncActiveTokenLocked(st *PoolState, nowMs int64) {
	if st.PendingAddAccount && v.paths != nil &&
		hasValidTokenFile(v.paths.OAuthUnifiedTokenFile) &&
		!fileExists(v.paths.OAuthUnifiedSessionFile) {
		// Windows language_server may persist the unified token before/without creating
		// the companion session marker; create it so future launches recognize the token.
		_ = config.WriteSecretFileAtomic(v.paths.OAuthUnifiedSessionFile, []byte{})
	}
	diskToken := v.readDiskTokenLocked()
	if diskToken == "" || !IsValidOAuthTokenJSON(diskToken) {
		return
	}
	wasPending := st.PendingAddAccount
	if !wasPending && st.ActiveAccountID != "" {
		if active := findAccountByID(st, st.ActiveAccountID); active != nil &&
			active.TokenJSON == diskToken &&
			active.Status != googleStatusAuthError {
			return
		}
	}
	entry := upsertAccountToken(st, diskToken, nowMs, true)
	if entry == nil {
		return
	}
	if wasPending {
		st.PendingAddAccount = false
		st.PreviousAccountID = ""
	}
	v.saveStateLocked(st)
}

func (v *GoogleAccountVault) activeDiskTokenFile() string {
	if v.paths == nil {
		return ""
	}
	if hasValidTokenFile(v.paths.OAuthUnifiedTokenFile) && fileExists(v.paths.OAuthUnifiedSessionFile) {
		return v.paths.OAuthUnifiedTokenFile
	}
	if hasValidTokenFile(v.paths.OAuthLegacyTokenFile) {
		return v.paths.OAuthLegacyTokenFile
	}
	return ""
}

func (v *GoogleAccountVault) readDiskTokenLocked() string {
	f := v.activeDiskTokenFile()
	if f == "" {
		return ""
	}
	raw, err := os.ReadFile(f)
	if err != nil || len(raw) == 0 || len(raw) > maxOAuthTokenScanBytes {
		return ""
	}
	s := string(raw)
	if !IsValidOAuthTokenJSON(s) {
		return ""
	}
	return s
}

func (v *GoogleAccountVault) writeDiskTokenLocked(tokenJSON string) bool {
	if !IsValidOAuthTokenJSON(tokenJSON) || v.paths == nil {
		return false
	}
	if err := config.WriteSecretFileAtomic(v.paths.OAuthUnifiedTokenFile, []byte(tokenJSON)); err != nil {
		return false
	}
	if err := config.WriteSecretFileAtomic(v.paths.OAuthUnifiedSessionFile, []byte{}); err != nil {
		_ = os.Remove(v.paths.OAuthUnifiedTokenFile)
		return false
	}
	if fileExists(v.paths.OAuthLegacyTokenFile) {
		if err := os.Remove(v.paths.OAuthLegacyTokenFile); err != nil {
			_ = config.WriteSecretFileAtomic(v.paths.OAuthLegacyTokenFile, []byte(tokenJSON))
		}
	}
	return true
}

func (v *GoogleAccountVault) deleteDiskTokenFilesLocked() {
	if v.paths == nil {
		return
	}
	for _, f := range []string{
		v.paths.OAuthUnifiedTokenFile,
		v.paths.OAuthUnifiedSessionFile,
		v.paths.OAuthLegacyTokenFile,
	} {
		if f != "" {
			_ = os.Remove(f)
		}
	}
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func hasValidTokenFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxOAuthTokenScanBytes {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return false
	}
	return IsValidOAuthTokenJSON(string(raw))
}

// IsValidOAuthTokenJSON returns true when rawJSON contains a non-null "token"
// object with a non-empty "access_token" or "refresh_token".
func IsValidOAuthTokenJSON(rawJSON string) bool {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil || root == nil {
		return false
	}
	tokObj, ok := root["token"].(map[string]any)
	if !ok || tokObj == nil {
		return false
	}
	access, _ := tokObj["access_token"].(string)
	refresh, _ := tokObj["refresh_token"].(string)
	return strings.TrimSpace(access) != "" || strings.TrimSpace(refresh) != ""
}

func extractEmailFromTokenJSON(rawJSON string) string {
	var root map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &root); err != nil || root == nil {
		return ""
	}
	if s, ok := root["id_token_email"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if s, ok := root["email"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if tokObj, ok := root["token"].(map[string]any); ok && tokObj != nil {
		if s, ok := tokObj["id_token_email"].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		if s, ok := tokObj["email"].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func makeAccountID(seed string) string {
	norm := strings.ToLower(strings.TrimSpace(seed))
	if norm == "" {
		norm = "unknown"
	}
	sum := sha256.Sum256([]byte(norm))
	return "acct_" + hex.EncodeToString(sum[:])[:12]
}

func upsertAccountToken(st *PoolState, rawTokenJSON string, nowMs int64, makeActive bool) *AccountEntry {
	if st == nil || !IsValidOAuthTokenJSON(rawTokenJSON) {
		return nil
	}
	email := extractEmailFromTokenJSON(rawTokenJSON)
	id := ""
	if email != "" {
		id = makeAccountID(email)
	} else {
		id = makeAccountID(strings.TrimSpace(rawTokenJSON))
	}

	var target *AccountEntry
	for _, entry := range st.Accounts {
		if email != "" && strings.EqualFold(email, entry.Email) {
			target = entry
			break
		}
		if entry.ID == id {
			target = entry
			break
		}
	}
	if target == nil {
		target = &AccountEntry{
			ID:          id,
			Email:       email,
			Enabled:     true,
			Priority:    len(st.Accounts),
			Status:      googleStatusHealthy,
			AddedAtMs:   nowMs,
			QuotaModels: []ModelQuota{},
		}
		st.Accounts = append(st.Accounts, target)
	} else {
		if email != "" {
			target.Email = email
		}
		if target.AddedAtMs <= 0 {
			target.AddedAtMs = nowMs
		}
	}
	target.TokenJSON = rawTokenJSON
	if target.Status == googleStatusAuthError {
		target.Status = googleStatusHealthy
		target.LastError = ""
		target.CooldownUntilMs = 0
	}
	if makeActive || st.ActiveAccountID == "" {
		st.ActiveAccountID = target.ID
		target.LastUsedAtMs = nowMs
	}
	renumberPriorities(st)
	return target
}

func renumberPriorities(st *PoolState) {
	if st == nil {
		return
	}
	sort.SliceStable(st.Accounts, func(i, j int) bool {
		return st.Accounts[i].Priority < st.Accounts[j].Priority
	})
	for i := range st.Accounts {
		st.Accounts[i].Priority = i
	}
}

func findAccountByID(st *PoolState, accountID string) *AccountEntry {
	if st == nil || strings.TrimSpace(accountID) == "" {
		return nil
	}
	for _, e := range st.Accounts {
		if e.ID == accountID {
			return e
		}
	}
	return nil
}

func resolveActiveMetadataTarget(st *PoolState, email string) *AccountEntry {
	if st == nil {
		return nil
	}
	active := findAccountByID(st, st.ActiveAccountID)
	if active == nil {
		return nil
	}
	trimmed := strings.TrimSpace(email)
	if trimmed != "" {
		if active.Email != "" {
			if !strings.EqualFold(trimmed, active.Email) {
				return nil
			}
		} else {
			for _, e := range st.Accounts {
				if e != active && strings.EqualFold(trimmed, e.Email) {
					return nil
				}
			}
		}
	}
	return active
}

func selectRestoreAccount(st *PoolState, nowMs int64) *AccountEntry {
	if st == nil {
		return nil
	}
	if active := findAccountByID(st, st.ActiveAccountID); active != nil && IsValidOAuthTokenJSON(active.TokenJSON) {
		return active
	}
	if prev := findAccountByID(st, st.PreviousAccountID); prev != nil && IsValidOAuthTokenJSON(prev.TokenJSON) {
		return prev
	}
	var mostRecent *AccountEntry
	for _, e := range st.Accounts {
		if !e.Enabled || !IsValidOAuthTokenJSON(e.TokenJSON) {
			continue
		}
		if mostRecent == nil || e.LastUsedAtMs > mostRecent.LastUsedAtMs {
			mostRecent = e
		}
	}
	if mostRecent != nil {
		return mostRecent
	}
	for _, e := range st.Accounts {
		if e.Enabled && IsValidOAuthTokenJSON(e.TokenJSON) && !isInCooldown(e, nowMs) {
			return e
		}
	}
	for _, e := range st.Accounts {
		if IsValidOAuthTokenJSON(e.TokenJSON) {
			return e
		}
	}
	return nil
}

func recordSwitchEvent(st *PoolState, ev AccountSwitchEvent) {
	st.RecentSwitches = append([]AccountSwitchEvent{ev}, st.RecentSwitches...)
	if len(st.RecentSwitches) > googleMaxSwitchEvents {
		st.RecentSwitches = st.RecentSwitches[:googleMaxSwitchEvents]
	}
}

func clampGoogleCooldownSeconds(sec int) int {
	if sec <= 0 {
		return googleDefaultCooldownSec
	}
	if sec < googleMinCooldownSec {
		return googleMinCooldownSec
	}
	if sec > googleMaxCooldownSec {
		return googleMaxCooldownSec
	}
	return sec
}

func isInCooldown(e *AccountEntry, nowMs int64) bool {
	if e == nil || e.CooldownUntilMs <= 0 {
		return false
	}
	if nowMs >= e.CooldownUntilMs {
		e.CooldownUntilMs = 0
		e.ExhaustedModel = ""
		if e.Status == googleStatusExhausted {
			e.Status = googleStatusHealthy
			e.LastError = ""
		}
		return false
	}
	return true
}

func detectModelFamily(label string) string {
	low := strings.ToLower(label)
	switch {
	case strings.Contains(low, "claude"):
		return "claude"
	case strings.Contains(low, "gemini"):
		return "gemini"
	default:
		return "other"
	}
}

func isModelAvailable(m ModelQuota, nowMs int64) bool {
	if m.Disabled {
		return false
	}
	if m.RemainingPercent > 0 {
		return true
	}
	return m.RemainingPercent == 0 && m.ResetTimeMs > 0 && m.ResetTimeMs <= nowMs
}

func hasRemainingClaudeQuota(e *AccountEntry, nowMs int64) bool {
	if e == nil || len(e.QuotaModels) == 0 {
		return false
	}
	for _, m := range e.QuotaModels {
		if m.Family == "claude" && isModelAvailable(m, nowMs) {
			return true
		}
	}
	return false
}

func maxClaudeRemainingPercent(e *AccountEntry, nowMs int64) int {
	if e == nil || len(e.QuotaModels) == 0 {
		return -1
	}
	best := -1
	saw := false
	for _, m := range e.QuotaModels {
		if m.Family != "claude" {
			continue
		}
		saw = true
		pct := m.RemainingPercent
		if pct == 0 && m.ResetTimeMs > 0 && m.ResetTimeMs <= nowMs {
			pct = 100
		}
		if pct > best {
			best = pct
		}
	}
	if !saw {
		return -1
	}
	return best
}

func hasAnyModelAvailable(e *AccountEntry, nowMs int64) bool {
	if e == nil {
		return false
	}
	if len(e.QuotaModels) == 0 {
		return true
	}
	for _, m := range e.QuotaModels {
		if isModelAvailable(m, nowMs) {
			return true
		}
	}
	return false
}

func areQuotaModelsEqual(a, b []ModelQuota) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func buildSafePublicPoolMap(st *PoolState, nowMs int64, hasDiskToken, byokEnabled bool) map[string]any {
	accts := make([]map[string]any, 0, len(st.Accounts))
	for _, e := range st.Accounts {
		inCd := isInCooldown(e, nowMs)
		allExhausted := len(e.QuotaModels) > 0 && !hasAnyModelAvailable(e, nowMs)
		remMs := int64(0)
		if inCd && e.CooldownUntilMs > nowMs {
			remMs = e.CooldownUntilMs - nowMs
		}
		status := googleStatusHealthy
		switch {
		case inCd || allExhausted:
			status = googleStatusExhausted
		case e.Status == googleStatusAuthError:
			status = googleStatusAuthError
		}
		exhModel := ""
		cdUntil := int64(0)
		if inCd {
			exhModel = e.ExhaustedModel
			cdUntil = e.CooldownUntilMs
		}

		qms := make([]map[string]any, 0, len(e.QuotaModels))
		for _, m := range e.QuotaModels {
			pct := m.RemainingPercent
			resetMs := m.ResetTimeMs
			if pct == 0 && resetMs > 0 && resetMs <= nowMs {
				pct = 100
				resetMs = 0
			}
			resetRem := int64(0)
			if resetMs > nowMs {
				resetRem = resetMs - nowMs
			}
			qms = append(qms, map[string]any{
				"label":            m.Label,
				"family":           m.Family,
				"remainingPercent": pct,
				"resetTimeMs":      resetMs,
				"resetRemainingMs": resetRem,
				"disabled":         m.Disabled,
			})
		}

		accts = append(accts, map[string]any{
			"id":                  e.ID,
			"email":               e.Email,
			"displayName":         e.DisplayName,
			"planName":            e.PlanName,
			"quotaSummary":        e.QuotaSummary,
			"enabled":             e.Enabled,
			"priority":            e.Priority,
			"active":              e.ID == st.ActiveAccountID,
			"allModelsExhausted":  allExhausted,
			"status":              status,
			"inCooldown":          inCd,
			"cooldownUntilMs":     cdUntil,
			"cooldownRemainingMs": remMs,
			"exhaustedModel":      exhModel,
			"lastError":           e.LastError,
			"addedAtMs":           e.AddedAtMs,
			"lastUsedAtMs":        e.LastUsedAtMs,
			"quotaUpdatedAtMs":    e.QuotaUpdatedAtMs,
			"claudeHasQuota":      hasRemainingClaudeQuota(e, nowMs),
			"claudeMaxPercent":    maxClaudeRemainingPercent(e, nowMs),
			"quotaModels":         qms,
		})
	}

	switches := st.RecentSwitches
	if switches == nil {
		switches = []AccountSwitchEvent{}
	}

	return map[string]any{
		"ok":                     true,
		"nowMs":                  nowMs,
		"hasDiskToken":           hasDiskToken,
		"byokEnabled":            byokEnabled,
		"autoSwitchEnabled":      st.AutoSwitchEnabled,
		"defaultCooldownSeconds": clampGoogleCooldownSeconds(st.DefaultCooldownSeconds),
		"activeAccountId":        st.ActiveAccountID,
		"pendingAddAccount":      st.PendingAddAccount,
		"previousAccountId":      st.PreviousAccountID,
		"accounts":               accts,
		"recentSwitches":         switches,
	}
}

func marshalSafePublicPoolJSON(st *PoolState, nowMs int64, hasDiskToken, byokEnabled bool) string {
	b, err := json.Marshal(buildSafePublicPoolMap(st, nowMs, hasDiskToken, byokEnabled))
	if err != nil {
		return `{"ok":false,"error":"failed to serialize google accounts"}`
	}
	return string(b)
}
