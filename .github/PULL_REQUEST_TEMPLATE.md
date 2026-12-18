## Summary

- What changed and why?

## Related Issue(s)

- Closes # (if applicable)

## Verification

- [ ] `cargo test --manifest-path rust/Cargo.toml --workspace` passed
- [ ] `(cd go && go test ./...)` passed
- [ ] `./gradlew :app:testStandardDebugUnitTest` (or `go run ./cmd/agy-test`) passed
- [ ] Kotlin changes keep `minSdk 24` / `targetSdk 28` compatibility, zero AndroidX/Compose bloat, and zero overloaded `@JavascriptInterface` names
- [ ] Native Rust / Go ARM64 changes target baseline ARMv8.0-A (`-lse` / `GOARM64=v8.0`, 0 LSE atomics) and 16 KiB `PT_LOAD` alignment
- [ ] Theme / WebView CSS changes preserve Gemini 2026 Light/Dark/System + custom theme parity, zero `:has()` selectors in hand-written CSS, and smooth 1:1 touch gestures
- [ ] Relevant docs (`docs/ARCHITECTURE.md`, `docs/usage.md`) updated if interfaces or flags changed
