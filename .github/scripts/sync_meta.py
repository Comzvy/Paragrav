#!/usr/bin/env python3
"""Single-source-of-truth metadata synchronizer for Paragrav.

Reads authoritative versions and bridge method counts from the codebase and
updates generated/derived metadata in:
  - site/index.html
  - site/release-meta.json
  - docs/ARCHITECTURE.md

Usage:
  python3 .github/scripts/sync_meta.py          # Update files in place
  python3 .github/scripts/sync_meta.py --check  # Fail if any file is out of sync
"""

from __future__ import annotations

import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]


def parse_env_file(path: pathlib.Path) -> dict[str, str]:
    env: dict[str, str] = {}
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        env[k.strip()] = v.strip()
    return env


def count_js_interfaces(path: pathlib.Path) -> int:
    if not path.exists():
        return 0
    return len(re.findall(r"^\s*@JavascriptInterface\b", path.read_text(encoding="utf-8"), re.MULTILINE))


def clean_md(s: str) -> str:
    s = re.sub(r"`([^`]+)`", r"\1", s.strip())
    s = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", s)
    s = re.sub(r"\*\*([^*]+)\*\*", r"\1", s)
    s = re.sub(r"\*([^*]+)\*", r"\1", s)
    return re.sub(r"\s+", " ", s).strip()


def extract_highlights(rn_path: pathlib.Path, limit: int = 6) -> list[str]:
    if not rn_path.exists():
        return []
    highlights: list[str] = []
    in_latest = False
    lines = rn_path.read_text(encoding="utf-8").splitlines()
    i = 0
    while i < len(lines) and len(highlights) < limit:
        raw = lines[i]
        s = raw.strip()
        if s.startswith("## "):
            if in_latest:
                break
            in_latest = True
            i += 1
            continue
        if in_latest and raw.startswith("- "):
            head = clean_md(raw[2:])
            if head.endswith(":") and i + 1 < len(lines) and re.match(r"^\s+[-*]\s+", lines[i + 1]):
                detail = clean_md(re.sub(r"^\s+[-*]\s+", "", lines[i + 1]))
                if detail:
                    head = f"{head} {detail}"
                while i + 1 < len(lines) and re.match(r"^\s+[-*]\s+", lines[i + 1]):
                    i += 1
            if head:
                highlights.append(head.rstrip(": "))
        i += 1
    return highlights


def update_file(path: pathlib.Path, new_text: str, check_only: bool, changed: list[str]) -> None:
    old_text = path.read_text(encoding="utf-8") if path.exists() else None
    if old_text == new_text:
        return
    rel = str(path.relative_to(ROOT))
    changed.append(rel)
    if not check_only:
        path.write_text(new_text, encoding="utf-8")


