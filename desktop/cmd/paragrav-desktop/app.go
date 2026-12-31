//go:build windows

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"paragrav-desktop/internal/bridge"
	"paragrav-desktop/internal/catalogue"
	"paragrav-desktop/internal/config"
	"paragrav-desktop/internal/contracts"
	"paragrav-desktop/internal/core"
	"paragrav-desktop/internal/gateway"
	"paragrav-desktop/internal/localai"
	"paragrav-desktop/internal/opencode"
	"paragrav-desktop/internal/tunnel"
	"paragrav-desktop/internal/updater"
	"paragrav-desktop/internal/win32"
	"paragrav-desktop/internal/workbench"
)

const (
	defaultCoreReadyTimeout  = 15 * time.Second
	defaultScreenshotDelayMs = 3500
)

// CLIConfig holds all command-line flags for paragrav-desktop.exe.
type CLIConfig struct {
	DataDir                string
	WebDir                 string
	CoreBin                string
	InstallCore            string
	Port                   int
	CorePort               int
	GatewayPort            int
	LocalAIPort            int
	NoCore                 bool
	Headless               bool
	NativeTitlebar         bool
	AllowMultipleInstances bool
	Theme                  string
	DevTools               bool
	ScreenshotPath         string
	ScreenshotDelayMs      int
	ExitAfterScreenshot    bool
	URLPath                string
	ShowVersion            bool
	CheckUpdate            bool
}

// ParseFlags parses CLI arguments into CLIConfig.
func ParseFlags(args []string) (CLIConfig, error) {
	fs := flag.NewFlagSet("paragrav-desktop", flag.ContinueOnError)
	var cfg CLIConfig

	fs.StringVar(&cfg.DataDir, "data-dir", "", "Isolated Paragrav Desktop data directory (default %LOCALAPPDATA%\\Paragrav)")
	fs.StringVar(&cfg.WebDir, "web-dir", "", "Path to Paragrav web/ directory (auto-resolved if omitted)")
	fs.StringVar(&cfg.CoreBin, "core-bin", "", "Optional path to language_server.exe binary")
	fs.StringVar(&cfg.InstallCore, "install-core", "", "Extract language_server.exe from Antigravity Windows installer into CoreDir and exit")
	fs.IntVar(&cfg.Port, "port", config.DefaultWorkbenchPort, "Workbench HTTP front-door port (0 = ephemeral)")
	fs.IntVar(&cfg.CorePort, "core-port", config.DefaultCorePort, "Core language_server HTTPS port")
	fs.IntVar(&cfg.GatewayPort, "gateway-port", config.DefaultGatewayPort, "System & AI Gateway port")
	fs.IntVar(&cfg.LocalAIPort, "localai-port", config.DefaultLocalAIPort, "Local AI server port")
	fs.BoolVar(&cfg.NoCore, "no-core", false, "Run in Standalone BYOK/Local AI mode without launching language_server.exe")
	fs.BoolVar(&cfg.Headless, "headless", false, "Run all backend/workbench services without opening a Win32 window")
	fs.BoolVar(&cfg.NativeTitlebar, "native-titlebar", false, "Use standard OS caption bar instead of unified Windows 11 integrated titlebar")
	fs.BoolVar(&cfg.AllowMultipleInstances, "allow-multiple-instances", false, "Allow launching multiple GUI instances against the same --data-dir")
	fs.StringVar(&cfg.Theme, "theme", "", "Optional launch theme override (dark|light|system)")
	fs.BoolVar(&cfg.DevTools, "devtools", false, "Open Edge WebView2 DevTools inspector")
	fs.StringVar(&cfg.ScreenshotPath, "screenshot", "", "Capture rendered Win32/WebView2 window PNG to this path")
	fs.IntVar(&cfg.ScreenshotDelayMs, "screenshot-delay-ms", defaultScreenshotDelayMs, "Delay in milliseconds after page load before capturing screenshot")
	fs.BoolVar(&cfg.ExitAfterScreenshot, "exit-after-screenshot", false, "Exit cleanly immediately after capturing --screenshot")
	fs.StringVar(&cfg.URLPath, "url-path", "", "Optional initial workbench URL path override (e.g. /__paragrav_standalone)")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "Print Paragrav Desktop version and exit")
	fs.BoolVar(&cfg.CheckUpdate, "check-update", false, "Check GitHub Releases for a newer Paragrav Desktop version and exit")

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if cfg.ScreenshotDelayMs < 0 {
		cfg.ScreenshotDelayMs = defaultScreenshotDelayMs
	}
	return cfg, nil
}

// VersionString returns the canonical CLI --version banner.
func VersionString() string {
	return fmt.Sprintf("Paragrav Desktop %s (Core target %s)", config.AppVersionName, config.CoreVersion)
}

// BootHooks lets GUI startup share pre-resolved Paths/Prefs, pre-bind the live
// Win32Host, receive live startup status updates for the splash screen, and
// scope RemoteHost listening to loopback in automated tests.
type BootHooks struct {
	Paths               *config.Paths
	Prefs               *config.PrefsStore
	Host                contracts.Win32Host
	OnStatus            func(msg string)
	RemoteHostBindHost  string
	RemoteHostEphemeral bool
}

