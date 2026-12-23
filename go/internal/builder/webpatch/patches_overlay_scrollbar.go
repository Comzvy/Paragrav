package webpatch

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	reOverlaySV = MustCompileBackref(
		`function\s+([A-Za-z0-9_$]+)\(([A-Za-z0-9_$]+)\)\{if\(!\2\.isConnected\)return!0;if\(([A-Za-z0-9_$]+)\.size===0\)return!1;`,
		false,
	)
	reOverlayVFloat = MustCompileBackref(
		`var\s+([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.current;if\(([A-Za-z0-9_$]+)&&\1\)\{var\s+([A-Za-z0-9_$]+)=([A-Za-z0-9_$]+)\.getBoundingClientRect\(\);`+
			`if\(([A-Za-z0-9_$]+)\)\{var\s+([A-Za-z0-9_$]+)=\4\.top\+\5\.clientTop\+\(\5\.clientHeight\|\|\4\.height\)-2-12;\5=\4\.left\+\5\.clientLeft\+2\}`+
			`else\{var\s+([A-Za-z0-9_$]+)=\5\.clientWidth\|\|\4\.width;\7=\4\.top\+\5\.clientTop\+2;\5=\4\.left\+\5\.clientLeft\+\8-2-12\}`+
			`\4=Math\.max\(0,([A-Za-z0-9_$]+)-\s*4\);\8=([A-Za-z0-9_$]+)\.current;`+
			`\8&&\8\.top===\7&&\8\.left===\5&&\8\.length===\4\|\|\(\10\.current=\{top:\7,left:\5,length:\4\},\1\.style\.top=\x60\$\{\7\}px\x60,\1\.style\.left=\x60\$\{\5\}px\x60,\6\?\1\.style\.width=\x60\$\{\4\}px\x60:\1\.style\.height=\x60\$\{\4\}px\x60\)\}`,
		true,
	)
	reOverlayAddListeners = MustCompileBackref(
		`([A-Za-z0-9_$]+)&&\(document\.addEventListener\("scroll",([A-Za-z0-9_$]+),\{capture:!0,passive:!0\}\),window\.addEventListener\("resize",([A-Za-z0-9_$]+),\{passive:!0\}\)\);`,
		false,
	)
	reOverlayRmListeners = MustCompileBackref(
		`([A-Za-z0-9_$]+)&&\(document\.removeEventListener\("scroll",([A-Za-z0-9_$]+),\{capture:!0\}\),window\.removeEventListener\("resize",([A-Za-z0-9_$]+)\)\);`,
		false,
	)
	reOverlayObsTarget = regexp.MustCompile(`(?:resize|scroll).*?,\s*([A-Za-z0-9_$]+)\.addEventListener\("scroll"`)
	reOverlayObsCurr   = MustCompileBackref(`var\s+([A-Za-z0-9_$]+)=[A-Za-z0-9_$]+\.current;if\(\1\)\{`, false)

	reVerifyOverlaySV      = regexp.MustCompile(`function\s+[A-Za-z0-9_$]+\([A-Za-z0-9_$]+\)\{if\(![A-Za-z0-9_$]+\.isConnected\|\|_agIsDrawerDragActive\(\)\)return!0;`)
	reVerifyOverlayClip    = regexp.MustCompile(`var _agC=_agApplyOverlayTrackClip\(_agEl,[A-Za-z0-9_$]+,[A-Za-z0-9_$]+,[A-Za-z0-9_$]+,[A-Za-z0-9_$]+,[A-Za-z0-9_$]+\);`)
	reVerifyOverlayStyles  = regexp.MustCompile(`[A-Za-z0-9_$]+\.style\.clipPath=_agC\.clipPath,[A-Za-z0-9_$]+\.style\.webkitClipPath=_agC\.clipPath,[A-Za-z0-9_$]+\.style\.visibility=_agC\.hidden\?"hidden":""`)
	reVerifyOverlayObserve = regexp.MustCompile(`var _agObsClip=[A-Za-z0-9_$]+\?_agObserveFloatingClip\([A-Za-z0-9_$]+,[A-Za-z0-9_$]+\):null;`)
)

