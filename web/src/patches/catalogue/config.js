/**
 * patches/catalogue/config.js - Catalogue metadata (18 non-Marketplace plugins, 48 skills, 29 MCP servers),
 * Google Agent Marketplace deduplication, automatic category detection, dynamic filter chip helpers,
 * bridge I/O, and live ConnectRPC sync.
 *
 * First fragment of patches/catalogue.js: owns the guard and shared scope.
 */
'use strict';

if (window.__APP_CONFIG__ && window.__APP_CONFIG__.isRemoteControl) {
  return;
}
if (window.__agCatalogue && window.__agCatalogue.__installed) {
  return;
}

var MCP_KEEP_EXISTING_SENTINEL = '__AGY_KEEP_EXISTING__';
var MCP_RPC_BASE = 'exa.language_server_pb.LanguageServerService/';

// Google Agent Marketplace plugins & backing GitHub repos excluded from static CATALOGUE_PLUGINS
// to prevent duplicate GitHub entries alongside official/partner Marketplace plugins.
// Note: Already-installed Marketplace plugins still sync live and appear once in both Installed & Plugins tabs.
var MARKETPLACE_PLUGIN_EXCLUSIONS = {
  ids: {
    'superpowers': true,
    'cloudflare': true,
    'cloudflare-skills': true,
    'firebase': true,
    'firebase-agent-skills': true,
    'supabase': true,
    'supabase-agent-skills': true,
    'vercel-plugin': true,
    'vercel-agent-skills': true,
    'sentry': true,
    'sentry-skills': true,
    'gemini-api': true,
    'gemini-skills': true,
    'context7': true,
    'chrome-devtools-plugin': true,
    'chrome-devtools': true,
    'canva': true,
    'mobbin': true,
    'figma': true,
    'notion': true,
    'linear': true,
    'stripe': true,
    'netlify': true,
    'railway': true,
    'zapier': true,
    'n8n-skills': true,
    'n8n': true,
    'unity': true,
    'flutter': true,
    'android-cli-plugin': true,
    'android-cli': true,
    'google-cloud-developer': true,
    'gdocs': true,
    'gsheets': true,
    'gmail': true,
    'gdrive': true,
    'mumo': true,
    'invideo': true,
    'robotics': true,
    'arize-skills': true,
    'endor-labs-agent-kit': true,
    'zoho-crm-plugin': true,
    'modern-web-guidance-plugin': true,
    'data-agent-kit-plugin': true,
    'google-antigravity-sdk': true,
    'google-developer-knowledge': true,
    'expo': true,
    'expo-skills': true,
    'clerk': true,
    'whenever': true,
    'smarter-drafter': true,
    'ideals': true,
    'res-ipsa': true,
    'vasara': true,
    'directcase': true,
    'directcase-legal-search': true,
    'palo-alto-networks': true,
    'panw-appsec': true,
    'firecrawl': true,
    'obsidian': true,
    'bird': true,
    'solve-intelligence': true,
    'solve-intelligence-eu': true
  },
  repos: {
    'obra/superpowers': true,
    'cloudflare/skills': true,
    'firebase/agent-skills': true,
    'supabase/agent-skills': true,
    'vercel-labs/agent-skills': true,
    'getsentry/skills': true,
    'google-gemini/gemini-skills': true,
    'expo/skills': true
  }
};

function normalizeGitHubRepoSlug(raw) {
  if (!raw) return '';
  var s = '';
  if (typeof raw === 'string') {
    s = raw;
  } else if (typeof raw === 'object') {
    s = raw.url || raw.repoUrl || raw.repository || '';
  }
  s = String(s || '').trim().toLowerCase();
  if (!s) return '';
  var m = s.match(/github\.com[:/]([a-z0-9_.-]+\/[a-z0-9_.-]+)/i);
  if (m && m[1]) {
    return m[1].replace(/\.git$/i, '').replace(/\/+$/, '');
  }
  if (/^[a-z0-9_.-]+\/[a-z0-9_.-]+$/.test(s)) {
    return s.replace(/\.git$/i, '');
  }
  return '';
}

function isMarketplaceExcludedPlugin(item) {
  if (!item || typeof item !== 'object') return false;
  var normId = String(item.id || '').trim().toLowerCase();
  if (normId && Object.prototype.hasOwnProperty.call(MARKETPLACE_PLUGIN_EXCLUSIONS.ids, normId)) {
    return true;
  }
  var slug = normalizeGitHubRepoSlug(item.repoUrl || item.repository);
  if (slug && Object.prototype.hasOwnProperty.call(MARKETPLACE_PLUGIN_EXCLUSIONS.repos, slug)) {
    return true;
  }
  return false;
}

var CATALOGUE_PLUGINS = [
  {
    id: 'rtk',
    name: 'rtk',
    category: 'Optimization',
    isPlugin: true,
    repoUrl: 'https://github.com/rtk-ai/rtk.git',
    subPath: '',
    description: 'Runtime Tool Kit: condenses command output, saving context window tokens on terminal operations.'
  },
  {
    id: 'antislop',
    name: 'antislop',
    category: 'Quality & Review',
    isPlugin: true,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: '',
    description: 'Global anti-slop enforcement plugin applying core quality filters across all agents and models.'
  },
  {
    id: 'impeccable',
    name: 'impeccable',
    category: 'UI & Design',
    isPlugin: true,
    repoUrl: 'https://github.com/pbakaus/impeccable.git',
    subPath: '',
    description: 'Design engineering plugin enforcing rigorous frontend craft, typography scale, and layout hygiene.'
  },
  {
    id: 'context-mode',
    name: 'context-mode',
    category: 'Optimization',
    isPlugin: true,
    repoUrl: 'https://github.com/mksglu/context-mode.git',
    subPath: '',
    description: 'Local sandbox plugin keeping tool output out of context window using SQLite FTS5 search (99% fewer bytes).'
  },
  {
    id: 'agents-suite',
    name: 'agents-suite',
    category: 'AI & Agents',
    isPlugin: true,
    repoUrl: 'https://github.com/wshobson/agents.git',
    subPath: '',
    description: 'Curated multi-agent behaviors, commands, and validation suite adapted specifically for Paragrav CLI.'
  },
  {
    id: 'planning-with-files',
    name: 'planning-with-files',
    category: 'Productivity',
    isPlugin: true,
    repoUrl: 'https://github.com/OthmanAdi/planning-with-files.git',
    subPath: '',
    description: 'Persistent file-based planning preventing context rot and compaction loss in long coding sessions.'
  },
  {
    id: 'sepia',
    name: 'sepia',
    category: 'Quality & Review',
    isPlugin: true,
    repoUrl: 'https://github.com/Nanako0129/sepia.git',
    subPath: '',
    description: 'De-AI narrative and prose quality repair plugin with native architecture repair for Paragrav.'
  },
  {
    id: 'gemini-agent-skills',
    name: 'gemini-agent-skills',
    category: 'AI & Agents',
    isPlugin: true,
    repoUrl: 'https://github.com/saeed-vayghan/gemini-agent-skills.git',
    subPath: '',
    description: 'Curated multi-agent tools and skills library designed for Google Gemini agents.'
  },
  {
    id: 'antigravity-skills-manager',
    name: 'antigravity-skills-manager',
    category: 'System',
    isPlugin: true,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: '',
    description: 'Manager and updater for 300+ Paragrav community agent skills.'
  },
  {
    id: 'anthropic-skills',
    name: 'anthropic-skills',
    category: 'AI & Agents',
    isPlugin: true,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: '',
    description: 'Official Anthropic agent skills pack (20 skills): frontend design, MCP builder, skill creator, webapp testing, and Office document toolkits.'
  },
  {
    id: 'huggingface-skills',
    name: 'huggingface-skills',
    category: 'AI & Agents',
    isPlugin: true,
    repoUrl: 'https://github.com/huggingface/skills.git',
    subPath: '',
    description: 'Official Hugging Face plugin (18 skills): Transformers, datasets, model training, evaluation, and Hub workflows.'
  },
  {
    id: 'compound-engineering',
    name: 'compound-engineering',
    category: 'Developer Tools',
    isPlugin: true,
    repoUrl: 'https://github.com/EveryInc/compound-engineering-plugin.git',
    subPath: '',
    description: 'EveryInc compound engineering suite (47 skills): structured planning, rigorous code review, research, and iterative shipping.'
  },
  {
    id: 'ui-ux-pro-max',
    name: 'ui-ux-pro-max',
    category: 'UI & Design',
    isPlugin: true,
    repoUrl: 'https://github.com/nextlevelbuilder/ui-ux-pro-max-skill.git',
    subPath: '',
    description: 'Comprehensive UI/UX design intelligence plugin: curated color palettes, typography pairings, accessibility, and responsive layouts.'
  },
  {
    id: 'ponytail',
    name: 'ponytail',
    category: 'Quality & Review',
    isPlugin: true,
    repoUrl: 'https://github.com/DietrichGebert/ponytail.git',
    subPath: '',
    description: 'Anti-bloat YAGNI engineering plugin (6 skills): smallest complete fix, technical debt audits, and concise code review.'
  },
  {
    id: 'graphify',
    name: 'graphify',
    category: 'Optimization',
    isPlugin: true,
    repoUrl: 'https://github.com/Graphify-Labs/graphify.git',
    subPath: '',
    description: 'Turn codebases, docs, and media into a queryable knowledge graph with AST parsing and community clustering.'
  },
  {
    id: 'neon-agent-skills',
    name: 'neon-agent-skills',
    category: 'Data & Databases',
    isPlugin: true,
    repoUrl: 'https://github.com/neondatabase/agent-skills.git',
    subPath: '',
    description: 'Official Neon serverless Postgres plugin (7 skills): Lakebase Postgres, Auth, Realtime, Functions, Object Storage, and Data API.'
  },
  {
    id: 'remotion-skills',
    name: 'remotion-skills',
    category: 'UI & Design',
    isPlugin: true,
    repoUrl: 'https://github.com/remotion-dev/skills.git',
    subPath: '',
    description: 'Official Remotion plugin (14 skills): programmatic React video rendering, captions, timing, audio, and 3D animations.'
  },
  {
    id: 'callstack-agent-skills',
    name: 'callstack-agent-skills',
    category: 'UI & Design',
    isPlugin: true,
    repoUrl: 'https://github.com/callstackincubator/agent-skills.git',
    subPath: '',
    description: 'Callstack React Native & mobile engineering plugin (10 skills): performance optimization, native libraries, upgrades, and CI workflows.'
  }
];