// RuntimeStatus is written to <LogsDir>/desktop-runtime.json (strictly secret-free).
type RuntimeStatus struct {
	Version        string             `json:"version"`
	CoreVersion    string             `json:"coreVersion"`
	PID            int                `json:"pid"`
	StartedAt      string             `json:"startedAt"`
	Running        bool               `json:"running"`
	Headless       bool               `json:"headless"`
	NativeTitlebar bool               `json:"nativeTitlebar"`
	Mode           contracts.CoreMode `json:"mode"`
	WorkbenchURL   string             `json:"workbenchUrl"`
	StartURL       string             `json:"startUrl"`
	WorkbenchPort  int                `json:"workbenchPort"`
	GatewayPort    int                `json:"gatewayPort"`
	CorePort       int                `json:"corePort"`
	CoreHTTPPort   int                `json:"coreHttpPort,omitempty"`
	LocalAIPort    int                `json:"localAiPort"`
	CorePID        int                `json:"corePid,omitempty"`
	CoreReady      bool               `json:"coreReady"`
	CoreBinary     string             `json:"coreBinary,omitempty"`
	DataDir        string             `json:"dataDir"`
	WebDir         string             `json:"webDir,omitempty"`
	ThemeMode      string             `json:"themeMode"`
	ResolvedTheme  string             `json:"resolvedTheme"`
}

// App owns the full lifecycle of all Paragrav Desktop subsystems.
type App struct {
	Cfg       CLIConfig
	Paths     *config.Paths
	Ports     config.PortPlan
	Tokens    *config.SessionTokens
	Prefs     *config.PrefsStore
	WebDir    string
	Events    *bridge.EventHub
	HostProxy *hostProxy
	Gateway       *gateway.Server
	RemoteHost    *gateway.RemoteHost
	LocalAI       *localai.Service
	Catalogue     *catalogue.Manager
	Core       *core.Supervisor
	OpenCode       *opencode.Supervisor
	OpenCodeDL     *opencode.Downloader
	engineSwitch   *openCodeEngineSwitcher
	Bridge     *bridge.Dispatcher
	RemoteLocalAI  *bridge.RemoteLocalAIBridge
	RemoteTunnel   *tunnel.Manager
	Updater        *updater.Service
	CoreDownloader *core.Downloader
	Workbench      *workbench.Server
	StartURL       string
	NativeStartURL string
	StartedAt      time.Time

	logger        *log.Logger
	logFile       *os.File
	mu            sync.Mutex
	stopOnce      sync.Once
	runtimeFn     string
	byokWatchStop chan struct{}
}

// DesktopRemoteMetadata is written (strictly secret-free) into
// <AppDataDir>/scratch, <AppDataDir>, and <GeminiDir> as
// paragrav-desktop-remote.json so authenticated Paragrav Android Remote clients
// can detect Paragrav Desktop via LanguageServerService/GetStandaloneDir and
// locate its BYOK config & local Gateway port without guessing paths or
// exposing any credentials.
type DesktopRemoteMetadata struct {
	Format           string                   `json:"format"`
	Product          string                   `json:"product"`
	Version          string                   `json:"version"`
	DataDir          string                   `json:"dataDir"`
	BYOKConfigPath   string                   `json:"byokConfigPath"`
	GatewayPort      int                      `json:"gatewayPort"`
	Platform         string                   `json:"platform"`
	LocalAICapable   bool                     `json:"localAiCapable"`
	LocalAIStatePath string                   `json:"localAiStatePath,omitempty"`
	LocalAICmdPath   string                   `json:"localAiCmdPath,omitempty"`
	LocalAIResPath   string                   `json:"localAiResPath,omitempty"`
	AmbientTheme     config.AmbientThemePrefs `json:"ambientTheme"`
	UpdatedAt        string                   `json:"updatedAt"`
}

// StartApp resolves configuration, creates isolated directories, and starts
// Gateway -> LocalAI -> Catalogue -> Core -> Bridge -> Workbench in order.
func StartApp(ctx context.Context, cfg CLIConfig) (*App, error) {
	return StartAppWithHooks(ctx, cfg, BootHooks{})
}

