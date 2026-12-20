package assets

import (
	"strings"
	"testing"
)

func TestDesktopUpdatesUIContracts(t *testing.T) {
	js := string(DesktopErgonomicsJS)
	for _, needle := range []string{
		"agy-menu-check-updates",
		"Check for Updates",
		"/__paragrav_updates/check",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("desktop-ergonomics.js missing %q", needle)
		}
	}

	standalone := string(StandaloneHTML)
	for _, needle := range []string{
		`id="standalone-updates-card"`,
		`id="btn-upd-check"`,
		`id="btn-upd-download"`,
		`id="btn-upd-apply"`,
		`id="btn-upd-releases"`,
		`id="settings-upd-autocheck"`,
		`id="settings-upd-prerelease"`,
		"/__paragrav_updates/",
	} {
		if !strings.Contains(standalone, needle) {
			t.Errorf("standalone.html missing %q", needle)
		}
	}
	if strings.Contains(strings.ToLower(standalone), "obtainium") {
		t.Errorf("standalone.html must not contain Obtainium references")
	}
}
