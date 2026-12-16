package webpatch

import (
	"strings"
	"testing"
)

func TestBackrefRegexpAndTrailingLookahead(t *testing.T) {
	// 1. Simple backreferences: \1 and \2 must match identical identifiers.
	re := MustCompileBackref(`([A-Za-z0-9_$]+)\|\|\(\1=([A-Za-z0-9_$]+)\(\2\)\)`, false)
	input := `x||(y=fn(z))  c||(c=mk(mk))`
	m := re.FindStringSubmatch(input)
	if m == nil {
		t.Fatalf("expected backref match")
	}
	if m[0] != `c||(c=mk(mk))` || m[1] != "c" || m[2] != "mk" {
		t.Fatalf("unexpected match: %#v", m)
	}

	// 2. Lazy .*? before a backref where an earlier decoy fails the backref check.
	reLazy := MustCompileBackref(`var ([A-Za-z0-9_$]+)=!1;(.*?if\(!\1\)break\})`, true)
	lazyInput := `var k=!1;if(!x)break}mid;if(!k)break}after`
	ml := reLazy.FindStringSubmatch(lazyInput)
	if ml == nil {
		t.Fatalf("expected lazy backref match via anchored refinement")
	}
	if ml[1] != "k" || ml[2] != `if(!x)break}mid;if(!k)break}` {
		t.Fatalf("unexpected lazy backref groups: %#v", ml)
	}

	// 3. Trailing positive lookahead (?=...) must constrain end without consuming it.
	reLA := MustCompileBackref(`([A-Za-z0-9_$]+=[A-Za-z0-9_$]+!==3;)(?=return\s+D\.createElement\()`, false)
	laInput := `a=b!==3;console.log(1);c=d!==3;return D.createElement("div")`
	idx := reLA.FindStringSubmatchIndex(laInput)
	if idx == nil {
		t.Fatalf("expected lookahead match")
	}
	if laInput[idx[0]:idx[1]] != `c=d!==3;` || laInput[idx[2]:idx[3]] != `c=d!==3;` {
		t.Fatalf("unexpected lookahead span: %q", laInput[idx[0]:idx[1]])
	}
	if !strings.HasPrefix(laInput[idx[1]:], `return D.createElement(`) {
		t.Fatalf("lookahead unexpectedly consumed trailing text: %q", laInput[idx[1]:])
	}
}

