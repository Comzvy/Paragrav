package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
		`Q=new U({cursorBlink:!0,theme:n,fontSize:13,minimumContrastRatio:4.5,screenReaderMode:Lo});`,
		`return H.createElement("div",{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onFocus:c,onMouseUp:N},H.createElement("div",{className:"pointer-events-none absolute inset-0 flex items-center justify-center"},H.createElement(nE,{size:40})),H.createElement("div",{className:"w-full h-full relative",ref:t}),z&&H.createElement("div",null));`,
		"function wKc(){var a=vKc(\"--foreground\",\"#333333\"),b=vKc(\"--background\",\"#FFFFFE\"),c=vKc(\"--selection\",vKc(\"--editor-selection-background\",\"#00000040\"));return{foreground:a,background:b,cursor:a,cursorAccent:b,selectionBackground:c}}\nvar DX={useTerminalTheme(){var [a,b]=(0,H.useState)(()=>wKc());(0,H.useEffect)(()=>{var c=new MutationObserver(()=>{b(wKc())});c.observe(document.documentElement,{attributes:!0,attributeFilter:[\"class\",\"style\"]});return()=>c.disconnect()},[]);return a}};",
		"function wSd(a,b){a.current.contentWindow?.postMessage({type:\"theme-change\",payload:{theme:c.label,\nthemeType:c.type,cssVariables:k}},\"*\")}",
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

func TestAmbientThemeCssInvariantsAndCoverage(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stylesPath := filepath.Join(repoRoot, "web", "src", "patches", "ambient_theme", "styles.js")
	raw, err := os.ReadFile(stylesPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", stylesPath, err)
	}
	src := string(raw)

	desktopCssPath := filepath.Join(repoRoot, "desktop", "assets", "desktop-ergonomics.css")
	desktopRaw, err := os.ReadFile(desktopCssPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", desktopCssPath, err)
	}
	desktopCss := string(desktopRaw)

	// Extract only the CSS string lines inside getAmbientThemeCss() (excluding JS doc comments).
	startIdx := strings.Index(src, "function getAmbientThemeCss()")
	if startIdx == -1 {
		t.Fatalf("getAmbientThemeCss() not found in styles.js")
	}
	cssSection := src[startIdx:]

	forbidden := []string{
		"background-attachment: fixed",
		"background-attachment:fixed",
		"filter: blur(",
		"filter:blur(",
		"transition: all",
		"transition:all",
		":has(",
		`data-testid="pane-titlebar"`,
		".agy-session-speaker-pill",
		".agy-session-speaker-badge",
		"--agy-amb-sheen-sticky",
		"--agy-amb-pane-bg",
		"--agy-amb-drag-modal-bg",
		"var(--agy-amb-deep-rgb",
		"var(--agy-amb-pill-rgb",
		"#070C20",
	}
	for _, bad := range forbidden {
		// Note: "backdrop-filter: blur(" contains substring "filter: blur(" so check standalone filter: blur
		if bad == "filter: blur(" || bad == "filter:blur(" {
			cleaned := strings.ReplaceAll(cssSection, "-webkit-backdrop-filter", "")
			cleaned = strings.ReplaceAll(cleaned, "backdrop-filter", "")
			if strings.Contains(cleaned, bad) {
				t.Fatalf("styles.js must not use expensive %q on ambient glow or UI layers", bad)
			}
			continue
		}
		if strings.Contains(cssSection, bad) {
			t.Fatalf("styles.js must not contain forbidden pattern %q", bad)
		}
	}

	// Single-Light-Source Strict Invariants:
	// 1. var(--agy-amb-canvas-bg) MUST be referenced STRICTLY ONCE in styles.js (inside
	//    #agy-ambient-glass-bg::before) and ZERO times in desktop-ergonomics.css.
	canvasRefCount := strings.Count(cssSection, "var(--agy-amb-canvas-bg)")
	if canvasRefCount != 1 {
		t.Fatalf("expected strictly 1 consumer of var(--agy-amb-canvas-bg) (the single root #agy-ambient-glass-bg::before), got %d", canvasRefCount)
	}
	if strings.Contains(desktopCss, "--agy-amb-canvas-bg") {
		t.Fatalf("desktop-ergonomics.css must NOT re-bake --agy-amb-canvas-bg onto Desktop modals or panels")
	}
	for _, badDesktop := range []string{"--agy-amb-pane-bg", "var(--agy-amb-rgb", "var(--agy-amb-deep-rgb", "var(--agy-amb-pill-rgb"} {
		if strings.Contains(desktopCss, badDesktop) {
			t.Fatalf("desktop-ergonomics.css must NOT contain per-panel colored glow/fill token %q", badDesktop)
		}
	}
	// Every Windows Desktop light-mode override (`html:not(.dark)...`) MUST exclude Ambient Glass
	// (`:not([data-agy-ambient="true"])`) so Ambient Light mode overlays never get forced solid #FFFFFF!
	if strings.Contains(desktopCss, `html:not(.dark)[data-agy-desktop-platform="windows"]`) {
		t.Fatalf("desktop-ergonomics.css contains unguarded html:not(.dark)[data-agy-desktop-platform=\"windows\"] rule that clobbers Ambient Light mode")
	}
	if !strings.Contains(desktopCss, `--agy-amb-active-accent-rgb`) {
		t.Fatalf("desktop-ergonomics.css sash hover must use mode-aware --agy-amb-active-accent-rgb")
	}

	// 2. var(--agy-amb-rgb must appear ONLY inside the two --agy-amb-canvas-bg: declarations
	//    (Night & Light root light source), NEVER on cards, menus, popovers, pills, sidebars, or modals.
	stripCssComments := func(s string) string {
		for {
			start := strings.Index(s, "/*")
			if start == -1 {
				return s
			}
			end := strings.Index(s[start+2:], "*/")
			if end == -1 {
				return s[:start]
			}
			s = s[:start] + s[start+2+end+2:]
		}
	}
	cssNoComments := stripCssComments(cssSection)
	// Strip the two --agy-amb-canvas-bg: ... ; declarations and verify zero remaining var(--agy-amb-rgb references.
	strippedCanvasDecls := cssNoComments
	for {
		idx := strings.Index(strippedCanvasDecls, "--agy-amb-canvas-bg:")
		if idx == -1 {
			break
		}
		semi := strings.Index(strippedCanvasDecls[idx:], ";")
		if semi == -1 {
			t.Fatalf("unterminated --agy-amb-canvas-bg declaration in styles.js")
		}
		strippedCanvasDecls = strippedCanvasDecls[:idx] + strippedCanvasDecls[idx+semi+1:]
	}
	if strings.Contains(strippedCanvasDecls, "var(--agy-amb-rgb") {
		t.Fatalf("var(--agy-amb-rgb) must appear ONLY inside root --agy-amb-canvas-bg definitions, never on cards/menus/popovers/pills")
	}

	// 3. Pure-opacity GPU Ambient Breathing Glow invariants:
	breatheAnchor := "@keyframes agyAmbGlowBreathe {"
	breatheIdx := strings.Index(cssNoComments, breatheAnchor)
	if breatheIdx == -1 {
		t.Fatalf("expected %q in styles.js for GPU-composited breathing glow", breatheAnchor)
	}
	breatheEnd := strings.Index(cssNoComments[breatheIdx:], "/* ===")
	if breatheEnd == -1 {
		breatheEnd = len(cssNoComments) - breatheIdx
	}
	breatheChunk := cssNoComments[breatheIdx : breatheIdx+breatheEnd]
	// Isolate the @keyframes agyAmbGlowBreathe block (balanced braces).
	kfBodyStart := strings.Index(breatheChunk, "{")
	depth := 0
	kfEnd := -1
	for i := kfBodyStart; i < len(breatheChunk); i++ {
		if breatheChunk[i] == '{' {
			depth++
		} else if breatheChunk[i] == '}' {
			depth--
			if depth == 0 {
				kfEnd = i
				break
			}
		}
	}
	if kfEnd == -1 {
		t.Fatalf("unbalanced braces in @keyframes agyAmbGlowBreathe")
	}
	kfBody := breatheChunk[kfBodyStart+1 : kfEnd]
	if !strings.Contains(kfBody, "opacity:") {
		t.Fatalf("@keyframes agyAmbGlowBreathe must animate opacity")
	}
	for _, bannedKfProp := range []string{"background", "filter", "box-shadow", "transform", "width", "height"} {
		if strings.Contains(kfBody, bannedKfProp) {
			t.Fatalf("@keyframes agyAmbGlowBreathe must animate strictly opacity (found forbidden %q)", bannedKfProp)
		}
	}
	for _, breatheGuard := range []string{
		`html[data-agy-ambient="true"][data-agy-ambient-breathe="true"][data-agy-ai-working="true"] #agy-ambient-glass-bg::before`,
		`transition: opacity 600ms ease-out;`,
		`html[data-agy-ambient="true"][data-agy-ambient-paused="true"] #agy-ambient-glass-bg::before`,
		`html[data-agy-ambient="true"].agy-swipe-active #agy-ambient-glass-bg::before`,
		`animation-play-state: paused !important;`,
		`@media (prefers-reduced-motion: reduce)`,
		`transition: none !important;`,
		`.agy-amb-preview-glow[data-breathing="true"]`,
	} {
		if !strings.Contains(cssSection, breatheGuard) {
			t.Fatalf("missing Ambient Breathing lifecycle/accessibility guard %q in styles.js", breatheGuard)
		}
	}
	// Full-screen breathing MUST NOT animate unconditionally while idle (must require [data-agy-ai-working="true"]).
	if strings.Contains(cssNoComments, `html[data-agy-ambient="true"][data-agy-ambient-breathe="true"] #agy-ambient-glass-bg::before`) {
		t.Fatalf("styles.js must NOT animate #agy-ambient-glass-bg::before without [data-agy-ai-working=\"true\"] gate")
	}
	// Base idle #agy-ambient-glass-bg::before must NOT hold will-change: opacity (only while [data-agy-ai-working="true"]).
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := strings.TrimSpace(block[:brace])
		bodyPart := block[brace+1:]
		if headerPart == "#agy-ambient-glass-bg::before" {
			if strings.Contains(bodyPart, "will-change:") {
				t.Fatalf("idle #agy-ambient-glass-bg::before must NOT set will-change (only while actively breathing)")
			}
			if !strings.Contains(bodyPart, "transition: opacity 600ms ease-out") {
				t.Fatalf("#agy-ambient-glass-bg::before must define smooth 600ms ease-out opacity settle transition")
			}
		}
		if strings.Contains(headerPart, `html[data-agy-ambient="true"][data-agy-ambient-breathe="true"][data-agy-ai-working="true"] #agy-ambient-glass-bg::before`) {
			if !strings.Contains(bodyPart, "will-change: opacity;") {
				t.Fatalf("AI-working breathing rule must set will-change: opacity")
			}
			if !strings.Contains(bodyPart, "animation: agyAmbGlowBreathe 9s ease-in-out infinite;") {
				t.Fatalf("AI-working breathing rule must run agyAmbGlowBreathe")
			}
		}
	}
	// Fast-glass shadow blocks must target body[data-agy-custom-theme="true"] and have zero duplicate Light blocks.
	for _, fastGuard := range []string{
		`html[data-agy-ambient="true"][data-agy-ambient-fast="true"]:not([data-agy-ambient-mode="light"]) body[data-agy-custom-theme="true"]`,
		`html[data-agy-ambient="true"][data-agy-ambient-fast="true"][data-agy-ambient-mode="light"] body[data-agy-custom-theme="true"]`,
	} {
		if !strings.Contains(cssSection, fastGuard) {
			t.Fatalf("missing fast-glass body-scoped shadow selector %q in styles.js", fastGuard)
		}
	}
	if strings.Contains(cssSection, `html[data-agy-ambient="true"][data-agy-ambient-mode="light"][data-agy-ambient-fast="true"]`) {
		t.Fatalf("duplicate Light fast-glass shadow block found in styles.js")
	}

	// 4. Verify in-flow scrolling surfaces stay zero-blur while floating overlays & scrolled sticky
	//    headers stay steady across touch/drag and drop blur only under prefers-reduced-transparency: reduce.
	stickyFrostAnchor := "11b. Scroll-Activated Frosted Sticky Headers"
	stickyFrostIdx := strings.Index(cssSection, stickyFrostAnchor)
	if stickyFrostIdx == -1 {
		t.Fatalf("expected Section 11b scroll-activated sticky frost block %q in styles.js", stickyFrostAnchor)
	}
	reducedRelIdx := strings.Index(cssSection[stickyFrostIdx:], "@media (prefers-reduced-transparency: reduce)")
	if reducedRelIdx == -1 {
		t.Fatalf("expected prefers-reduced-transparency block after Section 11b")
	}
	reducedIdx := stickyFrostIdx + reducedRelIdx
	afterReduced := cssSection[reducedIdx:]
	if strings.Contains(afterReduced, "backdrop-filter: blur(") {
		t.Fatalf("found backdrop-filter: blur(...) after prefers-reduced-transparency block (preview card/orbs must stay zero-blur)")
	}
	for _, reqReduced := range []string{
		"--agy-amb-sticky-backdrop: none;",
		"--agy-amb-section-sticky-backdrop: none;",
		"--agy-amb-overlay-backdrop: none;",
		"--agy-amb-popover-backdrop: none;",
		"--agy-amb-sticky-scrim: var(--agy-amb-sticky, var(--agy-amb-base, #03050C));",
		"--agy-amb-section-sticky-grad: linear-gradient(180deg, var(--agy-amb-sticky, var(--agy-amb-base, #03050C)) 0%, var(--agy-amb-sticky, var(--agy-amb-base, #03050C)) 100%);",
		`html[data-agy-ambient="true"] body[data-agy-theme]`,
		`html[data-agy-ambient="true"][data-agy-ambient-mode="light"]`,
		"--agy-amb-sticky-scrim: #F6F8FC;",
		"--agy-amb-section-sticky-grad: linear-gradient(180deg, #F6F8FC 0%, #F6F8FC 100%);",
		"bottom: 0 !important;",
		"mask-image: none !important;",
	} {
		if !strings.Contains(afterReduced, reqReduced) {
			t.Fatalf("prefers-reduced-transparency block missing required Night/Light fallback %q", reqReduced)
		}
	}
	// Scrolling/in-flow multi-item surfaces must NEVER be in any rule block that applies backdrop-filter blur.
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		appliesBlur := strings.Contains(bodyPart, "backdrop-filter: blur(") ||
			strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-overlay-backdrop)") ||
			strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-popover-backdrop)") ||
			strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-sticky-backdrop") ||
			strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-section-sticky-backdrop")
		if !appliesBlur {
			continue
		}
		for _, mustNotBlur := range []string{
			".agy-user-bubble",
			".surface-composer",
			".agy-term-toolbar",
			".agy-card",
			".agy-teammate-bubble",
			"code-gutter",
			"div.bg-background.sticky.top-0.z-20.w-full",
		} {
			if strings.Contains(headerPart, mustNotBlur) {
				t.Fatalf("in-flow scrolling surface %q must never receive backdrop-filter blur (block: %s)", mustNotBlur, strings.TrimSpace(headerPart))
			}
		}
	}

	// Verify Issue 2 (Android drawer bleed-through & seasonal white line / x button artifacts),
	// Issue 3 (universal menu coverage), Single-Light-Source, Breathing, and Ambient Light mode tokens.
	requiredSelectors := []string{
		// Single root light, Night/Light tokens, and GPU breathing
		"--agy-amb-canvas-bg:",
		"--agy-amb-base: #03050C;",
		"--agy-amb-base: #F6F8FC;",
		`html[data-agy-ambient="true"][data-agy-ambient-mode="light"]`,
		"--agy-amb-fg: #0F172A;",
		"--agy-amb-sticky-scrim: rgba(246, 248, 252, 0.84);",
		"--agy-amb-overlay-backdrop:",
		"--agy-amb-popover-backdrop:",
		"--agy-amb-glass-sticky:",
		"--agy-amb-sticky-scrim:",
		"--agy-amb-sticky-backdrop:",
		"--agy-amb-sticky-backdrop-lg:",
		"--agy-amb-section-sticky-grad:",
		"--agy-amb-section-sticky-backdrop:",
		"agyAmbGlowBreathe",
		"agyAmbPushDrawerReveal",
		"agy-gem-settings-modal-open",
		`body.agy-gem-settings-modal-open #root > [data-testid="modal-backdrop"]`,
		`body.agy-gem-settings-modal-open > [data-testid="modal-backdrop"]`,
		`html[data-agy-ambient="true"] body.theme-light pre[class*="language-"]`,
		`html[data-agy-ambient="true"] body.theme-light :not(pre) > code[class*="language-"]`,
		"[data-agy-scrolled=\"true\"]",
		"[data-agy-sticky-pinned=\"true\"]",
		"[data-agy-scrolled-x=\"true\"] [data-testid=\"code-gutter\"].sticky",
		".sticky.top-0.bg-background:not(.agy-pill)",
		".sticky.top-0.bg-sidebar",
		".sticky.top-0.bg-secondary",
		"[data-testid=\"conversation-list-sidebar\"] + [data-testid=\"bottom-sticky-shelves\"]",
		`[data-testid="bottom-sticky-shelves"] .group\\/section-header`,
		`[data-testid="plugins-section-header"]`,
		`[data-sidebar-scroll-container="true"] .group\\/section-header`,
		`[role="navigation"] .group\\/section-header`,
		`[data-testid="conversation-list-sidebar"][data-agy-scrolled="true"] [style*="position: sticky"]::before`,
		`[data-sidebar-scroll-container="true"][data-agy-sticky-pinned="true"] [data-testid="conversation-list-sidebar"] [style*="position: sticky"]::before`,
		`[data-testid="conversation-list-sidebar"].px-2[data-agy-scrolled="true"] [style*="position: sticky"]::before`,
		".settings-modal-container div.surface-opaque.z-50 > div",
		".agy-gem-settings-shell > div.surface-opaque.z-50 > div",
		".pdf-sdk-root .comments-header-bar",
		".agy-shell:not(.agy-gem-drawer-open):not(.agy-gem-drawer-pushing):not(.agy-gem-drawer-animating) [data-testid=\"sidebar-popover-backdrop\"] + div[role=\"dialog\"]",
		".agy-gem-settings-shell:not(.agy-gem-settings-drawer-open):not(.agy-gem-settings-drawer-pushing):not(.agy-gem-settings-drawer-animating):not(.agy-gem-settings-drawer-closing) [data-testid=\"settings-menu-drawer\"]",
		".agy-shell div.absolute.right-0.z-50 > div.bg-background",
		"data-testid=\"window-controls-reserve\"",
		"data-testid=\"pane-title-bar\"",
		"holiday-snow-overlay",
		"holiday-frost-overlay",
		"holiday-frost-dismiss-button",
		"autoscroll-top-fade",
		// Issue 3: Swarm / Coordinator / Subagents / Agent Board Sidecar / Feeds
		".agy-teammate-bubble",
		".agy-agent-bubble",
		".agy-session-speaker-avatar",
		".agy-session-speaker-name",
		"coordinator-worker-card",
		"remote-swarm-board-pill",
		"sidecars-view",
		"iframe[data-testid=\"sidecar-iframe\"]",
		"article[data-testid=\"feed-card\"]",
		"subagent-tab-content",
		// Issue 3: Terminal & xterm.js
		"bottom-terminal-panel",
		"standalone-terminal-view",
		"terminal-tab-surface",
		".agy-term-host",
		".xterm-viewport",
		`[data-testid="terminal-active"].agy-term-host > div.pointer-events-none.absolute.inset-0`,
		".agy-term-toolbar:not(.collapsed)",
		".agy-term-key",
		// Issue 3: Conversation, Code, Diffs, Tool Calls, PDF, Media Zoom
		".agy-user-bubble",
		".agy-thinking",
		"mcp-tool-step",
		"run-command",
		".md-code-surface",
		"pre[class*=\"language-\"]",
		"changed-files-card",
		"tab-file-tree-sidebar",
		".pdf-sdk-root",
		".agy-mz-toolbar",
		// Issue 3: Settings, BYOK AI Models, Catalogue, Google Accounts, Remote Desktop, Updates, FastPick, Sheets
		".settings-modal-container",
		".agy-upd-card",
		".agy-upd-pill",
		".agy-upd-toggle-row",
		".agy-ai-modal",
		".agy-cat-modal",
		".agy-cat-shell",
		".agy-ga-modal",
		".agy-ga-banner",
		".agy-remote-modal",
		".agy-remote-status-overlay",
		".agy-swipe-card-shield",
		"[data-testid=\"sidebar-split\"] [role=\"navigation\"]",
		"[data-testid=\"conversation-view\"] div.absolute.bottom-0.pointer-events-none",
		"[data-testid=\"subagent-tab-conversation\"] div.absolute.bottom-0.pointer-events-none",
		"[data-testid=\"side-question-tab-conversation\"] div.absolute.bottom-0.pointer-events-none",
		"div[style*=\"linear-gradient\"][style*=\"var(--background)\"]",
		".agy-remote-byok-modes",
		".agy-remote-ws-tab-active",
		"customization-card",
		"data-testid=\"fastpick\"",
		".agy-picker-sheet",
		".agy-tel-picker-backdrop",
		".agy-tel-drawer-backdrop",
		".agy-tel-picker-sheet",
		".agy-tel-drawer",
		".agy-ga-picker-backdrop",
		".agy-ga-picker-sheet",
		".agy-ga-picker-head",
		".agy-ga-picker-list",
	}
	for _, sel := range requiredSelectors {
		if !strings.Contains(cssSection, sel) {
			t.Errorf("missing required Ambient Glass selector/token %q in styles.js", sel)
		}
	}

	// Regression guard (#61): Inline work/thought disclosures & changed-files summary rows must
	// NEVER receive glass card backgrounds/sheens/borders (must stay transparent & borderless).
	noGlassBoxTargets := []string{
		`.agy-thinking`,
		`[data-testid="worked-for-collapsible"]`,
		`[data-testid="thinking-collapsible-trigger"]`,
		`[data-testid="progress-updates-collapsible"]`,
		`[data-testid="changed-files-card"]`,
		`[data-testid="changed-files-card-header"]`,
		`.files-changed-header`,
	}
	foundBorderlessTarget := map[string]bool{}
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		for _, target := range noGlassBoxTargets {
			if !strings.Contains(headerPart, target) {
				continue
			}
			// Ignore child/review/hover selectors when checking the row container itself.
			if strings.Contains(headerPart, ":hover") || strings.Contains(headerPart, "> div") || strings.Contains(headerPart, "changed-files-card-review") {
				continue
			}
			if strings.Contains(bodyPart, "var(--agy-amb-glass-card)") ||
				strings.Contains(bodyPart, "var(--agy-amb-sheen-card)") ||
				strings.Contains(bodyPart, "var(--gem-code-header)") ||
				strings.Contains(bodyPart, "border: 1px solid") {
				t.Fatalf("inline disclosure/summary %q must NOT be wrapped in a glass box/border (block: %s)", target, strings.TrimSpace(headerPart))
			}
			if strings.Contains(bodyPart, "background-color: transparent !important") &&
				strings.Contains(bodyPart, "background-image: none !important") &&
				strings.Contains(bodyPart, "border: none !important") &&
				strings.Contains(bodyPart, "box-shadow: none !important") {
				foundBorderlessTarget[target] = true
			}
		}
	}
	for _, target := range noGlassBoxTargets {
		if !foundBorderlessTarget[target] {
			t.Fatalf("expected explicit transparent/borderless/shadowless rule for %q in styles.js", target)
		}
	}
	if !strings.Contains(cssNoComments, `[data-testid="changed-files-card-review"]`) {
		t.Fatalf(`expected clean tappable styling for [data-testid="changed-files-card-review"] in styles.js`)
	}

	// Regression guard (#59): Subagent & Side-Question outer composer docks wrap .surface-composer
	// and must NEVER be styled with glass card fill/border/shadow (only transparent borderless dock).
	hasSubagentDockTransparent := false
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		if strings.Contains(headerPart, `[data-testid="subagent-tab-composer"]`) ||
			strings.Contains(headerPart, `[data-testid="side-question-tab-composer"]`) ||
			strings.Contains(headerPart, `[data-side-panel-composer]`) {
			if strings.Contains(bodyPart, "var(--agy-amb-glass-composer)") || strings.Contains(bodyPart, "border: 1px solid") {
				t.Fatalf("outer composer dock %q must NOT paint a rectangular glass box/border around .surface-composer", strings.TrimSpace(headerPart))
			}
			if strings.Contains(headerPart, `[data-testid="subagent-tab-composer"]`) &&
				strings.Contains(bodyPart, "background-color: transparent !important") &&
				strings.Contains(bodyPart, "border: none !important") &&
				strings.Contains(bodyPart, "box-shadow: none !important") {
				hasSubagentDockTransparent = true
			}
		}
	}
	if !hasSubagentDockTransparent {
		t.Fatalf(`expected explicit transparent/borderless/shadowless rule for [data-testid="subagent-tab-composer"] in styles.js`)
	}

	// Regression guard (#69): Overview Panel (single-card overlay/sibling/gutter + cards-layout cards)
	// and Base UI popovers/menus MUST receive high-legibility frosted glass (--agy-amb-glass-popover +
	// --agy-amb-popover-backdrop) and NEVER collide with in-flow card rules (backdrop-filter: none /
	// --agy-amb-glass-card) or Backdrop Root traps (contain: layout / isolation: isolate).
	hasOverviewSingleFrost := false
	hasOverviewCardFrost := false
	hasOverviewCardsWrapperTransparent := false
	hasAgyOverlayContainNone := false
	hasBackdropIsolationAuto := false
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		if strings.Contains(headerPart, ".animate-overview-panel") {
			isCardsWrapperOnly := strings.Contains(headerPart, ".animate-overview-panel.bg-transparent") ||
				(strings.Contains(headerPart, "[data-cards-overlay=\"true\"]") && !strings.Contains(headerPart, ":not([data-cards-overlay=\"true\"])"))
			if isCardsWrapperOnly {
				if strings.Contains(bodyPart, "background-color: transparent !important") &&
					strings.Contains(bodyPart, "backdrop-filter: none !important") {
					hasOverviewCardsWrapperTransparent = true
				}
			} else {
				if strings.Contains(bodyPart, "backdrop-filter: none") {
					t.Fatalf("floating Overview Panel %q must NOT be overridden with backdrop-filter: none", strings.TrimSpace(headerPart))
				}
				if strings.Contains(bodyPart, "var(--agy-amb-glass-card)") {
					t.Fatalf("floating Overview Panel %q must NOT use low-opacity in-flow --agy-amb-glass-card", strings.TrimSpace(headerPart))
				}
				if strings.Contains(bodyPart, "background-color: var(--agy-amb-glass-popover) !important") &&
					strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-popover-backdrop) !important") {
					hasOverviewSingleFrost = true
				}
			}
		}
		if strings.Contains(headerPart, `[data-testid="overview-panel-overview-card"]`) {
			if strings.Contains(bodyPart, "backdrop-filter: none") || strings.Contains(bodyPart, "var(--agy-amb-glass-card)") {
				t.Fatalf("floating overview-panel-overview-card must NOT receive backdrop-filter: none or --agy-amb-glass-card (block: %s)", strings.TrimSpace(headerPart))
			}
			if strings.Contains(bodyPart, "background-color: var(--agy-amb-glass-popover) !important") &&
				strings.Contains(bodyPart, "backdrop-filter: var(--agy-amb-popover-backdrop) !important") {
				hasOverviewCardFrost = true
			}
		}
		if strings.Contains(headerPart, `.agy-overlay`) && !strings.Contains(headerPart, "::before") && !strings.Contains(headerPart, "[role=") {
			if strings.Contains(bodyPart, "contain: none !important") {
				hasAgyOverlayContainNone = true
			}
		}
		if strings.Contains(headerPart, `[data-agy-swipe-backdrop="1"]`) && strings.Contains(bodyPart, "isolation: auto !important") {
			hasBackdropIsolationAuto = true
		}
	}
	if !hasOverviewSingleFrost {
		t.Fatalf("expected high-legibility frosted glass rule (--agy-amb-glass-popover + --agy-amb-popover-backdrop) for .animate-overview-panel in styles.js")
	}
	if !hasOverviewCardFrost {
		t.Fatalf("expected high-legibility frosted glass rule for [data-testid=\"overview-panel-overview-card\"] in styles.js")
	}
	if !hasOverviewCardsWrapperTransparent {
		t.Fatalf("expected transparent outer wrapper rule for .animate-overview-panel.bg-transparent / [data-cards-overlay=\"true\"] in styles.js")
	}
	if !hasAgyOverlayContainNone {
		t.Fatalf("expected contain: none !important on .agy-overlay in styles.js so sheets.js contain:layout never blocks ::before backdrop-filter")
	}
	if !hasBackdropIsolationAuto {
		t.Fatalf("expected isolation: auto !important on [data-agy-swipe-backdrop=\"1\"] in styles.js so custom modals blur live content behind them")
	}
	for _, reqOverlay := range []string{
		"--agy-amb-overlay-backdrop: blur(var(--agy-amb-overlay-blur, 24px)) saturate(140%);",
		"--agy-amb-popover-backdrop: blur(var(--agy-amb-popover-blur, 24px)) saturate(140%);",
		"--agy-amb-glass-popover: rgba(8, 11, 20, var(--agy-amb-popover-a, 0.84));",
		"--agy-amb-glass-modal: rgba(6, 9, 18, var(--agy-amb-modal-a, 0.86));",
		"--agy-amb-glass-popover: rgba(255, 255, 255, var(--agy-amb-popover-a, 0.88));",
		"--agy-amb-glass-modal: rgba(250, 251, 255, var(--agy-amb-modal-a, 0.90));",
		`[data-testid="overview-panel-host"] .animate-overview-panel:not(.bg-transparent):not([data-cards-overlay="true"])`,
		`[data-testid="overview-panel-host-overlay"]:not(.bg-transparent):not([data-cards-overlay="true"])`,
		`[data-testid="overview-panel"][data-layout="cards"] .bg-card`,
		`[data-testid="overview-panel"][data-layout="single"]`,
		`[data-testid="overview-panel"] .divide-border > :not(:first-child)`,
		`[data-menu-popup]:not(.agy-overlay)`,
		`[role="menu"]:not(.agy-overlay)`,
		`.toolbar-overflow-dropdown`,
		`[data-mention-menu][role="listbox"]`,
		`#typeahead-menu > [role="listbox"]`,
		`.agy-overlay.overflow-y-auto`,
		`[data-testid="webview-prompt-card"]`,
		`[data-testid="webview-device-chooser-bubble"]`,
		`[data-testid="mobile-layer-jump-sheet"]`,
	} {
		if !strings.Contains(cssNoComments, reqOverlay) {
			t.Errorf("missing required high-legibility floating overlay selector/token %q in styles.js", reqOverlay)
		}
	}

	// Regression guard (#73): Touch/swipe/drag states MUST NEVER swap glass modal/popover/sticky
	// surface opacity or drop backdrop-filter blur (which caused bottom sheets to flash bright white
	// and reveal sharp unblurred text behind them the instant a user touched the sheet!).
	touchDragTriggers := []string{
		"[data-swiping]",
		"[data-agy-sheet-dragging",
		"[data-agy-swipe-active",
		".agy-sheet-dragging",
		".agy-drawer-dragging",
		".agy-swipe-active",
		".agy-gem-drawer-pushing",
		".agy-gem-drawer-animating",
		".agy-gem-right-pushing",
		".agy-gem-right-animating",
		".agy-gem-settings-drawer-pushing",
		".agy-gem-settings-drawer-animating",
		".agy-gem-settings-drawer-closing",
	}
	forbiddenTouchSwaps := []string{
		"--agy-amb-glass-modal:",
		"--agy-amb-glass-popover:",
		"--agy-amb-sticky-scrim:",
		"--agy-amb-section-sticky-grad:",
		"--agy-amb-overlay-backdrop:",
		"--agy-amb-popover-backdrop:",
		"--agy-amb-sticky-backdrop:",
		"--agy-amb-sticky-backdrop-lg:",
		"--agy-amb-section-sticky-backdrop:",
		"--agy-amb-blur:",
		"--agy-amb-popover-blur:",
		"--agy-amb-overlay-blur:",
		"--agy-amb-popover-a:",
		"--agy-amb-modal-a:",
	}
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		isTouchDragRule := false
		for _, trig := range touchDragTriggers {
			if strings.Contains(headerPart, trig) {
				isTouchDragRule = true
				break
			}
		}
		if !isTouchDragRule {
			continue
		}
		for _, badProp := range forbiddenTouchSwaps {
			if strings.Contains(bodyPart, badProp) {
				t.Fatalf("touch/drag rule %q must NEVER swap %q (causes bright flash / blur-drop on touch)", strings.TrimSpace(headerPart), badProp)
			}
		}
		if strings.Contains(headerPart, "[data-bottom-sheet-popup]") || strings.Contains(headerPart, ".aux-drawer-popup") ||
			strings.Contains(headerPart, "[data-swiping]") || strings.Contains(headerPart, "[data-agy-sheet-dragging") ||
			strings.Contains(headerPart, "[data-agy-swipe-active") {
			t.Fatalf("styles.js must NOT style bottom-sheet/drawer touch-drag states (%q) with surface/blur changes", strings.TrimSpace(headerPart))
		}
	}

	// Regression guard: scroll-aware sticky headers must stay transparent at rest (zero belang)
	// AND have matching [data-agy-scrolled="true"] frosted obsidian/pearl backing when scrolled (zero bleed).
	for _, pair := range [][2]string{
		{`div.sticky.top-0.z-20.bg-background:not(.w-full)`, `[data-agy-scrolled="true"] div.sticky.top-0.z-20.bg-background:not(.w-full)`},
		{`[data-testid="settings-sidebar"] .sticky.top-0`, `[data-testid="settings-sidebar"] [data-agy-scrolled="true"] .sticky.top-0`},
		{`[data-bottom-sheet-popup] .sticky.top-0`, `[data-bottom-sheet-popup] [data-agy-scrolled="true"] .sticky.top-0`},
		{`[role="navigation"] .sticky.top-0`, `[role="navigation"] [data-agy-scrolled="true"] .sticky.top-0`},
	} {
		restSel, scrolledSel := pair[0], pair[1]
		hasTransparentRest := false
		hasScrolledScrim := false
		for _, block := range strings.Split(cssSection, "}") {
			brace := strings.Index(block, "{")
			if brace == -1 {
				continue
			}
			headerPart := stripCssComments(block[:brace])
			bodyPart := block[brace+1:]
			if strings.Contains(headerPart, restSel) && !strings.Contains(headerPart, "data-agy-scrolled") && strings.Contains(bodyPart, "background-color: transparent !important") {
				hasTransparentRest = true
			}
			if strings.Contains(headerPart, scrolledSel) && strings.Contains(bodyPart, "var(--agy-amb-sticky-scrim)") {
				hasScrolledScrim = true
			}
		}
		if !hasTransparentRest {
			t.Errorf("sticky header %q must be transparent at rest (scrollTop === 0) to prevent two-tone belang bands", restSel)
		}
		if !hasScrolledScrim {
			t.Errorf("sticky header %q must activate --agy-amb-sticky-scrim when scrolled (%q) to prevent unreadable bleed-through", restSel, scrolledSel)
		}
	}

	// Regression guard: sidebar/home sticky section headers ("Projects", "Pinned", "Agents", custom
	// conversation groups inside conversation-list-sidebar.px-2) must NEVER paint an opaque/high-alpha
	// --agy-amb-sticky-scrim or --agy-amb-glass-sticky box directly on [data-testid="section-header"]
	// (which creates an 8px-inset dark rectangular "belang kotak" over the ambient glow). Instead,
	// scrolled legibility is rendered by the full-bleed feathered ::before veil on [style*="position: sticky"].
	hasFullBleedSectionVeil := false
	hasPx2NegativeInset := false
	for _, block := range strings.Split(cssNoComments, "}") {
		brace := strings.Index(block, "{")
		if brace == -1 {
			continue
		}
		headerPart := block[:brace]
		bodyPart := block[brace+1:]
		if strings.Contains(headerPart, `[style*="position: sticky"] [data-testid="section-header"]`) ||
			strings.Contains(headerPart, `[style*="position:sticky"] [data-testid="section-header"]`) {
			if strings.Contains(bodyPart, "var(--agy-amb-sticky-scrim)") || strings.Contains(bodyPart, "var(--agy-amb-glass-sticky)") {
				t.Fatalf("inset sticky [data-testid=\"section-header\"] must NOT paint opaque/high-alpha sticky-scrim directly (block: %s)", strings.TrimSpace(headerPart))
			}
		}
		if strings.Contains(headerPart, `[data-testid="conversation-list-sidebar"][data-agy-scrolled="true"] [style*="position: sticky"]::before`) &&
			strings.Contains(bodyPart, "var(--agy-amb-section-sticky-grad)") &&
			strings.Contains(bodyPart, "var(--agy-amb-section-sticky-backdrop)") &&
			strings.Contains(bodyPart, "mask-image:") {
			hasFullBleedSectionVeil = true
		}
		if strings.Contains(headerPart, `[data-testid="conversation-list-sidebar"].px-2[data-agy-scrolled="true"] [style*="position: sticky"]::before`) &&
			strings.Contains(bodyPart, "left: -8px !important;") &&
			strings.Contains(bodyPart, "right: -8px !important;") {
			hasPx2NegativeInset = true
		}
	}
	if !hasFullBleedSectionVeil {
		t.Fatalf("expected feathered frosted ::before veil rule using --agy-amb-section-sticky-grad + --agy-amb-section-sticky-backdrop on pinned conversation-list-sidebar sticky headers")
	}
	if !hasPx2NegativeInset {
		t.Fatalf("expected full-bleed left/right -8px expansion across conversation-list-sidebar.px-2 sticky ::before veil")
	}
}

func TestAmbientThemeRuntimeBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ambBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ambient_theme.js")
	if _, err := os.Stat(ambBundle); err != nil {
		t.Skipf("generated ambient_theme.js not built yet at %s", ambBundle)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = process.env.AGY_REPO_ROOT;
const FILES = [
  path.join(root, 'web/generated/boot/theme-bootstrap.js'),
  path.join(root, 'web/generated/patches/theme_sync.js'),
  path.join(root, 'web/generated/patches/gemini_ui.js'),
  path.join(root, 'web/generated/patches/ambient_theme.js')
];

function makeStyle() {
  const map = new Map();
  return {
    colorScheme: '', display: '', backgroundImage: '', backgroundColor: '', borderColor: '', color: '', width: '',
    setProperty(k, v) { map.set(k, String(v)); },
    getPropertyValue(k) { return map.get(k) || ''; },
    removeProperty(k) { map.delete(k); },
    _keys() { return Array.from(map.keys()); }
  };
}
function makeClassList() {
  const set = new Set();
  return {
    add(...cls) { cls.forEach(c => set.add(c)); },
    remove(...cls) { cls.forEach(c => set.delete(c)); },
    contains(c) { return set.has(c); },
    toggle(c, f) {
      if (f === undefined) { if (set.has(c)) { set.delete(c); return false; } set.add(c); return true; }
      if (f) { set.add(c); return true; } set.delete(c); return false;
    }
  };
}
function makeEl(tag, doc) {
  const attrs = new Map();
  const listeners = new Map();
  return {
    nodeType: 1,
    tagName: String(tag).toUpperCase(),
    id: '', className: '', type: '', value: '', textContent: '', maxLength: 0,
    hidden: false, inert: false,
    contentWindow: null,
    style: makeStyle(), classList: makeClassList(),
    children: [], parentNode: null, ownerDocument: doc,
    get parentElement() { return this.parentNode; },
    get firstChild() { return this.children[0] || null; },
    get lastElementChild() { return this.children[this.children.length - 1] || null; },
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
    },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === 'id') this.id = String(v); },
    getAttribute(k) { if (k === 'id' && this.id) return this.id; return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { if (k === 'id' && this.id) return true; return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; this.children.push(c); return c; },
    insertBefore(c, r) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const i = r ? this.children.indexOf(r) : -1;
      if (i === -1) this.children.push(c); else this.children.splice(i, 0, c);
      return c;
    },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; } return c; },
    addEventListener(ev, fn) { if (!listeners.has(ev)) listeners.set(ev, []); listeners.get(ev).push(fn); },
    removeEventListener(ev, fn) {
      const list = listeners.get(ev);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) { (listeners.get(ev.type) || []).forEach(fn => fn.call(this, ev)); return true; },
    click() { this.dispatchEvent({ type: 'click', target: this }); },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const sels = sel.split(',').map(s => s.trim()).filter(Boolean);
      const out = [];
      const hitSimple = (n, s) => {
        if (s.startsWith('#')) return n.id === s.slice(1);
        if (s.startsWith('.')) return n.className.split(/\s+/).includes(s.slice(1));
        const tagAttr = s.match(/^([a-zA-Z0-9]+)\[([^=\]]+)="([^"]*)"\]$/);
        if (tagAttr) return n.tagName === tagAttr[1].toUpperCase() && n.getAttribute(tagAttr[2]) === tagAttr[3];
        const eq = s.match(/^\[([^=\]]+)="([^"]*)"\]$/);
        if (eq) return n.getAttribute(eq[1]) === eq[2];
        const has = s.match(/^\[([^=\]]+)\]$/);
        if (has) return n.getAttribute(has[1]) !== null;
        return false;
      };
      const hit = (n, s) => {
        if (!s.includes(' ')) return hitSimple(n, s);
        const parts = s.split(/\s+/).filter(Boolean);
        if (!hitSimple(n, parts[parts.length - 1])) return false;
        let cur = n.parentNode;
        for (let pi = parts.length - 2; pi >= 0; pi--) {
          let found = false;
          while (cur) {
            if (hitSimple(cur, parts[pi])) { found = true; cur = cur.parentNode; break; }
            cur = cur.parentNode;
          }
          if (!found) return false;
        }
        return true;
      };
      const walk = (n) => { for (const c of n.children) { if (sels.some(s => hit(c, s))) out.push(c); walk(c); } };
      walk(this);
      return out;
    }
  };
}
function makeEnv(opts = {}) {
  const storage = new Map(Object.entries(opts.storage || {}));
  const schedulerSubs = [];
  const docListeners = new Map();
  const doc = {
    lang: opts.lang || 'en',
    hidden: false,
    activeElement: null,
    createElement(tag) { return makeEl(tag, doc); },
    getElementById(id) {
      const find = (n) => {
        if (!n) return null;
        if (n.id === id) return n;
        for (const c of n.children) { const h = find(c); if (h) return h; }
        return null;
      };
      return find(doc.head) || find(doc.body);
    },
    querySelector(s) { return doc.body.querySelector(s); },
    querySelectorAll(s) { return doc.body.querySelectorAll(s); },
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, []);
      docListeners.get(ev).push(fn);
    },
    removeEventListener(ev, fn) {
      const list = docListeners.get(ev);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      (docListeners.get(ev.type) || []).slice().forEach(fn => fn.call(doc, ev));
    },
    _listenerCount(ev) { return (docListeners.get(ev) || []).length; }
  };
  doc.documentElement = makeEl('html', doc);
  doc.documentElement.lang = opts.lang || 'en';
  if (opts.isDesktop) {
    doc.documentElement.setAttribute('data-agy-desktop-platform', 'windows');
  }
  doc.head = makeEl('head', doc);
  doc.body = makeEl('body', doc);
  doc.documentElement.appendChild(doc.head);
  doc.documentElement.appendChild(doc.body);

  const bridgeCalls = [];
  const win = {
    innerWidth: opts.innerWidth || (opts.isDesktop ? 1440 : 412),
    location: { search: '' },
    navigator: { language: opts.lang || 'en-US' },
    __AG_HOST_THEME__: opts.hostTheme || 'light',
    __AG_SYSTEM_THEME__: opts.systemTheme || 'light',
    __AG_RESOLVED_THEME__: opts.resolvedTheme || 'light',
    __AG_NATIVE_BRIDGE_TOKEN__: 'tok-test',
    __AG_AMBIENT_THEME__: opts.nativeAmbient,
    __agDomScheduler: {
      subscribe(name, fn, subOpts) {
        schedulerSubs.push({ name, fn, opts: subOpts });
        if (subOpts && subOpts.runOnStart) fn();
      }
    },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v))
    },
    Android: opts.isDesktop ? {
      getTheme: () => win.__AG_RESOLVED_THEME__,
      getSystemTheme: () => win.__AG_SYSTEM_THEME__,
      onVisualThemeChanged: (tok, t) => bridgeCalls.push(['onVisualThemeChanged', tok, t]),
      desktopSetPref: (tok, k, v) => { bridgeCalls.push(['desktopSetPref', tok, k, v]); return true; },
      performHapticFeedback: (tok, d) => bridgeCalls.push(['performHapticFeedback', tok, d])
    } : {
      getTheme: () => win.__AG_RESOLVED_THEME__,
      getSystemTheme: () => win.__AG_SYSTEM_THEME__,
      onVisualThemeChanged: (tok, t) => bridgeCalls.push(['onVisualThemeChanged', tok, t]),
      performHapticFeedback: (tok, d) => bridgeCalls.push(['performHapticFeedback', tok, d])
    },
    getComputedStyle(el) {
      return {
        getPropertyValue(k) { return (el && el.style && el.style.getPropertyValue(k)) || ''; }
      };
    },
    addEventListener() {},
    dispatchEvent() {},
    CustomEvent: function (t, init) { this.type = t; this.detail = init && init.detail; },
    URLSearchParams,
    document: doc,
    setTimeout: (fn) => { fn(); return 1; },
    clearTimeout: () => {}
  };
  win.window = win;
  return { win, doc, storage, bridgeCalls, schedulerSubs };
}
const FILE_SOURCES = FILES.map(f => ({ filename: f, code: fs.readFileSync(f, 'utf8') }));
function run(env) {
  const ctx = vm.createContext(env.win);
  for (const s of FILE_SOURCES) {
    vm.runInContext(s.code, ctx, { filename: s.filename });
  }
}

// 1. Authoritative native enabled:false MUST beat stale localStorage enabled:true (Remote/reload regression).
{
  const env = makeEnv({
    hostTheme: 'light',
    resolvedTheme: 'light',
    systemTheme: 'light',
    nativeAmbient: { enabled: false, color: '#264AD9', glass: 'balanced', glow: 'rich' },
    storage: { 'paragrav.ambientTheme.v1': JSON.stringify({ enabled: true, color: '#0F8A78', glass: 'crystal', glow: 'vivid' }) }
  });
  run(env);
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient'), null, 'native enabled:false must beat stale localStorage enabled:true');
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null, 'no fast attr when disabled');
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true, 'light theme preserved when native ambient disabled');
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false, 'store state honors native enabled:false');
  assert.strictEqual(env.win.__agAmbientTheme.getTerminalTheme(), null, 'terminal theme null when disabled');
  assert.strictEqual(JSON.parse(env.storage.get('paragrav.ambientTheme.v1')).enabled, false, 'stale localStorage scrubbed to native state');
}

// 2. applyHostUpdate updates window.__AG_AMBIENT_THEME__ and localStorage WITHOUT calling native bridge back.
{
  const env = makeEnv({
    hostTheme: 'light',
    resolvedTheme: 'light',
    nativeAmbient: { enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich' },
    isDesktop: true
  });
  run(env);
  env.bridgeCalls.length = 0;
  env.win.__agAmbientTheme.applyHostUpdate({ enabled: false, color: '#264AD9', glass: 'balanced', glow: 'rich' });
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.win.__AG_AMBIENT_THEME__.enabled, false, 'window.__AG_AMBIENT_THEME__ synced');
  assert.strictEqual(JSON.parse(env.storage.get('paragrav.ambientTheme.v1')).enabled, false, 'localStorage synced on applyHostUpdate');
  assert.strictEqual(env.bridgeCalls.some(c => c[0] === 'desktopSetPref' || c[0] === 'performHapticFeedback'), false, 'applyHostUpdate must not echo back to native bridge');
}

// 3. __agDomScheduler subscription is scoped strictly to ['settings'] context with proper debounce options.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark' });
  run(env);
  const sub = env.schedulerSubs.find(s => s.name === 'ambient-theme-settings');
  assert.ok(sub, 'ambient-theme-settings subscribed to __agDomScheduler');
  assert.deepStrictEqual(JSON.parse(JSON.stringify(sub.opts)), { contexts: ['settings'], debounceMs: 40, maxWaitMs: 250, runOnStart: true });
}

// 4. Settings card mount, swatch click, Desktop true frosted overlay blur tokens, and Light restoration on toggle OFF.
{
  const env = makeEnv({ hostTheme: 'light', resolvedTheme: 'light', isDesktop: true });
  run(env);
  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  env.doc.body.appendChild(scroller);

  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);
  assert.ok(card);
  card.querySelector('[data-testid="ambient-preset-indigo"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, true);
  assert.strictEqual(env.win.__agAmbientTheme.getState().color, '#5B3CE6');
  assert.strictEqual(env.win.__agAmbientTheme.getState().mode, 'dark');
  assert.strictEqual(env.win.__agAmbientTheme.getState().breathe, false);
  assert.strictEqual(env.win.__agAmbientTheme.isFastGlass(), false, 'desktop is not fastGlass');
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null);
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-popover-blur'), '24px', 'balanced popover blur is 24px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-overlay-blur'), '24px', 'balanced overlay blur is 24px');
  const deskCall = env.bridgeCalls.find(c => c[0] === 'desktopSetPref' && c[2] === 'ambientTheme');
  assert.ok(deskCall, 'desktopSetPref invoked');
  const deskPayload = JSON.parse(deskCall[3]);
  assert.strictEqual(deskPayload.color, '#5B3CE6');
  assert.strictEqual(deskPayload.mode, 'dark');
  assert.strictEqual(deskPayload.breathe, false);
  card.querySelector('[data-testid="ambient-glass-toggle"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.doc.documentElement.classList.contains('light'), true);
  assert.strictEqual(env.doc.documentElement.style._keys().some(k => k.startsWith('--agy-amb-')), false, 'all --agy-amb-* vars removed when disabled');
}

