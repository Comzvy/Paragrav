package releasenotes

import (
	"strings"
	"testing"
)

func TestExtractSectionAndLegacySigning(t *testing.T) {
	rn := "## v1.2.0\n\n- Added feature\n\n## v1.2.0-rc.1\n\nParagrav `v1.2.0-rc.1` pre-release.\n\n- RC fix\n\n## v1.1.0\n\n- Old\n"
	sec := extractSection(rn, "1.2.0")
	if strings.TrimSpace(sec) != "- Added feature" {
		t.Fatalf("unexpected section: %q", sec)
	}
	labels, body := extractRCRollup(rn, "1.2.0", "v1.2.0")
	if labels != "v1.2.0-rc.1" || !strings.Contains(body, "RC fix") {
		t.Fatalf("unexpected rollup: labels=%q body=%q", labels, body)
	}
	if !isLegacySigning("2.38.2") || isLegacySigning("2.38.3") || isLegacySigning("1.0.0") {
		t.Fatal("legacy signing check mismatch")
	}
}

func TestFormatRCLabelsCompactRange(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"v1.1.5-rc.1"}, "v1.1.5-rc.1"},
		{[]string{"v1.1.5-rc.2", "v1.1.5-rc.1"}, "v1.1.5-rc.2, v1.1.5-rc.1"},
		{[]string{"v1.1.5-rc.39", "v1.1.5-rc.38", "v1.1.5-rc.1"}, "v1.1.5-rc.1–v1.1.5-rc.39, 3 releases"},
	}
	for _, tc := range cases {
		if got := formatRCLabels(tc.in); got != tc.want {
			t.Fatalf("formatRCLabels(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rn := "## v1.1.5-rc.4\n\n- Latest\n\n## v1.1.5-rc.3\n\n- C\n\n## v1.1.5-rc.2\n\n- B\n\n## v1.1.5-rc.1\n\n- A\n"
	labels, body := extractRCRollup(rn, "1.1.5", "v1.1.5-rc.4")
	if labels != "v1.1.5-rc.1–v1.1.5-rc.3, 3 releases" {
		t.Fatalf("unexpected compact labels: %q", labels)
	}
	if !strings.Contains(body, "#### v1.1.5-rc.3") || !strings.Contains(body, "#### v1.1.5-rc.1") {
		t.Fatalf("expected all RC sections in body, got %q", body)
	}
}
