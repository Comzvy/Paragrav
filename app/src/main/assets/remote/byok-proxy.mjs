#!/usr/bin/env node
/**
 * Paragrav Remote Desktop 1-Tap Loopback Hybrid BYOK Proxy (single-file zero-dependency asset).
 *
 * Deployed automatically by Paragrav Android over paired Remote Control to
 * `<standaloneDir>/agy-remote-byok/proxy.mjs` alongside `config.json` (0600 on POSIX).
 *
 * Parity with Android CloudCodeHybridProxy.java and tools/desktop-byok-proxy:
 * - Strict loopback binding (`127.0.0.1:45269` default; non-loopback refused)
 * - `/health` JSON with `{ ok, service, version, pid, modelCount, injectedSlotCount, configHash, ... }`
 * - `/cloudcode/v1internal:fetchAvailableModels` injecting `MODEL_PLACEHOLDER_M1500..M1649`
 *   (`agy-byok::*` + `::effort=` variants) + synthetic `M1650` (`gemini-pro-orchestrator-hybrid`)
 * - OpenAI / Anthropic / native GenAI JSON + SSE streaming + tool calls + thinking/effort + auto-failover
 * - Strict Google OAuth passthrough (preserves Desktop `Authorization: Bearer ...` untouched)
 * - Automatic `config.json` live-reload on `mtimeMs`/`ctimeMs`/`size`/`ino` change without respawning Node
 * - Ignores `SIGHUP` so closing the setup terminal never kills the background proxy; clean PID/SIGINT/SIGTERM exit
 */

import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import dns from 'node:dns';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import os from 'node:os';
import path from 'node:path';
import { Readable, Transform } from 'node:stream';
import { StringDecoder } from 'node:string_decoder';
import { fileURLToPath, URL } from 'node:url';
import zlib from 'node:zlib';

// ============================================================================
// 1. Profile Store, Slot Allocation & URL/Model Helpers
// ============================================================================

export const CURRENT_SCHEMA_VERSION = 2;
export const DEFAULT_COOLDOWN_SECONDS = 300;
export const BYOK_MODEL_PREFIX = 'agy-byok::';
export const AUTO_PROFILE_ID = 'auto';
export const BYOK_EFFORT_MARKER = '::effort=';
export const BYOK_PLACEHOLDER_START = 1500;
export const BYOK_PLACEHOLDER_MAX = 1650;
export const BYOK_ORCHESTRATOR_SLOT = 1650;
export const BYOK_ORCHESTRATOR_MODEL_ID = 'gemini-pro-orchestrator-hybrid';
export const BYOK_SETUP_ERROR =
  'No API key configured yet. Enable Remote BYOK from the Paragrav Android app (Remote Desktop -> BYOK -> Enable) so the proxy receives its config.json and API keys automatically.';

export const CANONICAL_EFFORT_ORDER = Object.freeze([
  'none',
  'minimal',
  'low',
  'medium',
  'high',
  'xhigh',
  'max',
]);

export const PROVIDER_ORDER = Object.freeze([
  'gemini',
  'openrouter',
  'openai',
  'anthropic',
  'custom_anthropic',
  'deepseek',
  'groq',
  'xai',
  'mistral',
  'custom',
]);

function makeModel(modelId, displayName, supportsThinking, enabled, maxTokens, maxOutputTokens) {
  return {
    modelId,
    displayName,
    supportsThinking,
    enabled,
    maxTokens,
    maxOutputTokens,
  };
}

function makeProvider(name, description, baseUrl, wireProtocol, models) {
  return {
    name,
    description,
    apiKey: '',
    baseUrl,
    wireProtocol,
    customHeaders: {},
    models,
  };
}

export function buildDefaultConfig() {
  return {
    schemaVersion: CURRENT_SCHEMA_VERSION,
    enabled: false,
    activeProvider: 'gemini',
    activeProfileId: '',
    autoFailover: true,
    failoverCooldownSeconds: DEFAULT_COOLDOWN_SECONDS,
    multiProviderMode: false,
    profiles: [],
    providers: {
      gemini: makeProvider(
        'Google Gemini API',
        'Use an API Key from Google AI Studio (aistudio.google.com)',
        'https://generativelanguage.googleapis.com',
        'genai',
        [
          makeModel('gemini-2.5-pro', 'Gemini 2.5 Pro', true, true, 1048576, 65536),
          makeModel('gemini-2.5-flash', 'Gemini 2.5 Flash', true, true, 1048576, 65536),
          makeModel('gemini-2.5-flash-lite-preview-06-17', 'Gemini 2.5 Flash-Lite', true, true, 1048576, 65536),
          makeModel('gemini-2.0-flash', 'Gemini 2.0 Flash', false, true, 1048576, 8192),
        ],
      ),
      openai: makeProvider(
        'OpenAI',
        'GPT-4.1, GPT-4o, o3, and o4-mini using your OpenAI API Key',
        'https://api.openai.com/v1',
        'openai',
        [
          makeModel('gpt-4.1', 'GPT-4.1', false, true, 1047576, 32768),
          makeModel('gpt-4.1-mini', 'GPT-4.1 Mini', false, true, 1047576, 32768),
          makeModel('gpt-4o', 'GPT-4o', false, true, 128000, 16384),
          makeModel('o4-mini', 'OpenAI o4-mini (Reasoning)', true, true, 200000, 100000),
          makeModel('o3', 'OpenAI o3 (Reasoning)', true, true, 200000, 100000),
        ],
      ),
      anthropic: makeProvider(
        'Anthropic Claude',
        'Claude 4.5 / 4 Sonnet, Opus 4 & Claude 3.7 via Anthropic Messages API (/v1/messages)',
        'https://api.anthropic.com/v1',
        'anthropic',
        [
          makeModel('claude-sonnet-4-5-20250929', 'Claude 4.5 Sonnet', true, true, 200000, 64000),
          makeModel('claude-sonnet-4-20250514', 'Claude 4 Sonnet', true, true, 200000, 64000),
          makeModel('claude-opus-4-20250514', 'Claude 4 Opus', true, true, 200000, 32000),
          makeModel('claude-3-7-sonnet-latest', 'Claude 3.7 Sonnet', true, true, 200000, 64000),
          makeModel('claude-3-5-haiku-latest', 'Claude 3.5 Haiku', false, true, 200000, 8192),
        ],
      ),
      custom_anthropic: makeProvider(
        'Custom Anthropic Endpoint',
        'Any Anthropic Messages API (/v1/messages) compatible endpoint, proxy, or relay',
        'https://api.anthropic.com/v1',
        'anthropic',
        [
          makeModel('claude-sonnet-4-5-20250929', 'Claude 4.5 Sonnet (Custom)', true, true, 200000, 64000),
          makeModel('claude-sonnet-4-20250514', 'Claude 4 Sonnet (Custom)', true, true, 200000, 64000),
          makeModel('claude-opus-4-20250514', 'Claude 4 Opus (Custom)', true, true, 200000, 32000),
          makeModel('claude-3-7-sonnet-latest', 'Claude 3.7 Sonnet (Custom)', true, true, 200000, 64000),
        ],
      ),
      openrouter: makeProvider(
        'OpenRouter (All AI Models)',
        'Access hundreds of AI models (Claude, Gemini, GPT, DeepSeek, Llama, Qwen) with a single API Key',
        'https://openrouter.ai/api/v1',
        'openai',
        [
          makeModel('anthropic/claude-sonnet-4', 'Claude 4 Sonnet (OpenRouter)', true, true, 200000, 64000),
          makeModel('anthropic/claude-3.7-sonnet', 'Claude 3.7 Sonnet (OpenRouter)', true, true, 200000, 64000),
          makeModel('google/gemini-2.5-pro-preview', 'Gemini 2.5 Pro (OpenRouter)', true, true, 1048576, 65536),
          makeModel('google/gemini-2.5-flash-preview', 'Gemini 2.5 Flash (OpenRouter)', true, true, 1048576, 65536),
          makeModel('openai/gpt-4.1', 'GPT-4.1 (OpenRouter)', false, true, 1047576, 32768),
          makeModel('deepseek/deepseek-r1', 'DeepSeek R1 (OpenRouter)', true, true, 128000, 32768),
          makeModel('deepseek/deepseek-chat-v3-0324', 'DeepSeek V3 (OpenRouter)', false, true, 128000, 32768),
          makeModel('qwen/qwq-32b', 'Qwen QwQ 32B (OpenRouter)', true, true, 128000, 32768),
        ],
      ),
      deepseek: makeProvider(
        'DeepSeek',
        'Official DeepSeek V3 (Chat) & DeepSeek R1 (Reasoner) API',
        'https://api.deepseek.com/v1',
        'openai',
        [
          makeModel('deepseek-chat', 'DeepSeek V3 (Chat)', false, true, 64000, 8192),
          makeModel('deepseek-reasoner', 'DeepSeek R1 (Reasoner)', true, true, 64000, 8192),
        ],
      ),
      groq: makeProvider(
        'Groq Cloud',
        'Ultra-fast LPU inference for Llama 3.3, DeepSeek R1 Distill, and Qwen QwQ',
        'https://api.groq.com/openai/v1',
        'openai',
        [
          makeModel('llama-3.3-70b-versatile', 'Llama 3.3 70B Versatile', false, true, 128000, 32768),
          makeModel('deepseek-r1-distill-llama-70b', 'DeepSeek R1 Distill Llama 70B', true, true, 128000, 32768),
          makeModel('qwen-qwq-32b', 'Qwen QwQ 32B', true, true, 128000, 32768),
          makeModel('llama-3.1-8b-instant', 'Llama 3.1 8B Instant', false, true, 128000, 8192),
        ],
      ),
      xai: makeProvider(
        'xAI (Grok)',
        'Grok 3 & Grok 3 Mini using your xAI API Key',
        'https://api.x.ai/v1',
        'openai',
        [
          makeModel('grok-3-beta', 'Grok 3', false, true, 131072, 32768),
          makeModel('grok-3-mini-beta', 'Grok 3 Mini (Reasoning)', true, true, 131072, 32768),
        ],
      ),
      mistral: makeProvider(
        'Mistral AI / Codestral',
        'Codestral & Mistral Large using your Mistral API Key',
        'https://api.mistral.ai/v1',
        'openai',
        [
          makeModel('codestral-latest', 'Codestral (Coding)', false, true, 256000, 32768),
          makeModel('mistral-large-latest', 'Mistral Large', false, true, 128000, 32768),
        ],
      ),
      custom: makeProvider(
        'Custom Endpoint / Local LLM',
        'Any OpenAI-, Anthropic-, or Gemini-compatible endpoint (Ollama, vLLM, LiteLLM, Together, Fireworks, etc.)',
        'http://127.0.0.1:11434/v1',
        'openai',
        [makeModel('qwen2.5-coder:7b', 'Qwen 2.5 Coder 7B (Local)', false, true, 128000, 8192)],
      ),
    },
  };
}

export function trimTrailingSlashes(url) {
  let s = typeof url === 'string' ? url.trim() : '';
  while (s.endsWith('/')) {
    s = s.slice(0, -1);
  }
  return s;
}

export function isKeylessAllowed(providerId) {
  return providerId === 'custom' || providerId === 'custom_anthropic';
}

export function normalizeWireProtocol(rawProtocol, providerId) {
  const p = typeof rawProtocol === 'string' ? rawProtocol.trim().toLowerCase() : '';
  if (p === 'genai' || p === 'gemini' || p === 'google-genai') return 'genai';
  if (p === 'anthropic' || p === 'messages') return 'anthropic';
  if (p === 'openai') return 'openai';
  const pid = typeof providerId === 'string' ? providerId.trim().toLowerCase() : '';
  if (pid === 'gemini') return 'genai';
  if (pid === 'anthropic' || pid === 'custom_anthropic') return 'anthropic';
  return 'openai';
}

export function isUsableProfile(p) {
  if (!p || !p.enabled) return false;
  if ((p.apiKey && p.apiKey.length > 0) || p.hasCustomHeaders) return true;
  return isKeylessAllowed(p.providerId) && Boolean(p.baseUrl && p.baseUrl.length > 0);
}

export function filterUsableSpecs(allSpecs) {
  if (!Array.isArray(allSpecs)) return [];
  return allSpecs.filter((s) => isUsableProfile(s));
}

export function isReasoningModelId(id) {
  if (!id || typeof id !== 'string') return false;
  const lower = id.toLowerCase();
  return (
    /(?:^|[^a-z0-9])o[134](?=$|[^a-z0-9])/.test(lower) ||
    lower.includes('reasoner') ||
    lower.includes('-r1') ||
    lower.includes('/r1') ||
    lower.includes('qwq') ||
    lower.includes('thinking') ||
    lower.includes('claude-3-7') ||
    lower.includes('claude-sonnet-4') ||
    lower.includes('claude-opus-4') ||
    lower.includes('claude-4') ||
    lower.includes('gemini-2.5') ||
    lower.includes('gemini-3') ||
    lower.includes('grok-3-mini')
  );
}

export function normalizeEffortValue(raw) {
  if (raw == null) return '';
  const s = String(raw).trim().toLowerCase();
  if (!s) return '';
  if (s === 'off' || s === 'disabled') return 'none';
  if (s === 'extra_high' || s === 'extra high' || s === 'extra-high') return 'xhigh';
  if (CANONICAL_EFFORT_ORDER.includes(s)) return s;
  return '';
}

export function canonicalizeEfforts(rawEfforts) {
  if (!Array.isArray(rawEfforts) || rawEfforts.length === 0) return [];
  const present = new Set();
  for (const r of rawEfforts) {
    const norm = normalizeEffortValue(r);
    if (norm) present.add(norm);
  }
  if (present.size === 0) return [];
  const out = [];
  for (const c of CANONICAL_EFFORT_ORDER) {
    if (present.has(c)) out.push(c);
  }
  return out;
}

export function pickDefaultEffort(canonicalEfforts, apiDefault) {
  if (!Array.isArray(canonicalEfforts) || canonicalEfforts.length === 0) return '';
  const normDef = normalizeEffortValue(apiDefault);
  if (normDef && canonicalEfforts.includes(normDef)) return normDef;
  if (canonicalEfforts.includes('medium')) return 'medium';
  if (canonicalEfforts.includes('high')) return 'high';
  for (const c of canonicalEfforts) {
    if (c !== 'none') return c;
  }
  return canonicalEfforts[0];
}

export function formatEffortDisplayName(effort) {
  const norm = normalizeEffortValue(effort);
  switch (norm) {
    case 'none':
      return 'Off';
    case 'minimal':
      return 'Minimal';
    case 'low':
      return 'Low';
    case 'medium':
      return 'Medium';
    case 'high':
      return 'High';
    case 'xhigh':
      return 'Extra High';
    case 'max':
      return 'Max';
    default:
      return '';
  }
}

export function parseClaudeMajorMinor(modelId) {
  let m = modelId != null ? String(modelId).trim().toLowerCase() : '';
  if (!m) return null;
  const slash = m.lastIndexOf('/');
  if (slash >= 0) m = m.slice(slash + 1);
  if (!m.includes('claude')) return null;
  const fields = m.split(/[-._:@]+/).filter(Boolean);
  let seenClaude = false;
  let major = 0;
  let minor = 0;
  let gotMajor = false;
  for (const tok of fields) {
    if (!seenClaude) {
      if (tok.includes('claude')) seenClaude = true;
      continue;
    }
    if (/^[0-9]+$/.test(tok)) {
      const n = Number.parseInt(tok, 10);
      if (!Number.isFinite(n)) continue;
      if (!gotMajor) {
        major = n;
        gotMajor = true;
        continue;
      }
      if (tok.length <= 2 && n < 100) {
        minor = n;
      }
      break;
    }
  }
  return gotMajor ? { major, minor } : null;
}

export function isAnthropicAdaptiveThinkingModel(modelId) {
  const parsed = parseClaudeMajorMinor(modelId);
  if (!parsed) return false;
  return parsed.major >= 5 || (parsed.major === 4 && parsed.minor >= 6);
}

export function mapEffortToAnthropicOutputEffort(effort, modelId) {
  let norm = normalizeEffortValue(effort);
  if (!norm || norm === 'none') return '';
  if (norm === 'minimal') norm = 'low';
  const parsed = parseClaudeMajorMinor(modelId);
  if (parsed && parsed.major === 4 && parsed.minor === 6 && norm === 'xhigh') return 'high';
  return norm;
}

export function clampEffortForSupported(requestedEffort, supportedEfforts) {
  const normReq = normalizeEffortValue(requestedEffort);
  if (!normReq) return '';
  if (supportedEfforts == null) return normReq;
  if (!Array.isArray(supportedEfforts) || supportedEfforts.length === 0) return '';
  const canonical = canonicalizeEfforts(supportedEfforts);
  if (canonical.length === 0) return '';
  if (canonical.includes(normReq)) return normReq;
  const reqIdx = CANONICAL_EFFORT_ORDER.indexOf(normReq);
  if (reqIdx < 0) return pickDefaultEffort(canonical, null);
  let best = canonical[0];
  let bestDist = Infinity;
  for (const cand of canonical) {
    const candIdx = CANONICAL_EFFORT_ORDER.indexOf(cand);
    const dist = Math.abs(candIdx - reqIdx);
    if (dist < bestDist) {
      bestDist = dist;
      best = cand;
    }
  }
  return best;
}

export function makeByokModelKey(profileId, rawModelId, effort = '') {
  const pid = profileId != null ? String(profileId).trim() : '';
  const mid = rawModelId != null ? String(rawModelId).trim() : '';
  const base = `${BYOK_MODEL_PREFIX}${pid}::${mid}`;
  const eff = normalizeEffortValue(effort);
  return eff ? `${base}${BYOK_EFFORT_MARKER}${eff}` : base;
}

export function parseByokModelEffort(key) {
  if (typeof key !== 'string' || !key.startsWith(BYOK_MODEL_PREFIX)) return '';
  const markerIdx = key.lastIndexOf(BYOK_EFFORT_MARKER);
  if (markerIdx < 0) return '';
  return normalizeEffortValue(key.slice(markerIdx + BYOK_EFFORT_MARKER.length));
}

export function pickCheaperTitleModel(cand, currentModelId) {
  if (!cand || !isPlainObject(cand.rawJson) && !Array.isArray(cand.enabledModelIds)) return '';
  if (cand.id === 'local-huggingface' || (cand.rawJson && cand.rawJson.managedLocalLlm === true)) return '';
  try {
    const u = new URL(cand.baseUrl || '');
    const h = String(u.hostname || '').toLowerCase();
    if (h === 'localhost' || h === '127.0.0.1' || h === '::1' || h === '[::1]') return '';
  } catch {
    // ignore malformed URL
  }
  const tierOf = (modelId) => {
    let m = String(modelId || '').trim().toLowerCase();
    const slash = m.lastIndexOf('/');
    if (slash >= 0) m = m.slice(slash + 1);
    if (!m) return 2;
    for (const cheap of ['flash-lite', 'nano', 'haiku', 'mini', 'lite']) {
      if (m.includes(cheap)) return 0;
    }
    for (const heavy of ['reasoner', 'thinking', '-r1', 'pro', 'opus', 'max']) {
      if (m.includes(heavy)) return 2;
    }
    for (const fast of ['flash', 'small', 'fast']) {
      if (m.includes(fast)) return 1;
    }
    return 2;
  };
  const vendorOf = (modelId) => {
    const m = String(modelId || '').trim().toLowerCase();
    const slash = m.lastIndexOf('/');
    return slash > 0 ? m.slice(0, slash) : '';
  };
  const curTrim = String(currentModelId || '').trim();
  if (tierOf(curTrim) < 2) return '';
  const curVendor = vendorOf(curTrim);
  let bestTier = 2;
  let bestSameVendor = false;
  let bestId = '';
  const ids = Array.isArray(cand.enabledModelIds) ? cand.enabledModelIds : [];
  for (const rawMid of ids) {
    const mid = String(rawMid || '').trim();
    if (!mid || mid === curTrim) continue;
    const tier = tierOf(mid);
    if (tier >= 2) continue;
    const sameVendor = curVendor !== '' && vendorOf(mid) === curVendor;
    if (tier < bestTier || (tier === bestTier && sameVendor && !bestSameVendor)) {
      bestTier = tier;
      bestSameVendor = sameVendor;
      bestId = mid;
    }
  }
  return bestId;
}

/**
 * Parses `agy-byok::<profileId>::<rawModelId>[::effort=<tier>]`.
 * Returns `[profileId, rawModelId]` or `null` if invalid.
 */
export function parseByokModelKey(key) {
  if (typeof key !== 'string' || !key.startsWith(BYOK_MODEL_PREFIX)) return null;
  let trimmed = key;
  const markerIdx = trimmed.lastIndexOf(BYOK_EFFORT_MARKER);
  if (markerIdx >= 0) {
    trimmed = trimmed.slice(0, markerIdx);
  }
  const rest = trimmed.slice(BYOK_MODEL_PREFIX.length);
  const sep = rest.indexOf('::');
  if (sep <= 0 || sep + 2 >= rest.length) return null;
  const pid = rest.slice(0, sep).trim();
  const mid = rest.slice(sep + 2).trim();
  if (!pid || !mid) return null;
  return [pid, mid];
}

function isPlainObject(v) {
  return Boolean(v && typeof v === 'object' && !Array.isArray(v));
}

export function isDangerousPropKey(key) {
  return key === '__proto__' || key === 'constructor' || key === 'prototype';
}

function hasOwn(obj, key) {
  return Boolean(obj && typeof obj === 'object' && Object.prototype.hasOwnProperty.call(obj, key));
}

export function sanitizeJsonTree(val, depth = 0) {
  if (depth > 16) {
    throw new Error('Bundle nesting depth exceeded');
  }
  if (val === null || typeof val !== 'object') return val;
  if (Array.isArray(val)) {
    return val.map((item) => sanitizeJsonTree(item, depth + 1));
  }
  const out = Object.create(null);
  for (const k of Object.keys(val)) {
    if (isDangerousPropKey(k)) continue;
    out[k] = sanitizeJsonTree(val[k], depth + 1);
  }
  return Object.assign({}, out);
}

function deepClone(obj) {
  return sanitizeJsonTree(JSON.parse(JSON.stringify(obj)), 0);
}

export function isValidModelId(modelId, { allowSlash = true } = {}) {
  if (typeof modelId !== 'string') return false;
  const s = modelId.trim();
  if (!s || s.length > 256) return false;
  if (s.includes('..') || /[\\?#\s\x00-\x1f\x7f]/.test(s)) return false;
  if (!allowSlash && /[\/%@:]/.test(s)) return false;
  return true;
}

export function validateGenAiModelId(modelId) {
  const s = typeof modelId === 'string' ? modelId.trim() : '';
  if (!isValidModelId(s, { allowSlash: false })) {
    throw new Error(`Invalid GenAI model ID: "${String(modelId ?? '')}"`);
  }
  return s;
}

export function isOfficialAnthropicUrl(rawUrl) {
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) return false;
  try {
    const parsed = new URL(rawUrl.trim());
    return parsed.hostname.toLowerCase() === 'api.anthropic.com';
  } catch {
    return false;
  }
}

function parseIpv6Groups(rawHost) {
  let host = rawHost;
  if (host.startsWith('[') && host.endsWith(']')) {
    host = host.slice(1, -1);
  }
  const zoneIdx = host.indexOf('%');
  if (zoneIdx >= 0) host = host.slice(0, zoneIdx);
  if (!host.includes(':')) return null;

  // Handle embedded IPv4 suffix (e.g. ::ffff:169.254.169.254)
  const lastColon = host.lastIndexOf(':');
  const tail = host.slice(lastColon + 1);
  if (tail.includes('.')) {
    const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(tail);
    if (!m) return null;
    const octs = m.slice(1).map((x) => Number.parseInt(x, 10));
    if (octs.some((o) => o < 0 || o > 255)) return null;
    const hi = ((octs[0] << 8) | octs[1]).toString(16);
    const lo = ((octs[2] << 8) | octs[3]).toString(16);
    host = `${host.slice(0, lastColon + 1)}${hi}:${lo}`;
  }

  const parts = host.split('::');
  if (parts.length > 2) return null;
  const left = parts[0] ? parts[0].split(':') : [];
  const right = parts.length === 2 && parts[1] ? parts[1].split(':') : [];
  const missing = 8 - (left.length + right.length);
  if (parts.length === 1 && missing !== 0) return null;
  if (parts.length === 2 && missing < 1) return null;

  const full = [...left, ...Array(Math.max(0, missing)).fill('0'), ...right];
  if (full.length !== 8) return null;
  const groups = [];
  for (const seg of full) {
    if (!/^[0-9a-fA-F]{1,4}$/.test(seg)) return null;
    groups.push(Number.parseInt(seg, 16));
  }
  return groups;
}

export function validateResolvedIpAddress(ipStr, { selfPort = 0, effectivePort = 0 } = {}) {
  if (typeof ipStr !== 'string' || !ipStr.trim()) {
    throw new Error('Empty resolved upstream IP address');
  }
  const raw = ipStr.trim().toLowerCase();
  const bare = raw.startsWith('[') && raw.endsWith(']') ? raw.slice(1, -1) : raw;
  const noZone = bare.includes('%') ? bare.slice(0, bare.indexOf('%')) : bare;
  let isLoopback = false;

  const ipv4Match = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(noZone);
  if (ipv4Match) {
    const a = Number.parseInt(ipv4Match[1], 10);
    const b = Number.parseInt(ipv4Match[2], 10);
    const c = Number.parseInt(ipv4Match[3], 10);
    const d = Number.parseInt(ipv4Match[4], 10);
    if (a === 169 && b === 254) {
      throw new Error(`Refusing blocked link-local/IMDS resolved address "${ipStr}"`);
    }
    if (a === 100 && b === 100 && c === 100 && d === 200) {
      throw new Error(`Refusing blocked cloud metadata/IMDS resolved address "${ipStr}"`);
    }
    if (a === 127 || (a === 0 && b === 0 && c === 0 && d === 0)) {
      isLoopback = true;
    }
  } else if (noZone.includes(':')) {
    const groups = parseIpv6Groups(noZone);
    if (groups) {
      if ((groups[0] & 0xffc0) === 0xfe80) {
        throw new Error(`Refusing blocked link-local IPv6 resolved address "${ipStr}"`);
      }
      if (
        groups[0] === 0xfd00 &&
        groups[1] === 0x0ec2 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0 &&
        groups[6] === 0 &&
        groups[7] === 0x0254
      ) {
        throw new Error(`Refusing blocked cloud metadata IPv6 resolved address "${ipStr}"`);
      }
      const isIpv4Mapped =
        groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
        groups[3] === 0 && groups[4] === 0 && groups[5] === 0xffff;
      const isIpv4Translated =
        groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
        groups[3] === 0 && groups[4] === 0xffff && groups[5] === 0;
      const isIpv4Compatible =
        groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
        groups[3] === 0 && groups[4] === 0 && groups[5] === 0 &&
        !(groups[6] === 0 && (groups[7] === 0 || groups[7] === 1));
      const is6to4 = groups[0] === 0x2002;
      if (is6to4) {
        const a = (groups[1] >> 8) & 0xff;
        const b = groups[1] & 0xff;
        const c = (groups[2] >> 8) & 0xff;
        const d = groups[2] & 0xff;
        if (a === 169 && b === 254) {
          throw new Error(`Refusing blocked link-local/IMDS 6to4 resolved address "${ipStr}"`);
        }
        if (a === 100 && b === 100 && c === 100 && d === 200) {
          throw new Error(`Refusing blocked cloud metadata/IMDS 6to4 resolved address "${ipStr}"`);
        }
        if (a === 127 || (a === 0 && b === 0 && c === 0 && d === 0)) {
          isLoopback = true;
        }
      }
      const isNat64 =
        groups[0] === 0x0064 && groups[1] === 0xff9b &&
        (
          (groups[2] === 0 && groups[3] === 0 && groups[4] === 0 && groups[5] === 0) ||
          groups[2] === 1
        );
      if (isIpv4Mapped || isIpv4Translated || isIpv4Compatible || isNat64) {
        const a = (groups[6] >> 8) & 0xff;
        const b = groups[6] & 0xff;
        const c = (groups[7] >> 8) & 0xff;
        const d = groups[7] & 0xff;
        if (a === 169 && b === 254) {
          throw new Error(`Refusing blocked link-local/IMDS IPv4-mapped resolved address "${ipStr}"`);
        }
        if (a === 100 && b === 100 && c === 100 && d === 200) {
          throw new Error(`Refusing blocked cloud metadata/IMDS IPv4-mapped resolved address "${ipStr}"`);
        }
        if (a === 127 || (a === 0 && b === 0 && c === 0 && d === 0)) {
          isLoopback = true;
        }
      }
      const allZeroPrefix =
        groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
        groups[3] === 0 && groups[4] === 0 && groups[5] === 0 && groups[6] === 0;
      if (allZeroPrefix && (groups[7] === 1 || groups[7] === 0)) {
        isLoopback = true;
      }
    }
  }

  if (selfPort > 0 && isLoopback && effectivePort === selfPort) {
    throw new Error(`Refusing self-proxy loopback resolved target on port ${selfPort}`);
  }
}

export function validateUpstreamUrl(rawUrl, { selfPort = 0 } = {}) {
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) {
    throw new Error('Upstream URL is empty');
  }
  let parsed;
  try {
    parsed = new URL(rawUrl.trim());
  } catch {
    throw new Error(`Invalid upstream URL: "${rawUrl}"`);
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error(`Refusing unsupported upstream URL scheme "${parsed.protocol}" (only http: and https: allowed)`);
  }
  const rawHost = parsed.hostname.toLowerCase();
  if (!rawHost) {
    throw new Error('Upstream URL is missing hostname');
  }
  const bareHost = rawHost.startsWith('[') && rawHost.endsWith(']') ? rawHost.slice(1, -1) : rawHost;
  const hostNoTrailingDot = bareHost.endsWith('.') ? bareHost.slice(0, -1) : bareHost;

  if (
    hostNoTrailingDot === 'metadata.google.internal' ||
    hostNoTrailingDot === 'metadata.goog' ||
    hostNoTrailingDot === 'metadata' ||
    hostNoTrailingDot === 'instance-data' ||
    hostNoTrailingDot.endsWith('.metadata.google.internal')
  ) {
    throw new Error(`Refusing blocked cloud metadata upstream host "${rawHost}"`);
  }

  let isLoopback = hostNoTrailingDot === 'localhost' || hostNoTrailingDot.endsWith('.localhost');

  const ipv4Match = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(hostNoTrailingDot);
  if (ipv4Match) {
    const a = Number.parseInt(ipv4Match[1], 10);
    const b = Number.parseInt(ipv4Match[2], 10);
    const c = Number.parseInt(ipv4Match[3], 10);
    const d = Number.parseInt(ipv4Match[4], 10);
    if (a === 169 && b === 254) {
      throw new Error(`Refusing blocked link-local/IMDS upstream address "${rawHost}"`);
    }
    if (a === 100 && b === 100 && c === 100 && d === 200) {
      throw new Error(`Refusing blocked cloud metadata/IMDS upstream address "${rawHost}"`);
    }
    if (a === 127 || (a === 0 && b === 0 && c === 0 && d === 0)) {
      isLoopback = true;
    }
  } else if (hostNoTrailingDot.includes(':')) {
    const groups = parseIpv6Groups(hostNoTrailingDot);
    if (groups) {
      // Link-local fe80::/10
      if ((groups[0] & 0xffc0) === 0xfe80) {
        throw new Error(`Refusing blocked link-local IPv6 upstream address "${rawHost}"`);
      }
      // AWS IPv6 IMDS fd00:ec2::254
      if (
        groups[0] === 0xfd00 &&
        groups[1] === 0x0ec2 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0 &&
        groups[6] === 0 &&
        groups[7] === 0x0254
      ) {
        throw new Error(`Refusing blocked cloud metadata IPv6 upstream address "${rawHost}"`);
      }
      // Embedded IPv4 in IPv6:
      // - IPv4-mapped ::ffff:0:0/96
      // - IPv4-translated ::ffff:0:0:0/96
      // - IPv4-compatible ::a.b.c.d (excluding :: and ::1)
      // - NAT64 well-known 64:ff9b::/96 and local-use 64:ff9b:1::/48
      const isIpv4Mapped =
        groups[0] === 0 &&
        groups[1] === 0 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0xffff;
      const isIpv4Translated =
        groups[0] === 0 &&
        groups[1] === 0 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0xffff &&
        groups[5] === 0;
      const isIpv4Compatible =
        groups[0] === 0 &&
        groups[1] === 0 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0 &&
        !(groups[6] === 0 && (groups[7] === 0 || groups[7] === 1));
      const isNat64 =
        groups[0] === 0x0064 &&
        groups[1] === 0xff9b &&
        (groups[2] === 0 || groups[2] === 1) &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0;
      if (isIpv4Mapped || isIpv4Translated || isIpv4Compatible || isNat64) {
        const a = (groups[6] >> 8) & 0xff;
        const b = groups[6] & 0xff;
        const c = (groups[7] >> 8) & 0xff;
        const d = groups[7] & 0xff;
        if (a === 169 && b === 254) {
          throw new Error(`Refusing blocked link-local/IMDS IPv4-mapped upstream address "${rawHost}"`);
        }
        if (a === 100 && b === 100 && c === 100 && d === 200) {
          throw new Error(`Refusing blocked cloud metadata/IMDS IPv4-mapped upstream address "${rawHost}"`);
        }
        if (a === 127 || (a === 0 && b === 0 && c === 0 && d === 0)) {
          isLoopback = true;
        }
      }
      // IPv6 loopback ::1 or unspecified ::
      const allZeroPrefix =
        groups[0] === 0 &&
        groups[1] === 0 &&
        groups[2] === 0 &&
        groups[3] === 0 &&
        groups[4] === 0 &&
        groups[5] === 0 &&
        groups[6] === 0;
      if (allZeroPrefix && (groups[7] === 1 || groups[7] === 0)) {
        isLoopback = true;
      }
    }
  }

  if (selfPort > 0 && isLoopback) {
    const effectivePort = parsed.port ? Number.parseInt(parsed.port, 10) : parsed.protocol === 'https:' ? 443 : 80;
    if (effectivePort === selfPort) {
      throw new Error(`Refusing self-proxy loopback upstream target on port ${selfPort}`);
    }
  }

  return parsed;
}

function normalizeProfileJson(src, defProviders, index) {
  let providerId = typeof src.providerId === 'string' ? src.providerId.trim() : 'custom';
  if (!providerId || providerId === 'multi' || isDangerousPropKey(providerId)) providerId = 'custom';
  const defProv =
    isPlainObject(defProviders) && hasOwn(defProviders, providerId) && isPlainObject(defProviders[providerId])
      ? defProviders[providerId]
      : null;

  let id = typeof src.id === 'string' ? src.id.trim() : '';
  if (!id) id = `prof_${index}_${providerId}`;

  const defName = defProv && typeof defProv.name === 'string' ? defProv.name : providerId;
  let name = typeof src.name === 'string' ? src.name.trim() : '';
  if (!name) name = defName;

  let baseUrl = typeof src.baseUrl === 'string' ? src.baseUrl.trim() : '';
  if (!baseUrl && defProv && typeof defProv.baseUrl === 'string') {
    baseUrl = defProv.baseUrl;
  }

  const rawProto =
    typeof src.wireProtocol === 'string' && src.wireProtocol.trim()
      ? src.wireProtocol
      : defProv && typeof defProv.wireProtocol === 'string'
        ? defProv.wireProtocol
        : 'openai';
  const wireProtocol = normalizeWireProtocol(rawProto, providerId);

  const customHeaders = isPlainObject(src.customHeaders) ? deepClone(src.customHeaders) : {};
  let models = Array.isArray(src.models) ? deepClone(src.models) : null;
  if ((!models || models.length === 0) && defProv && Array.isArray(defProv.models)) {
    models = deepClone(defProv.models);
  }

  const out = {
    id,
    name,
    providerId,
    apiKey: typeof src.apiKey === 'string' ? src.apiKey.trim() : '',
    baseUrl,
    wireProtocol,
    customHeaders,
    models: models || [],
    enabled: typeof src.enabled === 'boolean' ? src.enabled : true,
    priority: Number.isFinite(Number(src.priority)) ? Math.trunc(Number(src.priority)) : index,
  };
  if (typeof src.disablePromptCaching === 'boolean') out.disablePromptCaching = src.disablePromptCaching;
  if (typeof src.managedLocalLlm === 'boolean') out.managedLocalLlm = src.managedLocalLlm;
  if (typeof src.compactLocalPrompt === 'boolean') out.compactLocalPrompt = src.compactLocalPrompt;
  if (Number.isFinite(Number(src.maxLocalTools)) && Number(src.maxLocalTools) > 0) out.maxLocalTools = Math.trunc(Number(src.maxLocalTools));
  if (Number.isFinite(Number(src.capabilitiesSchemaVersion)) && Number(src.capabilitiesSchemaVersion) > 0) out.capabilitiesSchemaVersion = Math.trunc(Number(src.capabilitiesSchemaVersion));
  for (const k of ['commandCodeEmail','commandCodeUserId','commandCodeUserName','commandCodeKeyName','commandCodeAuthenticatedAt','commandCodePlanId','openCodeEmail','openCodeUserId','openCodeUserName','openCodeKeyName','openCodeAuthenticatedAt','xaiAuthMode','xaiEmail','xaiUserId','xaiUserName','xaiKeyName','xaiAuthenticatedAt','xaiRefreshToken','xaiTokenExpiresAt']) {
    if (typeof src[k] === 'string' && src[k].trim()) out[k] = src[k].trim();
  }
  return out;
}

