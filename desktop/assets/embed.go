// Package assets embeds Paragrav Desktop's static runtime assets (the
// synchronous window.Android bridge shim, Windows desktop ergonomics CSS/JS,
// the Paragrav Standalone BYOK/Local AI UI, and the multi-size Windows .ico).
package assets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"sync"
)

// FS exposes all embedded desktop assets for HTTP serving under /__paragrav_assets/.
//
//go:embed desktop-bridge.js desktop-ergonomics.css desktop-ergonomics.js standalone.html splash.html paragrav.ico
var FS embed.FS

// ParagravICO is the multi-size (16x16, 32x32, 48x48, 256x256) PNG-in-ICO
// Paragrav wing icon for Win32 window titlebar/taskbar loading.
//
//go:embed paragrav.ico
var ParagravICO []byte

// DesktopBridgeJS is the synchronous window.Android / window.AndroidBridge /
// window.Paragrav + window.dialog + EventSource bridge script.
//
//go:embed desktop-bridge.js
var DesktopBridgeJS []byte

// DesktopErgonomicsCSS adapts Paragrav's Gemini 2026 UI for Windows desktop.
//
//go:embed desktop-ergonomics.css
var DesktopErgonomicsCSS []byte

// DesktopErgonomicsJS disables mobile-only touch behaviors on Windows desktop.
//
//go:embed desktop-ergonomics.js
var DesktopErgonomicsJS []byte

// StandaloneHTML is Paragrav Desktop's Gemini 2026 Standalone BYOK / Local AI UI.
//
//go:embed standalone.html
var StandaloneHTML []byte

// SplashHTML is Paragrav Desktop's instant zero-flash themed startup splash.
//
//go:embed splash.html
var SplashHTML []byte

var (
	assetVersionOnce sync.Once
	assetVersionVal  string
)

// AssetVersion returns a deterministic 12-hex content hash of the embedded
// desktop assets for cache-busting query parameters.
func AssetVersion() string {
	assetVersionOnce.Do(func() {
		h := sha256.New()
		h.Write(DesktopBridgeJS)
		h.Write([]byte{0})
		h.Write(DesktopErgonomicsCSS)
		h.Write([]byte{0})
		h.Write(DesktopErgonomicsJS)
		h.Write([]byte{0})
		h.Write(StandaloneHTML)
		h.Write([]byte{0})
		h.Write(SplashHTML)
		h.Write([]byte{0})
		h.Write(ParagravICO)
		assetVersionVal = hex.EncodeToString(h.Sum(nil))[:12]
	})
	return assetVersionVal
}
