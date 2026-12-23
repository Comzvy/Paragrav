package webpatch

import (
	"fmt"
	"os"
	"strings"
)

var (
	reTokenRateHook = MustCompileBackref(
		`var\s+[A-Za-z0-9_$]+=\(\{steps:([A-Za-z0-9_$]+),showThumbsUpDown:[A-Za-z0-9_$]+,isLatest:[A-Za-z0-9_$]+\}\)=>\{`+
			`var\s+([A-Za-z0-9_$]+)=\(0,([A-Za-z0-9_$]+)\.useId\)\(\),[A-Za-z0-9_$]+=\x60copy-\$\{\2\}\x60,[A-Za-z0-9_$]+=\x60up-\$\{\2\}\x60;\2=\x60down-\$\{\2\}\x60;`+
			`var\s+\{isBattleConversation:[A-Za-z0-9_$]+\}=[A-Za-z0-9_$]+\(\),([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\(\),([A-Za-z0-9_$]+)=\(0,\3\.useMemo\)\(\(\)=>\{`+
			`var\s+([A-Za-z0-9_$]+)=new Set;for\(let\s+[A-Za-z0-9_$]+\s+of\s+\1\)\{let\s+[A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.metadata\?\.executionId;[A-Za-z0-9_$]+&&\6\.add\([A-Za-z0-9_$]+\)\}return Array\.from\(\6\)\},\[\1\]\),`,
		true,
	)
	reTokenRateRender = MustCompileBackref(
		`([A-Za-z0-9_$]+)&&([A-Za-z0-9_$]+)\.createElement\(\2\.Fragment,null,`+
			`\2\.createElement\("span",\{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":([A-Za-z0-9_$]+)\},\1\.relativeText\),`+
			`\2\.createElement\(([A-Za-z0-9_$]+),\{id:\3,place:"top-start"\},\1\.tooltipText\)\)\)\)`,
		true,
	)
)

