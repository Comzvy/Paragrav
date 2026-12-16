package webpatch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var reTerminalNotFound = regexp.MustCompile(`if\(([A-Za-z0-9_$]+)\(h\)===9\)\{a\.onDataEmitter\.fire\("\\r\\n\\u001b\[33mThis chat's environment is paused\. Open a new terminal to resume it\.\\u001b\[0m\\r\\n"\);\n?a\.vmStopped=!0;a\.onVmStoppedEmitter\.fire\(\);a\.dispose\(\);break\}`)

// PatchHybridModels (13/26) separates Custom API Key / Local HF models into their own
// Model Picker sections and disables BYOK on Cloud Remote (keeping Local and Paired Remote Desktop enabled).
func PatchHybridModels(content string) (string, bool) {
	if strings.Contains(content, "__agHybridModelsPatch") && strings.Contains(content, "__agCloudRemoteByokFilterPatch") {
		fmt.Println("[web-patch] Hybrid models & Cloud Remote BYOK filter patch already present in main.js")
		return content, false
	}

	modified := false

	// 1. Detect Cloud Remote (BACKEND_TYPE_REMOTE_AICODE = 2/3 or remote-agent) in i_d.
	// Deliberate exception (V20): _agIsByokOpt covers 2500..2650 to include synthetic Hybrid Orchestrator (2650).
	mddTopTarget := `function i_d({placement:a,conversationId:b,fallbackConversationId:c,isSideQuestion:d=!1,canStartSideQuestion:f=!d,bestOfNConfig:g,footerExtra:h,orchestratorPickable:k=!0}){` +
		`var l=zJ(),{cascadeContext:m}=vI(),n=m.state?.agentStateProvider,p=ul(),q=BV(b,c),r=CV(b,c),`
	mddTopRepl := `function i_d({placement:a,conversationId:b,fallbackConversationId:c,isSideQuestion:d=!1,canStartSideQuestion:f=!d,bestOfNConfig:g,footerExtra:h,orchestratorPickable:k=!0}){` +
		`/*__agCloudRemoteByokFilterPatch*/` +
		`var l=zJ(),{cascadeContext:m}=vI(),n=m.state?.agentStateProvider,p=ul(),q=BV(b,c),r=CV(b,c),` +
		`_agIsByokOpt=fa=>!!(fa&&((typeof fa.modelId==="string"&&(fa.modelId.indexOf("agy-byok::")===0||fa.modelId==="gemini-pro-orchestrator-hybrid"))||fa.tagTitle==="Hybrid"||(typeof fa.value==="number"&&fa.value>=2500&&fa.value<=2650))),` +
		`_agCid=c??b,` +
		`_agCidRes=vl(fa=>_agCid!==void 0&&Tn(fa,_agCid)===void 0?yV(fa,_agCid):void 0)??_agCid,` +
		`_agBt=eM(_agCidRes,void 0,!1),` +
		`_agDp=uO(),_agDok=OZ(),_agDpid=_agDp&&_agDok?_agDp:void 0,_agPms=Ld()?.core.projectManagementService,` +
		`_agDps=yl((0,H.useMemo)(()=>_agDpid&&_agPms?_agPms.getProjectStateProvider(_agDpid):void 0,[_agDpid,_agPms])),` +
		`_agClEn=yl(_agPms?.cloudEnabledProvider)??!0,` +
		`_agDenv=vl(fa=>_agDpid?fa.newConvoResourceSelector?.selectedEnvironmentByProject?.[_agDpid]:void 0),` +
		`_agDbt=_agDps?.project?.backendType,` +
		`_agDraftCloud=_agDok&&(nZ(_agDbt,_agDenv,_agClEn)||_agDbt===2||_agDbt===3),` +
		`_agIsCloudRemote=q===void 0&&(r==="remote-agent"||(_agCidRes!==void 0?(_agBt===2||_agBt===3):_agDraftCloud)),`

	mddSeedTarget := "(0,H.useEffect)(()=>{b===void 0||C||z||r===void 0&&y||!S||p(Jeb({conversationId:b,model:S.value,customLabel:S.isCustom?S.label:void 0,...(r!==void 0&&{scope:r}),scopeResolved:!0}))},\n[b,C,z,y,S,p,r]);"
	mddSeedRepl := "(0,H.useEffect)(()=>{b===void 0||C||z||r===void 0&&y||!S||(_agIsCloudRemote&&_agIsByokOpt(S))||p(Jeb({conversationId:b,model:S.value,customLabel:S.isCustom?S.label:void 0,...(r!==void 0&&{scope:r}),scopeResolved:!0}))},\n[b,C,z,y,S,p,r,_agIsCloudRemote]);" +
		`(0,H.useEffect)(()=>{if(typeof window!=="undefined"&&S&&typeof S.modelId==="string"){window.__agActiveModelId=S.modelId;if(b)(window.__agConvModelIds=window.__agConvModelIds||{})[b]=S.modelId}},[b,S]);` +
		`(0,H.useEffect)(()=>{if(_agIsCloudRemote&&!M&&!z&&!(r===void 0&&y)&&S&&_agIsByokOpt(S)&&(b!==void 0||r==="remote-agent")){var _gf=(v||[]).find(fa=>fa&&!fa.disabled&&!_agIsByokOpt(fa)&&!fV(fa)&&fa.value!==I.Model.UNSPECIFIED);_gf&&p(Heb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:_gf.value,...(r!==void 0&&{scope:r}),scopeResolved:!0}))}},[_agIsCloudRemote,M,z,y,S,v,b,c,r,p]);`

	mddWTarget := "U=(0,H.useCallback)((fa,ma)=>{if(!M){l(ch.MODEL_CHANGED,\"model_selector_button\",{extra:{name:fa.label,...(ma&&{context_window:ma})}});" +
		"var va=fa.isCustom?fa:g_d(v,t,fa.label);if(va){fa=n?.getState();let za=fa?.trajectorySlice;p(Heb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:va.value,customLabel:va.isCustom?\n" +
		"va.label:void 0,contextWindow:ma,pick:{atStep:za?.totalStepsLength||za?.stepsInSlice.length||0,queuedMessageIds:o6c(fa)},...(r!==void 0&&{scope:r}),scopeResolved:!0}));Y(va)}else console.error(`[Model Select] Invalid model label: ${fa.label}`);T()?.focus()}},[M,p,v,t,b,c,T,l,n,Y,r])"

	mddWRepl := "U=(0,H.useCallback)((fa,ma)=>{if(!M&&!(_agIsCloudRemote&&_agIsByokOpt(fa))){l(ch.MODEL_CHANGED,\"model_selector_button\",{extra:{name:fa.label,...(ma&&{context_window:ma})}});" +
		"var va=fa.isCustom?fa:g_d(v,t,fa.label);if(va&&!(_agIsCloudRemote&&_agIsByokOpt(va))){fa=n?.getState();let za=fa?.trajectorySlice;p(Heb({conversationId:b,...(c!==void 0&&{fallbackConversationId:c}),model:va.value,customLabel:va.isCustom?\n" +
		"va.label:void 0,contextWindow:ma,pick:{atStep:za?.totalStepsLength||za?.stepsInSlice.length||0,queuedMessageIds:o6c(fa)},...(r!==void 0&&{scope:r}),scopeResolved:!0}));Y(va)}else if(!va)console.error(`[Model Select] Invalid model label: ${fa.label}`);T()?.focus()}},[M,p,v,t,b,c,T,l,n,Y,r,_agIsCloudRemote])"

	mddIddTarget := `H.createElement(e_d,{placement:a,selectedModel:k,setSelectedModel:U,`
	mddIddRepl := `H.createElement(e_d,{placement:a,selectedModel:k,setSelectedModel:U,isCloudRemote:_agIsCloudRemote,`

	if strings.Contains(content, mddTopTarget) && strings.Contains(content, mddSeedTarget) &&
		strings.Contains(content, mddWTarget) && strings.Contains(content, mddIddTarget) {
		content = strings.Replace(content, mddTopTarget, mddTopRepl, 1)
		content = strings.Replace(content, mddSeedTarget, mddSeedRepl, 1)
		content = strings.Replace(content, mddWTarget, mddWRepl, 1)
		content = strings.Replace(content, mddIddTarget, mddIddRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: i_d Cloud Remote BYOK filter patterns did not match (top=%v, seed=%v, w=%v, idd=%v)\n",
			strings.Contains(content, mddTopTarget),
			strings.Contains(content, mddSeedTarget),
			strings.Contains(content, mddWTarget),
			strings.Contains(content, mddIddTarget),
		)
	}

	// 2. Model Picker dropdown (XZd): separate Google Account, Local HF, and Custom API Key sections.
	cmdTarget := `var XZd=({upgrade:a}={})=>{var {groups:b,refreshModels:c,customModels:d,onAddCustomModel:f,onEditCustomModel:g,showCustomModelHeader:h,bestOfNConfig:k,isModelListLoading:l,emptyMessage:m}=qV(),` +
		`n=k?.isBestOfNEnabled??!1,p=a!==void 0&&!n,{available:q,locked:r}=H.useMemo(()=>p?UZd(b):{available:b,locked:[]},[p,b]);` +
		"if(l)return H.createElement(vZd,{refreshModels:c});var t=b.some(y=>y.options.length>0),u=chrome.i18n.getMessage(\"8895648895441360863\"),v=chrome.i18n.getMessage(\"8494656798977736743\"),x=chrome.i18n.getMessage(\"5939862093425408963\");\n" +
		`a=H.createElement(H.Fragment,null,H.createElement("div",{"data-testid":"model-selector-header",className:"flex items-center justify-between gap-2 text-sm px-2 pb-1 text-muted-foreground font-medium"},H.createElement("span",null,n?u:v),t&&H.createElement(OZd,{deferMenuFocus:!0})),` +
		`t?q.map(y=>y.options.length>0&&H.createElement(TZd,{key:y.groupName,group:y})):` +
		"H.createElement(\"div\",{\"data-testid\":\"model-selector-empty\",className:\"flex flex-col items-center gap-3 px-2 py-4\"},H.createElement(\"span\",{className:\"text-sm opacity-50 text-center\"},\nm??x),H.createElement(uZd,{refreshModels:c})),"

	cmdRepl := `var XZd=({upgrade:a}={})=>{var {groups:b,refreshModels:c,customModels:d,onAddCustomModel:f,onEditCustomModel:g,showCustomModelHeader:h,bestOfNConfig:k,isModelListLoading:l,emptyMessage:m,isCloudRemote:_agCloud}=qV(),` +
		`n=k?.isBestOfNEnabled??!1,p=a!==void 0&&!n,{available:q,locked:r}=H.useMemo(()=>p?UZd(b):{available:b,locked:[]},[p,b]);` +
		`if(l)return H.createElement(vZd,{refreshModels:c});` +
		`/*__agHybridModelsPatch*/` +
		`var _agRemote=!!window.__APP_CONFIG__?.isRemoteControl;` +
		`var _agByokOnly=!_agRemote&&typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0;` +
		`var _isLocalHf=o=>!!(o&&((typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(o.modelId)))||(typeof o.label==="string"&&/^(?:models\/)?local-huggingface::/.test(o.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(o.label,o.modelId))));` +
		`var _isByok=o=>!!(o&&((typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?prof_[A-Za-z0-9_-]+::/.test(o.modelId)||o.modelId==="byok-setup-required"))||(typeof o.label==="string"&&(/^(?:models\/)?prof_[A-Za-z0-9_-]+::/.test(o.label)||o.label==="byok-setup-required"))||` +
		byokValueRangeJS("o") +
		`||_agByokOnly));` +
		`var _gGroups=[],_byokOpts=[],_localHfOpts=[];` +
		`q.forEach(w=>{var _go=[];(w.options||[]).forEach(o=>{if(_isLocalHf(o)){_localHfOpts.push(_agCloud?{...o,disabled:!0,tagTitle:"Local / Desktop only",tagDescription:"Local HF models run offline on Android and are unavailable on Cloud Remote."}:o)}else if(_isByok(o)){_byokOpts.push(_agCloud?{...o,disabled:!0,tagTitle:"Local / Desktop only",tagDescription:"Custom API Key (BYOK) models run locally on Android or via Paired Remote Desktop and are unavailable on Cloud Remote."}:o)}else{_go.push(o)}});if(_go.length>0)_gGroups.push({...w,options:_go})});` +
		`var _agCanRemoteByok=_agRemote&&!_agCloud&&typeof window.__agRemoteDesktop?.openByokSettings==="function";` +
		"var t=_gGroups.length>0||_byokOpts.length>0||_localHfOpts.length>0,u=chrome.i18n.getMessage(\"8895648895441360863\"),v=chrome.i18n.getMessage(\"8494656798977736743\"),x=chrome.i18n.getMessage(\"5939862093425408963\");\n" +
		`a=H.createElement(H.Fragment,null,` +
		`H.createElement("div",{"data-testid":"model-selector-header",className:"flex items-center justify-between gap-2 text-sm px-2 pb-1 text-muted-foreground font-medium"},H.createElement("span",null,n?u:((_gGroups.length>0&&(_byokOpts.length>0||_localHfOpts.length>0))?"Google Account":v)),t&&H.createElement(OZd,{deferMenuFocus:!0})),` +
		`t?(_gGroups.length>0?_gGroups.map(y=>H.createElement(TZd,{key:y.groupName,group:y})):null):` +
		"H.createElement(\"div\",{\"data-testid\":\"model-selector-empty\",className:\"flex flex-col items-center gap-3 px-2 py-4\"},H.createElement(\"span\",{className:\"text-sm opacity-50 text-center\"},\nm??x),H.createElement(uZd,{refreshModels:c}))," +
		`!n&&_localHfOpts.length>0&&H.createElement(H.Fragment,null,` +
		`_gGroups.length>0&&H.createElement(QK,{className:"shrink-0 !mx-0"}),` +
		`H.createElement("div",{"data-testid":"local-hf-section-header",className:"flex items-center justify-between gap-2 px-2 pt-1 pb-0.5 text-xs font-medium text-muted-foreground"},` +
		`H.createElement("span",{className:"inline-flex items-center gap-1.5 min-w-0"},"Local HF",_agCloud&&H.createElement("span",{"data-testid":"local-hf-cloud-disabled-badge",className:"text-[10px] font-medium px-1.5 py-0.5 rounded-full bg-secondary text-muted-foreground"},"Local / Desktop only")),` +
		`H.createElement("button",{type:"button","data-testid":"local-hf-manage-btn",className:"text-xs text-primary hover:underline cursor-pointer bg-transparent border-0 p-0 shrink-0",onClick:ev=>{ev.stopPropagation();window.__agOpenAiModelsModal?.(null,"local")}},"Manage")),` +
		`H.createElement(TZd,{key:"agy-local-hf-section",group:{groupName:"Local HF",options:_localHfOpts}})),` +
		`!n&&(_byokOpts.length>0||window.__agAiModels||_agCanRemoteByok)&&H.createElement(H.Fragment,null,` +
		`(_gGroups.length>0||_localHfOpts.length>0)&&H.createElement(QK,{className:"shrink-0 !mx-0"}),` +
		`H.createElement("div",{"data-testid":"byok-section-header",className:"flex items-center justify-between gap-2 px-2 pt-1 pb-0.5 text-xs font-medium text-muted-foreground"},` +
		`H.createElement("span",{className:"inline-flex items-center gap-1.5 min-w-0"},"Custom API Key",_agCloud&&H.createElement("span",{"data-testid":"byok-cloud-disabled-badge",className:"text-[10px] font-medium px-1.5 py-0.5 rounded-full bg-secondary text-muted-foreground"},"Local / Desktop only")),` +
		`H.createElement("button",{type:"button","data-testid":_agRemote?"byok-remote-manage-btn":"byok-local-manage-btn",className:"text-xs text-primary hover:underline cursor-pointer bg-transparent border-0 p-0 shrink-0",onClick:ev=>{ev.stopPropagation();(_agRemote?window.__agRemoteDesktop?.openByokSettings:window.__agOpenAiModelsModal)?.()}},_agRemote?"Android Keys":"Manage")),` +
		`_byokOpts.length>0?H.createElement(TZd,{key:"agy-byok-section",group:{groupName:"Custom API Key",options:_byokOpts}}):` +
		"(_agCloud?H.createElement(\"div\",{\"data-testid\":\"byok-cloud-disabled-note\",className:\"px-2 py-1.5 text-xs text-muted-foreground opacity-75\"},\"Local / Desktop only \u2014 unavailable on Cloud Remote\"):" +
		`(_agRemote?H.createElement(MK,{"data-testid":"byok-remote-enable-row",onClick:()=>{window.__agRemoteDesktop?.openByokSettings?.()}},H.createElement("span",{className:"text-xs text-muted-foreground"},"+ Use Android API Keys on Desktop...")):` +
		`H.createElement(MK,{onClick:()=>{window.__agOpenAiModelsModal?.()}},H.createElement("span",{className:"text-xs text-muted-foreground"},"+ Configure API Key models..."))))),`

	if strings.Contains(content, cmdTarget) {
		content = strings.Replace(content, cmdTarget, cmdRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: cmd pattern did not match in main.js")
	}

	lockedTarget := `function UZd(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||fV(d)?!0:(b.push(d),!1))})),locked:b}}`
	lockedRepl := `function UZd(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||fV(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("d") +
		`?!0:(b.push(d),!1))})),locked:b}}`
	if strings.Contains(content, lockedTarget) {
		content = strings.Replace(content, lockedTarget, lockedRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: UZd locked pattern did not match in main.js")
	}

	// 3. Model picker row label (SZd): readable 2-line clamp + _agFmtModel.
	rowLabelTarget := `H.createElement("span",{"data-testid":"model-selector-row-label-text",className:"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-sm text-left"},X)`
	rowLabelRepl := `H.createElement("span",{"data-testid":"model-selector-row-label-text",className:"min-w-0 flex-1 text-sm text-left",title:X,style:{display:"-webkit-box",WebkitBoxOrient:"vertical",WebkitLineClamp:"2",overflow:"hidden",overflowWrap:"anywhere"}},_agFmtModel(X,a))`
	if strings.Contains(content, rowLabelTarget) {
		content = strings.Replace(content, rowLabelTarget, rowLabelRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: SZd row label pattern did not match in main.js")
	}

	// 4. Central BYOK display-label formatter (_agFmtModel) wired into xGc, cV, fV, tZd, SZd effortGroup, MZd/DZd.
	xgcTarget := "xGc=(a,b)=>{var c=WU.get(b);if(c)return c=(b=YU(c,a))?c.groupsByKey.get(b.groupKey):void 0,b&&c&&c.byEffort.size>=2?{name:c.displayName,effort:b.effort}:{name:a.label};b=(c=$U(a,b))?VU(a):void 0;return c&&b?{name:c.base,effort:b.effort}:{name:a.label}};\n" +
		`function yGc(a,b){b=(a=(b=WU.get(b))?YU(b,a):void 0)?b?.groupsByKey.get(a.groupKey):void 0;return a&&b?{name:b.displayName,effort:a.effort}:void 0}function bV(a,b){if(!a.isCustom)return(b=WU.get(b))?YU(b,a)?.groupKey??(a.modelId?b.disabledFamiliesByModelId.get(a.modelId)?.groupKey:void 0):VU(a)?.base}function cV(a,b){var c=WU.get(b);return c?yGc(a,b)?.name??(a.modelId&&!a.isCustom?c.disabledFamiliesByModelId.get(a.modelId)?.displayName:void 0)??a.label:VU(a)?.base??a.label}`
	xgcRepl := `_agFmtModel=(s,o)=>{var r=s==null?"":String(s);if(!r)return r;try{if(typeof window!=="undefined"&&typeof window.__agFormatModelLabel==="function"){var w=window.__agFormatModelLabel(r,o&&typeof o==="object"?o.modelId:o);if(typeof w==="string"&&w)return w}}catch(_){}if(r==="byok-setup-required")return"Configure API Key (BYOK)";if(r==="gemini-pro-orchestrator-hybrid")return"Hybrid Orchestrator";return r.replace(/^prof_[A-Za-z0-9_-]+::/,"").replace(/^(?:agy-byok::)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/,"")||r},` +
		"xGc=(a,b)=>{var c=WU.get(b);if(c)return c=(b=YU(c,a))?c.groupsByKey.get(b.groupKey):void 0,b&&c&&c.byEffort.size>=2?{name:_agFmtModel(c.displayName,a),effort:b.effort}:{name:_agFmtModel(a.label,a)};b=(c=$U(a,b))?VU(a):void 0;return c&&b?{name:_agFmtModel(c.base,a),effort:b.effort}:{name:_agFmtModel(a.label,a)}};\n" +
		`function yGc(a,b){b=(a=(b=WU.get(b))?YU(b,a):void 0)?b?.groupsByKey.get(a.groupKey):void 0;return a&&b?{name:b.displayName,effort:a.effort}:void 0}function bV(a,b){if(!a.isCustom)return(b=WU.get(b))?YU(b,a)?.groupKey??(a.modelId?b.disabledFamiliesByModelId.get(a.modelId)?.groupKey:void 0):VU(a)?.base}function cV(a,b){var c=WU.get(b);return _agFmtModel(c?yGc(a,b)?.name??(a.modelId&&!a.isCustom?c.disabledFamiliesByModelId.get(a.modelId)?.displayName:void 0)??a.label:VU(a)?.base??a.label,a)}`

	fvTarget := `function fV(a){return eV(a?.modelId)}`
	fvRepl := `function fV(a){return eV(a?.modelId||a?.label)}`

	tzdInitTarget := "var {label:X,tooltipContent:W,effortLabel:ba,hasEffort:ea,plannerLabel:aa,triggerIconDetails:pa}=(0,H.useMemo)(()=>{var ra=chrome.i18n.getMessage(\"8769321861848199692\");ra=S?.label??ra;var ua=\"\",ha=\"\",ia=!1,Ca=\"\",sa=k?.selectedBestOfNModels??[],fa=DHc({selectedModel:S,groups:g,effortIndex:l,hideThinkingEffort:m,\n" +
		"isBestOfNEnabled:Q,selectedBestOfNCount:sa.length,collapseOrchestrators:C});if(Q&&sa.length>0)sa.length>=3?(ra=`${sa.length} models selected`,ua=sa.map(ma=>ma.label).join(\", \")):ua=ra=sa.map(ma=>ma.label).join(\", \");"
	tzdInitRepl := "var {label:X,tooltipContent:W,effortLabel:ba,hasEffort:ea,plannerLabel:aa,triggerIconDetails:pa}=(0,H.useMemo)(()=>{var ra=chrome.i18n.getMessage(\"8769321861848199692\");ra=S?_agFmtModel(S.label,S):ra;var ua=\"\",ha=\"\",ia=!1,Ca=\"\",sa=k?.selectedBestOfNModels??[],fa=DHc({selectedModel:S,groups:g,effortIndex:l,hideThinkingEffort:m,\n" +
		"isBestOfNEnabled:Q,selectedBestOfNCount:sa.length,collapseOrchestrators:C});if(Q&&sa.length>0)sa.length>=3?(ra=`${sa.length} models selected`,ua=sa.map(ma=>_agFmtModel(ma.label,ma)).join(\", \")):ua=ra=sa.map(ma=>_agFmtModel(ma.label,ma)).join(\", \");"

	szdEgTarget := "if(u.kind===\"effortGroup\"){let ba=u.effective;E=u.effectiveOption;K=u.effortGroup.efforts;return H.createElement(TK,{title:u.effortGroup.base},H.createElement(UK,{selected:u.baseActive,disabled:R,\"data-testid\":\"model-selector-effort-group-row\",\n" +
		"\"data-model-base\":u.effortGroup.base,onDesktopClick:()=>{var ea=u.effortGroup.byEffort.get(ba);ea&&b(ea)}},H.createElement(mV,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:S,\"data-testid\":\"model-selector-effort-group\",\"data-model-base\":u.effortGroup.base,className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-sm text-left\"},\n" +
		`u.effortGroup.base),`
	szdEgRepl := "if(u.kind===\"effortGroup\"){let ba=u.effective;E=u.effectiveOption;K=u.effortGroup.efforts;return H.createElement(TK,{title:_agFmtModel(u.effortGroup.base,E??a)},H.createElement(UK,{selected:u.baseActive,disabled:R,\"data-testid\":\"model-selector-effort-group-row\",\n" +
		"\"data-model-base\":u.effortGroup.base,onDesktopClick:()=>{var ea=u.effortGroup.byEffort.get(ba);ea&&b(ea)}},H.createElement(mV,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:S,\"data-testid\":\"model-selector-effort-group\",\"data-model-base\":u.effortGroup.base,className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-sm text-left\"},\n" +
		`_agFmtModel(u.effortGroup.base,E??a)),`

	mzdDzdTarget := `H.createElement(DZd,{title:g,iconDetails:d,reserveIconSlot:f,quotaWarning:L,effortRangeHint:N})),M&&K&&H.createElement(IZd,{baseTitle:g,effortGroup:J?z:void 0,`
	mzdDzdRepl := `H.createElement(DZd,{title:_agFmtModel(g,G),iconDetails:d,reserveIconSlot:f,quotaWarning:L,effortRangeHint:N})),M&&K&&H.createElement(IZd,{baseTitle:_agFmtModel(g,G),effortGroup:J?z:void 0,`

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
			"[web-patch] WARNING: BYOK model display formatter patterns did not match (xGc=%v, fV=%v, tZd=%v, SZd_eg=%v, MZd=%v)\n",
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

	// 0. Group BYOK ::effort= variants cleanly inside vGc / XU.
	rbTarget := `for(let [r,t]of d)c.byOption.set(t,{groupKey:b,effort:r})}WU.set(a,c);return a}}`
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
		`a.set(_gk,_d);tGc.set(_d,_l);c.groupsByKey.set(_gk,{displayName:_dn,byEffort:_d,labels:_q,defaultEffort:_de});` +
		`c.groupsByDisplayName.set(_dn,c.groupsByDisplayName.has(_dn)?null:_gk);` +
		`for(let [_ef,_hit]of _be){c.byModelId.has(_hit[0])||c.byModelId.set(_hit[0],{groupKey:_gk,effort:_ef});c.byOption.set(_hit[1],{groupKey:_gk,effort:_ef})}}` +
		`WU.set(a,c);return a}}`
	sbTarget := `var XU=(a,b)=>{if(a.length===0)return new Map;if(b&&Object.keys(b).length>0&&(b=vGc(a,b)))return b;`
	sbRepl := `var XU=(a,b)=>{if(a.length===0)return new Map;if(((b&&Object.keys(b).length>0)||a.some(o=>o?.modelId?.includes("::effort=")))&&(b=vGc(a,b||{})))return b;`
	if strings.Contains(content, rbTarget) && strings.Contains(content, sbTarget) {
		content = strings.Replace(content, rbTarget, rbRepl, 1)
		content = strings.Replace(content, sbTarget, sbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: vGc/XU pattern did not match in main.js")
	}

	// 1. Unlock orchestrator visibility + include all unlocked Google & BYOK models in iV/gV.
	visTarget := `isVisible(a){var b=this.config[a];return b?qpa(b,this.variantSettings.map(c=>c[a]).filter(c=>c!==void 0),this.env)?.visible===!0:!1}`
	visRepl := `isVisible(a){if(a==="orchestratorModel"||a==="orchestratorExecutorModel")return!0;var b=this.config[a];return b?qpa(b,this.variantSettings.map(c=>c[a]).filter(c=>c!==void 0),this.env)?.visible===!0:!1}`
	if strings.Contains(content, visTarget) {
		content = strings.Replace(content, visTarget, visRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: isVisible pattern did not match in main.js")
	}

	xwTarget := `function gV(a,b,c=hV){var d=f=>(f.modelId?CGc.exec(f.modelId)?.[1]:void 0)??VU(f)?.effort??"";for(let f of b==="orchestrator"?c.orchestrators:c.executors)if(b=a.filter(g=>g.modelId!==void 0&&g.modelId.replace(CGc,"")===f),b.length>0)return b.find(g=>d(g)==="high")??b.reduce((g,h)=>FGc.indexOf(d(h))>FGc.indexOf(d(g))?h:g)}`
	xwRepl := `function gV(a,b,c=hV){var d=f=>(f.modelId?CGc.exec(f.modelId)?.[1]:void 0)??VU(f)?.effort??"",_pb=l=>l.find(g=>d(g)==="high")??l.find(g=>d(g)==="medium")??l.reduce((g,h)=>FGc.indexOf(d(h))>FGc.indexOf(d(g))?h:g);for(let f of b==="orchestrator"?c.orchestrators:c.executors)if(b=a.filter(g=>g.modelId!==void 0&&g.modelId.replace(CGc,"")===f),b.length>0)return b.find(g=>d(g)==="high")??b.reduce((g,h)=>FGc.indexOf(d(h))>FGc.indexOf(d(g))?h:g);var _go=a.filter(g=>g&&g.modelId&&g.modelId.indexOf("agy-byok::")!==0);return _go.length>0?_pb(_go):(a.length>0?_pb(a):void 0)}`
	zwTarget := `function iV(a,b,c=hV){var d=new Set(b==="orchestrator"?c.orchestrators:c.executors);return a.filter(f=>!f.disabled&&!f.isCustom&&f.value!==I.Model.UNSPECIFIED&&!fV(f)&&f.modelId!==void 0&&d.has(f.modelId.replace(CGc,"")))}`
	zwRepl := `function iV(a,b,c=hV){/*__agHybridOrchestratorPatch*/var d=new Set(b==="orchestrator"?c.orchestrators:c.executors),_isB=f=>f.modelId.indexOf("agy-byok::")===0,_ok=a.filter(f=>!f.disabled&&f.value!==I.Model.UNSPECIFIED&&!fV(f)&&f.modelId!==void 0&&(_isB(f)||!f.isCustom)),_gm=[],_ge=[],_bm=[];for(let f of _ok){if(_isB(f))_bm.push(f);else if(d.size===0||d.has(f.modelId.replace(CGc,"")))_gm.push(f);else _ge.push(f)}return[..._gm,..._ge,..._bm]}`
	if strings.Contains(content, xwTarget) && strings.Contains(content, zwTarget) {
		content = strings.Replace(content, xwTarget, xwRepl, 1)
		content = strings.Replace(content, zwTarget, zwRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: gV/iV pattern did not match in main.js")
	}

	// 2. Separate Google Account vs Custom API Key rows in LHc.
	xbTarget := "var LHc=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l})=>{var m=hOb();(0,H.useContext)(HHc);var n=u=>{if(l!==void 0)a:switch(u){case \"default\":break a;case \"model\":break a;case \"effort_level\":break a;default:throw Error(`Unhandled orchestrator option kind: ${u}`);}},p=u=>u?ZU(u,b)??$U(u,b)?.base:void 0,q=p(c),r=p(d),t=(0,H.useMemo)(()=>a.some(u=>u.kind===\"model\"?PGc(u.option.iconDetails):!!lV(...Array.from(u.group.byEffort.values(),\n" +
		"v=>v.iconDetails))),[a]);return H.createElement(H.Fragment,null,g&&H.createElement(H.Fragment,null,H.createElement(MK,{\"data-testid\":\"orchestrator-picker-default\",selected:g.selected,className:t?\"gap-1.5!\":void 0,onClick:u=>{n(\"default\",u.currentTarget);g.onPick();m()}},H.createElement(mV,{iconDetails:void 0,reserveSlot:t}),H.createElement(\"span\",{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"\"Default (Gemini Pro)\")),a.length>0&&H.createElement(QK,null)),a.map(u=>{if(u.kind===\"model\"||k){var v=u.kind===\"family\"&&d!==void 0&&r===u.groupKey;let A=u.kind===\"family\"?v?d:u.group.byEffort.get(aV(b,k?void 0:c,u.groupKey)??u.group.efforts[0])??u.group.byEffort.get(u.group.efforts[0]):u.option;if(!A)return null;v=u.kind===\"family\"?u.groupKey:u.option.value;var x=u.kind===\"family\"?u.group.base:k?DGc(u.option,b,!0):u.option.label;let C=u.kind===\"family\"?q===u.groupKey:u.option.value===c?.value;u=\n" +
		"u.kind===\"family\"?lV(C?c?.iconDetails:void 0,A.iconDetails,...Array.from(u.group.byEffort.values(),D=>D.iconDetails)):lV(u.option.iconDetails);return H.createElement(MK,{key:v,\"data-testid\":\"orchestrator-picker-row\",\"data-model-label\":x,selected:C,className:t?\"gap-1.5!\":void 0,onClick:D=>{n(\"model\",D.currentTarget);f(A);m()}},H.createElement(mV,{iconDetails:u,reserveSlot:t}),H.createElement(\"span\",{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"x))}var y=u.group;u=u.groupKey;v=q===u;var z=aV(b,c,u)??y.efforts[0];x=y.byEffort.get(z);x=lV(x?.iconDetails,...Array.from(y.byEffort.values(),A=>A.iconDetails));var B=A=>{var C=y.byEffort.get(A);return C?dV(A,b,C):A};return H.createElement(TK,{key:u,title:y.base},H.createElement(UK,{selected:v,\"data-testid\":\"orchestrator-picker-row\",\"data-model-base\":y.base,onDesktopClick:()=>{var A=y.byEffort.get(z);A&&(n(\"model\"),f(A),m())}},H.createElement(mV,{iconDetails:x,reserveSlot:t}),H.createElement(\"span\",\n" +
		"{className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] text-left\"},y.base),H.createElement(\"span\",{className:\"shrink-0 opacity-70 supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},B(z))),H.createElement(LK,{side:\"right\",\n" +
		"align:\"start\",collisionBoundary:h,className:\"min-w-40\"},H.createElement(OK,{value:v?z:\"\",onValueChange:A=>{if(A=y.byEffort.get(A))n(\"effort_level\"),f(A),m()}},y.efforts.map(A=>H.createElement(PK,{key:A,value:A},H.createElement(\"span\",{\"data-testid\":\"orchestrator-picker-effort\",\"data-effort\":A},B(A)))))))}))};"

	xbRepl := "var LHc=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>{var m=hOb();(0,H.useContext)(HHc);var n=u=>{if(l!==void 0)a:switch(u){case \"default\":break a;case \"model\":break a;case \"effort_level\":break a;default:throw Error(`Unhandled orchestrator option kind: ${u}`);}},p=u=>u?ZU(u,b)??$U(u,b)?.base:void 0,q=p(c),r=p(d),t=(0,H.useMemo)(()=>a.some(u=>u.kind===\"model\"?PGc(u.option.iconDetails):!!lV(...Array.from(u.group.byEffort.values(),v=>v.iconDetails))),[a])," +
		`_agDl=o=>_agFmtModel(o),` +
		`_agCl={display:"-webkit-box",WebkitBoxOrient:"vertical",WebkitLineClamp:"2",overflow:"hidden",overflowWrap:"anywhere"},` +
		`_hideByok=!!(_hm&&!_hm.enabled),_showHyb=!!(_hm&&_hm.enabled),_cloudBlk=!!(_hm&&_hm.isCloudRemote),` +
		`_hp=_showHyb?p(_hm.plannerOpt):void 0,_hpVal=_showHyb?_hm.plannerOpt?.value:void 0,` +
		`_he=_showHyb?(_hm.executorGroupKey??p(_hm.executorOpt)):void 0,_heVal=_showHyb?_hm.executorOpt?.value:void 0,` +
		`_roleTag=(isP,isE)=>isP||isE?H.createElement("span",{className:"shrink-0 text-[10px] font-semibold px-1.5 py-0.5 rounded-full "+(isP?"bg-blue-500/15 text-blue-600 dark:text-blue-400":"bg-emerald-500/15 text-emerald-600 dark:text-emerald-400")},isP&&isE?"Plan+Exec":(isP?"Planner":"Executor")):null,` +
		`_isB=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("o") +
		`)),` +
		`_isBR=u=>u.kind==="model"?_isB(u.option):[...u.group.byEffort.values()].some(_isB),` +
		`_gR=[],_bR=[];a.forEach(u=>{(_isBR(u)?_bR:_gR).push(u)});var _showB=!(_hideByok&&_gR.length>0);` +
		`var _rr=u=>{if(u.kind==="model"||k){var v=u.kind==="family"&&d!==void 0&&r===u.groupKey;let A=u.kind==="family"?v?d:u.group.byEffort.get(aV(b,k?void 0:c,u.groupKey)??u.group.efforts[0])??u.group.byEffort.get(u.group.efforts[0]):u.option;if(!A)return null;v=u.kind==="family"?u.groupKey:u.option.value;var x=u.kind==="family"?u.group.base:k?DGc(u.option,b,!0):u.option.label;let _isFam=u.kind==="family",C=_isFam?q===u.groupKey:u.option.value===c?.value;u=u.kind==="family"?lV(C?c?.iconDetails:void 0,A.iconDetails,...Array.from(u.group.byEffort.values(),D=>D.iconDetails)):lV(u.option.iconDetails);let _ib=_isB(A),_cb=_cloudBlk&&_ib,_isP=_showHyb&&(_isFam?_hp===v:A.value===_hpVal),_isE=_showHyb&&(_isFam?_he===v:A.value===_heVal),_rt=_roleTag(_isP,_isE),_cn=[(t?"gap-1.5!":""),((_ib||_rt)?"justify-between gap-2":"")].filter(Boolean).join(" ")||void 0;return H.createElement(MK,{key:v,"data-testid":"orchestrator-picker-row","data-model-label":x,selected:C,disabled:_cb,className:_cn,onClick:D=>{if(_cb)return;n("model",D.currentTarget);f(A);m()}},H.createElement("span",{className:"flex items-center gap-1.5 min-w-0 flex-1"},H.createElement(mV,{iconDetails:u,reserveSlot:t}),H.createElement("span",{className:"min-w-0 flex-1",style:_agCl,title:x},_agDl(x))),(_ib||_rt)&&H.createElement("span",{className:"shrink-0 inline-flex items-center gap-1"},_rt,_ib&&H.createElement("span",{className:"text-[10px] px-1 rounded border opacity-65"},_cb?"Local / Desktop only":"API Key")))}var y=u.group,_cbFam=_cloudBlk&&_isBR(u);u=u.groupKey;v=q===u;var z=aV(b,c,u)??y.efforts[0];x=y.byEffort.get(z);x=lV(x?.iconDetails,...Array.from(y.byEffort.values(),A=>A.iconDetails));var B=A=>{var C=y.byEffort.get(A);return C?dV(A,b,C):A},_isP=_showHyb&&_hp===u,_isE=_showHyb&&_he===u,_rt=_roleTag(_isP,_isE);return H.createElement(TK,{key:u,title:y.base},H.createElement(UK,{selected:v,disabled:_cbFam,"data-testid":"orchestrator-picker-row","data-model-base":y.base,onDesktopClick:()=>{if(_cbFam)return;var A=y.byEffort.get(z);A&&(n("model"),f(A),m())}},H.createElement(mV,{iconDetails:x,reserveSlot:t}),H.createElement("span",{className:"min-w-0 flex-1 text-left",style:_agCl,title:y.base},_agDl(y.base)),H.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-70"},_cbFam?"Local / Desktop only":B(z)),_rt),H.createElement(LK,{side:"right",align:"start",collisionBoundary:h,className:"min-w-40"},H.createElement(OK,{value:v?z:"",onValueChange:A=>{if(_cbFam)return;if(A=y.byEffort.get(A))n("effort_level"),f(A),m()}},y.efforts.map(A=>H.createElement(PK,{key:A,value:A},H.createElement("span",{"data-testid":"orchestrator-picker-effort","data-effort":A},B(A)))))))};` +
		`return H.createElement(H.Fragment,null,` +
		`_showHyb&&H.createElement("div",{className:"mx-1.5 my-1 px-2 py-1.5 rounded-md border text-[11px] leading-tight bg-emerald-500/10 border-emerald-500/30"},H.createElement("div",{className:"flex items-center justify-between gap-2 font-semibold"},H.createElement("span",null,"Hybrid Orchestrator"),H.createElement("span",{className:"text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/20 text-emerald-600 dark:text-emerald-400"},"ON")),H.createElement("div",{className:"opacity-80 truncate mt-0.5"},"Planner: ",_hm.plannerLabel),H.createElement("div",{className:"opacity-80 truncate"},"Executor: ",_hm.executorLabel)),` +
		`g&&H.createElement(H.Fragment,null,H.createElement(MK,{"data-testid":"orchestrator-picker-default",selected:g.selected,className:t?"gap-1.5!":void 0,onClick:u=>{n("default",u.currentTarget);g.onPick();m()}},H.createElement(mV,{iconDetails:void 0,reserveSlot:t}),H.createElement("span",{className:"truncate"},"Default (Gemini Pro)")),(_gR.length>0||(_showB&&_bR.length>0))&&H.createElement(QK,null)),` +
		`(_showB&&_bR.length>0)?H.createElement(H.Fragment,null,_gR.length>0&&H.createElement("div",{className:"px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground"},"Google Account"),_gR.map(_rr),_gR.length>0&&H.createElement(QK,null),H.createElement("div",{className:"px-2 pt-1 pb-0.5 text-[11px] font-medium text-muted-foreground"},_cloudBlk?"Custom API Key (Local / Desktop only)":"Custom API Key"),_bR.map(_rr)):_gR.map(_rr))};`

	if strings.Contains(content, xbTarget) {
		content = strings.Replace(content, xbTarget, xbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: LHc pattern did not match in main.js")
	}

	// 3. Expose live window.__agOrchestratorBridge from KHc.
	wbTarget := "KHc=a=>{var b=a.setSelectedModel,c=pk(),d=c.get(\"inputComponent\");c=c.get(\"models\");var f=a.hidePlanAndUsage===\n" +
		"!0,g=a.hideHeaderRefresh===!0,h=!f&&d?.showModelUsage===!0,k=c?.hideThinkingEffort===!0;d=c?.enableModelModePresets===!0;var l=(0,H.useMemo)(()=>a.customModels??[],[a.customModels]),m=(0,H.useMemo)(()=>a.bestOfNConfig??{isBestOfNEnabled:!1,setIsBestOfNEnabled:()=>{},selectedBestOfNModels:[],setSelectedBestOfNModels:()=>{}},[a.bestOfNConfig]),n=m.isBestOfNEnabled,{serverConfig:p,isModePresetsActive:q}=qHc({enableModelModePresets:d,disableModePresets:a.disableModePresets===!0,isBestOfNEnabled:n,userStatus:a.userStatus}),\n" +
		"r=yHc(a.modelSorts),t=a.groupedModels??a.userStatus?.cascadeModelConfigData?.groupedModels,u=(0,H.useMemo)(()=>XU(a.modelOptions,t),[a.modelOptions,t]),v=AHc(a.orchestratorPick),x=KGc(v),y=(0,H.useMemo)(()=>v?iV(a.modelOptions,\"orchestrator\",x):FHc,[v,a.modelOptions,x]),z=(0,H.useMemo)(()=>v?iV(a.modelOptions,\"executor\",x):FHc,[v,a.modelOptions,x]),B=!q&&y.length>0,A=(0,H.useMemo)(()=>gV(y,\"orchestrator\",x),[y,x]),C=(0,H.useMemo)(()=>y.length>0?XU(y,t):EHc,[y,t]),D=(0,H.useMemo)(()=>n?r:r.map(L=>\n" +
		"{if(k)var K=zGc(L.options,u);else{var M=L.options;K=WU.has(u);let P=new Set,N=[];for(let Q of M){M=ZU(Q,u);let R=M!==void 0?u.get(M):void 0;M===void 0||!R||R.size<2?N.push(Q):P.has(M)||(P.add(M),N.push(K&&Q.disabled?R.values().next().value??Q:Q))}K=N}return{...L,options:B?HGc(K):K}}),[r,u,k,B,n]),E=a.supportsCustomModels??!1,G=a.showCustomModelHeader??!1,F=(0,H.useMemo)(()=>D.some(L=>L.options.some(K=>!!pV({model:K,selectedModel:a.selectedModel,effortIndex:u,hideThinkingEffort:k,isBestOfNEnabled:n,\n" +
		"collapseOrchestrators:B}).iconDetails))||G&&l.some(L=>PGc(L.iconDetails)),[D,n,B,u,k,a.selectedModel,G,l]),J=a.isModelListLoading??!1;d=(0,H.useMemo)(()=>({groups:D,modelOptions:a.modelOptions,selectedModel:a.selectedModel,setSelectedModel:b,effortIndex:u,hideThinkingEffort:k,orchestratorPlanners:y,orchestratorExecutors:z,orchestratorPlannerIndex:C,orchestratorDefaultPlanner:A,orchestratorPick:a.orchestratorPick,hasModelIcons:F,contextWindow:a.contextWindow,open:a.open,setIsOpen:a.setIsOpen,refreshModels:a.refreshModels,\n" +
		"userStatus:a.userStatus,customModels:l,onAddCustomModel:a.onAddCustomModel,onEditCustomModel:a.onEditCustomModel,supportsCustomModels:E,showCustomModelHeader:G,isModelListLoading:J,emptyMessage:a.emptyMessage,hidePlanAndUsage:f,hideHeaderRefresh:g,bestOfNConfig:m,showModelQuota:h,isModePresetsActive:q}),[D,a.modelOptions,a.selectedModel,b,u,k,y,z,C,A,a.orchestratorPick,F,a.contextWindow,a.open,a.setIsOpen,a.refreshModels,a.userStatus,l,a.onAddCustomModel,a.onEditCustomModel,E,G,J,a.emptyMessage,f,\n" +
		`g,m,h,q]);return H.createElement(wHc,{isModePresetsActive:q,showModelQuota:h,open:a.open,isModelListLoading:J,serverConfig:p,selectedModel:a.selectedModel,modelOptions:a.modelOptions,customModels:l,groups:D,effortIndex:u,setSelectedModel:b},H.createElement(GHc.Provider,{value:d},a.children))};`

	wbRepl := "KHc=a=>{var b=a.setSelectedModel,c=pk(),d=c.get(\"inputComponent\");c=c.get(\"models\");var f=a.hidePlanAndUsage===\n" +
		"!0,g=a.hideHeaderRefresh===!0,h=!f&&d?.showModelUsage===!0,k=c?.hideThinkingEffort===!0;d=c?.enableModelModePresets===!0;var l=(0,H.useMemo)(()=>a.customModels??[],[a.customModels]),m=(0,H.useMemo)(()=>a.bestOfNConfig??{isBestOfNEnabled:!1,setIsBestOfNEnabled:()=>{},selectedBestOfNModels:[],setSelectedBestOfNModels:()=>{}},[a.bestOfNConfig]),n=m.isBestOfNEnabled,{serverConfig:p,isModePresetsActive:q}=qHc({enableModelModePresets:d,disableModePresets:a.disableModePresets===!0,isBestOfNEnabled:n,userStatus:a.userStatus}),\n" +
		`r=yHc(a.modelSorts),t=a.groupedModels??a.userStatus?.cascadeModelConfigData?.groupedModels,u=(0,H.useMemo)(()=>XU(a.modelOptions,t),[a.modelOptions,t]),v=AHc(a.orchestratorPick),x=KGc(v),y=(0,H.useMemo)(()=>v?iV(a.modelOptions,"orchestrator",x):FHc,[v,a.modelOptions,x]),z=(0,H.useMemo)(()=>v?iV(a.modelOptions,"executor",x):FHc,[v,a.modelOptions,x]),B=!q&&y.length>0,A=(0,H.useMemo)(()=>gV(y,"orchestrator",x),[y,x]),C=(0,H.useMemo)(()=>y.length>0?XU(y,t):EHc,[y,t]),` +
		`[_agHybTick,_setAgHybTick]=(0,H.useState)(0),` +
		`_agMl=(0,H.useContext)(zl),_agPVal=Cl("orchestratorModel",!0)??I.Model.UNSPECIFIED,_agEVal=Cl("orchestratorExecutorModel",!0)??I.Model.UNSPECIFIED,` +
		`_agPlanners=(y&&y.length>0)?y:(a.modelOptions||[]).filter(o=>!o.disabled&&o.value!==I.Model.UNSPECIFIED&&!fV(o)&&o.modelId),` +
		`_agExecutors=(z&&z.length>0)?z:_agPlanners,_agOrchOpt=EGc(a.modelOptions||[]),` +
		`_agEffP=(_agPVal!==I.Model.UNSPECIFIED?_agPlanners.find(o=>o.value===_agPVal):void 0)||A||_agPlanners[0],` +
		`_agEffE=(_agEVal!==I.Model.UNSPECIFIED?_agExecutors.find(o=>o.value===_agEVal):void 0)||gV(_agExecutors,"executor",x)||_agExecutors[0],` +
		`_agHybCfg=(()=>{try{var _r=localStorage.getItem("agy_hybrid_orchestrator_v1");return _r?JSON.parse(_r):null}catch(_){return null}})(),` +
		`_agIsBOpt=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)||` +
		byokValueRangeJS("o") +
		`)),` +
		`_agHybOn=(_agHybCfg&&typeof _agHybCfg.enabled==="boolean")?_agHybCfg.enabled:((_agPVal!==I.Model.UNSPECIFIED&&_agIsBOpt(_agEffP))||(_agEVal!==I.Model.UNSPECIFIED&&_agIsBOpt(_agEffE))),` +
		`_agOrchOpt=(function(){if(_agHybOn){var _ho=(a.modelOptions||[]).find(o=>!o.disabled&&fV(o)&&(o.modelId==="gemini-pro-orchestrator-hybrid"||o.tagTitle==="Hybrid"||o.value===2650));if(_ho&&!(a.isCloudRemote&&(_ho.modelId==="gemini-pro-orchestrator-hybrid"||_ho.tagTitle==="Hybrid"||_ho.value===2650)))return _ho}return _agOrchOpt})(),` +
		"D=(0,H.useMemo)(()=>n?r:r.map(L=>\n" +
		"{if(k)var K=zGc(L.options,u);else{var M=L.options;K=WU.has(u);let P=new Set,N=[];for(let Q of M){M=ZU(Q,u);let R=M!==void 0?u.get(M):void 0;M===void 0||!R||R.size<2?N.push(Q):P.has(M)||(P.add(M),N.push(K&&Q.disabled?R.values().next().value??Q:Q))}K=N}return{...L,options:B?HGc(K):K}}),[r,u,k,B,n]),E=a.supportsCustomModels??!1,G=a.showCustomModelHeader??!1,F=(0,H.useMemo)(()=>D.some(L=>L.options.some(K=>!!pV({model:K,selectedModel:a.selectedModel,effortIndex:u,hideThinkingEffort:k,isBestOfNEnabled:n,\n" +
		`collapseOrchestrators:B}).iconDetails))||G&&l.some(L=>PGc(L.iconDetails)),[D,n,B,u,k,a.selectedModel,G,l]),J=a.isModelListLoading??!1;` +
		`(0,H.useEffect)(()=>{var _h=()=>_setAgHybTick(K=>K+1);window.addEventListener("agy:hybrid-orch-changed",_h);return()=>window.removeEventListener("agy:hybrid-orch-changed",_h)},[]);` +
		`(0,H.useEffect)(()=>{var _br={getState:()=>{var _byokOnly=typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,fmt=o=>{var _gk=ZU(o,u)||"",_tw=$U(o,u),_vb=xGc(o,u),_ef=_vb&&_vb.effort?_vb.effort:"",_efL=_ef?dV(_ef,u,o):"",_def=_gk?(aV(u,void 0,_gk)||""):"",_rawLbl=o.label||o.modelId||String(o.value),_fmtLbl=_agFmtModel(_rawLbl,o),_isB=!!((o.modelId&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.modelId)))||(o.label&&/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.label))||_agIsBOpt(o)||_byokOnly);return{value:o.value,modelId:o.modelId||"",label:_fmtLbl,isByok:_isB,tagTitle:o.tagTitle||"",disabled:!!o.disabled,groupKey:_gk,baseName:_tw?_agFmtModel(_tw.base,o):(_vb?_vb.name:_fmtLbl),effort:_ef,effortLabel:_efL,defaultEffort:_def}};return{available:!!_agOrchOpt,isCloudRemote:!!a.isCloudRemote,isOrchestratorSelected:!!fV(a.selectedModel),hybridEnabled:!!_agHybOn,savedHybrid:_agHybCfg,selectedModelLabel:a.selectedModel?_agFmtModel(a.selectedModel.label,a.selectedModel):"",selectedModelId:a.selectedModel?.modelId||"",orchestratorOption:_agOrchOpt?fmt(_agOrchOpt):null,plannerValue:_agPVal,executorValue:_agEVal,effectivePlanner:_agEffP?fmt(_agEffP):null,effectiveExecutor:_agEffE?fmt(_agEffE):null,planners:_agPlanners.map(fmt),executors:_agExecutors.map(fmt)}},` +
		`setModels:async(pv,ev)=>{var st=_agMl?.getState?.();if(!st)return!1;pv=typeof pv==="number"?pv:I.Model.UNSPECIFIED;ev=typeof ev==="number"?ev:I.Model.UNSPECIFIED;if(typeof st.setPrefValues==="function"){await st.setPrefValues({orchestratorModel:pv,orchestratorExecutorModel:ev});return!0}if(typeof st.setPrefValue==="function"){await st.setPrefValue("orchestratorModel",pv);await st.setPrefValue("orchestratorExecutorModel",ev);return!0}return!1},` +
		`setDefault:async()=>{var st=_agMl?.getState?.();if(!st)return!1;if(typeof st.setPrefValues==="function"){await st.setPrefValues({orchestratorModel:I.Model.UNSPECIFIED,orchestratorExecutorModel:I.Model.UNSPECIFIED});return!0}if(typeof st.setPrefValue==="function"){await st.setPrefValue("orchestratorModel",I.Model.UNSPECIFIED);await st.setPrefValue("orchestratorExecutorModel",I.Model.UNSPECIFIED);return!0}return!1},` +
		`selectOrchestrator:()=>{if(_agOrchOpt&&!(a.isCloudRemote&&(_agOrchOpt.modelId==="gemini-pro-orchestrator-hybrid"||_agOrchOpt.tagTitle==="Hybrid"||_agOrchOpt.value===2650))&&typeof b==="function"){b(_agOrchOpt);try{a.orchestratorPick?.select?.(I.Model.UNSPECIFIED)}catch(_){}return!0}return!1},` +
		`setHybridEnabled:async(en,pv,ev)=>{var cur=null;try{var r0=localStorage.getItem("agy_hybrid_orchestrator_v1");cur=r0?JSON.parse(r0):null}catch(_){}var ok=!1;if(en){var np=typeof pv==="number"?pv:(_agPVal!==I.Model.UNSPECIFIED?_agPVal:(cur&&typeof cur.plannerValue==="number"?cur.plannerValue:0));var ne=typeof ev==="number"?ev:(_agEVal!==I.Model.UNSPECIFIED?_agEVal:(cur&&typeof cur.executorValue==="number"?cur.executorValue:0));try{localStorage.setItem("agy_hybrid_orchestrator_v1",JSON.stringify({enabled:!0,plannerValue:np,executorValue:ne}))}catch(_){}ok=await _br.setModels(np,ne);_br.selectOrchestrator()}else{var sp=_agPVal!==I.Model.UNSPECIFIED?_agPVal:(cur&&typeof cur.plannerValue==="number"?cur.plannerValue:0);var se=_agEVal!==I.Model.UNSPECIFIED?_agEVal:(cur&&typeof cur.executorValue==="number"?cur.executorValue:0);try{localStorage.setItem("agy_hybrid_orchestrator_v1",JSON.stringify({enabled:!1,plannerValue:sp,executorValue:se}))}catch(_){}ok=await _br.setDefault();if(fV(a.selectedModel)&&(a.selectedModel.modelId==="gemini-pro-orchestrator-hybrid"||a.selectedModel.tagTitle==="Hybrid")&&typeof b==="function"){var _gf=_agPlanners.find(o=>!_agIsBOpt(o))||_agPlanners[0];if(_gf)b(_gf)}}try{window.dispatchEvent(new CustomEvent("agy:hybrid-orch-changed"))}catch(_){}return ok}};window.__agOrchestratorBridge=_br;` +
		`try{if(!window.__agHybReplayDone){var _pc0=localStorage.getItem("agy_hybrid_orchestrator_v1"),_pc=_pc0?JSON.parse(_pc0):null;if(_pc&&_pc.enabled===!0&&_agPVal===I.Model.UNSPECIFIED&&_agEVal===I.Model.UNSPECIFIED){var _pp=typeof _pc.plannerValue==="number"?_pc.plannerValue:0,_pe=typeof _pc.executorValue==="number"?_pc.executorValue:0;if(_pp||_pe){window.__agHybReplayDone=!0;Promise.resolve(_br.setModels(_pp,_pe)).then(function(_ok){if(!_ok)return;try{window.dispatchEvent(new CustomEvent("agy:hybrid-orch-changed"))}catch(_){}},function(){})}}}}catch(_){}` +
		`try{window.dispatchEvent(new CustomEvent("agy:orchestrator-bridge-ready"))}catch(_){}return()=>{if(window.__agOrchestratorBridge===_br)delete window.__agOrchestratorBridge}},[a.selectedModel,a.isCloudRemote,_agOrchOpt,_agPVal,_agEVal,_agPlanners,_agExecutors,_agEffP,_agEffE,_agHybOn,A,x,_agMl,b,u,_agHybTick]);` +
		"d=(0,H.useMemo)(()=>({isCloudRemote:!!a.isCloudRemote,groups:D,modelOptions:a.modelOptions,selectedModel:a.selectedModel,setSelectedModel:b,effortIndex:u,hideThinkingEffort:k,orchestratorPlanners:y,orchestratorExecutors:z,orchestratorPlannerIndex:C,orchestratorDefaultPlanner:A,orchestratorExecutorValue:_agEVal,orchestratorExecutorOpt:_agEffE,hybridOrchEnabled:!!_agHybOn,orchestratorPick:a.orchestratorPick,hasModelIcons:F,contextWindow:a.contextWindow,open:a.open,setIsOpen:a.setIsOpen,refreshModels:a.refreshModels,\n" +
		"userStatus:a.userStatus,customModels:l,onAddCustomModel:a.onAddCustomModel,onEditCustomModel:a.onEditCustomModel,supportsCustomModels:E,showCustomModelHeader:G,isModelListLoading:J,emptyMessage:a.emptyMessage,hidePlanAndUsage:f,hideHeaderRefresh:g,bestOfNConfig:m,showModelQuota:h,isModePresetsActive:q}),[a.isCloudRemote,D,a.modelOptions,a.selectedModel,b,u,k,y,z,C,A,_agEVal,_agEffE,_agHybOn,a.orchestratorPick,F,a.contextWindow,a.open,a.setIsOpen,a.refreshModels,a.userStatus,l,a.onAddCustomModel,a.onEditCustomModel,E,G,J,a.emptyMessage,f,\n" +
		`g,m,h,q]);return H.createElement(wHc,{isModePresetsActive:q,showModelQuota:h,open:a.open,isModelListLoading:J,serverConfig:p,selectedModel:a.selectedModel,modelOptions:a.modelOptions,customModels:l,groups:D,effortIndex:u,setSelectedModel:b},H.createElement(GHc.Provider,{value:d},a.children))};`

	if strings.Contains(content, wbTarget) {
		content = strings.Replace(content, wbTarget, wbRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: KHc pattern did not match in main.js")
	}

	// 3a2. tZd quota indicator uses effective Hybrid planner/executor options.
	qqdQuotaTarget := `V=!v&&(!y||x),Z=y&&V?qZd(S,S?cV(S,l):void 0,A):void 0,` +
		`Y=V?y?Z&&Z.remainingFraction<=0?rN(S,F?.useAICredits??!1,F?.availableCredits,` +
		"F?.minimumCreditAmountForUsage,J,Z):void 0:rN(S,F?.useAICredits??!1,F?.availableCredits," +
		"F?.minimumCreditAmountForUsage,J):void 0,\n" +
		`U=V&&(y?Z!==void 0&&Z.remainingFraction<=0:!!Y);Y=U?Y:void 0;` +
		`V=V&&(y?!U&&Z!==void 0&&Z.remainingFraction<.25:` +
		`S?.quotaInfo!=void 0&&S.quotaInfo.remainingFraction>0&&S.quotaInfo.remainingFraction<.2);`

	qqdQuotaRepl := `_agQS=S;if(_agHybOn&&D){var _agIsB=o=>!!(o&&((typeof o.modelId==="string"&&o.modelId.indexOf("agy-byok::")===0)` +
		`||(typeof o.value==="number"&&o.value>=2500&&o.value<=2650))),` +
		`_agP=n.find(ma=>ma.value===G)??r,_agQ=[_agP,_agExecOpt].filter(Boolean);` +
		`if(_agQ.length){var _agG=_agQ.find(o=>!_agIsB(o));_agQS=_agG||_agQ[0]||S}}` +
		`var V=!v&&(!y||x),Z=y&&V?qZd(_agQS,_agQS?cV(_agQS,l):void 0,A):void 0,` +
		`Y=V?y?Z&&Z.remainingFraction<=0?rN(_agQS,F?.useAICredits??!1,F?.availableCredits,` +
		"F?.minimumCreditAmountForUsage,J,Z):void 0:rN(_agQS,F?.useAICredits??!1,F?.availableCredits," +
		"F?.minimumCreditAmountForUsage,J):void 0,\n" +
		`U=V&&(y?Z!==void 0&&Z.remainingFraction<=0:!!Y);Y=U?Y:void 0;` +
		`V=V&&(y?!U&&Z!==void 0&&Z.remainingFraction<.25:` +
		`_agQS?.quotaInfo!=void 0&&_agQS.quotaInfo.remainingFraction>0&&_agQS.quotaInfo.remainingFraction<.2);`

	if strings.Contains(content, qqdQuotaTarget) {
		content = strings.Replace(content, qqdQuotaTarget, qqdQuotaRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: tZd hybrid quota pattern did not match (target=%q)\n", qqdQuotaTarget[:minInt(80, len(qqdQuotaTarget))])
	}

	// 3a3. Composer send-guard (pWd I7a) evaluates effective Hybrid planner/executor pair.
	pwdPrefTarget := `Da=Dl(jj.USE_AI_CREDITS),Ga=P.get("currentWorkspace")?.workspaceUri,`
	pwdPrefRepl := `Da=Dl(jj.USE_AI_CREDITS),` +
		`_agPm=Cl(jj.ORCHESTRATOR_MODEL,!0)??0,_agEm=Cl(jj.ORCHESTRATOR_EXECUTOR_MODEL,!0)??0,_agMo=vl(XA),` +
		`Ga=P.get("currentWorkspace")?.workspaceUri,`
	pwdWkeTarget := `I7a=(0,H.useMemo)(()=>q&&(ed||r)?!0:!(va?Z5b(va,za===void 0?Ca.useAICredits:Da,` +
		`Ca.availableCredits,Ca.minimumCreditAmountForUsage):void 0)?.code,` +
		`[q,ed,r,va,za,Da,Ca.useAICredits,Ca.availableCredits,Ca.minimumCreditAmountForUsage])`
	pwdWkeRepl := `I7a=(0,H.useMemo)(()=>{if(q&&(ed||r))return!0;try{var _hc=null;` +
		`try{var _r=localStorage.getItem("agy_hybrid_orchestrator_v1");_hc=_r?JSON.parse(_r):null}catch(_){}` +
		`var _byokOnly=typeof window!=="undefined"&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isB=v=>typeof v==="number"&&v>=2500&&v<=2650,` +
		`_isBO=o=>!!(o&&(_byokOnly||(typeof o.modelId==="string"&&(o.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(o.modelId)))||_isB(o.value))),` +
		`_hv=(_hc&&typeof _hc.enabled==="boolean")?_hc.enabled:((_agPm!==0&&_isB(_agPm))||(_agEm!==0&&_isB(_agEm))),` +
		`_pc=Jb?.plannerConfig,` +
		`_pm=_agPm!==0?_agPm:((typeof _pc?.planModel==="number"&&_pc.planModel!==va?.value)?_pc.planModel:0),` +
		`_em=_agEm!==0?_agEm:((typeof _pc?.planExecuteConfig?.executionModel==="number")?_pc.planExecuteConfig.executionModel:_pm);` +
		`if(_hv&&fV(va)){` +
		`var _mo=Array.isArray(_agMo)?_agMo:[],` +
		`_pO=_pm?_mo.find(o=>o&&o.value===_pm):void 0,` +
		`_eO=_em?_mo.find(o=>o&&o.value===_em):void 0,` +
		`_pB=(_pm!==0&&_isB(_pm))||_isBO(_pO),` +
		`_eB=(_em!==0&&_isB(_em))||_isBO(_eO);` +
		`if(_pB&&_eB)return!0;` +
		`var _gOpts=[_pO,_eO].filter(o=>o&&!_isBO(o)&&!fV(o));` +
		`if(_gOpts.length>0)return _gOpts.every(o=>!Z5b(o,za===void 0?Ca.useAICredits:Da,Ca.availableCredits,Ca.minimumCreditAmountForUsage)?.code);` +
		`if(va&&(va.modelId==="gemini-pro-orchestrator-hybrid"||va.tagTitle==="Hybrid"))return!0` +
		`}` +
		`}catch(_){}return!(va?Z5b(va,za===void 0?Ca.useAICredits:Da,Ca.availableCredits,Ca.minimumCreditAmountForUsage):void 0)?.code},` +
		`[q,ed,r,va,za,Da,Ca.useAICredits,Ca.availableCredits,Ca.minimumCreditAmountForUsage,Jb,_agPm,_agEm,_agMo])`
	if strings.Contains(content, pwdPrefTarget) && strings.Contains(content, pwdWkeTarget) {
		content = strings.Replace(content, pwdPrefTarget, pwdPrefRepl, 1)
		content = strings.Replace(content, pwdWkeTarget, pwdWkeRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: pWd hybrid send-guard pattern did not match (pref=%v, wke=%v)\n",
			strings.Contains(content, pwdPrefTarget), strings.Contains(content, pwdWkeTarget))
	}

	// 3b. Patch tZd composer model pill to show Hybrid Planner -> Executor when active.
	rldCtxTarget := `var tZd=H.forwardRef(({suppressShortcutTooltip:a,tooltipNote:b,locked:c,...d},f)=>{var {groups:g,selectedModel:h,bestOfNConfig:k,effortIndex:l,hideThinkingEffort:m,orchestratorPlanners:n,orchestratorExecutors:p,orchestratorPlannerIndex:q,orchestratorDefaultPlanner:r,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=qV()`
	rldCtxRepl := `var tZd=H.forwardRef(({suppressShortcutTooltip:a,tooltipNote:b,locked:c,...d},f)=>{var {groups:g,selectedModel:h,bestOfNConfig:k,effortIndex:l,hideThinkingEffort:m,orchestratorPlanners:n,orchestratorExecutors:p,orchestratorPlannerIndex:q,orchestratorDefaultPlanner:r,orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=qV()`
	rldMemoTarget := `else h&&(D?(ra="Orchestrator",Ca=E?"Default (Gemini Pro)":(Ca=n.find(ma=>ma.value===G)??r)?DGc(Ca,q,m):""):(sa=xGc(h,l),ra=m?cV(h,l):sa.name,sa.effort&&(ia=!0,m||(ha=dV(sa.effort,l,h)))));return{label:ra,tooltipContent:ua,effortLabel:ha,hasEffort:ia,plannerLabel:Ca,triggerIconDetails:fa}},[g,S,h,k,Q,R,z.activeModeDefinition,l,m,C,D,n,q,r,E,G])`
	rldMemoRepl := "else h&&(D?(ra=_agHybOn?\"Hybrid\":\"Orchestrator\",Ca=_agHybOn?(E?r:(n.find(ma=>ma.value===G)??r)):void 0,Ca=_agHybOn?((Ca?DGc(Ca,q,m):\"Default\")+(_agExecOpt?(\" \u2192 \"+DGc(_agExecOpt,l,m)):\"\")):(E?\"Default (Gemini Pro)\":(Ca=n.find(ma=>ma.value===G)??r)?DGc(Ca,q,m):\"\")):(sa=xGc(h,l),ra=m?cV(h,l):sa.name,sa.effort&&(ia=!0,m||(ha=dV(sa.effort,l,h)))));return{label:ra,tooltipContent:ua,effortLabel:ha,hasEffort:ia,plannerLabel:Ca,triggerIconDetails:fa}},[g,S,h,k,Q,R,z.activeModeDefinition,l,m,C,D,n,q,r,E,G,_agExecOpt,_agHybOn])"
	if strings.Contains(content, rldCtxTarget) && strings.Contains(content, rldMemoTarget) {
		content = strings.Replace(content, rldCtxTarget, rldCtxRepl, 1)
		content = strings.Replace(content, rldMemoTarget, rldMemoRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: tZd pattern did not match in main.js (ctx=%v, memo=%v)\n",
			strings.Contains(content, rldCtxTarget), strings.Contains(content, rldMemoTarget))
	}

	// 4. Update SZd Orchestrator row to reflect Hybrid ON/OFF and pass hybridMeta to LHc.
	yldCtxTarget := `({model:a})=>{var {setSelectedModel:b,selectedModel:c,bestOfNConfig:d,effortIndex:f,hideThinkingEffort:g,orchestratorPlanners:h,orchestratorExecutors:k,orchestratorPlannerIndex:l,orchestratorDefaultPlanner:m,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=qV()`
	yldCtxRepl := `({model:a})=>{var {setSelectedModel:b,selectedModel:c,bestOfNConfig:d,effortIndex:f,hideThinkingEffort:g,orchestratorPlanners:h,orchestratorExecutors:k,orchestratorPlannerIndex:l,orchestratorDefaultPlanner:m,orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=qV()`
	yldRowTarget := "if(u.kind===\"orchestrator\"&&D){K=u.orchestratorActive;let ba=u.keptRow,ea=h.find(aa=>aa.value===z)??m;T=A?void 0:h.find(aa=>\n" +
		"aa.value===C)??ea;Y=chrome.i18n.getMessage(\"8115180886332208306\");Y=A?\"Default (Gemini Pro)\":T?DGc(T,l,g):Y;X=()=>{D(B?\"default\":I.Model.UNSPECIFIED);b(ba)};return H.createElement(TK,{title:\"Orchestrator\"},H.createElement(UK,{selected:K,disabled:R,\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Orchestrator\",onDesktopClick:()=>{b(ba)}},H.createElement(mV,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:S,className:\"shrink-0 text-sm text-left supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))]\"},\n" +
		"\"Orchestrator\"),H.createElement(\"span\",{\"data-testid\":\"model-selector-orchestrator-model\",className:\"min-w-0 overflow-x-clip text-ellipsis whitespace-nowrap supports-[text-box:trim-both_cap_alphabetic]:[text-box:trim-both_cap_alphabetic] supports-[text-box:trim-both_cap_alphabetic]:my-[max(0px,calc((1lh-1cap)/2))] opacity-70 text-sm\"},Y),J&&H.createElement(CZd,{modelWarning:J}),H.createElement(W4,{option:R?a:RZd()})),H.createElement(LK,{side:\"right\",align:\"start\",className:\"min-w-56\"},H.createElement(LHc,\n" +
		`{rows:E,index:l,selected:K?T:void 0,defaultOption:y?{selected:K&&A,onPick:X}:void 0,defaultModelOption:ea,onPick:aa=>{aa=aa.value;D((y?B&&aa===ea?.value:aa===ea?.value)?I.Model.UNSPECIFIED:aa);b(ba)},submenuCollisionBoundary:"viewport",hideThinkingEffort:g,veKey:"v211"})))}`

	yldRowRepl := "if(u.kind===\"orchestrator\"&&D){K=u.orchestratorActive;let ba=u.keptRow,ea=h.find(aa=>aa.value===z)??m;let _agSynth=ba.modelId===\"gemini-pro-orchestrator-hybrid\"||ba.tagTitle===\"Hybrid\";if(_agSynth&&_agIsCloud)return H.createElement(MK,{\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Hybrid Orchestrator\",disabled:!0,className:\"justify-between gap-2\"},H.createElement(\"span\",{className:\"flex-1 min-w-0 text-sm text-left\"},\"Hybrid Orchestrator\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap\"},H.createElement(W4,{option:{tagTitle:\"Local / Desktop only\",tagDescription:\"Hybrid Orchestrator using Custom API Key models is unavailable on Cloud Remote.\"}})));if(_agSynth&&!_agHybOn)return H.createElement(MK,{\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Hybrid Orchestrator\",className:\"justify-between gap-2\",onClick:()=>{window.__agOpenAiModelsModal?.(null,\"orchestrator\")}},H.createElement(\"span\",{className:\"flex-1 min-w-0 text-sm text-left\"},\"Hybrid Orchestrator\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap opacity-60 text-xs\"},\"Off \u2014 tap to enable\"),H.createElement(\"span\",{className:\"shrink-0 whitespace-nowrap\"},H.createElement(W4,{option:{tagTitle:\"Off\",tagDescription:\"Enable Hybrid Orchestrator to pair Google Account & Custom API Key models\"}})));T=A?void 0:h.find(aa=>aa.value===C)??ea;let _agPlanOpt=T??ea;let _agExecShown=_agHybOn?((_agExecVal&&_agExecVal!==I.Model.UNSPECIFIED?k.find(aa=>aa.value===_agExecVal):void 0)||_agDefExecOpt):void 0;Y=chrome.i18n.getMessage(\"8115180886332208306\");Y=_agHybOn&&_agExecShown?((_agPlanOpt?DGc(_agPlanOpt,l,g):\"Default\")+\" \u2192 \"+DGc(_agExecShown,f,g)):(A?\"Default (Gemini Pro)\":T?DGc(T,l,g):Y);let _agOrchBadge=R?a:(_agHybOn?{tagTitle:\"Hybrid\",tagDescription:\"Hybrid Orchestrator pairing Google Account & Custom API Key\"}:RZd());let _agHybMeta={enabled:!!_agHybOn,isCloudRemote:!!_agIsCloud,plannerOpt:_agPlanOpt,executorOpt:_agExecShown,plannerLabel:_agPlanOpt?DGc(_agPlanOpt,l,g):\"Default (Gemini Pro)\",executorLabel:_agExecShown?DGc(_agExecShown,f,g):\"Auto\",executorGroupKey:_agExecShown?(ZU(_agExecShown,f)??$U(_agExecShown,f)?.base):void 0};X=()=>{D(B?\"default\":I.Model.UNSPECIFIED);b(ba)};return H.createElement(TK,{title:_agHybOn?\"Hybrid Orchestrator\":\"Orchestrator\"},H.createElement(UK,{selected:K,disabled:R,\n" +
		"\"data-testid\":\"model-selector-orchestrator\",\"data-model-label\":\"Orchestrator\",onDesktopClick:()=>{b(ba)}},H.createElement(mV,{iconDetails:v,reserveSlot:p}),H.createElement(\"span\",{ref:S,className:\"shrink-0 text-sm text-left\"},_agHybOn?\"Hybrid\":\"Orchestrator\"),H.createElement(\"span\",{\"data-testid\":\"model-selector-orchestrator-model\",className:\"min-w-0 flex-1 opacity-70 text-sm\",title:Y,style:{display:\"-webkit-box\",WebkitBoxOrient:\"vertical\",WebkitLineClamp:\"2\",overflow:\"hidden\",overflowWrap:\"anywhere\"}},_agFmtModel(Y,ba)),J&&H.createElement(CZd,{modelWarning:J}),H.createElement(W4,{option:_agOrchBadge})),\n" +
		"H.createElement(LK,{side:\"right\",align:\"start\",className:\"min-w-56\"},H.createElement(LHc,{rows:E,index:l,selected:K?T:void 0,defaultOption:y?{selected:K&&A,onPick:X}:void 0,defaultModelOption:ea,hybridMeta:_agHybMeta,onPick:aa=>{aa=aa.value;D((y?B&&aa===ea?.value:aa===ea?.value)?I.Model.UNSPECIFIED:aa);b(ba)},submenuCollisionBoundary:\"viewport\",hideThinkingEffort:g,veKey:\"v211\"}),H.createElement(QK,null),H.createElement(MK,{onClick:()=>{window.__agOpenAiModelsModal?.(null,\"orchestrator\")}},H.createElement(\"span\",{className:\"text-xs text-primary\"},_agHybOn?\"Configure / Disable Hybrid Orchestrator\u2026\":\"Enable Hybrid Orchestrator\u2026\"))))}"

	if strings.Contains(content, yldCtxTarget) && strings.Contains(content, yldRowTarget) {
		content = strings.Replace(content, yldCtxTarget, yldCtxRepl, 1)
		content = strings.Replace(content, yldRowTarget, yldRowRepl, 1)
		modified = true
	} else {
		fmt.Fprintf(os.Stderr, "[web-patch] WARNING: SZd pattern did not match in main.js (ctx=%v, row=%v)\n",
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
			`sidebarComponent:{feature:{layout:"SIDEBAR",defaultCollapsed:!1,peekOnHover:!1,showWslLabel:!1},applyFirst:[{runtimeGating:{host:[fj.Extension]},feature:{layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:!0}}],`,
			`sidebarComponent:{feature:{layout:"SIDEBAR",defaultCollapsed:!1,peekOnHover:!1,showWslLabel:!1},applyFirst:[{runtimeGating:{host:[fj.Extension]},feature:{layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:!0}},{runtimeGating:{host:[fj.Web.Desktop]},feature:{/*__agDesktopPortraitPatch*/layout:"RESPONSIVE",hideSidebar:!1,defaultCollapsed:typeof window!=="undefined"&&window.innerWidth<768}}],`,
		},
		{
			`auxPaneComponent:{feature:{location:"sidebar",bottomTerminalPanelEnabled:!1,overviewPanelMode:"full"},applyAll:[{runtimeGating:{host:[fj.Extension]},feature:{location:"responsive",closeSidePanelPopoverOnNavigation:!0}},`,
			`auxPaneComponent:{feature:{location:"sidebar",bottomTerminalPanelEnabled:!1,overviewPanelMode:"full"},applyAll:[{runtimeGating:{host:[fj.Extension]},feature:{location:"responsive",closeSidePanelPopoverOnNavigation:!0}},{runtimeGating:{host:[fj.Web.Desktop]},feature:{location:"responsive",closeSidePanelPopoverOnNavigation:!0}},`,
		},
		{
			`touchInput:{feature:{enabled:!1},applyFirst:[{runtimeGating:{host:h1e},feature:{enabled:!0}}]}`,
			`touchInput:{feature:{enabled:!1},applyFirst:[{runtimeGating:{host:h1e},feature:{enabled:!0}},{runtimeGating:{host:[fj.Web.Desktop]},feature:{enabled:typeof window!=="undefined"&&(!!window.Android||navigator.maxTouchPoints>0)}}]}`,
		},
		{
			`m=k.get("settingsNavigation")?.modalFullScreen===!0,`,
			`_agNarrow=dcc()<1,m=k.get("settingsNavigation")?.modalFullScreen===!0||_agNarrow,`,
		},
		{
			`function JK({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var m=wK(),`,
			`function JK({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var _agNarrowMenu=dcc()<2,m=wK()||(_agNarrowMenu&&vK()),`,
		},
		{
			`function KK({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=H.useContext(HK),k=wK();`,
			`function KK({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=H.useContext(HK),_agNarrowMenu=dcc()<2,k=wK()||(_agNarrowMenu&&vK());`,
		},
		{
			`var a_d=["impression"],b_d=({modelListFootnote:a,footerExtra:b})=>{var c=wK(),`,
			`var a_d=["impression"],b_d=({modelListFootnote:a,footerExtra:b})=>{var _agNarrowMenu=dcc()<2,c=wK()||(_agNarrowMenu&&vK()),`,
		},
		{
			`isModelListLoading:z,finalFocus:P?J:void 0,modelListFootnote:ua,`,
			`isModelListLoading:z,/*__agComposerMenusPatch*/finalFocus:!1,modelListFootnote:ua,`,
		},
		{
			`H.createElement(LK,{side:b,align:"end",offset:6,"data-testid":"permissions-menu",`,
			`H.createElement(LK,{side:b,align:"end",offset:6,finalFocus:!1,"data-testid":"permissions-menu",`,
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

// PatchCustomizationsStoreBridge (16/26) exposes live CustomizationsStore (cLc) on window.__agCustomizationsStore.
func PatchCustomizationsStoreBridge(content string) (string, bool) {
	if strings.Contains(content, "__agCustomizationsStorePatch") {
		fmt.Println("[web-patch] Customizations store bridge already present in main.js")
		return content, false
	}

	vucTarget := `[r]=(0,H.useState)(()=>new cLc(()=>q.current));D3c(r,b,g,c,void 0,k);`
	vucRepl := `[r]=(0,H.useState)(()=>new cLc(()=>q.current));D3c(r,b,g,c,void 0,k);` +
		`var _agNav=ln();(0,H.useEffect)(()=>{var _api={/*__agCustomizationsStorePatch*/` +
		`getState:()=>r.state.getState(),` +
		`subscribe:fn=>{if(typeof fn!=="function")return()=>{};var d=r.state.onDidChange(fn);return()=>{try{d&&d.dispose&&d.dispose()}catch(_){}}},` +
		`refresh:async()=>{try{q.current?.onMutationSuccess?.()}catch(_){}try{await r.refresh()}catch(_){}try{await r.refreshSkills()}catch(_){}},` +
		`togglePlugin:(pl,en)=>r.togglePlugin(pl,en),` +
		`uninstallPlugin:id=>r.uninstallPlugin(id),` +
		`uninstallSkill:id=>r.uninstallSkill(id),` +
		`getPluginId:pl=>{try{return TV(pl)}catch(_){return pl?.name||""}},` +
		`getSkillId:sk=>{try{return cW(sk)}catch(_){return""}},` +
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
// to unpreviewable (cyd) and >20MB (TNd) file views while preserving Reveal.
func PatchExternalFileOpen(content string) (string, bool) {
	if strings.Contains(content, "__agOpenExternalFilePatch") && strings.Contains(content, "__agOpenLargeFilePatch") {
		fmt.Println("[web-patch] External file open patch already present in main.js")
		return content, false
	}

	modified := false

	if !strings.Contains(content, "__agOpenExternalFilePatch") {
		target := "var cyd=({message:a,url:b,onDownload:c,revealAction:d,fileUri:f,testId:g})=>{" +
			"f=f?.split(\"/\").pop()??\"file\";" +
			"return H.createElement(\"div\",{\"data-testid\":g,className:\"flex h-full w-full flex-col items-center justify-center gap-2 opacity-80\"}," +
			"H.createElement(\"span\",null,a)," +
			"H.createElement(\"div\",{className:\"flex flex-wrap items-center justify-center gap-3\"}," +
			"c?H.createElement(byd,{onDownload:c,fileName:f}):" +
			"b?H.createElement(\"a\",{href:b,download:f,className:\"underline\",target:\"_blank\",rel:\"noreferrer\",onClick:()=>\n{}},chrome.i18n.getMessage(\"2405174773912280523\",[f])):" +
			"H.createElement(\"span\",null,f)," +
			"d&&H.createElement(LG,{type:\"button\",variant:\"secondary\",size:\"sm\",icon:H.createElement(d3,{size:16}),onClick:d.reveal,\"data-testid\":`${g}-reveal`},d.label)))}"
		repl := "var cyd=({message:a,url:b,onDownload:c,revealAction:d,fileUri:f,testId:g})=>{" +
			"/*__agOpenExternalFilePatch*/" +
			"var _raw=f;f=f?.split(\"/\").pop()??\"file\";try{f=decodeURIComponent(f)}catch(_){}" +
			"var _canOpen=typeof window!==\"undefined\"&&window.Android&&typeof window.Android.openLocalFile===\"function\"&&typeof _raw===\"string\"&&(_raw.startsWith(\"file://\")||_raw.startsWith(\"/\"))," +
			"_isApk=/\\.apk$/i.test(f);" +
			"return H.createElement(\"div\",{\"data-testid\":g,className:\"flex h-full w-full flex-col items-center justify-center gap-2\"}," +
			"H.createElement(\"span\",{className:\"opacity-80\"},a)," +
			"_canOpen?H.createElement(\"button\",{type:\"button\",className:\"px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer\",onClick:()=>{window.Android.openLocalFile(window.__AG_NATIVE_BRIDGE_TOKEN__||\"\",_raw)}},_isApk?\"Install \"+f:\"Open \"+f+\" with App\"):null," +
			"H.createElement(\"div\",{className:\"flex flex-wrap items-center justify-center gap-3 opacity-80\"}," +
			"c?H.createElement(byd,{onDownload:c,fileName:f}):" +
			"b?H.createElement(\"a\",{href:b,download:f,className:\"underline\",target:\"_blank\",rel:\"noreferrer\",onClick:()=>\n{}},chrome.i18n.getMessage(\"2405174773912280523\",[f])):" +
			"H.createElement(\"span\",null,f)," +
			"d&&H.createElement(LG,{type:\"button\",variant:\"secondary\",size:\"sm\",icon:H.createElement(d3,{size:16}),onClick:d.reveal,\"data-testid\":`${g}-reveal`},d.label)))}"
		if strings.Contains(content, target) {
			content = strings.Replace(content, target, repl, 1)
			modified = true
		} else {
			fmt.Fprintln(os.Stderr, "[web-patch] WARNING: External file open pattern (cyd) did not match in main.js")
		}
	}

	if !strings.Contains(content, "__agOpenLargeFilePatch") {
		c1Target := "H.createElement(TNd,{fileContents:r,customNotFoundView:d,onReveal:U?.reveal,revealLabel:U?.label,onResumeVm:()=>\n{B()},resumingVm:y})"
		c1Repl := "H.createElement(TNd,{fileContents:r,fileUri:a,customNotFoundView:d,onReveal:U?.reveal,revealLabel:U?.label,onResumeVm:()=>\n{B()},resumingVm:y})"
		c2Target := `H.createElement(TNd,{fileContents:{type:"error",error:m,vmNotRunning:n==="VmNotRunning"},onReveal:f,revealLabel:g,onResumeVm:p,resumingVm:l})`
		c2Repl := `H.createElement(TNd,{fileContents:{type:"error",error:m,vmNotRunning:n==="VmNotRunning"},fileUri:a,onReveal:f,revealLabel:g,onResumeVm:p,resumingVm:l})`
		zSigTarget := `var TNd=({fileContents:a,customNotFoundView:b,onReveal:c,revealLabel:d,onResumeVm:f,resumingVm:g=!1})=>{`
		zSigRepl := `var TNd=({fileContents:a,customNotFoundView:b,onReveal:c,revealLabel:d,onResumeVm:f,resumingVm:g=!1,fileUri:_u})=>{` +
			`/*__agOpenLargeFilePatch*/` +
			`var _fn=_u?.split("/").pop()??"file";try{_fn=decodeURIComponent(_fn)}catch(_){}` +
			`var _canOpen=typeof window!=="undefined"&&window.Android&&typeof window.Android.openLocalFile==="function"&&typeof _u==="string"&&(_u.startsWith("file://")||_u.startsWith("/")),` +
			`_isApk=/\.apk$/i.test(_fn);`
		zBodyTarget := `a.type==="error"&&a.error&&H.createElement("p",{className:" text-secondary-foreground mt-4 max-w-full px-16"},a.error),c&&H.createElement(LG,{variant:"secondary",size:"sm",icon:H.createElement(d3,{size:16}),onClick:c,className:"mt-4"},d)`
		zBodyRepl := `a.type==="error"&&a.error&&H.createElement("p",{className:" text-secondary-foreground mt-4 max-w-full px-16"},a.error),` +
			`_canOpen&&H.createElement("button",{type:"button",className:"mt-4 px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer",onClick:()=>{window.Android.openLocalFile(window.__AG_NATIVE_BRIDGE_TOKEN__||"",_u)}},_isApk?"Install "+_fn:"Open "+_fn+" with App"),` +
			`c&&H.createElement(LG,{variant:"secondary",size:"sm",icon:H.createElement(d3,{size:16}),onClick:c,className:"mt-4"},d)`

		if strings.Contains(content, zSigTarget) && strings.Contains(content, zBodyTarget) &&
			strings.Contains(content, c1Target) && strings.Contains(content, c2Target) {
			content = strings.Replace(content, zSigTarget, zSigRepl, 1)
			content = strings.Replace(content, zBodyTarget, zBodyRepl, 1)
			content = strings.Replace(content, c1Target, c1Repl, 1)
			content = strings.Replace(content, c2Target, c2Repl, 1)
			modified = true
		} else {
			fmt.Fprintf(os.Stderr,
				"[web-patch] WARNING: Large file open patterns (TNd) did not match in main.js (sig=%v, body=%v, c1=%v, c2=%v)\n",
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

	visTarget := "K=Xq(\"customView\",K)&&!(!k||!k.showInOverviewPanel);var R=M&&(L||P.length>\n0);L=t||E||N||Q||K||R;"
	visRepl := `K=Xq("customView",K)&&!(!k||!k.showInOverviewPanel);` +
		`var _agBrw=!k&&typeof window!=="undefined"&&typeof window.Android?.openAgentBrowser==="function",` +
		"R=M&&(L||P.length>\n0);L=t||E||N||Q||K||R||_agBrw;"
	rowTarget := `K&&k&&H.createElement(z5,{testId:"overview-panel-row-browser",icon:"language",label:k.paneTitle,onClick:Z}),`
	rowRepl := `K&&k?H.createElement(z5,{testId:"overview-panel-row-browser",icon:"language",label:k.paneTitle,onClick:Z}):` +
		`(_agBrw?H.createElement(z5,{testId:"overview-panel-row-browser",icon:"language",label:/*__agOverviewBrowserPatch*/eyc(),` +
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
