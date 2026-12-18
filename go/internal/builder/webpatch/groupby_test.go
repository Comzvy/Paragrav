package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func syntheticGroupByBundle() string {
	return strings.Join([]string{
		`function a6c(a){return a?"projectsGroupByInternal":"projectsGroupBy"}function d6c(a,b){a=a6c(a);var c=(0,H.useCallback)(d=>d==="recency"?"none":d==="environment"?"project":typeof d==="string"&&["project","repo","location","status","none"].includes(d)?d:b,[b]);return uk(a,N5c,c,b)}`,
		`var iHd=()=>{var {product:a}=SK(),b=g0(),c=Md()?.core.storageService,d=a6c(a.isGoogleInternal),[f]=(0,H.useState)(()=>Lqa()?"none":b6c(c).some(hHd)?"project":"status"),g=b||f==="none"?f:"project",[h,k]=d6c(a.isGoogleInternal,g),l=(0,H.useRef)(!1);(0,H.useEffect)(()=>{b&&!l.current&&(l.current=!0,c&&!c.get(d)&&k(g))},[b,c,d,g,k]);return[h,k]};`,
		`if(h&&(k=g,c.get("sidebar_inbox_mode_default_override_v1")!=="1"))try{c.store("sidebar_inbox_mode_default_override_v1","1"),c.get("sidebar_inbox_mode")!=="true"&&c.store("sidebar_inbox_mode","true"),k=!0}catch{k=g}`,
		`{logEvent:B}=VK(),D=WJ(NJ),[E,F]=iHd(),G=g||D||E!=="repo"&&E!=="location"?E:"project",I=g0(),`,
		`aa=H.useCallback(Nb=>{B(bh.SIDEBAR_GROUP_BY_CHANGE,{extra:{groupBy:Nb,previousGroupBy:E}});F(Nb)},[F,E,B])`,
		`K=mne()??(p?M:void 0),L=a?.enabled&&!q?"status":K||b!=="repo"&&b!=="location"?b:"project";`,
		`P=[{value:"project",label:t},...(K?[{value:"repo",label:P},{value:"location",label:Q}]:[]),{value:"status",label:R},{value:"none",label:S}];`,
		`N=["project",...(t||K?["repo","location"]:[]),"status","none"];`,
	}, "\n")
}

func TestPatchGroupByPersistenceAndIdempotency(t *testing.T) {
	src := syntheticGroupByBundle()

	// Before patching, every verification check except negative check should report missing.
	preFailed := VerifyGroupByPersistence(src)
	if len(preFailed) == 0 {
		t.Fatalf("expected unpatched bundle to fail VerifyGroupByPersistence")
	}

	patched, mod := PatchGroupByPersistence(src)
	if !mod {
		t.Fatalf("PatchGroupByPersistence reported modified=false on unpatched bundle")
	}
	if failed := VerifyGroupByPersistence(patched); len(failed) > 0 {
		t.Fatalf("VerifyGroupByPersistence failed after patching: %v\npatched:\n%s", failed, patched)
	}

	// Idempotent re-run must not modify content or duplicate markers.
	patched2, mod2 := PatchGroupByPersistence(patched)
	if mod2 || patched2 != patched {
		t.Fatalf("PatchGroupByPersistence must be idempotent")
	}
	if cnt := strings.Count(patched, "__agGroupByPersistPatch"); cnt != 1 {
		t.Fatalf("expected exactly 1 __agGroupByPersistPatch marker, got %d", cnt)
	}

	// PatchRemoteProjectsStartup must also invoke PatchGroupByPersistence cleanly
	// even if __agRemoteStartupPatch was already present.
	withRemoteMarker := "/*__agRemoteStartupPatch*/\n" + src
	viaStartup, modStartup := PatchRemoteProjectsStartup(withRemoteMarker)
	if !modStartup {
		t.Fatalf("PatchRemoteProjectsStartup should apply PatchGroupByPersistence even when remote startup marker exists")
	}
	if failed := VerifyGroupByPersistence(viaStartup); len(failed) > 0 {
		t.Fatalf("VerifyGroupByPersistence failed via PatchRemoteProjectsStartup: %v", failed)
	}
	if _, modStartup2 := PatchRemoteProjectsStartup(viaStartup); modStartup2 {
		t.Fatalf("PatchRemoteProjectsStartup second pass must be idempotent")
	}
}