function findProfileJsonInArray(arr, profileId) {
  if (!Array.isArray(arr) || !profileId) return null;
  for (const p of arr) {
    if (isPlainObject(p) && p.id === profileId) return p;
  }
  return null;
}

function pickFirstEnabledProfileId(arr) {
  if (!Array.isArray(arr) || arr.length === 0) return '';
  for (const p of arr) {
    if (isPlainObject(p) && p.enabled !== false) return String(p.id || '');
  }
  return isPlainObject(arr[0]) ? String(arr[0].id || '') : '';
}

export function syncLegacyProvidersFromProfiles(cfg) {
  if (!isPlainObject(cfg)) return;
  const profiles = Array.isArray(cfg.profiles) ? cfg.profiles : [];
  if (!isPlainObject(cfg.providers)) cfg.providers = {};
  const activeProfileId = typeof cfg.activeProfileId === 'string' ? cfg.activeProfileId : '';
  const multiMode = Boolean(cfg.multiProviderMode);

  let activeProf = findProfileJsonInArray(profiles, activeProfileId);
  if (!activeProf && profiles.length > 0) activeProf = profiles[0];
  if (multiMode) {
    cfg.activeProvider = 'multi';
  } else if (activeProf && typeof activeProf.providerId === 'string' && activeProf.providerId) {
    cfg.activeProvider = activeProf.providerId;
  }

  for (const p of profiles) {
    if (!isPlainObject(p) || !p.providerId) continue;
    const pid = String(p.providerId).trim();
    if (!pid || isDangerousPropKey(pid)) continue;
    if (!hasOwn(cfg.providers, pid) || !isPlainObject(cfg.providers[pid])) {
      cfg.providers[pid] = {};
    }
    const target = cfg.providers[pid];
    const isActive = p === activeProf;
    if (isActive || !(typeof target.apiKey === 'string' && target.apiKey.trim())) {
      target.apiKey = typeof p.apiKey === 'string' ? p.apiKey : '';
      target.baseUrl = typeof p.baseUrl === 'string' ? p.baseUrl : '';
      target.wireProtocol = typeof p.wireProtocol === 'string' ? p.wireProtocol : 'openai';
      target.customHeaders = isPlainObject(p.customHeaders) ? deepClone(p.customHeaders) : {};
      if (Array.isArray(p.models) && p.models.length > 0) {
        target.models = deepClone(p.models);
      }
    }
  }
}

export function migrateAndNormalizeConfig(saved, defaultsInput = null) {
  const defaults = defaultsInput ? deepClone(defaultsInput) : buildDefaultConfig();
  const src = isPlainObject(saved) ? saved : {};

  if (typeof src.enabled === 'boolean') {
    defaults.enabled = src.enabled;
  }
  const rawActiveProvider =
    typeof src.activeProvider === 'string' && src.activeProvider.trim()
      ? src.activeProvider.trim()
      : defaults.activeProvider || 'gemini';
  const savedActiveProvider = isDangerousPropKey(rawActiveProvider) ? 'gemini' : rawActiveProvider;
  defaults.activeProvider = savedActiveProvider;

  defaults.multiProviderMode =
    typeof src.multiProviderMode === 'boolean'
      ? src.multiProviderMode
      : savedActiveProvider === 'multi';

  defaults.autoFailover = typeof src.autoFailover === 'boolean' ? src.autoFailover : true;

  let cooldownSec = Number.isFinite(Number(src.failoverCooldownSeconds))
    ? Math.trunc(Number(src.failoverCooldownSeconds))
    : DEFAULT_COOLDOWN_SECONDS;
  if (cooldownSec < 30) cooldownSec = 30;
  if (cooldownSec > 86400) cooldownSec = 86400;
  defaults.failoverCooldownSeconds = cooldownSec;

  const defProviders = defaults.providers;
  if (isPlainObject(defProviders) && isPlainObject(src.providers)) {
    for (const k of Object.keys(src.providers)) {
      if (isDangerousPropKey(k)) continue;
      const sProv = src.providers[k];
      if (!isPlainObject(sProv)) continue;
      const dProv = hasOwn(defProviders, k) ? defProviders[k] : null;
      if (!isPlainObject(dProv)) {
        defProviders[k] = deepClone(sProv);
        continue;
      }
      if (typeof sProv.apiKey === 'string') dProv.apiKey = sProv.apiKey;
      if (typeof sProv.baseUrl === 'string' && sProv.baseUrl.trim()) {
        dProv.baseUrl = sProv.baseUrl.trim();
      }
      if (typeof sProv.wireProtocol === 'string' && sProv.wireProtocol.trim()) {
        let savedProto = sProv.wireProtocol.trim();
        if (k === 'anthropic' && savedProto === 'openai' && isOfficialAnthropicUrl(dProv.baseUrl)) {
          savedProto = 'anthropic';
        }
        dProv.wireProtocol = savedProto;
      }
      if (isPlainObject(sProv.customHeaders)) {
        dProv.customHeaders = deepClone(sProv.customHeaders);
      }
      if (Array.isArray(sProv.models) && sProv.models.length > 0) {
        dProv.models = deepClone(sProv.models);
      }
    }
  }

  const normalizedProfiles = [];
  if (Array.isArray(src.profiles) && src.profiles.length > 0) {
    for (let i = 0; i < src.profiles.length; i++) {
      const sp = src.profiles[i];
      if (!isPlainObject(sp)) continue;
      normalizedProfiles.push(normalizeProfileJson(sp, defProviders, i));
    }
  } else if (isPlainObject(defProviders)) {
    // Auto-migrate legacy v1 providers into v2 profiles
    const isEnabled = Boolean(defaults.enabled);
    const orderedPids = [];
    if (savedActiveProvider !== 'multi' && Object.prototype.hasOwnProperty.call(defProviders, savedActiveProvider)) {
      orderedPids.push(savedActiveProvider);
    }
    for (const pid of PROVIDER_ORDER) {
      if (!orderedPids.includes(pid)) orderedPids.push(pid);
    }
    let prio = 0;
    for (const pid of orderedPids) {
      if (isDangerousPropKey(pid) || !hasOwn(defProviders, pid)) continue;
      const prov = defProviders[pid];
      if (!isPlainObject(prov)) continue;
      const key = typeof prov.apiKey === 'string' ? prov.apiKey.trim() : '';
      const ch = isPlainObject(prov.customHeaders) ? prov.customHeaders : {};
      const hasCh = Object.keys(ch).length > 0;
      const isActiveCustom =
        isEnabled &&
        pid === savedActiveProvider &&
        isKeylessAllowed(pid) &&
        Boolean(typeof prov.baseUrl === 'string' && prov.baseUrl.trim());
      if (!key && !hasCh && !isActiveCustom) continue;
      normalizedProfiles.push({
        id: `migrated_${pid}`,
        name: typeof prov.name === 'string' && prov.name ? prov.name : pid,
        providerId: pid,
        apiKey: key,
        baseUrl: typeof prov.baseUrl === 'string' ? prov.baseUrl : '',
        wireProtocol: normalizeWireProtocol(prov.wireProtocol || 'openai', pid),
        customHeaders: deepClone(ch),
        models: Array.isArray(prov.models) ? deepClone(prov.models) : [],
        enabled: true,
        priority: prio++,
      });
    }
  }

  for (let i = 0; i < normalizedProfiles.length; i++) {
    normalizedProfiles[i].priority = i;
  }

  let activeProfileId = typeof src.activeProfileId === 'string' ? src.activeProfileId.trim() : '';
  if (!activeProfileId || !findProfileJsonInArray(normalizedProfiles, activeProfileId)) {
    activeProfileId = pickFirstEnabledProfileId(normalizedProfiles);
  }

  defaults.schemaVersion = CURRENT_SCHEMA_VERSION;
  defaults.profiles = normalizedProfiles;
  defaults.activeProfileId = activeProfileId;
  syncLegacyProvidersFromProfiles(defaults);
  return defaults;
}

export function extractSpecs(cfg) {
  const out = [];
  if (!isPlainObject(cfg) || !Array.isArray(cfg.profiles)) return out;
  for (let i = 0; i < cfg.profiles.length; i++) {
    const p = cfg.profiles[i];
    if (!isPlainObject(p)) continue;
    const id = typeof p.id === 'string' && p.id.trim() ? p.id.trim() : `prof_${i}`;
    const providerId = typeof p.providerId === 'string' && p.providerId.trim() ? p.providerId.trim() : 'custom';
    const name = typeof p.name === 'string' && p.name.trim() ? p.name.trim() : providerId;
    const apiKey = typeof p.apiKey === 'string' ? p.apiKey.trim() : '';
    const baseUrl = trimTrailingSlashes(p.baseUrl || '');
    const wireProtocol = normalizeWireProtocol(p.wireProtocol || 'openai', providerId);
    const enabled = typeof p.enabled === 'boolean' ? p.enabled : true;
    const priority = Number.isFinite(Number(p.priority)) ? Math.trunc(Number(p.priority)) : i;
    const hasCustomHeaders = isPlainObject(p.customHeaders) && Object.keys(p.customHeaders).length > 0;

    const enabledModelIds = [];
    const allModelIds = [];
    const thinkingModelIds = [];
    if (Array.isArray(p.models)) {
      for (const m of p.models) {
        if (!isPlainObject(m)) continue;
        const mid = typeof m.modelId === 'string' ? m.modelId.trim() : '';
        if (!mid) continue;
        allModelIds.push(mid);
        if (m.enabled !== false) {
          enabledModelIds.push(mid);
          if (Boolean(m.supportsThinking) || isReasoningModelId(mid)) {
            thinkingModelIds.push(mid);
          }
        }
      }
    }

    out.push({
      id,
      name,
      providerId,
      apiKey,
      baseUrl,
      wireProtocol,
      enabled,
      priority,
      hasCustomHeaders,
      enabledModelIds,
      allModelIds,
      thinkingModelIds,
      rawJson: p,
    });
  }
  return out;
}

function findById(list, id) {
  if (!id || !Array.isArray(list)) return null;
  for (const p of list) {
    if (p && p.id === id) return p;
  }
  return null;
}

function findFirstByProvider(list, providerId) {
  if (!providerId || !Array.isArray(list)) return null;
  const target = providerId.toLowerCase();
  for (const p of list) {
    if (p && String(p.providerId || '').toLowerCase() === target) return p;
  }
  return null;
}

export function selectFirstHealthyProfile(usable, activeProfileId, health, nowMs = Date.now()) {
  if (!Array.isArray(usable) || usable.length === 0) return null;
  const sorted = [...usable].sort((a, b) => a.priority - b.priority);
  const active = findById(sorted, activeProfileId);
  if (active && (!health || !health.isHardBlocked(active.id, nowMs))) {
    return active;
  }
  for (const p of sorted) {
    if (!health || !health.isHardBlocked(p.id, nowMs)) {
      return p;
    }
  }
  return active || sorted[0];
}

export function resolveActiveSpec(usable, allSpecs, activeProfileId) {
  if (activeProfileId) {
    const inUsable = findById(usable, activeProfileId);
    if (inUsable) return inUsable;
    if (Array.isArray(allSpecs)) {
      for (const s of allSpecs) {
        if (s && s.id === activeProfileId && s.enabled) return s;
      }
    }
  }
  if (Array.isArray(usable) && usable.length > 0) return usable[0];
  return Array.isArray(allSpecs) && allSpecs.length > 0 ? allSpecs[0] : null;
}

export function getUsableProfilesForHybrid(cfg, health, nowMs = Date.now()) {
  const allSpecs = extractSpecs(cfg);
  const usable = filterUsableSpecs(allSpecs);
  if (usable.length === 0) return [];

  const activeId = typeof cfg.activeProfileId === 'string' ? cfg.activeProfileId : '';
  const multiMode = Boolean(cfg.multiProviderMode) || cfg.activeProvider === 'multi';
  if (!multiMode) {
    const picked = selectFirstHealthyProfile(usable, activeId, health, nowMs);
    return picked ? [picked] : [];
  }

  const active = resolveActiveSpec(usable, allSpecs, activeId);
  const out = [];
  if (active) out.push(active);
  for (const s of usable) {
    if (!active || active.id !== s.id) out.push(s);
  }
  return out;
}

export function buildCandidateChain(
  allProfiles,
  activeProfileId,
  preferredProfileId,
  preferredProviderId,
  autoFailover,
  health,
  nowMs = Date.now(),
) {
  const usable = filterUsableSpecs(allProfiles);
  if (usable.length === 0) return [];
  usable.sort((a, b) => a.priority - b.priority);

  const effPreferredId = preferredProfileId === AUTO_PROFILE_ID ? null : preferredProfileId;
  let primary = findById(usable, effPreferredId);
  if (!primary && preferredProviderId) {
    primary = findFirstByProvider(usable, preferredProviderId);
  }
  if (!primary) {
    primary = findById(usable, activeProfileId);
  }
  if (!primary) {
    primary = usable[0];
  }

  if (!autoFailover) {
    if (health && health.isHardBlocked(primary.id, nowMs)) return [];
    return [primary];
  }

  const chain = [];
  const addedIds = new Set();

  const primaryHardBlocked = Boolean(health && health.isHardBlocked(primary.id, nowMs));
  const primaryInCooldown = Boolean(health && health.isInCooldown(primary.id, nowMs));
  if (!primaryHardBlocked && !primaryInCooldown) {
    chain.push(primary);
    addedIds.add(primary.id);
  }

  // Same-provider healthy backups first
  const primaryProvLower = String(primary.providerId || '').toLowerCase();
  for (const p of usable) {
    if (addedIds.has(p.id)) continue;
    if (
      String(p.providerId || '').toLowerCase() === primaryProvLower &&
      (!health || (!health.isHardBlocked(p.id, nowMs) && !health.isInCooldown(p.id, nowMs)))
    ) {
      chain.push(p);
      addedIds.add(p.id);
    }
  }

  // Cross-provider healthy backups next
  for (const p of usable) {
    if (addedIds.has(p.id)) continue;
    if (!health || (!health.isHardBlocked(p.id, nowMs) && !health.isInCooldown(p.id, nowMs))) {
      chain.push(p);
      addedIds.add(p.id);
    }
  }

  // Last-resort recovery: ONLY transient cooled-down profiles (NEVER hard-blocked keys)
  const transientCooled = [];
  for (const p of usable) {
    if (addedIds.has(p.id)) continue;
    if (health && health.isHardBlocked(p.id, nowMs)) continue;
    transientCooled.push(p);
  }
  transientCooled.sort((a, b) => {
    const ca = health ? health.getCooldownUntilMs(a.id) : 0;
    const cb = health ? health.getCooldownUntilMs(b.id) : 0;
    if (ca !== cb) return ca - cb;
    return a.priority - b.priority;
  });
  for (const p of transientCooled) {
    chain.push(p);
    addedIds.add(p.id);
  }

  return chain;
}

function normalizeModelKey(modelId) {
  if (!modelId || typeof modelId !== 'string') return '';
  let s = modelId.trim().toLowerCase();
  const slash = s.lastIndexOf('/');
  if (slash >= 0 && slash + 1 < s.length) {
    s = s.slice(slash + 1);
  }
  s = s.replaceAll('-latest', '').replaceAll('-preview', '').replaceAll('-beta', '');
  s = s.replace(/-20\d{6}$/, '');
  return s;
}

export function resolveModelForProfile(target, requestedModelId, originProviderId, requestedIsReasoning) {
  if (!target) return requestedModelId || '';
  const req = typeof requestedModelId === 'string' ? requestedModelId.trim() : '';
  const reqLower = req.toLowerCase();

  // 1. Exact case-insensitive match
  if (req) {
    for (const m of target.enabledModelIds) {
      if (m.toLowerCase() === reqLower) return m;
    }
    for (const m of target.allModelIds) {
      if (m.toLowerCase() === reqLower) return m;
    }
  }

  // 2. Normalized vendor/date-suffix match (exact normalized first, then closest-length substring)
  const reqNorm = normalizeModelKey(req);
  if (reqNorm) {
    for (const m of target.enabledModelIds) {
      if (normalizeModelKey(m) === reqNorm) return m;
    }
    for (const m of target.allModelIds) {
      if (normalizeModelKey(m) === reqNorm) return m;
    }
    const closestSubstring = (cands) => {
      let best = '';
      let bestDiff = Infinity;
      for (const m of cands) {
        const candNorm = normalizeModelKey(m);
        if (!candNorm) continue;
        if (candNorm.includes(reqNorm) || reqNorm.includes(candNorm)) {
          const diff = Math.abs(candNorm.length - reqNorm.length);
          if (diff < bestDiff) {
            bestDiff = diff;
            best = m;
          }
        }
      }
      return best;
    };
    const bestEnabled = closestSubstring(target.enabledModelIds);
    if (bestEnabled) return bestEnabled;
    const bestAll = closestSubstring(target.allModelIds);
    if (bestAll) return bestAll;
  }

  // 3. Same provider family passthrough (only for validated model IDs)
  const allowSlash = target.wireProtocol !== 'genai';
  if (
    req &&
    isValidModelId(req, { allowSlash }) &&
    originProviderId &&
    originProviderId.toLowerCase() === String(target.providerId || '').toLowerCase()
  ) {
    return req;
  }

  // 4. Cross-provider fallback
  if (requestedIsReasoning && target.thinkingModelIds.length > 0) {
    return target.thinkingModelIds[0];
  }
  if (target.enabledModelIds.length > 0) return target.enabledModelIds[0];
  if (target.allModelIds.length > 0) return target.allModelIds[0];
  return isValidModelId(req, { allowSlash }) ? req : '';
}

export function extractCanonicalEfforts(modelJson) {
  if (!isPlainObject(modelJson) || !Array.isArray(modelJson.supportedEfforts)) return [];
  const raw = modelJson.supportedEfforts
    .map((x) => (typeof x === 'string' ? x.trim() : ''))
    .filter(Boolean);
  return canonicalizeEfforts(raw);
}

export function findModelSupportedEfforts(spec, modelId) {
  if (!spec || !spec.rawJson || !modelId) return null;
  const mArr = spec.rawJson.models;
  if (!Array.isArray(mArr)) return null;
  const target = modelId.trim().toLowerCase();
  for (const m of mArr) {
    if (isPlainObject(m) && typeof m.modelId === 'string' && m.modelId.trim().toLowerCase() === target) {
      if (!Object.prototype.hasOwnProperty.call(m, 'supportedEfforts')) return null;
      return extractCanonicalEfforts(m);
    }
  }
  return null;
}

/**
 * Extracts the slot from a catalog placeholder enum (`MODEL_PLACEHOLDER_M15xx`), or -1.
 */
export function parsePlaceholderSlot(model) {
  if (typeof model !== 'string') return -1;
  let m = model.trim();
  const slash = m.lastIndexOf('/');
  if (slash >= 0) m = m.slice(slash + 1);
  m = m.toUpperCase();
  if (!m.startsWith('MODEL_PLACEHOLDER_M')) return -1;
  const slot = Number(m.slice('MODEL_PLACEHOLDER_M'.length).trim());
  if (!Number.isInteger(slot)) return -1;
  if ((slot < BYOK_PLACEHOLDER_START || slot >= BYOK_PLACEHOLDER_MAX) && slot !== BYOK_ORCHESTRATOR_SLOT) return -1;
  return slot;
}

/**
 * Maps a catalog placeholder enum back to its `agy-byok::` model key via the persisted slotMap.
 * Returns null when the slot has no live mapping (stale slot from an older catalog).
 */
export function resolvePlaceholderModelKey(model, slotMap) {
  const slot = parsePlaceholderSlot(model);
  if (slot < 0 || !isPlainObject(slotMap)) return null;
  for (const [k, v] of Object.entries(slotMap)) {
    if (v === slot) return k;
  }
  return null;
}

/**
 * Sanitizes an imported slotMap keeping only unique integer slots in [1500, 1650).
 */
export function sanitizeSlotMap(rawSlotMap) {
  const clean = {};
  if (!isPlainObject(rawSlotMap)) return clean;
  const used = new Set();
  for (const [k, v] of Object.entries(rawSlotMap)) {
    if (!k || typeof k !== 'string' || k.length > 512 || isDangerousPropKey(k)) continue;
    const slot = Number(v);
    if (!Number.isInteger(slot)) continue;
    if (slot < BYOK_PLACEHOLDER_START || slot >= BYOK_PLACEHOLDER_MAX) continue;
    if (used.has(slot)) continue;
    clean[k] = slot;
    used.add(slot);
  }
  return clean;
}

/**
 * Deterministic stable slot allocation in [1500, 1650) matching Android AiModelManager.allocateStableByokSlot.
 */
export function allocateStableByokSlot(slotMap, modelKey, activeKeys) {
  if (!slotMap || !modelKey || isDangerousPropKey(modelKey)) {
    return { slot: BYOK_PLACEHOLDER_START, changed: false };
  }
  const existing = hasOwn(slotMap, modelKey) ? slotMap[modelKey] : undefined;
  if (Number.isInteger(existing) && existing >= BYOK_PLACEHOLDER_START && existing < BYOK_PLACEHOLDER_MAX) {
    return { slot: existing, changed: false };
  }

  const used = new Set();
  for (const v of Object.values(slotMap)) {
    if (Number.isInteger(v) && v >= BYOK_PLACEHOLDER_START && v < BYOK_PLACEHOLDER_MAX) {
      used.add(v);
    }
  }

  let chosen = -1;
  for (let s = BYOK_PLACEHOLDER_START; s < BYOK_PLACEHOLDER_MAX; s++) {
    if (!used.has(s)) {
      chosen = s;
      break;
    }
  }

  if (chosen < 0) {
    let victimKey = null;
    let victimSlot = -1;
    for (const [k, v] of Object.entries(slotMap)) {
      if (!activeKeys || !activeKeys.has(k)) {
        if (Number.isInteger(v) && v >= BYOK_PLACEHOLDER_START && v < BYOK_PLACEHOLDER_MAX) {
          victimKey = k;
          victimSlot = v;
          break;
        }
      }
    }
    if (victimKey !== null) {
      delete slotMap[victimKey];
      chosen = victimSlot;
    } else {
      chosen = BYOK_PLACEHOLDER_START;
    }
  }

  slotMap[modelKey] = chosen;
  return { slot: chosen, changed: true };
}

export function resolveOpenAiChatUrl(rawBaseUrl, providerId, wireProtocol) {
  let baseUrl = trimTrailingSlashes(rawBaseUrl);
  validateUpstreamUrl(baseUrl);
  if (baseUrl.endsWith('/chat/completions')) return baseUrl;
  if (baseUrl.endsWith('/messages')) {
    baseUrl = baseUrl.slice(0, -'/messages'.length);
  }
  if ((providerId === 'gemini' || wireProtocol === 'genai') && !baseUrl.includes('/openai')) {
    if (baseUrl.endsWith('/v1beta')) return `${baseUrl}/openai/chat/completions`;
    return `${baseUrl}/v1beta/openai/chat/completions`;
  }
  if (baseUrl.endsWith('/v1') || baseUrl.endsWith('/openai') || baseUrl.endsWith('/v1beta')) {
    return `${baseUrl}/chat/completions`;
  }
  return `${baseUrl}/v1/chat/completions`;
}

export function resolveAnthropicMessagesUrl(rawBaseUrl) {
  let baseUrl = trimTrailingSlashes(rawBaseUrl || 'https://api.anthropic.com/v1');
  validateUpstreamUrl(baseUrl);
  if (baseUrl.endsWith('/messages')) return baseUrl;
  if (baseUrl.endsWith('/chat/completions')) {
    baseUrl = baseUrl.slice(0, -'/chat/completions'.length);
  }
  if (baseUrl.endsWith('/v1') || baseUrl.endsWith('/v1beta') || baseUrl.endsWith('/anthropic')) {
    return `${baseUrl}/messages`;
  }
  return `${baseUrl}/v1/messages`;
}

export function resolveGenAiUrl(rawBaseUrl, actualModelId, isStream) {
  let baseUrl = trimTrailingSlashes(rawBaseUrl || 'https://generativelanguage.googleapis.com');
  validateUpstreamUrl(baseUrl);
  const safeModelId = validateGenAiModelId(actualModelId);
  if (baseUrl.endsWith('/v1beta')) {
    baseUrl = baseUrl.slice(0, -'/v1beta'.length);
  }
  const action = isStream ? 'streamGenerateContent?alt=sse' : 'generateContent';
  return `${baseUrl}/v1beta/models/${encodeURIComponent(safeModelId)}:${action}`;
}