// OverlayScrollbarClipMarker uniquely identifies the floating overlay scrollbar
// ancestor-clipping and active-drag suppression patch in main.js.
const OverlayScrollbarClipMarker = "__agOverlayScrollbarClipPatch"

const overlayScrollbarHelpersJS = `/*` + OverlayScrollbarClipMarker + `*/` +
	`function _agIsDrawerDragActive(){` +
	`var d=typeof document!=="undefined"?document:null;` +
	`if(!d)return!1;` +
	`var b=d.body&&d.body.classList;` +
	`if(b&&(b.contains("agy-gem-drawer-pushing")||b.contains("agy-gem-right-pushing")||b.contains("agy-gem-settings-drawer-pushing")))return!0;` +
	`var r=d.documentElement&&d.documentElement.classList;` +
	`return!!(r&&(r.contains("agy-drawer-dragging")||r.contains("agy-sheet-dragging")||r.contains("agy-swipe-active")))` +
	`}` +
	`function _agClipRectForElement(el){` +
	`if(!el||!el.isConnected)return null;` +
	`var w=typeof window!=="undefined"?window:null;` +
	`if(!w||typeof w.getComputedStyle!=="function")return null;` +
	`var elCs=w.getComputedStyle(el);` +
	`if(!elCs||elCs.display==="none"||elCs.visibility==="hidden"||elCs.visibility==="collapse")return null;` +
	`var elOp=parseFloat(elCs.opacity);` +
	`if(isFinite(elOp)&&elOp<=.001)return null;` +
	`var docEl=typeof document!=="undefined"?document.documentElement:null,body=typeof document!=="undefined"?document.body:null;` +
	`var vw=w.innerWidth||(docEl?docEl.clientWidth:0)||0,vh=w.innerHeight||(docEl?docEl.clientHeight:0)||0;` +
	`var cL=0,cT=0,cR=vw,cB=vh,vv=w.visualViewport;` +
	`if(vv&&vv.width>0&&vv.height>0){var vL=vv.offsetLeft||0,vT=vv.offsetTop||0;cL=Math.max(cL,vL);cT=Math.max(cT,vT);cR=Math.min(cR,vL+vv.width);cB=Math.min(cB,vT+vv.height)}` +
	`var elR=el.getBoundingClientRect();` +
	`cL=Math.max(cL,elR.left+(parseFloat(elCs.borderLeftWidth)||0));` +
	`cT=Math.max(cT,elR.top+(parseFloat(elCs.borderTopWidth)||0));` +
	`cR=Math.min(cR,elR.right-(parseFloat(elCs.borderRightWidth)||0));` +
	`cB=Math.min(cB,elR.bottom-(parseFloat(elCs.borderBottomWidth)||0));` +
	`if(cR<=cL||cB<=cT)return null;` +
	`var isOv=v=>v==="hidden"||v==="clip"||v==="auto"||v==="scroll"||v==="overlay";` +
	`var isFixCB=cs=>{if(!cs)return!1;if(cs.transform&&cs.transform!=="none"||cs.perspective&&cs.perspective!=="none"||cs.filter&&cs.filter!=="none"||cs.backdropFilter&&cs.backdropFilter!=="none"||cs.webkitBackdropFilter&&cs.webkitBackdropFilter!=="none")return!0;var ct=cs.contain||"";if(ct.indexOf("paint")!==-1||ct.indexOf("layout")!==-1||ct==="strict"||ct==="content")return!0;var wc=cs.willChange||"";return wc.indexOf("transform")!==-1||wc.indexOf("filter")!==-1||wc.indexOf("perspective")!==-1};` +
	`var curPos=elCs.position||"static";` +
	`for(var anc=el.parentElement;anc&&anc!==body&&anc!==docEl;anc=anc.parentElement){` +
	`var cs=w.getComputedStyle(anc);if(!cs)continue;` +
	`var op=parseFloat(cs.opacity);if(cs.display==="none"||isFinite(op)&&op<=.001)return null;` +
	`if(cs.display==="contents")continue;` +
	`var apply=!1;` +
	`if(curPos==="fixed"){if(isFixCB(cs))apply=!0,curPos=cs.position||"static"}` +
	`else if(curPos==="absolute"){if(cs.position&&cs.position!=="static"||isFixCB(cs))apply=!0,curPos=cs.position||"static"}` +
	`else apply=!0,curPos=cs.position||"static";` +
	`if(apply){var ct=cs.contain||"",pC=ct.indexOf("paint")!==-1||ct==="strict"||ct==="content",cX=pC||isOv(cs.overflowX)||isOv(cs.overflow),cY=pC||isOv(cs.overflowY)||isOv(cs.overflow);` +
	`if(cX||cY){var r=anc.getBoundingClientRect();cX&&(cL=Math.max(cL,r.left+(parseFloat(cs.borderLeftWidth)||0)),cR=Math.min(cR,r.right-(parseFloat(cs.borderRightWidth)||0)));cY&&(cT=Math.max(cT,r.top+(parseFloat(cs.borderTopWidth)||0)),cB=Math.min(cB,r.bottom-(parseFloat(cs.borderBottomWidth)||0)));if(cR<=cL||cB<=cT)return null}}}` +
	`return cR<=cL||cB<=cT?null:{left:cL,top:cT,right:cR,bottom:cB}` +
	`}` +
	`function _agApplyOverlayTrackClip(el,tr,l,t,len,h){` +
	`var tW=h?len:tr.offsetWidth||12,tH=h?tr.offsetHeight||12:len,c=_agClipRectForElement(el);` +
	`if(!c||tW<=0||tH<=0)return{hidden:!0,clipPath:"inset(100%)"};` +
	`var iT=Math.max(0,c.top-t),iR=Math.max(0,l+tW-c.right),iB=Math.max(0,t+tH-c.bottom),iL=Math.max(0,c.left-l);` +
	`if(tW-iL-iR<=.5||tH-iT-iB<=.5)return{hidden:!0,clipPath:"inset(100%)"};` +
	`if(iT>.5||iR>.5||iB>.5||iL>.5){var rnd=n=>Math.round(n*100)/100;return{hidden:!1,clipPath:` + "`inset(${rnd(iT)}px ${rnd(iR)}px ${rnd(iB)}px ${rnd(iL)}px)`" + `}}` +
	`return{hidden:!1,clipPath:""}` +
	`}` +
	`function _agObserveFloatingClip(el,cb){` +
	`var cs=[],w=typeof window!=="undefined"?window:null;` +
	`if(w&&w.visualViewport){var vv=w.visualViewport;vv.addEventListener("resize",cb,{passive:!0});vv.addEventListener("scroll",cb,{passive:!0});cs.push(()=>{vv.removeEventListener("resize",cb);vv.removeEventListener("scroll",cb)})}` +
	`if(typeof ResizeObserver==="function"&&el&&el.parentElement){var ro=new ResizeObserver(cb),body=typeof document!=="undefined"?document.body:null,docEl=typeof document!=="undefined"?document.documentElement:null,n=0;` +
	`for(var anc=el.parentElement;anc&&anc!==body&&anc!==docEl&&n<12;anc=anc.parentElement){var st=w&&typeof w.getComputedStyle==="function"?w.getComputedStyle(anc):null,oX=st?st.overflowX:"",oY=st?st.overflowY:"",ct=st?st.contain||"":"";if(oX==="hidden"||oX==="clip"||oX==="auto"||oX==="scroll"||oX==="overlay"||oY==="hidden"||oY==="clip"||oY==="auto"||oY==="scroll"||oY==="overlay"||ct.indexOf("paint")!==-1||ct==="strict"||ct==="content")ro.observe(anc),n++}` +
	`cs.push(()=>{ro.disconnect()})}` +
	`return()=>{for(var i=0;i<cs.length;i++)try{cs[i]()}catch{}}` +
	`}`

