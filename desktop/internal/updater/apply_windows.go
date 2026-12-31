//go:build windows

package updater

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	seErrAccessDenied = 5
	swHide            = 0
	swShowNormal      = 1
)

var (
	modShell32Upd         = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteWUpd  = modShell32Upd.NewProc("ShellExecuteW")
	errElevationCancelled = errors.New("administrator permission prompt was cancelled")
)

// isRunningFromTempGoBuild reports whether exePath looks like an ephemeral
// `go run` / `go test` build binary under TEMP that should not be overwritten.
func isRunningFromTempGoBuild(exePath string) bool {
	low := strings.ToLower(filepath.Clean(exePath))
	return strings.Contains(low, `\go-build`) || strings.HasSuffix(low, `.test.exe`)
}

// canSwapExecutableInPlace verifies dir is writable by creating and removing a
// temporary probe file.
func canSwapExecutableInPlace(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, ".paragrav-update-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func escapePSLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func buildElevatedSwapScript(targetExe, stagedExe, stagedWeb, newVersion string, oldPID int, relaunch bool) string {
	installDir := filepath.Dir(targetExe)
	logPath := filepath.Join(filepath.Dir(stagedExe), "update-apply.log")
	relaunchVal := "$false"
	if relaunch {
		relaunchVal = "$true"
	}

	lines := []string{
		"$ErrorActionPreference = 'Stop'",
		"$targetExe = " + escapePSLiteral(targetExe),
		"$installDir = " + escapePSLiteral(installDir),
		"$stagedExe = " + escapePSLiteral(stagedExe),
		"$stagedWeb = " + escapePSLiteral(stagedWeb),
		"$newVersion = " + escapePSLiteral(newVersion),
		"$logPath = " + escapePSLiteral(logPath),
		fmt.Sprintf("$oldPid = %d", oldPID),
		"$relaunch = " + relaunchVal,
		"function Write-Log($msg) { try { Add-Content -LiteralPath $logPath -Value ((Get-Date -Format o) + ' ' + $msg) -Encoding UTF8 } catch {} }",
		"try {",
		"  Write-Log ('Starting update to ' + $newVersion + ' target=' + $targetExe)",
		"  if ($oldPid -gt 0) {",
		"    for ($i = 0; $i -lt 40; $i++) {",
		"      $p = Get-Process -Id $oldPid -ErrorAction SilentlyContinue",
		"      if (-not $p) { break }",
		"      Start-Sleep -Milliseconds 250",
		"    }",
		"  }",
		"  $exeName = Split-Path -Leaf $targetExe",
		"  $sameVolNew = Join-Path $installDir ('.' + $exeName + '.new')",
		"  $backupExe = $targetExe + '.bak'",
		"  $swapped = $false",
		"  for ($attempt = 1; $attempt -le 20; $attempt++) {",
		"    try {",
		"      Copy-Item -LiteralPath $stagedExe -Destination $sameVolNew -Force",
		"      if (Test-Path -LiteralPath $backupExe) { Remove-Item -LiteralPath $backupExe -Force -ErrorAction SilentlyContinue }",
		"      Move-Item -LiteralPath $targetExe -Destination $backupExe -Force",
		"      try {",
		"        Move-Item -LiteralPath $sameVolNew -Destination $targetExe -Force",
		"      } catch {",
		"        if (Test-Path -LiteralPath $backupExe) { Move-Item -LiteralPath $backupExe -Destination $targetExe -Force -ErrorAction SilentlyContinue }",
		"        throw",
		"      }",
		"      $swapped = $true",
		"      break",
		"    } catch {",
		"      Write-Log ('Swap attempt ' + $attempt + ' failed: ' + $_.Exception.Message)",
		"      if ($attempt -ge 20) { throw }",
		"      Start-Sleep -Milliseconds 500",
		"    }",
		"  }",
		"  if (-not $swapped) { throw 'Could not replace executable' }",
		"  if ($stagedWeb -and (Test-Path -LiteralPath $stagedWeb -PathType Container)) {",
		"    $targetWeb = Join-Path $installDir 'web'",
		"    if (Test-Path -LiteralPath $targetWeb -PathType Container) {",
		"      $newWeb = Join-Path $installDir '.web.new'",
		"      $bakWeb = Join-Path $installDir '.web.bak'",
		"      if (Test-Path -LiteralPath $newWeb) { Remove-Item -LiteralPath $newWeb -Recurse -Force -ErrorAction SilentlyContinue }",
		"      if (Test-Path -LiteralPath $bakWeb) { Remove-Item -LiteralPath $bakWeb -Recurse -Force -ErrorAction SilentlyContinue }",
		"      Copy-Item -LiteralPath $stagedWeb -Destination $newWeb -Recurse -Force",
		"      Move-Item -LiteralPath $targetWeb -Destination $bakWeb -Force",
		"      try {",
		"        Move-Item -LiteralPath $newWeb -Destination $targetWeb -Force",
		"      } catch {",
		"        if (Test-Path -LiteralPath $bakWeb) { Move-Item -LiteralPath $bakWeb -Destination $targetWeb -Force -ErrorAction SilentlyContinue }",
		"        if (Test-Path -LiteralPath $backupExe) { Move-Item -LiteralPath $backupExe -Destination $targetExe -Force -ErrorAction SilentlyContinue }",
		"        throw",
		"      }",
		"      Remove-Item -LiteralPath $bakWeb -Recurse -Force -ErrorAction SilentlyContinue",
		"    }",
		"  }",
		"  if ($newVersion) {",
		"    foreach ($regPath in @('HKLM:\\Software\\Paragrav')) {",
		"      if (Test-Path -LiteralPath $regPath) { Set-ItemProperty -LiteralPath $regPath -Name 'Version' -Value $newVersion -ErrorAction SilentlyContinue }",
		"    }",
		"    $uninstKey = 'HKLM:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\Paragrav'",
		"    if (Test-Path -LiteralPath $uninstKey) { Set-ItemProperty -LiteralPath $uninstKey -Name 'DisplayVersion' -Value $newVersion -ErrorAction SilentlyContinue }",
		"  }",
		"  Write-Log 'Update applied successfully'",
		"  if ($relaunch) {",
		"    try {",
		"      Start-Process -FilePath 'explorer.exe' -ArgumentList $targetExe | Out-Null",
		"    } catch {",
		"      Start-Process -FilePath $targetExe -WorkingDirectory $installDir | Out-Null",
		"    }",
		"  }",
		"} catch {",
		"  Write-Log ('FATAL: ' + $_.Exception.Message)",
		"  exit 1",
		"} finally {",
		"  try { Remove-Item -LiteralPath $PSCommandPath -Force -ErrorAction SilentlyContinue } catch {}",
		"}",
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

func defaultElevatedApply(targetExe, stagedExe, stagedWeb, newVersion string, oldPID int, relaunch bool) error {
	cleanTarget, err := filepath.Abs(targetExe)
	if err != nil {
		return err
	}
	cleanStaged, err := filepath.Abs(stagedExe)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(cleanTarget), ".exe") || !strings.EqualFold(filepath.Ext(cleanStaged), ".exe") {
		return errors.New("elevated update requires .exe paths")
	}
	if _, err := os.Stat(cleanStaged); err != nil {
		return fmt.Errorf("staged executable missing: %w", err)
	}
	cleanWeb := ""
	if strings.TrimSpace(stagedWeb) != "" {
		if absW, wErr := filepath.Abs(stagedWeb); wErr == nil {
			cleanWeb = absW
		}
	}

	scriptPath := filepath.Join(filepath.Dir(cleanStaged), "paragrav-apply-update.ps1")
	scriptBody := buildElevatedSwapScript(cleanTarget, cleanStaged, cleanWeb, strings.TrimSpace(newVersion), oldPID, relaunch)
	// Write UTF-8 with BOM so Windows PowerShell 5.1 reads any Unicode path cleanly.
	bom := []byte{0xEF, 0xBB, 0xBF}
	if err := os.WriteFile(scriptPath, append(bom, []byte(scriptBody)...), 0o600); err != nil {
		return fmt.Errorf("write elevated updater script: %w", err)
	}

	psExe := "powershell.exe"
	if sysRoot := strings.TrimSpace(os.Getenv("SystemRoot")); sysRoot != "" {
		cand := filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if _, stErr := os.Stat(cand); stErr == nil {
			psExe = cand
		}
	}
	params := fmt.Sprintf(`-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File "%s"`, scriptPath)

	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		verbPtr, vErr := windows.UTF16PtrFromString("runas")
		if vErr != nil {
			errCh <- vErr
			return
		}
		filePtr, fErr := windows.UTF16PtrFromString(psExe)
		if fErr != nil {
			errCh <- fErr
			return
		}
		paramPtr, pErr := windows.UTF16PtrFromString(params)
		if pErr != nil {
			errCh <- pErr
			return
		}
		r, _, callErr := procShellExecuteWUpd.Call(
			0,
			uintptr(unsafe.Pointer(verbPtr)),
			uintptr(unsafe.Pointer(filePtr)),
			uintptr(unsafe.Pointer(paramPtr)),
			0,
			swHide,
		)
		if r <= 32 {
			if r == seErrAccessDenied || errors.Is(callErr, syscall.Errno(1223)) {
				errCh <- errElevationCancelled
				return
			}
			errCh <- fmt.Errorf("launch elevated updater failed (code=%d): %w", r, callErr)
			return
		}
		errCh <- nil
	}()
	if err := <-errCh; err != nil {
		_ = os.Remove(scriptPath)
		return err
	}
	return nil
}

func defaultRelaunchExecutable(exePath string) error {
	cleanExe, err := filepath.Abs(exePath)
	if err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command",
		fmt.Sprintf("Start-Sleep -Milliseconds 900; Start-Process -FilePath %s -WorkingDirectory %s",
			escapePSLiteral(cleanExe), escapePSLiteral(filepath.Dir(cleanExe))))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

// Keep unused constant referenced if needed.
var _ = swShowNormal
