#!/usr/bin/env node
/**
 * Zero-dependency headless Chromium UI smoke check for Paragrav's built web/ workbench.
 * Captures Desktop (1440x900) and Mobile (390x844) screenshots and checks DOM health.
 *
 * Usage:
 *   node .github/scripts/ui_smoke_check.mjs [webDir] [outDir]
 */
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFile, execFileSync } from 'node:child_process';

const webDir = path.resolve(process.argv[2] || 'web');
const outDir = path.resolve(process.argv[3] || 'ui-smoke-report');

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

function startStaticServer(rootDir) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      try {
        const reqUrl = new URL(req.url || '/', 'http://127.0.0.1');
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
      resolve({ server, port: addr.port });
    });
  });
}

function runChrome(chromeBin, args) {
  const env = { ...process.env };
  delete env.DBUS_SESSION_BUS_ADDRESS;
  return new Promise((resolve, reject) => {
    execFile(
      chromeBin,
      args,
      {
        encoding: 'utf8',
        timeout: 90000,
        maxBuffer: 16 * 1024 * 1024,
        env,
      },
      (err, stdout, stderr) => {
        if (err) {
          const errText = String(stderr || '').trim();
          if (errText) {
            err.message = `${err.message}\n[chrome stderr] ${errText.slice(0, 600)}`;
          }
          reject(err);
          return;
        }
        resolve(stdout);
      }
    );
  });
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

  const { server, port } = await startStaticServer(webDir);
  const url = `http://127.0.0.1:${port}/index.html`;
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
  const baseFlags = [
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
    '--virtual-time-budget=5000',
  ];

  try {
    for (const vp of viewports) {
      const vpFlag = `--window-size=${vp.width},${vp.height}`;

      await runChrome(chromeBin, [
        ...baseFlags,
        vpFlag,
        `--screenshot=${vp.screenshot}`,
        url,
      ]);

      const stat = fs.existsSync(vp.screenshot) ? fs.statSync(vp.screenshot) : null;
      const screenshotOk = Boolean(stat && stat.size > 1024);

      const dom = await runChrome(chromeBin, [
        ...baseFlags,
        vpFlag,
        '--dump-dom',
        url,
      ]);

      const bodyMatch = dom.match(/<body[^>]*>([\s\S]*?)<\/body>/i);
      const bodyRaw = bodyMatch ? bodyMatch[1].trim() : '';
      const bodyLen = bodyRaw.length;
      const hasRoot = /<div[^>]+id=["']?(root|app)["']?/i.test(dom) || bodyLen > 100;
      const bodyText = bodyRaw.replace(/<script[\s\S]*?<\/script>/gi, ' ').replace(/<style[\s\S]*?<\/style>/gi, ' ').replace(/<[^>]+>/g, ' ');
      const fatalMatch = bodyText.match(/Something went wrong!|ReferenceError:|TypeError:|is not a function|is not defined/i);
      const hasFatalError = Boolean(fatalMatch);
      const ok = screenshotOk && hasRoot && !hasFatalError;

      report.checks.push({
        viewport: vp.name,
        size: `${vp.width}x${vp.height}`,
        screenshot: path.basename(vp.screenshot),
        screenshot_bytes: stat ? stat.size : 0,
        body_chars: bodyLen,
        fatal_error: fatalMatch ? fatalMatch[0] : null,
        ok,
      });

      if (!ok) {
        report.ok = false;
      }
      console.log(
        `[ui-smoke] ${vp.name} (${vp.width}x${vp.height}): ok=${ok} screenshot=${stat ? stat.size : 0}B body=${bodyLen} chars`
      );
    }
  } finally {
    if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
    server.close();
    fs.rmSync(userDataDir, { recursive: true, force: true });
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