export function formatDurationHuman(ms) {
  if (!Number.isFinite(ms) || ms <= 0) return 'now';
  const totalSec = Math.max(1, Math.ceil(ms / 1000));
  const hours = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  if (hours > 0) return mins > 0 ? `${hours}h ${mins}m` : `${hours}h`;
  if (mins > 0) return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`;
  return `${secs}s`;
}

export function buildExhaustedPoolErrorMessage(usable, health, nowMs = Date.now()) {
  if (!Array.isArray(usable) || usable.length === 0) return BYOK_SETUP_ERROR;
  const ids = usable.filter(Boolean).map((s) => s.id);
  const earliestResetMs = health ? health.getEarliestHardBlockResetMs(ids, nowMs) : 0;
  if (earliestResetMs > 0) {
    return `All ${usable.length} enabled API key profile(s) are exhausted or invalid (next reset in ${formatDurationHuman(earliestResetMs)}). Re-import a fresh key or restart the proxy.`;
  }
  return `All ${usable.length} enabled API key profile(s) are exhausted or invalid. Re-import a fresh key or restart the proxy.`;
}

// ============================================================================
// 2. Profile Health, Reset-Time Parsing & Failover Classification
// ============================================================================

export const STATUS_HEALTHY = 'healthy';
export const STATUS_EXHAUSTED = 'exhausted';
export const STATUS_RATE_LIMITED = 'rate_limited';
export const STATUS_AUTH_ERROR = 'auth_error';
export const STATUS_SERVER_ERROR = 'server_error';
export const STATUS_MODEL_ERROR = 'model_error';
export const STATUS_NETWORK_ERROR = 'network_error';
export const STATUS_CLIENT_ERROR = 'client_error';

const MAX_SWITCH_EVENTS = 10;
const MAX_PARSED_RESET_MS = 7 * 86_400_000;

const RELATIVE_HMS_RE =
  /\bin\s+(\d+)\s*h(?:ours?|rs?)?\b(?:\s*(?:,|and)?\s*(\d+)\s*m(?:in(?:utes?|s)?)?\b)?(?:\s*(?:,|and)?\s*(\d+)\s*s(?:ec(?:onds?|s)?)?\b)?/i;
const RELATIVE_MS_RE =
  /\bin\s+(\d+)\s*m(?:in(?:utes?|s)?)?\b(?:\s*(?:,|and)?\s*(\d+)\s*s(?:ec(?:onds?|s)?)?\b)?/i;
const RELATIVE_S_RE =
  /(?:\bin|retry(?:\s+again)?\s+in)\s+(\d+(?:\.\d+)?)\s*(s(?:ec(?:onds?|s)?)?|m(?:in(?:utes?|s)?)?|h(?:ours?|rs?)?)\b/i;
const UTC_CLOCK_RE = /resets?\s+(?:at\s+)?(\d{1,2}):(\d{2})(?::(\d{2}))?\s*UTC\b/i;
const ISO_UTC_RE = /(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.\d+)?Z/;

function clampCooldown(ms) {
  if (!Number.isFinite(ms) || ms <= 0) return 300_000;
  if (ms < 30_000) return 30_000;
  return Math.min(ms, 86_400_000);
}

function clampParsedReset(ms) {
  if (ms < 15_000) return 15_000;
  return Math.min(ms, MAX_PARSED_RESET_MS);
}

function parseIntSafe(s) {
  if (!s) return 0;
  const n = Number.parseInt(s, 10);
  return Number.isFinite(n) ? n : 0;
}

function containsAny(haystack, needles) {
  if (!haystack) return false;
  for (const needle of needles) {
    if (needle && haystack.includes(needle)) return true;
  }
  return false;
}

export function extractJsonStringField(json, field) {
  if (!json || typeof json !== 'string' || !field) return '';
  try {
    const parsed = JSON.parse(json);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      if (Object.prototype.hasOwnProperty.call(parsed, field) && typeof parsed[field] === 'string') {
        return parsed[field].trim();
      }
      if (
        parsed.error &&
        typeof parsed.error === 'object' &&
        !Array.isArray(parsed.error) &&
        Object.prototype.hasOwnProperty.call(parsed.error, field) &&
        typeof parsed.error[field] === 'string'
      ) {
        return parsed.error[field].trim();
      }
      return '';
    }
  } catch {
    // Fallback to safe scanner for truncated/non-JSON payloads
  }

  const needle = `"${field}"`;
  let searchFrom = 0;
  while (searchFrom < json.length) {
    const idx = json.indexOf(needle, searchFrom);
    if (idx < 0) return '';
    let pos = idx + needle.length;
    while (pos < json.length && /\s/.test(json[pos])) pos++;
    if (pos >= json.length || json[pos] !== ':') {
      searchFrom = idx + needle.length;
      continue;
    }
    pos++;
    while (pos < json.length && /\s/.test(json[pos])) pos++;
    if (pos >= json.length || json[pos] !== '"') {
      // Non-string value (null, number, bool, object, array): do NOT grab next key/string!
      searchFrom = pos + 1;
      continue;
    }
    let out = '';
    let escaped = false;
    for (let i = pos + 1; i < json.length; i++) {
      const c = json[i];
      if (escaped) {
        out += c;
        escaped = false;
      } else if (c === '\\') {
        escaped = true;
      } else if (c === '"') {
        break;
      } else {
        out += c;
      }
    }
    return out.trim();
  }
  return '';
}

export function redactSensitiveTokens(text, extraSecrets = []) {
  if (!text || typeof text !== 'string') return '';
  let out = text
    .replace(/(https?:\/\/)([^/@\s]+)@/gi, '$1[REDACTED]@')
    .replace(/((?:Bearer|Basic)\s+)[A-Za-z0-9._~+/-]+=*/gi, '$1[REDACTED]')
    .replace(/((?:x-api-key|x-goog-api-key|api[-_]?key)\s*[:=]\s*["']?)[A-Za-z0-9._~+/-]{4,}/gi, '$1[REDACTED]')
    .replace(/([?&](?:key|api_key|apikey|token|access_token)=)[^&\s'"}\]]+/gi, '$1[REDACTED]')
    .replace(
      /\b(sk-[A-Za-z0-9_-]{8,}|AIza[0-9A-Za-z_-]{16,}|ya29\.[0-9A-Za-z._-]{10,}|gsk_[0-9A-Za-z_-]{10,}|xai-[0-9A-Za-z_-]{10,}|hf_[0-9A-Za-z_-]{10,}|r8_[0-9A-Za-z_-]{10,})\b/g,
      '[REDACTED]',
    );
  if (Array.isArray(extraSecrets) && extraSecrets.length > 0) {
    const uniq = Array.from(
      new Set(
        extraSecrets
          .filter((s) => typeof s === 'string' && s.trim().length >= 6)
          .map((s) => s.trim()),
      ),
    ).sort((a, b) => b.length - a.length);
    for (const secret of uniq) {
      if (out.includes(secret)) {
        out = out.split(secret).join('[REDACTED]');
      }
    }
  }
  return out;
}

function extractShortError(body, extraSecrets = []) {
  if (!body || typeof body !== 'string') return '';
  const trimmed = body.trim();
  if (!trimmed) return '';
  let extracted = extractJsonStringField(trimmed, 'message');
  if (!extracted) extracted = extractJsonStringField(trimmed, 'detail');
  const clean = redactSensitiveTokens((extracted || trimmed).replace(/\s+/g, ' '), extraSecrets);
  return clean.length > 140 ? `${clean.slice(0, 140)}...` : clean;
}

function formatReason(statusCode, label, preview) {
  if (!preview) return `HTTP ${statusCode} (${label})`;
  return `HTTP ${statusCode} (${label}): ${preview}`;
}

const PERMANENT_BLOCK_EXPIRY_MS = 3_600_000;
const QUOTA_ERROR_CODES = [
  'insufficient_quota',
  'insufficient_credits',
  'billing_hard_limit_reached',
  'credit_balance_too_low',
  'payment_required',
  'quota_exceeded',
  'resource_exhausted',
];
const AUTH_ERROR_CODES = [
  'invalid_api_key',
  'api_key_invalid',
  'authentication_error',
  'invalid_authentication',
  'unauthorized',
  'invalid_api_key_error',
];
const MODEL_ERROR_CODES = ['model_not_found', 'not_found_error', 'model_not_available'];

function extractStructuredErrorCodes(responseBody) {
  if (!responseBody || typeof responseBody !== 'string') return [];
  try {
    const parsed = JSON.parse(responseBody);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return [];
    const out = [];
    const add = (v) => {
      if (typeof v === 'string' && v.trim()) out.push(v.trim().toLowerCase());
    };
    add(parsed.code);
    add(parsed.type);
    add(parsed.status);
    if (parsed.error && typeof parsed.error === 'object' && !Array.isArray(parsed.error)) {
      add(parsed.error.code);
      add(parsed.error.type);
      add(parsed.error.status);
    } else {
      add(parsed.error);
    }
    return out;
  } catch {
    return [];
  }
}

function structuredCodesMatch(codes, needles) {
  return codes.some((code) => needles.includes(code));
}

function finitePermanentCooldown(baseCd, floorMs) {
  return Math.max(baseCd, floorMs, PERMANENT_BLOCK_EXPIRY_MS);
}

export function extractProviderJsonError(parsed) {
  if (!parsed || typeof parsed !== 'object') return '';
  if (parsed.error != null) {
    if (typeof parsed.error === 'string' && parsed.error.trim()) return parsed.error;
    if (typeof parsed.error === 'object' && typeof parsed.error.message === 'string' && parsed.error.message.trim()) {
      return parsed.error.message;
    }
    return 'Provider returned an error';
  }
  if (typeof parsed.type === 'string' && parsed.type.toLowerCase() === 'error') {
    if (typeof parsed.message === 'string' && parsed.message.trim()) return parsed.message;
    return 'Provider returned an error';
  }
  return '';
}

function parseRetryAfterMs(retryAfterHeader, nowMs) {
  if (!retryAfterHeader || typeof retryAfterHeader !== 'string') return 0;
  const trimmed = retryAfterHeader.trim();
  if (!trimmed) return 0;
  if (/^\d+$/.test(trimmed)) {
    const sec = Number.parseInt(trimmed, 10);
    const ms = sec * 1000;
    return ms > 0 ? clampParsedReset(ms) : 0;
  }
  const parsedMs = Date.parse(trimmed);
  if (Number.isFinite(parsedMs)) {
    const delta = parsedMs - nowMs;
    if (delta > 0) return clampParsedReset(delta);
  }
  return 0;
}

export function parseResetDurationMs(retryAfterHeader, responseBody, nowMs = Date.now()) {
  const hdrMs = parseRetryAfterMs(retryAfterHeader, nowMs);
  if (hdrMs > 0) return hdrMs;
  if (!responseBody || typeof responseBody !== 'string' || !responseBody.trim()) return 0;

  const mHms = RELATIVE_HMS_RE.exec(responseBody);
  if (mHms) {
    const h = parseIntSafe(mHms[1]);
    const m = parseIntSafe(mHms[2]);
    const s = parseIntSafe(mHms[3]);
    const ms = (h * 3600 + m * 60 + s) * 1000;
    if (ms > 0) return clampParsedReset(ms);
  }

  const mMs = RELATIVE_MS_RE.exec(responseBody);
  if (mMs) {
    const m = parseIntSafe(mMs[1]);
    const s = parseIntSafe(mMs[2]);
    const ms = (m * 60 + s) * 1000;
    if (ms > 0) return clampParsedReset(ms);
  }

  const mS = RELATIVE_S_RE.exec(responseBody);
  if (mS) {
    const val = Number.parseFloat(mS[1]);
    if (Number.isFinite(val)) {
      const unit = mS[2].toLowerCase();
      const mult = unit.startsWith('h') ? 3_600_000 : unit.startsWith('m') ? 60_000 : 1000;
      const ms = Math.round(val * mult);
      if (ms > 0) return clampParsedReset(ms);
    }
  }

  const mUtc = UTC_CLOCK_RE.exec(responseBody);
  if (mUtc) {
    const hour = parseIntSafe(mUtc[1]);
    const min = parseIntSafe(mUtc[2]);
    const sec = parseIntSafe(mUtc[3]);
    if (hour >= 0 && hour <= 23 && min >= 0 && min <= 59 && sec >= 0 && sec <= 59) {
      const d = new Date(nowMs);
      let target = Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), hour, min, sec, 0);
      if (target <= nowMs) target += 86_400_000;
      return clampParsedReset(target - nowMs);
    }
  }

  const mIso = ISO_UTC_RE.exec(responseBody);
  if (mIso) {
    const parsed = Date.parse(`${mIso[1]}Z`);
    if (Number.isFinite(parsed)) {
      const delta = parsed - nowMs;
      if (delta > 0) return clampParsedReset(delta);
    }
  }

  return 0;
}

export function classifyHttpFailure(
  statusCode,
  responseBody,
  retryAfterHeader,
  configuredCooldownMs,
  nowMs = Date.now(),
  extraSecrets = [],
) {
  const baseCd = clampCooldown(configuredCooldownMs);
  const bodyLower = typeof responseBody === 'string' ? responseBody.toLowerCase() : '';
  const preview = extractShortError(responseBody, extraSecrets);
  const codes = extractStructuredErrorCodes(responseBody);

  if (statusCode === 401) {
    const cd = finitePermanentCooldown(baseCd, 86_400_000);
    return {
      shouldFailover: true,
      category: STATUS_AUTH_ERROR,
      cooldownMs: cd,
      shortReason: formatReason(statusCode, 'Invalid/expired API key', preview),
      statusCode,
      permanent: true,
    };
  }
  if (statusCode === 402) {
    const cd = finitePermanentCooldown(baseCd, 86_400_000);
    return {
      shouldFailover: true,
      category: STATUS_EXHAUSTED,
      cooldownMs: cd,
      shortReason: formatReason(statusCode, 'Credit/payment required', preview),
      statusCode,
      permanent: true,
    };
  }
  if (statusCode === 403) {
    if (structuredCodesMatch(codes, QUOTA_ERROR_CODES)) {
      const resetMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs);
      if (resetMs > 0) {
        return {
          shouldFailover: true,
          category: STATUS_EXHAUSTED,
          cooldownMs: resetMs,
          shortReason: formatReason(statusCode, 'Quota/credit exhausted', preview),
          statusCode,
          permanent: false,
        };
      }
      return {
        shouldFailover: true,
        category: STATUS_EXHAUSTED,
        cooldownMs: finitePermanentCooldown(baseCd, 86_400_000),
        shortReason: formatReason(statusCode, 'Quota/access denied', preview),
        statusCode,
        permanent: true,
      };
    }
    return {
      shouldFailover: true,
      category: STATUS_AUTH_ERROR,
      cooldownMs: finitePermanentCooldown(baseCd, PERMANENT_BLOCK_EXPIRY_MS),
      shortReason: formatReason(statusCode, 'API key rejected', preview),
      statusCode,
      permanent: true,
    };
  }
  if (statusCode === 429) {
    const explicitExhaustion = containsAny(bodyLower, [
      'insufficient_quota',
      'exceeded your current quota',
      'credit',
      'balance',
      'billing',
      'spend limit',
      'budget',
      'payment',
      'used up',
      'daily limit',
      'free usage',
      'monthly limit',
      'usage limit',
      'out of credits',
      'perday',
      'per day',
      'rpd',
      'resets at',
    ]);
    const isPerMinuteBurst = containsAny(bodyLower, [
      'per minute',
      'perminute',
      'rpm',
      'tpm',
      'requests per minute',
      'tokens per minute',
      'too many requests per',
    ]);
    const quotaHint = containsAny(bodyLower, ['quota', 'resource_exhausted']);

    if (explicitExhaustion || (quotaHint && !isPerMinuteBurst)) {
      const resetMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs);
      if (resetMs > 0) {
        return {
          shouldFailover: true,
          category: STATUS_EXHAUSTED,
          cooldownMs: resetMs,
          shortReason: formatReason(statusCode, 'Quota/credit exhausted', preview),
          statusCode,
          permanent: false,
        };
      }
      return {
        shouldFailover: true,
        category: STATUS_EXHAUSTED,
        cooldownMs: finitePermanentCooldown(baseCd, 21_600_000),
        shortReason: formatReason(statusCode, 'Quota/credit exhausted', preview),
        statusCode,
        permanent: true,
      };
    }

    const retryMs = parseResetDurationMs(retryAfterHeader, responseBody, nowMs);
    const cd = retryMs > 0 ? Math.min(retryMs, 1_800_000) : Math.min(baseCd, 60_000);
    return {
      shouldFailover: true,
      category: STATUS_RATE_LIMITED,
      cooldownMs: cd,
      shortReason: formatReason(statusCode, 'Rate limited', preview),
      statusCode,
      permanent: false,
    };
  }
  if (
    statusCode === 500 ||
    statusCode === 502 ||
    statusCode === 503 ||
    statusCode === 504 ||
    (statusCode >= 520 && statusCode <= 529)
  ) {
    return {
      shouldFailover: true,
      category: STATUS_SERVER_ERROR,
      cooldownMs: Math.min(baseCd, 30_000),
      shortReason: formatReason(statusCode, 'Upstream server error', preview),
      statusCode,
      permanent: false,
    };
  }
  if ((statusCode === 400 || statusCode === 422) && isMaxOutputTokensValidationError(statusCode, responseBody) && !structuredCodesMatch(codes, QUOTA_ERROR_CODES)) {
    return {
      shouldFailover: false,
      category: STATUS_CLIENT_ERROR,
      cooldownMs: 0,
      shortReason: formatReason(statusCode, 'Bad request', preview),
      statusCode,
      permanent: false,
    };
  }
  if (statusCode === 400 || statusCode === 404) {
    if (structuredCodesMatch(codes, QUOTA_ERROR_CODES)) {
      return {
        shouldFailover: true,
        category: STATUS_EXHAUSTED,
        cooldownMs: finitePermanentCooldown(baseCd, PERMANENT_BLOCK_EXPIRY_MS),
        shortReason: formatReason(statusCode, 'Credit/billing exhausted', preview),
        statusCode,
        permanent: true,
      };
    }
    if (structuredCodesMatch(codes, AUTH_ERROR_CODES)) {
      return {
        shouldFailover: true,
        category: STATUS_AUTH_ERROR,
        cooldownMs: finitePermanentCooldown(baseCd, PERMANENT_BLOCK_EXPIRY_MS),
        shortReason: formatReason(statusCode, 'Invalid/expired API key', preview),
        statusCode,
        permanent: true,
      };
    }
    if (statusCode === 404 || structuredCodesMatch(codes, MODEL_ERROR_CODES)) {
      return {
        shouldFailover: true,
        category: STATUS_MODEL_ERROR,
        cooldownMs: 30_000,
        shortReason: formatReason(statusCode, 'Model unavailable', preview),
        statusCode,
        permanent: false,
      };
    }
    return {
      shouldFailover: false,
      category: STATUS_CLIENT_ERROR,
      cooldownMs: 0,
      shortReason: formatReason(statusCode, 'Bad request', preview),
      statusCode,
      permanent: false,
    };
  }
  return {
    shouldFailover: false,
    category: STATUS_CLIENT_ERROR,
    cooldownMs: 0,
    shortReason: formatReason(statusCode, 'HTTP error', preview),
    statusCode,
    permanent: false,
  };
}

const OUTPUT_LIMIT_RECOVERY_MARKER = '[Output Limit Recovery]';
const OUTPUT_LIMIT_RECOVERY_REMINDER =
  '\n\n[Output Limit Recovery] Your previous response attempt was discarded because combined reasoning and output exceeded the output token limit. Keep reasoning concise and do NOT batch multiple large write_file/edit_file calls in parallel in a single turn. Write or edit at most ONE file per turn (or split a very large file into smaller chunks across turns) so the complete tool call fits within the output limit.';
const DEFAULT_CLOUD_MAX_OUTPUT_TOKENS = 32768;
const DEFAULT_COMMAND_CODE_OUTPUT_TOKENS = 64000;
const MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS = 65536;
const outputLimitCaps = new Map();

function outputLimitKey(profileId, modelId) {
  return `${String(profileId || '').trim().toLowerCase()}::${String(modelId || '').trim().toLowerCase()}`;
}

export function getLearnedOutputLimitCap(profileId, modelId) {
  return outputLimitCaps.get(outputLimitKey(profileId, modelId)) || 0;
}

export function recordOutputLimitCap(profileId, modelId, capTokens) {
  if (!Number.isFinite(capTokens) || capTokens < 256) return;
  const key = outputLimitKey(profileId, modelId);
  const prev = outputLimitCaps.get(key);
  if (prev === undefined || capTokens < prev) outputLimitCaps.set(key, Math.trunc(capTokens));
}

export function knownMaxOutputCap(modelId) {
  let m = String(modelId || '').trim().toLowerCase();
  const idx = m.lastIndexOf('/');
  if (idx >= 0) m = m.slice(idx + 1);
  if (!m) return 0;
  if (m === 'gpt-4o' || m.startsWith('gpt-4o-') || m === 'chatgpt-4o-latest') return 16384;
  if (
    m.startsWith('gpt-4-turbo') ||
    m.startsWith('gpt-4-0125') ||
    m.startsWith('gpt-4-1106') ||
    m.startsWith('gpt-4-vision') ||
    m === 'gpt-4-0613' ||
    m === 'gpt-4' ||
    m.startsWith('gpt-3.5-turbo')
  ) return 4096;
  if (m.startsWith('claude-3-5-') || m.startsWith('claude-3.5-')) return 8192;
  if (m.startsWith('claude-3-opus') || m.startsWith('claude-3-sonnet') || m.startsWith('claude-3-haiku')) return 4096;
  if (m === 'claude-opus-4-20250514' || m.startsWith('claude-opus-4-0') || m.startsWith('claude-opus-4-1')) return 32000;
  return 0;
}

export function resolveEffectiveOutboundMaxTokens(cand, actualModelId, cloudCodeReq, learnedCap = 0) {
  const inner = isPlainObject(cloudCodeReq?.request) ? cloudCodeReq.request : cloudCodeReq;
  let reqMax = 0;
  const genCfg = isPlainObject(inner?.generationConfig)
    ? inner.generationConfig
    : isPlainObject(inner?.generation_config)
      ? inner.generation_config
      : null;
  if (genCfg) {
    const v = typeof genCfg.maxOutputTokens === 'number' ? genCfg.maxOutputTokens : genCfg.max_output_tokens;
    if (Number.isFinite(v) && v > 0) reqMax = Math.trunc(v);
  }
  let modelMax = 0;
  let modelCtx = 0;
  const raw = cand?.rawJson;
  if (isPlainObject(raw) && Array.isArray(raw.models)) {
    const target = String(actualModelId || '').trim().toLowerCase();
    for (const m of raw.models) {
      if (isPlainObject(m) && String(m.modelId || '').trim().toLowerCase() === target) {
        const mt = Number(m.maxOutputTokens);
        if (Number.isFinite(mt) && mt > 0) modelMax = Math.trunc(mt);
        const ctx = Number(m.maxTokens);
        if (Number.isFinite(ctx) && ctx > 0) modelCtx = Math.trunc(ctx);
        break;
      }
    }
  }
  let desired = Math.max(reqMax, modelMax);
  const proto = String(cand?.wireProtocol || '').trim().toLowerCase();
  let floor = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS;
  let ceil = MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS;
  if (proto === 'commandcode') {
    floor = DEFAULT_COMMAND_CODE_OUTPUT_TOKENS;
    ceil = 65536;
  } else if (proto === 'anthropic') {
    floor = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS;
    ceil = 64000;
  }
  if (desired < floor) desired = floor;
  if (desired > ceil) desired = ceil;
  if (modelCtx > 0) {
    const ctxCap = Math.max(4096, Math.trunc(modelCtx / 2));
    if (desired > ctxCap) desired = ctxCap;
  }
  const knownCap = knownMaxOutputCap(actualModelId);
  if (knownCap > 0 && desired > knownCap) desired = knownCap;
  if (learnedCap > 0 && desired > learnedCap) desired = learnedCap;
  return desired;
}

export function applyOutboundMaxOutputTokens(cloudCodeReq, maxOut) {
  if (!isPlainObject(cloudCodeReq) || !(maxOut > 0)) return cloudCodeReq;
  const cloned = { ...cloudCodeReq };
  const cfgKey = cloned.generation_config && !cloned.generationConfig ? 'generation_config' : 'generationConfig';
  const genCfg = isPlainObject(cloned[cfgKey]) ? { ...cloned[cfgKey] } : {};
  cloned[cfgKey] = genCfg;
  if (cfgKey === 'generation_config') genCfg.max_output_tokens = maxOut;
  else genCfg.maxOutputTokens = maxOut;
  return cloned;
}

const OUT_TOKEN_MARKERS = [
  'max_tokens',
  'max_completion_tokens',
  'max_output_tokens',
  'maxoutputtokens',
  'max output tokens',
  'output token',
  'output_tokens',
  'completion tokens',
  'completion_tokens',
];
const OUT_TOKEN_EXCLUDES = ['required', 'unsupported', 'unknown parameter'];
const OUT_LIMIT_CUES = ['too large', 'too high', 'exceed', 'maximum', 'greater than', 'above', 'more than', 'out of range'];
const OUT_CAP_PATTERNS = [
  /(?:<=|less than or equal to|at most|up to|max(?:imum)?(?:\s+(?:allowed|value|tokens?|limit|is|of))*\s*(?:[:=]\s*)?(?:is\s+)?)\s*(\d{1,3}(?:,\d{3})+|\d+)/i,
  /(?:>|greater than|more than|above|exceed(?:s|ed)?|cannot exceed|must not exceed|higher than)\s+(\d{1,3}(?:,\d{3})+|\d+)/i,
  /(?:range|between)\s*[\[(]?\s*\d+\s*(?:,|and|\.\.)\s*(\d{1,3}(?:,\d{3})+|\d+)\s*[\])]?/i,
  /limit(?:ed)?\s+to\s+(\d{1,3}(?:,\d{3})+|\d+)/i,
  /supports?\s+(?:up to|at most)\s+(\d{1,3}(?:,\d{3})+|\d+)/i,
  /(?:max_tokens|max_completion_tokens|max_output_tokens|maxoutputtokens|max output tokens|output tokens?|completion tokens?)[^0-9]{0,30}(?:is|of|=|:)\s*(\d{1,3}(?:,\d{3})+|\d+)/i,
  /remaining context[^0-9]{0,40}(\d{1,3}(?:,\d{3})+|\d+)/i,
  /context length[^0-9]{0,40}(?:\([^)]*?(\d{1,3}(?:,\d{3})+|\d+)\s+in[^)]*\)|(\d{1,3}(?:,\d{3})+|\d+))/i,
];

function parseOutputTokenNum(raw) {
  const clean = String(raw || '').replace(/,/g, '').trim();
  if (!/^\d+$/.test(clean)) return 0;
  const n = Number(clean);
  return Number.isSafeInteger(n) && n > 0 ? n : 0;
}

export function isMaxOutputTokensValidationError(status, body) {
  if (status !== 400 && status !== 422) return false;
  const lower = typeof body === 'string' ? body.toLowerCase() : '';
  if (!lower) return false;
  if (!OUT_TOKEN_MARKERS.some((m) => lower.includes(m))) return false;
  if (OUT_TOKEN_EXCLUDES.some((e) => lower.includes(e))) return false;
  return true;
}

export function parseMaxOutputTokensLimitError(status, body, currentMax) {
  if (!isMaxOutputTokensValidationError(status, body)) return 0;
  const lower = body.toLowerCase();
  const cur = currentMax > 0 ? Math.trunc(currentMax) : MAX_CLOUD_OUTBOUND_OUTPUT_TOKENS;
  for (const re of OUT_CAP_PATTERNS) {
    const flags = re.flags.includes('g') ? re.flags : `${re.flags}g`;
    const gre = new RegExp(re.source, flags);
    let m;
    while ((m = gre.exec(lower)) !== null) {
      for (let i = 1; i < m.length; i++) {
        const n = parseOutputTokenNum(m[i]);
        if (n >= 256 && n < cur) return n;
      }
    }
  }
  if (!OUT_LIMIT_CUES.some((c) => lower.includes(c))) return 0;
  const numRe = /\d{1,3}(?:,\d{3})+|\d+/g;
  let nm;
  while ((nm = numRe.exec(lower)) !== null) {
    const n = parseOutputTokenNum(nm[0]);
    if (n >= 256 && n < cur) {
      if (n === 4096 || n === 8192 || n === 16384 || n === 32000 || n === 32768 || n === 64000 || n === 65536 || n < cur / 2) {
        return n;
      }
    }
  }
  if (cur > 4096) {
    for (const tier of [32768, 16384, 8192, 4096]) {
      if (tier < cur) return tier;
    }
  }
  return 0;
}

export function getPayloadOutputTokenCap(proto, payload) {
  if (!isPlainObject(payload)) return 0;
  const p = String(proto || '').trim().toLowerCase();
  if (p === 'commandcode') {
    const mt = Number(payload.params?.max_tokens);
    return Number.isFinite(mt) && mt > 0 ? Math.trunc(mt) : 0;
  }
  if (p === 'openai_responses') {
    const v = Number(payload.max_output_tokens ?? payload.max_tokens);
    return Number.isFinite(v) && v > 0 ? Math.trunc(v) : 0;
  }
  if (p === 'genai') {
    const gc = payload.generationConfig || payload.generation_config;
    const v = Number(gc?.maxOutputTokens ?? gc?.max_output_tokens);
    return Number.isFinite(v) && v > 0 ? Math.trunc(v) : 0;
  }
  if (p === 'anthropic') {
    const v = Number(payload.max_tokens);
    return Number.isFinite(v) && v > 0 ? Math.trunc(v) : 0;
  }
  const v = Number(payload.max_completion_tokens ?? payload.max_tokens);
  return Number.isFinite(v) && v > 0 ? Math.trunc(v) : 0;
}

export function applyPayloadOutputTokenCap(proto, payload, newCap) {
  if (!isPlainObject(payload) || !(newCap > 0)) return false;
  const p = String(proto || '').trim().toLowerCase();
  const cap = Math.trunc(newCap);
  if (p === 'commandcode') {
    payload.params = isPlainObject(payload.params) ? payload.params : {};
    payload.params.max_tokens = cap;
  } else if (p === 'openai_responses') {
    payload.max_output_tokens = cap;
    delete payload.max_tokens;
  } else if (p === 'genai') {
    const cfgKey = payload.generation_config && !payload.generationConfig ? 'generation_config' : 'generationConfig';
    payload[cfgKey] = isPlainObject(payload[cfgKey]) ? payload[cfgKey] : {};
    if (cfgKey === 'generation_config') payload[cfgKey].max_output_tokens = cap;
    else payload[cfgKey].maxOutputTokens = cap;
  } else if (p === 'anthropic') {
    payload.max_tokens = cap;
    const think = payload.thinking;
    if (isPlainObject(think) && String(think.type || '').toLowerCase() === 'enabled') {
      const budget = Number(think.budget_tokens) || 0;
      if (budget >= cap) {
        if (cap <= 1024) {
          delete payload.thinking;
        } else {
          const shrink = Math.min(4096, Math.trunc(cap / 2));
          const newBudget = Math.max(1024, cap - shrink);
          if (newBudget >= cap) delete payload.thinking;
          else payload.thinking = { ...think, budget_tokens: newBudget };
        }
      }
    }
  } else {
    if (Object.prototype.hasOwnProperty.call(payload, 'max_completion_tokens')) {
      payload.max_completion_tokens = cap;
      delete payload.max_tokens;
    } else {
      payload.max_tokens = cap;
      delete payload.max_completion_tokens;
    }
  }
  return true;
}

export function detectOutputTokenLimitRetry(cloudCodeReq) {
  if (!isPlainObject(cloudCodeReq)) return { isRetry: false, retriesRemaining: -1 };
  const inner = isPlainObject(cloudCodeReq.request) ? cloudCodeReq.request : cloudCodeReq;
  const contents = Array.isArray(inner.contents) ? inner.contents : [];
  for (let i = contents.length - 1; i >= 0; i--) {
    const turn = contents[i];
    if (!isPlainObject(turn)) continue;
    const role = String(turn.role || '').trim().toLowerCase();
    if (role === 'model') break;
    const parts = Array.isArray(turn.parts) ? turn.parts : [];
    for (const part of parts) {
      if (!isPlainObject(part)) continue;
      const txt = typeof part.text === 'string' ? part.text.toLowerCase() : '';
      if (!txt) continue;
      if (
        txt.includes('exceeded the output token limit') ||
        txt.includes('please keep your reasoning and response shorter')
      ) {
        const m = /retries remaining:\s*(\d+)/i.exec(txt);
        return { isRetry: true, retriesRemaining: m ? Number(m[1]) : -1 };
      }
    }
  }
  return { isRetry: false, retriesRemaining: -1 };
}

export function stepDownEffortForOutputRetry(effort, retriesRemaining, supportedEfforts) {
  const norm = normalizeEffortValue(effort);
  if (!norm || norm === 'none') return norm;
  const list = Array.isArray(supportedEfforts)
    ? supportedEfforts.map((e) => normalizeEffortValue(e)).filter(Boolean)
    : [];
  const hasSupported = Array.isArray(supportedEfforts) && list.length > 0;
  if (hasSupported) {
    const unique = [...new Set(list)];
    const lowest = () => unique[0];
    const stepOne = (t) => {
      switch (normalizeEffortValue(t)) {
        case 'max': case 'xhigh': return 'high';
        case 'high': return 'medium';
        case 'medium': return 'low';
        case 'low': return unique.includes('none') ? 'none' : lowest();
        default: return lowest();
      }
    };
    const rank = { none: 0, minimal: 1, low: 2, medium: 3, high: 4, xhigh: 5, max: 6 };
    let target = norm;
    if (retriesRemaining >= 3) target = stepOne(norm);
    else if (retriesRemaining === 2) {
      if ((rank[norm] || 0) > (rank.low || 2)) target = unique.includes('low') ? 'low' : lowest();
    } else {
      target = unique.includes('none') ? 'none' : lowest();
    }
    return clampEffortForSupported(target, unique);
  }
  if (retriesRemaining >= 3) {
    if (norm === 'max' || norm === 'xhigh') return 'high';
    if (norm === 'high') return 'medium';
    if (norm === 'medium') return 'low';
    return 'none';
  }
  if (retriesRemaining === 2) return norm === 'low' || norm === 'minimal' || norm === 'none' ? norm : 'low';
  return 'none';
}

export function applyOutputLimitRecoveryReminder(cloudCodeReq) {
  if (!isPlainObject(cloudCodeReq)) return cloudCodeReq;
  const outer = { ...cloudCodeReq };
  const target = isPlainObject(outer.request) ? { ...outer.request } : outer;
  if (target !== outer) outer.request = target;
  const sysKey = target.system_instruction && !target.systemInstruction ? 'system_instruction' : 'systemInstruction';
  const sysMap = isPlainObject(target[sysKey]) ? { ...target[sysKey] } : null;
  if (!sysMap) {
    target[sysKey] = { parts: [{ text: OUTPUT_LIMIT_RECOVERY_REMINDER.trim() }] };
    return outer;
  }
  target[sysKey] = sysMap;
  const parts = Array.isArray(sysMap.parts) ? sysMap.parts.map((p) => (isPlainObject(p) ? { ...p } : p)) : [];
  for (const part of parts) {
    if (isPlainObject(part) && typeof part.text === 'string' && part.text.includes(OUTPUT_LIMIT_RECOVERY_MARKER)) {
      sysMap.parts = parts;
      return outer;
    }
  }
  for (let i = parts.length - 1; i >= 0; i--) {
    const part = parts[i];
    if (isPlainObject(part) && Object.prototype.hasOwnProperty.call(part, 'text') && part.text !== null && part.text !== undefined) {
      part.text = String(part.text) + OUTPUT_LIMIT_RECOVERY_REMINDER;
      sysMap.parts = parts;
      return outer;
    }
  }
  parts.push({ text: OUTPUT_LIMIT_RECOVERY_REMINDER.trim() });
  sysMap.parts = parts;
  return outer;
}

export function classifyNetworkFailure(err, configuredCooldownMs, extraSecrets = []) {
  const baseCd = clampCooldown(configuredCooldownMs);
  const cd = Math.min(baseCd, 30_000);
  let msg =
    err && typeof err.message === 'string' && err.message.trim()
      ? err.message.trim()
      : err && err.name
        ? err.name
        : 'Network error';
  msg = redactSensitiveTokens(msg.replace(/\s+/g, ' '), extraSecrets);
  if (msg.length > 140) msg = `${msg.slice(0, 140)}...`;
  return {
    shouldFailover: true,
    category: STATUS_NETWORK_ERROR,
    cooldownMs: cd,
    shortReason: `Network error: ${msg}`,
    statusCode: 0,
    permanent: false,
  };
}

function createEmptyState() {
  return {
    status: STATUS_HEALTHY,
    lastError: '',
    lastErrorCode: 0,
    failedAtMs: 0,
    cooldownUntilMs: 0,
    lastSuccessAtMs: 0,
    consecutiveFailures: 0,
    permanent: false,
  };
}

export class AiProfileHealth {
  constructor() {
    this.states = new Map();
    this.recentSwitches = [];
  }

  recordFailure(profileId, decision, nowMs = Date.now()) {
    if (!profileId || !String(profileId).trim() || !decision) return;
    let st = this.states.get(profileId);
    if (!st) {
      st = createEmptyState();
      this.states.set(profileId, st);
    }
    const prevConsec = st.consecutiveFailures;
    st.status = decision.category;
    st.lastError = decision.shortReason || '';
    st.lastErrorCode = decision.statusCode || 0;
    st.failedAtMs = nowMs;
    st.permanent = Boolean(decision.permanent);
    st.consecutiveFailures = prevConsec + 1;

    if (decision.permanent) {
      const cd = decision.cooldownMs > 0 ? decision.cooldownMs : PERMANENT_BLOCK_EXPIRY_MS;
      st.cooldownUntilMs = nowMs + cd;
    } else if (decision.cooldownMs > 0) {
      let effectiveCd = decision.cooldownMs;
      if (decision.category !== STATUS_EXHAUSTED && decision.category !== STATUS_AUTH_ERROR) {
        const mult = 1 << Math.min(prevConsec, 3);
        const scaled = decision.cooldownMs * mult;
        const cap = Math.max(decision.cooldownMs, 300_000);
        effectiveCd = Math.min(scaled, cap);
      }
      st.cooldownUntilMs = nowMs + effectiveCd;
    } else {
      st.cooldownUntilMs = 0;
    }
  }

  recordSuccess(profileId, nowMs = Date.now()) {
    if (!profileId || !String(profileId).trim()) return;
    let st = this.states.get(profileId);
    if (!st) {
      st = createEmptyState();
      this.states.set(profileId, st);
    }
    st.status = STATUS_HEALTHY;
    st.lastError = '';
    st.lastErrorCode = 0;
    st.cooldownUntilMs = 0;
    st.lastSuccessAtMs = nowMs;
    st.consecutiveFailures = 0;
    st.permanent = false;
  }

  clearTransientIfNotExhausted(profileId) {
    if (!profileId || !String(profileId).trim()) return;
    const st = this.states.get(profileId);
    if (
      st &&
      st.status !== STATUS_EXHAUSTED &&
      st.status !== STATUS_AUTH_ERROR &&
      st.status !== STATUS_HEALTHY &&
      !st.permanent
    ) {
      st.status = STATUS_HEALTHY;
      st.lastError = '';
      st.lastErrorCode = 0;
      st.cooldownUntilMs = 0;
      st.consecutiveFailures = 0;
      st.permanent = false;
    }
  }

  recordSwitchEvent(ev) {
    if (!ev) return;
    this.recentSwitches.unshift({
      timestampMs: ev.timestampMs ?? Date.now(),
      fromId: ev.fromId || '',
      fromName: ev.fromName || '',
      toId: ev.toId || '',
      toName: ev.toName || '',
      reason: ev.reason || '',
      modelUsed: ev.modelUsed || '',
    });
    while (this.recentSwitches.length > MAX_SWITCH_EVENTS) {
      this.recentSwitches.pop();
    }
  }

  isHardBlocked(profileId, nowMs = Date.now()) {
    if (!profileId) return false;
    const st = this.states.get(profileId);
    if (!st) return false;
    const hardCategory = st.status === STATUS_EXHAUSTED || st.status === STATUS_AUTH_ERROR;
    if (!hardCategory) return false;
    if (st.cooldownUntilMs > 0 && nowMs < st.cooldownUntilMs) return true;
    if (st.permanent && st.cooldownUntilMs <= 0) return true;
    st.status = STATUS_HEALTHY;
    st.cooldownUntilMs = 0;
    st.permanent = false;
    return false;
  }

  isInCooldown(profileId, nowMs = Date.now()) {
    if (!profileId) return false;
    const st = this.states.get(profileId);
    if (!st) return false;
    if (st.cooldownUntilMs <= 0) return Boolean(st.permanent);
    if (nowMs >= st.cooldownUntilMs) {
      st.status = STATUS_HEALTHY;
      st.cooldownUntilMs = 0;
      st.permanent = false;
      return false;
    }
    return true;
  }

  getCooldownUntilMs(profileId) {
    const st = this.states.get(profileId);
    return st ? st.cooldownUntilMs : 0;
  }

  getEarliestHardBlockResetMs(profileIds, nowMs = Date.now()) {
    if (!Array.isArray(profileIds)) return 0;
    let earliest = 0;
    for (const id of profileIds) {
      if (!this.isHardBlocked(id, nowMs)) continue;
      const st = this.states.get(id);
      if (st && st.cooldownUntilMs > nowMs) {
        const rem = st.cooldownUntilMs - nowMs;
        if (earliest === 0 || rem < earliest) earliest = rem;
      }
    }
    return earliest;
  }

  getState(profileId) {
    const st = this.states.get(profileId);
    return st ? { ...st } : createEmptyState();
  }

  getRecentSwitches() {
    return this.recentSwitches.map((s) => ({ ...s }));
  }

  clearProfile(profileId) {
    if (profileId) this.states.delete(profileId);
  }

  clearAll() {
    this.states.clear();
    this.recentSwitches.length = 0;
  }

  toStatusJson(nowMs = Date.now(), activeProfileId = '') {
    const profiles = {};
    for (const [pid, st] of this.states.entries()) {
      const inCd = this.isInCooldown(pid, nowMs);
      const hardBlocked = this.isHardBlocked(pid, nowMs);
      const remainingMs = !inCd ? 0 : Math.max(0, st.cooldownUntilMs - nowMs);
      profiles[pid] = {
        status: inCd ? st.status : STATUS_HEALTHY,
        inCooldown: inCd,
        permanent: inCd && st.permanent,
        hardBlocked,
        cooldownRemainingMs: remainingMs,
        cooldownUntilMs: inCd ? st.cooldownUntilMs : 0,
        lastError: st.lastError || '',
        lastErrorCode: st.lastErrorCode || 0,
        failedAtMs: st.failedAtMs || 0,
        lastSuccessAtMs: st.lastSuccessAtMs || 0,
        consecutiveFailures: st.consecutiveFailures || 0,
      };
    }
    return {
      ok: true,
      nowMs,
      activeProfileId: activeProfileId || '',
      profiles,
      recentSwitches: this.getRecentSwitches(),
    };
  }
}

// ============================================================================
// 3. Gemini <-> OpenAI / Anthropic / GenAI Wire Translator
// ============================================================================

export const MAX_SSE_LINE_BYTES = 16 * 1024 * 1024;
const VISION_IMAGE_FLAT_TOKENS = 258;


function createToolCallIdTracker() {
  const queues = new Map();
  const latest = new Map();
  return {
    recordCall(name, callId) {
      if (!name || !callId) return;
      let q = queues.get(name);
      if (!q) {
        q = [];
        queues.set(name, q);
      }
      q.push(callId);
      latest.set(name, callId);
    },
    resolveResponseId(name, explicitId) {
      if (explicitId) {
        const q = queues.get(name);
        if (q && q.length > 0) {
          const idx = q.indexOf(explicitId);
          if (idx >= 0) q.splice(idx, 1);
        }
        return explicitId;
      }
      const q = queues.get(name);
      if (q && q.length > 0) {
        return q.shift();
      }
      return latest.get(name) || '';
    },
  };
}

/**
 * Estimates prompt tokens for fallback usage synthesis and countTokens,
 * excluding raw base64 image payloads (charging ~258 vision tokens per image).
 */
export function estimateApproxPromptTokens(payload) {
  if (payload == null) return 0;
  let textChars = 0;
  let imageTokens = 0;

  const walk = (node, depth) => {
    if (node == null || depth > 64) return;
    if (typeof node === 'string') {
      if (node.startsWith('data:image/') && node.includes(';base64,')) {
        imageTokens += VISION_IMAGE_FLAT_TOKENS;
      } else {
        textChars += node.length;
      }
      return;
    }
    if (typeof node === 'number' || typeof node === 'boolean') {
      textChars += String(node).length;
      return;
    }
    if (Array.isArray(node)) {
      for (const item of node) walk(item, depth + 1);
      return;
    }
    if (typeof node === 'object') {
      // Gemini inlineData / inline_data base64 blob
      if (
        (typeof node.mimeType === 'string' || typeof node.mime_type === 'string') &&
        typeof node.data === 'string' &&
        node.data.length > 0
      ) {
        imageTokens += VISION_IMAGE_FLAT_TOKENS;
        return;
      }
      // Anthropic base64 image source
      if (node.type === 'base64' && typeof node.data === 'string' && node.data.length > 0) {
        imageTokens += VISION_IMAGE_FLAT_TOKENS;
        return;
      }
      // OpenAI image_url with data: base64 URI
      if (node.type === 'image_url' && isPlainObject(node.image_url) && typeof node.image_url.url === 'string') {
        if (node.image_url.url.startsWith('data:')) {
          imageTokens += VISION_IMAGE_FLAT_TOKENS;
          return;
        }
      }
      for (const [k, v] of Object.entries(node)) {
        if (k === 'inlineData' || k === 'inline_data') {
          if (isPlainObject(v) && typeof v.data === 'string' && v.data.length > 0) {
            imageTokens += VISION_IMAGE_FLAT_TOKENS;
            continue;
          }
        }
        walk(v, depth + 1);
      }
    }
  };

  walk(payload, 0);
  if (textChars === 0 && imageTokens === 0) return 1;
  return Math.max(1, Math.floor((textChars + 3) / 4) + imageTokens);
}

export function normalizeJsonSchemaType(rawType) {
  if (typeof rawType !== 'string') return '';
  const t = rawType.trim();
  if (!t) return '';
  switch (t.toUpperCase()) {
    case 'OBJECT':
      return 'object';
    case 'STRING':
      return 'string';
    case 'NUMBER':
      return 'number';
    case 'INTEGER':
      return 'integer';
    case 'BOOLEAN':
      return 'boolean';
    case 'ARRAY':
      return 'array';
    case 'NULL':
      return 'null';
    case 'TYPE_UNSPECIFIED':
      return 'string';
    default:
      return t.toLowerCase();
  }
}

export const MAX_SCHEMA_NESTING_DEPTH = 32;

export function normalizeSchemaTypes(node, depth = 0, isPropertiesMap = false) {
  if (depth > MAX_SCHEMA_NESTING_DEPTH) {
    // Bail out gracefully on adversarial/recursive tool schemas instead of blowing the stack
    // or recursing without bound on a self-referential object graph.
    throw new Error(`Tool schema nesting depth exceeded ${MAX_SCHEMA_NESTING_DEPTH}`);
  }
  if (Array.isArray(node)) {
    return node.map((item) => normalizeSchemaTypes(item, depth + 1, false));
  }
  if (isPlainObject(node)) {
    const dst = {};
    for (const [k, v] of Object.entries(node)) {
      // Never copy prototype-polluting keys out of an upstream/client schema.
      if (isDangerousPropKey(k)) continue;
      if (isPropertiesMap) {
        dst[k] = normalizeSchemaTypes(v, depth + 1, false);
        continue;
      }
      if (k === 'type' && typeof v === 'string') {
        const normType = normalizeJsonSchemaType(v);
        dst[k] = node.nullable === true && normType !== 'null' ? [normType, 'null'] : normType;
      } else if (k === 'nullable' || k === 'propertyOrdering') {
        // Omit Gemini-specific flags on schema objects (never stripped inside properties maps).
        continue;
      } else if ((k === 'properties' || k === '$defs' || k === 'definitions') && isPlainObject(v)) {
        dst[k] = normalizeSchemaTypes(v, depth + 1, true);
      } else {
        dst[k] = normalizeSchemaTypes(v, depth + 1, false);
      }
    }
    if (!isPropertiesMap && dst.type === 'array' && !Object.prototype.hasOwnProperty.call(dst, 'items')) {
      dst.items = {};
    }
    return dst;
  }
  return node;
}

function extractPartsText(parts) {
  if (!Array.isArray(parts)) return '';
  const pieces = [];
  for (const p of parts) {
    if (!isPlainObject(p)) continue;
    if (p.thought === true) continue;
    const txt = typeof p.text === 'string' ? p.text : '';
    if (txt) pieces.push(txt);
  }
  return pieces.join('\n');
}

function sanitizeToolCallId(rawId, fallbackPrefix, seq) {
  const id = typeof rawId === 'string' ? rawId.trim() : '';
  if (!id) return `${fallbackPrefix}_${seq}`;
  const cleaned = id.replace(/[^a-zA-Z0-9_-]/g, '_');
  return cleaned || `${fallbackPrefix}_${seq}`;
}

function stringifyToolResponse(respObj) {
  if (respObj == null) return '{}';
  if (typeof respObj === 'string') return respObj;
  try {
    return JSON.stringify(respObj);
  } catch {
    return '{}';
  }
}

function safeParseJsonObject(rawStr) {
  if (typeof rawStr !== 'string' || !rawStr.trim()) return {};
  try {
    const parsed = JSON.parse(rawStr);
    return isPlainObject(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

function parseStrictJsonObject(rawStr) {
  if (typeof rawStr !== 'string' || !rawStr.trim()) return { ok: true, value: {} };
  try {
    const parsed = JSON.parse(rawStr.trim());
    if (!isPlainObject(parsed)) return { ok: false, value: null };
    return { ok: true, value: parsed };
  } catch {
    return { ok: false, value: null };
  }
}

function epochCacheControl() {
  return { type: 'ephemeral' };
}

function shouldCacheAnthropicRequest(profileJson, modelId) {
  if (isPlainObject(profileJson) && profileJson.disablePromptCaching === true) return false;
  const m = String(modelId || '').trim().toLowerCase();
  if (m.includes('claude-2') || m.includes('claude-instant')) return false;
  return true;
}

function shouldCacheOpenRouterAnthropic(providerId, modelId, profileJson) {
  if (String(providerId || '').trim().toLowerCase() !== 'openrouter') return false;
  if (isPlainObject(profileJson) && profileJson.disablePromptCaching === true) return false;
  const m = String(modelId || '').trim().toLowerCase();
  return m.startsWith('anthropic/') || m.startsWith('claude-');
}

function isAnthropicCacheableBlock(b) {
  if (!isPlainObject(b)) return false;
  return ['text', 'tool_use', 'tool_result', 'image', 'document'].includes(b.type);
}

function attachCacheControlToLastBlock(messages, msgIndex) {
  if (!Array.isArray(messages) || msgIndex < 0 || msgIndex >= messages.length) return false;
  const msg = messages[msgIndex];
  if (!isPlainObject(msg) || !Array.isArray(msg.content)) return false;
  for (let i = msg.content.length - 1; i >= 0; i--) {
    const b = msg.content[i];
    if (isAnthropicCacheableBlock(b)) {
      b.cache_control = epochCacheControl();
      return true;
    }
  }
  return false;
}

function stripModelVendorPrefix(modelId) {
  const m = String(modelId || '').trim().toLowerCase();
  const slash = m.lastIndexOf('/');
  return slash >= 0 ? m.slice(slash + 1) : m;
}

function isOpenAiReasoningModel(modelId) {
  const m = stripModelVendorPrefix(modelId);
  return (
    m === 'o1' || m.startsWith('o1-') ||
    m === 'o3' || m.startsWith('o3-') ||
    m === 'o4' || m.startsWith('o4-') ||
    m === 'gpt-5' || m.startsWith('gpt-5-') || m.startsWith('gpt-5.') ||
    m === 'gpt-6' || m.startsWith('gpt-6-') || m.startsWith('gpt-6.')
  );
}

function isStrictOpenAiOSeriesModel(modelId) {
  const m = stripModelVendorPrefix(modelId);
  return (
    m === 'o1' || m.startsWith('o1-') ||
    m === 'o3' || m.startsWith('o3-') ||
    m === 'o4' || m.startsWith('o4-')
  );
}

function modelRejectsNoneEffort(modelId) {
  if (isOpenAiReasoningModel(modelId)) return true;
  const m = stripModelVendorPrefix(modelId);
  return m.includes('deepseek-reasoner') || m.includes('deepseek-r1');
}

function isOpenRouterReasoningReplayModel(modelId, providerId) {
  if (String(providerId || '').trim().toLowerCase() === 'openrouter') return true;
  const m = stripModelVendorPrefix(modelId);
  return (
    m.includes('deepseek') || m.includes('kimi') || m.includes('glm') ||
    m.includes('qwen3') || m.includes('qwq') || m.includes('magistral') ||
    m.includes('k2') || m.includes('thinking')
  );
}

function mapGeminiToolChoice(genReq, forAnthropic = false) {
  const toolCfg = isPlainObject(genReq?.toolConfig)
    ? genReq.toolConfig
    : isPlainObject(genReq?.tool_config)
      ? genReq.tool_config
      : null;
  const fcc = isPlainObject(toolCfg?.functionCallingConfig)
    ? toolCfg.functionCallingConfig
    : isPlainObject(toolCfg?.function_calling_config)
      ? toolCfg.function_calling_config
      : null;
  if (!fcc) return null;
  const mode = String(fcc.mode || '').trim().toUpperCase();
  const allowed = Array.isArray(fcc.allowedFunctionNames)
    ? fcc.allowedFunctionNames
    : Array.isArray(fcc.allowed_function_names)
      ? fcc.allowed_function_names
      : null;
  if (forAnthropic) {
    if (mode === 'NONE') return { type: 'none' };
    if (mode === 'AUTO') return { type: 'auto' };
    if (mode === 'ANY') {
      if (allowed && allowed.length === 1) {
        const onlyFn = typeof allowed[0] === 'string' ? allowed[0].trim() : '';
        if (onlyFn) return { type: 'tool', name: onlyFn };
      }
      return { type: 'any' };
    }
    return null;
  }
  if (mode === 'NONE') return 'none';
  if (mode === 'AUTO') return 'auto';
  if (mode === 'ANY') {
    if (allowed && allowed.length === 1) {
      const onlyFn = typeof allowed[0] === 'string' ? allowed[0].trim() : '';
      if (onlyFn) return { type: 'function', function: { name: onlyFn } };
    }
    return 'required';
  }
  return null;
}

function mapGeminiResponseFormat(genCfg) {
  if (!isPlainObject(genCfg)) return null;
  let mime = typeof genCfg.responseMimeType === 'string' ? genCfg.responseMimeType.trim() : '';
  if (!mime && typeof genCfg.response_mime_type === 'string') mime = genCfg.response_mime_type.trim();
  if (mime.toLowerCase() !== 'application/json') return null;
  const respSchema = isPlainObject(genCfg.responseSchema)
    ? genCfg.responseSchema
    : isPlainObject(genCfg.response_schema)
      ? genCfg.response_schema
      : null;
  if (respSchema) {
    return {
      type: 'json_schema',
      json_schema: { name: 'response', schema: normalizeSchemaTypes(respSchema) },
    };
  }
  return { type: 'json_object' };
}

export function mapEffortToAnthropicBudget(effort, maxTokens) {
  const norm = normalizeEffortValue(effort);
  if (!norm || norm === 'none') return 0;
  let budget;
  switch (norm) {
    case 'minimal':
      budget = 1024;
      break;
    case 'low':
      budget = 2048;
      break;
    case 'medium':
      budget = 8192;
      break;
    case 'high':
      budget = 16384;
      break;
    case 'xhigh':
      budget = 24576;
      break;
    case 'max':
      budget = 32768;
      break;
    default:
      return 0;
  }
  if (Number.isFinite(maxTokens) && maxTokens > 0) {
    const cap = Math.max(1024, Math.trunc(maxTokens) - 1024);
    if (budget > cap) budget = cap;
  }
  return budget;
}

export function mapEffortToGeminiLevel(effort) {
  const norm = normalizeEffortValue(effort);
  if (norm === 'minimal' || norm === 'low') return 'LOW';
  if (norm === 'medium') return 'MEDIUM';
  if (norm === 'high' || norm === 'xhigh' || norm === 'max') return 'HIGH';
  return '';
}

export function openAiUsageToGemini(usage) {
  if (!isPlainObject(usage)) return null;
  const prompt = Number(usage.prompt_tokens ?? usage.input_tokens ?? 0) || 0;
  const comp = Number(usage.completion_tokens ?? usage.output_tokens ?? 0) || 0;
  const total = Number(usage.total_tokens ?? prompt + comp) || prompt + comp;
  const out = {
    promptTokenCount: prompt,
    candidatesTokenCount: comp,
    totalTokenCount: total,
  };
  let cached = Number(usage.cached_content_tokens ?? 0) || 0;
  if (cached <= 0 && isPlainObject(usage.prompt_tokens_details)) {
    cached = Number(usage.prompt_tokens_details.cached_tokens ?? 0) || 0;
  }
  if (cached <= 0) {
    cached = Number(usage.prompt_cache_hit_tokens ?? usage.cached_tokens ?? usage.cache_read_input_tokens ?? 0) || 0;
  }
  if (cached > 0) {
    out.cachedContentTokenCount = cached;
  }
  let reasoning = Number(usage.reasoning_tokens ?? usage.reasoningTokens ?? usage.thoughtsTokenCount ?? 0) || 0;
  if (reasoning <= 0 && isPlainObject(usage.completion_tokens_details)) {
    reasoning = Number(usage.completion_tokens_details.reasoning_tokens ?? 0) || 0;
  }
  if (reasoning <= 0 && isPlainObject(usage.output_tokens_details)) {
    reasoning = Number(usage.output_tokens_details.reasoning_tokens ?? 0) || 0;
  }
  if (reasoning > 0) {
    out.thoughtsTokenCount = reasoning;
  }
  return out;
}

function hasPositiveUsage(usage) {
  const um = openAiUsageToGemini(usage);
  return Boolean(um && (um.promptTokenCount > 0 || um.candidatesTokenCount > 0));
}

export function mapOpenAiFinishReason(reason) {
  if (reason === 'length') return 'MAX_TOKENS';
  if (reason === 'content_filter') return 'SAFETY';
  return 'STOP';
}

export function mapAnthropicStopReason(reason) {
  if (reason === 'max_tokens') return 'MAX_TOKENS';
  return 'STOP';
}

export function buildCloudCodeResponseObject(parts, finishReason, usage) {
  const cand = {
    index: 0,
    content: {
      role: 'model',
      parts: Array.isArray(parts) ? parts : [],
    },
  };
  if (finishReason) {
    cand.finishReason = finishReason;
  }
  const resp = {
    candidates: [cand],
  };
  if (isPlainObject(usage)) {
    resp.usageMetadata = openAiUsageToGemini(usage);
  }
  return resp;
}

// ---------------------------------------------------------------------------
// Gemini -> OpenAI
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Gemini -> OpenAI
// ---------------------------------------------------------------------------

const UPDATE_STEPS_REMINDER_MARKER = '[Checklist Discipline]';
const UPDATE_STEPS_REMINDER =
  '\n\n[Checklist Discipline] When calling update_steps, update it incrementally one step at a time: call update_steps immediately as each individual step transitions to in_progress or done. Never batch multiple steps from pending/in_progress straight to done in a single call after doing all the work.';

// ---------------------------------------------------------------------------
// Conversation Title Generation Policy (mirrors go/internal/byok/title_gen.go)
// ---------------------------------------------------------------------------
export const MAX_CONVERSATION_TITLE_CHARS = 28;
export const TITLE_POLICY_MARKER = '[Paragrav Title Policy]';
const MAX_TITLE_RESPONSE_BUFFER_BYTES = 128 * 1024;
const TITLE_GEN_SYSTEM_MARKER_1 = 'You are a conversation title generator.';
const TITLE_GEN_SYSTEM_MARKER_2 = 'Respond with ONLY a short conversation title';
const TITLE_GEN_CONTENTS_PREFIX =
  "You are a conversation title generator. The message provided is a transcript of a USER's request";
const TITLE_POLICY_REPLACEMENT =
  `Respond with ONLY a short, accurate conversation title describing the core topic or goal of the USER's request: 2-4 words, strictly ${MAX_CONVERSATION_TITLE_CHARS} characters or fewer (including spaces), title-cased, no quotes, no trailing punctuation, and no prefix or explanation. Focus on the specific subject, feature, or problem instead of generic verbs or filler words (avoid "Help", "Please", "Request", "Question", "Fix the", "Create a", "Tolong", "Bantu", "Buat"). Do not repeat the project, repository, or app name when obvious from context — prefer the concrete topic (e.g. "UI Redesign Concepts" instead of "Redesign My App UI Concepts"). Match the language of the USER's request while keeping technical terms, file names, abbreviations, and acronyms as-is. Do not include markdown headers or syntax in your response.`;

const TITLE_WEAK_TRAILING_WORDS = new Set([
  'and', 'or', 'for', 'the', 'a', 'an', 'of', 'in', 'on', 'to', 'with', 'by',
  'at', 'from', 'dan', 'atau', 'untuk', 'di', 'ke', 'dari', 'yang', 'dengan',
  '&', '-', '/', ':', '+', 'vs',
]);

const TITLE_LEADING_LABEL_PREFIXES = [
  'conversation title:', 'conversation title：',
  'title:', 'title：',
  'judul:', 'judul：',
  'topic:', 'topic：',
  'topik:', 'topik：',
  'summary:', 'summary：',
  'ringkasan:', 'ringkasan：',
  'subject:', 'subject：',
  'subjek:', 'subjek：',
];

const TITLE_LEADING_FILLER_PREFIXES = [
  ['please'],
  ['help', 'me'],
  ['tolong'],
  ['bantu'],
];

function titleCodePointLen(s) {
  return Array.from(String(s || '')).length;
}

function titleCollapseWhitespace(s) {
  return String(s || '').trim().split(/\s+/).filter(Boolean).join(' ');
}

function titleStripTrailingPunct(s) {
  return String(s || '').trim().replace(/[\s.,:;!?\-–—…/&"'“”‘’`]+$/gu, '').trim();
}

