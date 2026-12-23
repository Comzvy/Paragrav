package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestOverlayScrollbarUpstreamDOMContracts(t *testing.T) {
	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	content := string(raw)

	anchors := []struct {
		name   string
		re     string
	}{
		{"sv_transition_guard", `function [A-Za-z0-9_$]+\(a\)\{if\(!a\.isConnected\)return!0;if\([A-Za-z0-9_$]+\.size===0\)return!1;`},
		{"vec_floating_position", `var [A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.current;if\([A-Za-z0-9_$]+&&[A-Za-z0-9_$]+\)\{var [A-Za-z0-9_$]+=[A-Za-z0-9_$]+\.getBoundingClientRect\(\);`},
		{"vec_floating_listeners_add", `[A-Za-z0-9_$]+&&\(document\.addEventListener\("scroll",[A-Za-z0-9_$]+,\{capture:!0,passive:!0\}\),window\.addEventListener\("resize",[A-Za-z0-9_$]+,\{passive:!0\}\)\);`},
		{"vec_floating_listeners_rm", `[A-Za-z0-9_$]+&&\(document\.removeEventListener\("scroll",[A-Za-z0-9_$]+,\{capture:!0\}\),window\.removeEventListener\("resize",[A-Za-z0-9_$]+\)\);`},
		{"wv_track_attr", `"data-overlay-scrollbar-track":""`},
		{"dec_body_portal", `createPortal\)\([A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+\.Fragment,null,[A-Za-z0-9_$]+\.map\(`},
		{"gke_terminal_pre", `className:"max-h-\[300px\] overflow-auto whitespace-pre-wrap break-words px-3 py-2 font-mono text-sm"`},
		{"system_msg_qy_200", `[A-Za-z0-9_$]+\.createElement\([A-Za-z0-9_$]+,\{trigger:[A-Za-z0-9_$]+,maxHeight:200,defaultExpanded:[A-Za-z0-9_$]+\}`},
	}

	for _, a := range anchors {
		if !regexp.MustCompile(a.re).MatchString(content) {
			t.Errorf("upstream DOM/code contract %s changed in web/main.js (no match for %q)", a.name, a.re)
		}
	}
}

func TestPatchOverlayScrollbarClippingRealMainJS(t *testing.T) {
	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	orig := string(raw)

	patched, modified := PatchOverlayScrollbarClipping(orig)
	if !modified {
		t.Fatalf("expected PatchOverlayScrollbarClipping to patch real web/main.js")
	}
	if failed := VerifyOverlayScrollbarClipping(patched); len(failed) > 0 {
		t.Fatalf("VerifyOverlayScrollbarClipping failed on real web/main.js: %v", failed)
	}

	// Verify idempotency.
	patched2, modified2 := PatchOverlayScrollbarClipping(patched)
	if modified2 {
		t.Fatalf("PatchOverlayScrollbarClipping must be idempotent")
	}
	if patched2 != patched {
		t.Fatalf("second PatchOverlayScrollbarClipping invocation mutated output")
	}

	// Verify syntax of the full patched main.js using node --check when available.
	if nodeBin, err := exec.LookPath("node"); err == nil {
		tmp := filepath.Join(t.TempDir(), "patched_main.js")
		if err := os.WriteFile(tmp, []byte(patched), 0o600); err != nil {
			t.Fatalf("write temp patched main.js: %v", err)
		}
		cmd := exec.Command(nodeBin, "--check", tmp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("node --check failed on patched main.js: %v\n%s", err, string(out))
		}
	}
}

func TestOverlayScrollbarTapsCssInvariants(t *testing.T) {
	tapsPath := filepath.Join("..", "..", "..", "..", "web", "src", "patches", "web_optimizations", "taps.js")
	raw, err := os.ReadFile(tapsPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", tapsPath, err)
	}
	src := string(raw)

	if strings.Contains(src, ":has(") {
		t.Fatalf("forbidden :has( selector found in %s", tapsPath)
	}

	required := []string{
		`body.agy-gem-drawer-pushing > [data-overlay-scrollbar-track]`,
		`body.agy-gem-right-pushing > [data-overlay-scrollbar-track]`,
		`body.agy-gem-settings-drawer-pushing > [data-overlay-scrollbar-track]`,
		`html.agy-drawer-dragging > body > [data-overlay-scrollbar-track]`,
		`html.agy-sheet-dragging > body > [data-overlay-scrollbar-track]`,
		`html.agy-swipe-active > body > [data-overlay-scrollbar-track]`,
	}
	for _, sel := range required {
		if !strings.Contains(src, sel) {
			t.Errorf("taps.js missing active-drag floating scrollbar suppression selector %q", sel)
		}
	}
}

func TestOverlayScrollbarClippingBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

	mainJS := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainJS)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainJS, err)
	}
	patched, modified := PatchOverlayScrollbarClipping(string(raw))
	if !modified {
		t.Fatalf("expected PatchOverlayScrollbarClipping to modify web/main.js")
	}

	// Extract the exact injected helper block directly from patched main.js so
	// we test the verbatim production code (not a copy).
	startMarker := "/*" + OverlayScrollbarClipMarker + "*/"
	startIdx := strings.Index(patched, startMarker)
	endIdx := strings.Index(patched[startIdx:], `function SV(a){if(!a.isConnected||_agIsDrawerDragActive())return!0;`)
	if endIdx >= 0 {
		endIdx += startIdx
	} else if loc := regexp.MustCompile(`function [A-Za-z0-9_$]+\(a\)\{if\(!a\.isConnected\|\|_agIsDrawerDragActive\(\)\)return!0;`).FindStringIndex(patched[startIdx:]); loc != nil {
		endIdx = startIdx + loc[0]
	}
	if startIdx < 0 || endIdx <= startIdx {
		t.Fatalf("could not extract injected helper block from patched main.js (start=%d end=%d)", startIdx, endIdx)
	}
	helpersCode := patched[startIdx:endIdx]

	script := `
const assert = require('assert');
const vm = require('vm');

function makeClassList(initial = []) {
  const set = new Set(initial);
  return {
    add: (...xs) => xs.forEach(x => set.add(x)),
    remove: (...xs) => xs.forEach(x => set.delete(x)),
    contains: (x) => set.has(x),
  };
}

function makeNode(opts = {}) {
  return {
    isConnected: opts.isConnected !== false,
    parentElement: opts.parentElement || null,
    offsetWidth: opts.offsetWidth || 0,
    offsetHeight: opts.offsetHeight || 0,
    _rect: opts.rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 },
    _style: Object.assign({
      display: 'block',
      visibility: 'visible',
      opacity: '1',
      position: 'static',
      overflow: '',
      overflowX: 'visible',
      overflowY: 'visible',
      contain: '',
      transform: 'none',
      perspective: 'none',
      filter: 'none',
      backdropFilter: 'none',
      webkitBackdropFilter: 'none',
      willChange: 'auto',
      borderLeftWidth: '0px',
      borderRightWidth: '0px',
      borderTopWidth: '0px',
      borderBottomWidth: '0px',
    }, opts.style || {}),
    getBoundingClientRect() {
      const r = this._rect;
      return {
        left: r.left,
        top: r.top,
        right: r.right,
        bottom: r.bottom,
        width: r.right - r.left,
        height: r.bottom - r.top,
      };
    },
  };
}

const body = makeNode({ rect: { left: 0, top: 0, right: 410, bottom: 911 } });
body.classList = makeClassList();
const docEl = makeNode({ rect: { left: 0, top: 0, right: 410, bottom: 911 } });
docEl.classList = makeClassList();
docEl.clientWidth = 410;
docEl.clientHeight = 911;

const vvListeners = new Map();
const visualViewport = {
  offsetLeft: 0,
  offsetTop: 0,
  width: 410,
  height: 911,
  addEventListener(type, fn) {
    if (!vvListeners.has(type)) vvListeners.set(type, new Set());
    vvListeners.get(type).add(fn);
  },
  removeEventListener(type, fn) {
    if (vvListeners.has(type)) vvListeners.get(type).delete(fn);
  },
};

const observedTargets = new Set();
let roDisconnected = false;
class MockResizeObserver {
  constructor(cb) { this.cb = cb; }
  observe(el) { observedTargets.add(el); }
  disconnect() { roDisconnected = true; observedTargets.clear(); }
}

const sandbox = {
  window: {
    innerWidth: 410,
    innerHeight: 911,
    visualViewport,
    getComputedStyle(el) { return el._style; },
  },
  document: { body, documentElement: docEl },
  ResizeObserver: MockResizeObserver,
  Math,
  parseFloat,
  isFinite,
};
vm.createContext(sandbox);
vm.runInContext(process.env.HELPERS_CODE, sandbox);

const {
  _agIsDrawerDragActive,
  _agClipRectForElement,
  _agApplyOverlayTrackClip,
  _agObserveFloatingClip,
} = sandbox;

// 1. Exact user screenshot scenario:
//    side-panel-popover-content (0..410 x 100..911, overflow:hidden)
//      -> autoscroll-viewport (0..410 x 165..775, overflow-y:auto)
//        -> qY system-message-row (28..394 x 347..538, maxHeight:200, overflow-y:auto)
//          -> GKe terminal-card (48..394 x 358..712, overflow:hidden, border:1px)
//            -> GKe <pre> (49..393 x 412..711, max-h-[300px], overflow:auto)
const sidePanelContent = makeNode({
  parentElement: body,
  rect: { left: 0, top: 100, right: 410, bottom: 911 },
  style: { overflowX: 'hidden', overflowY: 'hidden' },
});
const autoscrollViewport = makeNode({
  parentElement: sidePanelContent,
  rect: { left: 0, top: 165, right: 410, bottom: 775 },
  style: { overflowX: 'hidden', overflowY: 'auto' },
});
const qyCollapsible = makeNode({
  parentElement: autoscrollViewport,
  rect: { left: 28, top: 347, right: 394, bottom: 538 },
  style: { overflowX: 'hidden', overflowY: 'auto', transform: 'translateY(0)' },
});
const terminalCard = makeNode({
  parentElement: qyCollapsible,
  rect: { left: 48, top: 358, right: 394, bottom: 712 },
  style: {
    overflowX: 'hidden',
    overflowY: 'hidden',
    borderLeftWidth: '1px',
    borderRightWidth: '1px',
    borderTopWidth: '1px',
    borderBottomWidth: '1px',
  },
});
const terminalPre = makeNode({
  parentElement: terminalCard,
  rect: { left: 49, top: 412, right: 393, bottom: 711 },
  style: { overflowX: 'auto', overflowY: 'auto' },
});
const verticalTrack = makeNode({ offsetWidth: 12, offsetHeight: 295 });
const horizTrack = makeNode({ offsetWidth: 340, offsetHeight: 12 });

// Vertical track spans y=414..709, left=379..391; qY clips at bottom=538 -> bottom inset = 709 - 538 = 171px.
const res1 = _agApplyOverlayTrackClip(terminalPre, verticalTrack, 379, 414, 295, false);
assert.strictEqual(res1.hidden, false, 'top visible portion of terminalPre track stays visible');
assert.strictEqual(res1.clipPath, 'inset(0px 0px 171px 0px)', 'bottom 171px extending past qY MUST be clipped');

// Horizontal track at bottom of terminalPre (y=697..709) lies 100% below qY bottom=538 -> completely hidden!
const resHorizClipped = _agApplyOverlayTrackClip(terminalPre, horizTrack, 51, 697, 340, true);
assert.strictEqual(resHorizClipped.hidden, true, 'horizontal track below qY bottom clip must be hidden');
assert.strictEqual(resHorizClipped.clipPath, 'inset(100%)');

// 2. When qY scrolls down so terminalPre fits completely inside qY (e.g. top=350, bottom=535):
terminalCard._rect = { left: 48, top: 349, right: 394, bottom: 536 };
terminalPre._rect = { left: 49, top: 350, right: 393, bottom: 535 };
const resUnclipped = _agApplyOverlayTrackClip(terminalPre, verticalTrack, 379, 352, 181, false);
assert.strictEqual(resUnclipped.hidden, false);
assert.strictEqual(resUnclipped.clipPath, '', 'fully visible track needs no clip-path');

// 3. Partially scrolled behind top header (autoscrollViewport.top = 165) and bottom composer (775):
qyCollapsible._rect = { left: 28, top: 100, right: 394, bottom: 400 };
terminalCard._rect = { left: 48, top: 110, right: 394, bottom: 380 };
terminalPre._rect = { left: 49, top: 120, right: 393, bottom: 379 };
const resTopClip = _agApplyOverlayTrackClip(terminalPre, verticalTrack, 379, 122, 255, false);
assert.strictEqual(resTopClip.hidden, false);
assert.strictEqual(resTopClip.clipPath, 'inset(43px 0px 0px 0px)', 'top 43px extending behind header clipped at viewport top=165');

// Completely scrolled above autoscrollViewport top (bottom=150 <= 165):
terminalCard._rect = { left: 48, top: -150, right: 394, bottom: 155 };
terminalPre._rect = { left: 49, top: -140, right: 393, bottom: 150 };
const resAbove = _agApplyOverlayTrackClip(terminalPre, verticalTrack, 379, -138, 286, false);
assert.strictEqual(resAbove.hidden, true, 'track completely scrolled above header must be hidden');

// 4. Partially scrolled behind bottom composer (autoscrollViewport.bottom = 775):
qyCollapsible._rect = { left: 28, top: 680, right: 394, bottom: 890 };
terminalCard._rect = { left: 48, top: 690, right: 394, bottom: 880 };
terminalPre._rect = { left: 49, top: 700, right: 393, bottom: 879 };
const resBottomComposer = _agApplyOverlayTrackClip(terminalPre, verticalTrack, 379, 702, 175, false);
assert.strictEqual(resBottomComposer.hidden, false);
assert.strictEqual(resBottomComposer.clipPath, 'inset(0px 0px 102px 0px)', 'bottom 102px extending behind composer clipped at 775');

// 5. Horizontal clipping (overflow-x: clip only, overflow-y: visible):
const horizClipHost = makeNode({
  parentElement: body,
  rect: { left: 0, top: 0, right: 300, bottom: 911 },
  style: { overflowX: 'clip', overflowY: 'visible' },
});
const wideInner = makeNode({
  parentElement: horizClipHost,
  rect: { left: 20, top: 200, right: 360, bottom: 400 },
  style: { overflowX: 'auto', overflowY: 'auto' },
});
// Vertical track on right edge of wideInner (left=346..358) is outside horizClipHost right=300 -> hidden!
const resXOut = _agApplyOverlayTrackClip(wideInner, verticalTrack, 346, 202, 196, false);
assert.strictEqual(resXOut.hidden, true, 'vertical track pushed past overflow-x:clip right boundary must be hidden');
// Horizontal track spanning 22..358 clipped on right by 58px:
const resXPartial = _agApplyOverlayTrackClip(wideInner, horizTrack, 22, 386, 336, true);
assert.strictEqual(resXPartial.hidden, false);
assert.strictEqual(resXPartial.clipPath, 'inset(0px 58px 0px 0px)', 'horizontal track clipped at overflow-x:clip right=300');

// 6. display: contents ancestor is skipped and does NOT collapse clip rect to 0:
const contentsAnc = makeNode({
  parentElement: autoscrollViewport,
  rect: { left: 0, top: 0, right: 0, bottom: 0 },
  style: { display: 'contents', overflowX: 'hidden', overflowY: 'hidden' },
});
const childInContents = makeNode({
  parentElement: contentsAnc,
  rect: { left: 20, top: 200, right: 380, bottom: 500 },
  style: { overflowY: 'auto' },
});
const resContents = _agApplyOverlayTrackClip(childInContents, verticalTrack, 366, 202, 296, false);
assert.strictEqual(resContents.hidden, false, 'display:contents ancestor must not falsely hide track');
assert.strictEqual(resContents.clipPath, '');

// 7. Hidden / faded ancestors hide track cleanly:
const hiddenAnc = makeNode({
  parentElement: autoscrollViewport,
  rect: { left: 0, top: 165, right: 410, bottom: 775 },
  style: { opacity: '0' },
});
const childInHidden = makeNode({
  parentElement: hiddenAnc,
  rect: { left: 20, top: 200, right: 380, bottom: 500 },
  style: { overflowY: 'auto' },
});
assert.strictEqual(_agApplyOverlayTrackClip(childInHidden, verticalTrack, 366, 202, 296, false).hidden, true, 'opacity:0 ancestor hides track');

const visHiddenEl = makeNode({
  parentElement: autoscrollViewport,
  rect: { left: 20, top: 200, right: 380, bottom: 500 },
  style: { visibility: 'hidden' },
});
assert.strictEqual(_agApplyOverlayTrackClip(visHiddenEl, verticalTrack, 366, 202, 296, false).hidden, true, 'visibility:hidden target hides track');

// 8. CSS containing-block semantics: position:absolute escapes non-positioned overflow ancestor, clipped by positioned CB:
const outerPositionedCB = makeNode({
  parentElement: body,
  rect: { left: 0, top: 100, right: 400, bottom: 600 },
  style: { position: 'relative', overflowX: 'hidden', overflowY: 'hidden' },
});
const nonPosOverflow = makeNode({
  parentElement: outerPositionedCB,
  rect: { left: 0, top: 100, right: 400, bottom: 250 },
  style: { position: 'static', overflowX: 'hidden', overflowY: 'hidden' },
});
const absScroller = makeNode({
  parentElement: nonPosOverflow,
  rect: { left: 10, top: 200, right: 390, bottom: 500 },
  style: { position: 'absolute', overflowY: 'auto' },
});
const resAbs = _agApplyOverlayTrackClip(absScroller, verticalTrack, 376, 202, 296, false);
assert.strictEqual(resAbs.hidden, false);
assert.strictEqual(resAbs.clipPath, '', 'position:absolute escapes non-positioned overflow ancestor per CSS spec');

// And a position:fixed modal escapes non-transformed overflow ancestor:
const fixedModal = makeNode({
  parentElement: nonPosOverflow,
  rect: { left: 20, top: 200, right: 390, bottom: 700 },
  style: { position: 'fixed', overflowY: 'auto' },
});
const resFixed = _agApplyOverlayTrackClip(fixedModal, verticalTrack, 376, 202, 496, false);
assert.strictEqual(resFixed.hidden, false);
assert.strictEqual(resFixed.clipPath, '', 'position:fixed escapes non-transformed overflow ancestor');

// 9. visualViewport shrink (Android soft keyboard open):
visualViewport.height = 480;
const kbScroller = makeNode({
  parentElement: body,
  rect: { left: 0, top: 100, right: 410, bottom: 700 },
  style: { overflowY: 'auto' },
});
const resKb = _agApplyOverlayTrackClip(kbScroller, verticalTrack, 396, 102, 596, false);
assert.strictEqual(resKb.hidden, false);
assert.strictEqual(resKb.clipPath, 'inset(0px 0px 218px 0px)', 'soft keyboard visualViewport shrinks clip bottom to 480');
visualViewport.height = 911;

// 10. Active 1:1 drawer/sheet finger drag detection:
assert.strictEqual(_agIsDrawerDragActive(), false, 'idle state not dragging');
for (const cls of ['agy-gem-drawer-pushing', 'agy-gem-right-pushing', 'agy-gem-settings-drawer-pushing']) {
  body.classList.add(cls);
  assert.strictEqual(_agIsDrawerDragActive(), true, 'body.' + cls + ' activates drag guard');
  body.classList.remove(cls);
  assert.strictEqual(_agIsDrawerDragActive(), false, 'removing body.' + cls + ' clears drag guard');
}
for (const cls of ['agy-drawer-dragging', 'agy-sheet-dragging', 'agy-swipe-active']) {
  docEl.classList.add(cls);
  assert.strictEqual(_agIsDrawerDragActive(), true, 'html.' + cls + ' activates drag guard');
  docEl.classList.remove(cls);
  assert.strictEqual(_agIsDrawerDragActive(), false, 'removing html.' + cls + ' clears drag guard');
}

// 11. _agObserveFloatingClip observes clipping ancestors + visualViewport and cleans up cleanly:
const cb = () => {};
const cleanup = _agObserveFloatingClip(terminalPre, cb);
assert.strictEqual(vvListeners.get('resize').has(cb), true, 'registers visualViewport resize listener');
assert.strictEqual(vvListeners.get('scroll').has(cb), true, 'registers visualViewport scroll listener');
assert.strictEqual(observedTargets.has(terminalCard), true, 'observes terminalCard clipping ancestor');
assert.strictEqual(observedTargets.has(qyCollapsible), true, 'observes qY clipping ancestor');
assert.strictEqual(observedTargets.has(autoscrollViewport), true, 'observes autoscrollViewport clipping ancestor');
assert.strictEqual(observedTargets.has(sidePanelContent), true, 'observes sidePanelContent clipping ancestor');
cleanup();
assert.strictEqual(vvListeners.get('resize').has(cb), false, 'cleans up visualViewport resize listener');
assert.strictEqual(vvListeners.get('scroll').has(cb), false, 'cleans up visualViewport scroll listener');
assert.strictEqual(roDisconnected, true, 'disconnects ResizeObserver on cleanup');

console.log('ALL_OVERLAY_SCROLLBAR_CLIP_TESTS_PASSED');
`

	cmd := exec.Command(nodeBin, "-e", script)
	cmd.Env = append(os.Environ(), "HELPERS_CODE="+helpersCode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node overlay scrollbar clip behavior test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_OVERLAY_SCROLLBAR_CLIP_TESTS_PASSED") {
		t.Fatalf("unexpected Node test output:\n%s", string(out))
	}
}
