package pkgmgr

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// InstalledMeta represents the contents of $PKG_DB/<name>.meta.
type InstalledMeta struct {
	Name       string
	Version    string
	Arch       string
	Essential  string
	Depends    string
	PreDepends string
	Provides   string

	HasEssential bool
	HasDepends   bool
	HasProvides  bool
}

func dbMetaPath(cfg *Config, name string) string {
	return filepath.Join(cfg.PkgDB, name+".meta")
}

func dbFilesPath(cfg *Config, name string) string {
	return filepath.Join(cfg.PkgDB, name+".files")
}

// DBExists returns true if package name has a recorded .meta file.
func DBExists(cfg *Config, name string) bool {
	if !ValidPackageName(name) {
		return false
	}
	info, err := os.Stat(dbMetaPath(cfg, name))
	return err == nil && !info.IsDir()
}

// DBReadMeta loads an installed package's .meta file.
func DBReadMeta(cfg *Config, name string) (*InstalledMeta, error) {
	if !ValidPackageName(name) {
		return nil, fmt.Errorf("invalid package name: %q", name)
	}
	return readMetaFile(dbMetaPath(cfg, name))
}

func readMetaFile(path string) (*InstalledMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	m := &InstalledMeta{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := line[:eq]
		v := line[eq+1:]
		switch k {
		case "name":
			m.Name = v
		case "version":
			m.Version = v
		case "arch":
			m.Arch = v
		case "essential":
			m.Essential = v
			m.HasEssential = true
		case "depends":
			m.Depends = v
			m.HasDepends = true
		case "pre_depends":
			m.PreDepends = v
			m.HasDepends = true
		case "provides":
			m.Provides = v
			m.HasProvides = true
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return m, nil
}

// DBGet retrieves a single field value from $PKG_DB/<name>.meta.
func DBGet(cfg *Config, name, key string) string {
	m, err := DBReadMeta(cfg, name)
	if err != nil {
		return ""
	}
	switch key {
	case "name":
		return m.Name
	case "version":
		return m.Version
	case "arch":
		return m.Arch
	case "essential":
		return m.Essential
	case "depends":
		return m.Depends
	case "pre_depends":
		return m.PreDepends
	case "provides":
		return m.Provides
	default:
		return ""
	}
}

// DBPut atomically writes <name>.meta and <name>.files to cfg.PkgDB.
func DBPut(cfg *Config, meta InstalledMeta, files []string) error {
	if !ValidPackageName(meta.Name) {
		return fmt.Errorf("invalid package name: %q", meta.Name)
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if meta.Arch == "" {
		meta.Arch = "aarch64"
	}

	var mb strings.Builder
	fmt.Fprintf(&mb, "name=%s\n", meta.Name)
	fmt.Fprintf(&mb, "version=%s\n", meta.Version)
	fmt.Fprintf(&mb, "arch=%s\n", meta.Arch)
	if meta.Essential != "" {
		fmt.Fprintf(&mb, "essential=%s\n", meta.Essential)
	}
	if meta.Depends != "" {
		fmt.Fprintf(&mb, "depends=%s\n", meta.Depends)
	}
	if meta.PreDepends != "" {
		fmt.Fprintf(&mb, "pre_depends=%s\n", meta.PreDepends)
	}
	if meta.Provides != "" {
		fmt.Fprintf(&mb, "provides=%s\n", meta.Provides)
	}

	var fb strings.Builder
	for _, p := range files {
		if p != "" {
			fb.WriteString(p)
			fb.WriteByte('\n')
		}
	}

	mPath := dbMetaPath(cfg, meta.Name)
	fPath := dbFilesPath(cfg, meta.Name)
	if err := writeAtomicFile(mPath, []byte(mb.String()), 0o644); err != nil {
		return err
	}
	return writeAtomicFile(fPath, []byte(fb.String()), 0o644)
}

func writeAtomicFile(path string, data []byte, perm os.FileMode) error {
	tmpF, err := os.CreateTemp(filepath.Dir(path), ".db_tmp_*")
	if err != nil {
		return err
	}
	tmp := tmpF.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpF.Write(data); err != nil {
		_ = tmpF.Close()
		return err
	}
	if err := tmpF.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// DBRemove removes <name>.meta and <name>.files from cfg.PkgDB.
func DBRemove(cfg *Config, name string) {
	if !ValidPackageName(name) {
		return
	}
	_ = os.Remove(dbMetaPath(cfg, name))
	_ = os.Remove(dbFilesPath(cfg, name))
}

// DBList returns sorted "<name> <version>" lines for all installed packages.
func DBList(cfg *Config) ([]string, error) {
	names, err := DBNames(cfg)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range names {
		ver := DBGet(cfg, name, "version")
		out = append(out, fmt.Sprintf("%s %s", name, ver))
	}
	return out, nil
}

// DBNames returns sorted installed package names.
func DBNames(cfg *Config) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(cfg.PkgDB, "*.meta"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, mf := range matches {
		base := strings.TrimSuffix(filepath.Base(mf), ".meta")
		if ValidPackageName(base) {
			out = append(out, base)
		}
	}
	sort.Strings(out)
	return out, nil
}

// DBReadFiles returns the list of files recorded in $PKG_DB/<name>.files.
func DBReadFiles(cfg *Config, name string) ([]string, error) {
	if !ValidPackageName(name) {
		return nil, fmt.Errorf("invalid package name: %q", name)
	}
	data, err := os.ReadFile(dbFilesPath(cfg, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// DBOwner finds packages whose .files list contains needle (fixed-string match like grep -rlF).
func DBOwner(cfg *Config, needle string) ([]string, error) {
	if needle == "" {
		return nil, fmt.Errorf("empty file query")
	}
	matches, err := filepath.Glob(filepath.Join(cfg.PkgDB, "*.files"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	var owners []string
	for _, ff := range matches {
		data, err := os.ReadFile(ff)
		if err != nil {
			continue
		}
		if strings.Contains(string(data), needle) {
			owners = append(owners, strings.TrimSuffix(filepath.Base(ff), ".files"))
		}
	}
	return owners, nil
}

// DBSyncDpkg imports installed stanzas from $PREFIX/var/lib/dpkg/status that are not yet in PKG_DB.
func DBSyncDpkg(cfg *Config) error {
	statusPath := filepath.Join(cfg.Prefix, "var", "lib", "dpkg", "status")
	f, err := os.Open(statusPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	if err := cfg.EnsureDirs(); err != nil {
		return err
	}

	var cur InstalledMeta
	installed := false
	lastKey := ""

	flush := func() error {
		if installed && ValidPackageName(cur.Name) && cur.Version != "" && !DBExists(cfg, cur.Name) {
			if cur.Arch == "" {
				cur.Arch = "aarch64"
			}
			files := dpkgImportedFiles(cfg, cur.Name)
			if err := DBPut(cfg, cur, files); err != nil {
				return err
			}
		}
		cur = InstalledMeta{}
		installed = false
		lastKey = ""
		return nil
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			cont := strings.TrimPrefix(line, " ")
			switch lastKey {
			case "Depends":
				cur.Depends += " " + cont
			case "Pre-Depends":
				cur.PreDepends += " " + cont
			case "Provides":
				cur.Provides += " " + cont
			}
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			lastKey = ""
			continue
		}
		k := line[:colon]
		v := line[colon+1:]
		lastKey = k
		switch k {
		case "Package":
			cur.Name = stripSpacesTabs(v)
		case "Version":
			cur.Version = stripSpacesTabs(v)
		case "Architecture":
			cur.Arch = stripSpacesTabs(v)
		case "Essential":
			cur.Essential = stripSpacesTabs(v)
		case "Depends":
			cur.Depends = strings.TrimPrefix(v, " ")
		case "Pre-Depends":
			cur.PreDepends = strings.TrimPrefix(v, " ")
		case "Provides":
			cur.Provides = strings.TrimPrefix(v, " ")
		case "Status":
			fields := strings.Fields(v)
			if len(fields) > 0 && fields[len(fields)-1] == "installed" {
				installed = true
			}
		default:
			lastKey = ""
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}

func dpkgImportedFiles(cfg *Config, name string) []string {
	listPath := filepath.Join(cfg.Prefix, "var", "lib", "dpkg", "info", name+".list")
	data, err := os.ReadFile(listPath)
	if err != nil {
		return nil
	}
	prefixSlash := filepath.ToSlash(cfg.Prefix)
	var out []string
	seen := make(map[string]struct{})
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasSuffix(line, "/") {
			continue
		}
		rel := ""
		slash := filepath.ToSlash(line)
		switch {
		case strings.HasPrefix(slash, prefixSlash+"/"):
			rel = strings.TrimPrefix(slash, prefixSlash+"/")
		case strings.Contains(slash, "/files/usr/"):
			rel = slash[strings.Index(slash, "/files/usr/")+len("/files/usr/"):]
		default:
			continue
		}
		if rel == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") {
			continue
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		out = append(out, rel)
	}
	return out
}

func markDpkgRemoved(cfg *Config, name string) {
	statusPath := filepath.Join(cfg.Prefix, "var", "lib", "dpkg", "status")
	data, err := os.ReadFile(statusPath)
	if err != nil {
		return
	}
	stanzas := strings.Split(string(data), "\n\n")
	changed := false
	for i, st := range stanzas {
		pkg := ""
		lines := strings.Split(st, "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "Package:") {
				pkg = strings.TrimSpace(strings.TrimPrefix(line, "Package:"))
			}
		}
		if pkg != name {
			continue
		}
		for j, line := range lines {
			if strings.HasPrefix(line, "Status:") {
				lines[j] = "Status: deinstall ok config-files"
				changed = true
			}
		}
		stanzas[i] = strings.Join(lines, "\n")
	}
	if !changed {
		return
	}
	_ = writeAtomicFile(statusPath, []byte(strings.Join(stanzas, "\n\n")), 0o644)
}

func stripSpacesTabs(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	return s
}