// PatchOverlayScrollbarClipping fixes upstream floating overlay scrollbars
// (DEc -> CEc -> WV / vEc) portaled directly onto document.body with
// position:fixed so they are strictly clipped to the intersection of all
// ancestor overflow/paint-containment bounds and the visual viewport, and
// suppressed during active 1:1 drawer/sheet finger drags.
//
// Root cause fixed:
// Inner scrollable elements (such as terminal command output <pre class="max-h-[300px] overflow-auto">
// inside system-message-row qY maxHeight:200 / W3 maxHeight:300, or code blocks /
// cards partially scrolled behind conversation headers or composers) had their
// floating [data-overlay-scrollbar-track] positioned solely from unclipped
// target.getBoundingClientRect(), causing the vertical/horizontal thumb pill to
// protrude outside its clipped container over unrelated conversation text.
func PatchOverlayScrollbarClipping(content string) (string, bool) {
	if strings.Contains(content, OverlayScrollbarClipMarker) {
		fmt.Println("[web-patch] Overlay scrollbar clipping patch already present in main.js")
		return content, false
	}

	svIdx := reOverlaySV.FindStringSubmatchIndex(content)
	vFloatIdx := reOverlayVFloat.FindStringSubmatchIndex(content)
	addIdx := reOverlayAddListeners.FindStringSubmatchIndex(content)
	rmIdx := reOverlayRmListeners.FindStringSubmatchIndex(content)

	if svIdx == nil || vFloatIdx == nil || addIdx == nil || rmIdx == nil {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: overlay scrollbar clipping patterns did not match (SV=%v, vFloat=%v, add=%v, rm=%v)\n",
			svIdx != nil,
			vFloatIdx != nil,
			addIdx != nil,
			rmIdx != nil,
		)
		return content, false
	}

	svFn := submatchGroup(content, svIdx, 1)
	svArg := submatchGroup(content, svIdx, 2)
	svSet := submatchGroup(content, svIdx, 3)
	svRepl := overlayScrollbarHelpersJS + fmt.Sprintf(
		`function %s(%s){if(!%s.isConnected||_agIsDrawerDragActive())return!0;if(%s.size===0)return!1;`,
		svFn, svArg, svArg, svSet,
	)

	trEl := submatchGroup(content, vFloatIdx, 1)
	trRef := submatchGroup(content, vFloatIdx, 2)
	visFlag := submatchGroup(content, vFloatIdx, 3)
	rectVar := submatchGroup(content, vFloatIdx, 4)
	tgtEl := submatchGroup(content, vFloatIdx, 5)
	isHoriz := submatchGroup(content, vFloatIdx, 6)
	topVar := submatchGroup(content, vFloatIdx, 7)
	tmpVar := submatchGroup(content, vFloatIdx, 8)
	lenVar := submatchGroup(content, vFloatIdx, 9)
	cacheRef := submatchGroup(content, vFloatIdx, 10)
	vFloatRepl := fmt.Sprintf(
		`var %s=%s.current;if(%s&&%s){var _agEl=%s,%s=%s.getBoundingClientRect();if(%s){var %s=%s.top+%s.clientTop+(%s.clientHeight||%s.height)-2-12;%s=%s.left+%s.clientLeft+2}else{var %s=%s.clientWidth||%s.width;%s=%s.top+%s.clientTop+2;%s=%s.left+%s.clientLeft+%s-2-12}%s=Math.max(0,%s-4);var _agC=_agApplyOverlayTrackClip(_agEl,%s,%s,%s,%s,%s);%s=%s.current;%s&&%s.top===%s&&%s.left===%s&&%s.length===%s&&%s.clip===_agC.clipPath&&%s.hid===_agC.hidden||(%s.current={top:%s,left:%s,length:%s,clip:_agC.clipPath,hid:_agC.hidden},%s.style.top=`+"`${%s}px`"+`,%s.style.left=`+"`${%s}px`"+`,%s?%s.style.width=`+"`${%s}px`"+`:%s.style.height=`+"`${%s}px`"+`,%s.style.clipPath=_agC.clipPath,%s.style.webkitClipPath=_agC.clipPath,%s.style.visibility=_agC.hidden?"hidden":"")}`,
		trEl, trRef, visFlag, trEl, tgtEl, rectVar, tgtEl,
		isHoriz, topVar, rectVar, tgtEl, tgtEl, rectVar, tgtEl, rectVar, tgtEl,
		tmpVar, tgtEl, rectVar, topVar, rectVar, tgtEl, tgtEl, rectVar, tgtEl, tmpVar,
		rectVar, lenVar,
		trEl, tgtEl, topVar, rectVar, isHoriz,
		tmpVar, cacheRef,
		tmpVar, tmpVar, topVar, tmpVar, tgtEl, tmpVar, rectVar, tmpVar, tmpVar,
		cacheRef, topVar, tgtEl, rectVar,
		trEl, topVar, trEl, tgtEl, isHoriz, trEl, rectVar, trEl, rectVar,
		trEl, trEl, trEl,
	)
	// Argument order fix: _agApplyOverlayTrackClip(el, tr, l, t, len, h) -> (tgtEl, trEl, tgtEl, topVar, rectVar, isHoriz)
	_ = reOverlayObsTarget

	addVis := submatchGroup(content, addIdx, 1)
	addResizeCb := submatchGroup(content, addIdx, 3)
	// Resolve scroll target element variable declared right before the listener block.
	obsTarget := tgtEl
	obsWinStart := maxInt(0, addIdx[0]-260)
	if m := reOverlayObsCurr.FindStringSubmatch(content[obsWinStart:addIdx[0]]); m != nil {
		obsTarget = m[1]
	} else if m := regexp.MustCompile(`([A-Za-z0-9_$]+)\.addEventListener\("scroll"`).FindStringSubmatch(content[obsWinStart:addIdx[0]]); m != nil {
		obsTarget = m[1]
	}
	addListenersRepl := fmt.Sprintf(`var _agObsClip=%s?_agObserveFloatingClip(%s,%s):null;`, addVis, obsTarget, addResizeCb) + content[addIdx[0]:addIdx[1]]
	rmListenersRepl := `_agObsClip&&_agObsClip();` + content[rmIdx[0]:rmIdx[1]]

	// Apply replacements from highest offset to lowest so earlier indices stay valid.
	type spanRepl struct {
		start, end int
		repl       string
	}
	spans := []spanRepl{
		{svIdx[0], svIdx[1], svRepl},
		{vFloatIdx[0], vFloatIdx[1], vFloatRepl},
		{addIdx[0], addIdx[1], addListenersRepl},
		{rmIdx[0], rmIdx[1], rmListenersRepl},
	}
	// Simple insertion sort descending by start offset.
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && spans[j].start > spans[j-1].start; j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	for _, sp := range spans {
		content = content[:sp.start] + sp.repl + content[sp.end:]
	}

	fmt.Println("[web-patch] Successfully patched floating overlay scrollbar ancestor clipping (" + OverlayScrollbarClipMarker + ")")
	return content, true
}

// VerifyOverlayScrollbarClipping returns any failed verification checks for
// PatchOverlayScrollbarClipping.
func VerifyOverlayScrollbarClipping(content string) []string {
	checks := []struct {
		name string
		ok   bool
	}{
		{"overlay_scrollbar_clip:marker", strings.Contains(content, OverlayScrollbarClipMarker)},
		{"overlay_scrollbar_clip:sv_drag_guard", reVerifyOverlaySV.MatchString(content)},
		{"overlay_scrollbar_clip:clip_apply", reVerifyOverlayClip.MatchString(content)},
		{"overlay_scrollbar_clip:clip_styles", reVerifyOverlayStyles.MatchString(content)},
		{"overlay_scrollbar_clip:observe_add", reVerifyOverlayObserve.MatchString(content)},
		{"overlay_scrollbar_clip:observe_cleanup", strings.Contains(content, `_agObsClip&&_agObsClip();`)},
	}
	var failed []string
	for _, c := range checks {
		if !c.ok {
			failed = append(failed, c.name)
		}
	}
	return failed
}
