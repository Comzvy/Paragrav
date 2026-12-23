package webpatch

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reVerifyTermSandboxFalse    = regexp.MustCompile(`(?:enableTerminalSandbox|\[[A-Za-z0-9_$]+\.ENABLE_TERMINAL_SANDBOX\]):!1,\s*(?:cascadeAutoExecutionPolicy|\[[A-Za-z0-9_$]+\.CASCADE_AUTO_EXECUTION_POLICY\]):`)
	reVerifyDefaultSandboxFalse = regexp.MustCompile(`default:return[^{]*\{sandboxMode:!1,\s*autoExecutionPolicy:[A-Za-z0-9_$]+\.CascadeCommandsAutoExecution\.EAGER`)
)

// PatchSideQuestionInsert (21/26) fixes Side Question 'Insert into main conversation'
// when main composer is occluded by mobile sheet/popover/maximized pane.
func PatchSideQuestionInsert(content string) (string, bool) {
	if strings.Contains(content, "__agSideQuestionInsertPatch") {
		fmt.Println("[web-patch] Side Question insert patch already present in main.js")
		return content, false
	}

	target := `function $3d(){var a=Oo();return(0,H.useCallback)((b,c)=>{var d=Y3d(b);` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`HHd(d,()=>{L7a(d,c,{skipDomSelection:!f})});return!0},[a])};`

	repl := `function $3d(){/*__agSideQuestionInsertPatch*/var a=Oo(),_st=Dl(),_cl=S2(),_ps=oQ(),_pr=xGd();` +
		`return(0,H.useCallback)((b,c)=>{var _cid=b,_ref,d;a:{if(d=X3d.get(b)){d=Array.from(d);` +
		`for(var _i=d.length-1;_i>=0;_i--){let _ed=d[_i].current?.lexicalRef.current;if(_ed){_ref=d[_i].current;d=_ed;break a}}}` +
		`d=Y3d(b)}if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`if(GHd.has(d)){HHd(d,()=>{L7a(d,c,{skipDomSelection:!f})})}else{` +
		`var _occ=_pr==="stacked"||_pr==="popover"||_pr==="maximized",` +
		`_prev=_occ?_st.getState()?.inputDrafts?.drafts?.[_cid]:void 0;` +
		`if(_occ){try{_prev?.editorStateJson?.root?.children?.length?` +
		`d.setEditorState(nu(d,_prev.editorStateJson),{tag:"input-draft-sync"}):` +
		`Yy(d,{discrete:!0,skipDomSelection:!0,tag:"input-draft-sync"})}catch(_){}}` +
		`L7a(d,c,{skipDomSelection:!f});` +
		`if(_occ){try{var _json=Py(d.getEditorState().toJSON()),` +
		`_media=_prev?.media??IHd(_ref?.getMediaAttachments?.()??[]);` +
		`_st.dispatch(i8a({scope:_cid,draft:{editorStateJson:_json,media:_media}}))}catch(_){}}}` +
		`_pr==="stacked"||_pr==="popover"?_ps&&_cl(_ps):_pr==="maximized"&&_st.dispatch(dLa(!1));` +
		`return!0},[a,_st,_cl,_ps,_pr])};`

	targetV243 := `function dzd(){var a=xp();return(0,I.useCallback)((b,c)=>{var d=bzd(b);` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`Yyd(d,()=>{A9a(d,c,{skipDomSelection:!f})});return!0},[a])};`
	replV243 := `function dzd(){/*__agSideQuestionInsertPatch*/var a=xp();return(0,I.useCallback)((b,c)=>{var d;a:{if(d=azd.get(b)){d=Array.from(d);for(var _i=d.length-1;_i>=0;_i--){let _ed=d[_i].current?.lexicalRef.current;if(_ed){d=_ed;break a}}}d=bzd(b)}` +
		`if(!d)return b=chrome.i18n.getMessage("1163139018942583340"),a({tag:"side-question-composer-unavailable",` +
		`title:b}),!1;` +
		`b=d._rootElement;var f=b!==null&&b.contains(document.activeElement);` +
		`Yyd(d,()=>{A9a(d,c,{skipDomSelection:!f})});return!0},[a])};`

	if strings.Contains(content, target) {
		content = strings.Replace(content, target, repl, 1)
		fmt.Println("[web-patch] Successfully patched Side Question insert (__agSideQuestionInsertPatch)")
		return content, true
	}
	if strings.Contains(content, targetV243) {
		content = strings.Replace(content, targetV243, replV243, 1)
		fmt.Println("[web-patch] Successfully patched Side Question insert (v2.43.0 __agSideQuestionInsertPatch)")
		return content, true
	}
	fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Side Question insert pattern ($3d) did not match in main.js")
	return content, false
}

// PatchDesktopSwipe (22/26) enables interior-screen horizontal swipe in Desktop Mode
// for both Left Sidebar and Right Side Panel (including narrow popover mode).
func PatchDesktopSwipe(content string) (string, bool) {
	if strings.Contains(content, "__agDesktopSwipePatch") {
		fmt.Println("[web-patch] Desktop swipe patch already present in main.js")
		return content, false
	}

	wzdTarget := "var PBe=1/3;function QBe(a,b){if(!(a<b.left+24||a>b.right-24)){var c=b.width*PBe;if(a<=b.left+c)return\"left\";if(a>=b.right-c)return\"right\"}}\n" +
		"function RBe(a){var b=tk(a),c=(0,H.useRef)(null),d=(0,H.useRef)(null),f=(0,H.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),g=(0,H.useCallback)(()=>{f();c.current?.();c.current=null},[f]);(0,H.useEffect)(()=>()=>{g()},[g]);var h=(0,H.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){var p=QBe(l.clientX,k);if(p&&(k=b.current[p])&&\n" +
		"!n.closest('input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role=\"textbox\"], [role=\"slider\"]')){var q=k.isOpen,r=q?p:p===\"left\"?\"right\":\"left\",t=r===\"left\"?-1:1,u=m.ownerDocument.defaultView??window,v=performance.now(),x=l.clientX,y=l.clientY,A=x,C=0,z=0,B=!1,D=!1,E=[{x,time:v}],F=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},G=()=>{var R=(A-x)*t;if(R>=64&&z-R<=24)return!0;if(C!==t)return!1;for(var S=performance.now();E.length>\n" +
		"1&&S-E[0].time>120;)E.shift();var T=E[0];S-=T.time;T=(A-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},I=()=>{var R=b.current[p];R&&R.isOpen===q&&R.setOpen(!q)},M=()=>{D=!0;d.current=null;I()},K=R=>{var S=performance.now(),T=R-A;T!==0&&(C=T>0?1:-1);A=R;E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();z=Math.max(z,(R-x)*t)},L=R=>{var S=R.touches.length===1?F(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();\n" +
		"else{if(!B){var T=S.clientX-x,U=S.clientY-y;if(Math.hypot(T,U)<11){performance.now()-v>450?g():T*t>0&&K(S.clientX);return}if(!(T=performance.now()-v>450||Math.abs(T)<=2*Math.abs(U)||(T<0?\"left\":\"right\")!==r||R.defaultPrevented))a:{for(T=n;T&&T!==m;T=T.parentElement){var X=window.getComputedStyle(T);if(X.touchAction!==\"auto\"&&X.touchAction!==\"manipulation\"&&!/pan-(x|left|right)/.test(X.touchAction)){T=!0;break a}if(T instanceof HTMLElement&&(X.overflowX===\"auto\"||X.overflowX===\"scroll\")){U=T.scrollWidth-\n" +
		"T.clientWidth;var Z=X.direction===\"rtl\";X=Z?-U:0;Z=Z?0:U;if(U>1&&(r===\"left\"?T.scrollLeft<Z-1:T.scrollLeft>X+1)){T=!0;break a}}}T=!1}if(T){g();return}B=!0}R.cancelable&&R.preventDefault();K(S.clientX);R=(A-x)*t;R>=64&&z-R<=24?d.current===null&&(d.current=setTimeout(M,220)):f()}else g()},N=R=>{if(!F(R.touches)&&(g(),!D&&B)){var S=F(R.changedTouches);!S&&R.changedTouches.length>0||(S&&(S.clientX-A)*t>0&&K(S.clientX),G()&&I())}},P=R=>{F(R.touches)||g()},Q=()=>{D||g()};u.addEventListener(\"touchmove\",\n" +
		`L,{passive:!1});u.addEventListener("touchend",N);u.addEventListener("touchcancel",P);u.addEventListener("contextmenu",Q,!0);c.current=()=>{u.removeEventListener("touchmove",L);u.removeEventListener("touchend",N);u.removeEventListener("touchcancel",P);u.removeEventListener("contextmenu",Q,!0)}}}}},[f,g,b]);return a.left||a.right?h:void 0};`

	wzdRepl := `var PBe=1/3;function QBe(a,b,c,d){var f=c.left&&(c.left.isOpen?d==="left":d==="right"),` +
		`g=c.right&&(c.right.isOpen?d==="right":d==="left");` +
		"return f&&g?a<b.left+b.width/2?\"left\":\"right\":f?\"left\":g?\"right\":void 0}\n" +
		`function RBe(a){/*__agDesktopSwipePatch*/var b=tk(a),c=(0,H.useRef)(null),d=(0,H.useRef)(null),` +
		`f=(0,H.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),` +
		`g=(0,H.useCallback)(()=>{f();c.current?.();c.current=null},[f]);` +
		`(0,H.useEffect)(()=>()=>{g()},[g]);` +
		`(0,H.useEffect)(()=>{if(typeof window==="undefined"||typeof window.addEventListener!=="function")return;` +
		`var _om=k=>{if(k?.data?.type==="__ag_sidecar_swipe"&&k.data.direction==="right"&&` +
		`typeof k.origin==="string"&&/^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?$/i.test(k.origin)){` +
		`var _r=b.current.right;_r&&_r.isOpen&&_r.setOpen(!1)}};` +
		`window.addEventListener("message",_om);return()=>{window.removeEventListener("message",_om)}},[b]);` +
		`var h=(0,H.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;` +
		`n instanceof Element||(n=n?.parentElement);` +
		`if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){` +
		`var _doc=m.ownerDocument;` +
		`if(!(l.clientX<k.left+24||l.clientX>k.right-24)&&(b.current.left||b.current.right)&&` +
		`!n.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="slider"]')&&` +
		`!(_doc&&_doc.querySelector('.agy-picker-backdrop,.agy-remote-backdrop,.agy-ga-backdrop,.agy-cat-backdrop,.agy-ai-backdrop,[role="dialog"][data-state="open"],[role="dialog"][data-open],[role="alertdialog"][data-state="open"],[role="alertdialog"][data-open],[role="menu"][data-open],[data-radix-popper-content-wrapper],[data-bottom-sheet-popup]'))){` +
		`var p=void 0,q=!1,r="",t=0,_rc=k,v=_doc?.defaultView??window,u=performance.now(),` +
		`x=l.clientX,y=l.clientY,z=x,A=0,B=0,C=!1,D=!1,E=[{x,time:u}],` +
		`G=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},` +
		`I=()=>{var R=(z-x)*t;if(R>=64&&B-R<=24)return!0;if(A!==t)return!1;` +
		`for(var S=performance.now();E.length>1&&S-E[0].time>120;)E.shift();` +
		`var T=E[0];S-=T.time;T=(z-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},` +
		`K=()=>{var R=p?b.current[p]:void 0;R&&R.isOpen===q&&R.setOpen(!q)},` +
		`J=()=>{D=!0;d.current=null;K()},` +
		`M=R=>{var S=performance.now(),T=R-z;T!==0&&(A=T>0?1:-1);z=R;` +
		`E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));` +
		`for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();B=Math.max(B,(R-x)*t)},` +
		`N=R=>{var S=R.touches.length===1?G(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();` +
		`else{if(!C){var T=S.clientX-x,W=S.clientY-y;` +
		`if(Math.hypot(T,W)<11){performance.now()-u>450&&g();return}` +
		`var _dir=T<0?"left":"right",_side=QBe(x,_rc,b.current,_dir),_cfg=_side?b.current[_side]:void 0;` +
		`if(!_cfg||performance.now()-u>450||Math.abs(T)<=1.5*Math.abs(W)||R.defaultPrevented){g();return}` +
		`p=_side;q=_cfg.isOpen;r=_dir;t=r==="left"?-1:1;var _blk=!1;` +
		`a:{for(T=n;T&&T!==m;T=T.parentElement){var Z=v.getComputedStyle(T);` +
		`if(Z.touchAction!=="auto"&&Z.touchAction!=="manipulation"&&!/pan-(x|left|right)/.test(Z.touchAction)){_blk=!0;break a}` +
		`if(T instanceof HTMLElement&&(Z.overflowX==="auto"||Z.overflowX==="scroll")){W=T.scrollWidth-T.clientWidth;` +
		`var V=Z.direction==="rtl";Z=V?-W:0;V=V?0:W;` +
		`if(W>1&&(r==="left"?T.scrollLeft<V-1:T.scrollLeft>Z+1)){_blk=!0;break a}}}}` +
		`if(_blk){g();return}C=!0}` +
		`R.cancelable&&R.preventDefault();M(S.clientX);R=(z-x)*t;` +
		`R>=64&&B-R<=24?d.current===null&&(d.current=setTimeout(J,220)):f()}else g()},` +
		`O=R=>{if(!G(R.touches)&&(g(),!D&&C)){var S=G(R.changedTouches);` +
		`!S&&R.changedTouches.length>0||(S&&(S.clientX-z)*t>0&&M(S.clientX),I()&&K())}},` +
		`Q=R=>{G(R.touches)||g()},P=()=>{D||g()};` +
		`v.addEventListener("touchmove",N,{passive:!1});v.addEventListener("touchend",O);` +
		`v.addEventListener("touchcancel",Q);v.addEventListener("contextmenu",P,!0);` +
		`c.current=()=>{v.removeEventListener("touchmove",N);v.removeEventListener("touchend",O);` +
		`v.removeEventListener("touchcancel",Q);v.removeEventListener("contextmenu",P,!0)}}}}},[f,g,b]);` +
		`return a.left||a.right?h:void 0};`

	cdTarget := `Jb=RBe({left:!y||E||ka&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||Ja||W&&k?void 0:{isOpen:aa,setOpen:Bb}})`
	cdRepl := `Jb=RBe({left:!y||E||(ka||Ja&&aa)&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||W&&k?void 0:{isOpen:aa,setOpen:Bb}})`

	kdTarget := `H.createElement("div",{className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(js({panelScope:f,isOpen:!1}))}})`
	kdRepl := `H.createElement("div",{"data-testid":"side-panel-popover-backdrop",` +
		`className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(js({panelScope:f,isOpen:!1}))}})`

	wzdTargetV243 := "var KIe=1/3;function LIe(a,b){if(!(a<b.left+24||a>b.right-24)){var c=b.width*KIe;if(a<=b.left+c)return\"left\";if(a>=b.right-c)return\"right\"}}\n" +
		"function MIe(a){var b=vF(a),c=(0,I.useRef)(null),d=(0,I.useRef)(null),f=(0,I.useCallback)(()=>{d.current!==null&&(clearTimeout(d.current),d.current=null)},[]),g=(0,I.useCallback)(()=>{f();c.current?.();c.current=null},[f]);(0,I.useEffect)(()=>()=>{g()},[g]);var h=(0,I.useCallback)(k=>{g();if(k.touches.length===1){var l=k.touches[0],m=k.currentTarget,n=l.target??k.target;if(n instanceof Element&&m.contains(n)&&(k=m.getBoundingClientRect(),!(k.width<=0))){var p=LIe(l.clientX,k);if(p&&(k=b.current[p])&&\n" +
		"!n.closest('input, textarea, select, [contenteditable]:not([contenteditable=\"false\"]), [role=\"textbox\"], [role=\"slider\"]')){var q=k.isOpen,r=q?p:p===\"left\"?\"right\":\"left\",t=r===\"left\"?-1:1,u=m.ownerDocument.defaultView??window,v=performance.now(),x=l.clientX,y=l.clientY,A=x,C=0,z=0,B=!1,D=!1,E=[{x,time:v}],F=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier&&T.target===l.target)return T}},G=()=>{var R=(A-x)*t;if(R>=64&&z-R<=24)return!0;if(C!==t)return!1;for(var S=performance.now();E.length>\n" +
		"1&&S-E[0].time>120;)E.shift();var T=E[0];S-=T.time;T=(A-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},H=()=>{var R=b.current[p];R&&R.isOpen===q&&R.setOpen(!q)},M=()=>{D=!0;d.current=null;H()},K=R=>{var S=performance.now(),T=R-A;T!==0&&(C=T>0?1:-1);A=R;E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();z=Math.max(z,(R-x)*t)},L=R=>{var S=R.touches.length===1?F(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();\n" +
		"else{if(!B){var T=S.clientX-x,U=S.clientY-y;if(Math.hypot(T,U)<11){performance.now()-v>450?g():T*t>0&&K(S.clientX);return}if(!(T=performance.now()-v>450||Math.abs(T)<=2*Math.abs(U)||(T<0?\"left\":\"right\")!==r||R.defaultPrevented))a:{for(T=n;T&&T!==m;T=T.parentElement){var V=window.getComputedStyle(T);if(V.touchAction!==\"auto\"&&V.touchAction!==\"manipulation\"&&!/pan-(x|left|right)/.test(V.touchAction)){T=!0;break a}if(T instanceof HTMLElement&&(V.overflowX===\"auto\"||V.overflowX===\"scroll\")){U=T.scrollWidth-\n" +
		"T.clientWidth;var X=V.direction===\"rtl\";V=X?-U:0;X=X?0:U;if(U>1&&(r===\"left\"?T.scrollLeft<X-1:T.scrollLeft>V+1)){T=!0;break a}}}T=!1}if(T){g();return}B=!0}R.cancelable&&R.preventDefault();K(S.clientX);R=(A-x)*t;R>=64&&z-R<=24?d.current===null&&(d.current=setTimeout(M,220)):f()}else g()},O=R=>{if(!F(R.touches)&&(g(),!D&&B)){var S=F(R.changedTouches);!S&&R.changedTouches.length>0||(S&&(S.clientX-A)*t>0&&K(S.clientX),G()&&H())}},P=R=>{F(R.touches)||g()},Q=()=>{D||g()};u.addEventListener(\"touchmove\",\n" +
		`L,{passive:!1});u.addEventListener("touchend",O);u.addEventListener("touchcancel",P);u.addEventListener("contextmenu",Q,!0);c.current=()=>{u.removeEventListener("touchmove",L);u.removeEventListener("touchend",O);u.removeEventListener("touchcancel",P);u.removeEventListener("contextmenu",Q,!0)}}}}},[f,g,b]);return a.left||a.right?h:void 0};`

	wzdReplV243 := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(wzdRepl, "PBe", "KIe"), "QBe", "LIe"), "RBe", "MIe")
	wzdReplV243 = strings.ReplaceAll(wzdReplV243, "var b=tk(a),", "var b=vF(a),")
	wzdReplV243 = strings.ReplaceAll(wzdReplV243, "(0,H.", "(0,I.")

	cdTargetV243 := `Cb=MIe({left:!x||D||fa&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||kb||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})`
	cdReplV243 := `Cb=MIe({left:!x||D||(fa||kb&&aa)&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})`

	kdTargetV243 := `I.createElement("div",{className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(Hs({panelScope:f,isOpen:!1}))}})`
	kdReplV243 := `I.createElement("div",{"data-testid":"side-panel-popover-backdrop",` +
		`className:"absolute inset-0 bg-black/25 z-[5999] transition-opacity duration-300 motion-reduce:transition-none",` +
		`style:{opacity:b?0:1,pointerEvents:b?"none":"auto"},onClick:()=>{var f=d();f&&c(Hs({panelScope:f,isOpen:!1}))}})`

	if strings.Contains(content, wzdTarget) && strings.Contains(content, cdTarget) && strings.Contains(content, kdTarget) {
		content = strings.Replace(content, wzdTarget, wzdRepl, 1)
		content = strings.Replace(content, cdTarget, cdRepl, 1)
		content = strings.Replace(content, kdTarget, kdRepl, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode full-screen horizontal swipe (__agDesktopSwipePatch)")
		return content, true
	}
	if strings.Contains(content, wzdTargetV243) && strings.Contains(content, cdTargetV243) && strings.Contains(content, kdTargetV243) {
		content = strings.Replace(content, wzdTargetV243, wzdReplV243, 1)
		content = strings.Replace(content, cdTargetV243, cdReplV243, 1)
		content = strings.Replace(content, kdTargetV243, kdReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Desktop Mode full-screen horizontal swipe (v2.43.0 __agDesktopSwipePatch)")
		return content, true
	}
	fmt.Fprintf(os.Stderr, "[web-patch] WARNING: Desktop swipe patterns did not match in main.js (RBe=%v, Jb=%v, kd=%v)\n",
		strings.Contains(content, wzdTarget), strings.Contains(content, cdTarget), strings.Contains(content, kdTarget))
	return content, false
}

// PatchSettingsMenuSwipe (23/26) enables horizontal swipe gesture and testids for Settings navigation drawer (vBd).
func PatchSettingsMenuSwipe(content string) (string, bool) {
	if strings.Contains(content, "__agSettingsMenuSwipePatch") {
		fmt.Println("[web-patch] Settings menu swipe patch already present in main.js")
		return content, false
	}

	dtcTarget := `function vBd(){var a=Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE),f=JSON.stringify([a,b,c,d]),[g,h]=(0,H.useState)(null);` +
		`a=g===f;b=Ezd();c=chrome.i18n.getMessage("4443708753465469855");return H.createElement(H.Fragment,null,` +
		`H.createElement("div",{className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`H.createElement("div",{className:"flex items-center gap-1.5 select-none"},` +
		"b.map((k,l,m)=>H.createElement(H.Fragment,{key:`${l}-${k}`}," +
		"H.createElement(\"span\",{className:\"text-sm font-medium text-muted-foreground\"},\nk)," +
		`l<m.length-1&&H.createElement(Ix,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`H.createElement("button",{onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`H.createElement(Ix,{name:"menu",size:20})),` +
		`a&&H.createElement(H.Fragment,null,` +
		"H.createElement(\"div\",{className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",onClick:()=>\n{h(null)}})," +
		`H.createElement("div",{className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`H.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`H.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`H.createElement(Ix,{name:"close",size:16}))),` +
		"H.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nH.createElement(uBd,null)))))};"

	dtcRepl := `function vBd(){/*__agSettingsMenuSwipePatch*/var a=Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE),f=JSON.stringify([a,b,c,d]),[g,h]=(0,H.useState)(null);` +
		`a=g===f;b=Ezd();c=chrome.i18n.getMessage("4443708753465469855");` +
		`var _hr=(0,H.useRef)(null),_sr=(0,H.useRef)({open:a,key:f});_sr.current={open:a,key:f};` +
		`(0,H.useEffect)(()=>{var _root=_hr.current?.parentElement;if(!_root)return;` +
		`var _cl=null,_tm=null,` +
		`_ct=()=>{_tm!==null&&(clearTimeout(_tm),_tm=null)},` +
		`_rst=()=>{_ct();_cl?.();_cl=null},` +
		`_onS=k=>{if(window.__agTouchGestures&&window.__agTouchGestures.installed)return;_rst();if(!k.touches||k.touches.length!==1)return;` +
		`var l=k.touches[0],n=l.target??k.target;n instanceof Element||(n=n?.parentElement);` +
		`if(!(n instanceof Element&&_root.contains(n)))return;` +
		`var _rc=_root.getBoundingClientRect();if(_rc.width<=0)return;` +
		`var _onBtn=!!n.closest('[data-testid="open-settings-menu-btn"],[aria-label="Open settings menu"]');` +
		`if(!_onBtn&&(l.clientX<_rc.left+24||l.clientX>_rc.right-24))return;` +
		`if(n.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="slider"]'))return;` +
		`var _doc=_root.ownerDocument;` +
		`if(_doc&&_doc.querySelector('.agy-picker-backdrop,.agy-remote-backdrop,.agy-ga-backdrop,.agy-cat-backdrop,.agy-ai-backdrop,[role="alertdialog"][data-state="open"],[role="alertdialog"][data-open],[role="menu"][data-open],[data-radix-popper-content-wrapper],[data-bottom-sheet-popup]'))return;` +
		`var q=_sr.current.open,r=q?"left":"right",t=q?-1:1,` +
		`v=_doc?.defaultView??window,w=performance.now(),` +
		`x=l.clientX,y=l.clientY,z=x,A=0,B=0,C=!1,D=!1,E=[{x,time:w}],` +
		`G=R=>{for(let S=0;S<R.length;S++){let T=R[S];if(T.identifier===l.identifier)return T}},` +
		`I=()=>{var R=(z-x)*t;if(R>=64&&B-R<=24)return!0;if(A!==t)return!1;` +
		`for(var S=performance.now();E.length>1&&S-E[0].time>120;)E.shift();` +
		`var T=E[0];S-=T.time;T=(z-T.x)*t;return R>=48&&T>=48&&S>=16&&T/S>=.5},` +
		`J=()=>{_sr.current.open===q&&h(q?null:_sr.current.key)},` +
		`K=()=>{D=!0;_tm=null;J()},` +
		`L=R=>{var S=performance.now(),T=R-z;T!==0&&(A=T>0?1:-1);z=R;` +
		`E.length===1&&Math.abs(R-x)<=22&&(E[0].time=Math.max(E[0].time,S-16));` +
		`for(E.push({x:R,time:S});E.length>2&&S-E[0].time>120;)E.shift();B=Math.max(B,(R-x)*t)},` +
		`N=R=>{var S=R.touches.length===1?G(R.touches):void 0;if(S)if(D)R.cancelable&&R.preventDefault();` +
		`else{if(!C){var T=S.clientX-x,V=S.clientY-y;` +
		`if(Math.hypot(T,V)<11){performance.now()-w>450&&_rst();return}` +
		`if(performance.now()-w>450||Math.abs(T)<=1.5*Math.abs(V)||(T<0?"left":"right")!==r||R.defaultPrevented){_rst();return}` +
		`var _blk=!1;` +
		`if(!_onBtn)a:{for(T=n;T&&T!==_root;T=T.parentElement){var W=v.getComputedStyle(T);` +
		`if(W.touchAction!=="auto"&&W.touchAction!=="manipulation"&&!/pan-(x|left|right)/.test(W.touchAction)){_blk=!0;break a}` +
		`if(T instanceof HTMLElement&&(W.overflowX==="auto"||W.overflowX==="scroll")){V=T.scrollWidth-T.clientWidth;` +
		`var X=W.direction==="rtl";W=X?-V:0;X=X?0:V;` +
		`if(V>1&&(r==="left"?T.scrollLeft<X-1:T.scrollLeft>W+1)){_blk=!0;break a}}}}` +
		`if(_blk){_rst();return}C=!0}` +
		`R.cancelable&&R.preventDefault();L(S.clientX);R=(z-x)*t;` +
		`R>=64&&B-R<=24?_tm===null&&(_tm=setTimeout(K,220)):_ct()}else _rst()},` +
		`O=R=>{if(!G(R.touches)&&(_rst(),!D&&C)){var S=G(R.changedTouches);` +
		`!S&&R.changedTouches.length>0||(S&&(S.clientX-z)*t>0&&L(S.clientX),I()&&J())}},` +
		`P=R=>{G(R.touches)||_rst()},Q=()=>{D||_rst()};` +
		`v.addEventListener("touchmove",N,{passive:!1});v.addEventListener("touchend",O);` +
		`v.addEventListener("touchcancel",P);v.addEventListener("contextmenu",Q,!0);` +
		`_cl=()=>{v.removeEventListener("touchmove",N);v.removeEventListener("touchend",O);` +
		`v.removeEventListener("touchcancel",P);v.removeEventListener("contextmenu",Q,!0)}};` +
		`_root.addEventListener("touchstart",_onS,{capture:!0,passive:!0});` +
		`return()=>{_rst();_root.removeEventListener("touchstart",_onS,{capture:!0})}},[]);` +
		`return H.createElement(H.Fragment,null,` +
		`H.createElement("div",{ref:_hr,className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`H.createElement("div",{className:"flex items-center gap-1.5 select-none"},` +
		"b.map((k,l,m)=>H.createElement(H.Fragment,{key:`${l}-${k}`}," +
		"H.createElement(\"span\",{className:\"text-sm font-medium text-muted-foreground\"},\nk)," +
		`l<m.length-1&&H.createElement(Ix,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`H.createElement("button",{"data-testid":"open-settings-menu-btn",onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`H.createElement(Ix,{name:"menu",size:20})),` +
		`a&&H.createElement(H.Fragment,null,` +
		"H.createElement(\"div\",{\"data-testid\":\"settings-menu-backdrop\",className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",onClick:()=>\n{h(null)}})," +
		`H.createElement("div",{"data-testid":"settings-menu-drawer",className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`H.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`H.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`H.createElement(Ix,{name:"close",size:16}))),` +
		"H.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nH.createElement(uBd,null)))))};"

	dtcTargetV243 := `function b1c(){var a=Ml($E),b=Ml(aF),c=Ml(bF),d=Ml(dF),f=JSON.stringify([a,b,c,d]),[g,h]=(0,I.useState)(null);` +
		`a=g===f;b=nYc();c=chrome.i18n.getMessage("4443708753465469855");return I.createElement(I.Fragment,null,` +
		`I.createElement("div",{className:"h-12 w-full bg-background flex items-center px-16 shrink-0 z-20"},` +
		`I.createElement("div",{className:"flex items-center gap-1.5 select-none","data-testid":"settings-fullscreen-breadcrumbs"},` +
		"b.map((k,l,m)=>I.createElement(I.Fragment,{key:`${l}-${k}`}," +
		"I.createElement(\"span\",\n{className:\"text-sm font-medium text-muted-foreground\"},k)," +
		`l<m.length-1&&I.createElement(dy,{name:"chevron_right",size:14,className:"text-muted-foreground/60 shrink-0"}))))),` +
		`I.createElement("button",{onClick:()=>{h(f)},className:"absolute top-2 left-4 z-30 p-1.5 rounded-md hover:bg-muted text-muted-foreground hover:text-foreground transition-colors","aria-label":c},` +
		`I.createElement(dy,{name:"menu",size:20})),` +
		`a&&I.createElement(I.Fragment,null,` +
		"I.createElement(\"div\",{className:\"absolute inset-0 bg-black/45 z-40 transition-opacity animate-in fade-in\",\nonClick:()=>{h(null)}})," +
		`I.createElement("div",{className:"surface-opaque absolute left-0 top-0 bottom-0 w-[240px] bg-sidebar z-50 shadow-2xl flex flex-col animate-in slide-in-from-left duration-200"},` +
		`I.createElement("div",{className:"flex justify-end items-center px-4 py-2"},` +
		`I.createElement("button",{onClick:()=>{h(null)},className:"p-1 rounded hover:bg-muted text-muted-foreground hover:text-foreground"},` +
		`I.createElement(dy,{name:"close",size:16}))),` +
		"I.createElement(\"div\",{className:\"flex-1 overflow-hidden min-h-0\"},\nI.createElement(a1c,null)))))};"

	dtcReplV243 := strings.ReplaceAll(dtcRepl, "function vBd()", "function b1c()")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "Fl(XD),b=Fl(YD),c=Fl(ZD),d=Fl(aE)", "Ml($E),b=Ml(aF),c=Ml(bF),d=Ml(dF)")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "b=Ezd();", "b=nYc();")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "H.createElement", "I.createElement")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "H.Fragment", "I.Fragment")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "(0,H.", "(0,I.")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "I.createElement(Ix,", "I.createElement(dy,")
	dtcReplV243 = strings.ReplaceAll(dtcReplV243, "I.createElement(uBd,null)", "I.createElement(a1c,null)")

	if strings.Contains(content, dtcTarget) {
		content = strings.Replace(content, dtcTarget, dtcRepl, 1)
		fmt.Println("[web-patch] Successfully patched Settings menu drawer swipe (__agSettingsMenuSwipePatch)")
		return content, true
	}
	if strings.Contains(content, dtcTargetV243) {
		content = strings.Replace(content, dtcTargetV243, dtcReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Settings menu drawer swipe (v2.43.0 __agSettingsMenuSwipePatch)")
		return content, true
	}
	fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Settings menu pattern (vBd) did not match in main.js")
	return content, false
}

// PatchTerminalMobile (24/26) guards xterm/PTY resize against degenerate widths and hooks mobile clipboard copy.
func PatchTerminalMobile(content string) (string, bool) {
	if strings.Contains(content, "__agTerminalMobilePatch") {
		fmt.Println("[web-patch] Terminal mobile patch already present in main.js")
		return content, false
	}

	modified := false

	resizeTarget := `useAutoResize(a,b,c){(0,H.useEffect)(()=>{if(a&&b){var d=new eFc;a.loadAddon(d);` +
		`var f=new ResizeObserver(g=>{if(g&&g.length!==0&&(g=dFc(d))&&g.cols>0&&g.rows>0){` +
		`let h=dFc(d);h&&d._terminal&&!isNaN(h.cols)&&!isNaN(h.rows)&&` +
		`(g=d._terminal._core,d._terminal.rows!==h.rows||d._terminal.cols!==h.cols)&&` +
		"(g._renderService.clear(),d._terminal.resize(h.cols,h.rows));\n" +
		`a.cols>0&&a.rows>0&&c(a.cols,a.rows)}});f.observe(b);return()=>{f.disconnect();d.dispose()}}},[a,b,c])}`
	resizeRepl := `useAutoResize(a,b,c){(0,H.useEffect)(()=>{if(a&&b){/*__agTerminalMobilePatch*/var d=new eFc;a.loadAddon(d);` +
		`var _fit=()=>{try{if(!b.isConnected)return;var _r=b.getBoundingClientRect();` +
		`if(!_r||_r.width<80||_r.height<32)return;` +
		`var _cs=window.getComputedStyle?window.getComputedStyle(b):null;` +
		`if(_cs&&(_cs.display==="none"||_cs.visibility==="hidden"))return;` +
		`var _h=dFc(d);if(!_h||!d._terminal||isNaN(_h.cols)||isNaN(_h.rows)||_h.cols<10||_h.rows<2)return;` +
		`(d._terminal.rows!==_h.rows||d._terminal.cols!==_h.cols)&&` +
		`(d._terminal._core._renderService.clear(),d._terminal.resize(_h.cols,_h.rows));` +
		`a.cols>=10&&a.rows>=2&&c(a.cols,a.rows)}catch(_){}},` +
		`_raf=0,_sched=()=>{_raf||(typeof requestAnimationFrame==="function"?_raf=requestAnimationFrame(()=>{_raf=0;_fit()}):_fit())};` +
		`var f=new ResizeObserver(g=>{g&&g.length!==0&&_fit()});f.observe(b);_sched();` +
		`try{document.fonts&&document.fonts.ready&&document.fonts.ready.then(_sched)}catch(_){}` +
		`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.registerTerminal==="function"&&window.__agTerminalMobile.registerTerminal(a,b,c,_sched)}catch(_){}` +
		`return()=>{if(_raf&&typeof cancelAnimationFrame==="function")cancelAnimationFrame(_raf);` +
		`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.unregisterTerminal==="function"&&window.__agTerminalMobile.unregisterTerminal(a)}catch(_){}` +
		`f.disconnect();d.dispose()}}},[a,b,c])}`

	resizeTargetV243 := `useAutoResize(a,b,c){(0,I.useEffect)(()=>{if(a&&b){var d=new m$e;a.loadAddon(d);` +
		`var f=new ResizeObserver(g=>{if(g&&g.length!==0&&(g=l$e(d))&&g.cols>0&&g.rows>0){` +
		`let h=l$e(d);h&&d._terminal&&!isNaN(h.cols)&&!isNaN(h.rows)&&` +
		`(g=d._terminal._core,d._terminal.rows!==h.rows||d._terminal.cols!==h.cols)&&` +
		"(g._renderService.clear(),d._terminal.resize(h.cols,h.rows));\n" +
		`a.cols>0&&a.rows>0&&c(a.cols,a.rows)}});f.observe(b);return()=>{f.disconnect();d.dispose()}}},[a,b,c])}`
	resizeReplV243 := `useAutoResize(a,b,c){(0,I.useEffect)(()=>{if(a&&b){/*__agTerminalMobilePatch*/var d=new m$e;a.loadAddon(d);` +
		`var _fit=()=>{try{if(!b.isConnected)return;var _r=b.getBoundingClientRect();` +
		`if(!_r||_r.width<80||_r.height<32)return;` +
		`var _cs=window.getComputedStyle?window.getComputedStyle(b):null;` +
		`if(_cs&&(_cs.display==="none"||_cs.visibility==="hidden"))return;` +
		`var _h=l$e(d);if(!_h||!d._terminal||isNaN(_h.cols)||isNaN(_h.rows)||_h.cols<10||_h.rows<2)return;` +
		`(d._terminal.rows!==_h.rows||d._terminal.cols!==_h.cols)&&` +
		`(d._terminal._core._renderService.clear(),d._terminal.resize(_h.cols,_h.rows));` +
		`a.cols>=10&&a.rows>=2&&c(a.cols,a.rows)}catch(_){}},` +
		`_raf=0,_sched=()=>{_raf||(typeof requestAnimationFrame==="function"?_raf=requestAnimationFrame(()=>{_raf=0;_fit()}):_fit())};` +
		`var f=new ResizeObserver(g=>{g&&g.length!==0&&_fit()});f.observe(b);_sched();` +
		`try{document.fonts&&document.fonts.ready&&document.fonts.ready.then(_sched)}catch(_){}` +
		`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.registerTerminal==="function"&&window.__agTerminalMobile.registerTerminal(a,b,c,_sched)}catch(_){}` +
		`return()=>{if(_raf&&typeof cancelAnimationFrame==="function")cancelAnimationFrame(_raf);` +
		`try{window.__agTerminalMobile&&typeof window.__agTerminalMobile.unregisterTerminal==="function"&&window.__agTerminalMobile.unregisterTerminal(a)}catch(_){}` +
		`f.disconnect();d.dispose()}}},[a,b,c])}`

	if strings.Contains(content, resizeTarget) {
		content = strings.Replace(content, resizeTarget, resizeRepl, 1)
		modified = true
	} else if strings.Contains(content, resizeTargetV243) {
		content = strings.Replace(content, resizeTargetV243, resizeReplV243, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: useAutoResize pattern did not match in main.js")
	}

	ptyResizeTarget := `async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){`
	ptyResizeRepl := `async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&a>=10&&b>=2&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){`
	if strings.Contains(content, ptyResizeTarget) {
		content = strings.Replace(content, ptyResizeTarget, ptyResizeRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: grb.resize pattern did not match in main.js")
	}

	copyTarget := "navigator.clipboard.writeText(a.getSelection()).catch(c=>\n{console.warn(\"Failed to copy text to clipboard:\",c)})"
	copyRepl := `(window.__agTerminalMobile&&typeof window.__agTerminalMobile.copyText==="function"` +
		`?Promise.resolve(window.__agTerminalMobile.copyText(a.getSelection()))` +
		":navigator.clipboard.writeText(a.getSelection())).catch(c=>\n{console.warn(\"Failed to copy text to clipboard:\",c)})"
	if strings.Contains(content, copyTarget) {
		content = strings.Replace(content, copyTarget, copyRepl, 1)
		modified = true
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: useTerminalCopyPaste pattern did not match in main.js")
	}

	if modified {
		fmt.Println("[web-patch] Successfully patched Terminal mobile resize & copy hooks (__agTerminalMobilePatch)")
	}
	return content, modified
}

// PatchContextQuotaIndicator (25/26) makes the Context and Quota indicator reliably render
// and open on touch/narrow viewports in both Google OAuth and BYOK modes.
func PatchContextQuotaIndicator(content string) (string, bool) {
	if strings.Contains(content, "__agContextIndicatorPatch") {
		fmt.Println("[web-patch] Context & quota indicator patch already present in main.js")
		return content, false
	}

	jydTargetV243 := `function X8d(a){a=zJ(a);return Nl(a,{selector:S8d,equalityFn:T8d})};`
	jydReplV243 := `function X8d(a){/*__agContextIndicatorPatch*/var b=AJ(a);return Nl(b??yJ,{selector:S8d,equalityFn:T8d})};`
	ehdTargetV243 := `contextUsageIndicator:seb&&d?I.createElement(Z8d,{conversationId:d}):void 0,`
	ehdReplV243 := `contextUsageIndicator:seb?I.createElement(Z8d,{conversationId:d,currentModelConfig:typeof Ba!=="undefined"?Ba:void 0,quotaScope:typeof Da!=="undefined"?Da:void 0}):void 0,`
	lydTargetV243 := `function Z8d({conversationId:a}){var b=X8d(a),c=BE();a=HX(a);c=c?a:void 0;a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=W8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return I.createElement(yU,{open:d,onOpenChange:h,placement:"top-end"},` +
		"I.createElement(zU,{asChild:!0},I.createElement(XI,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:sj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement($8d,{fraction:b.usedFraction}))),I.createElement(AU,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"I.createElement(a9d,{summary:b,percent:k}),a&&I.createElement(b9d,{quotaScope:c})))}\n" +
		`function b9d({quotaScope:a}){return WBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},I.createElement(AX.Provider,{value:a},I.createElement(dPc,null)))}`
	lydReplV243 := `function Z8d({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){` +
		`var _cid=a,b=X8d(a),c=BE();` +
		`var _bs=HX(a);c=_qs!==void 0?_qs:(c?_bs:void 0);` +
		`a=wk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,I.useState)(!1),g=W8d(),h=(0,I.useCallback)(p=>{p&&g();f(p)},[g]);` +
		`var _isMobSheet=DM(),` +
		`_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),` +
		`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||` +
		byokValueRangeJS("_mc") +
		`||_agByokOnly)),` +
		`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),` +
		`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),` +
		`_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";` +
		`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}` +
		`return I.createElement(yU,{open:d,onOpenChange:h,placement:"top-end"},` +
		`I.createElement(zU,{asChild:!0},I.createElement(XI,{type:"button",variant:"ghost",size:"icon-lg",` +
		`"data-testid":"context-usage-indicator","aria-label":_aria,` +
		`className:sj("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},` +
		`I.createElement($8d,{fraction:_frac}))),` +
		`I.createElement(AU,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},` +
		`b?I.createElement(a9d,{summary:b,percent:k}):` +
		`I.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},` +
		`I.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),` +
		`I.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},` +
		`I.createElement("span",null,"0% used")," ",` +
		`I.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),` +
		`I.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0% of the context window used"})),` +
		`_isByok&&I.createElement("div",{className:"px-3 pb-2"},` +
		`I.createElement("div",{"data-testid":"context-usage-byok-note"},` +
		`I.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),` +
		`I.createElement("span",{className:"agy-ctx-byok-model"},typeof _agFmtModel==="function"?_agFmtModel(_mc.label,_mc):(_mc.label||(_isLocalHf?"Local":"BYOK"))))),` +
		"a&&I.createElement(b9d,{quotaScope:c,isMobSheet:_isMobSheet})))}\n" +
		`function b9d({quotaScope:a,isMobSheet:_ms}){return WBd(a)?null:I.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&I.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),I.createElement(AX.Provider,{value:a},I.createElement(dPc,null)))}`
	atTargetV243 := `function yU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,t=DM()&&!m,`
	atReplV243 := `function yU({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=I.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(DM()||_agNarrowPop)&&!m,`
	vweTargetV243 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c)),f(await d(W7(a,{contextUsageIndicatorEnabled:c})))"
	vweReplV243 := "b?.store(\"contextUsageIndicatorEnabled\",\nString(c));try{f(await d(W7(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}"

	if strings.Contains(content, jydTargetV243) && strings.Contains(content, ehdTargetV243) &&
		strings.Contains(content, lydTargetV243) && strings.Contains(content, atTargetV243) &&
		strings.Contains(content, vweTargetV243) {
		content = strings.Replace(content, jydTargetV243, jydReplV243, 1)
		content = strings.Replace(content, ehdTargetV243, ehdReplV243, 1)
		content = strings.Replace(content, lydTargetV243, lydReplV243, 1)
		content = strings.Replace(content, atTargetV243, atReplV243, 1)
		content = strings.Replace(content, vweTargetV243, vweReplV243, 1)
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (v2.43.0 __agContextIndicatorPatch)")
		return content, true
	}

	jydTarget := `function K8d(a){a=VI(a);return Gl(a,{selector:F8d,equalityFn:G8d})};`
	jydRepl := `function K8d(a){/*__agContextIndicatorPatch*/var b=WI(a);return Gl(b??TI,{selector:F8d,equalityFn:G8d})};`

	ehdTarget := `contextUsageIndicator:xcb&&d?H.createElement(P8d,{conversationId:d}):void 0,`
	ehdRepl := `contextUsageIndicator:xcb?H.createElement(P8d,{conversationId:d,currentModelConfig:Ba,quotaScope:Da}):void 0,`

	lydTarget := `function P8d({conversationId:a}){var b=K8d(a),c=sI();a=y_(a);c=c?a:void 0;a=qk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,H.useState)(!1),g=J8d(),h=(0,H.useCallback)(p=>{p&&g();f(p)},[g]);if(!b)return null;` +
		`var k=Math.round(b.usedFraction*100),l=String(k),m=b.usedFraction>=.8,n=chrome.i18n.getMessage("4258947925331040149",[l]);` +
		`l=chrome.i18n.getMessage("3770515900952177614",[l]);return H.createElement(DQ,{open:d,onOpenChange:h,placement:"top-end"},` +
		"H.createElement(JQ,{asChild:!0},H.createElement(TH,\n{variant:\"ghost\",size:\"icon-lg\"," +
		`"data-testid":"context-usage-indicator","aria-label":b.compactedSinceLastCall?n:l,` +
		`className:yj("rounded-full",m?"text-warning":"text-muted-foreground")},` +
		`H.createElement(Q8d,{fraction:b.usedFraction}))),H.createElement(KQ,{className:"w-80 !p-0",scrollable:!0,"data-testid":"context-usage-popover"},` +
		"H.createElement(R8d,{summary:b,percent:k}),a&&H.createElement(S8d,{quotaScope:c})))}\n" +
		`function S8d({quotaScope:a}){return N8d(a)?null:H.createElement("div",{className:"border-t border-border px-1 py-2"},H.createElement(o2.Provider,{value:a},H.createElement(Nud,null)))}`

	lydRepl := `function P8d({conversationId:a,currentModelConfig:_mc,quotaScope:_qs}){` +
		`var _cid=a,b=K8d(a),c=sI();` +
		`var _bs=y_(a);c=_qs!==void 0?_qs:(c?_bs:void 0);` +
		`a=qk().get("inputComponent")?.showModelUsage===!0;` +
		`var [d,f]=(0,H.useState)(!1),g=J8d(),h=(0,H.useCallback)(p=>{p&&g();f(p)},[g]);` +
		`var _agNarrowCtx=Kfc()<2,_isMobSheet=VL()||(_agNarrowCtx&&UL()),` +
		`_agByokOnly=typeof window!=="undefined"&&!window.__APP_CONFIG__?.isRemoteControl&&typeof window.__agIsByokOnlyMode==="function"&&window.__agIsByokOnlyMode()===!0,` +
		`_isLocalHf=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::local-huggingface::")===0||/^(?:models\/)?local-huggingface::/.test(_mc.modelId)))||(typeof _mc.label==="string"&&/^(?:models\/)?local-huggingface::/.test(_mc.label))||(_agByokOnly&&typeof window.__agIsLocalHfModel==="function"&&window.__agIsLocalHfModel(_mc.label,_mc.modelId)))),` +
		`_isByok=!!(_mc&&((typeof _mc.modelId==="string"&&(_mc.modelId.indexOf("agy-byok::")===0||/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.modelId)||_mc.modelId==="byok-setup-required"))||(typeof _mc.label==="string"&&(/^(?:models\/)?(?:prof_[A-Za-z0-9_-]+|local-huggingface)::/.test(_mc.label)||_mc.label==="byok-setup-required"))||` +
		byokValueRangeJS("_mc") +
		`||_agByokOnly)),` +
		`_frac=b?b.usedFraction:0,k=b?Math.round(b.usedFraction*100):0,l=String(k),m=!!(b&&b.usedFraction>=.8),` +
		`n=chrome.i18n.getMessage("4258947925331040149",[l]),_l2=chrome.i18n.getMessage("3770515900952177614",[l]),` +
		`_aria=b?(b.compactedSinceLastCall?n:_l2):"Context window and model quota";` +
		`if(typeof window!=="undefined"&&_mc&&typeof _mc.modelId==="string"){window.__agActiveModelId=_mc.modelId;if(_cid)(window.__agConvModelIds=window.__agConvModelIds||{})[_cid]=_mc.modelId}` +
		`return H.createElement(DQ,{open:d,onOpenChange:h,placement:"top-end"},` +
		`H.createElement(JQ,{asChild:!0},H.createElement(TH,{type:"button",variant:"ghost",size:"icon-lg",` +
		`"data-testid":"context-usage-indicator","aria-label":_aria,` +
		`className:yj("rounded-full agy-ctx-indicator-btn",m?"text-warning":"text-muted-foreground")},` +
		`H.createElement(Q8d,{fraction:_frac}))),` +
		`H.createElement(KQ,{className:"w-80 max-w-[calc(100vw-16px)] !p-0 agy-ctx-popover",scrollable:!0,finalFocus:!1,"data-testid":"context-usage-popover"},` +
		`b?H.createElement(R8d,{summary:b,percent:k}):` +
		`H.createElement("div",{className:"flex flex-col gap-2 p-3 text-sm","data-testid":"context-usage-panel"},` +
		`H.createElement("div",{className:"font-medium text-muted-foreground"},"Context Window"),` +
		`H.createElement("div",{className:"flex items-center justify-between text-foreground tabular-nums"},` +
		`H.createElement("span",null,"0% used")," ",` +
		`H.createElement("span",{className:"text-muted-foreground"},"Waiting for first response")),` +
		`H.createElement("div",{className:"flex h-1.5 w-full overflow-hidden rounded-full bg-muted",role:"img","aria-label":"0% of the context window used"})),` +
		`_isByok&&H.createElement("div",{className:"px-3 pb-2"},` +
		`H.createElement("div",{"data-testid":"context-usage-byok-note"},` +
		`H.createElement("span",null,_isLocalHf?"Local":"Custom API Key"),` +
		`H.createElement("span",{className:"agy-ctx-byok-model"},_agFmtModel(_mc.label,_mc)||(_isLocalHf?"Local":"BYOK")))),` +
		"a&&H.createElement(S8d,{quotaScope:c,isMobSheet:_isMobSheet})))}\n" +
		`function S8d({quotaScope:a,isMobSheet:_ms}){return N8d(a)?null:H.createElement("div",{className:"border-t border-border px-1 py-2"},_ms&&H.createElement("div",{"data-testid":"context-quota-mobile-header",className:"px-2 pb-1 text-sm font-medium text-muted-foreground"},"Model Quota"),H.createElement(o2.Provider,{value:a},H.createElement(Nud,null)))}`

	atTarget := `function DQ({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=H.useState(b),q=a!==void 0,r=q?a:n,t=VL()&&!m,`
	atRepl := `function DQ({open:a,defaultOpen:b=!1,onOpenChange:c,onOpenChangeComplete:d,placement:f="bottom-start",matchTriggerWidth:g=!1,children:h,openOnMouseDown:k=!1,modal:l,disableMobileSheet:m=!1}){var [n,p]=H.useState(b),q=a!==void 0,r=q?a:n,_agNarrowPop=Kfc()<2,t=(VL()||(_agNarrowPop&&UL()))&&!m,`

	vweTarget := `b?.store("contextUsageIndicatorEnabled",String(c)),f(await d(H9(a,{contextUsageIndicatorEnabled:c})))`
	vweRepl := `b?.store("contextUsageIndicatorEnabled",String(c));try{f(await d(H9(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}`

	if strings.Contains(content, jydTarget) && strings.Contains(content, ehdTarget) &&
		strings.Contains(content, lydTarget) && strings.Contains(content, atTarget) &&
		strings.Contains(content, vweTarget) {
		content = strings.Replace(content, jydTarget, jydRepl, 1)
		content = strings.Replace(content, ehdTarget, ehdRepl, 1)
		content = strings.Replace(content, lydTarget, lydRepl, 1)
		content = strings.Replace(content, atTarget, atRepl, 1)
		content = strings.Replace(content, vweTarget, vweRepl, 1)
		fmt.Println("[web-patch] Successfully patched Context & quota indicator (__agContextIndicatorPatch)")
		return content, true
	}

	fmt.Fprintf(os.Stderr,
		"[web-patch] WARNING: Context & quota indicator patterns did not match (K8d=%v, ehd=%v, P8d=%v, DQ=%v, H9=%v)\n",
		strings.Contains(content, jydTarget),
		strings.Contains(content, ehdTarget),
		strings.Contains(content, lydTarget),
		strings.Contains(content, atTarget),
		strings.Contains(content, vweTarget),
	)
	return content, false
}

// PatchAgentNotifications (26/26) enables desktop-style native Android agent notifications.
func PatchAgentNotifications(content string) (string, bool) {
	if strings.Contains(content, "__agAgentNotificationsPatch") {
		fmt.Println("[web-patch] Agent notifications patch already present in main.js")
		return content, false
	}

	uaeSendTarget := `else if(typeof document==="undefined"||!document.hasFocus()){try{var g=new Notification(a.title,{body:a.body,silent:f,tag:a.id})}`
	uaeSendRepl := `else if(/*__agAgentNotificationsPatch*/window.__agAgentNotifications?.shouldShowNotification?window.__agAgentNotifications.shouldShowNotification(a):(typeof document==="undefined"||!document.hasFocus()||!!window.__agAgentNotifications?.shouldAllowForegroundNotification?.(a))){try{var g=new Notification(a.title,{body:a.body,silent:f,tag:a.id,data:a.payload})}`

	dnbFinishTarget := `if(l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`
	dnbFinishRepl := `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?`
	dnbFinishTargetV243 := "if(l(p,go(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});\nlet u=t.annotations?.coordinator?"
	dnbFinishReplV243 := "if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!==\"undefined\"&&document.visibilityState===\"visible\"&&document.hasFocus()))||l(p,go(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});\nlet u=t.annotations?.coordinator?"
	if !strings.Contains(content, dnbFinishTarget) && strings.Contains(content, dnbFinishTargetV243) {
		dnbFinishTarget, dnbFinishRepl = dnbFinishTargetV243, dnbFinishReplV243
	}

	uaeClearTarget := `async clearNotifications(a){this.extensionApi?this.extensionApi.clearBrowserNotifications({cascadeId:a}).catch(b=>{console.error("[WebNotificationService] Failed to clear notifications:",b)}):this.isEmbedded?(a=P2e(new P8,(new n2e).setCascadeId(a)),R8(a)):this.tracker.clear(a)}`
	uaeClearRepl := `async clearNotifications(a){this.extensionApi?this.extensionApi.clearBrowserNotifications({cascadeId:a}).catch(b=>{console.error("[WebNotificationService] Failed to clear notifications:",b)}):this.isEmbedded?(a=P2e(new P8,(new n2e).setCascadeId(a)),R8(a)):(this.tracker.clear(a),window.__agAgentNotifications?.clearForConversation?.(a))}`
	uaeClearTargetV243 := `async clearNotifications(a){this.extensionApi?this.extensionApi.clearBrowserNotifications({cascadeId:a}).catch(b=>{console.error("[WebNotificationService] Failed to clear notifications:",b)}):this.isEmbedded?(a=n2e(new x7,(new L1e).setCascadeId(a)),z7(a)):this.tracker.clear(a)}`
	uaeClearReplV243 := `async clearNotifications(a){this.extensionApi?this.extensionApi.clearBrowserNotifications({cascadeId:a}).catch(b=>{console.error("[WebNotificationService] Failed to clear notifications:",b)}):this.isEmbedded?(a=n2e(new x7,(new L1e).setCascadeId(a)),z7(a)):(this.tracker.clear(a),window.__agAgentNotifications?.clearForConversation?.(a))}`
	if !strings.Contains(content, uaeClearTarget) && strings.Contains(content, uaeClearTargetV243) {
		uaeClearTarget, uaeClearRepl = uaeClearTargetV243, uaeClearReplV243
	}

	dgbInviewTarget := `z.dispatch(Anb(Pb=>ua.notificationService.sendNotification(Pb),ea.product.nameShort,ea.product.soundFiles,Pb=>{ua.notificationService.playSound?.(Pb)},Pb=>{var Jb;if(Jb=document.visibilityState==="visible"&&document.hasFocus()){`
	dgbInviewRepl := `z.dispatch(Anb(Pb=>ua.notificationService.sendNotification(Pb),ea.product.nameShort,ea.product.soundFiles,Pb=>{ua.notificationService.playSound?.(Pb)},Pb=>{var Jb;if(Jb=window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():document.visibilityState==="visible"&&document.hasFocus()){`
	dgbInviewTargetV243 := "z.dispatch(Urb(rb=>cb.notificationService.sendNotification(rb),Za.product.nameShort,\nZa.product.soundFiles,rb=>{cb.notificationService.playSound?.(rb)},rb=>{var ab;if(ab=document.visibilityState===\"visible\"&&document.hasFocus()){"
	dgbInviewReplV243 := "z.dispatch(Urb(rb=>cb.notificationService.sendNotification(rb),Za.product.nameShort,\nZa.product.soundFiles,rb=>{cb.notificationService.playSound?.(rb)},rb=>{var ab;if(ab=window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():document.visibilityState===\"visible\"&&document.hasFocus()){"
	if !strings.Contains(content, dgbInviewTarget) && strings.Contains(content, dgbInviewTargetV243) {
		dgbInviewTarget, dgbInviewRepl = dgbInviewTargetV243, dgbInviewReplV243
	}

	routerNavTarget := `h5=p=new Vza({routeTree:SEe,history:q,InnerWrap:k,context:wEe,basepath:p.basepath,parseSearch:UEe,stringifySearch:VEe})`
	routerNavRepl := `h5=p=new Vza({routeTree:SEe,history:q,InnerWrap:k,context:wEe,basepath:p.basepath,parseSearch:UEe,stringifySearch:VEe});window.__agAgentNotifications?.registerNavigator?.(WEe)`
	routerNavTargetV243 := `N4=p=new lAa({routeTree:MLe,history:q,InnerWrap:k,context:qLe,basepath:p.basepath,parseSearch:OLe,stringifySearch:PLe})`
	routerNavReplV243 := `N4=p=new lAa({routeTree:MLe,history:q,InnerWrap:k,context:qLe,basepath:p.basepath,parseSearch:OLe,stringifySearch:PLe});window.__agAgentNotifications?.registerNavigator?.(QLe)`
	if !strings.Contains(content, routerNavTarget) && strings.Contains(content, routerNavTargetV243) {
		routerNavTarget, routerNavRepl = routerNavTargetV243, routerNavReplV243
	}

	notifSettingsTarget := `notificationsSettings:{feature:!1,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`
	notifSettingsRepl := `notificationsSettings:{feature:!0,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`

	eaeSoundTarget := `function K3e(a){return Qj(Pj(),"enable-notifications-settings")&&(a?.getEnableSoundsForSpecialEvents()??!1)}`
	eaeSoundRepl := `function K3e(a){return(!!window.__agAgentNotifications?.hasNativeBridge?.()||Qj(Pj(),"enable-notifications-settings"))&&(a?.getEnableSoundsForSpecialEvents()??!1)}`
	eaeSoundTargetV243 := `function s3e(a){return Lj().getExperimentEnabled("enable-notifications-settings")&&(a?.getEnableSoundsForSpecialEvents()??!1)}`
	eaeSoundReplV243 := `function s3e(a){return(!!window.__agAgentNotifications?.hasNativeBridge?.()||Lj().getExperimentEnabled("enable-notifications-settings"))&&(a?.getEnableSoundsForSpecialEvents()??!1)}`
	if !strings.Contains(content, eaeSoundTarget) && strings.Contains(content, eaeSoundTargetV243) {
		eaeSoundTarget, eaeSoundRepl = eaeSoundTargetV243, eaeSoundReplV243
	}

	if strings.Contains(content, uaeSendTarget) && strings.Contains(content, dnbFinishTarget) &&
		strings.Contains(content, uaeClearTarget) && strings.Contains(content, dgbInviewTarget) &&
		strings.Contains(content, routerNavTarget) && strings.Contains(content, notifSettingsTarget) &&
		strings.Contains(content, eaeSoundTarget) {
		content = strings.Replace(content, uaeSendTarget, uaeSendRepl, 1)
		content = strings.Replace(content, dnbFinishTarget, dnbFinishRepl, 1)
		content = strings.Replace(content, uaeClearTarget, uaeClearRepl, 1)
		content = strings.Replace(content, dgbInviewTarget, dgbInviewRepl, 1)
		content = strings.Replace(content, routerNavTarget, routerNavRepl, 1)
		content = strings.Replace(content, notifSettingsTarget, notifSettingsRepl, 1)
		content = strings.Replace(content, eaeSoundTarget, eaeSoundRepl, 1)
		fmt.Println("[web-patch] Successfully patched Agent notifications (__agAgentNotificationsPatch)")
		return content, true
	}

	fmt.Fprintf(os.Stderr,
		"[web-patch] WARNING: Agent notifications patterns did not match (uae_send=%v, dnb_finish=%v, uae_clear=%v, dgb_inview=%v, router_nav=%v, notif_settings=%v, eae_sound=%v)\n",
		strings.Contains(content, uaeSendTarget),
		strings.Contains(content, dnbFinishTarget),
		strings.Contains(content, uaeClearTarget),
		strings.Contains(content, dgbInviewTarget),
		strings.Contains(content, routerNavTarget),
		strings.Contains(content, notifSettingsTarget),
		strings.Contains(content, eaeSoundTarget),
	)
	return content, false
}

// PatchDefaultPreferences sets first-open Web UI fallback defaults to System theme
// (THEME_MODE_INHERIT = 3) and 12px font size so fresh installs never flash Dark/14px
// before userConfig arrives or when user preferences are unset.
func PatchDefaultPreferences(content string) (string, bool) {
	if strings.Contains(content, "__agDefaultPrefsPatch") {
		fmt.Println("[web-patch] Default preferences patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			`function p6e(a){a=a.rootProvider.getState().userConfig?.userSettings?.themeMode;return a!=null&&a!==0?a:1}`,
			`function p6e(a){/*__agDefaultPrefsPatch*/a=a.rootProvider.getState().userConfig?.userSettings?.themeMode;return a!=null&&a!==0?a:3}`,
		},
		{
			`function x6e(a){a=a.rootProvider.getState().userConfig?.userSettings?.themeMode;return a!=null&&a!==0?a:1}`,
			`function x6e(a){/*__agDefaultPrefsPatch*/a=a.rootProvider.getState().userConfig?.userSettings?.themeMode;return a!=null&&a!==0?a:3}`,
		},
		{
			`sad=1,E$c=14;`,
			`sad=1,E$c=12;`,
		},
		{
			`g1c=1,s0c=14;`,
			`g1c=1,s0c=12;`,
		},
		{
			`function z$c(a,b,c=3,d=!1,f=sad,g=E$c){sad=f;E$c=zoa.includes(g)?g:14;`,
			`function z$c(a,b,c=3,d=!1,f=sad,g=E$c){sad=f;E$c=zoa.includes(g)?g:12;`,
		},
		{
			`function n0c(a,b,c=3,d=!1,f=g1c,g=s0c){g1c=f;s0c=noa.includes(g)?g:14;`,
			`function n0c(a,b,c=3,d=!1,f=g1c,g=s0c){g1c=f;s0c=noa.includes(g)?g:12;`,
		},
		{
			`g=Ul(ij.CONTRAST)??1,h=Ul(ij.FONT_SIZE)??14,k=Ul(ij.SCREEN_READER_MODE)??!1;`,
			`g=Ul(ij.CONTRAST)??1,h=Ul(ij.FONT_SIZE)??12,k=Ul(ij.SCREEN_READER_MODE)??!1;`,
		},
		{
			`g=Nl(mj.CONTRAST)??1,h=Nl(mj.FONT_SIZE)??14,k=Nl(mj.SCREEN_READER_MODE)??!1;`,
			`g=Nl(mj.CONTRAST)??1,h=Nl(mj.FONT_SIZE)??12,k=Nl(mj.SCREEN_READER_MODE)??!1;`,
		},
		{
			"p=(0,I.useSyncExternalStore)(R$c,\nM$c,M$c),q=Ul(ij.FONT_SIZE)??14,",
			"p=(0,I.useSyncExternalStore)(R$c,\nM$c,M$c),q=Ul(ij.FONT_SIZE)??12,",
		},
		{
			`p=(0,H.useSyncExternalStore)(F0c,A0c,A0c),q=Nl(mj.FONT_SIZE)??14,`,
			`p=(0,H.useSyncExternalStore)(F0c,A0c,A0c),q=Nl(mj.FONT_SIZE)??12,`,
		},
		{
			`FONT_SIZE:{custom:{get:({stateStore:a,storageService:b})=>{a=kgf(G9(a,"fontSize"));if(a!==void 0)return a;b=b?.get("jetski.fontSize");return(b!==void 0?kgf(Number(b)):void 0)??14}`,
			`FONT_SIZE:{custom:{get:({stateStore:a,storageService:b})=>{a=kgf(G9(a,"fontSize"));if(a!==void 0)return a;b=b?.get("jetski.fontSize");return(b!==void 0?kgf(Number(b)):void 0)??12}`,
		},
	}

	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified && !strings.Contains(content, "__agDefaultPrefsPatch") {
		content = "/*__agDefaultPrefsPatch*/" + content
	}
	if modified {
		fmt.Println("[web-patch] Successfully patched default System theme & 12px font size (__agDefaultPrefsPatch)")
	}
	return content, modified
}

// Paragrav 3D-faceted wing emblem paths (painter's-algorithm nested layers
// prevent sub-pixel anti-aliasing seams between adjacent facets).
// The wing path spans x=[4.98, 19.92] (w=14.94) and y=[2.40, 21.60] (h=19.19),
// optically centered at (12, 12). Tightening the viewBox from "0 0 24 24" to
// "1.6 1.6 20.8 20.8" removes excessive outer whitespace (+15.4% glyph boost)
// while retaining ~0.80 units (~3.9%) of safe anti-aliasing margin on top/bottom.
const (
	paragravLogoViewBox    = `1.6 1.6 20.8 20.8`
	paragravLogoPath       = `M5.29,3.26C5.20,2.99 5.30,2.70 5.52,2.53C5.74,2.37 6.05,2.36 6.28,2.51L19.47,11.16C19.75,11.35 19.92,11.66 19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74L7.18,14.63L5.28,12.73C4.88,12.33 4.88,11.67 5.28,11.27L7.18,9.37Z`
	paragravLogoMidBotPath = `M7.18,9.37L19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74L7.18,14.63L5.28,12.73C4.88,12.33 4.88,11.67 5.28,11.27Z`
	paragravLogoBotPath    = `M7.18,14.63L19.92,12.00C19.92,12.34 19.75,12.65 19.47,12.84L6.28,21.49C6.05,21.64 5.74,21.63 5.52,21.47C5.30,21.30 5.20,21.01 5.29,20.74Z`
)

// PatchParagravBranding (post-patch branding pass) rebrands visible product titles,
// safe UI display strings, and upstream Antigravity SVG brand marks (Ay, u8a, B8a)
// in generated/main.js to Paragrav after all upstream patches run, preserving JS
// identifiers, upstream .mp3 filenames, quota tier comparisons, and MCP protocol handshakes.
func PatchParagravBranding(content string) (string, bool) {
	if strings.Contains(content, "__agParagravBrandPatch") &&
		strings.Contains(content, `antigravity-app`) &&
		strings.Contains(content, `Android.reloadApp`) &&
		!strings.Contains(content, "M144.248 149.062") &&
		!strings.Contains(content, "M175.277 181.636") &&
		!strings.Contains(content, "clip0_6153_71") &&
		strings.Contains(content, paragravLogoPath) &&
		strings.Count(content, `viewBox:"`+paragravLogoViewBox+`"`) >= 3 {
		fmt.Println("[web-patch] Paragrav UI branding pass already present in main.js")
		return content, false
	}

	modified := false

	// 1. Product short/long display name resolver (drives document.title, header, settings, onboarding, notifications).
	// Upstream web/main.js match anchor:
	pgeTarget := `function JXe(){return FXe().split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}`
	pgeRepl := `function JXe(){/*__agParagravBrandPatch*/var _p=FXe();if(/^antigravity(?:-app)?$/i.test(_p))return"Paragrav";if(/^antigravity-cli$/i.test(_p))return"Paragrav CLI";return _p.split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}`
	pgePrev := `function JXe(){/*__agParagravBrandPatch*/var _p=FXe();if(/^antigravity$/i.test(_p))return"Paragrav";if(/^antigravity-cli$/i.test(_p))return"Paragrav CLI";return _p.split("-").map(a=>a.toLowerCase()==="cli"?"CLI":a.charAt(0).toUpperCase()+a.slice(1)).join(" ")}`
	if strings.Contains(content, pgeTarget) {
		content = strings.Replace(content, pgeTarget, pgeRepl, 1)
		modified = true
	} else if strings.Contains(content, pgePrev) {
		content = strings.Replace(content, pgePrev, pgeRepl, 1)
		modified = true
	}

	// 1b. Route auth session-generation reloadWindow through native Android.reloadApp so
	// switching Google accounts never drops __APP_CONFIG__ or __AG_NATIVE_BRIDGE_TOKEN__.
	reloadTarget := `d?.reloadWindow??(()=>{typeof window!=="undefined"&&window.location.reload()})`
	reloadRepl := `d?.reloadWindow??(()=>{if(typeof window!=="undefined"){try{if(window.Android&&typeof window.Android.reloadApp==="function"&&window.__AG_NATIVE_BRIDGE_TOKEN__&&window.Android.reloadApp(window.__AG_NATIVE_BRIDGE_TOKEN__))return}catch{}window.location.reload()}})`
	if strings.Contains(content, reloadTarget) {
		content = strings.Replace(content, reloadTarget, reloadRepl, 1)
		modified = true
	}

	// 2. Targeted upstream web/main.js UI display literal match anchors -> Paragrav.
	// Deliberately leaves Antigravity Starter Quota, onAntigravityReady, MCP clientInfo (RUd),
	// antigravityActionRequired.mp3, and antigravityCascadeDone.mp3 untouched.
	uiLiteralPairs := [][2]string{
		{`KC("app.name","Antigravity")`, `KC("app.name","Paragrav")`},
		{`KC("app.description","Google Antigravity - Experience liftoff")`, `KC("app.description","Paragrav - Experience liftoff")`},
		{`productNameShort:b.product?.nameShort??"Antigravity"`, `productNameShort:b.product?.nameShort??"Paragrav"`},
		{`productName:b.product?.nameShort??"Antigravity"`, `productName:b.product?.nameShort??"Paragrav"`},
		{`b.startsWith("antigravity")?"Antigravity"`, `b.startsWith("antigravity")?"Paragrav"`},
		{`c=a==="agent"?c?"Jetski":"Antigravity"`, `c=a==="agent"?c?"Jetski":"Paragrav"`},
		{`I.appName="Antigravity"`, `I.appName="Paragrav"`},
		{`label:"Extension (Antigravity IDE)"`, `label:"Extension (Paragrav IDE)"`},
		{`"Browser tools are not available in the Antigravity Android desktop app."`, `"Browser tools are not available in the Paragrav Android desktop app."`},
		{`"Browser tools are disabled in the Antigravity Android desktop app."`, `"Browser tools are disabled in the Paragrav Android desktop app."`},
	}
	for _, pair := range uiLiteralPairs {
		if strings.Contains(content, pair[0]) {
			content = strings.ReplaceAll(content, pair[0], pair[1])
			modified = true
		}
	}

	// 3. Monochrome/theme-tinted AntigravityIcon (jz v2.42 / Gz v2.43) -> 3-facet Paragrav wing emblem.
	ayTarget := `var jz=({size:a,...b})=>H.createElement("svg",{viewBox:"0 0 180 180",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:a,height:a,...b},H.createElement("path",{d:"M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z",fill:"currentColor"}));`
	ayRepl := `var jz=({size:a,...b})=>H.createElement("svg",{viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:a,height:a,...b},H.createElement("path",{d:"` + paragravLogoPath + `",fill:"currentColor",fillOpacity:"0.42"}),H.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:"currentColor",fillOpacity:"0.46"}),H.createElement("path",{d:"` + paragravLogoBotPath + `",fill:"currentColor",fillOpacity:"0.88"}));`
	ayTargetV243 := `var Gz=({size:a,...b})=>I.createElement("svg",{viewBox:"0 0 180 180",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:a,height:a,...b},I.createElement("path",{d:"M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z",fill:"currentColor"}));`
	ayReplV243 := `var Gz=({size:a,...b})=>I.createElement("svg",{viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg",width:a,height:a,...b},I.createElement("path",{d:"` + paragravLogoPath + `",fill:"currentColor",fillOpacity:"0.42"}),I.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:"currentColor",fillOpacity:"0.46"}),I.createElement("path",{d:"` + paragravLogoBotPath + `",fill:"currentColor",fillOpacity:"0.88"}));`
	if strings.Contains(content, ayTarget) {
		content = strings.Replace(content, ayTarget, ayRepl, 1)
		modified = true
	} else if strings.Contains(content, ayTargetV243) {
		content = strings.Replace(content, ayTargetV243, ayReplV243, 1)
		modified = true
	}

	// 4. Onboarding/login intro mark (d9a v2.42 / T$a v2.43) -> 3-facet Paragrav wing emblem.
	b8aTarget := `var d9a=({className:a=""})=>H.createElement("svg",{viewBox:"14 15 178 178",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:a},H.createElement("path",{d:"M175.277 181.636C185.19 189.071 200.06 184.115 186.429 170.484C145.536 130.83 154.211 21.7824 103.404 21.7824C52.598 21.7824 61.2723 130.83 20.3794 170.484C5.50927 185.354 21.6186 189.071 31.532 181.636C69.9465 155.614 67.4682 109.764 103.404 109.764C139.341 109.764 136.862 155.614 175.277 181.636Z",fill:"currentColor"}));`
	b8aRepl := `var d9a=({className:a=""})=>H.createElement("svg",{viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:a},H.createElement("path",{d:"` + paragravLogoPath + `",fill:"currentColor",fillOpacity:"0.42"}),H.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:"currentColor",fillOpacity:"0.46"}),H.createElement("path",{d:"` + paragravLogoBotPath + `",fill:"currentColor",fillOpacity:"0.88"}));`
	b8aTargetV243 := `var T$a=({className:a=""})=>I.createElement("svg",{viewBox:"14 15 178 178",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:a},I.createElement("path",{d:"M175.277 181.636C185.19 189.071 200.06 184.115 186.429 170.484C145.536 130.83 154.211 21.7824 103.404 21.7824C52.598 21.7824 61.2723 130.83 20.3794 170.484C5.50927 185.354 21.6186 189.071 31.532 181.636C69.9465 155.614 67.4682 109.764 103.404 109.764C139.341 109.764 136.862 155.614 175.277 181.636Z",fill:"currentColor"}));`
	b8aReplV243 := `var T$a=({className:a=""})=>I.createElement("svg",{viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg",className:a},I.createElement("path",{d:"` + paragravLogoPath + `",fill:"currentColor",fillOpacity:"0.42"}),I.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:"currentColor",fillOpacity:"0.46"}),I.createElement("path",{d:"` + paragravLogoBotPath + `",fill:"currentColor",fillOpacity:"0.88"}));`
	if strings.Contains(content, b8aTarget) {
		content = strings.Replace(content, b8aTarget, b8aRepl, 1)
		modified = true
	} else if strings.Contains(content, b8aTargetV243) {
		content = strings.Replace(content, b8aTargetV243, b8aReplV243, 1)
		modified = true
	}

	// 5. Full-color header/navbar logo (X8a v2.42 / M$a v2.43) -> 3D-shaded metallic Paragrav wing emblem
	// (balanced neutral-metallic facet stops for crisp legibility on both light and dark bars).
	u8aPrefix := `var X8a=({className:a=""})=>{var b=iz();return H.createElement("div",{className:` + "`w-full h-full relative ${a}`" + `},H.createElement("svg",{width:"100%",height:"100%",viewBox:"0 0 96 96",fill:"none",xmlns:"http://www.w3.org/2000/svg"},H.createElement("g",{clipPath:` + "`url(#${b}clip0_6153_71)`" + `},`
	u8aSuffix := `H.createElement("clipPath",{id:` + "`${b}clip0_6153_71`" + `},H.createElement("rect",{width:"96",height:"96",fill:"white"})))))};`
	u8aPrefixV243 := `var M$a=({className:a=""})=>{var b=Fz();return I.createElement("div",{className:` + "`w-full h-full relative ${a}`" + `},I.createElement("svg",{width:"100%",height:"100%",viewBox:"0 0 96 96",fill:"none",xmlns:"http://www.w3.org/2000/svg"},I.createElement("g",{clipPath:` + "`url(#${b}clip0_6153_71)`" + `},`
	u8aSuffixV243 := `I.createElement("clipPath",{id:` + "`${b}clip0_6153_71`" + `},I.createElement("rect",{width:"96",height:"96",fill:"white"})))))};`
	if start := strings.Index(content, u8aPrefix); start != -1 {
		if relEnd := strings.Index(content[start:], u8aSuffix); relEnd > 0 && relEnd < 12000 {
			end := start + relEnd + len(u8aSuffix)
			u8aRepl := `var X8a=({className:a="",style:c})=>{var b=iz();return H.createElement("div",{className:` + "`${c?.width||c?.height?\"\":\"w-full h-full \"}relative ${a}`" + `,style:c},H.createElement("svg",{width:"100%",height:"100%",viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg"},H.createElement("defs",null,H.createElement("linearGradient",{id:` + "`${b}pg_grad_t`" + `,x1:"20%",y1:"0%",x2:"90%",y2:"60%"},H.createElement("stop",{offset:"0%",stopColor:"#D4D4D4"}),H.createElement("stop",{offset:"100%",stopColor:"#9E9E9E"})),H.createElement("linearGradient",{id:` + "`${b}pg_grad_m`" + `,x1:"0%",y1:"35%",x2:"100%",y2:"65%"},H.createElement("stop",{offset:"0%",stopColor:"#8C8C8C"}),H.createElement("stop",{offset:"100%",stopColor:"#646464"})),H.createElement("linearGradient",{id:` + "`${b}pg_grad_b`" + `,x1:"20%",y1:"50%",x2:"70%",y2:"100%"},H.createElement("stop",{offset:"0%",stopColor:"#4C4C4C"}),H.createElement("stop",{offset:"100%",stopColor:"#2B2B2B"}))),H.createElement("path",{d:"` + paragravLogoPath + `",fill:` + "`url(#${b}pg_grad_t)`" + `}),H.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:` + "`url(#${b}pg_grad_m)`" + `}),H.createElement("path",{d:"` + paragravLogoBotPath + `",fill:` + "`url(#${b}pg_grad_b)`" + `})))};`
			content = content[:start] + u8aRepl + content[end:]
			modified = true
		}
	} else if start := strings.Index(content, u8aPrefixV243); start != -1 {
		if relEnd := strings.Index(content[start:], u8aSuffixV243); relEnd > 0 && relEnd < 12000 {
			end := start + relEnd + len(u8aSuffixV243)
			u8aReplV243 := `var M$a=({className:a="",style:c})=>{var b=Fz();return I.createElement("div",{className:` + "`${c?.width||c?.height?\"\":\"w-full h-full \"}relative ${a}`" + `,style:c},I.createElement("svg",{width:"100%",height:"100%",viewBox:"` + paragravLogoViewBox + `",fill:"none",xmlns:"http://www.w3.org/2000/svg"},I.createElement("defs",null,I.createElement("linearGradient",{id:` + "`${b}pg_grad_t`" + `,x1:"20%",y1:"0%",x2:"90%",y2:"60%"},H.createElement("stop",{offset:"0%",stopColor:"#D4D4D4"}),I.createElement("stop",{offset:"100%",stopColor:"#9E9E9E"})),I.createElement("linearGradient",{id:` + "`${b}pg_grad_m`" + `,x1:"0%",y1:"35%",x2:"100%",y2:"65%"},H.createElement("stop",{offset:"0%",stopColor:"#8C8C8C"}),H.createElement("stop",{offset:"100%",stopColor:"#646464"})),I.createElement("linearGradient",{id:` + "`${b}pg_grad_b`" + `,x1:"20%",y1:"50%",x2:"70%",y2:"100%"},H.createElement("stop",{offset:"0%",stopColor:"#4C4C4C"}),H.createElement("stop",{offset:"100%",stopColor:"#2B2B2B"}))),I.createElement("path",{d:"` + paragravLogoPath + `",fill:` + "`url(#${b}pg_grad_t)`" + `}),I.createElement("path",{d:"` + paragravLogoMidBotPath + `",fill:` + "`url(#${b}pg_grad_m)`" + `}),I.createElement("path",{d:"` + paragravLogoBotPath + `",fill:` + "`url(#${b}pg_grad_b)`" + `})))};`
			u8aReplV243 = strings.ReplaceAll(u8aReplV243, "H.createElement", "I.createElement")
			content = content[:start] + u8aReplV243 + content[end:]
			modified = true
		}
	}

	// 6. Slightly upscale prominent Paragrav UI brand mark slots (~25-35% combined
	// visual boost with the tightened viewBox) while keeping compact inline/menu
	// marks (app-logo-menu-trigger size:22, suggested-action size:16) proportionate.
	logoSizePairs := [][2]string{
		// Onboarding intro hero mark (d9a/T$a): 48px (w-12 h-12) -> 64px (w-16 h-16)
		{
			`I.createElement("div",{ref:m,className:"w-12 h-12 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`,
			`I.createElement("div",{ref:m,className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`,
		},
		{
			`H.createElement("div",{ref:m,className:"w-12 h-12 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`,
			`H.createElement("div",{ref:m,className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`,
		},
		// Mobile titlebar navbar mark (X8a/M$a): 18px -> 24px
		{
			`I.createElement(M$a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"})`,
			`I.createElement(M$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`,
		},
		{
			`H.createElement(X8a,{className:"!h-[18px] !w-[18px] shrink-0 mx-2"})`,
			`H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`,
		},
		// Sidebar header logo (jz/Gz): 18px -> 20px
		{
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:18}):`,
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:20}):`,
		},
		{
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:18}):`,
			`"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`,
		},
		// Topbar app-icon new-conversation button (jz/Gz): 24px -> 26px
		{
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Gz,{size:24})`,
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},I.createElement(Gz,{size:26})`,
		},
		{
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:24})`,
			`"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:26})`,
		},
	}
	for _, pair := range logoSizePairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified && !strings.Contains(content, "__agParagravBrandPatch") {
		content = "/*__agParagravBrandPatch*/" + content
	}
	if modified {
		fmt.Println("[web-patch] Successfully applied Paragrav UI branding pass (__agParagravBrandPatch)")
	}
	return content, modified
}

