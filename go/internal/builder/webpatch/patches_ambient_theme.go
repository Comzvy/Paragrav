package webpatch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	reAmbientE3   = MustCompileBackref(`className:"#FFC799",regex:"#A0A0A0"\}\}\};([A-Za-z0-9_$]+)\.light\["Legacy Light"\]=\1\.light\["Default Light"\];`, false)
	reAmbientN0c  = MustCompileBackref(`document\.documentElement\.style\.colorScheme=([A-Za-z0-9_$]+)===3\?"dark":"light";document\.body\.style\.color="var\(--foreground\)";document\.body\.style\.backgroundColor="var\(--body-background, var\(--background\)\)";document\.documentElement\.style\.fontSize="16px";([A-Za-z0-9_$]+)&&\(([A-Za-z0-9_$]+)\(\),\s*([A-Za-z0-9_$]+)\(\)\)\}\}`, true)
	reAmbientMap  = regexp.MustCompile(`([A-Za-z0-9_$]+)\[([A-Za-z0-9_$]+)\]\s*\|\|\s*""|([A-Za-z0-9_$]+)\[([A-Za-z0-9_$]+)\]`)
	reAmbientSeed = regexp.MustCompile(`([A-Za-z0-9_$]+)\?\.customSeeds|([A-Za-z0-9_$]+)\.customSeeds`)
	reAmbientK6e  = MustCompileBackref(`([A-Za-z0-9_$]+)=\(0,([A-Za-z0-9_$]+)\.useCallback\)\(([A-Za-z0-9_$]+)=>\{\3!==([A-Za-z0-9_$]+)&&([A-Za-z0-9_$]+)\(\3\)\},\[\5,\4\]\)`, false)
	reAmbientXt   = regexp.MustCompile(`cursorBlink:!0,theme:([A-Za-z0-9_$]+),fontSize:13,minimumContrastRatio:4\.5`)
	reAmbientSpin = MustCompileBackref(
		`\{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",[^}]+\},([A-Za-z0-9_$]+)\.createElement\("div",\{className:"pointer-events-none absolute inset-0 flex items-center justify-center"\},\1\.createElement\(([A-Za-z0-9_$]+),\{size:40\}\)\),\1\.createElement\("div",\{className:"w-full h-full relative",ref:([A-Za-z0-9_$]+)\}\),`,
		false,
	)
	reAmbientWKc = MustCompileBackref(
		`function\s+([A-Za-z0-9_$]+)\(\)\{var\s+([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\("--foreground","#333333"\),([A-Za-z0-9_$]+)=\3\("--background","#FFFFFE"\),([A-Za-z0-9_$]+)=\3\("--selection",\3\("--editor-selection-background","#00000040"\)\);return\{foreground:\2,background:\4,cursor:\2,cursorAccent:\4,selectionBackground:\5\}\}\s*`+
			`var\s+([A-Za-z0-9_$]+)=\{useTerminalTheme\(\)\{var\s+\[([A-Za-z0-9_$]+),([A-Za-z0-9_$]+)\]=\(0,([A-Za-z0-9_$]+)\.useState\)\(\(\)=>\1\(\)\);\(0,\9\.useEffect\)\(\(\)=>\{var\s+([A-Za-z0-9_$]+)=new MutationObserver\(\(\)=>\{\8\(\1\(\)\)\}\);\10\.observe\(document\.documentElement,\{attributes:!0,attributeFilter:\["class","style"\]\}\);return\(\)=>\10\.disconnect\(\)\},\[\]\);return\s+\7\}`,
		true,
	)
	reAmbientWSd = MustCompileBackref(
		`([A-Za-z0-9_$]+)\.current\.contentWindow\?\.postMessage\(\{type:"theme-change",payload:\{theme:([A-Za-z0-9_$]+)\.label,\s*themeType:\2\.type,cssVariables:([A-Za-z0-9_$]+)\}\},"\*"\)`,
		true,
	)
	reUpstreamThemeModeProvider = MustCompileBackref(
		`themeModeProvider:\{getState:\(\)=>([A-Za-z0-9_$]+)\.getState\(\),onDidChange:\1\.onDidChange,pushUpdate:([A-Za-z0-9_$]+)=>\{switch\(\2\)\{case 2:\2=2;break;case 3:\2=1;break;case 1:\2=3;break;default:\2=1\}([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+),\2\)\}\}`,
		false,
	)

	reVerifyAmbientN0c  = regexp.MustCompile(`window\.__agAmbientTheme\?\.onUpstreamThemeApplied\?\.\(`)
	reVerifyAmbientK6e  = regexp.MustCompile(`window\.__agAmbientTheme\?\.onUpstreamThemeModeSelected\?\.\(`)
	reVerifyAmbientXt   = regexp.MustCompile(`cursorBlink:!0,allowTransparency:!0,theme:[A-Za-z0-9_$]+,fontSize:13`)
	reVerifyAmbientSpin = regexp.MustCompile(`!\([A-Za-z0-9_$]+&&[A-Za-z0-9_$]+\)&&[A-Za-z0-9_$]+\.createElement\("div",\{className:"pointer-events-none absolute inset-0 flex items-center justify-center"\},[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{size:40\}\)\)`)
)

