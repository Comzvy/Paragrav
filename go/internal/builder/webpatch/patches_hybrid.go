package webpatch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var reTerminalNotFound = regexp.MustCompile(`if\(([A-Za-z0-9_$]+)\(h\)===9\)\{a\.onDataEmitter\.fire\("\\r\\n\\u001b\[33mThis chat's environment is paused\. Open a new terminal to resume it\.\\u001b\[0m\\r\\n"\);\n?a\.vmStopped=!0;a\.onVmStoppedEmitter\.fire\(\);a\.dispose\(\);break\}`)

// PatchHybridModels (13/26) separates Custom API Key / Local models into their own
// Model Picker sections and disables BYOK on Cloud Remote (keeping Local and Paired Remote Desktop enabled).
func PatchHybridModels(content string) (string, bool) {
	if strings.Contains(content, "__agHybridModelsPatch") && strings.Contains(content, "__agCloudRemoteByokFilterPatch") {
		fmt.Println("[web-patch] Hybrid models & Cloud Remote BYOK filter patch already present in main.js")
		return content, false
	}

	modified := false

	// 1. Detect Cloud Remote (BACKEND_TYPE_REMOTE_AICODE = 2/3 or remote-agent) in ice (v2.42.0).
	// Deliberate exception (V20): _agIsByokOpt covers 2500..2650 to include synthetic Hybrid Orchestrator (2650).
	mddTopTarget := `function ice({placement:a,conversationId:b,fallbackConversationId:c,isSideQuestion:d=!1,canStartSideQuestion:f=!d,bestOfNConfig:g,footerExtra:h,orchestratorPickable:k=!0}){` +
		`var l=XK(),{cascadeContext:m}=HJ(),n=m.state?.agentStateProvider,p=El(),q=y_(b,c),r=z_(b,c),`
	mddTopRepl := `function ice({placement:a,conversationId:b,fallbackConversationId:c,isSideQuestion:d=!1,canStartSideQuestion:f=!d,bestOfNConfig:g,footerExtra:h,orchestratorPickable:k=!0}){` +
		`/*__agCloudRemoteByokFilterPatch*/` +
		`var l=XK(),{cascadeContext:m}=HJ(),n=m.state?.agentStateProvider,p=El(),q=y_(b,c),r=z_(b,c),` +
		`_agIsByokOpt=fa=>!!(fa&&((typeof fa.modelId==="string"&&(fa.modelId.indexOf("agy-byok::")===0||fa.modelId==="gemini-pro-orchestrator-hybrid"))||fa.tagTitle==="Hybrid"||(typeof fa.value==="number"&&fa.value>=2500&&fa.value<=2650))),` +
		`_agCid=c??b,` +
		`_agCidRes=Fl(fa=>_agCid!==void 0&&ko(fa,_agCid)===void 0?v_(fa,_agCid):void 0)??_agCid,` +
		`_agBt=GN(_agCidRes,void 0,!1),` +
		`_agDp=YP(),_agDok=qhc(),_agDpid=_agDp&&_agDok?_agDp:void 0,_agPms=Md()?.core.projectManagementService,` +
		`_agDps=Il((0,H.useMemo)(()=>_agDpid&&_agPms?_agPms.getProjectStateProvider(_agDpid):void 0,[_agDpid,_agPms])),` +
		`_agClEn=Il(_agPms?.cloudEnabledProvider)??!0,` +
		`_agDenv=Fl(fa=>_agDpid?fa.newConvoResourceSelector?.selectedEnvironmentByProject?.[_agDpid]:void 0),` +
		`_agDbt=_agDps?.project?.backendType,` +
		`_agDraftCloud=_agDok&&(VX(_agDbt,_agDenv,_agClEn)||_agDbt===2||_agDbt===3),` +
		`_agIsCloudRemote=q===void 0&&(r==="remote-agent"||(_agCidRes!==void 0?(_agBt===2||_agBt===3):_agDraftCloud)),`

	mddSeedTarget := `(0,H.useEffect)(()=>{b===void 0||B||A||r===void 0&&y||!S||p(zfb({conversationId:b,model:S.value,customLabel:S.isCustom?S.label:void 0,...(r!==void 0&&{scope:r}),scopeResolved:!0}))},[b,B,A,y,S,p,r]);`
	mddSeedRepl := `(0,H.useEffect)(()=>{b===void 0||B||A||r===void 0&&y||!S||(_agIsCloudRemote&&_agIsByokOpt(S))||p(zfb({conversationId:b,model:S.value,customLabel:S.isCustom?S.label:void 0,...(r!==void 0&&{scope:r}),scopeResolved:!0}))},[b,B,A,y,S,p,r,_agIsCloudRemote]);` +
		`(0,H.useEffect)(()=>{if(typeof window!=="undefined"&&S&&typeof S.modelId==="string"){window.__agActiveModelId=S.modelId;if(b)(window.__agConvModelIds=window.__agConvModelIds||{})[b]=S.modelId}},[b,S]);` +
		`(0,H.useEffect)(()=>{if(_agIsCloudRemote&&!L&&!A&&!(r===void 0&&y)&&S&&_agIsByokOpt(S)&&(b!==void 0||r==="remote-agent")){var _gf=(v||[]).find(fa=>fa&&!fa.disabled&&!_agIsByokOpt(fa)&&!n_(fa)&&fa.value!==J.Model.UNSPECIFIED);_gf&&p(xfb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:_gf.value,...(r!==void 0&&{scope:r}),scopeResolved:!0}))}},[_agIsCloudRemote,L,A,y,S,v,b,c,r,p]);`

	mddWTarget := "V=(0,H.useCallback)((ea,pa)=>{if(!L){l(bh.MODEL_CHANGED,\"model_selector_button\",{extra:{name:ea.label,...(pa&&{context_window:pa})}});var wa=ea.isCustom?ea:gce(v,t,ea.label);if(wa){ea=n?.getState();let ua=ea?.trajectorySlice;p(xfb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:wa.value,customLabel:wa.isCustom?wa.label:void 0,contextWindow:pa,pick:{atStep:ua?.totalStepsLength||\n" +
		"ua?.stepsInSlice.length||0,queuedMessageIds:RDd(ea)},...(r!==void 0&&{scope:r}),scopeResolved:!0}));Z(wa)}else console.error(`[Model Select] Invalid model label: ${ea.label}`);T()?.focus()}},[L,p,v,t,b,c,T,l,n,Z,r])"

	mddWRepl := "V=(0,H.useCallback)((ea,pa)=>{if(!L&&!(_agIsCloudRemote&&_agIsByokOpt(ea))){l(bh.MODEL_CHANGED,\"model_selector_button\",{extra:{name:ea.label,...(pa&&{context_window:pa})}});var wa=ea.isCustom?ea:gce(v,t,ea.label);if(wa&&!(_agIsCloudRemote&&_agIsByokOpt(wa))){ea=n?.getState();let ua=ea?.trajectorySlice;p(xfb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:wa.value,customLabel:wa.isCustom?wa.label:void 0,contextWindow:pa,pick:{atStep:ua?.totalStepsLength||\n" +
		"ua?.stepsInSlice.length||0,queuedMessageIds:RDd(ea)},...(r!==void 0&&{scope:r}),scopeResolved:!0}));Z(wa)}else if(!wa)console.error(`[Model Select] Invalid model label: ${ea.label}`);!(typeof window!==\"undefined\"&&window.__agSuppressModelSelectFocus)&&!(typeof document!==\"undefined\"&&typeof document.querySelector===\"function\"&&document.querySelector(\".agy-ai-backdrop,.agy-picker-backdrop\"))&&T()?.focus()}},[L,p,v,t,b,c,T,l,n,Z,r,_agIsCloudRemote])"

	mddIddTarget := `H.createElement(ece,{placement:a,selectedModel:k,setSelectedModel:V,`
	mddIddRepl := `H.createElement(ece,{placement:a,selectedModel:k,setSelectedModel:V,isCloudRemote:_agIsCloudRemote,`

	if strings.Contains(content, mddTopTarget) && strings.Contains(content, mddSeedTarget) &&
		strings.Contains(content, mddWTarget) && strings.Contains(content, mddIddTarget) {
		content = strings.Replace(content, mddTopTarget, mddTopRepl, 1)
		content = strings.Replace(content, mddSeedTarget, mddSeedRepl, 1)
		content = strings.Replace(content, mddWTarget, mddWRepl, 1)
		content = strings.Replace(content, mddIddTarget, mddIddRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: ice Cloud Remote BYOK filter patterns did not match (top=%v, seed=%v, w=%v, idd=%v)\n",
			strings.Contains(content, mddTopTarget),
			strings.Contains(content, mddSeedTarget),
			strings.Contains(content, mddWTarget),
			strings.Contains(content, mddIddTarget),
		)
	}

	// 2. Model Picker dropdown (Xbe): separate Google Account, Local, and Custom API Key sections.
	cmdTarget := `var Xbe=({upgrade:a}={})=>{var {groups:b,refreshModels:c,customModels:d,onAddCustomModel:f,onEditCustomModel:g,showCustomModelHeader:h,bestOfNConfig:k,isModelListLoading:l,emptyMessage:m}=p2(),` +
		`n=k?.isBestOfNEnabled??!1,p=a!==void 0&&!n,{available:q,locked:r}=H.useMemo(()=>p?Ube(b):{available:b,locked:[]},[p,b]);` +
		"if(l)return H.createElement(vbe,{refreshModels:c});var t=b.some(y=>y.options.length>0),u=chrome.i18n.getMessage(\"8895648895441360863\"),v=chrome.i18n.getMessage(\"8494656798977736743\"),x=chrome.i18n.getMessage(\"5939862093425408963\");\n" +
		`a=H.createElement(H.Fragment,null,H.createElement("div",{"data-testid":"model-selector-header",className:"flex items-center justify-between gap-2 text-sm px-2 pb-1 text-muted-foreground font-medium"},H.createElement("span",null,n?u:v),t&&H.createElement(Obe,{deferMenuFocus:!0})),` +
		`t?q.map(y=>y.options.length>0&&H.createElement(Tbe,{key:y.groupName,group:y})):` +
		"H.createElement(\"div\",{\"data-testid\":\"model-selector-empty\",className:\"flex flex-col items-center gap-3 px-2 py-4\"},H.createElement(\"span\",{className:\"text-sm opacity-50 text-center\"},\nm??x),H.createElement(ube,{refreshModels:c})),"

	cmdRepl := `var Xbe=({upgrade:a}={})=>{var {groups:b,refreshModels:c,customModels:d,onAddCustomModel:f,onEditCustomModel:g,showCustomModelHeader:h,bestOfNConfig:k,isModelListLoading:l,emptyMessage:m,isCloudRemote:_agCloud}=p2(),` +
		`n=k?.isBestOfNEnabled??!1,p=a!==void 0&&!n,{available:q,locked:r}=H.useMemo(()=>p?Ube(b):{available:b,locked:[]},[p,b]);` +
		`if(l)return H.createElement(vbe,{refreshModels:c});` +
		`/*__agHybridModelsPatch*/` +
		`var _agRemote=!!window.__APP_CONFIG__?.isRemoteControl;` +
		`var _agByokOnly=!_agRemote&&typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0;` +
		`var _isLocalHf=o=>!!(o&&((typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(o.modelId)))||(typeof o.label==="string"&&/^(?:models\/)?local-huggingface::/.test(o.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(o.label,o.modelId))));` +
		`var _isByok=o=>!!(o&&((typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?prof_[A-Za-z0-9_-]+::/.test(o.modelId)||o.modelId==="byok-setup-required"))||(typeof o.label==="string"&&(/^(?:models\/)?prof_[A-Za-z0-9_-]+::/.test(o.label)||o.label==="byok-setup-required"))||` +
		byokValueRangeJS("o") +
		`||_agByokOnly));` +
		`var _gGroups=[],_byokOpts=[],_localHfOpts=[];` +
		`q.forEach(w=>{var _go=[];(w.options||[]).forEach(o=>{if(_isLocalHf(o)){_localHfOpts.push(_agCloud?{...o,disabled:!0,tagTitle:"Local / Desktop only",tagDescription:"Local models run offline on Android and are unavailable on Cloud Remote."}:o)}else if(_isByok(o)){_byokOpts.push(_agCloud?{...o,disabled:!0,tagTitle:"Local / Desktop only",tagDescription:"Custom API Key (BYOK) models run locally on Android or via Paired Remote Desktop and are unavailable on Cloud Remote."}:o)}else{_go.push(o)}});if(_go.length>0)_gGroups.push({...w,options:_go})});` +
		"var t=_gGroups.length>0||_byokOpts.length>0||_localHfOpts.length>0,u=chrome.i18n.getMessage(\"8895648895441360863\"),v=chrome.i18n.getMessage(\"8494656798977736743\"),x=chrome.i18n.getMessage(\"5939862093425408963\");\n" +
		`a=H.createElement(H.Fragment,null,` +
		`H.createElement("div",{"data-testid":"model-selector-header",className:"flex items-center justify-between gap-2 text-sm px-2 pb-1 text-muted-foreground font-medium"},H.createElement("span",null,n?u:((_gGroups.length>0&&(_byokOpts.length>0||_localHfOpts.length>0))?"Google Account":v)),t&&H.createElement(Obe,{deferMenuFocus:!0})),` +
		`t?(_gGroups.length>0?_gGroups.map(y=>H.createElement(Tbe,{key:y.groupName,group:y})):null):` +
		"H.createElement(\"div\",{\"data-testid\":\"model-selector-empty\",className:\"flex flex-col items-center gap-3 px-2 py-4\"},H.createElement(\"span\",{className:\"text-sm opacity-50 text-center\"},\nm??x),H.createElement(ube,{refreshModels:c}))," +
		`!n&&_localHfOpts.length>0&&H.createElement(H.Fragment,null,` +
		`_gGroups.length>0&&H.createElement(oM,{className:"shrink-0 !mx-0"}),` +
		`H.createElement("div",{"data-testid":"local-hf-section-header",className:"flex items-center justify-between gap-2 px-2 pt-1 pb-0.5 text-xs font-medium text-muted-foreground"},` +
		`H.createElement("span",{className:"inline-flex items-center gap-1.5 min-w-0"},"Local",_agCloud&&H.createElement("span",{"data-testid":"local-hf-cloud-disabled-badge",className:"text-[10px] font-medium px-1.5 py-0.5 rounded-full bg-secondary text-muted-foreground"},"Local / Desktop only")),` +
		`H.createElement("button",{type:"button","data-testid":"local-hf-manage-btn",className:"text-xs text-primary hover:underline cursor-pointer bg-transparent border-0 p-0 shrink-0",onClick:ev=>{ev.stopPropagation();window.__agOpenAiModelsModal?.(null,"local")}},"Manage")),` +
		`H.createElement(Tbe,{key:"agy-local-hf-section",group:{groupName:"Local",options:_localHfOpts}})),` +
		`!n&&(_byokOpts.length>0||window.__agAiModels)&&H.createElement(H.Fragment,null,` +
		`(_gGroups.length>0||_localHfOpts.length>0)&&H.createElement(oM,{className:"shrink-0 !mx-0"}),` +
		`H.createElement("div",{"data-testid":"byok-section-header",className:"flex items-center justify-between gap-2 px-2 pt-1 pb-0.5 text-xs font-medium text-muted-foreground"},` +
		`H.createElement("span",{className:"inline-flex items-center gap-1.5 min-w-0"},"Custom API Key",_agCloud&&H.createElement("span",{"data-testid":"byok-cloud-disabled-badge",className:"text-[10px] font-medium px-1.5 py-0.5 rounded-full bg-secondary text-muted-foreground"},"Local / Desktop only")),` +
		`H.createElement("button",{type:"button","data-testid":_agRemote?"byok-remote-manage-btn":"byok-local-manage-btn",className:"text-xs text-primary hover:underline cursor-pointer bg-transparent border-0 p-0 shrink-0",onClick:ev=>{ev.stopPropagation();window.__agOpenAiModelsModal?.()}},"Manage")),` +
		`_byokOpts.length>0?H.createElement(Tbe,{key:"agy-byok-section",group:{groupName:"Custom API Key",options:_byokOpts}}):` +
		"(_agCloud?H.createElement(\"div\",{\"data-testid\":\"byok-cloud-disabled-note\",className:\"px-2 py-1.5 text-xs text-muted-foreground opacity-75\"},\"Local / Desktop only \u2014 unavailable on Cloud Remote\"):" +
		`(_agRemote?(window.__agOpenAiModelsModal&&H.createElement(kM,{"data-testid":"byok-remote-configure-row",onClick:()=>{window.__agOpenAiModelsModal?.()}},H.createElement("span",{className:"text-xs text-muted-foreground"},"+ Configure Desktop API Keys..."))):` +
		`H.createElement(kM,{onClick:()=>{window.__agOpenAiModelsModal?.()}},H.createElement("span",{className:"text-xs text-muted-foreground"},"+ Configure API Key models..."))))),`

	if strings.Contains(content, cmdTarget) {
		content = strings.Replace(content, cmdTarget, cmdRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Xbe pattern did not match in main.js")
	}

	lockedTarget := `function Ube(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||n_(d)?!0:(b.push(d),!1))})),locked:b}}`
	lockedRepl := `function Ube(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||n_(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("d") +
		`?!0:(b.push(d),!1))})),locked:b}}`
	if strings.Contains(content, lockedTarget) {
		content = strings.Replace(content, lockedTarget, lockedRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Ube locked pattern did not match in main.js")
	}

	// 3. Model picker row label (Sbe): full natural wrapping + _agFmtModel (zero clipping).
	rowLabelTarget := "H.createElement(\"span\",{\"data-testid\":\"model-selector-row-label-text\",className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-sm text-left\"},\nba)"
	rowLabelRepl := `H.createElement("span",{"data-testid":"model-selector-row-label-text",className:"min-w-0 flex-1 text-sm text-left",title:ba,style:{display:"block",whiteSpace:"normal",overflow:"visible",overflowWrap:"anywhere",wordBreak:"break-word"}},_agFmtModel(ba,a))`
	if strings.Contains(content, rowLabelTarget) {
		content = strings.Replace(content, rowLabelTarget, rowLabelRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Sbe row label pattern did not match in main.js")
	}

	// 4. Central BYOK display-label formatter (_agFmtModel) wired into uYc, j_, n_, tbe, Sbe effortGroup, Mbe/Dbe.
	xgcTarget := "uYc=(a,b)=>{var c=c_.get(b);if(c)return c=(b=e_(c,a))?c.groupsByKey.get(b.groupKey):void 0,b&&c&&c.byEffort.size>=2?{name:c.displayName,effort:b.effort}:{name:a.label};b=(c=g_(a,b))?b_(a):void 0;return c&&b?{name:c.base,effort:b.effort}:{name:a.label}};\n" +
		`function vYc(a,b){b=(a=(b=c_.get(b))?e_(b,a):void 0)?b?.groupsByKey.get(a.groupKey):void 0;return a&&b?{name:b.displayName,effort:a.effort}:void 0}function i_(a,b){if(!a.isCustom)return(b=c_.get(b))?e_(b,a)?.groupKey??(a.modelId?b.disabledFamiliesByModelId.get(a.modelId)?.groupKey:void 0):b_(a)?.base}function j_(a,b){var c=c_.get(b);return c?vYc(a,b)?.name??(a.modelId&&!a.isCustom?c.disabledFamiliesByModelId.get(a.modelId)?.displayName:void 0)??a.label:b_(a)?.base??a.label}`
	xgcRepl := `_agFmtModel=(s,o)=>{var r=s==null?"":String(s);if(!r)return r;try{if(typeof window!=="undefined"&&typeof window.__agFormatModelLabel==="function"){var w=window.__agFormatModelLabel(r,o&&typeof o==="object"?o.modelId:o);if(typeof w==="string"&&w)return w}}catch(_){}if(r==="byok-setup-required")return"Configure API Key (BYOK)";if(r==="gemini-pro-orchestrator-hybrid")return"Hybrid Orchestrator";return r.replace(/^prof_[A-Za-z0-9_-]+::/,"").replace(/^(?:agy-byok::)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/,"")||r},` +
		"uYc=(a,b)=>{var c=c_.get(b);if(c)return c=(b=e_(c,a))?c.groupsByKey.get(b.groupKey):void 0,b&&c&&c.byEffort.size>=2?{name:_agFmtModel(c.displayName,a),effort:b.effort}:{name:_agFmtModel(a.label,a)};b=(c=g_(a,b))?b_(a):void 0;return c&&b?{name:_agFmtModel(c.base,a),effort:b.effort}:{name:_agFmtModel(a.label,a)}};\n" +
		`function vYc(a,b){b=(a=(b=c_.get(b))?e_(b,a):void 0)?b?.groupsByKey.get(a.groupKey):void 0;return a&&b?{name:b.displayName,effort:a.effort}:void 0}function i_(a,b){if(!a.isCustom)return(b=c_.get(b))?e_(b,a)?.groupKey??(a.modelId?b.disabledFamiliesByModelId.get(a.modelId)?.groupKey:void 0):b_(a)?.base}function j_(a,b){var c=c_.get(b);return _agFmtModel(c?vYc(a,b)?.name??(a.modelId&&!a.isCustom?c.disabledFamiliesByModelId.get(a.modelId)?.displayName:void 0)??a.label:b_(a)?.base??a.label,a)}`

	fvTarget := `function n_(a){return m_(a?.modelId)}`
	fvRepl := `function n_(a){return m_(a?.modelId||a?.label)}`

	tzdInitTarget := "var {label:ba,tooltipContent:ca,effortLabel:aa,hasEffort:fa,plannerLabel:ka,triggerIconDetails:ja}=(0,H.useMemo)(()=>{var xa=chrome.i18n.getMessage(\"8769321861848199692\");\n" +
		"xa=E?.label??xa;var qa=\"\",oa=\"\",ra=!1,na=\"\",ea=k?.selectedBestOfNModels??[],pa=rvd({selectedModel:E,groups:g,effortIndex:l,hideThinkingEffort:m,isBestOfNEnabled:B,selectedBestOfNCount:ea.length,collapseOrchestrators:F});if(B&&ea.length>0)ea.length>=3?(xa=`${ea.length} models selected`,qa=ea.map(wa=>wa.label).join(\", \")):qa=xa=ea.map(wa=>wa.label).join(\", \");"
	tzdInitRepl := "var {label:ba,tooltipContent:ca,effortLabel:aa,hasEffort:fa,plannerLabel:ka,triggerIconDetails:ja}=(0,H.useMemo)(()=>{var xa=chrome.i18n.getMessage(\"8769321861848199692\");\n" +
		"xa=E?_agFmtModel(E.label,E):xa;var qa=\"\",oa=\"\",ra=!1,na=\"\",ea=k?.selectedBestOfNModels??[],pa=rvd({selectedModel:E,groups:g,effortIndex:l,hideThinkingEffort:m,isBestOfNEnabled:B,selectedBestOfNCount:ea.length,collapseOrchestrators:F});if(B&&ea.length>0)ea.length>=3?(xa=`${ea.length} models selected`,qa=ea.map(wa=>_agFmtModel(wa.label,wa)).join(\", \")):qa=xa=ea.map(wa=>_agFmtModel(wa.label,wa)).join(\", \");"

	szdEgTarget := "if(u.kind===\"effortGroup\"){let aa=u.effective;B=u.effectiveOption;F=u.effortGroup.efforts;return H.createElement(rM,{title:u.effortGroup.base},H.createElement(sM,{selected:u.baseActive,disabled:T,\"data-testid\":\"model-selector-effort-group-row\",\n" +
		"\"data-model-base\":u.effortGroup.base,onDesktopClick:()=>{var fa=u.effortGroup.byEffort.get(aa);fa&&b(fa)}},H.createElement(n2,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:U,\"data-testid\":\"model-selector-effort-group\",\"data-model-base\":u.effortGroup.base,className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-sm text-left\"},\n" +
		`u.effortGroup.base),`
	szdEgRepl := "if(u.kind===\"effortGroup\"){let aa=u.effective;B=u.effectiveOption;F=u.effortGroup.efforts;return H.createElement(rM,{title:_agFmtModel(u.effortGroup.base,B??a)},H.createElement(sM,{selected:u.baseActive,disabled:T,\"data-testid\":\"model-selector-effort-group-row\",\n" +
		"\"data-model-base\":u.effortGroup.base,onDesktopClick:()=>{var fa=u.effortGroup.byEffort.get(aa);fa&&b(fa)}},H.createElement(n2,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:U,\"data-testid\":\"model-selector-effort-group\",\"data-model-base\":u.effortGroup.base,className:\"min-w-0 flex-1 text-sm text-left\",style:{display:\"block\",whiteSpace:\"normal\",overflow:\"visible\",overflowWrap:\"anywhere\",wordBreak:\"break-word\"}},\n" +
		`_agFmtModel(u.effortGroup.base,B??a)),`

	mzdDzdTarget := "H.createElement(Dbe,{title:g,iconDetails:d,reserveIconSlot:f,quotaWarning:M,effortRangeHint:P})),L&&K&&H.createElement(Ibe,{baseTitle:g,effortGroup:I?\nA:void 0,"
	mzdDzdRepl := "H.createElement(Dbe,{title:_agFmtModel(g,F),iconDetails:d,reserveIconSlot:f,quotaWarning:M,effortRangeHint:P})),L&&K&&H.createElement(Ibe,{baseTitle:_agFmtModel(g,F),effortGroup:I?\nA:void 0,"

	if strings.Contains(content, xgcTarget) && strings.Contains(content, fvTarget) &&
		strings.Contains(content, tzdInitTarget) && strings.Contains(content, szdEgTarget) &&
		strings.Contains(content, mzdDzdTarget) {
		content = strings.Replace(content, xgcTarget, xgcRepl, 1)
		content = strings.Replace(content, fvTarget, fvRepl, 1)
		content = strings.Replace(content, tzdInitTarget, tzdInitRepl, 1)
		content = strings.Replace(content, szdEgTarget, szdEgRepl, 1)
		content = strings.Replace(content, mzdDzdTarget, mzdDzdRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: BYOK model display formatter patterns did not match (uYc=%v, n_=%v, tbe=%v, Sbe_eg=%v, Mbe=%v)\n",
			strings.Contains(content, xgcTarget),
			strings.Contains(content, fvTarget),
			strings.Contains(content, tzdInitTarget),
			strings.Contains(content, szdEgTarget),
			strings.Contains(content, mzdDzdTarget),
		)
	}

	if modified && strings.Contains(content, "__agHybridModelsPatch") && strings.Contains(content, "__agCloudRemoteByokFilterPatch") {
		fmt.Println("[web-patch] Successfully patched Hybrid Custom API Key section & Cloud Remote BYOK filter (__agHybridModelsPatch / __agCloudRemoteByokFilterPatch)")
	}
	return content, modified
}

// PatchHybridOrchestrator (14/26) enables Google <-> Custom API Key pairing in Orchestrator
// and exposes window.__agOrchestratorBridge.
func PatchHybridOrchestrator(content string) (string, bool) {
	if strings.Contains(content, "__agHybridOrchestratorPatch") {
		fmt.Println("[web-patch] Hybrid orchestrator patch already present in main.js")
		return content, false
	}

	modified := false

	// 0. Group BYOK ::effort= variants cleanly inside sYc / d_.
	rbTarget := `for(let [r,t]of d)c.byOption.set(t,{groupKey:b,effort:r})}c_.set(a,c);return a}}`
	rbRepl := `for(let [r,t]of d)c.byOption.set(t,{groupKey:b,effort:r})}` +
		`var _eo=["none","minimal","low","medium","high","xhigh","max"],` +
		`_el={none:"Off",minimal:"Minimal",low:"Low",medium:"Medium",high:"High",xhigh:"Extra High",max:"Max"},` +
		`_bm=new Map;` +
		`for(let [mid,opt]of f){var _m=/^(agy-byok::.+?)::effort=(none|minimal|low|medium|high|xhigh|max)$/.exec(mid);if(!_m)continue;var _gk=_m[1],_ef=_m[2],_be=_bm.get(_gk);_be||(_be=new Map,_bm.set(_gk,_be));_be.has(_ef)||_be.set(_ef,[mid,opt])}` +
		`for(let [_gk,_be]of _bm){if(_be.size<2)continue;var _d=new Map,_l=[],_q=new Map;` +
		`for(let _ef of _eo){var _hit=_be.get(_ef);if(!_hit)continue;_d.set(_ef,_hit[1]);_l.push(_ef);_q.set(_ef,_el[_ef]||_ef)}` +
		`if(_d.size<2)continue;var _f0=_d.get(_l[0]),` +
		`_dn=_agFmtModel(_f0?.label||_gk,_f0).replace(/\s*\((Off|None|Minimal|Low|Medium|High|Extra\s*High|XHigh|Max)\)\s*$/i,"").trim()||_gk,` +
		`_de=_d.has("medium")?"medium":_d.has("high")?"high":(_l.find(e=>e!=="none")??_l[0]);` +
		`a.set(_gk,_d);qYc.set(_d,_l);c.groupsByKey.set(_gk,{displayName:_dn,byEffort:_d,labels:_q,defaultEffort:_de});` +
		`c.groupsByDisplayName.set(_dn,c.groupsByDisplayName.has(_dn)?null:_gk);` +
		`for(let [_ef,_hit]of _be){c.byModelId.has(_hit[0])||c.byModelId.set(_hit[0],{groupKey:_gk,effort:_ef});c.byOption.set(_hit[1],{groupKey:_gk,effort:_ef})}}` +
		`c_.set(a,c);return a}}`
	sbTarget := `var d_=(a,b)=>{if(a.length===0)return new Map;if(b&&Object.keys(b).length>0&&(b=sYc(a,b)))return b;`
	sbRepl := `var d_=(a,b)=>{if(a.length===0)return new Map;if(((b&&Object.keys(b).length>0)||a.some(o=>o?.modelId?.includes("::effort=")))&&(b=sYc(a,b||{})))return b;`
	if strings.Contains(content, rbTarget) && strings.Contains(content, sbTarget) {
		content = strings.Replace(content, rbTarget, rbRepl, 1)
		content = strings.Replace(content, sbTarget, sbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: sYc/d_ pattern did not match in main.js")
	}

	// 1. Unlock orchestrator visibility + include all unlocked Google & BYOK models in t_/o_.
	visTarget := `isVisible(a){var b=this.config[a];return b?Fpa(b,this.variantSettings.map(c=>c[a]).filter(c=>c!==void 0),this.env)?.visible===!0:!1}`
	visRepl := `isVisible(a){if(a==="orchestratorModel"||a==="orchestratorExecutorModel")return!0;var b=this.config[a];return b?Fpa(b,this.variantSettings.map(c=>c[a]).filter(c=>c!==void 0),this.env)?.visible===!0:!1}`
	if strings.Contains(content, visTarget) {
		content = strings.Replace(content, visTarget, visRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: isVisible pattern did not match in main.js")
	}

	xwTarget := `function o_(a,b,c=s_){var d=f=>(f.modelId?yYc.exec(f.modelId)?.[1]:void 0)??b_(f)?.effort??"";for(let f of b==="orchestrator"?c.orchestrators:c.executors)if(b=a.filter(g=>g.modelId!==void 0&&g.modelId.replace(yYc,"")===f),b.length>0)return b.find(g=>d(g)==="high")??b.reduce((g,h)=>BYc.indexOf(d(h))>BYc.indexOf(d(g))?h:g)}`
	xwRepl := `function o_(a,b,c=s_){var d=f=>(f.modelId?yYc.exec(f.modelId)?.[1]:void 0)??b_(f)?.effort??"",_pb=l=>l.find(g=>d(g)==="high")??l.find(g=>d(g)==="medium")??l.reduce((g,h)=>BYc.indexOf(d(h))>BYc.indexOf(d(g))?h:g);for(let f of b==="orchestrator"?c.orchestrators:c.executors)if(b=a.filter(g=>g.modelId!==void 0&&g.modelId.replace(yYc,"")===f),b.length>0)return b.find(g=>d(g)==="high")??b.reduce((g,h)=>BYc.indexOf(d(h))>BYc.indexOf(d(g))?h:g);var _go=a.filter(g=>g&&g.modelId&&g.modelId.indexOf("agy-byok::")!==0);return _go.length>0?_pb(_go):(a.length>0?_pb(a):void 0)}`
	zwTarget := `function t_(a,b,c=s_){var d=new Set(b==="orchestrator"?c.orchestrators:c.executors);return a.filter(f=>!f.disabled&&!f.isCustom&&f.value!==J.Model.UNSPECIFIED&&!n_(f)&&f.modelId!==void 0&&d.has(f.modelId.replace(yYc,"")))}`
	zwRepl := `function t_(a,b,c=s_){/*__agHybridOrchestratorPatch*/var d=new Set(b==="orchestrator"?c.orchestrators:c.executors),_isB=f=>f.modelId.indexOf("agy-byok::")===0,_ok=a.filter(f=>!f.disabled&&f.value!==J.Model.UNSPECIFIED&&!n_(f)&&f.modelId!==void 0&&(_isB(f)||!f.isCustom)),_gm=[],_ge=[],_bm=[];for(let f of _ok){if(_isB(f))_bm.push(f);else if(d.size===0||d.has(f.modelId.replace(yYc,"")))_gm.push(f);else _ge.push(f)}return[..._gm,..._ge,..._bm]}`
	if strings.Contains(content, xwTarget) && strings.Contains(content, zwTarget) {
		content = strings.Replace(content, xwTarget, xwRepl, 1)
		content = strings.Replace(content, zwTarget, zwRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: o_/t_ pattern did not match in main.js")
	}

	// 2. Separate Google Account vs Custom API Key rows in Avd (old LHc).
	xbTarget := "var Avd=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l})=>{var m=wQb();(0,H.useContext)(vvd);var n=u=>{if(l!==void 0)a:switch(u){case \"default\":break a;case \"model\":break a;case \"effort_level\":break a;default:throw Error(`Unhandled orchestrator option kind: ${u}`);}},p=u=>u?f_(u,b)??g_(u,b)?.base:void 0,q=p(c),r=p(d),t=(0,H.useMemo)(()=>a.some(u=>u.kind===\"model\"?Bud(u.option.iconDetails):!!m2(...Array.from(u.group.byEffort.values(),\n" +
		"v=>v.iconDetails))),[a]);return H.createElement(H.Fragment,null,g&&H.createElement(H.Fragment,null,H.createElement(kM,{\"data-testid\":\"orchestrator-picker-default\",selected:g.selected,className:t?\"gap-1.5!\":void 0,onClick:u=>{n(\"default\",u.currentTarget);g.onPick();m()}},H.createElement(n2,{iconDetails:void 0,reserveSlot:t}),H.createElement(\"span\",{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"\"Default (Gemini Pro)\")),a.length>0&&H.createElement(oM,null)),a.map(u=>{if(u.kind===\"model\"||k){var v=u.kind===\"family\"&&d!==void 0&&r===u.groupKey;let z=u.kind===\"family\"?v?d:u.group.byEffort.get(h_(b,k?void 0:c,u.groupKey)??u.group.efforts[0])??u.group.byEffort.get(u.group.efforts[0]):u.option;if(!z)return null;v=u.kind===\"family\"?u.groupKey:u.option.value;var x=u.kind===\"family\"?u.group.base:k?zYc(u.option,b,!0):u.option.label;let B=u.kind===\"family\"?q===u.groupKey:u.option.value===c?.value;u=\n" +
		"u.kind===\"family\"?m2(B?c?.iconDetails:void 0,z.iconDetails,...Array.from(u.group.byEffort.values(),D=>D.iconDetails)):m2(u.option.iconDetails);return H.createElement(kM,{key:v,\"data-testid\":\"orchestrator-picker-row\",\"data-model-label\":x,selected:B,className:t?\"gap-1.5!\":void 0,onClick:D=>{n(\"model\",D.currentTarget);f(z);m()}},H.createElement(n2,{iconDetails:u,reserveSlot:t}),H.createElement(\"span\",{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"x))}var y=u.group;u=u.groupKey;v=q===u;var A=h_(b,c,u)??y.efforts[0];x=y.byEffort.get(A);x=m2(x?.iconDetails,...Array.from(y.byEffort.values(),z=>z.iconDetails));var C=z=>{var B=y.byEffort.get(z);return B?k_(z,b,B):z};return H.createElement(rM,{key:u,title:y.base},H.createElement(sM,{selected:v,\"data-testid\":\"orchestrator-picker-row\",\"data-model-base\":y.base,onDesktopClick:()=>{var z=y.byEffort.get(A);z&&(n(\"model\"),f(z),m())}},H.createElement(n2,{iconDetails:x,reserveSlot:t}),H.createElement(\"span\",\n" +
		"{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-left\"},y.base),H.createElement(\"span\",{className:\"shrink-0 opacity-70 supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},C(A))),H.createElement(jM,{side:\"right\",\n" +
		"align:\"start\",collisionBoundary:h,className:\"min-w-40\"},H.createElement(mM,{value:v?A:\"\",onValueChange:z=>{if(z=y.byEffort.get(z))n(\"effort_level\"),f(z),m()}},y.efforts.map(z=>H.createElement(nM,{key:z,value:z},H.createElement(\"span\",{\"data-testid\":\"orchestrator-picker-effort\",\"data-effort\":z},C(z)))))))}))};"

	xbRepl := "var Avd=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>{var m=wQb();(0,H.useContext)(vvd);var n=u=>{if(l!==void 0)a:switch(u){case \"default\":break a;case \"model\":break a;case \"effort_level\":break a;default:throw Error(`Unhandled orchestrator option kind: ${u}`);}},p=u=>u?f_(u,b)??g_(u,b)?.base:void 0,q=p(c),r=p(d),t=(0,H.useMemo)(()=>a.some(u=>u.kind===\"model\"?Bud(u.option.iconDetails):!!m2(...Array.from(u.group.byEffort.values(),v=>v.iconDetails))),[a])," +
		`_agDl=o=>_agFmtModel(o),` +
		`_agCl={display:"block",whiteSpace:"normal",overflow:"visible",overflowWrap:"anywhere",wordBreak:"break-word"},` +
		`_hideByok=!!(_hm&&!_hm.enabled),_showHyb=!!(_hm&&_hm.enabled),_cloudBlk=!!(_hm&&_hm.isCloudRemote),` +
		`_hp=_showHyb?p(_hm.plannerOpt):void 0,_hpVal=_showHyb?_hm.plannerOpt?.value:void 0,` +
		`_he=_showHyb?(_hm.executorGroupKey??p(_hm.executorOpt)):void 0,_heVal=_showHyb?_hm.executorOpt?.value:void 0,` +
		`_roleTag=(isP,isE)=>isP||isE?H.createElement("span",{className:"shrink-0 text-[10px] font-semibold px-1.5 py-0.5 rounded-full "+(isP?"bg-blue-500/15 text-blue-600 dark:text-blue-400":"bg-emerald-500/15 text-emerald-600 dark:text-emerald-400")},isP&&isE?"Plan+Exec":(isP?"Planner":"Executor")):null,` +
		`_isB=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("o") +
		`)),` +
		`_isBR=u=>u.kind==="model"?_isB(u.option):[...u.group.byEffort.values()].some(_isB),` +
		`_gR=[],_bR=[];a.forEach(u=>{(_isBR(u)?_bR:_gR).push(u)});var _showB=!(_hideByok&&_gR.length>0);` +
		`var _rr=u=>{if(u.kind==="model"||k){var v=u.kind==="family"&&d!==void 0&&r===u.groupKey;let z=u.kind==="family"?v?d:u.group.byEffort.get(h_(b,k?void 0:c,u.groupKey)??u.group.efforts[0])??u.group.byEffort.get(u.group.efforts[0]):u.option;if(!z)return null;v=u.kind==="family"?u.groupKey:u.option.value;var x=u.kind==="family"?u.group.base:k?zYc(u.option,b,!0):u.option.label;let _isFam=u.kind==="family",B=_isFam?q===u.groupKey:u.option.value===c?.value;u=u.kind==="family"?m2(B?c?.iconDetails:void 0,z.iconDetails,...Array.from(u.group.byEffort.values(),D=>D.iconDetails)):m2(u.option.iconDetails);let _ib=_isB(z),_cb=_cloudBlk&&_ib,_isP=_showHyb&&(_isFam?_hp===v:z.value===_hpVal),_isE=_showHyb&&(_isFam?_he===v:z.value===_heVal),_rt=_roleTag(_isP,_isE),_cn=[(t?"gap-1.5!":""),((_ib||_rt)?"justify-between gap-2":"")].filter(Boolean).join(" ")||void 0;return H.createElement(kM,{key:v,"data-testid":"orchestrator-picker-row","data-model-label":x,selected:B,disabled:_cb,className:_cn,onClick:D=>{if(_cb)return;n("model",D.currentTarget);f(z);m()}},H.createElement("span",{className:"flex items-center gap-1.5 min-w-0 flex-1"},H.createElement(n2,{iconDetails:u,reserveSlot:t}),H.createElement("span",{className:"min-w-0 flex-1",style:_agCl,title:x},_agDl(x))),(_ib||_rt)&&H.createElement("span",{className:"shrink-0 inline-flex items-center gap-1"},_rt,_ib&&H.createElement("span",{className:"text-[10px] px-1 rounded border opacity-65"},_cb?"Local / Desktop only":"API Key")))}var y=u.group,_cbFam=_cloudBlk&&_isBR(u);u=u.groupKey;v=q===u;var A=h_(b,c,u)??y.efforts[0];x=y.byEffort.get(A);x=m2(x?.iconDetails,...Array.from(y.byEffort.values(),z=>z.iconDetails));var C=z=>{var B=y.byEffort.get(z);return B?k_(z,b,B):z},_isP=_showHyb&&_hp===u,_isE=_showHyb&&_he===u,_rt=_roleTag(_isP,_isE);return H.createElement(rM,{key:u,title:y.base},H.createElement(sM,{selected:v,disabled:_cbFam,"data-testid":"orchestrator-picker-row","data-model-base":y.base,onDesktopClick:()=>{if(_cbFam)return;var z=y.byEffort.get(A);z&&(n("model"),f(z),m())}},H.createElement(n2,{iconDetails:x,reserveSlot:t}),H.createElement("span",{className:"min-w-0 flex-1 text-left",style:_agCl,title:y.base},_agDl(y.base)),H.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-70"},_cbFam?"Local / Desktop only":C(A)),_rt),H.createElement(jM,{side:"right",align:"start",collisionBoundary:h,className:"min-w-40"},H.createElement(mM,{value:v?A:"",onValueChange:z=>{if(_cbFam)return;if(z=y.byEffort.get(z))n("effort_level"),f(z),m()}},y.efforts.map(z=>H.createElement(nM,{key:z,value:z},H.createElement("span",{"data-testid":"orchestrator-picker-effort","data-effort":z},C(z)))))))};` +
		`return H.createElement(H.Fragment,null,` +
		`_showHyb&&H.createElement("div",{className:"mx-1.5 my-1 px-2 py-1.5 rounded-md border text-[11px] leading-tight bg-emerald-500/10 border-emerald-500/30"},H.createElement("div",{className:"flex items-center justify-between gap-2 font-semibold"},H.createElement("span",null,"Hybrid Orchestrator"),H.createElement("span",{className:"text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/20 text-emerald-600 dark:text-emerald-400"},"ON")),H.createElement("div",{className:"opacity-80 truncate mt-0.5"},"Planner: ",_hm.plannerLabel),H.createElement("div",{className:"opacity-80 truncate"},"Executor: ",_hm.executorLabel)),` +
		`g&&H.createElement(H.Fragment,null,H.createElement(kM,{"data-testid":"orchestrator-picker-default",selected:g.selected,className:t?"gap-1.5!":void 0,onClick:u=>{n("default",u.currentTarget);g.onPick();m()}},H.createElement(n2,{iconDetails:void 0,reserveSlot:t}),H.createElement("span",{className:"truncate"},"Default (Gemini Pro)")),(_gR.length>0||(_showB&&_bR.length>0))&&H.createElement(oM,null)),` +
		`(_showB&&_bR.length>0)?H.createElement(H.Fragment,null,_gR.length>0&&H.createElement("div",{className:"px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground"},"Google Account"),_gR.map(_rr),_gR.length>0&&H.createElement(oM,null),H.createElement("div",{className:"px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground"},_cloudBlk?"Custom API Key (Local / Desktop only)":"Custom API Key"),_bR.map(_rr)):_gR.map(_rr))};`

	if strings.Contains(content, xbTarget) {
		content = strings.Replace(content, xbTarget, xbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Avd pattern did not match in main.js")
	}

	// 3. Expose live window.__agOrchestratorBridge from zvd (old KHc), preserving v2.42.0 IYc gateway catalog & nqd 5s auto-refresh.
	wbTarget := "zvd=a=>{var b=a.setSelectedModel,c=qk(),d=c.get(\"inputComponent\");c=c.get(\"models\");var f=a.hidePlanAndUsage===!0,g=a.hideHeaderRefresh===!0,h=!f&&d?.showModelUsage===!0,k=c?.hideThinkingEffort===!0;d=\n" +
		"c?.enableModelModePresets===!0;var l=(0,H.useMemo)(()=>a.customModels??[],[a.customModels]),m=(0,H.useMemo)(()=>a.bestOfNConfig??{isBestOfNEnabled:!1,setIsBestOfNEnabled:()=>{},selectedBestOfNModels:[],setSelectedBestOfNModels:()=>{}},[a.bestOfNConfig]),n=m.isBestOfNEnabled,{serverConfig:p,isModePresetsActive:q}=cvd({enableModelModePresets:d,disableModePresets:a.disableModePresets===!0,isBestOfNEnabled:n,userStatus:a.userStatus}),r=kvd(a.modelSorts),t=a.groupedModels??a.userStatus?.cascadeModelConfigData?.groupedModels,\n" +
		"u=(0,H.useMemo)(()=>d_(a.modelOptions,t),[a.modelOptions,t]),v=mvd(a.orchestratorPick),x=IYc(v,a.userStatus),y=(0,H.useMemo)(()=>v?t_(a.modelOptions,\"orchestrator\",x):tvd,[v,a.modelOptions,x]),A=(0,H.useMemo)(()=>v?t_(a.modelOptions,\"executor\",x):tvd,[v,a.modelOptions,x]),C=!q&&y.length>0,z=(0,H.useMemo)(()=>o_(y,\"orchestrator\",x),[y,x]),B=(0,H.useMemo)(()=>y.length>0?d_(y,t):svd,[y,t]),D=(0,H.useMemo)(()=>n?r:r.map(K=>{if(k)var L=wYc(K.options,u);else{var N=K.options;L=c_.has(u);let P=new Set,Q=\n" +
		"[];for(let R of N){N=f_(R,u);let S=N!==void 0?u.get(N):void 0;N===void 0||!S||S.size<2?Q.push(R):P.has(N)||(P.add(N),Q.push(L&&R.disabled?S.values().next().value??R:R))}L=Q}return{...K,options:C?DYc(L):L}}),[r,u,k,C,n]),E=a.supportsCustomModels??!1,F=a.showCustomModelHeader??!1,G=(0,H.useMemo)(()=>D.some(K=>K.options.some(L=>!!qvd({model:L,selectedModel:a.selectedModel,effortIndex:u,hideThinkingEffort:k,isBestOfNEnabled:n,collapseOrchestrators:C}).iconDetails))||F&&l.some(K=>Bud(K.iconDetails)),[D,\n" +
		"n,C,u,k,a.selectedModel,F,l]),I=a.isModelListLoading??!1,M=nqd({enabled:a.open&&!g&&!I,refresh:a.refreshModels});d=(0,H.useMemo)(()=>({groups:D,modelOptions:a.modelOptions,selectedModel:a.selectedModel,setSelectedModel:b,effortIndex:u,hideThinkingEffort:k,orchestratorPlanners:y,orchestratorExecutors:A,orchestratorPlannerIndex:B,orchestratorDefaultPlanner:z,orchestratorPick:a.orchestratorPick,hasModelIcons:G,contextWindow:a.contextWindow,open:a.open,setIsOpen:a.setIsOpen,refreshModels:M,userStatus:a.userStatus,\n" +
		"customModels:l,onAddCustomModel:a.onAddCustomModel,onEditCustomModel:a.onEditCustomModel,supportsCustomModels:E,showCustomModelHeader:F,isModelListLoading:I,emptyMessage:a.emptyMessage,hidePlanAndUsage:f,hideHeaderRefresh:g,bestOfNConfig:m,showModelQuota:h,isModePresetsActive:q}),[D,a.modelOptions,a.selectedModel,b,u,k,y,A,B,z,a.orchestratorPick,G,a.contextWindow,a.open,a.setIsOpen,M,a.userStatus,l,a.onAddCustomModel,a.onEditCustomModel,E,F,I,a.emptyMessage,f,g,m,h,q]);return H.createElement(ivd,\n" +
		`{isModePresetsActive:q,showModelQuota:h,open:a.open,isModelListLoading:I,serverConfig:p,selectedModel:a.selectedModel,modelOptions:a.modelOptions,customModels:l,groups:D,effortIndex:u,setSelectedModel:b},H.createElement(uvd.Provider,{value:d},a.children))};`

	wbRepl := "zvd=a=>{var b=a.setSelectedModel,c=qk(),d=c.get(\"inputComponent\");c=c.get(\"models\");var f=a.hidePlanAndUsage===!0,g=a.hideHeaderRefresh===!0,h=!f&&d?.showModelUsage===!0,k=c?.hideThinkingEffort===!0;d=\n" +
		"c?.enableModelModePresets===!0;var l=(0,H.useMemo)(()=>a.customModels??[],[a.customModels]),m=(0,H.useMemo)(()=>a.bestOfNConfig??{isBestOfNEnabled:!1,setIsBestOfNEnabled:()=>{},selectedBestOfNModels:[],setSelectedBestOfNModels:()=>{}},[a.bestOfNConfig]),n=m.isBestOfNEnabled,{serverConfig:p,isModePresetsActive:q}=cvd({enableModelModePresets:d,disableModePresets:a.disableModePresets===!0,isBestOfNEnabled:n,userStatus:a.userStatus}),r=kvd(a.modelSorts),t=a.groupedModels??a.userStatus?.cascadeModelConfigData?.groupedModels,\n" +
		`u=(0,H.useMemo)(()=>d_(a.modelOptions,t),[a.modelOptions,t]),v=mvd(a.orchestratorPick),x=IYc(v,a.userStatus),y=(0,H.useMemo)(()=>v?t_(a.modelOptions,"orchestrator",x):tvd,[v,a.modelOptions,x]),A=(0,H.useMemo)(()=>v?t_(a.modelOptions,"executor",x):tvd,[v,a.modelOptions,x]),C=!q&&y.length>0,z=(0,H.useMemo)(()=>o_(y,"orchestrator",x),[y,x]),B=(0,H.useMemo)(()=>y.length>0?d_(y,t):svd,[y,t]),` +
		`[_agHybTick,_setAgHybTick]=(0,H.useState)(0),` +
		`_agMl=(0,H.useContext)(Jl),_agPVal=Ml("orchestratorModel",!0)??J.Model.UNSPECIFIED,_agEVal=Ml("orchestratorExecutorModel",!0)??J.Model.UNSPECIFIED,` +
		`_agPlanners=(y&&y.length>0)?y:(a.modelOptions||[]).filter(o=>!o.disabled&&o.value!==J.Model.UNSPECIFIED&&!n_(o)&&o.modelId),` +
		`_agExecutors=(A&&A.length>0)?A:_agPlanners,_agOrchOpt=AYc(a.modelOptions||[]),` +
		`_agEffP=(_agPVal!==J.Model.UNSPECIFIED?_agPlanners.find(o=>o.value===_agPVal):void 0)||z||_agPlanners[0],` +
		`_agEffE=(_agEVal!==J.Model.UNSPECIFIED?_agExecutors.find(o=>o.value===_agEVal):void 0)||o_(_agExecutors,"executor",x)||_agExecutors[0],` +
		`_agHybCfg=(()=>{try{var _r=localStorage.getItem("agy_hybrid_orchestrator_v1");return _r?JSON.parse(_r):null}catch(_){return null}})(),` +
		`_agIsBOpt=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("o") +
		`)),` +
		`_agHybOn=(_agHybCfg&&typeof _agHybCfg.enabled==="boolean")?_agHybCfg.enabled:((_agPVal!==J.Model.UNSPECIFIED&&_agIsBOpt(_agEffP))||(_agEVal!==J.Model.UNSPECIFIED&&_agIsBOpt(_agEffE))),` +
		`_agOrchOpt=(function(){if(_agHybOn){var _ho=(a.modelOptions||[]).find(o=>!o.disabled&&n_(o)&&(o.modelId==="gemini-pro-orchestrator-hybrid"||o.tagTitle==="Hybrid"||o.value===2650));if(_ho&&!(a.isCloudRemote&&(_ho.modelId==="gemini-pro-orchestrator-hybrid"||_ho.tagTitle==="Hybrid"||_ho.value===2650)))return _ho}return _agOrchOpt})(),` +
		"D=(0,H.useMemo)(()=>n?r:r.map(K=>{if(k)var L=wYc(K.options,u);else{var N=K.options;L=c_.has(u);let P=new Set,Q=\n" +
		"[];for(let R of N){N=f_(R,u);let S=N!==void 0?u.get(N):void 0;N===void 0||!S||S.size<2?Q.push(R):P.has(N)||(P.add(N),Q.push(L&&R.disabled?S.values().next().value??R:R))}L=Q}return{...K,options:C?DYc(L):L}}),[r,u,k,C,n]),E=a.supportsCustomModels??!1,F=a.showCustomModelHeader??!1,G=(0,H.useMemo)(()=>D.some(K=>K.options.some(L=>!!qvd({model:L,selectedModel:a.selectedModel,effortIndex:u,hideThinkingEffort:k,isBestOfNEnabled:n,collapseOrchestrators:C}).iconDetails))||F&&l.some(K=>Bud(K.iconDetails)),[D,\n" +
		`n,C,u,k,a.selectedModel,F,l]),I=a.isModelListLoading??!1,M=nqd({enabled:a.open&&!g&&!I,refresh:a.refreshModels});` +
		`(0,H.useEffect)(()=>{var _h=()=>_setAgHybTick(K=>K+1);window.addEventListener("agy:hybrid-orch-changed",_h);return()=>window.removeEventListener("agy:hybrid-orch-changed",_h)},[]);` +
		`(0,H.useEffect)(()=>{var _br={getState:()=>{var _byokOnly=typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,fmt=o=>{var _gk=f_(o,u)||"",_tw=g_(o,u),_vb=uYc(o,u),_ef=_vb&&_vb.effort?_vb.effort:"",_efL=_ef?k_(_ef,u,o):"",_def=_gk?(h_(u,void 0,_gk)||""):"",_rawLbl=o.label||o.modelId||String(o.value),_fmtLbl=_agFmtModel(_rawLbl,o),_isB=!!((o.modelId&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.modelId)))||(o.label&&/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.label))||_agIsBOpt(o)||_byokOnly);return{value:o.value,modelId:o.modelId||"",label:_fmtLbl,isByok:_isB,tagTitle:o.tagTitle||"",disabled:!!o.disabled,groupKey:_gk,baseName:_tw?_agFmtModel(_tw.base,o):(_vb?_vb.name:_fmtLbl),effort:_ef,effortLabel:_efL,defaultEffort:_def}};return{available:!!_agOrchOpt,isCloudRemote:!!a.isCloudRemote,isOrchestratorSelected:!!n_(a.selectedModel),hybridEnabled:!!_agHybOn,savedHybrid:_agHybCfg,selectedModelLabel:a.selectedModel?_agFmtModel(a.selectedModel.label,a.selectedModel):"",selectedModelId:a.selectedModel?.modelId||"",orchestratorOption:_agOrchOpt?fmt(_agOrchOpt):null,plannerValue:_agPVal,executorValue:_agEVal,effectivePlanner:_agEffP?fmt(_agEffP):null,effectiveExecutor:_agEffE?fmt(_agEffE):null,planners:_agPlanners.map(fmt),executors:_agExecutors.map(fmt)}},` +
		`setModels:async(pv,ev)=>{var st=_agMl?.getState?.();if(!st)return!1;pv=typeof pv==="number"?pv:J.Model.UNSPECIFIED;ev=typeof ev==="number"?ev:J.Model.UNSPECIFIED;if(typeof st.setPrefValues==="function"){await st.setPrefValues({orchestratorModel:pv,orchestratorExecutorModel:ev});return!0}if(typeof st.setPrefValue==="function"){await st.setPrefValue("orchestratorModel",pv);await st.setPrefValue("orchestratorExecutorModel",ev);return!0}return!1},` +
		`setDefault:async()=>{var st=_agMl?.getState?.();if(!st)return!1;if(typeof st.setPrefValues==="function"){await st.setPrefValues({orchestratorModel:J.Model.UNSPECIFIED,orchestratorExecutorModel:J.Model.UNSPECIFIED});return!0}if(typeof st.setPrefValue==="function"){await st.setPrefValue("orchestratorModel",J.Model.UNSPECIFIED);await st.setPrefValue("orchestratorExecutorModel",J.Model.UNSPECIFIED);return!0}return!1},` +
		`selectOrchestrator:()=>{if(_agOrchOpt&&!(a.isCloudRemote&&(_agOrchOpt.modelId==="gemini-pro-orchestrator-hybrid"||_agOrchOpt.tagTitle==="Hybrid"||_agOrchOpt.value===2650))&&typeof b==="function"){if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=(Number(window.__agSuppressModelSelectFocus)||0)+1;try{b(_agOrchOpt)}finally{if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=Math.max(0,(Number(window.__agSuppressModelSelectFocus)||1)-1)}try{a.orchestratorPick?.select?.(J.Model.UNSPECIFIED)}catch(_){}return!0}return!1},` +
		`setHybridEnabled:async(en,pv,ev)=>{var cur=null;try{var r0=localStorage.getItem("agy_hybrid_orchestrator_v1");cur=r0?JSON.parse(r0):null}catch(_){}var ok=!1;if(en){var np=typeof pv==="number"?pv:(_agPVal!==J.Model.UNSPECIFIED?_agPVal:(cur&&typeof cur.plannerValue==="number"?cur.plannerValue:0));var ne=typeof ev==="number"?ev:(_agEVal!==J.Model.UNSPECIFIED?_agEVal:(cur&&typeof cur.executorValue==="number"?cur.executorValue:0));try{localStorage.setItem("agy_hybrid_orchestrator_v1",JSON.stringify({enabled:!0,plannerValue:np,executorValue:ne}))}catch(_){}ok=await _br.setModels(np,ne);_br.selectOrchestrator()}else{var sp=_agPVal!==J.Model.UNSPECIFIED?_agPVal:(cur&&typeof cur.plannerValue==="number"?cur.plannerValue:0);var se=_agEVal!==J.Model.UNSPECIFIED?_agEVal:(cur&&typeof cur.executorValue==="number"?cur.executorValue:0);try{localStorage.setItem("agy_hybrid_orchestrator_v1",JSON.stringify({enabled:!1,plannerValue:sp,executorValue:se}))}catch(_){}ok=await _br.setDefault();if(n_(a.selectedModel)&&(a.selectedModel.modelId==="gemini-pro-orchestrator-hybrid"||a.selectedModel.tagTitle==="Hybrid")&&typeof b==="function"){var _gf=_agPlanners.find(o=>!_agIsBOpt(o))||_agPlanners[0];if(_gf){if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=(Number(window.__agSuppressModelSelectFocus)||0)+1;try{b(_gf)}finally{if(typeof window!=="undefined")window.__agSuppressModelSelectFocus=Math.max(0,(Number(window.__agSuppressModelSelectFocus)||1)-1)}}}}try{window.dispatchEvent(new CustomEvent("agy:hybrid-orch-changed"))}catch(_){}return ok}};window.__agOrchestratorBridge=_br;` +
		`try{if(!window.__agHybReplayDone){var _pc0=localStorage.getItem("agy_hybrid_orchestrator_v1"),_pc=_pc0?JSON.parse(_pc0):null;if(_pc&&_pc.enabled===!0&&_agPVal===J.Model.UNSPECIFIED&&_agEVal===J.Model.UNSPECIFIED){var _pp=typeof _pc.plannerValue==="number"?_pc.plannerValue:0,_pe=typeof _pc.executorValue==="number"?_pc.executorValue:0;if(_pp||_pe){window.__agHybReplayDone=!0;Promise.resolve(_br.setModels(_pp,_pe)).then(function(_ok){if(!_ok)return;try{window.dispatchEvent(new CustomEvent("agy:hybrid-orch-changed"))}catch(_){}},function(){})}}}}catch(_){}` +
		`try{window.dispatchEvent(new CustomEvent("agy:orchestrator-bridge-ready"))}catch(_){}return()=>{if(window.__agOrchestratorBridge===_br)delete window.__agOrchestratorBridge}},[a.selectedModel,a.isCloudRemote,_agOrchOpt,_agPVal,_agEVal,_agPlanners,_agExecutors,_agEffP,_agEffE,_agHybOn,z,x,_agMl,b,u,_agHybTick]);` +
		"d=(0,H.useMemo)(()=>({isCloudRemote:!!a.isCloudRemote,groups:D,modelOptions:a.modelOptions,selectedModel:a.selectedModel,setSelectedModel:b,effortIndex:u,hideThinkingEffort:k,orchestratorPlanners:y,orchestratorExecutors:A,orchestratorPlannerIndex:B,orchestratorDefaultPlanner:z,orchestratorExecutorValue:_agEVal,orchestratorExecutorOpt:_agEffE,hybridOrchEnabled:!!_agHybOn,orchestratorPick:a.orchestratorPick,hasModelIcons:G,contextWindow:a.contextWindow,open:a.open,setIsOpen:a.setIsOpen,refreshModels:M,userStatus:a.userStatus,\n" +
		"customModels:l,onAddCustomModel:a.onAddCustomModel,onEditCustomModel:a.onEditCustomModel,supportsCustomModels:E,showCustomModelHeader:F,isModelListLoading:I,emptyMessage:a.emptyMessage,hidePlanAndUsage:f,hideHeaderRefresh:g,bestOfNConfig:m,showModelQuota:h,isModePresetsActive:q}),[a.isCloudRemote,D,a.modelOptions,a.selectedModel,b,u,k,y,A,B,z,_agEVal,_agEffE,_agHybOn,a.orchestratorPick,G,a.contextWindow,a.open,a.setIsOpen,M,a.userStatus,l,a.onAddCustomModel,a.onEditCustomModel,E,F,I,a.emptyMessage,f,g,m,h,q]);return H.createElement(ivd,\n" +
		`{isModePresetsActive:q,showModelQuota:h,open:a.open,isModelListLoading:I,serverConfig:p,selectedModel:a.selectedModel,modelOptions:a.modelOptions,customModels:l,groups:D,effortIndex:u,setSelectedModel:b},H.createElement(uvd.Provider,{value:d},a.children))};`

	if strings.Contains(content, wbTarget) {
		content = strings.Replace(content, wbTarget, wbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: zvd pattern did not match in main.js")
	}

	// 3a2. tbe quota indicator uses effective Hybrid planner/executor options.
	qqdQuotaTarget := `V=y&&I?qbe(P,P?j_(P,l):void 0,z):void 0,Y=I?y?V&&V.remainingFraction<=` + "\n" +
		`0?ZO(P,Q?.useAICredits??!1,Q?.availableCredits,Q?.minimumCreditAmountForUsage,R,V):void 0:ZO(P,Q?.useAICredits??!1,Q?.availableCredits,Q?.minimumCreditAmountForUsage,R):void 0,` +
		`W=I&&(y?V!==void 0&&V.remainingFraction<=0:!!Y);Y=W?Y:void 0;` +
		`I=I&&(y?!W&&V!==void 0&&V.remainingFraction<.25:` +
		`P?.quotaInfo!=void 0&&P.quotaInfo.remainingFraction>0&&P.quotaInfo.remainingFraction<.2);`

	qqdQuotaRepl := `_agQS=P;if(_agHybOn&&G){var _agIsB=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)` +
		`||(typeof o.value==="number"&&o.value>=2500&&o.value<=2650))),` +
		`_agP=n.find(ma=>ma.value===L)??r,_agQ=[_agP,_agExecOpt].filter(Boolean);` +
		`if(_agQ.length){var _agG=_agQ.find(o=>!_agIsB(o));_agQS=_agG||_agQ[0]||P}}` +
		`var V=y&&I?qbe(_agQS,_agQS?j_(_agQS,l):void 0,z):void 0,Y=I?y?V&&V.remainingFraction<=` + "\n" +
		`0?ZO(_agQS,Q?.useAICredits??!1,Q?.availableCredits,Q?.minimumCreditAmountForUsage,R,V):void 0:ZO(_agQS,Q?.useAICredits??!1,Q?.availableCredits,Q?.minimumCreditAmountForUsage,R):void 0,` +
		`W=I&&(y?V!==void 0&&V.remainingFraction<=0:!!Y);Y=W?Y:void 0;` +
		`I=I&&(y?!W&&V!==void 0&&V.remainingFraction<.25:` +
		`_agQS?.quotaInfo!=void 0&&_agQS.quotaInfo.remainingFraction>0&&_agQS.quotaInfo.remainingFraction<.2);`

	if strings.Contains(content, qqdQuotaTarget) {
		content = strings.Replace(content, qqdQuotaTarget, qqdQuotaRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: tbe hybrid quota pattern did not match (target=%q)\n", qqdQuotaTarget[:minInt(80, len(qqdQuotaTarget))])
	}

	// 3a3. Composer send-guard (Ecb) evaluates effective Hybrid planner/executor pair.
	pwdPrefTarget := `Ka=Nl(mj.USE_AI_CREDITS),Ia=N.get("currentWorkspace")?.workspaceUri,`
	pwdPrefRepl := `Ka=Nl(mj.USE_AI_CREDITS),` +
		`_agPm=Ml(mj.ORCHESTRATOR_MODEL,!0)??0,_agEm=Ml(mj.ORCHESTRATOR_EXECUTOR_MODEL,!0)??0,_agMo=Fl(JB),` +
		`Ia=N.get("currentWorkspace")?.workspaceUri,`
	pwdWkeTarget := `Ecb=(0,H.useMemo)(()=>q&&(dg||r)?!0:!(Ica?J9b(Ica,Da===void 0?pa.useAICredits:Ka,pa.availableCredits,pa.minimumCreditAmountForUsage):void 0)?.code,[q,dg,r,Ica,Da,Ka,pa.useAICredits,pa.availableCredits,pa.minimumCreditAmountForUsage])`
	pwdWkeRepl := `Ecb=(0,H.useMemo)(()=>{if(q&&(dg||r))return!0;try{var _hc=null;` +
		`try{var _r=localStorage.getItem("agy_hybrid_orchestrator_v1");_hc=_r?JSON.parse(_r):null}catch(_){}` +
		`var _byokOnly=typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isB=v=>typeof v==="number"&&v>=2500&&v<=2650,` +
		`_isBO=o=>!!(o&&(_byokOnly||(typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.modelId)))||_isB(o.value))),` +
		`_hv=(_hc&&typeof _hc.enabled==="boolean")?_hc.enabled:((_agPm!==0&&_isB(_agPm))||(_agEm!==0&&_isB(_agEm))),` +
		`_pm=_agPm!==0?_agPm:((typeof tc?.planModel==="number"&&tc.planModel!==Ba?.value)?tc.planModel:0),` +
		`_em=_agEm!==0?_agEm:((typeof tc?.executionModel==="number")?tc.executionModel:_pm);` +
		`if(_hv&&n_(Ba)){` +
		`var _mo=Array.isArray(_agMo)?_agMo:[],` +
		`_pO=_pm?_mo.find(o=>o&&o.value===_pm):void 0,` +
		`_eO=_em?_mo.find(o=>o&&o.value===_em):void 0,` +
		`_pB=(_pm!==0&&_isB(_pm))||_isBO(_pO),` +
		`_eB=(_em!==0&&_isB(_em))||_isBO(_eO);` +
		`if(_pB&&_eB)return!0;` +
		`var _gOpts=[_pO,_eO].filter(o=>o&&!_isBO(o)&&!n_(o));` +
		`if(_gOpts.length>0)return _gOpts.every(o=>!J9b(o,Da===void 0?pa.useAICredits:Ka,pa.availableCredits,pa.minimumCreditAmountForUsage)?.code);` +
		`if(Ba&&(Ba.modelId==="gemini-pro-orchestrator-hybrid"||Ba.tagTitle==="Hybrid"))return!0` +
		`}` +
		`}catch(_){}return!(Ica?J9b(Ica,Da===void 0?pa.useAICredits:Ka,pa.availableCredits,pa.minimumCreditAmountForUsage):void 0)?.code},` +
		`[q,dg,r,Ica,Ba,Da,Ka,pa.useAICredits,pa.availableCredits,pa.minimumCreditAmountForUsage,tc,_agPm,_agEm,_agMo])`
	if strings.Contains(content, pwdPrefTarget) && strings.Contains(content, pwdWkeTarget) {
		content = strings.Replace(content, pwdPrefTarget, pwdPrefRepl, 1)
		content = strings.Replace(content, pwdWkeTarget, pwdWkeRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: pWd hybrid send-guard pattern did not match (pref=%v, wke=%v)\n",
			strings.Contains(content, pwdPrefTarget), strings.Contains(content, pwdWkeTarget))
	}

	// 3b. Patch tbe composer model pill to show Hybrid Planner -> Executor when active.
	rldCtxTarget := `var tbe=H.forwardRef(({suppressShortcutTooltip:a,tooltipNote:b,locked:c,...d},f)=>{var {groups:g,selectedModel:h,bestOfNConfig:k,effortIndex:l,hideThinkingEffort:m,orchestratorPlanners:n,orchestratorExecutors:p,orchestratorPlannerIndex:q,orchestratorDefaultPlanner:r,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=p2()`
	rldCtxRepl := `var tbe=H.forwardRef(({suppressShortcutTooltip:a,tooltipNote:b,locked:c,...d},f)=>{var {groups:g,selectedModel:h,bestOfNConfig:k,effortIndex:l,hideThinkingEffort:m,orchestratorPlanners:n,orchestratorExecutors:p,orchestratorPlannerIndex:q,orchestratorDefaultPlanner:r,orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=p2()`
	rldMemoTarget := `else h&&(G?(xa="Orchestrator",na=K?"Default (Gemini Pro)":N?zYc(N,q,m):""):(ea=uYc(h,l),xa=m?j_(h,l):ea.name,ea.effort&&(ra=!0,m||(oa=k_(ea.effort,l,h)))));return{label:xa,tooltipContent:qa,effortLabel:oa,hasEffort:ra,plannerLabel:na,triggerIconDetails:pa}},[g,E,h,k,B,D,A.activeModeDefinition,l,m,F,G,q,K,N])`
	rldMemoRepl := "else h&&(G?(xa=_agHybOn?\"Hybrid\":\"Orchestrator\",na=_agHybOn?(K?r:(N??r)):void 0,na=_agHybOn?((na?zYc(na,q,m):\"Default\")+(_agExecOpt?(\" \u2192 \"+zYc(_agExecOpt,l,m)):\"\")):(K?\"Default (Gemini Pro)\":N?zYc(N,q,m):\"\")):(ea=uYc(h,l),xa=m?j_(h,l):ea.name,ea.effort&&(ra=!0,m||(oa=k_(ea.effort,l,h)))));return{label:xa,tooltipContent:qa,effortLabel:oa,hasEffort:ra,plannerLabel:na,triggerIconDetails:pa}},[g,E,h,k,B,D,A.activeModeDefinition,l,m,F,G,q,K,N,r,_agExecOpt,_agHybOn])"
	if strings.Contains(content, rldCtxTarget) && strings.Contains(content, rldMemoTarget) {
		content = strings.Replace(content, rldCtxTarget, rldCtxRepl, 1)
		content = strings.Replace(content, rldMemoTarget, rldMemoRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: tbe pattern did not match in main.js (ctx=%v, memo=%v)\n",
			strings.Contains(content, rldCtxTarget), strings.Contains(content, rldMemoTarget))
	}

	// 4. Update Sbe Orchestrator row to reflect Hybrid ON/OFF and pass hybridMeta to Avd.
	yldCtxTarget := `var Sbe=({model:a})=>{var {setSelectedModel:b,selectedModel:c,bestOfNConfig:d,effortIndex:f,hideThinkingEffort:g,orchestratorPlanners:h,orchestratorExecutors:k,orchestratorPlannerIndex:l,orchestratorDefaultPlanner:m,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=p2()`
	yldCtxRepl := `var Sbe=({model:a})=>{var {setSelectedModel:b,selectedModel:c,bestOfNConfig:d,effortIndex:f,hideThinkingEffort:g,orchestratorPlanners:h,orchestratorExecutors:k,orchestratorPlannerIndex:l,orchestratorDefaultPlanner:m,orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=p2()`
	yldRowTarget := "if(u.kind===\"orchestrator\"&&E){L=u.orchestratorActive;let aa=\n" +
		"u.keptRow;R=chrome.i18n.getMessage(\"8115180886332208306\");R=B?\"Default (Gemini Pro)\":M?zYc(M,l,g):R;X=()=>{E(z?\"default\":J.Model.UNSPECIFIED);b(aa)};return H.createElement(rM,{title:\"Orchestrator\"},H.createElement(sM,{selected:L,disabled:T,\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Orchestrator\",onDesktopClick:()=>{b(aa)}},H.createElement(n2,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:U,className:\"shrink-0 text-sm text-left supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"\"Orchestrator\"),H.createElement(\"span\",{\"data-testid\":\"model-selector-orchestrator-model\",className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] opacity-70 text-sm\"},R),A&&H.createElement(Cbe,{modelWarning:A}),H.createElement(q4,{option:T?a:Rbe()})),H.createElement(jM,{side:\"right\",align:\"start\",className:\"min-w-56\"},H.createElement(Avd,\n" +
		`{rows:F,index:l,selected:L?M:void 0,defaultOption:y?{selected:L&&B,onPick:X}:void 0,defaultModelOption:S,onPick:fa=>{fa=fa.value;E((y?z&&fa===S?.value:fa===S?.value)?J.Model.UNSPECIFIED:fa);b(aa)},submenuCollisionBoundary:"viewport",hideThinkingEffort:g,veKey:"v211"})))}`

	yldRowRepl := "if(u.kind===\"orchestrator\"&&E){L=u.orchestratorActive;let aa=\n" +
		"u.keptRow;let _agSynth=aa.modelId===\"gemini-pro-orchestrator-hybrid\"||aa.tagTitle===\"Hybrid\";if(_agSynth&&_agIsCloud)return H.createElement(kM,{\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Hybrid Orchestrator\",disabled:!0,className:\"justify-between gap-2\"},H.createElement(\"span\",{className:\"flex-1 min-w-0 text-sm text-left\"},\"Hybrid Orchestrator\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap\"},H.createElement(q4,{option:{tagTitle:\"Local / Desktop only\",tagDescription:\"Hybrid Orchestrator using Custom API Key models is unavailable on Cloud Remote.\"}})));if(_agSynth&&!_agHybOn)return H.createElement(kM,{\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Hybrid Orchestrator\",className:\"justify-between gap-2\",onClick:()=>{window.__agOpenAiModelsModal?.(null,\"orchestrator\")}},H.createElement(\"span\",{className:\"flex-1 min-w-0 text-sm text-left\"},\"Hybrid Orchestrator\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap opacity-60 text-xs\"},\"Off \u2014 tap to enable\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap\"},H.createElement(q4,{option:{tagTitle:\"Off\",tagDescription:\"Enable Hybrid Orchestrator to pair Google Account & Custom API Key models\"}})));let _agPlanOpt=M??S;let _agExecShown=_agHybOn?((_agExecVal&&_agExecVal!==J.Model.UNSPECIFIED?k.find(qa=>qa.value===_agExecVal):void 0)||_agDefExecOpt):void 0;R=chrome.i18n.getMessage(\"8115180886332208306\");R=_agHybOn&&_agExecShown?((_agPlanOpt?zYc(_agPlanOpt,l,g):\"Default\")+\" \u2192 \"+zYc(_agExecShown,f,g)):(B?\"Default (Gemini Pro)\":M?zYc(M,l,g):R);let _agOrchBadge=T?a:(_agHybOn?{tagTitle:\"Hybrid\",tagDescription:\"Hybrid Orchestrator pairing Google Account & Custom API Key\"}:Rbe());let _agHybMeta={enabled:!!_agHybOn,isCloudRemote:!!_agIsCloud,plannerOpt:_agPlanOpt,executorOpt:_agExecShown,plannerLabel:_agPlanOpt?zYc(_agPlanOpt,l,g):\"Default (Gemini Pro)\",executorLabel:_agExecShown?zYc(_agExecShown,f,g):\"Auto\",executorGroupKey:_agExecShown?(f_(_agExecShown,f)??g_(_agExecShown,f)?.base):void 0};X=()=>{E(z?\"default\":J.Model.UNSPECIFIED);b(aa)};return H.createElement(rM,{title:_agHybOn?\"Hybrid Orchestrator\":\"Orchestrator\"},H.createElement(sM,{selected:L,disabled:T,\n" +
		"\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Orchestrator\",onDesktopClick:()=>{b(aa)}},H.createElement(n2,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:U,className:\"shrink-0 text-sm text-left\"},_agHybOn?\"Hybrid\":\"Orchestrator\"),H.createElement(\"span\",{\"data-testid\":\"model-selector-orchestrator-model\",className:\"min-w-0 flex-1 opacity-70 text-sm\",title:R,style:{display:\"block\",whiteSpace:\"normal\",overflow:\"visible\",overflowWrap:\"anywhere\",wordBreak:\"break-word\"}},_agFmtModel(R,aa)),A&&H.createElement(Cbe,{modelWarning:A}),H.createElement(q4,{option:_agOrchBadge})),\n" +
		"H.createElement(jM,{side:\"right\",align:\"start\",className:\"min-w-56\"},H.createElement(Avd,{rows:F,index:l,selected:L?M:void 0,defaultOption:y?{selected:L&&B,onPick:X}:void 0,defaultModelOption:S,hybridMeta:_agHybMeta,onPick:fa=>{fa=fa.value;E((y?z&&fa===S?.value:fa===S?.value)?J.Model.UNSPECIFIED:fa);b(aa)},submenuCollisionBoundary:\"viewport\",hideThinkingEffort:g,veKey:\"v211\"}),H.createElement(oM,null),H.createElement(kM,{onClick:()=>{window.__agOpenAiModelsModal?.(null,\"orchestrator\")}},H.createElement(\"span\",{className:\"text-xs text-primary\"},_agHybOn?\"Configure / Disable Hybrid Orchestrator\u2026\":\"Enable Hybrid Orchestrator\u2026\"))))}"

	if strings.Contains(content, yldCtxTarget) && strings.Contains(content, yldRowTarget) {
		content = strings.Replace(content, yldCtxTarget, yldCtxRepl, 1)
		content = strings.Replace(content, yldRowTarget, yldRowRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: Sbe pattern did not match in main.js (ctx=%v, row=%v)\n",
			strings.Contains(content, yldCtxTarget), strings.Contains(content, yldRowTarget))
	}

	if modified && strings.Contains(content, "__agHybridOrchestratorPatch") {
		fmt.Println("[web-patch] Successfully patched Hybrid Orchestrator (__agHybridOrchestratorPatch)")
	}
	return content, modified
}

// PatchDesktopPortraitUX (15/26) makes Desktop Mode responsive & touch-friendly in portrait orientation.
func PatchDesktopPortraitUX(content string) (string, bool) {
	if strings.Contains(content, "__agDesktopPortraitPatch") {
		fmt.Println("[web-patch] Desktop portrait UX patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			`sidebarComponent:{feature:{layout:"SIDEBAR",defaultCollapsed:!1,peekOnHover:!1,showWslLabel:!1},applyFirst:[{runtimeGating:{host:[ej.Extension]},feature:{layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:!0}}],`,
			`sidebarComponent:{feature:{layout:"SIDEBAR",defaultCollapsed:!1,peekOnHover:!1,showWslLabel:!1},applyFirst:[{runtimeGating:{host:[ej.Extension]},feature:{layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:!0}},{runtimeGating:{host:[ej.Web.Desktop]},feature:{/*__agDesktopPortraitPatch*/layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:typeof window!=="undefined"&&window.innerWidth<768}}],`,
		},
		{
			"auxPaneComponent:{feature:{location:\"sidebar\",\nbottomTerminalPanelEnabled:!1,overviewPanelMode:\"full\",overviewPanelHeader:a.overviewPanelHeader},applyAll:[{runtimeGating:{host:[ej.Extension]},feature:{location:\"responsive\",closeSidePanelPopoverOnNavigation:!0}},",
			"auxPaneComponent:{feature:{location:\"sidebar\",\nbottomTerminalPanelEnabled:!1,overviewPanelMode:\"full\",overviewPanelHeader:a.overviewPanelHeader},applyAll:[{runtimeGating:{host:[ej.Extension]},feature:{location:\"responsive\",closeSidePanelPopoverOnNavigation:!0}},{runtimeGating:{host:[ej.Web.Desktop]},feature:{location:\"responsive\",closeSidePanelPopoverOnNavigation:!0}},",
		},
		{
			`touchInput:{feature:{enabled:!1},applyFirst:[{runtimeGating:{host:aFc},feature:{enabled:!0}}]}`,
			`touchInput:{feature:{enabled:!1},applyFirst:[{runtimeGating:{host:aFc},feature:{enabled:!0}},{runtimeGating:{host:[ej.Web.Desktop]},feature:{enabled:typeof window!=="undefined"&&(!!window.Android||navigator.maxTouchPoints>0)}}]}`,
		},
		{
			`y=h.get("settingsNavigation")?.modalFullScreen===!0,`,
			`_agNarrow=Kfc()<1,y=h.get("settingsNavigation")?.modalFullScreen===!0||_agNarrow,`,
		},
		{
			`function hM({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var m=VL(),`,
			`function hM({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var _agNarrowMenu=Kfc()<2,m=VL()||(_agNarrowMenu&&UL()),`,
		},
		{
			`function iM({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=H.useContext(fM),k=VL();`,
			`function iM({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=H.useContext(fM),_agNarrowMenu=Kfc()<2,k=VL()||(_agNarrowMenu&&UL());`,
		},
		{
			`var ace=["impression"],bce=({modelListFootnote:a,footerExtra:b})=>{var c=VL(),`,
			`var ace=["impression"],bce=({modelListFootnote:a,footerExtra:b})=>{var _agNarrowMenu=Kfc()<2,c=VL()||(_agNarrowMenu&&UL()),`,
		},
		{
			`isModelListLoading:A,finalFocus:N?I:void 0,modelListFootnote:xa,`,
			`isModelListLoading:A,/*__agComposerMenusPatch*/finalFocus:!1,modelListFootnote:xa,`,
		},
		{
			`H.createElement(jM,{side:b,align:"end",offset:6,className:"max-w-[calc(100vw-16px)]","data-testid":"permissions-menu",`,
			`H.createElement(jM,{side:b,align:"end",offset:6,finalFocus:!1,className:"max-w-[calc(100vw-16px)]","data-testid":"permissions-menu",`,
		},
	}

	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified && strings.Contains(content, "__agDesktopPortraitPatch") && strings.Contains(content, "__agComposerMenusPatch") {
		fmt.Println("[web-patch] Successfully patched Desktop portrait UX (__agDesktopPortraitPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Desktop portrait UX patterns did not match in main.js")
	}
	return content, modified
}

// PatchCustomizationsStoreBridge (16/26) exposes live CustomizationsStore (uQc) on window.__agCustomizationsStore.
func PatchCustomizationsStoreBridge(content string) (string, bool) {
	if strings.Contains(content, "__agCustomizationsStorePatch") {
		fmt.Println("[web-patch] Customizations store bridge already present in main.js")
		return content, false
	}

	vucTarget := `[r]=(0,H.useState)(()=>new uQc(()=>q.current));DQc(r,b,g,c,void 0,k);`
	vucRepl := `[r]=(0,H.useState)(()=>new uQc(()=>q.current));DQc(r,b,g,c,void 0,k);` +
		`var _agNav=zn();(0,H.useEffect)(()=>{var _api={/*__agCustomizationsStorePatch*/` +
		`getState:()=>r.state.getState(),` +
		`subscribe:fn=>{if(typeof fn!=="function")return()=>{};var d=r.state.onDidChange(fn);return()=>{try{d&&d.dispose&&d.dispose()}catch(_){}}},` +
		`refresh:async()=>{try{q.current?.onMutationSuccess?.()}catch(_){}try{await r.refresh()}catch(_){}try{await r.refreshSkills()}catch(_){}},` +
		`togglePlugin:(pl,en)=>r.togglePlugin(pl,en),` +
		`uninstallPlugin:id=>r.uninstallPlugin(id),` +
		`uninstallSkill:id=>r.uninstallSkill(id),` +
		`getPluginId:pl=>{try{return FY(pl)}catch(_){return pl?.name||""}},` +
		`getSkillId:sk=>{try{return SY(sk)}catch(_){return""}},` +
		`navigateToInstalled:()=>{try{_agNav({to:"/customizations/installed"});return!0}catch(_){return!1}},` +
		`navigateToPlugin:id=>{try{if(!id)return!1;_agNav({to:"/customizations/plugins/$pluginId",params:{pluginId:String(id)}});return!0}catch(_){return!1}}};` +
		`window.__agCustomizationsStore=_api;try{window.dispatchEvent(new CustomEvent("agy:customizations-store-ready"))}catch(_){}` +
		`return()=>{if(window.__agCustomizationsStore===_api)delete window.__agCustomizationsStore}},[r,_agNav]);`

	if !strings.Contains(content, vucTarget) {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Customizations store bridge pattern did not match in main.js")
		return content, false
	}
	content = strings.Replace(content, vucTarget, vucRepl, 1)
	fmt.Println("[web-patch] Successfully patched Customizations store bridge (__agCustomizationsStorePatch)")
	return content, true
}

// PatchExternalFileOpen (17/26) adds native Android 'Install .apk' / 'Open with App' button
// to unpreviewable (UXd) and >20MB (wve) file views while preserving Reveal.
func PatchExternalFileOpen(content string) (string, bool) {
	if strings.Contains(content, "__agOpenExternalFilePatch") && strings.Contains(content, "__agOpenLargeFilePatch") {
		fmt.Println("[web-patch] External file open patch already present in main.js")
		return content, false
	}

	modified := false

	if !strings.Contains(content, "__agOpenExternalFilePatch") {
		target := "var UXd=({message:a,url:b,onDownload:c,revealAction:d,fileUri:f,testId:g})=>{" +
			"f=f?.split(\"/\").pop()??\"file\";" +
			"return H.createElement(\"div\",{\"data-testid\":g,className:\"flex h-full w-full flex-col items-center justify-center gap-2 opacity-80\"}," +
			"H.createElement(\"span\",null,a)," +
			"H.createElement(\"div\",{className:\"flex flex-wrap items-center justify-center gap-3\"}," +
			"c?H.createElement(TXd,{onDownload:c,fileName:f}):" +
			"b?H.createElement(\"a\",{href:b,download:f,className:\"underline\",target:\"_blank\",rel:\"noreferrer\",onClick:()=>\n{}},chrome.i18n.getMessage(\"2405174773912280523\",[f])):" +
			"H.createElement(\"span\",null,f)," +
			"d&&H.createElement(TH,{type:\"button\",variant:\"secondary\",size:\"sm\",icon:H.createElement(NXd,{size:16}),onClick:d.reveal,\"data-testid\":`${g}-reveal`},d.label)))}"
		repl := "var UXd=({message:a,url:b,onDownload:c,revealAction:d,fileUri:f,testId:g})=>{" +
			"/*__agOpenExternalFilePatch*/" +
			"var _raw=f;f=f?.split(\"/\").pop()??\"file\";try{f=decodeURIComponent(f)}catch(_){}" +
			"var _canOpen=typeof window!==\"undefined\"&&window.Android&&typeof window.Android.openLocalFile===\"function\"&&typeof _raw===\"string\"&&(_raw.startsWith(\"file://\")||_raw.startsWith(\"/\"))," +
			"_isApk=/\\.apk$/i.test(f);" +
			"return H.createElement(\"div\",{\"data-testid\":g,className:\"flex h-full w-full flex-col items-center justify-center gap-2\"}," +
			"H.createElement(\"span\",{className:\"opacity-80\"},a)," +
			"_canOpen?H.createElement(\"button\",{type:\"button\",className:\"px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer\",onClick:()=>{window.Android.openLocalFile(window.__AG_NATIVE_BRIDGE_TOKEN__||\"\",_raw)}},_isApk?\"Install \"+f:\"Open \"+f+\" with App\"):null," +
			"H.createElement(\"div\",{className:\"flex flex-wrap items-center justify-center gap-3 opacity-80\"}," +
			"c?H.createElement(TXd,{onDownload:c,fileName:f}):" +
			"b?H.createElement(\"a\",{href:b,download:f,className:\"underline\",target:\"_blank\",rel:\"noreferrer\",onClick:()=>\n{}},chrome.i18n.getMessage(\"2405174773912280523\",[f])):" +
			"H.createElement(\"span\",null,f)," +
			"d&&H.createElement(TH,{type:\"button\",variant:\"secondary\",size:\"sm\",icon:H.createElement(NXd,{size:16}),onClick:d.reveal,\"data-testid\":`${g}-reveal`},d.label)))}"
		if strings.Contains(content, target) {
			content = strings.Replace(content, target, repl, 1)
			modified = true
		} else {
			fmt.Fprintln(os.Stderr, "[web-patch] WARNING: External file open pattern (UXd) did not match in main.js")
		}
	}

	if !strings.Contains(content, "__agOpenLargeFilePatch") {
		c1Target := "H.createElement(wve,{fileContents:t,\ncustomNotFoundView:f,onReveal:Y?.reveal,revealLabel:Y?.label,onResumeVm:()=>{z()},resumingVm:A})"
		c1Repl := "H.createElement(wve,{fileContents:t,fileUri:a,\ncustomNotFoundView:f,onReveal:Y?.reveal,revealLabel:Y?.label,onResumeVm:()=>{z()},resumingVm:A})"
		c2Target := `H.createElement(wve,{fileContents:{type:"error",error:m,vmNotRunning:n==="VmNotRunning"},onReveal:f,revealLabel:g,onResumeVm:p,resumingVm:l})`
		c2Repl := `H.createElement(wve,{fileContents:{type:"error",error:m,vmNotRunning:n==="VmNotRunning"},fileUri:a,onReveal:f,revealLabel:g,onResumeVm:p,resumingVm:l})`
		zSigTarget := `var wve=({fileContents:a,customNotFoundView:b,onReveal:c,revealLabel:d,onResumeVm:f,resumingVm:g=!1})=>{`
		zSigRepl := `var wve=({fileContents:a,customNotFoundView:b,onReveal:c,revealLabel:d,onResumeVm:f,resumingVm:g=!1,fileUri:_u})=>{` +
			`/*__agOpenLargeFilePatch*/` +
			`var _fn=_u?.split("/").pop()??"file";try{_fn=decodeURIComponent(_fn)}catch(_){}` +
			`var _canOpen=typeof window!=="undefined"&&window.Android&&typeof window.Android.openLocalFile==="function"&&typeof _u==="string"&&(_u.startsWith("file://")||_u.startsWith("/")),` +
			`_isApk=/\.apk$/i.test(_fn);`
		zBodyTarget := `a.type==="error"&&a.error&&H.createElement("p",{className:" text-secondary-foreground mt-4 max-w-full px-16"},a.error),c&&H.createElement(TH,{variant:"secondary",size:"sm",icon:H.createElement(NXd,{size:16}),onClick:c,className:"mt-4"},d)`
		zBodyRepl := `a.type==="error"&&a.error&&H.createElement("p",{className:" text-secondary-foreground mt-4 max-w-full px-16"},a.error),` +
			`_canOpen&&H.createElement("button",{type:"button",className:"mt-4 px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer",onClick:()=>{window.Android.openLocalFile(window.__AG_NATIVE_BRIDGE_TOKEN__||"",_u)}},_isApk?"Install "+_fn:"Open "+_fn+" with App"),` +
			`c&&H.createElement(TH,{variant:"secondary",size:"sm",icon:H.createElement(NXd,{size:16}),onClick:c,className:"mt-4"},d)`

		if strings.Contains(content, zSigTarget) && strings.Contains(content, zBodyTarget) &&
			strings.Contains(content, c1Target) && strings.Contains(content, c2Target) {
			content = strings.Replace(content, zSigTarget, zSigRepl, 1)
			content = strings.Replace(content, zBodyTarget, zBodyRepl, 1)
			content = strings.Replace(content, c1Target, c1Repl, 1)
			content = strings.Replace(content, c2Target, c2Repl, 1)
			modified = true
		} else {
			fmt.Fprintf(os.Stderr,
				"[web-patch] WARNING: Large file open patterns (wve) did not match in main.js (sig=%v, body=%v, c1=%v, c2=%v)\n",
				strings.Contains(content, zSigTarget),
				strings.Contains(content, zBodyTarget),
				strings.Contains(content, c1Target),
				strings.Contains(content, c2Target),
			)
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched External/Large file open (__agOpenExternalFilePatch / __agOpenLargeFilePatch)")
	}
	return content, modified
}

// PatchOverviewBrowserLauncher (18/26) exposes native Android AgentBrowserActivity launcher in the Overview panel.
func PatchOverviewBrowserLauncher(content string) (string, bool) {
	if strings.Contains(content, "__agOverviewBrowserPatch") {
		fmt.Println("[web-patch] Overview Browser launcher patch already present in main.js")
		return content, false
	}

	visTarget := "K=xr(\"customView\",K)&&!(!k||!k.showInOverviewPanel);var R=L&&(M||N.length>\n0);M=t||E||P||Q||K||R;"
	visRepl := `K=xr("customView",K)&&!(!k||!k.showInOverviewPanel);` +
		`var _agBrw=!k&&typeof window!=="undefined"&&typeof window.Android?.openAgentBrowser==="function",` +
		"R=L&&(M||N.length>\n0);M=t||E||P||Q||K||R||_agBrw;"
	rowTarget := `K&&k&&H.createElement(I0,{testId:"overview-panel-row-browser",icon:"language",label:k.paneTitle,onClick:X}),`
	rowRepl := `K&&k?H.createElement(I0,{testId:"overview-panel-row-browser",icon:"language",label:k.paneTitle,onClick:X}):` +
		`(_agBrw?H.createElement(I0,{testId:"overview-panel-row-browser",icon:"language",label:/*__agOverviewBrowserPatch*/MBc(),` +
		`onClick:()=>{l("overview_panel_new_browser_click");try{window.Android.openAgentBrowser(window.__AG_NATIVE_BRIDGE_TOKEN__||"")}catch(_){}c?.()}}):null),`

	if !strings.Contains(content, visTarget) || !strings.Contains(content, rowTarget) {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: Overview Browser launcher patterns did not match (vis=%v, row=%v)\n",
			strings.Contains(content, visTarget), strings.Contains(content, rowTarget))
		return content, false
	}

	content = strings.Replace(content, visTarget, visRepl, 1)
	content = strings.Replace(content, rowTarget, rowRepl, 1)
	fmt.Println("[web-patch] Successfully patched Overview Browser launcher (__agOverviewBrowserPatch)")
	return content, true
}

// PatchI18nCatalogPath (19/26) strips /generated from aRe() basePrefix so /i18n/<locale>.json resolves.
func PatchI18nCatalogPath(content string) (string, bool) {
	if strings.Contains(content, "__agI18nCatalogPathPatch") {
		fmt.Println("[web-patch] i18n catalog path patch already present in main.js")
		return content, false
	}

	target := "let q=n.pathname.slice(0,-8);if(!q.startsWith(\"//\")){var f={basePrefix:p?q:`${n.origin}${q}`,versionParam:n.searchParams.get(\"v\")};break a}"
	repl := "let q=n.pathname.slice(0,-8);if(q.endsWith(\"/generated\"))q=q.slice(0,-10);/*__agI18nCatalogPathPatch*/if(!q.startsWith(\"//\")){var f={basePrefix:p?q:`${n.origin}${q}`,versionParam:n.searchParams.get(\"v\")};break a}"

	if !strings.Contains(content, target) {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: i18n catalog path pattern (aRe) did not match in main.js")
		return content, false
	}
	content = strings.Replace(content, target, repl, 1)
	fmt.Println("[web-patch] Successfully patched i18n catalog path (__agI18nCatalogPathPatch)")
	return content, true
}

// PatchTerminalNotFound (20/26) stops retrying StreamTerminalOutput when terminal returns gRPC NOT_FOUND (5).
func PatchTerminalNotFound(content string) (string, bool) {
	if strings.Contains(content, "__agTerminalNotFoundPatch") {
		fmt.Println("[web-patch] Terminal NOT_FOUND guard already present in main.js")
		return content, false
	}

	m := reTerminalNotFound.FindStringSubmatchIndex(content)
	if m == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Terminal NOT_FOUND pattern did not match in main.js")
		return content, false
	}

	fn := submatchGroup(content, m, 1)
	repl := content[m[0]:m[1]] +
		fmt.Sprintf(`if(%s(h)===5&&f>=1){/*__agTerminalNotFoundPatch*/a.onDataEmitter.fire("\r\n\u001b[33mTerminal session ended. Open a new terminal tab.\u001b[0m\r\n");a.dispose();break}`, fn)
	content = content[:m[0]] + repl + content[m[1]:]
	fmt.Println("[web-patch] Successfully patched Terminal NOT_FOUND guard (__agTerminalNotFoundPatch)")
	return content, true
}
