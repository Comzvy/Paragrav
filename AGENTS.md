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

### G. Upstream Lock, Generated Files & UI Smoke (`config/`, `modules/core/spec/`, `web/generated/`)
- **Rules:**
  - Never hand-edit generated files (`web/generated/*`, `site/release-meta.json`); regenerate them via `agy-build web build` or `(cd go && go run ./cmd/agy-sync-meta)`.
  - Don't hand-edit `config/upstream.lock.json` or `modules/core/spec/checksums.json` without verifying against the lock check.
  - `upstream-watch.yml` stops at a ready Pull Request that shows the old and new core version and hashes. A person reviews that PR, merges it, and then publishes a pre-release or stable release. Test the APK on a physical Android device before promoting a release to `latest`.
- **Verify:**
  ```bash
  (cd go && go run ./cmd/agy-build upstream check)
  # Optional when Chromium is available and Web UI patches change significantly:
  node .github/scripts/ui_smoke_check.mjs web /tmp/ui-smoke-out
  ```

### H. APK Variant Parity, TLS Cert, BYOK Proxy & ARMv8.0-A Baseline
- **APK Release Variant:** Only `paragrav.apk` (`standard`) is built and released (`paragrav-slim.apk` releases have been discontinued). Keep `BuildConfig.SLIM_APK` / core download compatibility intact for users upgrading from older Slim installs.
- **Bundled TLS Cert (`app/src/main/res/raw/agy_core_cert.pem`):** CI fails if it expires within 30 days. Verify after any cert change:
  ```bash
  openssl x509 -in app/src/main/res/raw/agy_core_cert.pem -noout -checkend $((30 * 86400))
  ```
- **BYOK Proxy:** After modifying `go/cmd/agy-byok-proxy` or `app/src/main/assets/remote/byok-proxy.mjs`, run `node --check` and confirm the local health endpoint returns `{"ok": true}`.
- **Native Compatibility:** Keep Rust/Go targets on the **ARMv8.0-A** baseline (`-lse` / `GOARM64=v8.0`) so older ARM64 devices don't crash.

## 2. Commit, Push & Release Hygiene
- **Don't skip failing tests or weaken assertions** to make CI pass; fix the regression or deliberately update the contract test in the same commit with a clear reason.
- **Never commit secrets or signing material** (`.keystore`, `.jks`, tokens, credentials), and never overwrite an already published release tag.
- **Auto-sync metadata awareness:** Pushes touching `config/app.env`, `config/upstream.lock.json`, `RELEASE_NOTES.md`, or bridge files trigger `sync-meta.yml`, which may push a `chore(sync): ... [skip ci]` commit to `main`. Run `git pull --rebase` before your next push.
- **Batch related commits before pushing:** Rapid back-to-back pushes cancel in-flight `Build and Release Paragrav` runs.
- **Single active pre-release on GitHub:** Keep only **one** published pre-release at a time so GitHub Releases does not accumulate old `rc` builds (e.g. when `v1.1.5-rc.2` is published, it replaces `v1.1.5-rc.1`). `build-and-release.yml` enforces this automatically after a new non-draft pre-release is published by deleting all older published pre-releases and their tags (`--cleanup-tag`). Stable releases and drafts are never deleted. Always keep each pre-release's changelog section (`## vX.Y.Z-rc.N`) in `RELEASE_NOTES.md`; `(cd go && go run ./cmd/agy-release-notes ...)` automatically rolls them into a compact collapsed `<details>` block when publishing the stable `vX.Y.Z` release.