// PatchDisableOpenInNewTab removes the "Open in New Tab" feature (conversation context
// menu item, windowNavigationFeature supportsNewBrowserTab flag, Shortcuts entry, and
// media context menu Open in New Tab item) that does not apply in the single-WebView
// Android app shell.
func PatchDisableOpenInNewTab(content string) (string, bool) {
	if strings.Contains(content, "__agDisableOpenInNewTabPatch") {
		fmt.Println("[web-patch] Disable Open in New Tab patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			`{runtimeGating:{host:[ej.Web]},feature:{supportsNewBrowserTab:!0,usesBrowserPopups:!0}}`,
			`{runtimeGating:{host:[ej.Web]},feature:{/*__agDisableOpenInNewTabPatch*/supportsNewBrowserTab:!1,usesBrowserPopups:!0}}`,
		},
		{
			`sa=m?{id:"open-in-new-tab",label:sa,icon:p3("open_in_new"),testId:"conversation-open-in-new-tab-menu-item",onClick:m}:void 0;`,
			`sa=void 0;`,
		},
		{
			`ua=m?{id:"open-in-new-tab",label:ua,icon:x3("open_in_new"),testId:"conversation-open-in-new-tab-menu-item",onClick:m}:void 0;`,
			`ua=void 0;`,
		},
		{
			`var GSc=[{id:"conversation.openInNewTab",category:"navigation",getLabel:()=>chrome.i18n.getMessage("2143449858711759930"),gesturesFor:a=>{var b=chrome.i18n.getMessage("5760421747961305219"),c=chrome.i18n.getMessage("6812041897650248190");return[[a?"\u2318":mk("ctrl"),b],[c]]}}]`,
			`var GSc=[]`,
		},
		{
			`var gyd=[{id:"conversation.openInNewTab",category:"navigation",getLabel:()=>chrome.i18n.getMessage("2143449858711759930"),gesturesFor:a=>{var b=chrome.i18n.getMessage("5760421747961305219"),c=chrome.i18n.getMessage("6812041897650248190");return[[a?"\u2318":"Ctrl",b],[c]]}}]`,
			`var gyd=[]`,
		},
		{
			`h=h.runtimeEnvironment?.host;var p=f&&h!==void 0&&fj(ej.Web,h)&&!gj(h),`,
			`h=h.runtimeEnvironment?.host;var p=!1,`,
		},
		{
			`function eAb({mediaType:a="image",src:b,originalFilePath:c,onOpenInTab:d,includeOpenInNewTab:f=!0,referrerPolicy:g}){var h=qk(),k=h.get("download")??rE,l=h.get("windowNavigationFeature"),m=l?.delegatesToHost?l.openExternalUrl:void 0;h=h.runtimeEnvironment?.host;var n=f&&h!==void 0&&fj(ej.Web,h)&&!gj(h),`,
			`function eAb({mediaType:a="image",src:b,originalFilePath:c,onOpenInTab:d,includeOpenInNewTab:f=!0,referrerPolicy:g}){var h=qk(),k=h.get("download")??rE,l=h.get("windowNavigationFeature"),m=l?.delegatesToHost?l.openExternalUrl:void 0;h=h.runtimeEnvironment?.host;var n=!1,`,
		},
	}

	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully disabled Open in New Tab (__agDisableOpenInNewTabPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Open in New Tab patterns did not match in main.js")
	}
	return content, modified
}