var CATALOGUE_SKILLS = [
  {
    id: 'antislop',
    name: 'antislop',
    category: 'Quality & Review',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop',
    description: 'Core quality filter that stops generic AI slop across UI, copywriting, and code generation.'
  },
  {
    id: 'antislop-ui',
    name: 'antislop-ui',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop-ui',
    description: 'Visual design standards: prevents default AI gradients, excessive glassmorphism, and unbranded interfaces.'
  },
  {
    id: 'antislop-copywriting',
    name: 'antislop-copywriting',
    category: 'Documentation',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop-copywriting',
    description: 'Natural copy and human tone: eliminates robotic phrasing, generic marketing jargon, and AI clichés.'
  },
  {
    id: 'antislop-human',
    name: 'antislop-human',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop-human',
    description: 'Accessibility and ergonomics: contrast checks, tap targets, focus states, and keyboard navigation.'
  },
  {
    id: 'antislop-layoutmobile',
    name: 'antislop-layoutmobile',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop-layoutmobile',
    description: 'Mobile and responsive layout constraints: screen reflow, bottom sheets, and responsive grids.'
  },
  {
    id: 'antislop-code',
    name: 'antislop-code',
    category: 'Developer Tools',
    isPlugin: false,
    repoUrl: 'https://github.com/miqdadbadjuber/anti-slop.git',
    subPath: 'skills/antislop-code',
    description: 'Code comment hygiene: removes obvious restatements, keeps high-value architectural comments.'
  },
  {
    id: 'antigravity-guide',
    name: 'antigravity-guide',
    category: 'System',
    isPlugin: false,
    repoUrl: '',
    subPath: '',
    description: 'Comprehensive guide and sitemap for Paragrav, AGY CLI, and runtime architecture.'
  },
  {
    id: 'agy-customizations',
    name: 'agy-customizations',
    category: 'System',
    isPlugin: false,
    repoUrl: '',
    subPath: '',
    description: 'Complete guide for authoring custom skills, rules, hooks, and MCP servers in Paragrav.'
  },
  {
    id: 'generative_ui',
    name: 'generative_ui',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: '',
    subPath: '',
    description: 'Interactive inline HTML widgets, diagrams, controls, and rich visual components.'
  },
  {
    id: 'api-design-principles',
    name: 'api-design-principles',
    category: 'Architecture',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/api-design-principles',
    description: 'RESTful and RPC API design standards, OpenAPI specs, URL schema conventions, and error handling protocols.'
  },
  {
    id: 'architect-review',
    name: 'architect-review',
    category: 'Architecture',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/architect-review',
    description: 'System architecture review, component decoupling, scalability bottlenecks, and architectural decision records.'
  },
  {
    id: 'async-python-patterns',
    name: 'async-python-patterns',
    category: 'Developer Tools',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/async-python-patterns',
    description: 'AsyncIO concurrency patterns, task pools, event loops, non-blocking I/O, and race condition prevention.'
  },
  {
    id: 'fastapi-pro',
    name: 'fastapi-pro',
    category: 'Developer Tools',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/fastapi-pro',
    description: 'FastAPI best practices, dependency injection, Pydantic v2 schemas, async routing, and OAuth2 integration.'
  },
  {
    id: 'git-advanced-workflows',
    name: 'git-advanced-workflows',
    category: 'Developer Tools',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/git-advanced-workflows',
    description: 'Interactive git rebasing, submodules, bisect debugging, patch workflows, and branch lifecycle management.'
  },
  {
    id: 'code-review-excellence',
    name: 'code-review-excellence',
    category: 'Quality & Review',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/code-review-excellence',
    description: 'Automated rigorous code reviews, identifying logical flaws, memory leaks, and anti-patterns.'
  },
  {
    id: 'backend-security-coder',
    name: 'backend-security-coder',
    category: 'Security',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/backend-security-coder',
    description: 'Backend security hardening, SQL injection prevention, cryptographically secure tokens, and sanitization.'
  },
  {
    id: 'database-architect',
    name: 'database-architect',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/database-architect',
    description: 'Relational database schema modeling, indexing strategy, foreign key constraints, and query plan optimization.'
  },
  {
    id: 'database-migration',
    name: 'database-migration',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/database-migration',
    description: 'Zero-downtime database schema migrations, rollback strategies, and data integrity validation.'
  },
  {
    id: 'performance-engineer',
    name: 'performance-engineer',
    category: 'Optimization',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/performance-engineer',
    description: 'High-performance profiling, memory profiling, CPU bottleneck analysis, and caching architectures.'
  },
  {
    id: 'e2e-testing-patterns',
    name: 'e2e-testing-patterns',
    category: 'Testing & QA',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: 'skills/e2e-testing-patterns',
    description: 'End-to-end testing frameworks, hermetic test environments, mock servers, and automated assertions.'
  },
  {
    id: 'superpowers',
    name: 'superpowers',
    category: 'Developer Tools',
    isPlugin: false,
    repoUrl: 'https://github.com/obra/superpowers.git',
    subPath: '',
    description: 'Complete vault of 15 core engineering skills: TDD, systematic debugging, code reviews, plans, and parallel subagents.'
  },
  {
    id: 'impeccable',
    name: 'impeccable',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/pbakaus/impeccable.git',
    subPath: '.gemini/skills/impeccable',
    description: 'World-class frontend craft, design systems, visual hierarchy, typography, and responsive micro-interactions.'
  },
  {
    id: 'antigravity-skills-manager',
    name: 'antigravity-skills-manager',
    category: 'System',
    isPlugin: false,
    repoUrl: 'https://github.com/rmyndharis/antigravity-skills.git',
    subPath: '',
    description: 'Complete vault containing 300+ Paragrav community agent skills.'
  },
  {
    id: 'frontend-design',
    name: 'frontend-design',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/frontend-design',
    description: 'Build distinctive, production-grade web interfaces with bold aesthetic direction and polished responsive craft.'
  },
  {
    id: 'mcp-builder',
    name: 'mcp-builder',
    category: 'AI & Agents',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/mcp-builder',
    description: 'Guide for designing, building, and testing high-quality Model Context Protocol (MCP) servers in TypeScript and Python.'
  },
  {
    id: 'webapp-testing',
    name: 'webapp-testing',
    category: 'Testing & QA',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/webapp-testing',
    description: 'Toolkit for interacting with and verifying local web applications, DOM assertions, and automated UI testing.'
  },
  {
    id: 'skill-creator',
    name: 'skill-creator',
    category: 'AI & Agents',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/skill-creator',
    description: 'Author, structure, evaluate, and iterate on high-signal reusable SKILL.md agent instructions.'
  },
  {
    id: 'pdf-toolkit',
    name: 'pdf-toolkit',
    category: 'Productivity',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/pdf',
    description: 'Extract text and tables, merge, split, annotate, fill forms, and generate clean PDF documents.'
  },
  {
    id: 'docx-toolkit',
    name: 'docx-toolkit',
    category: 'Productivity',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/docx',
    description: 'Create, inspect, and edit Word (.docx) documents with styles, tables, tracked changes, and comments.'
  },
  {
    id: 'xlsx-toolkit',
    name: 'xlsx-toolkit',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/xlsx',
    description: 'Build, analyze, and format Excel (.xlsx) workbooks with formulas, charts, and data validation.'
  },
  {
    id: 'pptx-toolkit',
    name: 'pptx-toolkit',
    category: 'Productivity',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/pptx',
    description: 'Create and edit PowerPoint (.pptx) presentations with structured slide layouts and speaker notes.'
  },
  {
    id: 'doc-coauthoring',
    name: 'doc-coauthoring',
    category: 'Documentation',
    isPlugin: false,
    repoUrl: 'https://github.com/anthropics/skills.git',
    subPath: 'skills/doc-coauthoring',
    description: 'Structured collaborative workflow for drafting, reviewing, and refining specs, RFCs, and technical docs.'
  },
  {
    id: 'react-best-practices',
    name: 'react-best-practices',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/vercel-labs/agent-skills.git',
    subPath: 'skills/react-best-practices',
    description: 'Official Vercel React and Next.js performance, rendering, waterfalls, and bundle optimization guidelines.'
  },
  {
    id: 'web-design-guidelines',
    name: 'web-design-guidelines',
    category: 'UI & Design',
    isPlugin: false,
    repoUrl: 'https://github.com/vercel-labs/agent-skills.git',
    subPath: 'skills/web-design-guidelines',
    description: 'Audit web interfaces against accessibility, interaction, typography, and visual hierarchy guidelines.'
  },
  {
    id: 'deploy-to-vercel',
    name: 'deploy-to-vercel',
    category: 'Cloud & DevOps',
    isPlugin: false,
    repoUrl: 'https://github.com/vercel-labs/agent-skills.git',
    subPath: 'skills/deploy-to-vercel',
    description: 'Package, configure, and deploy web applications and APIs directly to Vercel preview and production.'
  },
  {
    id: 'gemini-api-dev',
    name: 'gemini-api-dev',
    category: 'AI & Agents',
    isPlugin: false,
    repoUrl: 'https://github.com/google-gemini/gemini-skills.git',
    subPath: 'skills/gemini-api-dev',
    description: 'Official Google Gemini API skill: google-genai SDK patterns, tool calling, structured outputs, and multimodal prompts.'
  },
  {
    id: 'gemini-live-api-dev',
    name: 'gemini-live-api-dev',
    category: 'AI & Agents',
    isPlugin: false,
    repoUrl: 'https://github.com/google-gemini/gemini-skills.git',
    subPath: 'skills/gemini-live-api-dev',
    description: 'Build real-time bidirectional voice, audio, and video applications with the Gemini Live API.'
  },
  {
    id: 'supabase-postgres-best-practices',
    name: 'supabase-postgres-best-practices',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/supabase/agent-skills.git',
    subPath: 'skills/supabase-postgres-best-practices',
    description: 'Official Supabase PostgreSQL optimization guide: indexes, connection pooling, RLS policies, and query tuning.'
  },
  {
    id: 'cloudflare-workers',
    name: 'cloudflare-workers',
    category: 'Cloud & DevOps',
    isPlugin: false,
    repoUrl: 'https://github.com/cloudflare/skills.git',
    subPath: 'skills/cloudflare',
    description: 'Develop and deploy serverless apps on Cloudflare Workers, KV, D1, R2, Queues, and Wrangler CLI.'
  },
  {
    id: 'cloudflare-agents-sdk',
    name: 'cloudflare-agents-sdk',
    category: 'AI & Agents',
    isPlugin: false,
    repoUrl: 'https://github.com/cloudflare/skills.git',
    subPath: 'skills/agents-sdk',
    description: 'Build stateful AI agents on Cloudflare Agents SDK with Durable Objects, WebSockets, and scheduling.'
  },
  {
    id: 'audit-context-building',
    name: 'audit-context-building',
    category: 'Security',
    isPlugin: false,
    repoUrl: 'https://github.com/trailofbits/skills.git',
    subPath: 'plugins/audit-context-building/skills/audit-context-building',
    description: 'Trail of Bits deep architectural security context mapping: trust boundaries, invariants, and attack surfaces.'
  },
  {
    id: 'agentic-actions-auditor',
    name: 'agentic-actions-auditor',
    category: 'Security',
    isPlugin: false,
    repoUrl: 'https://github.com/trailofbits/skills.git',
    subPath: 'plugins/agentic-actions-auditor/skills/agentic-actions-auditor',
    description: 'Trail of Bits auditor for CI/CD GitHub Actions and AI agent workflows to catch prompt injection and secret leaks.'
  },
  {
    id: 'sentry-find-bugs',
    name: 'sentry-find-bugs',
    category: 'Testing & QA',
    isPlugin: false,
    repoUrl: 'https://github.com/getsentry/skills.git',
    subPath: 'skills/find-bugs',
    description: 'Official Sentry bug-finding workflow: systematic defect hunting across diffs, edge cases, and error paths.'
  },
  {
    id: 'firebase-firestore',
    name: 'firebase-firestore',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/firebase/agent-skills.git',
    subPath: 'skills/firebase-firestore',
    description: 'Official Firebase Firestore skill: collection schema design, composite indexes, transactions, and query limits.'
  },
  {
    id: 'firebase-security-rules-auditor',
    name: 'firebase-security-rules-auditor',
    category: 'Security',
    isPlugin: false,
    repoUrl: 'https://github.com/firebase/agent-skills.git',
    subPath: 'skills/firebase-security-rules-auditor',
    description: 'Audit Firestore, Realtime Database, and Storage security rules for overly permissive access and auth bypasses.'
  },
  {
    id: 'better-auth-best-practices',
    name: 'better-auth-best-practices',
    category: 'Security',
    isPlugin: false,
    repoUrl: 'https://github.com/better-auth/skills.git',
    subPath: 'better-auth/best-practices',
    description: 'Official Better Auth patterns for TypeScript authentication, sessions, OAuth providers, and RBAC plugins.'
  },
  {
    id: 'neon-postgres',
    name: 'neon-postgres',
    category: 'Data & Databases',
    isPlugin: false,
    repoUrl: 'https://github.com/neondatabase/agent-skills.git',
    subPath: 'plugins/antigravity/skills/neon-postgres',
    description: 'Official Neon serverless PostgreSQL skill: branching, pooled connections, Drizzle/Prisma integration, and migrations.'
  },
  {
    id: 'obsidian-markdown',
    name: 'obsidian-markdown',
    category: 'Documentation',
    isPlugin: false,
    repoUrl: 'https://github.com/kepano/obsidian-skills.git',
    subPath: 'plugins/obsidian/skills/obsidian-markdown',
    description: 'Official Obsidian Markdown conventions: wikilinks, callouts, YAML properties, embeds, and knowledge base notes.'
  }
];