function titleExtractPartsTextJoined(parts) {
  if (!Array.isArray(parts)) return '';
  let out = '';
  for (const raw of parts) {
    if (!isPlainObject(raw)) continue;
    if (raw.thought === true) continue;
    const txt = typeof raw.text === 'string' ? raw.text : '';
    if (txt) out += txt;
  }
  return out;
}

function titleExtractSystemInstructionText(req) {
  if (!isPlainObject(req)) return '';
  const sysInst = isPlainObject(req.systemInstruction)
    ? req.systemInstruction
    : isPlainObject(req.system_instruction)
      ? req.system_instruction
      : null;
  if (!sysInst) return '';
  return titleExtractPartsTextJoined(sysInst.parts);
}

export function isConversationTitleRequest(req) {
  if (!isPlainObject(req)) return false;
  const target = isPlainObject(req.request) ? req.request : req;
  const sysText = titleExtractSystemInstructionText(target);
  if (sysText.includes(TITLE_POLICY_MARKER)) return true;
  if (sysText.includes(TITLE_GEN_SYSTEM_MARKER_1) && sysText.includes(TITLE_GEN_SYSTEM_MARKER_2)) {
    return true;
  }
  if (Array.isArray(target.contents) && target.contents.length === 1) {
    const turn = target.contents[0];
    if (!isPlainObject(turn)) return false;
    const role = String(turn.role || '').trim().toLowerCase();
    if (role && role !== 'user') return false;
    const text = titleExtractPartsTextJoined(turn.parts);
    if (text.includes(TITLE_GEN_CONTENTS_PREFIX)) return true;
  }
  return false;
}

function rewriteTitleInstructionText(sys) {
  const raw = typeof sys === 'string' ? sys : '';
  if (raw.includes(TITLE_POLICY_MARKER)) return raw;
  const trimmed = raw.trim();
  const idx = trimmed.indexOf(TITLE_GEN_SYSTEM_MARKER_2);
  const base = idx >= 0 ? trimmed.slice(0, idx).trim() : trimmed;
  if (!base) return `${TITLE_POLICY_MARKER} ${TITLE_POLICY_REPLACEMENT}`;
  return `${base} ${TITLE_POLICY_MARKER} ${TITLE_POLICY_REPLACEMENT}`;
}

function rewriteSystemInstructionObj(sysInst) {
  const out = JSON.parse(JSON.stringify(sysInst));
  const parts = Array.isArray(out.parts) ? out.parts : [];
  if (parts.length === 0) {
    out.parts = [{ text: `${TITLE_POLICY_MARKER} ${TITLE_POLICY_REPLACEMENT}` }];
    return out;
  }
  let fullText = '';
  let firstTextIdx = -1;
  for (let i = 0; i < parts.length; i++) {
    const p = parts[i];
    if (!isPlainObject(p) || !Object.prototype.hasOwnProperty.call(p, 'text')) continue;
    if (firstTextIdx === -1) firstTextIdx = i;
    fullText += typeof p.text === 'string' ? p.text : '';
  }
  const rewritten = rewriteTitleInstructionText(fullText);
  if (firstTextIdx === -1) {
    out.parts = [...parts.map((p) => (isPlainObject(p) ? JSON.parse(JSON.stringify(p)) : p)), { text: rewritten }];
    return out;
  }
  out.parts = parts.map((p, i) => {
    if (!isPlainObject(p)) return p;
    if (Object.prototype.hasOwnProperty.call(p, 'text')) {
      if (i === firstTextIdx) {
        const cp = JSON.parse(JSON.stringify(p));
        cp.text = rewritten;
        return cp;
      }
      return null;
    }
    return JSON.parse(JSON.stringify(p));
  }).filter((p) => p !== null);
  return out;
}

export function rewriteConversationTitleRequest(req) {
  if (!isConversationTitleRequest(req)) {
    return { request: req, isTitleRequest: false, changed: false };
  }
  const out = JSON.parse(JSON.stringify(req));
  const target = isPlainObject(out.request) ? out.request : out;
  if (isPlainObject(target.systemInstruction)) {
    target.systemInstruction = rewriteSystemInstructionObj(target.systemInstruction);
  } else if (isPlainObject(target.system_instruction)) {
    target.system_instruction = rewriteSystemInstructionObj(target.system_instruction);
  } else if (Array.isArray(target.contents) && target.contents.length > 0) {
    const turn = target.contents[0];
    if (isPlainObject(turn) && Array.isArray(turn.parts)) {
      for (const part of turn.parts) {
        if (isPlainObject(part) && typeof part.text === 'string') {
          part.text = rewriteTitleInstructionText(part.text);
          break;
        }
      }
    }
  }
  return { request: out, isTitleRequest: true, changed: true };
}

function titleStripLeadingLabelPrefix(s) {
  let cur = String(s || '').trim();
  for (let pass = 0; pass < 2; pass++) {
    const low = cur.toLowerCase();
    let matched = false;
    for (const pref of TITLE_LEADING_LABEL_PREFIXES) {
      if (low.startsWith(pref)) {
        cur = cur.slice(pref.length).trim();
        matched = true;
        break;
      }
    }
    if (!matched) break;
  }
  return cur;
}

function titleStripSymmetricUnderscoreToken(s) {
  const words = String(s || '').trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  return words.map((w) => {
    if (w.length >= 3 && w.startsWith('_') && w.endsWith('_')) {
      const inner = w.slice(1, -1);
      if (!inner.includes('_')) return inner;
    }
    return w;
  }).join(' ');
}