// PatchEmbeddedSettingsScreens promotes Catalogue (under Agent) and Remote (under System)
// into native Settings screens rendered inline via Q1 inside settings-main-scroller and
// mobile Settings drill-down (Dzd), instead of opening swipe-up/down modal sheets from
// Settings navigation. The Marketplace/Plugins Catalogue card keeps its modal behavior.
func PatchEmbeddedSettingsScreens(content string) (string, bool) {
	if strings.Contains(content, "__agEmbeddedSettingsScreensPatch") {
		fmt.Println("[web-patch] Embedded Settings screens patch already present in main.js")
		return content, false
	}

	modified := false
	pairs := [][2]string{
		{
			"{screen:\"Customizations\",section:\"agent\"},\n{screen:\"Environments\",section:\"system\"},{screen:\"Devices\",section:\"system\"},{screen:\"Credentials\",section:\"system\"}",
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Catalogue\",section:\"agent\"},\n{screen:\"Environments\",section:\"system\"},{screen:\"Devices\",section:\"system\"},{screen:\"Credentials\",section:\"system\"},{screen:\"Remote\",section:\"system\"}",
		},
		{
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Environments\",\nsection:\"system\"},{screen:\"Credentials\",section:\"system\"}",
			"{screen:\"Customizations\",section:\"agent\"},{screen:\"Catalogue\",section:\"agent\"},{screen:\"Environments\",\nsection:\"system\"},{screen:\"Credentials\",section:\"system\"},{screen:\"Remote\",section:\"system\"}",
		},
		{
			`case "Customizations":return"extension";case "Environments":case "Credentials":return"terminal";`,
			`case "Customizations":return"extension";case "Catalogue":return"apps";case "Environments":case "Credentials":return"terminal";case "Remote":return"computer";`,
		},
		{
			`Voice:["speech","audio"]};function K0c(a){`,
			`Voice:["speech","audio"],Catalogue:["catalogue","plugins","skills","mcp","extensions"],Remote:["remote","desktop","qr","pair","workspace","byok"]};function K0c(a){`,
		},
		{
			`Voice:["speech","audio"]};function eBd(a){`,
			`Voice:["speech","audio"],Catalogue:["catalogue","plugins","skills","mcp","extensions"],Remote:["remote","desktop","qr","pair","workspace","byok"]};function eBd(a){`,
		},
		{
			`case "Provide Feedback":return I.createElement(PNc,null);default:return null}}`,
			`case "Provide Feedback":return I.createElement(PNc,null);case "Catalogue":return I.createElement(_AgCatalogueSettingsScreen,{isActive:b});case "Remote":return I.createElement(_AgRemoteSettingsScreen,{isActive:b});default:return null}}` +
				`/*__agEmbeddedSettingsScreensPatch*/` +
				`function _AgCatalogueSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var c=window.__agCatalogue;if(c&&typeof c.mountEmbedded==="function"){var t=window.__agPendingCatalogueTab||"plugins";window.__agPendingCatalogueTab="";return c.mountEmbedded(r.current,{initialTab:t})}},[a]);return I.createElement(OW,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},I.createElement("div",{ref:r,"data-testid":"settings-catalogue-screen",className:"w-full min-w-0"}))}` +
				`function _AgRemoteSettingsScreen({isActive:a=!0}){var r=(0,I.useRef)(null);(0,I.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agRemoteDesktop;if(m&&typeof m.mountEmbedded==="function"){var o=window.__agPendingRemoteOpts||{};window.__agPendingRemoteOpts=null;return m.mountEmbedded(r.current,o)}},[a]);return I.createElement(OW,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},I.createElement("div",{ref:r,"data-testid":"settings-remote-screen",className:"w-full min-w-0"}))}`,
		},
		{
			`case "Provide Feedback":return H.createElement(Ktd,null);default:return null}}`,
			`case "Provide Feedback":return H.createElement(Ktd,null);case "Catalogue":return H.createElement(_AgCatalogueSettingsScreen,{isActive:b});case "Remote":return H.createElement(_AgRemoteSettingsScreen,{isActive:b});default:return null}}` +
				`/*__agEmbeddedSettingsScreensPatch*/` +
				`function _AgCatalogueSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var c=window.__agCatalogue;if(c&&typeof c.mountEmbedded==="function"){var t=window.__agPendingCatalogueTab||"plugins";window.__agPendingCatalogueTab="";return c.mountEmbedded(r.current,{initialTab:t})}},[a]);return H.createElement(Q1,{title:"Catalogue",description:"Install community plugins, agent skills, and MCP servers directly into ~/.gemini/config"},H.createElement("div",{ref:r,"data-testid":"settings-catalogue-screen",className:"w-full min-w-0"}))}` +
				`function _AgRemoteSettingsScreen({isActive:a=!0}){var r=(0,H.useRef)(null);(0,H.useEffect)(()=>{if(!a||!r.current)return;var m=window.__agRemoteDesktop;if(m&&typeof m.mountEmbedded==="function"){var o=window.__agPendingRemoteOpts||{};window.__agPendingRemoteOpts=null;return m.mountEmbedded(r.current,o)}},[a]);return H.createElement(Q1,{title:"Remote",description:"Switch between Android and Desktop workspaces or pair a Desktop PC."},H.createElement("div",{ref:r,"data-testid":"settings-remote-screen",className:"w-full min-w-0"}))}`,
		},
		{
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868"),`,
			`B=chrome.i18n.getMessage("3979450167371298764"),D=chrome.i18n.getMessage("8261739626463406868");(0,I.useEffect)(()=>{var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;C(_scr);r.replace([_scr]);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[C,r.replace]);var `,
		},
		{
			`z=chrome.i18n.getMessage("3979450167371298764"),B=chrome.i18n.getMessage("8261739626463406868");return H.createElement("div",{ref:q.setHost,`,
			`z=chrome.i18n.getMessage("3979450167371298764"),B=chrome.i18n.getMessage("8261739626463406868");(0,H.useEffect)(()=>{var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;A(_scr);q.replace([_scr]);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[A,q.replace]);return H.createElement("div",{ref:q.setHost,`,
		},
		{
			`function o1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c}=tW(),`,
			`function o1c({isOpen:a=!0,suppressInitialAnnouncement:b=!1}={}){var {redirectScreen:c,navigateToScreen:_agNavScreen}=tW(),`,
		},
		{
			`function ABd({isOpen:a=!0}={}){var {redirectScreen:b}=A1(),c=Fl(XD),`,
			`function ABd({isOpen:a=!0}={}){var {redirectScreen:b,navigateToScreen:_agNavScreen}=A1(),c=Fl(XD),`,
		},
		{
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);C=DM();`,
			`(0,I.useEffect)(()=>{S&&R.fireEvent("settings_page_viewed",{extra:{screen:H}})},[R,S,H]);var _agIsMob=DM();(0,I.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);C=_agIsMob;`,
		},
		{
			`var G=yC();(0,H.useEffect)(()=>{G.fireEvent("settings_page_viewed",{extra:{screen:A}})},[G,A]);return VL()?`,
			`var G=yC();(0,H.useEffect)(()=>{G.fireEvent("settings_page_viewed",{extra:{screen:A}})},[G,A]);var _agIsMob=VL();(0,H.useEffect)(()=>{if(_agIsMob)return;var _fn=(_scr,_opts)=>{if(_scr==="Catalogue"&&_opts&&_opts.tab){window.__agPendingCatalogueTab=String(_opts.tab);if(window.__agCatalogue&&typeof window.__agCatalogue.setEmbeddedTab==="function")window.__agCatalogue.setEmbeddedTab(String(_opts.tab))}if(_scr==="Remote"&&_opts)window.__agPendingRemoteOpts=_opts;_agNavScreen(_scr);return!0};window.__agSettingsNavigateScreen=_fn;return()=>{if(window.__agSettingsNavigateScreen===_fn)delete window.__agSettingsNavigateScreen}},[_agIsMob,_agNavScreen]);return _agIsMob?`,
		},
		{
			`d==="Running"&&I.createElement(URc,null),p&&H==="Credentials"&&I.createElement($Mc,null)),I.createElement(m1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
			`d==="Running"&&I.createElement(URc,null),p&&H==="Credentials"&&I.createElement($Mc,null),d==="Catalogue"&&I.createElement(_AgCatalogueSettingsScreen,{isActive:a&&d==="Catalogue"}),d==="Remote"&&I.createElement(_AgRemoteSettingsScreen,{isActive:a&&d==="Remote"})),I.createElement(m1c,{shownScreen:H,screenStatus:n,isOpen:a}),`,
		},
		{
			`c==="Running"&&H.createElement(txd,null),n&&A==="Credentials"&&H.createElement(Wsd,null)),H.createElement(zBd,{shownScreen:A,screenStatus:m,isOpen:a}))`,
			`c==="Running"&&H.createElement(txd,null),n&&A==="Credentials"&&H.createElement(Wsd,null),c==="Catalogue"&&H.createElement(_AgCatalogueSettingsScreen,{isActive:a&&c==="Catalogue"}),c==="Remote"&&H.createElement(_AgRemoteSettingsScreen,{isActive:a&&c==="Remote"})),H.createElement(zBd,{shownScreen:A,screenStatus:m,isOpen:a}))`,
		},
	}

	for _, pair := range pairs {
		if strings.Contains(content, pair[0]) {
			content = strings.Replace(content, pair[0], pair[1], 1)
			modified = true
		}
	}

	if modified {
		fmt.Println("[web-patch] Successfully embedded Catalogue & Remote Settings screens (__agEmbeddedSettingsScreensPatch)")
	} else {
		fmt.Fprintln(os.Stderr, "[web-patch] WARNING: Embedded Settings screen patterns did not match in main.js")
	}
	return content, modified
}

