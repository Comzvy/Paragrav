## Summary

- What changed and why?

## Related Issue(s)

- Closes # (if applicable)

## Verification

- [ ] `(cd desktop && go vet ./... && go test ./...)` passed *(if Windows Desktop touched)*
- [ ] `cargo test --manifest-path rust/Cargo.toml --workspace` passed *(if `rust/` touched)*
- [ ] `(cd go && go vet ./... && go test ./...)` passed *(if `go/` touched)*
- [ ] `gradle :app:testStandardDebugUnitTest` (or `go run ./cmd/agy-test`) passed *(if Android host touched)*
- [ ] Android changes keep `minSdk 24` / `targetSdk 28` compatibility, zero AndroidX/Compose bloat, and zero overloaded `@JavascriptInterface` names
- [ ] Native Android ARM64 binaries target baseline ARMv8.0-A (`-lse` / `GOARM64=v8.0`, 0 LSE atomics) and 16 KiB `PT_LOAD` alignment
- [ ] Theme / WebView CSS changes preserve Paragrav Light/Dark/System + custom theme parity, zero `:has()` selectors in hand-written CSS, smooth Android touch gestures, and stable Windows Desktop ergonomics
- [ ] Relevant docs (`docs/ARCHITECTURE.md`, `docs/usage.md`, `README.md`) updated if interfaces, ports, or flags changed
