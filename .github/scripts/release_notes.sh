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
APK="Paragrav-v${V}-arm64.apk"
DESKTOP_ZIP="Paragrav-desktop-portable-v${V}-windows-amd64.zip"
DESKTOP_INSTALLER="Paragrav-setup-v${V}-windows-amd64.exe"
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

DESKTOP_INSTALLER_SHA=""
if [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/SHA256SUMS.txt" ]; then
  DESKTOP_INSTALLER_SHA="$(awk -v f="$DESKTOP_INSTALLER" '
    {
      name = $2
      sub(/^\*/, "", name)
      sub(/^\.\//, "", name)
      if (name == f) { print $1; exit }
    }
  ' "$DIST_DIR/SHA256SUMS.txt")"
fi
if [ -z "$DESKTOP_INSTALLER_SHA" ] && [ -n "$DIST_DIR" ] && [ -f "$DIST_DIR/$DESKTOP_INSTALLER" ] && command -v sha256sum >/dev/null 2>&1; then
  DESKTOP_INSTALLER_SHA="$(sha256sum "$DIST_DIR/$DESKTOP_INSTALLER" | awk '{print $1}')"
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

# Automatically roll up earlier matching pre-release sections (e.g. ## v1.1.5-rc.1)
# from RELEASE_NOTES.md inside a collapsed <details> block:
#   - On stable releases (e.g. 1.1.5): include all ## v1.1.5-* sections.
#   - On pre-releases (e.g. 1.1.5-rc.2): include all ## v1.1.5-* sections except v1.1.5-rc.2 itself.
# This keeps GitHub Releases compact while preserving superseded RC changelogs.
RC_ROLLUP=""
RC_LABELS=""
RC_SUMMARY_TITLE="Included Pre-release Changes"
BASE_VER="$V"
if [[ "$V" == *-* ]]; then
  BASE_VER="${V%%-*}"
  RC_SUMMARY_TITLE="Previous Pre-release Changes"
fi

RC_LABELS="$(awk -v prefix="## v" -v base="$BASE_VER" -v cur="v$V" '
  {
    trimmed = $0
    sub(/[[:space:]]+$/, "", trimmed)
    target = prefix base "-"
    if (index(trimmed, target) == 1) {
      lbl = substr(trimmed, 4)
      if (lbl == cur) next
      labels[++count] = lbl
    }
  }
  END {
    if (count == 1) print labels[1]
    else if (count == 2) print labels[1] ", " labels[2]
    else if (count >= 3) printf "%s–%s, %d releases\n", labels[count], labels[1], count
  }
' "$REPO_ROOT/RELEASE_NOTES.md")"

if [ -n "$RC_LABELS" ]; then
  RC_ROLLUP="$(awk -v base="$BASE_VER" -v cur="v$V" '
    function flush_sec(    k, start, end) {
      if (!in_sec) return
      start = 1
      while (start <= n && (lines[start] ~ /^[[:space:]]*$/ || lines[start] ~ /^Paragrav `v[0-9]+\.[0-9]+\.[0-9]+-[^`]+`.*(pre-release|Upgrades seamlessly)/)) start++
      end = n
      while (end >= start && lines[end] ~ /^[[:space:]]*$/) end--
      if (start <= end) {
        if (printed > 0) print ""
        print "#### " cur_tag
        for (k = start; k <= end; k++) print lines[k]
        printed++
      }
      in_sec = 0
      n = 0
      delete lines
    }
    {
      trimmed = $0
      sub(/[[:space:]]+$/, "", trimmed)
      target = "## v" base "-"
      if (!in_fence && index(trimmed, target) == 1) {
        flush_sec()
        lbl = substr(trimmed, 4)
        if (lbl == cur) next
        in_sec = 1
        cur_tag = lbl
        next
      }
      if (in_sec) {
        if ($0 ~ /^[[:space:]]*```/) {
          in_fence = !in_fence
          lines[++n] = $0
          next
        }
        if (!in_fence && ($0 ~ /^## / || $0 ~ /^---[[:space:]]*$/)) {
          flush_sec()
          next
        }
        lines[++n] = $0
      }
    }
    END { flush_sec() }
  ' "$REPO_ROOT/RELEASE_NOTES.md")"
fi

if [ -n "$RC_ROLLUP" ]; then
  if [ "$NOTES" = "See [RELEASE_NOTES.md](${REPO_URL}/blob/main/RELEASE_NOTES.md)." ]; then
    NOTES="$(printf 'See [RELEASE_NOTES.md](%s/blob/main/RELEASE_NOTES.md) for the full release summary.\n\n<details>\n<summary><strong>%s (%s)</strong></summary>\n\n%s\n\n</details>' "$REPO_URL" "$RC_SUMMARY_TITLE" "$RC_LABELS" "$RC_ROLLUP")"
  else
    NOTES="$(printf '%s\n\n<details>\n<summary><strong>%s (%s)</strong></summary>\n\n%s\n\n</details>' "$NOTES" "$RC_SUMMARY_TITLE" "$RC_LABELS" "$RC_ROLLUP")"
  fi
fi

HEADER="**Paragrav v${V}**"
if [ -n "$CORE_VER" ]; then
  HEADER="${HEADER} · Upstream \`language_server\` v${CORE_VER}"
fi
HEADER="${HEADER} · Android 7.0+ ARM64 (\`${APK}\`"
if [ -n "$SIZE_LABEL" ]; then
  HEADER="${HEADER}, ${SIZE_LABEL}"
fi
HEADER="${HEADER}) & Windows 11 x64 (\`${DESKTOP_INSTALLER}\` / \`${DESKTOP_ZIP}\`)"

cat <<EOF
${HEADER}

[Usage Guide](${REPO_URL}/blob/main/docs/usage.md) · [Architecture](${REPO_URL}/blob/main/docs/ARCHITECTURE.md) · [Security & Signing](${REPO_URL}/blob/main/.github/SECURITY.md#apk-signing--provenance) · [All Release Notes](${REPO_URL}/blob/main/RELEASE_NOTES.md)

EOF

if [ "$IS_LEGACY_SIGNING" -eq 1 ]; then
  cat <<EOF
> [!IMPORTANT]
> **Historical legacy release (\`<= v2.38.2\`):** This legacy release used the pre-rotation debug signing key. To move to the [latest Paragrav release](${REPO_URL}/releases/latest), run \`agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`, uninstall, install the latest APK, then \`agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz\`.

EOF
fi

cat <<EOF
### What's Changed

${NOTES}
EOF

if [ -n "$CORE_VER" ] && [ "${SKIP_UPSTREAM_CHANGELOG:-0}" != "1" ]; then
  CHANGELOG_URL="${UPSTREAM_CHANGELOG_URL:-https://antigravity.google/docs/changelog/?tab=hub}"
  CHANGELOG_ANCHOR="${CHANGELOG_URL}#rel-hub-${CORE_VER}"
  UPSTREAM_MD=""
  CHANGELOG_HTML=""
  if [ -n "${UPSTREAM_CHANGELOG_HTML_FILE:-}" ] && [ -f "${UPSTREAM_CHANGELOG_HTML_FILE}" ]; then
    CHANGELOG_HTML="$(cat "$UPSTREAM_CHANGELOG_HTML_FILE")"
  elif command -v curl >/dev/null 2>&1; then
    CHANGELOG_HTML="$(curl -fsSL -m 15 "$CHANGELOG_URL" 2>/dev/null || true)"
  fi

  if [ -n "$CHANGELOG_HTML" ]; then
    UPSTREAM_MD="$(printf '%s' "$CHANGELOG_HTML" | awk -v ver="$CORE_VER" -v link="$CHANGELOG_ANCHOR" '
      function decode(s) {
        gsub(/&amp;/, "\\&", s)
        gsub(/&lt;/, "<", s)
        gsub(/&gt;/, ">", s)
        gsub(/&quot;/, "\"", s)
        gsub(/&#39;|&#x27;/, "\x27", s)
        gsub(/&nbsp;/, " ", s)
        return s
      }
      function strip_tags(s) {
        gsub(/<[^>]*>/, " ", s)
        gsub(/[[:space:]]+/, " ", s)
        sub(/^ /, "", s)
        sub(/ $/, "", s)
        return decode(s)
      }
      function between(src, start_pat, end_pat,    pos, rest, epos) {
        if (!match(src, start_pat)) return ""
        rest = substr(src, RSTART + RLENGTH)
        epos = index(rest, end_pat)
        if (epos == 0) return ""
        return substr(rest, 1, epos - 1)
      }
      { buf = buf $0 " " }
      END {
        needle = "id=\"rel-hub-" ver "\""
        start = index(buf, needle)
        if (start == 0) exit 0
        art = substr(buf, start)
        end_pos = index(art, "</article>")
        if (end_pos > 0) art = substr(art, 1, end_pos - 1)

        date_txt = strip_tags(between(art, "<time class=\"rn-date-text\">", "</time>"))
        headline = strip_tags(between(art, "<h3 class=\"rn-headline\">", "</h3>"))
        summary  = strip_tags(between(art, "<div class=\"rn-summary\">", "</div>"))

        # Collect category titles and counts (e.g. "Improvements (17) · Fixes (21)").
        cats = ""
        rest = art
        while (match(rest, /<span class="rn-cat-title">[^<]*<span class="rn-count">\([0-9]+\)<\/span><\/span>/)) {
          chunk = substr(rest, RSTART, RLENGTH)
          label = strip_tags(chunk)
          gsub(/ *\(/, " (", label)
          if (cats != "") cats = cats " · "
          cats = cats label
          rest = substr(rest, RSTART + RLENGTH)
        }

        if (headline == "" && summary == "") exit 0

        if (date_txt != "") {
          printf "### Upstream Antigravity Hub `v%s` (%s)\n\n", ver, date_txt
        } else {
          printf "### Upstream Antigravity Hub `v%s`\n\n", ver
        }
        if (headline != "") {
          printf "**%s**\n\n", headline
        }
        if (summary != "") {
          printf "%s\n\n", summary
        }
        if (cats != "") {
          printf "*%s · [Full official changelog →](%s)*\n", cats, link
        } else {
          printf "*[Full official changelog →](%s)*\n", link
        }
      }
    ' || true)"
  fi

  echo ""
  if [ -n "$UPSTREAM_MD" ]; then
    printf '%s\n' "$UPSTREAM_MD"
  else
    printf '### Upstream Antigravity Hub `v%s`\n\n[View official Antigravity Hub changelog →](%s)\n' "$CORE_VER" "$CHANGELOG_ANCHOR"
  fi
fi

cat <<EOF

<details>
<summary><strong>Verification, Checksums &amp; Upgrade Notes</strong></summary>

EOF

if [ -n "$SHA" ]; then
  echo "- **Android APK SHA-256 (\`${APK}\`):** \`${SHA}\`"
else
  echo "- **Android APK SHA-256:** See \`SHA256SUMS.txt\` in the release assets."
fi
if [ -n "$DESKTOP_INSTALLER_SHA" ]; then
  echo "- **Windows Desktop Installer SHA-256 (\`${DESKTOP_INSTALLER}\`):** \`${DESKTOP_INSTALLER_SHA}\`"
fi
if [ -n "$DESKTOP_SHA" ]; then
  echo "- **Windows Desktop ZIP SHA-256 (\`${DESKTOP_ZIP}\`):** \`${DESKTOP_SHA}\`"
fi
echo "- **Auto-Updates:** Paragrav Android and Windows 11 Desktop automatically check \`Comzvy/Paragrav\` GitHub Releases and verify \`SHA256SUMS.txt\` in-app (**Settings ➔ General ➔ Updates**; Desktop also supports \`paragrav-desktop.exe --check-update\`)."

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