// VerifyPatchedContent executes all post-patch assertions and regression guards
// (exact 1:1 parity with web/patch_main.py verify_patched_content), returning
// the list of failed check names (empty slice means every check passed).
func VerifyPatchedContent(content string) []string {
	mpsAnchor, _ := mobileProjectSettingsSwitchAnchor(content)
	checks := []struct {
		name string
		ok   bool
	}{
		// Appearance
		{"appearance:desktop_mode", strings.Contains(content, "Desktop Mode") && strings.Contains(content, "ag_desktop_mode")},
		{"appearance:desktop_mode_token", strings.Contains(content, "window.Android.setDesktopMode(window.__AG_NATIVE_BRIDGE_TOKEN__||'',v)")},
		{"appearance:no_legacy_ai_models", !strings.Contains(content, "AI Models & API Keys")},
		{"appearance:no_legacy_catalogue", !strings.Contains(content, "Skills & Plugins Catalogue")},
		// Voice input
		{"voice_input:exp_flags", strings.Contains(content, `==="enable-audio-transcription"||`) && strings.Contains(content, "this.experimentEnabledProviders.set(")},
		{"voice_input:has_microphone", strings.Contains(content, "window.__agVoiceBridge?.hasMicrophone?.()")},
		{"voice_input:rpc_bridge", strings.Contains(content, "window.__agVoiceBridge.streamAudioTranscription(")},
		{"voice_input:native_mic_bypass", strings.Contains(content, "window.__agVoiceBridge?.shouldUseNativeMic?.()")},
		// Onboarding layout & mobile non-sandboxed terminal defaults
		{"onboarding:card_1", strings.Contains(content, `className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-center gap-4 mb-4"`)},
		{"onboarding:card_1_stretch", strings.Contains(content, `className:"relative border border-border bg-card rounded-2xl shadow-sm !bg-card/90 w-full max-w-[440px] box-border max-h-[440px] overflow-y-auto [scrollbar-gutter:stable_both-edges] p-6 flex flex-col items-stretch gap-4 mb-4"`)},
		{"onboarding:no_fixed_480px_cards", !strings.Contains(content, "w-[480px] max-w-full")},
		{"onboarding:card_2", strings.Contains(content, `className:"w-full max-w-[440px] box-border min-h-0 max-h-full flex flex-col overflow-hidden p-6"`)},
		{"onboarding:card_3", strings.Contains(content, `className:"w-full max-w-[440px] box-border p-6"`)},
		{"onboarding:no_enableTerminalSandbox_true", !strings.Contains(content, "enableTerminalSandbox:!0") && !strings.Contains(content, "ENABLE_TERMINAL_SANDBOX]:!0")},
		{"onboarding:no_sandboxMode_true", !strings.Contains(content, "sandboxMode:!0")},
		{"onboarding:enableTerminalSandbox_false", reVerifyTermSandboxFalse.MatchString(content)},
		{"onboarding:default_sandboxMode_false", reVerifyDefaultSandboxFalse.MatchString(content)},
		// MCP & Plugins fallback
		{"mcp_plugins_fallback", strings.Contains(content, "__agMcpPluginsFallback")},
		// Voice mode AudioWorklet & mic fallback
		{"voice_mode_worklet", strings.Contains(content, "__agVoiceMicWorkletPatch")},
		{"voice_mode_worklet:gum_fallback", strings.Contains(content, "window.Android?.cancelVoiceRecognition?.")},
		// Remote projects startup
		{"remote_startup:ui_flag", strings.Contains(content, "__agRemoteStartupPatch")},
		{"remote_startup:all_flags", strings.Contains(content, `for(var _f of["enable-audio-transcription","enable-remote-ai","enable-github-decorator","enable-voice-relay","enable-i18n"])`)},
		{"remote_startup:mendel_retry", strings.Contains(content, "__agMendelRetried")},
		{"remote_startup:cloud_stream_poll", strings.Contains(content, "listProjects({backend:2},{signal:")},
		{"remote_startup:gh_repo_retry", strings.Contains(content, "}).catch(()=>\n{t.current=!1;") || strings.Contains(content, "}).catch(()=>{t.current=!1;")},
		// Agent state stream resync & older-messages resume resilience
		{"agent_stream_resync", strings.Contains(content, "__agStreamResyncPatch") && strings.Contains(content, "(_isLoc()?12E4:2E4)")},
		{"agent_stream_resync:page_update_resilience", strings.Contains(content, "__agPageUpdateResiliencePatch") && strings.Contains(content, "_agCtl:_ctl")},
		{"older_messages_resume", strings.Contains(content, "__agOlderMessagesResumePatch") && strings.Contains(content, `document.visibilityState==="hidden"?void 0:{phase:"error"}`)},
		// Composer '+' button IME conflict fix
		{"composer_plus:marker", strings.Contains(content, "__agComposerPlusPatch")},
		{
			"composer_plus:button_type",
			strings.Contains(content, `type:"button","aria-label":"Add context"`) ||
				strings.Contains(content, `"type":"button","aria-label":"Add context"`) ||
				(strings.Contains(content, `type:"button","aria-label":`) && strings.Contains(content, `"chat-composer-attach"`)),
		},
		// Default project directory
		{"default_project_dir:open", strings.Contains(content, "__agDefaultProjectDirPatch")},
		{"default_project_dir:picker_guard", strings.Contains(content, "var _agInit=")},
		// Mobile Project Settings
		{"mobile_project_settings:tec", strings.Contains(content, "__agMobileProjectSettingsPatch")},
		{"mobile_project_settings:switch", mpsAnchor != -1},
		{"mobile_project_settings:switch_single", strings.Count(content, MobileProjectSettingsCases) == 1},
		{"mobile_project_settings:xec", strings.Contains(content, "_agPid=")},
		// Remote avatar spacer & Remote Control boot/hydration guard
		{"remote_avatar_spacer", strings.Contains(content, "__agRemoteAvatarSpacerPatch")},
		{"remote_control_boot:onboarding_disabled", strings.Contains(content, "__agRemoteControlBootPatch") && strings.Contains(content, `/*__agRemoteControlBootPatch*/onboarding:{feature:{enabled:!1,screens:[]}},machineSwitcher:`)},
		{"remote_control_boot:xef_empty_snapshot_init", strings.Contains(content, `(b||!this.initialized)&&(this.rootProvider.setState(d),this.initialized=!0,`)},
		{"remote_control_boot:xef_error_init", strings.Contains(content, `onError:_agErr=>{if(!this.initialized&&(Xj()||_agErr?.code===12||_agErr?.code===5)){this.initialized=!0;`)},
		// Google accounts quota hooks
		{"google_accounts_hooks", strings.Contains(content, "__agGoogleAccountsPatch")},
		{"google_accounts_hooks:quota_fetcher", strings.Contains(content, "window.__agGoogleAccounts?.setQuotaFetcher?.")},
		{"google_accounts_hooks:quota_summary", strings.Contains(content, "window.__agGoogleAccounts?.onQuotaSummary?.")},
		{"google_accounts_hooks:user_status_refresh", strings.Contains(content, "window.__agUserStatusRefresh=")},
		{"google_accounts_hooks:force_refresh", strings.Contains(content, "forceRefresh:!0")},
		// Desktop portrait UX (all 9 v2.42.0 sub-patches)
		{"desktop_portrait:sb", strings.Contains(content, "__agDesktopPortraitPatch")},
		{"desktop_portrait:aux", strings.Contains(content, `{runtimeGating:{host:[ej.Web.Desktop]},feature:{location:"responsive",closeSidePanelPopoverOnNavigation:!0}}`)},
		{"desktop_portrait:touch", strings.Contains(content, `{runtimeGating:{host:[ej.Web.Desktop]},feature:{enabled:typeof window!=="undefined"&&(!!window.Android||navigator.maxTouchPoints>0)}}`)},
		{"desktop_portrait:modal_fullscreen", strings.Contains(content, `_agNarrow=Kfc()<1,y=h.get("settingsNavigation")?.modalFullScreen===!0||_agNarrow,`) || strings.Contains(content, "_agNarrow=typeof window!==\"undefined\"&&window.innerWidth<640,F=k.get(\"settingsNavigation\")?.modalFullScreen===\n!0||_agNarrow,")},
		{"desktop_portrait:hM", strings.Contains(content, `function hM({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var _agNarrowMenu=Kfc()<2,m=VL()||(_agNarrowMenu&&UL()),`) || strings.Contains(content, `function QM({children:a,open:b,onOpenChange:c,onOpenChangeComplete:d,handle:f,ownsHighlight:g=!1,onHighlightExit:h,searchQuery:k,onSearchQueryChange:l}){var _agNarrowMenu=typeof window!=="undefined"&&window.innerWidth<640,m=DM()||_agNarrowMenu,`)},
		{"desktop_portrait:iM", strings.Contains(content, `function iM({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=H.useContext(fM),_agNarrowMenu=Kfc()<2,k=VL()||(_agNarrowMenu&&UL());`) || strings.Contains(content, `function RM({asChild:a,children:b,openOnHover:c,delay:d,closeDelay:f,handle:g}){var h=I.useContext(OM),_agNarrowMenu=typeof window!=="undefined"&&window.innerWidth<640,k=DM()||_agNarrowMenu;`)},
		{"desktop_portrait:bce", strings.Contains(content, `var ace=["impression"],bce=({modelListFootnote:a,footerExtra:b})=>{var _agNarrowMenu=Kfc()<2,c=VL()||(_agNarrowMenu&&UL()),`) || strings.Contains(content, `var $Bd=["impression"],aCd=({modelListFootnote:a,footerExtra:b})=>{var _agNarrowMenu=typeof window!=="undefined"&&window.innerWidth<640,c=DM()||_agNarrowMenu,`)},
		{"desktop_portrait:ece", strings.Contains(content, "__agComposerMenusPatch")},
		{"desktop_portrait:permissions_menu", strings.Contains(content, `H.createElement(jM,{side:b,align:"end",offset:6,finalFocus:!1,className:"max-w-[calc(100vw-16px)]","data-testid":"permissions-menu",`) || strings.Contains(content, `I.createElement(SM,{side:b,align:"end",offset:6,finalFocus:!1,className:"max-w-[calc(100vw-16px)]","data-testid":"permissions-menu",`)},
		// Customizations store bridge
		{"customizations_store_bridge", strings.Contains(content, "__agCustomizationsStorePatch")},
		// External & large file open
		{"external_file_open:UXd", strings.Contains(content, "__agOpenExternalFilePatch")},
		{"external_file_open:UXd_reveal", strings.Contains(content, "`${g}-reveal`},d.label")},
		{"external_file_open:wve_sig", strings.Contains(content, "__agOpenLargeFilePatch")},
		{"external_file_open:wve_body", strings.Contains(content, `_canOpen&&H.createElement("button",{type:"button",className:"mt-4 px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer"`) || strings.Contains(content, `_canOpen&&I.createElement("button",{type:"button",className:"mt-4 px-3.5 py-1.5 rounded-md bg-primary text-primary-foreground text-sm font-medium cursor-pointer"`)},
		{"external_file_open:wve_c1", strings.Contains(content, "H.createElement(wve,{fileContents:t,fileUri:a,\ncustomNotFoundView:f,") || strings.Contains(content, `I.createElement(wLd,{fileContents:t,fileUri:a,customNotFoundView:f,`)},
		{"external_file_open:wve_c2", strings.Contains(content, `H.createElement(wve,{fileContents:{type:"error",error:m,vmNotRunning:n==="VmNotRunning"},fileUri:a,`) || strings.Contains(content, "I.createElement(wLd,{fileContents:{type:\"error\",\nerror:m,vmNotRunning:n===\"VmNotRunning\"},fileUri:a,")},
		// Overview panel built-in Browser launcher
		{"overview_browser_launcher", strings.Contains(content, "__agOverviewBrowserPatch") && strings.Contains(content, `window.Android.openAgentBrowser(window.__AG_NATIVE_BRIDGE_TOKEN__||"")`)},
		// i18n catalog path normalization
		{"i18n_catalog_path", strings.Contains(content, "__agI18nCatalogPathPatch") && strings.Contains(content, `q.endsWith("/generated")`)},
		// Terminal NOT_FOUND guard
		{"terminal_not_found", strings.Contains(content, "__agTerminalNotFoundPatch")},
		// Hybrid models
		{"hybrid_models:Xbe", strings.Contains(content, "__agHybridModelsPatch") && strings.Contains(content, `"local-hf-section-header"`) && strings.Contains(content, `group:{groupName:"Local",options:_localHfOpts}`) && !strings.Contains(content, `"Local HF"`)},
		{"hybrid_models:header_refresh_Obe", strings.Contains(content, `t&&H.createElement(Obe,{deferMenuFocus:!0})`) || strings.Contains(content, `t&&I.createElement(JBd,{deferMenuFocus:!0})`)},
		{"hybrid_models:remote_desktop_byok", !strings.Contains(content, `"byok-remote-enable-row"`) && !strings.Contains(content, "openByokSettings") && !strings.Contains(content, "+ Use Android API Keys on Desktop...") && !strings.Contains(content, "or share Android API keys")},
		{"hybrid_models:remote_desktop_byok_modal", strings.Contains(content, `"byok-remote-configure-row"`) && strings.Contains(content, "+ Configure Desktop API Keys...") && strings.Contains(content, `"byok-remote-manage-btn"`)},
		{"hybrid_models:cloud_remote_filter", strings.Contains(content, "__agCloudRemoteByokFilterPatch") && (strings.Contains(content, "_agPms=Md()?.core.projectManagementService,") || strings.Contains(content, "_agPms=Od()?.core.projectManagementService,")) && strings.Contains(content, `fa.modelId==="gemini-pro-orchestrator-hybrid"))||fa.tagTitle==="Hybrid"`)},
		{"hybrid_models:cloud_remote_badge", strings.Contains(content, `"Local / Desktop only"`)},
		{"hybrid_models:cloud_remote_prop", strings.Contains(content, "isCloudRemote:_agIsCloudRemote,")},
		{"hybrid_models:row_label_wrap", strings.Contains(content, `className:"min-w-0 flex-1 text-sm text-left",title:ba,style:{display:"block",whiteSpace:"normal",overflow:"visible",overflowWrap:"anywhere",wordBreak:"break-word"}`)},
		{"hybrid_models:row_label_prof_strip", strings.Contains(content, `.replace(/^prof_[A-Za-z0-9_-]+::/,"")`)},
		{"byok_model_label_fmt", strings.Contains(content, "_agFmtModel=") && (strings.Contains(content, "_agFmtModel(E.label,E)") || strings.Contains(content, "_agFmtModel(M.label,M)"))},
		{"hybrid_models:locked_Ube", strings.Contains(content, `function Ube(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||n_(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)`) || strings.Contains(content, `function QBd(a){var b=[];return{available:a.map(c=>({...c,options:c.options.filter(d=>d.disabled!==!0||!d.tagTitle?.trim()||d.isCustom||uX(d)||(typeof d.modelId==="string"&&d.modelId.indexOf("agy-byok::")===0)`)},
		// Hybrid orchestrator
		{"hybrid_orchestrator:rb", strings.Contains(content, `var _eo=["none","minimal","low","medium","high","xhigh","max"],`)},
		{"hybrid_orchestrator:sb", strings.Contains(content, `a.some(o=>o?.modelId?.includes("::effort=")))&&(b=sYc(a,b||{}))`) || strings.Contains(content, `a.some(o=>o?.modelId?.includes("::effort=")))&&(b=tOc(a,b||{}))`)},
		{"hybrid_orchestrator:isVisible", strings.Contains(content, `isVisible(a){if(a==="orchestratorModel"||a==="orchestratorExecutorModel")return!0;`)},
		{"hybrid_orchestrator:o_", strings.Contains(content, `var _go=a.filter(g=>g&&g.modelId&&g.modelId.indexOf("agy-byok::")!==0);return _go.length>0?_pb(_go):(a.length>0?_pb(a):void 0)}`)},
		{"hybrid_orchestrator:t_", strings.Contains(content, "__agHybridOrchestratorPatch")},
		{"hybrid_orchestrator:Avd", strings.Contains(content, `var Avd=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>`) || strings.Contains(content, `var SPc=({rows:a,index:b,selected:c,defaultModelOption:d,onPick:f,defaultOption:g,submenuCollisionBoundary:h,hideThinkingEffort:k=!1,veKey:l,hybridMeta:_hm})=>`)},
		{"hybrid_orchestrator:zvd", strings.Contains(content, "window.__agOrchestratorBridge=_br;") && strings.Contains(content, "hideHeaderRefresh:g,")},
		{"hybrid_orchestrator:tbe_ctx", strings.Contains(content, "orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:t,contextWindow:u,hidePlanAndUsage:v,showModelQuota:x,isModePresetsActive:y}=p2()") || strings.Contains(content, "orchestratorExecutorOpt:_agExecOpt,hybridOrchEnabled:_agHybOn,orchestratorPick:y,contextWindow:A,hidePlanAndUsage:C,showModelQuota:z,")},
		{"hybrid_orchestrator:tbe_memo", strings.Contains(content, `xa=_agHybOn?"Hybrid":"Orchestrator",`) || strings.Contains(content, `ra=_agHybOn?"Hybrid":"Orchestrator",`)},
		{"hybrid_orchestrator:tbe_hybrid_quota", strings.Contains(content, `_agQS=P;if(_agHybOn&&G){`) || strings.Contains(content, `_agQS=S;if(_agHybOn&&L){`)},
		{"hybrid_orchestrator:pWd_hybrid_send_guard", strings.Contains(content, `Ecb=(0,H.useMemo)(()=>{if(q&&(dg||r))return!0;try{var _hc=null;`) || strings.Contains(content, `bf=(0,I.useMemo)(()=>{if(q&&(Ih||r))return!0;try{var _hc=null;`)},
		{"hybrid_orchestrator:Sbe_ctx", strings.Contains(content, "orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q}=p2()") || strings.Contains(content, "orchestratorExecutorValue:_agExecVal,orchestratorExecutorOpt:_agDefExecOpt,hybridOrchEnabled:_agHybOn,isCloudRemote:_agIsCloud,orchestratorPick:n,hasModelIcons:p,contextWindow:q,")},
		{"hybrid_orchestrator:Sbe_row", strings.Contains(content, "hybridMeta:_agHybMeta,")},
		{"hybrid_orchestrator:hybrid_off_row", strings.Contains(content, `className:"flex-1 min-w-0 text-sm text-left"},"Hybrid Orchestrator"),H.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-60 text-xs"`) || strings.Contains(content, `className:"flex-1 min-w-0 text-sm text-left"},"Hybrid Orchestrator"),I.createElement("span",{className:"shrink-0 whitespace-nowrap opacity-60 text-xs"`)},
		{"hybrid_orchestrator:Avd_label_clamp", strings.Contains(content, "_agDl=o=>") && strings.Contains(content, "style:_agCl,title:x")},
		// Side Question insert
		{"side_question_insert", strings.Contains(content, "__agSideQuestionInsertPatch")},
		// Desktop swipe
		{"desktop_swipe:RBe", strings.Contains(content, "__agDesktopSwipePatch")},
		{"desktop_swipe:Jb", strings.Contains(content, "Jb=RBe({left:!y||E||(ka||Ja&&aa)&&!k?void 0:{isOpen:k,setOpen:Pb},right:!(y&&ia&&Wa)||W&&k?void 0:{isOpen:aa,setOpen:Bb}})") || strings.Contains(content, "Cb=MIe({left:!x||D||(fa||kb&&aa)&&!h?void 0:{isOpen:h,setOpen:xb},right:!(x&&ca&&Ka)||Y&&h?void 0:{isOpen:aa,setOpen:Jb}})")},
		{"desktop_swipe:kd", strings.Contains(content, `"data-testid":"side-panel-popover-backdrop"`)},
		// Settings menu swipe
		{"settings_menu_swipe:marker", strings.Contains(content, "__agSettingsMenuSwipePatch")},
		{"settings_menu_swipe:backdrop", strings.Contains(content, `"data-testid":"settings-menu-backdrop"`)},
		{"settings_menu_swipe:drawer", strings.Contains(content, `"data-testid":"settings-menu-drawer"`)},
		// Terminal mobile resize guard & hooks
		{"terminal_mobile:useAutoResize", strings.Contains(content, "__agTerminalMobilePatch")},
		{"terminal_mobile:pty_resize_guard", strings.Contains(content, "async resize(a,b){var c=e,d=e;try{if(!this.isDisposed&&a>=10&&b>=2&&(this.pendingResize={cols:a,rows:b},!this.resizeInFlight)){")},
		{"terminal_mobile:copy_hook", strings.Contains(content, `window.__agTerminalMobile&&typeof window.__agTerminalMobile.copyText==="function"`)},
		// Context & quota indicator
		{"context_indicator:K8d", strings.Contains(content, "__agContextIndicatorPatch")},
		{"context_indicator:ehd", strings.Contains(content, "contextUsageIndicator:xcb?H.createElement(P8d,{conversationId:d,currentModelConfig:Ba,quotaScope:Da}):void 0,") || strings.Contains(content, "contextUsageIndicator:seb?I.createElement(Z8d,{conversationId:d,currentModelConfig:")},
		{"context_indicator:P8d", strings.Contains(content, `"data-testid":"context-usage-byok-note"`) && strings.Contains(content, "agy-ctx-popover") && strings.Contains(content, `_isLocalHf?"Local":"Custom API Key"`) && strings.Contains(content, `"data-testid":"context-usage-popover"`) && (strings.Contains(content, `function S8d({quotaScope:a,isMobSheet:_ms}){return N8d(a)?null:`) || strings.Contains(content, `function b9d({quotaScope:a,isMobSheet:_ms}){return WBd(a)?null:`))},
		{"context_indicator:DQ", strings.Contains(content, "_agNarrowPop=Kfc()<2,t=(VL()||(_agNarrowPop&&UL()))&&!m,") || strings.Contains(content, `_agNarrowPop=typeof window!=="undefined"&&window.innerWidth<640,t=(DM()||_agNarrowPop)&&!m,`)},
		{"context_indicator:H9", strings.Contains(content, `b?.store("contextUsageIndicatorEnabled",String(c));try{f(await d(H9(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}`) || strings.Contains(content, "b?.store(\"contextUsageIndicatorEnabled\",\nString(c));try{f(await d(W7(a,{contextUsageIndicatorEnabled:c})))}catch(_){f()}")},
		// Agent notifications
		{"agent_notifications:uae_send", strings.Contains(content, "__agAgentNotificationsPatch") && strings.Contains(content, "shouldShowNotification(a)") && strings.Contains(content, "shouldAllowForegroundNotification") && strings.Contains(content, "tag:a.id,data:a.payload")},
		{"agent_notifications:dnb_agent_finished", strings.Contains(content, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`) || strings.Contains(content, `if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,go(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`)},
		{"agent_notifications:uae_clear", strings.Contains(content, "window.__agAgentNotifications?.clearForConversation?.(a)")},
		{"agent_notifications:dgb_inview", strings.Contains(content, "window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():")},
		{"agent_notifications:router_nav", strings.Contains(content, "window.__agAgentNotifications?.registerNavigator?.(WEe)") || strings.Contains(content, "window.__agAgentNotifications?.registerNavigator?.(QLe)")},
		{"agent_notifications:settings_screen", strings.Contains(content, `notificationsSettings:{feature:!0,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`)},
		{"agent_notifications:eae_sound", strings.Contains(content, `window.__agAgentNotifications?.hasNativeBridge?.()||Qj(Pj(),"enable-notifications-settings")`) || strings.Contains(content, `window.__agAgentNotifications?.hasNativeBridge?.()||Lj().getExperimentEnabled("enable-notifications-settings")`)},
		// Negative / regression guards
		{"guard:no_drag_folders", !strings.Contains(content, "__agDragFoldersPatch")},
		{"guard:move_conversation_disabled", strings.Contains(content, "moveConversationToProject:{feature:{enabled:!1}")},
		// Default preferences (System theme + 12px font size)
		{"default_prefs:marker", strings.Contains(content, "__agDefaultPrefsPatch")},
		{"default_prefs:theme_system", strings.Contains(content, `userSettings?.themeMode;return a!=null&&a!==0?a:3}`)},
		{"default_prefs:font_size_12", (strings.Contains(content, `sad=1,E$c=12;`) && strings.Contains(content, `h=Ul(ij.FONT_SIZE)??12,`) && strings.Contains(content, `q=Ul(ij.FONT_SIZE)??12,`)) || (strings.Contains(content, `g1c=1,s0c=12;`) && strings.Contains(content, `h=Nl(mj.FONT_SIZE)??12,`) && strings.Contains(content, `q=Nl(mj.FONT_SIZE)??12,`))},
		// Touch Vibration & Keep Screen On native General settings toggles (unified Vyd)
		{"general:touch_haptics_setting", strings.Contains(content, "__agTouchHapticsSettingPatch") && strings.Contains(content, `"Touch & Haptics"`) && strings.Contains(content, `"Touch Vibration"`) && strings.Count(content, `,_agHapticsSection,`) == 1},
		{"general:keep_screen_on_setting", strings.Contains(content, "__agKeepScreenOnSettingPatch") && strings.Contains(content, `"Screen"`) && strings.Contains(content, `"Keep Screen On"`) && strings.Count(content, `,_agScreenSection,`) == 1},
		// Paragrav UI branding & wing-emblem SVG logo guards
		{"paragrav_branding", strings.Contains(content, "__agParagravBrandPatch")},
		{"paragrav_branding:jz_logo", !strings.Contains(content, "M144.248 149.062") && strings.Contains(content, paragravLogoPath)},
		{"paragrav_branding:d9a_logo", !strings.Contains(content, "M175.277 181.636")},
		{"paragrav_branding:X8a_logo", !strings.Contains(content, "clip0_6153_71") && strings.Contains(content, "pg_grad_t") && strings.Contains(content, paragravLogoBotPath)},
		{"paragrav_branding:tight_viewbox", strings.Count(content, `viewBox:"`+paragravLogoViewBox+`"`) == 3},
		{"paragrav_branding:logo_sizes", (strings.Contains(content, `className:"w-16 h-16 text-foreground"},H.createElement("div",{"data-testid":"onboarding-logo",`) &&
			strings.Contains(content, `H.createElement(X8a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
			strings.Contains(content, `"data-testid":"sidebar-header-logo"},a==="antigravity"?H.createElement(jz,{size:20}):`) &&
			strings.Contains(content, `"data-testid":"app-icon-new-conversation-button",className:"shrink-0 pl-2 pr-1.5 mr-1 flex items-center text-secondary-foreground hover:text-foreground focus-visible:text-foreground transition-colors cursor-pointer"},H.createElement(jz,{size:26})`)) ||
			(strings.Contains(content, `className:"w-16 h-16 text-foreground"},I.createElement("div",{"data-testid":"onboarding-logo",`) &&
				strings.Contains(content, `I.createElement(M$a,{className:"shrink-0 mx-2",style:{width:"24px",height:"24px"}})`) &&
				strings.Contains(content, `"data-testid":"sidebar-header-logo"},a==="antigravity"?I.createElement(Gz,{size:20}):`))},
		// Disable Open in New Tab
		{"disable_open_in_new_tab:window_nav", strings.Contains(content, "__agDisableOpenInNewTabPatch") && !strings.Contains(content, "supportsNewBrowserTab:!0")},
		{"disable_open_in_new_tab:conversation_menu", !strings.Contains(content, `"conversation-open-in-new-tab-menu-item"`)},
		{"disable_open_in_new_tab:shortcuts", (strings.Contains(content, `var GSc=[]`) || strings.Contains(content, `var gyd=[]`)) && !strings.Contains(content, `"conversation.openInNewTab"`)},
		{"disable_open_in_new_tab:media_menu", strings.Contains(content, `h=h.runtimeEnvironment?.host;var n=!1,`) || strings.Contains(content, `h=h.runtimeEnvironment?.host;var p=!1,`)},
		// Embedded Settings screens for Catalogue & Remote
		{"embedded_settings:marker", strings.Contains(content, "__agEmbeddedSettingsScreensPatch")},
		{"embedded_settings:registry", strings.Contains(content, `{screen:"Catalogue",section:"agent"}`) && strings.Contains(content, `{screen:"Remote",section:"system"}`)},
		{"embedded_settings:icons", strings.Contains(content, `case "Catalogue":return"apps";`) && strings.Contains(content, `case "Remote":return"computer";`)},
		{"embedded_settings:screens", strings.Contains(content, `function _AgCatalogueSettingsScreen(`) && strings.Contains(content, `function _AgRemoteSettingsScreen(`) && strings.Contains(content, `"settings-catalogue-screen"`) && strings.Contains(content, `"settings-remote-screen"`)},
		{"embedded_settings:desktop_and_mobile", (strings.Contains(content, `c==="Catalogue"&&H.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `c==="Remote"&&H.createElement(_AgRemoteSettingsScreen,`) && strings.Contains(content, `case "Catalogue":return H.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `case "Remote":return H.createElement(_AgRemoteSettingsScreen,`)) || (strings.Contains(content, `d==="Catalogue"&&I.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `d==="Remote"&&I.createElement(_AgRemoteSettingsScreen,`) && strings.Contains(content, `case "Catalogue":return I.createElement(_AgCatalogueSettingsScreen,`) && strings.Contains(content, `case "Remote":return I.createElement(_AgRemoteSettingsScreen,`))},
		{"embedded_settings:nav_bridge", strings.Count(content, `window.__agSettingsNavigateScreen=_fn;`) == 2},
		{"embedded_settings:hook_safe", (strings.Contains(content, `var _agIsMob=VL();(0,H.useEffect)(()=>{if(_agIsMob)return;`) && !strings.Contains(content, `if(VL())return;`)) || (strings.Contains(content, `var _agIsMob=DM();(0,I.useEffect)(()=>{if(_agIsMob)return;`) && !strings.Contains(content, `if(DM())return;`))},
	}

	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	failed = append(failed, VerifyGroupByPersistence(content)...)
	failed = append(failed, VerifyAmbientGlassTheme(content)...)
	failed = append(failed, VerifyOverlayScrollbarClipping(content)...)
	failed = append(failed, VerifyTokenRateIndicator(content)...)
	return failed
}

// PatchMainContent applies all canonical main.js patches in order and verifies
// every required assertion fail-closed.
func PatchMainContent(content string) (string, bool, error) {
	anyMod := false
	if strings.Contains(content, "\r\n") {
		content = strings.ReplaceAll(content, "\r\n", "\n")
		anyMod = true
	}

	for _, p := range CanonicalMainPatches() {
		var mod bool
		content, mod = p.Apply(content)
		if mod {
			anyMod = true
		}
	}

	if failed := VerifyPatchedContent(content); len(failed) > 0 {
		return content, anyMod, fmt.Errorf(
			"[web-patch] FATAL: verification failed for %d check(s): %s",
			len(failed), strings.Join(failed, ", "),
		)
	}
	return content, anyMod, nil
}

// PatchMainFile reads filePath, applies all 26 patches, verifies fail-closed,
// and writes the modified content back to filePath if any patch modified it.
func PatchMainFile(filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return fmt.Errorf("[web-patch] file not found: %s", filePath)
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("[web-patch] read %s: %w", filePath, err)
	}
	patched, modified, err := PatchMainContent(string(raw))
	if err != nil {
		return err
	}
	if modified {
		tmpF, err := os.CreateTemp(filepath.Dir(filePath), ".main_patch_*")
		if err != nil {
			return fmt.Errorf("[web-patch] create temp %s: %w", filePath, err)
		}
		tmpPath := tmpF.Name()
		if _, err := tmpF.WriteString(patched); err != nil {
			_ = tmpF.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] write temp %s: %w", tmpPath, err)
		}
		if err := tmpF.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] close temp %s: %w", tmpPath, err)
		}
		_ = os.Chmod(tmpPath, 0o644)
		if err := os.Rename(tmpPath, filePath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("[web-patch] rename %s: %w", filePath, err)
		}
	}
	return nil
}
