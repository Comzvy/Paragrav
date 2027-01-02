package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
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

	// 4. Multibyte UTF-8 retry advancement and named capturing group (?P<name>...) support.
	reUTF8 := MustCompileBackref(`(?P<id>[^\s=]+)=\1`, false)
	mUTF8 := reUTF8.FindStringSubmatch("日本語=別の テスト=テスト")
	if mUTF8 == nil || mUTF8[0] != "テスト=テスト" || mUTF8[1] != "テスト" {
		t.Fatalf("unexpected UTF-8/named-group match: %#v", mUTF8)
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

	// Test PatchAppearance (v2.42.0 path)
	appSrc := `P=g!==3;var Q=g!==2,R=chrome.i18n.getMessage("8886642965462916654"),X=1;` +
		`a(mj.THEME_MODE)&&H.createElement("div",{ref:b},H.createElement(fqd,{label:S,value:g,options:f,resolveOptionToDescription:f6e,resolveOptionToIconName:g6e,onSelect:m}))`
	patched, mod := PatchAppearance(appSrc)
	if !mod || !strings.Contains(patched, `"Desktop Mode"`) || !strings.Contains(patched, `ag_desktop_mode`) || !strings.Contains(patched, `s===null?!0:s==='true'`) || !strings.Contains(patched, `H.createElement(wqd,`) {
		t.Fatalf("PatchAppearance v2.42.0 did not inject Desktop Mode with default enabled")
	}
	// Idempotent re-run
	if _, mod2 := PatchAppearance(patched); mod2 {
		t.Fatalf("PatchAppearance must be idempotent")
	}

	// Test PatchTouchHapticsSetting (v2.42.0 unified Settings -> General Vyd)
	hapticsSrc := `var z=(0,H.useRef)(null),B=(0,H.useRef)(null),D=(0,H.useCallback)(()=>{},[]),E=chrome.i18n.getMessage("5746665563028888563");` +
		",g&&H.createElement(g,null),k&&H.createElement(k,null),m&&\nH.createElement(uqd,"
	hPatched, hMod := PatchTouchHapticsSetting(hapticsSrc)
	if !hMod || !strings.Contains(hPatched, "__agTouchHapticsSettingPatch") || !strings.Contains(hPatched, `"Touch Vibration"`) || !strings.Contains(hPatched, `H.createElement(wqd,`) || strings.Count(hPatched, `,_agHapticsSection,`) != 1 {
		t.Fatalf("PatchTouchHapticsSetting failed: %s", hPatched)
	}
	if _, hMod2 := PatchTouchHapticsSetting(hPatched); hMod2 {
		t.Fatalf("PatchTouchHapticsSetting must be idempotent")
	}

	// Test PatchKeepScreenOnSetting (chained after PatchTouchHapticsSetting + standalone + idempotency)
	kPatched, kMod := PatchKeepScreenOnSetting(hPatched)
	if !kMod || !strings.Contains(kPatched, "__agKeepScreenOnSettingPatch") || !strings.Contains(kPatched, `"Keep Screen On"`) ||
		strings.Count(kPatched, `,_agHapticsSection,`) != 1 || strings.Count(kPatched, `,_agScreenSection,`) != 1 {
		t.Fatalf("PatchKeepScreenOnSetting (chained) failed: %s", kPatched)
	}
	if _, kMod2 := PatchKeepScreenOnSetting(kPatched); kMod2 {
		t.Fatalf("PatchKeepScreenOnSetting must be idempotent")
	}
	kStandalone, kModStandalone := PatchKeepScreenOnSetting(hapticsSrc)
	if !kModStandalone || !strings.Contains(kStandalone, "__agKeepScreenOnSettingPatch") || strings.Count(kStandalone, `,_agScreenSection,`) != 1 {
		t.Fatalf("PatchKeepScreenOnSetting (standalone) failed: %s", kStandalone)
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
	fullI18nSrc := "else{var h6e=document.currentScript;g6e=typeof HTMLScriptElement!==\"undefined\"&&h6e instanceof HTMLScriptElement?h6e.getAttribute(\"src\"):null}var i6e=g6e;" +
		"\nfunction j6e(a,b,c){let q=n.pathname.slice(0,-8);if(!q.startsWith(\"//\")){var f={basePrefix:p?q:`${n.origin}${q}`,versionParam:n.searchParams.get(\"v\")};break a}}"
	fullI18nPatched, fullI18nMod := PatchI18nCatalogPath(fullI18nSrc)
	if !fullI18nMod || !strings.Contains(fullI18nPatched, `__agI18nCatalogPathPatch`) ||
		!strings.Contains(fullI18nPatched, `(/*__agI18nAbsScriptSrcPatch*/h6e.src||h6e.getAttribute("src"))`) {
		t.Fatalf("PatchI18nCatalogPath full snippet failed: %s", fullI18nPatched)
	}
	if _, mod2 := PatchI18nCatalogPath(fullI18nPatched); mod2 {
		t.Fatalf("PatchI18nCatalogPath must be idempotent on full snippet")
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

	// Test PatchDefaultPreferences sets System theme (3) and 12px font size defaults (v2.42.0)
	prefSrc := `function x6e(a){a=a.rootProvider.getState().userConfig?.userSettings?.themeMode;return a!=null&&a!==0?a:1}` +
		`;g1c=1,s0c=14;` +
		`function n0c(a,b,c=3,d=!1,f=g1c,g=s0c){g1c=f;s0c=noa.includes(g)?g:14;}` +
		`g=Nl(mj.CONTRAST)??1,h=Nl(mj.FONT_SIZE)??14,k=Nl(mj.SCREEN_READER_MODE)??!1;` +
		`p=(0,H.useSyncExternalStore)(F0c,A0c,A0c),q=Nl(mj.FONT_SIZE)??14,` +
		`FONT_SIZE:{custom:{get:({stateStore:a,storageService:b})=>{a=kgf(G9(a,"fontSize"));if(a!==void 0)return a;b=b?.get("jetski.fontSize");return(b!==void 0?kgf(Number(b)):void 0)??14}`
	prefPatched, prefMod := PatchDefaultPreferences(prefSrc)
	if !prefMod || !strings.Contains(prefPatched, "__agDefaultPrefsPatch") ||
		!strings.Contains(prefPatched, `return a!=null&&a!==0?a:3}`) ||
		!strings.Contains(prefPatched, `g1c=1,s0c=12;`) ||
		!strings.Contains(prefPatched, `s0c=noa.includes(g)?g:12;`) ||
		!strings.Contains(prefPatched, `h=Nl(mj.FONT_SIZE)??12,`) ||
		!strings.Contains(prefPatched, `q=Nl(mj.FONT_SIZE)??12,`) ||
		!strings.Contains(prefPatched, `)??12}`) {
		t.Fatalf("PatchDefaultPreferences failed: %s", prefPatched)
	}
	if _, prefMod2 := PatchDefaultPreferences(prefPatched); prefMod2 {
		t.Fatalf("PatchDefaultPreferences must be idempotent")
	}

	// Test PatchParagravBranding preserves upstream .mp3, quota & MCP clientInfo strings while rebranding UI display literals, SVG brand marks, and logo sizing
	brandSrc := `function JXe(){return FXe().split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}` +
		`;var rqd=KC("app.name","Antigravity");KC("app.description","Google Antigravity - Experience liftoff");I.appName="Antigravity";` +
		`var RUd={name:"Antigravity",version:"1.0.0"};` +
		`var s={cascadeDone:"/antigravityCascadeDone.mp3",actionRequired:"/antigravityActionRequired.mp3",q:b==="Antigravity Starter Quota"};` +
		`var X8a=({className:a=""})=>{var b=iz();return H.createElement("div",{className:` + "`w-full h-full relative ${a}`" + `},H.createElement("svg",{width:"100%",height:"100%",viewBox:"0 0 96 96",fill:"none",xmlns:"http://www.w3.org/2000/svg"},H.createElement("g",{clipPath:` + "`url(#${b}clip0_6153_71)`" + `},H.createElement("path",{d:"M0 0"}),H.createElement("clipPath",{id:` + "`${b}clip0_6153_71`" + `},H.createElement("rect",{width:"96",height:"96",fill:"white"})))))};` +
		`var jz=({size:a,...b})=>H.createElement("svg",{viewBox:"0 0 180 180",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:a,height:a,...b},H.createElement("path",{d:"M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z",fill:"currentColor"}));` +
		`var d9a=({className:a=""})=>H.createElement("svg",{viewBox:"14 15 178 178",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:a},H.createElement("path",{d:"M175.277 181.636C185.19 189.071 200.06 184.115 186.429 170.484C145.536 130.83 154.211 21.7824 103.404 21.7824C52.598 21.7824 61.2723 130.83 20.3794 170.484C5.50927 185.354 21.6186 189.071 31.532 181.636C69.9465 155.614 67.4682 109.764 103.404 109.764C139.341 109.764 136.862 155.614 175.277 181.636Z",fill:"currentColor"}));` +
		`H.createElement("div",{ref:m,className:"w-12 h-12 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",className:"relative w-full h-full"}));` +
		`H.createElement(X8a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"});` +
		`H.createElement("span",{"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:18}):null);` +
		`H.createElement("button",{"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:24}));`
	branded, brandMod := PatchParagravBranding(brandSrc)
	if !brandMod || !strings.Contains(branded, "__agParagravBrandPatch") || !strings.Contains(branded, `KC("app.name","Paragrav")`) || !strings.Contains(branded, `I.appName="Paragrav"`) {
		t.Fatalf("PatchParagravBranding failed: %s", branded)
	}
	if strings.Contains(branded, "M144.248 149.062") || strings.Contains(branded, "M175.277 181.636") || strings.Contains(branded, "clip0_6153_71") {
		t.Fatalf("PatchParagravBranding left upstream Antigravity SVG paths: %s", branded)
	}
	if strings.Count(branded, paragravLogoPath) != 3 ||
		strings.Count(branded, paragravLogoMidBotPath) != 3 ||
		strings.Count(branded, paragravLogoBotPath) != 3 ||
		strings.Count(branded, `viewBox:"`+paragravLogoViewBox+`"`) != 3 ||
		!strings.Contains(branded, "pg_grad_t") {
		t.Fatalf("PatchParagravBranding did not replace all 3 SVG marks with tightened Paragrav wing emblem: %s", branded)
	}
	if !strings.Contains(branded, `className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`) ||
		!strings.Contains(branded, `H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) ||
		!strings.Contains(branded, `"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`) ||
		!strings.Contains(branded, `"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:26})`) {
		t.Fatalf("PatchParagravBranding did not apply UI logo size bumps: %s", branded)
	}
	if strings.Contains(branded, "M11.09 5.68") {
		t.Fatalf("PatchParagravBranding left legacy Pilcrow SVG path: %s", branded)
	}
	if !strings.Contains(branded, "/antigravityCascadeDone.mp3") || !strings.Contains(branded, "/antigravityActionRequired.mp3") || !strings.Contains(branded, `"Antigravity Starter Quota"`) || !strings.Contains(branded, `var RUd={name:"Antigravity",version:"1.0.0"};`) {
		t.Fatalf("PatchParagravBranding mutated protected upstream asset/tier/MCP tokens: %s", branded)
	}
	if _, brandMod2 := PatchParagravBranding(branded); brandMod2 {
		t.Fatalf("PatchParagravBranding must be idempotent")
	}

	// Test PatchHybridModels & PatchContextQuotaIndicator use "Local" display labels (never "Local HF")
	// while keeping internal testids / bridge contracts / enterprise GCP ToS guard intact.
	hybridSrc := `var Xbe=({upgrade:a}={})=>{var {groups:b,refreshModels:c,customModels:d,onAddCustomModel:f,onEditCustomModel:g,showCustomModelHeader:h,bestOfNConfig:k,isModelListLoading:l,emptyMessage:m}=p2(),` +
		`n=k?.isBestOfNEnabled??!1,p=a!==void 0&&!n,{available:q,locked:r}=H.useMemo(()=>p?Ube(b):{available:b,locked:[]},[p,b]);` +
		"if(l)return H.createElement(vbe,{refreshModels:c});var t=b.some(y=>y.options.length>0),u=chrome.i18n.getMessage(\"8895648895441360863\"),v=chrome.i18n.getMessage(\"8494656798977736743\"),x=chrome.i18n.getMessage(\"5939862093425408963\");\n" +
		`a=H.createElement(H.Fragment,null,H.createElement("div",{"data-testid":"model-selector-header",className:"flex items-center justify-between gap-2 text-sm px-2 pb-1 text-muted-foreground font-medium"},H.createElement("span",null,n?u:v),t&&H.createElement(Obe,{deferMenuFocus:!0})),` +
		`t?q.map(y=>y.options.length>0&&H.createElement(Tbe,{key:y.groupName,group:y})):` +
		"H.createElement(\"div\",{\"data-testid\":\"model-selector-empty\",className:\"flex flex-col items-center gap-3 px-2 py-4\"},H.createElement(\"span\",{className:\"text-sm opacity-50 text-center\"},\nm??x),H.createElement(ube,{refreshModels:c})),"
	hybPatched, hybMod := PatchHybridModels(hybridSrc)
	if !hybMod || !strings.Contains(hybPatched, `"data-testid":"local-hf-section-header"`) ||
		!strings.Contains(hybPatched, `group:{groupName:"Local",options:_localHfOpts}`) ||
		!strings.Contains(hybPatched, `className:"inline-flex items-center gap-1.5 min-w-0"},"Local",`) ||
		!strings.Contains(hybPatched, `tagDescription:"Local models run offline on Android and are unavailable on Cloud Remote."`) ||
		!strings.Contains(hybPatched, `"byok-remote-configure-row"`) ||
		!strings.Contains(hybPatched, `"+ Configure Desktop API Keys..."`) ||
		!strings.Contains(hybPatched, `"byok-remote-manage-btn"`) ||
		strings.Contains(hybPatched, `"byok-remote-enable-row"`) ||
		strings.Contains(hybPatched, "+ Use Android API Keys on Desktop...") ||
		strings.Contains(hybPatched, "openByokSettings") ||
		strings.Contains(hybPatched, "Local HF") {
		t.Fatalf("PatchHybridModels did not emit clean Local/Remote Desktop BYOK controls: %s", hybPatched)
	}

	ctxSrc := `function K8d(a){a=VI(a);return Gl(a,{selector:F8d,equalityFn:G8d})};` +
		`contextUsageIndicator:xcb&&d?H.createElement(P8d,{conversationId:d}):void 0,` +
		`function P8d({conversationId:a}){var b=K8d(a),c=sI();a=y_(a);c=c?a:void 0;a=qk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,H.useState)(!1),g=J8d(),h=(0,H.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return H.createElement(DQ,{open:d,onOpenChange:h,placement:"top-end"},` +
		"H.createElement(JQ,{asChild:!0},H.createElement(TH,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:yj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`H.createElement(Q8d,{fraction:b.usedFraction}))),H.createElement(KQ,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"H.createElement(R8d,{summary:b,percent:k}),a&&H.createElement(S8d,{quotaScope:c})))}\n" +
		`function S8d({quotaScope:a}){return N8d(a)?null:H.createElement("div",{className:"border-t border-border px-1 py-2"},H.createElement(o2.Provider,{value:a},H.createElement(Nud,null)))}` +
		`function DQ({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=H.useState(b),q=a!==void 0,r=q?a:n,t=VL()&&!m,` +
		`b?.store("contextUsageIndicatorEnabled",String(c)),f(await d(H9(a,{contextUsageIndicatorEnabled:c})))`
	ctxPatched, ctxMod := PatchContextQuotaIndicator(ctxSrc)
	if !ctxMod || !strings.Contains(ctxPatched, `_isLocalHf?"Local":"Custom API Key"`) ||
		!strings.Contains(ctxPatched, `_isLocalHf?"Local":"BYOK"`) ||
		!strings.Contains(ctxPatched, `"data-testid":"context-usage-popover"`) ||
		!strings.Contains(ctxPatched, `function S8d({quotaScope:a,isMobSheet:_ms}){return N8d(a)?null:`) ||
		strings.Contains(ctxPatched, "Local HF") {
		t.Fatalf("PatchContextQuotaIndicator did not emit clean Local display labels and enterprise GCP ToS guard: %s", ctxPatched)
	}
}

