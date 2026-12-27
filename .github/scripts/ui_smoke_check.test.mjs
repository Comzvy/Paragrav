#!/usr/bin/env node
/**
 * Regression tests for the UI smoke check.
 * Broken fixtures must fail; a minimal rendered page must pass.
 */
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const script = path.join(path.dirname(fileURLToPath(import.meta.url)), 'ui_smoke_check.mjs');

function writeFixture(dir, html) {
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'index.html'), html);
}

function runSmoke(webDir, outDir) {
  return spawnSync(process.execPath, [script, webDir, outDir], {
    encoding: 'utf8',
    timeout: 60000,
  });
}

function readReport(outDir) {
  return JSON.parse(fs.readFileSync(path.join(outDir, 'ui-smoke.json'), 'utf8'));
}

function assert(cond, message) {
  if (!cond) throw new Error(message);
}

const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ui-smoke-test-'));
const cases = [];

try {
  const blankDir = path.join(root, 'blank');
  writeFixture(blankDir, `<!doctype html><html><head><style>html,body,#root{margin:0;width:100%;height:100%;background:#fbf9f7}</style></head><body><div id="root"></div></body></html>`);
  const blankOut = path.join(root, 'blank-out');
  const blankRun = runSmoke(blankDir, blankOut);
  const blankReport = readReport(blankOut);
  assert(blankRun.status !== 0, 'blank page must fail the smoke check');
  assert(blankReport.ok === false, 'blank page report must be ok=false');
  assert(blankReport.checks.every((c) => c.ok === false), 'blank page viewports must fail');
  cases.push('blank');

  const colourDir = path.join(root, 'single-colour');
  writeFixture(colourDir, `<!doctype html><html><head><style>html,body{margin:0;background:#224466;color:#224466}</style></head><body><div id="root"><p>Hidden same colour text for length</p></div></body></html>`);
  const colourOut = path.join(root, 'single-colour-out');
  const colourRun = runSmoke(colourDir, colourOut);
  const colourReport = readReport(colourOut);
  assert(colourRun.status !== 0, 'single-colour page must fail the smoke check');
  assert(colourReport.checks.some((c) => (c.reasons || []).includes('single-colour') || c.unique_colours <= 1), 'single-colour page must be rejected for colour');
  cases.push('single-colour');

  const errorDir = path.join(root, 'page-error');
  writeFixture(errorDir, `<!doctype html><html><body><div id="root"><p>Visible rendered copy</p></div><script>throw new Error('smoke-boom');</script></body></html>`);
  const errorOut = path.join(root, 'page-error-out');
  const errorRun = runSmoke(errorDir, errorOut);
  const errorReport = readReport(errorOut);
  assert(errorRun.status !== 0, 'page error must fail the smoke check');
  assert(errorReport.checks.some((c) => (c.page_errors || []).some((e) => /smoke-boom/.test(e))), 'page error must be recorded');
  cases.push('page-error');

  const missingDir = path.join(root, 'missing-script');
  writeFixture(missingDir, `<!doctype html><html><body><div id="root"><p>Visible rendered copy</p></div><script src="./generated/main.js"></script></body></html>`);
  const missingOut = path.join(root, 'missing-script-out');
  const missingRun = runSmoke(missingDir, missingOut);
  const missingReport = readReport(missingOut);
  assert(missingRun.status !== 0, 'missing script must fail the smoke check');
  assert(missingReport.ok === false, 'missing script report must be ok=false');
  cases.push('missing-script');

  const goodDir = path.join(root, 'good');
  writeFixture(goodDir, `<!doctype html><html><head><style>body{margin:0;background:#f4f7fb;color:#102030;font:20px sans-serif}button{background:#2b6cff;color:#fff;border:0;padding:12px 18px}</style></head><body><div id="root"><h1>Paragrav smoke fixture</h1><button type="button">Continue</button></div></body></html>`);
  const goodOut = path.join(root, 'good-out');
  const goodRun = runSmoke(goodDir, goodOut);
  const goodReport = readReport(goodOut);
  assert(goodRun.status === 0, `good fixture must pass, stderr=${goodRun.stderr}\nstdout=${goodRun.stdout}`);
  assert(goodReport.ok === true, 'good fixture report must be ok=true');
  assert(goodReport.checks.every((c) => c.ok && c.unique_colours > 1 && c.root_children > 0), 'good fixture viewports must render');
  cases.push('good-fixture');

  console.log(`[ui-smoke-test] passed: ${cases.join(', ')}`);
} finally {
  fs.rmSync(root, { recursive: true, force: true });
}
