# Security Policy

## Supported Versions

Security fixes are applied to the latest Paragrav `v1.0.x` release line (bundled with upstream `language_server` `v2.42.0`):

| Version | Upstream Core | Supported |
| :--- | :--- | :--- |
| `v1.0.x` (Paragrav) | `v2.42.0` | Yes |
| Pre-Paragrav legacy releases | `<= v2.41.1` | No |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities privately through [GitHub Security Advisories](https://github.com/Comzvy/Paragrav/security/advisories/new). Include:
- Affected component and app version (`config/app.env` / APK version)
- Reproduction steps or proof of concept
- Potential impact and any suggested mitigation

Reports are acknowledged as soon as possible, and validated issues are fixed prior to coordinated disclosure in release notes.

## Security Architecture Summary

See [README](../README.md#local-ports--security-invariants) and [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md) for loopback isolation, authenticated bridges (`window.Android`, `window.AgyRemoteBridge`, `logs/gateway.token`), local `0600` credential vaults, `AppFileProvider` path denylist, SSRF guards, and supply-chain controls.

<a id="apk-signing--provenance-v2383"></a>
## APK Signing & Provenance

Official Paragrav release APKs (`v1.0.0+`, plus historical `v2.38.3+` releases) published via GitHub Actions are signed (APK Signature Scheme v2 + v3 only; v1 JAR signing disabled) using a dedicated RSA-4096 production release keystore stored exclusively in GitHub Actions Secrets (`tools/debug.keystore` is restricted to local development and automated tests only):

- **Signer DN:** `CN=Antigravity Android Release, O=Comzvy, C=ID`
- **Certificate SHA-256:** `BF:13:2F:22:4D:F8:4F:3A:F6:DA:BB:CA:E5:FF:A8:73:0E:AC:FE:55:37:95:4F:41:F6:FC:A1:41:13:7E:A0:04` (`bf132f224df84f3af6dabbcae5ffa8730eacfe5537954f41f6fca141137ea004`)
- **Verify Signature:** `apksigner verify --verbose --print-certs paragrav-vX.Y.Z-arm64.apk`
- **Verify SLSA Provenance:** `gh attestation verify paragrav-vX.Y.Z-arm64.apk --repo Comzvy/Paragrav`

> **Bundled Core Loopback TLS Certificate (`agy_core_cert.pem`):** `app/src/main/res/raw/agy_core_cert.pem` (`notAfter: 2027-03-26`) is the public certificate matching the TLS certificate embedded inside Google's upstream `language_server` binary. No private key exists in this repository; it must be updated in sync when upstream Google rotates the certificate in a newer `language_server` release (monitored automatically by CI: warning at `<60` days, failure at `<30` days).

## Out of Scope

- **Upstream Proprietary Components:** Vulnerabilities inside Google's upstream `language_server` binary or upstream workbench web bundle (`web/main.js`) should be reported directly to Google.
- **User-Authorized Shizuku (`rish`):** When the user explicitly starts and authorizes [Shizuku](https://shizuku.rikka.app/), `rish` intentionally provides `uid=2000` ADB shell access within the user's device boundary.
