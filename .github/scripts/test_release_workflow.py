#!/usr/bin/env python3
"""Regression tests for release signing isolation and pre-release cleanup."""

from __future__ import annotations

import io
import json
import pathlib
import sys
import unittest

SCRIPT_DIR = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPT_DIR))

import check_release_workflow  # noqa: E402
import select_superseded_prereleases as cleanup  # noqa: E402


def release(tag: str, *, prerelease: bool = True, draft: bool = False) -> dict[str, object]:
    return {"tagName": tag, "isPrerelease": prerelease, "isDraft": draft}


class SelectSupersededPreReleasesTest(unittest.TestCase):
    def test_does_not_delete_a_newer_prerelease(self) -> None:
        selected = cleanup.select_superseded(
            [
                release("v1.1.5-rc.41"),
                release("v1.1.5-rc.40"),
                release("v1.1.5-rc.39"),
            ],
            "v1.1.5-rc.40",
        )
        self.assertEqual(selected, ["v1.1.5-rc.39"])
        self.assertNotIn("v1.1.5-rc.41", selected)

    def test_numeric_prerelease_order_beats_string_order(self) -> None:
        selected = cleanup.select_superseded(
            [release("v1.1.5-rc.9"), release("v1.1.5-rc.10")],
            "v1.1.5-rc.10",
        )
        self.assertEqual(selected, ["v1.1.5-rc.9"])

    def test_keeps_stable_releases_drafts_and_the_current_tag(self) -> None:
        selected = cleanup.select_superseded(
            [
                release("v1.1.5-rc.40"),
                release("v1.1.4", prerelease=False),
                release("v1.1.5-rc.38", draft=True),
                release("v1.1.5-rc.37"),
            ],
            "v1.1.5-rc.40",
        )
        self.assertEqual(selected, ["v1.1.5-rc.37"])

    def test_older_minor_line_is_superseded(self) -> None:
        selected = cleanup.select_superseded(
            [release("v1.1.4-rc.9"), release("v1.1.5-rc.1")],
            "v1.1.5-rc.1",
        )
        self.assertEqual(selected, ["v1.1.4-rc.9"])

    def test_cli_reads_gh_release_list_json(self) -> None:
        payload = json.dumps(
            [
                release("v1.1.5-rc.41"),
                release("v1.1.5-rc.40"),
            ]
        )
        stdin = io.StringIO(payload)
        stdout = io.StringIO()
        old_stdin, old_stdout = sys.stdin, sys.stdout
        try:
            sys.stdin, sys.stdout = stdin, stdout
            rc = cleanup.main(["--current", "v1.1.5-rc.40"])
        finally:
            sys.stdin, sys.stdout = old_stdin, old_stdout
        self.assertEqual(rc, 0)
        self.assertEqual(stdout.getvalue(), "")


class ReleaseWorkflowInvariantTest(unittest.TestCase):
    def test_current_workflow_closes_h1_m51_m52(self) -> None:
        self.assertEqual(check_release_workflow.main(), 0)

    def test_build_job_secret_reference_is_rejected(self) -> None:
        text = check_release_workflow.WORKFLOW.read_text(encoding="utf-8")
        poisoned = text.replace(
            "      - name: Build Release APK (dist/paragrav.apk)\n",
            "      - name: Build Release APK (dist/paragrav.apk)\n"
            "        env:\n"
            "          RELEASE_KEYSTORE_BASE64: ${{ secrets.RELEASE_KEYSTORE_BASE64 }}\n",
            1,
        )
        with self.assertRaises(AssertionError):
            check_release_workflow.check(poisoned)


if __name__ == "__main__":
    unittest.main()
