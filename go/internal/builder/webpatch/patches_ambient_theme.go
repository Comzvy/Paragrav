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

	k6eTarget := `m=(0,H.useCallback)(W=>{W!==g&&d(W)},[d,g])`
	k6eRepl := `m=(0,H.useCallback)(W=>{try{window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(W)}catch(_){}W!==g&&d(W)},[d,g])`

	if !strings.Contains(content, icTarget) ||
		!strings.Contains(content, e3Target) ||
		!strings.Contains(content, uhdTarget) ||
		!strings.Contains(content, n0cTarget) ||
		!strings.Contains(content, k6eTarget) {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: Ambient Glass theme patterns did not match (I_c=%v, e3=%v, UHd=%v, n0c=%v, k6e=%v)\n",
			strings.Contains(content, icTarget),
			strings.Contains(content, e3Target),
			strings.Contains(content, uhdTarget),
			strings.Contains(content, n0cTarget),
			strings.Contains(content, k6eTarget),
		)
		return content, false
	}

	content = strings.Replace(content, icTarget, icRepl, 1)
	content = strings.Replace(content, e3Target, e3Repl, 1)
	content = strings.Replace(content, uhdTarget, uhdRepl, 1)
	content = strings.Replace(content, n0cTarget, n0cRepl, 1)
	content = strings.Replace(content, k6eTarget, k6eRepl, 1)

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
		{"ambient_glass:n0c_hook", strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeApplied?.(l,L_[l]||"",Q_?.customSeeds)`)},
		{"ambient_glass:k6e_mode_hook", strings.Contains(content, `window.__agAmbientTheme?.onUpstreamThemeModeSelected?.(W)`)},
	}
	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	return failed
}