// 5. Android Fast-Glass (zero-blur in-flow cards, frosted overlays) + 6-part directive + upstream preset & i18n.
{
  const env = makeEnv({ lang: 'id', hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Ambient Glass', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, true);
  assert.strictEqual(env.win.__agAmbientTheme.isFastGlass(), true, 'Android enables fast-glass mode');
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), 'true', 'data-agy-ambient-fast set on Android');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-blur'), '0px', 'Android in-flow blur token is 0px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-popover-blur'), '24px', 'floating popover blur token is 24px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-overlay-blur'), '24px', 'floating overlay blur token is 24px');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-card-a'), '0.36', 'Android uses genuinely translucent neutral fastCardAlpha');
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich|dark|0'));

  // Terminal theme active when enabled, null when disabled.
  const termTheme = env.win.__agAmbientTheme.getTerminalTheme();
  assert.ok(termTheme && termTheme.background === '#04071200' && termTheme.foreground === '#F5F7FF', 'transparent obsidian xterm theme active');
  env.win.__agAmbientTheme.setColor('#0F8A78');
  const auroraTerm = env.win.__agAmbientTheme.getTerminalTheme();
  assert.notStrictEqual(auroraTerm.cursor, termTheme.cursor, 'xterm cursor tracks ambient accent color');

  env.win.__agAmbientTheme.onUpstreamThemeApplied('dark', 'Dracula', {});
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ambient-fast'), null, 'fast-glass attr cleared on disable');
  assert.strictEqual(env.win.__agAmbientTheme.getTerminalTheme(), null, 'xterm theme reverts to stock null when disabled');

  env.win.__agAmbientTheme.setEnabled(true);
  env.win.__agAmbientTheme.onUpstreamThemeModeSelected(2);
  assert.strictEqual(env.win.__agAmbientTheme.getState().enabled, false);

  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  env.doc.body.appendChild(scroller);
  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);
  assert.strictEqual(card.querySelector('.agy-amb-section-title').textContent, 'Tema Ambient Kustom');
}

// 6. Swarm Board & MCP App sidecar-iframe postMessage theme synchronization.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  const posted = [];
  const iframe = env.doc.createElement('iframe');
  iframe.setAttribute('data-testid', 'sidecar-iframe');
  iframe.contentWindow = { postMessage(msg, origin) { posted.push({ msg, origin }); } };
  env.doc.body.appendChild(iframe);

  // Disabled -> getSidecarThemePayload leaves upstream payload untouched.
  const stockPayload = { theme: 'Default Dark', themeType: 'dark', cssVariables: { '--background': '#101010' } };
  assert.strictEqual(env.win.__agAmbientTheme.getSidecarThemePayload(stockPayload), stockPayload);

  // Enabling Ambient Glass pushes theme-change to connected Swarm Board sidecar iframes.
  // Sidecar --background must remain opaque exact #03050C obsidian (matching --agy-amb-obsidian,
  // never lighter tinted navy or low-alpha rgba) across ALL presets & custom colors so Swarm's
  // sticky .header/.toolbar match the surrounding tab strip with zero belang and zero bleed-through.
  for (const hex of ['#264AD9', '#5B3CE6', '#B8254A', '#C26A18', '#FFFFFF']) {
    const pal = env.win.__agAmbientTheme.derivePalette(hex);
    assert.strictEqual(pal.stickyHex, '#03050C', 'stickyHex must stay deep obsidian #03050C for ' + hex);
    assert.strictEqual(pal.stickyRgb, '3, 5, 12', 'stickyRgb must stay 3, 5, 12 for ' + hex);
  }
  env.win.__agAmbientTheme.setState({ enabled: true, color: '#5B3CE6' });
  assert.ok(posted.length >= 1, 'sidecar iframe received theme-change on enable');
  const lastEnableMsg = posted[posted.length - 1].msg;
  assert.strictEqual(lastEnableMsg.type, 'theme-change');
  assert.strictEqual(lastEnableMsg.payload.theme, 'Ambient Glass');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--background'], '#03050C', 'sidecar --background must be opaque #03050C obsidian');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--vscode-editor-background'], '#03050C', 'sidecar editor background matches opaque #03050C');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--sidebar'], '#03050C', 'sidecar --sidebar matches opaque #03050C');
  assert.strictEqual(lastEnableMsg.payload.cssVariables['--content'], 'transparent');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-sticky'), '#03050C', '--agy-amb-sticky token set to #03050C on root');
  assert.strictEqual(env.doc.documentElement.style.getPropertyValue('--agy-amb-sticky-rgb'), '3, 5, 12', '--agy-amb-sticky-rgb token set to 3, 5, 12 on root');

  // Newly loaded sidecar iframe also receives Ambient Glass theme immediately on load event.
  posted.length = 0;
  env.doc.dispatchEvent({ type: 'load', target: iframe });
  assert.strictEqual(posted.length, 1, 'late-loaded sidecar iframe synced on load');
  assert.strictEqual(posted[0].msg.payload.theme, 'Ambient Glass');

  // Disabling Ambient Glass broadcasts restoration theme-change back to sidecar iframes.
  posted.length = 0;
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(posted.length, 1, 'sidecar iframe restored on disable');
  assert.notStrictEqual(posted[0].msg.payload.theme, 'Ambient Glass');
}

// 7. Scroll-aware sticky header tracking (data-agy-scrolled / data-agy-scrolled-x).
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  const scroller = env.doc.createElement('div');
  scroller.className = 'overflow-y-auto';
  scroller.scrollTop = 0;
  scroller.scrollLeft = 0;
  env.doc.body.appendChild(scroller);

  // Disabled -> scroll events do nothing.
  scroller.scrollTop = 48;
  env.doc.dispatchEvent({ type: 'scroll', target: scroller });
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled'), null, 'scroll tracker idle when Ambient Glass disabled');

  // Enabling Ambient Glass immediately syncs already-scrolled containers.
  env.win.__agAmbientTheme.setEnabled(true);
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled'), 'true', 'pre-scrolled container synced on enable');

  // Scrolling back to top clears data-agy-scrolled so sticky header returns seamlessly transparent.
  scroller.scrollTop = 0;
  env.doc.dispatchEvent({ type: 'scroll', target: scroller });
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled'), null, 'returning to scrollTop=0 removes data-agy-scrolled');

  // Scrolling down activates data-agy-scrolled; horizontal scroll activates data-agy-scrolled-x.
  scroller.scrollTop = 24;
  scroller.scrollLeft = 36;
  env.doc.dispatchEvent({ type: 'scroll', target: scroller });
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled'), 'true', 'vertical scroll > 1px sets data-agy-scrolled');
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled-x'), 'true', 'horizontal scroll > 1px sets data-agy-scrolled-x');

  // Root documentElement / body scrolls are ignored so they never darken nested unscrolled sheets.
  env.doc.documentElement.scrollTop = 100;
  env.doc.dispatchEvent({ type: 'scroll', target: env.doc.documentElement });
  assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-scrolled'), null, 'html scroll ignored');

  // Disabling Ambient Glass scrubs scroll state attributes cleanly.
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled'), null, 'disable clears data-agy-scrolled');
  assert.strictEqual(scroller.getAttribute('data-agy-scrolled-x'), null, 'disable clears data-agy-scrolled-x');

  // 7b. Sidebar & Mobile Home View sticky-pinned tracking (data-agy-sticky-pinned):
  // Topology 1: conversation-list-sidebar itself scrolls (scrollMargin === 0).
  const sidebarList = env.doc.createElement('div');
  sidebarList.setAttribute('data-testid', 'conversation-list-sidebar');
  sidebarList.setAttribute('data-sidebar-scroll-container', 'true');
  sidebarList.className = 'relative w-full h-full overflow-y-auto px-2';
  sidebarList.scrollTop = 0;
  env.doc.body.appendChild(sidebarList);

  // Topology 2: Mobile Home View / custom-items sidebar where outer scroll container wraps
  // leading nav items (scrollMargin = 140px) above conversation-list-sidebar.
  const homeScroller = env.doc.createElement('div');
  homeScroller.setAttribute('data-sidebar-scroll-container', 'true');
  homeScroller.className = 'flex-1 min-h-0 overflow-y-auto flex flex-col relative';
  homeScroller.scrollTop = 0;
  homeScroller.getBoundingClientRect = () => ({ top: 56, bottom: 756, height: 700, left: 0, right: 411, width: 411 });
  const homeList = env.doc.createElement('div');
  homeList.setAttribute('data-testid', 'conversation-list-sidebar');
  homeList.className = 'relative w-full px-2';
  homeList.getBoundingClientRect = () => ({ top: 196 - homeScroller.scrollTop, bottom: 996 - homeScroller.scrollTop, height: 800, left: 0, right: 411, width: 411 });
  homeScroller.appendChild(homeList);
  env.doc.body.appendChild(homeScroller);

  env.win.__agAmbientTheme.setEnabled(true);
  assert.strictEqual(sidebarList.getAttribute('data-agy-sticky-pinned'), null, 'Topology 1 unscrolled is not sticky-pinned');
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), null, 'Topology 2 unscrolled is not sticky-pinned');

  // Topology 1 scrolled -> immediately pinned.
  sidebarList.scrollTop = 18;
  env.doc.dispatchEvent({ type: 'scroll', target: sidebarList });
  assert.strictEqual(sidebarList.getAttribute('data-agy-scrolled'), 'true', 'Topology 1 scrolled sets data-agy-scrolled');
  assert.strictEqual(sidebarList.getAttribute('data-agy-sticky-pinned'), 'true', 'Topology 1 scrolled sets data-agy-sticky-pinned');
  sidebarList.scrollTop = 0;
  env.doc.dispatchEvent({ type: 'scroll', target: sidebarList });
  assert.strictEqual(sidebarList.getAttribute('data-agy-sticky-pinned'), null, 'Topology 1 scrollTop=0 clears data-agy-sticky-pinned');

  // Topology 2 scrolled 50px (< 140px scrollMargin) -> scrolled, NOT yet sticky-pinned!
  homeScroller.scrollTop = 50;
  env.doc.dispatchEvent({ type: 'scroll', target: homeScroller });
  assert.strictEqual(homeScroller.getAttribute('data-agy-scrolled'), 'true', 'Topology 2 partial scroll sets data-agy-scrolled');
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), null, 'Topology 2 partial scroll before Projects reaches top must NOT set data-agy-sticky-pinned');

  // Topology 2 scrolled 148px (> 140px scrollMargin + 1) -> Projects is pinned at top with rows passing behind it!
  homeScroller.scrollTop = 148;
  env.doc.dispatchEvent({ type: 'scroll', target: homeScroller });
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), 'true', 'Topology 2 scroll past scrollMargin sets data-agy-sticky-pinned');

  // Scrolling back above scrollMargin clears data-agy-sticky-pinned immediately.
  homeScroller.scrollTop = 100;
  env.doc.dispatchEvent({ type: 'scroll', target: homeScroller });
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), null, 'Topology 2 unpinning clears data-agy-sticky-pinned');

  // Pre-pinned container syncs on enable and scrubs cleanly on disable.
  homeScroller.scrollTop = 180;
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), null, 'disable clears data-agy-sticky-pinned');
  env.win.__agAmbientTheme.setEnabled(true);
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), 'true', 'pre-pinned container synced on enable');
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(homeScroller.getAttribute('data-agy-sticky-pinned'), null, 'disable scrubs synced data-agy-sticky-pinned');
}

// 8. Wire contract: 6-part directive backward compatibility (4-part, 5-part, 6-part) & Glass intensity presets.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  const api = env.win.__agAmbientTheme;

  const plain = (o) => JSON.parse(JSON.stringify(o));
  // Legacy 4-part directive defaults mode='dark', breathe=false.
  const p4 = api.parseDirective('__pref:ambient_theme=1|#0F8A78|crystal|vivid');
  assert.deepStrictEqual(plain(p4), { enabled: true, color: '#0F8A78', glass: 'crystal', glow: 'vivid', mode: 'dark', breathe: false });
  // 5-part directive defaults breathe=false.
  const p5 = api.parseDirective('__pref:ambient_theme=1|#0F8A78|crystal|vivid|light');
  assert.deepStrictEqual(plain(p5), { enabled: true, color: '#0F8A78', glass: 'crystal', glow: 'vivid', mode: 'light', breathe: false });
  // Full 6-part directive preserves mode & breathe; >6 parts rejected.
  const p6 = api.parseDirective('__pref:ambient_theme=1|#0F8A78|crystal|vivid|light|1');
  assert.deepStrictEqual(plain(p6), { enabled: true, color: '#0F8A78', glass: 'crystal', glow: 'vivid', mode: 'light', breathe: true });
  assert.strictEqual(api.parseDirective('__pref:ambient_theme=1|#0F8A78|crystal|vivid|light|1|extra'), null);
  assert.strictEqual(api.serializeDirective(p6), '__pref:ambient_theme=1|#0F8A78|crystal|vivid|light|1');

  // Glass presets visibly shift translucency & overlay frost blur.
  api.setState({ enabled: true, glass: 'subtle' });
  const subtleCardA = parseFloat(env.doc.documentElement.style.getPropertyValue('--agy-amb-card-a'));
  const subtleBlur = parseInt(env.doc.documentElement.style.getPropertyValue('--agy-amb-overlay-blur'), 10);
  api.setGlass('crystal');
  const crystalCardA = parseFloat(env.doc.documentElement.style.getPropertyValue('--agy-amb-card-a'));
  const crystalBlur = parseInt(env.doc.documentElement.style.getPropertyValue('--agy-amb-overlay-blur'), 10);
  assert.ok(crystalCardA < subtleCardA, 'crystal glass must be more transparent than subtle glass');
  assert.ok(crystalBlur > subtleBlur, 'crystal overlay blur must be deeper than subtle blur');
}

// 9. Ambient Light / Night Mode selector, zero-flash Light cold boot, DOM polarity, xterm & sidecar sync.
{
  const env = makeEnv({
    hostTheme: 'dark',
    resolvedTheme: 'light',
    systemTheme: 'dark',
    nativeAmbient: { enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich', mode: 'light', breathe: true },
    isDesktop: false
  });
  run(env);
  const root = env.doc.documentElement;
  const body = env.doc.body;
  assert.strictEqual(root.getAttribute('data-agy-ambient'), 'true');
  assert.strictEqual(root.getAttribute('data-agy-ambient-mode'), 'light');
  assert.strictEqual(root.getAttribute('data-agy-ambient-breathe'), 'true');
  assert.strictEqual(root.classList.contains('light'), true, 'Ambient Light cold boot sets html.light');
  assert.strictEqual(root.classList.contains('dark'), false, 'Ambient Light cold boot removes html.dark');
  assert.strictEqual(root.style.colorScheme, 'light');
  assert.strictEqual(body.classList.contains('theme-light'), true, 'Ambient Light sets body.theme-light');
  assert.strictEqual(body.classList.contains('theme-dark'), false, 'Ambient Light removes body.theme-dark');
  assert.strictEqual(root.style.getPropertyValue('--agy-amb-sticky'), '#F6F8FC');
  assert.strictEqual(root.style.getPropertyValue('--agy-amb-sticky-rgb'), '246, 248, 252');

  const lightTerm = env.win.__agAmbientTheme.getTerminalTheme();
  assert.strictEqual(lightTerm.background, '#F6F8FC00', 'Light xterm uses transparent daylight base');
  assert.strictEqual(lightTerm.foreground, '#0F172A', 'Light xterm uses crisp dark slate ink');

  const lightSidecar = env.win.__agAmbientTheme.getSidecarThemePayload({ theme: 'Default Dark', themeType: 'dark', cssVariables: {} });
  assert.strictEqual(lightSidecar.themeType, 'light');
  assert.strictEqual(lightSidecar.cssVariables['--background'], '#F6F8FC');
  assert.strictEqual(lightSidecar.cssVariables['--foreground'], '#0F172A');

  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  body.appendChild(scroller);
  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);

  // Switch Light -> Night via Settings UI button.
  env.bridgeCalls.length = 0;
  card.querySelector('[data-testid="ambient-mode-dark"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().mode, 'dark');
  assert.strictEqual(root.getAttribute('data-agy-ambient-mode'), 'dark');
  assert.strictEqual(root.classList.contains('dark'), true);
  assert.strictEqual(root.classList.contains('light'), false);
  assert.strictEqual(body.classList.contains('theme-dark'), true);
  assert.strictEqual(root.style.getPropertyValue('--agy-amb-sticky'), '#03050C');
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich|dark|1'));

  // Switch Night -> Light via Settings UI button.
  env.bridgeCalls.length = 0;
  card.querySelector('[data-testid="ambient-mode-light"]').click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().mode, 'light');
  assert.strictEqual(root.getAttribute('data-agy-ambient-mode'), 'light');
  assert.strictEqual(root.classList.contains('light'), true);
  assert.strictEqual(body.classList.contains('theme-light'), true);
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich|light|1'));

  const pr = env.win.__agAmbientTheme.probe();
  assert.strictEqual(pr.mode, 'light');
  assert.strictEqual(pr.domMode, 'light');
  assert.strictEqual(pr.breathe, true);
  assert.strictEqual(pr.breathingActive, true);
}

// 10. Ambient Breathing Glow toggle + visibilitychange auto-pause + Reset & disable cleanup.
{
  const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop: false });
  run(env);
  const root = env.doc.documentElement;
  const body = env.doc.body;
  const scroller = env.doc.createElement('div');
  scroller.setAttribute('data-testid', 'settings-main-scroller');
  const themeSection = env.doc.createElement('section');
  themeSection.id = 'theme';
  scroller.appendChild(themeSection);
  body.appendChild(scroller);
  const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);

  env.win.__agAmbientTheme.setEnabled(true);
  assert.strictEqual(env.win.__agAmbientTheme.getState().breathe, false);
  assert.strictEqual(root.getAttribute('data-agy-ambient-breathe'), null);

  // Toggle Breathing ON via Settings UI switch.
  env.bridgeCalls.length = 0;
  const breatheBtn = card.querySelector('[data-testid="ambient-glass-breathe-toggle"]');
  assert.ok(breatheBtn, 'ambient-glass-breathe-toggle rendered');
  breatheBtn.click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().breathe, true);
  assert.strictEqual(root.getAttribute('data-agy-ambient-breathe'), 'true');
  assert.strictEqual(body.getAttribute('data-agy-ambient-breathe'), 'true');
  assert.strictEqual(card.querySelector('.agy-amb-preview-glow').getAttribute('data-breathing'), 'true');
  assert.strictEqual(JSON.parse(env.storage.get('paragrav.ambientTheme.v1')).breathe, true);
  assert.ok(env.bridgeCalls.some(c => c[0] === 'performHapticFeedback' && c[2] === '__pref:ambient_theme=1|#264AD9|balanced|rich|dark|1'));

  // Backgrounding tab/app pauses CSS breathing via data-agy-ambient-paused="true".
  env.doc.hidden = true;
  env.doc.dispatchEvent({ type: 'visibilitychange' });
  assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), 'true', 'document.hidden sets data-agy-ambient-paused');
  env.doc.hidden = false;
  env.doc.dispatchEvent({ type: 'visibilitychange' });
  assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), null, 'foregrounding removes data-agy-ambient-paused');

  // Toggle Breathing OFF.
  breatheBtn.click();
  assert.strictEqual(env.win.__agAmbientTheme.getState().breathe, false);
  assert.strictEqual(root.getAttribute('data-agy-ambient-breathe'), null);
  assert.strictEqual(card.querySelector('.agy-amb-preview-glow').getAttribute('data-breathing'), 'false');

  // Reset restores mode='dark' and breathe=false.
  env.win.__agAmbientTheme.setState({ enabled: true, color: '#0F8A78', mode: 'light', breathe: true });
  card.querySelector('[data-testid="ambient-glass-reset"]').click();
  assert.deepStrictEqual(JSON.parse(JSON.stringify(env.win.__agAmbientTheme.getState())), {
    enabled: true, color: '#264AD9', glass: 'balanced', glow: 'rich', mode: 'dark', breathe: false
  });

  // Disable clears all mode/breathe/paused attributes and pauses preview glow animation.
  env.win.__agAmbientTheme.setState({ enabled: true, mode: 'light', breathe: true });
  assert.strictEqual(card.querySelector('.agy-amb-preview-glow').getAttribute('data-breathing'), 'true');
  env.doc.hidden = true;
  env.doc.dispatchEvent({ type: 'visibilitychange' });
  env.win.__agAmbientTheme.setEnabled(false);
  assert.strictEqual(card.querySelector('.agy-amb-preview-glow').getAttribute('data-breathing'), 'false', 'preview glow must not animate while Ambient Glass is disabled');
  assert.strictEqual(root.getAttribute('data-agy-ambient-mode'), null);
  assert.strictEqual(root.getAttribute('data-agy-ambient-breathe'), null);
  assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), null);
}

// 11. High-legibility floating overlay frosted glass alpha & blur across ALL 3 presets in BOTH Night & Light modes.
{
  for (const isDesktop of [false, true]) {
    const env = makeEnv({ hostTheme: 'dark', resolvedTheme: 'dark', isDesktop });
    run(env);
    const api = env.win.__agAmbientTheme;
    const root = env.doc.documentElement;
    const expected = {
      dark: {
        subtle:   { popA: 0.88, modA: 0.90, blur: 22 },
        balanced: { popA: 0.84, modA: 0.86, blur: 24 },
        crystal:  { popA: 0.80, modA: 0.82, blur: 28 }
      },
      light: {
        subtle:   { popA: 0.92, modA: 0.93, blur: 22 },
        balanced: { popA: 0.88, modA: 0.90, blur: 24 },
        crystal:  { popA: 0.84, modA: 0.86, blur: 28 }
      }
    };
    for (const mode of ['dark', 'light']) {
      const seenPopA = {};
      const seenBlur = {};
      for (const glass of ['subtle', 'balanced', 'crystal']) {
        api.setState({ enabled: true, mode, glass });
        const popA = parseFloat(root.style.getPropertyValue('--agy-amb-popover-a'));
        const modA = parseFloat(root.style.getPropertyValue('--agy-amb-modal-a'));
        const popBlur = parseInt(root.style.getPropertyValue('--agy-amb-popover-blur'), 10);
        const ovBlur = parseInt(root.style.getPropertyValue('--agy-amb-overlay-blur'), 10);
        const want = expected[mode][glass];
        const tag = (isDesktop ? 'desktop' : 'android') + '/' + mode + '/' + glass;
        assert.strictEqual(popA, want.popA, tag + ' --agy-amb-popover-a');
        assert.strictEqual(modA, want.modA, tag + ' --agy-amb-modal-a');
        assert.strictEqual(popBlur, want.blur, tag + ' --agy-amb-popover-blur');
        assert.strictEqual(ovBlur, want.blur, tag + ' --agy-amb-overlay-blur');
        assert.ok(popA >= (mode === 'light' ? 0.84 : 0.80), tag + ' popover alpha stays high-legibility');
        assert.ok(modA >= (mode === 'light' ? 0.86 : 0.82), tag + ' modal alpha stays high-legibility');
        assert.ok(popBlur >= 22 && popBlur <= 28, tag + ' popover blur within 22..28px frosted range');
        seenPopA[glass] = popA;
        seenBlur[glass] = popBlur;
      }
      assert.ok(seenPopA.crystal < seenPopA.balanced && seenPopA.balanced < seenPopA.subtle, mode + ' overlay alpha scales monotonically across crystal < balanced < subtle');
      assert.ok(seenBlur.subtle < seenBlur.balanced && seenBlur.balanced < seenBlur.crystal, mode + ' overlay blur scales monotonically across subtle < balanced < crystal');
    }
  }
}