def main() -> int:
    check_only = "--check" in sys.argv[1:]

    env = parse_env_file(ROOT / "config/app.env")
    lock = json.loads((ROOT / "config/upstream.lock.json").read_text(encoding="utf-8"))

    app_ver = env.get("APP_VERSION_NAME", "").lstrip("v")
    version_code = env.get("APP_VERSION_CODE", "")
    core_ver = env.get("CORE_VERSION", lock.get("core_version", "")).lstrip("v")
    build_id = lock.get("build_id", "")

    if not app_ver or not core_ver:
        print("[ERROR] Missing APP_VERSION_NAME or CORE_VERSION in config/app.env", file=sys.stderr)
        return 1

    app_tag = f"v{app_ver}"
    core_tag = f"v{core_ver}"

    android_bridge = count_js_interfaces(ROOT / "app/src/main/kotlin/com/paragrav/bridge/AndroidBridge.kt")
    remote_bridge = count_js_interfaces(ROOT / "app/src/main/kotlin/com/paragrav/remote/RemoteWorkspaceBridge.kt")
    splash_bridge = count_js_interfaces(ROOT / "app/src/main/kotlin/com/paragrav/ui/splash/SplashRetryBridge.kt")

    highlights = extract_highlights(ROOT / "RELEASE_NOTES.md")
    changed: list[str] = []

    # 1. site/index.html
    html_path = ROOT / "site/index.html"
    if html_path.exists():
        html = html_path.read_text(encoding="utf-8")
        html = re.sub(r"(<[^>]*\bdata-release-version\b[^>]*>)[^<]*(</[^>]+>)", rf"\g<1>{app_tag}\g<2>", html)
        html = re.sub(r"(<[^>]*\bdata-core-version\b[^>]*>)[^<]*(</[^>]+>)", rf"\g<1>{core_tag}\g<2>", html)
        html = re.sub(r"(<[^>]*\bdata-release-apk\b[^>]*>)[^<]*(</[^>]+>)", rf"\g<1>Paragrav-{app_tag}-arm64.apk\g<2>", html)
        if android_bridge > 0:
            html = re.sub(r"(<[^>]*\bdata-android-bridge-count\b[^>]*>)[^<]*(</[^>]+>)", rf"\g<1>{android_bridge}\g<2>", html)
        update_file(html_path, html, check_only, changed)

    # 2. site/release-meta.json (offline/rate-limit fallback for site/app.js)
    meta = {
        "version": app_tag,
        "version_code": int(version_code) if version_code.isdigit() else version_code,
        "core_version": core_tag,
        "build_id": build_id,
        "android_bridge_methods": android_bridge,
        "remote_bridge_methods": remote_bridge,
        "splash_bridge_methods": splash_bridge,
        "highlights": highlights,
    }
    update_file(ROOT / "site/release-meta.json", json.dumps(meta, indent=2, ensure_ascii=False) + "\n", check_only, changed)

    # 3. docs/ARCHITECTURE.md
    arch_path = ROOT / "docs/ARCHITECTURE.md"
    if arch_path.exists():
        arch = arch_path.read_text(encoding="utf-8")
        if version_code and build_id:
            arch = re.sub(
                r"\*\*Paragrav\*\* \(`v[0-9.]+` / `versionCode [0-9]+`, upstream `language_server` `v[0-9.]+` / `[^`]+`\)",
                f"**Paragrav** (`{app_tag}` / `versionCode {version_code}`, upstream `language_server` `{core_tag}` / `{build_id}`)",
                arch,
                count=1,
            )
        if android_bridge > 0:
            arch = re.sub(r"AndroidBridge \(\d+\)", f"AndroidBridge ({android_bridge})", arch)
            arch = re.sub(r"window\.Android` \(\*\*\d+\*\* methods", f"window.Android` (**{android_bridge}** methods", arch)
            arch = re.sub(r"\*\*`AndroidBridge`\*\*: \*\*\d+\*\* `@JavascriptInterface`", f"**`AndroidBridge`**: **{android_bridge}** `@JavascriptInterface`", arch)
        if remote_bridge > 0:
            arch = re.sub(r"window\.AgyRemoteBridge` \(\d+\)", f"window.AgyRemoteBridge` ({remote_bridge})", arch)
        if splash_bridge > 0:
            arch = re.sub(r"SplashRetryBridge` \(\d+\)", f"SplashRetryBridge` ({splash_bridge})", arch)
        update_file(arch_path, arch, check_only, changed)

    if check_only:
        if changed:
            print("[OUT OF SYNC] Run: python3 .github/scripts/sync_meta.py")
            for rel in changed:
                print(f"  - {rel}")
            return 1
        print(f"[OK] Metadata in sync: {app_tag} (core {core_tag}, AndroidBridge={android_bridge}, Remote={remote_bridge}, Splash={splash_bridge})")
        return 0

    status = "Updated" if changed else "Already in sync"
    print(f"[OK] {status}: {app_tag} (code {version_code}, core {core_tag}, AndroidBridge={android_bridge}, Remote={remote_bridge}, Splash={splash_bridge}, highlights={len(highlights)})")
    for rel in changed:
        print(f"  - {rel}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