// PatchAmbientGlassTheme registers the built-in "Ambient Glass" dark preset
// inside upstream Appearance theme registries (I_c, UHd, e3.dark) and wires
// bidirectional sync hooks into upstream theme application (n0c) and mode
// selection (k6e) so Settings -> Appearance -> Dark Theme -> Preset and the
// dedicated Ambient Glass customizer stay seamlessly synchronized.
func PatchAmbientGlassTheme(content string) (string, bool) {
	if strings.Contains(content, "__agAmbientGlassThemePatch") {
		fmt.Println("[web-patch] Ambient Glass theme patch already present in main.js")
		return content, false
	}

	icTarget := `dark:new Set("Default Dark;Catppuccin;Dracula;Everforest;Gruvbox Material;Monokai;Nord;One Dark Pro;Tokyo Night;Solarized Dark;Vesper".split(";"))`
	icRepl := `dark:new Set("Default Dark;Ambient Glass;Catppuccin;Dracula;Everforest;Gruvbox Material;Monokai;Nord;One Dark Pro;Tokyo Night;Solarized Dark;Vesper".split(";"))`

	uhdTarget := `dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},Catppuccin:`
	uhdRepl := `dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},"Ambient Glass":{background:"#04060D",foregroundOverride:"#F5F7FF",primary:"#4F7CFF"},Catppuccin:`

	e3Idx := reAmbientE3.FindStringSubmatchIndex(content)
	n0cIdx := reAmbientN0c.FindStringSubmatchIndex(content)
	k6eIdx := reAmbientK6e.FindStringSubmatchIndex(content)
	xtIdx := reAmbientXt.FindStringSubmatchIndex(content)
	spinIdx := reAmbientSpin.FindStringSubmatchIndex(content)
	wKcIdx := reAmbientWKc.FindStringSubmatchIndex(content)
	wSdIdx := reAmbientWSd.FindStringSubmatchIndex(content)

	if !strings.Contains(content, icTarget) ||
		e3Idx == nil ||
		!strings.Contains(content, uhdTarget) ||
		n0cIdx == nil ||
		k6eIdx == nil ||
		xtIdx == nil ||
		spinIdx == nil ||
		wKcIdx == nil ||
		wSdIdx == nil {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: Ambient Glass theme patterns did not match (I_c=%v, e3=%v, UHd=%v, n0c=%v, k6e=%v, xterm=%v, termSpinner=%v, wKc=%v, wSd=%v)\n",
			strings.Contains(content, icTarget),
			e3Idx != nil,
			strings.Contains(content, uhdTarget),
			n0cIdx != nil,
			k6eIdx != nil,
			xtIdx != nil,
			spinIdx != nil,
			wKcIdx != nil,
			wSdIdx != nil,
		)
		return content, false
	}

	e3Var := submatchGroup(content, e3Idx, 1)
	e3Repl := fmt.Sprintf(
		`className:"#FFC799",regex:"#A0A0A0"},"Ambient Glass":{comment:"#7E92BE",punctuation:"#9EB1DA",property:"#93C5FD",deleted:"#FF7B93",inserted:"#6EE7B7",tag:"#7AA2FF",constant:"#A5B4FC",number:"#F9A8D4",string:"#7DD3FC",variable:"#F5F7FF",attrValue:"#6EE7B7",keyword:"#C084FC",function:"#60A5FA",className:"#93C5FD",regex:"#A5B4FC"}}};%s.light["Legacy Light"]=%s.light["Default Light"];`,
		e3Var, e3Var,
	)

	// Extract preset map, theme key, and customSeeds object near n0c.
	n0cWin := content[maxInt(0, n0cIdx[0]-1200):n0cIdx[0]]
	presetExpr := `""`
	themeKeyExpr := `""`
	seedsExpr := `void 0`
	if m := reAmbientSeed.FindStringSubmatch(n0cWin); m != nil {
		obj := m[1]
		if obj == "" {
			obj = m[2]
		}
		seedsExpr = obj + "?.customSeeds"
	}
	if matches := reAmbientMap.FindAllStringSubmatch(n0cWin, -1); len(matches) > 0 {
		// Prefer L_[l] / j_[l] style preset maps (underscore identifier).
		for _, m := range matches {
			mapVar, keyVar := m[1], m[2]
			if mapVar == "" {
				mapVar, keyVar = m[3], m[4]
			}
			if strings.Contains(mapVar, "_") {
				themeKeyExpr = keyVar
				presetExpr = fmt.Sprintf(`%s[%s]||""`, mapVar, keyVar)
				break
			}
		}
		if themeKeyExpr == `""` {
			last := matches[len(matches)-1]
			mapVar, keyVar := last[1], last[2]
			if mapVar == "" {
				mapVar, keyVar = last[3], last[4]
			}
			themeKeyExpr = keyVar
			presetExpr = fmt.Sprintf(`%s[%s]||""`, mapVar, keyVar)
		}
	}
	n0cCsVar := submatchGroup(content, n0cIdx, 1)
	n0cFlag := submatchGroup(content, n0cIdx, 2)
	n0cFn1 := submatchGroup(content, n0cIdx, 3)
	n0cFn2 := submatchGroup(content, n0cIdx, 4)
	n0cRepl := fmt.Sprintf(
		`/*__agAmbientGlassThemePatch*/document.documentElement.style.colorScheme=%s===3?"dark":"light";document.body.style.color="var(--foreground)";document.body.style.backgroundColor="var(--body-background, var(--background))";document.documentElement.style.fontSize="16px";try{document.documentElement.setAttribute("data-agy-preset",%s);window.__agAmbientTheme?.onUpstreamThemeApplied?.(%s,%s,%s)}catch(_){}%s&&(%s(),%s())}}`,
		n0cCsVar, presetExpr, themeKeyExpr, presetExpr, seedsExpr, n0cFlag, n0cFn1, n0cFn2,
	)

	k6eCbVar := submatchGroup(content, k6eIdx, 1)
	k6eReact := submatchGroup(content, k6eIdx, 2)
	k6eArg := submatchGroup(content, k6eIdx, 3)
	k6eCur := submatchGroup(content, k6eIdx, 4)
	k6eSet := submatchGroup(content, k6eIdx, 5)
	k6eRepl := fmt.Sprintf(
		`%s=(0,%s.useCallback)(%s=>{try{window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(%s)}catch(_){}%s!==%s&&%s(%s)},[%s,%s])`,
		k6eCbVar, k6eReact, k6eArg, k6eArg, k6eArg, k6eCur, k6eSet, k6eArg, k6eSet, k6eCur,
	)

	xtThemeVar := submatchGroup(content, xtIdx, 1)
	xtRepl := fmt.Sprintf(`cursorBlink:!0,allowTransparency:!0,theme:%s,fontSize:13,minimumContrastRatio:4.5`, xtThemeVar)

	// Detect the terminal ready-state boolean pair (e.g. `E&&y` in v2.42, `L&&D` in v2.43)
	// from the preceding `useEffect` / `open(...)` region of the terminal component.
	spinWin := content[maxInt(0, spinIdx[0]-2200):spinIdx[0]]
	readyGuard := ""
	if strings.Contains(spinWin, "if(E&&y)") || strings.Contains(spinWin, "E&&y&&") || strings.Contains(spinWin, "E&&y)") {
		readyGuard = "!(E&&y)&&"
	} else if strings.Contains(spinWin, "if(L&&D)") || strings.Contains(spinWin, "L&&D&&") || strings.Contains(spinWin, "L&&D)") {
		readyGuard = "!(L&&D)&&"
	} else if m := regexp.MustCompile(`([A-Za-z0-9_$]+)\.open\(([A-Za-z0-9_$]+)\)`).FindStringSubmatch(spinWin); m != nil {
		// Fallback: look for boolean `useState(!1)` toggled right after `.open(...)`.
		termVar := m[1]
		if m2 := regexp.MustCompile(`var\s+\[([A-Za-z0-9_$]+),[A-Za-z0-9_$]+\]=\(0,[A-Za-z0-9_$]+\.useState\)\(!1\)`).FindAllStringSubmatch(spinWin, -1); len(m2) > 0 {
			readyGuard = fmt.Sprintf("!(%s&&%s)&&", m2[0][1], termVar)
		}
	}
	spinMatch := content[spinIdx[0]:spinIdx[1]]
	spinReact := submatchGroup(content, spinIdx, 1)
	if readyGuard == "" {
		if strings.Contains(spinMatch, "onFocus:c,onMouseUp:N") {
			readyGuard = "!(E&&y)&&"
		} else if strings.Contains(spinMatch, "onContextMenu:p,onFocus:q") {
			readyGuard = "!(L&&D)&&"
		}
	}
	spinRepl := spinMatch
	if readyGuard != "" {
		needle := "," + spinReact + `.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"}`
		spinRepl = strings.Replace(spinMatch, needle, ","+readyGuard+needle[1:], 1)
	}

	wKcOrig := content[wKcIdx[0]:wKcIdx[1]]
	wKcFn := submatchGroup(content, wKcIdx, 1)
	wKcRepl := strings.Replace(
		wKcOrig,
		"function "+wKcFn+"(){",
		"function "+wKcFn+"(){try{var d=window.__agAmbientTheme?.getTerminalTheme?.();if(d)return d}catch(_){}",
		1,
	)
	wKcRepl = strings.Replace(
		wKcRepl,
		`attributeFilter:["class","style"]`,
		`attributeFilter:["class","style","data-agy-ambient"]`,
		1,
	)

	wSdRef := submatchGroup(content, wSdIdx, 1)
	wSdTheme := submatchGroup(content, wSdIdx, 2)
	wSdVars := submatchGroup(content, wSdIdx, 3)
	wSdRepl := fmt.Sprintf(
		`%s.current.contentWindow?.postMessage({type:"theme-change",payload:window.__agAmbientTheme?.getSidecarThemePayload?.({theme:%s.label,themeType:%s.type,cssVariables:%s})||{theme:%s.label,themeType:%s.type,cssVariables:%s}},"*")`,
		wSdRef, wSdTheme, wSdTheme, wSdVars, wSdTheme, wSdTheme, wSdVars,
	)

	// Apply regex span replacements descending by start offset first, then literal unique replacements.
	type spanRepl struct {
		start, end int
		repl       string
	}
	spans := []spanRepl{
		{e3Idx[0], e3Idx[1], e3Repl},
		{n0cIdx[0], n0cIdx[1], n0cRepl},
		{k6eIdx[0], k6eIdx[1], k6eRepl},
		{xtIdx[0], xtIdx[1], xtRepl},
		{spinIdx[0], spinIdx[1], spinRepl},
		{wKcIdx[0], wKcIdx[1], wKcRepl},
		{wSdIdx[0], wSdIdx[1], wSdRepl},
	}
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && spans[j].start > spans[j-1].start; j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	for _, sp := range spans {
		content = content[:sp.start] + sp.repl + content[sp.end:]
	}
	content = strings.Replace(content, icTarget, icRepl, 1)
	content = strings.Replace(content, uhdTarget, uhdRepl, 1)

	fmt.Println("[web-patch] Successfully patched Ambient Glass theme preset & hooks (__agAmbientGlassThemePatch)")
	return content, true
}

