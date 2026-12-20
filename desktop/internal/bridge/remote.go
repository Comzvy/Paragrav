package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"paragrav-desktop/internal/config"
)

const maxRemoteDesktops = 20

var validHostnameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// NormalizeRemoteURL unwraps paragrav://, antigravity://, and Google continue/url redirects
// and returns a validated http(s) URL, or "" if invalid.
func NormalizeRemoteURL(raw string) string {
	current := strings.TrimSpace(raw)
	if current == "" {
		return ""
	}
	for depth := 0; depth < 4; depth++ {
		u, err := url.Parse(current)
		if err != nil {
			break
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme == "paragrav" || scheme == "antigravity" {
			if inner := strings.TrimSpace(u.Query().Get("url")); inner != "" {
				current = inner
				continue
			}
			break
		}
		if scheme == "https" || scheme == "http" {
			cont := strings.TrimSpace(u.Query().Get("continue"))
			if cont == "" {
				cont = strings.TrimSpace(u.Query().Get("url"))
			}
			if strings.HasPrefix(cont, "https://") || strings.HasPrefix(cont, "http://") {
				current = cont
				continue
			}
		}
		break
	}
	u, err := url.Parse(current)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "https" && scheme != "http") || strings.TrimSpace(u.Hostname()) == "" {
		return ""
	}
	return u.String()
}

// DirectInstanceIDFromURL returns a deterministic, secret-free `direct-<12hex>` ID
// when raw is an http(s) Direct / LAN Remote pairing URL containing a valid
// `remote_token` query parameter, or "" otherwise.
func DirectInstanceIDFromURL(raw string) string {
	norm := NormalizeRemoteURL(raw)
	if norm == "" {
		return ""
	}
	u, err := url.Parse(norm)
	if err != nil || u == nil {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if u.User != nil {
		return ""
	}
	tok := strings.TrimSpace(u.Query().Get("remote_token"))
	if len(tok) < 16 || len(tok) > 256 {
		return ""
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		valid := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~'
		if !valid {
			return ""
		}
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return ""
	}
	port := 80
	if scheme == "https" {
		port = 443
	}
	if ps := u.Port(); ps != "" {
		p, pErr := strconv.Atoi(ps)
		if pErr != nil || p < 1 || p > 65535 {
			return ""
		}
		port = p
	}
	canonicalHost := host
	if strings.Contains(host, ":") {
		canonicalHost = "[" + host + "]"
	}
	canonicalOrigin := fmt.Sprintf("%s://%s:%d", scheme, canonicalHost, port)
	sum := sha256.Sum256([]byte(canonicalOrigin))
	return "direct-" + hex.EncodeToString(sum[:6])
}

// ExtractInstanceID extracts a remote desktop instance UUID from a raw UUID,
// Cloud Relay URL, or Direct / LAN Remote pairing URL (`?remote_token=...`).
func ExtractInstanceID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if directID := DirectInstanceIDFromURL(trimmed); directID != "" {
		return directID
	}
	if !strings.Contains(trimmed, "://") && !strings.Contains(trimmed, "/") && !strings.Contains(trimmed, " ") && len(trimmed) >= 8 {
		return trimmed
	}
	norm := NormalizeRemoteURL(trimmed)
	if norm == "" {
		return ""
	}
	u, err := url.Parse(norm)
	if err != nil {
		return ""
	}
	if idx := strings.Index(u.Path, "/r/"); idx >= 0 {
		rest := u.Path[idx+3:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			return rest[:slash]
		}
		return rest
	}
	return ""
}

func sanitizeLanHostOverride(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	if len(trimmed) > 253 {
		return "", false
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' || c == '?' || c == '#' || c == '@' {
			return "", false
		}
	}
	// Strip optional IPv6 brackets for validation.
	unbracketed := trimmed
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		unbracketed = trimmed[1 : len(trimmed)-1]
	}
	if ip := net.ParseIP(unbracketed); ip != nil {
		return trimmed, true
	}
	if strings.Contains(trimmed, "..") || !validHostnameRe.MatchString(trimmed) {
		return "", false
	}
	return trimmed, true
}