func TestLocalLabelsAgainstRealMainJS(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")

	patched, mod1 := PatchHybridModels(content)
	if !mod1 {
		t.Fatalf("PatchHybridModels did not modify real web/main.js")
	}
	patched, mod2 := PatchContextQuotaIndicator(patched)
	if !mod2 {
		t.Fatalf("PatchContextQuotaIndicator did not modify real web/main.js")
	}
	if strings.Contains(patched, "Local HF") {
		t.Fatalf("real web/main.js still contains 'Local HF' after PatchHybridModels + PatchContextQuotaIndicator")
	}
	if !strings.Contains(patched, `group:{groupName:"Local",options:_localHfOpts}`) ||
		!strings.Contains(patched, `"data-testid":"local-hf-section-header"`) ||
		!strings.Contains(patched, `_isLocalHf?"Local":"Custom API Key"`) ||
		!strings.Contains(patched, `_isLocalHf?"Local":"BYOK"`) {
		t.Fatalf("expected 'Local' display labels and intact internal IDs in patched web/main.js")
	}
}

func TestFullPatchMainContentAgainstRealMainJS(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	patched, modified, err := PatchMainContent(string(raw))
	if err != nil {
		t.Fatalf("PatchMainContent failed on real web/main.js: %v", err)
	}
	if !modified {
		t.Fatalf("PatchMainContent unexpectedly reported modified=false on raw web/main.js")
	}
	if !strings.Contains(patched, "__agKeepScreenOnSettingPatch") || !strings.Contains(patched, `"Keep Screen On"`) {
		t.Fatalf("patched web/main.js missing Keep Screen On setting")
	}
	v242Logos := strings.Contains(patched, `className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`) &&
		strings.Contains(patched, `H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
		strings.Contains(patched, `"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`)
	v243Logos := strings.Contains(patched, `className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`) &&
		strings.Contains(patched, `I.createElement(M$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
		strings.Contains(patched, `"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:20}):`)
	v2431Logos := strings.Contains(patched, `className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`) &&
		strings.Contains(patched, `I.createElement(P$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
		strings.Contains(patched, `"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Fz,{size:20}):`)
	if !v242Logos && !v243Logos && !v2431Logos {
		t.Fatalf("patched web/main.js missing upscaled initial-interface Paragrav logos")
	}
	// Verify Open in New Tab is fully disabled
	if !strings.Contains(patched, "__agDisableOpenInNewTabPatch") ||
		strings.Contains(patched, "supportsNewBrowserTab:!0") ||
		strings.Contains(patched, `"conversation-open-in-new-tab-menu-item"`) ||
		strings.Contains(patched, `"conversation.openInNewTab"`) {
		t.Fatalf("patched web/main.js still exposes Open in New Tab feature")
	}
	// Verify Catalogue & Remote are embedded native Settings screens and hook-safe (no React #321)
	if !strings.Contains(patched, "__agEmbeddedSettingsScreensPatch") ||
		!strings.Contains(patched, `{screen:"Catalogue",section:"agent"}`) ||
		!strings.Contains(patched, `{screen:"Remote",section:"system"}`) ||
		!strings.Contains(patched, `function _AgCatalogueSettingsScreen(`) ||
		!strings.Contains(patched, `function _AgRemoteSettingsScreen(`) ||
		!strings.Contains(patched, `description:"Switch between Android and Desktop workspaces or pair a Desktop PC."`) ||
		strings.Contains(patched, `or share Android API keys`) ||
		strings.Contains(patched, `"byok-remote-enable-row"`) ||
		strings.Contains(patched, `+ Use Android API Keys on Desktop...`) ||
		strings.Contains(patched, `openByokSettings`) ||
		!(strings.Contains(patched, `var _agIsMob=VL();(0,H.useEffect)(()=>{if(_agIsMob)return;`) ||
			strings.Contains(patched, `var _agIsMob=DM();(0,I.useEffect)(()=>{if(_agIsMob)return;`) ||
			strings.Contains(patched, `var _agIsMob=CM();(0,I.useEffect)(()=>{if(_agIsMob)return;`)) ||
		strings.Contains(patched, `if(VL())return;`) || strings.Contains(patched, `if(DM())return;`) || strings.Contains(patched, `if(CM())return;`) ||
		strings.Count(patched, `window.__agSettingsNavigateScreen=_fn;`) != 2 {
		t.Fatalf("patched web/main.js missing hook-safe embedded Catalogue & Remote Settings screens or still contains removed Android BYOK sync strings")
	}
	// Verify full pipeline idempotency on real v2.42.0 web/main.js
	if !strings.Contains(patched, "__agRemoteControlBootPatch") ||
		!strings.Contains(patched, `/*__agRemoteControlBootPatch*/onboarding:{feature:{enabled:!1,screens:[]}},machineSwitcher:`) ||
		!strings.Contains(patched, `(b||!this.initialized)&&(this.rootProvider.setState(d),this.initialized=!0,`) ||
		!strings.Contains(patched, `onError:_agErr=>{if(!this.initialized&&(Xj()||_agErr?.code===12||_agErr?.code===5)){this.initialized=!0;`) {
		t.Fatalf("patched web/main.js missing Remote Control blank-screen boot & empty JetboxSubscribeToState hydration patch")
	}
	if !strings.Contains(patched, "__agI18nAbsScriptSrcPatch") {
		t.Fatalf("patched web/main.js missing boot-time absolute currentScript.src patch for i18n catalog URLs")
	}
	secComp := detectSettingsSectionComp(patched)
	if secComp == "" {
		t.Fatalf("detectSettingsSectionComp found no unique Settings section wrapper in patched web/main.js")
	}
	for _, want := range []string{
		`.createElement(` + secComp + `,{title:"Account",description:"Manage your plan, credentials, and account connections."},`,
		`.createElement(` + secComp + `,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},`,
		`.createElement(` + secComp + `,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},`,
	} {
		if !strings.Contains(patched, want) {
			t.Fatalf("embedded Settings screen does not use detected section wrapper %q: missing %q", secComp, want)
		}
	}
	if secComp != "Q1" && strings.Contains(patched, `.createElement(Q1,{title:`) {
		t.Fatalf("embedded Settings screen incorrectly renders unrelated Q1 component when section wrapper is %q", secComp)
	}
	if !strings.Contains(patched, `_pr==="stacked"||_pr==="popover"`) || !strings.Contains(patched, `_pr==="maximized"`) {
		t.Fatalf("patched web/main.js missing Side Question insert close/unmaximize logic")
	}
	if strings.Contains(string(raw), "function fzd(){") {
		for _, want := range []string{
			`Zyd.has(d)`,
			`_ps&&_cl(_ps)`,
			`MMa(!1)`,
			`a$a({scope:_cid`,
		} {
			if !strings.Contains(patched, want) {
				t.Fatalf("v2.43.1 Side Question insert patch missing %q", want)
			}
		}
	}
	if _, modified2, err2 := PatchMainContent(patched); err2 != nil || modified2 {
		t.Fatalf("PatchMainContent must be idempotent on real web/main.js (modified2=%v, err=%v)", modified2, err2)
	}
}

func TestPatchRemoteControlBootUnit(t *testing.T) {
	src := `onboarding:{feature:{enabled:!0,screens:[2,9,7]}},machineSwitcher:{feature:a.instanceSelectorComponent??null};` +
		`this.serverUserConfigReceived=!0;d.userConfig=a;b=!0}b&&(this.rootProvider.setState(d),this.initialized=!0,this.JSC$26830__onDidChange.fire());` +
		`k&&!this.disposed&&Nef(this,k).catch(l=>{console.warn("[Settings] Failed to flush pre-hydration custom models:",l)})},onDisconnect:()=>{this.connectionHealthProvider.setState(!1)}})`
	patched, mod := PatchRemoteControlBoot(src)
	if !mod {
		t.Fatal("expected PatchRemoteControlBoot to modify snippet")
	}
	if !strings.Contains(patched, `onboarding:{feature:{enabled:!1,screens:[]}}`) ||
		!strings.Contains(patched, `(b||!this.initialized)&&(this.rootProvider.setState(d),this.initialized=!0,this.JSC$26830__onDidChange.fire())`) ||
		!strings.Contains(patched, `onError:_agErr=>{if(!this.initialized&&(Xj()||_agErr?.code===12||_agErr?.code===5)){this.initialized=!0;this.JSC$26830__onDidChange.fire()}}`) {
		t.Fatalf("unexpected PatchRemoteControlBoot output: %s", patched)
	}
	if _, mod2 := PatchRemoteControlBoot(patched); mod2 {
		t.Fatal("PatchRemoteControlBoot must be idempotent")
	}
}

func TestHybridOrchestratorV243UsesSettingsContextAndPrefHook(t *testing.T) {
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
	isV2431 := strings.Contains(string(raw), "var wOc=(a,b)=>")
	var badHooks, goodHooks []string
	if isV2431 {
		badHooks = []string{
			`_agMl=(0,I.useContext)(Ql)`,
			`_agPVal=Ml("orchestratorModel",!0)`,
			`_agEVal=Ml("orchestratorExecutorModel",!0)`,
			`_agPm=Ml(ij.ORCHESTRATOR_MODEL,!0)`,
			`_agEm=Ml(ij.ORCHESTRATOR_EXECUTOR_MODEL,!0)`,
		}
		goodHooks = []string{
			`_agMl=(0,I.useContext)(Pl)`,
			`_agPVal=Tl("orchestratorModel",!0)`,
			`_agEVal=Tl("orchestratorExecutorModel",!0)`,
			`_agPm=Tl(ij.ORCHESTRATOR_MODEL,!0)`,
			`_agEm=Tl(ij.ORCHESTRATOR_EXECUTOR_MODEL,!0)`,
		}
	} else {
		badHooks = []string{
			`_agMl=(0,I.useContext)(Zl)`,
			`_agPVal=Ml("orchestratorModel",!0)`,
			`_agEVal=Ml("orchestratorExecutorModel",!0)`,
			`_agPm=Ml(ij.ORCHESTRATOR_MODEL,!0)`,
			`_agEm=Ml(ij.ORCHESTRATOR_EXECUTOR_MODEL,!0)`,
		}
		goodHooks = []string{
			`_agMl=(0,I.useContext)(Ql)`,
			`_agPVal=Ul("orchestratorModel",!0)`,
			`_agEVal=Ul("orchestratorExecutorModel",!0)`,
			`_agPm=Ul(ij.ORCHESTRATOR_MODEL,!0)`,
			`_agEm=Ul(ij.ORCHESTRATOR_EXECUTOR_MODEL,!0)`,
		}
	}
	for _, bad := range badHooks {
		if strings.Contains(patched, bad) {
			t.Fatalf("v2.43.x patch must not emit Redux/wrong-context hook %q", bad)
		}
	}
	for _, good := range goodHooks {
		if !strings.Contains(patched, good) {
			t.Fatalf("expected v2.43.x patched main.js to contain %q", good)
		}
	}
}

func TestContextIndicatorV243UsesSafeAgentStateProvider(t *testing.T) {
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
	if strings.Contains(string(raw), "function Z8d(a){a=yJ(a);return Ml(a,{selector:U8d,equalityFn:V8d})};") {
		if strings.Contains(patched, `function Z8d(a){a=yJ(a);`) || strings.Contains(patched, `function Z8d(a){/*__agContextIndicatorPatch*/var b=yJ(a)`) {
			t.Fatal("v2.43.1 Z8d patch must not call throwing yJ(a) hook")
		}
		want := `function Z8d(a){/*__agContextIndicatorPatch*/var b=(0,I.useContext)(xJ),c=(0,I.useCallback)(f=>b?b.listen(a,f):CGb,[b,a]),d=(0,I.useCallback)(()=>(b?b.peek(a):void 0)??EGb,[b,a]);return Ml((0,I.useSyncExternalStore)(c,d),{selector:U8d,equalityFn:V8d})};`
		if !strings.Contains(patched, want) {
			t.Fatalf("expected v2.43.1 patched main.js to contain %q", want)
		}
		return
	}
	if strings.Contains(patched, `var b=AJ(a);return Nl(b??yJ,{selector:S8d,equalityFn:T8d})`) {
		t.Fatal("v2.43.0 X8d patch must not pass selected state AJ(a) or React context yJ into Nl")
	}
	want := `function X8d(a){/*__agContextIndicatorPatch*/var b=(0,I.useContext)(yJ),c=(0,I.useCallback)(f=>b?b.listen(a,f):zGb,[b,a]),d=(0,I.useCallback)(()=>(b?b.peek(a):void 0)??BGb,[b,a]);return Nl((0,I.useSyncExternalStore)(c,d),{selector:S8d,equalityFn:T8d})};`
	if !strings.Contains(patched, want) {
		t.Fatalf("expected v2.43.0 patched main.js to contain %q", want)
	}
}

func TestV243StrictModeVarDeclarations(t *testing.T) {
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
	if strings.Contains(patched, `_agQS=_agG||_agQ[0]||S}}Y=B&&O?kBd(`) || strings.Contains(patched, `_agQS=_agG||_agQ[0]||S}}Y=B&&O?mBd(`) {
		t.Fatal("oBd hybrid quota patch must declare Y with var after if block")
	}
	if !strings.Contains(patched, `_agQS=_agG||_agQ[0]||S}}var Y=B&&O?kBd(`) && !strings.Contains(patched, `_agQS=_agG||_agQ[0]||S}}var Y=B&&O?mBd(`) {
		t.Fatal("expected hybrid quota patch to emit var Y=B&&O?kBd( or var Y=B&&O?mBd(")
	}
	if !strings.Contains(patched, `var h;if(!g){try{return f(await d(navigator.mediaDevices.getUserMedia({audio:a})))}`) {
		t.Fatal("expected voice Ibb patch to preserve hoisted var h; declaration")
	}
}

func TestDetectSettingsSectionComp(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "v2.43.1 NW",
			src:  `var aHc=I.createContext(!1),NW=({title:a,titleAction:b,description:c,children:d,scrollable:f=!0})=>I.createElement("div",null);`,
			want: "NW",
		},
		{
			name: "v2.43.0 OW",
			src:  `var YGc=I.createContext(!1),OW=({title:a,titleAction:b,description:c,children:d,...})=>I.createElement("div",null);`,
			want: "OW",
		},
		{
			name: "no match",
			src:  `var X=I.createContext(!1),foo=()=>!0;`,
			want: "",
		},
		{
			name: "ambiguous double match",
			src:  `var A=I.createContext(!1),NW=({title:a,description:b,children:c})=>a;var B=I.createContext(!1),OW=({title:a,description:b,children:c})=>a;`,
			want: "",
		},
	}
	for _, tc := range cases {
		if got := detectSettingsSectionComp(tc.src); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPatchSideQuestionInsert(t *testing.T) {
	snippet := `function fzd(){var a=wp();return(0,I.useCallback)((b,c)=>{var d=dzd(b);` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`$yd(d,()=>{D9a(d,c,{skipDomSelection:!f})});return!0},[a])};`
	patched, mod := PatchSideQuestionInsert(snippet)
	if !mod {
		t.Fatal("expected PatchSideQuestionInsert to patch v2.43.1 fzd snippet")
	}
	for _, want := range []string{
		"/*__agSideQuestionInsertPatch*/",
		`Zyd.has(d)`,
		`_pr==="stacked"||_pr==="popover"?_ps&&_cl(_ps):_pr==="maximized"&&_st&&_st.dispatch(MMa(!1))`,
		`a$a({scope:_cid`,
	} {
		if !strings.Contains(patched, want) {
			t.Fatalf("patched v2.43.1 fzd snippet missing %q", want)
		}
	}
	if _, mod2 := PatchSideQuestionInsert(patched); mod2 {
		t.Fatal("expected PatchSideQuestionInsert to be idempotent")
	}
	unknown := `function futureSideQ(){var a=wp();return!0};`
	patchedUnknown, modUnknown := PatchSideQuestionInsert(unknown)
	if modUnknown || patchedUnknown != unknown {
		t.Fatalf("expected unseen snippet to return modified=false unchanged (mod=%v, out=%q)", modUnknown, patchedUnknown)
	}
	if strings.Contains(patchedUnknown, "__agSideQuestionInsertPatch") {
		t.Fatal("unseen snippet must not receive __agSideQuestionInsertPatch marker")
	}
}

func TestPatchMobileProjectSettingsUsesFeatureHook(t *testing.T) {
	// v2.43.1 nYc (mobile settings navigation drawer) overwrites `f` with navHeading.
	v2431Snippet := `function nYc({isOpen:a=!0,announcementState:b="ready"}={}){` +
		`var c=dYc(),d=Kl(),f=wk(),g=f.settings.isScreenVisible("Provide Feedback");` +
		`f=f.get("settings")?.navHeading;` +
		`t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=sW(),` +
		`z=()=>{u!==void 0&&d(YE(void 0));r.pop()},B=` +
		`p.map(H=>I.createElement(I.Fragment,{key:H.section},I.createElement(lYc,{text:fHc(H.section)}),` +
		`H.screens.map(M=>I.createElement(kYc,{key:M,text:M,label:c(M),onClick:()=>{C(M);r.push(M)}})))),`
	patched2431, mod2431 := PatchMobileProjectSettings(v2431Snippet)
	if !mod2431 {
		t.Fatal("expected PatchMobileProjectSettings to patch v2.43.1 nYc snippet")
	}
	if !strings.Contains(patched2431, `var _agHideProjs=!!wk().get("settings")?.hideProjects;`) {
		t.Fatalf("v2.43.1 patched snippet missing safe feature hook; got: %s", patched2431)
	}
	if strings.Contains(patched2431, `!!f.get("settings")`) {
		t.Fatalf("v2.43.1 patched snippet must not call .get() on overwritten f; got: %s", patched2431)
	}
	if !strings.Contains(patched2431, `f=f.get("settings")?.navHeading;`) {
		t.Fatalf("v2.43.1 patched snippet must preserve upstream navHeading assignment; got: %s", patched2431)
	}
	if _, modAgain := PatchMobileProjectSettings(patched2431); modAgain {
		t.Fatal("expected PatchMobileProjectSettings to be idempotent")
	}

	// v2.43.0 Dzd (mobile settings navigation drawer) overwrites `f` with isScreenVisible boolean.
	v243Snippet := `function Dzd({isOpen:a=!0}={}){` +
		`var b=tzd(),c=Ml(ZE),d=qk(),f=d.settings.isScreenVisible("Provide Feedback");` +
		`d=d.get("settings")?.navHeading;` +
		`t=r.path.length;q=t===0;var y=r.path[0]??r.exiting[0],A=y?.startsWith("workspace:"),{navigateToScreen:C}=tW(),` +
		`z=()=>{u!==void 0&&d(ZE(void 0));r.pop()},B=` +
		`p.map(H=>I.createElement(I.Fragment,{key:H.section},I.createElement(jYc,{text:cHc(H.section)}),` +
		`H.screens.map(M=>I.createElement(iYc,{key:M,text:M,label:c(M),onClick:()=>{C(M);r.push(M)}})))),`
	patched243, mod243 := PatchMobileProjectSettings(v243Snippet)
	if !mod243 {
		t.Fatal("expected PatchMobileProjectSettings to patch v2.43.0 Dzd snippet")
	}
	if !strings.Contains(patched243, `var _agHideProjs=!!qk().get("settings")?.hideProjects;`) {
		t.Fatalf("v2.43.0 patched snippet missing safe feature hook; got: %s", patched243)
	}
	if strings.Contains(patched243, `!!f.get("settings")`) {
		t.Fatalf("v2.43.0 patched snippet must not call .get() on boolean f; got: %s", patched243)
	}
	if _, modAgain := PatchMobileProjectSettings(patched243); modAgain {
		t.Fatal("expected PatchMobileProjectSettings to be idempotent for v2.43.0 snippet")
	}
}

func TestMobileSettingsRendersInStrictMode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found in PATH")
	}
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	patched, _, err := PatchMainContent(string(raw))
	if err != nil {
		t.Fatalf("PatchMainContent failed: %v", err)
	}

	tmpDir := t.TempDir()
	patchedPath := filepath.Join(tmpDir, "main.patched.js")
	if err := os.WriteFile(patchedPath, []byte(patched), 0o600); err != nil {
		t.Fatalf("write patched main.js: %v", err)
	}

	script := `import fs from "node:fs";
import vm from "node:vm";

const gen = fs.readFileSync(process.argv[2], "utf8");
function sliceFn(startTok, endTok, label) {
  const s = gen.indexOf(startTok);
  if (s < 0) throw new Error("missing start token for " + label + ": " + startTok);
  const e = gen.indexOf(endTok, s + startTok.length);
  if (e < 0) throw new Error("missing end token for " + label + ": " + endTok);
  return gen.slice(s, e);
}

const nYcSrc = sliceFn("function nYc({isOpen:a=!0", ";function oYc(", "nYc");
const jYcSrc = sliceFn("function jYc(a,b=!0){", "function kYc(", "jYc");
const p1cSrc = sliceFn("function p1c(", "\nfunction q1c(", "p1c");
const q1cSrc = sliceFn("function q1c({isOpen:a=!0", "function r1c(", "q1c");
const JKcSrc = sliceFn("var JKc=()=>{", "};var ", "JKc") + "}";
const B6eSrc = sliceFn("var B6e=()=>{", ";/*", "B6e");
const d1cSrc = sliceFn("function d1c(){", ";function e1c(", "d1c");

function walkTree(node, fns = []) {
  if (!node || typeof node !== "object") return fns;
  if (Array.isArray(node)) { for (const c of node) walkTree(c, fns); return fns; }
  if (typeof node.type === "function") fns.push(() => node.type(node.props || {}));
  if (node.props) {
    for (const [k, v] of Object.entries(node.props)) {
      if ((k === "onClick" || k === "onBack" || k === "onExited" || k === "onCheckedChange" || k === "onSelect") && typeof v === "function") {
        fns.push(v);
      } else if (v && typeof v === "object") {
        walkTree(v, fns);
      }
    }
  }
  if (node.children) walkTree(node.children, fns);
  return fns;
}

function makeCtx(extra = {}) {
  const effects = [];
  const callbacks = [];
  const desktopCalls = [];
  const stackOps = [];
  const dispatched = [];
  const ls = new Map();
  const states = [];
  let stateIdx = 0;
  const el = (type, props, ...children) => ({ type, props: props || {}, children });
  const I = {
    Fragment: "Fragment",
    createElement: el,
    memo: (fn) => fn,
    useState: (init) => {
      const idx = stateIdx++;
      if (!(idx in states)) states[idx] = typeof init === "function" ? init() : init;
      return [states[idx], (v) => { states[idx] = typeof v === "function" ? v(states[idx]) : v; }];
    },
    useMemo: (fn) => fn(),
    useCallback: (fn) => { callbacks.push(fn); return fn; },
    useEffect: (fn) => { effects.push(fn); },
    useLayoutEffect: (fn) => { effects.push(fn); },
    useSyncExternalStore: (sub, get) => get(),
    useRef: (v) => ({ current: v }),
    useContext: () => ({}),
    useId: () => "id",
  };
  const fm = {
    runtimeEnvironment: { areCustomFlagsLoaded: true },
    settings: { isScreenVisible: () => true, isVisible: () => true },
    get: (k) => {
      if (k === "settings") return {}; // navHeading === undefined (production default)
      if (k === "mobileLayout") return { enabled: true };
      if (k === "settingsNavigation") return { modalFullScreen: true };
      if (k === "externalAgentMigration") return { enabled: false };
      if (k === "projectsCustomizations") return { renameProjectsToWorkspaces: false };
      return undefined;
    },
  };
  const win = {
    innerWidth: 390,
    innerHeight: 844,
    Android: {
      isDesktopMode: () => false,
      setDesktopMode: (tok, v) => desktopCalls.push({ tok, v }),
    },
    __AG_NATIVE_BRIDGE_TOKEN__: "tok-123",
    __agAmbientTheme: { onUpstreamThemeModeSelected: () => {} },
    __agGoogleAccounts: { mountEmbedded: () => () => {} },
    __agEngineSwitcher: { mountEmbedded: () => () => {} },
    __agCatalogue: { mountEmbedded: () => () => {}, setEmbeddedTab: () => {} },
    __agRemoteDesktop: { mountEmbedded: () => () => {} },
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  const ctx = {
    window: win,
    localStorage: { getItem: (k) => (ls.has(k) ? ls.get(k) : null), setItem: (k, v) => ls.set(k, v) },
    document: { documentElement: { style: {} }, body: {}, getElementById: () => null },
    navigator: { userAgent: "Mozilla/5.0 (Linux; Android 14) Mobile Safari/537.36" },
    I,
    chrome: { i18n: { getMessage: (k) => "msg:" + k } },
    dYc: () => (s) => "label:" + s,
    Kl: () => (action) => dispatched.push(action),
    wk: () => fm,
    CM: () => true,
    AE: () => false,
    GW: () => () => true,
    MW: () => ({ showBrowserSettingsScreen: false }),
    Mn: () => ({ hostScreens: {} }),
    SJ: () => ({}),
    Od: () => ({ core: { storageService: { store: () => {}, get: () => undefined } } }),
    z_: () => ({ provider: {} }),
    Nl: () => undefined,
    rW: () => {},
    v0c: () => 1,
    w0c: () => () => {},
    D9c: () => true,
    n_: () => "system",
    s$c: "",
    k_: { store: () => {} },
    C$c: () => {},
    m_: false,
    D$c: () => {},
    t6e: [1, 2, 3],
    u6e: [1, 2],
    ij: { THEME_MODE: "t", CONTRAST: "c", FONT_SIZE: "f" },
    T$c: () => () => {},
    O$c: () => "system",
    Tl: () => 12,
    Sl: () => () => ({ setPrefValue: () => {} }),
    y0c: () => ({ background: "#fff" }),
    A0c: () => () => {},
    z0c: () => () => {},
    R9c: { background: "#000" },
    Q9c: { background: "#fff" },
    K5e: () => "#000",
    RB: Symbol("RB"),
    K$c: () => () => {},
    S$c: () => {},
    C9c: (v) => String(v),
    B9c: ["system"],
    V9c: (v) => String(v),
    zoa: [12, 14],
    w6e: (v) => String(v),
    x6e: (v) => String(v),
    v6e: (v) => String(v),
    y6e: "y6e", ZJc: "ZJc", $Jc: "$Jc", ZW: "ZW", xW: "xW", vW: "vW", wW: "wW", LW: "LW",
    HKc: "HKc", IKc: "IKc", s6e: "s6e", Q5e: "Q5e", bX: "bX", NW: "NW", wKc: "wKc",
    xKc: () => false, mtb: Symbol("mtb"), ktb: (v) => v,
    jj: [],
    iYc: "iYc", vKc: "vKc", jXc: "jXc", tTc: "tTc", fQc: "fQc", LRc: "LRc",
    bYc: "bYc", yLc: "yLc", MSc: "MSc", cQc: "cQc", sTc: "sTc", wNc: "wNc",
    WRc: "WRc", bNc: "bNc", dOc: "dOc", hYc: "hYc", RNc: "RNc", JWc: "JWc",
    m0c: "m0c", l0c: "l0c", o1c: "o1c", k1c: "k1c", kFc: "kFc", GY: "GY",
    sJ: () => ({ scrollRef: () => {}, overflow: { top: false, bottom: false }, onScroll: () => {} }),
    uF: (v) => ({ current: v }),
    WC: () => ({ fireEvent: () => {} }),
    ZMc: () => ({ showEnvironmentsScreen: false }),
    bQc: () => ({ showModelsScreen: false, isPending: false }),
    RGc: () => ({ showVoice: false, showMicrophone: false, showDictationLanguages: false, showVolume: false }),
    gYc: () => ({ sharedNavItems: ["Account"], globalScreens: ["General", "Appearance", "Engine", "Catalogue", "Remote"], workspaces: [{ uri: "file:///a", name: "ws" }], showWorkspacesSection: true }),
    eHc: (k) => [{ section: "preferences", screens: k }],
    fHc: (s) => "sec:" + s,
    VSb: () => ({
      path: extra.path || [],
      exiting: [],
      setHost: () => {},
      push: (x) => stackOps.push(["push", x]),
      replace: (x) => stackOps.push(["replace", x]),
      pop: () => stackOps.push(["pop"]),
      onExited: () => {},
    }),
    Ll: (sel) => {
      if (sel === ctx.ZE) return extra.activeScreen || "Appearance";
      if (sel === ctx.$E) return extra.wsUri;
      if (sel === ctx.bF) return extra.ctxPid;
      if (sel === ctx.aF) return extra.selPid;
      if (sel === ctx.dF) return extra.pending;
      if (sel === ctx.cF) return 0;
      if (sel === ctx.To) return ["p1", "p2", "p3", "p4"];
      return undefined;
    },
    ZE: Symbol("ZE"), $E: Symbol("$E"), bF: Symbol("bF"), aF: Symbol("aF"), dF: Symbol("dF"), cF: Symbol("cF"), To: Symbol("To"),
    Ol: (p) => p,
    Vn: () => ({
      projectsStateProvider: [
        { project: { id: "p1", name: "P1" } },
        { project: { id: "p2", name: "P2" } },
        { project: { id: "p3", name: "P3" } },
        { project: { id: "p4", name: "P4" } },
      ],
      getProjectStateProvider: () => ({ project: { id: "p1", name: "P1" } }),
    }),
    W0c: () => new Set(),
    U0c: () => new Set(),
    sW: () => ({ redirectScreen: () => {}, navigateToScreen: () => {}, navigateToProject: () => {} }),
    YE: (v) => ({ type: "YE", v }),
    WE: (v) => ({ type: "WE", v }),
    itb: (v) => ({ type: "itb", v }),
    htb: (v) => ({ type: "htb", v }),
    gtb: (v) => ({ type: "gtb", v }),
    Sz: (u) => u,
    nEa: () => {},
    Xo: (id) => id,
    XSb: "XSb", lYc: "lYc", kYc: "kYc", mYc: "mYc", aHc: { Provider: "aHc.Provider" }, $Gc: "$Gc",
    pYc: () => ["Settings", "Appearance"],
    cy: "cy",
    console,
    _effects: effects,
    _desktopCalls: desktopCalls,
    _ls: ls,
    _stackOps: stackOps,
    _dispatched: dispatched,
    ...extra,
  };
  return vm.createContext(ctx);
}

const fullCode = [nYcSrc, jYcSrc, p1cSrc, q1cSrc, JKcSrc, B6eSrc, d1cSrc].join("\n;\n");
const navCtx = makeCtx({ path: [] });
const rootTree = vm.runInContext(
  '"use strict";\n' + fullCode + "\n({ q1c: q1c({isOpen:true}), nYc: nYc({isOpen:true,announcementState:'ready'}), jkc: JKc(), b6e: B6e(), d1c: d1c() });",
  navCtx
);
for (const eff of navCtx._effects) { const c = eff(); if (typeof c === "function") c(); }
for (const eff of navCtx._effects) eff();
if (typeof navCtx.window.__agSettingsNavigateScreen !== "function") {
  throw new Error("window.__agSettingsNavigateScreen not registered");
}
navCtx.window.__agSettingsNavigateScreen("Catalogue", { tab: "skills" });
navCtx.window.__agSettingsNavigateScreen("Remote", { foo: 1 });
for (const fn of walkTree(rootTree.nYc)) fn();
for (const fn of walkTree(rootTree.b6e)) { fn(true); fn(false); }
if (navCtx._desktopCalls.length !== 2 || navCtx._desktopCalls[0].tok !== "tok-123" || navCtx._desktopCalls[1].v !== false) {
  throw new Error("Desktop Mode toggle bridge calls mismatch: " + JSON.stringify(navCtx._desktopCalls));
}
if (navCtx._ls.get("ag_desktop_mode") !== "false") {
  throw new Error("localStorage ag_desktop_mode not updated to false");
}

for (const path of [[], ["General"], ["Appearance"], ["Account"], ["ManageAccount"], ["Engine"], ["Catalogue"], ["Remote"], ["workspace:file:///a"], ["project:p1"]]) {
  const c = makeCtx({
    path,
    ctxPid: path[0]?.startsWith("project:") ? "p1" : undefined,
    activeScreen: path[0] === "project:p1" ? "Project General" : (path[0] || "General"),
  });
  const t = vm.runInContext(
    '"use strict";\n' + [nYcSrc, jYcSrc, JKcSrc, B6eSrc].join("\n;\n") + "\nnYc({isOpen:true,announcementState:'ready'});",
    c
  );
  for (const fn of walkTree(t)) fn();
  for (const eff of c._effects) { const cl = eff(); if (typeof cl === "function") cl(); }
}
console.log("STRICT_VM_OK");
`
	scriptPath := filepath.Join(tmpDir, "check_mobile_settings.mjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatalf("write strict vm script: %v", err)
	}
	out, err := exec.Command(nodeBin, scriptPath, patchedPath).CombinedOutput()
	if err != nil {
		t.Fatalf("strict-mode mobile settings render failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "STRICT_VM_OK") {
		t.Fatalf("strict-mode mobile settings script did not report STRICT_VM_OK:\n%s", string(out))
	}
}
