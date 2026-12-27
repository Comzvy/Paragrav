#!/usr/bin/env python3
"""Select published pre-releases strictly older than the current tag.

Reads `gh release list --json tagName,isPrerelease,isDraft` JSON from stdin
and prints one superseded tag per line. Newer or unparsable tags are kept.

Usage:
  gh release list --json tagName,isPrerelease,isDraft \\
    | python3 .github/scripts/select_superseded_prereleases.py --current v1.1.5-rc.41
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from typing import Any

TAG_RE = re.compile(r"^v([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z.-]+))?$")


def parse_tag(tag: str) -> tuple[Any, ...]:
    match = TAG_RE.fullmatch(tag.strip())
    if not match:
        raise ValueError(f"invalid release tag: {tag}")
    major, minor, patch = (int(match.group(i)) for i in (1, 2, 3))
    pre = match.group(4)
    if pre is None:
        # Stable releases sort after every pre-release of the same X.Y.Z.
        return (major, minor, patch, 1, ())
    parts: list[tuple[int, Any]] = []
    for raw in pre.split("."):
        if raw.isdigit():
            parts.append((1, int(raw)))
            continue
        split = re.fullmatch(r"([A-Za-z-]+)([0-9]+)", raw)
        if split:
            parts.append((0, split.group(1)))
            parts.append((1, int(split.group(2))))
        else:
            parts.append((0, raw))
    return (major, minor, patch, 0, tuple(parts))


def is_older(candidate: str, current: str) -> bool:
    return parse_tag(candidate) < parse_tag(current)


def select_superseded(releases: list[dict[str, Any]], current: str) -> list[str]:
    parse_tag(current)
    selected: list[str] = []
    for release in releases:
        tag = str(release.get("tagName") or "")
        if not tag or tag == current:
            continue
        if release.get("isDraft") is True:
            continue
        if release.get("isPrerelease") is not True:
            continue
        try:
            if is_older(tag, current):
                selected.append(tag)
        except ValueError:
            print(f"keeping unparsable pre-release tag: {tag}", file=sys.stderr)
    selected.sort(key=parse_tag)
    return selected


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--current", required=True, help="Tag of the pre-release just published")
    args = parser.parse_args(argv)

    try:
        payload = json.load(sys.stdin)
    except json.JSONDecodeError as exc:
        print(f"invalid release list JSON: {exc}", file=sys.stderr)
        return 1
    if not isinstance(payload, list):
        print("release list JSON must be an array", file=sys.stderr)
        return 1

    try:
        tags = select_superseded(payload, args.current)
    except ValueError as exc:
        print(str(exc), file=sys.stderr)
        return 1

    for tag in tags:
        print(tag)
    return 0


if __name__ == "__main__":
    sys.exit(main())
