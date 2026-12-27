package pkgmgr

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const PkgVersion = "0.1.0"

// Config holds runtime paths and repository settings for agy-pkg.
type Config struct {
	Prefix    string
	PkgRoot   string
	PkgDB     string
	PkgCache  string
	PkgIndex  string
	PkgEtc    string
	PkgCert   string
	Repos     []string
	Channel   string
	Component string
	Arch      string
	DebStrip  int
	AllowHTTP bool
}

// LoadConfig resolves PREFIX, PKG_ROOT, and $PREFIX/etc/pkg/repo.conf.
func LoadConfig(prefixOverride string) (*Config, error) {
	prefix := strings.TrimSpace(prefixOverride)
	if prefix == "" {
		prefix = strings.TrimSpace(os.Getenv("PREFIX"))
	}
	if prefix == "" {
		return nil, fmt.Errorf("PREFIX must be exported by the AGY shell profile or pkg wrapper")
	}

	pkgRoot := strings.TrimSpace(os.Getenv("PKG_ROOT"))
	if pkgRoot == "" {
		pkgRoot = filepath.Join(prefix, "var", "lib", "pkg")
	}

	cfg := &Config{
		Prefix:    prefix,
		PkgRoot:   pkgRoot,
		PkgDB:     filepath.Join(pkgRoot, "installed"),
		PkgCache:  filepath.Join(pkgRoot, "cache"),
		PkgIndex:  filepath.Join(pkgRoot, "index"),
		PkgEtc:    filepath.Join(prefix, "etc", "pkg"),
		PkgCert:   filepath.Join(prefix, "etc", "tls", "cert.pem"),
		Channel:   "stable",
		Component: "main",
		Arch:      "aarch64",
		DebStrip:  6,
	}

	confPath := filepath.Join(cfg.PkgEtc, "repo.conf")
	if err := cfg.parseRepoConf(confPath); err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	if envStrip := strings.TrimSpace(os.Getenv("PKG_DEB_STRIP")); envStrip != "" {
		if n, err := strconv.Atoi(envStrip); err == nil && n >= 0 {
			cfg.DebStrip = n
		}
	}
	if len(cfg.Repos) == 0 {
		if envRepos := strings.TrimSpace(os.Getenv("PKG_REPOS")); envRepos != "" {
			cfg.Repos = strings.Fields(envRepos)
		} else {
			cfg.Repos = []string{"https://packages.termux.dev/apt/termux-main"}
		}
	}
	if envCh := strings.TrimSpace(os.Getenv("PKG_CHANNEL")); envCh != "" {
		cfg.Channel = envCh
	}
	if envComp := strings.TrimSpace(os.Getenv("PKG_COMPONENT")); envComp != "" {
		cfg.Component = envComp
	}
	if envArch := strings.TrimSpace(os.Getenv("PKG_ARCH")); envArch != "" {
		cfg.Arch = envArch
	}
	if envHTTP := strings.TrimSpace(os.Getenv("PKG_ALLOW_HTTP")); envHTTP == "1" || strings.EqualFold(envHTTP, "true") || strings.EqualFold(envHTTP, "yes") {
		cfg.AllowHTTP = true
	}
	if err := cfg.validateRepoURLs(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func truthyConf(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (c *Config) validateRepoURLs() error {
	var kept []string
	for _, raw := range c.Repos {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		lower := strings.ToLower(u)
		switch {
		case strings.HasPrefix(lower, "https://"):
			kept = append(kept, u)
		case strings.HasPrefix(lower, "http://"):
			if !c.AllowHTTP {
				return fmt.Errorf("refusing http:// repository %s. pkg requires HTTPS. To use a local or legacy HTTP repo, set PKG_ALLOW_HTTP=1 in %s (or export PKG_ALLOW_HTTP=1) and run pkg update again", u, filepath.Join(c.PkgEtc, "repo.conf"))
			}
			kept = append(kept, u)
		default:
			return fmt.Errorf("unsupported repository URL %s (use https://, or http:// with PKG_ALLOW_HTTP=1)", u)
		}
	}
	c.Repos = kept
	return nil
}

func (c *Config) parseRepoConf(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	inArray := false
	var repos []string

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Strip trailing inline comments outside quotes
		line = stripInlineComment(line)
		if line == "" {
			continue
		}

		if inArray {
			if idx := strings.IndexByte(line, ')'); idx >= 0 {
				before := strings.TrimSpace(line[:idx])
				repos = append(repos, parseArrayTokens(before)...)
				inArray = false
			} else {
				repos = append(repos, parseArrayTokens(line)...)
			}
			continue
		}

		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		switch key {
		case "PKG_REPOS":
			if strings.HasPrefix(val, "(") {
				rest := strings.TrimPrefix(val, "(")
				if idx := strings.IndexByte(rest, ')'); idx >= 0 {
					repos = append(repos, parseArrayTokens(rest[:idx])...)
				} else {
					repos = append(repos, parseArrayTokens(rest)...)
					inArray = true
				}
			} else {
				unq := unquoteShellValue(val)
				if unq != "" {
					repos = append(repos, unq)
				}
			}
		case "PKG_CHANNEL":
			if v := unquoteShellValue(val); v != "" {
				c.Channel = v
			}
		case "PKG_COMPONENT":
			if v := unquoteShellValue(val); v != "" {
				c.Component = v
			}
		case "PKG_ARCH":
			if v := unquoteShellValue(val); v != "" {
				c.Arch = v
			}
		case "PKG_DEB_STRIP":
			if v := unquoteShellValue(val); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n >= 0 {
					c.DebStrip = n
				}
			}
		case "PKG_ALLOW_HTTP":
			if truthyConf(unquoteShellValue(val)) {
				c.AllowHTTP = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(repos) > 0 {
		c.Repos = repos
	}
	return nil
}

func stripInlineComment(line string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return strings.TrimSpace(line[:i])
			}
		}
	}
	return strings.TrimSpace(line)
}

func unquoteShellValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseArrayTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	hasToken := false

	flush := func() {
		if hasToken {
			if tok := strings.TrimSpace(cur.String()); tok != "" {
				out = append(out, tok)
			}
			cur.Reset()
			hasToken = false
		}
	}

	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
			hasToken = true
		case ch == '"' && !inSingle:
			inDouble = !inDouble
			hasToken = true
		case (ch == ' ' || ch == '\t') && !inSingle && !inDouble:
			flush()
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	flush()
	return out
}

func (c *Config) rejectHTTPURL(raw string) error {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lower, "http://") && !c.AllowHTTP {
		return fmt.Errorf("refusing http:// URL %s. pkg requires HTTPS unless PKG_ALLOW_HTTP=1 is set", raw)
	}
	return nil
}

// EnsureDirs creates the installed DB, cache, index, and tmp directories.
func (c *Config) EnsureDirs() error {
	for _, d := range []string{c.PkgDB, c.PkgCache, c.PkgIndex, filepath.Join(c.PkgRoot, "tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
