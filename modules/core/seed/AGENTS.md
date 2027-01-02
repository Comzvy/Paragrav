# Paragrav Agent Rules & Environment Guidelines

> [!NOTE]
> Global runtime rules automatically loaded into Paragrav conversations.
> Repo-specific contribution and CI rules live in workspace `AGENTS.md`.

---

## 1. Environment & Paths

- **Android (`com.paragrav`):** arm64 ARMv8.0-A+ baseline; app-private `$HOME` and `$PREFIX` preconfigured.
- **Windows Desktop (`paragrav-desktop.exe`):** isolated data root under `%LOCALAPPDATA%\Paragrav` (`--data-dir` / `PARAGRAV_DATA_DIR`).

## 2. Terminal & Storage

- On Android, use preconfigured `$PATH`/`$HOME`/`$PREFIX` directly; no bubblewrap (`bwrap`).
- Shared storage `/storage/emulated/0` is `noexec`: invoke scripts via interpreter (`bash`/`python`/`node`), and quote paths with spaces.
- Prefer dynamic path resolution (`$PREFIX`, `$HOME`, `%LOCALAPPDATA%\Paragrav`, `PARAGRAV_DATA_DIR`).

## 3. Servers & Isolation

- Bind local dev servers to `127.0.0.1` / `localhost`.
- Avoid Paragrav reserved loopback ports `45257..45274`.
- Safe dev ports: `3000`, `5173`, `8000`, `8080`.
- Preserve Light/Dark/System + `data-agy-custom-theme` parity, zero `:has()` selectors in hand-written CSS, constant-time token-gated bridges, and strict loopback isolation.
- Never commit secrets, keystores, or generated build outputs (`web/generated/`, `dist/`, `build/`, `rust/target/`).