function titleStripMarkdownAndQuotes(input) {
  let s = String(input || '').trim();
  for (let pass = 0; pass < 4; pass++) {
    const prev = s;
    s = s.trim().replace(/^#+/, '').trim();
    for (const bullet of ['- ', '* ', '• ', '· ', '– ', '— ']) {
      if (s.startsWith(bullet)) {
        s = s.slice(bullet.length).trim();
        break;
      }
    }
    s = titleStripLeadingLabelPrefix(s).trim();
    s = s.replace(/\*\*/g, '').replace(/~~/g, '').replace(/`/g, '').replace(/^\*+|\*+$/g, '');
    s = titleStripSymmetricUnderscoreToken(s);
    s = s.trim().replace(/^["'“”‘’`]+|["'“”‘’`]+$/g, '').trim();
    s = titleCollapseWhitespace(s);
    if (s === prev) break;
  }
  return s;
}

function titleTrimWeakEdges(input) {
  const words = String(input || '').trim().split(/\s+/).filter(Boolean);
  while (words.length > 1) {
    const last = words[words.length - 1].replace(/^["'()\[\]{}.,:;!?]+|["'()\[\]{}.,:;!?]+$/g, '').toLowerCase();
    if (TITLE_WEAK_TRAILING_WORDS.has(last)) {
      words.pop();
    } else {
      break;
    }
  }
  while (words.length > 1) {
    const first = words[0].replace(/^["'()\[\]{}.,:;!?]+|["'()\[\]{}.,:;!?]+$/g, '').toLowerCase();
    if (TITLE_WEAK_TRAILING_WORDS.has(first)) {
      words.shift();
    } else {
      break;
    }
  }
  return titleCollapseWhitespace(words.join(' '));
}

function titleStripRedundantWorkspaceHints(title, hints) {
  let cur = title;
  for (const rawHint of hints || []) {
    const hint = String(rawHint || '').trim();
    if (hint.length < 3) continue;
    const words = cur.trim().split(/\s+/).filter(Boolean);
    if (words.length < 2) continue;
    const lowHint = hint.toLowerCase();
    const kept = [];
    let removed = false;
    for (const w of words) {
      const clean = w.replace(/^["'()\[\]{}.,:;!?\-–—/\\]+|["'()\[\]{}.,:;!?\-–—/\\]+$/g, '').toLowerCase();
      if (clean === lowHint) {
        removed = true;
      } else {
        kept.push(w);
      }
    }
    if (!removed || kept.length === 0) continue;
    if (kept.length === 1 && titleCodePointLen(titleStripTrailingPunct(kept[0])) < 3) continue;
    cur = titleCollapseWhitespace(kept.join(' '));
    cur = titleTrimWeakEdges(cur);
  }
  return cur;
}

function titleStripLeadingFillerPrefixes(title) {
  let cur = title;
  for (let pass = 0; pass < 2; pass++) {
    const words = cur.trim().split(/\s+/).filter(Boolean);
    if (words.length < 2) break;
    let matched = false;
    for (const prefWords of TITLE_LEADING_FILLER_PREFIXES) {
      if (words.length - prefWords.length < 2) continue;
      let ok = true;
      for (let i = 0; i < prefWords.length; i++) {
        const clean = words[i].replace(/^["'()\[\]{}.,:;!?]+|["'()\[\]{}.,:;!?]+$/g, '').toLowerCase();
        if (clean !== prefWords[i]) {
          ok = false;
          break;
        }
      }
      if (ok) {
        cur = titleCollapseWhitespace(words.slice(prefWords.length).join(' '));
        matched = true;
        break;
      }
    }
    if (!matched) break;
  }
  return cur;
}

function titleClampToMaxChars(s, maxChars) {
  if (titleCodePointLen(s) <= maxChars) return titleStripTrailingPunct(s);
  const words = String(s || '').trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  const kept = [];
  let total = 0;
  for (const w of words) {
    const wLen = titleCodePointLen(w);
    const add = kept.length === 0 ? wLen : wLen + 1;
    if (total + add > maxChars) break;
    kept.push(w);
    total += add;
  }
  if (kept.length === 0) {
    const firstChars = Array.from(words[0]).slice(0, maxChars).join('');
    return titleStripTrailingPunct(firstChars);
  }
  let clamped = titleTrimWeakEdges(kept.join(' '));
  clamped = titleStripTrailingPunct(clamped);
  if (!clamped) clamped = titleStripTrailingPunct(kept[0]);
  return clamped;
}

export function sanitizeGeneratedTitle(raw, maxChars = MAX_CONVERSATION_TITLE_CHARS, workspaceHints = []) {
  if (typeof raw !== 'string' || !raw) return '';
  const limit = maxChars > 0 ? maxChars : MAX_CONVERSATION_TITLE_CHARS;
  const normalized = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  let line = '';
  for (const ln of normalized.split('\n')) {
    const trimmed = ln.trim();
    if (!trimmed) continue;
    if (trimmed.toLowerCase().startsWith('```')) continue;
    line = trimmed;
    break;
  }
  if (!line) return '';
  const fenceIdx = line.indexOf('```');
  if (fenceIdx > 0) line = line.slice(0, fenceIdx).trim();

  let cleaned = titleStripMarkdownAndQuotes(line);
  if (!cleaned) return '';
  cleaned = titleStripRedundantWorkspaceHints(cleaned, workspaceHints);
  cleaned = titleStripLeadingFillerPrefixes(cleaned);
  cleaned = titleCollapseWhitespace(cleaned);
  cleaned = titleStripTrailingPunct(cleaned);
  if (!cleaned) {
    return titleClampToMaxChars(titleCollapseWhitespace(line), limit);
  }
  return titleClampToMaxChars(cleaned, limit);
}

function sanitizeGeminiTitleParts(parts, maxChars, workspaceHints) {
  let fullText = '';
  let hasNonThoughtText = false;
  let hasNonTextNonThought = false;
  let firstThoughtSigKey = null;
  let firstThoughtSig = null;

  for (const raw of parts) {
    if (!isPlainObject(raw)) {
      hasNonTextNonThought = true;
      continue;
    }
    if (raw.thought === true) continue;
    if (Object.prototype.hasOwnProperty.call(raw, 'text') && typeof raw.text === 'string') {
      hasNonThoughtText = true;
      fullText += raw.text;
      if (firstThoughtSigKey === null && Object.prototype.hasOwnProperty.call(raw, 'thoughtSignature')) {
        firstThoughtSigKey = 'thoughtSignature';
        firstThoughtSig = raw.thoughtSignature;
      }
    } else {
      hasNonTextNonThought = true;
    }
  }
  if (!hasNonThoughtText || hasNonTextNonThought) return { parts, changed: false };
  const sanitized = sanitizeGeneratedTitle(fullText, maxChars, workspaceHints);
  if (!sanitized) return { parts, changed: false };

  const outParts = [];
  let inserted = false;
  for (const raw of parts) {
    if (!isPlainObject(raw)) {
      outParts.push(raw);
      continue;
    }
    if (raw.thought === true) {
      outParts.push(raw);
      continue;
    }
    if (Object.prototype.hasOwnProperty.call(raw, 'text') && typeof raw.text === 'string') {
      if (!inserted) {
        const newPart = { text: sanitized };
        if (firstThoughtSigKey !== null) newPart[firstThoughtSigKey] = firstThoughtSig;
        outParts.push(newPart);
        inserted = true;
      }
      continue;
    }
    outParts.push(raw);
  }
  if (!inserted) outParts.push({ text: sanitized });
  return { parts: outParts, changed: true };
}

export function sanitizeGeminiTitleResponseJson(body, maxChars = MAX_CONVERSATION_TITLE_CHARS, workspaceHints = []) {
  const raw = Buffer.isBuffer(body) ? body.toString('utf8') : String(body || '');
  const trimmed = raw.trim();
  if (!trimmed) return null;
  let parsed;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (!isPlainObject(parsed)) return null;
  const target = isPlainObject(parsed.response) ? parsed.response : parsed;
  if (!Array.isArray(target.candidates) || target.candidates.length === 0) return null;
  const cand = target.candidates[0];
  if (!isPlainObject(cand) || !isPlainObject(cand.content) || !Array.isArray(cand.content.parts)) return null;
  const res = sanitizeGeminiTitleParts(cand.content.parts, maxChars, workspaceHints);
  if (!res.changed) return null;
  cand.content.parts = res.parts;
  return Buffer.from(JSON.stringify(parsed), 'utf8');
}

export function sanitizeGeminiTitleSseBody(body, maxChars = MAX_CONVERSATION_TITLE_CHARS, workspaceHints = []) {
  const raw = Buffer.isBuffer(body) ? body.toString('utf8') : String(body || '');
  if (!raw) return null;
  const limit = maxChars > 0 ? maxChars : MAX_CONVERSATION_TITLE_CHARS;
  const normalized = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const blocks = normalized.split('\n\n');

  let accumulatedText = '';
  const preservedThoughtEvents = [];
  let lastThoughtParts = null;
  let finishReason = '';
  let usageMetadata = null;
  let modelVersion = '';
  let responseId = '';
  let createTime = '';
  let promptFeedback = null;
  let safetyRatings = null;
  let groundingMetadata = null;
  let usedCloudCodeEnvelope = false;
  let sawAnyEnvelope = false;
  let sawDone = false;
  let badPayload = false;
  let hasNonTextPart = false;

  for (const rawBlock of blocks) {
    const blk = rawBlock.trim();
    if (!blk) continue;
    const dataLines = [];
    const otherLines = [];
    for (const ln of blk.split('\n')) {
      const t = ln.trim();
      if (t.startsWith('data:')) {
        dataLines.push(t.slice(5).trim());
      } else if (t && !t.startsWith(':')) {
        otherLines.push(t);
      }
    }
    if (dataLines.length === 0) continue;
    const payload = dataLines.join('\n').trim();
    if (!payload) continue;
    if (payload === '[DONE]') {
      sawDone = true;
      continue;
    }
    let parsed;
    try {
      parsed = JSON.parse(payload);
    } catch {
      badPayload = true;
      break;
    }
    if (!isPlainObject(parsed)) {
      badPayload = true;
      break;
    }
    const responseObj = isPlainObject(parsed.response) ? parsed.response : null;
    const target = responseObj || parsed;
    if (responseObj) usedCloudCodeEnvelope = true;
    sawAnyEnvelope = true;

    if (typeof target.modelVersion === 'string' && target.modelVersion) modelVersion = target.modelVersion;
    if (typeof target.responseId === 'string' && target.responseId) responseId = target.responseId;
    if (typeof target.createTime === 'string' && target.createTime) createTime = target.createTime;
    if (target.promptFeedback != null) promptFeedback = target.promptFeedback;
    if (target.usageMetadata != null) usageMetadata = target.usageMetadata;
    else if (target.usage_metadata != null) usageMetadata = target.usage_metadata;

    const candidates = Array.isArray(target.candidates) ? target.candidates : [];
    if (candidates.length === 0) continue;
    const cand = candidates[0];
    if (!isPlainObject(cand)) continue;
    if (typeof cand.finishReason === 'string' && cand.finishReason) finishReason = cand.finishReason;
    if (typeof cand.finish_reason === 'string' && cand.finish_reason) finishReason = cand.finish_reason;
    if (cand.safetyRatings != null) safetyRatings = cand.safetyRatings;
    if (cand.groundingMetadata != null) groundingMetadata = cand.groundingMetadata;
    const content = isPlainObject(cand.content) ? cand.content : null;
    const parts = content && Array.isArray(content.parts) ? content.parts : null;
    if (!parts) continue;

    let hasThoughtPart = false;
    for (const part of parts) {
      if (!isPlainObject(part)) continue;
      if (part.thought === true) {
        hasThoughtPart = true;
        continue;
      }
      if (Object.prototype.hasOwnProperty.call(part, 'text') && typeof part.text === 'string') {
        accumulatedText += part.text;
      } else {
        hasNonTextPart = true;
      }
    }
    if (hasThoughtPart) {
      lastThoughtParts = parts;
      preservedThoughtEvents.push(`data: ${payload}\n\n`);
    }
    if (otherLines.length > 0) {
      badPayload = true;
      break;
    }
  }

  if (badPayload || !sawAnyEnvelope || hasNonTextPart || !accumulatedText) return null;
  const sanitized = sanitizeGeneratedTitle(accumulatedText, limit, workspaceHints);
  if (!sanitized) return null;

  const finalParts = [];
  if (Array.isArray(lastThoughtParts)) {
    for (const part of lastThoughtParts) {
      if (isPlainObject(part) && part.thought === true) finalParts.push(part);
    }
  }
  finalParts.push({ text: sanitized });

  const candObj = {
    content: { role: 'model', parts: finalParts },
    finishReason: finishReason || 'STOP',
  };
  if (safetyRatings != null) candObj.safetyRatings = safetyRatings;
  if (groundingMetadata != null) candObj.groundingMetadata = groundingMetadata;

  const innerObj = { candidates: [candObj] };
  if (modelVersion) innerObj.modelVersion = modelVersion;
  if (responseId) innerObj.responseId = responseId;
  if (createTime) innerObj.createTime = createTime;
  if (promptFeedback != null) innerObj.promptFeedback = promptFeedback;
  if (usageMetadata != null) innerObj.usageMetadata = usageMetadata;

  const finalPayload = usedCloudCodeEnvelope ? { response: innerObj } : innerObj;
  let out = '';
  for (const ev of preservedThoughtEvents) out += ev;
  out += `data: ${JSON.stringify(finalPayload)}\n\n`;
  if (sawDone) out += 'data: [DONE]\n\n';
  return Buffer.from(out, 'utf8');
}

function sanitizeTitleResponseBuffer(rawBytes, contentEncoding, isStream) {
  if (!rawBytes || rawBytes.length === 0) return null;
  let plain;
  try {
    plain = decodeEncodedBuffer(rawBytes, contentEncoding, MAX_TITLE_RESPONSE_BUFFER_BYTES);
  } catch {
    return null;
  }
  return isStream
    ? sanitizeGeminiTitleSseBody(plain, MAX_CONVERSATION_TITLE_CHARS)
    : sanitizeGeminiTitleResponseJson(plain, MAX_CONVERSATION_TITLE_CHARS);
}

function hasGeminiToolDeclaration(req, toolName) {
  if (!isPlainObject(req) || !Array.isArray(req.tools)) return false;
  for (const gt of req.tools) {
    if (!isPlainObject(gt)) continue;
    const decls = Array.isArray(gt.functionDeclarations)
      ? gt.functionDeclarations
      : Array.isArray(gt.function_declarations)
        ? gt.function_declarations
        : [];
    for (const decl of decls) {
      if (!isPlainObject(decl)) continue;
      if (String(decl.name ?? '').trim() === toolName) return true;
    }
  }
  return false;
}

function appendUpdateStepsReminder(sysText, req) {
  const base = typeof sysText === 'string' ? sysText : '';
  if (!hasGeminiToolDeclaration(req, 'update_steps') || base.includes(UPDATE_STEPS_REMINDER_MARKER)) {
    return base;
  }
  if (!base.trim()) {
    return UPDATE_STEPS_REMINDER.trim();
  }
  return base + UPDATE_STEPS_REMINDER;
}

export function geminiToOpenAiRequest(
  geminiReq,
  actualModelId,
  stream,
  reasoningEffort = '',
  providerId = '',
  profileJson = null,
) {
  const req = isPlainObject(geminiReq) ? geminiReq : {};
  const out = {
    model: actualModelId,
    stream: Boolean(stream),
  };
  if (stream) {
    if (!String(actualModelId || '').toLowerCase().includes('mistral')) out.stream_options = { include_usage: true };
  }

  const normEffort = normalizeEffortValue(reasoningEffort);
  if (normEffort && !(normEffort === 'none' && modelRejectsNoneEffort(actualModelId))) {
    if (String(providerId || '').toLowerCase() === 'openrouter') {
      out.reasoning = { effort: normEffort };
    } else {
      out.reasoning_effort = normEffort;
    }
  }

  const messages = [];
  const sysInst = isPlainObject(req.systemInstruction)
    ? req.systemInstruction
    : isPlainObject(req.system_instruction)
      ? req.system_instruction
      : null;
  let sysText = '';
  if (sysInst) {
    sysText = extractPartsText(sysInst.parts);
  }
  sysText = appendUpdateStepsReminder(sysText, req);
  if (sysText) {
    messages.push({ role: 'system', content: sysText });
  }

  const canReplayReasoning =
    String(providerId || '').trim().toLowerCase() !== 'openai' &&
    isOpenRouterReasoningReplayModel(actualModelId, providerId);
  const contents = Array.isArray(req.contents) ? req.contents : [];
  const callIdTracker = createToolCallIdTracker();
  let toolSeq = 0;

  for (const turn of contents) {
    if (!isPlainObject(turn) || !Array.isArray(turn.parts)) continue;
    const role = String(turn.role || 'user').trim().toLowerCase();

    if (role === 'model' || role === 'assistant') {
      let textBuf = '';
      let reasoningBuf = '';
      const toolCalls = [];
      const toolResponses = [];
      for (const p of turn.parts) {
        if (!isPlainObject(p)) continue;
        if (p.thought === true) {
          if (canReplayReasoning && typeof p.text === 'string' && p.text) {
            reasoningBuf += p.text;
          }
          continue;
        }
        if (typeof p.text === 'string') {
          textBuf += p.text;
        }
        // Preserve CloudCode tool-result turns even when labeled role:"model"
        const fr = isPlainObject(p.functionResponse)
          ? p.functionResponse
          : isPlainObject(p.function_response)
            ? p.function_response
            : null;
        if (fr) {
          const frName = typeof fr.name === 'string' ? fr.name.trim() : '';
          let frCallId = callIdTracker.resolveResponseId(
            frName,
            typeof fr.id === 'string' ? fr.id.trim() : '',
          );
          frCallId = sanitizeToolCallId(frCallId, `call_${frName}`, ++toolSeq);
          const toolMsg = {
            role: 'tool',
            tool_call_id: frCallId,
            content: stringifyToolResponse(fr.response),
          };
          if (frName) toolMsg.name = frName;
          toolResponses.push(toolMsg);
          continue;
        }
        const fc = isPlainObject(p.functionCall)
          ? p.functionCall
          : isPlainObject(p.function_call)
            ? p.function_call
            : null;
        if (fc) {
          const name = typeof fc.name === 'string' ? fc.name.trim() : '';
          if (!name) continue;
          const callId = sanitizeToolCallId(fc.id || '', `call_${name}`, ++toolSeq);
          callIdTracker.recordCall(name, callId);
          const argsObj = isPlainObject(fc.args) ? fc.args : {};
          toolCalls.push({
            id: callId,
            type: 'function',
            function: {
              name,
              arguments: JSON.stringify(argsObj),
            },
          });
        }
      }
      if (textBuf.length > 0 || toolCalls.length > 0 || reasoningBuf.length > 0) {
        const asst = {
          role: 'assistant',
          content: textBuf.length > 0 ? textBuf : '',
        };
        if (toolCalls.length > 0) asst.tool_calls = toolCalls;
        if (reasoningBuf.length > 0 && canReplayReasoning) asst.reasoning_content = reasoningBuf;
        messages.push(asst);
      }
      for (const tr of toolResponses) {
        messages.push(tr);
      }
    } else {
      const contentBlocks = [];
      const toolResponses = [];
      let hasMedia = false;
      let plainText = '';

      for (const p of turn.parts) {
        if (!isPlainObject(p)) continue;
        const fr = isPlainObject(p.functionResponse)
          ? p.functionResponse
          : isPlainObject(p.function_response)
            ? p.function_response
            : null;
        if (fr) {
          const name = typeof fr.name === 'string' ? fr.name.trim() : '';
          let callId = callIdTracker.resolveResponseId(
            name,
            typeof fr.id === 'string' ? fr.id.trim() : '',
          );
          callId = sanitizeToolCallId(callId, `call_${name}`, ++toolSeq);
          const toolMsg = {
            role: 'tool',
            tool_call_id: callId,
            content: stringifyToolResponse(fr.response),
          };
          if (name) toolMsg.name = name;
          toolResponses.push(toolMsg);
          continue;
        }
        const inline = isPlainObject(p.inlineData)
          ? p.inlineData
          : isPlainObject(p.inline_data)
            ? p.inline_data
            : null;
        if (inline) {
          const mime = inline.mimeType || inline.mime_type || 'image/png';
          const data = typeof inline.data === 'string' ? inline.data : '';
          if (data) {
            hasMedia = true;
            contentBlocks.push({
              type: 'image_url',
              image_url: { url: `data:${mime};base64,${data}` },
            });
          }
          continue;
        }
        const fileData = isPlainObject(p.fileData)
          ? p.fileData
          : isPlainObject(p.file_data)
            ? p.file_data
            : null;
        if (fileData) {
          const uri = String(fileData.fileUri || fileData.file_uri || '').trim();
          const mime = String(fileData.mimeType || fileData.mime_type || '').trim();
          if (uri) {
            if (
              (mime.startsWith('image/') || !mime) &&
              (uri.startsWith('https://') || uri.startsWith('http://') || uri.startsWith('data:'))
            ) {
              hasMedia = true;
              contentBlocks.push({ type: 'image_url', image_url: { url: uri } });
            } else {
              const note = `[Attached file: ${uri}${mime ? ` (${mime})` : ''}]`;
              plainText += note;
              contentBlocks.push({ type: 'text', text: note });
            }
          }
          continue;
        }
        const txt = typeof p.text === 'string' ? p.text : '';
        if (txt) {
          plainText += txt;
          contentBlocks.push({ type: 'text', text: txt });
        }
      }

      for (const tr of toolResponses) {
        messages.push(tr);
      }
      if (hasMedia) {
        messages.push({ role: 'user', content: contentBlocks });
      } else if (plainText.length > 0) {
        messages.push({ role: 'user', content: plainText });
      }
    }
  }

  const orCacheEnabled = shouldCacheOpenRouterAnthropic(providerId, actualModelId, profileJson);
  if (orCacheEnabled) {
    const markOrContent = (m) => {
      if (!m || m.role === 'system') return false;
      if (typeof m.content === 'string' && m.content) {
        m.content = [{ type: 'text', text: m.content, cache_control: epochCacheControl() }];
        return true;
      }
      if (Array.isArray(m.content)) {
        for (let i = m.content.length - 1; i >= 0; i--) {
          const b = m.content[i];
          if (isPlainObject(b) && b.type === 'text') {
            b.cache_control = epochCacheControl();
            return true;
          }
        }
      }
      return false;
    };
    for (let i = 0; i < messages.length; i++) {
      const m = messages[i];
      if (m && m.role === 'system' && typeof m.content === 'string' && m.content) {
        m.content = [{ type: 'text', text: m.content, cache_control: epochCacheControl() }];
        break;
      }
    }
    for (let i = messages.length - 1; i >= 0; i--) {
      if (markOrContent(messages[i])) break;
    }
  }
  out.messages = messages;

  // Tools
  if (Array.isArray(req.tools)) {
    const openAiTools = [];
    for (const gt of req.tools) {
      if (!isPlainObject(gt)) continue;
      const decls = Array.isArray(gt.functionDeclarations)
        ? gt.functionDeclarations
        : Array.isArray(gt.function_declarations)
          ? gt.function_declarations
          : null;
      if (!decls) continue;
      for (const fd of decls) {
        if (!isPlainObject(fd)) continue;
        const fnName = typeof fd.name === 'string' ? fd.name.trim() : '';
        if (!fnName) continue;
        const fnObj = { name: fnName };
        if (typeof fd.description === 'string' && fd.description) {
          fnObj.description = fd.description;
        }
        const params = isPlainObject(fd.parameters)
          ? fd.parameters
          : isPlainObject(fd.parametersJsonSchema)
            ? fd.parametersJsonSchema
            : null;
        fnObj.parameters = params ? normalizeSchemaTypes(params) : { type: 'object', properties: {} };
        openAiTools.push({ type: 'function', function: fnObj });
      }
    }
    if (openAiTools.length > 0) {
      if (orCacheEnabled) {
        openAiTools[openAiTools.length - 1].cache_control = epochCacheControl();
      }
      out.tools = openAiTools;
    }
  }

  const toolChoice = mapGeminiToolChoice(req, false);
  if (toolChoice != null) {
    out.tool_choice = toolChoice;
  }

  // GenerationConfig
  const genCfg = isPlainObject(req.generationConfig)
    ? req.generationConfig
    : isPlainObject(req.generation_config)
      ? req.generation_config
      : null;
  const respFormat = mapGeminiResponseFormat(genCfg);
  if (respFormat) {
    out.response_format = respFormat;
  }
  if (genCfg) {
    const isDirectOpenAiReasoning =
      String(providerId || '').trim().toLowerCase() === 'openai' &&
      isOpenAiReasoningModel(actualModelId);
    const tempVal = genCfg.temperature;
    const topPVal = typeof genCfg.topP === 'number' ? genCfg.topP : genCfg.top_p;
    const maxOutVal =
      typeof genCfg.maxOutputTokens === 'number' ? genCfg.maxOutputTokens : genCfg.max_output_tokens;
    const stopSeqs = Array.isArray(genCfg.stopSequences)
      ? genCfg.stopSequences
      : Array.isArray(genCfg.stop_sequences)
        ? genCfg.stop_sequences
        : null;
    if (!isDirectOpenAiReasoning) {
      if (typeof tempVal === 'number' && Number.isFinite(tempVal)) out.temperature = tempVal;
      if (typeof topPVal === 'number' && Number.isFinite(topPVal)) out.top_p = topPVal;
    }
    if (typeof maxOutVal === 'number' && Number.isFinite(maxOutVal) && maxOutVal > 0) {
      if (isDirectOpenAiReasoning) {
        out.max_completion_tokens = Math.trunc(maxOutVal);
      } else {
        out.max_tokens = Math.trunc(maxOutVal);
      }
    }
    if (stopSeqs && stopSeqs.length > 0) {
      out.stop = stopSeqs;
    }
  }

  return out;
}

export function convertOpenAiJsonToCloudCode(openAiResp, approxPromptTokens = 0) {
  const resp = isPlainObject(openAiResp) ? openAiResp : {};
  const parts = [];
  let finishReason = 'STOP';
  let approxOutputChars = 0;
  const choices = Array.isArray(resp.choices) ? resp.choices : [];
  if (choices.length > 0 && isPlainObject(choices[0])) {
    const ch = choices[0];
    finishReason = mapOpenAiFinishReason(ch.finish_reason || 'stop');
    const msg = isPlainObject(ch.message) ? ch.message : null;
    if (msg) {
      const reasoning =
        typeof msg.reasoning_content === 'string'
          ? msg.reasoning_content
          : typeof msg.reasoning === 'string'
            ? msg.reasoning
            : '';
      if (reasoning) {
        approxOutputChars += reasoning.length;
        parts.push({ text: reasoning, thought: true });
      }
      if (typeof msg.content === 'string' && msg.content) {
        approxOutputChars += msg.content.length;
        parts.push({ text: msg.content });
      }
      if (Array.isArray(msg.tool_calls)) {
        for (let i = 0; i < msg.tool_calls.length; i++) {
          const tc = msg.tool_calls[i];
          if (!isPlainObject(tc) || !isPlainObject(tc.function)) continue;
          const fn = tc.function;
          const name = typeof fn.name === 'string' ? fn.name : '';
          const rawArgs = typeof fn.arguments === 'string' ? fn.arguments : '{}';
          approxOutputChars += rawArgs.length;
          const parsed = parseStrictJsonObject(rawArgs);
          if (!parsed.ok) {
            const warn = `[Skipped malformed tool call "${name}": invalid JSON arguments]`;
            approxOutputChars += warn.length;
            parts.push({ text: warn });
            continue;
          }
          parts.push({
            functionCall: {
              id: typeof tc.id === 'string' && tc.id ? tc.id : `call_${i}`,
              name,
              args: parsed.value,
            },
          });
        }
      }
    }
  }
  let usage = isPlainObject(resp.usage) ? resp.usage : null;
  if ((!usage || !hasPositiveUsage(usage)) && approxPromptTokens > 0) {
    const estComp = approxOutputChars > 0 ? Math.max(1, Math.floor((approxOutputChars + 3) / 4)) : 0;
    usage = {
      prompt_tokens: approxPromptTokens,
      completion_tokens: estComp,
      total_tokens: approxPromptTokens + estComp,
    };
  }
  const inner = buildCloudCodeResponseObject(parts, finishReason, usage);
  return { response: inner };
}

/**
 * Incrementally parses SSE lines from a Node Readable stream and invokes `await onLine(line)`,
 * enforcing a per-line byte/char cap to prevent unbounded memory DoS.
 */
async function readSseLines(readable, onLine, { maxLineBytes = MAX_SSE_LINE_BYTES } = {}) {
  const decoder = new StringDecoder('utf8');
  let buffer = '';
  for await (const chunk of readable) {
    buffer += typeof chunk === 'string' ? chunk : decoder.write(chunk);
    let idx;
    while ((idx = buffer.indexOf('\n')) >= 0) {
      let line = buffer.slice(0, idx);
      buffer = buffer.slice(idx + 1);
      if (line.endsWith('\r')) line = line.slice(0, -1);
      if (Buffer.byteLength(line, 'utf8') > maxLineBytes) {
        if (typeof readable.destroy === 'function' && !readable.destroyed) {
          readable.destroy();
        }
        throw new Error(`SSE line exceeds maximum allowed size (${maxLineBytes} bytes)`);
      }
      const stop = await onLine(line);
      if (stop === true) return;
    }
    if (Buffer.byteLength(buffer, 'utf8') > maxLineBytes) {
      if (typeof readable.destroy === 'function' && !readable.destroyed) {
        readable.destroy();
      }
      throw new Error(`SSE line exceeds maximum allowed size (${maxLineBytes} bytes)`);
    }
  }
  buffer += decoder.end();
  if (buffer.length > 0) {
    const line = buffer.endsWith('\r') ? buffer.slice(0, -1) : buffer;
    if (Buffer.byteLength(line, 'utf8') > maxLineBytes) {
      throw new Error(`SSE line exceeds maximum allowed size (${maxLineBytes} bytes)`);
    }
    await onLine(line);
  }
}

function parseStreamOptions(optionsOrApproxPromptTokens) {
  if (typeof optionsOrApproxPromptTokens === 'number') {
    return {
      approxPromptTokens: Number.isFinite(optionsOrApproxPromptTokens) ? Math.max(0, Math.trunc(optionsOrApproxPromptTokens)) : 0,
      maxLineBytes: MAX_SSE_LINE_BYTES,
    };
  }
  const opts = isPlainObject(optionsOrApproxPromptTokens) ? optionsOrApproxPromptTokens : {};
  return {
    approxPromptTokens: Number.isFinite(opts.approxPromptTokens) ? Math.max(0, Math.trunc(opts.approxPromptTokens)) : 0,
    maxLineBytes: Number.isFinite(opts.maxLineBytes) && opts.maxLineBytes > 0 ? Math.trunc(opts.maxLineBytes) : MAX_SSE_LINE_BYTES,
  };
}

export async function streamOpenAiSseToCloudCode(upstreamReadable, emitEvent, optionsOrApproxPromptTokens = 0) {
  const { approxPromptTokens, maxLineBytes } = parseStreamOptions(optionsOrApproxPromptTokens);
  const tcIds = new Map();
  const tcNames = new Map();
  const tcArgs = new Map();
  let toolCallsFlushed = false;
  let emittedUsage = false;
  let approxOutputChars = 0;
  let sawTerminator = false;

  const flushPendingToolCalls = async (finishReason, usage) => {
    const parts = [];
    const sortedIndices = Array.from(tcNames.keys()).sort((a, b) => a - b);
    for (const idx of sortedIndices) {
      const name = tcNames.get(idx);
      const id = tcIds.has(idx) ? tcIds.get(idx) : `call_${idx}`;
      const rawArgs = tcArgs.has(idx) ? tcArgs.get(idx) : '{}';
      const parsed = parseStrictJsonObject(rawArgs);
      if (!parsed.ok) {
        const warn = `[Skipped malformed tool call "${name}": invalid JSON arguments]`;
        approxOutputChars += warn.length;
        parts.push({ text: warn });
        continue;
      }
      parts.push({
        functionCall: {
          id,
          name,
          args: parsed.value,
        },
      });
    }
    await emitEvent({ response: buildCloudCodeResponseObject(parts, finishReason, usage) });
  };

  await readSseLines(
    upstreamReadable,
    async (line) => {
      if (!line.startsWith('data:')) return false;
      const data = line.slice(5).trim();
      if (!data) return false;
      if (data === '[DONE]') {
        sawTerminator = true;
        if (!toolCallsFlushed && tcNames.size > 0) {
          await flushPendingToolCalls('STOP', null);
          toolCallsFlushed = true;
        }
        return true;
      }
      let chunk;
      try {
        chunk = JSON.parse(data);
      } catch {
        return false;
      }
      if (!isPlainObject(chunk)) return false;
      const providerErr = extractProviderJsonError(chunk);
      if (providerErr && (!Array.isArray(chunk.choices) || chunk.choices.length === 0)) {
        throw new Error(providerErr);
      }

      let usage = isPlainObject(chunk.usage) ? chunk.usage : null;
      const choices = Array.isArray(chunk.choices) ? chunk.choices : [];
      if (choices.length === 0) {
        if (usage) {
          await emitEvent({ response: { usageMetadata: openAiUsageToGemini(usage) } });
          if (hasPositiveUsage(usage)) emittedUsage = true;
        }
        return false;
      }
      const ch = choices[0];
      if (!isPlainObject(ch)) return false;
      const delta = isPlainObject(ch.delta) ? ch.delta : null;
      const finishReason = typeof ch.finish_reason === 'string' ? ch.finish_reason : '';

      if (delta) {
        const reasoning =
          typeof delta.reasoning_content === 'string'
            ? delta.reasoning_content
            : typeof delta.reasoning === 'string'
              ? delta.reasoning
              : '';
        if (reasoning) {
          approxOutputChars += reasoning.length;
          await emitEvent({
            response: buildCloudCodeResponseObject([{ text: reasoning, thought: true }], null, usage),
          });
          if (usage) {
            if (hasPositiveUsage(usage)) emittedUsage = true;
            usage = null;
          }
        }
        const text = typeof delta.content === 'string' ? delta.content : '';
        if (text) {
          approxOutputChars += text.length;
          await emitEvent({
            response: buildCloudCodeResponseObject([{ text }], null, usage),
          });
          if (usage) {
            if (hasPositiveUsage(usage)) emittedUsage = true;
            usage = null;
          }
        }
        if (Array.isArray(delta.tool_calls)) {
          for (let i = 0; i < delta.tool_calls.length; i++) {
            const tc = delta.tool_calls[i];
            if (!isPlainObject(tc)) continue;
            const idx = Number.isInteger(tc.index) ? tc.index : i;
            if (typeof tc.id === 'string' && tc.id) tcIds.set(idx, tc.id);
            if (isPlainObject(tc.function)) {
              if (typeof tc.function.name === 'string' && tc.function.name) {
                tcNames.set(idx, tc.function.name);
              }
              if (typeof tc.function.arguments === 'string' && tc.function.arguments) {
                approxOutputChars += tc.function.arguments.length;
                tcArgs.set(idx, (tcArgs.get(idx) || '') + tc.function.arguments);
              }
            }
          }
        }
      }

      if (finishReason && finishReason !== 'null') {
        sawTerminator = true;
        const gFinish = mapOpenAiFinishReason(finishReason);
        if (tcNames.size > 0 && !toolCallsFlushed) {
          await flushPendingToolCalls(gFinish, usage);
          toolCallsFlushed = true;
        } else {
          await emitEvent({
            response: buildCloudCodeResponseObject([], gFinish, usage),
          });
        }
        if (usage) {
          if (hasPositiveUsage(usage)) emittedUsage = true;
          usage = null;
        }
      } else if (usage) {
        await emitEvent({ response: { usageMetadata: openAiUsageToGemini(usage) } });
        if (hasPositiveUsage(usage)) emittedUsage = true;
        usage = null;
      }
      return false;
    },
    { maxLineBytes },
  );

  if (!sawTerminator) {
    throw new Error('OpenAI SSE stream ended without a finish reason or [DONE]');
  }

  if (!toolCallsFlushed && tcNames.size > 0) {
    await flushPendingToolCalls('STOP', null);
    toolCallsFlushed = true;
  }

  if (!emittedUsage && approxPromptTokens > 0) {
    const estComp = approxOutputChars > 0 ? Math.max(1, Math.floor((approxOutputChars + 3) / 4)) : 0;
    await emitEvent({
      response: {
        usageMetadata: openAiUsageToGemini({
          prompt_tokens: approxPromptTokens,
          completion_tokens: estComp,
          total_tokens: approxPromptTokens + estComp,
        }),
      },
    });
  }
}

// ---------------------------------------------------------------------------
// Gemini -> Anthropic
// ---------------------------------------------------------------------------

function appendAnthropicMessage(messages, role, newBlocks) {
  if (messages.length > 0) {
    const prev = messages[messages.length - 1];
    if (prev && prev.role === role && Array.isArray(prev.content)) {
      prev.content.push(...newBlocks);
      return;
    }
  }
  messages.push({ role, content: newBlocks });
}

export function geminiToAnthropicRequest(
  geminiReq,
  actualModelId,
  profileJson,
  stream,
  reasoningEffort = '',
) {
  const req = isPlainObject(geminiReq) ? geminiReq : {};
  const out = {
    model: actualModelId,
    stream: Boolean(stream),
  };

  let maxTokens = 0;
  let reqMaxTokens = 0;
  const genCfg = isPlainObject(req.generationConfig)
    ? req.generationConfig
    : isPlainObject(req.generation_config)
      ? req.generation_config
      : null;
  if (genCfg) {
    const maxOutVal =
      typeof genCfg.maxOutputTokens === 'number' ? genCfg.maxOutputTokens : genCfg.max_output_tokens;
    const tempVal = genCfg.temperature;
    const topPVal = typeof genCfg.topP === 'number' ? genCfg.topP : genCfg.top_p;
    const stopSeqs = Array.isArray(genCfg.stopSequences)
      ? genCfg.stopSequences
      : Array.isArray(genCfg.stop_sequences)
        ? genCfg.stop_sequences
        : null;
    if (typeof maxOutVal === 'number' && Number.isFinite(maxOutVal) && maxOutVal > 0) {
      maxTokens = Math.trunc(maxOutVal);
      reqMaxTokens = maxTokens;
    }
    if (typeof tempVal === 'number' && Number.isFinite(tempVal)) {
      out.temperature = tempVal;
    } else if (typeof topPVal === 'number' && Number.isFinite(topPVal)) {
      out.top_p = topPVal;
    }
    if (stopSeqs && stopSeqs.length > 0) {
      out.stop_sequences = stopSeqs;
    }
  }

  let modelMaxOutput = 0;
  if (isPlainObject(profileJson) && Array.isArray(profileJson.models)) {
    for (const m of profileJson.models) {
      if (isPlainObject(m) && m.modelId === actualModelId) {
        modelMaxOutput = Number(m.maxOutputTokens) || 32768;
        break;
      }
    }
  }
  const reqIsLoopback = (() => {
    try {
      const h = String(new URL(profileJson?.baseUrl || '').hostname || '').toLowerCase();
      return h === 'localhost' || h === '127.0.0.1' || h === '::1' || h === '[::1]';
    } catch {
      return false;
    }
  })();
  if (maxTokens <= 0 && modelMaxOutput > 0) maxTokens = modelMaxOutput;
  if (maxTokens <= 0) maxTokens = reqIsLoopback ? 4096 : 32768;

  const normEffort = normalizeEffortValue(reasoningEffort);
  if (normEffort && normEffort !== 'none') {
    if (isAnthropicAdaptiveThinkingModel(actualModelId)) {
      const mapped = mapEffortToAnthropicOutputEffort(normEffort, actualModelId);
      if (mapped) {
        out.thinking = { type: 'adaptive' };
        out.output_config = { effort: mapped };
        delete out.temperature;
        delete out.top_p;
      }
    } else {
      let budget = 0;
      if (reqMaxTokens > 0 && reqMaxTokens <= 4096 && !profileJson) {
        budget = mapEffortToAnthropicBudget(normEffort, maxTokens);
      } else {
        const desiredBudget = mapEffortToAnthropicBudget(normEffort, 0);
        const ceiling = modelMaxOutput > 0 ? modelMaxOutput : 64000;
        const headroom = desiredBudget >= 16384 && ceiling >= desiredBudget + 8192 ? 8192 : 4096;
        if (maxTokens < desiredBudget + headroom) {
          maxTokens = Math.min(ceiling, desiredBudget + headroom);
        }
        budget = desiredBudget;
        if (maxTokens - budget < 4096) {
          const half = Math.trunc(maxTokens / 2);
          const maxHeadroom = half > 0 && half <= 4096 ? half : 4096;
          budget = Math.max(1024, maxTokens - maxHeadroom);
        }
      }
      if (budget > 0) {
        if (maxTokens <= budget) {
          maxTokens = budget + 4096;
        }
        out.thinking = {
          type: 'enabled',
          budget_tokens: budget,
        };
        delete out.temperature;
        delete out.top_p;
      }
    }
  }
  out.max_tokens = maxTokens;

  const sysInst = isPlainObject(req.systemInstruction)
    ? req.systemInstruction
    : isPlainObject(req.system_instruction)
      ? req.system_instruction
      : null;
  let sysText = '';
  if (sysInst) {
    sysText = extractPartsText(sysInst.parts);
  }
  sysText = appendUpdateStepsReminder(sysText, req);
  const cacheEnabled = shouldCacheAnthropicRequest(profileJson, actualModelId);
  if (sysText) {
    if (cacheEnabled) {
      out.system = [{ type: 'text', text: sysText, cache_control: epochCacheControl() }];
    } else {
      out.system = sysText;
    }
  }

  const contents = Array.isArray(req.contents) ? req.contents : [];
  const anthMessages = [];
  const callIdTracker = createToolCallIdTracker();
  let toolSeq = 0;

  for (const turn of contents) {
    if (!isPlainObject(turn) || !Array.isArray(turn.parts)) continue;
    const rawRole = String(turn.role || 'user').trim().toLowerCase();
    const isAssistantTurn = rawRole === 'model' || rawRole === 'assistant';
    const assistantBlocks = [];
    const toolResultBlocks = [];
    const userBlocks = [];

    for (const p of turn.parts) {
      if (!isPlainObject(p)) continue;
      if (p.thought === true) {
        const sig = typeof p.thoughtSignature === 'string' ? p.thoughtSignature.trim() : '';
        if (sig) {
          if (p.redactedThinking === true) {
            assistantBlocks.push({ type: 'redacted_thinking', data: sig });
          } else {
            assistantBlocks.push({
              type: 'thinking',
              thinking: typeof p.text === 'string' ? p.text : '',
              signature: sig,
            });
          }
        }
        continue;
      }

      const fc = isPlainObject(p.functionCall)
        ? p.functionCall
        : isPlainObject(p.function_call)
          ? p.function_call
          : null;
      if (fc) {
        const name = typeof fc.name === 'string' ? fc.name.trim() : '';
        if (!name) continue;
        const callId = sanitizeToolCallId(fc.id || '', `toolu_${name}`, ++toolSeq);
        callIdTracker.recordCall(name, callId);
        assistantBlocks.push({
          type: 'tool_use',
          id: callId,
          name,
          input: isPlainObject(fc.args) ? fc.args : {},
        });
        continue;
      }

      const fr = isPlainObject(p.functionResponse)
        ? p.functionResponse
        : isPlainObject(p.function_response)
          ? p.function_response
          : null;
      if (fr) {
        const name = typeof fr.name === 'string' ? fr.name.trim() : '';
        let callId = callIdTracker.resolveResponseId(
          name,
          typeof fr.id === 'string' ? fr.id.trim() : '',
        );
        callId = sanitizeToolCallId(callId, `toolu_${name}`, ++toolSeq);
        toolResultBlocks.push({
          type: 'tool_result',
          tool_use_id: callId,
          content: stringifyToolResponse(fr.response),
        });
        continue;
      }

      const inline = isPlainObject(p.inlineData)
        ? p.inlineData
        : isPlainObject(p.inline_data)
          ? p.inline_data
          : null;
      if (inline) {
        const mime = inline.mimeType || inline.mime_type || 'image/png';
        const data = typeof inline.data === 'string' ? inline.data : '';
        if (data) {
          const imgBlock = {
            type: String(mime || '').toLowerCase().includes('pdf') ? 'document' : 'image',
            source: {
              type: 'base64',
              media_type: mime,
              data,
            },
          };
          if (isAssistantTurn) {
            assistantBlocks.push(imgBlock);
          } else {
            userBlocks.push(imgBlock);
          }
        }
        continue;
      }

      const txt = typeof p.text === 'string' ? p.text : '';
      if (txt) {
        const txtBlock = { type: 'text', text: txt };
        if (isAssistantTurn) {
          assistantBlocks.push(txtBlock);
        } else {
          userBlocks.push(txtBlock);
        }
      }
      const fileData = isPlainObject(p.fileData)
        ? p.fileData
        : isPlainObject(p.file_data)
          ? p.file_data
          : null;
      if (fileData) {
        const uri = String(fileData.fileUri || fileData.file_uri || '').trim();
        const mime = String(fileData.mimeType || fileData.mime_type || '').trim();
        if (uri) {
          const note = `[Attached file: ${uri}${mime ? ` (${mime})` : ''}]`;
          const tb = { type: 'text', text: note };
          if (isAssistantTurn) assistantBlocks.push(tb); else userBlocks.push(tb);
        }
      }
    }

    if (isAssistantTurn) {
      if (assistantBlocks.length > 0) {
        appendAnthropicMessage(anthMessages, 'assistant', assistantBlocks);
      }
      if (toolResultBlocks.length > 0) {
        appendAnthropicMessage(anthMessages, 'user', toolResultBlocks);
      }
    } else {
      if (toolResultBlocks.length > 0 || userBlocks.length > 0) {
        // Anthropic requires tool_result blocks to precede text/image blocks in a user message.
        appendAnthropicMessage(anthMessages, 'user', [...toolResultBlocks, ...userBlocks]);
      }
      if (assistantBlocks.length > 0) {
        appendAnthropicMessage(anthMessages, 'assistant', assistantBlocks);
      }
    }
  }
  if (cacheEnabled && anthMessages.length > 0) {
    for (let i = anthMessages.length - 1; i >= 0; i--) {
      if (attachCacheControlToLastBlock(anthMessages, i)) {
        if (i >= 1) attachCacheControlToLastBlock(anthMessages, i - 1);
        break;
      }
    }
  }
  out.messages = anthMessages;

  // Tools
  if (Array.isArray(req.tools)) {
    const anthTools = [];
    for (const gt of req.tools) {
      if (!isPlainObject(gt)) continue;
      const decls = Array.isArray(gt.functionDeclarations)
        ? gt.functionDeclarations
        : Array.isArray(gt.function_declarations)
          ? gt.function_declarations
          : null;
      if (!decls) continue;
      for (const fd of decls) {
        if (!isPlainObject(fd)) continue;
        const fnName = typeof fd.name === 'string' ? fd.name.trim() : '';
        if (!fnName) continue;
        const toolObj = { name: fnName };
        if (typeof fd.description === 'string' && fd.description) {
          toolObj.description = fd.description;
        }
        const params = isPlainObject(fd.parameters)
          ? fd.parameters
          : isPlainObject(fd.parametersJsonSchema)
            ? fd.parametersJsonSchema
            : null;
        toolObj.input_schema = params ? normalizeSchemaTypes(params) : { type: 'object', properties: {} };
        anthTools.push(toolObj);
      }
    }
    if (anthTools.length > 0) {
      if (cacheEnabled) {
        anthTools[anthTools.length - 1].cache_control = epochCacheControl();
      }
      out.tools = anthTools;
    }
  }

  const anthToolChoice = mapGeminiToolChoice(req, true);
  if (anthToolChoice) {
    if (out.thinking && isPlainObject(anthToolChoice) && (anthToolChoice.type === 'any' || anthToolChoice.type === 'tool')) {
      out.tool_choice = { type: 'auto' };
    } else {
      out.tool_choice = anthToolChoice;
    }
  }

  return out;
}

export function convertAnthropicJsonToCloudCode(anthResp, approxPromptTokens = 0) {
  const resp = isPlainObject(anthResp) ? anthResp : {};
  const parts = [];
  let approxOutputChars = 0;
  if (Array.isArray(resp.content)) {
    for (let i = 0; i < resp.content.length; i++) {
      const b = resp.content[i];
      if (!isPlainObject(b)) continue;
      if (b.type === 'thinking' && (typeof b.thinking === 'string' || typeof b.signature === 'string')) {
        const th = typeof b.thinking === 'string' ? b.thinking : '';
        const sig = typeof b.signature === 'string' ? b.signature.trim() : '';
        if (th || sig) {
          approxOutputChars += th.length;
          const part = { text: th, thought: true };
          if (sig) part.thoughtSignature = sig;
          parts.push(part);
        }
      } else if (b.type === 'redacted_thinking' && typeof b.data === 'string' && b.data.trim()) {
        parts.push({ text: '', thought: true, thoughtSignature: b.data.trim(), redactedThinking: true });
      } else if (b.type === 'text' && typeof b.text === 'string' && b.text) {
        approxOutputChars += b.text.length;
        parts.push({ text: b.text });
      } else if (b.type === 'tool_use') {
        const inputObj = isPlainObject(b.input) ? b.input : {};
        try {
          approxOutputChars += JSON.stringify(inputObj).length;
        } catch {
          // ignore
        }
        parts.push({
          functionCall: {
            id: typeof b.id === 'string' && b.id ? b.id : `toolu_${i}`,
            name: typeof b.name === 'string' ? b.name : '',
            args: inputObj,
          },
        });
      }
    }
  }

  let normUsage = null;
  if (isPlainObject(resp.usage)) {
    const baseIn = Number(resp.usage.input_tokens || 0) || 0;
    const cacheCreate = Number(resp.usage.cache_creation_input_tokens || 0) || 0;
    const cacheRead = Number(resp.usage.cache_read_input_tokens || 0) || 0;
    let inTok = baseIn + cacheCreate + cacheRead;
    if (inTok <= 0 && approxPromptTokens > 0) {
      inTok = approxPromptTokens;
    }
    let outTok = Number(resp.usage.output_tokens || 0) || 0;
    if (outTok <= 0 && approxOutputChars > 0 && approxPromptTokens > 0 && inTok === approxPromptTokens) {
      outTok = Math.max(1, Math.floor((approxOutputChars + 3) / 4));
    }
    normUsage = {
      prompt_tokens: inTok,
      completion_tokens: outTok,
      total_tokens: inTok + outTok,
    };
    if (cacheRead > 0) {
      normUsage.cached_content_tokens = cacheRead;
    }
  } else if (approxPromptTokens > 0) {
    const estOut = approxOutputChars > 0 ? Math.max(1, Math.floor((approxOutputChars + 3) / 4)) : 0;
    normUsage = {
      prompt_tokens: approxPromptTokens,
      completion_tokens: estOut,
      total_tokens: approxPromptTokens + estOut,
    };
  }
  const finish = mapAnthropicStopReason(resp.stop_reason || 'end_turn');
  return { response: buildCloudCodeResponseObject(parts, finish, normUsage) };
}

export async function streamAnthropicSseToCloudCode(upstreamReadable, emitEvent, optionsOrApproxPromptTokens = 0) {
  const { approxPromptTokens, maxLineBytes } = parseStreamOptions(optionsOrApproxPromptTokens);
  const toolIds = new Map();
  const toolNames = new Map();
  const toolInputJson = new Map();
  const toolInputInitial = new Map();
  const thinkingSigs = new Map();
  let inputTokens = 0;
  let cacheReadTokens = 0;
  let outputTokens = 0;
  let approxOutputChars = 0;
  let emittedUsage = false;
  let sawTerminator = false;

  const flushPendingToolBlocks = async () => {
    if (toolNames.size === 0) return;
    const sortedIndices = Array.from(toolNames.keys()).sort((a, b) => a - b);
    for (const idx of sortedIndices) {
      const name = toolNames.get(idx);
      const id = toolIds.get(idx);
      const rawJson = toolInputJson.get(idx) || toolInputInitial.get(idx) || '{}';
      toolNames.delete(idx);
      toolIds.delete(idx);
      toolInputJson.delete(idx);
      toolInputInitial.delete(idx);
      const parsed = parseStrictJsonObject(rawJson);
      if (!parsed.ok) {
        const warn = `[Skipped malformed tool call "${name}": invalid JSON arguments]`;
        approxOutputChars += warn.length;
        await emitEvent({ response: buildCloudCodeResponseObject([{ text: warn }], null, null) });
        continue;
      }
      await emitEvent({
        response: buildCloudCodeResponseObject(
          [
            {
              functionCall: {
                id,
                name,
                args: parsed.value,
              },
            },
          ],
          null,
          null,
        ),
      });
    }
  };

  await readSseLines(
    upstreamReadable,
    async (line) => {
      if (!line.startsWith('data:')) return false;
      const data = line.slice(5).trim();
      if (!data) return false;
      if (data === '[DONE]') {
        sawTerminator = true;
        return false;
      }
      let ev;
      try {
        ev = JSON.parse(data);
      } catch {
        return false;
      }
      if (!isPlainObject(ev)) return false;

      const type = typeof ev.type === 'string' ? ev.type : '';
      if (type === 'message_stop') sawTerminator = true;
      if (type === 'error') {
        const msg =
          isPlainObject(ev.error) && typeof ev.error.message === 'string' && ev.error.message
            ? ev.error.message
            : typeof ev.message === 'string' && ev.message
              ? ev.message
              : 'Anthropic SSE stream error';
        throw new Error(msg);
      }
      if (type === 'message_start') {
        if (isPlainObject(ev.message) && isPlainObject(ev.message.usage)) {
          const u = ev.message.usage;
          const baseIn = Number(u.input_tokens || 0) || 0;
          const cacheCreate = Number(u.cache_creation_input_tokens || 0) || 0;
          const cacheRead = Number(u.cache_read_input_tokens || 0) || 0;
          inputTokens = baseIn + cacheCreate + cacheRead;
          cacheReadTokens = cacheRead;
        }
      } else if (type === 'content_block_start') {
        const idx = Number.isInteger(ev.index) ? ev.index : 0;
        const cb = isPlainObject(ev.content_block) ? ev.content_block : null;
        if (cb && cb.type === 'thinking') {
          thinkingSigs.set(idx, typeof cb.signature === 'string' ? cb.signature.trim() : '');
        } else if (cb && cb.type === 'redacted_thinking') {
          const data = typeof cb.data === 'string' ? cb.data.trim() : '';
          if (data) {
            await emitEvent({
              response: buildCloudCodeResponseObject(
                [{ text: '', thought: true, thoughtSignature: data, redactedThinking: true }],
                null,
                null,
              ),
            });
          }
        } else if (cb && cb.type === 'tool_use') {
          toolIds.set(idx, typeof cb.id === 'string' && cb.id ? cb.id : `toolu_${idx}`);
          toolNames.set(idx, typeof cb.name === 'string' ? cb.name : '');
          toolInputJson.set(idx, '');
          if (isPlainObject(cb.input) && Object.keys(cb.input).length > 0) {
            toolInputInitial.set(idx, JSON.stringify(cb.input));
          } else {
            toolInputInitial.delete(idx);
          }
        }
      } else if (type === 'content_block_delta') {
        const idx = Number.isInteger(ev.index) ? ev.index : 0;
        const delta = isPlainObject(ev.delta) ? ev.delta : null;
        if (!delta) return false;
        if (delta.type === 'thinking_delta' && typeof delta.thinking === 'string' && delta.thinking) {
          approxOutputChars += delta.thinking.length;
          await emitEvent({
            response: buildCloudCodeResponseObject([{ text: delta.thinking, thought: true }], null, null),
          });
        } else if (delta.type === 'signature_delta' && typeof delta.signature === 'string' && delta.signature) {
          thinkingSigs.set(idx, (thinkingSigs.get(idx) || '') + delta.signature);
        } else if (delta.type === 'text_delta' && typeof delta.text === 'string' && delta.text) {
          approxOutputChars += delta.text.length;
          await emitEvent({
            response: buildCloudCodeResponseObject([{ text: delta.text }], null, null),
          });
        } else if (delta.type === 'input_json_delta' && typeof delta.partial_json === 'string' && delta.partial_json) {
          if (toolInputJson.has(idx)) {
            approxOutputChars += delta.partial_json.length;
            toolInputJson.set(idx, toolInputJson.get(idx) + delta.partial_json);
          }
        }
      } else if (type === 'content_block_stop') {
        const idx = Number.isInteger(ev.index) ? ev.index : 0;
        if (thinkingSigs.has(idx)) {
          const sig = thinkingSigs.get(idx);
          thinkingSigs.delete(idx);
          if (sig) {
            await emitEvent({
              response: buildCloudCodeResponseObject(
                [{ text: '', thought: true, thoughtSignature: sig }],
                null,
                null,
              ),
            });
          }
        }
        if (toolNames.has(idx)) {
          const name = toolNames.get(idx);
          const id = toolIds.get(idx);
          const rawJson = toolInputJson.get(idx) || toolInputInitial.get(idx) || '{}';
          toolNames.delete(idx);
          toolIds.delete(idx);
          toolInputJson.delete(idx);
          toolInputInitial.delete(idx);
          const parsed = parseStrictJsonObject(rawJson);
          if (!parsed.ok) {
            const warn = `[Skipped malformed tool call "${name}": invalid JSON arguments]`;
            approxOutputChars += warn.length;
            await emitEvent({ response: buildCloudCodeResponseObject([{ text: warn }], null, null) });
          } else {
            await emitEvent({
              response: buildCloudCodeResponseObject(
                [
                  {
                    functionCall: {
                      id,
                      name,
                      args: parsed.value,
                    },
                  },
                ],
                null,
                null,
              ),
            });
          }
        }
      } else if (type === 'message_delta') {
        const delta = isPlainObject(ev.delta) ? ev.delta : null;
        const usage = isPlainObject(ev.usage) ? ev.usage : null;
        if (usage) {
          if (
            usage.input_tokens != null ||
            usage.cache_creation_input_tokens != null ||
            usage.cache_read_input_tokens != null
          ) {
            const deltaIn =
              (Number(usage.input_tokens || 0) || 0) +
              (Number(usage.cache_creation_input_tokens || 0) || 0) +
              (Number(usage.cache_read_input_tokens || 0) || 0);
            if (deltaIn > inputTokens) {
              inputTokens = deltaIn;
            }
            const deltaCacheRead = Number(usage.cache_read_input_tokens || 0) || 0;
            if (deltaCacheRead > cacheReadTokens) {
              cacheReadTokens = deltaCacheRead;
            }
          }
          if (usage.output_tokens != null) {
            outputTokens = Number(usage.output_tokens) || outputTokens;
          }
        }
        const stopReason = delta && typeof delta.stop_reason === 'string' ? delta.stop_reason : '';
        if (stopReason && stopReason !== 'null') {
          sawTerminator = true;
          await flushPendingToolBlocks();
          const effIn = inputTokens > 0 ? inputTokens : approxPromptTokens;
          const effOut =
            outputTokens > 0
              ? outputTokens
              : approxOutputChars > 0
                ? Math.max(1, Math.floor((approxOutputChars + 3) / 4))
                : 0;
          let uObj = null;
          if (effIn > 0 || effOut > 0) {
            uObj = {
              prompt_tokens: effIn,
              completion_tokens: effOut,
              total_tokens: effIn + effOut,
            };
            if (cacheReadTokens > 0) {
              uObj.cached_content_tokens = cacheReadTokens;
            }
            emittedUsage = true;
          }
          await emitEvent({
            response: buildCloudCodeResponseObject([], mapAnthropicStopReason(stopReason), uObj),
          });
        }
      }
      return false;
    },
    { maxLineBytes },
  );

  if (!sawTerminator) {
    throw new Error('Anthropic SSE stream ended without message_stop or stop_reason');
  }

  // Flush any pending Anthropic tool_use blocks if stream reached EOF before content_block_stop
  await flushPendingToolBlocks();

  if (!emittedUsage && (inputTokens > 0 || approxPromptTokens > 0)) {
    const effIn = inputTokens > 0 ? inputTokens : approxPromptTokens;
    const effOut =
      outputTokens > 0
        ? outputTokens
        : approxOutputChars > 0
          ? Math.max(1, Math.floor((approxOutputChars + 3) / 4))
          : 0;
    const uObj = {
      prompt_tokens: effIn,
      completion_tokens: effOut,
      total_tokens: effIn + effOut,
    };
    if (cacheReadTokens > 0) {
      uObj.cached_content_tokens = cacheReadTokens;
    }
    await emitEvent({
      response: {
        usageMetadata: openAiUsageToGemini(uObj),
      },
    });
  }
}

// ---------------------------------------------------------------------------
// Native GenAI Helpers
// ---------------------------------------------------------------------------

export function applyGenAiThinkingEffort(innerGeminiReq, effectiveEffort) {
  if (!effectiveEffort) return innerGeminiReq;
  const genReq = JSON.parse(JSON.stringify(isPlainObject(innerGeminiReq) ? innerGeminiReq : {}));
  const cfgKey =
    Object.prototype.hasOwnProperty.call(genReq, 'generation_config') &&
    !Object.prototype.hasOwnProperty.call(genReq, 'generationConfig')
      ? 'generation_config'
      : 'generationConfig';
  if (!isPlainObject(genReq[cfgKey])) genReq[cfgKey] = {};
  if (!isPlainObject(genReq[cfgKey].thinkingConfig)) genReq[cfgKey].thinkingConfig = {};
  if (effectiveEffort === 'none') {
    genReq[cfgKey].thinkingConfig.thinkingBudget = 0;
  } else {
    const budget = mapEffortToAnthropicBudget(effectiveEffort, 65536);
    if (budget > 0) {
      genReq[cfgKey].thinkingConfig.thinkingBudget = budget;
    }
  }
  return genReq;
}

export function applyGenAiThinkingEffortForModel(innerGeminiReq, effectiveEffort, actualModelId) {
  const norm = normalizeEffortValue(effectiveEffort);
  if (!norm) return innerGeminiReq;
  const m = stripModelVendorPrefix(actualModelId);
  const isGemini3 = m.startsWith('gemini-3');
  const isGemini25Pro = m.includes('gemini-2.5-pro');
  if (!isGemini3 && !isGemini25Pro) return applyGenAiThinkingEffort(innerGeminiReq, effectiveEffort);
  const genReq = JSON.parse(JSON.stringify(isPlainObject(innerGeminiReq) ? innerGeminiReq : {}));
  const cfgKey =
    Object.prototype.hasOwnProperty.call(genReq, 'generation_config') &&
    !Object.prototype.hasOwnProperty.call(genReq, 'generationConfig')
      ? 'generation_config'
      : 'generationConfig';
  if (!isPlainObject(genReq[cfgKey])) genReq[cfgKey] = {};
  const thinkKey =
    Object.prototype.hasOwnProperty.call(genReq[cfgKey], 'thinking_config') &&
    !Object.prototype.hasOwnProperty.call(genReq[cfgKey], 'thinkingConfig')
      ? 'thinking_config'
      : 'thinkingConfig';
  if (!isPlainObject(genReq[cfgKey][thinkKey])) genReq[cfgKey][thinkKey] = {};
  const thinkCfg = genReq[cfgKey][thinkKey];
  if (isGemini3) {
    const levelKey = thinkKey === 'thinking_config' ? 'thinking_level' : 'thinkingLevel';
    thinkCfg[levelKey] = mapEffortToGeminiLevel(norm) || 'LOW';
    delete thinkCfg.thinkingBudget;
    delete thinkCfg.thinking_budget;
    return genReq;
  }
  const budgetKey = thinkKey === 'thinking_config' ? 'thinking_budget' : 'thinkingBudget';
  if (norm === 'none') {
    thinkCfg[budgetKey] = 128;
    delete thinkCfg.thinkingLevel;
    delete thinkCfg.thinking_level;
    return genReq;
  }
  return applyGenAiThinkingEffort(innerGeminiReq, effectiveEffort);
}

export async function wrapGenAiSseToCloudCode(upstreamReadable, emitEvent, options = {}) {
  const { maxLineBytes } = parseStreamOptions(options);
  let sawTerminator = false;
  await readSseLines(
    upstreamReadable,
    async (line) => {
      if (!line.startsWith('data:')) return false;
      const data = line.slice(5).trim();
      if (!data) return false;
      if (data === '[DONE]') {
        sawTerminator = true;
        return false;
      }
      let genResp;
      try {
        genResp = JSON.parse(data);
      } catch {
        return false;
      }
      if (isPlainObject(genResp)) {
        const providerErr = extractProviderJsonError(genResp);
        if (providerErr) throw new Error(providerErr);
        const cands = Array.isArray(genResp.candidates) ? genResp.candidates : [];
        const cand = cands.length > 0 && isPlainObject(cands[0]) ? cands[0] : null;
        const fr = cand && typeof cand.finishReason === 'string' ? cand.finishReason : cand && typeof cand.finish_reason === 'string' ? cand.finish_reason : '';
        if (fr && fr !== 'null') sawTerminator = true;
      }
      await emitEvent({ response: genResp });
      return false;
    },
    { maxLineBytes },
  );
  if (!sawTerminator) {
    throw new Error('GenAI SSE stream ended without a finish reason');
  }
}

// ============================================================================
// 4. Local Config Storage & Live-Reload Support (0600 POSIX perms + SHA-256 hash)
// ============================================================================

const LOCAL_STATE_FORMAT = 'agy-byok-desktop-state-v1';
const MAX_CONFIG_BYTES = 2 * 1024 * 1024;

function enforcePosixMode(targetPath, mode) {
  if (process.platform === 'win32') return;
  try {
    fs.chmodSync(targetPath, mode);
  } catch {
    // Ignore on filesystems that do not support POSIX chmod
  }
}

const WINDOWS_SECRET_DIR_BASENAMES = new Set(['agy-remote-byok', 'agy-desktop-byok']);

/**
 * Resolves the ACL principal for the current interactive user, e.g. `DOMAIN\\user`.
 * Returned as a single argv token so usernames containing spaces can never be re-split.
 */
export function windowsAclPrincipal() {
  if (process.platform !== 'win32') return '';
  const user = process.env.USERNAME || '';
  const domain = process.env.USERDOMAIN || '';
  if (!user) return '';
  return domain ? `${domain}\\${user}` : user;
}

/**
 * Applies a user-only NTFS DACL via `icacls` BEFORE secrets are written, so that a
 * subsequent atomic `renameSync` (which replaces the destination inode and therefore
 * drops any previously restricted ACL) cannot leave the file world-readable.
 *
 * - Directories get `(OI)(CI)(F)` so files created/renamed inside inherit owner-only access.
 * - Files get `(F)`.
 *
 * `execFileSync` with an argv array is used deliberately (never `cmd /c`, never a shell
 * string) so paths/principals containing spaces or `& | < > ^ ( ) ; ' !` are not interpreted
 * by `cmd.exe`. Every failure is swallowed: non-Windows hosts and ACL-less filesystems
 * (FAT/exFAT/network shares) must keep working exactly as before.
 */
export function enforceWindowsUserOnlyAcl(targetPath, { directory = false } = {}) {
  if (process.platform !== 'win32' || !targetPath) return false;
  const principal = windowsAclPrincipal();
  if (!principal) return false;
  try {
    execFileSync(
      'icacls',
      [
        targetPath,
        '/inheritance:r',
        '/grant:r',
        directory ? `${principal}:(OI)(CI)(F)` : `${principal}:(F)`,
      ],
      { stdio: 'ignore', windowsHide: true, timeout: 15000 },
    );
    return true;
  } catch {
    return false;
  }
}

/** Directory hardening: `0700` on POSIX, user-only inherited DACL on win32. */
function hardenSecretDir(dir) {
  enforcePosixMode(dir, 0o700);
  enforceWindowsUserOnlyAcl(dir, { directory: true });
}

/** File hardening: `0600` on POSIX, user-only DACL on win32. */
function hardenSecretFile(filePath) {
  enforcePosixMode(filePath, 0o600);
  enforceWindowsUserOnlyAcl(filePath, { directory: false });
}

function ensureParentDir(dir) {
  const firstCreated = fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  if (firstCreated) {
    const stopAt = path.resolve(firstCreated);
    let cur = path.resolve(dir);
    for (let depth = 0; depth < 64; depth++) {
      enforcePosixMode(cur, 0o700);
      if (cur === stopAt) break;
      const parent = path.dirname(cur);
      if (parent === cur) break;
      cur = parent;
    }
    enforceWindowsUserOnlyAcl(dir, { directory: true });
  } else {
    const base = path.basename(path.resolve(dir));
    if (WINDOWS_SECRET_DIR_BASENAMES.has(base)) {
      hardenSecretDir(dir);
    }
  }
}

function validateConfigShape(cfg) {
  if (!isPlainObject(cfg)) {
    throw new Error('Invalid config: expected a JSON object');
  }
  if (cfg.profiles !== undefined && !Array.isArray(cfg.profiles)) {
    throw new Error('Invalid config: "profiles" must be an array');
  }
  if (cfg.providers !== undefined && !isPlainObject(cfg.providers)) {
    throw new Error('Invalid config: "providers" must be an object');
  }
  if (Array.isArray(cfg.profiles)) {
    for (let i = 0; i < cfg.profiles.length; i++) {
      const p = cfg.profiles[i];
      if (!isPlainObject(p)) {
        throw new Error(`Invalid config: profiles[${i}] must be an object`);
      }
      if (typeof p.baseUrl === 'string' && p.baseUrl.trim()) {
        validateUpstreamUrl(p.baseUrl);
      }
    }
  }
  if (isPlainObject(cfg.providers)) {
    for (const [k, prov] of Object.entries(cfg.providers)) {
      if (isDangerousPropKey(k) || !isPlainObject(prov)) continue;
      if (typeof prov.baseUrl === 'string' && prov.baseUrl.trim()) {
        validateUpstreamUrl(prov.baseUrl);
      }
    }
  }
}

function parseConfigJsonText(rawText) {
  const trimmed = String(rawText || '').trim();
  if (!trimmed) {
    return { config: migrateAndNormalizeConfig({}), slotMap: {} };
  }
  const obj = sanitizeJsonTree(JSON.parse(trimmed), 0);
  if (!isPlainObject(obj)) {
    throw new Error('Invalid config file: expected JSON object');
  }
  if (isPlainObject(obj.config)) {
    validateConfigShape(obj.config);
    return {
      config: migrateAndNormalizeConfig(obj.config),
      slotMap: sanitizeSlotMap(obj.slotMap || {}),
    };
  }
  validateConfigShape(obj);
  return {
    config: migrateAndNormalizeConfig(obj),
    slotMap: sanitizeSlotMap(obj.slotMap || {}),
  };
}

export function getDefaultConfigPath() {
  if (process.env.AGY_BYOK_CONFIG_PATH && process.env.AGY_BYOK_CONFIG_PATH.trim()) {
    return path.resolve(process.env.AGY_BYOK_CONFIG_PATH.trim());
  }
  try {
    const scriptDir = path.dirname(fileURLToPath(import.meta.url));
    return path.join(scriptDir, 'config.json');
  } catch {
    return path.join(os.homedir(), '.agy-remote-byok', 'config.json');
  }
}

export function saveStoredState(filePath, { config, slotMap = {} }) {
  const resolved = path.resolve(filePath || getDefaultConfigPath());
  const dir = path.dirname(resolved);
  ensureParentDir(dir);
  const safeConfig = sanitizeJsonTree(config, 0);
  const safeSlotMap = sanitizeJsonTree(slotMap, 0);
  const payload = {
    format: LOCAL_STATE_FORMAT,
    version: 1,
    updatedAt: new Date().toISOString(),
    config: migrateAndNormalizeConfig(safeConfig),
    slotMap: sanitizeSlotMap(safeSlotMap),
  };
  const data = `${JSON.stringify(payload, null, 2)}\n`;
  const configHash = crypto.createHash('sha256').update(data, 'utf8').digest('hex');
  const tmpPath = `${resolved}.tmp.${process.pid}.${crypto.randomBytes(12).toString('hex')}`;
  let createdTmp = false;
  try {
    fs.writeFileSync(tmpPath, data, { encoding: 'utf8', mode: 0o600, flag: 'wx' });
    createdTmp = true;
    // Harden the TEMP file before the rename: on win32 the rename replaces the destination
    // inode so any ACL previously applied to `resolved` (or inherited from the directory)
    // is discarded — the tmp file must already carry the owner-only DACL.
    hardenSecretFile(tmpPath);
    fs.renameSync(tmpPath, resolved);
    createdTmp = false;
    hardenSecretFile(resolved);
  } catch (err) {
    if (createdTmp) {
      try {
        fs.unlinkSync(tmpPath);
      } catch {
        // ignore cleanup error
      }
    }
    throw err;
  }
  return { filePath: resolved, configHash };
}

export function loadStoredState(filePath) {
  const resolved = path.resolve(filePath || getDefaultConfigPath());
  if (!fs.existsSync(resolved)) {
    return {
      config: migrateAndNormalizeConfig({}),
      slotMap: {},
      exists: false,
      filePath: resolved,
      mtimeMs: 0,
      ctimeMs: 0,
      size: 0,
      ino: 0,
      configHash: '',
    };
  }
  const stat = fs.statSync(resolved);
  if (stat.size > MAX_CONFIG_BYTES) {
    throw new Error(`Config file exceeds maximum allowed size (${MAX_CONFIG_BYTES} bytes): ${resolved}`);
  }
  const raw = fs.readFileSync(resolved, 'utf8');
  const configHash = crypto.createHash('sha256').update(raw, 'utf8').digest('hex');
  const parsed = parseConfigJsonText(raw);
  return {
    config: parsed.config,
    slotMap: parsed.slotMap,
    exists: true,
    filePath: resolved,
    mtimeMs: stat.mtimeMs,
    ctimeMs: stat.ctimeMs,
    size: stat.size,
    ino: stat.ino,
    configHash,
  };
}


// ============================================================================
// 5. Strict-Loopback CloudCode Hybrid Proxy Server
// ============================================================================

export const DEFAULT_PROXY_PORT = 45269;
export const PROXY_VERSION = '1.0.0';
export const DEFAULT_CLOUDCODE_HOSTS = Object.freeze([
  'https://daily-cloudcode-pa.googleapis.com',
  'https://cloudcode-pa.googleapis.com',
]);

const CONNECT_TIMEOUT_MS = 15_000;
const STREAM_READ_TIMEOUT_MS = 300_000;
const GENERATE_READ_TIMEOUT_MS = 300_000;
const NON_STREAM_READ_TIMEOUT_MS = 60_000;
export const MAX_REQUEST_BODY_BYTES = 64 * 1024 * 1024;
export const MAX_ERROR_BODY_BYTES = 1 * 1024 * 1024;

const LOOPBACK_HOST_HEADER_RE = /^(127\.0\.0\.1|localhost|\[::1\])(:\d+)?$/i;
const RFC7230_TOKEN_RE = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;
const SECRET_HEADER_NAME_RE = /(auth|key|token|secret|cookie|credential|bearer|pass)/i;
const CORS_SAFELISTED_CONTENT_TYPES = new Set([
  'text/plain',
  'application/x-www-form-urlencoded',
  'multipart/form-data',
]);
const SUPPORTED_CONTENT_ENCODINGS = new Set(['', 'identity', 'gzip', 'x-gzip', 'br', 'deflate']);

const HOP_BY_HOP_HEADERS = new Set([
  'host',
  'content-length',
  'connection',
  'keep-alive',
  'proxy-authenticate',
  'proxy-authorization',
  'x-agy-byok-token',
  'proxy-connection',
  'te',
  'trailer',
  'transfer-encoding',
  'upgrade',
  'content-encoding',
]);


/**
 * Enforces strict loopback binding so API keys and Google OAuth tokens are never exposed to LAN.
 */
export function normalizeLoopbackHost(host) {
  const h = typeof host === 'string' ? host.trim().toLowerCase() : '127.0.0.1';
  if (!h || h === '127.0.0.1' || h === 'localhost') return '127.0.0.1';
  if (h === '::1' || h === '[::1]') return '::1';
  throw new Error(
    `Refusing non-loopback bind host "${host}". Desktop BYOK Proxy strictly binds to loopback (127.0.0.1) to protect OAuth tokens and API keys.`,
  );
}

/**
 * Redacts Bearer tokens / API keys / URL credentials / active secrets from diagnostic text.
 */
export function redactSecrets(text, extraSecrets = []) {
  return redactSensitiveTokens(text, extraSecrets);
}

/**
 * Strips any URL userinfo credentials before exposing an upstream URL in /health or logs.
 */
export function sanitizeUrlForDisplay(rawUrl) {
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) return '';
  try {
    const u = new URL(rawUrl.trim());
    u.username = '';
    u.password = '';
    return u.toString().replace(/\/+$/, '');
  } catch {
    return redactSecrets(rawUrl);
  }
}

/**
 * Validates incoming requests against browser CSRF and DNS-rebinding attacks:
 * - Enforces strict loopback `Host` header (`127.0.0.1`, `localhost`, `[::1]` with optional port)
 * - Rejects requests carrying `Origin` or `Sec-Fetch-Site` (other than `none`) with HTTP 403
 * - Rejects CORS-safelisted `Content-Type` (`text/plain`, `application/x-www-form-urlencoded`,
 *   `multipart/form-data`) on POST/PUT/PATCH `/cloudcode/*` with HTTP 415
 */
export function validateIncomingRequestSecurity(req, pathname) {
  const headers = (req && req.headers) || {};
  const hostHeader = typeof headers.host === 'string' ? headers.host.trim() : '';
  if (!hostHeader || !LOOPBACK_HOST_HEADER_RE.test(hostHeader)) {
    return {
      ok: false,
      status: 403,
      message: 'Forbidden: Host header must be a loopback address (127.0.0.1, localhost, or [::1])',
    };
  }

  if (headers.origin !== undefined && String(headers.origin).trim() !== '') {
    return {
      ok: false,
      status: 403,
      message: 'Forbidden: browser Origin header is not permitted',
    };
  }

  if (headers['sec-fetch-site'] !== undefined) {
    const sfs = String(headers['sec-fetch-site']).trim().toLowerCase();
    if (sfs && sfs !== 'none') {
      return {
        ok: false,
        status: 403,
        message: 'Forbidden: cross-origin Sec-Fetch-Site header is not permitted',
      };
    }
  }

  const method = String((req && req.method) || 'GET').toUpperCase();
  const isCloudCode = pathname === '/cloudcode' || pathname.startsWith('/cloudcode/');
  if (isCloudCode && (method === 'POST' || method === 'PUT' || method === 'PATCH')) {
    const rawCt = typeof headers['content-type'] === 'string' ? headers['content-type'] : '';
    const mediaType = rawCt.split(';')[0].trim().toLowerCase();
    if (mediaType && CORS_SAFELISTED_CONTENT_TYPES.has(mediaType)) {
      return {
        ok: false,
        status: 415,
        message: `Unsupported Media Type: "${mediaType}" is not permitted on /cloudcode/*; use application/json`,
      };
    }
  }

  return { ok: true, status: 200, message: '' };
}

export const AUTH_TOKEN_ENV = 'AGY_BYOK_TOKEN';
export const HEADER_BYOK_TOKEN = 'x-agy-byok-token';

export function generateAuthToken() {
  return crypto.randomBytes(32).toString('hex');
}

export function normalizeAuthToken(raw) {
  const tok = String(raw || '').trim().toLowerCase();
  if (tok.length < 32 || !/^[0-9a-f]+$/.test(tok)) return '';
  return tok;
}

export function resolveAuthToken(explicit) {
  const fromExplicit = normalizeAuthToken(explicit);
  if (fromExplicit) return fromExplicit;
  const fromEnv = normalizeAuthToken(process.env[AUTH_TOKEN_ENV]);
  if (fromEnv) return fromEnv;
  return generateAuthToken();
}

export function deriveByokPathToken(authToken) {
  const tok = normalizeAuthToken(authToken);
  if (!tok) return '';
  return 'k' + crypto.createHash('sha256').update('byok:' + tok).digest('hex').slice(0, 32);
}

function tokensEqual(expected, provided) {
  const a = Buffer.from(normalizeAuthToken(expected));
  const b = Buffer.from(normalizeAuthToken(provided));
  if (a.length === 0 || a.length !== b.length) return false;
  return crypto.timingSafeEqual(a, b);
}

function pathTokensEqual(expected, provided) {
  const a = Buffer.from(String(expected || ''));
  const b = Buffer.from(String(provided || ''));
  if (a.length === 0 || a.length !== b.length) return false;
  return crypto.timingSafeEqual(a, b);
}

function stripPrefixedPathToken(pathname, prefix, expectedPathToken) {
  if (pathname === prefix) return { path: pathname, matched: false };
  const need = prefix + '/';
  if (!pathname.startsWith(need)) return { path: pathname, matched: false };
  const rest = pathname.slice(need.length);
  const slash = rest.indexOf('/');
  const seg = slash >= 0 ? rest.slice(0, slash) : rest;
  const remainder = slash >= 0 ? rest.slice(slash) : '';
  if (!pathTokensEqual(expectedPathToken, seg)) return { path: pathname, matched: false };
  return { path: remainder ? prefix + remainder : prefix, matched: true };
}

export function authorizeSidecarRequest(req, authToken) {
  const rawUrl = (req && req.url) || '/';
  const qIdx = rawUrl.indexOf('?');
  const pathname = qIdx >= 0 ? rawUrl.slice(0, qIdx) : rawUrl;
  const expected = normalizeAuthToken(authToken);
  if (!expected) return { ok: false, path: pathname };
  const headers = (req && req.headers) || {};
  const presented = normalizeAuthToken(headers[HEADER_BYOK_TOKEN] || headers['x-agy-byok-token']);
  const headerOk = tokensEqual(expected, presented);
  const pathTok = deriveByokPathToken(expected);
  const health = stripPrefixedPathToken(pathname, '/health', pathTok);
  if (health.matched) return { ok: true, path: health.path };
  const cloud = stripPrefixedPathToken(pathname, '/cloudcode', pathTok);
  if (cloud.matched) return { ok: true, path: cloud.path };
  if (headerOk) return { ok: true, path: pathname };
  return { ok: false, path: pathname };
}

export function buildAuthenticatedCloudCodeUrl(host, port, authToken) {
  return buildAuthenticatedSidecarUrl(host, port, '/cloudcode', authToken);
}

export function buildAuthenticatedHealthUrl(host, port, authToken) {
  return buildAuthenticatedSidecarUrl(host, port, '/health', authToken);
}

function buildAuthenticatedSidecarUrl(host, port, prefix, authToken) {
  const hostDisplay = host === '::1' ? '[::1]' : host;
  const pathTok = deriveByokPathToken(authToken);
  if (!pathTok) return `http://${hostDisplay}:${port}${prefix}`;
  return `http://${hostDisplay}:${port}${prefix}/${pathTok}`;
}

export function authTokenPathForConfig(configPath) {
  const cfg = configPath ? path.resolve(configPath) : getDefaultConfigPath();
  return path.join(path.dirname(cfg), 'proxy.token');
}

export function writeAuthTokenFile(filePath, token) {
  const tok = normalizeAuthToken(token);
  if (!tok) throw new Error('refusing to write empty BYOK auth token');
  ensureParentDir(path.dirname(filePath));
  const tmpPath = `${filePath}.${process.pid}.${crypto.randomBytes(6).toString('hex')}.tmp`;
  fs.writeFileSync(tmpPath, tok + '\n', { mode: 0o600, flag: 'wx' });
  try {
    fs.chmodSync(tmpPath, 0o600);
  } catch {
    // Windows may ignore POSIX modes
  }
  fs.renameSync(tmpPath, filePath);
  try {
    fs.chmodSync(filePath, 0o600);
  } catch {
    // Windows may ignore POSIX modes
  }
}

const DANGEROUS_PROP_KEYS = new Set(['__proto__', 'constructor', 'prototype']);

/**
 * Sanitizes profile customHeaders:
 * - Blocks hop-by-hop and HTTP framing headers (Host, Content-Length, Transfer-Encoding, etc.)
 * - Validates RFC 7230 header field-name token chars and rejects CR/LF/NUL in values
 * - Deduplicates case-insensitively
 */
export function sanitizeCustomHeaders(rawCustomHeaders) {
  const result = {};
  const seenLower = new Map();
  if (!isPlainObject(rawCustomHeaders)) return result;
  let count = 0;
  for (const [k, v] of Object.entries(rawCustomHeaders)) {
    const kt = String(k || '').trim();
    const vt = String(v ?? '').trim();
    if (!kt || !vt) continue;
    if (DANGEROUS_PROP_KEYS.has(kt.toLowerCase())) continue;
    if (kt.length > 128 || vt.length > 8192) continue;
    const kl = kt.toLowerCase();
    if (HOP_BY_HOP_HEADERS.has(kl)) continue;
    if (!RFC7230_TOKEN_RE.test(kt)) continue;
    if (/[\x00-\x08\x0a-\x1f\x7f]/.test(vt)) continue;
    const prevKey = seenLower.get(kl);
    if (prevKey !== undefined && prevKey !== kt) {
      delete result[prevKey];
    } else if (prevKey === undefined) {
      if (count >= 64) break;
      count++;
    }
    seenLower.set(kl, kt);
    result[kt] = vt;
  }
  return result;
}

function setHeaderCaseInsensitive(headersObj, name, value) {
  const targetLower = name.toLowerCase();
  for (const existing of Object.keys(headersObj)) {
    if (existing.toLowerCase() === targetLower && existing !== name) {
      delete headersObj[existing];
    }
  }
  headersObj[name] = value;
}

function collectAttemptSecrets(cand, sanitizedCustomHeaders) {
  const secrets = [];
  if (cand && typeof cand.apiKey === 'string' && cand.apiKey.trim()) {
    secrets.push(cand.apiKey.trim());
  }
  if (isPlainObject(sanitizedCustomHeaders)) {
    for (const [k, v] of Object.entries(sanitizedCustomHeaders)) {
      if (SECRET_HEADER_NAME_RE.test(k) && typeof v === 'string' && v.trim()) {
        secrets.push(v.trim());
      }
    }
  }
  return secrets;
}

export function stripProxyEpochPrefix(subPath) {
  if (!subPath || typeof subPath !== 'string') return '/';
  if (subPath.startsWith('/s') && subPath.length > 2) {
    let i = 2;
    while (i < subPath.length && subPath[i] >= '0' && subPath[i] <= '9') {
      i++;
    }
    if (i > 2) {
      if (i === subPath.length) return '/';
      if (subPath[i] === '/') return subPath.slice(i);
    }
  }
  return subPath;
}

function isOrchestratorModelKey(k) {
  return (
    k === 'gemini-pro-coordinator' ||
    k === 'gemini-pro-orchestrator' ||
    (typeof k === 'string' && k.startsWith('gemini-pro-orchestrator-'))
  );
}

function isCatalogQuotaExhausted(entry, nowMs = Date.now()) {
  if (!isPlainObject(entry) || !isPlainObject(entry.quotaInfo)) return false;
  const rem = Number(entry.quotaInfo.remainingFraction);
  if (!Number.isFinite(rem) || rem > 0) return false;
  const rt = entry.quotaInfo.resetTime;
  let resetMs = 0;
  if (typeof rt === 'string' && rt.trim()) {
    const parsed = Date.parse(rt.trim());
    if (Number.isFinite(parsed)) resetMs = parsed;
  } else if (typeof rt === 'number' && Number.isFinite(rt)) {
    resetMs = rt > 1e12 ? rt : rt * 1000;
  } else if (isPlainObject(rt)) {
    const sec = Number(rt.seconds || 0);
    const nanos = Number(rt.nanos || 0);
    if (Number.isFinite(sec) && sec > 0) resetMs = sec * 1000 + Math.floor(nanos / 1e6);
  }
  return !(resetMs > 0 && resetMs <= nowMs);
}

function isStreamingPath(subPath) {
  return (
    typeof subPath === 'string' &&
    (subPath.includes('streamGenerateContent') ||
      subPath.includes('streamProxyCommand') ||
      subPath.includes('StreamProxyCommand') ||
      subPath.includes('connectInstance') ||
      subPath.includes('ConnectInstance'))
  );
}

function resolveReadTimeoutMs(subPath, forceStream = false) {
  if (forceStream || isStreamingPath(subPath)) return STREAM_READ_TIMEOUT_MS;
  if (typeof subPath === 'string' && subPath.includes('generateContent')) return GENERATE_READ_TIMEOUT_MS;
  return NON_STREAM_READ_TIMEOUT_MS;
}

function buildCatalogModelEntry({
  displayName,
  modelEnumName,
  supportsThinking,
  supportsImages,
  maxTokens,
  maxOutputTokens,
  tagTitle,
  disabled,
}) {
  const rawMaxTokens = maxTokens > 0 ? maxTokens : 128000;
  // EVERGREEN uses GetDefaultCheckpointConfigForModel (maxTokens - 40000); ensure > 40000 floor.
  const effectiveMaxTokens = rawMaxTokens <= 40000 ? 65536 : rawMaxTokens;
  const info = {
    displayName,
    model: modelEnumName,
    // liblanguage_server utils.GetCheckpointConfig clamps GOOGLE_VERTEX/GOOGLE_GEMINI/ANTHROPIC_VERTEX
    // to 256000 tokens. EVERGREEN uses GetDefaultCheckpointConfigForModel (maxTokens - 40000)
    // while preserving Gemini target semantics in IsGeminiTarget/resolveAPIProvider.
    apiProvider: 'API_PROVIDER_GOOGLE_EVERGREEN',
    modelProvider: 'MODEL_PROVIDER_GOOGLE',
    supportsThinking: Boolean(supportsThinking),
    supportsImages: supportsImages !== false,
    recommended: true,
    maxTokens: effectiveMaxTokens,
    // language_server requires maxOutputTokens <= 40000 (MaxTokenLimit = ctx - 40000).
    maxOutputTokens: Math.min(
      maxOutputTokens > 0 ? maxOutputTokens : 32768,
      effectiveMaxTokens,
      32768
    ),
    quotaInfo: {
      remainingFraction: disabled ? 0.0 : 1.0,
    },
    supportedMimeTypes: {
      'text/plain': true,
      'image/png': true,
      'image/jpeg': true,
      'image/webp': true,
      'application/pdf': true,
    },
  };
  if (disabled) info.disabled = true;
  if (supportsThinking) {
    const baseBudget = Math.min(16384, Math.max(1024, Math.trunc(effectiveMaxTokens / 4)));
    const maxThinking = Math.max(1, Math.trunc(info.maxOutputTokens / 2));
    info.thinkingBudget = Math.min(baseBudget, maxThinking);
  }
  if (tagTitle) info.tagTitle = tagTitle;
  return info;
}

/**
 * Computes the list of active BYOK catalog entries and allocates deterministic `M1500..M1649` slots.
 * Shared by both `/v1internal:fetchAvailableModels` injection and the `models` CLI command.
 */
export function buildActiveByokEntries(cfg, slotMap, health, nowMs = Date.now()) {
  if (!isPlainObject(cfg) || !cfg.enabled) {
    return { entries: [], slotMapChanged: false };
  }

  const multiMode = Boolean(cfg.multiProviderMode) || cfg.activeProvider === 'multi';
  const autoFailover = cfg.autoFailover !== false;
  const profiles = getUsableProfilesForHybrid(cfg, health, nowMs);
  if (profiles.length === 0) {
    return { entries: [], slotMapChanged: false };
  }

  const healthyModelIds = new Set();
  if (multiMode) {
    for (const sp of profiles) {
      if (!sp || (health && health.isHardBlocked(sp.id, nowMs))) continue;
      for (const mid of sp.enabledModelIds) {
        if (mid) healthyModelIds.add(mid.toLowerCase());
      }
    }
  }

  const pending = [];
  const activeKeys = new Set();
  const maxByokSlots = BYOK_PLACEHOLDER_MAX - BYOK_PLACEHOLDER_START;
  const limitCount = multiMode ? profiles.length : 1;

  for (let pi = 0; pi < limitCount; pi++) {
    const spec = profiles[pi];
    if (!spec || !spec.rawJson) continue;
    const blocked = Boolean(health && health.isHardBlocked(spec.id, nowMs));
    const statusCat = blocked && health ? health.getState(spec.id).status : '';
    const tag = blocked ? (statusCat === STATUS_AUTH_ERROR ? 'Auth Err' : 'Exhausted') : 'API Key';
    const targetPid = multiMode ? spec.id : AUTO_PROFILE_ID;
    const appendProfTag = multiMode && profiles.length > 1;

    const mArr = Array.isArray(spec.rawJson.models) ? spec.rawJson.models : [];
    for (const m of mArr) {
      if (pending.length >= maxByokSlots) break;
      if (!isPlainObject(m) || m.enabled === false) continue;
      const rawId = typeof m.modelId === 'string' ? m.modelId.trim() : '';
      if (!rawId) continue;
      if (multiMode && blocked && autoFailover && healthyModelIds.has(rawId.toLowerCase())) {
        continue;
      }

      let baseDisp = typeof m.displayName === 'string' && m.displayName.trim() ? m.displayName.trim() : rawId;
      if (appendProfTag && !baseDisp.includes(spec.name)) {
        baseDisp = `${baseDisp} [${spec.name}]`;
      }
      const supportsThinking = Boolean(m.supportsThinking);
      const maxTokens = Number(m.maxTokens) || 128000;
      const maxOutputTokens = Number(m.maxOutputTokens) || 32768;

      const efforts = extractCanonicalEfforts(m);
      const remainingSlots = maxByokSlots - pending.length;
      if (efforts.length >= 2 && efforts.length <= remainingSlots) {
        for (const ef of efforts) {
          const efKey = makeByokModelKey(targetPid, rawId, ef);
          if (activeKeys.has(efKey)) continue;
          activeKeys.add(efKey);
          pending.push({
            modelKey: efKey,
            displayName: `${baseDisp} (${formatEffortDisplayName(ef)})`,
            supportsThinking: ef !== 'none',
            maxTokens,
            maxOutputTokens,
            tagTitle: tag,
            disabled: blocked,
            profileId: spec.id,
            profileName: spec.name,
            providerId: spec.providerId,
            wireProtocol: spec.wireProtocol,
            rawModelId: rawId,
            effort: ef,
          });
        }
      } else {
        const modelKey = makeByokModelKey(targetPid, rawId);
        if (activeKeys.has(modelKey)) continue;
        activeKeys.add(modelKey);
        pending.push({
          modelKey,
          displayName: baseDisp,
          supportsThinking,
          maxTokens,
          maxOutputTokens,
          tagTitle: tag,
          disabled: blocked,
          profileId: spec.id,
          profileName: spec.name,
          providerId: spec.providerId,
          wireProtocol: spec.wireProtocol,
          rawModelId: rawId,
          effort: '',
        });
      }
    }
  }

  let slotMapChanged = false;
  const entries = [];
  for (const item of pending) {
    if (entries.length >= maxByokSlots) break;
    const { slot, changed } = allocateStableByokSlot(slotMap, item.modelKey, activeKeys);
    if (changed) slotMapChanged = true;
    entries.push({
      ...item,
      slot,
      enumName: `MODEL_PLACEHOLDER_M${slot}`,
    });
  }

  return { entries, slotMapChanged };
}

/**
 * Injects enabled BYOK models + synthetic Hybrid Orchestrator into a CloudCode `fetchAvailableModels` JSON root.
 */
export function injectHybridModelsIntoCatalog(root, { config, slotMap, health, runtimeState }, nowMs = Date.now()) {
  if (!isPlainObject(root) || !isPlainObject(config) || !config.enabled) {
    return { injectedIds: [], slotMapChanged: false };
  }

  if (!isPlainObject(root.models)) {
    root.models = {};
  }
  const modelsObj = root.models;

  const sortedIds = new Set();
  if (Array.isArray(root.agentModelSorts)) {
    for (const sObj of root.agentModelSorts) {
      if (!isPlainObject(sObj) || !Array.isArray(sObj.groups)) continue;
      for (const gObj of sObj.groups) {
        if (!isPlainObject(gObj) || !Array.isArray(gObj.modelIds)) continue;
        for (const mid of gObj.modelIds) {
          if (typeof mid === 'string' && mid.trim()) sortedIds.add(mid.trim());
        }
      }
    }
  }

  let hasEnabledOrchestrator = false;
  let hadNativeOrchestrator = false;
  let firstEnabledGoogleModelId = null;
  for (const [k, entry] of Object.entries(modelsObj)) {
    const entryDisabled = isPlainObject(entry) && entry.disabled === true;
    if (isOrchestratorModelKey(k)) {
      if (!entryDisabled && (sortedIds.size === 0 || sortedIds.has(k))) {
        hadNativeOrchestrator = true;
        if (!isCatalogQuotaExhausted(entry, nowMs)) {
          hasEnabledOrchestrator = true;
        }
      }
      continue;
    }
    if (!k.startsWith(BYOK_MODEL_PREFIX) && !entryDisabled && !isCatalogQuotaExhausted(entry, nowMs)) {
      if (firstEnabledGoogleModelId === null) {
        firstEnabledGoogleModelId = k;
      } else {
        const kLow = k.toLowerCase();
        const curLow = firstEnabledGoogleModelId.toLowerCase();
        const curGood = curLow.includes('high') || curLow.includes('medium');
        const kGood = kLow.includes('high') || kLow.includes('medium');
        if (!curGood && kGood) {
          firstEnabledGoogleModelId = k;
        }
      }
    }
  }
  if (runtimeState) {
    runtimeState.hasNativeEnabledOrchestrator = hasEnabledOrchestrator;
  }

  const { entries, slotMapChanged } = buildActiveByokEntries(config, slotMap, health, nowMs);
  if (entries.length === 0) {
    if (runtimeState) runtimeState.syntheticOrchestratorFallbackModel = null;
    return { injectedIds: [], slotMapChanged };
  }

  const injectedIds = [];
  for (const entry of entries) {
    modelsObj[entry.modelKey] = buildCatalogModelEntry({
      displayName: entry.displayName,
      modelEnumName: entry.enumName,
      supportsThinking: entry.supportsThinking,
      maxTokens: entry.maxTokens,
      maxOutputTokens: entry.maxOutputTokens,
      tagTitle: entry.tagTitle,
      disabled: entry.disabled,
    });
    injectedIds.push(entry.modelKey);
  }

  // Inject synthetic Hybrid Orchestrator when Google didn't expose a healthy native one
  // (missing, disabled, or quota-exhausted).
  if (!hasEnabledOrchestrator) {
    const firstByokKey = injectedIds[0];
    const orchEnum = `MODEL_PLACEHOLDER_M${BYOK_ORCHESTRATOR_SLOT}`;
    modelsObj[BYOK_ORCHESTRATOR_MODEL_ID] = buildCatalogModelEntry({
      displayName: 'Orchestrator',
      modelEnumName: orchEnum,
      supportsThinking: true,
      maxTokens: 1048576,
      maxOutputTokens: 32768,
      tagTitle: 'Hybrid',
      disabled: false,
    });
    injectedIds.unshift(BYOK_ORCHESTRATOR_MODEL_ID);
    if (runtimeState) {
      runtimeState.syntheticOrchestratorFallbackModel = hadNativeOrchestrator ? firstByokKey : (firstEnabledGoogleModelId || firstByokKey);
    }
  } else if (runtimeState) {
    runtimeState.syntheticOrchestratorFallbackModel = null;
  }

  // Append injected IDs into agentModelSorts[0].groups[0].modelIds
  if (!Array.isArray(root.agentModelSorts)) root.agentModelSorts = [];
  if (!isPlainObject(root.agentModelSorts[0])) {
    root.agentModelSorts[0] = { displayName: 'Recommended', groups: [] };
  }
  const firstSort = root.agentModelSorts[0];
  if (!Array.isArray(firstSort.groups)) firstSort.groups = [];
  if (!isPlainObject(firstSort.groups[0])) {
    firstSort.groups[0] = { modelIds: [] };
  }
  const targetGroup = firstSort.groups[0];
  if (!Array.isArray(targetGroup.modelIds)) targetGroup.modelIds = [];

  for (const id of injectedIds) {
    if (!targetGroup.modelIds.includes(id)) {
      targetGroup.modelIds.push(id);
    }
  }

  return { injectedIds, slotMapChanged };
}

function readIncomingBody(req, maxBytes = MAX_REQUEST_BODY_BYTES) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let settled = false;
    const cleanup = () => {
      req.removeListener('data', onData);
      req.removeListener('end', onEnd);
      req.removeListener('error', onError);
      req.removeListener('aborted', onAborted);
      req.removeListener('close', onClose);
    };
    const onData = (chunk) => {
      if (settled) return;
      total += chunk.length;
      if (total > maxBytes) {
        settled = true;
        cleanup();
        req.pause();
        const err = new Error(`Request body exceeds maximum allowed size (${maxBytes} bytes)`);
        err.statusCode = 413;
        err.code = 'ERR_BODY_TOO_LARGE';
        reject(err);
        return;
      }
      chunks.push(chunk);
    };
    const onEnd = () => {
      if (!settled) {
        settled = true;
        cleanup();
        resolve(Buffer.concat(chunks));
      }
    };
    const onError = (err) => {
      if (!settled) {
        settled = true;
        cleanup();
        reject(err);
      }
    };
    const onAborted = () => {
      if (!settled) {
        settled = true;
        cleanup();
        const err = new Error('Client aborted request before body completed');
        err.code = 'ERR_CLIENT_ABORTED';
        reject(err);
      }
    };
    const onClose = () => {
      if (!settled && !req.complete) {
        settled = true;
        cleanup();
        const err = new Error('Client closed connection before body completed');
        err.code = 'ERR_CLIENT_ABORTED';
        reject(err);
      }
    };
    req.on('data', onData);
    req.on('end', onEnd);
    req.on('error', onError);
    req.on('aborted', onAborted);
    req.on('close', onClose);
  });
}

function readStreamToBuffer(stream, maxBytes = MAX_REQUEST_BODY_BYTES) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let total = 0;
    let settled = false;
    stream.on('data', (c) => {
      if (settled) return;
      total += c.length;
      if (total > maxBytes) {
        settled = true;
        const err = new Error(`Stream body exceeds maximum allowed size (${maxBytes} bytes)`);
        err.code = 'ERR_BODY_TOO_LARGE';
        if (typeof stream.destroy === 'function' && !stream.destroyed) {
          stream.destroy(err);
        }
        reject(err);
        return;
      }
      chunks.push(c);
    });
    stream.on('end', () => {
      if (!settled) {
        settled = true;
        resolve(Buffer.concat(chunks));
      }
    });
    stream.on('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    stream.on('aborted', () => {
      if (!settled) {
        settled = true;
        reject(new Error('Upstream stream aborted mid-transfer'));
      }
    });
  });
}

function normalizeContentEncoding(contentEncoding) {
  if (typeof contentEncoding !== 'string') return '';
  return contentEncoding.split(',')[0].trim().toLowerCase();
}

export function isSupportedContentEncoding(contentEncoding) {
  return SUPPORTED_CONTENT_ENCODINGS.has(normalizeContentEncoding(contentEncoding));
}

export function decodeEncodedBuffer(buf, contentEncoding, maxOutputLength = MAX_REQUEST_BODY_BYTES) {
  if (!buf || buf.length === 0) return buf;
  const enc = normalizeContentEncoding(contentEncoding);
  if (enc === '' || enc === 'identity') return buf;
  if (enc === 'gzip' || enc === 'x-gzip') return zlib.gunzipSync(buf, { maxOutputLength });
  if (enc === 'br') return zlib.brotliDecompressSync(buf, { maxOutputLength });
  if (enc === 'deflate') return zlib.inflateSync(buf, { maxOutputLength });
  return buf;
}

function createDecodedResponseStream(upstreamRes, contentEncoding, maxOutputLength = MAX_REQUEST_BODY_BYTES) {
  const enc = normalizeContentEncoding(contentEncoding);
  let decoder = null;
  if (enc === 'gzip' || enc === 'x-gzip') {
    decoder = zlib.createGunzip({ maxOutputLength });
  } else if (enc === 'br') {
    decoder = zlib.createBrotliDecompress({ maxOutputLength });
  } else if (enc === 'deflate') {
    decoder = zlib.createInflate({ maxOutputLength });
  }
  if (!decoder) return upstreamRes;

  let decodedBytes = 0;
  const limiter = new Transform({
    transform(chunk, _encoding, callback) {
      decodedBytes += chunk.length;
      if (decodedBytes > maxOutputLength) {
        const err = new Error(`Decoded response stream exceeds maximum allowed size (${maxOutputLength} bytes)`);
        err.code = 'ERR_BODY_TOO_LARGE';
        callback(err);
        return;
      }
      callback(null, chunk);
    },
  });

  const tearDownUpstream = () => {
    if (!upstreamRes.destroyed) upstreamRes.destroy();
  };
  const tearDownDecoder = (err) => {
    if (!decoder.destroyed) decoder.destroy(err);
    if (!limiter.destroyed) limiter.destroy(err);
  };

  upstreamRes.on('error', (err) => tearDownDecoder(err));
  upstreamRes.on('aborted', () => tearDownDecoder(new Error('Upstream response aborted mid-stream')));
  decoder.on('error', (err) => {
    tearDownUpstream();
    if (!limiter.destroyed) limiter.destroy(err);
  });
  limiter.on('error', () => {
    if (!decoder.destroyed) decoder.destroy();
    tearDownUpstream();
  });
  limiter.on('close', () => {
    if (!decoder.destroyed) decoder.destroy();
    if (!upstreamRes.complete && !upstreamRes.destroyed) tearDownUpstream();
  });

  upstreamRes.pipe(decoder).pipe(limiter);
  return limiter;
}

function writeJsonResponse(res, status, obj, extraHeaders = null) {
  if (res.headersSent) return;
  const body = Buffer.from(JSON.stringify(obj), 'utf8');
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': body.length,
    'Cache-Control': 'no-store',
    ...(extraHeaders || {}),
  });
  res.end(body);
}