var CATALOGUE_MCPS = [
  // Remote Streamable HTTP (14 servers: 7 keyless + 7 OAuth)
  {
    id: 'context7',
    name: 'Context7 Docs',
    category: 'Documentation',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.context7.com/mcp',
    auth: 'none',
    variables: [],
    description: 'Up-to-date versioned documentation and code examples for thousands of libraries and frameworks.'
  },
  {
    id: 'cloudflare-docs',
    name: 'Cloudflare Docs',
    category: 'Documentation',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://docs.mcp.cloudflare.com/mcp',
    auth: 'none',
    variables: [],
    description: 'Official Cloudflare developer documentation search for Workers, Pages, D1, R2, and Zero Trust.'
  },
  {
    id: 'deepwiki',
    name: 'DeepWiki',
    category: 'Documentation',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.deepwiki.com/mcp',
    auth: 'none',
    variables: [],
    description: 'Explore architecture wikis, documentation structure, and codebase Q&A for public GitHub repositories.'
  },
  {
    id: 'microsoft-learn',
    name: 'Microsoft Learn',
    category: 'Documentation',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://learn.microsoft.com/api/mcp',
    auth: 'none',
    variables: [],
    description: 'Official Microsoft Learn documentation search across Azure, .NET, TypeScript, and Windows APIs.'
  },
  {
    id: 'aws-knowledge',
    name: 'AWS Knowledge',
    category: 'Cloud & DevOps',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://knowledge-mcp.global.api.aws',
    auth: 'none',
    variables: [],
    description: 'Official AWS Knowledge MCP for searching AWS docs, architecture guidance, and regional service availability.'
  },
  {
    id: 'exa',
    name: 'Exa AI Search',
    category: 'Web & Search',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.exa.ai/mcp',
    auth: 'none',
    variables: [],
    description: 'Fast semantic web search, code context lookup, and live page extraction powered by Exa.'
  },
  {
    id: 'huggingface',
    name: 'Hugging Face',
    category: 'AI & Agents',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://huggingface.co/mcp',
    auth: 'none',
    variables: [],
    description: 'Search Hugging Face models, datasets, Spaces, papers, and documentation via remote MCP.'
  },
  {
    id: 'notion',
    name: 'Notion',
    category: 'Productivity',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.notion.com/mcp',
    auth: 'oauth',
    variables: [],
    description: 'Search, read, create, and update Notion pages, wikis, and databases with OAuth sign-in.'
  },
  {
    id: 'linear',
    name: 'Linear',
    category: 'Productivity',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.linear.app/mcp',
    auth: 'oauth',
    variables: [],
    description: 'Manage Linear issues, projects, cycles, and team workflows via official OAuth remote MCP.'
  },
  {
    id: 'supabase',
    name: 'Supabase',
    category: 'Data & Databases',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.supabase.com/mcp',
    auth: 'oauth',
    variables: [],
    description: 'Inspect schemas, run SQL migrations, manage Edge Functions, and query Supabase projects.'
  },
  {
    id: 'sentry',
    name: 'Sentry',
    category: 'Testing & QA',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.sentry.dev/mcp',
    auth: 'oauth',
    variables: [],
    description: 'Query Sentry issues, stack traces, releases, and root-cause analysis directly from your workspace.'
  },
  {
    id: 'stripe',
    name: 'Stripe',
    category: 'Cloud & DevOps',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.stripe.com',
    auth: 'oauth',
    variables: [],
    description: 'Official Stripe MCP for inspecting customers, payments, subscriptions, invoices, and API docs.'
  },
  {
    id: 'vercel',
    name: 'Vercel',
    category: 'Cloud & DevOps',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.vercel.com',
    auth: 'oauth',
    variables: [],
    description: 'Manage Vercel projects, inspect deployment build logs, domains, and documentation.'
  },
  {
    id: 'semgrep',
    name: 'Semgrep Security',
    category: 'Security',
    isMcp: true,
    transport: 'remote',
    serverUrl: 'https://mcp.semgrep.ai/mcp',
    auth: 'oauth',
    variables: [],
    description: 'Static application security scanning (SAST) to detect vulnerabilities and insecure patterns in code.'
  },
  // Local Stdio (npx -y, 15 pure-JS Android ARM64-safe servers)
  {
    id: 'sequential-thinking',
    name: 'Sequential Thinking',
    category: 'AI & Agents',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-sequential-thinking'],
    auth: 'none',
    variables: [],
    description: 'Structured step-by-step reasoning and hypothesis revision tool for complex multi-step problems.'
  },
  {
    id: 'memory',
    name: 'Memory Graph',
    category: 'AI & Agents',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-memory'],
    auth: 'none',
    variables: [],
    description: 'Persistent local knowledge graph storing entities, observations, and relations across sessions.'
  },
  {
    id: 'filesystem',
    name: 'Filesystem',
    category: 'Files & Local',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-filesystem', '${ALLOWED_DIR}'],
    auth: 'vars',
    variables: [
      {
        name: 'ALLOWED_DIR',
        target: 'arg',
        label: 'Allowed directory path',
        placeholder: '/storage/emulated/0/Documents',
        defaultValue: '/storage/emulated/0/Documents',
        required: true,
        isSecret: false
      }
    ],
    description: 'Scoped local file reading, searching, and editing restricted to your chosen allowed directory.'
  },
  {
    id: 'repomix',
    name: 'Repomix',
    category: 'Developer Tools',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'repomix', '--mcp'],
    auth: 'none',
    variables: [],
    description: 'Pack local or remote repositories into AI-friendly summaries with token counts and file tree analysis.'
  },
  {
    id: 'git-mcp',
    name: 'Git MCP',
    category: 'Developer Tools',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@cyanheads/git-mcp-server'],
    auth: 'none',
    variables: [],
    description: 'Pure-JS Git operations: status, diff, log, branch inspection, commits, and blame for local repos.'
  },
  {
    id: 'fetch',
    name: 'Web Fetch',
    category: 'Web & Search',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'mcp-fetch-server'],
    auth: 'none',
    variables: [],
    description: 'Fetch web pages and convert HTML, JSON, or text responses into clean Markdown for LLM consumption.'
  },
  {
    id: 'duckduckgo',
    name: 'DuckDuckGo Search',
    category: 'Web & Search',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'duckduckgo-mcp-server'],
    auth: 'none',
    variables: [],
    description: 'Keyless web search and instant result fetching powered by DuckDuckGo.'
  },
  {
    id: 'eslint',
    name: 'ESLint',
    category: 'Quality & Review',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@eslint/mcp'],
    auth: 'none',
    variables: [],
    description: 'Official ESLint MCP server for linting JavaScript and TypeScript files using project rules.'
  },
  {
    id: 'shadcn',
    name: 'shadcn/ui',
    category: 'UI & Design',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'shadcn@latest', 'mcp'],
    auth: 'none',
    variables: [],
    description: 'Browse, inspect, and install shadcn/ui components and registry blocks directly into your project.'
  },
  {
    id: 'firebase',
    name: 'Firebase',
    category: 'Cloud & DevOps',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'firebase-tools@latest', 'experimental:mcp'],
    auth: 'none',
    variables: [],
    description: 'Official Firebase CLI MCP for Firestore, Auth, Hosting, Crashlytics, and Cloud Functions.'
  },
  {
    id: 'github',
    name: 'GitHub',
    category: 'Developer Tools',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-github'],
    auth: 'vars',
    aliases: ['github-mcp-server'],
    variables: [
      {
        name: 'GITHUB_PERSONAL_ACCESS_TOKEN',
        target: 'env',
        label: 'GitHub Personal Access Token',
        placeholder: 'ghp_...',
        required: true,
        isSecret: true
      }
    ],
    description: 'Manage GitHub repositories, issues, pull requests, branches, and code search with a personal access token.'
  },
  {
    id: 'postgres',
    name: 'PostgreSQL (RO)',
    category: 'Data & Databases',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-postgres', '${POSTGRES_URL}'],
    auth: 'vars',
    variables: [
      {
        name: 'POSTGRES_URL',
        target: 'arg',
        label: 'PostgreSQL Connection URL',
        placeholder: 'postgresql://user:pass@host:5432/dbname',
        required: true,
        isSecret: true
      }
    ],
    description: 'Read-only PostgreSQL access for schema inspection and analytical SQL queries.'
  },
  {
    id: 'brave-search',
    name: 'Brave Search',
    category: 'Web & Search',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-brave-search'],
    auth: 'vars',
    variables: [
      {
        name: 'BRAVE_API_KEY',
        target: 'env',
        label: 'Brave Search API Key',
        placeholder: 'BSA...',
        required: true,
        isSecret: true
      }
    ],
    description: 'Web and local search using the Brave Search API with fresh web results.'
  },
  {
    id: 'firecrawl',
    name: 'Firecrawl',
    category: 'Web & Search',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'firecrawl-mcp'],
    auth: 'vars',
    variables: [
      {
        name: 'FIRECRAWL_API_KEY',
        target: 'env',
        label: 'Firecrawl API Key',
        placeholder: 'fc-...',
        required: true,
        isSecret: true
      }
    ],
    description: 'Deep web scraping, site crawling, structured extraction, and clean Markdown conversion via Firecrawl.'
  },
  {
    id: 'tavily',
    name: 'Tavily Search',
    category: 'Web & Search',
    isMcp: true,
    transport: 'stdio',
    command: 'npx',
    args: ['-y', 'tavily-mcp'],
    auth: 'vars',
    variables: [
      {
        name: 'TAVILY_API_KEY',
        target: 'env',
        label: 'Tavily API Key',
        placeholder: 'tvly-...',
        required: true,
        isSecret: true
      }
    ],
    description: 'AI-optimized real-time web search and content extraction powered by the Tavily Search API.'
  }
];

// =========================================================================
// Automatic Category Detection (15 Canonical Categories + 'General' fallback)
// =========================================================================

var CATALOGUE_CANONICAL_CATEGORIES = [
  'Security',
  'Testing & QA',
  'Data & Databases',
  'Cloud & DevOps',
  'UI & Design',
  'Web & Search',
  'Documentation',
  'Quality & Review',
  'Optimization',
  'Architecture',
  'Files & Local',
  'Productivity',
  'AI & Agents',
  'Developer Tools',
  'System'
];

var CATALOGUE_GENERIC_CATEGORIES = {
  '': true,
  'custom': true,
  'installed': true,
  'plugin': true,
  'plugins': true,
  'skill': true,
  'skills': true,
  'plugin skill': true,
  'built-in': true,
  'builtin': true,
  'mcp': true,
  'mcp server': true,
  'other': true,
  'misc': true,
  'default': true,
  'uncategorized': true
};

var CATALOGUE_CATEGORY_ALIASES = {
  'security': 'Security',
  'appsec': 'Security',
  'auth': 'Security',
  'testing & qa': 'Testing & QA',
  'testing': 'Testing & QA',
  'qa': 'Testing & QA',
  'tests': 'Testing & QA',
  'data & databases': 'Data & Databases',
  'data': 'Data & Databases',
  'database': 'Data & Databases',
  'databases': 'Data & Databases',
  'sql': 'Data & Databases',
  'cloud & devops': 'Cloud & DevOps',
  'cloud': 'Cloud & DevOps',
  'devops': 'Cloud & DevOps',
  'infrastructure': 'Cloud & DevOps',
  'infra': 'Cloud & DevOps',
  'ui & design': 'UI & Design',
  'ui & visual': 'UI & Design',
  'ui/ux': 'UI & Design',
  'ui': 'UI & Design',
  'ux': 'UI & Design',
  'design': 'UI & Design',
  'frontend': 'UI & Design',
  'accessibility': 'UI & Design',
  'a11y': 'UI & Design',
  'web & search': 'Web & Search',
  'web': 'Web & Search',
  'search': 'Web & Search',
  'documentation': 'Documentation',
  'docs': 'Documentation',
  'copywriting': 'Documentation',
  'writing': 'Documentation',
  'quality & review': 'Quality & Review',
  'quality & filter': 'Quality & Review',
  'quality': 'Quality & Review',
  'review': 'Quality & Review',
  'code review': 'Quality & Review',
  'linting': 'Quality & Review',
  'optimization': 'Optimization',
  'performance': 'Optimization',
  'perf': 'Optimization',
  'architecture': 'Architecture',
  'files & local': 'Files & Local',
  'files': 'Files & Local',
  'filesystem': 'Files & Local',
  'local': 'Files & Local',
  'productivity': 'Productivity',
  'workflow': 'Productivity',
  'automation': 'Productivity',
  'ai & agents': 'AI & Agents',
  'ai': 'AI & Agents',
  'agents': 'AI & Agents',
  'ml': 'AI & Agents',
  'developer tools': 'Developer Tools',
  'development': 'Developer Tools',
  'engineering': 'Developer Tools',
  'devtools': 'Developer Tools',
  'dev tools': 'Developer Tools',
  'system': 'System',
  'system guide': 'System'
};

