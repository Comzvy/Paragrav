//go:build windows

package updater

import (
	"strings"
	"testing"
)

func TestBuildElevatedSwapScriptEscapesPathsAndUsesAtomicSwap(t *testing.T) {
	script := buildElevatedSwapScript(
		`C:\Program Files\Paragrav\paragrav-desktop.exe`,
		`C:\Users\O'Brien\AppData\Local\Paragrav\updates\v1.1.6-rc.17\staged\paragrav-desktop.exe`,
		`C:\Users\O'Brien\AppData\Local\Paragrav\updates\v1.1.6-rc.17\staged\web`,
		`1.1.6-rc.17`,
		12345,
		true,
	)

	for _, want := range []string{
		`'C:\Program Files\Paragrav\paragrav-desktop.exe'`,
		`'C:\Users\O''Brien\AppData\Local\Paragrav\updates\v1.1.6-rc.17\staged\paragrav-desktop.exe'`,
		`$oldPid = 12345`,
		`$relaunch = $true`,
		`'.bak'`,
		`'.new'`,
		`HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Paragrav`,
		`explorer.exe`,
		`Remove-Item -LiteralPath $PSCommandPath`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("elevated swap script missing %q", want)
		}
	}
}