// PatchUpstreamThemeModeBridge exposes window.__agUpstreamThemeMode on the
// upstream settings synced themeModeProvider (2=Light, 3=Dark, 1=System) so
// the drawer header theme toggle persists through upstream settings and flows
// cleanly through React -> DOM -> theme_sync.
func PatchUpstreamThemeModeBridge(content string) (string, bool) {
	if strings.Contains(content, "__agUpstreamThemeModeBridge") {
		return content, false
	}
	idx := reUpstreamThemeModeProvider.FindStringSubmatchIndex(content)
	if idx == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Upstream themeModeProvider pattern did not match for PatchUpstreamThemeModeBridge")
		return content, false
	}
	getVar := submatchGroup(content, idx, 1)
	pushVar := submatchGroup(content, idx, 2)
	persistFn := submatchGroup(content, idx, 3)
	scopeArg := submatchGroup(content, idx, 4)
	repl := fmt.Sprintf(
		`themeModeProvider:(()=>{/*__agUpstreamThemeModeBridge*/var _p={getState:()=>%s.getState(),onDidChange:%s.onDidChange,pushUpdate:%s=>{switch(%s){case 2:%s=2;break;case 3:%s=1;break;case 1:%s=3;break;default:%s=1}%s(%s,%s)}};try{window.__agUpstreamThemeMode={get:()=>_p.getState(),set:v=>_p.pushUpdate(v)}}catch(_){}return _p})()`,
		getVar, getVar, pushVar, pushVar, pushVar, pushVar, pushVar, pushVar, persistFn, scopeArg, pushVar,
	)
	content = content[:idx[0]] + repl + content[idx[1]:]
	fmt.Println("[web-patch] Successfully patched upstream theme mode bridge (__agUpstreamThemeModeBridge)")
	return content, true
}

