---
description: Paragrav pre-push verification rules to keep GitHub Actions CI green.
---

# Paragrav CI Safety Rules

Always follow these checks before committing and pushing changes to `main` so `Build and Release Paragrav` (`build-and-release.yml`) and `Deploy GitHub Pages` (`pages.yml`) stay green.

## 1. Change-Specific Verification

Only push after running the checks matching the areas you touched:

### A. Android / Kotlin Bridge & Host (`app/`)
- **Rule:** Whenever you add, remove, or rename any `@JavascriptInterface` method in:
  - `app/src/main/kotlin/com/paragrav/bridge/AndroidBridge.kt`
  - `app/src/main/kotlin/com/paragrav/remote/RemoteWorkspaceBridge.kt`
  - `app/src/main/kotlin/com/paragrav/ui/splash/SplashRetryBridge.kt`
  you **must** update `app/src/test/kotlin/.../AndroidBridgeSecurityTest.kt` to match the exact method count/contract in the same commit.
- **Verify:**
  ```bash
  gradle :app:testStandardDebugUnitTest --stacktrace
  ```

### B. WebView Bundles, Theme Patches & CSS (`web/`, `go/internal/webpatch/`)
- **Rules:**
  - Never introduce `:has(` selectors in `web/jetbox.css`, `web/src/patches/`, or `site/styles.css` (breaks CI CSS invariant check and older Chromium).
  - Keep theme runtime invariants intact — in particular, `applyHostUpdate` and boot hydration must **never** echo theme/accent changes back to the native bridge.
  - Rebuild generated WebView bundles after editing `web/src/`:
    ```bash
    (cd go && go run ./cmd/agy-build web build)
    ```
- **Verify:**
  ```bash
  node --check app/src/main/assets/remote/byok-proxy.mjs
  find web/generated -name '*.js' -exec node --check {} +
  (cd go && go vet ./... && go test -count=1 ./...)
  ```

### C. Go Platform (`go/`) & Unified Gate
- **Verify:**
  ```bash
  (cd go && go vet ./... && go test -count=1 ./...)
  (cd go && go run ./cmd/agy-test)
  ```

### D. Desktop Go (`desktop/`)
- **Verify:**
  ```bash
  (cd desktop && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./... && go test -count=1 ./...)
  ```

### E. Rust Workspace (`rust/`)
- **Verify:**
  ```bash
  cargo test --manifest-path rust/Cargo.toml --workspace
  ```

### F. Static Site (`site/`)
- **Verify:**
  ```bash
  node --check site/app.js
  ! grep -n ':has(' site/styles.css
  ```

## 2. Commit & Push Hygiene
- **Don't skip failing tests or weaken assertions** to make CI pass; fix the regression or deliberately update the contract test in the same commit with a clear reason.
- **Auto-sync metadata awareness:** Pushes touching `config/app.env`, `config/upstream.lock.json`, `RELEASE_NOTES.md`, or bridge files trigger `sync-meta.yml`, which may push a `chore(sync): ... [skip ci]` commit to `main`. Run `git pull --rebase` before your next push.
- **Batch related commits before pushing:** Rapid back-to-back pushes cancel in-flight `Build and Release Paragrav` runs.
