#!/usr/bin/env node
/**
 * Headless Chromium UI smoke check for Paragrav's built web/ workbench.
 *
 * Serves the workbench with a loopback grpc-web stub so the UI can mount,
 * waits for real #root content, fails on page errors, and rejects blank or
 * single-colour screenshots.
 *
 * Usage:
 *   node .github/scripts/ui_smoke_check.mjs [webDir] [outDir]
 */
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { spawn, execFileSync } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const webDir = path.resolve(process.argv[2] || 'web');
const outDir = path.resolve(process.argv[3] || 'ui-smoke-report');
const RENDER_TIMEOUT_MS = Number(process.env.UI_SMOKE_RENDER_TIMEOUT_MS || 20000);

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
  '.ttf': 'font/ttf',
  '.mp3': 'audio/mpeg',
  '.wasm': 'application/wasm',
};

const STUB_REPLIES = {
  GetLocalUserInfo: { email: 'smoke@example.invalid', name: 'Smoke User' },
  GetServerConfiguration: { productName: 'Paragrav' },
  GetMendelFlags: {},
  HasAuthToken: { hasAuthToken: false },
  ListProjects: { projects: [] },
  GetUserStatus: { userStatus: { email: 'smoke@example.invalid', name: 'Smoke User' } },
  GetAuthStatus: { isAuthenticated: false },
};

function findChrome() {
  const candidates = [
    process.env.CHROME_BIN,
    'google-chrome',
    'chromium',
    'chromium-browser',
  ].filter(Boolean);

  for (const bin of candidates) {
    try {
      const resolved = execFileSync('which', [bin], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (resolved) return resolved;
    } catch {
      // keep trying
    }
  }
  return null;
}

function grpcWebFrame(flag, payload) {
  const body = Buffer.isBuffer(payload) ? payload : Buffer.from(payload);
  const header = Buffer.alloc(5);
  header[0] = flag;
  header.writeUInt32BE(body.length, 1);
  return Buffer.concat([header, body]);
}

function grpcWebUnary(obj) {
  return Buffer.concat([
    grpcWebFrame(0x00, JSON.stringify(obj ?? {})),
    grpcWebFrame(0x80, 'grpc-status: 0\r\ngrpc-message: \r\n'),
  ]);
}

function isRpcPath(urlPath) {
  return urlPath.includes('/exa.') || urlPath.includes('LanguageServerService') || urlPath.includes('HostBridge');
}

function startWorkbenchServer(rootDir) {
  const openStreams = new Set();
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      try {
        const reqUrl = new URL(req.url || '/', 'http://127.0.0.1');
        if (req.method === 'POST' && isRpcPath(reqUrl.pathname)) {
          req.on('data', () => {});
          req.on('end', () => {
            const method = reqUrl.pathname.split('/').filter(Boolean).pop() || '';
            const streaming = /Subscribe|Stream/.test(method);
            if (streaming) {
              res.writeHead(200, {
                'Content-Type': 'application/grpc-web+json',
                'Cache-Control': 'no-store',
              });
              res.write(grpcWebFrame(0x00, '{}'));
              openStreams.add(res);
              req.on('close', () => {
                openStreams.delete(res);
                try { res.end(); } catch { /* already closed */ }
              });
              return;
            }
            const payload = grpcWebUnary(STUB_REPLIES[method] || {});
            res.writeHead(200, {
              'Content-Type': 'application/grpc-web+json',
              'Cache-Control': 'no-store',
            });
            res.end(payload);
          });
          return;
        }

        let relPath = decodeURIComponent(reqUrl.pathname);
        if (relPath === '/' || relPath === '') relPath = '/index.html';

        const filePath = path.resolve(rootDir, '.' + relPath);
        if (!filePath.startsWith(rootDir + path.sep) && filePath !== rootDir) {
          res.writeHead(403);
          res.end('Forbidden');
          return;
        }
        if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
          res.writeHead(404);
          res.end('Not found');
          return;
        }
        const ext = path.extname(filePath).toLowerCase();
        res.writeHead(200, {
          'Content-Type': MIME_TYPES[ext] || 'application/octet-stream',
          'Cache-Control': 'no-store',
        });
        fs.createReadStream(filePath).pipe(res);
      } catch (err) {
        res.writeHead(500);
        res.end(String(err));
      }
    });
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      resolve({
        server,
        port: addr.port,
        close() {
          for (const stream of openStreams) {
            try { stream.end(); } catch { /* ignore */ }
          }
          openStreams.clear();
          if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
          server.close();
        },
      });
    });
  });
}