function writeHttpJsonError(res, status, message, extraHeaders = null) {
  writeJsonResponse(
    res,
    status,
    {
      error: {
        message: String(message || 'Proxy error'),
        code: status,
      },
    },
    extraHeaders,
  );
}

function waitForDrainOrClose(res) {
  return new Promise((resolve) => {
    if (res.destroyed || res.writableEnded) {
      resolve();
      return;
    }
    const onDone = () => {
      res.removeListener('drain', onDone);
      res.removeListener('close', onDone);
      res.removeListener('error', onDone);
      resolve();
    };
    res.once('drain', onDone);
    res.once('close', onDone);
    res.once('error', onDone);
  });
}

function openHttpRequest({ urlString, method, headers, bodyBuf, timeoutMs, signal, selfPort = 0 }) {
  return new Promise((resolve, reject) => {
    if (signal && signal.aborted) {
      reject(new Error('Client cancelled request'));
      return;
    }
    let parsed;
    try {
      parsed = validateUpstreamUrl(urlString, { selfPort });
    } catch (err) {
      err.code = 'ERR_INVALID_UPSTREAM_URL';
      reject(err);
      return;
    }
    const mod = parsed.protocol === 'https:' ? https : http;
    const reqHeaders = { ...headers };
    if (bodyBuf && (method === 'POST' || method === 'PUT' || method === 'PATCH')) {
      reqHeaders['Content-Length'] = String(bodyBuf.length);
    }

    const effectivePort = Number(parsed.port || (parsed.protocol === 'https:' ? 443 : 80));
    const ssrfGuardedLookup = (hostname, options, cb) => {
      const callback = typeof options === 'function' ? options : cb;
      const opts = typeof options === 'object' && options !== null ? options : {};
      dns.lookup(hostname, { all: true, verbatim: true }, (err, addresses) => {
        if (err) {
          callback(err);
          return;
        }
        if (!Array.isArray(addresses) || addresses.length === 0) {
          callback(new Error(`DNS lookup returned no addresses for "${hostname}"`));
          return;
        }
        try {
          for (const entry of addresses) {
            validateResolvedIpAddress(entry.address, { selfPort, effectivePort });
          }
        } catch (ssrfErr) {
          ssrfErr.code = 'ERR_INVALID_UPSTREAM_URL';
          callback(ssrfErr);
          return;
        }
        if (opts.all) {
          callback(null, addresses);
        } else {
          callback(null, addresses[0].address, addresses[0].family);
        }
      });
    };

    let settled = false;
    let activeTimeoutMs = CONNECT_TIMEOUT_MS;
    const headerWaitMs = timeoutMs > 0 ? timeoutMs : GENERATE_READ_TIMEOUT_MS;
    const upstreamReq = mod.request(
      {
        protocol: parsed.protocol,
        hostname: parsed.hostname,
        port: effectivePort,
        path: `${parsed.pathname}${parsed.search}`,
        method,
        headers: reqHeaders,
        timeout: CONNECT_TIMEOUT_MS,
        lookup: ssrfGuardedLookup,
      },
      (upstreamRes) => {
        if (settled) {
          upstreamRes.on('error', () => {});
          upstreamRes.resume();
          return;
        }
        settled = true;
        activeTimeoutMs = headerWaitMs;
        upstreamReq.setTimeout(headerWaitMs);
        resolve({ upstreamReq, upstreamRes });
      },
    );

    const bumpHeaderWait = () => {
      if (settled) return;
      activeTimeoutMs = headerWaitMs;
      upstreamReq.setTimeout(headerWaitMs);
    };
    upstreamReq.on('socket', (socket) => {
      const eventName = parsed.protocol === 'https:' ? 'secureConnect' : 'connect';
      if (socket.connecting) {
        socket.once(eventName, bumpHeaderWait);
      } else {
        bumpHeaderWait();
      }
    });

    const onAbort = () => {
      upstreamReq.destroy(new Error('Client cancelled request'));
    };
    if (signal) {
      signal.addEventListener('abort', onAbort, { once: true });
      upstreamReq.once('close', () => signal.removeEventListener('abort', onAbort));
    }

    upstreamReq.on('timeout', () => {
      upstreamReq.destroy(new Error(`Upstream timeout after ${activeTimeoutMs}ms`));
    });
    upstreamReq.on('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });

    if (bodyBuf && bodyBuf.length > 0 && (method === 'POST' || method === 'PUT' || method === 'PATCH')) {
      upstreamReq.write(bodyBuf);
    }
    upstreamReq.end();
  });
}

function buildForwardHeaders(incomingHeaders, method, headerOverrides = null) {
  const out = {};
  const overrideLower = new Set();
  if (headerOverrides) {
    for (const k of Object.keys(headerOverrides)) {
      overrideLower.add(k.toLowerCase());
    }
  }
  let hasContentType = false;
  for (const [rawKey, rawVal] of Object.entries(incomingHeaders || {})) {
    if (rawVal === undefined) continue;
    const kl = rawKey.toLowerCase();
    if (HOP_BY_HOP_HEADERS.has(kl) || overrideLower.has(kl)) continue;
    if (kl === 'content-type') hasContentType = true;
    // Preserve Authorization and all other application headers verbatim!
    out[rawKey] = Array.isArray(rawVal) ? rawVal.join(', ') : String(rawVal);
  }
  if (headerOverrides) {
    for (const [k, v] of Object.entries(headerOverrides)) {
      if (v !== undefined && v !== null) {
        out[k] = String(v);
        if (k.toLowerCase() === 'content-type') hasContentType = true;
      }
    }
  }
  if (!hasContentType && (method === 'POST' || method === 'PUT' || method === 'PATCH')) {
    out['Content-Type'] = 'application/json; charset=utf-8';
  }
  return out;
}

/**
 * Creates a loopback-only Desktop Companion Hybrid Proxy server instance.
 */
export function createHybridProxyServer(options = {}) {
  const host = normalizeLoopbackHost(options.host || '127.0.0.1');
  const requestedPort = options.port !== undefined ? Number(options.port) : DEFAULT_PROXY_PORT;
  if (!Number.isInteger(requestedPort) || requestedPort < 0 || requestedPort > 65535) {
    throw new Error(`Invalid port: ${options.port}`);
  }

  const cloudCodeHosts =
    Array.isArray(options.cloudCodeHosts) && options.cloudCodeHosts.length > 0
      ? options.cloudCodeHosts.map((h) => {
          const cleaned = String(h).trim().replace(/\/+$/, '');
          validateUpstreamUrl(cleaned);
          return cleaned;
        })
      : [...DEFAULT_CLOUDCODE_HOSTS];

  const configPath = options.configPath || null;
  const maxRequestBodyBytes =
    Number.isInteger(options.maxRequestBodyBytes) && options.maxRequestBodyBytes > 0
      ? options.maxRequestBodyBytes
      : MAX_REQUEST_BODY_BYTES;
  const persistSlots = options.persistSlots !== false && Boolean(configPath);
  const authToken = resolveAuthToken(options.authToken);
  const health = options.health || new AiProfileHealth();
  const logger = options.logger || {
    info: (msg) => console.log(`[agy-byok-proxy] ${redactSecrets(msg)}`),
    warn: (msg) => console.warn(`[agy-byok-proxy] ${redactSecrets(msg)}`),
  };

  let state = {
    config: migrateAndNormalizeConfig(options.initialConfig || {}),
    slotMap: sanitizeSlotMap(options.initialSlotMap || {}),
    mtimeMs: 0,
    ctimeMs: 0,
    size: 0,
    ino: 0,
    configHash: '',
  };

  const runtimeState = {
    hasNativeEnabledOrchestrator: false,
    syntheticOrchestratorFallbackModel: null,
  };

  const activeControllers = new Set();

  function getBoundPort() {
    const addr = server.address();
    return addr && typeof addr === 'object' ? addr.port : requestedPort;
  }

  function clearHealthForChangedProfiles(prevConfig, nextConfig) {
    const prevById = new Map(extractSpecs(prevConfig).map((s) => [s.id, s]));
    const nextSpecs = extractSpecs(nextConfig);
    const nextIds = new Set();
    for (const nextSpec of nextSpecs) {
      nextIds.add(nextSpec.id);
      const prevSpec = prevById.get(nextSpec.id);
      if (
        !prevSpec ||
        prevSpec.apiKey !== nextSpec.apiKey ||
        prevSpec.baseUrl !== nextSpec.baseUrl ||
        prevSpec.providerId !== nextSpec.providerId
      ) {
        health.clearProfile(nextSpec.id);
      }
    }
    for (const prevId of prevById.keys()) {
      if (!nextIds.has(prevId)) {
        health.clearProfile(prevId);
      }
    }
  }

  function reloadStateIfNeeded() {
    if (typeof options.getState === 'function') {
      const ext = options.getState();
      if (ext && isPlainObject(ext.config)) {
        const nextConfig = migrateAndNormalizeConfig(ext.config);
        clearHealthForChangedProfiles(state.config, nextConfig);
        state.config = nextConfig;
        state.slotMap = ext.slotMap || state.slotMap;
      }
      return state;
    }
    if (!configPath) return state;
    try {
      if (!fs.existsSync(configPath)) {
        if (state.configHash || (Array.isArray(state.config.profiles) && state.config.profiles.length > 0)) {
          const emptyCfg = migrateAndNormalizeConfig({});
          clearHealthForChangedProfiles(state.config, emptyCfg);
          state = {
            config: emptyCfg,
            slotMap: {},
            mtimeMs: 0,
            ctimeMs: 0,
            size: 0,
            ino: 0,
            configHash: '',
          };
        }
        return state;
      }
      const st = fs.statSync(configPath);
      if (
        st.mtimeMs !== state.mtimeMs ||
        st.ctimeMs !== state.ctimeMs ||
        st.size !== state.size ||
        st.ino !== state.ino
      ) {
        const loaded = loadStoredState(configPath);
        clearHealthForChangedProfiles(state.config, loaded.config);
        state = {
          config: loaded.config,
          slotMap: loaded.slotMap,
          mtimeMs: loaded.mtimeMs,
          ctimeMs: loaded.ctimeMs,
          size: loaded.size,
          ino: loaded.ino,
          configHash: loaded.configHash || '',
        };
      }
    } catch (err) {
      logger.warn(`Failed to reload config: ${redactSecrets(err.message)}`);
    }
    return state;
  }

  function persistStateIfConfigured() {
    if (!persistSlots || !configPath) return;
    try {
      if (!fs.existsSync(configPath)) return;
      const loaded = loadStoredState(configPath);
      const saved = saveStoredState(configPath, { config: loaded.config, slotMap: state.slotMap });
      const st = fs.statSync(configPath);
      state.mtimeMs = st.mtimeMs;
      state.ctimeMs = st.ctimeMs;
      state.size = st.size;
      state.ino = st.ino;
      state.configHash = saved.configHash || '';
    } catch (err) {
      logger.warn(`Failed to persist updated slotMap: ${redactSecrets(err.message)}`);
    }
  }

  // Initial load from disk if configured
  if (configPath) {
    reloadStateIfNeeded();
  }

  async function openGoogleUpstreamWithFallback(
    method,
    subPath,
    incomingHeaders,
    bodyBuf,
    timeoutMs,
    signal,
    headerOverrides = null,
  ) {
    const fwdHeaders = buildForwardHeaders(incomingHeaders, method, headerOverrides);
    const normalizedSubPath = subPath.startsWith('/') ? subPath : `/${subPath}`;
    const selfPort = getBoundPort();
    let lastErr = null;
    for (let i = 0; i < cloudCodeHosts.length; i++) {
      const targetUrl = `${cloudCodeHosts[i]}${normalizedSubPath}`;
      try {
        const opened = await openHttpRequest({
          urlString: targetUrl,
          method,
          headers: fwdHeaders,
          bodyBuf,
          timeoutMs,
          signal,
          selfPort,
        });
        const status = opened.upstreamRes.statusCode || 502;
        if ((status === 404 || status >= 500) && i + 1 < cloudCodeHosts.length && !signal.aborted) {
          opened.upstreamRes.on('error', () => {});
          opened.upstreamRes.resume();
          continue;
        }
        return opened;
      } catch (err) {
        lastErr = err;
        if (signal.aborted || i + 1 >= cloudCodeHosts.length) throw err;
      }
    }
    throw lastErr || new Error('All CloudCode upstream hosts failed');
  }

  async function forwardToGoogleUpstream(req, res, subPath, plainBodyBuf, signal, isTitleReq = false) {
    const timeoutMs = resolveReadTimeoutMs(subPath, false);
    const { upstreamRes } = await openGoogleUpstreamWithFallback(
      req.method || 'POST',
      subPath,
      req.headers,
      plainBodyBuf,
      timeoutMs,
      signal,
    );

    const status = upstreamRes.statusCode || 200;
    const ct = upstreamRes.headers['content-type'] || 'application/json; charset=utf-8';
    const ce = upstreamRes.headers['content-encoding'];
    const bodyless = (req.method || '').toUpperCase() === 'HEAD' || status === 204 || status === 304;
    const isLoadCodeAssist = subPath.includes('loadCodeAssist') && status >= 200 && status < 300;
    const isStream =
      !bodyless &&
      !isLoadCodeAssist &&
      (String(ct).toLowerCase().includes('text/event-stream') || isStreamingPath(subPath));

    if (isTitleReq && status >= 200 && status < 300 && !bodyless && !isLoadCodeAssist) {
      let buffered = Buffer.alloc(0);
      let overflowed = false;
      await new Promise((resolve, reject) => {
        upstreamRes.on('data', (chunk) => {
          if (overflowed) return;
          if (buffered.length + chunk.length > MAX_TITLE_RESPONSE_BUFFER_BYTES) {
            overflowed = true;
            const respHeaders = { 'Content-Type': ct };
            if (isStream) respHeaders['Cache-Control'] = 'no-cache';
            if (ce) respHeaders['Content-Encoding'] = ce;
            res.writeHead(status, respHeaders);
            res.flushHeaders?.();
            res.write(buffered);
            res.write(chunk);
            buffered = null;
          } else {
            buffered = Buffer.concat([buffered, chunk]);
          }
        });
        upstreamRes.on('end', () => {
          resolve();
        });
        upstreamRes.on('aborted', () => {
          const err = new Error('Upstream SSE response aborted mid-stream');
          if (!overflowed && !res.destroyed) res.destroy(err);
          reject(err);
        });
        upstreamRes.on('error', (err) => reject(err));
      }).then(() => {
        if (overflowed) {
          if (!res.destroyed && !res.writableEnded) res.end();
          return;
        }
        if (res.destroyed || res.writableEnded) return;
        const sanitized = sanitizeTitleResponseBuffer(buffered, ce, isStream);
        if (sanitized) {
          res.writeHead(status, {
            'Content-Type': isStream ? 'text/event-stream; charset=utf-8' : ct,
            'Content-Length': String(sanitized.length),
            ...(isStream ? { 'Cache-Control': 'no-cache' } : {}),
          });
          res.end(sanitized);
          return;
        }
        const rawHeaders = {
          'Content-Type': ct,
          'Content-Length': String(buffered.length),
        };
        if (ce) rawHeaders['Content-Encoding'] = ce;
        res.writeHead(status, rawHeaders);
        res.end(buffered);
      }).catch((err) => {
        if (!res.destroyed) res.destroy(err);
      });
      return;
    }

    if (isStream) {
      const respHeaders = {
        'Content-Type': ct,
        'Cache-Control': 'no-cache',
      };
      if (ce) respHeaders['Content-Encoding'] = ce;
      res.writeHead(status, respHeaders);
      res.flushHeaders?.();

      await new Promise((resolve, reject) => {
        let settled = false;
        const cleanup = () => {
          res.removeListener('drain', onDrain);
          res.removeListener('close', onClientClose);
          res.removeListener('error', onClientError);
        };
        const finishResolve = () => {
          if (settled) return;
          settled = true;
          cleanup();
          resolve();
        };
        const finishReject = (err) => {
          if (settled) return;
          settled = true;
          cleanup();
          reject(err);
        };
        const onDrain = () => {
          if (!upstreamRes.destroyed) upstreamRes.resume();
        };
        const onClientClose = () => {
          if (!upstreamRes.destroyed) upstreamRes.destroy();
          finishResolve();
        };
        const onClientError = () => {
          if (!upstreamRes.destroyed) upstreamRes.destroy();
          finishResolve();
        };

        res.on('drain', onDrain);
        res.once('close', onClientClose);
        res.once('error', onClientError);

        upstreamRes.on('data', (chunk) => {
          if (res.destroyed || res.writableEnded) {
            if (!upstreamRes.destroyed) upstreamRes.destroy();
            return;
          }
          const ok = res.write(chunk);
          if (!ok) {
            upstreamRes.pause();
          }
        });
        upstreamRes.on('end', () => {
          if (!res.destroyed && !res.writableEnded) res.end();
          finishResolve();
        });
        upstreamRes.on('aborted', () => {
          const err = new Error('Upstream SSE response aborted mid-stream');
          if (!res.destroyed) res.destroy(err);
          finishReject(err);
        });
        upstreamRes.on('close', () => {
          if (!settled && !upstreamRes.complete) {
            const err = new Error('Upstream SSE connection closed unexpectedly');
            if (!res.destroyed) res.destroy(err);
            finishReject(err);
          }
        });
        upstreamRes.on('error', (err) => {
          if (!res.destroyed) res.destroy(err);
          finishReject(err);
        });
      });
      return;
    }

    if (bodyless) {
      upstreamRes.on('error', () => {});
      upstreamRes.resume();
    }
    const respBuf = bodyless ? Buffer.alloc(0) : await readStreamToBuffer(upstreamRes, maxRequestBodyBytes);
    const respHeaders = {
      'Content-Type': ct,
      'Content-Length': String(respBuf.length),
    };
    if (ce) respHeaders['Content-Encoding'] = ce;
    res.writeHead(status, respHeaders);
    res.end(respBuf);
  }

  async function handleFetchAvailableModels(req, res, subPath, plainBodyBuf, signal) {
    const { upstreamRes } = await openGoogleUpstreamWithFallback(
      req.method || 'POST',
      subPath,
      req.headers,
      plainBodyBuf,
      NON_STREAM_READ_TIMEOUT_MS,
      signal,
      { 'Accept-Encoding': 'gzip' },
    );
    const status = upstreamRes.statusCode || 200;
    const ct = upstreamRes.headers['content-type'] || 'application/json; charset=utf-8';
    const ce = upstreamRes.headers['content-encoding'];
    const rawBuf = await readStreamToBuffer(upstreamRes, maxRequestBodyBytes);

    if (status < 200 || status >= 300) {
      const hdrs = { 'Content-Type': ct, 'Content-Length': String(rawBuf.length) };
      if (ce) hdrs['Content-Encoding'] = ce;
      res.writeHead(status, hdrs);
      res.end(rawBuf);
      return;
    }

    if (!isSupportedContentEncoding(ce)) {
      // Preserve unknown Content-Encoding verbatim instead of echoing compressed bytes stripped of header
      const hdrs = { 'Content-Type': ct, 'Content-Length': String(rawBuf.length) };
      if (ce) hdrs['Content-Encoding'] = ce;
      res.writeHead(status, hdrs);
      res.end(rawBuf);
      return;
    }

    const plainResp = decodeEncodedBuffer(rawBuf, ce, maxRequestBodyBytes);
    let root;
    try {
      const txt = plainResp.toString('utf8');
      root = JSON.parse(txt.trim() ? txt : '{}');
    } catch {
      res.writeHead(status, {
        'Content-Type': ct,
        'Content-Length': String(plainResp.length),
      });
      res.end(plainResp);
      return;
    }

    const curState = reloadStateIfNeeded();
    const { slotMapChanged } = injectHybridModelsIntoCatalog(
      root,
      { config: curState.config, slotMap: curState.slotMap, health, runtimeState },
      Date.now(),
    );
    if (slotMapChanged) {
      persistStateIfConfigured();
    }

    const modified = Buffer.from(JSON.stringify(root), 'utf8');
    res.writeHead(200, {
      'Content-Type': 'application/json; charset=utf-8',
      'Content-Length': String(modified.length),
    });
    res.end(modified);
  }

  function isLocalCandidate(cand) {
    if (!cand || !isPlainObject(cand)) return false;
    if (cand.id === 'local-huggingface' || (cand.rawJson && cand.rawJson.managedLocalLlm === true)) return true;
    try {
      const u = new URL(cand.baseUrl || '');
      const h = String(u.hostname || '').toLowerCase();
      if (h === 'localhost' || h === '127.0.0.1' || h === '::1' || h === '[::1]') return true;
    } catch {
      // ignore malformed URL
    }
    return false;
  }

  async function executeByokAttempt({
    cand,
    actualModelId,
    effectiveEffort,
    innerGeminiReq,
    isStream,
    cooldownMs,
    res,
    signal,
    isTitleReq = false,
  }) {
    const proto = cand.wireProtocol;
    const selfPort = getBoundPort();
    const sanitizedCustom = sanitizeCustomHeaders(cand.rawJson ? cand.rawJson.customHeaders : null);
    const activeSecrets = collectAttemptSecrets(cand, sanitizedCustom);

    let targetUrl;
    let outPayload;
    const reqHeaders = {
      'Content-Type': 'application/json; charset=utf-8',
      'User-Agent': `Paragrav-Desktop-BYOK-Proxy/${PROXY_VERSION}`,
      Accept: isStream ? 'text/event-stream' : 'application/json',
    };

    try {
      if (proto === 'genai') {
        const safeGenAiModel = validateGenAiModelId(actualModelId);
        targetUrl = resolveGenAiUrl(cand.baseUrl, safeGenAiModel, isStream);
        outPayload = applyGenAiThinkingEffortForModel(innerGeminiReq, effectiveEffort, actualModelId);
        if (cand.apiKey) {
          reqHeaders['x-goog-api-key'] = cand.apiKey;
        }
      } else if (proto === 'anthropic') {
        targetUrl = resolveAnthropicMessagesUrl(cand.baseUrl);
        outPayload = geminiToAnthropicRequest(innerGeminiReq, actualModelId, cand.rawJson, isStream, effectiveEffort);
        reqHeaders['anthropic-version'] = '2023-06-01';
        if (cand.apiKey) {
          reqHeaders['x-api-key'] = cand.apiKey;
          if (!isOfficialAnthropicUrl(targetUrl)) {
            reqHeaders.Authorization = `Bearer ${cand.apiKey}`;
          }
        }
      } else {
        targetUrl = resolveOpenAiChatUrl(cand.baseUrl, cand.providerId, proto);
        outPayload = geminiToOpenAiRequest(innerGeminiReq, actualModelId, isStream, effectiveEffort, cand.providerId, cand.rawJson);
        if (cand.apiKey) {
          reqHeaders.Authorization = `Bearer ${cand.apiKey}`;
          if (cand.providerId === 'openrouter') {
            reqHeaders['HTTP-Referer'] = 'https://paragrav.app';
            reqHeaders['X-Title'] = 'Paragrav Desktop BYOK Proxy';
          }
        }
      }

      validateUpstreamUrl(targetUrl, { selfPort });
    } catch (validationErr) {
      return {
        outcome: 'TERMINAL_ERROR',
        decision: null,
        httpStatus: 400,
        contentType: 'application/json; charset=utf-8',
        errorBody: JSON.stringify({
          error: {
            message: redactSecrets(validationErr.message || 'Invalid upstream BYOK target', activeSecrets),
            code: 400,
          },
        }),
      };
    }

    for (const [k, v] of Object.entries(sanitizedCustom)) {
      setHeaderCaseInsensitive(reqHeaders, k, v);
    }

    let outBytes = Buffer.from(JSON.stringify(outPayload), 'utf8');
    const approxPromptTokens = estimateApproxPromptTokens(innerGeminiReq);

    try {
      let upstreamRes;
      let status;
      let ce;
      let outputCapRetriesUsed = 0;

      for (let attemptIdx = 0; attemptIdx < 3; attemptIdx++) {
        ({ upstreamRes } = await openHttpRequest({
          urlString: targetUrl,
          method: 'POST',
          headers: reqHeaders,
          bodyBuf: outBytes,
          timeoutMs: isStream ? STREAM_READ_TIMEOUT_MS : GENERATE_READ_TIMEOUT_MS,
          signal,
          selfPort,
        }));

        status = upstreamRes.statusCode || 502;
        ce = upstreamRes.headers['content-encoding'];
        if (status >= 200 && status < 300) break;

        let rawErr = Buffer.alloc(0);
        let errBody = '';
        try {
          rawErr = await readStreamToBuffer(upstreamRes, MAX_ERROR_BODY_BYTES);
          errBody = decodeEncodedBuffer(rawErr, ce, MAX_ERROR_BODY_BYTES).toString('utf8');
        } catch (errReadOrDecode) {
          if (signal && signal.aborted) {
            throw errReadOrDecode;
          }
          const fallbackMsg = redactSecrets(
            errReadOrDecode && errReadOrDecode.message
              ? errReadOrDecode.message
              : 'Failed to decode upstream error body',
            activeSecrets,
          );
          if (rawErr.length > 0 && !normalizeContentEncoding(ce)) {
            errBody = rawErr.subarray(0, Math.min(rawErr.length, 4096)).toString('utf8');
          } else {
            errBody = JSON.stringify({
              error: {
                code: status,
                message: `Upstream HTTP ${status} (${fallbackMsg})`,
              },
            });
          }
        }

        if (outputCapRetriesUsed < 2 && !isLocalCandidate(cand)) {
          let curCap = getPayloadOutputTokenCap(proto, outPayload);
          if (curCap <= 0) curCap = DEFAULT_CLOUD_MAX_OUTPUT_TOKENS;
          const newCap = parseMaxOutputTokensLimitError(status, errBody, curCap);
          if (newCap > 0) {
            outputCapRetriesUsed++;
            recordOutputLimitCap(cand.id, actualModelId, newCap);
            if (applyPayloadOutputTokenCap(proto, outPayload, newCap)) {
              outBytes = Buffer.from(JSON.stringify(outPayload), 'utf8');
              logger.warn(
                `BYOK outbound max output tokens rejected by upstream (HTTP ${status}, ${cand.id}/${actualModelId}); retrying with ${newCap} (${outputCapRetriesUsed}/2)`,
              );
              continue;
            }
          }
        }

        const retryAfter = upstreamRes.headers['retry-after'] || '';
        const decision = classifyHttpFailure(
          status,
          errBody,
          String(retryAfter),
          cooldownMs,
          Date.now(),
          activeSecrets,
        );
        if (decision.shouldFailover) {
          return {
            outcome: 'FAILOVER_RETRYABLE',
            decision,
            httpStatus: status,
            contentType: 'application/json; charset=utf-8',
            errorBody: redactSecrets(errBody, activeSecrets),
          };
        }
        return {
          outcome: 'TERMINAL_ERROR',
          decision: null,
          httpStatus: status,
          contentType: 'application/json; charset=utf-8',
          errorBody: redactSecrets(errBody, activeSecrets),
        };
      }

      const decodedStream = createDecodedResponseStream(upstreamRes, ce, maxRequestBodyBytes);

      if (isStream) {
        if (isTitleReq) {
          let rawSseLen = 0;
          let overflowed = false;
          let chunks = [];
          for await (const chunk of decodedStream) {
            const bufChunk = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
            if (!overflowed && rawSseLen + bufChunk.length > MAX_TITLE_RESPONSE_BUFFER_BYTES) {
              overflowed = true;
              res.writeHead(200, {
                'Content-Type': 'text/event-stream; charset=utf-8',
                'Cache-Control': 'no-cache',
              });
              res.flushHeaders?.();
              if (rawSseLen > 0) {
                const flushed = Buffer.concat(chunks, rawSseLen);
                if (!res.write(flushed)) await waitForDrainOrClose(res);
              }
              chunks = null;
            }
            if (overflowed) {
              if (res.destroyed || res.writableEnded) break;
              if (!res.write(bufChunk)) await waitForDrainOrClose(res);
            } else {
              chunks.push(bufChunk);
              rawSseLen += bufChunk.length;
            }
          }
          if (!overflowed && !res.destroyed && !res.writableEnded) {
            const plainSse = Buffer.concat(chunks, rawSseLen);
            const sanitized = sanitizeGeminiTitleSseBody(plainSse, MAX_CONVERSATION_TITLE_CHARS);
            if (sanitized) {
              res.writeHead(200, {
                'Content-Type': 'text/event-stream; charset=utf-8',
                'Cache-Control': 'no-cache',
                'Content-Length': String(sanitized.length),
              });
              res.end(sanitized);
            } else {
              const ccEvents = [];
              const emitEvent = async (wrapperObj) => {
                ccEvents.push(`data: ${JSON.stringify(wrapperObj)}\n\n`);
              };
              if (proto === 'genai') {
                await wrapGenAiSseToCloudCode(Readable.from([plainSse]), emitEvent);
              } else if (proto === 'anthropic') {
                await streamAnthropicSseToCloudCode(Readable.from([plainSse]), emitEvent, approxPromptTokens);
              } else {
                await streamOpenAiSseToCloudCode(Readable.from([plainSse]), emitEvent, approxPromptTokens);
              }
              const fallbackBuf = Buffer.from(ccEvents.join(''), 'utf8');
              const sanitizedFallback = sanitizeGeminiTitleSseBody(fallbackBuf, MAX_CONVERSATION_TITLE_CHARS);
              const outBuf = sanitizedFallback || fallbackBuf;
              res.writeHead(200, {
                'Content-Type': 'text/event-stream; charset=utf-8',
                'Cache-Control': 'no-cache',
                'Content-Length': String(outBuf.length),
              });
              res.end(outBuf);
            }
          } else if (overflowed && !res.destroyed && !res.writableEnded) {
            res.end();
          }
        } else {
          res.writeHead(200, {
            'Content-Type': 'text/event-stream; charset=utf-8',
            'Cache-Control': 'no-cache',
          });
          res.flushHeaders?.();

          const emitEvent = async (wrapperObj) => {
            if (res.destroyed || res.writableEnded) return;
            const ok = res.write(`data: ${JSON.stringify(wrapperObj)}\n\n`);
            if (!ok) {
              await waitForDrainOrClose(res);
            }
          };

          if (proto === 'genai') {
            await wrapGenAiSseToCloudCode(decodedStream, emitEvent);
          } else if (proto === 'anthropic') {
            await streamAnthropicSseToCloudCode(decodedStream, emitEvent, approxPromptTokens);
          } else {
            await streamOpenAiSseToCloudCode(decodedStream, emitEvent, approxPromptTokens);
          }
          if (!res.destroyed && !res.writableEnded) {
            res.end();
          }
        }
      } else {
        const bodyBuf = await readStreamToBuffer(decodedStream, maxRequestBodyBytes);
        const bodyText = bodyBuf.toString('utf8');
        const parsed = bodyText.trim() ? JSON.parse(bodyText) : {};
        const providerErr = extractProviderJsonError(parsed);
        if (providerErr) {
          throw new Error(providerErr);
        }
        let ccObj;
        if (proto === 'genai') {
          ccObj = { response: parsed };
        } else if (proto === 'anthropic') {
          ccObj = convertAnthropicJsonToCloudCode(parsed, approxPromptTokens);
        } else {
          ccObj = convertOpenAiJsonToCloudCode(parsed, approxPromptTokens);
        }
        if (isTitleReq) {
          const rawJson = Buffer.from(JSON.stringify(ccObj), 'utf8');
          const sanitizedJson = sanitizeGeminiTitleResponseJson(rawJson, MAX_CONVERSATION_TITLE_CHARS);
          if (sanitizedJson) {
            res.writeHead(200, {
              'Content-Type': 'application/json; charset=utf-8',
              'Content-Length': String(sanitizedJson.length),
              'Cache-Control': 'no-store',
            });
            res.end(sanitizedJson);
            return { outcome: 'SUCCEEDED', decision: null, httpStatus: 200, contentType: '', errorBody: '' };
          }
        }
        writeJsonResponse(res, 200, ccObj);
      }

      return { outcome: 'SUCCEEDED', decision: null, httpStatus: 200, contentType: '', errorBody: '' };
    } catch (err) {
      if (signal.aborted || res.headersSent) {
        if (res.headersSent && !res.destroyed && !res.writableEnded) {
          res.destroy(err);
        }
        return { outcome: 'COMMITTED_ERROR', decision: null, httpStatus: 0, contentType: '', errorBody: '' };
      }
      const decision = classifyNetworkFailure(err, cooldownMs, activeSecrets);
      return {
        outcome: 'FAILOVER_RETRYABLE',
        decision,
        httpStatus: 502,
        contentType: 'application/json; charset=utf-8',
        errorBody: '',
      };
    }
  }

  async function proxyByokInference(byokModelKey, cloudCodeReq, isStream, res, signal, isTitleReq = false) {
    const parsed = parseByokModelKey(byokModelKey);
    if (!parsed) {
      writeHttpJsonError(res, 400, `Invalid BYOK model key: ${byokModelKey}`);
      return;
    }
    const [preferredProfileId, baseModelId] = parsed;
    if (!isValidModelId(baseModelId, { allowSlash: true })) {
      writeHttpJsonError(res, 400, `Invalid BYOK model ID: ${baseModelId}`);
      return;
    }

    const curState = reloadStateIfNeeded();
    const cfg = curState.config;
    if (!cfg || cfg.enabled === false) {
      writeHttpJsonError(res, 403, 'BYOK proxy is disabled');
      return;
    }
    const allSpecs = extractSpecs(cfg);
    const activeProfileId = typeof cfg.activeProfileId === 'string' ? cfg.activeProfileId : '';
    const autoFailover = cfg.autoFailover !== false;
    const cooldownMs = Math.max(30, Number(cfg.failoverCooldownSeconds) || DEFAULT_COOLDOWN_SECONDS) * 1000;

    const nowMs = Date.now();
    const usable = filterUsableSpecs(allSpecs);
    const chain = buildCandidateChain(allSpecs, activeProfileId, preferredProfileId, null, autoFailover, health, nowMs);

    if (chain.length === 0) {
      const errStatus = usable.length === 0 ? 400 : 429;
      writeHttpJsonError(res, errStatus, buildExhaustedPoolErrorMessage(usable, health, nowMs));
      return;
    }

    const innerGeminiReq = isPlainObject(cloudCodeReq.request) ? cloudCodeReq.request : cloudCodeReq;
    const primary = chain[0];
    if (
      primary.wireProtocol === 'genai' &&
      !isValidModelId(baseModelId, { allowSlash: false })
    ) {
      writeHttpJsonError(res, 400, `Invalid GenAI model ID: ${baseModelId}`);
      return;
    }
    const configuredActive = allSpecs.find((s) => s.id === activeProfileId) || null;
    const expectedPrimaryId =
      preferredProfileId && preferredProfileId !== AUTO_PROFILE_ID ? preferredProfileId : activeProfileId;
    const expectedPrimarySpec = allSpecs.find((s) => s.id === expectedPrimaryId) || configuredActive;
    const requestedEffort = parseByokModelEffort(byokModelKey);
    const requestedIsReasoning =
      (requestedEffort !== '' && requestedEffort !== 'none') || isReasoningModelId(baseModelId);

    const failureParts = [];
    let lastReason = '';
    let lastStatus = 502;

    for (let i = 0; i < chain.length; i++) {
      const cand = chain[i];
      let actualModelId = resolveModelForProfile(cand, baseModelId, expectedPrimarySpec ? expectedPrimarySpec.providerId : primary.providerId, requestedIsReasoning);
      let candEfforts = findModelSupportedEfforts(cand, actualModelId);
      let effectiveEffort = clampEffortForSupported(requestedEffort, candEfforts);
      let titleFallbackModel = '';
      if (isTitleReq) {
        const cheaperModel = pickCheaperTitleModel(cand, actualModelId);
        if (cheaperModel) {
          titleFallbackModel = actualModelId;
          actualModelId = cheaperModel;
          candEfforts = findModelSupportedEfforts(cand, actualModelId);
        }
        if (Array.isArray(candEfforts) && candEfforts.length > 0) {
          effectiveEffort = clampEffortForSupported('none', candEfforts);
        } else {
          effectiveEffort = '';
        }
      }
      let attemptGeminiReq = innerGeminiReq;
      if (!isTitleReq && !isLocalCandidate(cand)) {
        const outRetry = detectOutputTokenLimitRetry(attemptGeminiReq);
        if (outRetry.isRetry) {
          effectiveEffort = stepDownEffortForOutputRetry(effectiveEffort, outRetry.retriesRemaining, candEfforts);
          attemptGeminiReq = applyOutputLimitRecoveryReminder(attemptGeminiReq);
          logger.warn(
            `BYOK output-limit retry detected (retries remaining=${outRetry.retriesRemaining}) on model=${actualModelId}; stepping down effort to "${effectiveEffort}"`,
          );
        }
        const learnedCap = getLearnedOutputLimitCap(cand.id, actualModelId);
        const effMaxOut = resolveEffectiveOutboundMaxTokens(cand, actualModelId, attemptGeminiReq, learnedCap);
        if (effMaxOut > 0) {
          attemptGeminiReq = applyOutboundMaxOutputTokens(attemptGeminiReq, effMaxOut);
        }
      }

      let attempt = await executeByokAttempt({
        cand,
        actualModelId,
        effectiveEffort,
        innerGeminiReq: attemptGeminiReq,
        isStream,
        cooldownMs,
        res,
        signal,
        isTitleReq,
      });
      if (isTitleReq && !res.headersSent && attempt.outcome === 'TERMINAL_ERROR' && titleFallbackModel) {
        const fbEfforts = findModelSupportedEfforts(cand, titleFallbackModel);
        const fbEffort = clampEffortForSupported('none', fbEfforts);
        attempt = await executeByokAttempt({
          cand,
          actualModelId: titleFallbackModel,
          effectiveEffort: fbEffort,
          innerGeminiReq: attemptGeminiReq,
          isStream,
          cooldownMs,
          res,
          signal,
          isTitleReq,
        });
        if (attempt.outcome === 'SUCCEEDED') {
          actualModelId = titleFallbackModel;
          effectiveEffort = fbEffort;
        }
      }

      if (attempt.outcome === 'SUCCEEDED') {
        health.recordSuccess(cand.id, Date.now());
        if (i > 0 || (expectedPrimaryId && cand.id !== expectedPrimaryId)) {
          const fromSpec = i > 0 ? primary : expectedPrimarySpec;
          const reason = lastReason || 'Previous active profile exhausted/blocked';
          health.recordSwitchEvent({
            timestampMs: Date.now(),
            fromId: fromSpec ? fromSpec.id : '',
            fromName: fromSpec ? fromSpec.name : '',
            toId: cand.id,
            toName: cand.name,
            reason,
            modelUsed: actualModelId,
          });
          logger.info(
            `BYOK failover: ${fromSpec ? fromSpec.name : 'previous'} -> ${cand.name} (${actualModelId}): ${reason}`,
          );
        }
        return;
      }

      if (attempt.outcome === 'COMMITTED_ERROR') {
        return;
      }

      if (attempt.outcome === 'TERMINAL_ERROR') {
        if (!res.headersSent) {
          const bodyBuf = Buffer.from(attempt.errorBody || '', 'utf8');
          res.writeHead(attempt.httpStatus, {
            'Content-Type': attempt.contentType || 'application/json; charset=utf-8',
            'Content-Length': String(bodyBuf.length),
          });
          res.end(bodyBuf);
        }
        return;
      }

      if (attempt.decision) {
        health.recordFailure(cand.id, attempt.decision, Date.now());
        lastReason = attempt.decision.shortReason;
        if (attempt.decision.category === STATUS_EXHAUSTED || attempt.decision.category === STATUS_AUTH_ERROR) {
          logger.warn(`Profile "${cand.name}" marked ${attempt.decision.category}: ${lastReason}`);
        }
      } else {
        lastReason = `HTTP ${attempt.httpStatus}`;
      }
      if (attempt.httpStatus > 0) lastStatus = attempt.httpStatus;
      failureParts.push(`${cand.name}: ${lastReason}`);
    }

    if (!res.headersSent) {
      writeHttpJsonError(res, lastStatus, `All ${chain.length} BYOK profile(s) failed: ${failureParts.join('; ')}`);
    }
  }

  function normalizeByokModelKey(rawModel) {
    if (typeof rawModel !== 'string') return '';
    const m = rawModel.trim();
    const idx = m.indexOf(BYOK_MODEL_PREFIX);
    if (idx === 0 || (idx > 0 && m[idx - 1] === '/')) {
      return m.slice(idx);
    }
    return m;
  }

  function resolveFallbackByokKeyFromConfig() {
    const curState = reloadStateIfNeeded();
    const cfg = curState.config;
    if (!cfg) return '';
    const multiMode = Boolean(cfg.multiProviderMode || cfg.activeProvider === 'multi');
    const profiles = getUsableProfilesForHybrid(cfg, health);
    for (const spec of profiles) {
      if (!spec || !Array.isArray(spec.enabledModelIds) || spec.enabledModelIds.length === 0) continue;
      const targetPid = !multiMode ? AUTO_PROFILE_ID : spec.id;
      return makeByokModelKey(targetPid, spec.enabledModelIds[0]);
    }
    return '';
  }

  async function handleModelInference(req, res, subPath, plainBodyBuf, signal) {
    let bodyStr = plainBodyBuf.toString('utf8');
    let reqJson = {};
    try {
      reqJson = bodyStr.trim() ? JSON.parse(bodyStr) : {};
    } catch {
      reqJson = {};
    }

    let isTitleReq = false;
    if (!subPath.startsWith('/v1internal:countTokens')) {
      const titleRes = rewriteConversationTitleRequest(reqJson);
      if (titleRes.isTitleRequest) {
        isTitleReq = true;
        reqJson = titleRes.request;
        bodyStr = JSON.stringify(reqJson);
        plainBodyBuf = Buffer.from(bodyStr, 'utf8');
      }
    }

    let model = normalizeByokModelKey(typeof reqJson.model === 'string' ? reqJson.model : '');
    if (
      model === BYOK_ORCHESTRATOR_MODEL_ID ||
      (!runtimeState.hasNativeEnabledOrchestrator && isOrchestratorModelKey(model))
    ) {
      const fallback = runtimeState.syntheticOrchestratorFallbackModel;
      if (fallback) {
        model = fallback;
        if (!model.startsWith(BYOK_MODEL_PREFIX)) {
          reqJson.model = model;
          bodyStr = JSON.stringify(reqJson);
          plainBodyBuf = Buffer.from(bodyStr, 'utf8');
        }
      }
    }

    const placeholderSlot = parsePlaceholderSlot(model);
    if (placeholderSlot === BYOK_ORCHESTRATOR_SLOT) {
      if (runtimeState.syntheticOrchestratorFallbackModel) {
        model = runtimeState.syntheticOrchestratorFallbackModel;
        if (!model.startsWith(BYOK_MODEL_PREFIX)) {
          reqJson.model = model;
          bodyStr = JSON.stringify(reqJson);
          plainBodyBuf = Buffer.from(bodyStr, 'utf8');
        }
      } else {
        model = BYOK_ORCHESTRATOR_MODEL_ID;
      }
    } else if (placeholderSlot >= 0) {
      const placeholderKey = resolvePlaceholderModelKey(model, reloadStateIfNeeded().slotMap);
      if (!placeholderKey) {
        writeHttpJsonError(
          res,
          400,
          `Unknown BYOK model slot ${model}. Re-select the model in the Model Picker.`,
        );
        return;
      }
      model = placeholderKey;
    }
    model = normalizeByokModelKey(model);
    if (model === BYOK_ORCHESTRATOR_MODEL_ID) {
      const fallbackByok = resolveFallbackByokKeyFromConfig();
      if (fallbackByok) {
        model = fallbackByok;
      } else {
        writeHttpJsonError(
          res,
          400,
          'Hybrid Orchestrator has no active fallback model. Refresh models or re-select a model in the Model Picker.',
        );
        return;
      }
    }

    if (model.startsWith(BYOK_MODEL_PREFIX)) {
      if (subPath.startsWith('/v1internal:countTokens')) {
        const approxTokens = estimateApproxPromptTokens(isPlainObject(reqJson.request) ? reqJson.request : reqJson);
        writeJsonResponse(res, 200, { totalTokens: Math.max(1, approxTokens) });
        return;
      }
      const isStream = subPath.includes('streamGenerateContent');
      await proxyByokInference(model, reqJson, isStream, res, signal, isTitleReq);
      return;
    }

    if (!isTitleReq) {
      const outRetry = detectOutputTokenLimitRetry(reqJson);
      if (outRetry.isRetry) {
        reqJson = applyOutputLimitRecoveryReminder(reqJson);
        plainBodyBuf = Buffer.from(JSON.stringify(reqJson), 'utf8');
      }
    }

    await forwardToGoogleUpstream(req, res, subPath, plainBodyBuf, signal, isTitleReq);
  }

  function handleHealth(res) {
    const curState = reloadStateIfNeeded();
    const cfg = curState.config;
    const allSpecs = extractSpecs(cfg);
    const usable = filterUsableSpecs(allSpecs);
    const { entries } = buildActiveByokEntries(cfg, { ...curState.slotMap }, health, Date.now());
    const activePort = getBoundPort();
    const hostDisplay = host === '::1' ? '[::1]' : host;

    writeJsonResponse(res, 200, {
      ok: true,
      service: 'agy-remote-byok-proxy',
      version: PROXY_VERSION,
      pid: process.pid,
      listen: `http://${hostDisplay}:${activePort}`,
      cloudCodeUrl: buildAuthenticatedCloudCodeUrl(host, activePort, authToken),
      configPath: configPath ? path.resolve(configPath) : '',
      configHash: curState.configHash || '',
      byokEnabled: Boolean(cfg.enabled),
      usableProfiles: usable.length,
      totalProfiles: allSpecs.length,
      activeProfileId: cfg.activeProfileId || '',
      multiProviderMode: Boolean(cfg.multiProviderMode),
      modelCount: entries.length,
      injectedSlotCount: entries.length,
      upstreamHosts: cloudCodeHosts.map(sanitizeUrlForDisplay),
      health: health.toStatusJson(Date.now(), cfg.activeProfileId || ''),
    });
  }

  const server = http.createServer(async (req, res) => {
    const reqUrl = req.url || '/';
    const abortController = new AbortController();
    activeControllers.add(abortController);
    const onClientAbort = () => {
      if (!res.writableEnded) {
        abortController.abort();
      }
    };
    req.on('aborted', onClientAbort);
    res.on('close', onClientAbort);
    res.on('error', () => {
      abortController.abort();
    });

    try {
      const qIdx = reqUrl.indexOf('?');
      const pathname = qIdx >= 0 ? reqUrl.slice(0, qIdx) : reqUrl;

      const sec = validateIncomingRequestSecurity(req, pathname);
      if (!sec.ok) {
        writeHttpJsonError(res, sec.status, sec.message);
        return;
      }

      const auth = authorizeSidecarRequest(req, authToken);
      if (!auth.ok) {
        writeHttpJsonError(res, 401, 'Unauthorized');
        return;
      }
      const authedPath = auth.path || pathname;
      if (authedPath !== pathname) {
        req.url = authedPath + (qIdx >= 0 ? reqUrl.slice(qIdx) : '');
      }

      if (authedPath === '/health' && (req.method === 'GET' || req.method === 'HEAD')) {
        if (req.method === 'HEAD') {
          res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
          res.end();
          return;
        }
        handleHealth(res);
        return;
      }

      if (authedPath !== '/cloudcode' && !authedPath.startsWith('/cloudcode/')) {
        writeHttpJsonError(res, 404, 'Not found. Use /health or /cloudcode/*');
        return;
      }

      const authedUrl = req.url || authedPath;
      let subPath = authedUrl.slice('/cloudcode'.length) || '/';
      subPath = stripProxyEpochPrefix(subPath);
      if (!subPath) subPath = '/';

      const incomingCe = req.headers['content-encoding'];
      if (incomingCe && !isSupportedContentEncoding(incomingCe)) {
        writeHttpJsonError(res, 415, `Unsupported Content-Encoding: ${String(incomingCe)}`);
        return;
      }

      const rawBody = await readIncomingBody(req, maxRequestBodyBytes);
      let plainBody;
      try {
        plainBody = decodeEncodedBuffer(rawBody, incomingCe, maxRequestBodyBytes);
      } catch (decErr) {
        if (decErr && (decErr.code === 'ERR_BUFFER_TOO_LARGE' || decErr.code === 'ERR_BODY_TOO_LARGE')) {
          decErr.statusCode = 413;
        } else if (decErr) {
          decErr.statusCode = 400;
        }
        throw decErr;
      }

      if (subPath.startsWith('/v1internal:fetchAvailableModels')) {
        await handleFetchAvailableModels(req, res, subPath, plainBody, abortController.signal);
        return;
      }

      if (
        subPath.startsWith('/v1internal:streamGenerateContent') ||
        subPath.startsWith('/v1internal:generateContent') ||
        subPath.startsWith('/v1internal:countTokens')
      ) {
        await handleModelInference(req, res, subPath, plainBody, abortController.signal);
        return;
      }

      await forwardToGoogleUpstream(req, res, subPath, plainBody, abortController.signal);
    } catch (err) {
      if (abortController.signal.aborted) {
        return;
      }
      const safeMsg = redactSecrets(err && err.message ? err.message : String(err));
      if (!res.headersSent) {
        if (err && (err.statusCode === 413 || err.code === 'ERR_BODY_TOO_LARGE')) {
          logger.warn(`Payload too large on ${reqUrl.split('?')[0]}: ${safeMsg}`);
          writeHttpJsonError(res, 413, `Payload too large: ${safeMsg}`, { Connection: 'close' });
          return;
        }
        if (err && (err.statusCode === 400 || err.statusCode === 415 || err.code === 'ERR_INVALID_UPSTREAM_URL')) {
          const code = err.statusCode || 400;
          logger.warn(`Rejected request on ${reqUrl.split('?')[0]} (${code}): ${safeMsg}`);
          writeHttpJsonError(res, code, safeMsg);
          return;
        }
        logger.warn(`Proxy error on ${reqUrl.split('?')[0]}: ${safeMsg}`);
        writeHttpJsonError(res, 502, `CloudCode proxy error: ${safeMsg}`);
      } else if (!res.destroyed && !res.writableEnded) {
        res.destroy(err);
      }
    } finally {
      activeControllers.delete(abortController);
    }
  });

  server.requestTimeout = 0;
  server.headersTimeout = 60_000;
  server.keepAliveTimeout = 65_000;

  return {
    server,
    host,
    health,
    getState: () => reloadStateIfNeeded(),
    start() {
      return new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(requestedPort, host, () => {
          server.removeListener('error', reject);
          const addr = server.address();
          const port = addr && typeof addr === 'object' ? addr.port : requestedPort;
          const hostDisplay = host === '::1' ? '[::1]' : host;
          resolve({
            host,
            port,
            listenUrl: `http://${hostDisplay}:${port}`,
            cloudCodeUrl: buildAuthenticatedCloudCodeUrl(host, port, authToken),
            healthUrl: buildAuthenticatedHealthUrl(host, port, authToken),
          });
        });
      });
    },
    stop({ forceCloseDelayMs = 250 } = {}) {
      return new Promise((resolve) => {
        for (const ac of activeControllers) {
          ac.abort();
        }
        activeControllers.clear();
        if (!server.listening) {
          resolve();
          return;
        }
        server.closeIdleConnections?.();
        const timer = setTimeout(() => {
          server.closeAllConnections?.();
        }, Math.max(0, Number(forceCloseDelayMs) || 0));
        timer.unref?.();
        server.close(() => {
          clearTimeout(timer);
          resolve();
        });
      });
    },
  };
}