// 12. AI-working-gated Ambient Breathing: zero idle overhead, immediate ON, 500ms handoff debounce,
//     takeover pause, conversation/Home switching, subagent side-pane visibility, Night/Light, & guarded observer.
{
  function makeClockEnv(opts = {}) {
    const env = makeEnv(opts);
    let nowMs = 1000;
    let nextTimerId = 1;
    const pendingTimers = new Map();
    const observers = [];
    const guardedCalls = [];

    class FakeMO {
      constructor(cb) {
        this._cb = cb;
        this.connected = false;
        this.target = null;
        this.opts = null;
        observers.push(this);
      }
      observe(target, moOpts) { this.connected = true; this.target = target; this.opts = moOpts; }
      disconnect() { this.connected = false; }
      trigger(recs) { if (this.connected) this._cb(recs || [], this); }
    }

    env.win.MutationObserver = FakeMO;
    if (opts.withGuardedObserver) {
      env.win.__AG_CREATE_GUARDED_OBSERVER__ = (name, cb, cfg) => {
        guardedCalls.push({ name, cfg });
        return new FakeMO(cb);
      };
    }
    env.win.Date = { now: () => nowMs };
    env.win.setTimeout = (fn, ms) => {
      const id = nextTimerId++;
      pendingTimers.set(id, { fn, runAt: nowMs + Math.max(0, Number(ms) || 0) });
      return id;
    };
    env.win.clearTimeout = (id) => { pendingTimers.delete(id); };

    function advance(ms) {
      const targetTime = nowMs + ms;
      while (true) {
        let nextEntry = null;
        let nextId = null;
        for (const [id, entry] of pendingTimers.entries()) {
          if (entry.runAt <= targetTime && (!nextEntry || entry.runAt < nextEntry.runAt)) {
            nextEntry = entry;
            nextId = id;
          }
        }
        if (!nextEntry) break;
        pendingTimers.delete(nextId);
        nowMs = nextEntry.runAt;
        nextEntry.fn();
      }
      nowMs = targetTime;
    }

    function getAiObservers() {
      return observers.filter(o => o.target === env.doc.body && o.opts && o.opts.childList === true);
    }
    function triggerAiMutations(recs) {
      for (const o of getAiObservers()) {
        if (o.connected) o.trigger(recs);
      }
    }

    return { env, advance, observers, guardedCalls, getAiObservers, triggerAiMutations, pendingTimers };
  }

  // 12a. Zero idle overhead: when Ambient Glass is OFF OR Breathing is OFF -> 0 AI observers & 0 visibilitychange listeners.
  {
    const { env, getAiObservers, triggerAiMutations, guardedCalls } = makeClockEnv({
      hostTheme: 'dark', resolvedTheme: 'dark', withGuardedObserver: true
    });
    run(env);
    const api = env.win.__agAmbientTheme;
    const root = env.doc.documentElement;
    assert.strictEqual(getAiObservers().length, 0, 'disabled Ambient Glass must attach 0 AI observers');
    assert.strictEqual(env.doc._listenerCount('visibilitychange'), 0, 'disabled Ambient Glass must attach 0 visibilitychange listeners');
    assert.strictEqual(api.probe().aiObserverAttached, false);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null);

    // Enable Ambient Glass with breathe:false -> STILL 0 AI observers & 0 visibilitychange listeners.
    api.setState({ enabled: true, breathe: false });
    assert.strictEqual(getAiObservers().length, 0, 'breathe:false must attach 0 AI observers');
    assert.strictEqual(env.doc._listenerCount('visibilitychange'), 0, 'breathe:false must attach 0 visibilitychange listeners');
    const stopEl = env.doc.createElement('button');
    stopEl.setAttribute('data-testid', 'input-cancel-button');
    env.doc.body.appendChild(stopEl);
    triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [stopEl], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'breathe:false must never set data-agy-ai-working');
    env.doc.body.removeChild(stopEl);

    // Enable breathe:true -> attaches via __AG_CREATE_GUARDED_OBSERVER__ and visibilitychange listener; idle stays OFF.
    api.setBreathe(true);
    assert.strictEqual(guardedCalls.length, 1, 'AI activity observer must use __AG_CREATE_GUARDED_OBSERVER__ when available');
    assert.strictEqual(guardedCalls[0].name, 'patches/ambient_theme.js', 'guarded observer uses canonical bundle name');
    assert.strictEqual(getAiObservers().filter(o => o.connected).length, 1, '1 AI observer attached when enabled && breathe');
    assert.strictEqual(env.doc._listenerCount('visibilitychange'), 1, '1 visibilitychange listener attached when enabled && breathe');
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'idle screen has no data-agy-ai-working');
    assert.strictEqual(api.probe().aiWorking, false);
    assert.strictEqual(api.probe().breathingAnimating, false);
    assert.strictEqual(api.probe().aiObserverAttached, true);

    // Toggle breathe:false -> completely disconnects AI observer & removes visibilitychange listener!
    api.setBreathe(false);
    assert.strictEqual(getAiObservers().filter(o => o.connected).length, 0, 'breathe:false disconnects AI observer');
    assert.strictEqual(env.doc._listenerCount('visibilitychange'), 0, 'breathe:false detaches visibilitychange listener');
    assert.strictEqual(api.probe().aiObserverAttached, false);
  }

  // 12b. Settings UI copy (EN & ID) + live preview swatch animates inside Settings even while full-screen is idle.
  for (const [lang, wantPhrase] of [['en', 'only while the AI is working'], ['id', 'hanya saat AI sedang bekerja']]) {
    const { env } = makeClockEnv({ lang, hostTheme: 'dark', resolvedTheme: 'dark' });
    run(env);
    const scroller = env.doc.createElement('div');
    scroller.setAttribute('data-testid', 'settings-main-scroller');
    const themeSection = env.doc.createElement('section');
    themeSection.id = 'theme';
    scroller.appendChild(themeSection);
    env.doc.body.appendChild(scroller);
    const card = env.win.__agAmbientTheme.mountSettingsCard(env.doc);
    const breatheRow = card.querySelector('[data-testid="ambient-glass-breathe-row"]');
    const desc = breatheRow.querySelector('.agy-amb-row-desc');
    assert.ok(desc.textContent.includes(wantPhrase), lang + ' breathing desc must mention AI working: ' + desc.textContent);
    env.win.__agAmbientTheme.setState({ enabled: true, breathe: true });
    assert.strictEqual(card.querySelector('.agy-amb-preview-glow').getAttribute('data-breathing'), 'true', 'Settings preview glow animates when breathe toggled ON');
    assert.strictEqual(env.doc.documentElement.getAttribute('data-agy-ai-working'), null, 'full-screen remains idle while only Settings preview animates');
  }

  // 12c. Immediate ON -> tool-to-tool handoff debounce (<500ms stays ON) -> genuine completion (>=500ms settles OFF)
  //      in BOTH Ambient Night & Ambient Light, plus decoy filtering (sidebar/MCP/send-button-loading ignored).
  for (const mode of ['dark', 'light']) {
    const { env, advance, triggerAiMutations } = makeClockEnv({ hostTheme: mode, resolvedTheme: mode });
    run(env);
    const api = env.win.__agAmbientTheme;
    const root = env.doc.documentElement;
    api.setState({ enabled: true, mode, breathe: true });

    // Decoys must NOT activate breathing:
    const sidebar = env.doc.createElement('div');
    sidebar.setAttribute('data-testid', 'conversation-list-sidebar');
    const sidebarShimmer = env.doc.createElement('span');
    sidebarShimmer.className = 'animate-shimmer-text';
    sidebar.appendChild(sidebarShimmer);
    env.doc.body.appendChild(sidebar);

    const mcpLoading = env.doc.createElement('div');
    mcpLoading.setAttribute('data-testid', 'mcp-app-pane-loading');
    const mcpShimmer = env.doc.createElement('span');
    mcpShimmer.className = 'animate-shimmer-text';
    mcpLoading.appendChild(mcpShimmer);
    env.doc.body.appendChild(mcpLoading);

    const conv = env.doc.createElement('div');
    conv.setAttribute('data-testid', 'conversation-view');
    conv.setAttribute('data-cascade-id', 'conv-1');
    const sendLoading = env.doc.createElement('button');
    sendLoading.setAttribute('data-testid', 'send-button-loading');
    conv.appendChild(sendLoading);
    env.doc.body.appendChild(conv);

    triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [sidebar, mcpLoading, conv], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, mode + ': decoys must never trigger data-agy-ai-working');
    conv.removeChild(sendLoading);

    // AI starts working: Stop button mounts -> IMMEDIATE ON (0ms, no timer advance needed!).
    advance(60);
    const stopBtn = env.doc.createElement('button');
    stopBtn.setAttribute('data-testid', 'input-cancel-button');
    stopBtn.className = 'agy-stop-button';
    conv.appendChild(stopBtn);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [stopBtn], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': input-cancel-button sets data-agy-ai-working immediately');
    assert.strictEqual(api.probe().aiWorking, true);
    assert.strictEqual(api.probe().breathingAnimating, true);

    // Tool-to-tool handoff: Stop button briefly unmounts (e.g. user typing mid-turn), < 500ms stays smoothly ON!
    conv.removeChild(stopBtn);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [], removedNodes: [stopBtn] }]);
    advance(120); // coalesced scan fires -> starts 500ms idle debounce
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': still ON right after scan starts idle debounce');
    advance(250); // 250ms < 500ms debounce
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': holds ON during <500ms tool-to-tool gap');

    // Next tool indicator mounts before 500ms -> cancels idle debounce and stays ON indefinitely!
    const toolStatus = env.doc.createElement('div');
    toolStatus.setAttribute('data-testid', 'ephemeral-tool-status');
    const toolShimmer = env.doc.createElement('span');
    toolShimmer.className = 'animate-shimmer-text';
    toolStatus.appendChild(toolShimmer);
    conv.appendChild(toolStatus);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [toolStatus], removedNodes: [] }]);
    advance(700);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': tool shimmer cancels pending idle debounce');

    // Shimmer class removed (AI finishes & returns to Send button) -> settles cleanly to idle after 500ms debounce!
    toolShimmer.className = '';
    triggerAiMutations([{ type: 'attributes', target: toolShimmer, attributeName: 'class' }]);
    advance(120); // coalesced scan detects idle -> starts 500ms debounce
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': still ON during debounce window');
    advance(350); // 350ms < 500ms
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', mode + ': still ON at 350ms');
    advance(200); // 550ms >= 500ms -> settled OFF!
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, mode + ': settles cleanly to idle after 500ms debounce');
    assert.strictEqual(api.probe().aiWorking, false);
    assert.strictEqual(api.probe().breathingAnimating, false);
  }

  // 12d. Waiting on user approval (interaction-takeover-card), conversation switching, Home screen,
  //      subagent side-pane open/close, and visibilitychange pause/resume re-sync.
  {
    const { env, advance, triggerAiMutations } = makeClockEnv({ hostTheme: 'dark', resolvedTheme: 'dark' });
    run(env);
    const api = env.win.__agAmbientTheme;
    const root = env.doc.documentElement;
    api.setState({ enabled: true, breathe: true });

    const conv = env.doc.createElement('div');
    conv.setAttribute('data-testid', 'conversation-view');
    conv.setAttribute('data-cascade-id', 'conv-A');
    const stopBtn = env.doc.createElement('button');
    stopBtn.setAttribute('data-testid', 'input-cancel-button');
    conv.appendChild(stopBtn);
    env.doc.body.appendChild(conv);
    triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [conv], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'conv-A working');

    // Permission / AskQuestion takeover card mounts in conv-A -> pauses working state cleanly.
    const takeover = env.doc.createElement('div');
    takeover.setAttribute('data-testid', 'interaction-takeover-card');
    conv.appendChild(takeover);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [takeover], removedNodes: [] }]);
    advance(650);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'interaction-takeover-card pauses breathing while waiting for user approval');

    // User approves -> takeover unmounts -> Stop button immediately resumes breathing!
    conv.removeChild(takeover);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [], removedNodes: [takeover] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'approving takeover resumes breathing immediately');

    // Switch conversation from active conv-A to idle conv-B -> clears cleanly without 500ms lag!
    conv.setAttribute('data-cascade-id', 'conv-B');
    conv.removeChild(stopBtn);
    triggerAiMutations([{ type: 'attributes', target: conv, attributeName: 'data-cascade-id' }]);
    advance(120);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'switching to idle conversation clears data-agy-ai-working without getting stuck');

    // Active subagent inside OPEN right side pane -> activates breathing!
    const sidePanel = env.doc.createElement('div');
    sidePanel.setAttribute('data-side-panel-open', 'true');
    const subConv = env.doc.createElement('div');
    subConv.setAttribute('data-testid', 'subagent-tab-conversation');
    subConv.setAttribute('data-cascade-id', 'sub-1');
    const subShimmer = env.doc.createElement('span');
    subShimmer.className = 'animate-shimmer-text';
    subConv.appendChild(subShimmer);
    sidePanel.appendChild(subConv);
    env.doc.body.appendChild(sidePanel);
    advance(60);
    triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [sidePanel], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'open subagent tab active shimmer triggers breathing');

    // Closing right side panel (data-side-panel-open="false") -> clears breathing cleanly!
    sidePanel.setAttribute('data-side-panel-open', 'false');
    triggerAiMutations([{ type: 'attributes', target: sidePanel, attributeName: 'data-side-panel-open' }]);
    advance(120);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'closed right side panel does not keep breathing stuck ON');

    // Re-open side panel & test visibilitychange pause + completion while backgrounded.
    sidePanel.setAttribute('data-side-panel-open', 'true');
    advance(60);
    triggerAiMutations([{ type: 'attributes', target: sidePanel, attributeName: 'data-side-panel-open' }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 're-opened active subagent resumes breathing');
    env.doc.hidden = true;
    env.doc.dispatchEvent({ type: 'visibilitychange' });
    assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), 'true', 'hidden pauses breathing');
    assert.strictEqual(api.probe().breathingAnimating, false, 'breathingAnimating false while hidden');

    // Subagent finishes while app is backgrounded; returning to foreground clears data-agy-ai-working synchronously (0ms, zero phantom pulse)!
    subConv.removeChild(subShimmer);
    env.doc.hidden = false;
    env.doc.dispatchEvent({ type: 'visibilitychange' });
    assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), null, 'foreground clears paused attr');
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'foreground re-sync clears finished AI work synchronously at 0ms (no phantom pulse)');
    assert.strictEqual(api.probe().aiWorking, false);
    assert.strictEqual(api.probe().breathingAnimating, false);

    // Active work in conv -> navigate to Home screen (unmount conv-view) -> clears immediately!
    conv.appendChild(stopBtn);
    advance(60);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [stopBtn], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'working before Home nav');
    env.doc.body.removeChild(conv);
    env.doc.body.removeChild(sidePanel);
    const home = env.doc.createElement('div');
    home.className = 'agy-home';
    env.doc.body.appendChild(home);
    triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [home], removedNodes: [conv, sidePanel] }]);
    advance(120);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'navigating to Home screen clears data-agy-ai-working cleanly');

    // Maximized side pane floating status (working) + ChatComposer Stop-and-Send + Coordinator worker stop all work!
    for (const makeWorkingEl of [
      () => {
        const b = env.doc.createElement('button');
        b.setAttribute('data-testid', 'chat-composer-stop-and-send');
        b.className = 'agy-stop-and-send-button';
        return b;
      },
      () => {
        const b = env.doc.createElement('button');
        b.setAttribute('data-testid', 'coordinator-worker-stop');
        return b;
      },
      () => {
        const b = env.doc.createElement('button');
        b.setAttribute('data-testid', 'aux-pane-floating-composer-status');
        b.setAttribute('data-status-kind', 'working');
        return b;
      },
      () => {
        const b = env.doc.createElement('div');
        b.setAttribute('data-testid', 'browser-subagent-thinking');
        return b;
      }
    ]) {
      const el = makeWorkingEl();
      env.doc.body.appendChild(el);
      advance(60);
      triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [el], removedNodes: [] }]);
      assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', el.getAttribute('data-testid') + ' triggers working');
      env.doc.body.removeChild(el);
      triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [], removedNodes: [el] }]);
      advance(700);
      assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, el.getAttribute('data-testid') + ' removal settles idle');
    }
  }

  // 12e. Regression guards for idle-status-text, Step 2/3 takeover pausing, side-question-panel /
  //      side-question-tab-content / subagent-tab-content scope isolation, and foreground resume.
  {
    const { env, advance, triggerAiMutations } = makeClockEnv({ hostTheme: 'dark', resolvedTheme: 'dark' });
    run(env);
    const api = env.win.__agAmbientTheme;
    const root = env.doc.documentElement;
    api.setState({ enabled: true, breathe: true });

    const conv = env.doc.createElement('div');
    conv.setAttribute('data-testid', 'conversation-view');
    conv.setAttribute('data-cascade-id', 'conv-idle-guard');
    env.doc.body.appendChild(conv);

    // 1. idle-status-text (background task / timer / blocked subagent) & running-items-card MUST NOT trigger breathing!
    const idleStatus = env.doc.createElement('button');
    idleStatus.setAttribute('data-testid', 'idle-status-text');
    const idleShimmer = env.doc.createElement('span');
    idleShimmer.className = 'animate-shimmer-text';
    idleStatus.appendChild(idleShimmer);
    conv.appendChild(idleStatus);

    const runningCard = env.doc.createElement('div');
    runningCard.setAttribute('data-testid', 'running-items-card');
    const runningCardShimmer = env.doc.createElement('span');
    runningCardShimmer.className = 'animate-shimmer-text';
    runningCard.appendChild(runningCardShimmer);
    conv.appendChild(runningCard);

    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [idleStatus, runningCard], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'idle-status-text & running-items-card shimmer must NOT trigger breathing');

    // 2. Step 2 (agent-loading) & Step 3 (.animate-shimmer-text) are paused when their conversation has interaction-takeover-card.
    const loading = env.doc.createElement('div');
    loading.setAttribute('data-testid', 'agent-loading');
    const loadingShimmer = env.doc.createElement('span');
    loadingShimmer.className = 'animate-shimmer-text';
    loading.appendChild(loadingShimmer);
    conv.appendChild(loading);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [loading], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'agent-loading activates breathing');

    const mainTakeover = env.doc.createElement('div');
    mainTakeover.setAttribute('data-testid', 'interaction-takeover-card');
    conv.appendChild(mainTakeover);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [mainTakeover], removedNodes: [] }]);
    advance(650);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'interaction-takeover-card pauses Step 2 agent-loading and Step 3 shimmer');

    // 3. Inline side-question-panel inside paused conversation-view stays active when side-question itself is working!
    const sqPanel = env.doc.createElement('div');
    sqPanel.setAttribute('data-testid', 'side-question-panel');
    const sqStop = env.doc.createElement('button');
    sqStop.setAttribute('data-testid', 'side-question-stop-button');
    const sqThink = env.doc.createElement('span');
    sqThink.setAttribute('data-testid', 'side-question-followup-thinking');
    sqPanel.appendChild(sqStop);
    sqPanel.appendChild(sqThink);
    conv.appendChild(sqPanel);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [sqPanel], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'active inline side-question-panel is not suppressed by main conversation takeover card');

    // Adding side-question-waiting-status inside side-question-panel DOES pause that inline side question.
    const sqWait = env.doc.createElement('div');
    sqWait.setAttribute('data-testid', 'side-question-waiting-status');
    sqPanel.appendChild(sqWait);
    triggerAiMutations([{ type: 'childList', target: sqPanel, addedNodes: [sqWait], removedNodes: [] }]);
    advance(650);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, 'side-question-waiting-status pauses its own inline side-question-panel');

    // Conversely, nested side-question-waiting-status does NOT pause an unblocked main conversation Stop button!
    conv.removeChild(mainTakeover);
    conv.removeChild(loading);
    const mainStop = env.doc.createElement('button');
    mainStop.setAttribute('data-testid', 'input-cancel-button');
    conv.appendChild(mainStop);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [mainStop], removedNodes: [mainTakeover, loading] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'nested side-question waiting status must not suppress unblocked main conversation');

    // Clean up main conv before testing side-question-tab-content & subagent-tab-content sibling takeover scopes.
    conv.removeChild(mainStop);
    conv.removeChild(sqPanel);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [], removedNodes: [mainStop, sqPanel] }]);
    advance(650);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), null);

    // 4. Sibling composer takeover inside side-question-tab-content & subagent-tab-content pauses conversation shimmer!
    for (const [wrapTid, convTid, compTid] of [
      ['side-question-tab-content', 'side-question-tab-conversation', 'side-question-tab-composer'],
      ['subagent-tab-content', 'subagent-tab-conversation', 'subagent-tab-composer']
    ]) {
      const tabWrap = env.doc.createElement('div');
      tabWrap.setAttribute('data-testid', wrapTid);
      const tabConv = env.doc.createElement('div');
      tabConv.setAttribute('data-testid', convTid);
      const tabShimmer = env.doc.createElement('span');
      tabShimmer.className = 'animate-shimmer-text';
      tabConv.appendChild(tabShimmer);
      const tabComp = env.doc.createElement('div');
      tabComp.setAttribute('data-testid', compTid);
      tabWrap.appendChild(tabConv);
      tabWrap.appendChild(tabComp);
      env.doc.body.appendChild(tabWrap);

      triggerAiMutations([{ type: 'childList', target: env.doc.body, addedNodes: [tabWrap], removedNodes: [] }]);
      assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', wrapTid + ' shimmer starts breathing');

      const tabTakeover = env.doc.createElement('div');
      tabTakeover.setAttribute('data-testid', 'interaction-takeover-card');
      tabComp.appendChild(tabTakeover);
      triggerAiMutations([{ type: 'childList', target: tabComp, addedNodes: [tabTakeover], removedNodes: [] }]);
      advance(650);
      assert.strictEqual(root.getAttribute('data-agy-ai-working'), null, wrapTid + ' sibling composer takeover card pauses conversation shimmer');

      env.doc.body.removeChild(tabWrap);
    }

    // 5. Foreground resume while AI is STILL working preserves active breathing immediately!
    conv.appendChild(mainStop);
    triggerAiMutations([{ type: 'childList', target: conv, addedNodes: [mainStop], removedNodes: [] }]);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true');
    env.doc.hidden = true;
    env.doc.dispatchEvent({ type: 'visibilitychange' });
    assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), 'true');
    env.doc.hidden = false;
    env.doc.dispatchEvent({ type: 'visibilitychange' });
    assert.strictEqual(root.getAttribute('data-agy-ambient-paused'), null);
    assert.strictEqual(root.getAttribute('data-agy-ai-working'), 'true', 'foreground resume while still working stays ON immediately');
    assert.strictEqual(api.probe().breathingAnimating, true);
  }
}
`

	scriptPath := filepath.Join(t.TempDir(), "audit.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("failed to write audit script: %v", err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node Ambient Glass runtime test failed: %v\n%s", err, string(out))
	}
}

func TestAmbientThemeLiveChromiumComputedStyles(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	var browserBin string
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			browserBin = p
			break
		}
	}
	if browserBin == "" {
		if p, err := exec.LookPath("google-chrome"); err == nil {
			browserBin = p
		} else if p, err := exec.LookPath("chromium"); err == nil {
			browserBin = p
		}
	}
	if browserBin == "" {
		t.Skip("no headless Chromium/Edge binary available on host")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ambBundle := filepath.Join(repoRoot, "web", "generated", "patches", "ambient_theme.js")
	if _, err := os.Stat(ambBundle); err != nil {
		t.Skipf("generated ambient_theme.js not built yet at %s", ambBundle)
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const http = require('http');
const net = require('net');
const os = require('os');
const path = require('path');
const { spawn } = require('child_process');

const ROOT = process.env.AGY_REPO_ROOT;
const BROWSER = process.env.AGY_BROWSER_BIN;
const WEB_DIR = path.join(ROOT, 'web');
const DESKTOP_CSS = path.join(ROOT, 'desktop', 'assets', 'desktop-ergonomics.css');

function getFreePort() {
  return new Promise((res, rej) => {
    const s = net.createServer();
    s.listen(0, '127.0.0.1', () => {
      const p = s.address().port;
      s.close(() => res(p));
    });
    s.on('error', rej);
  });
}

function pageHtml(mode) {
  const isDesktop = mode === 'desktop';
  return '<!DOCTYPE html><html lang="en" class="dark"' +
    (isDesktop ? ' data-agy-desktop-platform="windows" data-agy-desktop-mode="true"' : '') +
    '><head><meta charset="utf-8"/><meta name="viewport" content="width=device-width, initial-scale=1"/>' +
    '<script>' +
    'window.__AG_HOST_THEME__="dark";window.__AG_SYSTEM_THEME__="dark";window.__AG_RESOLVED_THEME__="dark";' +
    'window.__AG_AMBIENT_THEME__={enabled:true,color:"#264AD9",glass:"balanced",glow:"rich"};' +
    (isDesktop
      ? 'window.Android={getTheme:()=>"dark",getSystemTheme:()=>"dark",desktopSetPref:()=>true,onVisualThemeChanged:()=>{}};'
      : 'window.Android={getTheme:()=>"dark",getSystemTheme:()=>"dark",performHapticFeedback:()=>{},onVisualThemeChanged:()=>{}};') +
    '</script>' +
    '<script src="/generated/boot/theme-bootstrap.js"></script>' +
    '<link rel="stylesheet" href="/jetbox.css"/>' +
    '<link rel="stylesheet" href="/compiled_tailwind.css"/>' +
    (isDesktop ? '<link rel="stylesheet" href="/__desktop/desktop-ergonomics.css"/>' : '') +
    '</head><body data-agy-theme="gemini" class="dark theme-dark"><div id="root">' +
    '<div class="agy-shell">' +
      '<div data-testid="sidebar-split">' +
        '<div class="contents" style="--color-sidebar: var(--shell-canvas); --sidebar: var(--shell-canvas);">' +
          '<div id="desktop-sidebar-nav" role="navigation" class="h-full flex flex-col pb-2 bg-sidebar">' +
            '<div id="sidebar-top-nav" data-testid="sidebar-navigation-items"><button data-testid="new-conversation-button">New</button></div>' +
            '<div class="relative h-full w-full">' +
              '<div id="sidebar-mid-list" data-testid="conversation-list-sidebar" data-sidebar-scroll-container="true" class="relative w-full px-2" style="overflow-y:auto;height:120px">' +
                '<div id="sidebar-sec-hdr" data-testid="section-header" class="group/section-header bg-sidebar">Projects</div>' +
                '<div id="sidebar-sticky-wrap" class="bg-sidebar" style="position: sticky; top: 0px; z-index: 10; width: 100%"><div id="sidebar-pinned-sec-hdr" data-testid="section-header"><div class="group/section-header bg-sidebar">Pinned</div></div></div>' +
                '<div style="height:600px">Rows</div>' +
              '</div>' +
              '<div data-testid="plugins-section" class="flex flex-col gap-0.5 px-2"><div id="plugins-sec-hdr" data-testid="plugins-section-header" class="group/section-header bg-background">Plugins</div></div>' +
              '<div id="sidebar-bottom-shelves" data-testid="bottom-sticky-shelves" class="absolute bottom-0 left-0 right-0 bg-sidebar">' +
                '<div id="sidebar-bottom-shelf-row" data-testid="section-header" class="group/section-header bg-sidebar">Archived</div>' +
              '</div>' +
            '</div>' +
            '<div id="sidebar-footer-wrap" class="bg-sidebar"><button data-testid="settings-button">Settings</button></div>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div data-testid="sidebar-popover-backdrop" style="pointer-events:none;opacity:0"></div>' +
      '<div role="dialog" aria-hidden="true" class="surface-opaque"><button data-testid="settings-button"></button></div>' +
      '<div class="agy-sheet">' +
        '<div data-testid="pane-title-bar"><button>Tab</button></div>' +
        '<div class="absolute right-0 z-50 flex items-center shrink-0">' +
          '<div id="aux-cluster-inner" class="relative flex items-center gap-1 bg-background"><button data-testid="toggle-aux-sidebar"></button></div>' +
          '<div data-testid="window-controls-reserve" class="bg-background"></div>' +
        '</div>' +
        '<div data-testid="conversation-view">' +
          '<div class="agy-teammate-bubble" style="--session-speaker-accent:#60A5FA">' +
            '<span class="agy-session-speaker-avatar">SM</span>' +
            '<span class="agy-session-speaker-name">@surface-mapper</span>' +
          '</div>' +
          '<div id="composer-bottom-fade" class="absolute bottom-0 z-10 pointer-events-none left-4" style="height:48px;background:linear-gradient(to top, var(--background), transparent)"></div>' +
          '<div id="tw-from-bg-fade" class="bg-gradient-to-t from-background to-transparent"></div>' +
          '<div id="hover-actions-bar" style="background:linear-gradient(to right, transparent 0%, var(--background) 30%)"><button>Copy</button></div>' +
          '<div class="surface-composer"><div class="surface-composer-card"><input id="comp-in" type="text"/></div></div>' +
        '</div>' +
        '<div id="plugins-page-wrap" class="flex-1 flex flex-col overflow-hidden h-full min-h-0 bg-background" style="height:120px">' +
          '<div id="plugins-scroller" class="flex-1 overflow-y-auto min-h-0" style="height:120px;max-height:120px">' +
            '<div id="plugins-sticky-header" class="sticky top-0 z-20 bg-background">Plugins</div>' +
            '<div style="height:600px">Cards</div>' +
          '</div>' +
        '</div>' +
        '<div data-testid="csv-file-viewer"><div id="csv-sticky-hdr" role="row" class="sticky top-0 z-10 bg-secondary">Col</div></div>' +
        '<div id="code-scroller" class="overflow-x-auto" style="width:120px"><div style="width:600px"><div id="code-gutter-sticky" data-testid="code-gutter" class="sticky left-0 z-20 bg-background">1</div></div></div>' +
        '<div class="pdf-sdk-root"><div id="pdf-comments-hdr" class="comments-header-bar" style="position:sticky;top:0;background:var(--sdk-background-viewport)">Comments</div></div>' +
        '<div id="bottom-sheet-el" data-bottom-sheet-popup=""><div id="sheet-scroller" class="overflow-y-auto" style="height:120px"><div id="sheet-sticky-hdr" class="sticky top-0 z-10 bg-background">Usage</div><div style="height:600px">Body</div></div></div>' +
      '</div>' +
    '</div>' +
    (isDesktop ? '<div id="agy-desktop-statusbar">Status</div>' : '') +
    '<div class="settings-modal-container agy-gem-settings-shell">' +
      '<div data-testid="settings-menu-drawer" class="agy-gem-settings-drawer"></div>' +
      '<div class="agy-gem-settings-pane">' +
        '<div class="agy-gem-settings-header"></div>' +
        '<div data-testid="settings-sidebar"><div id="settings-sidebar-scroller" class="overflow-y-auto" style="height:120px"><div class="sticky top-0 bg-sidebar"><div class="agy-field"><input data-testid="settings-search-input"/></div></div><div style="height:600px">Items</div></div></div>' +
        '<div data-testid="settings-main-scroller"><div class="agy-upd-card"><span class="agy-upd-pill">Up to date</span></div></div>' +
      '</div>' +
    '</div>' +
    '<div class="agy-cat-backdrop" id="cat-bd"><div class="agy-cat-modal" id="cat-modal">' +
      '<div class="agy-sheet-handle" id="cat-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-cat-shell"><div class="agy-cat-header">Catalogue</div><div class="agy-cat-body"><div class="agy-cat-card">Item</div></div><div class="agy-cat-footer">Footer</div></div>' +
    '</div></div>' +
    '<div class="agy-remote-backdrop" id="rem-bd"><div class="agy-remote-modal" id="rem-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-remote-header">Remote</div><div class="agy-remote-body"><div class="agy-remote-byok-card">BYOK</div><div class="agy-remote-card">Host</div></div>' +
    '</div></div>' +
    '<div class="agy-ai-backdrop" id="ai-bd"><div class="agy-ai-modal" id="ai-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-ai-shell"><div class="agy-ai-header">AI</div><div class="agy-ai-body"><div class="agy-ai-section">Config</div></div><div class="agy-ai-footer">Save</div></div>' +
    '</div></div>' +
    '<div class="agy-ga-backdrop" id="ga-bd"><div class="agy-ga-modal" id="ga-modal">' +
      '<div class="agy-sheet-handle"><div class="agy-sheet-handle-pill"></div></div>' +
      '<div class="agy-ga-header">Google</div><div class="agy-ga-body"><div class="agy-ga-card">Account</div></div><div class="agy-ga-footer">Done</div>' +
    '</div></div>' +
    '<div id="picker-overlay" class="agy-overlay surface-glass" data-popover-popup=""><div data-testid="model-selector-panel"><div role="separator" id="picker-sep"></div></div></div>' +
    '<div id="plugins-overlay" class="agy-overlay surface-glass overflow-y-auto bg-card"><div role="menuitem">Plugin A</div></div>' +
    '<div id="orch-overlay" class="agy-overlay"><div data-testid="orchestrator-picker-row"></div></div>' +
    '<div id="effort-overlay" class="agy-overlay"><div data-testid="orchestrator-picker-effort"></div></div>' +
    '<div id="quota-overlay" class="agy-overlay"><div data-testid="model-quota-panel"></div></div>' +
    '<div id="leaf-popover" data-popover-popup="">Leaf Popover</div>' +
    '<div id="mention-listbox" role="listbox" data-mention-menu="" class="bg-card">Mention</div>' +
    '<div data-testid="overview-panel-host">' +
      '<div id="overview-single" data-testid="overview-panel-host-overlay" role="dialog" class="animate-overview-panel rounded-xl border border-border bg-card z-50 shadow-xl">' +
        '<div id="overview-single-inner" data-testid="overview-panel" data-layout="single"><div class="divide-y divide-border"><div>Review</div><div id="overview-subagents-div">Subagents 16</div></div></div>' +
      '</div>' +
      '<div id="overview-cards-wrap" data-testid="overview-panel-host-overlay" data-cards-overlay="true" class="animate-overview-panel bg-transparent z-50">' +
        '<div data-testid="overview-panel" data-layout="cards">' +
          '<section id="overview-card-main" data-testid="overview-panel-overview-card" class="rounded-2xl border border-border bg-card p-1.5">Overview</section>' +
        '</div>' +
      '</div>' +
    '</div>' +
    '</div>' +
    '<script src="/generated/patches/gemini_ui.js"></script>' +
    '<script src="/generated/patches/web_optimizations.js"></script>' +
    '<script src="/generated/patches/app_updates.js"></script>' +
    '<script src="/generated/patches/ambient_theme.js"></script>' +
    '<script src="/__lazy_modal_styles.js"></script>' +
    '<script>' +
    'if (typeof window.__agAttachSwipeDismiss === "function") {' +
      'window.__agAttachSwipeDismiss(document.getElementById("cat-bd"), document.getElementById("cat-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("rem-bd"), document.getElementById("rem-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("ai-bd"), document.getElementById("ai-modal"), function(){}, {});' +
      'window.__agAttachSwipeDismiss(document.getElementById("ga-bd"), document.getElementById("ga-modal"), function(){}, {});' +
    '}' +
    '</script>' +
    '</body></html>';
}

(async () => {
  const lazyModalStylesJs = [
    path.join(ROOT, 'web/src/patches/catalogue/styles.js'),
    path.join(ROOT, 'web/src/patches/remote_desktop/styles.js'),
    path.join(ROOT, 'web/src/patches/ai_models_menu/styles.js'),
    path.join(ROOT, 'web/src/patches/google_accounts/styles.js')
  ].map((f) => fs.readFileSync(f, 'utf8')).join('\n') +
    '\nensureCatalogueStyles();ensureRemoteStyles();ensureStyles();ensureGaStyles();\n';
  const srv = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    if (u.pathname === '/test') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(pageHtml(u.searchParams.get('mode') || 'android'));
      return;
    }
    if (u.pathname === '/__lazy_modal_styles.js') {
      res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8' });
      res.end(lazyModalStylesJs);
      return;
    }
    if (u.pathname === '/__desktop/desktop-ergonomics.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      res.end(fs.readFileSync(DESKTOP_CSS));
      return;
    }
    const full = path.resolve(WEB_DIR, u.pathname.replace(/^\/+/, ''));
    if (!full.startsWith(path.resolve(WEB_DIR)) || !fs.existsSync(full) || fs.statSync(full).isDirectory()) {
      res.writeHead(404); res.end(); return;
    }
    const ct = full.endsWith('.css') ? 'text/css' : (full.endsWith('.js') ? 'application/javascript' : 'application/octet-stream');
    res.writeHead(200, { 'Content-Type': ct });
    res.end(fs.readFileSync(full));
  });
  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  const httpPort = srv.address().port;
  const debugPort = await getFreePort();
  const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), 'agy-amb-cdp-'));

  const proc = spawn(BROWSER, [
    '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
    '--disable-extensions', '--disable-background-networking', '--disable-sync', '--mute-audio',
    '--disable-backgrounding-occluded-windows', '--disable-renderer-backgrounding',
    '--remote-debugging-port=' + debugPort, '--user-data-dir=' + profileDir, 'about:blank'
  ], { stdio: 'ignore' });

  try {
    let pageInfo = null;
    for (let i = 0; i < 200; i++) {
      if (proc.exitCode !== null) break;
      try {
        const list = await fetch('http://127.0.0.1:' + debugPort + '/json/list').then(r => r.json());
        pageInfo = list.find(t => t.type === 'page' && t.webSocketDebuggerUrl);
        if (pageInfo) break;
      } catch (_) {}
      await new Promise(r => setTimeout(r, 150));
    }
    assert.ok(pageInfo, 'connected to headless Chromium CDP target');
    const ws = new WebSocket(pageInfo.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.addEventListener('open', res, { once: true }); ws.addEventListener('error', rej, { once: true }); });
    let id = 0;
    const pending = new Map();
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id && pending.has(m.id)) {
        const p = pending.get(m.id); pending.delete(m.id);
        if (m.error) p.rej(new Error(m.error.message)); else p.res(m.result);
      }
    });
    const send = (method, params = {}) => new Promise((res, rej) => {
      const reqId = ++id; pending.set(reqId, { res, rej });
      ws.send(JSON.stringify({ id: reqId, method, params }));
    });
    await send('Page.enable');
    await send('Runtime.enable');
    await send('Page.bringToFront');
    await send('Emulation.setFocusEmulationEnabled', { enabled: true });
    await send('Page.addScriptToEvaluateOnNewDocument', {
      source: 'try{Object.defineProperty(Document.prototype,"hidden",{get:function(){return false;},configurable:true});Object.defineProperty(Document.prototype,"visibilityState",{get:function(){return "visible";},configurable:true});}catch(_){}'
    });

    const evalJs = async (expr) => {
      const r = await send('Runtime.evaluate', { returnByValue: true, expression: expr });
      if (r.exceptionDetails) {
        throw new Error('Runtime.evaluate exception: ' + JSON.stringify(r.exceptionDetails));
      }
      return r.result && r.result.value;
    };
    const navigateAndWaitReady = async (url) => {
      await send('Page.navigate', { url });
      for (let i = 0; i < 80; i++) {
        try {
          const ready = await evalJs('Boolean(document.readyState === "complete" && window.__agAmbientTheme && document.getElementById("leaf-popover"))');
          if (ready) return;
        } catch (_) {}
        await new Promise(r => setTimeout(r, 125));
      }
      throw new Error('Timed out waiting for page ready: ' + url);
    };

    // 1. Android 390x844 computed-style verification
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await navigateAndWaitReady('http://127.0.0.1:' + httpPort + '/test?mode=android');

    const android = await evalJs('(() => {' +
        'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
        'const bf = (s) => { const c = cs(s); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
        'if (!document.getElementById("__test-no-transitions")) {' +
          'const st = document.createElement("style"); st.id = "__test-no-transitions";' +
          'st.textContent = "*:not(#agy-ambient-glass-bg), *:not(#agy-ambient-glass-bg)::before, *:not(#agy-ambient-glass-bg)::after { transition: none !important; }";' +
          'document.head.appendChild(st);' +
        '}' +
        'let inFlowBlurredCount = 0;' +
        'for (const sel of [".surface-composer", ".agy-teammate-bubble", "#plugins-sticky-header", "#sheet-sticky-hdr", "#desktop-sidebar-nav", "#code-gutter-sticky"]) {' +
          'const el = document.querySelector(sel); if (!el) continue;' +
          'const c = getComputedStyle(el);' +
          'if ((c.backdropFilter && c.backdropFilter !== "none") || (c.webkitBackdropFilter && c.webkitBackdropFilter !== "none")) inFlowBlurredCount++;' +
        '}' +
        'return {' +
          'fast: document.documentElement.getAttribute("data-agy-ambient-fast"),' +
          'inFlowBlurredCount,' +
          'rootGlowImg: cs("#agy-ambient-glass-bg", "::before").backgroundImage,' +
          'titleBarBg: cs("[data-testid=\\"pane-title-bar\\"]").backgroundColor,' +
          'auxClusterBg: cs("#aux-cluster-inner").backgroundColor,' +
          'winReserveBg: cs("[data-testid=\\"window-controls-reserve\\"]").backgroundColor,' +
          'leftDrawerVis: cs("[data-testid=\\"sidebar-popover-backdrop\\"] + div[role=\\"dialog\\"]").visibility,' +
          'leftDrawerAfterOp: cs("[data-testid=\\"sidebar-popover-backdrop\\"] + div[role=\\"dialog\\"]", "::after").opacity,' +
          'settingsDrawerVis: cs("[data-testid=\\"settings-menu-drawer\\"]").visibility,' +
          'settingsDrawerOp: cs("[data-testid=\\"settings-menu-drawer\\"]").opacity,' +
          'speakerAvatarShadow: cs(".agy-session-speaker-avatar").boxShadow,' +
          'updPillBg: cs(".agy-upd-pill").backgroundColor,' +
          'composerBlur: bf(".surface-composer"),' +
          'leafPopoverBlur: bf("#leaf-popover"),' +
          'catModalBlur: bf("#cat-modal"),' +
          'overviewSingleBg: cs("#overview-single").backgroundColor,' +
          'overviewSingleBlur: bf("#overview-single"),' +
          'overviewSingleInnerBg: cs("#overview-single-inner").backgroundColor,' +
          'overviewCardsWrapBg: cs("#overview-cards-wrap").backgroundColor,' +
          'overviewCardsWrapBlur: bf("#overview-cards-wrap"),' +
          'overviewCardMainBg: cs("#overview-card-main").backgroundColor,' +
          'overviewCardMainBlur: bf("#overview-card-main"),' +
          'pickerContain: cs("#picker-overlay").contain,' +
          'pluginsOverlayBg: cs("#plugins-overlay").backgroundColor,' +
          'pluginsOverlayBlur: bf("#plugins-overlay"),' +
          'mentionListboxBg: cs("#mention-listbox").backgroundColor,' +
          'mentionListboxBlur: bf("#mention-listbox"),' +
          'composerFadeImg: cs("#composer-bottom-fade").backgroundImage,' +
          'composerFadeOp: cs("#composer-bottom-fade").opacity,' +
          'twFadeImg: cs("#tw-from-bg-fade").backgroundImage,' +
          'hoverBarImg: cs("#hover-actions-bar").backgroundImage,' +
          'hoverBarOp: cs("#hover-actions-bar").opacity,' +
          'pluginsPageBg: cs("#plugins-page-wrap").backgroundColor,' +
          'pluginsStickyBg: cs("#plugins-sticky-header").backgroundColor,' +
          'pluginsStickyImg: cs("#plugins-sticky-header").backgroundImage,' +
          'csvStickyBg: cs("#csv-sticky-hdr").backgroundColor,' +
          'csvStickyImg: cs("#csv-sticky-hdr").backgroundImage,' +
          'codeGutterStickyBg: cs("#code-gutter-sticky").backgroundColor,' +
          'pdfCommentsHdrBg: cs("#pdf-comments-hdr").backgroundColor,' +
          'sheetStickyBg: cs("#sheet-sticky-hdr").backgroundColor,' +
          'sheetStickyImg: cs("#sheet-sticky-hdr").backgroundImage,' +
          'settingsStickyBg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundColor,' +
          'settingsStickyImg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundImage,' +
          'pinnedSecHdrBg: cs("#sidebar-pinned-sec-hdr").backgroundColor,' +
          'stickyWrapBg: cs("#sidebar-sticky-wrap").backgroundColor,' +
          'stickyWrapBeforeContent: cs("#sidebar-sticky-wrap", "::before").content,' +
          'pluginsSecHdrBg: cs("#plugins-sec-hdr").backgroundColor,' +
          'bottomShelvesBg: cs("#sidebar-bottom-shelves").backgroundColor,' +
          'bottomShelvesImg: cs("#sidebar-bottom-shelves").backgroundImage,' +
          'catModalBg: cs("#cat-modal").backgroundColor,' +
          'catModalImg: cs("#cat-modal").backgroundImage,' +
          'catShieldDisp: cs("#cat-modal > .agy-swipe-card-shield").display,' +
          'catHandleBg: cs("#cat-handle").backgroundColor,' +
          'catShellBg: cs("#cat-modal .agy-cat-shell").backgroundColor,' +
          'catHeaderBg: cs("#cat-modal .agy-cat-header").backgroundColor,' +
          'catBodyBg: cs("#cat-modal .agy-cat-body").backgroundColor,' +
          'catFooterBg: cs("#cat-modal .agy-cat-footer").backgroundColor,' +
          'catCardBg: cs("#cat-modal .agy-cat-card").backgroundColor,' +
          'remModalBg: cs("#rem-modal").backgroundColor,' +
          'remModalImg: cs("#rem-modal").backgroundImage,' +
          'remHeaderBg: cs("#rem-modal .agy-remote-header").backgroundColor,' +
          'remBodyBg: cs("#rem-modal .agy-remote-body").backgroundColor,' +
          'remByokBg: cs("#rem-modal .agy-remote-byok-card").backgroundColor,' +
          'aiModalBg: cs("#ai-modal").backgroundColor,' +
          'aiModalImg: cs("#ai-modal").backgroundImage,' +
          'aiHeaderBg: cs("#ai-modal .agy-ai-header").backgroundColor,' +
          'aiBodyBg: cs("#ai-modal .agy-ai-body").backgroundColor,' +
          'aiFooterBg: cs("#ai-modal .agy-ai-footer").backgroundColor,' +
          'aiSectionBg: cs("#ai-modal .agy-ai-section").backgroundColor,' +
          'gaModalBg: cs("#ga-modal").backgroundColor,' +
          'gaModalImg: cs("#ga-modal").backgroundImage,' +
          'gaHeaderBg: cs("#ga-modal .agy-ga-header").backgroundColor,' +
          'gaBodyBg: cs("#ga-modal .agy-ga-body").backgroundColor,' +
          'gaCardBg: cs("#ga-modal .agy-ga-card").backgroundColor' +
        '};' +
      '})()');

    assert.strictEqual(android.fast, 'true', 'Android activates fast-glass');
    assert.strictEqual(android.inFlowBlurredCount, 0, 'Android in-flow/scrolling elements MUST stay strictly zero-blur');
    assert.ok(android.rootGlowImg && android.rootGlowImg.includes('radial-gradient('), 'single root #agy-ambient-glass-bg::before owns the ambient radial light');
    assert.strictEqual(android.titleBarBg, 'rgba(0, 0, 0, 0)', 'mobile pane-title-bar stays borderless transparent over single root ambient light');
    assert.strictEqual(android.auxClusterBg, 'rgba(0, 0, 0, 0)', 'top-right aux cluster wrapper is transparent (not opaque #03050C)');
    assert.strictEqual(android.winReserveBg, 'rgba(0, 0, 0, 0)', 'window-controls-reserve is transparent');
    assert.strictEqual(android.leftDrawerVis, 'hidden', 'closed portrait left drawer hidden');
    assert.strictEqual(android.leftDrawerAfterOp, '0', 'portrait drawer ::after black fade neutralized');
    assert.strictEqual(android.settingsDrawerVis, 'hidden', 'closed portrait settings drawer hidden');
    assert.strictEqual(android.settingsDrawerOp, '0', 'closed portrait settings drawer opacity 0');
    assert.ok(android.speakerAvatarShadow && android.speakerAvatarShadow !== 'none', 'Swarm speaker avatar styled');
    assert.ok(android.updPillBg.startsWith('rgba(') && !android.updPillBg.includes('128, 128, 128'), 'App updates pill tinted');
    assert.strictEqual(android.composerBlur, 'none', 'zero composer blur on Android');
    assert.ok(android.leafPopoverBlur.includes('blur(24px)'), 'floating popover uses neutral frosted glass blur: ' + android.leafPopoverBlur);
    assert.ok(android.catModalBlur.includes('blur(24px)'), 'floating modal uses neutral frosted glass blur: ' + android.catModalBlur);
    assert.strictEqual(android.overviewSingleBg, 'rgba(8, 11, 20, 0.84)', 'Android Night Overview Panel (single) uses high-legibility frosted glass: ' + android.overviewSingleBg);
    assert.ok(android.overviewSingleBlur.includes('blur(24px)'), 'Android Night Overview Panel (single) applies real frosted blur: ' + android.overviewSingleBlur);
    assert.strictEqual(android.overviewSingleInnerBg, 'rgba(0, 0, 0, 0)', 'Overview Panel inner container stays transparent (zero double-stacking)');
    assert.strictEqual(android.overviewCardsWrapBg, 'rgba(0, 0, 0, 0)', 'Overview Panel cards-layout outer wrapper stays transparent');
    assert.strictEqual(android.overviewCardsWrapBlur, 'none', 'Overview Panel cards-layout outer wrapper has zero blur');
    assert.strictEqual(android.overviewCardMainBg, 'rgba(8, 11, 20, 0.84)', 'Overview Panel cards-layout card uses high-legibility frosted glass');
    assert.ok(android.overviewCardMainBlur.includes('blur(24px)'), 'Overview Panel cards-layout card applies real frosted blur');
    assert.strictEqual(android.pickerContain, 'none', '.agy-overlay clears contain:layout so ::before backdrop-filter blurs live content');
    assert.strictEqual(android.pluginsOverlayBg, 'rgba(8, 11, 20, 0.84)', 'Scrollable leaf .agy-overlay.overflow-y-auto applies direct frosted glass');
    assert.ok(android.pluginsOverlayBlur.includes('blur(24px)'), 'Scrollable leaf .agy-overlay.overflow-y-auto applies direct frosted blur');
    assert.strictEqual(android.mentionListboxBg, 'rgba(8, 11, 20, 0.84)', '@-mention / slash listbox uses high-legibility frosted glass');
    assert.ok(android.mentionListboxBlur.includes('blur(24px)'), '@-mention / slash listbox applies frosted blur');
    assert.strictEqual(android.composerFadeImg, 'none', 'upstream 48px black composer bottom fade neutralized');
    assert.strictEqual(android.composerFadeOp, '0', 'upstream composer bottom fade opacity 0');
    assert.strictEqual(android.twFadeImg, 'none', 'Tailwind from-background fade neutralized');
    assert.strictEqual(android.hoverBarImg, 'none', 'hover action bar inline var(--background) gradient neutralized');
    assert.strictEqual(android.hoverBarOp, '1', 'hover action bar remains visible for interactive buttons');
    const parseAlpha = (c) => {
      if (!c) return 0;
      const rgba = c.match(/^rgba\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,\s*([0-9.]+)\s*\)$/);
      if (rgba) return parseFloat(rgba[1]);
      if (/^rgb\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*\)$/.test(c)) return 1;
      return 0;
    };
    assert.strictEqual(android.pluginsPageBg, 'rgba(0, 0, 0, 0)', 'Plugins/Customizations bg-background shell transparent');
    // At rest (scrollTop === 0), scroll-aware sticky headers stay 100% seamless/transparent (zero belang!).
    for (const [label, bg, img] of [
      ['Plugins sticky header (unscrolled)', android.pluginsStickyBg, android.pluginsStickyImg],
      ['Bottom sheet sticky header (unscrolled)', android.sheetStickyBg, android.sheetStickyImg],
      ['Settings sidebar sticky search (unscrolled)', android.settingsStickyBg, android.settingsStickyImg],
      ['Pinned sidebar section header (unscrolled)', android.pinnedSecHdrBg, 'none'],
      ['Sticky section wrapper (unscrolled)', android.stickyWrapBg, 'none'],
      ['Plugins section header (unscrolled)', android.pluginsSecHdrBg, 'none']
    ]) {
      assert.strictEqual(bg, 'rgba(0, 0, 0, 0)', label + ' must be transparent at rest (zero belang stripe): ' + bg);
      assert.strictEqual(img, 'none', label + ' must have zero gradient sheen: ' + img);
    }
    assert.strictEqual(android.stickyWrapBeforeContent, 'none', 'Unscrolled sticky section header must NOT render ::before veil');
    assert.strictEqual(android.codeGutterStickyBg, 'rgba(4, 7, 18, 0.48)', 'Unscrolled code gutter stays translucent neutral glass (zero vertical stripe)');
    for (const [label, val, img] of [
      ['CSV sticky header', android.csvStickyBg, android.csvStickyImg],
      ['PDF comments sticky header', android.pdfCommentsHdrBg, 'none'],
      ['Bottom sticky shelves (idle/closed)', android.bottomShelvesBg, android.bottomShelvesImg]
    ]) {
      assert.strictEqual(val, 'rgba(3, 5, 12, 0.96)', label + ' must use exact #03050C obsidian base (no bright navy): ' + val);
      assert.strictEqual(img, 'none', label + ' must have zero sheen gradient: ' + img);
    }

    // Verify scroll-activated frosted obsidian scrim activates on scroll AND stays steady on touch/drag
    // (ZERO brightening flash and ZERO blur-drop when [data-swiping] / [data-agy-sheet-dragging] is active!).
    const androidScrolled = await evalJs('(() => {' +
      'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
      'const bf = (s, p) => { const c = cs(s, p); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
      'for (const id of ["plugins-scroller", "sheet-scroller", "settings-sidebar-scroller", "sidebar-mid-list"]) {' +
        'const el = document.getElementById(id);' +
        'el.scrollTop = 64;' +
        'el.dispatchEvent(new Event("scroll", { bubbles: false }));' +
      '}' +
      'const codeSc = document.getElementById("code-scroller");' +
      'codeSc.scrollLeft = 40;' +
      'codeSc.dispatchEvent(new Event("scroll", { bubbles: false }));' +
      'for (const sel of ["#plugins-sticky-header", "#sheet-sticky-hdr", "[data-testid=\\"settings-sidebar\\"] .sticky.top-0", "#sidebar-pinned-sec-hdr"]) {' +
        'document.querySelector(sel).style.setProperty("transition", "none", "important");' +
      '}' +
      'const out = {' +
        'pluginsBg: cs("#plugins-sticky-header").backgroundColor,' +
        'pluginsImg: cs("#plugins-sticky-header").backgroundImage,' +
        'pluginsBlur: bf("#plugins-sticky-header"),' +
        'sheetBg: cs("#sheet-sticky-hdr").backgroundColor,' +
        'sheetBlur: bf("#sheet-sticky-hdr"),' +
        'sheetPopupRestBg: cs("#bottom-sheet-el").backgroundColor,' +
        'sheetPopupRestBlur: bf("#bottom-sheet-el"),' +
        'settingsBg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundColor,' +
        'settingsBlur: bf("[data-testid=\\"settings-sidebar\\"] .sticky.top-0"),' +
        'pinnedBg: cs("#sidebar-pinned-sec-hdr").backgroundColor,' +
        'pinnedBlur: bf("#sidebar-pinned-sec-hdr"),' +
        'stickyWrapScrolledBg: cs("#sidebar-sticky-wrap").backgroundColor,' +
        'stickyWrapBeforeBgImg: cs("#sidebar-sticky-wrap", "::before").backgroundImage,' +
        'stickyWrapBeforeBlur: bf("#sidebar-sticky-wrap", "::before"),' +
        'stickyWrapBeforeLeft: cs("#sidebar-sticky-wrap", "::before").left,' +
        'stickyWrapBeforeRight: cs("#sidebar-sticky-wrap", "::before").right,' +
        'codeGutterXBg: cs("#code-gutter-sticky").backgroundColor,' +
        'codeGutterXBlur: bf("#code-gutter-sticky")' +
      '};' +
      'const bsEl = document.getElementById("bottom-sheet-el");' +
      'bsEl.setAttribute("data-swiping", "");' +
      'bsEl.setAttribute("data-agy-sheet-dragging", "1");' +
      'document.documentElement.classList.add("agy-sheet-dragging");' +
      'out.sheetSwipingPopupBg = cs("#bottom-sheet-el").backgroundColor;' +
      'out.sheetSwipingPopupBlur = bf("#bottom-sheet-el");' +
      'out.sheetSwipingBlur = bf("#sheet-sticky-hdr");' +
      'out.sheetSwipingBg = cs("#sheet-sticky-hdr").backgroundColor;' +
      'bsEl.removeAttribute("data-swiping");' +
      'bsEl.removeAttribute("data-agy-sheet-dragging");' +
      'document.documentElement.classList.remove("agy-sheet-dragging");' +
      'return out;' +
    '})()');
    for (const [label, bg, blur] of [
      ['Plugins sticky header (scrolled)', androidScrolled.pluginsBg, androidScrolled.pluginsBlur],
      ['Bottom sheet sticky header (scrolled)', androidScrolled.sheetBg, androidScrolled.sheetBlur],
      ['Settings sidebar sticky search (scrolled)', androidScrolled.settingsBg, androidScrolled.settingsBlur]
    ]) {
      assert.strictEqual(bg, 'rgba(3, 5, 12, 0.84)', label + ' activates neutral #03050C obsidian scrim: ' + bg);
      assert.ok(blur.includes('blur('), label + ' activates frosted obsidian blur to carry ambient glow smoothly: ' + blur);
    }
    assert.strictEqual(androidScrolled.pinnedBg, 'rgba(0, 0, 0, 0)', 'Scrolled inset section-header stays transparent (zero dark rectangular box): ' + androidScrolled.pinnedBg);
    assert.strictEqual(androidScrolled.stickyWrapScrolledBg, 'rgba(0, 0, 0, 0)', 'Scrolled sticky wrapper itself stays transparent: ' + androidScrolled.stickyWrapScrolledBg);
    assert.ok(androidScrolled.stickyWrapBeforeBgImg.includes('linear-gradient('), 'Scrolled sticky wrapper ::before renders feathered translucent gradient veil: ' + androidScrolled.stickyWrapBeforeBgImg);
    assert.ok(androidScrolled.stickyWrapBeforeBlur.includes('blur(20px)'), 'Scrolled sticky wrapper ::before applies 20px frosted blur: ' + androidScrolled.stickyWrapBeforeBlur);
    assert.strictEqual(androidScrolled.stickyWrapBeforeLeft, '-8px', 'Scrolled sticky wrapper ::before expands full-bleed left across px-2');
    assert.strictEqual(androidScrolled.stickyWrapBeforeRight, '-8px', 'Scrolled sticky wrapper ::before expands full-bleed right across px-2');
    assert.strictEqual(androidScrolled.pluginsImg, 'none', 'Scrolled Plugins header has zero sheen gradient');
    assert.strictEqual(androidScrolled.codeGutterXBg, 'rgba(3, 5, 12, 0.96)', 'Horizontally scrolled code gutter switches to opaque #03050C');
    assert.strictEqual(androidScrolled.codeGutterXBlur, 'none', 'Code gutter stays strictly zero-blur even when horizontally scrolled');
    assert.strictEqual(androidScrolled.sheetSwipingPopupBg, androidScrolled.sheetPopupRestBg, 'Touching/swiping bottom sheet MUST keep identical frosted fill (no brightening flash)');
    assert.strictEqual(androidScrolled.sheetSwipingPopupBlur, androidScrolled.sheetPopupRestBlur, 'Touching/swiping bottom sheet MUST keep identical frosted blur (no sharp text pop-through)');
    assert.strictEqual(androidScrolled.sheetSwipingBg, androidScrolled.sheetBg, 'Touching/swiping bottom sheet MUST keep scrolled sticky header color steady');
    assert.strictEqual(androidScrolled.sheetSwipingBlur, androidScrolled.sheetBlur, 'Touching/swiping bottom sheet MUST keep scrolled sticky header blur steady');
    // Single-Light-Source: All 4 modals render true neutral frosted glass (ZERO duplicate radial-gradient glow!)
    for (const [label, bg, img] of [
      ['Catalogue modal', android.catModalBg, android.catModalImg],
      ['Remote Desktop modal', android.remModalBg, android.remModalImg],
      ['AI Models modal', android.aiModalBg, android.aiModalImg],
      ['Google Accounts modal', android.gaModalBg, android.gaModalImg]
    ]) {
      assert.strictEqual(bg, 'rgba(6, 9, 18, 0.86)', label + ' outer surface must be neutral frosted glass rgba(6, 9, 18, 0.86): ' + bg);
      assert.ok(!img || !img.includes('radial-gradient('), label + ' must NOT bake a duplicate radial-gradient ambient light: ' + img);
    }

    // Verify Ambient Light mode Overview Panel, bottom sheet steady-on-touch & popover legibility across balanced & crystal presets on Android
    const androidLight = await evalJs('(() => {' +
      'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
      'const bf = (s, p) => { const c = cs(s, p); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "light", glass: "balanced" });' +
      'const bsEl = document.getElementById("bottom-sheet-el");' +
      'const sheetLightRestBg = cs("#bottom-sheet-el").backgroundColor;' +
      'const sheetLightRestBlur = bf("#bottom-sheet-el");' +
      'bsEl.setAttribute("data-swiping", "");' +
      'bsEl.setAttribute("data-agy-sheet-dragging", "1");' +
      'document.documentElement.classList.add("agy-sheet-dragging");' +
      'const sheetLightSwipingBg = cs("#bottom-sheet-el").backgroundColor;' +
      'const sheetLightSwipingBlur = bf("#bottom-sheet-el");' +
      'bsEl.removeAttribute("data-swiping");' +
      'bsEl.removeAttribute("data-agy-sheet-dragging");' +
      'document.documentElement.classList.remove("agy-sheet-dragging");' +
      'const balanced = { ovBg: cs("#overview-single").backgroundColor, ovBlur: bf("#overview-single"), cardBg: cs("#overview-card-main").backgroundColor, cardBlur: bf("#overview-card-main"), modalBg: cs("#cat-modal").backgroundColor, stickySecHdrBg: cs("#sidebar-pinned-sec-hdr").backgroundColor, stickyWrapBeforeBgImg: cs("#sidebar-sticky-wrap", "::before").backgroundImage, stickyWrapBeforeBlur: bf("#sidebar-sticky-wrap", "::before"), pluginsSecHdrBg: cs("#plugins-sec-hdr").backgroundColor, sheetLightRestBg, sheetLightRestBlur, sheetLightSwipingBg, sheetLightSwipingBlur };' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "light", glass: "crystal" });' +
      'const crystal = { ovBg: cs("#overview-single").backgroundColor, ovBlur: bf("#overview-single"), modalBg: cs("#cat-modal").backgroundColor };' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "dark", glass: "balanced" });' +
      'return { balanced, crystal };' +
    '})()');
    assert.strictEqual(androidLight.balanced.ovBg, 'rgba(255, 255, 255, 0.88)', 'Android Light (balanced) Overview Panel uses crisp frosted white: ' + androidLight.balanced.ovBg);
    assert.ok(androidLight.balanced.ovBlur.includes('blur(24px)'), 'Android Light (balanced) Overview Panel blurs live text: ' + androidLight.balanced.ovBlur);
    assert.strictEqual(androidLight.balanced.cardBg, 'rgba(255, 255, 255, 0.88)', 'Android Light (balanced) Overview cards-layout card uses crisp frosted white');
    assert.ok(androidLight.balanced.cardBlur.includes('blur(24px)'), 'Android Light (balanced) Overview cards-layout card blurs live text');
    assert.strictEqual(androidLight.balanced.modalBg, 'rgba(250, 251, 255, 0.9)', 'Android Light (balanced) modal uses high-legibility frosted pearl');
    assert.strictEqual(androidLight.balanced.stickySecHdrBg, 'rgba(0, 0, 0, 0)', 'Android Light scrolled section-header stays transparent (zero white rectangular box)');
    assert.strictEqual(androidLight.balanced.pluginsSecHdrBg, 'rgba(0, 0, 0, 0)', 'Android Light plugins-section-header stays transparent');
    assert.ok(androidLight.balanced.stickyWrapBeforeBgImg.includes('246, 248, 252'), 'Android Light scrolled sticky wrapper ::before uses pearl feathered gradient veil: ' + androidLight.balanced.stickyWrapBeforeBgImg);
    assert.ok(androidLight.balanced.stickyWrapBeforeBlur.includes('blur(20px)'), 'Android Light scrolled sticky wrapper ::before keeps 20px frosted blur: ' + androidLight.balanced.stickyWrapBeforeBlur);
    assert.strictEqual(androidLight.balanced.sheetLightSwipingBg, androidLight.balanced.sheetLightRestBg, 'Android Light bottom sheet MUST NOT brighten/flash when touched or dragged');
    assert.strictEqual(androidLight.balanced.sheetLightSwipingBlur, androidLight.balanced.sheetLightRestBlur, 'Android Light bottom sheet MUST NOT drop blur when touched or dragged');
    assert.strictEqual(androidLight.crystal.ovBg, 'rgba(255, 255, 255, 0.84)', 'Android Light (crystal) Overview Panel keeps >=0.84 alpha: ' + androidLight.crystal.ovBg);
    assert.ok(androidLight.crystal.ovBlur.includes('blur(28px)'), 'Android Light (crystal) Overview Panel applies 28px frosted blur: ' + androidLight.crystal.ovBlur);

    // Verify AI-working-gated Ambient Breathing computed styles in real Chromium (Night + Light + paused + reduced-motion):
    const breatheCheck = await evalJs('(() => {' +
      'document.documentElement.classList.remove("agy-swipe-active", "agy-drawer-dragging", "agy-sheet-dragging");' +
      'const bgCs = () => getComputedStyle(document.getElementById("agy-ambient-glass-bg"), "::before");' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "dark", breathe: true });' +
      'const idleDark = { anim: bgCs().animationName, wc: bgCs().willChange, tr: bgCs().transitionProperty };' +
      'const conv = document.querySelector("[data-testid=\\"conversation-view\\"]");' +
      'const stopBtn = document.createElement("button");' +
      'stopBtn.setAttribute("data-testid", "input-cancel-button");' +
      'stopBtn.className = "agy-stop-button";' +
      'conv.appendChild(stopBtn);' +
      'window.__agAmbientTheme.refreshAiActivity();' +
      'const workingDark = { attr: document.documentElement.getAttribute("data-agy-ai-working"), pausedAttr: document.documentElement.getAttribute("data-agy-ambient-paused"), hidden: document.hidden, htmlCls: document.documentElement.className, bodyCls: document.body.className, anim: bgCs().animationName, state: bgCs().animationPlayState, wc: bgCs().willChange };' +
      'document.documentElement.setAttribute("data-agy-ambient-paused", "true");' +
      'const pausedDark = { state: bgCs().animationPlayState };' +
      'document.documentElement.removeAttribute("data-agy-ambient-paused");' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "light", breathe: true });' +
      'const workingLight = { anim: bgCs().animationName, state: bgCs().animationPlayState };' +
      'conv.removeChild(stopBtn);' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "dark", breathe: false });' +
      'const offState = { attr: document.documentElement.getAttribute("data-agy-ai-working"), anim: bgCs().animationName, wc: bgCs().willChange };' +
      'return { idleDark, workingDark, pausedDark, workingLight, offState };' +
    '})()');
    assert.strictEqual(breatheCheck.idleDark.anim, 'none', 'idle Ambient Breathing must NOT animate full-screen glow');
    assert.strictEqual(breatheCheck.idleDark.wc, 'auto', 'idle Ambient Breathing must NOT promote will-change');
    assert.ok(breatheCheck.idleDark.tr.includes('opacity'), 'Ambient glow ::before keeps smooth opacity settle transition: ' + breatheCheck.idleDark.tr);
    assert.strictEqual(breatheCheck.workingDark.attr, 'true', 'Stop button sets data-agy-ai-working="true"');
    assert.strictEqual(breatheCheck.workingDark.anim, 'agyAmbGlowBreathe', 'AI-working Night mode animates agyAmbGlowBreathe');
    assert.strictEqual(breatheCheck.workingDark.state, 'running', 'AI-working animation is running (' + JSON.stringify(breatheCheck.workingDark) + ')');
    assert.strictEqual(breatheCheck.workingDark.wc, 'opacity', 'AI-working promotes will-change: opacity');
    assert.strictEqual(breatheCheck.pausedDark.state, 'paused', 'data-agy-ambient-paused pauses breathing animation');
    assert.strictEqual(breatheCheck.workingLight.anim, 'agyAmbGlowBreathe', 'AI-working Light mode animates agyAmbGlowBreathe');
    assert.strictEqual(breatheCheck.workingLight.state, 'running', 'AI-working Light mode animation is running');
    assert.strictEqual(breatheCheck.offState.attr, null, 'breathe:false clears data-agy-ai-working');
    assert.strictEqual(breatheCheck.offState.anim, 'none', 'breathe:false disables animation');
    assert.strictEqual(breatheCheck.offState.wc, 'auto', 'breathe:false releases will-change');

    // Verify prefers-reduced-motion: reduce disables animation even while AI is working.
    await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
    const reducedCheck = await evalJs('(() => {' +
      'const bgCs = () => getComputedStyle(document.getElementById("agy-ambient-glass-bg"), "::before");' +
      'const conv = document.querySelector("[data-testid=\\"conversation-view\\"]");' +
      'const stopBtn = document.createElement("button");' +
      'stopBtn.setAttribute("data-testid", "input-cancel-button");' +
      'conv.appendChild(stopBtn);' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "dark", breathe: true });' +
      'const res = { anim: bgCs().animationName, wc: bgCs().willChange };' +
      'conv.removeChild(stopBtn);' +
      'window.__agAmbientTheme.setState({ enabled: true, mode: "dark", breathe: false });' +
      'return res;' +
    '})()');
    await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'no-preference' }] });
    assert.strictEqual(reducedCheck.anim, 'none', 'prefers-reduced-motion: reduce disables breathing animation even while AI is working');
    assert.strictEqual(reducedCheck.wc, 'auto', 'prefers-reduced-motion: reduce disables will-change');
    assert.strictEqual(android.catShieldDisp, 'none', 'swipe-card-shield hidden under Ambient Glass (no #1e1f20 gray box)');
    assert.strictEqual(android.catHandleBg, 'rgba(0, 0, 0, 0)', 'sheet drag handle transparent over modal glass');
    for (const [label, val] of [
      ['cat-shell', android.catShellBg], ['cat-header', android.catHeaderBg], ['cat-body', android.catBodyBg], ['cat-footer', android.catFooterBg],
      ['rem-header', android.remHeaderBg], ['rem-body', android.remBodyBg],
      ['ai-header', android.aiHeaderBg], ['ai-body', android.aiBodyBg], ['ai-footer', android.aiFooterBg],
      ['ga-header', android.gaHeaderBg], ['ga-body', android.gaBodyBg]
    ]) {
      assert.strictEqual(val, 'rgba(0, 0, 0, 0)', label + ' must be transparent (zero opaque #1e1f20 gray)');
    }
    for (const [label, val] of [
      ['cat-card', android.catCardBg], ['rem-byok-card', android.remByokBg], ['ai-section', android.aiSectionBg], ['ga-card', android.gaCardBg]
    ]) {
      assert.ok(val === 'rgba(255, 255, 255, 0.043)' || val === 'rgba(255, 255, 255, 0.045)', label + ' matches Settings Ambient Glass neutral glassy card: ' + val);
    }

    // 2. Windows Desktop 1440x900 computed-style verification (with desktop-ergonomics.css loaded!)
    await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await navigateAndWaitReady('http://127.0.0.1:' + httpPort + '/test?mode=desktop');

    const desktop = await evalJs('(() => {' +
        'const cs = (s, p) => getComputedStyle(document.querySelector(s), p || null);' +
        'const bf = (s, p) => { const c = cs(s, p); return (c.backdropFilter && c.backdropFilter !== "none") ? c.backdropFilter : ((c.webkitBackdropFilter && c.webkitBackdropFilter !== "none") ? c.webkitBackdropFilter : "none"); };' +
        'if (!document.getElementById("__test-no-transitions")) {' +
          'const st = document.createElement("style"); st.id = "__test-no-transitions";' +
          'st.textContent = "*:not(#agy-ambient-glass-bg), *:not(#agy-ambient-glass-bg)::before, *:not(#agy-ambient-glass-bg)::after { transition: none !important; }";' +
          'document.head.appendChild(st);' +
        '}' +
        'const restingBorder = cs(".surface-composer").borderColor;' +
        'document.getElementById("comp-in").focus();' +
        'const focusedBorder = cs(".surface-composer").borderColor;' +
        'const res = {' +
          'fast: document.documentElement.getAttribute("data-agy-ambient-fast"),' +
          'pickerBg: cs("#picker-overlay").backgroundColor,' +
          'pickerSelfBlur: bf("#picker-overlay"),' +
          'pickerBeforeBg: cs("#picker-overlay", "::before").backgroundColor,' +
          'pickerBeforeBlur: bf("#picker-overlay", "::before"),' +
          'orchBg: cs("#orch-overlay").backgroundColor,' +
          'effortBg: cs("#effort-overlay").backgroundColor,' +
          'quotaBg: cs("#quota-overlay").backgroundColor,' +
          'panelBg: cs("[data-testid=\\"model-selector-panel\\"]").backgroundColor,' +
          'quotaInnerBg: cs("[data-testid=\\"model-quota-panel\\"]").backgroundColor,' +
          'sepBg: cs("#picker-sep").backgroundColor,' +
          'leafPopoverBlur: bf("#leaf-popover"),' +
          'settingsSidebarBg: cs("[data-testid=\\"settings-sidebar\\"]").backgroundColor,' +
          'settingsStickyBg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundColor,' +
          'settingsStickyImg: cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundImage,' +
          'desktopNavBg: cs("#desktop-sidebar-nav").backgroundColor,' +
          'desktopNavBorderR: cs("#desktop-sidebar-nav").borderRightWidth,' +
          'desktopMidListBg: cs("#sidebar-mid-list").backgroundColor,' +
          'desktopMidListImg: cs("#sidebar-mid-list").backgroundImage,' +
          'desktopMidListBorderR: cs("#sidebar-mid-list").borderRightStyle,' +
          'desktopSecHdrBg: cs("#sidebar-sec-hdr").backgroundColor,' +
          'desktopFooterBg: cs("#sidebar-footer-wrap").backgroundColor,' +
          'desktopBottomShelvesBg: cs("#sidebar-bottom-shelves").backgroundColor,' +
          'desktopBottomShelvesBlur: bf("#sidebar-bottom-shelves"),' +
          'desktopBottomShelfInnerBg: cs("#sidebar-bottom-shelf-row").backgroundColor,' +
          'statusBarBg: cs("#agy-desktop-statusbar").backgroundColor,' +
          'statusBarImg: cs("#agy-desktop-statusbar").backgroundImage,' +
          'composerFadeImg: cs("#composer-bottom-fade").backgroundImage,' +
          'catModalBg: cs("#cat-modal").backgroundColor,' +
          'catModalImg: cs("#cat-modal").backgroundImage,' +
          'composerBg: cs(".surface-composer").backgroundColor,' +
          'restingBorder,' +
          'focusedBorder' +
        '};' +
        'const setSc = document.getElementById("settings-sidebar-scroller");' +
        'const setSt = document.querySelector("[data-testid=\\"settings-sidebar\\"] .sticky.top-0");' +
        'setSt.style.setProperty("transition", "none", "important");' +
        'setSc.scrollTop = 64;' +
        'setSc.dispatchEvent(new Event("scroll", { bubbles: false }));' +
        'res.settingsStickyScrolledBg = cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundColor;' +
        'res.settingsStickyScrolledImg = cs("[data-testid=\\"settings-sidebar\\"] .sticky.top-0").backgroundImage;' +
        'res.settingsStickyScrolledBlur = bf("[data-testid=\\"settings-sidebar\\"] .sticky.top-0");' +
        'window.__agAmbientTheme.setEnabled(false);' +
        'res.disabledPickerBg = cs("#picker-overlay").backgroundColor;' +
        'return res;' +
      '})()');

    assert.strictEqual(desktop.fast, null, 'Desktop does not set fast-glass');
    assert.strictEqual(desktop.pickerBg, 'rgba(0, 0, 0, 0)', 'Desktop Model Picker .agy-overlay must be transparent (not opaque #1E2024)');
    assert.strictEqual(desktop.pickerSelfBlur, 'none', 'Desktop .agy-overlay wrapper keeps backdrop-filter:none for flyout escaping');
    assert.ok(desktop.pickerBeforeBg.startsWith('rgba('), 'Desktop .agy-overlay::before renders neutral translucent frosted glass');
    assert.ok(desktop.pickerBeforeBlur.includes('blur(24px)'), 'Desktop .agy-overlay::before applies balanced 24px frosted blur: ' + desktop.pickerBeforeBlur);
    assert.strictEqual(desktop.orchBg, 'rgba(0, 0, 0, 0)', 'Desktop Orchestrator submenu .agy-overlay transparent');
    assert.strictEqual(desktop.effortBg, 'rgba(0, 0, 0, 0)', 'Desktop Effort submenu .agy-overlay transparent');
    assert.strictEqual(desktop.quotaBg, 'rgba(0, 0, 0, 0)', 'Desktop Quota .agy-overlay transparent');
    assert.strictEqual(desktop.panelBg, 'rgba(0, 0, 0, 0)', 'model-selector-panel transparent');
    assert.strictEqual(desktop.quotaInnerBg, 'rgba(0, 0, 0, 0)', 'model-quota-panel transparent');
    assert.strictEqual(desktop.sepBg, 'rgba(255, 255, 255, 0.11)', 'Desktop separator uses translucent hairline, not #2E323A');
    assert.ok(desktop.leafPopoverBlur.includes('blur(24px)'), 'Desktop standalone [data-popover-popup] gets 24px frosted blur: ' + desktop.leafPopoverBlur);
    assert.strictEqual(desktop.settingsSidebarBg, 'rgba(8, 10, 18, 0.24)', 'Desktop settings-sidebar is clean neutral translucent glass');
    assert.strictEqual(desktop.settingsStickyBg, 'rgba(0, 0, 0, 0)', 'Desktop settings-sidebar .sticky.top-0 is seamless transparent at rest (zero belang)');
    assert.strictEqual(desktop.settingsStickyImg, 'none', 'Desktop settings-sidebar .sticky.top-0 has zero sheen gradient at rest');
    assert.strictEqual(desktop.settingsStickyScrolledBg, 'rgba(3, 5, 12, 0.84)', 'Desktop settings-sidebar .sticky.top-0 activates #03050C obsidian scrim when scrolled');
    assert.strictEqual(desktop.settingsStickyScrolledImg, 'none', 'Desktop settings-sidebar .sticky.top-0 has zero sheen gradient when scrolled');
    assert.ok(desktop.settingsStickyScrolledBlur.includes('blur(14px)'), 'Desktop settings-sidebar .sticky.top-0 frosts scrolled nav rows smoothly: ' + desktop.settingsStickyScrolledBlur);
    assert.ok(desktop.desktopNavBg.startsWith('rgba(8, 10, 18,'), 'Desktop sidebar [role=navigation] renders unified neutral glass rail: ' + desktop.desktopNavBg);
    assert.strictEqual(desktop.desktopNavBorderR, '1px', 'Desktop sidebar [role=navigation] owns continuous full-height 1px right border');
    assert.strictEqual(desktop.desktopMidListBg, 'rgba(0, 0, 0, 0)', 'Inner conversation-list-sidebar is transparent (zero 4-band belang)');
    assert.strictEqual(desktop.desktopMidListImg, 'none', 'Inner conversation-list-sidebar has no separate gradient seam');
    assert.strictEqual(desktop.desktopMidListBorderR, 'none', 'Inner conversation-list-sidebar has no broken mid-height right border');
    assert.strictEqual(desktop.desktopSecHdrBg, 'rgba(0, 0, 0, 0)', 'Sidebar section-header is transparent');
    assert.strictEqual(desktop.desktopFooterBg, 'rgba(0, 0, 0, 0)', 'Sidebar bottom Settings wrapper is transparent');
    assert.strictEqual(desktop.desktopBottomShelvesBg, 'rgba(3, 5, 12, 0.84)', 'Desktop real-DOM sibling bottom-sticky-shelves uses frosted #03050C obsidian scrim');
    assert.ok(desktop.desktopBottomShelvesBlur.includes('blur(14px)'), 'Desktop bottom-sticky-shelves carries frosted blur: ' + desktop.desktopBottomShelvesBlur);
    assert.strictEqual(desktop.desktopBottomShelfInnerBg, 'rgba(0, 0, 0, 0)', 'Inner G4 section-header inside bottom-sticky-shelves is transparent (zero double-stacking)');
    assert.strictEqual(desktop.statusBarBg, 'rgba(6, 8, 16, 0.28)', 'Desktop statusbar matches pane-title-bar neutral translucent glass tint');
    assert.strictEqual(desktop.statusBarImg, 'none', 'Desktop statusbar has no mismatched gradient strip');
    assert.strictEqual(desktop.composerFadeImg, 'none', 'Desktop composer bottom black stripe neutralized');
    assert.strictEqual(desktop.catModalBg, 'rgba(6, 9, 18, 0.86)', 'Desktop Catalogue modal renders true neutral frosted glass');
    assert.ok(!desktop.catModalImg || !desktop.catModalImg.includes('radial-gradient('), 'Desktop Catalogue modal has ZERO duplicate radial ambient glow');
    assert.ok(desktop.composerBg.startsWith('rgba('), 'Desktop composer is translucent glass');
    assert.notStrictEqual(desktop.focusedBorder, desktop.restingBorder, 'Desktop composer focus-within updates border');
    assert.notStrictEqual(desktop.focusedBorder, 'rgba(138, 180, 248, 0.4)', 'Desktop composer focus-within uses Ambient accent border, not Default Dark');
    assert.strictEqual(desktop.disabledPickerBg, 'rgb(30, 32, 36)', 'Disabling Ambient Glass restores Default Dark #1E2024 on Desktop');

    ws.close();
  } finally {
    proc.kill();
    srv.close();
    try { fs.rmSync(profileDir, { recursive: true, force: true }); } catch (_) {}
  }
})().catch((e) => { console.error(e); process.exit(1); });
`

	scriptPath := filepath.Join(t.TempDir(), "audit.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("failed to write audit script: %v", err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot, "AGY_BROWSER_BIN="+browserBin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Live Chromium Ambient Glass computed-style audit failed: %v\n%s", err, string(out))
	}
}