function decodePngColours(filePath) {
  const data = fs.readFileSync(filePath);
  if (data.length < 8 || data[0] !== 0x89 || data.toString('ascii', 1, 4) !== 'PNG') {
    throw new Error(`not a PNG: ${filePath}`);
  }
  let offset = 8;
  let width = 0;
  let height = 0;
  let bitDepth = 0;
  let colorType = 0;
  const idat = [];
  while (offset + 8 <= data.length) {
    const length = data.readUInt32BE(offset);
    const type = data.toString('ascii', offset + 4, offset + 8);
    const chunk = data.subarray(offset + 8, offset + 8 + length);
    offset += 12 + length;
    if (type === 'IHDR') {
      width = chunk.readUInt32BE(0);
      height = chunk.readUInt32BE(4);
      bitDepth = chunk[8];
      colorType = chunk[9];
    } else if (type === 'IDAT') {
      idat.push(chunk);
    } else if (type === 'IEND') {
      break;
    }
  }
  if (bitDepth !== 8 || (colorType !== 2 && colorType !== 6)) {
    throw new Error(`unsupported PNG format depth=${bitDepth} colorType=${colorType}`);
  }
  const bpp = colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const colours = new Set();
  let src = 0;
  let prev = Buffer.alloc(stride);
  for (let y = 0; y < height; y++) {
    const filter = raw[src++];
    const row = Buffer.from(raw.subarray(src, src + stride));
    src += stride;
    if (filter === 1) {
      for (let i = 0; i < stride; i++) {
        const left = i >= bpp ? row[i - bpp] : 0;
        row[i] = (row[i] + left) & 255;
      }
    } else if (filter === 2) {
      for (let i = 0; i < stride; i++) row[i] = (row[i] + prev[i]) & 255;
    } else if (filter === 3) {
      for (let i = 0; i < stride; i++) {
        const left = i >= bpp ? row[i - bpp] : 0;
        row[i] = (row[i] + Math.floor((left + prev[i]) / 2)) & 255;
      }
    } else if (filter === 4) {
      for (let i = 0; i < stride; i++) {
        const a = i >= bpp ? row[i - bpp] : 0;
        const b = prev[i];
        const c = i >= bpp ? prev[i - bpp] : 0;
        const p = a + b - c;
        const pa = Math.abs(p - a);
        const pb = Math.abs(p - b);
        const pc = Math.abs(p - c);
        const pr = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
        row[i] = (row[i] + pr) & 255;
      }
    } else if (filter !== 0) {
      throw new Error(`unsupported PNG filter ${filter}`);
    }
    for (let i = 0; i < stride; i += bpp) {
      colours.add((row[i] << 16) | (row[i + 1] << 8) | row[i + 2]);
    }
    prev = row;
  }
  return { width, height, uniqueColours: colours.size };
}

async function connectCdp(wsUrl) {
  const ws = new WebSocket(wsUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener('open', resolve);
    ws.addEventListener('error', reject);
  });
  let nextId = 0;
  const pending = new Map();
  const events = [];
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : Buffer.from(ev.data).toString('utf8'));
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(JSON.stringify(msg.error)));
      else resolve(msg.result);
    } else if (msg.method) {
      events.push(msg);
    }
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++nextId;
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  return {
    send,
    events,
    close() {
      try { ws.close(); } catch { /* ignore */ }
    },
  };
}

async function waitForDebugPort(userDataDir, timeoutMs = 10000) {
  const portFile = path.join(userDataDir, 'DevToolsActivePort');
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (fs.existsSync(portFile)) {
      const port = fs.readFileSync(portFile, 'utf8').split('\n')[0].trim();
      if (port) return port;
    }
    await sleep(50);
  }
  throw new Error('Chromium DevTools port did not become ready');
}

function isLoopbackUrl(raw, port) {
  try {
    const u = new URL(raw);
    return (u.hostname === '127.0.0.1' || u.hostname === 'localhost') && String(u.port || '80') === String(port);
  } catch {
    return false;
  }
}

