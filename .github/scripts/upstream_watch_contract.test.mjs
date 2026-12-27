#!/usr/bin/env node
/**
 * Contract checks for upstream-watch.yml:
 * evaluation stays read-only, and nothing merges or publishes without a person.
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const workflow = fs.readFileSync(path.join(repoRoot, '.github', 'workflows', 'upstream-watch.yml'), 'utf8');

function assert(cond, message) {
  if (!cond) throw new Error(message);
}

assert(!/gh pr merge/.test(workflow), 'upstream-watch.yml must not merge pull requests');
assert(!/gh workflow run/.test(workflow), 'upstream-watch.yml must not dispatch a release workflow');
assert(!/auto_prerelease/.test(workflow), 'upstream-watch.yml must not offer automatic pre-release publishing');
assert(!/actions:\s*write/.test(workflow), 'upstream-watch.yml must not grant actions: write');

const evaluateBlock = workflow.split(/^  evaluate:/m)[1]?.split(/^  [a-z0-9-]+:/m)[0] || '';
assert(evaluateBlock.includes('contents: read'), 'evaluate job must keep contents: read');
assert(!/contents:\s*write/.test(evaluateBlock), 'evaluate job must not have contents: write');
assert(!/pull-requests:\s*write/.test(evaluateBlock), 'evaluate job must not have pull-requests: write');
assert(!/issues:\s*write/.test(evaluateBlock), 'evaluate job must not have issues: write');
assert(evaluateBlock.includes('agy-build upstream evaluate'), 'evaluate job must run upstream evaluation');

const openPrBlock = workflow.split(/^  open-pr:/m)[1]?.split(/^  [a-z0-9-]+:/m)[0] || '';
assert(openPrBlock.includes('pull-requests: write'), 'open-pr job must be the writer of pull requests');
assert(!openPrBlock.includes('agy-build upstream evaluate'), 'open-pr job must not run upstream evaluation');
assert(!openPrBlock.includes('ui_smoke_check.mjs'), 'open-pr job must not execute the patched UI');
assert(openPrBlock.includes('pr create --base main'), 'open-pr job must open a PR against main');

assert(workflow.includes('Old SHA-256') || workflow.includes('old and new'), 'PR text must show old and new hashes');
assert(/human|person|maintainer/i.test(workflow), 'workflow must say a person has to approve the update');

console.log('[upstream-watch-contract] passed');