// StartAppWithHooks boots all Paragrav Desktop services using optional pre-loaded
// Paths/Prefs/Win32Host and splash status hooks.
func StartAppWithHooks(ctx context.Context, cfg CLIConfig, hooks BootHooks) (*App, error) {
	reportStatus := func(msg string) {
		if hooks.OnStatus != nil {
			hooks.OnStatus(msg)
		}
	}

	paths := hooks.Paths
	if paths == nil {
		var err error
		paths, err = config.ResolvePaths(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("resolve paths: %w", err)
		}
		if err := paths.EnsureDirs(); err != nil {
			return nil, fmt.Errorf("ensure isolated dirs: %w", err)
		}
	}

	logFile, logger := openDesktopLogger(paths.DesktopLogFile)
	logger.Printf("starting %s (pid=%d, headless=%v, noCore=%v, nativeTitlebar=%v, dataDir=%s)",
		VersionString(), os.Getpid(), cfg.Headless, cfg.NoCore, cfg.NativeTitlebar, paths.DataDir)

	cleanupOnError := func(a *App) {
		if a != nil {
			a.Stop(context.Background())
		} else if logFile != nil {
			_ = logFile.Close()
		}
	}

	prefs := hooks.Prefs
	if prefs == nil {
		var pErr error
		prefs, pErr = config.LoadPrefsStore(paths.PrefsFile)
		if pErr != nil {
			logger.Printf("prefs load warning (using defaults): %v", pErr)
		}
	}

	themeOverride := ""
	if strings.TrimSpace(cfg.Theme) != "" {
		themeOverride = config.NormalizeThemeMode(cfg.Theme)
		if _, uErr := prefs.Update(func(p *config.DesktopPrefs) {
			p.Theme = themeOverride
		}); uErr != nil {
			logger.Printf("prefs theme override save warning: %v", uErr)
		}
	}

	tokens, err := config.GenerateSessionTokens()
	if err != nil {
		cleanupOnError(nil)
		return nil, fmt.Errorf("generate session tokens: %w", err)
	}

	// Resolve non-overlapping loopback ports. When --port=0 is passed (tests),
	// bind workbench ephemerally; otherwise respect preferred port with fallback.
	wbPref := cfg.Port
	if wbPref == 0 {
		ephem, eErr := config.ResolveAvailablePort(0, nil, nil)
		if eErr != nil {
			cleanupOnError(nil)
			return nil, fmt.Errorf("allocate ephemeral workbench port: %w", eErr)
		}
		wbPref = ephem
	}
	gwPref := cfg.GatewayPort
	if gwPref == 0 {
		ephem, eErr := config.ResolveAvailablePort(0, nil, map[int]bool{wbPref: true})
		if eErr != nil {
			cleanupOnError(nil)
			return nil, fmt.Errorf("allocate ephemeral gateway port: %w", eErr)
		}
		gwPref = ephem
	}

	portPlan, err := config.ResolvePortPlan(cfg.CorePort, wbPref, gwPref, cfg.LocalAIPort)
	if err != nil {
		cleanupOnError(nil)
		return nil, fmt.Errorf("resolve port plan: %w", err)
	}

	webDir, webErr := config.ResolveWebDir(cfg.WebDir)
	if webErr != nil {
		logger.Printf("web/ directory not found (Standalone UI available): %v", webErr)
		webDir = ""
	} else {
		logger.Printf("resolved web/ directory: %s", webDir)
	}

	events := bridge.NewEventHub(nil)
	proxy := newHostProxy(paths.WorkspaceDir, cfg.NativeTitlebar, logger)
	var headlessAppRef atomic.Pointer[App]
	if hooks.Host != nil {
		proxy.Set(hooks.Host)
	} else if cfg.Headless {
		curPrefs := prefs.Get()
		proxy.Set(win32.NewHeadlessHost(win32.HeadlessOptions{
			StoragePath:    paths.DataDir,
			InitialDark:    resolveDarkTheme(curPrefs.Theme, win32.ReadSystemTheme()),
			NativeTitlebar: cfg.NativeTitlebar,
			MinimizeToTray: curPrefs.MinimizeToTray,
			ZoomFactor:     curPrefs.ZoomFactor,
			DisableOSCalls: false,
			OnNotificationClick: func(tag string) {
				if a := headlessAppRef.Load(); a != nil {
					a.HandleNotificationClick(tag)
				}
			},
		}))
	}

	app := &App{
		Cfg:       cfg,
		Paths:     paths,
		Ports:     portPlan,
		Tokens:    tokens,
		Prefs:     prefs,
		WebDir:    webDir,
		Events:    events,
		HostProxy: proxy,
		StartedAt: time.Now().UTC(),
		logger:        logger,
		logFile:       logFile,
		runtimeFn:     filepath.Join(paths.LogsDir, "desktop-runtime.json"),
		byokWatchStop: make(chan struct{}),
	}
	headlessAppRef.Store(app)

	// 1. Opt-in LAN Remote Control Host (disabled until user enables QR pairing)
	//    + System & AI Gateway (port 45260).
	remoteHost := gateway.NewRemoteHost(gateway.RemoteHostOptions{
		BindHost:      hooks.RemoteHostBindHost,
		EphemeralPort: hooks.RemoteHostEphemeral,
		AuthModeProvider: func() string {
			if core.IsHybridModeActive(paths) {
				return "hybrid"
			}
			return "byok_only"
		},
		Events: events,
		Logger: func(src, lvl, msg string) {
			logger.Printf("[%s/%s] %s", src, lvl, msg)
		},
	})
	app.RemoteHost = remoteHost
	remoteTunnel := tunnel.NewManager(tunnel.Options{
		InstallDir: filepath.Join(paths.DataDir, "tools", "cloudflared"),
		RemoteHost: remoteHost,
		Logger:     logger.Printf,
	})
	remoteHost.SetOnStop(remoteTunnel.Stop)
	app.RemoteTunnel = remoteTunnel

	reportStatus("Starting AI Gateway...")
	gw, err := gateway.New(gateway.Options{
		Paths:      paths,
		PortPlan:   portPlan,
		Tokens:     tokens,
		Win32:      proxy,
		Events:     events,
		RemoteHost: remoteHost,
	})
	if err != nil {
		cleanupOnError(app)
		return nil, fmt.Errorf("init gateway: %w", err)
	}
	if err := gw.Start(ctx); err != nil {
		cleanupOnError(app)
		return nil, fmt.Errorf("start gateway: %w", err)
	}
	app.Gateway = gw
	app.Ports.GatewayPort = gw.Port()
	logger.Printf("gateway listening on 127.0.0.1:%d", app.Ports.GatewayPort)

	// 2. Local AI service (port 45272) + on-demand CUDA auto-start hook + discovery.
	localAI := localai.NewService(localai.Options{
		Paths:   paths,
		Ports:   app.Ports,
		Gateway: gw,
		Events:  events,
		Win32:   proxy,
	})
	app.LocalAI = localAI
	gw.SetLocalAIEnsurer(localAI)

	// Sync local GGUF models into Gateway's BYOK config synchronously BEFORE
	// Core launches so Boot 1 sees local-huggingface (cloudCodeProxy=true) immediately.
	if err := localAI.SyncBYOKProfile(); err != nil {
		logger.Printf("localai initial BYOK sync warning: %v", err)
	}
	go func() {
		discCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		rt := localAI.DiscoverRuntimes(discCtx)
		logger.Printf("localai discovery: llamaServer=%v ollamaInstalled=%v ollamaRunning=%v",
			rt.LlamaServerInstalled, rt.OllamaInstalled, rt.OllamaRunning)
	}()

	// 3. Catalogue (skills / plugins / MCP) under isolated <GeminiDir>/config/.
	catMgr := catalogue.NewManager(paths, events)
	app.Catalogue = catMgr

	// 4. Core Supervisor (port 45257 unless --no-core; automatic standalone fallback).
	if cfg.NoCore {
		reportStatus("Preparing Standalone Workspace...")
	} else {
		reportStatus(fmt.Sprintf("Starting Paragrav Core v%s...", config.CoreVersion))
	}
	var bridgeRef atomic.Pointer[bridge.Dispatcher]
	coreSup := core.NewSupervisor(core.Options{
		Paths:           paths,
		Ports:           app.Ports,
		Tokens:          tokens,
		Prefs:           prefs,
		WebDir:          webDir,
		ExplicitCoreBin: cfg.CoreBin,
		NoCore:          cfg.NoCore,
		ThemeOverride:   themeOverride,
		Gateway:         gw,
		Win32:           proxy,
		OnLogLine: func(line string) {
			if b := bridgeRef.Load(); b != nil {
				b.ObserveCoreLogLine(line)
			}
		},
		ReadyTimeout: defaultCoreReadyTimeout,
	})
	app.Core = coreSup
	// Startup launch of coreSup/ocSup happens in step 5d below after downloader/prefs wiring.

	// 5. Bridge Dispatcher (all 86 Android + 14 Windows Desktop methods).
	bridgeDisp := bridge.NewDispatcher(bridge.Options{
		Paths:      paths,
		Prefs:      prefs,
		Tokens:     tokens,
		Ports:      app.Ports,
		Events:     events,
		Host:       proxy,
		Window:     proxy,
		RemoteHost: remoteHost,
		Core:       coreSup,
		Gateway:    gw,
		LocalAI:    localAI,
		Catalogue:  catMgr,
		OnUIReady: func() {
			logger.Printf("workbench reported UI ready")
		},
		OnUIError: func(msg string) {
			logger.Printf("workbench reported UI error: %s", msg)
		},
		OnNotification: func(tag, title, body, cascadeID string, silent bool) {
			logger.Printf("[bridge/notification] tag=%q cascadeId=%q title=%q body=%q silent=%v",
				tag, cascadeID, title, body, silent)
		},
		OnAmbientThemeChanged: func(amb config.AmbientThemePrefs) {
			if err := app.WriteRemoteMetadata(); err != nil {
				logger.Printf("[ambient-theme] refresh remote metadata warning: %v", err)
			}
		},
	})
	bridgeRef.Store(bridgeDisp)
	app.Bridge = bridgeDisp

	// 5a. Remote Desktop Local AI & Ambient Theme zero-port scratch IPC channel.
	remoteLocalAI := bridge.NewRemoteLocalAIBridge(bridge.RemoteLocalAIOptions{
		Paths:          paths,
		LocalAI:        localAI,
		Dispatcher:     bridgeDisp,
		Events:         events,
		DesktopVersion: config.AppVersionName,
		OnMetadataRefresh: func() {
			if err := app.WriteRemoteMetadata(); err != nil {
				logger.Printf("[remote-localai] refresh remote metadata warning: %v", err)
			}
		},
		Logger: logger.Printf,
	})
	app.RemoteLocalAI = remoteLocalAI

	// 5b. Built-in GitHub Releases Auto-Updater service.
	upd := updater.NewService(updater.Options{
		Paths:          paths,
		CurrentVersion: config.AppVersionName,
		CoreVersion:    config.CoreVersion,
		Host:           proxy,
		OnRequestRestart: func() {
			if q, ok := proxy.current().(interface{ Quit() }); ok {
				q.Quit()
				return
			}
			proxy.CloseWindow()
		},
		Logger: logger.Printf,
	})
	app.Updater = upd

	// 5c. 1-Click official Windows Core downloader (no Antigravity install needed).
	coreDL := core.NewDownloader(core.DownloaderOptions{
		Paths:  paths,
		Logger: logger.Printf,
	})
	app.CoreDownloader = coreDL

	// 5d. Optional OpenCode engine downloader + supervisor + exclusive switcher.
	ocInstallDir := filepath.Join(paths.DataDir, "engines", "opencode")
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	ocCfgFile := filepath.Join(paths.HomeDir, ".config", "opencode", "opencode.json")
	syncOCConfigFn := func() string {
		byokModels := loadDesktopByokModelEntries(paths.BYOKConfigFile)
		localModels := loadDesktopLocalModelEntries(localAI)
		mcpServers, _ := opencode.ExtractMCPServers(paths.MCPConfigFile)
		ok, err := opencode.SyncFile(opencode.ConfigSyncOptions{
			ConfigFile:  ocCfgFile,
			GatewayPort: app.Ports.GatewayPort,
			LocalAIPort: app.Ports.LocalAIPort,
			ByokModels:  byokModels,
			LocalModels: localModels,
			MCPServers:  mcpServers,
		})
		if err != nil {
			raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			return string(raw)
		}
		if ok {
			_, _ = prefs.Update(func(p *config.DesktopPrefs) {
				p.OpenCodeLastSyncAt = time.Now().UnixMilli()
			})
		}
		raw, _ := json.Marshal(map[string]any{"ok": ok})
		return string(raw)
	}
	openCodeDL := opencode.NewDownloader(opencode.DownloaderOptions{
		InstallDir:  ocInstallDir,
		ExeDir:      exeDir,
		SavedBinary: prefs.Get().OpenCodeBinaryPath,
		HomeDir:     paths.HomeDir,
		GatewayPort: app.Ports.GatewayPort,
		LocalAIPort: app.Ports.LocalAIPort,
		ConfigSync: func(_ string) string {
			return syncOCConfigFn()
		},
		Logger: logger.Printf,
	})
	app.OpenCodeDL = openCodeDL

	var ocSup *opencode.Supervisor
	startOpenCodeIfActive := func() *opencode.Supervisor {
		if cfg.NoCore || prefs.Get().ActiveEngineOrDefault() != "opencode" {
			return nil
		}
		binPath, found := opencode.DiscoverBinary(opencode.DownloaderOptions{
			InstallDir:  ocInstallDir,
			ExeDir:      exeDir,
			SavedBinary: prefs.Get().OpenCodeBinaryPath,
		})
		if !found {
			return nil
		}
		ocSup = opencode.NewSupervisor(opencode.SupervisorOptions{
			BinaryPath:   binPath,
			Port:         app.Ports.OpenCodePort,
			HomeDir:      paths.HomeDir,
			GatewayToken: tokens.GatewayToken,
			GatewayPort:  app.Ports.GatewayPort,
			LocalAIPort:  app.Ports.LocalAIPort,
			ConfigSync: func() {
				syncOCConfigFn()
			},
			Logger: logger.Printf,
		})
		app.OpenCode = ocSup
		if err := ocSup.Start(ctx); err != nil {
			logger.Printf("opencode supervisor start warning: %v", err)
		}
		return ocSup
	}
	ocSup = startOpenCodeIfActive()
	engineSw := &openCodeEngineSwitcher{
		prefs:        prefs,
		coreSup:      coreSup,
		ocSup:        ocSup,
		ocInstallDir: ocInstallDir,
		exeDir:       exeDir,
		homeDir:      paths.HomeDir,
		ocPort:       app.Ports.OpenCodePort,
		gwToken:      tokens.GatewayToken,
		gwPort:       app.Ports.GatewayPort,
		localPort:    app.Ports.LocalAIPort,
		syncConfig:   syncOCConfigFn,
		ctx:          ctx,
		logger:       logger.Printf,
		onSupervisor: func(sup *opencode.Supervisor) {
			app.mu.Lock()
			app.OpenCode = sup
			app.mu.Unlock()
		},
	}
	app.engineSwitch = engineSw
	var ocSvc contracts.OpenCodeService
	if ocSup != nil {
		ocSvc = ocSup
	}
	bridgeDisp.SetOpenCodeServices(ocSvc, openCodeDL, engineSw)
	if ocSup != nil {
		// Skip starting language_server while OpenCode is active (exclusive mode).
	} else if err := coreSup.Start(ctx); err != nil {
		logger.Printf("core supervisor start warning (falling back to standalone): %v", err)
	}

	// 6. Workbench HTTP Front-Door (port 45259).
	reportStatus("Launching Workbench...")
	wb, err := workbench.New(workbench.Options{
		Port:               app.Ports.WorkbenchPort,
		WebDir:             webDir,
		Paths:              paths,
		Ports:              app.Ports,
		Tokens:             tokens,
		Prefs:              prefs,
		Core:               coreSup,
		Gateway:            gw,
		LocalAI:            localAI,
		Bridge:             bridgeDisp,
		Events:             events,
		Notifications:      proxy,
		Updater:            upd,
		CoreDownloader:     coreDL,
		RemoteTunnel:       remoteTunnel,
		OpenCode:           ocSvc,
		OpenCodeDownloader: openCodeDL,
		OpenCodeSwitcher:   engineSw,
		ForceStandalone:    cfg.NoCore || coreSup.Mode() == contracts.CoreModeStandalone,
		NativeTitlebar:     cfg.NativeTitlebar,
	})
	if err != nil {
		cleanupOnError(app)
		return nil, fmt.Errorf("init workbench: %w", err)
	}
	if err := wb.Start(ctx); err != nil {
		cleanupOnError(app)
		return nil, fmt.Errorf("start workbench: %w", err)
	}
	app.Workbench = wb
	app.Ports.WorkbenchPort = wb.Port()
	remoteHost.SetWorkbenchBaseURL(wb.BaseURL())
	remoteHost.SetWorkbenchUICookie(wb.UISessionCookieValue())
	app.StartURL = resolveStartURL(wb, bridgeDisp, cfg.URLPath)
	app.NativeStartURL = wb.WithBootSecret(app.StartURL)
	logger.Printf("workbench listening on %s (startURL=%s)", wb.BaseURL(), app.StartURL)

	// Apply persisted KeepScreenOn state.
	if prefs.Get().KeepScreenOn {
		_ = proxy.SetKeepScreenOn(true)
	}

	// Start non-blocking background GitHub Release checks in interactive GUI sessions.
	if !cfg.Headless && strings.TrimSpace(cfg.ScreenshotPath) == "" {
		upd.StartBackgroundLoop(ctx)
	}

	if err := app.WriteRuntimeStatus(true); err != nil {
		logger.Printf("write desktop-runtime.json warning: %v", err)
	}
	if err := app.WriteRemoteMetadata(); err != nil {
		logger.Printf("write paragrav-desktop-remote.json warning: %v", err)
	}
	if app.RemoteLocalAI != nil {
		app.RemoteLocalAI.Start()
	}
	app.startBYOKExternalSyncWatcher()

	return app, nil
}

