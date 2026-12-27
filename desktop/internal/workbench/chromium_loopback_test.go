package workbench

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"paragrav-desktop/internal/config"
)

func TestChromiumSidecarPreviewAndOpenCode(t *testing.T) {
	chromeBin := lookChrome()
	nodeBin, nodeErr := exec.LookPath("node")
	if chromeBin == "" || nodeErr != nil {
		t.Skip("Chromium/Chrome and node are required for the loopback preview check")
	}

	webDir, err := filepath.Abs(filepath.Join("..", "..", "..", "web"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(webDir, "opencode", "index.html")); err != nil {
		t.Skipf("web/opencode missing: %v", err)
	}

	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "preview-token" && r.Header.Get("X-Sidecar-Token") != "preview-token" {
			http.Error(w, "missing sidecar token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body><h1 id="ok">sidecar-preview-ok</h1></body></html>`))
	}))
	defer sidecar.Close()
	scURL, _ := url.Parse(sidecar.URL)
	scPort, _ := strconv.Atoi(scURL.Port())

	srv, err := New(Options{
		Port:            0,
		WebDir:          webDir,
		ForceStandalone: true,
		Tokens:          &config.SessionTokens{BridgeToken: "chrome-bridge-token", CSRFToken: "chrome-csrf"},
		Bridge:          &fakeBridge{token: "chrome-bridge-token"},
		Events:          newFakeEventHub(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop(context.Background())

	script := `
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import assert from 'node:assert';
import { spawn } from 'node:child_process';

const [chromeBin, startUrl, sidecarUrl, openCodeUrl, bareUrl] = process.argv.slice(2);
const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'paragrav-loopback-e2e-'));
const debugPort = await new Promise((resolve) => {
  const srv = net.createServer();
  srv.listen(0, '127.0.0.1', () => {
    const p = srv.address().port;
    srv.close(() => resolve(p));
  });
});
const chrome = spawn(chromeBin, [
  '--headless=new', '--disable-gpu', '--no-sandbox', '--no-first-run', '--no-default-browser-check',
  '--remote-allow-origins=*', '--user-data-dir=' + userDataDir, '--remote-debugging-port=' + debugPort,
  'about:blank'
], { stdio: 'ignore' });

let ws;
try {
  let target = null;
  for (let i = 0; i < 80; i++) {
    try {
      const list = await (await fetch('http://127.0.0.1:' + debugPort + '/json/list')).json();
      target = list.find(t => t.type === 'page');
      if (target) break;
    } catch {}
    await new Promise(r => setTimeout(r, 100));
  }
  assert.ok(target, 'Chromium CDP page target did not start');
  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise(r => ws.addEventListener('open', r, { once: true }));
  let nextId = 1;
  const pending = new Map();
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const p = pending.get(msg.id); pending.delete(msg.id);
      if (msg.error) p.reject(new Error(JSON.stringify(msg.error))); else p.resolve(msg.result);
    }
  });
  const cdp = (method, params = {}) => new Promise((resolve, reject) => {
    const id = nextId++; pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (expression) => {
    const res = await cdp('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (res.exceptionDetails) throw new Error(res.exceptionDetails.text || 'evaluate failed');
    return res.result.value;
  };

  await cdp('Page.enable');
  await cdp('Runtime.enable');

  await cdp('Page.navigate', { url: bareUrl });
  await new Promise(r => setTimeout(r, 400));
  const bare = await evaluate('document.body ? document.body.innerText : ""');
  assert.ok(!String(bare).includes('chrome-bridge-token'), 'unauthenticated page leaked bridge token');

  await cdp('Page.navigate', { url: startUrl });
  let ready = false;
  for (let i = 0; i < 40; i++) {
    await new Promise(r => setTimeout(r, 150));
    ready = await evaluate('typeof window.__agRewriteSidecarUrl === "function" && typeof window.__AG_NATIVE_BRIDGE_TOKEN__ === "string"');
    if (ready) break;
  }
  assert.ok(ready, 'standalone workbench did not boot desktop bridge');

  const preview = await evaluate(` + "`" + `(async () => {
    const rewritten = window.__agRewriteSidecarUrl(${JSON.stringify(sidecarUrl)});
    const resp = await fetch(rewritten);
    const text = await resp.text();
    const iframe = document.createElement('iframe');
    iframe.id = 'sidecar-preview';
    const loaded = new Promise((resolve) => { iframe.onload = () => resolve(true); iframe.onerror = () => resolve(false); });
    iframe.src = rewritten;
    document.body.appendChild(iframe);
    const iframeLoaded = await Promise.race([loaded, new Promise(r => setTimeout(() => r(false), 8000))]);
    return JSON.stringify({ rewritten, status: resp.status, text, iframeLoaded, csp: resp.headers.get('content-security-policy') || '' });
  })()` + "`" + `);
  const previewState = JSON.parse(preview);
  assert.ok(String(previewState.rewritten).includes('/__paragrav_sidecar/'), 'sidecar URL was not rewritten: ' + previewState.rewritten);
  assert.ok(String(previewState.rewritten).includes('ag_wb='), 'sidecar URL missing per-port secret: ' + previewState.rewritten);
  assert.strictEqual(previewState.status, 200, 'sidecar preview fetch failed: ' + preview);
  assert.ok(String(previewState.text).includes('sidecar-preview-ok'), 'sidecar preview did not render: ' + preview);
  assert.ok(previewState.iframeLoaded, 'sidecar iframe did not load: ' + preview);
  assert.ok(String(previewState.csp).includes('sandbox'), 'sidecar preview missing sandbox: ' + preview);

  await cdp('Page.navigate', { url: openCodeUrl });
  let ocReady = false;
  let ocState = '';
  for (let i = 0; i < 40; i++) {
    await new Promise(r => setTimeout(r, 150));
    ocState = await evaluate('JSON.stringify({href: location.href, boot: !!window.__PARAGRAV_OPENCODE_BOOT__, token: window.__AG_NATIVE_BRIDGE_TOKEN__ || "", shell: !!document.getElementById("oc-shell")})');
    const parsed = JSON.parse(ocState);
    if (parsed.boot && parsed.shell && parsed.token === 'chrome-bridge-token') { ocReady = true; break; }
  }
  assert.ok(ocReady, 'OpenCode page did not boot: ' + ocState);
  console.log('chromium-loopback-ok');
} finally {
  try { ws && ws.close(); } catch {}
  chrome.kill('SIGKILL');
}
`
	tmp := t.TempDir()
	scriptPath := filepath.Join(tmp, "loopback_e2e.mjs")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	sidecarPreviewURL := fmt.Sprintf("http://127.0.0.1:%d/?token=preview-token", scPort)
	openCodeURL := srv.WithBootSecret(srv.BaseURL() + "/__paragrav_opencode/")
	cmd := exec.CommandContext(ctx, nodeBin, scriptPath, chromeBin, srv.NativeStartURL(), sidecarPreviewURL, openCodeURL, srv.BaseURL()+"/")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium loopback check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "chromium-loopback-ok") {
		t.Fatalf("Chromium loopback check missing success marker:\n%s", string(out))
	}
}

func lookChrome() string {
	if envBin := strings.TrimSpace(os.Getenv("CHROME_BIN")); envBin != "" {
		return envBin
	}
	for _, bin := range []string{"google-chrome", "chromium", "chromium-browser", "google-chrome-stable"} {
		if p, err := exec.LookPath(bin); err == nil {
			return p
		}
	}
	return ""
}