func TestAndroidTopbarOverlapAndSettingsDrawerSmoothnessInChromium(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
	}
	var browserBin string
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			browserBin = p
			break
		}
	}
	if browserBin == "" {
		if p, err := exec.LookPath("google-chrome"); err == nil {
			browserBin = p
		} else if p, err := exec.LookPath("chromium"); err == nil {
			browserBin = p
		}
	}
	if browserBin == "" {
		t.Skip("no headless Chromium/Edge binary available on host")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		filepath.Join("web", "generated", "boot", "theme-bootstrap.js"),
		filepath.Join("web", "generated", "patches", "gemini_ui.js"),
		filepath.Join("web", "generated", "patches", "web_optimizations.js"),
		filepath.Join("web", "generated", "patches", "ambient_theme.js"),
	} {
		if _, err := os.Stat(filepath.Join(repoRoot, rel)); err != nil {
			t.Skipf("generated bundle not built yet at %s", rel)
		}
	}

	script := `
const assert = require('assert');
const fs = require('fs');
const http = require('http');
const net = require('net');
const os = require('os');
const path = require('path');
const { spawn } = require('child_process');

const ROOT = process.env.AGY_REPO_ROOT;
const BROWSER = process.env.AGY_BROWSER_BIN;
const WEB_DIR = path.join(ROOT, 'web');
const SHOT_DIR = process.env.AGY_SAVE_SCREENSHOT_DIR || '';

function getFreePort() {
  return new Promise((res, rej) => {
    const s = net.createServer();
    s.listen(0, '127.0.0.1', () => {
      const p = s.address().port;
      s.close(() => res(p));
    });
    s.on('error', rej);
  });
}

const ICONS = {
  dockLeft: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="15" y1="4" x2="15" y2="20"/></svg>',
  dockRight: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="9" y1="4" x2="9" y2="20"/></svg>',
  search: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><line x1="20" y1="20" x2="16.65" y2="16.65"/></svg>',
  moreVert: '<svg width="18" height="18" viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="5.5" r="1.6"/><circle cx="12" cy="12" r="1.6"/><circle cx="12" cy="18.5" r="1.6"/></svg>',
  article: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="16" height="16" rx="2.5"/><line x1="8" y1="9" x2="16" y2="9"/><line x1="8" y1="12.5" x2="16" y2="12.5"/><line x1="8" y1="16" x2="13" y2="16"/></svg>',
  menu: '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><line x1="4" y1="7" x2="20" y2="7"/><line x1="4" y1="12" x2="20" y2="12"/><line x1="4" y1="17" x2="20" y2="17"/></svg>',
  close: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><line x1="6" y1="6" x2="18" y2="18"/><line x1="18" y1="6" x2="6" y2="18"/></svg>'
};

function buildPageHtml(view, themeMode) {
  const isAmbient = themeMode === 'ambient';
  const isDark = themeMode !== 'light';
  const htmlCls = isDark ? 'dark' : 'light';
  const bodyCls = isDark ? 'dark theme-dark' : 'theme-light';
  const hostTheme = isDark ? 'dark' : 'light';

  const topbarView = '<div class="agy-shell flex flex-col w-full h-screen relative overflow-hidden">' +
    '<style id="upstream-layout-vars">.agy-layout-vars { --sidebar-width: 0px; --aux-pane-width: 0px; --card-gap-right: 0px; }</style>' +
    '<div class="agy-sheet flex-1 flex flex-col min-w-0 min-h-0 relative w-full h-full">' +
      '<div data-testid="pane-title-bar" class="flex w-full min-w-0 select-none items-center justify-between overflow-hidden relative" style="height:var(--pane-titlebar-height, 40px);min-height:40px">' +
        '<div class="agy-layout-vars flex items-center gap-1 min-w-0 pl-2 text-secondary-foreground">' +
          '<div class="flex items-center">' +
            '<button type="button" data-testid="sidebar-toggle" class="agy-button-icon-lg">' + ICONS.dockRight + '</button>' +
            '<button type="button" data-testid="sidebar-search-button" class="agy-button-icon-lg">' + ICONS.search + '</button>' +
          '</div>' +
          '<nav class="flex min-w-0 flex-1 overflow-hidden"><ol class="flex min-w-0 items-center overflow-hidden">' +
            '<li class="flex items-center shrink-0"><span data-testid="breadcrumb-segment"><span class="truncate">Paragrav</span></span><span aria-hidden="true" class="mx-1 opacity-50">/</span></li>' +
            '<li class="flex items-center min-w-0 overflow-hidden"><span data-testid="breadcrumb-segment" class="min-w-0"><span class="truncate">Paragrav App Usage Duration & Smoothness</span></span></li>' +
          '</ol></nav>' +
        '</div>' +
        '<div class="agy-layout-vars flex items-center justify-end shrink-0" data-testid="pane-titlebar-toolbar" style="padding-right:max(8px, calc(var(--right-cluster-width, 44px) - 4px - var(--aux-pane-width) - var(--card-gap-right, 0px)))">' +
          '<div class="flex items-center gap-1">' +
            '<button type="button" data-testid="more-actions-overflow" class="agy-button-icon-lg shrink-0">' + ICONS.moreVert + '</button>' +
            '<button type="button" data-testid="toggle-overview-panel" class="agy-button-icon-lg shrink-0">' + ICONS.article + '</button>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div id="right-floating-cluster" class="absolute right-0 z-50 flex items-center shrink-0" style="height:40px;top:0;padding-top:0">' +
        '<div id="aux-cluster-inner" class="relative flex items-center gap-1 bg-background pr-2">' +
          '<button type="button" data-testid="toggle-aux-sidebar" class="agy-button-icon-lg">' + ICONS.dockLeft + '</button>' +
        '</div>' +
      '</div>' +
      '<div data-testid="conversation-view" class="flex-1 flex flex-col justify-between p-4 min-h-0">' +
        '<div data-testid="agent-response" class="space-y-3" style="padding-top:12px">' +
          '<div data-testid="agent-message-bubble"><p>Top-right header icons now keep upstream <code>--right-cluster-width</code> clearance with zero overlap and a seamless translucent Ambient Glass header.</p></div>' +
        '</div>' +
        '<div class="surface-composer p-3 rounded-3xl"><div class="surface-composer-card"><input id="comp-in" type="text" placeholder="Ask anything, @ to mention, / for actions" style="width:100%;background:transparent;border:0;outline:0;color:inherit"/></div></div>' +
      '</div>' +
    '</div>' +
  '</div>';

  const settingsView = '<div class="fixed inset-0 flex items-center justify-center">' +
    '<style>' +
      '.settings-modal-container { transition: max-width 200ms ease, max-height 200ms ease, border-radius 200ms ease, border-color 200ms ease, box-shadow 200ms ease; }' +
    '</style>' +
    '<div class="agy-dialog bg-background w-full h-full overflow-hidden flex flex-col relative settings-modal-container rounded-none shadow-none border-transparent max-w-full max-h-full">' +
      '<button type="button" id="settings-close-x" class="absolute z-30 no-focus-ring top-1.5 right-4 p-2">' + ICONS.close + '</button>' +
      '<div class="flex-1 overflow-hidden min-h-0 flex">' +
        '<div id="settings-shell" class="relative w-full h-full flex flex-col overflow-hidden">' +
          '<div id="settings-header" class="h-12 w-full bg-background flex items-center px-16 shrink-0 z-20">' +
            '<div class="flex items-center gap-1.5 select-none"><span class="text-sm font-medium text-muted-foreground">Settings</span><span class="text-sm font-medium">Appearance</span></div>' +
          '</div>' +
          '<button type="button" data-testid="open-settings-menu-btn" aria-label="Open settings menu" class="absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors">' + ICONS.menu + '</button>' +
          '<div id="settings-pane" class="flex-1 min-h-0 w-full relative">' +
            '<div class="relative w-full h-full min-h-0 flex-grow flex flex-col">' +
              '<div data-testid="settings-main-scroller" class="flex w-full h-full overflow-auto min-h-0" style="mask-image:linear-gradient(to bottom, transparent, black 8px, black calc(100% - 8px), transparent)">' +
                '<div class="grow w-full p-4">' +
                  '<div class="flex flex-col max-w-2xl gap-8">' +
                    '<section id="theme">' +
                      '<h3 style="margin:0 0 8px 0">Theme</h3>' +
                      '<div class="agy-card p-4" id="theme-card">' +
                        '<div class="flex justify-between items-center py-2 px-3"><div><div style="font-weight:500">Appearance Mode</div><div style="font-size:12px;opacity:.7">System, Light, Dark, or Ambient Glass</div></div><span style="font-size:13px;opacity:.85">Dark</span></div>' +
                      '</div>' +
                    '</section>' +
                  '</div>' +
                '</div>' +
              '</div>' +
            '</div>' +
          '</div>' +
        '</div>' +
      '</div>' +
    '</div>' +
  '</div>';

  return '<!DOCTYPE html><html lang="en" class="' + htmlCls + '"><head><meta charset="utf-8"/>' +
    '<meta name="viewport" content="width=device-width, initial-scale=1"/>' +
    '<script>' +
    'window.__AG_HOST_THEME__="' + hostTheme + '";window.__AG_SYSTEM_THEME__="' + hostTheme + '";window.__AG_RESOLVED_THEME__="' + hostTheme + '";' +
    'window.__AG_AMBIENT_THEME__={enabled:' + (isAmbient ? 'true' : 'false') + ',color:"#264AD9",glass:"balanced",glow:"rich"};' +
    'window.Android={getTheme:()=>"' + hostTheme + '",getSystemTheme:()=>"' + hostTheme + '",performHapticFeedback:()=>{},onVisualThemeChanged:()=>{}};' +
    '</script>' +
    '<script src="/generated/boot/theme-bootstrap.js"></script>' +
    '<link rel="stylesheet" href="/jetbox.css"/>' +
    '<link rel="stylesheet" href="/compiled_tailwind.css"/>' +
    '<style>html,body,#root{margin:0;padding:0;width:100%;height:100%;overflow:hidden;}</style>' +
    '</head><body data-agy-theme="gemini" class="' + bodyCls + '"><div id="root">' +
    (view === 'settings' ? settingsView : topbarView) +
    '</div>' +
    '<script src="/generated/patches/web_optimizations.js"></script>' +
    '<script src="/generated/patches/gemini_ui.js"></script>' +
    '<script src="/generated/patches/ambient_theme.js"></script>' +
    '<script>' +
    '(function(){' +
      // Simulate upstream WBe ResizeObserver measuring right floating cluster -> --right-cluster-width
      'var rc = document.getElementById("right-floating-cluster");' +
      'var st = document.getElementById("upstream-layout-vars");' +
      'if (rc && st && st.sheet && st.sheet.cssRules[0]) {' +
        'var applyWidth = function(){ var w = Math.ceil(rc.getBoundingClientRect().width); if (w > 0) st.sheet.cssRules[0].style.setProperty("--right-cluster-width", (w + 8) + "px"); };' +
        'window.__measureRightCluster = applyWidth;' +
      '}' +
      'window.__auxToggleClicks = 0;' +
      'var auxBtn = document.querySelector("[data-testid=\\"toggle-aux-sidebar\\"]");' +
      'if (auxBtn) auxBtn.addEventListener("click", function(){ window.__auxToggleClicks++; });' +
      // Wire realistic React vBd mount/unmount behavior on settings-menu-drawer
      'var shell = document.getElementById("settings-shell");' +
      'var openBtn = document.querySelector("[data-testid=\\"open-settings-menu-btn\\"]");' +
      'var pane = document.getElementById("settings-pane");' +
      'function unmountDrawer() {' +
        'var bd = shell && shell.querySelector("[data-testid=\\"settings-menu-backdrop\\"]");' +
        'var dr = shell && shell.querySelector("[data-testid=\\"settings-menu-drawer\\"]");' +
        'if (bd) bd.remove();' +
        'if (dr) dr.remove();' +
      '}' +
      'function mountDrawer() {' +
        'if (!shell || shell.querySelector("[data-testid=\\"settings-menu-drawer\\"]")) return;' +
        'var bd = document.createElement("div");' +
        'bd.setAttribute("data-testid", "settings-menu-backdrop");' +
        'bd.className = "absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in";' +
        'bd.addEventListener("click", unmountDrawer);' +
        'var dr = document.createElement("div");' +
        'dr.setAttribute("data-testid", "settings-menu-drawer");' +
        'dr.className = "surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200";' +
        'dr.innerHTML = ' + JSON.stringify(
          '<div class="flex justify-end items-center px-4 py-2"><button type="button" id="drawer-close-btn" class="p-1 rounded">' + ICONS.close + '</button></div>' +
          '<div class="flex-1 overflow-hidden min-h-0"><div data-testid="settings-sidebar" class="h-full w-full flex flex-col bg-sidebar">' +
            '<div class="flex-1 flex flex-col gap-1 pb-3 overflow-y-auto">' +
              '<div class="sticky top-0"><div class="agy-field relative flex items-center"><input data-testid="settings-search-input" placeholder="Search settings"/></div></div>' +
              '<div class="px-4 pt-1 pb-0.5"><h2 class="uppercase">Application</h2></div>' +
              '<button type="button" data-testid="settings-nav-item-General" class="flex items-center"><span>General</span></button>' +
              '<button type="button" data-testid="settings-nav-item-Appearance" class="flex items-center bg-sidebar-secondary"><span>Appearance</span></button>' +
              '<button type="button" data-testid="settings-nav-item-Models" class="flex items-center"><span>Models &amp; Usage</span></button>' +
              '<button type="button" data-testid="settings-nav-item-Remote" class="flex items-center"><span>Remote</span></button>' +
              '<button type="button" data-testid="settings-nav-item-Catalogue" class="flex items-center"><span>Catalogue</span></button>' +
            '</div>' +
          '</div></div>'
        ) + ';' +
        'shell.insertBefore(bd, pane);' +
        'shell.insertBefore(dr, pane);' +
        'var closeBtn = dr.querySelector("#drawer-close-btn");' +
        'if (closeBtn) closeBtn.addEventListener("click", unmountDrawer);' +
        'dr.querySelectorAll("[data-testid^=\\"settings-nav-item-\\"]").forEach(function(b){ b.addEventListener("click", unmountDrawer); });' +
      '}' +
      'if (openBtn) openBtn.addEventListener("click", mountDrawer);' +
    '})();' +
    '</script>' +
    '</body></html>';
}

(async () => {
  const srv = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    if (u.pathname === '/page') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(buildPageHtml(u.searchParams.get('view') || 'topbar', u.searchParams.get('theme') || 'ambient'));
      return;
    }
    const full = path.resolve(WEB_DIR, u.pathname.replace(/^\/+/, ''));
    if (!full.startsWith(path.resolve(WEB_DIR)) || !fs.existsSync(full) || fs.statSync(full).isDirectory()) {
      res.writeHead(404); res.end(); return;
    }
    const ct = full.endsWith('.css') ? 'text/css' : (full.endsWith('.js') ? 'application/javascript' : 'application/octet-stream');
    res.writeHead(200, { 'Content-Type': ct });
    res.end(fs.readFileSync(full));
  });
  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  const httpPort = srv.address().port;
  const debugPort = await getFreePort();
  const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), 'agy-smooth-cdp-'));

  const proc = spawn(BROWSER, [
    '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
    '--disable-extensions', '--disable-background-networking', '--disable-sync', '--mute-audio',
    '--disable-backgrounding-occluded-windows', '--disable-renderer-backgrounding',
    '--remote-debugging-port=' + debugPort, '--user-data-dir=' + profileDir, 'about:blank'
  ], { stdio: 'ignore' });

  try {
    let pageInfo = null;
    for (let i = 0; i < 200; i++) {
      if (proc.exitCode !== null) break;
      try {
        const list = await fetch('http://127.0.0.1:' + debugPort + '/json/list').then(r => r.json());
        pageInfo = list.find(t => t.type === 'page' && t.webSocketDebuggerUrl);
        if (pageInfo) break;
      } catch (_) {}
      await new Promise(r => setTimeout(r, 150));
    }
    assert.ok(pageInfo, 'connected to headless Chromium CDP target');
    const ws = new WebSocket(pageInfo.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.addEventListener('open', res, { once: true }); ws.addEventListener('error', rej, { once: true }); });
    let id = 0;
    const pending = new Map();
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id && pending.has(m.id)) {
        const p = pending.get(m.id); pending.delete(m.id);
        if (m.error) p.rej(new Error(m.error.message)); else p.res(m.result);
      }
    });
    const send = (method, params = {}) => new Promise((res, rej) => {
      const reqId = ++id; pending.set(reqId, { res, rej });
      ws.send(JSON.stringify({ id: reqId, method, params }));
    });
    await send('Page.enable');
    await send('Runtime.enable');
    await send('Page.bringToFront');
    await send('Emulation.setFocusEmulationEnabled', { enabled: true });
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });

    const evalJs = async (expr) => {
      const r = await send('Runtime.evaluate', { returnByValue: true, awaitPromise: true, expression: expr });
      if (r.exceptionDetails) throw new Error('Runtime.evaluate exception: ' + JSON.stringify(r.exceptionDetails));
      return r.result && r.result.value;
    };
    const gotoPage = async (view, theme) => {
      await send('Page.navigate', { url: 'http://127.0.0.1:' + httpPort + '/page?view=' + view + '&theme=' + theme });
      for (let i = 0; i < 80; i++) {
        try {
          const ok = await evalJs('document.readyState === "complete" && Boolean(window.__agAmbientTheme) && Boolean(window.__agDomScheduler) && Boolean(window.__agGeminiUi)');
          if (ok) { await new Promise(r => setTimeout(r, 80)); return; }
        } catch (_) {}
        await new Promise(r => setTimeout(r, 100));
      }
      throw new Error('Timed out waiting for page ready: ' + view + '/' + theme);
    };
    const saveShot = async (filename) => {
      if (!SHOT_DIR) return;
      const res = await send('Page.captureScreenshot', { format: 'png' });
      fs.writeFileSync(path.join(SHOT_DIR, filename), Buffer.from(res.data, 'base64'));
    };

    // === TEST 1 (Request 2): Top-right header on Android 390x844 in Ambient Theme ===
    await gotoPage('topbar', 'ambient');
    const topbarBeforeMeasure = await evalJs('(() => {' +
      'const rMore = document.querySelector("[data-testid=\\"more-actions-overflow\\"]").getBoundingClientRect();' +
      'const rOver = document.querySelector("[data-testid=\\"toggle-overview-panel\\"]").getBoundingClientRect();' +
      'const rAux = document.querySelector("[data-testid=\\"toggle-aux-sidebar\\"]").getBoundingClientRect();' +
      'const toolbarCs = getComputedStyle(document.querySelector("[data-testid=\\"pane-titlebar-toolbar\\"]"));' +
      'const auxWrapCs = getComputedStyle(document.getElementById("aux-cluster-inner"));' +
      'const barCs = getComputedStyle(document.querySelector("[data-testid=\\"pane-title-bar\\"]"));' +
      'return {' +
        'moreRight: rMore.right, overLeft: rOver.left, overRight: rOver.right,' +
        'auxLeft: rAux.left, auxRight: rAux.right, auxW: rAux.width, auxH: rAux.height,' +
        'toolbarPadRight: parseFloat(toolbarCs.paddingRight),' +
        'auxWrapBg: auxWrapCs.backgroundColor, barBg: barCs.backgroundColor' +
      '};' +
    '})()');
    assert.ok(topbarBeforeMeasure.overRight <= topbarBeforeMeasure.auxLeft,
      'Frame-0 (fallback 44px) MUST NOT overlap toggle-overview-panel and toggle-aux-sidebar: ' + JSON.stringify(topbarBeforeMeasure));
    assert.ok(topbarBeforeMeasure.moreRight <= topbarBeforeMeasure.overLeft + 0.5,
      'more-actions-overflow must not overlap toggle-overview-panel: ' + JSON.stringify(topbarBeforeMeasure));
    assert.strictEqual(topbarBeforeMeasure.auxWrapBg, 'rgba(255, 255, 255, 0.11)', 'joined right pill half gets neutral Ambient Glass pill fill');
    assert.strictEqual(topbarBeforeMeasure.barBg, 'rgba(0, 0, 0, 0)', 'mobile pane-title-bar stays borderless transparent over single root ambient light');
    assert.strictEqual(Math.round(topbarBeforeMeasure.auxW), 36, 'joined portrait toggle-aux-sidebar width is 36px');

    const topbarAfterMeasure = await evalJs('(() => {' +
      'window.__measureRightCluster();' +
      'const rOver = document.querySelector("[data-testid=\\"toggle-overview-panel\\"]").getBoundingClientRect();' +
      'const rAux = document.querySelector("[data-testid=\\"toggle-aux-sidebar\\"]").getBoundingClientRect();' +
      'const auxBtn = document.querySelector("[data-testid=\\"toggle-aux-sidebar\\"]");' +
      'auxBtn.click();' +
      'return { overRight: rOver.right, auxLeft: rAux.left, gapPx: rAux.left - rOver.right, clicks: window.__auxToggleClicks };' +
    '})()');
    assert.ok(topbarAfterMeasure.gapPx >= 2, 'measured --right-cluster-width keeps clean gap between overview & aux icons: ' + JSON.stringify(topbarAfterMeasure));
    assert.strictEqual(topbarAfterMeasure.clicks, 1, 'toggle-aux-sidebar remains clickable');
    await saveShot('verify_android_ambient_topbar.png');

    // Verify Default Light & Dark remain untouched and non-overlapping when Ambient Glass is disabled
    for (const theme of ['light', 'dark']) {
      await gotoPage('topbar', theme);
      const res = await evalJs('(() => {' +
        'window.__measureRightCluster();' +
        'const rOver = document.querySelector("[data-testid=\\"toggle-overview-panel\\"]").getBoundingClientRect();' +
        'const rAux = document.querySelector("[data-testid=\\"toggle-aux-sidebar\\"]").getBoundingClientRect();' +
        'return {' +
          'ambientAttr: document.documentElement.getAttribute("data-agy-ambient"),' +
          'gapPx: rAux.left - rOver.right,' +
          'bodyBg: getComputedStyle(document.body).backgroundColor' +
        '};' +
      '})()');
      assert.strictEqual(res.ambientAttr, null, theme + ' must not activate Ambient Glass');
      assert.ok(res.gapPx >= 2, theme + ' topbar icons must not overlap: ' + JSON.stringify(res));
      if (theme === 'light') assert.strictEqual(res.bodyBg, 'rgb(251, 249, 247)', 'Default Light canvas untouched');
      if (theme === 'dark') assert.strictEqual(res.bodyBg, 'rgb(19, 19, 20)', 'Default Dark canvas untouched');
    }

    // === TEST 2 (Request 3): Android 390x844 Settings Push-Drawer Smoothness & GPU Invariants (Ambient Theme) ===
    await gotoPage('settings', 'ambient');
    // Wait for Ambient settings card mount & initial sync
    await new Promise(r => setTimeout(r, 120));
    await saveShot('verify_android_ambient_settings_closed.png');

    const settingsAudit = await evalJs('(async () => {' +
      'const cs = (el) => getComputedStyle(el);' +
      'const modal = document.querySelector(".settings-modal-container");' +
      'const shell = document.getElementById("settings-shell");' +
      'const pane = document.getElementById("settings-pane");' +
      'const header = document.getElementById("settings-header");' +
      'const scroller = document.querySelector("[data-testid=\\"settings-main-scroller\\"]");' +
      'const openBtn = document.querySelector("[data-testid=\\"open-settings-menu-btn\\"]");' +
      'const card = document.getElementById("theme-card");' +

      // Spy on __agInjectSettingsNavNow and subscribe to settings context
      'let injectNowCalls = 0;' +
      'const origInject = window.__agInjectSettingsNavNow;' +
      'window.__agInjectSettingsNavNow = function(){ injectNowCalls++; return typeof origInject === "function" ? origInject() : 0; };' +
      'let settingsSubCalls = 0;' +
      'window.__agDomScheduler.subscribe("test-settings-spy", () => { settingsSubCalls++; }, { contexts: ["settings"], debounceMs: 10, maxWaitMs: 30, runOnStart: false });' +

      // Check blurredCount === 0
      'let blurredCount = 0;' +
      'for (const el of document.querySelectorAll("*")) {' +
        'const c = cs(el);' +
        'if ((c.backdropFilter && c.backdropFilter !== "none") || (c.webkitBackdropFilter && c.webkitBackdropFilter !== "none")) blurredCount++;' +
      '}' +

      // Capture idle properties
      'const idle = {' +
        'blurredCount,' +
        'modalBg: cs(modal).backgroundColor,' +
        'modalImg: cs(modal).backgroundImage,' +
        'modalShadow: cs(modal).boxShadow,' +
        'modalTrans: cs(modal).transitionProperty,' +
        'shellBg: cs(shell).backgroundColor,' +
        'shellImg: cs(shell).backgroundImage,' +
        'paneBg: cs(pane).backgroundColor,' +
        'paneImg: cs(pane).backgroundImage,' +
        'paneRadialCount: (cs(pane).backgroundImage.match(/radial-gradient\\(/g) || []).length,' +
        'paneContain: cs(pane).contain,' +
        'paneTrans: cs(pane).transitionProperty,' +
        'headerBg: cs(header).backgroundColor,' +
        'headerTrans: cs(header).transitionProperty,' +
        'cardShadow: cs(card).boxShadow' +
      '};' +

      // 1. pointerdown pre-warm BEFORE click
      'openBtn.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true }));' +
      'const afterPointerDown = {' +
        'shellAnimating: shell.classList.contains("agy-gem-settings-drawer-animating"),' +
        'bodyAnimating: document.body.classList.contains("agy-gem-settings-drawer-animating"),' +
        'paneWillChange: cs(pane).willChange,' +
        'paneTransform: cs(pane).transform,' +
        'motionPaused: window.__agDomScheduler.isMotionPaused(),' +
        'scrollerMask: cs(scroller).maskImage || cs(scroller).webkitMaskImage' +
      '};' +

      // 2. click to open drawer
      'const statsBeforeClick = window.__agDomScheduler.getStats();' +
      'openBtn.click();' +
      'await new Promise(r => setTimeout(r, 30));' +
      'const drawer = document.querySelector("[data-testid=\\"settings-menu-drawer\\"]");' +
      'const sidebar = document.querySelector("[data-testid=\\"settings-sidebar\\"]");' +
      'const backdrop = document.querySelector("[data-testid=\\"settings-menu-backdrop\\"]");' +
      'window.__agDomScheduler.notify(["settings"]);' +
      'await new Promise(r => setTimeout(r, 50));' +
      'const statsDuringAnim = window.__agDomScheduler.getStats();' +
      'const duringOpen = {' +
        'drawerMounted: Boolean(drawer),' +
        'shellOpen: shell.classList.contains("agy-gem-settings-drawer-open"),' +
        'drawerVis: drawer ? cs(drawer).visibility : "",' +
        'drawerOp: drawer ? cs(drawer).opacity : "",' +
        'drawerBg: drawer ? cs(drawer).backgroundColor : "",' +
        'drawerImg: drawer ? cs(drawer).backgroundImage : "",' +
        'drawerShadow: drawer ? cs(drawer).boxShadow : "",' +
        'drawerTrans: drawer ? cs(drawer).transitionProperty : "",' +
        'drawerContain: drawer ? cs(drawer).contain : "",' +
        'sidebarBg: sidebar ? cs(sidebar).backgroundColor : "",' +
        'backdropTrans: backdrop ? cs(backdrop).transitionProperty : "",' +
        'paneTrans: cs(pane).transitionProperty,' +
        'btnTrans: cs(openBtn).transitionProperty,' +
        'motionPaused: window.__agDomScheduler.isMotionPaused(),' +
        'injectNowCallsDuringOpen: injectNowCalls,' +
        'settingsSubCallsDuringAnim: settingsSubCalls,' +
        'deferredDelta: statsDuringAnim.deferredDuringMotion - statsBeforeClick.deferredDuringMotion' +
      '};' +

      // 3. Wait for open transition to settle (~360ms)
      'await new Promise(r => setTimeout(r, 360));' +
      'const afterSettle = {' +
        'shellAnimating: shell.classList.contains("agy-gem-settings-drawer-animating"),' +
        'motionPaused: window.__agDomScheduler.isMotionPaused(),' +
        'settingsSubCallsAfterSettle: settingsSubCalls,' +
        'paneTransform: cs(pane).transform' +
      '};' +

      // 4. Test all 6 drawer motion classes pause dom-scheduler
      'const motionClassResults = {};' +
      'for (const cls of ["agy-gem-settings-drawer-animating","agy-gem-settings-drawer-pushing","agy-gem-drawer-animating","agy-gem-drawer-pushing","agy-gem-right-animating","agy-gem-right-pushing"]) {' +
        'document.body.classList.add(cls);' +
        'motionClassResults[cls] = window.__agDomScheduler.isMotionPaused();' +
        'document.body.classList.remove(cls);' +
      '}' +

      'return { idle, afterPointerDown, duringOpen, afterSettle, motionClassResults };' +
    '})()');

    assert.strictEqual(settingsAudit.idle.blurredCount, 0, 'Android fullscreen portrait Settings MUST have blurredCount === 0');
    assert.strictEqual(settingsAudit.idle.modalBg, 'rgba(0, 0, 0, 0)', 'fullscreen portrait settings-modal-container is transparent directly over single root #agy-ambient-glass-bg');
    assert.strictEqual(settingsAudit.idle.modalImg, 'none', 'fullscreen portrait settings-modal-container paints ZERO duplicate radial gradients');
    assert.strictEqual(settingsAudit.idle.modalShadow, 'none', 'fullscreen portrait settings-modal-container drops invisible outer shadow');
    assert.strictEqual(settingsAudit.idle.modalTrans, 'none', 'fullscreen portrait settings-modal-container kills non-GPU transitions');
    assert.strictEqual(settingsAudit.idle.shellBg, 'rgba(0, 0, 0, 0)', 'settings-shell is transparent (no duplicate canvas)');
    assert.strictEqual(settingsAudit.idle.shellImg, 'none', 'settings-shell paints zero duplicate radial gradients');
    assert.strictEqual(settingsAudit.idle.paneBg, 'rgba(0, 0, 0, 0)', 'sliding settings-pane is transparent over single root ambient light (side-by-side non-overlapping push)');
    assert.strictEqual(settingsAudit.idle.paneRadialCount, 0, 'sliding settings-pane paints ZERO duplicate radial gradients: ' + settingsAudit.idle.paneImg);
    assert.ok(settingsAudit.idle.paneContain === 'content' || (settingsAudit.idle.paneContain.includes('layout') && settingsAudit.idle.paneContain.includes('paint')), 'settings-pane isolates layout+paint: ' + settingsAudit.idle.paneContain);
    assert.strictEqual(settingsAudit.idle.paneTrans, 'transform', 'settings-pane ONLY transitions transform');
    assert.strictEqual(settingsAudit.idle.headerBg, 'rgba(0, 0, 0, 0)', 'settings-header transparent directly over single root ambient light');
    assert.strictEqual(settingsAudit.idle.headerTrans, 'transform', 'settings-header ONLY transitions transform');
    assert.ok(settingsAudit.idle.cardShadow.includes('inset') && !settingsAudit.idle.cardShadow.includes('20px'), 'portrait Settings cards avoid heavy blurred drop-shadow spread: ' + settingsAudit.idle.cardShadow);

    assert.strictEqual(settingsAudit.afterPointerDown.shellAnimating, true, 'pointerdown pre-warms animating class on shell');
    assert.strictEqual(settingsAudit.afterPointerDown.bodyAnimating, true, 'pointerdown pre-warms animating class on body');
    assert.strictEqual(settingsAudit.afterPointerDown.paneWillChange, 'transform', 'pointerdown promotes pane will-change: transform');
    assert.notStrictEqual(settingsAudit.afterPointerDown.paneTransform, 'none', 'pointerdown promotes pane to GPU matrix before click');
    assert.strictEqual(settingsAudit.afterPointerDown.motionPaused, true, 'dom-scheduler pauses immediately on animating class');
    assert.strictEqual(settingsAudit.afterPointerDown.scrollerMask, 'none', 'scrolled mask-image stripped during active slide');

    assert.strictEqual(settingsAudit.duringOpen.drawerMounted, true, 'settings-menu-drawer mounted on tap');
    assert.strictEqual(settingsAudit.duringOpen.shellOpen, true, 'shell marked open synchronously');
    assert.strictEqual(settingsAudit.duringOpen.drawerVis, 'visible', 'open drawer visible');
    assert.strictEqual(settingsAudit.duringOpen.drawerOp, '1', 'open drawer opacity 1');
    assert.strictEqual(settingsAudit.duringOpen.drawerBg, 'rgba(0, 0, 0, 0)', 'portrait settings drawer transparent over cached modal canvas');
    assert.strictEqual(settingsAudit.duringOpen.drawerImg, 'none', 'portrait settings drawer rasterizes ZERO radial gradients on mount');
    assert.strictEqual(settingsAudit.duringOpen.drawerShadow, 'none', 'portrait settings drawer has zero box-shadow');
    assert.strictEqual(settingsAudit.duringOpen.drawerTrans, 'none', 'portrait settings drawer has no competing CSS transitions');
    assert.strictEqual(settingsAudit.duringOpen.sidebarBg, 'rgba(0, 0, 0, 0)', 'portrait settings-sidebar transparent over cached modal canvas');
    assert.strictEqual(settingsAudit.duringOpen.backdropTrans, 'none', 'portrait invisible settings backdrop has zero opacity transition');
    assert.strictEqual(settingsAudit.duringOpen.paneTrans, 'transform', 'pane ONLY transitions transform during open');
    assert.strictEqual(settingsAudit.duringOpen.btnTrans, 'transform', 'menu button ONLY transitions transform during open');
    assert.strictEqual(settingsAudit.duringOpen.motionPaused, true, 'dom-scheduler stays paused during open slide');
    assert.strictEqual(settingsAudit.duringOpen.injectNowCallsDuringOpen, 0, 'zero synchronous __agInjectSettingsNavNow calls on drawer open tap');
    assert.strictEqual(settingsAudit.duringOpen.settingsSubCallsDuringAnim, 0, 'settings subscribers deferred during open slide');
    assert.ok(settingsAudit.duringOpen.deferredDelta > 0, 'dom-scheduler recorded deferred notifications during slide');

    assert.strictEqual(settingsAudit.afterSettle.shellAnimating, false, 'animating class cleaned up after settle (zero idle will-change)');
    assert.strictEqual(settingsAudit.afterSettle.motionPaused, false, 'dom-scheduler resumes cleanly after settle');
    assert.ok(settingsAudit.afterSettle.settingsSubCallsAfterSettle >= 1, 'deferred settings subscriber flushed after settle');

    for (const [cls, paused] of Object.entries(settingsAudit.motionClassResults)) {
      assert.strictEqual(paused, true, 'dom-scheduler MUST pause during active class ' + cls);
    }

    await saveShot('verify_android_ambient_settings_open.png');

    // === TEST 3 (Request 3): Default Dark Settings Push-Drawer Smoothness (Ambient Disabled) ===
    await gotoPage('settings', 'dark');
    const darkSettings = await evalJs('(async () => {' +
      'const cs = (el) => getComputedStyle(el);' +
      'const pane = document.getElementById("settings-pane");' +
      'const modal = document.querySelector(".settings-modal-container");' +
      'const openBtn = document.querySelector("[data-testid=\\"open-settings-menu-btn\\"]");' +
      'openBtn.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));' +
      'const preWarm = { willChange: cs(pane).willChange, transform: cs(pane).transform, paused: window.__agDomScheduler.isMotionPaused() };' +
      'openBtn.click();' +
      'await new Promise(r => setTimeout(r, 360));' +
      'const drawer = document.querySelector("[data-testid=\\"settings-menu-drawer\\"]");' +
      'return {' +
        'ambientAttr: document.documentElement.getAttribute("data-agy-ambient"),' +
        'modalTrans: cs(modal).transitionProperty,' +
        'paneBg: cs(pane).backgroundColor,' +
        'paneTrans: cs(pane).transitionProperty,' +
        'drawerBg: drawer ? cs(drawer).backgroundColor : "",' +
        'preWarm' +
      '};' +
    '})()');
    assert.strictEqual(darkSettings.ambientAttr, null, 'Default Dark has Ambient disabled');
    assert.strictEqual(darkSettings.modalTrans, 'none', 'Default Dark portrait modal drops non-GPU transitions');
    assert.strictEqual(darkSettings.paneBg, 'rgb(19, 19, 20)', 'Default Dark settings pane keeps stock #131314');
    assert.strictEqual(darkSettings.paneTrans, 'transform', 'Default Dark settings pane ONLY transitions transform');
    assert.strictEqual(darkSettings.drawerBg, 'rgb(19, 19, 20)', 'Default Dark settings drawer keeps stock #131314');
    assert.strictEqual(darkSettings.preWarm.willChange, 'transform', 'Default Dark pre-warms GPU layer on pointerdown');
    assert.strictEqual(darkSettings.preWarm.paused, true, 'Default Dark pauses dom-scheduler during Settings drawer motion');

    ws.close();
  } finally {
    proc.kill();
    srv.close();
    try { fs.rmSync(profileDir, { recursive: true, force: true }); } catch (_) {}
  }
})().catch((e) => { console.error(e); process.exit(1); });
`

	scriptPath := filepath.Join(t.TempDir(), "audit.cjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("failed to write audit script: %v", err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	cmd.Env = append(os.Environ(), "AGY_REPO_ROOT="+repoRoot, "AGY_BROWSER_BIN="+browserBin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Live Chromium Android topbar & Settings drawer smoothness audit failed: %v\n%s", err, string(out))
	}
}