// RuntimeSnapshot builds the current secret-free RuntimeStatus snapshot.
func (a *App) RuntimeSnapshot(running bool) RuntimeStatus {
	var coreSt contracts.CoreStatus
	if a.Core != nil {
		coreSt = a.Core.Status()
	}
	wbURL := ""
	if a.Workbench != nil {
		wbURL = a.Workbench.BaseURL()
	}
	themeMode := config.ThemeModeSystem
	resolvedTheme := config.ThemeModeDark
	if a.Bridge != nil {
		themeMode = a.Bridge.GetThemeMode()
		resolvedTheme = a.Bridge.GetResolvedTheme()
	}
	return RuntimeStatus{
		Version:        config.AppVersionName,
		CoreVersion:    config.CoreVersion,
		PID:            os.Getpid(),
		StartedAt:      a.StartedAt.Format(time.RFC3339),
		Running:        running,
		Headless:       a.Cfg.Headless,
		NativeTitlebar: a.Cfg.NativeTitlebar,
		Mode:           coreSt.Mode,
		WorkbenchURL:   wbURL,
		StartURL:       a.StartURL,
		WorkbenchPort:  a.Ports.WorkbenchPort,
		GatewayPort:    a.Ports.GatewayPort,
		CorePort:       coreSt.HTTPSPort,
		CoreHTTPPort:   coreSt.HTTPPort,
		LocalAIPort:    a.Ports.LocalAIPort,
		CorePID:        coreSt.PID,
		CoreReady:      coreSt.Ready,
		CoreBinary:     coreSt.BinaryPath,
		DataDir:        a.Paths.DataDir,
		WebDir:         a.WebDir,
		ThemeMode:      themeMode,
		ResolvedTheme:  resolvedTheme,
	}
}

