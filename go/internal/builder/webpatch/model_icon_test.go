package webpatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestModelTriggerIconClassification locks in the model-name -> icon mapping in
// web/src/patches/gemini_ui/dom-hooks.js so catalogue models across OpenCode,
// CommandCode, OpenRouter, enterprise cloud, and local runtimes keep a
// dedicated, theme-safe icon instead of falling back to the generic sparkle.
func TestModelTriggerIconClassification(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repoRoot, "web", "src", "patches", "gemini_ui", "dom-hooks.js"))
	if err != nil {
		t.Fatalf("read dom-hooks.js: %v", err)
	}
	src := string(raw)
	start := strings.Index(src, "var MODEL_TRIGGER_ICON_SVGS")
	end := strings.Index(src, "function syncModelTriggerIcons")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("dom-hooks.js: MODEL_TRIGGER_ICON_SVGS block not found")
	}
	snippet := src[start:end]
	if strings.Contains(snippet, ":has(") {
		t.Fatal("model icon snippet must not use :has()")
	}
	if strings.Contains(strings.ToLower(snippet), "#ffffff") || strings.Contains(strings.ToLower(snippet), "#fff\"") {
		t.Fatal("model icon SVGs must use currentColor / fill-rule cutouts instead of hardcoded white fills")
	}
	// Every classifier kind must have a matching SVG entry.
	for _, kind := range []string{
		"hybrid", "orchestrator", "gemini", "claude", "openai", "deepseek", "groq",
		"xai", "openrouter", "mistral", "opencode", "qwen", "llama", "glm", "kimi",
		"perplexity", "cohere", "nvidia", "minimax", "muse", "tencent", "mimo",
		"commandcode", "bigpickle", "flint", "iceman",
		"amazon", "microsoft", "bytedance", "baidu", "zeroone", "stepfun",
		"baichuan", "internlm", "ibm", "ai21", "nous", "allenai", "reka",
		"falcon", "upstage", "snowflake", "databricks", "liquid", "inflection",
		"apple", "sarvam", "sakana", "dolphin", "longcat", "kwai", "sensenova",
		"arcee", "inception", "writer", "spark", "cogito", "prime",
		"cerebras", "together", "fireworks", "sambanova", "deepinfra",
		"siliconflow", "cloudflare", "litellm", "vllm", "lmstudio",
		"huggingface", "ollama", "novita", "nebius", "chutes", "hyperbolic",
		"local", "api_key", "default",
	} {
		if !strings.Contains(snippet, "  "+kind+":") {
			t.Fatalf("MODEL_TRIGGER_ICON_SVGS missing kind %q", kind)
		}
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	script := snippet + `
const cases = {
  // Core & Antigravity
  "Hybrid Orchestrator": "hybrid", "Gemini Pro -> DeepSeek": "hybrid",
  "Orchestrator (Neon)": "orchestrator",
  "Gemini 3.5 Flash": "gemini", "Gemma 4 E2B (LiteRT NPU)": "gemini",
  "Gemma 3 4B (Local)": "gemini", "Gemini Helium (High)": "gemini",
  "Imagen 3": "gemini", "Veo 2": "gemini", "PaLM 2": "gemini",
  "Claude Sonnet 5.5": "claude", "Claude 4 (Amazon Bedrock)": "claude",
  "GPT-6.2 Sol": "openai", "GPT-4o (Azure)": "openai", "OpenAI o4-mini": "openai",
  "o3-mini": "openai", "Whisper Large": "openai", "DALL-E 3": "openai",
  // OpenCode free tier & CommandCode live
  "Muse Ember 1.1 Free": "muse", "muse-ember-1.1-free": "muse", "Muse Spark 1.1": "muse",
  "Hy4 Flash Free": "tencent", "hy4-flash-free": "tencent", "Tencent Hy4.1 Flash": "tencent",
  "Hunyuan Turbo": "tencent", "HY 3": "tencent", "hy-2": "tencent",
  "MiMo V2.6 Flash Free": "mimo", "mimo-v2.6-flash-free": "mimo", "Xiaomi MiMo": "mimo",
  "Big Pickle": "bigpickle", "big-pickle": "bigpickle",
  "Flint V1.1 Free": "flint", "flint-v1.1-free": "flint",
  "Iceman Free": "iceman", "iceman-free": "iceman",
  "CommandCode Account": "commandcode", "commandcode": "commandcode", "Command Code": "commandcode",
  // Existing families
  "DeepSeek V4.1 Flash": "deepseek", "DeepSeek R1 Distill Llama 70B": "deepseek",
  "GLM-5.3 Flash": "glm", "z-ai/glm-5.3-flash": "glm", "Z.ai AutoGLM": "glm",
  "Kimi K3.1 Pro": "kimi", "moonshotai/Kimi-K3.1-Pro": "kimi",
  "Qwen3 4B": "qwen", "Qwen3 4B (Ollama)": "qwen", "Tongyi Qianwen": "qwen",
  "Llama 3.3 70B": "llama", "Meta Llama 4 Maverick": "llama", "Llama 3.2 (llama.cpp)": "llama", "Llama 3.2 (Ollama)": "llama",
  "OpenAI": "openai", "Azure OpenAI GPT-4.1": "openai",
  "Mistral Large": "mistral", "Codestral": "mistral", "Magistral Small": "mistral",
  "Grok 3 Mini": "xai", "x.ai/grok-4": "xai",
  "Perplexity Sonar Pro": "perplexity",
  "Cohere Command A": "cohere", "Aya Expanse 32B": "cohere",
  "Nemotron 3.5 Super VL Free": "nvidia", "NVIDIA NeMo": "nvidia",
  "MiniMax M1": "minimax", "Hailuo AI": "minimax", "abab6.5-chat": "minimax",
  // Newly added model families & labs
  "Amazon Nova Pro": "amazon", "amazon/nova-lite-v1": "amazon", "AWS Bedrock": "amazon", "Titan Text Express": "amazon",
  "Microsoft Phi-4": "microsoft", "phi-3-mini": "microsoft", "Azure OpenAI": "microsoft", "WizardLM-2": "microsoft",
  "ByteDance Seed 1.6": "bytedance", "Doubao Pro 32k": "bytedance", "seed-oss-36b": "bytedance", "Volcengine": "bytedance",
  "Baidu ERNIE 4.5": "baidu", "Qianfan": "baidu", "Wenxin": "baidu",
  "01.AI Yi-Lightning": "zeroone", "yi-1.5-34b-chat": "zeroone", "Yi-Coder-9B": "zeroone",
  "StepFun Step-2": "stepfun", "step-1-8k": "stepfun",
  "Baichuan 4": "baichuan",
  "InternLM3-8B": "internlm", "InternVL 2.5": "internlm",
  "SenseNova 5.5": "sensenova", "SenseTime": "sensenova",
  "iFlytek SparkDesk": "spark",
  "Meituan LongCat": "longcat",
  "Kling AI": "kwai", "Kwai KAT-Coder": "kwai",
  "IBM Granite 3.2": "ibm",
  "AI21 Jamba 1.5 Large": "ai21", "Jurassic-2": "ai21",
  "Nous Hermes 3": "nous", "NousResearch DeepHermes": "nous",
  "Dolphin 3.0 R1": "dolphin",
  "AllenAI OLMo 2": "allenai", "Molmo 7B": "allenai", "Tulu 3": "allenai",
  "Reka Flash 3": "reka",
  "Falcon 3 10B": "falcon", "falcon-mamba": "falcon",
  "Upstage Solar Pro": "upstage", "solar-mini": "upstage",
  "Snowflake Arctic": "snowflake",
  "Databricks DBRX": "databricks",
  "Liquid AI LFM-40B": "liquid", "lfm2-1.2b": "liquid",
  "Inflection Pi-2.5": "inflection", "Inflection 3": "inflection",
  "Apple Intelligence": "apple", "apple/OpenELM-3B": "apple",
  "Sarvam M": "sarvam",
  "Sakana AI": "sakana",
  "Arcee Virtuoso": "arcee",
  "Inception Mercury Coder": "inception", "mercury-edit": "inception",
  "Writer Palmyra X4": "writer",
  "DeepCogito": "cogito",
  "Prime Intellect-2": "prime",
  // Inference platforms, gateways & runtimes
  "Cerebras": "cerebras",
  "Together AI": "together", "together.ai": "together",
  "Fireworks AI": "fireworks",
  "SambaNova": "sambanova",
  "DeepInfra": "deepinfra",
  "SiliconFlow": "siliconflow",
  "Cloudflare Workers AI": "cloudflare",
  "LiteLLM Proxy": "litellm",
  "vLLM Server": "vllm",
  "LM Studio": "lmstudio",
  "Hugging Face": "huggingface",
  "Ollama": "ollama",
  "Novita AI": "novita",
  "Nebius AI": "nebius",
  "Chutes": "chutes",
  "Hyperbolic": "hyperbolic",
  "my-model (llama.cpp)": "local", "Local GGUF": "local",
  "Groq Cloud": "groq", "OpenRouter": "openrouter", "OpenCode": "opencode",
  "Custom API Key": "api_key",
  // False-positive guards
  "physics hy model": "default",
  "Physiology": "default",
  "Solarized Dark": "default",
  "Randomization Seed": "default",
  "metadata store": "default",
  "innovation lab": "default",
  "renovation plan": "default",
  "Falcon MCP server URL": "default",
  "Step Type": "default",
  "work together": "default",
  "liquid glass": "default",
  "titanic": "default"
};
let fails = [];
for (const [k, w] of Object.entries(cases)) {
  const g = classifyModelTriggerIcon(k, null);
  if (g !== w) fails.push(k + ": got " + g + " want " + w);
  if (!MODEL_TRIGGER_ICON_SVGS[g]) fails.push(k + ": no svg for " + g);
}
for (const k of Object.keys(MODEL_TRIGGER_ICON_SVGS)) {
  const svg = String(MODEL_TRIGGER_ICON_SVGS[k]);
  if (!svg.includes("<svg") || !svg.includes("viewBox=\"0 0 24 24\"")) fails.push("bad svg " + k);
}
if (fails.length) { console.error(fails.join("\n")); process.exit(1); }
console.log("model icon classification OK (" + Object.keys(cases).length + " cases, " + Object.keys(MODEL_TRIGGER_ICON_SVGS).length + " kinds)");
`
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "model_icon_check.js")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, scriptPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("model icon classification failed: %v\n%s", err, string(out))
	}
}
