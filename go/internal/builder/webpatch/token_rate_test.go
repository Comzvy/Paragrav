package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchTokenRateIndicator_OnRealMainJS(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not available: %v", err)
	}

	patched, modified := PatchTokenRateIndicator(string(raw))
	if !modified {
		t.Fatalf("expected PatchTokenRateIndicator to modify web/main.js")
	}
	if failed := VerifyTokenRateIndicator(patched); len(failed) > 0 {
		t.Fatalf("VerifyTokenRateIndicator failed: %v", failed)
	}
	if !strings.Contains(patched, `token/s`) {
		t.Fatalf("expected token/s label template in patched output")
	}

	// Idempotency check
	patched2, modified2 := PatchTokenRateIndicator(patched)
	if modified2 || patched2 != patched {
		t.Fatalf("expected PatchTokenRateIndicator to be idempotent")
	}

	// Syntax check with node if available
	if nodeBin, err := exec.LookPath("node"); err == nil {
		tmp := filepath.Join(t.TempDir(), "main.js")
		if err := os.WriteFile(tmp, []byte(patched), 0o644); err != nil {
			t.Fatalf("write temp main.js: %v", err)
		}
		if out, err := exec.Command(nodeBin, "--check", tmp).CombinedOutput(); err != nil {
			t.Fatalf("node --check failed: %v\n%s", err, string(out))
		}
	}
}

func TestPatchTokenRateIndicator_MissingAnchors(t *testing.T) {
	in := "var x = 1;"
	out, mod := PatchTokenRateIndicator(in)
	if mod || out != in {
		t.Fatalf("expected no modification when anchors are absent")
	}
	if failed := VerifyTokenRateIndicator(out); len(failed) != 2 {
		t.Fatalf("expected 2 verification failures on unpatched input, got %v", failed)
	}
}

func TestPatchTokenRateIndicator_RuntimeCalculation(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	// Extract the exact JS useMemo body from our patch by applying it to a minimal stub.
	stub := "var v4d=({steps:a,showThumbsUpDown:b,isLatest:c})=>{var d=(0,H.useId)(),f=`copy-${d}`,g=`up-${d}`;d=`down-${d}`;var {isBattleConversation:h}=HJ(),k=O0b(),l=(0,H.useMemo)(()=>{var G=new Set;for(let I of a){let M=I.metadata?.executionId;M&&G.add(M)}return Array.from(G)},[a])," +
		`z&&H.createElement(H.Fragment,null,H.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":C},z.relativeText),H.createElement(RH,{id:C,place:"top-start"},z.tooltipText))))`
	patched, mod := PatchTokenRateIndicator(stub)
	if !mod {
		t.Fatalf("expected patch to apply to stub")
	}
	start := strings.Index(patched, "_agTps=(0,H.useMemo)(()=>{")
	end := strings.Index(patched, "},[a,k,l]),")
	if start < 0 || end <= start {
		t.Fatalf("could not extract _agTps memo body")
	}
	fnBody := patched[start+len("_agTps=(0,H.useMemo)(()=>{") : end]

	script := `
const aB = a => a ? Number(a.seconds ?? 0) * 1e3 + Math.floor((a.nanos ?? 0) / 1e6) : undefined;
function calc(a, k, l) { ` + fnBody + ` }
const assert = require('assert');

// 1. Exact costSummary output tokens across 2 plannerResponse steps with a 60s tool call in between:
//    model duration = 5s + 5s = 10s (tool call excluded!) => 1000 / 10 = (100 token/s)
let r1 = calc(
  [
    { step: { case: 'plannerResponse', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 100, nanos: 0 }, completedAt: { seconds: 105, nanos: 0 } } },
    { step: { case: 'runCommand', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 105, nanos: 0 }, completedAt: { seconds: 165, nanos: 0 } } },
    { step: { case: 'plannerResponse', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 165, nanos: 0 }, completedAt: { seconds: 170, nanos: 0 } } }
  ],
  { turnCosts: { e1: { turn: { output: { tokens: 1000n } } } } },
  ['e1']
);
assert.strictEqual(r1.label, '(100 token/s)');

// 2. Fallback to thinking + response text (~4 chars/token) + thinkingDuration
let r2 = calc(
  [
    { step: { case: 'plannerResponse', value: { response: 'a'.repeat(400), thinkingDuration: { seconds: 4, nanos: 0 } } }, metadata: { createdAt: { seconds: 100, nanos: 0 } } }
  ],
  null,
  []
);
assert.strictEqual(r2.label, '(~25 token/s)');

// 3. Returns null when no duration span
let r3 = calc(
  [
    { step: { case: 'plannerResponse', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 100, nanos: 0 } } }
  ],
  { turnCosts: { e1: { turn: { output: { tokens: 500n } } } } },
  ['e1']
);
assert.strictEqual(r3, null);

// 4. Returns null when only a tool step has timestamps (never pollutes token/s with tool wait time)
let r4 = calc(
  [
    { step: { case: 'plannerResponse', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 100, nanos: 0 } } },
    { step: { case: 'runCommand', value: {} }, metadata: { executionId: 'e1', createdAt: { seconds: 100, nanos: 0 }, completedAt: { seconds: 160, nanos: 0 } } }
  ],
  { turnCosts: { e1: { turn: { output: { tokens: 500n } } } } },
  ['e1']
);
assert.strictEqual(r4, null);

console.log('OK', r1, r2);
`
	cmd := exec.Command(nodeBin, "-e", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("runtime calculation test failed: %v\n%s", err, string(out))
	}
}
