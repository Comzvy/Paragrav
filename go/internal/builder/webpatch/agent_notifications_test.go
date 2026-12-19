package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func syntheticAgentNotificationsBundle() string {
	return strings.Join([]string{
		`else if(typeof document==="undefined"||!document.hasFocus()){try{var g=new Notification(a.title,{body:a.body,silent:f,tag:a.id})}`,
		`if(l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});let u=t.annotations?.coordinator?Aq(t):t.summary;`,
		`async clearNotifications(a){this.extensionApi?this.extensionApi.clearBrowserNotifications({cascadeId:a}).catch(b=>{console.error("[WebNotificationService] Failed to clear notifications:",b)}):this.isEmbedded?(a=P2e(new P8,(new n2e).setCascadeId(a)),R8(a)):this.tracker.clear(a)}`,
		`z.dispatch(Anb(Pb=>ua.notificationService.sendNotification(Pb),ea.product.nameShort,ea.product.soundFiles,Pb=>{ua.notificationService.playSound?.(Pb)},Pb=>{var Jb;if(Jb=document.visibilityState==="visible"&&document.hasFocus()){`,
		`h5=p=new Vza({routeTree:SEe,history:q,InnerWrap:k,context:wEe,basepath:p.basepath,parseSearch:UEe,stringifySearch:VEe})`,
		`notificationsSettings:{feature:!1,applyAll:[{runtimeGating:{customFlag:"enable-notifications-settings"},feature:!0}]}`,
		`function K3e(a){return Qj(Pj(),"enable-notifications-settings")&&(a?.getEnableSoundsForSpecialEvents()??!1)}`,
	}, "\n")
}

func TestPatchAgentNotificationsBackgroundOnlyAndIdempotency(t *testing.T) {
	src := syntheticAgentNotificationsBundle()
	patched, mod := PatchAgentNotifications(src)
	if !mod {
		t.Fatalf("PatchAgentNotifications reported modified=false on unpatched bundle")
	}

	for _, needle := range []string{
		"__agAgentNotificationsPatch",
		"window.__agAgentNotifications?.shouldShowNotification?window.__agAgentNotifications.shouldShowNotification(a):",
		"window.__agAgentNotifications?.shouldAllowForegroundNotification?.(a)",
		"tag:a.id,data:a.payload",
		`if((window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():(typeof document!=="undefined"&&document.visibilityState==="visible"&&document.hasFocus()))||l(p,Rn(t)??void 0))continue;f.cascadeDone&&g?.({soundFile:f.cascadeDone});`,
		"window.__agAgentNotifications?.clearForConversation?.(a)",
		"window.__agAgentNotifications?.isHostForeground?window.__agAgentNotifications.isHostForeground():",
		"window.__agAgentNotifications?.registerNavigator?.(WEe)",
	} {
		if !strings.Contains(patched, needle) {
			t.Fatalf("patched bundle missing %q\npatched:\n%s", needle, patched)
		}
	}

	// Idempotency check.
	patched2, mod2 := PatchAgentNotifications(patched)
	if mod2 || patched2 != patched {
		t.Fatalf("PatchAgentNotifications must be idempotent")
	}
}

func TestAgentNotificationsRuntimeBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	patchDir := filepath.Join("..", "..", "..", "..", "web", "src", "patches", "agent_notifications")
	fragments := []string{
		"config.js",
		"host_state.js",
		"notification_polyfill.js",
		"click_router.js",
		"public-api.js",
	}
	var bundle strings.Builder
	bundle.WriteString("(function(){\n")
	for _, name := range fragments {
		raw, readErr := os.ReadFile(filepath.Join(patchDir, name))
		if readErr != nil {
			t.Fatalf("read %s: %v", name, readErr)
		}
		bundle.Write(raw)
		bundle.WriteByte('\n')
	}
	bundle.WriteString("})();\n")

	harness := `
"use strict";
const assert = require("assert");
const vm = require("vm");

const BUNDLE_SRC = ` + strconv.Quote(bundle.String()) + `;

function makeEnv(opts) {
  const winListeners = Object.create(null);
  const docListeners = Object.create(null);
  const shown = [];
  const cancelled = [];
  const cancelledConvs = [];
  let nativeFg = opts.nativeFg !== undefined ? !!opts.nativeFg : true;
  let docVis = opts.visibilityState || "visible";
  let docFocus = opts.hasFocus !== undefined ? !!opts.hasFocus : true;

  const doc = {
    get visibilityState() { return docVis; },
    hasFocus() { return docFocus; },
    addEventListener(type, fn) {
      (docListeners[type] = docListeners[type] || []).push(fn);
    }
  };

  const win = {
    location: { pathname: opts.pathname || "/c/conv-active", search: "" },
    __AG_NATIVE_BRIDGE_TOKEN__: "tok-123",
    addEventListener(type, fn) {
      (winListeners[type] = winListeners[type] || []).push(fn);
    },
    URLSearchParams
  };

  if (opts.withBridge !== false) {
    win.Android = {
      hasNotificationPermission(tok) { return tok === "tok-123"; },
      requestNotificationPermission() { return false; },
      isAppInForeground(tok) { return tok === "tok-123" && nativeFg; },
      showAgentNotification(tok, tag, title, body, silent, cascadeId) {
        if (tok !== "tok-123") return false;
        shown.push({ tag, title, body, silent, cascadeId });
        return true;
      },
      cancelAgentNotification(tok, tag) {
        if (tok === "tok-123") cancelled.push(tag);
      },
      cancelAgentNotificationsForConversation(tok, cid) {
        if (tok === "tok-123") cancelledConvs.push(cid);
      }
    };
  }

  const sandbox = {
    window: win,
    document: doc,
    URLSearchParams,
    Map,
    Set,
    Promise,
    setTimeout,
    clearTimeout,
    console
  };
  win.window = win;
  vm.createContext(sandbox);
  vm.runInContext(BUNDLE_SRC, sandbox);

  return {
    win,
    api: win.__agAgentNotifications,
    shown,
    cancelled,
    cancelledConvs,
    setNativeFg(v) { nativeFg = !!v; },
    setVisibility(v) { docVis = v; },
    setFocus(v) { docFocus = !!v; },
    emitWin(type) { (winListeners[type] || []).forEach(fn => fn()); },
    emitDoc(type) { (docListeners[type] || []).forEach(fn => fn()); }
  };
}

// 1. Native host (Android / Desktop) in FOREGROUND suppresses Agent finished
//    notifications even when document.hasFocus() flickers false.
{
  const env = makeEnv({ nativeFg: true, visibilityState: "visible", hasFocus: true });
  assert.strictEqual(env.api.isHostForeground(), true);
  assert.strictEqual(env.api.isAgentFinishedNotification("agent-finished-c1-4", ""), true);
  assert.strictEqual(env.api.isAgentFinishedNotification("custom-id", "Agent finished: build"), true);
  assert.strictEqual(env.api.isAgentFinishedNotification("5conv-other", "Command: npm test"), false);

  const finishNotif = { id: "agent-finished-c2-7", body: "Agent finished: fix" };
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), false, "foreground agent-finished must be suppressed");
  assert.strictEqual(env.api.shouldAllowForegroundNotification(finishNotif), false);
  assert.strictEqual(env.api.shouldAllowForegroundNotification(), false, "unscoped foreground check must be false while foregrounded");

  // Direct new Notification() must also suppress while foregrounded.
  new env.win.Notification("Paragrav", { tag: "agent-finished-c2-7", body: "Agent finished: fix", data: { cascadeId: "c2" } });
  new env.win.Notification("Paragrav", { tag: "custom-tag", body: "Agent finished" });
  assert.strictEqual(env.shown.length, 0, "native bridge must not be called for foreground agent-finished");

  // Even when document.hasFocus() flickers false while native host is foreground, suppress agent-finished.
  env.setFocus(false);
  assert.strictEqual(env.api.isHostForeground(), true);
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), false, "focus flicker while host foreground must still suppress");
  new env.win.Notification("Paragrav", { tag: "agent-finished-c2-8", body: "Agent finished" });
  assert.strictEqual(env.shown.length, 0);

  // Action-required (non-agent-finished) notification for another conversation stays allowed.
  const actionReq = { id: "5conv-other", title: "Requesting your permission in Terminal:", body: "Command: npm test" };
  assert.strictEqual(env.api.shouldShowNotification(actionReq), true, "action-required must remain allowed");
  new env.win.Notification(actionReq.title, { tag: actionReq.id, body: actionReq.body, data: { cascadeId: "conv-other" } });
  assert.strictEqual(env.shown.length, 1);
  assert.strictEqual(env.shown[0].tag, "5conv-other");
}

// 2. Native host in BACKGROUND delivers Agent finished notifications reliably
//    even when Android WebView leaves document.hasFocus() stuck true.
{
  const env = makeEnv({ nativeFg: false, visibilityState: "visible", hasFocus: true });
  assert.strictEqual(env.api.isHostForeground(), false);
  const finishNotif = { id: "agent-finished-c1-9", body: "Agent finished: done" };
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), true, "background agent-finished must be delivered");
  assert.strictEqual(env.api.shouldAllowForegroundNotification(finishNotif), true);
  assert.strictEqual(env.api.shouldAllowForegroundNotification(), true);

  new env.win.Notification("Paragrav", { tag: "agent-finished-c1-9", body: "Agent finished: done", data: { cascadeId: "c1" } });
  assert.strictEqual(env.shown.length, 1);
  assert.strictEqual(env.shown[0].tag, "agent-finished-c1-9");
  assert.strictEqual(env.shown[0].cascadeId, "c1");

  // Returning to foreground clears notifications for the currently open conversation.
  env.setNativeFg(true);
  env.emitWin("agy:host-resume");
  assert.strictEqual(env.api.isHostForeground(), true);
  assert.ok(env.cancelledConvs.includes("conv-active"), "returning to foreground should clear active conversation notifications");
}

// 2b. Lock-screen wake: agy:host-resume fires while native isAppInForeground() is
//     still false (keyguard locked). Must NOT flip foreground=true or wipe unread notifications!
{
  const env = makeEnv({ nativeFg: false, visibilityState: "visible", hasFocus: true });
  // Ensure initial state is backgrounded.
  env.emitWin("agy:host-pause");
  assert.strictEqual(env.api.isHostForeground(), false);
  assert.strictEqual(env.win.__AG_HOST_FOREGROUND__, false);

  // Android onResume() emits agy:host-resume while screen is still keyguard-locked (nativeFg=false).
  env.emitWin("agy:host-resume");
  assert.strictEqual(env.api.isHostForeground(), false, "lock-screen agy:host-resume must stay backgrounded");
  assert.strictEqual(env.win.__AG_HOST_FOREGROUND__, false, "__AG_HOST_FOREGROUND__ must stay false on locked screen");
  assert.strictEqual(env.cancelledConvs.length, 0, "lock-screen agy:host-resume must NOT wipe unread notifications");

  // Agent finished while still on lock screen must still deliver.
  const lockedFinish = { id: "agent-finished-locked-1", body: "Agent finished: on lockscreen" };
  assert.strictEqual(env.api.shouldShowNotification(lockedFinish), true);
  new env.win.Notification("Paragrav", { tag: lockedFinish.id, body: lockedFinish.body, data: { cascadeId: "locked" } });
  assert.strictEqual(env.shown.length, 1);

  // Once user unlocks (nativeFg becomes true), resuming flips foreground=true and clears active conv.
  env.setNativeFg(true);
  env.emitWin("agy:host-resume");
  assert.strictEqual(env.api.isHostForeground(), true);
  assert.strictEqual(env.win.__AG_HOST_FOREGROUND__, true);
  assert.ok(env.cancelledConvs.includes("conv-active"), "unlocked resume should clear active conversation notifications");
}

// 3. Plain browser / Remote WebView (no native bridge): uses document visibility + focus.
{
  const env = makeEnv({ withBridge: false, visibilityState: "visible", hasFocus: true });
  const finishNotif = { id: "agent-finished-rem-1", body: "Agent finished: remote" };
  assert.strictEqual(env.api.isHostForeground(), true);
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), false, "visible focused remote view must suppress agent-finished");

  env.setFocus(false);
  assert.strictEqual(env.api.isHostForeground(), false);
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), true, "blurred remote view must allow agent-finished");

  env.setFocus(true);
  env.setVisibility("hidden");
  assert.strictEqual(env.api.isHostForeground(), false);
  assert.strictEqual(env.api.shouldShowNotification(finishNotif), true, "hidden remote view must allow agent-finished");
}

console.log("AGENT_NOTIFICATIONS_NODE_TESTS_OK");
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("node agent_notifications test failed: %v\noutput:\n%s", runErr, string(out))
	}
	if !strings.Contains(string(out), "AGENT_NOTIFICATIONS_NODE_TESTS_OK") {
		t.Fatalf("unexpected node output:\n%s", string(out))
	}
}
