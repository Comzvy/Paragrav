//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"paragrav-desktop/assets"
	"paragrav-desktop/internal/bridge"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/core"
	"paragrav-desktop/internal/updater"
	"paragrav-desktop/internal/win32"
)

func main() {
	cfg, err := ParseFlags(os.Args[1:])
	if err != nil {
		attachParentConsoleIfCLI()
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	if cfg.ShowVersion {
		attachParentConsoleIfCLI()
		fmt.Println(VersionString())
		return
	}

	if cfg.CheckUpdate {
		attachParentConsoleIfCLI()
		if err := runCheckUpdate(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "check-update failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if strings.TrimSpace(cfg.InstallCore) != "" {
		attachParentConsoleIfCLI()
		if err := runInstallCore(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "install-core failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	rootCtx, cancelRoot := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelRoot()

	if cfg.Headless {
		attachParentConsoleIfCLI()
		app, err := StartApp(rootCtx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Paragrav Desktop startup failed: %v\n", err)
			os.Exit(1)
		}
		defer app.Stop(context.Background())

		app.logger.Printf("running in --headless mode; press Ctrl+C to exit")
		<-rootCtx.Done()
		return
	}

	win32.EnablePerMonitorV2DPI()
	if err := runGUIWithSplash(rootCtx, cancelRoot, cfg); err != nil {
		attachParentConsoleIfCLI()
		fmt.Fprintf(os.Stderr, "Paragrav Desktop GUI error: %v\n", err)
		os.Exit(1)
	}
}

func runInstallCore(cfg CLIConfig) error {
	paths, err := config.ResolvePaths(cfg.DataDir)
	if err != nil {
		return err
	}
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	fmt.Printf("Extracting language_server.exe from %s into %s...\n", cfg.InstallCore, paths.CoreDir)
	extractedPath, err := core.ExtractCoreFromInstaller(ctx, cfg.InstallCore, paths.CoreDir)
	if err != nil {
		return err
	}
	fmt.Printf("Installed core binary: %s\n", extractedPath)
	return nil
}

func runCheckUpdate(cfg CLIConfig) error {
	paths, err := config.ResolvePaths(cfg.DataDir)
	if err != nil {
		return err
	}
	_ = paths.EnsureDirs()
	svc := updater.NewService(updater.Options{
		Paths:          paths,
		CurrentVersion: config.AppVersionName,
		CoreVersion:    config.CoreVersion,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	snap := svc.Check(ctx)
	if snap.LastError != "" {
		return fmt.Errorf("%s", snap.LastError)
	}
	if snap.UpdateAvailable && snap.LatestRelease != nil {
		fmt.Printf("Update available: v%s (current: v%s)\n", snap.LatestRelease.Version, snap.CurrentVersion)
		fmt.Printf("Asset: %s\n", snap.LatestRelease.AssetName)
		fmt.Printf("Release: %s\n", snap.LatestRelease.HTMLURL)
		return nil
	}
	fmt.Printf("Paragrav Desktop v%s is up to date.\n", snap.CurrentVersion)
	return nil
}

// prepareSplashHTML bakes the resolved initial dark/light theme directly into
// splash.html so frame 0 renders in the exact theme with zero white/dark flash.
func prepareSplashHTML(dark bool) string {
	html := string(assets.SplashHTML)
	if dark {
		html = strings.Replace(html, `<html lang="en">`, `<html lang="en" class="dark">`, 1)
		html = strings.Replace(html, `</head>`, `<script>window.__setSplashTheme&&window.__setSplashTheme(true);</script></head>`, 1)
	} else {
		html = strings.Replace(html, `</head>`, `<script>window.__setSplashTheme&&window.__setSplashTheme(false);</script></head>`, 1)
	}
	return html
}

func runGUIWithSplash(rootCtx context.Context, cancelRoot context.CancelFunc, cfg CLIConfig) error {
	// Fast pre-window setup (<5ms): isolated dirs + prefs + single-instance lock.
	paths, err := config.ResolvePaths(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("resolve paths: %w", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		return fmt.Errorf("ensure isolated dirs: %w", err)
	}

	isAutomatedShot := strings.TrimSpace(cfg.ScreenshotPath) != "" && cfg.ExitAfterScreenshot
	var singleInst *win32.SingleInstance
	if !cfg.AllowMultipleInstances && !isAutomatedShot {
		var isPrimary bool
		singleInst, isPrimary, err = win32.AcquireSingleInstance(paths.DataDir, paths.LogsDir)
		if err != nil {
			// Continue gracefully if mutex creation fails in a restricted environment.
			singleInst = nil
		} else if !isPrimary {
			// Existing instance for this DataDir was focused; exit cleanly.
			return nil
		}
		if singleInst != nil {
			defer singleInst.Release()
		}
	}

	prefs, _ := config.LoadPrefsStore(paths.PrefsFile)
	if strings.TrimSpace(cfg.Theme) != "" {
		norm := config.NormalizeThemeMode(cfg.Theme)
		_, _ = prefs.Update(func(p *config.DesktopPrefs) {
			p.Theme = norm
		})
	}
	savedPrefs := prefs.Get()
	resolvedDark := savedPrefs.AmbientTheme.Enabled || resolveDarkTheme(savedPrefs.Theme, win32.ReadSystemTheme())

	var appRef atomic.Pointer[App]
	var targetNavigated atomic.Bool
	var viewingStandalone atomic.Bool
	viewingStandalone.Store(cfg.NoCore)

	bootDone := make(chan struct{})
	var bootStarted atomic.Bool
	var bootErr atomic.Pointer[error]

	var screenshotOnce sync.Once
	triggerScreenshot := func(h *win32.Host, source string) {
		if strings.TrimSpace(cfg.ScreenshotPath) == "" {
			return
		}
		screenshotOnce.Do(func() {
			delay := time.Duration(cfg.ScreenshotDelayMs) * time.Millisecond
			if app := appRef.Load(); app != nil {
				app.logger.Printf("scheduling screenshot (%s) in %v -> %s", source, delay, cfg.ScreenshotPath)
			}
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-h.Done():
				return
			}
			if err := h.CaptureWindowPNG(cfg.ScreenshotPath); err != nil {
				if app := appRef.Load(); app != nil {
					app.logger.Printf("screenshot capture failed: %v", err)
				}
			} else if app := appRef.Load(); app != nil {
				app.logger.Printf("screenshot captured: %s", cfg.ScreenshotPath)
			}
			if cfg.ExitAfterScreenshot {
				if app := appRef.Load(); app != nil {
					app.logger.Printf("exiting after screenshot as requested")
				}
				h.Quit()
			}
		})
	}

	var host *win32.Host
	host, err = win32.NewHost(win32.WindowOptions{
		Title:          "Paragrav",
		X:              savedPrefs.WindowX,
		Y:              savedPrefs.WindowY,
		HasPos:         savedPrefs.HasWindowPos,
		Width:          savedPrefs.WindowWidth,
		Height:         savedPrefs.WindowHeight,
		MinWidth:       config.MinWindowWidth,
		MinHeight:      config.MinWindowHeight,
		Maximized:      savedPrefs.WindowMaximized,
		DarkTheme:      resolvedDark,
		NativeTitlebar: cfg.NativeTitlebar,
		MinimizeToTray: savedPrefs.MinimizeToTray,
		DisableTray:    isAutomatedShot,
		ZoomFactor:     savedPrefs.ZoomFactor,
		IconBytes:      assets.ParagravICO,
		UserDataDir:    paths.WebView2UserDataDir,
		WorkbenchPort:  0,
		InitialHTML:    prepareSplashHTML(resolvedDark),
		DebugDevTools:  cfg.DevTools,
		StoragePath:    paths.DataDir,
		SingleInstance: singleInst,
		// Bridge.NotifySystemThemeChanged handles titlebar update + single SSE emit.
		Events: nil,
		OnThemeChanged: func(sysTheme string) {
			if app := appRef.Load(); app != nil && app.Bridge != nil {
				app.Bridge.NotifySystemThemeChanged()
				return
			}
			cur := prefs.Get()
			if cur.AmbientTheme.Enabled {
				host.SetTitleBarTheme(true)
			} else if cur.Theme == config.ThemeModeSystem {
				host.SetTitleBarTheme(strings.EqualFold(sysTheme, config.ThemeModeDark))
			}
		},
		OnWindowStateChanged: func(st contracts.WindowState) {
			_, _ = prefs.Update(func(p *config.DesktopPrefs) {
				p.ZoomFactor = st.ZoomFactor
				p.MinimizeToTray = st.MinimizeToTray
			})
			if app := appRef.Load(); app != nil && app.Events != nil {
				app.Events.Publish(contracts.BridgeEvent{
					Callback: bridge.CallbackWindowStateChanged,
					Args:     []any{st},
				})
			}
		},
		OnShortcut: func(action string) {
			if app := appRef.Load(); app != nil && app.Events != nil {
				app.Events.Publish(contracts.BridgeEvent{
					Callback: bridge.CallbackDesktopShortcut,
					Args:     []any{action},
				})
			}
		},
		OnQueryTrayState: func() win32.TrayState {
			cur := prefs.Get()
			return win32.TrayState{
				ThemeMode:      cur.Theme,
				IsStandalone:   viewingStandalone.Load(),
				MinimizeToTray: cur.MinimizeToTray,
			}
		},
		OnTrayAction: func(action string) {
			handleTrayAction(action, host, prefs, paths, &appRef, &viewingStandalone)
		},
		OnNotificationShown: func(rec contracts.NotificationRecord) {
			if app := appRef.Load(); app != nil && app.logger != nil {
				app.logger.Printf("[win32/notification] delivered tag=%q title=%q body=%q silent=%v",
					rec.Tag, rec.Title, rec.Body, rec.Silent)
			}
		},
		OnNotificationClick: func(tag string) {
			if app := appRef.Load(); app != nil {
				app.HandleNotificationClick(tag)
			}
		},
		OnReady: func(h *win32.Host) {
			bootStarted.Store(true)
			go func() {
				defer close(bootDone)
				app, startErr := StartAppWithHooks(rootCtx, cfg, BootHooks{
					Paths: paths,
					Prefs: prefs,
					Host:  h,
					OnStatus: func(msg string) {
						_ = h.SetSplashStatus(msg)
					},
				})
				if startErr != nil {
					bootErr.Store(&startErr)
					_ = h.SetSplashStatus("Startup failed: " + startErr.Error())
					time.Sleep(1500 * time.Millisecond)
					h.Quit()
					return
				}

				appRef.Store(app)
				viewingStandalone.Store(strings.Contains(app.StartURL, "/__paragrav_standalone"))
				h.SetWorkbenchPort(app.Ports.WorkbenchPort)
				h.SetTitleBarTheme(app.Bridge.GetAmbientTheme().Enabled || app.Bridge.GetResolvedTheme() == config.ThemeModeDark)
				app.Events.SetScriptSink(func(js string) {
					_ = h.EvalJS(js)
				})

				if cfg.DevTools {
					_ = h.OpenDevTools()
				}

				// Mark real navigation active BEFORE Navigate so OnNavCompleted
				// captures the real workbench/standalone UI, NEVER the splash HTML.
				targetNavigated.Store(true)
				_ = h.Navigate(app.NativeStartURL)

				// Fallback screenshot timer in case NavigationCompleted fires late.
				if strings.TrimSpace(cfg.ScreenshotPath) != "" {
					go func() {
						t := time.NewTimer(12 * time.Second)
						defer t.Stop()
						select {
						case <-t.C:
							triggerScreenshot(h, "ready-fallback")
						case <-h.Done():
						}
					}()
				}
			}()
		},
		OnNavCompleted: func(h *win32.Host) {
			if !targetNavigated.Load() {
				return // Ignore initial NavigateToString splash completion.
			}
			if strings.TrimSpace(cfg.ScreenshotPath) != "" {
				go triggerScreenshot(h, "nav-completed")
			}
		},
		OnGeometryChange: func(b win32.WindowBounds) {
			_, _ = prefs.Update(func(p *config.DesktopPrefs) {
				p.WindowMaximized = b.Maximized
				if b.HasPos {
					p.WindowX = b.X
					p.WindowY = b.Y
					p.HasWindowPos = true
				}
				if b.Width >= config.MinWindowWidth && b.Height >= config.MinWindowHeight {
					p.WindowWidth = b.Width
					p.WindowHeight = b.Height
				}
			})
		},
		OnClose: func() {
			if app := appRef.Load(); app != nil && app.Events != nil {
				app.Events.SetScriptSink(nil)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("create win32 host: %w", err)
	}

	// Bridge SIGINT/SIGTERM into orderly Win32 window shutdown.
	go func() {
		select {
		case <-rootCtx.Done():
			host.Quit()
		case <-host.Done():
		}
	}()

	runErr := host.Run()

	// Cancel rootCtx in case window closed while background boot was still running,
	// wait briefly for boot goroutine to finish, and always tear down App cleanly.
	cancelRoot()
	if bootStarted.Load() {
		select {
		case <-bootDone:
		case <-time.After(5 * time.Second):
		}
	}
	if app := appRef.Load(); app != nil {
		app.Stop(context.Background())
	}

	if errPtr := bootErr.Load(); errPtr != nil && *errPtr != nil {
		return *errPtr
	}
	return runErr
}

func handleTrayAction(
	action string,
	host *win32.Host,
	prefs *config.PrefsStore,
	paths *config.Paths,
	appRef *atomic.Pointer[App],
	viewingStandalone *atomic.Bool,
) {
	app := appRef.Load()

	applyTheme := func(mode string) {
		if app != nil && app.Bridge != nil && app.Tokens != nil {
			tokArg, _ := json.Marshal(app.Tokens.BridgeToken)
			modeArg, _ := json.Marshal(mode)
			_ = app.Bridge.Dispatch(context.Background(), "setThemeByUser", []json.RawMessage{tokArg, modeArg}, app.Tokens.BridgeToken)
			return
		}
		_, _ = prefs.Update(func(p *config.DesktopPrefs) {
			p.Theme = config.NormalizeThemeMode(mode)
		})
		host.SetTitleBarTheme(prefs.Get().AmbientTheme.Enabled || resolveDarkTheme(mode, win32.ReadSystemTheme()))
	}

	switch action {
	case win32.TrayActionThemeSystem:
		applyTheme(config.ThemeModeSystem)
	case win32.TrayActionThemeDark:
		applyTheme(config.ThemeModeDark)
	case win32.TrayActionThemeLight:
		applyTheme(config.ThemeModeLight)
	case win32.TrayActionOpenWorkspace:
		dir := strings.TrimSpace(prefs.Get().WorkspaceRoot)
		if dir == "" {
			dir = paths.WorkspaceDir
		}
		_ = win32.OpenLocalFile(dir)
	case win32.TrayActionToggleMode:
		if app == nil || app.Workbench == nil {
			return
		}
		theme := config.ThemeModeSystem
		if app.Bridge != nil {
			theme = app.Bridge.GetThemeMode()
		}
		if viewingStandalone.Load() {
			viewingStandalone.Store(false)
			_ = host.Navigate(app.Workbench.WithBootSecret(fmt.Sprintf("%s/?hostTheme=%s", app.Workbench.BaseURL(), theme)))
		} else {
			viewingStandalone.Store(true)
			_ = host.Navigate(app.Workbench.WithBootSecret(fmt.Sprintf("%s/__paragrav_standalone?hostTheme=%s&useWebSocket=false", app.Workbench.BaseURL(), theme)))
		}
	case win32.TrayActionRestartCore:
		if app != nil && app.Core != nil {
			go func() {
				restartCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_ = app.Core.Restart(restartCtx)
			}()
		}
	case win32.TrayActionToggleMinimizeToTray:
		// tray_windows.go already flipped host.minimizeToTray and emitted OnWindowStateChanged
		// which persisted MinimizeToTray into prefs.
	}
}
