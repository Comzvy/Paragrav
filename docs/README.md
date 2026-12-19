# Documentation

Reference documentation for **Paragrav** (Android ARM64 & Windows 11 Desktop). See the root [`README.md`](../README.md) for a quick overview, platform comparison, ports, and build commands.

| Document | Contents |
| :--- | :--- |
| [`usage.md`](usage.md) | Install & first launch (Android + Windows 11 Desktop), BYOK & Hybrid Orchestrator, Local AI (Android LiteRT-LM/GGUF & Windows CUDA/Vulkan/CPU/Ollama), Themes & UX (touch gestures + desktop shortcuts/tray), Multi-Account OAuth, Remote Control, Catalogue (Plugins/Skills/MCP), Android CLI (`pkg`, `agy-daemon`, `agy-upgrade`, Shizuku), and troubleshooting |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | System topology, loopback port contract (`45257..45272`), security invariants, Android host contracts, Windows 11 Desktop architecture & 103-method bridge, native runtime & tooling contracts, `web/` asset accounting, and build/verification matrix |
| [`../README.md`](../README.md) | Concise project overview, Android vs. Windows 11 Desktop platform matrix, Obtainium & Desktop auto-updates, features, ports/security, and build/test quickstart |
| [`../obtainium.json`](../obtainium.json) | Ready-to-import Obtainium app configuration for automatic Paragrav Android APK updates directly from GitHub Releases |
| [`../rust/README.md`](../rust/README.md) | Native engine workspace crates, ARMv8.0-A ELF hygiene, and build/test commands |
| [`../RELEASE_NOTES.md`](../RELEASE_NOTES.md) | Release changelog, v1.0.0 Android + Windows 11 Desktop summary, and upgrade notes |
| [`../.github/SECURITY.md`](../.github/SECURITY.md) | Vulnerability reporting, security model, RSA-4096 APK signing key, SLSA provenance, and core transport policy |
| [`../.github/CONTRIBUTING.md`](../.github/CONTRIBUTING.md) | Local test/build setup, architectural & UX invariants, and pull request guidelines |
| [`../.github/CODE_OF_CONDUCT.md`](../.github/CODE_OF_CONDUCT.md) | Community code of conduct |