var CATALOGUE_CATEGORY_KEYWORDS = [
  ['Security', ['security', 'audit', 'auditor', 'semgrep', 'sast', 'vuln', 'vulnerability', 'cve', 'auth', 'oauth', 'better-auth', 'csrf', 'xss', 'sqli', 'crypto', 'pentest', 'trailofbits', 'hardening', 'owasp', 'secret', 'firewall']],
  ['Testing & QA', ['test', 'testing', 'e2e', 'playwright', 'vitest', 'jest', 'pytest', 'cypress', 'qa', 'sentry', 'bug', 'bugs', 'find-bugs', 'crashlytics', 'assertion', 'mock', 'fuzz', 'coverage', 'debug']],
  ['Data & Databases', ['postgres', 'postgresql', 'supabase', 'neon', 'sqlite', 'mysql', 'mongo', 'mongodb', 'redis', 'prisma', 'drizzle', 'sql', 'database', 'databases', 'firestore', 'bigquery', 'schema', 'migration', 'xlsx', 'spreadsheet', 'csv', 'dataset', 'datasets', 'duckdb']],
  ['Cloud & DevOps', ['cloudflare', 'vercel', 'firebase', 'aws', 'gcp', 'azure', 'terraform', 'packer', 'hashicorp', 'docker', 'kubernetes', 'k8s', 'deploy', 'deployment', 'hosting', 'serverless', 'workers', 'durable-objects', 'stripe', 'billing', 'infra', 'devops', 'cloud']],
  ['UI & Design', ['ui', 'ux', 'design', 'frontend', 'css', 'tailwind', 'shadcn', 'figma', 'react', 'nextjs', 'svelte', 'vue', 'astro', 'impeccable', 'typography', 'layout', 'mobile', 'responsive', 'accessibility', 'a11y', 'animation', 'canvas', 'remotion', 'krita', 'drawpile', 'generative_ui', 'theme', 'brand', 'components']],
  ['Web & Search', ['search', 'brave', 'duckduckgo', 'exa', 'tavily', 'firecrawl', 'perplexity', 'fetch', 'scrape', 'scraper', 'crawler', 'crawl', 'browser', 'seo', 'http', 'web', 'youtube', 'wikipedia', 'rss', 'serp']],
  ['Documentation', ['docs', 'doc', 'documentation', 'context7', 'deepwiki', 'learn', 'markdown', 'obsidian', 'readme', 'wiki', 'copywriting', 'writing', 'coauthoring', 'guide', 'manual', 'reference', 'openapi', 'swagger', 'prose']],
  ['Quality & Review', ['review', 'antislop', 'slop', 'sepia', 'eslint', 'lint', 'linter', 'formatter', 'prettier', 'simplifier', 'refactor', 'clean', 'hygiene', 'quality', 'filter', 'standards', 'best-practices']],
  ['Optimization', ['rtk', 'optimize', 'optimization', 'performance', 'perf', 'profiler', 'profiling', 'benchmark', 'cache', 'caching', 'token', 'tokens', 'context-mode', 'compact', 'compress', 'latency', 'fps']],
  ['Architecture', ['architect', 'architecture', 'api-design', 'system-design', 'microservice', 'microservices', 'ddd', 'adr', 'rfc', 'graphql', 'grpc', 'rest', 'rpc', 'pattern', 'patterns', 'composition', 'decoupling']],
  ['Files & Local', ['filesystem', 'file', 'files', 'folder', 'directory', 'local', 'fs', 'path', 'disk', 'storage', 'archive', 'zip', 'tar']],
  ['Productivity', ['notion', 'linear', 'jira', 'slack', 'asana', 'trello', 'calendar', 'gmail', 'email', 'planning', 'plan', 'todo', 'task', 'tasks', 'notes', 'pdf', 'docx', 'pptx', 'office', 'slides', 'workflow', 'automation', 'schedule', 'marketing', 'comms', 'handoff']],
  ['AI & Agents', ['gemini', 'claude', 'anthropic', 'openai', 'huggingface', 'transformers', 'llm', 'agent', 'agents', 'mcp', 'mcp-builder', 'skill-creator', 'prompt', 'memory', 'knowledge-graph', 'sequential-thinking', 'thinking', 'reasoning', 'rag', 'vector', 'embedding', 'model', 'colab', 'ai', 'ml']],
  ['Developer Tools', ['github', 'gitlab', 'git', 'repomix', 'repo', 'repository', 'commit', 'pr', 'branch', 'superpowers', 'compound', 'cli', 'sdk', 'code', 'coding', 'python', 'fastapi', 'node', 'typescript', 'rust', 'go', 'java', 'kotlin', 'swift', 'rea', 'reverse-engineer', 'decompile', 'ast', 'lsp', 'terminal', 'shell', 'bash']],
  ['System', ['paragrav', 'antigravity', 'agy', 'system', 'builtin', 'runtime', 'android', 'shizuku', 'rish', 'daemon', 'pkg', 'config', 'settings', 'manager', 'updater', 'installer', 'customizations']]
];

function titleCaseCategory(raw) {
  var cleaned = String(raw || '').replace(/[\u0000-\u001f\u007f]+/g, ' ').replace(/\s+/g, ' ').trim();
  if (!cleaned) return '';
  if (cleaned.length > 28) {
    cleaned = cleaned.slice(0, 28).trim();
  }
  return cleaned.replace(/(^|\s|&|\/|-)([a-z])/g, function (_, sep, ch) {
    return sep + ch.toUpperCase();
  });
}

function extractCategoryTokenSet(parts) {
  var set = Object.create(null);
  for (var p = 0; p < parts.length; p++) {
    var raw = parts[p];
    if (raw === null || raw === undefined) continue;
    var s = String(raw).toLowerCase();
    if (!s) continue;
    var rawTokens = s.split(/[^a-z0-9_-]+/);
    for (var r = 0; r < rawTokens.length; r++) {
      if (rawTokens[r]) set[rawTokens[r]] = true;
    }
    var words = s.split(/[^a-z0-9]+/).filter(Boolean);
    for (var i = 0; i < words.length; i++) {
      set[words[i]] = true;
      if (i + 1 < words.length) {
        set[words[i] + '-' + words[i + 1]] = true;
        set[words[i] + '_' + words[i + 1]] = true;
      }
    }
  }
  return set;
}

function stripGenericRepoHost(urlStr) {
  var s = String(urlStr || '').trim();
  if (!s) return '';
  return s
    .replace(/^https?:\/\/(?:www\.)?(?:github\.com|raw\.githubusercontent\.com|codeload\.github\.com)\//i, '')
    .replace(/\/archive\/HEAD\.zip$/i, '')
    .replace(/\.(?:git|zip)$/i, '');
}

function detectCatalogueCategory(item) {
  if (!item || typeof item !== 'object') return 'General';

  // Step 1: Explicit category (ignore generic placeholders, map aliases, preserve custom)
  var rawCat = typeof item.category === 'string' ? item.category.replace(/\s+/g, ' ').trim() : '';
  if (rawCat) {
    var lowerCat = rawCat.toLowerCase();
    if (!CATALOGUE_GENERIC_CATEGORIES[lowerCat]) {
      if (Object.prototype.hasOwnProperty.call(CATALOGUE_CATEGORY_ALIASES, lowerCat)) {
        return CATALOGUE_CATEGORY_ALIASES[lowerCat];
      }
      if (lowerCat === 'general') {
        return 'General';
      }
      var titled = titleCaseCategory(rawCat);
      if (titled) return titled;
    }
  }

  // Step 2: Deterministic weighted keyword scoring across priority-ordered categories
  var highParts = [item.id, item.name, item.displayName];
  if (Array.isArray(item.tags)) {
    for (var t = 0; t < item.tags.length; t++) highParts.push(item.tags[t]);
  } else if (typeof item.tags === 'string') {
    highParts.push(item.tags);
  }
  if (Array.isArray(item.keywords)) {
    for (var k = 0; k < item.keywords.length; k++) highParts.push(item.keywords[k]);
  } else if (typeof item.keywords === 'string') {
    highParts.push(item.keywords);
  }

  var midParts = [
    item.command,
    item.serverUrl,
    stripGenericRepoHost(item.repoUrl),
    item.subPath
  ];
  if (Array.isArray(item.args)) {
    for (var a = 0; a < item.args.length; a++) midParts.push(item.args[a]);
  }
  var lowParts = [item.description];

  var highTokens = extractCategoryTokenSet(highParts);
  var midTokens = extractCategoryTokenSet(midParts);
  var lowTokens = extractCategoryTokenSet(lowParts);

  var isMcpEntry = Boolean(item.isMcp || item.command || item.serverUrl);
  var bestCategory = 'General';
  var bestScore = 0;

  for (var c = 0; c < CATALOGUE_CATEGORY_KEYWORDS.length; c++) {
    var catName = CATALOGUE_CATEGORY_KEYWORDS[c][0];
    var kwList = CATALOGUE_CATEGORY_KEYWORDS[c][1];
    var score = 0;
    for (var w = 0; w < kwList.length; w++) {
      var kw = kwList[w];
      if (isMcpEntry && kw === 'mcp') continue;
      if (highTokens[kw]) score += 3;
      if (midTokens[kw]) score += 2;
      if (lowTokens[kw]) score += 1;
    }
    if (score > bestScore) {
      bestScore = score;
      bestCategory = catName;
    }
  }

  return bestScore > 0 ? bestCategory : 'General';
}

// =========================================================================
// Dynamic Typed Filter Chips (zero empty chips, collision-free typed keys)
// =========================================================================

function buildCatalogueFilterChips(tab, items) {
  var list = Array.isArray(items) ? items : [];
  var chips = [{ key: 'all', kind: 'all', label: 'All', count: list.length }];

  function addTypedChip(key, kind, label, predicate) {
    var count = 0;
    for (var i = 0; i < list.length; i++) {
      if (predicate(list[i])) count++;
    }
    if (count > 0) {
      chips.push({ key: key, kind: kind, label: label, count: count });
    }
  }

  if (tab === 'installed') {
    addTypedChip('type:plugins', 'type', 'Plugins', function (it) { return Boolean(it.isPlugin); });
    addTypedChip('type:skills', 'type', 'Skills', function (it) { return !it.isPlugin && !it.isMcp; });
    addTypedChip('type:mcp', 'type', 'MCP', function (it) { return Boolean(it.isMcp); });
    addTypedChip('type:plugin-skills', 'type', 'Plugin Skills', function (it) { return !it.isPlugin && !it.isMcp && Boolean(it.viaPlugin); });
    addTypedChip('type:builtin', 'type', 'Built-in', function (it) { return Boolean(it.isBuiltin); });
  } else if (tab === 'plugins') {
    addTypedChip('status:installed', 'status', 'Installed', function (it) { return Boolean(it.isInstalled); });
  } else if (tab === 'skills') {
    addTypedChip('status:installed', 'status', 'Installed', function (it) { return Boolean(it.isInstalled); });
    addTypedChip('type:plugin-skills', 'type', 'Plugin Skills', function (it) { return Boolean(it.viaPlugin); });
  } else if (tab === 'mcp') {
    addTypedChip('status:installed', 'status', 'Installed', function (it) { return Boolean(it.isInstalled); });
    addTypedChip('type:remote', 'type', 'Remote', function (it) { return it.transport === 'remote'; });
    addTypedChip('type:local', 'type', 'Local', function (it) { return it.transport !== 'remote'; });
  }

  var catCounts = Object.create(null);
  var catNames = [];
  for (var i = 0; i < list.length; i++) {
    var cat = list[i] && list[i].category ? String(list[i].category).trim() : '';
    if (!cat) continue;
    if (!catCounts[cat]) {
      catCounts[cat] = 1;
      catNames.push(cat);
    } else {
      catCounts[cat]++;
    }
  }
  catNames.sort(function (a, b) { return a.localeCompare(b); });
  for (var c = 0; c < catNames.length; c++) {
    var cn = catNames[c];
    chips.push({ key: 'cat:' + cn, kind: 'category', label: cn, count: catCounts[cn] });
  }

  return chips;
}

function matchesCatalogueFilter(item, filterKey) {
  if (!filterKey || filterKey === 'all') return true;
  if (!item) return false;
  if (filterKey === 'status:installed') return Boolean(item.isInstalled);
  if (filterKey === 'type:plugins') return Boolean(item.isPlugin);
  if (filterKey === 'type:skills') return !item.isPlugin && !item.isMcp;
  if (filterKey === 'type:mcp') return Boolean(item.isMcp);
  if (filterKey === 'type:plugin-skills') return !item.isPlugin && !item.isMcp && Boolean(item.viaPlugin);
  if (filterKey === 'type:builtin') return Boolean(item.isBuiltin);
  if (filterKey === 'type:remote') return Boolean(item.isMcp) && item.transport === 'remote';
  if (filterKey === 'type:local') return Boolean(item.isMcp) && item.transport !== 'remote';
  if (filterKey.indexOf('cat:') === 0) {
    return item.category === filterKey.slice(4);
  }
  return item.category === filterKey;
}

// =========================================================================
// MCP Validation Helpers
// =========================================================================

var MCP_RESERVED_IDS = {
  '.': true,
  '..': true,
  '__proto__': true,
  'constructor': true,
  'prototype': true
};

var MCP_ALLOWED_COMMANDS = {
  'npx': true,
  'node': true,
  'python3': true,
  'python': true
};

function validateCatalogueMcpId(rawId) {
  var id = String(rawId || '').trim();
  if (!id || MCP_RESERVED_IDS[id] || id.indexOf('..') !== -1 || /[\u0000-\u001f\u007f/\\]/.test(id)
      || !/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(id)) {
    return { ok: false, error: 'MCP server ID must be 1-64 chars (letters, digits, ., _, -).' };
  }
  return { ok: true, id: id };
}

function isLoopbackMcpHost(host) {
  var h = String(host || '').toLowerCase();
  return h === 'localhost' || h === '127.0.0.1' || h === '::1' || h === '[::1]';
}

function validateCatalogueMcpUrl(rawUrl) {
  if (typeof rawUrl !== 'string') {
    return { ok: false, error: 'Enter a valid HTTPS MCP server URL.' };
  }
  var u = rawUrl.trim();
  if (!u) {
    return { ok: false, error: 'Enter an MCP server URL first.' };
  }
  if (u.length > 2048 || /[\u0000-\u001f\u007f\s]/.test(u) || u.indexOf('\\') !== -1) {
    return { ok: false, error: 'MCP server URL contains invalid or control characters.' };
  }
  var parsed;
  try {
    parsed = new URL(u);
  } catch (_) {
    return { ok: false, error: 'Invalid MCP server URL.' };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, error: 'MCP server URL must not contain embedded credentials.' };
  }
  var host = String(parsed.hostname || '').toLowerCase();
  var isLoopback = isLoopbackMcpHost(host);
  if (parsed.protocol === 'http:') {
    if (!isLoopback) {
      return { ok: false, error: 'Only HTTPS URLs (or local 127.0.0.1/localhost HTTP) are allowed.' };
    }
  } else if (parsed.protocol !== 'https:') {
    return { ok: false, error: 'Only HTTPS MCP server URLs are allowed.' };
  }
  if (!isLoopback) {
    if (!host || host.length > 253 || host.indexOf('..') !== -1
        || !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,63}$/.test(host)) {
      return { ok: false, error: 'MCP server URL must use a valid public hostname.' };
    }
  }
  if (parsed.port) {
    if (!/^[1-9][0-9]{0,4}$/.test(parsed.port)) {
      return { ok: false, error: 'MCP server URL has an invalid port.' };
    }
    var portNum = Number(parsed.port);
    if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) {
      return { ok: false, error: 'MCP server URL port out of range.' };
    }
  }
  return { ok: true, url: parsed.toString(), host: host };
}

