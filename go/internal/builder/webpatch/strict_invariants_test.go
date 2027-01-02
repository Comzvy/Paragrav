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

var reAssignId = func(id string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9_$.])` + regexp.QuoteMeta(id) + `\s*=(?:[^=]|$)`)
}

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
			if reAssignId(name).MatchString(newText) {
				t.Errorf("hunk %d: dropped declaration %q is still assigned without var/let/const", i+1, name)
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
	return scanJSDeclaredIds(src)
}

// scanJSDeclaredIds lexes JavaScript source (handling strings, template literals,
// comments, and balanced (), {}, [] initializers including semicolons inside arrow
// function bodies) to collect every declared identifier from var/let/const
// declarations, function/class names, and catch bindings.
type jsDeclScanner struct {
	s            string
	i            int
	n            int
	declared     map[string]bool
}

func scanJSDeclaredIds(src string) map[string]bool {
	sc := &jsDeclScanner{s: src, n: len(src), declared: make(map[string]bool)}
	sc.scanAll()
	return sc.declared
}

func isJSIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$'
}

func isJSIdentPart(b byte) bool {
	return isJSIdentStart(b) || (b >= '0' && b <= '9')
}

func (sc *jsDeclScanner) skipLineComment() {
	for sc.i < sc.n && sc.s[sc.i] != '\n' {
		sc.i++
	}
}

func (sc *jsDeclScanner) skipBlockComment() {
	sc.i += 2
	for sc.i < sc.n {
		if sc.s[sc.i] == '*' && sc.i+1 < sc.n && sc.s[sc.i+1] == '/' {
			sc.i += 2
			return
		}
		sc.i++
	}
}

func isRegexPrefixKeyword(word string) bool {
	switch word {
	case "return", "throw", "case", "delete", "void", "typeof", "yield", "await", "in", "of", "instanceof", "new", "else", "do":
		return true
	}
	return false
}

func canStartRegex(prevChar byte, prevWord string) bool {
	if prevChar == 'w' {
		return isRegexPrefixKeyword(prevWord)
	}
	switch prevChar {
	case 0, '(', '[', '{', ',', ';', ':', '?', '=', '!', '&', '|', '^', '~', '+', '-', '*', '%', '<', '>':
		return true
	}
	return false
}

func (sc *jsDeclScanner) skipRegexLiteral() {
	sc.i++ // skip opening '/'
	inClass := false
	for sc.i < sc.n {
		ch := sc.s[sc.i]
		if ch == '\n' || ch == '\r' {
			return
		}
		if ch == '\\' {
			sc.i += 2
			continue
		}
		if ch == '[' {
			inClass = true
			sc.i++
			continue
		}
		if ch == ']' {
			inClass = false
			sc.i++
			continue
		}
		sc.i++
		if ch == '/' && !inClass {
			for sc.i < sc.n && ((sc.s[sc.i] >= 'a' && sc.s[sc.i] <= 'z') || (sc.s[sc.i] >= 'A' && sc.s[sc.i] <= 'Z')) {
				sc.i++
			}
			return
		}
	}
}

func (sc *jsDeclScanner) trySkipRegex(prevChar byte, prevWord string) bool {
	if sc.i < sc.n && sc.s[sc.i] == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] != '/' && sc.s[sc.i+1] != '*' && canStartRegex(prevChar, prevWord) {
		sc.skipRegexLiteral()
		return true
	}
	return false
}

func (sc *jsDeclScanner) skipString(quote byte) {
	sc.i++
	for sc.i < sc.n {
		ch := sc.s[sc.i]
		if ch == '\\' {
			sc.i += 2
			continue
		}
		if quote == '`' && ch == '$' && sc.i+1 < sc.n && sc.s[sc.i+1] == '{' {
			sc.i += 2
			// Scan template interpolation block as JS so nested strings/comment/regex/braces are skipped properly.
			depth := 1
			prevChar := byte('{')
			prevWord := ""
			for sc.i < sc.n && depth > 0 {
				c := sc.s[sc.i]
				if c == '"' || c == '\'' || c == '`' {
					sc.skipString(c)
					prevChar = 's'
					prevWord = ""
					continue
				}
				if c == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '/' {
					sc.skipLineComment()
					continue
				}
				if c == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '*' {
					sc.skipBlockComment()
					continue
				}
				if sc.trySkipRegex(prevChar, prevWord) {
					prevChar = 'r'
					prevWord = ""
					continue
				}
				if isJSIdentStart(c) {
					w := sc.readIdent()
					if prevChar != '.' {
						prevWord = w
					} else {
						prevWord = ""
					}
					prevChar = 'w'
					continue
				}
				if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != '\v' {
					prevChar = c
					prevWord = ""
				}
				if c == '{' {
					depth++
				} else if c == '}' {
					depth--
				}
				sc.i++
			}
			continue
		}
		sc.i++
		if ch == quote {
			return
		}
	}
}

