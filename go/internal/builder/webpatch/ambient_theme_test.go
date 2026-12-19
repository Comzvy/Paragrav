package webpatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchAmbientGlassThemeSnippetAndIdempotent(t *testing.T) {
	sample := strings.Join([]string{
		`var I_c={dark:new Set("Default Dark;Catppuccin;Dracula;Everforest;Gruvbox Material;Monokai;Nord;One Dark Pro;Tokyo Night;Solarized Dark;Vesper".split(";"))};`,
		`var e3={light:{},dark:{Vesper:{className:"#FFC799",regex:"#A0A0A0"}}};e3.light["Legacy Light"]=e3.light["Default Light"];`,
		`var UHd={dark:{"Default Dark":{background:"#101010",foregroundOverride:"#cccccc",primary:"#007acc"},Catppuccin:{background:"#24273A"}}};`,
		"function n0c(){if(true){document.documentElement.style.colorScheme=g===3?\"dark\":\"light\";document.body.style.color=\"var(--foreground)\";document.body.style.backgroundColor=\"var(--body-background, var(--background))\";document.documentElement.style.fontSize=\"16px\";c&&(Q_c(),\nl0c())}}",
		`var m=(0,H.useCallback)(W=>{W!==g&&d(W)},[d,g]);`,
	}, "\n")

	patched, mod := PatchAmbientGlassTheme(sample)
	if !mod {
		t.Fatalf("expected PatchAmbientGlassTheme to modify sample")
	}
	if failed := VerifyAmbientGlassTheme(patched); len(failed) != 0 {
		t.Fatalf("VerifyAmbientGlassTheme failed: %v", failed)
	}

	// Idempotent second pass must not modify content again.
	patched2, mod2 := PatchAmbientGlassTheme(patched)
	if mod2 {
		t.Fatalf("expected second PatchAmbientGlassTheme pass to be a no-op")
	}
	if patched2 != patched {
		t.Fatalf("expected second pass output to match first pass")
	}
}

func TestPatchAmbientGlassThemeRealMainJS(t *testing.T) {
	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	patched, mod := PatchAmbientGlassTheme(content)
	if !mod {
		t.Fatalf("expected PatchAmbientGlassTheme to patch real web/main.js")
	}
	if failed := VerifyAmbientGlassTheme(patched); len(failed) != 0 {
		t.Fatalf("VerifyAmbientGlassTheme failed on real web/main.js: %v", failed)
	}
}
