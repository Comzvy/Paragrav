#!/usr/bin/env python3
"""Fail if build-and-release.yml reopens H1, M51, or M52.

This is a text invariant check so CI does not need a YAML parser.
"""

from __future__ import annotations

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github" / "workflows" / "build-and-release.yml"

SECRET_NAMES = (
    "RELEASE_KEYSTORE_BASE64",
    "RELEASE_KEYSTORE_PASSWORD",
    "RELEASE_KEY_PASSWORD",
    "RELEASE_KEY_ALIAS",
)


def job_block(text: str, job_id: str) -> str:
    pattern = re.compile(rf"^  {re.escape(job_id)}:\n", re.MULTILINE)
    match = pattern.search(text)
    if not match:
        raise AssertionError(f"missing job {job_id}")
    start = match.start()
    nxt = re.search(r"^  [A-Za-z0-9_-]+:\n", text[match.end() :], re.MULTILINE)
    end = match.end() + nxt.start() if nxt else len(text)
    return text[start:end]


def require(condition: bool, message: str) -> None:
    if not condition:
        raise AssertionError(message)


def check(text: str) -> None:
    build = job_block(text, "build")
    sign = job_block(text, "sign")
    release = job_block(text, "release")
    test = job_block(text, "test")

    for secret in SECRET_NAMES:
        require(
            secret not in build,
            f"H1: build job must not reference {secret}",
        )
        require(
            f"secrets.{secret}" not in test,
            f"H1: test job must not reference secrets.{secret}",
        )
        require(
            f"secrets.{secret}" in sign,
            f"H1: sign job must read secrets.{secret} from the release environment",
        )
        require(
            secret not in release,
            f"H1: publish job must not reference {secret}",
        )

    require("environment: release" in sign, "H1: sign job must use environment: release")
    require(
        "environment:" not in build and "environment:" not in test,
        "H1: test and build jobs must not use a GitHub environment",
    )
    require(
        "apk --gradle --release" not in build and "AGY_SIGN_MODE=release" not in build,
        "H1: PR and branch builds must not request the release signing mode",
    )
    require(
        "go run ./cmd/agy-build apk --gradle" in build,
        "H1: build job must still produce the CI APK with the debug key",
    )
    require(
        "RELEASE_KEYSTORE_BASE64 secret is required" in sign
        or "release environment is missing" in sign.lower()
        or "Release signing secrets are missing" in sign,
        "H1: sign job must fail clearly when the environment secrets are missing",
    )
    require(
        "tools/debug.keystore" not in sign,
        "H1: sign job must never fall back to the debug keystore",
    )
    require(
        "EXPECTED_RELEASE_CERT_SHA256" in sign,
        "H1: sign job must keep pinning the current release certificate",
    )

    require(
        "python3 .github/scripts/check_release_workflow.py" in test,
        "workflow invariant check must run in the test job",
    )
    require(
        "python3 .github/scripts/test_release_workflow.py" in test,
        "release workflow regression tests must run in the test job",
    )

    require(
        "Refuse To Overwrite Published Release" in release,
        "M51: publish job must refuse to overwrite an existing release",
    )
    require(
        'if [ "$REF_TYPE" = "tag" ] && [ "$REF_NAME" = "$TAG" ]; then' not in release,
        "M51: tag re-runs must not skip the overwrite check",
    )
    require(
        "target_commitish: ${{ github.sha }}" in release,
        "M51: publish must set target_commitish to the commit that was built",
    )
    require(
        "overwrite_files: false" in release,
        "M51: publish must not overwrite existing release assets",
    )
    require(
        "workflow_dispatch releases are allowed only from refs/heads/main" in text,
        "M51: dispatch must be allowed only from main",
    )

    require(
        "select_superseded_prereleases.py" in release,
        "M52: cleanup must delete only older pre-releases",
    )
    require(
        "group: paragrav-publish-release" in release,
        "M52: publish and cleanup must share one concurrency group",
    )
    require(
        "cancel-in-progress: false" in release,
        "M52: the shared publish concurrency group must not cancel an in-flight release",
    )
    require(
        ".isPrerelease == true and .isDraft == false and .tagName != $current" not in release,
        "M52: cleanup must not select every other published pre-release",
    )

    print("[OK] build-and-release.yml keeps H1, M51, and M52 closed")


def main() -> int:
    check(WORKFLOW.read_text(encoding="utf-8"))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except AssertionError as exc:
        print(f"::error::{exc}", file=sys.stderr)
        sys.exit(1)