// ============================================================================
// 6. Single-File CLI Runner, PID File Management & Graceful Shutdown
// ============================================================================

function checkNodeVersion() {
  const major = Number.parseInt(String(process.versions.node || '').split('.')[0], 10);
  if (!Number.isFinite(major) || major < 18) {
    console.error(`Error: Node.js >= 18 is required (detected v${process.versions.node}).`);
    process.exit(1);
  }
}

export function parseStrictPort(rawPort) {
  const str = String(rawPort ?? '').trim();
  if (!/^\d+$/.test(str)) {
    throw new Error(`Invalid port: ${rawPort}`);
  }
  const port = Number.parseInt(str, 10);
  if (!Number.isInteger(port) || port < 0 || port > 65535) {
    throw new Error(`Invalid port: ${rawPort}`);
  }
  return port;
}

export function parseCliArgs(argv) {
  const flags = {};
  const valueFlags = new Set(['port', 'host', 'config', 'upstream', 'pid-file']);
  const boolFlags = new Set(['help', 'version']);

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--') break;
    if (arg.startsWith('--')) {
      const eqIdx = arg.indexOf('=');
      if (eqIdx >= 0) {
        const key = arg.slice(2, eqIdx);
        const val = arg.slice(eqIdx + 1);
        if (valueFlags.has(key)) flags[key] = val;
        else if (boolFlags.has(key)) flags[key] = val !== 'false' && val !== '0';
        else throw new Error(`Unknown option: --${key}`);
      } else {
        const key = arg.slice(2);
        if (boolFlags.has(key)) {
          flags[key] = true;
        } else if (valueFlags.has(key)) {
          if (i + 1 >= argv.length) throw new Error(`Option --${key} requires a value`);
          flags[key] = argv[++i];
        } else {
          throw new Error(`Unknown option: --${key}`);
        }
      }
    } else if (arg === '-p') {
      if (i + 1 >= argv.length) throw new Error('Option -p requires a value');
      flags.port = argv[++i];
    } else if (arg === '-c') {
      if (i + 1 >= argv.length) throw new Error('Option -c requires a value');
      flags.config = argv[++i];
    } else if (arg === '-h') {
      flags.help = true;
    } else if (arg === '-v') {
      flags.version = true;
    } else if (arg.startsWith('-') && arg !== '-') {
      throw new Error(`Unknown option: ${arg}`);
    }
  }
  return flags;
}