function collectPageErrors(events, port) {
  const errors = [];
  const requestUrls = new Map();
  for (const event of events) {
    if (event.method === 'Network.requestWillBeSent') {
      requestUrls.set(event.params.requestId, event.params.request?.url || '');
    }
  }
  for (const event of events) {
    if (event.method === 'Runtime.exceptionThrown') {
      const detail = event.params?.exceptionDetails || {};
      const text = detail.exception?.description || detail.text || 'uncaught exception';
      errors.push(`exception: ${String(text).split('\n')[0]}`);
    } else if (event.method === 'Runtime.consoleAPICalled' && event.params?.type === 'error') {
      const text = (event.params.args || []).map((arg) => arg.value ?? arg.description ?? '').join(' ');
      errors.push(`console.error: ${String(text).split('\n')[0]}`);
    } else if (event.method === 'Log.entryAdded') {
      const entry = event.params?.entry || {};
      if (entry.level === 'error' && entry.url && isLoopbackUrl(entry.url, port)) {
        errors.push(`log: ${entry.text}`);
      }
    } else if (event.method === 'Network.loadingFailed') {
      if (event.params?.canceled) continue;
      const failedUrl = requestUrls.get(event.params.requestId) || '';
      if (!failedUrl || !isLoopbackUrl(failedUrl, port)) continue;
      if (event.params?.type === 'Document' || event.params?.type === 'Script' || event.params?.type === 'Stylesheet') {
        errors.push(`load failed: ${event.params.errorText || 'unknown'} (${event.params.type})`);
      }
    } else if (event.method === 'Network.responseReceived') {
      const response = event.params?.response || {};
      if (response.status >= 400 && isLoopbackUrl(response.url, port)) {
        const pathname = new URL(response.url).pathname;
        if (/\.(js|mjs|css|html)$/i.test(pathname) || pathname === '/' || pathname === '/index.html') {
          errors.push(`HTTP ${response.status} ${pathname}`);
        }
      }
    }
  }
  return [...new Set(errors)];
}

async function evaluateJson(cdp, expression) {
  const result = await cdp.send('Runtime.evaluate', {
    expression,
    returnByValue: true,
    awaitPromise: true,
  });
  if (result.exceptionDetails) {
    throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text || 'evaluate failed');
  }
  return result.result?.value;
}

async function waitForRender(cdp, timeoutMs) {
  const start = Date.now();
  let last = null;
  while (Date.now() - start < timeoutMs) {
    try {
      last = await evaluateJson(cdp, `(() => {
        const root = document.getElementById('root') || document.getElementById('app');
        const text = (document.body && document.body.innerText || '').replace(/\\s+/g, ' ').trim();
        return {
          readyState: document.readyState,
          rootChildren: root ? root.children.length : 0,
          text,
          textLength: text.length,
        };
      })()`);
    } catch {
      last = last || { rootChildren: 0, text: '', textLength: 0 };
    }
    if (last && last.rootChildren > 0 && last.textLength >= 8) return last;
    await sleep(200);
  }
  return last;
}

async function launchChrome(chromeBin, userDataDir) {
  const env = { ...process.env };
  delete env.DBUS_SESSION_BUS_ADDRESS;
  const chrome = spawn(chromeBin, [
    '--headless=new',
    '--no-sandbox',
    '--disable-setuid-sandbox',
    '--disable-dev-shm-usage',
    '--disable-gpu',
    '--disable-background-networking',
    '--no-first-run',
    '--mute-audio',
    '--disable-extensions',
    '--disable-component-update',
    '--disable-crash-reporter',
    '--disable-breakpad',
    '--disable-sync',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1',
    `--user-data-dir=${userDataDir}`,
    '--remote-debugging-port=0',
    'about:blank',
  ], { stdio: ['ignore', 'ignore', 'pipe'], env });

  let stderr = '';
  chrome.stderr.on('data', (chunk) => {
    stderr += chunk.toString('utf8');
    if (stderr.length > 8000) stderr = stderr.slice(-4000);
  });

  const debugPort = await waitForDebugPort(userDataDir);
  const targets = await fetch(`http://127.0.0.1:${debugPort}/json/list`).then((r) => r.json());
  const page = targets.find((t) => t.type === 'page') || targets[0];
  if (!page?.webSocketDebuggerUrl) {
    chrome.kill('SIGKILL');
    throw new Error(`No Chromium page target available\n${stderr.slice(0, 600)}`);
  }
  const cdp = await connectCdp(page.webSocketDebuggerUrl);
  await cdp.send('Page.enable');
  await cdp.send('Runtime.enable');
  await cdp.send('Network.enable');
  await cdp.send('Log.enable');
  return { chrome, cdp, stderr: () => stderr };
}

async function stopChrome(chrome) {
  if (!chrome || chrome.killed) return;
  chrome.kill('SIGTERM');
  await sleep(200);
  if (!chrome.killed) chrome.kill('SIGKILL');
}

function rmDir(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  } catch {
    // best-effort cleanup
  }
}