// PatchTokenRateIndicator appends a compact token generation rate label
// such as "(100 token/s)" right next to the relative timestamp ("21h ago")
// inside the assistant message toolbar.
//
// Uses structural BackrefRegexp matching so it survives upstream minifier
// renames across Antigravity releases without version-specific literals.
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

	hookIdx := reTokenRateHook.FindStringSubmatchIndex(content)
	if hookIdx == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Token rate indicator hook anchor not found in main.js")
		return content, false
	}

	// Search for the relative timestamp render anchor within the same component.
	winEnd := minInt(len(content), hookIdx[1]+16000)
	relRenderIdx := reTokenRateRender.FindStringSubmatchIndex(content[hookIdx[1]:winEnd])
	if relRenderIdx == nil {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Token rate indicator render anchor not found in main.js")
		return content, false
	}

	stepsID := submatchGroup(content, hookIdx, 1)
	reactID := submatchGroup(content, hookIdx, 3)
	costID := submatchGroup(content, hookIdx, 4)
	execIDsID := submatchGroup(content, hookIdx, 5)

	renderStart := hookIdx[1] + relRenderIdx[0]
	renderEnd := hookIdx[1] + relRenderIdx[1]
	renderMatch := content[renderStart:renderEnd]
	relID := submatchGroup(content[hookIdx[1]:winEnd], relRenderIdx, 1)
	renderReactID := submatchGroup(content[hookIdx[1]:winEnd], relRenderIdx, 2)
	tipID := submatchGroup(content[hookIdx[1]:winEnd], relRenderIdx, 3)
	tooltipComp := submatchGroup(content[hookIdx[1]:winEnd], relRenderIdx, 4)

	hookRepl := content[hookIdx[0]:hookIdx[1]] + fmt.Sprintf(
		`_agTps=(0,%s.useMemo)(()=>{/*__agTokenRatePatch*/try{if(!Array.isArray(%s)||%s.length===0)return null;`+
			`var _toMs=t=>!t?NaN:typeof t==="number"?t:typeof t==="string"?Date.parse(t):t.seconds!=null?Number(t.seconds)*1E3+Number(t.nanos??0)/1E6:NaN;`+
			`var _tok=0,_est=!1,_tc=%s?.turnCosts;if(_tc&&%s.length>0){for(let _id of %s){let _t=_tc[_id]?.turn;if(!_t)continue;let _o=Number(_t.output?.tokens??0);if(_o>0)_tok+=_o;else{let _th=Number(_t.thinking?.tokens??0),_re=Number(_t.response?.tokens??0);if(_th+_re>0)_tok+=_th+_re}}}`+
			`if(_tok<=0){let _ch=0;for(let _s of %s){if(_s?.step?.case==="plannerResponse"){let _v=_s.step.value;if(_v?.response)_ch+=_v.response.length;if(_v?.rawThinking)_ch+=_v.rawThinking.length;else if(_v?.thinking)_ch+=_v.thinking.length}}if(_ch>=4){_tok=Math.round(_ch/4);_est=!0}}`+
			`if(_tok<=0)return null;var _genSec=0,_thSec=0,_hasTool=!1,_min=Infinity,_max=0;`+
			`for(let _s of %s){let _m=_s?.metadata,_sc=_s?.step?.case,_cs=_toMs(_m?.createdAt),_ce=_toMs(_m?.completedAt);if(Number.isFinite(_cs)&&_cs>0){if(_cs<_min)_min=_cs;if(_cs>_max)_max=_cs}if(Number.isFinite(_ce)&&_ce>0&&_ce>_max)_max=_ce;if(_sc==="plannerResponse"){if(Number.isFinite(_cs)&&_cs>0&&Number.isFinite(_ce)&&_ce>_cs)_genSec+=(_ce-_cs)/1E3;let _td=_s.step.value?.thinkingDuration;if(_td)_thSec+=Number(_td.seconds??0)+Number(_td.nanos??0)/1E9}else if(_sc&&_sc!=="userInput")_hasTool=!0}`+
			`var _sec=_genSec>0?_genSec:_thSec>0?_thSec:!_hasTool&&_min<Infinity&&_max>_min?(_max-_min)/1E3:0;if(!(_sec>=0.1))return null;var _rate=_tok/_sec;if(!Number.isFinite(_rate)||_rate<=0)return null;var _txt=_rate>=10?String(Math.round(_rate)):_rate.toFixed(1),_pfx=_est?"~":"";return{label:`+"`(${_pfx}${_txt} token/s)`"+`,title:`+"`${_pfx}${_tok.toLocaleString()} output tokens \u00b7 ${_sec.toFixed(1)}s`"+`}}catch(_){return null}},[%s,%s,%s]),`,
		reactID, stepsID, stepsID, costID, execIDsID, execIDsID, stepsID, stepsID, stepsID, costID, execIDsID,
	)

	renderRepl := fmt.Sprintf(
		`%s&&%s.createElement(%s.Fragment,null,%s.createElement("span",{"data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none px-1 whitespace-nowrap","data-tooltip-id":%s},%s.relativeText),%s.createElement(%s,{id:%s,place:"top-start"},%s.tooltipText)),_agTps&&%s.createElement("span",{"data-testid":"message-token-rate","data-screenshot-volatile":!0,className:"text-sm text-muted-foreground select-none whitespace-nowrap tabular-nums",title:_agTps.title},_agTps.label)))`,
		relID, renderReactID, renderReactID, renderReactID, tipID, relID, renderReactID, tooltipComp, tipID, relID, renderReactID,
	)

	// Apply render replacement first (higher offset) so hook offsets stay valid.
	_ = renderMatch
	content = content[:renderStart] + renderRepl + content[renderEnd:]
	content = content[:hookIdx[0]] + hookRepl + content[hookIdx[1]:]

	fmt.Println("[web-patch] Successfully injected message token/s indicator (__agTokenRatePatch)")
	return content, true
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
