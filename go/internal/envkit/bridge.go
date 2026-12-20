package envkit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const GatewayTokenHeader = "X-Agy-Gateway-Token"

func candidateLogDirs() []string {
	var dirs []string
	if h := os.Getenv("HOME"); h != "" {
		dirs = append(dirs, filepath.Join(h, "logs"))
	} else if prefix := os.Getenv("PREFIX"); prefix != "" {
		dirs = append(dirs, filepath.Join(filepath.Dir(prefix), "logs"))
	}
	if paths, err := LoadPaths("", ""); err == nil && paths["app_root"] != "" {
		dirs = append(dirs, filepath.Join(paths["app_root"], "logs"))
	}
	if os.Getenv("DEV_MODE") == "1" || os.Getenv("AGY_APPLICATION_ID") == "com.paragrav.dev" {
		dirs = append(dirs, "/data/user/0/com.paragrav.dev/files/logs")
	} else {
		dirs = append(dirs,
			"/data/user/0/com.paragrav.dev/files/logs",
			"/data/user/0/com.paragrav/files/logs",
		)
	}
	return dirs
}

func isLoopbackGatewayURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// ResolveGatewayURL returns the active loopback SystemGatewayServer URL.
func ResolveGatewayURL() string {
	if envURL, ok := os.LookupEnv("AGY_GATEWAY_URL"); ok && isLoopbackGatewayURL(envURL) {
		return strings.TrimSpace(envURL)
	}
	for _, dir := range candidateLogDirs() {
		pfile := filepath.Join(dir, "gateway.port")
		if raw, err := os.ReadFile(pfile); err == nil {
			p := strings.TrimSpace(string(raw))
			if n, err := strconv.Atoi(p); err == nil && n >= 1 && n <= 65535 {
				return fmt.Sprintf("http://127.0.0.1:%d/gateway", n)
			}
		}
	}
	isDev := os.Getenv("DEV_MODE") == "1" ||
		os.Getenv("AGY_APPLICATION_ID") == "com.paragrav.dev" ||
		strings.Contains(os.Getenv("HOME"), "com.paragrav.dev")
	if isDev {
		return "http://127.0.0.1:45261/gateway"
	}
	return "http://127.0.0.1:45260/gateway"
}

func readTokenFromDirsOnly(dirs []string) string {
	seen := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if _, dup := seen[dir]; dup {
			continue
		}
		seen[dir] = struct{}{}
		tfile := filepath.Join(dir, "gateway.token")
		if raw, err := os.ReadFile(tfile); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// ResolveGatewayToken resolves the 0600 gateway auth token from env or gateway.token files.
func ResolveGatewayToken(preferredDirs []string) string {
	if tok := strings.TrimSpace(os.Getenv("AGY_GATEWAY_TOKEN")); tok != "" {
		return tok
	}
	dirs := append(append([]string(nil), preferredDirs...), candidateLogDirs()...)
	return readTokenFromDirsOnly(dirs)
}

var loopbackTransport = &http.Transport{
	Proxy:           nil, // Never route loopback IPC through HTTP_PROXY
	MaxIdleConns:    8,
	IdleConnTimeout: 30 * time.Second,
}

func loopbackHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		Transport:     loopbackTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func postGatewayJSON(url string, body []byte, token string, timeout time.Duration) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(GatewayTokenHeader, token)
	}
	resp, err := loopbackHTTPClient(timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SendCommand dispatches a typed JSON command envelope to the Android System Gateway.
// When gatewayURL is empty, automatically retries the alternate dev/prod port (45260 <-> 45261).
func SendCommand(command string, payload map[string]any, gatewayURL, gatewayToken string) map[string]any {
	url := gatewayURL
	if url == "" {
		url = ResolveGatewayURL()
	}
	if payload == nil {
		payload = map[string]any{}
	}
	packet := map[string]any{
		"command": command,
		"payload": payload,
	}
	data, err := json.Marshal(packet)
	if err != nil {
		return map[string]any{
			"ok":       false,
			"fallback": true,
			"error":    fmt.Sprintf("failed to encode gateway packet: %v", err),
			"packet":   packet,
		}
	}

	tok := strings.TrimSpace(gatewayToken)
	if tok == "" && gatewayToken == "" {
		tok = ResolveGatewayToken(nil)
	}

	res, err := postGatewayJSON(url, data, tok, 1*time.Second)
	if err == nil {
		return res
	}

	if gatewayURL == "" {
		altURL := "http://127.0.0.1:45261/gateway"
		altDirs := []string{"/data/user/0/com.paragrav.dev/files/logs"}
		if strings.Contains(url, ":45261/") {
			altURL = "http://127.0.0.1:45260/gateway"
			altDirs = []string{"/data/user/0/com.paragrav/files/logs"}
		}
		// Never leak the active app's AGY_GATEWAY_TOKEN or active token file to an alternate port.
		altTok := strings.TrimSpace(gatewayToken)
		if altTok == "" {
			altTok = readTokenFromDirsOnly(altDirs)
		}
		if altTok != "" {
			if altRes, altErr := postGatewayJSON(altURL, data, altTok, 1*time.Second); altErr == nil {
				return altRes
			}
		}
	}

	return map[string]any{
		"ok":       false,
		"fallback": true,
		"error":    err.Error(),
		"packet":   packet,
	}
}

// FetchFromGateway performs an authenticated GET request to a gateway sub-endpoint.
func FetchFromGateway(url string) map[string]any {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "agy-logs")
	if tok := ResolveGatewayToken(nil); tok != "" {
		req.Header.Set(GatewayTokenHeader, tok)
	}
	resp, err := loopbackHTTPClient(1 * time.Second).Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&out); err != nil {
		return nil
	}
	return out
}

// Typed Gateway command helpers matching modules/env/bridge/commands.py.

func Notify(title, message string, progress *int, tag, channel string, ongoing bool) map[string]any {
	if tag == "" {
		tag = "agy_status"
	}
	if channel == "" {
		channel = "agy_tasks"
	}
	payload := map[string]any{
		"action":  "post",
		"title":   title,
		"message": message,
		"tag":     tag,
		"channel": channel,
	}
	if progress != nil {
		p := *progress
		if p < 0 {
			p = 0
		} else if p > 100 {
			p = 100
		}
		payload["progress"] = p
	}
	if ongoing {
		payload["ongoing"] = true
	}
	return SendCommand("notify", payload, "", "")
}

func CancelNotify(tag string, notificationID int) map[string]any {
	if tag == "" {
		tag = "agy_status"
	}
	if notificationID == 0 {
		notificationID = 1001
	}
	return SendCommand("notify", map[string]any{"action": "cancel", "tag": tag, "id": notificationID}, "", "")
}

func OpenURL(url string) map[string]any {
	return SendCommand("open_url", map[string]any{"url": url}, "", "")
}

func Wakelock(acquire bool, tag string) map[string]any {
	if tag == "" {
		tag = "agy_task"
	}
	action := "release"
	if acquire {
		action = "acquire"
	}
	return SendCommand("wakelock", map[string]any{"action": action, "tag": tag}, "", "")
}

func ClipboardSet(text string) map[string]any {
	return SendCommand("clipboard", map[string]any{"action": "set", "text": text}, "", "")
}

func ClipboardGet() map[string]any {
	return SendCommand("clipboard", map[string]any{"action": "get"}, "", "")
}

func SystemInfo() map[string]any {
	return SendCommand("system_info", nil, "", "")
}