func TestTerminalActiveSpinnerGatedWhenOpened(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify terminal_mobile/styles.js carries the zero-:has() defense-in-depth fallback.
	termStylesRaw, err := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "terminal_mobile", "styles.js"))
	if err != nil {
		t.Fatalf("read terminal_mobile/styles.js: %v", err)
	}
	termStyles := string(termStylesRaw)
	wantRule := `[data-testid="terminal-active"].agy-term-host > div.pointer-events-none.absolute.inset-0`
	if !strings.Contains(termStyles, wantRule) {
		t.Fatalf("terminal_mobile/styles.js missing spinner fallback selector %q", wantRule)
	}
	if strings.Contains(termStyles, ":has(") {
		t.Fatalf("terminal_mobile/styles.js must not use :has() selectors")
	}

	// 2. Patch real web/main.js and verify the patched `$se` render tree in Node.
	mainJS := filepath.Join(repoRoot, "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	patched, mod := PatchAmbientGlassTheme(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	if !mod {
		t.Fatalf("PatchAmbientGlassTheme did not modify real web/main.js")
	}
	if failed := VerifyAmbientGlassTheme(patched); len(failed) != 0 {
		t.Fatalf("VerifyAmbientGlassTheme failed: %v", failed)
	}

	anchor := `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onFocus:c,onMouseUp:N},`
	idx := strings.Index(patched, anchor)
	endAnchor := `H.createElement("div",{className:"w-full h-full relative",ref:t}),`
	if idx == -1 {
		anchor = `{"data-testid":"terminal-active",className:"w-full h-full relative px-3 py-2",onContextMenu:p,onFocus:q},`
		idx = strings.Index(patched, anchor)
		endAnchor = `I.createElement("div",{className:"w-full h-full relative",ref:u}),`
	}
	if idx == -1 {
		t.Fatalf("patched terminal-active anchor not found in patched web/main.js")
	}
	endRel := -1
	if loc := regexp.MustCompile(`[A-Za-z0-9_$]+\.createElement\("div",\{className:"w-full h-full relative",ref:[A-Za-z0-9_$]+\}\),`).FindStringIndex(patched[idx:]); loc != nil {
		endRel = loc[0]
		endAnchor = patched[idx+loc[0] : idx+loc[1]]
	}
	if endRel == -1 {
		t.Fatalf("terminal container div not found after terminal-active anchor")
	}
	// Extract the exact createElement argument list for the first two children.
	argsExpr := patched[idx : idx+endRel+len(endAnchor)-1]

	// Extract minified identifiers dynamically so the Node harness works across upstream versions.
	mCtx := regexp.MustCompile(`onContextMenu:([A-Za-z0-9_$]+),onFocus:([A-Za-z0-9_$]+)`).FindStringSubmatch(argsExpr)
	mCond := regexp.MustCompile(`!\(([A-Za-z0-9_$]+)&&([A-Za-z0-9_$]+)\)&&([A-Za-z0-9_$]+)\.createElement`).FindStringSubmatch(argsExpr)
	mSpin := regexp.MustCompile(`\.createElement\(([A-Za-z0-9_$]+),\{size:40\}\)`).FindStringSubmatch(argsExpr)
	mRef := regexp.MustCompile(`ref:([A-Za-z0-9_$]+)\}`).FindStringSubmatch(argsExpr)
	if mCtx == nil || mCond == nil || mSpin == nil || mRef == nil {
		t.Fatalf("failed to parse minified identifiers from terminal-active argsExpr: %s", argsExpr)
	}
	ctxVar, focVar := mCtx[1], mCtx[2]
	readyVar, xtermVar, reactVar := mCond[1], mCond[2], mCond[3]
	spinVar, refVar := mSpin[1], mRef[1]

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found: %v", err)
	}

	script := `
const assert = require('assert');
const ` + spinVar + ` = function Spinner(props) { return props; };
const ` + reactVar + ` = {
  createElement(type, props, ...children) {
    return { type, props, children };
  }
};
function renderTerminalActive(` + readyVar + `, ` + xtermVar + `) {
  const ` + ctxVar + ` = () => {};
  const ` + focVar + ` = () => {};
  const ` + refVar + ` = { current: null };
  return ` + reactVar + `.createElement("div", ` + argsExpr + `);
}

// 1. Before xterm loads (ready=false, xterm=null): spinner renders at child slot 0, container at slot 1.
const loadingTree = renderTerminalActive(false, null);
assert.strictEqual(loadingTree.props['data-testid'], 'terminal-active');
assert.strictEqual(loadingTree.children.length, 2);
assert.ok(loadingTree.children[0] && loadingTree.children[0].children[0].type === ` + spinVar + `, 'spinner renders while xterm is loading');
assert.strictEqual(loadingTree.children[0].children[0].props.size, 40);
assert.ok(loadingTree.children[1] && loadingTree.children[1].props.ref, 'terminal container ref stays at child slot 1');

// 2. Xterm instantiated but not yet opened (ready=false, xterm={}): spinner still renders briefly.
const openingTree = renderTerminalActive(false, { open() {} });
assert.ok(openingTree.children[0] && openingTree.children[0].children[0].type === ` + spinVar + `, 'spinner renders until xterm.open() completes');

// 3. Xterm disposed / null even if ready=true (ready=true, xterm=null): spinner stays safe.
const reinitTree = renderTerminalActive(true, null);
assert.ok(reinitTree.children[0] && reinitTree.children[0].children[0].type === ` + spinVar + `, 'spinner renders if xterm is null');

// 4. Xterm opened and active (ready=true, xterm={}): spinner is UNMOUNTED (false at slot 0),
//    while <div ref> remains stably at child slot 1 without remounting.
const activeTree = renderTerminalActive(true, { open() {} });
assert.strictEqual(activeTree.children.length, 2, 'positional child slots stay stable so <div ref> never remounts');
assert.strictEqual(activeTree.children[0], false, 'spinner is unmounted once xterm opens');
assert.ok(activeTree.children[1] && activeTree.children[1].props.ref, 'terminal container stays mounted at slot 1');
`
	cmd := exec.Command(nodeBin, "-e", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node terminal-active spinner gate check failed: %v\n%s", err, string(out))
	}
}
