#!/usr/bin/env bash
set -euo pipefail

if [ $# -lt 1 ] || [ -z "$1" ]; then
  echo "Usage: $0 <version-without-v> [dist_dir] [apk_size_bytes] [sha256]" >&2
  exit 1
fi

V="${1#v}"
DIST_DIR="${2:-}"
SIZE_BYTES="${3:-}"
ARG_SHA="${4:-}"
REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
REPO_URL="https://github.com/Comzvy/Paragrav"
APK="paragrav-v${V}-arm64.apk"
DESKTOP_ZIP="paragrav-desktop-v${V}-windows-amd64.zip"
OBTAINIUM_REDIRECT_URL="https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/%7B%22id%22%3A%22com.paragrav%22%2C%22url%22%3A%22https%3A%2F%2Fgithub.com%2FComzvy%2FParagrav%22%2C%22author%22%3A%22Comzvy%22%2C%22name%22%3A%22Paragrav%22%2C%22preferredApkIndex%22%3A0%2C%22additionalSettings%22%3A%22%7B%5C%22includePrereleases%5C%22%3Afalse%2C%5C%22fallbackToOlderReleases%5C%22%3Atrue%2C%5C%22filterReleaseTitlesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22filterReleaseNotesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22verifyLatestTag%5C%22%3Afalse%2C%5C%22sortMethodChoice%5C%22%3A%5C%22date%5C%22%2C%5C%22useLatestAssetDateAsReleaseDate%5C%22%3Afalse%2C%5C%22trackOnly%5C%22%3Afalse%2C%5C%22versionExtractionRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22matchGroupToUse%5C%22%3A%5C%22%5C%22%2C%5C%22versionDetection%5C%22%3Atrue%2C%5C%22apkFilterRegEx%5C%22%3A%5C%22%5Eparagrav-v.*-arm64%5C%5C%5C%5C.apk%24%5C%22%2C%5C%22invertAPKFilter%5C%22%3Afalse%2C%5C%22autoApkFilterByArch%5C%22%3Atrue%2C%5C%22exemptFromBackgroundUpdates%5C%22%3Afalse%2C%5C%22skipUpdateNotifications%5C%22%3Afalse%2C%5C%22about%5C%22%3A%5C%22Ultra-lightweight%20AI%20workbench%20for%20Android%20ARM64%20-%20auto-updates%20from%20official%20Paragrav%20GitHub%20Releases.%5C%22%7D%22%7D"
CERT_SHA256="08:06:EC:BC:F5:22:95:65:F3:E3:0C:0C:55:6D:9E:4F:84:39:4D:61:C9:FF:F5:1C:C9:28:28:ED:52:7A:D3:BE"

APP_VER="$(grep '^APP_VERSION_NAME=' "$REPO_ROOT/config/app.env" 2>/dev/null | cut -d= -f2 || true)"
CORE_VER=""
if [ "$V" = "$APP_VER" ]; then
  CORE_VER="$(grep '^CORE_VERSION=' "$REPO_ROOT/config/app.env" 2>/dev/null | cut -d= -f2 || true)"
else
  CORE_VER="$(GIT_CONFIG_NOSYSTEM=1 git -c safe.directory="$REPO_ROOT" -C "$REPO_ROOT" show "v${V}:config/app.env" 2>/dev/null | grep '^CORE_VERSION=' | cut -d= -f2 || true)"
  if [ -z "$CORE_VER" ]; then
    CORE_VER="$(grep '^CORE_VERSION=' "$REPO_ROOT/config/app.env" 2>/dev/null | cut -d= -f2 || true)"
  fi
fi

SHA=""
if [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/SHA256SUMS.txt" ]; then
  SHA="$(awk -v f="$APK" '
    {
      name = $2
      sub(/^\*/, "", name)
      sub(/^\.\//, "", name)
      if (name == f) { print $1; exit }
    }
  ' "$DIST_DIR/SHA256SUMS.txt")"
fi
if [ -z "$SHA" ] && [ -n "$ARG_SHA" ]; then
  SHA="$ARG_SHA"
fi
if [ -z "$SHA" ] && [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/$APK" ] && command -v sha256sum >/dev/null 2>&1; then
  SHA="$(sha256sum "$DIST_DIR/$APK" | awk '{print $1}')"
fi

DESKTOP_SHA=""
if [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/SHA256SUMS.txt" ]; then
  DESKTOP_SHA="$(awk -v f="$DESKTOP_ZIP" '
    {
      name = $2
      sub(/^\*/, "", name)
      sub(/^\.\//, "", name)
      if (name == f) { print $1; exit }
    }
  ' "$DIST_DIR/SHA256SUMS.txt")"
fi
if [ -z "$DESKTOP_SHA" ] && [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/$DESKTOP_ZIP" ] && command -v sha256sum >/dev/null 2>&1; then
  DESKTOP_SHA="$(sha256sum "$DIST_DIR/$DESKTOP_ZIP" | awk '{print $1}')"
fi

if ! [[ "$SIZE_BYTES" =~ ^[0-9]+$ ]] || [ "$SIZE_BYTES" -le 0 ]; then
  SIZE_BYTES=""
  if [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/$APK" ]; then
    SIZE_BYTES="$(wc -c < "$DIST_DIR/$APK" | tr -d '[:space:]')"
  fi
fi

SIZE_LABEL=""
if [ -n "$SIZE_BYTES" ] && [ "$SIZE_BYTES" -gt 0 ]; then
  SIZE_LABEL="$(awk -v b="$SIZE_BYTES" 'BEGIN {printf "%.1f MB", b / 1048576}')"
fi

PREV="$(GIT_CONFIG_NOSYSTEM=1 git -c safe.directory="$REPO_ROOT" -C "$REPO_ROOT" tag -l 'v*' --sort=v:refname \
  | awk -v cur="v$V" -v rn="$REPO_ROOT/RELEASE_NOTES.md" '
    BEGIN {
      while ((getline line < rn) > 0) {
        sub(/[[:space:]]+$/, "", line)
        if (line ~ /^## v/) {
          documented[substr(line, 4)] = 1
        }
      }
      close(rn)
    }
    $0 == cur {
      if (prev_doc != "") print prev_doc
      else if (prev_any != "") print prev_any
      found = 1
      exit
    }
    $0 != "" {
      prev_any = $0
      if (documented[$0]) prev_doc = $0
    }
    END {
      if (!found) {
        if (prev_doc != "" && prev_doc != cur) print prev_doc
        else if (prev_any != "" && prev_any != cur) print prev_any
      }
    }
  ')"

# Only historical pre-rotation 2.0.0..2.38.2 tags used the legacy debug keystore.
# Standalone Paragrav v1.0.0+ releases are production RSA-4096 signed.
IS_LEGACY_SIGNING=0
if awk -v v="$V" 'BEGIN {
  sub(/[-+].*$/, "", v)
  n = split(v, a, ".")
  if (n >= 3 && a[1] ~ /^[0-9]+$/ && a[2] ~ /^[0-9]+$/ && a[3] ~ /^[0-9]+$/) {
    maj = a[1] + 0; min = a[2] + 0; pat = a[3] + 0
    if (maj == 2 && (min < 38 || (min == 38 && pat <= 2))) exit 0
  }
  exit 1
}'; then
  IS_LEGACY_SIGNING=1
fi

NOTES="$(awk -v ver="$V" '
  !in_sec {
    trimmed = $0
    sub(/[[:space:]]+$/, "", trimmed)
    if (trimmed == "## v" ver) {
      in_sec = 1
      depth = 0
      in_fence = 0
    }
    next
  }
  {
    if ($0 ~ /^[[:space:]]*```/) {
      in_fence = !in_fence
      lines[++n] = $0
      next
    }
    if (!in_fence) {
      if (depth == 0 && ($0 ~ /^## / || $0 ~ /^---[[:space:]]*$/)) exit
      low = tolower($0)
      opens = gsub(/<details([[:space:]>]|$)/, "&", low)
      closes = gsub(/<\/details[[:space:]]*>/, "&", low)
      if (closes > 0 && opens == 0 && depth == 0) exit
      if (depth + opens - closes < 0) exit
      depth = depth + opens - closes
    }
    lines[++n] = $0
  }
  END {
    i = 1
    out_n = 0
    while (i <= n) {
      if (lines[i] ~ /^>[[:space:]]*\[!IMPORTANT\][[:space:]]*$/) {
        j = i
        has_fp = 0
        while (j <= n && lines[j] ~ /^>/) {
          if (tolower(lines[j]) ~ /(08:06:ec:bc|bf:13:2f:22)/) has_fp = 1
          j++
        }
        if (has_fp) {
          i = j
          while (i <= n && lines[i] ~ /^[[:space:]]*$/) i++
          continue
        }
      }
      out[++out_n] = lines[i]
      i++
    }
    start = 1
    while (start <= out_n && out[start] ~ /^[[:space:]]*$/) start++
    end = out_n
    while (end >= start && out[end] ~ /^[[:space:]]*$/) end--
    for (k = start; k <= end; k++) print out[k]
  }
' "$REPO_ROOT/RELEASE_NOTES.md")"

if [ -z "$NOTES" ]; then
  NOTES="See [RELEASE_NOTES.md](${REPO_URL}/blob/main/RELEASE_NOTES.md)."
fi

HEADER="**Paragrav v${V}**"
if [ -n "$CORE_VER" ]; then
  HEADER="${HEADER} · Upstream \`language_server\` v${CORE_VER}"
fi
HEADER="${HEADER} · Android 7.0+ ARM64 (\`${APK}\`"
if [ -n "$SIZE_LABEL" ]; then
  HEADER="${HEADER}, ${SIZE_LABEL}"
fi
HEADER="${HEADER}) & Windows 11 x64 (\`${DESKTOP_ZIP}\`)"

cat <<EOF
${HEADER}

[Usage Guide](${REPO_URL}/blob/main/docs/usage.md) · [Auto-Updates (Obtainium)](${OBTAINIUM_REDIRECT_URL}) · [Architecture](${REPO_URL}/blob/main/docs/ARCHITECTURE.md) · [Security & Signing](${REPO_URL}/blob/main/.github/SECURITY.md#apk-signing--provenance) · [All Release Notes](${REPO_URL}/blob/main/RELEASE_NOTES.md)

EOF

if [ "$IS_LEGACY_SIGNING" -eq 1 ]; then
  cat <<EOF
> [!IMPORTANT]
> **Historical legacy release (\`<= v2.38.2\`):** This legacy release used the pre-rotation debug signing key. To move to the [latest Paragrav release](${REPO_URL}/releases/latest), run \`agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`, uninstall, install the latest APK, then \`agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`.
EOF
else
  cat <<EOF
> [!IMPORTANT]
> **Upgrading Paragrav:** Official Paragrav \`v1.0.0+\` releases are signed with the production RSA-4096 key and upgrade seamlessly in place. If migrating from an earlier pre-Paragrav build (different package ID / \`versionCode\` or legacy debug key), run \`agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`, uninstall the old build, install \`v${V}\`, then \`agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`.
EOF
fi

cat <<EOF

### What's Changed

${NOTES}

<details>
<summary><strong>Verification, Checksums &amp; Upgrade Notes</strong></summary>

EOF

if [ -n "$SHA" ]; then
  echo "- **Android APK SHA-256 (\`${APK}\`):** \`${SHA}\`"
else
  echo "- **Android APK SHA-256:** See \`SHA256SUMS.txt\` in the release assets."
fi
if [ -n "$DESKTOP_SHA" ]; then
  echo "- **Windows Desktop ZIP SHA-256 (\`${DESKTOP_ZIP}\`):** \`${DESKTOP_SHA}\`"
fi
echo "- **Auto-Updates:** Android users can subscribe in one tap via [Obtainium](${OBTAINIUM_REDIRECT_URL}) (or import [\`obtainium.json\`](${REPO_URL}/blob/main/obtainium.json)); Windows 11 Desktop checks and verifies releases automatically in **Settings ➔ General ➔ Updates** (or \`paragrav-desktop.exe --check-update\`)."

if [ "$IS_LEGACY_SIGNING" -eq 1 ]; then
  echo "- **Production Signing Cert SHA-256 (\`v2.38.3+\`):** \`${CERT_SHA256}\` *(this legacy release used the pre-\`v2.38.3\` debug key)*"
else
  echo "- **Signing Cert SHA-256 (RSA-4096):** \`${CERT_SHA256}\`"
fi

cat <<EOF

\`\`\`bash
sha256sum -c SHA256SUMS.txt
gh attestation verify ${APK} --repo Comzvy/Paragrav
apksigner verify --print-certs ${APK}
\`\`\`

**Requirements & License:** Android 7.0+ (API 24) ARM64 (\`aarch64\` / ARMv8.0-A+ via \`liblse_compat.so\`, **All Files Access** required) or Windows 11 x64 (Edge WebView2 Runtime). Paragrav code licensed under [Apache-2.0](${REPO_URL}/blob/main/LICENSE) — see [NOTICE](${REPO_URL}/blob/main/NOTICE) (upstream Google \`language_server\` and web assets are proprietary; unofficial community project).

</details>

EOF

if [ -n "$PREV" ]; then
  echo "**Full Changelog:** [${PREV}...v${V}](${REPO_URL}/compare/${PREV}...v${V})"
else
  echo "**Full Changelog:** [RELEASE_NOTES.md](${REPO_URL}/blob/main/RELEASE_NOTES.md)"
fi
