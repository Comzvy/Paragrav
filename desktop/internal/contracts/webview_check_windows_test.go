//go:build windows

package contracts

import (
	"testing"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// TestWebView2AndWin32ToolchainSmoke verifies that wailsapp/go-webview2 and
// golang.org/x/sys/windows compile cleanly with CGO_ENABLED=0 and that the
// installed Evergreen WebView2 runtime is discoverable on this Windows host.
func TestWebView2AndWin32ToolchainSmoke(t *testing.T) {
	if pid := windows.GetCurrentProcessId(); pid == 0 {
		t.Fatal("windows.GetCurrentProcessId returned 0")
	}
	ch := edge.NewChromium()
	if ch == nil {
		t.Fatal("edge.NewChromium returned nil")
	}
	ver, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || ver == "" {
		t.Fatalf("WebView2 runtime not detected: ver=%q err=%v", ver, err)
	}
	t.Logf("Detected WebView2 Runtime version=%s (UsingGoWebview2Loader=%v)", ver, webviewloader.UsingGoWebview2Loader)
}
