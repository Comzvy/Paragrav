package webpatch

import (
	"regexp"
	"strings"
)

const autoTitleDisplayMarker = "/*__agAutoTitleDisplayPatch*/"

var reAutoTitleBr = MustCompileBackref(
	`function\s+([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{`+
		`var\s+([A-Za-z0-9_$]+)=\2\?\.annotations\?\.title\?\.trim\(\);`+
		`return\s+\2\?\.annotations\?\.coordinator\?\3\|\|"Coordinator":\3\|\|\2\?\.summary\?\.trim\(\)\|\|void 0\}`,
	false,
)

var reAutoTitlePatchedMarker = regexp.MustCompile(
	`function\s+[A-Za-z0-9_$]+\(([A-Za-z0-9_$]+)\)\{` + regexp.QuoteMeta(autoTitleDisplayMarker),
)

// PatchAutoTitleDisplay wraps only the automatic summary fallback in the
// conversation title helper (`br`) with `window.__agShortenAutoTitle` so
// unproxied Direct Google OAuth and historical auto-generated titles stay
// concise (<= 28 chars, no workspace echo, no mid-word truncation) while
// leaving explicit user renames (`annotations.title`) completely untouched.
func PatchAutoTitleDisplay(content string) (string, bool) {
	if strings.Contains(content, autoTitleDisplayMarker) {
		return content, false
	}
	loc := reAutoTitleBr.FindStringSubmatchIndex(content)
	if loc == nil {
		return content, false
	}
	fnName := content[loc[2]:loc[3]]
	argName := content[loc[4]:loc[5]]
	titleVar := content[loc[6]:loc[7]]

	replacement := "function " + fnName + "(" + argName + "){/*__agAutoTitleDisplayPatch*/" +
		"var " + titleVar + "=" + argName + "?.annotations?.title?.trim();" +
		"var _agS=" + argName + "?.summary?.trim();" +
		"if(_agS&&typeof window!==\"undefined\"&&typeof window.__agShortenAutoTitle===\"function\"){" +
		"var _agWs=" + argName + "?.trajectoryMetadata?.workspaceUris?.[0]||" +
		argName + "?.workspaces?.[0]?.workspaceFolderAbsoluteUri||\"\";" +
		"try{var _agShort=window.__agShortenAutoTitle(_agS,_agWs);if(_agShort)_agS=_agShort}catch(_){}}" +
		"return " + argName + "?.annotations?.coordinator?" + titleVar + "||\"Coordinator\":" + titleVar + "||_agS||void 0}"

	patched := content[:loc[0]] + replacement + content[loc[1]:]
	return patched, true
}

// VerifyAutoTitleDisplay checks that PatchAutoTitleDisplay applied cleanly and
// preserves manual `annotations.title` renames.
func VerifyAutoTitleDisplay(content string) []string {
	var failed []string
	if !strings.Contains(content, autoTitleDisplayMarker) {
		failed = append(failed, "auto_title_display:marker")
	}
	if !strings.Contains(content, "window.__agShortenAutoTitle(_agS,_agWs)") {
		failed = append(failed, "auto_title_display:helper_call")
	}
	if reAutoTitlePatchedMarker.FindStringIndex(content) == nil {
		failed = append(failed, "auto_title_display:patched_function_missing")
	}
	if !strings.Contains(content, "?.annotations?.title?.trim()") ||
		!strings.Contains(content, "?.annotations?.coordinator?") {
		failed = append(failed, "auto_title_display:manual_title_preserved")
	}
	return failed
}
