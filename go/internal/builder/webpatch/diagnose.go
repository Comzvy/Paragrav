package webpatch

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// NamedPatch binds a canonical patch identifier to its transformation function.
type NamedPatch struct {
	Name  string
	Apply func(string) (string, bool)
}

// CanonicalMainPatches returns the single authoritative ordered list of main.js patches
// shared by PatchMainContent and DiagnoseMainContent so both paths can never drift.
func CanonicalMainPatches() []NamedPatch {
	return []NamedPatch{
		{Name: "PatchAppearance", Apply: PatchAppearance},
		{Name: "PatchTouchHapticsSetting", Apply: PatchTouchHapticsSetting},
		{Name: "PatchKeepScreenOnSetting", Apply: PatchKeepScreenOnSetting},
		{Name: "PatchVoiceInput", Apply: PatchVoiceInput},
		{Name: "PatchOnboardingLayout", Apply: PatchOnboardingLayout},
		{Name: "PatchMcpPluginsFallback", Apply: PatchMcpPluginsFallback},
		{Name: "PatchVoiceModeWorklet", Apply: PatchVoiceModeWorklet},
		{Name: "PatchRemoteProjectsStartup", Apply: PatchRemoteProjectsStartup},
		{Name: "PatchAgentStreamResync", Apply: PatchAgentStreamResync},
		{Name: "PatchOlderMessagesResume", Apply: PatchOlderMessagesResume},
		{Name: "PatchComposerPlusButton", Apply: PatchComposerPlusButton},
		{Name: "PatchDefaultProjectDir", Apply: PatchDefaultProjectDir},
		{Name: "PatchMobileProjectSettings", Apply: PatchMobileProjectSettings},
		{Name: "PatchRemoteAvatarSpacer", Apply: PatchRemoteAvatarSpacer},
		{Name: "PatchRemoteControlBoot", Apply: PatchRemoteControlBoot},
		{Name: "PatchGoogleAccountsHooks", Apply: PatchGoogleAccountsHooks},
		{Name: "PatchDesktopPortraitUX", Apply: PatchDesktopPortraitUX},
		{Name: "PatchCustomizationsStoreBridge", Apply: PatchCustomizationsStoreBridge},
		{Name: "PatchExternalFileOpen", Apply: PatchExternalFileOpen},
		{Name: "PatchTerminalNotFound", Apply: PatchTerminalNotFound},
		{Name: "PatchHybridModels", Apply: PatchHybridModels},
		{Name: "PatchHybridOrchestrator", Apply: PatchHybridOrchestrator},
		{Name: "PatchSideQuestionInsert", Apply: PatchSideQuestionInsert},
		{Name: "PatchDesktopSwipe", Apply: PatchDesktopSwipe},
		{Name: "PatchSettingsMenuSwipe", Apply: PatchSettingsMenuSwipe},
		{Name: "PatchTerminalMobile", Apply: PatchTerminalMobile},
		{Name: "PatchContextQuotaIndicator", Apply: PatchContextQuotaIndicator},
		{Name: "PatchAgentNotifications", Apply: PatchAgentNotifications},
		{Name: "PatchOverviewBrowserLauncher", Apply: PatchOverviewBrowserLauncher},
		{Name: "PatchI18nCatalogPath", Apply: PatchI18nCatalogPath},
		{Name: "PatchDefaultPreferences", Apply: PatchDefaultPreferences},
		{Name: "PatchParagravBranding", Apply: PatchParagravBranding},
		{Name: "PatchDisableOpenInNewTab", Apply: PatchDisableOpenInNewTab},
		{Name: "PatchEmbeddedSettingsScreens", Apply: PatchEmbeddedSettingsScreens},
		{Name: "PatchAmbientGlassTheme", Apply: PatchAmbientGlassTheme},
		{Name: "PatchUpstreamThemeModeBridge", Apply: PatchUpstreamThemeModeBridge},
		{Name: "PatchOverlayScrollbarClipping", Apply: PatchOverlayScrollbarClipping},
		{Name: "PatchTokenRateIndicator", Apply: PatchTokenRateIndicator},
		{Name: "PatchAutoTitleDisplay", Apply: PatchAutoTitleDisplay},
	}
}

