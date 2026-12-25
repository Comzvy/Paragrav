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
