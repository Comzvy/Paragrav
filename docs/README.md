# Documentation

Reference documentation and repository map for **Paragrav** (Android ARM64 & Windows 11 Desktop). See the root [`README.md`](../README.md) for downloads, quick start, highlights, and build commands.

## Docs Index

| Document | Contents |
| :--- | :--- |
| [`../README.md`](../README.md) | Concise overview, downloads & auto-updates (In-App, Obtainium, Windows Desktop), highlights, quick start, architecture summary, and build commands |
| [`usage.md`](usage.md) | Install & first launch (Android + Windows 11 Desktop), BYOK & Hybrid Orchestrator, Local AI (Android LiteRT-LM/GGUF & Windows CUDA/Vulkan/CPU/Ollama), Themes & UX (touch gestures + desktop shortcuts/tray), Multi-Account OAuth, Remote Control, Catalogue (Plugins/Skills/MCP), Android CLI (`pkg`, `agy-daemon`, `agy-upgrade`, Shizuku), and troubleshooting |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | System topology, loopback port contract (`45257..45272`), security invariants, Android host contracts, Windows 11 Desktop architecture & HTTP bridge, native runtime & tooling contracts, `web/` asset accounting, and build/verification matrix |
| [`../rust/README.md`](../rust/README.md) | Native engine workspace (9 zero-dependency crates), ARMv8.0-A ELF hygiene, and build/test commands |
| [`../obtainium.json`](../obtainium.json) | Ready-to-import Obtainium app configuration for automatic Paragrav Android APK updates directly from GitHub Releases |
| [`../site/index.html`](../site/index.html) | Static project website for GitHub Pages (`https://comzvy.github.io/Paragrav/`), deployed via [`.github/workflows/pages.yml`](../.github/workflows/pages.yml) |
| [`../RELEASE_NOTES.md`](../RELEASE_NOTES.md) | Release changelog, `v1.0.0` Android + Windows 11 Desktop summary, and upgrade notes |
| [`../.github/SECURITY.md`](../.github/SECURITY.md) | Vulnerability reporting, security model, RSA-4096 APK signing key, SLSA provenance, and core transport policy |
| [`../.github/CONTRIBUTING.md`](../.github/CONTRIBUTING.md) | Local test/build setup, architectural & UX invariants, and pull request guidelines |
| [`../.github/CODE_OF_CONDUCT.md`](../.github/CODE_OF_CONDUCT.md) | Community code of conduct |

## Repository Map

| Directory | Purpose |
| :--- | :--- |
| [`../app/`](../app/) | Android Kotlin/JNI host (`com.paragrav`, `minSdk 24` / `targetSdk 28`, zero AndroidX/Compose bloat) |
| [`../desktop/`](../desktop/) | Windows 11 x64 native Go + Win32 / Edge WebView2 host (`paragrav-desktop.exe`) |
| [`../rust/`](../rust/) | Zero-dependency ARMv8.0-A Rust workspace (`agy-daemon`, `agy-patcher`, `agy-core-kit`, `libagy_native`, `liblse-compat`, etc.) |
| [`../go/`](../go/) | Zero-dependency Go platform CLIs (`agy-build`, `agy-pkg`, `agy-env`, `agy-bus`, `agy-runner`, `agy-byok-proxy`, `agy-test`) and shared `pkg/byok` |
| [`../web/`](../web/) | Shared workbench UI, Paragrav Light/Dark/System & custom themes, modular patches, and 30 locales |
| [`../modules/`](../modules/) | Core glibc runtime, CA bundle, seed configs, specs, and POSIX shims for Android |
| [`../env/`](../env/) | Android Bionic `$PREFIX` bootstrap, seed packages, and overlay scripts |
| [`../config/`](../config/) | Single source of truth (`app.env`, `upstream.lock.json`, `AGENTS.md`) |
| [`../site/`](../site/) | Zero-framework static project website for GitHub Pages (`https://comzvy.github.io/Paragrav/`) |
| [`../.github/`](../.github/) | CI/CD release, GitHub Pages & upstream-watch workflows, issue/PR templates, funding, security, and contributing guides |
