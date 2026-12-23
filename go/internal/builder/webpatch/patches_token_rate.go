package webpatch

import (
	"fmt"
	"os"
	"strings"
)

// PatchTokenRateIndicator appends a compact token generation rate label
// such as "(100 token/s)" right next to the relative timestamp ("21h ago")
// inside the assistant message toolbar (`v4d`).
//
// Token count prefers exact output tokens from `costSummary.turnCosts[execId]`
// (thinking + response) and falls back to a ~4 chars/token estimate from
// `plannerResponse` text when cost metadata is absent.
//
// Duration follows the industry-standard per-model-generation measurement:
// it sums `(completedAt - createdAt)` across `plannerResponse` steps only
// (excluding tool execution time between model calls), falling back to
// `thinkingDuration` when a step lacks distinct start/end timestamps.
func PatchTokenRateIndicator(content string) (string, bool) {
	if strings.Contains(content, "__agTokenRatePatch") {
		fmt.Println("[web-patch] Token rate indicator patch already present in main.js")
		return content, false
	}

	type tokenRateVariant struct {
		hookTarget   string
		hookRepl     string
		renderTarget string
		renderRepl   string
	}
	variants := []tokenRateVariant{
		{
			// v2.43.0
			hookTarget:   "var zzd=({steps:a,showThumbsUpDown:b,isLatest:c})=>{var d=(0,I.useId)(),f=`copy-${d}`,g=`up-${d}`;d=`down-${d}`;var {isBattleConversation:h}=kK(),k=E3b(),l=(0,I.useMemo)(()=>{var G=new Set;for(let H of a){let M=H.metadata?.executionId;M&&G.add(M)}return Array.from(G)},[a]),",
			hookRepl:     "var zzd=({steps:a,showThumbsUpDown:b,isLatest:c})=>{var d=(0,I.useId)(),f=`copy-${d}`,g=`up-${d}`;d=`down-${d}`;var {isBattleConversation:h}=kK(),k=E3b(),l=(0,I.useMemo)(()=>{var G=new Set;for(let H of a){let M=H.metadata?.executionId;M&&G.add(M)}return Array.from(G)},[a]),_agTps=(0,I.useMemo)(()=>{/*__agTokenRatePatch*/try{if(!Array.isArray(a)||a.length===0)return null;var _tok=0,_est=!1,_tc=k?.turnCosts;if(_tc&&l.length>0){for(let _id of l){let _t=_tc[_id]?.turn;if(!_t)continue;let _o=Number(_t.output?.tokens??0);if(_o>0)_tok+=_o;else{let _th=Number(_t.thinking?.tokens??0),_re=Number(_t.response?.tokens??0);if(_th+_re>0)_tok+=_th+_re}}}if(_tok<=0){let _ch=0;for(let _s of a){if(_s?.step?.case===\"plannerResponse\"){let _v=_s.step.value;if(_v?.response)_ch+=_v.response.length;if(_v?.rawThinking)_ch+=_v.rawThinking.length;else if(_v?.thinking)_ch+=_v.thinking.length}}if(_ch>=4){_tok=Math.round(_ch/4);_est=!0}}if(_tok<=0)return null;var _genSec=0,_thSec=0,_hasTool=!1,_min=Infinity,_max=0;for(let _s of a){let _m=_s?.metadata,_sc=_s?.step?.case,_cs=Mf(_m?.createdAt),_ce=Mf(_m?.completedAt);if(Number.isFinite(_cs)&&_cs>0){if(_cs<_min)_min=_cs;if(_cs>_max)_max=_cs}if(Number.isFinite(_ce)&&_ce>0&&_ce>_max)_max=_ce;if(_sc===\"plannerResponse\"){if(Number.isFinite(_cs)&&_cs>0&&Number.isFinite(_ce)&&_ce>_cs)_genSec+=(_ce-_cs)/1E3;let _td=_s.step.value?.thinkingDuration;if(_td)_thSec+=Number(_td.seconds??0)+Number(_td.nanos??0)/1E9}else if(_sc&&_sc!==\"userInput\")_hasTool=!0}var _sec=_genSec>0?_genSec:_thSec>0?_thSec:!_hasTool&&_min<Infinity&&_max>_min?(_max-_min)/1E3:0;if(!(_sec>=0.1))return null;var _rate=_tok/_sec;if(!Number.isFinite(_rate)||_rate<=0)return null;var _txt=_rate>=10?String(Math.round(_rate)):_rate.toFixed(1),_pfx=_est?\"~\":\"\";return{label:`(${_pfx}${_txt} token/s)`,title:`${_pfx}${_tok.toLocaleString()} output tokens \u00b7 ${_sec.toFixed(1)}s`}}catch(_){return null}},[a,k,l]),",
			renderTarget: `z&&I.createElement(I.Fragment,null,I.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":C},z.relativeText),I.createElement(VI,{id:C,place:"top-start"},z.tooltipText))))`,
			renderRepl:   `z&&I.createElement(I.Fragment,null,I.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":C},z.relativeText),I.createElement(VI,{id:C,place:"top-start"},z.tooltipText)),_agTps&&I.createElement("span",{"data-testid":"message-token-rate","data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none whitespace-nowrap tabular-nums",title:_agTps.title},_agTps.label)))`,
		},
		{
			// v2.42.0
			hookTarget:   "var v4d=({steps:a,showThumbsUpDown:b,isLatest:c})=>{var d=(0,H.useId)(),f=`copy-${d}`,g=`up-${d}`;d=`down-${d}`;var {isBattleConversation:h}=HJ(),k=O0b(),l=(0,H.useMemo)(()=>{var G=new Set;for(let I of a){let M=I.metadata?.executionId;M&&G.add(M)}return Array.from(G)},[a]),",
			hookRepl:     "var v4d=({steps:a,showThumbsUpDown:b,isLatest:c})=>{var d=(0,H.useId)(),f=`copy-${d}`,g=`up-${d}`;d=`down-${d}`;var {isBattleConversation:h}=HJ(),k=O0b(),l=(0,H.useMemo)(()=>{var G=new Set;for(let I of a){let M=I.metadata?.executionId;M&&G.add(M)}return Array.from(G)},[a]),_agTps=(0,H.useMemo)(()=>{/*__agTokenRatePatch*/try{if(!Array.isArray(a)||a.length===0)return null;var _tok=0,_est=!1,_tc=k?.turnCosts;if(_tc&&l.length>0){for(let _id of l){let _t=_tc[_id]?.turn;if(!_t)continue;let _o=Number(_t.output?.tokens??0);if(_o>0)_tok+=_o;else{let _th=Number(_t.thinking?.tokens??0),_re=Number(_t.response?.tokens??0);if(_th+_re>0)_tok+=_th+_re}}}if(_tok<=0){let _ch=0;for(let _s of a){if(_s?.step?.case===\"plannerResponse\"){let _v=_s.step.value;if(_v?.response)_ch+=_v.response.length;if(_v?.rawThinking)_ch+=_v.rawThinking.length;else if(_v?.thinking)_ch+=_v.thinking.length}}if(_ch>=4){_tok=Math.round(_ch/4);_est=!0}}if(_tok<=0)return null;var _genSec=0,_thSec=0,_hasTool=!1,_min=Infinity,_max=0;for(let _s of a){let _m=_s?.metadata,_sc=_s?.step?.case,_cs=aB(_m?.createdAt),_ce=aB(_m?.completedAt);if(Number.isFinite(_cs)&&_cs>0){if(_cs<_min)_min=_cs;if(_cs>_max)_max=_cs}if(Number.isFinite(_ce)&&_ce>0&&_ce>_max)_max=_ce;if(_sc===\"plannerResponse\"){if(Number.isFinite(_cs)&&_cs>0&&Number.isFinite(_ce)&&_ce>_cs)_genSec+=(_ce-_cs)/1E3;let _td=_s.step.value?.thinkingDuration;if(_td)_thSec+=Number(_td.seconds??0)+Number(_td.nanos??0)/1E9}else if(_sc&&_sc!==\"userInput\")_hasTool=!0}var _sec=_genSec>0?_genSec:_thSec>0?_thSec:!_hasTool&&_min<Infinity&&_max>_min?(_max-_min)/1E3:0;if(!(_sec>=0.1))return null;var _rate=_tok/_sec;if(!Number.isFinite(_rate)||_rate<=0)return null;var _txt=_rate>=10?String(Math.round(_rate)):_rate.toFixed(1),_pfx=_est?\"~\":\"\";return{label:`(${_pfx}${_txt} token/s)`,title:`${_pfx}${_tok.toLocaleString()} output tokens \u00b7 ${_sec.toFixed(1)}s`}}catch(_){return null}},[a,k,l]),",
			renderTarget: `z&&H.createElement(H.Fragment,null,H.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":C},z.relativeText),H.createElement(RH,{id:C,place:"top-start"},z.tooltipText))))`,
			renderRepl:   `z&&H.createElement(H.Fragment,null,H.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":C},z.relativeText),H.createElement(RH,{id:C,place:"top-start"},z.tooltipText)),_agTps&&H.createElement("span",{"data-testid":"message-token-rate","data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none whitespace-nowrap tabular-nums",title:_agTps.title},_agTps.label)))`,
		},
	}

	for _, v := range variants {
		if strings.Contains(content, v.hookTarget) && strings.Contains(content, v.renderTarget) {
			content = strings.Replace(content, v.hookTarget, v.hookRepl, 1)
			content = strings.Replace(content, v.renderTarget, v.renderRepl, 1)
			fmt.Println("[web-patch] Successfully injected message token/s indicator (__agTokenRatePatch)")
			return content, true
		}
	}

	fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Token rate indicator anchors not found in main.js")
	return content, false
}

// VerifyTokenRateIndicator asserts that the token/s indicator patch is present.
func VerifyTokenRateIndicator(content string) []string {
	var failed []string
	if !strings.Contains(content, "__agTokenRatePatch") {
		failed = append(failed, "token_rate:marker")
	}
	if !strings.Contains(content, `"data-testid":"message-token-rate"`) {
		failed = append(failed, "token_rate:render")
	}
	return failed
}