// WriteRuntimeStatus atomically writes <LogsDir>/desktop-runtime.json without secrets.
func (a *App) WriteRuntimeStatus(running bool) error {
	if a.runtimeFn == "" {
		return nil
	}
	data, err := json.MarshalIndent(a.RuntimeSnapshot(running), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return config.WriteTextFileAtomic(a.runtimeFn, data)
}

// WriteRemoteMetadata atomically writes strictly secret-free remote discovery
// metadata to <AppDataDir>/scratch/paragrav-desktop-remote.json (exact
// GetStandaloneDir path on language_server v2.42.0+),
// <AppDataDir>/paragrav-desktop-remote.json, and
// <GeminiDir>/paragrav-desktop-remote.json.
func (a *App) WriteRemoteMetadata() error {
	if a.Paths == nil {
		return nil
	}
	gwPort := a.Ports.GatewayPort
	if a.Gateway != nil && a.Gateway.Port() > 0 {
		gwPort = a.Gateway.Port()
	}
	ambient := config.DefaultAmbientThemePrefs()
	if a.Bridge != nil {
		ambient = a.Bridge.GetAmbientTheme()
	} else if a.Prefs != nil {
		ambient = config.NormalizeAmbientThemePrefs(a.Prefs.Get().AmbientTheme)
	}
	meta := DesktopRemoteMetadata{
		Format:           "paragrav-desktop-remote-v1",
		Product:          "Paragrav Desktop",
		Version:          config.AppVersionName,
		DataDir:          a.Paths.DataDir,
		BYOKConfigPath:   a.Paths.BYOKConfigFile,
		GatewayPort:      gwPort,
		Platform:         runtime.GOOS,
		LocalAICapable:   a.LocalAI != nil && strings.TrimSpace(a.Paths.RemoteLocalAIStateFile) != "",
		LocalAIStatePath: a.Paths.RemoteLocalAIStateFile,
		LocalAICmdPath:   a.Paths.RemoteLocalAICmdFile,
		LocalAIResPath:   a.Paths.RemoteLocalAIResFile,
		AmbientTheme:     ambient,
		UpdatedAt:        time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	var firstErr error
	for _, dst := range []string{a.Paths.RemoteMetaScratchFile, a.Paths.RemoteMetaFile, a.Paths.RemoteMetaGeminiFile} {
		if strings.TrimSpace(dst) == "" {
			continue
		}
		if wErr := config.WriteTextFileAtomic(dst, data); wErr != nil && firstErr == nil {
			firstErr = wErr
		}
	}
	return firstErr
}

func (a *App) startBYOKExternalSyncWatcher() {
	if a.Gateway == nil || a.byokWatchStop == nil {
		return
	}
	stopCh := a.byokWatchStop
	gw := a.Gateway
	br := a.Bridge
	logger := a.logger
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				changed, err := gw.MaybeReloadAIConfigFromDisk()
				if err != nil {
					if logger != nil {
						logger.Printf("[byok-watch] reload warning: %v", err)
					}
					continue
				}
				if changed && br != nil {
					br.SyncExternalBYOKChange()
				}
			}
		}
	}()
}