async function main() {
  fs.mkdirSync(outDir, { recursive: true });

  const chromeBin = findChrome();
  if (!chromeBin) {
    throw new Error('No Chromium/Google Chrome binary found in PATH');
  }

  const indexPath = path.join(webDir, 'index.html');
  if (!fs.existsSync(indexPath)) {
    throw new Error(`Missing workbench entry file: ${indexPath}`);
  }

  const workbench = await startWorkbenchServer(webDir);
  const url = `http://127.0.0.1:${workbench.port}/?useWebSocket=false`;
  const report = {
    ok: true,
    chrome: chromeBin,
    url,
    checks: [],
  };

  const viewports = [
    { name: 'desktop', width: 1440, height: 900, screenshot: path.join(outDir, 'ui-desktop.png') },
    { name: 'mobile', width: 390, height: 844, screenshot: path.join(outDir, 'ui-mobile.png') },
  ];

  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'paragrav-ui-smoke-'));
  let chromeHandle = null;

  try {
    chromeHandle = await launchChrome(chromeBin, userDataDir);
    const { cdp } = chromeHandle;

    for (const vp of viewports) {
      cdp.events.length = 0;
      await cdp.send('Emulation.setDeviceMetricsOverride', {
        width: vp.width,
        height: vp.height,
        deviceScaleFactor: 1,
        mobile: vp.name === 'mobile',
      });
      await cdp.send('Page.navigate', { url });
      const rendered = await waitForRender(cdp, RENDER_TIMEOUT_MS);
      const pageErrors = collectPageErrors(cdp.events, workbench.port);

      const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
      fs.writeFileSync(vp.screenshot, Buffer.from(shot.data, 'base64'));
      const stat = fs.statSync(vp.screenshot);
      let colourInfo = { uniqueColours: 0, width: 0, height: 0 };
      let colourError = null;
      try {
        colourInfo = decodePngColours(vp.screenshot);
      } catch (err) {
        colourError = String(err && err.message ? err.message : err);
      }

      const rootRendered = Boolean(rendered && rendered.rootChildren > 0);
      const hasVisibleText = Boolean(rendered && rendered.textLength >= 8);
      const singleColour = colourInfo.uniqueColours <= 1;
      const blank = !rootRendered || !hasVisibleText || singleColour;
      const fatalMatch = rendered?.text
        ? rendered.text.match(/Something went wrong!|ReferenceError:|TypeError:|is not a function|is not defined/i)
        : null;
      const ok = !blank && !fatalMatch && pageErrors.length === 0 && !colourError && stat.size > 1024;

      const reasons = [];
      if (!rootRendered) reasons.push('unrendered');
      if (!hasVisibleText) reasons.push('blank');
      if (singleColour) reasons.push('single-colour');
      if (fatalMatch) reasons.push(`fatal-text:${fatalMatch[0]}`);
      if (pageErrors.length) reasons.push('page-errors');
      if (colourError) reasons.push(`png:${colourError}`);

      report.checks.push({
        viewport: vp.name,
        size: `${vp.width}x${vp.height}`,
        screenshot: path.basename(vp.screenshot),
        screenshot_bytes: stat.size,
        unique_colours: colourInfo.uniqueColours,
        root_children: rendered ? rendered.rootChildren : 0,
        visible_text: rendered ? rendered.text.slice(0, 160) : '',
        page_errors: pageErrors,
        fatal_error: fatalMatch ? fatalMatch[0] : null,
        reasons,
        ok,
      });

      if (!ok) report.ok = false;
      console.log(
        `[ui-smoke] ${vp.name} (${vp.width}x${vp.height}): ok=${ok} screenshot=${stat.size}B colours=${colourInfo.uniqueColours} root=${rendered ? rendered.rootChildren : 0} errors=${pageErrors.length}${reasons.length ? ' reasons=' + reasons.join(',') : ''}`
      );
      if (pageErrors.length) {
        for (const err of pageErrors.slice(0, 8)) console.log(`[ui-smoke]   ${err}`);
      }
    }
  } finally {
    if (chromeHandle) {
      chromeHandle.cdp.close();
      await stopChrome(chromeHandle.chrome);
    }
    workbench.close();
    rmDir(userDataDir);
  }

  fs.writeFileSync(path.join(outDir, 'ui-smoke.json'), JSON.stringify(report, null, 2) + '\n');

  if (!report.ok) {
    process.exitCode = 1;
  }
}

main().catch((err) => {
  console.error(`[ui-smoke] ERROR: ${err && err.stack ? err.stack : err}`);
  fs.mkdirSync(outDir, { recursive: true });
  fs.writeFileSync(
    path.join(outDir, 'ui-smoke.json'),
    JSON.stringify({ ok: false, error: String(err && err.message ? err.message : err) }, null, 2) + '\n'
  );
  process.exit(1);
});
