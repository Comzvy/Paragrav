package catalogue

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"paragrav-desktop/internal/config"
)

const (
	// KeepExistingSentinel instructs MCP update operations to keep an existing secret value.
	KeepExistingSentinel = "__AGY_KEEP_EXISTING__"
	// RedactedPlaceholder replaces sensitive values when projecting MCP configs to the UI.
	RedactedPlaceholder = "<redacted>"

	maxMcpConfigBytes   = 2 * 1024 * 1024
	maxMcpArgsCount     = 32
	maxMcpArgLength     = 1024
	maxMcpMapEntries    = 64
	maxMcpValueLength   = 8192
	maxMcpURLLength     = 2048
	maxMcpCommandLength = 512
	maxMcpCwdLength     = 1024
)

var (
	validMcpIDRe     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	validEnvKeyRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	validHeaderKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

	forbiddenMcpKeys = map[string]bool{
		".":           true,
		"..":          true,
		"__proto__":   true,
		"constructor": true,
		"prototype":   true,
	}

	allowedBareCommands = map[string]bool{
		"npx":         true,
		"npx.cmd":     true,
		"node":        true,
		"node.exe":    true,
		"python3":     true,
		"python3.exe": true,
		"python":      true,
		"python.exe":  true,
		"uvx":         true,
		"uvx.exe":     true,
		"uv":          true,
		"uv.exe":      true,
	}

	blockedShellNames = map[string]bool{
		"sh":             true,
		"bash":           true,
		"dash":           true,
		"ash":            true,
		"zsh":            true,
		"ksh":            true,
		"csh":            true,
		"tcsh":           true,
		"fish":           true,
		"su":             true,
		"sudo":           true,
		"rish":           true,
		"env":            true,
		"xargs":          true,
		"cmd":            true,
		"cmd.exe":        true,
		"powershell":     true,
		"powershell.exe": true,
		"pwsh":           true,
		"pwsh.exe":       true,
		"wscript":        true,
		"wscript.exe":    true,
		"cscript":        true,
		"cscript.exe":    true,
		"mshta":          true,
		"mshta.exe":      true,
		"rundll32":       true,
		"rundll32.exe":   true,
		"regsvr32":       true,
		"regsvr32.exe":   true,
	}

	loopbackHosts = map[string]bool{
		"127.0.0.1": true,
		"localhost": true,
		"::1":       true,
		"[::1]":     true,
	}

	dangerousEnvKeys = map[string]bool{
		"PATH":            true,
		"PATHEXT":         true,
		"COMSPEC":         true,
		"LD_PRELOAD":      true,
		"LD_LIBRARY_PATH": true,
		"NODE_OPTIONS":    true,
		"PYTHONPATH":      true,
		"PYTHONSTARTUP":   true,
		"BASH_ENV":        true,
		"ENV":             true,
		"IFS":             true,
		"PERL5OPT":        true,
		"RUBYOPT":         true,
		"UV_PYTHON":       true,
	}

	sensitiveFlagEqualsRe = regexp.MustCompile(
		`(?i)^((?:--?(?:[a-z0-9_-]*(?:api[-_]?key|access[-_]?token|auth[-_]?token|` +
			`refresh[-_]?token|client[-_]?secret|private[-_]?key|bearer|` +
			`token|secret|password|passwd|auth|credential|dsn|` +
			`connection[-_]?string|database[-_]?url|db[-_]?url|headers?)[a-z0-9_-]*|` +
			`(?:[a-z0-9_-]*[-_])?(?:key|pwd|pat|sig|signature|cookie|session)(?:[-_][a-z0-9_-]*)?)|(?-i:-H))=)(.*)$`,
	)
	sensitiveFlagNameRe = regexp.MustCompile(
		`(?i)^(--?(?:[a-z0-9_-]*(?:api[-_]?key|access[-_]?token|auth[-_]?token|` +
			`refresh[-_]?token|client[-_]?secret|private[-_]?key|bearer|` +
			`token|secret|password|passwd|auth|credential|dsn|` +
			`connection[-_]?string|database[-_]?url|db[-_]?url|headers?)[a-z0-9_-]*|` +
			`(?:[a-z0-9_-]*[-_])?(?:key|pwd|pat|sig|signature|cookie|session)(?:[-_][a-z0-9_-]*)?)|(?-i:-H))$`,
	)
	sensitiveEnvStyleArgRe = regexp.MustCompile(
		`(?i)^([A-Za-z_][A-Za-z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|PAT|AUTH|CREDENTIAL|COOKIE|SESSION|SIGNATURE)[A-Za-z0-9_]*=)(.+)$`,
	)
	sensitiveEnvKeyRe = regexp.MustCompile(
		`(?i)(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD|PAT|AUTH|CREDENTIAL|COOKIE|SESSION|SIGNATURE|BEARER|PRIVATE)`,
	)
	databaseURIRe = regexp.MustCompile(
		`(?i)^(postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|rediss?|amqps?|mssql|sqlserver)://.+$`,
	)
	embeddedDatabaseURIRe = regexp.MustCompile(
		`(?i)(postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|rediss?|amqps?|mssql|sqlserver)://[^\s"']+`,
	)
	embeddedWebURLRe = regexp.MustCompile(
		`(?i)(?:https?|wss?)://[^\s"'<>}\]]+`,
	)
	uriUserInfoRe = regexp.MustCompile(
		`(?i)^([a-z][a-z0-9+.-]*://)([^/?#\s]+)@(.*)$`,
	)
	embeddedURIUserInfoRe = regexp.MustCompile(
		`(?i)([a-z][a-z0-9+.-]*://)([^/?#\s]+)@`,
	)
	authHeaderRe = regexp.MustCompile(
		`(?i)^((?:(?:proxy-)?authorization|cookie|set-cookie|x-[a-z0-9_-]*(?:key|token|secret|auth)[a-z0-9_-]*)\s*:\s*)(.+)$`,
	)
	bearerTokenRe = regexp.MustCompile(
		`(?i)(\bBearer\s+)([^\s,;]+)`,
	)
	sensitiveQueryKeyRe = regexp.MustCompile(
		`(?i)(?:key|token|secret|auth|password|passwd|pwd|pat|sig|signature|credential|bearer|session|cookie)`,
	)
)