// HandleNotificationClick routes a Windows notification click (NIN_BALLOONUSERCLICK
// or headless test trigger) back into Bridge/Events so the workbench focuses the
// associated conversation (tag -> cascadeId).
func (a *App) HandleNotificationClick(tag string) {
	cleanTag := strings.TrimSpace(tag)
	if a.logger != nil {
		a.logger.Printf("[notification] clicked tag=%q", cleanTag)
	}
	if a.Bridge != nil {
		a.Bridge.NotifyNotificationClicked(cleanTag)
		return
	}
	if a.Events != nil {
		a.Events.Publish(contracts.BridgeEvent{
			Callback: bridge.CallbackNotificationClick,
			Args:     []any{cleanTag, ""},
		})
	}
}

// Stop executes clean teardown in strict order:
// Workbench -> Core (zero orphan language_server.exe) -> LocalAI -> Gateway -> Prefs -> RuntimeStatus.
func (a *App) Stop(ctx context.Context) {
	a.stopOnce.Do(func() {
		if ctx == nil {
			ctx = context.Background()
		}
		stopCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()

		a.logger.Printf("shutting down Paragrav Desktop...")

		if a.byokWatchStop != nil {
			close(a.byokWatchStop)
		}
		if a.RemoteLocalAI != nil {
			a.RemoteLocalAI.Stop()
		}
		if a.Events != nil {
			a.Events.SetScriptSink(nil)
		}
		if a.RemoteTunnel != nil {
			a.RemoteTunnel.Stop()
		}
		if a.RemoteHost != nil {
			if err := a.RemoteHost.Stop(stopCtx); err != nil {
				a.logger.Printf("remote host stop warning: %v", err)
			}
		}
		if a.Updater != nil {
			a.Updater.Stop()
		}
		if a.Workbench != nil {
			if err := a.Workbench.Stop(stopCtx); err != nil {
				a.logger.Printf("workbench stop warning: %v", err)
			}
		}
		if a.Core != nil {
			if err := a.Core.Stop(); err != nil {
				a.logger.Printf("core stop warning: %v", err)
			}
		}
		if a.engineSwitch != nil {
			a.engineSwitch.StopOpenCode()
		} else {
			a.mu.Lock()
			oc := a.OpenCode
			a.mu.Unlock()
			if oc != nil {
				oc.Stop()
			}
		}
		if a.Bridge != nil {
			a.Bridge.SetOpenCodeServices(nil, nil, nil)
		}
		if a.LocalAI != nil {
			if err := a.LocalAI.Stop(); err != nil {
				a.logger.Printf("localai stop warning: %v", err)
			}
		}
		if a.Gateway != nil {
			if err := a.Gateway.Stop(stopCtx); err != nil {
				a.logger.Printf("gateway stop warning: %v", err)
			}
		}
		if a.HostProxy != nil {
			_ = a.HostProxy.SetKeepScreenOn(false)
		}
		if a.Prefs != nil {
			if err := a.Prefs.Save(); err != nil {
				a.logger.Printf("prefs save warning: %v", err)
			}
		}
		_ = a.WriteRuntimeStatus(false)
		a.logger.Printf("Paragrav Desktop stopped cleanly")
		if a.logFile != nil {
			_ = a.logFile.Close()
		}
	})
}