// PatchStepReport summarizes one patch module execution in DiagnoseMainContent.
type PatchStepReport struct {
	Name       string `json:"name"`
	Modified   bool   `json:"modified"`
	Panic      string `json:"panic,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

// DiagnoseReport is the complete non-fail-fast upstream compatibility report for web/main.js.
type DiagnoseReport struct {
	OK                   bool              `json:"ok"`
	InputBytes           int               `json:"input_bytes"`
	OutputBytes          int               `json:"output_bytes"`
	TotalPatches         int               `json:"total_patches"`
	ModifiedPatches      int               `json:"modified_patches"`
	PanickedPatches      int               `json:"panicked_patches"`
	FailedChecks         []string          `json:"failed_checks"`
	Idempotent           bool              `json:"idempotent"`
	SecondPassModified   []string          `json:"second_pass_modified,omitempty"`
	SecondPassFailed     []string          `json:"second_pass_failed,omitempty"`
	TotalDurationMs      int64             `json:"total_duration_ms"`
	Patches              []PatchStepReport `json:"patches"`
}

func runPatchSafely(p NamedPatch, content string) (out string, mod bool, panicMsg string, durMs int64) {
	start := time.Now()
	out = content
	defer func() {
		if r := recover(); r != nil {
			panicMsg = fmt.Sprint(r)
			out = content
			mod = false
		}
		durMs = time.Since(start).Milliseconds()
	}()
	out, mod = p.Apply(content)
	return out, mod, "", time.Since(start).Milliseconds()
}

// DiagnoseMainContent runs every canonical webpatch module non-fail-fast (recovering
// panics per step), collects all VerifyPatchedContent failures, and verifies second-pass
// idempotency without mutating any file on disk.
func DiagnoseMainContent(content string) DiagnoseReport {
	totalStart := time.Now()
	rep := DiagnoseReport{
		InputBytes:   len(content),
		FailedChecks: []string{},
	}

	if strings.Contains(content, "\r\n") {
		content = strings.ReplaceAll(content, "\r\n", "\n")
	}

	patches := CanonicalMainPatches()
	rep.TotalPatches = len(patches)
	rep.Patches = make([]PatchStepReport, 0, len(patches))

	for _, p := range patches {
		next, mod, panicMsg, durMs := runPatchSafely(p, content)
		content = next
		if mod {
			rep.ModifiedPatches++
		}
		if panicMsg != "" {
			rep.PanickedPatches++
		}
		rep.Patches = append(rep.Patches, PatchStepReport{
			Name:       p.Name,
			Modified:   mod,
			Panic:      panicMsg,
			DurationMs: durMs,
		})
	}

	rep.OutputBytes = len(content)
	if failed := VerifyPatchedContent(content); len(failed) > 0 {
		rep.FailedChecks = failed
	}

	// Second-pass idempotency verification.
	second := content
	for _, p := range patches {
		next, mod, panicMsg, _ := runPatchSafely(p, second)
		second = next
		if mod {
			rep.SecondPassModified = append(rep.SecondPassModified, p.Name)
		}
		if panicMsg != "" {
			rep.SecondPassModified = append(rep.SecondPassModified, p.Name+" (panic: "+panicMsg+")")
		}
	}
	if failed2 := VerifyPatchedContent(second); len(failed2) > 0 {
		rep.SecondPassFailed = failed2
	}
	rep.Idempotent = len(rep.SecondPassModified) == 0 && len(rep.SecondPassFailed) == 0

	rep.TotalDurationMs = time.Since(totalStart).Milliseconds()
	rep.OK = rep.PanickedPatches == 0 && len(rep.FailedChecks) == 0 && rep.Idempotent
	return rep
}

// DiagnoseMainFile reads filePath and returns a non-fail-fast DiagnoseReport without modifying filePath.
func DiagnoseMainFile(filePath string) (DiagnoseReport, error) {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return DiagnoseReport{}, fmt.Errorf("[web-patch] file not found: %s", filePath)
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return DiagnoseReport{}, fmt.Errorf("[web-patch] read %s: %w", filePath, err)
	}
	return DiagnoseMainContent(string(raw)), nil
}

// FormatDiagnoseReport renders a concise human-readable summary of DiagnoseReport.
func FormatDiagnoseReport(r DiagnoseReport) string {
	var b strings.Builder
	status := "PASS"
	if !r.OK {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "=== Paragrav WebPatch Upstream Diagnostics [%s] ===\n", status)
	fmt.Fprintf(&b, "Input: %d bytes -> Output: %d bytes (%d ms)\n", r.InputBytes, r.OutputBytes, r.TotalDurationMs)
	fmt.Fprintf(&b, "Patches: %d total | %d modified | %d panicked | idempotent=%v\n",
		r.TotalPatches, r.ModifiedPatches, r.PanickedPatches, r.Idempotent)
	if len(r.FailedChecks) > 0 {
		fmt.Fprintf(&b, "Failed verification checks (%d):\n", len(r.FailedChecks))
		for _, chk := range r.FailedChecks {
			fmt.Fprintf(&b, "  - %s\n", chk)
		}
	}
	if len(r.SecondPassModified) > 0 {
		fmt.Fprintf(&b, "Non-idempotent patches on 2nd pass (%d):\n", len(r.SecondPassModified))
		for _, p := range r.SecondPassModified {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	for _, step := range r.Patches {
		if step.Panic != "" {
			fmt.Fprintf(&b, "  [PANIC] %-32s (%dms): %s\n", step.Name, step.DurationMs, step.Panic)
		}
	}
	return b.String()
}
