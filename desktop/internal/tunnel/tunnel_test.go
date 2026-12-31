package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractTryCloudflareURL(t *testing.T) {
	line := `2026-12-31T02:15:00Z INF |  https://Alpha-Beta-123.trycloudflare.com  |`
	got := ExtractTryCloudflareURL(line)
	if got != "https://alpha-beta-123.trycloudflare.com" {
		t.Fatalf("got %q, want https://alpha-beta-123.trycloudflare.com", got)
	}
	if bad := ExtractTryCloudflareURL("http://foo.trycloudflare.com"); bad != "" {
		t.Fatalf("expected http URL rejected, got %q", bad)
	}
	if none := ExtractTryCloudflareURL("https://example.com"); none != "" {
		t.Fatalf("expected non-trycloudflare URL ignored, got %q", none)
	}
}

func TestIsAllowedDownloadURL(t *testing.T) {
	valid := []string{
		"https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-amd64.exe",
		"https://objects.githubusercontent.com/abc/cloudflared.exe",
		"https://release-assets.githubusercontent.com/xyz/cloudflared.exe",
	}
	for _, u := range valid {
		if !IsAllowedDownloadURL(u, false) {
			t.Errorf("expected allowed URL: %s", u)
		}
	}
	invalid := []string{
		"http://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-amd64.exe",
		"https://evil.example.com/cloudflared.exe",
		"http://127.0.0.1:8080/cloudflared.exe",
		"javascript:alert(1)",
	}
	for _, u := range invalid {
		if IsAllowedDownloadURL(u, false) {
			t.Errorf("expected blocked URL: %s", u)
		}
	}
	if !IsAllowedDownloadURL("http://127.0.0.1:8080/cloudflared.exe", true) {
		t.Errorf("expected loopback allowed when allowTestHosts=true")
	}
}

func TestParseTailscaleServeAndStatusJSON(t *testing.T) {
	serveJSON := []byte(`{
		"TCP": {"443": {"HTTPS": true}},
		"Web": {
			"my-pc.tailnet.ts.net:443": {
				"Handlers": {
					"/": {"Proxy": "http://127.0.0.1:45263"}
				}
			},
			"other.tailnet.ts.net:443": {
				"Handlers": {
					"/": {"Proxy": "http://127.0.0.1:9999"}
				}
			}
		}
	}`)
	if got := ParseTailscaleServeStatusJSON(serveJSON, 45263); got != "https://my-pc.tailnet.ts.net" {
		t.Fatalf("got %q, want https://my-pc.tailnet.ts.net", got)
	}
	if miss := ParseTailscaleServeStatusJSON(serveJSON, 45270); miss != "" {
		t.Fatalf("expected no match for 45270, got %q", miss)
	}

	statusJSON := []byte(`{
		"Self": {
			"DNSName": "My-PC.Tailnet.ts.net.",
			"TailscaleIPs": ["fd7a:115c:a1e0::1", "100.88.12.34"]
		}
	}`)
	dns, ip := ParseTailscaleStatusJSON(statusJSON)
	if dns != "my-pc.tailnet.ts.net" || ip != "100.88.12.34" {
		t.Fatalf("got dns=%q ip=%q, want my-pc.tailnet.ts.net / 100.88.12.34", dns, ip)
	}
}

func TestStartFailsWhenRemoteHostDisabled(t *testing.T) {
	m := NewManager(Options{
		InstallDir: t.TempDir(),
		TargetPortFn: func() (bool, int) {
			return false, 45263
		},
		DiscoverBinaryFn: func() string { return "" },
		DetectTailscaleFn: func(_ context.Context, _ int) TailscaleInfo {
			return TailscaleInfo{Installed: true, ServeURL: "https://pc.ts.net"}
		},
	})
	_ = m.DetectJSON(context.Background())

	var st Status
	if err := json.Unmarshal([]byte(m.StartJSON(context.Background())), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if st.OK || st.State != StateError || !strings.Contains(st.LastError, "Enable Direct / LAN Remote Control") {
		t.Fatalf("unexpected start response: %+v", st)
	}
	if st.TailscaleServeURL != "https://pc.ts.net" {
		t.Fatalf("expected cached Tailscale Serve URL preserved, got %+v", st)
	}
}

func TestDownloadCloudflaredValidationAndAtomicWrite(t *testing.T) {
	goodPayload := append([]byte("MZ"), make([]byte, 2048)...)
	badPayload := append([]byte("NO"), make([]byte, 2048)...)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good.exe":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(goodPayload)
		case "/bad.exe":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(badPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	mGood := NewManager(Options{
		InstallDir:     dir,
		DownloadURL:    srv.URL + "/good.exe",
		AllowTestHosts: true,
		MinBinaryBytes: 512,
		TargetPortFn:   func() (bool, int) { return true, 45263 },
	})
	gotPath, err := mGood.downloadCloudflared(context.Background(), 1)
	if err != nil {
		t.Fatalf("expected good download to succeed, got %v", err)
	}
	info, err := os.Stat(gotPath)
	if err != nil || info.Size() != int64(len(goodPayload)) {
		t.Fatalf("unexpected downloaded file stat: info=%v err=%v", info, err)
	}

	dirBad := t.TempDir()
	mBad := NewManager(Options{
		InstallDir:     dirBad,
		DownloadURL:    srv.URL + "/bad.exe",
		AllowTestHosts: true,
		MinBinaryBytes: 512,
		TargetPortFn:   func() (bool, int) { return true, 45263 },
	})
	if strings.HasSuffix(strings.ToLower(filepath.Join(dirBad, mBad.binaryFileName())), ".exe") {
		if _, err := mBad.downloadCloudflared(context.Background(), 1); err == nil {
			t.Fatal("expected non-MZ .exe download to fail")
		}
	}
}

func TestManagerDetectAndStopIdempotent(t *testing.T) {
	m := NewManager(Options{
		InstallDir:       t.TempDir(),
		TargetPortFn:     func() (bool, int) { return true, 45263 },
		DiscoverBinaryFn: func() string { return "" },
		DetectTailscaleFn: func(_ context.Context, port int) TailscaleInfo {
			if port != 45263 {
				t.Errorf("unexpected port passed to detect: %d", port)
			}
			return TailscaleInfo{
				Installed: true,
				ServeURL:  "https://workstation.tail.ts.net",
				DNSName:   "workstation.tail.ts.net",
				IP:        "100.64.1.2",
			}
		},
	})
	var st Status
	if err := json.Unmarshal([]byte(m.DetectJSON(context.Background())), &st); err != nil {
		t.Fatalf("unmarshal detect: %v", err)
	}
	if !st.OK || !st.TailscaleInstalled || st.TailscaleServeURL != "https://workstation.tail.ts.net" {
		t.Fatalf("unexpected detect status: %+v", st)
	}
	if err := json.Unmarshal([]byte(m.StopJSON()), &st); err != nil {
		t.Fatalf("unmarshal stop: %v", err)
	}
	if !st.OK || st.State != StateIdle || st.Running {
		t.Fatalf("unexpected stop status: %+v", st)
	}
	// Ensure status cache check doesn't panic.
	_ = m.StatusJSON(context.Background())
	time.Sleep(10 * time.Millisecond)
}
