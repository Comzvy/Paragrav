package webpatch

import (
	"fmt"
	"os"
	"strings"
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

	e3Target := `className:"#FFC799",regex:"#A0A0A0"}}};e3.light["Legacy Light"]=e3.light["Default Light"];`
	e3Repl := `className:"#FFC799",regex:"#A0A0A0"},"Ambient Glass":{comment:"#7E92BE",punctuation:"#9EB1DA",property:"#93C5FD",deleted:"#FF7B93",inserted:"#6EE7B7",tag:"#7AA2FF",constant:"#A5B4FC",number:"#F9A8D4",string:"#7DD3FC",variable:"#F5F7FF",attrValue:"#6EE7B7",keyword:"#C084FC",function:"#60A5FA",className:"#93C5FD",regex:"#A5B4FC"}}};e3.light["Legacy Light"]=e3.light["Default Light"];`

	uhdTarget := `dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},Catppuccin:`
	uhdRepl := `dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},"Ambient Glass":{background:"#04060D",foregroundOverride:"#F5F7FF",primary:"#4F7CFF"},Catppuccin:`

	n0cTarget := "document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";c&&(Q_c(),\nl0c())}}"
	n0cRepl := "/*__agAmbientGlassThemePatch*/document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";try{document.documentElement.setAttribute(\"data-agy-preset\",L_[l]||\"\");window.__agAmbientTheme?.onUpstreamThemeApplied?.(l,L_[l]||\"\",Q_?.customSeeds)}catch(_){}c&&(Q_c(),\nl0c())}}"
	n0cTargetV243 := "document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";c&&($9c(),\nx$c())}}"
	n0cReplV243 := "/*__agAmbientGlassThemePatch*/document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";try{document.documentElement.setAttribute(\"data-agy-preset\",j_[l]||\"\");window.__agAmbientTheme?.onUpstreamThemeApplied?.(l,j_[l]||\"\",m_?.customSeeds)}catch(_){}c&&($9c(),\nx$c())}}"
	if !strings.Contains(content, n0cTarget) && strings.Contains(content, n0cTargetV243) {
		n0cTarget, n0cRepl = n0cTargetV243, n0cReplV243
	}

	k6eTarget := `m=(0,H.useCallback)(W=>{W!==g&&d(W)},[d,g])`
	k6eRepl := `m=(0,H.useCallback)(W=>{try{window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(W)}catch(_){}W!==g&&d(W)},[d,g])`
	k6eTargetV243 := `m=(0,I.useCallback)(Y=>{Y!==g&&d(Y)},[d,g])`
	k6eReplV243 := `m=(0,I.useCallback)(Y=>{try{window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(Y)}catch(_){}Y!==g&&d(Y)},[d,g])`
	if !strings.Contains(content, k6eTarget) && strings.Contains(content, k6eTargetV243) {
		k6eTarget, k6eRepl = k6eTargetV243, k6eReplV243
	}

	xtermOptsTarget := `cursorBlink:!0,theme:n,fontSize:13,minimumContrastRatio:4.5`
	xtermOptsRepl := `cursorBlink:!0,allowTransparency:!0,theme:n,fontSize:13,minimumContrastRatio:4.5`

	// Upstream `$se` renders `<nE size={40} />` unconditionally behind `<div ref={t}>`,
	// relying on xterm's opaque background to occlude it. With `allowTransparency:!0`
	// and Ambient Glass's transparent xterm viewport (`#04071200` / `#F6F8FC00`), that
	// hidden spinner bleeds through and spins indefinitely over the active terminal
	// (and wastes 60fps CSS animations in opaque themes too). Gate it on `!(E&&y)` so
	// React unmounts the spinner as soon as `y.open(S)` completes (`F(!0)`).
	termSpinnerTarget := `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onFocus:c,onMouseUp:N},H.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},H.createElement(nE,{size:40})),H.createElement("div",{className:"w-full h-full relative",ref:t}),`
	termSpinnerRepl := `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onFocus:c,onMouseUp:N},!(E&&y)&&H.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},H.createElement(nE,{size:40})),H.createElement("div",{className:"w-full h-full relative",ref:t}),`
	termSpinnerTargetV243 := `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onContextMenu:p,onFocus:q},I.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},I.createElement(qF,{size:40})),I.createElement("div",{className:"w-full h-full relative",ref:y}),`
	termSpinnerReplV243 := `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onContextMenu:p,onFocus:q},!(L&&D)&&I.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},I.createElement(qF,{size:40})),I.createElement("div",{className:"w-full h-full relative",ref:y}),`
	if !strings.Contains(content, termSpinnerTarget) && strings.Contains(content, termSpinnerTargetV243) {
		termSpinnerTarget, termSpinnerRepl = termSpinnerTargetV243, termSpinnerReplV243
	}

	wKcTarget := "function wKc(){var a=vKc(\"--foreground\",\"#333333\"),b=vKc(\"--background\",\"#FFFFFE\"),c=vKc(\"--selection\",vKc(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar DX={useTerminalTheme(){var [a,b]=(0,H.useState)(()=>wKc());(0,H.useEffect)(()=>{var c=new MutationObserver(()=>{b(wKc())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\"]});return()=>c.disconnect()},[]);return a}"
	wKcRepl := "function wKc(){try{var d=window.__agAmbientTheme?.getTerminalTheme?.();if(d)return d}catch(_){}var a=vKc(\"--foreground\",\"#333333\"),b=vKc(\"--background\",\"#FFFFFE\"),c=vKc(\"--selection\",vKc(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar DX={useTerminalTheme(){var [a,b]=(0,H.useState)(()=>wKc());(0,H.useEffect)(()=>{var c=new MutationObserver(()=>{b(wKc())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\",\"data-agy-ambient\"]});return()=>c.disconnect()},[]);return a}"
	wKcTargetV243 := "function Hef(){var a=Gef(\"--foreground\",\"#333333\"),b=Gef(\"--background\",\"#FFFFFE\"),c=Gef(\"--selection\",Gef(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar Ief={useTerminalTheme(){var [a,b]=(0,I.useState)(()=>Hef());(0,I.useEffect)(()=>{var c=new MutationObserver(()=>{b(Hef())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\"]});return()=>c.disconnect()},[]);return a}"
	wKcReplV243 := "function Hef(){try{var d=window.__agAmbientTheme?.getTerminalTheme?.();if(d)return d}catch(_){}var a=Gef(\"--foreground\",\"#333333\"),b=Gef(\"--background\",\"#FFFFFE\"),c=Gef(\"--selection\",Gef(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar Ief={useTerminalTheme(){var [a,b]=(0,I.useState)(()=>Hef());(0,I.useEffect)(()=>{var c=new MutationObserver(()=>{b(Hef())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\",\"data-agy-ambient\"]});return()=>c.disconnect()},[]);return a}"
	if !strings.Contains(content, wKcTarget) && strings.Contains(content, wKcTargetV243) {
		wKcTarget, wKcRepl = wKcTargetV243, wKcReplV243
	}

	wSdTarget := "a.current.contentWindow?.postMessage({type:\"theme-change\",payload:{theme:c.label,\nthemeType:c.type,cssVariables:k}},\"*\")"
	wSdRepl := "a.current.contentWindow?.postMessage({type:\"theme-change\",payload:window.__agAmbientTheme?.getSidecarThemePayload?.({theme:c.label,themeType:c.type,cssVariables:k})||{theme:c.label,\nthemeType:c.type,cssVariables:k}},\"*\")"

	if !strings.Contains(content, icTarget) ||
		!strings.Contains(content, e3Target) ||
		!strings.Contains(content, uhdTarget) ||
		!strings.Contains(content, n0cTarget) ||
		!strings.Contains(content, k6eTarget) ||
		!strings.Contains(content, xtermOptsTarget) ||
		!strings.Contains(content, termSpinnerTarget) ||
		!strings.Contains(content, wKcTarget) ||
		!strings.Contains(content, wSdTarget) {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: Ambient Glass theme patterns did not match (I_c=%v, e3=%v, UHd=%v, n0c=%v, k6e=%v, xterm=%v, termSpinner=%v, wKc=%v, wSd=%v)\n",
			strings.Contains(content, icTarget),
			strings.Contains(content, e3Target),
			strings.Contains(content, uhdTarget),
			strings.Contains(content, n0cTarget),
			strings.Contains(content, k6eTarget),
			strings.Contains(content, xtermOptsTarget),
			strings.Contains(content, termSpinnerTarget),
			strings.Contains(content, wKcTarget),
			strings.Contains(content, wSdTarget),
		)
		return content, false
	}

	content = strings.Replace(content, icTarget, icRepl, 1)
	content = strings.Replace(content, e3Target, e3Repl, 1)
	content = strings.Replace(content, uhdTarget, uhdRepl, 1)
	content = strings.Replace(content, n0cTarget, n0cRepl, 1)
	content = strings.Replace(content, k6eTarget, k6eRepl, 1)
	content = strings.Replace(content, xtermOptsTarget, xtermOptsRepl, 1)
	content = strings.Replace(content, termSpinnerTarget, termSpinnerRepl, 1)
	content = strings.Replace(content, wKcTarget, wKcRepl, 1)
	content = strings.Replace(content, wSdTarget, wSdRepl, 1)

	fmt.Println("[web-patch] Successfully patched Ambient Glass theme preset & hooks (__agAmbientGlassThemePatch)")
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
		{"ambient_glass:n0c_hook", strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeApplied?.(l,L_[l]||"",Q_?.customSeeds)`) || strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeApplied?.(l,j_[l]||"",m_?.customSeeds)`)},
		{"ambient_glass:k6e_mode_hook", strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(W)`) || strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(Y)`)},
		{"ambient_glass:xterm_transparency", strings.Contains(content, `cursorBlink:!0,allowTransparency:!0,theme:n,fontSize:13`)},
		{"ambient_glass:xterm_spinner_gate", strings.Contains(content, `!(E&&y)&&H.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},H.createElement(nE,{size:40}))`) || strings.Contains(content, `!(L&&D)&&I.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},I.createElement(qF,{size:40}))`)},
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