func buildRemoteConfigJSON(prefsStore *config.PrefsStore) string {
	var prefs config.DesktopPrefs
	if prefsStore != nil {
		prefs = prefsStore.Get()
	} else {
		prefs = config.DefaultDesktopPrefs()
	}

	desktops := make([]map[string]any, 0, len(prefs.RemoteConfigs))
	for _, entry := range prefs.RemoteConfigs {
		u := entry.URL
		if u == "" && entry.UUID != "" {
			u = "https://antigravity.google/remote/r/" + entry.UUID
		}
		desktops = append(desktops, map[string]any{
			"id":              entry.ID,
			"name":            entry.Name,
			"url":             u,
			"instanceId":      entry.UUID,
			"uuid":            entry.UUID,
			"addedAt":         entry.LastConnected,
			"lastConnectedAt": entry.LastConnected,
		})
	}
	b, err := json.Marshal(map[string]any{
		"ok":              true,
		"openInApp":       true,
		"lastUuid":        prefs.RemotePrefs.LastRemoteUUID,
		"byokMode":        prefs.RemotePrefs.ByokMode,
		"byokAutoSync":    prefs.RemotePrefs.ByokAutoSync,
		"lanHostOverride": prefs.RemotePrefs.LanHostOverride,
		"desktops":        desktops,
	})
	if err != nil {
		return `{"ok":true,"openInApp":true,"lastUuid":"","desktops":[]}`
	}
	return string(b)
}

func saveRemoteDesktopJSON(prefsStore *config.PrefsStore, rawJSON string) string {
	var input map[string]any
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		trimmed = "{}"
	}
	if err := json.Unmarshal([]byte(trimmed), &input); err != nil || input == nil {
		return `{"ok":false,"error":"Invalid Remote Control JSON"}`
	}

	rawURL := strings.TrimSpace(mapString(input, "url"))
	normURL := ""
	if rawURL != "" {
		normURL = NormalizeRemoteURL(rawURL)
	}
	instanceID := strings.TrimSpace(mapString(input, "instanceId"))
	if instanceID == "" {
		instanceID = strings.TrimSpace(mapString(input, "uuid"))
	}
	if instanceID == "" && normURL != "" {
		instanceID = ExtractInstanceID(normURL)
	}
	if instanceID == "" && rawURL != "" {
		instanceID = ExtractInstanceID(rawURL)
	}
	if instanceID == "" {
		return `{"ok":false,"error":"Invalid Remote Control URL or Desktop UUID"}`
	}

	reqID := strings.TrimSpace(mapString(input, "id"))
	name := strings.TrimSpace(mapString(input, "name"))
	if name == "" {
		shortID := instanceID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		name = "Desktop (" + shortID + ")"
	}
	if normURL == "" {
		normURL = "https://antigravity.google/remote/r/" + instanceID
	}

	now := time.Now().UnixMilli()
	lastConn := now
	if v, ok := input["lastConnectedAt"].(float64); ok && v > 0 {
		lastConn = int64(v)
	}
	if reqID == "" {
		if gen, err := config.GenerateUUIDv4(); err == nil {
			reqID = gen
		} else {
			reqID = instanceID
		}
	}

	if prefsStore != nil {
		_, err := prefsStore.Update(func(p *config.DesktopPrefs) {
			nextEntry := config.RemoteDesktopEntry{
				ID:            reqID,
				Name:          name,
				UUID:          instanceID,
				URL:           normURL,
				LastConnected: lastConn,
			}
			nextList := make([]config.RemoteDesktopEntry, 0, min(len(p.RemoteConfigs)+1, maxRemoteDesktops))
			nextList = append(nextList, nextEntry)
			for _, old := range p.RemoteConfigs {
				if len(nextList) >= maxRemoteDesktops {
					break
				}
				if (reqID != "" && old.ID == reqID) || (instanceID != "" && old.UUID == instanceID) {
					if old.ID != "" && mapString(input, "id") == "" {
						nextList[0].ID = old.ID
					}
					continue
				}
				nextList = append(nextList, old)
			}
			p.RemoteConfigs = nextList
		})
		if err != nil {
			return marshalErrJSON(err.Error())
		}
	}
	return buildRemoteConfigJSON(prefsStore)
}

