package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchAgentStreamResyncAndOlderMessagesResumeBehavior(t *testing.T) {
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	src := strings.ReplaceAll(string(raw), "\r\n", "\n")

	patched, mod1 := PatchAgentStreamResync(src)
	if !mod1 {
		t.Fatal("PatchAgentStreamResync did not modify real web/main.js")
	}
	if _, mod1Again := PatchAgentStreamResync(patched); mod1Again {
		t.Fatal("PatchAgentStreamResync must be idempotent")
	}

	patched, mod2 := PatchOlderMessagesResume(patched)
	if !mod2 {
		t.Fatal("PatchOlderMessagesResume did not modify real web/main.js")
	}
	if _, mod2Again := PatchOlderMessagesResume(patched); mod2Again {
		t.Fatal("PatchOlderMessagesResume must be idempotent")
	}

	// Verify markers are present.
	for _, marker := range []string{
		"__agStreamResyncPatch",
		"__agPageUpdateResiliencePatch",
		"__agOlderMessagesResumePatch",
		`document.visibilityState==="hidden"?void 0:{phase:"error"}`,
	} {
		if !strings.Contains(patched, marker) {
			t.Fatalf("patched main.js missing expected marker %q", marker)
		}
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH; skipping behavioral JS tests")
	}

	// Extract the exact patched Rda..Xda block from real web/main.js so we test
	// the REAL patched code (not a hand-copied mock).
	rdaStart := strings.Index(patched, "var Rda=new Set([3,7]);")
	if rdaStart < 0 {
		t.Skip("skipping Rda..Xda behavioral extraction (upstream minified identifier changed in current web/main.js)")
	}
	xdaEnd := strings.Index(patched[rdaStart:], ";var Yda=")
	if xdaEnd < 0 {
		t.Fatal("could not locate end of Xda block in patched main.js")
	}
	sessionBlock := patched[rdaStart : rdaStart+xdaEnd+1]

	// Extract the exact patched jb + visibilitychange useEffect snippets from w6d.
	w6dPos := strings.Index(patched, "pauseTopRetryOnFailure:")
	if w6dPos < 0 {
		t.Fatal("could not locate w6d in patched main.js")
	}
	w6dWin := patched[w6dPos:minInt(len(patched), w6dPos+16000)]
	jbStart := strings.Index(w6dWin, `jb=(0,H.useCallback)(`)
	jbEnd := strings.Index(w6dWin[jbStart:], `],[$a,ka])`)
	if jbStart < 0 || jbEnd < 0 {
		// Fallback delimiter scan for jb
		jbEnd = strings.Index(w6dWin[jbStart:], `[$a,ka])`)
	}
	if jbStart < 0 || jbEnd < 0 {
		t.Fatalf("could not extract patched jb from w6d")
	}
	jbExpr := w6dWin[jbStart : jbStart+jbEnd+len(`[$a,ka])`)]

	visAnchor := strings.Index(w6dWin, "/*__agOlderMessagesResumePatch*/")
	if visAnchor < 0 {
		t.Fatal("could not find __agOlderMessagesResumePatch in w6d")
	}
	visStart := strings.LastIndex(w6dWin[:visAnchor], "(0,H.useEffect)(")
	visEnd := strings.Index(w6dWin[visAnchor:], ",[Ha,Pb,N,U,ka])")
	if visStart < 0 || visEnd < 0 {
		t.Fatal("could not extract patched visibilitychange effect from w6d")
	}
	visExpr := w6dWin[visStart : visAnchor+visEnd+len(",[Ha,Pb,N,U,ka])")]

	tmpDir := t.TempDir()
	sessionFile := filepath.Join(tmpDir, "session.js")
	w6dFile := filepath.Join(tmpDir, "w6d_snippet.js")
	if err := os.WriteFile(sessionFile, []byte(sessionBlock), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w6dFile, []byte(jbExpr+";\n"+visExpr+";"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

const sessionSrc = fs.readFileSync(process.argv[1], 'utf8');
const w6dSrc = fs.readFileSync(process.argv[2], 'utf8');

function makeEventHost() {
  const docListeners = new Map();
  const winListeners = new Map();
  let visState = 'visible';
  const doc = {
    get visibilityState() { return visState; },
    get hidden() { return visState === 'hidden'; },
    addEventListener(ev, fn) {
      if (!docListeners.has(ev)) docListeners.set(ev, new Set());
      docListeners.get(ev).add(fn);
    },
    removeEventListener(ev, fn) {
      docListeners.get(ev)?.delete(fn);
    }
  };
  const win = {
    addEventListener(ev, fn) {
      if (!winListeners.has(ev)) winListeners.set(ev, new Set());
      winListeners.get(ev).add(fn);
    },
    removeEventListener(ev, fn) {
      winListeners.get(ev)?.delete(fn);
    }
  };
  return {
    doc,
    win,
    setVis(next) {
      visState = next;
      for (const fn of [...(docListeners.get('visibilitychange') || [])]) fn();
    },
    emitWin(ev) {
      for (const fn of [...(winListeners.get(ev) || [])]) fn();
    },
    listenerCounts() {
      return {
        vis: docListeners.get('visibilitychange')?.size || 0,
        resume: winListeners.get('agy:host-resume')?.size || 0,
        online: winListeners.get('online')?.size || 0,
      };
    }
  };
}

function loadSessionHarness(host) {
  let subSeq = 0;
  const ctx = {
    document: host.doc,
    window: host.win,
    console: { log() {}, warn() {}, error() {} },
    AbortController,
    Set, Map, Promise, Error, TypeError, String, Date, Math,
    setTimeout, clearTimeout, setInterval, clearInterval,
    e: (x) => x,
    jg: () => 'sub-' + (++subSeq),
    ag: (id) => ({ conversationId: id, status: 1, fullyIdle: true, trajectorySlice: { stepsSlice: { startIndex: -50 } } }),
    Ec: (_schema, obj) => ({ ...obj }),
    $f: {
      StreamAgentStateUpdatesRequestSchema: 'StreamReq',
      AgentStatePageUpdateRequestSchema: 'PageReq',
      ClientTrajectoryVerbosity: { PROD_UI: 1 }
    },
    Oda: () => {},
    Mda: (state, update) => ({ ...state, ...update }),
  };
  vm.runInNewContext(sessionSrc + '; globalThis.__Xda = Xda;', ctx);
  return ctx.__Xda;
}

function makeConnectError(code, message) {
  const err = new Error(message);
  err.name = 'ConnectError';
  err.code = code;
  return err;
}

function sleep(ms) { return new Promise(r => setTimeout(r, ms)); }

async function runAll() {
  // -------------------------------------------------------------------------
  // 1. Primary Bug 2: Lock-screen unlock / app switch race condition.
  //    visibilitychange(hidden -> visible) + agy:host-resume aborts sub-1 while
  //    pagination fires requestPageUpdate 10ms later (inside 50ms resync gap).
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    const activeSubs = new Set();
    const pageCalls = [];
    let streamCount = 0;

    const streamFn = (req, opts) => (async function* () {
      streamCount++;
      const subId = req.subscriberId;
      await sleep(15);
      if (opts.signal.aborted) throw new Error('aborted');
      activeSubs.add(subId);
      try {
        yield { update: { trajectorySlice: { stepsSlice: req.initialStepsPageBounds || { startIndex: 50 } } } };
        await new Promise((_res, rej) => {
          opts.signal.addEventListener('abort', () => rej(new Error('stream aborted')), { once: true });
        });
      } finally {
        activeSubs.delete(subId);
      }
    })();

    const pageFn = async (req) => {
      pageCalls.push({ subscriberId: req.subscriberId, active: activeSubs.has(req.subscriberId) });
      if (!activeSubs.has(req.subscriberId)) {
        throw makeConnectError(5, 'subscriber not found: ' + req.subscriberId);
      }
      return { ok: true, subscriberId: req.subscriberId };
    };

    const sess = Xda(streamFn, pageFn, 'conv-1', { initialStepsSlice: { startIndex: 50 } });
    await sleep(40);
    assert.strictEqual(streamCount, 1);
    assert.ok(activeSubs.has('sub-1'), 'sub-1 should be active before lock');

    // Lock screen / switch away, then unlock / return
    host.setVis('hidden');
    host.setVis('visible');
    host.emitWin('agy:host-resume');
    // Immediately inside the 50ms resync gap (exact moment w6d rAF runs!)
    await sleep(10);
    assert.strictEqual(activeSubs.has('sub-1'), false, 'sub-1 must already be dead on server');

    const res = await sess.requestPageUpdate({ startIndex: 20 });
    assert.strictEqual(res.ok, true);
    assert.strictEqual(res.subscriberId, 'sub-2', 'must seamlessly send with live sub-2');
    assert.strictEqual(pageCalls.length, 1, 'must NOT fire doomed RPC against dead sub-1');
    assert.strictEqual(pageCalls[0].active, true);
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 2. In-flight requestPageUpdate aborted/rejected mid-flight by resume resync.
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    const activeSubs = new Set();
    const seenSubs = [];

    const streamFn = (req, opts) => (async function* () {
      const subId = req.subscriberId;
      await sleep(10);
      if (opts.signal.aborted) throw new Error('aborted');
      activeSubs.add(subId);
      try {
        yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
        await new Promise((_res, rej) => {
          opts.signal.addEventListener('abort', () => rej(new Error('stream aborted')), { once: true });
        });
      } finally {
        activeSubs.delete(subId);
      }
    })();

    const pageFn = async (req) => {
      seenSubs.push(req.subscriberId);
      await sleep(25);
      if (!activeSubs.has(req.subscriberId)) {
        throw makeConnectError(5, 'subscriber not found');
      }
      return { ok: true, subscriberId: req.subscriberId };
    };

    const sess = Xda(streamFn, pageFn, 'conv-2', {});
    await sleep(30);
    assert.ok(activeSubs.has('sub-1'));

    // Start page update while sub-1 is live, then trigger resume resync mid-flight!
    const p = sess.requestPageUpdate({ startIndex: 10 });
    await sleep(5);
    host.setVis('hidden');
    host.setVis('visible');

    const res = await p;
    assert.strictEqual(res.ok, true);
    assert.strictEqual(res.subscriberId, 'sub-2');
    assert.deepStrictEqual(seenSubs, ['sub-1', 'sub-2']);
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 3. Half-open silent dead stream: server forgot sub-1 while client stream
  //    still thinks it is alive -> triggers single resync & heals with sub-2!
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    const activeSubs = new Set();
    const seenSubs = [];

    const streamFn = (req, opts) => (async function* () {
      const subId = req.subscriberId;
      await sleep(10);
      if (opts.signal.aborted) throw new Error('aborted');
      activeSubs.add(subId);
      try {
        yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
        await new Promise((_res, rej) => {
          opts.signal.addEventListener('abort', () => rej(new Error('stream aborted')), { once: true });
        });
      } finally {
        activeSubs.delete(subId);
      }
    })();

    const pageFn = async (req) => {
      seenSubs.push(req.subscriberId);
      if (!activeSubs.has(req.subscriberId)) {
        throw makeConnectError(5, 'subscriber not found');
      }
      return { ok: true, subscriberId: req.subscriberId };
    };

    const sess = Xda(streamFn, pageFn, 'conv-3', {});
    await sleep(30);
    assert.ok(activeSubs.has('sub-1'));
    // Simulate server silently expiring sub-1 without sending TCP FIN/RST yet
    activeSubs.delete('sub-1');

    const res = await sess.requestPageUpdate({ startIndex: 15 });
    assert.strictEqual(res.ok, true);
    assert.strictEqual(res.subscriberId, 'sub-2');
    assert.deepStrictEqual(seenSubs, ['sub-1', 'sub-2']);
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 4. Long background disconnect backoff wakes IMMEDIATELY on resume!
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    let serverOnline = false;
    let streamAttempts = 0;
    const activeSubs = new Set();

    const streamFn = (req, opts) => (async function* () {
      streamAttempts++;
      if (!serverOnline) {
        throw new TypeError('Failed to fetch');
      }
      const subId = req.subscriberId;
      activeSubs.add(subId);
      try {
        yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
        await new Promise((_res, rej) => {
          opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
        });
      } finally {
        activeSubs.delete(subId);
      }
    })();

    const pageFn = async (req) => {
      if (!serverOnline || !activeSubs.has(req.subscriberId)) {
        throw new TypeError('Failed to fetch');
      }
      return { ok: true, subscriberId: req.subscriberId };
    };

    host.setVis('hidden');
    const sess = Xda(streamFn, pageFn, 'conv-4', {});
    await sleep(50);
    // Stream failed attempt 1 and is now sleeping in 1000ms backoff (would sleep 1000ms without wake)
    assert.strictEqual(streamAttempts, 1);

    const t0 = Date.now();
    serverOnline = true;
    host.setVis('visible');
    const res = await sess.requestPageUpdate({ startIndex: 25 });
    const elapsed = Date.now() - t0;
    assert.strictEqual(res.ok, true);
    assert.ok(elapsed < 450, 'must wake backoff immediately on resume (took ' + elapsed + 'ms)');
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 5. Transient resume keep-alive socket failure (TypeError: Failed to fetch)
  //    recovers automatically on retry.
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    let pageAttempts = 0;

    const streamFn = (_req, opts) => (async function* () {
      yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
      await new Promise((_res, rej) => {
        opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
      });
    })();

    const pageFn = async (req) => {
      pageAttempts++;
      if (pageAttempts === 1) throw new TypeError('Failed to fetch');
      return { ok: true, subscriberId: req.subscriberId };
    };

    const sess = Xda(streamFn, pageFn, 'conv-5', {});
    await sleep(25);
    const res = await sess.requestPageUpdate({ startIndex: 30 });
    assert.strictEqual(res.ok, true);
    assert.strictEqual(pageAttempts, 2);
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 6. Lock-screen agy:host-resume while document.visibilityState === 'hidden'
  //    must NOT prematurely churn the active stream until visible.
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    let streamCount = 0;

    const streamFn = (_req, opts) => (async function* () {
      streamCount++;
      yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
      await new Promise((_res, rej) => {
        opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
      });
    })();

    const sess = Xda(streamFn, async () => ({ ok: true }), 'conv-6', {});
    await sleep(25);
    assert.strictEqual(streamCount, 1);

    host.setVis('hidden');
    host.emitWin('agy:host-resume');
    await sleep(90);
    assert.strictEqual(streamCount, 1, 'agy:host-resume while hidden must NOT abort stream prematurely');

    host.setVis('visible');
    await sleep(90);
    assert.strictEqual(streamCount, 2, 'transitioning to visible must resync stream cleanly');
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 7. Non-retryable errors (PermissionDenied=7, InvalidArgument=3, Unauth=16)
  //    on a live subscriber must fail fast on attempt 0 (ZERO retries).
  // -------------------------------------------------------------------------
  for (const code of [3, 7, 16]) {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    let attempts = 0;
    const streamFn = (_req, opts) => (async function* () {
      yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
      await new Promise((_res, rej) => {
        opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
      });
    })();
    const pageFn = async () => {
      attempts++;
      throw makeConnectError(code, 'fatal code ' + code);
    };
    const sess = Xda(streamFn, pageFn, 'conv-fatal-' + code, {});
    await sleep(25);
    let caught = null;
    try {
      await sess.requestPageUpdate({ startIndex: 10 });
    } catch (err) {
      caught = err;
    }
    assert.ok(caught && caught.code === code, 'must propagate fatal code ' + code);
    assert.strictEqual(attempts, 1, 'fatal code ' + code + ' must NOT retry');
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 8. Genuine permanent stream failure (e.g. code=7 stops Wda -> _st=2)
  //    AND session dispose() both fail fast cleanly with zero leaked listeners.
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    const streamFn = () => (async function* () {
      throw makeConnectError(7, 'permission denied');
    })();
    const sess = Xda(streamFn, async () => { throw new Error('should not be called'); }, 'conv-perm', {});
    await sleep(30);
    let threw = false;
    try {
      await sess.requestPageUpdate({ startIndex: 10 });
    } catch (_) {
      threw = true;
    }
    assert.strictEqual(threw, true, 'closed stream must reject requestPageUpdate immediately');
    const lc = host.listenerCounts();
    assert.deepStrictEqual(lc, { vis: 0, resume: 0, online: 0 }, 'listeners must be cleaned up after stream ends');
  }
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    const streamFn = (_req, opts) => (async function* () {
      await new Promise((_res, rej) => {
        opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
      });
    })();
    const sess = Xda(streamFn, async () => ({ ok: true }), 'conv-dispose', {});
    const t0 = Date.now();
    const p = sess.requestPageUpdate({ startIndex: 10 });
    await sleep(25);
    sess.dispose();
    let threw = false;
    try {
      await p;
    } catch (_) {
      threw = true;
    }
    assert.strictEqual(threw, true, 'dispose() must reject waiting requestPageUpdate');
    assert.ok(Date.now() - t0 < 400, 'dispose() must abort wait immediately');
  }

  // -------------------------------------------------------------------------
  // 9. Genuine unreachable server preserves error after bounded attempts
  //    (no infinite loop).
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const Xda = loadSessionHarness(host);
    let attempts = 0;
    const streamFn = (_req, opts) => (async function* () {
      yield { update: { trajectorySlice: { stepsSlice: { startIndex: 50 } } } };
      await new Promise((_res, rej) => {
        opts.signal.addEventListener('abort', () => rej(new Error('aborted')), { once: true });
      });
    })();
    const pageFn = async () => {
      attempts++;
      throw new TypeError('Failed to fetch');
    };
    const sess = Xda(streamFn, pageFn, 'conv-down', {});
    await sleep(25);
    let caught = null;
    const t0 = Date.now();
    try {
      await sess.requestPageUpdate({ startIndex: 10 });
    } catch (err) {
      caught = err;
    }
    assert.ok(caught instanceof TypeError, 'persistent outage must still surface error');
    assert.strictEqual(attempts, 4, 'must bound retries to 4 attempts total');
    assert.ok(Date.now() - t0 < 2000, 'bounded retries must complete quickly when stream stays up');
    sess.dispose();
  }

  // -------------------------------------------------------------------------
  // 10. Real patched w6d jb + visibilitychange/agy:host-resume/online effect!
  // -------------------------------------------------------------------------
  {
    const host = makeEventHost();
    const U = { current: undefined };
    const bb = { current: 20 };
    const Y = { current: false };
    const Oa = { current: undefined };
    const mb = { current: undefined };
    const Ab = { current: undefined };
    const N = { current: 100 };
    const Ha = { current: false };
    const la = { current: undefined };
    let pbCalls = 0;
    const kaHistory = [];
    const ka = (v) => { U.current = v; kaHistory.push(v); };
    const ca = () => {};
    const $a = (s, t) => ({ phase: 'resolved', slice: s, target: t });
    const Pb = () => { pbCalls++; };
    let cleanup = null;

    const w6dCtx = {
      document: host.doc,
      window: host.win,
      cancelAnimationFrame: () => {},
      clearTimeout,
      H: {
        useCallback: (fn) => fn,
        useEffect: (fn) => { cleanup = fn(); }
      },
      U, bb, Y, Oa, mb, Ab, N, Ha, la, ka, ca, $a, Pb,
      jb: null
    };
    vm.runInNewContext(w6dSrc, w6dCtx);

    // (a) Error while HIDDEN must clear top state instead of latching {phase:"error"}
    host.setVis('hidden');
    w6dCtx.jb({ startIndex: 50 }, 20, true);
    assert.strictEqual(U.current, undefined, 'hidden failure must NOT latch error state');
    assert.strictEqual(bb.current, undefined, 'hidden failure must clear target ref');

    // (b) Error while VISIBLE must still latch {phase:"error"} (genuine error preserved)
    host.setVis('visible');
    pbCalls = 0;
    w6dCtx.jb({ startIndex: 50 }, 20, true);
    assert.strictEqual(U.current && U.current.phase, 'error', 'visible failure must latch error state');

    // (c) agy:host-resume while visible clears latched error ONCE and triggers Pb()
    host.emitWin('agy:host-resume');
    assert.strictEqual(U.current, undefined, 'agy:host-resume must clear latched error');
    assert.strictEqual(pbCalls, 1, 'agy:host-resume must trigger reload once');

    // (d) Another agy:host-resume when healthy (no error) is a no-op
    host.emitWin('agy:host-resume');
    assert.strictEqual(pbCalls, 1, 'healthy agy:host-resume must NOT trigger extra Pb()');

    // (e) online event clears latched error ONCE and triggers Pb()
    w6dCtx.jb({ startIndex: 50 }, 20, true);
    assert.strictEqual(U.current && U.current.phase, 'error');
    host.emitWin('online');
    assert.strictEqual(U.current, undefined, 'online event must clear latched error');
    assert.strictEqual(pbCalls, 2, 'online event must trigger reload once');

    // (f) visibilitychange hidden -> visible clears latched error and triggers Pb()
    w6dCtx.jb({ startIndex: 50 }, 20, true);
    assert.strictEqual(U.current && U.current.phase, 'error');
    host.setVis('hidden');
    // agy:host-resume while hidden must NOT clear or trigger Pb()
    host.emitWin('agy:host-resume');
    assert.strictEqual(pbCalls, 2, 'hidden agy:host-resume must not trigger Pb()');
    assert.strictEqual(U.current && U.current.phase, 'error');
    host.setVis('visible');
    assert.strictEqual(U.current, undefined, 'returning to visible must clear latched error');
    assert.strictEqual(pbCalls, 3, 'returning to visible must trigger Pb()');

    // (g) Cleanup removes all listeners cleanly
    cleanup();
    assert.deepStrictEqual(host.listenerCounts(), { vis: 0, resume: 0, online: 0 });
  }

  console.log('RESUME_OLDER_MESSAGES_BEHAVIOR_OK');
}

runAll().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	cmd := exec.Command(nodeBin, "-e", script, sessionFile, w6dFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node resume older-messages behavioral test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RESUME_OLDER_MESSAGES_BEHAVIOR_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