// VerifyAmbientGlassTheme returns any failed verification checks for the
// Ambient Glass upstream theme patch.
func VerifyAmbientGlassTheme(content string) []string {
	checks := []struct {
		name string
		ok   bool
	}{
		{"ambient_glass:marker", strings.Contains(content, "__agAmbientGlassThemePatch")},
		{"ambient_glass:preset_set", strings.Contains(content, `"Default Dark;Ambient Glass;Catppuccin;`)},
		{"ambient_glass:preset_seeds", strings.Contains(content, `"Ambient Glass":{background:"#04060D",foregroundOverride:"#F5F7FF",primary:"#4F7CFF"}`)},
		{"ambient_glass:syntax_palette", strings.Contains(content, `"Ambient Glass":{comment:"#7E92BE",punctuation:"#9EB1DA"`)},
		{"ambient_glass:n0c_hook", reVerifyAmbientN0c.MatchString(content)},
		{"ambient_glass:k6e_mode_hook", reVerifyAmbientK6e.MatchString(content)},
		{"ambient_glass:xterm_transparency", reVerifyAmbientXt.MatchString(content)},
		{"ambient_glass:xterm_spinner_gate", reVerifyAmbientSpin.MatchString(content)},
		{"ambient_glass:xterm_theme_hook", strings.Contains(content, `window.__agAmbientTheme?.getTerminalTheme?.()`)},
		{"ambient_glass:sidecar_theme_hook", strings.Contains(content, `window.__agAmbientTheme?.getSidecarThemePayload?.(`)},
	}
	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	return failed
}