func resolveDarkTheme(themeMode, sysTheme string) bool {
	switch config.NormalizeThemeMode(themeMode) {
	case config.ThemeModeDark:
		return true
	case config.ThemeModeLight:
		return false
	default:
		return strings.EqualFold(strings.TrimSpace(sysTheme), config.ThemeModeDark)
	}
}

func resolveStartURL(wb *workbench.Server, br *bridge.Dispatcher, overridePath string) string {
	trimmed := strings.TrimSpace(overridePath)
	if trimmed == "" {
		return wb.StartURL()
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	u, err := url.Parse(wb.BaseURL() + trimmed)
	if err != nil {
		return wb.StartURL()
	}
	q := u.Query()
	if q.Get("hostTheme") == "" && br != nil {
		q.Set("hostTheme", br.GetThemeMode())
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func openDesktopLogger(logPath string) (*os.File, *log.Logger) {
	var writers []io.Writer
	var f *os.File
	if strings.TrimSpace(logPath) != "" {
		if opened, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			f = opened
			writers = append(writers, opened)
		}
	}
	if os.Stderr != nil {
		writers = append(writers, os.Stderr)
	}
	if len(writers) == 0 {
		return f, log.New(io.Discard, "[paragrav] ", log.LstdFlags)
	}
	mw := io.MultiWriter(writers...)
	// Also route Go's stdlib log (used by win32/nav/webview2 diagnostics) into desktop.log.
	log.SetOutput(mw)
	log.SetPrefix("[paragrav] ")
	return f, log.New(mw, "[paragrav] ", log.LstdFlags)
}

// hostProxy allows services started before or concurrently with win32.NewHost
// to hold a stable contracts.Win32Host + contracts.WindowController +
// contracts.NotificationHistory + blobSaver reference that delegates
// transparently to the active host.
type hostProxy struct {
	target         atomic.Pointer[contracts.Win32Host]
	storagePath    string
	nativeTitlebar bool
	logger         *log.Logger
}

var (
	_ contracts.Win32Host           = (*hostProxy)(nil)
	_ contracts.WindowController    = (*hostProxy)(nil)
	_ contracts.NotificationHistory = (*hostProxy)(nil)
)

func newHostProxy(storagePath string, nativeTitlebar bool, logger *log.Logger) *hostProxy {
	return &hostProxy{
		storagePath:    storagePath,
		nativeTitlebar: nativeTitlebar,
		logger:         logger,
	}
}

func (p *hostProxy) Set(h contracts.Win32Host) {
	if h == nil {
		p.target.Store(nil)
		return
	}
	p.target.Store(&h)
}

func (p *hostProxy) current() contracts.Win32Host {
	ptr := p.target.Load()
	if ptr == nil {
		return nil
	}
	return *ptr
}

func (p *hostProxy) currentController() contracts.WindowController {
	h := p.current()
	if h == nil {
		return nil
	}
	wc, _ := h.(contracts.WindowController)
	return wc
}

// --- contracts.WindowController delegation ---

func (p *hostProxy) StartWindowDrag() {
	if wc := p.currentController(); wc != nil {
		wc.StartWindowDrag()
	}
}

func (p *hostProxy) MinimizeWindow() {
	if wc := p.currentController(); wc != nil {
		wc.MinimizeWindow()
	}
}

func (p *hostProxy) ToggleMaximizeWindow() bool {
	if wc := p.currentController(); wc != nil {
		return wc.ToggleMaximizeWindow()
	}
	return false
}

func (p *hostProxy) CloseWindow() {
	if wc := p.currentController(); wc != nil {
		wc.CloseWindow()
	}
}

func (p *hostProxy) IsMaximized() bool {
	if wc := p.currentController(); wc != nil {
		return wc.IsMaximized()
	}
	return false
}

func (p *hostProxy) ToggleFullscreen() bool {
	if wc := p.currentController(); wc != nil {
		return wc.ToggleFullscreen()
	}
	return false
}

func (p *hostProxy) IsFullscreen() bool {
	if wc := p.currentController(); wc != nil {
		return wc.IsFullscreen()
	}
	return false
}

func (p *hostProxy) GetZoomFactor() float64 {
	if wc := p.currentController(); wc != nil {
		return wc.GetZoomFactor()
	}
	return config.DefaultZoomFactor
}

func (p *hostProxy) SetZoomFactor(factor float64) float64 {
	if wc := p.currentController(); wc != nil {
		return wc.SetZoomFactor(factor)
	}
	return config.ClampZoomFactor(factor)
}

func (p *hostProxy) OpenDevTools() error {
	if wc := p.currentController(); wc != nil {
		return wc.OpenDevTools()
	}
	return nil
}

func (p *hostProxy) GetWindowState() contracts.WindowState {
	if wc := p.currentController(); wc != nil {
		return wc.GetWindowState()
	}
	return contracts.WindowState{
		ZoomFactor:     config.DefaultZoomFactor,
		NativeTitlebar: p.nativeTitlebar,
	}
}

// --- contracts.Win32Host delegation ---

func (p *hostProxy) GetSystemTheme() string {
	if h := p.current(); h != nil {
		return h.GetSystemTheme()
	}
	return win32.ReadSystemTheme()
}

func (p *hostProxy) SetTitleBarTheme(dark bool) {
	if h := p.current(); h != nil {
		h.SetTitleBarTheme(dark)
	}
}

func (p *hostProxy) SetKeepScreenOn(enabled bool) error {
	if h := p.current(); h != nil {
		return h.SetKeepScreenOn(enabled)
	}
	return win32.SetKeepScreenOn(enabled)
}

func (p *hostProxy) ReadClipboard() (string, error) {
	if h := p.current(); h != nil {
		return h.ReadClipboard()
	}
	return win32.ReadClipboard()
}

func (p *hostProxy) WriteClipboard(text string) error {
	if h := p.current(); h != nil {
		return h.WriteClipboard(text)
	}
	return win32.WriteClipboard(text)
}

func (p *hostProxy) OpenExternalURL(rawURL string) error {
	if h := p.current(); h != nil {
		return h.OpenExternalURL(rawURL)
	}
	return win32.OpenExternalURL(rawURL)
}

func (p *hostProxy) OpenLocalFile(absPath string) error {
	if h := p.current(); h != nil {
		return h.OpenLocalFile(absPath)
	}
	return win32.OpenLocalFile(absPath)
}

func (p *hostProxy) PickDirectory(title, initialDir string) (string, error) {
	if h := p.current(); h != nil {
		return h.PickDirectory(title, initialDir)
	}
	return win32.PickDirectory(0, title, initialDir)
}

func (p *hostProxy) PickModelFile(title, initialDir string) (string, error) {
	if h := p.current(); h != nil {
		return h.PickModelFile(title, initialDir)
	}
	return win32.PickModelFile(0, title, initialDir)
}

func (p *hostProxy) ShowNotification(tag, title, body string, silent bool) error {
	if p.logger != nil {
		p.logger.Printf("[notification] shown tag=%q title=%q body=%q silent=%v", tag, title, body, silent)
	}
	if h := p.current(); h != nil {
		return h.ShowNotification(tag, title, body, silent)
	}
	return nil
}

func (p *hostProxy) CancelNotification(tag string) error {
	if h := p.current(); h != nil {
		return h.CancelNotification(tag)
	}
	return nil
}

func (p *hostProxy) RecentNotifications(limit int) []contracts.NotificationRecord {
	if h := p.current(); h != nil {
		if hist, ok := h.(contracts.NotificationHistory); ok {
			return hist.RecentNotifications(limit)
		}
	}
	return nil
}

func (p *hostProxy) LastNotification() *contracts.NotificationRecord {
	if h := p.current(); h != nil {
		if hist, ok := h.(contracts.NotificationHistory); ok {
			return hist.LastNotification()
		}
	}
	return nil
}

func (p *hostProxy) IsForeground() bool {
	if h := p.current(); h != nil {
		return h.IsForeground()
	}
	return true
}

func (p *hostProxy) EvalJS(script string) error {
	if h := p.current(); h != nil {
		return h.EvalJS(script)
	}
	return nil
}

func (p *hostProxy) SystemInfo(storagePath string) contracts.SystemInfoSnapshot {
	if h := p.current(); h != nil {
		return h.SystemInfo(storagePath)
	}
	if storagePath == "" {
		storagePath = p.storagePath
	}
	return win32.ReadSystemInfo(storagePath)
}

// SaveBlob satisfies bridge's optional blobSaver interface by delegating to the
// underlying Win32Host (or directly to win32.SaveBlob).
func (p *hostProxy) SaveBlob(base64Data, filename, mimeType string) (string, error) {
	if h := p.current(); h != nil {
		if saver, ok := h.(interface {
			SaveBlob(base64Data, filename, mimeType string) (string, error)
		}); ok {
			return saver.SaveBlob(base64Data, filename, mimeType)
		}
	}
	return win32.SaveBlob(base64Data, filename, mimeType, "")
}

// SetMinimizeToTray satisfies bridge's optional trayMinimizeSetter interface so
// toggling minimizeToTray from JS syncs directly to the native Win32 Host.
func (p *hostProxy) SetMinimizeToTray(enabled bool) {
	if h := p.current(); h != nil {
		if setter, ok := h.(interface{ SetMinimizeToTray(bool) }); ok {
			setter.SetMinimizeToTray(enabled)
		}
	}
}
