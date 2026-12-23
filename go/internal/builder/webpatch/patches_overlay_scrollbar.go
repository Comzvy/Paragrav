package webpatch

import (
	"fmt"
	"os"
	"strings"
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

	svTarget := `function SV(a){if(!a.isConnected)return!0;if(QV.size===0)return!1;`
	svRepl := overlayScrollbarHelpersJS + `function SV(a){if(!a.isConnected||_agIsDrawerDragActive())return!0;if(QV.size===0)return!1;`
	svTargetV243 := `function DY(a){if(!a.isConnected)return!0;if(CY.size===0)return!1;`
	svReplV243 := overlayScrollbarHelpersJS + `function DY(a){if(!a.isConnected||_agIsDrawerDragActive())return!0;if(CY.size===0)return!1;`
	if !strings.Contains(content, svTarget) && strings.Contains(content, svTargetV243) {
		svTarget, svRepl = svTargetV243, svReplV243
	}

	vFloatTarget := "var ra=q.current;if(l&&ra){var na=sa.getBoundingClientRect();if(k){var ea=na.top+sa.clientTop+(sa.clientHeight||na.height)-2-12;sa=na.left+sa.clientLeft+2}else{var pa=sa.clientWidth||na.width;ea=na.top+sa.clientTop+2;sa=na.left+sa.clientLeft+pa-2-12}na=Math.max(0,oa-\n4);pa=M.current;pa&&pa.top===ea&&pa.left===sa&&pa.length===na||(M.current={top:ea,left:sa,length:na},ra.style.top=`${ea}px`,ra.style.left=`${sa}px`,k?ra.style.width=`${na}px`:ra.style.height=`${na}px`)}"
	vFloatRepl := "var ra=q.current;if(l&&ra){var _agEl=sa,na=sa.getBoundingClientRect();if(k){var ea=na.top+sa.clientTop+(sa.clientHeight||na.height)-2-12;sa=na.left+sa.clientLeft+2}else{var pa=sa.clientWidth||na.width;ea=na.top+sa.clientTop+2;sa=na.left+sa.clientLeft+pa-2-12}na=Math.max(0,oa-\n4);var _agC=_agApplyOverlayTrackClip(_agEl,ra,sa,ea,na,k);pa=M.current;pa&&pa.top===ea&&pa.left===sa&&pa.length===na&&pa.clip===_agC.clipPath&&pa.hid===_agC.hidden||(M.current={top:ea,left:sa,length:na,clip:_agC.clipPath,hid:_agC.hidden},ra.style.top=`${ea}px`,ra.style.left=`${sa}px`,k?ra.style.width=`${na}px`:ra.style.height=`${na}px`,ra.style.clipPath=_agC.clipPath,ra.style.webkitClipPath=_agC.clipPath,ra.style.visibility=_agC.hidden?\"hidden\":\"\")}"
	vFloatTargetV243 := "var ia=q.current;if(l&&ia){var pa=oa.getBoundingClientRect();if(k){var la=pa.top+oa.clientTop+(oa.clientHeight||pa.height)-2-12;oa=pa.left+oa.clientLeft+2}else{var na=oa.clientWidth||pa.width;la=pa.top+oa.clientTop+2;oa=pa.left+oa.clientLeft+na-2-12}pa=Math.max(0,da-\n4);na=M.current;na&&na.top===la&&na.left===oa&&na.length===pa||(M.current={top:la,left:oa,length:pa},ia.style.top=`${la}px`,ia.style.left=`${oa}px`,k?ia.style.width=`${pa}px`:ia.style.height=`${pa}px`)}"
	vFloatReplV243 := "var ia=q.current;if(l&&ia){var _agEl=oa,pa=oa.getBoundingClientRect();if(k){var la=pa.top+oa.clientTop+(oa.clientHeight||pa.height)-2-12;oa=pa.left+oa.clientLeft+2}else{var na=oa.clientWidth||pa.width;la=pa.top+oa.clientTop+2;oa=pa.left+oa.clientLeft+na-2-12}pa=Math.max(0,da-\n4);var _agC=_agApplyOverlayTrackClip(_agEl,ia,oa,la,pa,k);na=M.current;na&&na.top===la&&na.left===oa&&na.length===pa&&na.clip===_agC.clipPath&&na.hid===_agC.hidden||(M.current={top:la,left:oa,length:pa,clip:_agC.clipPath,hid:_agC.hidden},ia.style.top=`${la}px`,ia.style.left=`${oa}px`,k?ia.style.width=`${pa}px`:ia.style.height=`${pa}px`,ia.style.clipPath=_agC.clipPath,ia.style.webkitClipPath=_agC.clipPath,ia.style.visibility=_agC.hidden?\"hidden\":\"\")}"
	if !strings.Contains(content, vFloatTarget) && strings.Contains(content, vFloatTargetV243) {
		vFloatTarget, vFloatRepl = vFloatTargetV243, vFloatReplV243
	}

	addListenersTarget := `l&&(document.addEventListener("scroll",Ha,{capture:!0,passive:!0}),window.addEventListener("resize",Ka,{passive:!0}));`
	addListenersRepl := `var _agObsClip=l?_agObserveFloatingClip(ia,Ka):null;l&&(document.addEventListener("scroll",Ha,{capture:!0,passive:!0}),window.addEventListener("resize",Ka,{passive:!0}));`
	addListenersTargetV243 := `l&&(document.addEventListener("scroll",Ia,{capture:!0,passive:!0}),window.addEventListener("resize",Ra,{passive:!0}));`
	addListenersReplV243 := `var _agObsClip=l?_agObserveFloatingClip(ca,Ra):null;l&&(document.addEventListener("scroll",Ia,{capture:!0,passive:!0}),window.addEventListener("resize",Ra,{passive:!0}));`
	if !strings.Contains(content, addListenersTarget) && strings.Contains(content, addListenersTargetV243) {
		addListenersTarget, addListenersRepl = addListenersTargetV243, addListenersReplV243
	}

	rmListenersTarget := `l&&(document.removeEventListener("scroll",Ha,{capture:!0}),window.removeEventListener("resize",Ka));`
	rmListenersRepl := `_agObsClip&&_agObsClip();l&&(document.removeEventListener("scroll",Ha,{capture:!0}),window.removeEventListener("resize",Ka));`
	rmListenersTargetV243 := `l&&(document.removeEventListener("scroll",Ia,{capture:!0}),window.removeEventListener("resize",Ra));`
	rmListenersReplV243 := `_agObsClip&&_agObsClip();l&&(document.removeEventListener("scroll",Ia,{capture:!0}),window.removeEventListener("resize",Ra));`
	if !strings.Contains(content, rmListenersTarget) && strings.Contains(content, rmListenersTargetV243) {
		rmListenersTarget, rmListenersRepl = rmListenersTargetV243, rmListenersReplV243
	}

	if !strings.Contains(content, svTarget) ||
		!strings.Contains(content, vFloatTarget) ||
		!strings.Contains(content, addListenersTarget) ||
		!strings.Contains(content, rmListenersTarget) {
		fmt.Fprintf(os.Stderr,
			"[web-patch] WARNING: overlay scrollbar clipping patterns did not match (SV=%v, vFloat=%v, add=%v, rm=%v)\n",
			strings.Contains(content, svTarget),
			strings.Contains(content, vFloatTarget),
			strings.Contains(content, addListenersTarget),
			strings.Contains(content, rmListenersTarget),
		)
		return content, false
	}

	content = strings.Replace(content, svTarget, svRepl, 1)
	content = strings.Replace(content, vFloatTarget, vFloatRepl, 1)
	content = strings.Replace(content, addListenersTarget, addListenersRepl, 1)
	content = strings.Replace(content, rmListenersTarget, rmListenersRepl, 1)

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
		{"overlay_scrollbar_clip:sv_drag_guard", strings.Contains(content, `function SV(a){if(!a.isConnected||_agIsDrawerDragActive())return!0;`) || strings.Contains(content, `function DY(a){if(!a.isConnected||_agIsDrawerDragActive())return!0;`)},
		{"overlay_scrollbar_clip:clip_apply", strings.Contains(content, `var _agC=_agApplyOverlayTrackClip(_agEl,ra,sa,ea,na,k);`) || strings.Contains(content, `var _agC=_agApplyOverlayTrackClip(_agEl,ia,oa,la,pa,k);`)},
		{"overlay_scrollbar_clip:clip_styles", strings.Contains(content, `ra.style.clipPath=_agC.clipPath,ra.style.webkitClipPath=_agC.clipPath,ra.style.visibility=_agC.hidden?"hidden":""`) || strings.Contains(content, `ia.style.clipPath=_agC.clipPath,ia.style.webkitClipPath=_agC.clipPath,ia.style.visibility=_agC.hidden?"hidden":""`)},
		{"overlay_scrollbar_clip:observe_add", strings.Contains(content, `var _agObsClip=l?_agObserveFloatingClip(ia,Ka):null;`) || strings.Contains(content, `var _agObsClip=l?_agObserveFloatingClip(ca,Ra):null;`)},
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
