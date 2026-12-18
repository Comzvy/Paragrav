package bridge

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"paragrav-desktop/internal/config"
)

func setupBridgeTestPaths(t *testing.T) *config.Paths {
	t.Helper()
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	return paths
}

func TestGoogleAccountVaultIsolationAndLifecycle(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	vault := NewGoogleAccountVault(paths)

	// Placeholder {"token":null} must NOT count as a valid token.
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(`{"token":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.OAuthUnifiedSessionFile, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if vault.HasDiskToken() {
		t.Fatalf("placeholder token should not be treated as valid disk token")
	}

	// Write a valid unified OAuth token for account 1.
	token1 := `{"id_token_email":"alice@example.com","token":{"access_token":"ya29.secret_alice_tok","refresh_token":"1//refresh_alice"}}`
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(token1), 0o600); err != nil {
		t.Fatal(err)
	}
	if !vault.HasDiskToken() {
		t.Fatalf("expected HasDiskToken=true for valid unified token + session marker")
	}

	status1 := vault.GetAccountsStatusJSON(false)
	// Raw token secrets must NEVER leak into public status JSON.
	if strings.Contains(status1, "ya29.secret_alice_tok") || strings.Contains(status1, "1//refresh_alice") {
		t.Fatalf("GetAccountsStatusJSON leaked raw OAuth token: %s", status1)
	}
	var parsed1 struct {
		OK              bool             `json:"ok"`
		HasDiskToken    bool             `json:"hasDiskToken"`
		ActiveAccountID string           `json:"activeAccountId"`
		Accounts        []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(status1), &parsed1); err != nil || !parsed1.OK {
		t.Fatalf("invalid status JSON: %s (%v)", status1, err)
	}
	if len(parsed1.Accounts) != 1 || parsed1.Accounts[0]["email"] != "alice@example.com" {
		t.Fatalf("unexpected accounts: %#v", parsed1.Accounts)
	}
	aliceID := parsed1.ActiveAccountID

	// Verify vault file exists strictly inside isolated <GeminiDir>/agy-google-accounts.json.
	if _, err := os.Stat(paths.GoogleAccountsFile); err != nil {
		t.Fatalf("expected vault file at %s: %v", paths.GoogleAccountsFile, err)
	}

	// Update metadata & quota details for alice; stale update for bob must be ignored.
	vault.UpdateUserMetadata("bob@example.com", "Wrong Bob", "Pro", "99%", "")
	vault.UpdateUserMetadata(
		"alice@example.com",
		"Alice Dev",
		"Pro",
		"Claude 80%",
		`[{"label":"Claude Sonnet","family":"claude","remainingPercent":80,"resetTimeMs":0,"disabled":false}]`,
	)
	statusMeta := vault.GetAccountsStatusJSON(true)
	if !strings.Contains(statusMeta, `"displayName":"Alice Dev"`) || strings.Contains(statusMeta, "Wrong Bob") {
		t.Fatalf("metadata sync mismatch: %s", statusMeta)
	}
	if !strings.Contains(statusMeta, `"claudeHasQuota":true`) {
		t.Fatalf("expected claudeHasQuota=true: %s", statusMeta)
	}

	// Begin add-account flow deletes disk tokens and sets pendingAddAccount=true.
	beginRes, needRestart := vault.BeginAddAccount(false)
	if !needRestart || !strings.Contains(beginRes, `"pendingAddAccount":true`) {
		t.Fatalf("BeginAddAccount unexpected: restart=%v res=%s", needRestart, beginRes)
	}
	if vault.HasDiskToken() {
		t.Fatalf("BeginAddAccount should delete disk token files")
	}

	// Simulate second account login completing on disk.
	token2 := `{"id_token_email":"bob@example.com","token":{"access_token":"ya29.secret_bob_tok","refresh_token":"1//refresh_bob"}}`
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(token2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.OAuthUnifiedSessionFile, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	status2 := vault.GetAccountsStatusJSON(false)
	var parsed2 struct {
		PendingAddAccount bool             `json:"pendingAddAccount"`
		ActiveAccountID   string           `json:"activeAccountId"`
		Accounts          []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(status2), &parsed2); err != nil {
		t.Fatal(err)
	}
	if parsed2.PendingAddAccount || len(parsed2.Accounts) != 2 {
		t.Fatalf("expected 2 accounts and pendingAddAccount=false, got %s", status2)
	}
	bobID := parsed2.ActiveAccountID

	// Move bob priority up (-1), disable alice, reset cooldown, update settings.
	prioRes := vault.MoveAccountPriority(bobID, -1, false)
	var prioParsed struct {
		Accounts []struct {
			ID       string `json:"id"`
			Priority int    `json:"priority"`
		} `json:"accounts"`
	}
	_ = json.Unmarshal([]byte(prioRes), &prioParsed)
	if len(prioParsed.Accounts) != 2 || prioParsed.Accounts[0].ID != bobID {
		t.Fatalf("expected bob moved to priority 0, got %#v", prioParsed.Accounts)
	}

	enRes := vault.SetAccountEnabled(aliceID, false, false)
	if !strings.Contains(enRes, `"enabled":false`) {
		t.Fatalf("expected disabled account in %s", enRes)
	}
	setRes := vault.UpdateSettings(true, 900, false)
	if !strings.Contains(setRes, `"defaultCooldownSeconds":900`) || !strings.Contains(setRes, `"autoSwitchEnabled":false`) {
		t.Fatalf("unexpected settings response: %s", setRes)
	}

	// Switch back to alice and verify disk token swapped cleanly.
	swRes, switched, swRestart := vault.SwitchToAccount(aliceID, "Manual switch", false, false)
	if !switched || !swRestart || !strings.Contains(swRes, `"switched":true`) {
		t.Fatalf("SwitchToAccount failed: switched=%v restart=%v res=%s", switched, swRestart, swRes)
	}
	diskBytes, err := os.ReadFile(paths.OAuthUnifiedTokenFile)
	if err != nil || !strings.Contains(string(diskBytes), "alice@example.com") {
		t.Fatalf("expected alice token written to disk, got %q (%v)", string(diskBytes), err)
	}

	// Enter local BYOK mode preserves vaulted accounts while clearing disk tokens.
	if !vault.EnterLocalByokMode() || vault.HasDiskToken() {
		t.Fatalf("EnterLocalByokMode should clear disk token")
	}

	// ResumeOrAddAccount restores remembered account without fresh login.
	resumed, resRestart := vault.ResumeOrAddAccount(false)
	if !resRestart || !strings.Contains(resumed, `"switched":true`) || !vault.HasDiskToken() {
		t.Fatalf("ResumeOrAddAccount failed: restart=%v res=%s", resRestart, resumed)
	}

	// Remove active account rotates to remaining account.
	rmRes, rmRestart := vault.RemoveAccount(aliceID, false)
	var rmParsed struct {
		ActiveAccountID string `json:"activeAccountId"`
		Accounts        []struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(rmRes), &rmParsed); err != nil {
		t.Fatalf("unmarshal RemoveAccount: %v", err)
	}
	if !rmRestart || len(rmParsed.Accounts) != 1 || rmParsed.Accounts[0].Email != "bob@example.com" || rmParsed.ActiveAccountID != bobID {
		t.Fatalf("RemoveAccount unexpected: restart=%v parsed=%+v res=%s", rmRestart, rmParsed, rmRes)
	}

	// Reload from disk in a fresh vault instance to confirm persistence.
	reloaded := NewGoogleAccountVault(paths)
	reloadedStatus := reloaded.GetAccountsStatusJSON(false)
	if !strings.Contains(reloadedStatus, "bob@example.com") || strings.Contains(reloadedStatus, "ya29.secret_bob_tok") {
		t.Fatalf("reloaded vault mismatch: %s", reloadedStatus)
	}
}

func TestGoogleAccountVaultObserveCoreLogLineAndPendingUnifiedSync(t *testing.T) {
	paths := setupBridgeTestPaths(t)
	vault := NewGoogleAccountVault(paths)

	res, restart := vault.BeginAddAccount(false)
	if !restart || !strings.Contains(res, `"pendingAddAccount":true`) {
		t.Fatalf("BeginAddAccount failed: %v %s", restart, res)
	}

	// Simulate Windows language_server writing unified token file (without companion session marker yet).
	tok := `{"id_token_email":"carol@example.com","token":{"access_token":"ya29.carol_secret"}}`
	if err := os.WriteFile(paths.OAuthUnifiedTokenFile, []byte(tok), 0o600); err != nil {
		t.Fatal(err)
	}

	vault.ObserveCoreLogLine("INFO [auth] Auth succeeded for standalone user")
	if vault.IsPendingAddAccount() {
		t.Fatalf("expected ObserveCoreLogLine('Auth succeeded') to clear pendingAddAccount")
	}
	if !vault.HasDiskToken() {
		t.Fatalf("expected unified session marker ensured and HasDiskToken=true")
	}
	status := vault.GetAccountsStatusJSON(false)
	if !strings.Contains(status, "carol@example.com") || strings.Contains(status, "ya29.carol_secret") {
		t.Fatalf("unexpected status after ObserveCoreLogLine: %s", status)
	}
}