func TestByokValueRangeAndPatchSnippets(t *testing.T) {
	if ByokValueMin != 2500 || ByokValueMax != 2649 {
		t.Fatalf("unexpected BYOK range: %d..%d", ByokValueMin, ByokValueMax)
	}
	wantPred := `(typeof o.value==="number"&&o.value>=2500&&o.value<=2649)`
	if got := byokValueRangeJS("o"); got != wantPred {
		t.Fatalf("byokValueRangeJS(o) = %q, want %q", got, wantPred)
	}

	// Test PatchAppearance (v2.41.1 path)
	appSrc := `N=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),X=1;` +
		"a(jj.THEME_MODE)&&H.createElement(\"div\",{ref:b},H.createElement(EBc,\n{label:S,value:g,options:f,resolveOptionToDescription:TPe,resolveOptionToIconName:UPe,onSelect:m}))"
	patched, mod := PatchAppearance(appSrc)
	if !mod || !strings.Contains(patched, `"Desktop Mode"`) || !strings.Contains(patched, `ag_desktop_mode`) {
		t.Fatalf("PatchAppearance v2.41.1 did not inject Desktop Mode")
	}
	// Idempotent re-run
	if _, mod2 := PatchAppearance(patched); mod2 {
		t.Fatalf("PatchAppearance must be idempotent")
	}

	// Test PatchOnboardingLayout (all 4 card variants + sandbox defaults)
	onbSrc := `className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-[480px] max-w-full max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-stretch gap-4 mb-4"` +
		`;[E.ENABLE_TERMINAL_SANDBOX]:!0,[E.CASCADE_AUTO_EXECUTION_POLICY]:X.CascadeCommandsAutoExecution.PROCEED_IN_SANDBOX` +
		`;default:return{sandboxMode:!0,autoExecutionPolicy:X.CascadeCommandsAutoExecution.AUTO}`
	onbPatched, onbMod := PatchOnboardingLayout(onbSrc)
	if !onbMod || strings.Contains(onbPatched, "w-[480px] max-w-full") || strings.Contains(onbPatched, "sandboxMode:!0") || !strings.Contains(onbPatched, "CascadeCommandsAutoExecution.EAGER") {
		t.Fatalf("PatchOnboardingLayout failed: %s", onbPatched)
	}

	// Test PatchMcpPluginsFallback (15-group backreference regex)
	mcpSrc := `getAvailableCascadePlugins:async a=>b(c=>c.getAvailableCascadePlugins(d(e,a))),` +
		`getBuildWithGooglePlugins:async()=>b(f=>f.getBuildWithGooglePlugins(d(g,{}))),` +
		`downloadBuildWithGooglePlugin:async h=>b(async i=>{var j=d(k);j.pluginId=h.uid;return i.downloadBuildWithGooglePlugin(j)}),` +
		`deletePlugin:async l=>b(async m=>{var n=d(o);n.pluginId=l.pluginId;return m.deletePlugin(n)})`
	mcpPatched, mcpMod := PatchMcpPluginsFallback(mcpSrc)
	if !mcpMod || !strings.Contains(mcpPatched, "__agMcpPluginsFallback") || !strings.Contains(mcpPatched, "installPluginLocally(h.uid)") {
		t.Fatalf("PatchMcpPluginsFallback failed: %s", mcpPatched)
	}

	// Test PatchI18nCatalogPath
	i18nSrc := "let q=n.pathname.slice(0,-8);if(!q.startsWith(\"//\")){var f={basePrefix:p?q:`${n.origin}${q}`,versionParam:n.searchParams.get(\"v\")};break a}"
	i18nPatched, i18nMod := PatchI18nCatalogPath(i18nSrc)
	if !i18nMod || !strings.Contains(i18nPatched, `__agI18nCatalogPathPatch`) || !strings.Contains(i18nPatched, `q.endsWith("/generated")`) {
		t.Fatalf("PatchI18nCatalogPath failed: %s", i18nPatched)
	}

	// Test PatchTerminalNotFound
	termSrc := `if(zF(h)===9){a.onDataEmitter.fire("\r\n\u001b[33mThis chat's environment is paused. Open a new terminal to resume it.\u001b[0m\r\n");a.vmStopped=!0;a.onVmStoppedEmitter.fire();a.dispose();break}`
	termPatched, termMod := PatchTerminalNotFound(termSrc)
	if !termMod || !strings.Contains(termPatched, `__agTerminalNotFoundPatch`) || !strings.Contains(termPatched, `if(zF(h)===5&&f>=1)`) {
		t.Fatalf("PatchTerminalNotFound failed: %s", termPatched)
	}

	// Test VerifyPatchedContent negative guards
	failed := VerifyPatchedContent(`__agDragFoldersPatch`)
	hasDragGuard := false
	hasMoveGuard := false
	for _, f := range failed {
		if f == "guard:no_drag_folders" {
			hasDragGuard = true
		}
		if f == "guard:move_conversation_disabled" {
			hasMoveGuard = true
		}
	}
	if !hasDragGuard || !hasMoveGuard {
		t.Fatalf("expected both negative guards to trigger on invalid content, got: %v", failed)
	}

	// Test PatchParagravBranding preserves upstream .mp3 & quota strings while rebranding UI display literals
	brandSrc := `function PGe(){return LGe().split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}` +
		`;var DU=ZB("app.name","Antigravity");ZB("app.description","Google Antigravity - Experience liftoff");` +
		`var s={cascadeDone:"/antigravityCascadeDone.mp3",actionRequired:"/antigravityActionRequired.mp3",q:b==="Antigravity Starter Quota"};`
	branded, brandMod := PatchParagravBranding(brandSrc)
	if !brandMod || !strings.Contains(branded, "__agParagravBrandPatch") || !strings.Contains(branded, `ZB("app.name","Paragrav")`) {
		t.Fatalf("PatchParagravBranding failed: %s", branded)
	}
	if !strings.Contains(branded, "/antigravityCascadeDone.mp3") || !strings.Contains(branded, "/antigravityActionRequired.mp3") || !strings.Contains(branded, `"Antigravity Starter Quota"`) {
		t.Fatalf("PatchParagravBranding mutated protected upstream asset/tier tokens: %s", branded)
	}
	if _, brandMod2 := PatchParagravBranding(branded); brandMod2 {
		t.Fatalf("PatchParagravBranding must be idempotent")
	}
}