function validateCatalogueMcpConfig(spec) {
  if (!spec || typeof spec !== 'object') {
    return { ok: false, error: 'Invalid MCP configuration.' };
  }
  var idCheck = validateCatalogueMcpId(spec.id);
  if (!idCheck.ok) return idCheck;

  var transport = String(spec.transport || (spec.serverUrl ? 'remote' : 'stdio')).toLowerCase();
  if (transport !== 'remote' && transport !== 'stdio') {
    return { ok: false, error: 'Unsupported MCP transport: ' + transport };
  }

  var payload = {
    kind: 'mcp',
    mcpAction: 'install',
    id: idCheck.id,
    transport: transport
  };

  if (typeof spec.disabled === 'boolean') {
    payload.disabled = spec.disabled;
  }

  if (transport === 'remote') {
    var urlCheck = validateCatalogueMcpUrl(spec.serverUrl || '');
    if (!urlCheck.ok) return urlCheck;
    payload.serverUrl = urlCheck.url;

    if (spec.headers && typeof spec.headers === 'object') {
      var cleanHeaders = {};
      var hKeys = Object.keys(spec.headers);
      for (var i = 0; i < hKeys.length; i++) {
        var hk = String(hKeys[i] || '').trim();
        if (!hk || MCP_RESERVED_IDS[hk] || !/^[A-Za-z0-9_-]{1,64}$/.test(hk)) {
          return { ok: false, error: 'Invalid MCP header name: ' + hk };
        }
        var hv = String(spec.headers[hKeys[i]] === undefined || spec.headers[hKeys[i]] === null ? '' : spec.headers[hKeys[i]]);
        if (/[\u0000\r\n]/.test(hv) || hv.length > 4096) {
          return { ok: false, error: 'Invalid value for header: ' + hk };
        }
        cleanHeaders[hk] = hv;
      }
      if (Object.keys(cleanHeaders).length > 0) {
        payload.headers = cleanHeaders;
      }
    }
    if (Array.isArray(spec.clearHeaderKeys) && spec.clearHeaderKeys.length > 0) {
      payload.clearHeaderKeys = spec.clearHeaderKeys.slice();
    }
  } else {
    var cmd = String(spec.command || '').trim();
    if (!cmd || !MCP_ALLOWED_COMMANDS[cmd]) {
      return { ok: false, error: 'Local MCP command must be one of: npx, node, python3, python.' };
    }
    payload.command = cmd;

    var rawArgs = Array.isArray(spec.args) ? spec.args : [];
    if (rawArgs.length > 32) {
      return { ok: false, error: 'Too many MCP command arguments (max 32).' };
    }
    var cleanArgs = [];
    for (var a = 0; a < rawArgs.length; a++) {
      var argStr = String(rawArgs[a] === undefined || rawArgs[a] === null ? '' : rawArgs[a]);
      if (argStr.length > 1024 || /[\u0000\r\n]/.test(argStr)) {
        return { ok: false, error: 'MCP command argument contains invalid characters or exceeds 1024 chars.' };
      }
      cleanArgs.push(argStr);
    }
    payload.args = cleanArgs;

    if (spec.env && typeof spec.env === 'object') {
      var cleanEnv = {};
      var eKeys = Object.keys(spec.env);
      for (var e = 0; e < eKeys.length; e++) {
        var ek = String(eKeys[e] || '').trim();
        if (!ek || MCP_RESERVED_IDS[ek] || !/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(ek)) {
          return { ok: false, error: 'Invalid environment variable name: ' + ek };
        }
        var ev = String(spec.env[eKeys[e]] === undefined || spec.env[eKeys[e]] === null ? '' : spec.env[eKeys[e]]);
        if (/[\u0000\r\n]/.test(ev) || ev.length > 4096) {
          return { ok: false, error: 'Invalid value for environment variable: ' + ek };
        }
        cleanEnv[ek] = ev;
      }
      if (Object.keys(cleanEnv).length > 0) {
        payload.env = cleanEnv;
      }
    }
    if (Array.isArray(spec.clearEnvKeys) && spec.clearEnvKeys.length > 0) {
      payload.clearEnvKeys = spec.clearEnvKeys.slice();
    }
  }

  return { ok: true, payload: payload };
}