func TestPatchGroupByPersistenceAgainstRealMainJS(t *testing.T) {
	// Resolve web/main.js relative to go/internal/builder/webpatch.
	mainPath := filepath.Join("..", "..", "..", "..", "web", "main.js")
	raw, err := os.ReadFile(mainPath)
	if err != nil {
		t.Skipf("web/main.js not found at %s: %v", mainPath, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")

	patched, mod := PatchGroupByPersistence(content)
	if !mod {
		t.Fatalf("PatchGroupByPersistence did not modify web/main.js")
	}
	if failed := VerifyGroupByPersistence(patched); len(failed) > 0 {
		t.Fatalf("VerifyGroupByPersistence failed on real web/main.js: %v", failed)
	}
	if _, mod2 := PatchGroupByPersistence(patched); mod2 {
		t.Fatalf("PatchGroupByPersistence on real web/main.js must be idempotent")
	}
}

func TestGroupByPersistenceBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	patched, mod := PatchGroupByPersistence(syntheticGroupByBundle())
	if !mod {
		t.Fatalf("PatchGroupByPersistence did not patch synthetic bundle")
	}

	// Extract the exact patched a6c + helper + d6c + iHd block emitted by PatchGroupByPersistence.
	a6cIdx := strings.Index(patched, "function a6c(a)")
	ihdEnd := strings.Index(patched, "return d6c(a.isGoogleInternal,g)};")
	if a6cIdx < 0 || ihdEnd < 0 {
		t.Fatalf("failed to locate patched helper/iHd snippet")
	}
	emittedCode := patched[a6cIdx : ihdEnd+len("return d6c(a.isGoogleInternal,g)};")]

	// Also extract the patched Ied and fje/Rhe/Xge snippets to assert their runtime semantics.
	lines := strings.Split(patched, "\n")
	iedLine := lines[2]
	fjeGLine := lines[3]
	fjeAaLine := lines[4]
	rheLLine := lines[5]
	rhePLine := lines[6]
	xgeNLine := lines[7]

	harness := `
"use strict";
const assert = require("assert");

// Minimal deterministic React hooks + storageService + multi-port localStorage + shared host cookie harness.
function makeCookieJar() {
  const jar = new Map();
  return {
    get cookie() {
      return Array.from(jar.entries()).map(([k, v]) => k + "=" + v).join("; ");
    },
    set cookie(str) {
      const first = String(str).split(";")[0];
      const eq = first.indexOf("=");
      if (eq > 0) jar.set(first.slice(0, eq).trim(), first.slice(eq + 1).trim());
    },
    clear() { jar.clear(); },
    raw: jar,
  };
}

function makeLocalStorage() {
  const m = new Map();
  return {
    getItem(k) { return m.has(k) ? m.get(k) : null; },
    setItem(k, v) { m.set(k, String(v)); },
    removeItem(k) { m.delete(k); },
    clear() { m.clear(); },
    _map: m,
  };
}

function makeStorageService(ls) {
  const listeners = new Set();
  return {
    get(k, def) { const v = ls.getItem(k); return v === null ? def : v; },
    store(k, v) { ls.setItem(k, v); for (const l of listeners) l({ [k]: v }); },
    remove(k) { ls.removeItem(k); for (const l of listeners) l({ [k]: null }); },
    onDidChange(l) { listeners.add(l); return () => listeners.delete(l); },
  };
}

// Minimal React hook runtime supporting multiple mounts & re-renders + effects + microtasks.
function createRuntime({ ls, cookieJar, isGoogleInternal = false, defaultGroupByNone = false, sidebarRedesign = false, cloudEnabled = false, storageService = null }) {
  global.window = { localStorage: ls };
  global.document = cookieJar;
  global.location = { protocol: "https:" };

  const svc = storageService || makeStorageService(ls);
  let state = { sidebarRedesign, cloudEnabled, defaultGroupByNone, isGoogleInternal };

  // Component hook slots for a single mounted component instance
  function mountComponent(renderFn) {
    const slots = [];
    const effects = [];
    let idx = 0;
    let lastOut = null;

    global.H = {
      useState(init) {
        const i = idx++;
        if (!(i in slots)) slots[i] = typeof init === "function" ? init() : init;
        const set = (v) => {
          slots[i] = typeof v === "function" ? v(slots[i]) : v;
        };
        return [slots[i], set];
      },
      useRef(init) {
        const i = idx++;
        if (!(i in slots)) slots[i] = { current: init };
        return slots[i];
      },
      useCallback(fn, deps) {
        const i = idx++;
        const prev = slots[i];
        if (!prev || !deps || prev.deps.length !== deps.length || prev.deps.some((d, j) => !Object.is(d, deps[j]))) {
          slots[i] = { fn, deps: deps ? [...deps] : [] };
        }
        return slots[i].fn;
      },
      useEffect(fn, deps) {
        const i = idx++;
        const prev = slots[i];
        const changed = !prev || !deps || prev.deps.length !== deps.length || prev.deps.some((d, j) => !Object.is(d, deps[j]));
        if (changed) {
          effects.push(() => {
            if (prev && typeof prev.cleanup === "function") prev.cleanup();
            const cleanup = fn();
            slots[i] = { deps: deps ? [...deps] : [], cleanup };
          });
        }
      },
      useLayoutEffect(fn, deps) {
        this.useEffect(fn, deps);
      },
    };

    global.SK = () => ({ product: { isGoogleInternal: state.isGoogleInternal } });
    global.g0 = () => state.sidebarRedesign;
    global.Lqa = () => state.defaultGroupByNone;
    global.Md = () => ({ core: { storageService: svc } });
    global.N5c = (a) => a;
    global.tk = (a) => { const r = H.useRef(a); r.current = a; return r; };

    // Exact upstream uk() implementation
    global.uk = function uk(a, b, c, d, f) {
      var g = f?.enabled ?? true;
      var h = Md().core.storageService;
      var k = tk(b), l = tk(c), m = tk(d);
      var mra = (h0, k0, c0, d0, g0) => {
        if (!g0) return d0;
        var v0 = h0.get(k0);
        return v0 === undefined || v0 === null ? d0 : c0(v0);
      };
      var [n, p] = H.useState(() => mra(h, a, c, d, g));
      var [q, r] = H.useState({ key: a, enabled: g });
      var t = H.useRef(n), u = H.useRef({ key: a, enabled: g });
      var cur = n;
      if (q.key !== a || q.enabled !== g) { cur = mra(h, a, c, d, g); r({ key: a, enabled: g }); p(cur); }
      var v = tk(cur);
      H.useLayoutEffect(() => {
        if (u.current.key !== a || u.current.enabled !== g) { u.current = { key: a, enabled: g }; t.current = v.current; }
      }, [a, g, v]);
      var x = H.useRef(false);
      H.useEffect(() => {
        if (g) return h.onDidChange((y) => {
          if (Object.hasOwn(y, a) && !x.current) {
            var val = y[a];
            if (val === undefined || val === null) { t.current = m.current; p(m.current); }
            else { var z = l.current(val); t.current = z; p(z); }
          }
        });
      }, [g, a, h, l, m]);
      var setter = H.useCallback((y) => {
        if (!g) return;
        var z = typeof y === "function" ? y(t.current) : y === undefined ? m.current : y;
        if (typeof y === "function" && Object.is(z, t.current)) return;
        t.current = z;
        p(z);
        queueMicrotask(() => {
          x.current = true;
          try { y === undefined ? h.remove(a) : h.store(a, k.current(z)); } finally { x.current = false; }
        });
      }, [g, a, h, v, m, k]);
      return [cur, setter];
    };

    function render() {
      idx = 0;
      effects.length = 0;
      lastOut = renderFn();
      while (effects.length > 0) {
        const eff = effects.shift();
        eff();
      }
      return lastOut;
    }

    return { render, get svc() { return svc; } };
  }

  // Evaluate emitted patched code in this scope
  const mod = new Function(` + strconv.Quote(emittedCode+"\nreturn { _agGBNorm, _agGBRead, _agGBWrite, a6c, d6c, iHd };") + `)();
  return { state, svc, mountComponent, ...mod };
}

(async () => {
  const cookieJar = makeCookieJar();

  // --- Scenario 1: Fresh install -> deterministic default, unaffected by async Mendel sidebarRedesign flip ---
  const port45257 = makeLocalStorage();
  const rt1 = createRuntime({ ls: port45257, cookieJar, sidebarRedesign: false });
  const c1 = rt1.mountComponent(() => rt1.iHd());
  let [gb, setGb] = c1.render();
  assert.strictEqual(gb, "project", "Fresh install default must be deterministic 'project'");

  // Mendel asynchronously flips enable-sidebar-redesign to true and user collapses a project folder
  rt1.state.sidebarRedesign = true;
  port45257.setItem("sidebar_collapsed_sections", JSON.stringify(["proj-123"]));
  [gb, setGb] = c1.render();
  assert.strictEqual(gb, "project", "Mendel sidebarRedesign flip + collapsed sections must NOT flip Group By");
  assert.strictEqual(port45257.getItem("projectsGroupBy"), null, "No unsolicited storage write on Mendel flip");

  // --- Scenario 2: User picks all 5 valid modes; every mode persists synchronously ---
  for (const mode of ["status", "repo", "location", "none", "project", "location"]) {
    setGb(mode);
    // Must be persisted synchronously BEFORE even awaiting microtasks!
    assert.strictEqual(port45257.getItem("projectsGroupBy"), mode, "localStorage must update synchronously for " + mode);
    assert.ok(cookieJar.cookie.includes("pg_groupby_projectsGroupBy="), "cookie must update synchronously for " + mode);
    await Promise.resolve();
    [gb, setGb] = c1.render();
    assert.strictEqual(gb, mode, "React state must hold " + mode);
  }

  // Invalid values must be ignored and never corrupt stored Group By ("location")
  setGb("garbage-value");
  await Promise.resolve();
  [gb, setGb] = c1.render();
  assert.strictEqual(gb, "location", "Invalid value must be ignored");

  // --- Scenario 3: Core restarts on ephemeral fallback port 49123 (completely empty localStorage!) ---
  const port49123 = makeLocalStorage();
  assert.strictEqual(port49123.getItem("projectsGroupBy"), null);
  const rt2 = createRuntime({ ls: port49123, cookieJar, sidebarRedesign: true });
  const c2 = rt2.mountComponent(() => rt2.iHd());
  let [gb2, setGb2] = c2.render();
  assert.strictEqual(gb2, "location", "Fallback port with empty localStorage MUST hydrate 'location' from host cookie on Frame 0");
  assert.strictEqual(port49123.getItem("projectsGroupBy"), "location", "Fallback port localStorage must be hydrated immediately");

  // --- Scenario 4: User changes Group By on fallback port 49123 -> 'status', then returns to old port 45257 ---
  setGb2("status");
  await Promise.resolve();
  [gb2, setGb2] = c2.render();
  assert.strictEqual(gb2, "status");
  // Old port 45257 STILL has stale 'location' from earlier session!
  assert.strictEqual(port45257.getItem("projectsGroupBy"), "location");

  const rt3 = createRuntime({ ls: port45257, cookieJar, sidebarRedesign: true });
  const c3 = rt3.mountComponent(() => rt3.iHd());
  let [gb3, setGb3] = c3.render();
  assert.strictEqual(gb3, "status", "Returning to port 45257 must pick NEWER 'status' from cookie via monotonic timestamp");
  assert.strictEqual(port45257.getItem("projectsGroupBy"), "status", "Port 45257 stale localStorage must be updated to 'status'");

  // --- Scenario 5: Device clock jumps backwards by 1 hour; new user choice MUST still win ---
  const realNow = Date.now;
  try {
    Date.now = () => realNow() - 3600_000;
    setGb3("none");
    await Promise.resolve();
    [gb3, setGb3] = c3.render();
    assert.strictEqual(gb3, "none", "User choice under backwards clock jump must still win");
    const rt3b = createRuntime({ ls: makeLocalStorage(), cookieJar });
    const [gb3b] = rt3b.mountComponent(() => rt3b.iHd()).render();
    assert.strictEqual(gb3b, "none", "Backwards-clock choice must survive port switch");
  } finally {
    Date.now = realNow;
  }

  // --- Scenario 6: Legacy upgrade (existing localStorage["projectsGroupBy"] = "repo", no cookie yet) ---
  const legacyJar = makeCookieJar();
  const legacyLs = makeLocalStorage();
  legacyLs.setItem("projectsGroupBy", "repo");
  const rtLegacy = createRuntime({ ls: legacyLs, cookieJar: legacyJar });
  const [gbLeg] = rtLegacy.mountComponent(() => rtLegacy.iHd()).render();
  assert.strictEqual(gbLeg, "repo", "Legacy user preference must be preserved");
  assert.ok(legacyJar.cookie.includes("pg_groupby_projectsGroupBy=repo"), "Legacy preference must be mirrored to port-independent cookie");
  // Now survive a port fallback immediately without user having to re-save!
  const rtLegFallback = createRuntime({ ls: makeLocalStorage(), cookieJar: legacyJar });
  const [gbLegFb] = rtLegFallback.mountComponent(() => rtLegFallback.iHd()).render();
  assert.strictEqual(gbLegFb, "repo", "Legacy migrated preference must survive subsequent port fallback");

  // --- Scenario 7: External localStorage wipe on single origin -> cookie recovers saved choice ---
  port45257.clear();
  const rtRecovered = createRuntime({ ls: port45257, cookieJar });
  const [gbRec] = rtRecovered.mountComponent(() => rtRecovered.iHd()).render();
  assert.strictEqual(gbRec, "none", "Cookie must recover saved Group By if origin localStorage is cleared");

  // --- Scenario 8: Verify Ied(), fje(), Rhe(), Xge() patched expressions directly ---
  // 8a. Ied() must NOT write sidebar_inbox_mode="true"
  const iedStore = makeStorageService(makeLocalStorage());
  new Function("h", "k", "g", "c", ` + strconv.Quote(iedLine) + `)(true, false, false, iedStore);
  assert.strictEqual(iedStore.get("sidebar_inbox_mode_default_override_v1"), "1");
  assert.strictEqual(iedStore.get("sidebar_inbox_mode"), undefined, "Ied() must NOT auto-enable sidebar_inbox_mode");

  // 8b. fje() must preserve "repo" and "location" when cloudEnabled (g) is false and D is undefined
  const fjeCheck = new Function("VK", "WJ", "NJ", "iHd", "g", "g0", ` + strconv.Quote("var "+strings.TrimSuffix(fjeGLine, ",")+"; return G;") + `);
  assert.strictEqual(fjeCheck(() => ({ logEvent() {} }), () => undefined, null, () => ["repo", () => {}], false, () => true), "repo");
  assert.strictEqual(fjeCheck(() => ({ logEvent() {} }), () => undefined, null, () => ["location", () => {}], false, () => true), "location");

  // 8c. fje() setGroupBy (aa) must persist F(Nb) even when telemetry B() throws
  let persistedInAa = null;
  const fjeAaFn = new Function("H", "B", "bh", "E", "F", ` + strconv.Quote("var "+fjeAaLine+"; return aa;") + `)(
    { useCallback: (fn) => fn },
    () => { throw new Error("telemetry failed"); },
    { SIDEBAR_GROUP_BY_CHANGE: "evt" },
    "project",
    (v) => { persistedInAa = v; }
  );
  fjeAaFn("status");
  assert.strictEqual(persistedInAa, "status", "setGroupBy must persist even if telemetry throws");

  // 8d. Rhe() must NOT downgrade "repo"/"location" when showEnvironmentOptions (p) is false, and must keep all 5 options
  const rheEval = new Function("mne", "p", "M", "a", "q", "b", "t", "P", "Q", "R", "S", ` + strconv.Quote("var "+rheLLine+" "+rhePLine+" return { L, P };") + `);
  const rheResLoc = rheEval(() => undefined, false, [], undefined, false, "location", "Project", "Repo", "Environment", "Status", "None");
  assert.strictEqual(rheResLoc.L, "location", "Rhe() L must keep 'location' when cloudEnabled=false");
  assert.deepStrictEqual(rheResLoc.P.map(x => x.value), ["project", "repo", "location", "status", "none"]);

  // 8e. Xge() must keep all 5 options when t=false and K=undefined
  const xgeEval = new Function("t", "K", ` + strconv.Quote("var "+xgeNLine+" return N;") + `);
  assert.deepStrictEqual(xgeEval(false, undefined), ["project", "repo", "location", "status", "none"]);

  console.log("ALL_GROUPBY_NODE_ASSERTIONS_PASSED");
})().catch((err) => { console.error(err); process.exit(1); });
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node.js behavioral Group By persistence test failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_GROUPBY_NODE_ASSERTIONS_PASSED") {
		t.Fatalf("unexpected node test output: %s", string(out))
	}
}
