package webpatch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPatchAutoTitleDisplayOnMainJS(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	rawBytes, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	raw := string(rawBytes)

	patched, mod := PatchAutoTitleDisplay(raw)
	if !mod {
		t.Fatal("expected PatchAutoTitleDisplay to modify web/main.js")
	}
	if failed := VerifyAutoTitleDisplay(patched); len(failed) > 0 {
		t.Fatalf("VerifyAutoTitleDisplay failed: %v", failed)
	}
	// Idempotency check: second pass must be a no-op.
	patched2, mod2 := PatchAutoTitleDisplay(patched)
	if mod2 {
		t.Fatal("expected PatchAutoTitleDisplay to be idempotent")
	}
	if patched2 != patched {
		t.Fatal("second PatchAutoTitleDisplay changed content")
	}

	// Extract patched function for runtime Node verification.
	loc := reAutoTitlePatchedMarker.FindStringIndex(patched)
	if loc == nil {
		t.Fatal("patched title helper function not found in patched main.js")
	}
	start := loc[0]
	end := start
	braceStart := -1
	for i := start; i < len(patched); i++ {
		if patched[i] == '{' {
			braceStart = i
			break
		}
	}
	if braceStart == -1 {
		t.Fatal("failed to locate opening brace of patched title helper")
	}
	depth := 0
	for i := braceStart; i < len(patched); i++ {
		switch patched[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if depth == 0 && end > start {
			break
		}
	}
	if end <= start {
		t.Fatal("failed to extract patched title helper function")
	}
	patchedFn := patched[start:end]

	snippet := `"use strict";
(function () {
  global.window = {};
  global.document = { documentElement: { getAttribute: function () { return null; }, setAttribute: function () {} }, head: null, body: null, addEventListener: function () {} };
})();
`
	bundlePath := filepath.Join("..", "..", "..", "..", "web", "generated", "patches", "gemini_ui.js")
	bundleBytes, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Skipf("web/generated/patches/gemini_ui.js not found at %s: %v", bundlePath, err)
	}

	script := snippet + string(bundleBytes) + `
;(function () {
  ` + patchedFn + `
  function assertEq(name, got, want) {
    if (got !== want) {
      throw new Error(name + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
    }
  }
  // 1. Manual user rename > 28 chars must remain verbatim.
  assertEq(
    "manual-title-verbatim",
    br({ annotations: { title: "Very Long Custom Manual Rename Title Beyond Twenty Eight" } }),
    "Very Long Custom Manual Rename Title Beyond Twenty Eight"
  );
  // 2. Auto summary with workspace echo & overlong words clamped cleanly.
  assertEq(
    "auto-summary-workspace-strip",
    br({
      summary: "Redesign Paragrav UI Concepts And Layouts",
      trajectoryMetadata: { workspaceUris: ["file:///storage/emulated/0/Documents/Apps/Paragrav"] }
    }),
    "Redesign UI Concepts"
  );
  // 3. Coordinator fallback preserved.
  assertEq(
    "coordinator-fallback",
    br({ annotations: { coordinator: true }, summary: "Build Widget" }),
    "Coordinator"
  );
  // 4. Indonesian summary + prefix + quotes + acronyms.
  assertEq(
    "indonesian-acronyms",
    br({ summary: 'Judul: "Optimasi API BYOK"' }),
    "Optimasi API BYOK"
  );
})();
`
	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "verify_title.js")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write verify script: %v", err)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	cmd := exec.Command(nodeBin, scriptPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node verification failed: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
}
