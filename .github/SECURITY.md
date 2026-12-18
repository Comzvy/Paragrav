# Security Policy

## Supported Versions

Security fixes are applied to the latest Paragrav `v1.0.x` release line (Android ARM64 & Windows 11 Desktop, bundled/targeted with upstream `language_server` `v2.42.0`):

| Version | Platforms | Upstream Core | Supported |
| :--- | :--- | :--- | :--- |
| `v1.0.x` (Paragrav) | Android (ARM64) & Windows 11 Desktop (x64) | `v2.42.0` | Yes |
| Pre-Paragrav legacy releases | Android | `<= v2.41.1` | No |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities privately through [GitHub Security Advisories](https://github.com/Comzvy/Paragrav/security/advisories/new). Include:
- Affected platform (Android or Windows 11 Desktop), component, and version (`config/app.env` / APK or `paragrav-desktop.exe --version`)
- Reproduction steps or proof of concept
- Potential impact and any suggested mitigation

Reports are acknowledged as soon as possible, and validated issues are fixed prior to coordinated disclosure in release notes.

## Security Architecture Summary

See [README](../README.md#local-ports--security) and [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md#22-non-negotiable-security--platform-invariants) for loopback isolation, constant-time token-gated bridges (Android `window.Android`/`window.AgyRemoteBridge`, Windows Desktop 103-method HTTP bridge, `logs/gateway.token`), `0600` / Windows owner-ACL isolated credential vaults, `AppFileProvider` path denylist, SSRF guards, WebView2 navigation guards, opt-in LAN Remote Host token/cookie auth, Windows Job Object teardown, and supply-chain controls.

<a id="apk-signing--provenance-v2383"></a>
## APK Signing & Provenance

Official Paragrav Android release APKs (`v1.0.0+`, plus historical `v2.38.3+` releases) published via GitHub Actions are signed (APK Signature Scheme v2 + v3 only; v1 JAR signing disabled) using a dedicated RSA-4096 production release keystore stored exclusively in GitHub Actions Secrets (`tools/debug.keystore` is restricted to local development and automated tests only):

- **Signer DN:** `CN=Antigravity Android Release, O=Comzvy, C=ID`
- **Certificate SHA-256:** `BF:13:2F:22:4D:F8:4F:3A:F6:DA:BB:CA:E5:FF:A8:73:0E:AC:FE:55:37:95:4F:41:F6:FC:A1:41:13:7E:A0:04` (`bf132f224df84f3af6dabbcae5ffa8730eacfe5537954f41f6fca141137ea004`)
- **Verify Signature:** `apksigner verify --verbose --print-certs paragrav-vX.Y.Z-arm64.apk`
- **Verify SLSA Provenance:** `gh attestation verify paragrav-vX.Y.Z-arm64.apk --repo Comzvy/Paragrav`

> **Loopback Core Transport & Bundled TLS Certificate (`agy_core_cert.pem`):** Starting in upstream `language_server` `v2.42.0`, Google replaced its static embedded localhost certificate with an ephemeral per-boot self-signed certificate while serving the identical ConnectRPC + `/connect-websocket` mux on `--http_server_port`. Paragrav binds `language_server` on loopback `http://127.0.0.1:<port>` (a W3C/Chromium Secure Context), gated by a per-boot random CSRF token (`ANTIGRAVITY_SERVER_CSRF_TOKEN`), 256-bit `hubAuthSecret`, and exact loopback `Origin` checks. `app/src/main/res/raw/agy_core_cert.pem` (`notAfter: 2027-03-26`) contains only a public certificate (no private key exists in this repository) and is retained for legacy TLS pin helper tests.

## Out of Scope

- **Upstream Proprietary Components:** Vulnerabilities inside Google's upstream `language_server` binary or upstream workbench web bundle (`web/main.js`) should be reported directly to Google.
- **User-Authorized Shizuku (`rish`, Android):** When the user explicitly starts and authorizes [Shizuku](https://shizuku.rikka.app/), `rish` intentionally provides `uid=2000` ADB shell access within the user's device boundary.