func (sc *jsDeclScanner) skipWsAndComments() {
	for sc.i < sc.n {
		c := sc.s[sc.i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' {
			sc.i++
			continue
		}
		if c == '/' && sc.i+1 < sc.n {
			if sc.s[sc.i+1] == '/' {
				sc.skipLineComment()
				continue
			}
			if sc.s[sc.i+1] == '*' {
				sc.skipBlockComment()
				continue
			}
		}
		break
	}
}

func (sc *jsDeclScanner) readIdent() string {
	start := sc.i
	for sc.i < sc.n && isJSIdentPart(sc.s[sc.i]) {
		sc.i++
	}
	return sc.s[start:sc.i]
}

func (sc *jsDeclScanner) skipBalanced(open, close byte) {
	depth := 1
	prevChar := open
	prevWord := ""
	sc.i++
	for sc.i < sc.n && depth > 0 {
		ch := sc.s[sc.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			sc.skipString(ch)
			prevChar = 's'
			prevWord = ""
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '/' {
			sc.skipLineComment()
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '*' {
			sc.skipBlockComment()
			continue
		}
		if sc.trySkipRegex(prevChar, prevWord) {
			prevChar = 'r'
			prevWord = ""
			continue
		}
		if isJSIdentStart(ch) {
			w := sc.readIdent()
			if prevChar != '.' {
				prevWord = w
			} else {
				prevWord = ""
			}
			prevChar = 'w'
			continue
		}
		if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' && ch != '\v' {
			prevChar = ch
			prevWord = ""
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
		}
		sc.i++
	}
}

func (sc *jsDeclScanner) skipExprUntil(isStop func(b byte) bool) {
	pd, bd, sd := 0, 0, 0
	prevChar := byte('=')
	prevWord := ""
	for sc.i < sc.n {
		ch := sc.s[sc.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			sc.skipString(ch)
			prevChar = 's'
			prevWord = ""
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '/' {
			sc.skipLineComment()
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '*' {
			sc.skipBlockComment()
			continue
		}
		if sc.trySkipRegex(prevChar, prevWord) {
			prevChar = 'r'
			prevWord = ""
			continue
		}
		if pd == 0 && bd == 0 && sd == 0 && isStop(ch) {
			return
		}
		if isJSIdentStart(ch) {
			w := sc.readIdent()
			if prevChar != '.' {
				prevWord = w
			} else {
				prevWord = ""
			}
			prevChar = 'w'
			continue
		}
		if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' && ch != '\v' {
			prevChar = ch
			prevWord = ""
		}
		switch ch {
		case '(':
			pd++
		case ')':
			if pd > 0 {
				pd--
			} else {
				return
			}
		case '{':
			bd++
		case '}':
			if bd > 0 {
				bd--
			} else {
				return
			}
		case '[':
			sd++
		case ']':
			if sd > 0 {
				sd--
			} else {
				return
			}
		}
		sc.i++
	}
}

func (sc *jsDeclScanner) parseBindingPattern() {
	sc.skipWsAndComments()
	if sc.i >= sc.n {
		return
	}
	switch sc.s[sc.i] {
	case '{':
		sc.i++
		for sc.i < sc.n {
			sc.skipWsAndComments()
			if sc.i >= sc.n || sc.s[sc.i] == '}' {
				sc.i++
				return
			}
			if sc.i+2 < sc.n && sc.s[sc.i] == '.' && sc.s[sc.i+1] == '.' && sc.s[sc.i+2] == '.' {
				sc.i += 3
				sc.parseBindingPattern()
			} else if sc.s[sc.i] == '[' {
				sc.skipBalanced('[', ']')
				sc.skipWsAndComments()
				if sc.i < sc.n && sc.s[sc.i] == ':' {
					sc.i++
					sc.parseBindingPattern()
				}
			} else if sc.s[sc.i] == '"' || sc.s[sc.i] == '\'' {
				sc.skipString(sc.s[sc.i])
				sc.skipWsAndComments()
				if sc.i < sc.n && sc.s[sc.i] == ':' {
					sc.i++
					sc.parseBindingPattern()
				}
			} else {
				id := sc.readIdent()
				sc.skipWsAndComments()
				if sc.i < sc.n && sc.s[sc.i] == ':' {
					sc.i++
					sc.parseBindingPattern()
				} else if id != "" {
					sc.declared[id] = true
				}
			}
			sc.skipWsAndComments()
			if sc.i < sc.n && sc.s[sc.i] == '=' {
				sc.i++
				sc.skipExprUntil(func(b byte) bool { return b == ',' || b == '}' })
			}
			sc.skipWsAndComments()
			if sc.i < sc.n && sc.s[sc.i] == ',' {
				sc.i++
			}
		}
	case '[':
		sc.i++
		for sc.i < sc.n {
			sc.skipWsAndComments()
			if sc.i >= sc.n || sc.s[sc.i] == ']' {
				sc.i++
				return
			}
			if sc.s[sc.i] == ',' {
				sc.i++
				continue
			}
			if sc.i+2 < sc.n && sc.s[sc.i] == '.' && sc.s[sc.i+1] == '.' && sc.s[sc.i+2] == '.' {
				sc.i += 3
			}
			sc.parseBindingPattern()
			sc.skipWsAndComments()
			if sc.i < sc.n && sc.s[sc.i] == '=' {
				sc.i++
				sc.skipExprUntil(func(b byte) bool { return b == ',' || b == ']' })
			}
			sc.skipWsAndComments()
			if sc.i < sc.n && sc.s[sc.i] == ',' {
				sc.i++
			}
		}
	default:
		if id := sc.readIdent(); id != "" {
			sc.declared[id] = true
		}
	}
}

func (sc *jsDeclScanner) scanAll() {
	depth := 0
	prevChar := byte(0)
	prevWord := ""
	for sc.i < sc.n {
		ch := sc.s[sc.i]
		if ch == '"' || ch == '\'' || ch == '`' {
			sc.skipString(ch)
			prevChar = 's'
			prevWord = ""
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '/' {
			sc.skipLineComment()
			continue
		}
		if ch == '/' && sc.i+1 < sc.n && sc.s[sc.i+1] == '*' {
			sc.skipBlockComment()
			continue
		}
		if isJSIdentStart(ch) {
			word := sc.readIdent()
			if prevChar != '.' && (word == "var" || word == "let" || word == "const") {
				for sc.i < sc.n {
					sc.skipWsAndComments()
					sc.parseBindingPattern()
					sc.skipWsAndComments()
					if sc.i < sc.n && sc.s[sc.i] == '=' {
						sc.i++
						sc.skipExprUntil(func(b byte) bool { return b == ',' || b == ';' || b == '}' })
					} else if sc.i < sc.n && sc.s[sc.i] != ',' && sc.s[sc.i] != ';' {
						break
					}
					sc.skipWsAndComments()
					if sc.i < sc.n && sc.s[sc.i] == ',' {
						sc.i++
						continue
					}
					break
				}
				prevChar = ';'
				prevWord = ""
				continue
			}
			if prevChar != '.' && word == "function" {
				sc.skipWsAndComments()
				if sc.i < sc.n && sc.s[sc.i] == '*' {
					sc.i++
					sc.skipWsAndComments()
				}
				if sc.i < sc.n && isJSIdentStart(sc.s[sc.i]) {
					sc.declared[sc.readIdent()] = true
				}
				prevChar = 'w'
				prevWord = word
				continue
			}
			if prevChar != '.' && word == "class" {
				sc.skipWsAndComments()
				if sc.i < sc.n && isJSIdentStart(sc.s[sc.i]) {
					sc.declared[sc.readIdent()] = true
				}
				prevChar = 'w'
				prevWord = word
				continue
			}
			if prevChar != '.' && word == "catch" {
				sc.skipWsAndComments()
				if sc.i < sc.n && sc.s[sc.i] == '(' {
					sc.i++
					sc.parseBindingPattern()
					sc.skipWsAndComments()
					if sc.i < sc.n && sc.s[sc.i] == ')' {
						sc.i++
					}
				}
				prevChar = 'w'
				prevWord = word
				continue
			}
			if prevChar != '.' {
				prevWord = word
			} else {
				prevWord = ""
			}
			prevChar = 'w'
			continue
		}
		if sc.trySkipRegex(prevChar, prevWord) {
			prevChar = 'r'
			prevWord = ""
			continue
		}
		if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '\f' && ch != '\v' {
			prevChar = ch
			prevWord = ""
		}
		switch ch {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			if depth > 0 {
				depth--
			}
		}
		sc.i++
	}
}

func collectMissingAssignedDecls(oldText, newText string) []string {
	oldDecls := scanJSDeclaredIds(oldText)
	newDecls := scanJSDeclaredIds(newText)
	var dropped []string
	for name := range oldDecls {
		if !newDecls[name] {
			dropped = append(dropped, name)
		}
	}
	sort.Strings(dropped)
	var missing []string
	for _, name := range dropped {
		if reAssignId(name).MatchString(newText) {
			missing = append(missing, name)
		}
	}
	return missing
}

func TestStrictInvariantScannerCatchesBrokenVarChain(t *testing.T) {
	brokenOld := `function nYc(){var r=VSb(!0),A=y?.startsWith("workspace:"),{navigateToScreen:C}=sW(),z=()=>{u!==void 0&&d(YE(void 0));r.pop()},B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868"),E=A?y?.slice(10):void 0,F=E?l.find(H=>H.uri===E):void 0,G=q?"root":y;return E+F+G}`
	brokenNew := `function nYc(){var r=VSb(!0),A=y?.startsWith("workspace:"),{navigateToScreen:C}=sW(),z=()=>{u!==void 0&&d(YE(void 0));r.pop()},B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868");(0,I.useEffect)(()=>{},[C,r.replace]);E=A?y?.slice(10):void 0,F=E?l.find(H=>H.uri===E):void 0,G=q?"root":y;return E+F+G}`
	missing := collectMissingAssignedDecls(brokenOld, brokenNew)
	want := []string{"E", "F", "G"}
	if strings.Join(missing, ",") != strings.Join(want, ",") {
		t.Fatalf("expected missing declarations %v, got %v", want, missing)
	}

	fixedNew := strings.ReplaceAll(brokenNew, `[C,r.replace]);E=`, `[C,r.replace]);var E=`)
	if got := collectMissingAssignedDecls(brokenOld, fixedNew); len(got) != 0 {
		t.Fatalf("expected zero missing declarations after restoring var, got %v", got)
	}

	regexOld := `function A_d(a,b){var [k,l]=useState(b),A=useRef(null),C=XC();useEffect(()=>{if(a){var K=1}});return A+C+K}`
	regexNew := `function A_d(a,b){var _agInit=(!b||b==="/"||/^\/data\/(data|user\/\d+)\//.test(b))?"/storage/emulated/0":b;var [k,l]=useState(_agInit),A=useRef(null),C=XC();useEffect(()=>{if(a){var K=1}});return A+C+K}`
	if got := collectMissingAssignedDecls(regexOld, regexNew); len(got) != 0 {
		t.Fatalf("expected zero missing declarations with regex literal containing //, got %v", got)
	}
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