function validateCustomNpxPackage(rawPkg) {
  var pkg = String(rawPkg || '').trim();
  if (!pkg) {
    return { ok: false, error: 'Enter an npm package name (e.g. @scope/mcp-server).' };
  }
  if (pkg.length > 214 || /[\u0000-\u001f\u007f\s;&|`$<>\\]/.test(pkg) || pkg.indexOf('..') !== -1) {
    return { ok: false, error: 'Invalid npm package name.' };
  }
  if (!/^(?:@[a-z0-9._-]+\/)?[a-z0-9][a-z0-9._-]*(?:@[a-zA-Z0-9._+-]+)?$/.test(pkg)) {
    return { ok: false, error: 'Package must be a valid npm spec (e.g. pkg or @scope/pkg@latest).' };
  }
  return { ok: true, pkg: pkg };
}

function deriveMcpIdFromSource(transport, value) {
  var s = String(value || '').trim();
  if (!s) return '';
  var base = '';
  if (transport === 'remote') {
    try {
      var parsed = new URL(s);
      var host = String(parsed.hostname || '').toLowerCase();
      var parts = host.split('.').filter(Boolean);
      if (parts.length >= 2 && (parts[0] === 'mcp' || parts[0] === 'docs' || parts[0] === 'api')) {
        base = parts[1];
      } else if (parts.length > 0) {
        base = parts[0];
      }
    } catch (_) {
      base = '';
    }
  } else {
    var noVer = s.replace(/(?!^)@[^/]+$/, '');
    var slash = noVer.lastIndexOf('/');
    base = slash !== -1 ? noVer.slice(slash + 1) : noVer;
    base = base.replace(/^(?:mcp-server-|server-|mcp-)/i, '').replace(/(?:-mcp-server|-mcp)$/i, '');
  }
  base = base.toLowerCase().replace(/[^a-z0-9._-]/g, '-').replace(/^[^a-z0-9]+/, '').slice(0, 48);
  return base;
}

// =========================================================================
// Native Bridge & ConnectRPC Live MCP Sync
// =========================================================================

var liveMcpStatesCache = [];
var liveMcpStatesFetched = false;
var liveMcpStatesFingerprint = '';
var liveMcpPollTimers = [];
var liveMcpPollSessionId = 0;

function scrubSensitiveUri(raw) {
  if (typeof raw !== 'string' || !raw) return '';
  var s = raw;
  s = s.replace(/([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)([^\/\s@?#:]+):([^\/\s@?#]*)@/g, '$1***:***@');
  s = s.replace(/([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)([^\/\s@?#:]+)@/g, '$1***@');
  s = s.replace(/([?&](?:api[_-]?key|apikey|token|access[_-]?token|auth[_-]?token|secret|password|passwd|pwd|key|signature|sig|credential|bearer)=)([^&#\s]*)/gi, '$1***');
  return s;
}

function redactMcpArgs(args, templateArgs, variables) {
  if (!Array.isArray(args)) return [];
  var secretPlaceholders = Object.create(null);
  if (Array.isArray(variables)) {
    for (var v = 0; v < variables.length; v++) {
      var itemVar = variables[v];
      if (itemVar && itemVar.target === 'arg' && itemVar.isSecret && itemVar.name) {
        secretPlaceholders['${' + itemVar.name + '}'] = true;
      }
    }
  }
  var tpl = Array.isArray(templateArgs) ? templateArgs : [];
  var out = [];
  for (var i = 0; i < args.length; i++) {
    var rawVal = String(args[i] == null ? '' : args[i]);
    var tplToken = i < tpl.length ? String(tpl[i] == null ? '' : tpl[i]) : '';
    if (tplToken && secretPlaceholders[tplToken] && rawVal && rawVal !== tplToken) {
      out.push('***');
    } else {
      out.push(scrubSensitiveUri(rawVal));
    }
  }
  return out;
}

function getCatalogueBridgeToken() {
  if (typeof window !== 'undefined' && window.__agBridge && typeof window.__agBridge.getToken === 'function') {
    return window.__agBridge.getToken();
  }
  return (typeof window !== 'undefined' && window.__AG_NATIVE_BRIDGE_TOKEN__) || '';
}

function listInstalledFromBridge() {
  try {
    if (window.Android && typeof window.Android.listInstalledCatalogue === 'function') {
      var raw = window.Android.listInstalledCatalogue(getCatalogueBridgeToken());
      var parsed = JSON.parse(raw || '{}');
      if (parsed && parsed.ok) {
        return {
          plugins: Array.isArray(parsed.plugins) ? parsed.plugins : [],
          skills: Array.isArray(parsed.skills) ? parsed.skills : [],
          builtinSkills: Array.isArray(parsed.builtinSkills) ? parsed.builtinSkills : [],
          pluginDetails: Array.isArray(parsed.pluginDetails) ? parsed.pluginDetails : [],
          skillDetails: Array.isArray(parsed.skillDetails) ? parsed.skillDetails : [],
          mcpServers: Array.isArray(parsed.mcpServers) ? parsed.mcpServers : [],
          mcpDetails: Array.isArray(parsed.mcpDetails) ? parsed.mcpDetails : []
        };
      }
    }
  } catch (e) {
    console.warn('[AGY Catalogue] listInstalledCatalogue error:', e);
  }
  return {
    plugins: [],
    skills: [],
    builtinSkills: [],
    pluginDetails: [],
    skillDetails: [],
    mcpServers: [],
    mcpDetails: []
  };
}

function getCustomizationsStore() {
  return window.__agCustomizationsStore || null;
}

function syncCustomizationsStore() {
  try {
    window.dispatchEvent(new CustomEvent('agy:catalogue-updated'));
  } catch (_) {}
  var store = getCustomizationsStore();
  if (store && typeof store.refresh === 'function') {
    try { store.refresh(); } catch (_) {}
    setTimeout(function () {
      var latest = getCustomizationsStore();
      if (latest && typeof latest.refresh === 'function') {
        try { latest.refresh(); } catch (_) {}
      }
    }, 450);
  }
}

function normalizeMcpStatus(raw) {
  if (raw === 2 || raw === '2') return 'ready';
  if (raw === 1 || raw === '1') return 'pending';
  if (raw === 3 || raw === '3') return 'error';
  if (raw === 4 || raw === '4') return 'blocked';
  var s = String(raw || '').toUpperCase().replace(/^MCP_SERVER_STATUS_/, '');
  if (s === 'READY') return 'ready';
  if (s === 'PENDING' || s === 'CONNECTING') return 'pending';
  if (s === 'ERROR') return 'error';
  if (s === 'DISABLED_BY_ADMIN' || s === 'BLOCKED') return 'blocked';
  return '';
}

function callLanguageServerRpc(method, payload) {
  if (typeof fetch !== 'function') {
    return Promise.resolve({ ok: false, offline: true, error: 'fetch is unavailable' });
  }
  try {
    return fetch(MCP_RPC_BASE + method, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Connect-Protocol-Version': '1'
      },
      body: JSON.stringify(payload || {})
    }).then(function (resp) {
      if (!resp || !resp.ok) {
        var textPromise = (resp && typeof resp.text === 'function')
          ? resp.text().catch(function () { return ''; })
          : Promise.resolve('');
        return textPromise.then(function (txt) {
          return {
            ok: false,
            status: resp ? resp.status : 0,
            error: txt || ('RPC ' + method + ' failed (' + (resp ? resp.status : 'error') + ')')
          };
        });
      }
      if (typeof resp.json === 'function') {
        return resp.json().then(function (data) {
          return { ok: true, data: data || {} };
        }, function () {
          return { ok: true, data: {} };
        });
      }
      return { ok: true, data: {} };
    }, function (err) {
      return {
        ok: false,
        offline: true,
        error: String(err && err.message ? err.message : err)
      };
    });
  } catch (e) {
    return Promise.resolve({ ok: false, offline: true, error: String(e && e.message ? e.message : e) });
  }
}

function notifyCatalogueMcpUpdate() {
  try {
    window.dispatchEvent(new CustomEvent('agy:catalogue-updated'));
  } catch (_) {}
  if (typeof activeCatalogueRender === 'function') {
    try { activeCatalogueRender(); } catch (_) {}
  }
}

function fetchLiveMcpStates() {
  return callLanguageServerRpc('GetMcpServerStates', {}).then(function (res) {
    if (res && res.ok) {
      var states = (res.data && Array.isArray(res.data.states)) ? res.data.states : [];
      var nextFp = '';
      try {
        nextFp = JSON.stringify(states);
      } catch (_) {
        nextFp = String(Date.now());
      }
      var changed = !liveMcpStatesFetched || nextFp !== liveMcpStatesFingerprint;
      liveMcpStatesCache = states;
      liveMcpStatesFetched = true;
      liveMcpStatesFingerprint = nextFp;
      if (changed) {
        notifyCatalogueMcpUpdate();
      }
      return { ok: true, states: states };
    }
    return { ok: false, states: liveMcpStatesCache, error: (res && res.error) || 'Failed fetching MCP states' };
  });
}

function clearMcpPollTimers() {
  liveMcpPollSessionId++;
  while (liveMcpPollTimers.length > 0) {
    var tid = liveMcpPollTimers.pop();
    try { clearTimeout(tid); } catch (_) {}
  }
}

function removeMcpPollTimer(tid) {
  var idx = liveMcpPollTimers.indexOf(tid);
  if (idx !== -1) liveMcpPollTimers.splice(idx, 1);
}

function scheduleLiveMcpFollowupPolls(serverName, sessionId) {
  var sid = typeof sessionId === 'number' ? sessionId : liveMcpPollSessionId;
  if (sid !== liveMcpPollSessionId) return;
  var targetNorm = normalizeCatalogueId(serverName);
  var t1 = setTimeout(function () {
    removeMcpPollTimer(t1);
    if (sid !== liveMcpPollSessionId) return;
    fetchLiveMcpStates().then(function (r) {
      if (sid !== liveMcpPollSessionId) return;
      if (!r || !r.ok || !targetNorm) return;
      var isPending = false;
      for (var i = 0; i < r.states.length; i++) {
        var st = r.states[i];
        var sn = st && st.spec ? normalizeCatalogueId(st.spec.serverName) : '';
        if (sn === targetNorm && normalizeMcpStatus(st.status) === 'pending') {
          isPending = true;
          break;
        }
      }
      if (isPending) {
        var t2 = setTimeout(function () {
          removeMcpPollTimer(t2);
          if (sid !== liveMcpPollSessionId) return;
          fetchLiveMcpStates();
        }, 1500);
        liveMcpPollTimers.push(t2);
      }
    });
  }, 350);
  liveMcpPollTimers.push(t1);
}

function refreshLiveMcpServers(serverName) {
  var sid = liveMcpPollSessionId;
  var body = { shallow: false };
  if (serverName) {
    body.serverName = String(serverName);
  }
  return callLanguageServerRpc('RefreshMcpServers', body).then(function (res) {
    syncCustomizationsStore();
    if (res && res.ok) {
      if (sid === liveMcpPollSessionId) {
        fetchLiveMcpStates();
        scheduleLiveMcpFollowupPolls(serverName, sid);
      }
      return { ok: true, liveSynced: true };
    }
    return { ok: false, liveSynced: false, error: (res && res.error) || 'Core RPC unavailable' };
  });
}

function toggleLiveMcpServer(serverName, enabled) {
  var sid = liveMcpPollSessionId;
  var id = String(serverName || '');
  return callLanguageServerRpc('ToggleMcpServer', { serverName: id, enabled: Boolean(enabled) }).then(function (res) {
    if (res && res.ok) {
      syncCustomizationsStore();
      if (sid === liveMcpPollSessionId) {
        fetchLiveMcpStates();
        scheduleLiveMcpFollowupPolls(id, sid);
      }
      return { ok: true, liveSynced: true };
    }
    if (sid !== liveMcpPollSessionId) {
      return { ok: false, liveSynced: false, error: (res && res.error) || 'Cancelled' };
    }
    return refreshLiveMcpServers(id);
  });
}

function setLiveMcpStatesForTest(states) {
  liveMcpStatesCache = Array.isArray(states) ? states.slice() : [];
  liveMcpStatesFetched = true;
  try {
    liveMcpStatesFingerprint = JSON.stringify(liveMcpStatesCache);
  } catch (_) {
    liveMcpStatesFingerprint = '';
  }
}

function normalizeCatalogueId(raw) {
  return String(raw || '').trim().toLowerCase();
}

function normalizeSkillSlug(raw) {
  return normalizeCatalogueId(raw).replace(/_/g, '-');
}

function extractDirFromPath(pathStr, segment) {
  var s = String(pathStr || '').replace(/\\/g, '/');
  var idx = s.lastIndexOf(segment);
  if (idx === -1) return '';
  var rest = s.slice(idx + segment.length);
  return rest.split('/')[0] || '';
}

function nonGeneralExplicitCategory(cat) {
  var s = typeof cat === 'string' ? cat.trim() : '';
  if (!s) return '';
  if (s.toLowerCase() === 'general') return '';
  return s;
}

function buildSyncedCatalogueState() {
  var disk = listInstalledFromBridge();
  var store = getCustomizationsStore();
  var liveState = (store && typeof store.getState === 'function') ? (store.getState() || {}) : {};
  var livePlugins = Array.isArray(liveState.installedPlugins) ? liveState.installedPlugins : [];
  var liveSkills = Array.isArray(liveState.installedSkills) ? liveState.installedSkills : [];
  var processingIds = liveState.processingIds;

  // --- Plugins ---
  var diskPluginMap = Object.create(null);
  disk.plugins.forEach(function (id) {
    diskPluginMap[normalizeCatalogueId(id)] = id;
  });

  var diskPluginDetailsMap = Object.create(null);
  disk.pluginDetails.forEach(function (d) {
    if (!d || !d.id) return;
    diskPluginDetailsMap[normalizeCatalogueId(d.id)] = d;
    if (d.name) diskPluginDetailsMap[normalizeCatalogueId(d.name)] = d;
  });

  var livePluginMap = Object.create(null);
  var livePluginRepoMap = Object.create(null);
  livePlugins.forEach(function (p) {
    if (!p) return;
    var pid = (store && typeof store.getPluginId === 'function') ? store.getPluginId(p) : extractDirFromPath(p.path, '/plugins/');
    if (pid) livePluginMap[normalizeCatalogueId(pid)] = p;
    if (p.name) livePluginMap[normalizeCatalogueId(p.name)] = p;
    if (p.installedFrom && p.installedFrom.id) {
      livePluginMap[normalizeCatalogueId(p.installedFrom.id)] = p;
    }
    var repoSlug = normalizeGitHubRepoSlug(p.repository || p.repoUrl || (p.installedFrom && (p.installedFrom.repository || p.installedFrom.url || p.installedFrom.repoUrl)));
    if (repoSlug) livePluginRepoMap[repoSlug] = p;
  });

  var diskPluginRepoMap = Object.create(null);
  disk.pluginDetails.forEach(function (d) {
    if (!d) return;
    var slug = normalizeGitHubRepoSlug(d.repository || d.repoUrl);
    if (slug) diskPluginRepoMap[slug] = d;
  });

  var skillsByPlugin = Object.create(null);
  function addPluginSkill(pluginKey, skillName) {
    var k = normalizeCatalogueId(pluginKey);
    var sn = String(skillName || '').trim();
    if (!k || !sn) return;
    if (!skillsByPlugin[k]) skillsByPlugin[k] = [];
    var snNorm = normalizeCatalogueId(sn);
    for (var i = 0; i < skillsByPlugin[k].length; i++) {
      if (normalizeCatalogueId(skillsByPlugin[k][i]) === snNorm) return;
    }
    skillsByPlugin[k].push(sn);
  }

  disk.pluginDetails.forEach(function (d) {
    if (!d || !Array.isArray(d.skills)) return;
    d.skills.forEach(function (sn) {
      addPluginSkill(d.id, sn);
      if (d.name) addPluginSkill(d.name, sn);
    });
  });

  liveSkills.forEach(function (s) {
    if (s && s.pluginName) {
      var sid = extractDirFromPath(s.path, '/skills/') || s.name;
      addPluginSkill(s.pluginName, sid);
    }
  });

  var mergedPlugins = [];
  var seenPlugins = Object.create(null);
  var seenPluginRepos = Object.create(null);

  function resolvePluginEntry(base, isCurated) {
    if (isCurated && isMarketplaceExcludedPlugin(base)) return null;
    var normId = normalizeCatalogueId(base.id);
    var normName = normalizeCatalogueId(base.name);
    var baseRepoSlug = normalizeGitHubRepoSlug(base.repoUrl || base.repository);
    var detail = diskPluginDetailsMap[normId]
      || diskPluginDetailsMap[normName]
      || (baseRepoSlug && diskPluginRepoMap[baseRepoSlug])
      || null;
    var live = livePluginMap[normId]
      || livePluginMap[normName]
      || (detail && livePluginMap[normalizeCatalogueId(detail.id)])
      || (baseRepoSlug && livePluginRepoMap[baseRepoSlug])
      || null;
    var livePid = live ? ((store && typeof store.getPluginId === 'function') ? store.getPluginId(live) : extractDirFromPath(live.path, '/plugins/')) : '';
    var diskId = diskPluginMap[normId] || (detail && detail.id) || '';
    var effectiveId = diskId || livePid || base.id;
    var effectiveNorm = normalizeCatalogueId(effectiveId);
    var effectiveRepoSlug = baseRepoSlug
      || normalizeGitHubRepoSlug(live && (live.repository || live.repoUrl || (live.installedFrom && (live.installedFrom.repository || live.installedFrom.url || live.installedFrom.repoUrl))))
      || normalizeGitHubRepoSlug(detail && (detail.repository || detail.repoUrl));

    if (seenPlugins[effectiveNorm] || seenPlugins[normId] || (effectiveRepoSlug && seenPluginRepos[effectiveRepoSlug])) return null;
    seenPlugins[effectiveNorm] = true;
    seenPlugins[normId] = true;
    if (live && live.name) seenPlugins[normalizeCatalogueId(live.name)] = true;
    if (live && live.installedFrom && live.installedFrom.id) seenPlugins[normalizeCatalogueId(live.installedFrom.id)] = true;
    if (effectiveRepoSlug) seenPluginRepos[effectiveRepoSlug] = true;

    var isDiskInstalled = Boolean(diskId);
    var isLiveInstalled = Boolean(live);
    var isInstalled = isDiskInstalled || isLiveInstalled;
    var isBuiltin = Boolean(live && live.isBuiltin);
    var disabled = Boolean(live && live.disabled);
    var forceDisabled = Boolean(live && live.forceDisabled);
    var provided = (skillsByPlugin[effectiveNorm] || skillsByPlugin[normId] || (live && live.name ? skillsByPlugin[normalizeCatalogueId(live.name)] : null) || []).slice();
    var resolvedName = base.name || (detail && (detail.displayName || detail.name)) || (live && (live.displayName || live.name)) || effectiveId;
    var resolvedDisplayName = (live && live.displayName) || (detail && detail.displayName) || base.name || effectiveId;
    var resolvedDescription = base.description || (live && live.description) || (detail && detail.description) || '';
    var explicitCat = isCurated
      ? (base.category || '')
      : (nonGeneralExplicitCategory(live && live.category) || nonGeneralExplicitCategory(detail && detail.category) || nonGeneralExplicitCategory(base.category));
    var tags = (detail && Array.isArray(detail.tags)) ? detail.tags : ((live && Array.isArray(live.tags)) ? live.tags : base.tags);
    var detectedCat = detectCatalogueCategory({
      id: effectiveId,
      name: resolvedName,
      displayName: resolvedDisplayName,
      category: explicitCat,
      tags: tags,
      keywords: (live && live.keywords) || (detail && detail.keywords),
      repoUrl: base.repoUrl || '',
      subPath: base.subPath || '',
      description: resolvedDescription
    });

    return {
      id: effectiveId,
      pluginId: livePid || diskId || base.id,
      name: resolvedName,
      displayName: resolvedDisplayName,
      category: detectedCat,
      isPlugin: true,
      isMcp: false,
      repoUrl: base.repoUrl || '',
      subPath: base.subPath || '',
      description: resolvedDescription,
      isInCatalogue: isCurated,
      isInstalled: isInstalled,
      isBuiltin: isBuiltin,
      disabled: disabled,
      forceDisabled: forceDisabled,
      livePlugin: live,
      providedSkills: provided
    };
  }

  CATALOGUE_PLUGINS.forEach(function (item) {
    var entry = resolvePluginEntry(item, true);
    if (entry) mergedPlugins.push(entry);
  });

  livePlugins.forEach(function (p) {
    if (!p) return;
    var pid = (store && typeof store.getPluginId === 'function') ? store.getPluginId(p) : extractDirFromPath(p.path, '/plugins/');
    var id = pid || p.name;
    if (!id) return;
    var entry = resolvePluginEntry({
      id: id,
      name: p.displayName || p.name || id,
      description: p.description || '',
      category: p.category || '',
      repoUrl: (typeof p.repository === 'string' ? p.repository : (p.repository && p.repository.url)) || p.repoUrl || (p.installedFrom && (p.installedFrom.repository || p.installedFrom.url || p.installedFrom.repoUrl)) || ''
    }, false);
    if (entry) mergedPlugins.push(entry);
  });

  disk.plugins.forEach(function (id) {
    var d = diskPluginDetailsMap[normalizeCatalogueId(id)];
    var entry = resolvePluginEntry({
      id: id,
      name: (d && (d.displayName || d.name)) || id,
      description: (d && d.description) || '',
      category: (d && d.category) || '',
      tags: (d && d.tags) || undefined,
      repoUrl: (d && (d.repoUrl || d.repository)) || ''
    }, false);
    if (entry) mergedPlugins.push(entry);
  });

  // --- Skills ---
  function indexSkillMap(map, key, val) {
    var norm = normalizeCatalogueId(key);
    if (!norm) return;
    if (!map[norm]) map[norm] = val;
    var slug = normalizeSkillSlug(norm);
    if (slug && !map[slug]) map[slug] = val;
  }

  function lookupSkillMap(map, normId, normName, slugId, slugName) {
    return map[normId] || map[normName] || map[slugId] || map[slugName] || null;
  }

  var diskSkillSet = Object.create(null);
  disk.skills.forEach(function (id) { indexSkillMap(diskSkillSet, id, id); });
  var builtinSkillSet = Object.create(null);
  disk.builtinSkills.forEach(function (id) { indexSkillMap(builtinSkillSet, id, id); });

  var diskSkillDetailsMap = Object.create(null);
  disk.skillDetails.forEach(function (d) {
    if (!d || !d.id) return;
    indexSkillMap(diskSkillDetailsMap, d.id, d);
    if (d.name) indexSkillMap(diskSkillDetailsMap, d.name, d);
  });

  var liveSkillByKey = Object.create(null);
  var livePluginSkillMap = Object.create(null);
  liveSkills.forEach(function (s) {
    if (!s) return;
    var dirId = extractDirFromPath(s.path, '/skills/');
    var key = normalizeCatalogueId(dirId || s.name);
    if (!key) return;
    if (s.pluginName) {
      indexSkillMap(livePluginSkillMap, key, s);
      if (s.name) indexSkillMap(livePluginSkillMap, s.name, s);
    } else {
      indexSkillMap(liveSkillByKey, key, s);
      if (s.name) indexSkillMap(liveSkillByKey, s.name, s);
    }
  });

  var pluginProviderBySkill = Object.create(null);
  mergedPlugins.forEach(function (pl) {
    if (!pl.isInstalled || pl.disabled) return;
    var pLabel = pl.displayName || pl.name || pl.id;
    (pl.providedSkills || []).forEach(function (skName) {
      indexSkillMap(pluginProviderBySkill, skName, { pluginName: pLabel, pluginId: pl.pluginId });
    });
    indexSkillMap(pluginProviderBySkill, pl.id, { pluginName: pLabel, pluginId: pl.pluginId });
  });

  var mergedSkills = [];
  var seenSkills = Object.create(null);

  function resolveSkillEntry(base, isCurated) {
    var normId = normalizeCatalogueId(base.id);
    var normName = normalizeCatalogueId(base.name);
    var slugId = normalizeSkillSlug(normId);
    var slugName = normalizeSkillSlug(normName);
    var diskId = lookupSkillMap(diskSkillSet, normId, normName, slugId, slugName) || '';
    var builtinId = lookupSkillMap(builtinSkillSet, normId, normName, slugId, slugName) || '';
    var liveStandalone = lookupSkillMap(liveSkillByKey, normId, normName, slugId, slugName);
    var liveFromPlugin = lookupSkillMap(livePluginSkillMap, normId, normName, slugId, slugName);
    var provider = lookupSkillMap(pluginProviderBySkill, normId, normName, slugId, slugName);
    var detail = lookupSkillMap(diskSkillDetailsMap, normId, normName, slugId, slugName);

    var effectiveId = diskId || builtinId || base.id;
    var effectiveNorm = normalizeCatalogueId(effectiveId);
    var effectiveSlug = normalizeSkillSlug(effectiveId);
    if (seenSkills[effectiveNorm] || seenSkills[effectiveSlug] || seenSkills[normId] || (slugId && seenSkills[slugId]) || (normName && seenSkills[normName]) || (slugName && seenSkills[slugName])) return null;
    seenSkills[effectiveNorm] = true;
    if (effectiveSlug) seenSkills[effectiveSlug] = true;
    seenSkills[normId] = true;
    if (slugId) seenSkills[slugId] = true;
    if (normName) seenSkills[normName] = true;
    if (slugName) seenSkills[slugName] = true;

    var isStandalone = Boolean(diskId || liveStandalone);
    var isBuiltin = Boolean(builtinId || (!isStandalone && !base.repoUrl && !liveFromPlugin && !provider && isCurated));
    var viaPlugin = (liveFromPlugin && liveFromPlugin.pluginName) || (provider && provider.pluginName) || '';
    var viaPluginId = (provider && provider.pluginId) || '';
    var isInstalled = isStandalone || isBuiltin || Boolean(viaPlugin);
    var liveSkill = liveStandalone || liveFromPlugin || null;
    var liveSkillId = liveStandalone ? ((store && typeof store.getSkillId === 'function') ? store.getSkillId(liveStandalone) : (diskId || effectiveId)) : '';
    var resolvedName = base.name || (liveSkill && liveSkill.name) || (detail && detail.name) || effectiveId;
    var resolvedDescription = base.description || (liveSkill && liveSkill.description) || (detail && detail.description) || '';
    var explicitCat = isCurated
      ? (base.category || '')
      : (nonGeneralExplicitCategory(liveSkill && liveSkill.category) || nonGeneralExplicitCategory(detail && detail.category) || nonGeneralExplicitCategory(base.category));
    var tags = (detail && Array.isArray(detail.tags)) ? detail.tags : ((liveSkill && Array.isArray(liveSkill.tags)) ? liveSkill.tags : base.tags);
    var detectedCat = detectCatalogueCategory({
      id: effectiveId,
      name: resolvedName,
      category: explicitCat,
      tags: tags,
      keywords: (liveSkill && liveSkill.keywords) || (detail && detail.keywords),
      repoUrl: base.repoUrl || '',
      subPath: base.subPath || '',
      description: resolvedDescription
    });

    return {
      id: effectiveId,
      name: resolvedName,
      category: detectedCat,
      isPlugin: false,
      isMcp: false,
      repoUrl: base.repoUrl || '',
      subPath: base.subPath || '',
      description: resolvedDescription,
      isInCatalogue: isCurated,
      isInstalled: isInstalled,
      isStandalone: isStandalone,
      isBuiltin: isBuiltin,
      viaPlugin: viaPlugin,
      viaPluginId: viaPluginId,
      liveSkill: liveSkill,
      liveSkillId: liveSkillId
    };
  }

  CATALOGUE_SKILLS.forEach(function (item) {
    var entry = resolveSkillEntry(item, true);
    if (entry) mergedSkills.push(entry);
  });

  liveSkills.forEach(function (s) {
    if (!s) return;
    var dirId = extractDirFromPath(s.path, '/skills/');
    var id = dirId || s.name;
    if (!id) return;
    var entry = resolveSkillEntry({
      id: id,
      name: s.name || id,
      description: s.description || '',
      category: s.category || ''
    }, false);
    if (entry) mergedSkills.push(entry);
  });

  disk.skills.forEach(function (id) {
    var d = diskSkillDetailsMap[normalizeCatalogueId(id)];
    var entry = resolveSkillEntry({
      id: id,
      name: (d && d.name) || id,
      description: (d && d.description) || '',
      category: (d && d.category) || '',
      tags: (d && d.tags) || undefined
    }, false);
    if (entry) mergedSkills.push(entry);
  });

  disk.builtinSkills.forEach(function (id) {
    var d = diskSkillDetailsMap[normalizeCatalogueId(id)];
    var entry = resolveSkillEntry({
      id: id,
      name: (d && d.name) || id,
      description: (d && d.description) || '',
      category: (d && d.category) || '',
      tags: (d && d.tags) || undefined
    }, false);
    if (entry) mergedSkills.push(entry);
  });

  // --- MCP Servers ---
  var diskMcpIdSet = Object.create(null);
  disk.mcpServers.forEach(function (id) {
    diskMcpIdSet[normalizeCatalogueId(id)] = id;
  });

  var diskMcpDetailsMap = Object.create(null);
  disk.mcpDetails.forEach(function (d) {
    if (!d || !d.id) return;
    diskMcpDetailsMap[normalizeCatalogueId(d.id)] = d;
  });

  var liveMcpByKey = Object.create(null);
  liveMcpStatesCache.forEach(function (st) {
    if (!st || !st.spec) return;
    var sn = st.spec.serverName || '';
    if (sn) liveMcpByKey[normalizeCatalogueId(sn)] = st;
    if (st.spec.originalServerName) {
      var origNorm = normalizeCatalogueId(st.spec.originalServerName);
      if (origNorm && !liveMcpByKey[origNorm]) liveMcpByKey[origNorm] = st;
    }
  });

  var mergedMcps = [];
  var seenMcps = Object.create(null);

  function resolveMcpEntry(base, isCurated) {
    var normId = normalizeCatalogueId(base.id);
    var aliases = Array.isArray(base.aliases) ? base.aliases : [];
    var keysToCheck = [normId];
    for (var i = 0; i < aliases.length; i++) {
      var an = normalizeCatalogueId(aliases[i]);
      if (an && keysToCheck.indexOf(an) === -1) keysToCheck.push(an);
    }

    var diskDetail = null;
    var diskMatchedId = '';
    var liveStateObj = null;
    for (var k = 0; k < keysToCheck.length; k++) {
      var key = keysToCheck[k];
      if (!diskDetail && diskMcpDetailsMap[key]) diskDetail = diskMcpDetailsMap[key];
      if (!diskMatchedId && diskMcpIdSet[key]) diskMatchedId = diskMcpIdSet[key];
      if (!liveStateObj && liveMcpByKey[key]) liveStateObj = liveMcpByKey[key];
    }

    var liveSpec = (liveStateObj && liveStateObj.spec) ? liveStateObj.spec : null;
    var effectiveId = (diskDetail && diskDetail.id) || diskMatchedId || (liveSpec && liveSpec.serverName) || base.id;
    var effectiveNorm = normalizeCatalogueId(effectiveId);

    if (seenMcps[effectiveNorm] || seenMcps[normId]) return null;
    seenMcps[effectiveNorm] = true;
    seenMcps[normId] = true;
    for (var m = 0; m < keysToCheck.length; m++) {
      seenMcps[keysToCheck[m]] = true;
    }

    var isDiskConfigured = Boolean(diskDetail || diskMatchedId);
    var isLivePresent = Boolean(liveStateObj);
    var isInstalled = isDiskConfigured || isLivePresent;
    var viaPlugin = (liveSpec && liveSpec.pluginName) ? String(liveSpec.pluginName) : '';
    var transport = (diskDetail && diskDetail.transport)
      || (liveSpec && liveSpec.serverUrl ? 'remote' : (liveSpec && liveSpec.command ? 'stdio' : ''))
      || base.transport
      || (base.serverUrl ? 'remote' : 'stdio');
    var command = (diskDetail && diskDetail.command) || (liveSpec && liveSpec.command) || base.command || '';
    var templateArgs = Array.isArray(base.args) ? base.args.slice() : [];
    var rawArgs = (diskDetail && Array.isArray(diskDetail.args))
      ? diskDetail.args.slice()
      : ((liveSpec && Array.isArray(liveSpec.args)) ? liveSpec.args.slice() : templateArgs.slice());
    var args = redactMcpArgs(rawArgs, templateArgs, base.variables);
    var serverUrl = (diskDetail && diskDetail.serverUrl) || (liveSpec && liveSpec.serverUrl) || base.serverUrl || '';
    var disabled = Boolean((diskDetail && diskDetail.disabled) || (liveSpec && liveSpec.disabled));
    var liveStatus = liveStateObj ? normalizeMcpStatus(liveStateObj.status) : '';
    var forceDisabled = liveStatus === 'blocked';
    var toolCount = (liveStateObj && Array.isArray(liveStateObj.tools)) ? liveStateObj.tools.length : 0;
    var liveError = (liveStateObj && liveStateObj.error) ? String(liveStateObj.error) : '';
    var hasAuthUrl = Boolean(liveStateObj && liveStateObj.authUrl);
    var hasAuthToken = Boolean(liveStateObj && liveStateObj.hasAuthToken);
    var needsAuth = Boolean(liveStateObj && ((hasAuthUrl && !hasAuthToken) || liveStateObj.needsPluginSignIn));
    if (!needsAuth && base.auth === 'oauth' && isInstalled && !disabled && !hasAuthToken && liveStatus === 'error'
        && /401|unauthori|auth|sign[\s-]?in|oauth|bearer/i.test(liveError)) {
      needsAuth = true;
    }

    var envKeys = (diskDetail && Array.isArray(diskDetail.envKeys)) ? diskDetail.envKeys.slice() : [];
    var headerKeys = (diskDetail && Array.isArray(diskDetail.headerKeys)) ? diskDetail.headerKeys.slice() : [];
    var envConfiguredCount = (diskDetail && typeof diskDetail.envConfiguredCount === 'number') ? diskDetail.envConfiguredCount : envKeys.length;
    var headerConfiguredCount = (diskDetail && typeof diskDetail.headerConfiguredCount === 'number') ? diskDetail.headerConfiguredCount : headerKeys.length;

    var resolvedName = base.name || (diskDetail && diskDetail.name) || (liveStateObj && liveStateObj.serverInfo && liveStateObj.serverInfo.name) || effectiveId;
    var resolvedDescription = base.description || '';
    var explicitCat = isCurated
      ? (base.category || '')
      : (nonGeneralExplicitCategory(diskDetail && diskDetail.category) || nonGeneralExplicitCategory(base.category));
    var detectedCat = detectCatalogueCategory({
      id: effectiveId,
      name: resolvedName,
      category: explicitCat,
      tags: (diskDetail && Array.isArray(diskDetail.tags)) ? diskDetail.tags : undefined,
      command: command,
      args: args,
      serverUrl: serverUrl,
      description: resolvedDescription
    });

    return {
      id: effectiveId,
      catalogueId: base.id,
      name: resolvedName,
      displayName: resolvedName,
      category: detectedCat,
      isPlugin: false,
      isMcp: true,
      isInCatalogue: isCurated,
      isInstalled: isInstalled,
      isDiskConfigured: isDiskConfigured,
      isBuiltin: false,
      transport: transport,
      command: command,
      args: args,
      templateArgs: templateArgs,
      serverUrl: serverUrl,
      auth: base.auth || 'none',
      variables: Array.isArray(base.variables) ? base.variables : [],
      aliases: aliases,
      description: resolvedDescription,
      disabled: disabled,
      forceDisabled: forceDisabled,
      liveStatus: liveStatus,
      toolCount: toolCount,
      liveError: liveError,
      needsAuth: needsAuth,
      hasAuthToken: hasAuthToken,
      viaPlugin: viaPlugin,
      envKeys: envKeys,
      headerKeys: headerKeys,
      envConfiguredCount: envConfiguredCount,
      headerConfiguredCount: headerConfiguredCount
    };
  }

  CATALOGUE_MCPS.forEach(function (item) {
    var entry = resolveMcpEntry(item, true);
    if (entry) mergedMcps.push(entry);
  });

  disk.mcpDetails.forEach(function (d) {
    if (!d || !d.id) return;
    var entry = resolveMcpEntry({
      id: d.id,
      name: d.name || d.id,
      transport: d.transport || (d.serverUrl ? 'remote' : 'stdio'),
      command: d.command || '',
      args: Array.isArray(d.args) ? d.args : [],
      serverUrl: d.serverUrl || '',
      category: d.category || ''
    }, false);
    if (entry) mergedMcps.push(entry);
  });

  disk.mcpServers.forEach(function (id) {
    if (!id) return;
    var entry = resolveMcpEntry({ id: id, name: id }, false);
    if (entry) mergedMcps.push(entry);
  });

  liveMcpStatesCache.forEach(function (st) {
    if (!st || !st.spec || !st.spec.serverName) return;
    var entry = resolveMcpEntry({
      id: st.spec.serverName,
      name: (st.serverInfo && st.serverInfo.name) || st.spec.originalServerName || st.spec.serverName,
      transport: st.spec.serverUrl ? 'remote' : 'stdio',
      command: st.spec.command || '',
      args: Array.isArray(st.spec.args) ? st.spec.args : [],
      serverUrl: st.spec.serverUrl || ''
    }, false);
    if (entry) mergedMcps.push(entry);
  });

  var installedPlugins = mergedPlugins.filter(function (p) { return p.isInstalled; });
  var installedSkills = mergedSkills.filter(function (s) { return s.isInstalled; });
  var installedMcps = mergedMcps.filter(function (m) { return m.isInstalled; });

  return {
    plugins: mergedPlugins,
    skills: mergedSkills,
    mcps: mergedMcps,
    installedPlugins: installedPlugins,
    installedSkills: installedSkills,
    installedMcps: installedMcps,
    processingIds: processingIds,
    hasLiveStore: Boolean(store),
    hasLiveMcpStates: liveMcpStatesFetched,
    counts: {
      installedPlugins: installedPlugins.length,
      installedSkills: installedSkills.length,
      installedMcps: installedMcps.length,
      totalInstalled: installedPlugins.length + installedSkills.length + installedMcps.length
    }
  };
}

function installCatalogueItemViaBridge(item) {
  try {
    if (!item || typeof item !== 'object') {
      return { ok: false, error: 'Invalid catalogue item.' };
    }
    var itemId = String(item.id || '').trim();
    if (!itemId || itemId === '.' || itemId === '..' || itemId.indexOf('..') !== -1
        || /[\u0000-\u001f\u007f/\\]/.test(itemId) || !/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(itemId)) {
      return { ok: false, error: 'Invalid catalogue item identifier.' };
    }
    if (item.repoUrl) {
      var check = validateCatalogueRepoUrl(String(item.repoUrl), item.subPath || '');
      if (!check.ok) {
        return { ok: false, error: check.error || 'Invalid catalogue repository URL.' };
      }
    } else if (item.subPath) {
      var subCheck = validateCatalogueSubPath(item.subPath);
      if (!subCheck.ok) {
        return { ok: false, error: subCheck.error || 'Invalid catalogue subpath.' };
      }
    }
    if (window.Android && typeof window.Android.installCatalogueItem === 'function') {
      var raw = window.Android.installCatalogueItem(getCatalogueBridgeToken(), JSON.stringify(item));
      return JSON.parse(raw || '{}');
    }
    return { ok: false, error: 'Android Catalogue bridge is unavailable' };
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : e) };
  }
}

function installMcpViaBridge(spec) {
  try {
    var check = validateCatalogueMcpConfig(spec);
    if (!check.ok) {
      return { ok: false, error: check.error || 'Invalid MCP configuration.' };
    }
    if (window.Android && typeof window.Android.installCatalogueItem === 'function') {
      var raw = window.Android.installCatalogueItem(getCatalogueBridgeToken(), JSON.stringify(check.payload));
      return JSON.parse(raw || '{}');
    }
    return { ok: false, error: 'Android Catalogue bridge is unavailable' };
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : e) };
  }
}

function toggleMcpViaBridge(id, enabled) {
  try {
    var idCheck = validateCatalogueMcpId(id);
    if (!idCheck.ok) {
      return { ok: false, error: idCheck.error };
    }
    if (window.Android && typeof window.Android.installCatalogueItem === 'function') {
      var body = {
        kind: 'mcp',
        mcpAction: 'toggle',
        id: idCheck.id,
        enabled: Boolean(enabled)
      };
      var raw = window.Android.installCatalogueItem(getCatalogueBridgeToken(), JSON.stringify(body));
      return JSON.parse(raw || '{}');
    }
    return { ok: false, error: 'Android Catalogue bridge is unavailable' };
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : e) };
  }
}

function uninstallMcpViaBridge(id) {
  try {
    var idCheck = validateCatalogueMcpId(id);
    if (!idCheck.ok) {
      return { ok: false, error: idCheck.error };
    }
    if (window.Android && typeof window.Android.installCatalogueItem === 'function') {
      var body = {
        kind: 'mcp',
        mcpAction: 'uninstall',
        id: idCheck.id
      };
      var raw = window.Android.installCatalogueItem(getCatalogueBridgeToken(), JSON.stringify(body));
      return JSON.parse(raw || '{}');
    }
    return { ok: false, error: 'Android Catalogue bridge is unavailable' };
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : e) };
  }
}

function uninstallCatalogueItemViaBridge(id, isPlugin) {
  try {
    if (window.Android && typeof window.Android.uninstallCatalogueItem === 'function') {
      var raw = window.Android.uninstallCatalogueItem(getCatalogueBridgeToken(), String(id || ''), Boolean(isPlugin));
      return JSON.parse(raw || '{}');
    }
    return { ok: false, error: 'Android Catalogue bridge is unavailable' };
  } catch (e) {
    return { ok: false, error: String(e && e.message ? e.message : e) };
  }
}

function restartCoreViaBridge() {
  try {
    if (window.Android && typeof window.Android.restartCoreForCatalogue === 'function') {
      return Boolean(window.Android.restartCoreForCatalogue(getCatalogueBridgeToken()));
    }
  } catch (_) {}
  return false;
}
