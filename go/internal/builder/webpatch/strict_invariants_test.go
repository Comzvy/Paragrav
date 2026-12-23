package webpatch

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	reVarStmtDecl    = regexp.MustCompile(`\bvar\s+([^;]+)`)
	reAnyDeclClause  = regexp.MustCompile(`\b(?:var|let|const)\s+([^;{}()]+)`)
	reDeclAssignName = regexp.MustCompile(`(?:^|,)\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:=|$|,)`)
	reVarChainItem   = regexp.MustCompile(`(?:^|,)\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*=`)
)

// TestPatchMainStrictModeAndSyntaxInvariants automatically catches the class of bugs
// introduced when porting patches to a new upstream Antigravity main.js:
//  1. A patch dropping a var/let/const declaration while still assigning to that identifier.
//  2. A patch breaking a comma-separated `var a=...,b=...` chain with `;` or `}` so a later
//     identifier loses its `var` declaration in strict mode (e.g. `ReferenceError: Y is not defined`).
//  3. Any JavaScript syntax error in the patched bundle (via `node --check`).
func TestPatchMainStrictModeAndSyntaxInvariants(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}

	patched, mod, err := PatchMainContent(string(raw))
	if err != nil {
		t.Fatalf("PatchMainContent failed: %v", err)
	}
	if !mod {
		t.Fatal("expected PatchMainContent to modify web/main.js")
	}

	tmpDir := t.TempDir()
	patchedPath := filepath.Join(tmpDir, "main.patched.js")
	if err := os.WriteFile(patchedPath, []byte(patched), 0o600); err != nil {
		t.Fatalf("write patched main.js: %v", err)
	}

	if nodeBin, err := exec.LookPath("node"); err == nil {
		out, err := exec.Command(nodeBin, "--check", patchedPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node --check failed on patched main.js: %v\n%s", err, string(out))
		}
	}

	diffBin, err := exec.LookPath("diff")
	if err != nil {
		t.Skip("diff binary not available for hunk-level declaration audit")
	}
	cmd := exec.Command(diffBin, "-U", "0", mainPath, patchedPath)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// diff exits 1 when files differ, which is expected.
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
			t.Fatalf("diff failed: %v", err)
		}
	}

	hunks := splitUnifiedDiffHunks(stdout.String())
	if len(hunks) == 0 {
		t.Fatal("expected non-empty diff between raw and patched web/main.js")
	}

	for i, h := range hunks {
		var oldLines, newLines []string
		for _, line := range strings.Split(h, "\n")[1:] {
			if strings.HasPrefix(line, "-") {
				oldLines = append(oldLines, line[1:])
			} else if strings.HasPrefix(line, "+") {
				newLines = append(newLines, line[1:])
			}
		}
		oldText := strings.Join(oldLines, "\n")
		newText := strings.Join(newLines, "\n")

		// 1. Check dropped declarations that are still assigned in `newText`.
		oldDecls := collectSimpleDecls(oldText)
		newDecls := collectSimpleDecls(newText)
		var dropped []string
		for name := range oldDecls {
			if !newDecls[name] {
				dropped = append(dropped, name)
			}
		}
		sort.Strings(dropped)
		for _, name := range dropped {
			reAssign := regexp.MustCompile(`(?:^|[^A-Za-z0-9_$.])` + regexp.QuoteMeta(name) + `\s*=(?:[^=]|$)`)
			reDeclaredWithInit := regexp.MustCompile(`\b(?:var|let|const)\b[^;\n]*\b` + regexp.QuoteMeta(name) + `\s*=`)
			if reAssign.MatchString(newText) && !reDeclaredWithInit.MatchString(newText) {
				t.Errorf("hunk %d: dropped declaration %q is still assigned without var/let/const", i+1, name)
			}
		}

		// 2. Check broken comma-separated `var` chains where `;` or `}` precedes `vn=`.
		for _, m := range reVarStmtDecl.FindAllStringSubmatch(oldText, -1) {
			decl := m[1]
			for _, vm := range reVarChainItem.FindAllStringSubmatch(decl, -1) {
				vn := vm[1]
				reBreak := regexp.MustCompile(`([;}])\s*` + regexp.QuoteMeta(vn) + `\s*=(?:[^=]|$)`)
				for _, loc := range reBreak.FindAllStringIndex(newText, -1) {
					before := newText[:loc[0]]
					reEarlierDecl := regexp.MustCompile(`\b(?:var|let|const)\b[^;]*\b` + regexp.QuoteMeta(vn) + `\b`)
					reParam := regexp.MustCompile(`\([^)]*\b` + regexp.QuoteMeta(vn) + `\b[^)]*\)\s*(?:=>|\{)`)
					if !reEarlierDecl.MatchString(before) && !reParam.MatchString(before) {
						t.Errorf("hunk %d: var chain broken before %q assignment: %q", i+1, vn, clipSnippet(newText, loc[0], loc[1]))
					}
				}
			}
		}
	}
}

func splitUnifiedDiffHunks(diff string) []string {
	lines := strings.Split(diff, "\n")
	var hunks []string
	var cur []string
	for _, line := range lines {
		if strings.HasPrefix(line, "@@ ") {
			if len(cur) > 0 {
				hunks = append(hunks, strings.Join(cur, "\n"))
			}
			cur = []string{line}
			continue
		}
		if len(cur) > 0 {
			cur = append(cur, line)
		}
	}
	if len(cur) > 0 {
		hunks = append(hunks, strings.Join(cur, "\n"))
	}
	return hunks
}

func collectSimpleDecls(src string) map[string]bool {
	out := make(map[string]bool)
	for _, m := range reAnyDeclClause.FindAllStringSubmatch(src, -1) {
		for _, vm := range reDeclAssignName.FindAllStringSubmatch(m[1], -1) {
			out[vm[1]] = true
		}
	}
	return out
}

func clipSnippet(s string, start, end int) string {
	a := start - 25
	if a < 0 {
		a = 0
	}
	b := end + 25
	if b > len(s) {
		b = len(s)
	}
	return s[a:b]
}
