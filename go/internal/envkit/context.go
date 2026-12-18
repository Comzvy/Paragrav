package envkit

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const defaultPathsJSON = `{
  "app_root": "/data/user/0/{package_name}/files",
  "prefix": "/data/user/0/{package_name}/files/usr",
  "runtime": "/data/user/0/{package_name}/files/runtime",
  "cache": "/data/user/0/{package_name}/cache",
  "gemini_home": "/data/user/0/{package_name}/files/.gemini",
  "shared_storage": "/storage/emulated/0",
  "default_projects": "/storage/emulated/0/Documents"
}`

const defaultEnvVarsJSON = `{
  "static": {
    "LANG": "C.UTF-8",
    "LC_ALL": "C.UTF-8",
    "GODEBUG": "netdns=go",
    "ANTIGRAVITY_VSCODE_HOST": "1"
  },
  "relative_to_app": {
    "HOME": ".",
    "TMPDIR": "../cache"
  },
  "path_order": [
    "{runtime}/bin",
    "{prefix}/bin",
    "/system/bin"
  ],
  "ld_library_paths": [
    "{runtime}/lib",
    "{prefix}/lib"
  ]
}`

type envVarsSpec struct {
	Static         map[string]string `json:"static"`
	RelativeToApp  map[string]string `json:"relative_to_app"`
	PathOrder      []string          `json:"path_order"`
	LDLibraryPaths []string          `json:"ld_library_paths"`
}

// GetApplicationID resolves the active Android application ID.
// Priority: AGY_APPLICATION_ID -> APPLICATION_ID -> DEV_MODE=="1" ("com.paragrav.dev") -> "com.paragrav".
func GetApplicationID() string {
	if v := strings.TrimSpace(os.Getenv("AGY_APPLICATION_ID")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("APPLICATION_ID")); v != "" {
		return v
	}
	if os.Getenv("DEV_MODE") == "1" {
		return "com.paragrav.dev"
	}
	return "com.paragrav"
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			if p == "~" {
				return h
			}
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func normalizeResolvedPath(p string) string {
	p = expandHome(p)
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// LoadPaths resolves Android filesystem paths from a JSON spec (or embedded defaults).
func LoadPaths(customSpecPath, appID string) (map[string]string, error) {
	var raw []byte
	var err error
	if customSpecPath != "" {
		raw, err = os.ReadFile(customSpecPath)
		if err != nil {
			return nil, err
		}
	} else {
		raw = []byte(defaultPathsJSON)
	}

	var spec map[string]string
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, err
	}

	pkgName := strings.TrimSpace(appID)
	if pkgName == "" {
		pkgName = GetApplicationID()
	}

	repl := strings.NewReplacer(
		"{package_name}", pkgName,
		"{app_id}", pkgName,
		"{APPLICATION_ID}", pkgName,
	)

	resolved := make(map[string]string, len(spec))
	for k, v := range spec {
		resolved[k] = normalizeResolvedPath(repl.Replace(v))
	}
	return resolved, nil
}

// ResolveSubpath resolves a relative path inside a named path key (stripping leading '/')
// and rejects path-traversal components that escape the base directory.
func ResolveSubpath(key, relPath, customSpecPath, appID string) (string, error) {
	if strings.ContainsRune(relPath, 0) {
		return "", fmt.Errorf("invalid NUL byte in relative path")
	}
	paths, err := LoadPaths(customSpecPath, appID)
	if err != nil {
		return "", err
	}
	base, ok := paths[key]
	if !ok {
		return "", fmt.Errorf("unknown path key: %q", key)
	}
	rel := strings.TrimLeft(filepath.ToSlash(relPath), "/")
	if strings.HasPrefix(base, "/") {
		cleanBase := path.Clean(base)
		joined := path.Join(cleanBase, rel)
		if cleanBase != "/" && joined != cleanBase && !strings.HasPrefix(joined, cleanBase+"/") {
			return "", fmt.Errorf("relative path %q escapes %q base %q", relPath, key, cleanBase)
		}
		return joined, nil
	}
	cleanBase := filepath.Clean(base)
	joined := filepath.Join(cleanBase, filepath.FromSlash(rel))
	r, rerr := filepath.Rel(cleanBase, joined)
	if rerr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("relative path %q escapes %q base %q", relPath, key, cleanBase)
	}
	return joined, nil
}

func formatPathTemplate(tmpl string, paths map[string]string) string {
	out := tmpl
	for k, v := range paths {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

// BuildProcessEnv builds the complete environment map for Paragrav child processes.
func BuildProcessEnv(customSpecDir, appID string, extraEnv map[string]string) (map[string]string, error) {
	pathsSpec := ""
	envSpecBytes := []byte(defaultEnvVarsJSON)
	if customSpecDir != "" {
		pathsSpec = filepath.Join(customSpecDir, "paths.json")
		var err error
		envSpecBytes, err = os.ReadFile(filepath.Join(customSpecDir, "env_vars.json"))
		if err != nil {
			return nil, err
		}
	}

	paths, err := LoadPaths(pathsSpec, appID)
	if err != nil {
		return nil, err
	}

	var spec envVarsSpec
	if err := json.Unmarshal(envSpecBytes, &spec); err != nil {
		return nil, err
	}

	env := make(map[string]string, len(spec.Static)+8+len(extraEnv))
	for k, v := range spec.Static {
		env[k] = v
	}

	appRoot := paths["app_root"]
	prefix := paths["prefix"]
	if prefix == "" {
		prefix = path.Join(appRoot, "usr")
	}
	pkgID := strings.TrimSpace(appID)
	if pkgID == "" {
		pkgID = GetApplicationID()
	}

	env["HOME"] = appRoot
	env["PREFIX"] = prefix
	env["TMPDIR"] = paths["cache"]
	env["GIT_CONFIG_NOSYSTEM"] = "1"
	env["AGY_APPLICATION_ID"] = pkgID

	pathEntries := make([]string, 0, len(spec.PathOrder))
	for _, p := range spec.PathOrder {
		pathEntries = append(pathEntries, formatPathTemplate(p, paths))
	}
	env["PATH"] = strings.Join(pathEntries, ":")

	var ldEntries []string
	for _, p := range spec.LDLibraryPaths {
		resolved := formatPathTemplate(p, paths)
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			ldEntries = append(ldEntries, resolved)
		}
	}
	if len(ldEntries) > 0 {
		env["LD_LIBRARY_PATH"] = strings.Join(ldEntries, ":")
	}

	for k, v := range extraEnv {
		env[k] = v
	}
	return env, nil
}