function writePidFile(pidFile) {
  if (!pidFile) return;
  try {
    ensureParentDir(path.dirname(pidFile));
    const tmpPath = `${pidFile}.${process.pid}.${crypto.randomBytes(6).toString('hex')}.tmp`;
    fs.writeFileSync(tmpPath, `${process.pid}\n`, { encoding: 'utf8', mode: 0o600, flag: 'wx' });
    enforcePosixMode(tmpPath, 0o600);
    fs.renameSync(tmpPath, pidFile);
    enforcePosixMode(pidFile, 0o600);
  } catch {
    // Non-fatal
  }
}

function removeOwnPidFile(pidFile) {
  if (!pidFile) return;
  try {
    if (!fs.existsSync(pidFile)) return;
    const raw = fs.readFileSync(pidFile, 'utf8').trim();
    if (raw === String(process.pid)) {
      fs.unlinkSync(pidFile);
    }
  } catch {
    // Non-fatal
  }
}

async function runCli() {
  checkNodeVersion();
  const flags = parseCliArgs(process.argv.slice(2));
  if (flags.version) {
    console.log(PROXY_VERSION);
    return;
  }
  if (flags.help) {
    console.log(
      `Paragrav Remote Desktop Loopback BYOK Proxy v${PROXY_VERSION}\n` +
        `Usage: node byok-proxy.mjs [--port ${DEFAULT_PROXY_PORT}] [--host 127.0.0.1] [--config <path>] [--pid-file <path>] [--upstream <urls>]`,
    );
    return;
  }

  const rawPort =
    flags.port !== undefined
      ? flags.port
      : process.env.AGY_BYOK_PROXY_PORT !== undefined
        ? process.env.AGY_BYOK_PROXY_PORT
        : DEFAULT_PROXY_PORT;
  const port = parseStrictPort(rawPort);
  const host = normalizeLoopbackHost(typeof flags.host === 'string' ? flags.host : '127.0.0.1');
  const configPath = typeof flags.config === 'string' ? path.resolve(flags.config) : getDefaultConfigPath();
  const pidFile =
    typeof flags['pid-file'] === 'string'
      ? path.resolve(flags['pid-file'])
      : path.join(path.dirname(configPath), 'proxy.pid');

  const upstreamRaw =
    typeof flags.upstream === 'string' ? flags.upstream : process.env.AGY_CLOUDCODE_UPSTREAM || '';
  const cloudCodeHosts = upstreamRaw
    ? upstreamRaw
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
    : undefined;

  // Ignore SIGHUP so closing the setup PTY never terminates the detached loopback proxy.
  try {
    process.on('SIGHUP', () => {});
  } catch {
    // SIGHUP may be unsupported on Windows
  }

  const authToken = resolveAuthToken('');
  writeAuthTokenFile(authTokenPathForConfig(configPath), authToken);

  const proxy = createHybridProxyServer({
    host,
    port,
    configPath,
    cloudCodeHosts,
    authToken,
  });

  const info = await proxy.start();
  writePidFile(pidFile);
  console.log(
    JSON.stringify({
      ok: true,
      service: 'agy-remote-byok-proxy',
      pid: process.pid,
      port: info.port,
      cloudCodeUrl: info.cloudCodeUrl,
      healthUrl: info.healthUrl,
    }),
  );

  let shuttingDown = false;
  const shutdown = async () => {
    if (shuttingDown) return;
    shuttingDown = true;
    try {
      await proxy.stop();
    } catch {
      // ignore
    }
    removeOwnPidFile(pidFile);
    process.exit(0);
  };
  process.on('SIGINT', () => {
    void shutdown();
  });
  process.on('SIGTERM', () => {
    void shutdown();
  });
  process.on('exit', () => {
    removeOwnPidFile(pidFile);
  });
}

function canonicalExecPath(p) {
  let resolved;
  try {
    resolved = fs.realpathSync(p);
  } catch {
    resolved = path.resolve(p);
  }
  return process.platform === 'win32' ? resolved.toLowerCase() : resolved;
}

const isDirectExecution =
  Boolean(process.argv[1]) &&
  canonicalExecPath(process.argv[1]) === canonicalExecPath(fileURLToPath(import.meta.url));

if (isDirectExecution) {
  runCli().catch((err) => {
    console.error(`Error: ${redactSecrets(err && err.message ? err.message : String(err))}`);
    process.exit(1);
  });
}