func deleteRemoteDesktopByID(prefsStore *config.PrefsStore, id string) string {
	target := strings.TrimSpace(id)
	if prefsStore != nil && target != "" {
		_, err := prefsStore.Update(func(p *config.DesktopPrefs) {
			nextList := make([]config.RemoteDesktopEntry, 0, len(p.RemoteConfigs))
			for _, item := range p.RemoteConfigs {
				if item.ID == target || item.UUID == target {
					continue
				}
				nextList = append(nextList, item)
			}
			p.RemoteConfigs = nextList
		})
		if err != nil {
			return marshalErrJSON(err.Error())
		}
	}
	return buildRemoteConfigJSON(prefsStore)
}

func setRemotePreferencesJSON(prefsStore *config.PrefsStore, rawJSON string) string {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" || trimmed == "{}" {
		return buildRemoteConfigJSON(prefsStore)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return `{"ok":false,"error":"Invalid Remote preferences JSON"}`
	}

	var validationErr string
	if prefsStore != nil {
		_, err := prefsStore.Update(func(p *config.DesktopPrefs) {
			if rawMode, ok := obj["byokMode"].(string); ok {
				if strings.EqualFold(strings.TrimSpace(rawMode), "lan") {
					p.RemotePrefs.ByokMode = "lan"
				} else {
					p.RemotePrefs.ByokMode = "loopback"
				}
			} else if rawMode, ok := obj["mode"].(string); ok {
				if strings.EqualFold(strings.TrimSpace(rawMode), "lan") {
					p.RemotePrefs.ByokMode = "lan"
				} else {
					p.RemotePrefs.ByokMode = "loopback"
				}
			}
			if v, ok := obj["byokAutoSync"].(bool); ok {
				p.RemotePrefs.ByokAutoSync = v
			} else if v, ok := obj["autoSync"].(bool); ok {
				p.RemotePrefs.ByokAutoSync = v
			}
			if rawLast, ok := obj["lastUuid"].(string); ok {
				p.RemotePrefs.LastRemoteUUID = strings.TrimSpace(rawLast)
			} else if rawLast, ok := obj["lastRemoteUuid"].(string); ok {
				p.RemotePrefs.LastRemoteUUID = strings.TrimSpace(rawLast)
			}
			if rawHost, exists := obj["lanHostOverride"]; exists {
				if rawHost == nil {
					p.RemotePrefs.LanHostOverride = ""
				} else if hostStr, ok := rawHost.(string); ok {
					cleanHost, valid := sanitizeLanHostOverride(hostStr)
					if !valid {
						validationErr = "Invalid LAN host override. Enter an IPv4 address, IPv6 address, or hostname without spaces or URL paths."
						return
					}
					p.RemotePrefs.LanHostOverride = cleanHost
				}
			}
		})
		if validationErr != "" {
			return marshalErrJSON(validationErr)
		}
		if err != nil {
			return marshalErrJSON(err.Error())
		}
	}
	return buildRemoteConfigJSON(prefsStore)
}

func localWorkspaceStateMap() map[string]any {
	return map[string]any{
		"ok":              true,
		"activeWorkspace": "local",
		"connected":       false,
		"uuid":            "",
		"name":            "",
	}
}

func localWorkspaceStateJSON() string {
	return `{"ok":true,"activeWorkspace":"local","connected":false,"uuid":"","name":""}`
}

func mapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func marshalErrJSON(msg string) string {
	b, err := json.Marshal(map[string]any{
		"ok":    false,
		"error": msg,
	})
	if err != nil {
		return `{"ok":false,"error":"error"}`
	}
	return string(b)
}