// IsValidMcpID validates an MCP server identifier.
func IsValidMcpID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	if containsControlChar(id) || strings.Contains(id, "..") {
		return false
	}
	if forbiddenMcpKeys[strings.ToLower(id)] {
		return false
	}
	return validMcpIDRe.MatchString(id)
}

// IsDangerousEnvKey reports whether an environment variable name can hijack child process execution.
func IsDangerousEnvKey(key string) bool {
	if key == "" {
		return false
	}
	upper := strings.ToUpper(key)
	if dangerousEnvKeys[upper] {
		return true
	}
	return strings.HasPrefix(upper, "LD_") ||
		strings.HasPrefix(upper, "DYLD_") ||
		strings.HasPrefix(upper, "PYTHON")
}

// IsSensitiveEnvKey reports whether an env key name looks like a credential or secret.
func IsSensitiveEnvKey(key string) bool {
	return key != "" && sensitiveEnvKeyRe.MatchString(key)
}

// RedactEnvMap returns a copy of env with secret-looking keys replaced by RedactedPlaceholder.
func RedactEnvMap(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for k, v := range env {
		if v != "" && IsSensitiveEnvKey(k) {
			out[k] = RedactedPlaceholder
		} else {
			out[k] = v
		}
	}
	return out
}

// ValidateMcpCommand validates a stdio MCP server command for Windows and POSIX safety.
func ValidateMcpCommand(paths *config.Paths, rawCommand string) (string, error) {
	if rawCommand == "" {
		return "", fmt.Errorf("Missing MCP command")
	}
	if containsControlChar(rawCommand) {
		return "", fmt.Errorf("MCP command contains control characters")
	}
	cmd := strings.TrimSpace(rawCommand)
	if cmd == "" || len(cmd) > maxMcpCommandLength {
		return "", fmt.Errorf("Invalid MCP command length")
	}
	isWinAbs := isWindowsDriveAbsPath(cmd)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c <= 0x20 || c == 0x7f ||
			c == ';' || c == '|' || c == '&' || c == '$' || c == '`' ||
			c == '(' || c == ')' || c == '<' || c == '>' || c == '*' ||
			c == '?' || c == '\'' || c == '"' || (c == '\\' && !isWinAbs) {
			return "", fmt.Errorf("MCP command contains unsafe characters")
		}
	}
	lowerCmd := strings.ToLower(cmd)
	if allowedBareCommands[lowerCmd] {
		return cmd, nil
	}
	if (!strings.HasPrefix(cmd, "/") && !isWinAbs) ||
		strings.HasSuffix(cmd, "/") ||
		(isWinAbs && strings.HasSuffix(cmd, `\`)) ||
		strings.Contains(cmd, "..") {
		return "", fmt.Errorf("MCP command is not allowlisted: %s", cmd)
	}
	if paths == nil {
		return "", fmt.Errorf("Cannot validate absolute MCP command path")
	}

	cleaned := filepath.Clean(cmd)
	baseName := strings.ToLower(filepath.Base(cleaned))
	if isBlockedShellName(baseName) {
		return "", fmt.Errorf("Shell commands are not allowed for MCP: %s", baseName)
	}

	resolved := cleaned
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil && eval != "" {
		resolved = filepath.Clean(eval)
		resolvedBase := strings.ToLower(filepath.Base(resolved))
		if isBlockedShellName(resolvedBase) {
			return "", fmt.Errorf("Resolved shell command is not allowed for MCP")
		}
	}
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		return "", fmt.Errorf("MCP command must not be a directory")
	}

	allowedRoots := []string{
		filepath.Join(paths.DataDir, "bin"),
		filepath.Join(paths.DataDir, "usr", "bin"),
		filepath.Join(paths.DataDir, "runtime", "bin"),
		filepath.Join(paths.HomeDir, "usr", "bin"),
		filepath.Join(paths.HomeDir, "runtime", "bin"),
	}
	allowed := false
	for _, root := range allowedRoots {
		if root == "" {
			continue
		}
		if isStrictChildPath(root, cleaned) && isStrictChildPath(root, resolved) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("MCP command path outside allowed bin directories")
	}
	return cmd, nil
}

func isBlockedShellName(baseName string) bool {
	if baseName == "" {
		return true
	}
	low := strings.ToLower(baseName)
	if blockedShellNames[low] {
		return true
	}
	trimmed := strings.TrimSuffix(low, filepath.Ext(low))
	return blockedShellNames[trimmed]
}

// ValidateMcpServerURL validates a remote MCP server URL (HTTPS or loopback HTTP only).
func ValidateMcpServerURL(rawURL string) (string, error) {
	if rawURL == "" {
		return "", fmt.Errorf("Missing MCP serverUrl")
	}
	if containsControlChar(rawURL) {
		return "", fmt.Errorf("MCP serverUrl contains control characters")
	}
	u := strings.TrimSpace(rawURL)
	if u == "" || len(u) > maxMcpURLLength {
		return "", fmt.Errorf("Invalid MCP serverUrl length")
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c <= 0x20 || c == 0x7f || c == '\\' {
			return "", fmt.Errorf("MCP serverUrl contains unsafe characters")
		}
	}

	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("Invalid MCP serverUrl format")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("Only HTTPS (or loopback HTTP) MCP serverUrl is allowed")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("Embedded credentials in MCP serverUrl are not allowed")
	}
	host := parsed.Hostname()
	if strings.TrimSpace(host) == "" || len(host) > 253 {
		return "", fmt.Errorf("Invalid host in MCP serverUrl")
	}
	lowerHost := strings.ToLower(host)
	if scheme == "http" && !loopbackHosts[lowerHost] {
		return "", fmt.Errorf("HTTP MCP serverUrl is only allowed for localhost/127.0.0.1")
	}
	if portStr := parsed.Port(); portStr != "" {
		p, pErr := strconv.Atoi(portStr)
		if pErr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("Invalid port in MCP serverUrl")
		}
	}
	return u, nil
}

// ValidateMcpCwd validates an optional working directory for a stdio MCP server.
func ValidateMcpCwd(rawCwd string) (string, error) {
	if rawCwd == "" {
		return "", nil
	}
	if containsControlChar(rawCwd) {
		return "", fmt.Errorf("MCP cwd contains control characters")
	}
	cwd := strings.TrimSpace(rawCwd)
	if cwd == "" {
		return "", nil
	}
	if len(cwd) > maxMcpCwdLength {
		return "", fmt.Errorf("MCP cwd exceeds maximum length")
	}
	if strings.HasPrefix(cwd, `\\`) || strings.HasPrefix(cwd, "//") {
		return "", fmt.Errorf("MCP cwd must not be a UNC path")
	}
	isWinAbs := isWindowsDriveAbsPath(cwd)
	isPosixAbs := strings.HasPrefix(cwd, "/") && !strings.Contains(cwd, `\`)
	if !isWinAbs && !isPosixAbs {
		return "", fmt.Errorf("MCP cwd must be an absolute path")
	}
	normSlash := strings.ReplaceAll(cwd, `\`, "/")
	for _, seg := range strings.Split(normSlash, "/") {
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("MCP cwd must be a normalized path without '.' or '..'")
		}
	}
	if isWinAbs {
		return filepath.Clean(cwd), nil
	}
	var out strings.Builder
	for _, seg := range strings.Split(cwd, "/") {
		if seg == "" {
			continue
		}
		out.WriteByte('/')
		out.WriteString(seg)
	}
	if out.Len() == 0 {
		return "/", nil
	}
	return out.String(), nil
}

func (m *Manager) appendInstalledMcpFields(outResp map[string]any) {
	serverIDs := make([]string, 0)
	details := make([]map[string]any, 0)
	if m.paths == nil || m.paths.MCPConfigFile == "" {
		outResp["mcpServers"] = serverIDs
		outResp["mcpDetails"] = details
		return
	}

	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()

	root, err := readMcpConfigObject(m.paths.MCPConfigFile, false)
	if err == nil && root != nil {
		if servers, ok := root["mcpServers"].(map[string]any); ok {
			ids := make([]string, 0, len(servers))
			for id, raw := range servers {
				if _, isObj := raw.(map[string]any); isObj {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			for _, id := range ids {
				entry, _ := servers[id].(map[string]any)
				if entry == nil {
					continue
				}
				serverIDs = append(serverIDs, id)
				details = append(details, BuildRedactedMcpDetail(id, entry))
			}
		}
	}

	outResp["mcpServers"] = serverIDs
	outResp["mcpDetails"] = details
}

func (m *Manager) handleMcpRequest(req map[string]any) string {
	if m.paths == nil || m.paths.MCPConfigFile == "" {
		return mcpErrorResponse("App files directory unavailable")
	}
	if req == nil {
		return mcpErrorResponse("Empty MCP request")
	}
	rawID := safeStringField(req, "id")
	if !IsValidMcpID(rawID) {
		return mcpErrorResponse("Invalid MCP server id")
	}
	action := strings.ToLower(strings.TrimSpace(safeStringField(req, "mcpAction")))
	if action == "" {
		action = "install"
	}

	m.mcpMu.Lock()
	defer m.mcpMu.Unlock()

	switch action {
	case "install":
		return m.handleMcpInstallOrUpdateLocked(rawID, req)
	case "toggle":
		return m.handleMcpToggleLocked(rawID, req)
	case "uninstall":
		return m.handleMcpUninstallLocked(rawID)
	default:
		return mcpErrorResponse("Unsupported mcpAction: " + action)
	}
}

func (m *Manager) handleMcpInstallOrUpdateLocked(id string, req map[string]any) string {
	root, err := readMcpConfigObject(m.paths.MCPConfigFile, true)
	if err != nil {
		return mcpErrorResponse(err.Error())
	}
	servers, err := getOrCreateServersMap(root)
	if err != nil {
		return mcpErrorResponse(err.Error())
	}
	existing, _ := servers[id].(map[string]any)
	updated := deepCopyMap(existing)
	if updated == nil {
		updated = make(map[string]any)
	}

	transport := strings.ToLower(strings.TrimSpace(safeStringField(req, "transport")))
	if transport == "" {
		probeURL := strings.TrimSpace(safeStringField(req, "serverUrl"))
		probeCmd := strings.TrimSpace(safeStringField(req, "command"))
		switch {
		case probeURL != "":
			transport = "remote"
		case probeCmd != "":
			transport = "stdio"
		default:
			return mcpErrorResponse("Missing MCP transport (expected stdio or remote)")
		}
	}

	switch transport {
	case "remote":
		serverURL, err := ValidateMcpServerURL(safeStringField(req, "serverUrl"))
		if err != nil {
			return mcpErrorResponse(err.Error())
		}
		var existingHeaders map[string]any
		if existing != nil {
			existingHeaders, _ = existing["headers"].(map[string]any)
		}
		mergedHeaders, err := mergeSecretMap(existingHeaders, req, "headers", "clearHeaderKeys", validHeaderKeyRe, "header")
		if err != nil {
			return mcpErrorResponse(err.Error())
		}
		delete(updated, "command")
		delete(updated, "args")
		delete(updated, "env")
		delete(updated, "cwd")
		delete(updated, "url")
		updated["serverUrl"] = serverURL
		if len(mergedHeaders) > 0 {
			updated["headers"] = mergedHeaders
		} else {
			delete(updated, "headers")
		}

	case "stdio":
		command, err := ValidateMcpCommand(m.paths, safeStringField(req, "command"))
		if err != nil {
			return mcpErrorResponse(err.Error())
		}
		var existingArgs []any
		if existing != nil {
			existingArgs, _ = existing["args"].([]any)
		}
		mergedArgs, err := mergeArgs(existingArgs, req)
		if err != nil {
			return mcpErrorResponse(err.Error())
		}
		var existingEnv map[string]any
		if existing != nil {
			existingEnv, _ = existing["env"].(map[string]any)
		}
		mergedEnv, err := mergeSecretMap(existingEnv, req, "env", "clearEnvKeys", validEnvKeyRe, "env")
		if err != nil {
			return mcpErrorResponse(err.Error())
		}
		delete(updated, "serverUrl")
		delete(updated, "url")
		delete(updated, "headers")
		updated["command"] = command
		if mergedArgs != nil {
			updated["args"] = mergedArgs
		}
		if len(mergedEnv) > 0 {
			updated["env"] = mergedEnv
		} else {
			delete(updated, "env")
		}
		if rawCwd, hasCwd := req["cwd"]; hasCwd {
			if rawCwd == nil {
				delete(updated, "cwd")
			} else {
				cwdStr, ok := rawCwd.(string)
				if !ok {
					return mcpErrorResponse("Invalid cwd value")
				}
				cwd, cErr := ValidateMcpCwd(cwdStr)
				if cErr != nil {
					return mcpErrorResponse(cErr.Error())
				}
				if cwd != "" {
					updated["cwd"] = cwd
				} else {
					delete(updated, "cwd")
				}
			}
		}

	default:
		return mcpErrorResponse("Unsupported MCP transport: " + transport)
	}

	if rawDisabled, hasDisabled := req["disabled"]; hasDisabled && rawDisabled != nil {
		b, ok := rawDisabled.(bool)
		if !ok {
			return mcpErrorResponse("disabled must be a boolean")
		}
		updated["disabled"] = b
	}

	servers[id] = updated
	root["mcpServers"] = servers
	if err := writeMcpConfigAtomically(m.paths.MCPConfigFile, root); err != nil {
		return mcpErrorResponse(err.Error())
	}
	return mcpSuccessResponse("install", id, BuildRedactedMcpDetail(id, updated))
}

func (m *Manager) handleMcpToggleLocked(id string, req map[string]any) string {
	rawEnabled, has := req["enabled"]
	if !has || rawEnabled == nil {
		return mcpErrorResponse("Toggle requires boolean 'enabled' field")
	}
	enabled, ok := rawEnabled.(bool)
	if !ok {
		return mcpErrorResponse("Toggle requires boolean 'enabled' field")
	}
	if _, err := os.Stat(m.paths.MCPConfigFile); err != nil {
		return mcpErrorResponse("MCP server not found: " + id)
	}
	root, err := readMcpConfigObject(m.paths.MCPConfigFile, true)
	if err != nil {
		return mcpErrorResponse(err.Error())
	}
	servers, err := getOrCreateServersMap(root)
	if err != nil {
		return mcpErrorResponse(err.Error())
	}
	existing, _ := servers[id].(map[string]any)
	if existing == nil {
		return mcpErrorResponse("MCP server not found: " + id)
	}
	updated := deepCopyMap(existing)
	updated["disabled"] = !enabled
	servers[id] = updated
	root["mcpServers"] = servers
	if err := writeMcpConfigAtomically(m.paths.MCPConfigFile, root); err != nil {
		return mcpErrorResponse(err.Error())
	}
	return mcpSuccessResponse("toggle", id, BuildRedactedMcpDetail(id, updated))
}

func (m *Manager) handleMcpUninstallLocked(id string) string {
	if _, err := os.Stat(m.paths.MCPConfigFile); err != nil {
		return mcpSuccessResponse("uninstall", id, nil)
	}
	root, err := readMcpConfigObject(m.paths.MCPConfigFile, true)
	if err != nil {
		return mcpErrorResponse(err.Error())
	}
	if servers, ok := root["mcpServers"].(map[string]any); ok {
		if _, exists := servers[id]; exists {
			delete(servers, id)
			root["mcpServers"] = servers
			if err := writeMcpConfigAtomically(m.paths.MCPConfigFile, root); err != nil {
				return mcpErrorResponse(err.Error())
			}
		}
	}
	return mcpSuccessResponse("uninstall", id, nil)
}

func mergeArgs(existingArgs []any, req map[string]any) ([]any, error) {
	raw, exists := req["args"]
	if !exists || raw == nil {
		if existingArgs != nil {
			cp := make([]any, len(existingArgs))
			copy(cp, existingArgs)
			return cp, nil
		}
		return nil, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("MCP args must be an array")
	}
	if len(arr) > maxMcpArgsCount {
		return nil, fmt.Errorf("MCP args exceeds maximum count (%d)", maxMcpArgsCount)
	}
	out := make([]any, 0, len(arr))
	for i, item := range arr {
		arg, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("MCP arg at index %d must be a string", i)
		}
		if len(arg) > maxMcpArgLength {
			return nil, fmt.Errorf("MCP arg at index %d exceeds maximum length", i)
		}
		if containsControlChar(arg) {
			return nil, fmt.Errorf("MCP arg at index %d contains control characters", i)
		}
		switch {
		case arg == KeepExistingSentinel:
			if i < len(existingArgs) {
				if prev, ok := existingArgs[i].(string); ok {
					out = append(out, prev)
					continue
				}
			}
			return nil, fmt.Errorf("Cannot keep existing argument at index %d: no existing value", i)
		case strings.HasSuffix(arg, "="+KeepExistingSentinel):
			prefix := arg[:len(arg)-len(KeepExistingSentinel)]
			if i < len(existingArgs) {
				if prev, ok := existingArgs[i].(string); ok && strings.HasPrefix(prev, prefix) {
					out = append(out, prev)
					continue
				}
			}
			return nil, fmt.Errorf("Cannot keep existing flag argument at index %d: no matching existing value", i)
		case strings.Contains(arg, KeepExistingSentinel):
			return nil, fmt.Errorf("Invalid keep-existing sentinel in arg at index %d", i)
		default:
			out = append(out, arg)
		}
	}
	return out, nil
}

func mergeSecretMap(
	existingMap map[string]any,
	req map[string]any,
	mapKey string,
	clearKeysField string,
	keyPattern *regexp.Regexp,
	label string,
) (map[string]any, error) {
	merged := deepCopyMap(existingMap)
	if merged == nil {
		merged = make(map[string]any)
	}
	cleared := make(map[string]bool)
	if rawClear, exists := req[clearKeysField]; exists && rawClear != nil {
		clearArr, ok := rawClear.([]any)
		if !ok {
			return nil, fmt.Errorf("%s must be an array", clearKeysField)
		}
		for _, rawKey := range clearArr {
			ck, ok := rawKey.(string)
			if !ok {
				continue
			}
			delete(merged, ck)
			cleared[ck] = true
		}
	}

	if rawMap, exists := req[mapKey]; exists && rawMap != nil {
		incoming, ok := rawMap.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("MCP %s must be an object", mapKey)
		}
		for key, rawVal := range incoming {
			if containsControlChar(key) || forbiddenMcpKeys[strings.ToLower(key)] || !keyPattern.MatchString(key) {
				return nil, fmt.Errorf("Invalid MCP %s key: %s", label, key)
			}
			if mapKey == "env" && IsDangerousEnvKey(key) {
				return nil, fmt.Errorf("Dangerous MCP env key is not allowed: %s", key)
			}
			valStr, ok := rawVal.(string)
			if !ok {
				return nil, fmt.Errorf("MCP %s value must be a string for %s", label, key)
			}
			if len(valStr) > maxMcpValueLength {
				return nil, fmt.Errorf("MCP %s value exceeds maximum length for %s", label, key)
			}
			if strings.ContainsAny(valStr, "\x00\r\n") {
				return nil, fmt.Errorf("MCP %s value contains control characters for %s", label, key)
			}
			if valStr == "" || valStr == KeepExistingSentinel {
				if existingMap != nil && !cleared[key] {
					if prev, ok := existingMap[key].(string); ok {
						merged[key] = prev
						continue
					}
				}
				delete(merged, key)
			} else {
				merged[key] = valStr
			}
		}
	}

	if len(merged) > maxMcpMapEntries {
		return nil, fmt.Errorf("MCP %s exceeds maximum count (%d)", mapKey, maxMcpMapEntries)
	}
	return merged, nil
}

// BuildRedactedMcpDetail builds the secret-safe UI descriptor for an MCP server entry.
// Raw env and header values are never returned; inline secret args and URL credentials are redacted.
func BuildRedactedMcpDetail(id string, entry map[string]any) map[string]any {
	name := strings.TrimSpace(safeStringField(entry, "name"))
	if name == "" {
		name = id
	}
	rawServerURL := strings.TrimSpace(safeStringField(entry, "serverUrl"))
	if rawServerURL == "" {
		rawServerURL = strings.TrimSpace(safeStringField(entry, "url"))
	}
	command := strings.TrimSpace(safeStringField(entry, "command"))
	transport := "stdio"
	if rawServerURL != "" {
		transport = "remote"
	}

	redactedURL := ""
	if rawServerURL != "" {
		redactedURL = RedactServerURL(rawServerURL)
	}
	rawArgs, _ := entry["args"].([]any)
	redactedArgs := RedactArgs(rawArgs)

	envKeys := make([]string, 0)
	envConfiguredCount := 0
	if envObj, ok := entry["env"].(map[string]any); ok {
		for k, rawV := range envObj {
			envKeys = append(envKeys, k)
			if v, ok := rawV.(string); ok && v != "" {
				envConfiguredCount++
			}
		}
		sort.Strings(envKeys)
	}

	headerKeys := make([]string, 0)
	headerConfiguredCount := 0
	if headersObj, ok := entry["headers"].(map[string]any); ok {
		for k, rawV := range headersObj {
			headerKeys = append(headerKeys, k)
			if v, ok := rawV.(string); ok && v != "" {
				headerConfiguredCount++
			}
		}
		sort.Strings(headerKeys)
	}

	disabledTools := make([]string, 0)
	if rawDisabled, ok := entry["disabledTools"].([]any); ok {
		for _, item := range rawDisabled {
			if s, ok := item.(string); ok {
				disabledTools = append(disabledTools, s)
			}
		}
	}

	disabled, _ := entry["disabled"].(bool)
	explicitCategory := strings.TrimSpace(safeStringField(entry, "category"))
	tags := extractManifestTags(entry)
	category := DetectCategory(
		explicitCategory, id, name, "", tags,
		command, redactedArgs, redactedURL, "", "",
		safeStringField(entry, "description"),
	)

	return map[string]any{
		"id":                    id,
		"name":                  name,
		"transport":             transport,
		"command":               command,
		"args":                  redactedArgs,
		"serverUrl":             redactedURL,
		"disabled":              disabled,
		"disabledTools":         disabledTools,
		"envKeys":               envKeys,
		"headerKeys":            headerKeys,
		"envConfiguredCount":    envConfiguredCount,
		"headerConfiguredCount": headerConfiguredCount,
		"category":              category,
		"tags":                  tags,
	}
}

// RedactArgs redacts secret-bearing CLI arguments (flags, env assignments, DB URIs, tokens, URLs).
func RedactArgs(rawArgs []any) []string {
	out := make([]string, 0, len(rawArgs))
	redactNext := false
	for _, item := range rawArgs {
		arg, ok := item.(string)
		if !ok {
			redactNext = false
			continue
		}
		if redactNext {
			redactNext = false
			if !strings.HasPrefix(arg, "--") {
				out = append(out, RedactedPlaceholder)
				continue
			}
		}
		if sensitiveFlagNameRe.MatchString(arg) {
			redactNext = true
			out = append(out, arg)
			continue
		}
		out = append(out, RedactSingleArg(arg))
	}
	return out
}

// RedactSingleArg redacts secrets inside a single CLI argument.
func RedactSingleArg(arg string) string {
	if arg == "" {
		return ""
	}
	if m := sensitiveFlagEqualsRe.FindStringSubmatch(arg); m != nil {
		return m[1] + RedactedPlaceholder
	}
	if m := databaseURIRe.FindStringSubmatch(arg); m != nil {
		return m[1] + "://" + RedactedPlaceholder
	}
	if m := sensitiveEnvStyleArgRe.FindStringSubmatch(arg); m != nil {
		return m[1] + RedactedPlaceholder
	}
	if m := authHeaderRe.FindStringSubmatch(arg); m != nil {
		return m[1] + RedactedPlaceholder
	}
	if uriUserInfoRe.MatchString(arg) || startsWithWebSchemeIgnoreCase(arg) {
		return RedactServerURL(arg)
	}
	if strings.HasPrefix(arg, "-") {
		if eq := strings.IndexByte(arg, '='); eq > 1 && eq+1 < len(arg) {
			prefix := arg[:eq+1]
			rhs := arg[eq+1:]
			if databaseURIRe.MatchString(rhs) || uriUserInfoRe.MatchString(rhs) || startsWithWebSchemeIgnoreCase(rhs) {
				return prefix + RedactServerURL(rhs)
			}
		}
	}

	result := embeddedDatabaseURIRe.ReplaceAllStringFunc(arg, func(match string) string {
		if m := databaseURIRe.FindStringSubmatch(match); m != nil {
			return m[1] + "://" + RedactedPlaceholder
		}
		return RedactedPlaceholder
	})
	result = embeddedWebURLRe.ReplaceAllStringFunc(result, func(match string) string {
		return RedactServerURL(match)
	})
	result = embeddedURIUserInfoRe.ReplaceAllString(result, "${1}"+RedactedPlaceholder+"@")
	result = bearerTokenRe.ReplaceAllString(result, "${1}"+RedactedPlaceholder)
	return result
}

// RedactServerURL masks credentials, database URIs, and sensitive query/fragment parameters in URLs.
func RedactServerURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if m := databaseURIRe.FindStringSubmatch(rawURL); m != nil {
		return m[1] + "://" + RedactedPlaceholder
	}
	working := rawURL
	if m := uriUserInfoRe.FindStringSubmatch(working); m != nil {
		working = m[1] + RedactedPlaceholder + "@" + m[3]
	}

	fragment := ""
	if hashIdx := strings.IndexByte(working, '#'); hashIdx >= 0 {
		rawFrag := working[hashIdx+1:]
		working = working[:hashIdx]
		if rawFrag != "" {
			fragment = "#" + redactQueryLikeParams(rawFrag)
		} else {
			fragment = "#"
		}
	}

	qIdx := strings.IndexByte(working, '?')
	if qIdx < 0 {
		return working + fragment
	}
	return working[:qIdx] + "?" + redactQueryLikeParams(working[qIdx+1:]) + fragment
}

func redactQueryLikeParams(query string) string {
	if query == "" {
		return ""
	}
	parts := strings.Split(query, "&")
	for i, part := range parts {
		if eq := strings.IndexByte(part, '='); eq > 0 {
			k := part[:eq]
			if sensitiveQueryKeyRe.MatchString(k) {
				parts[i] = k + "=" + RedactedPlaceholder
			}
		}
	}
	return strings.Join(parts, "&")
}

func startsWithWebSchemeIgnoreCase(s string) bool {
	low := strings.ToLower(s)
	return strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "wss://") ||
		strings.HasPrefix(low, "ws://")
}

func readMcpConfigObject(configFile string, failOnCorrupt bool) (map[string]any, error) {
	info, err := os.Stat(configFile)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("mcp_config.json is a directory")
	}
	if info.Size() > maxMcpConfigBytes {
		return nil, fmt.Errorf("mcp_config.json exceeds maximum allowed size")
	}
	rawBytes, err := os.ReadFile(configFile)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(rawBytes))
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		if failOnCorrupt {
			return nil, fmt.Errorf("Existing mcp_config.json is malformed JSON; refusing to overwrite")
		}
		return nil, fmt.Errorf("mcp_config.json is malformed JSON")
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, nil
}

func getOrCreateServersMap(root map[string]any) (map[string]any, error) {
	raw, exists := root["mcpServers"]
	if !exists || raw == nil {
		created := map[string]any{}
		root["mcpServers"] = created
		return created, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("Existing mcp_config.json has non-object mcpServers field")
	}
	return m, nil
}

func writeMcpConfigAtomically(configFile string, root map[string]any) error {
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal mcp_config.json: %w", err)
	}
	data = append(data, '\n')
	return config.WriteSecretFileAtomic(configFile, data)
}

func deepCopyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

func mcpSuccessResponse(action, id string, mcpDetail map[string]any) string {
	resp := map[string]any{
		"ok":     true,
		"sync":   true,
		"kind":   "mcp",
		"action": action,
		"id":     id,
		"mcp":    mcpDetail,
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return `{"ok":false,"sync":true,"kind":"mcp","error":"failed to serialize MCP response"}`
	}
	return string(b)
}

func mcpErrorResponse(msg string) string {
	if msg == "" {
		msg = "MCP request failed"
	}
	b, err := json.Marshal(map[string]any{
		"ok":    false,
		"sync":  true,
		"kind":  "mcp",
		"error": msg,
	})
	if err != nil {
		return `{"ok":false,"sync":true,"kind":"mcp","error":"MCP request failed"}`
	}
	return string(b)
}

func safeStringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return v
}

func containsControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isWindowsDriveAbsPath(p string) bool {
	if len(p) < 3 {
		return false
	}
	c := p[0]
	isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	return isLetter && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}
