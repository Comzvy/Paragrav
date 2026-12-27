package pkgmgr

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PackageEntry represents a parsed Debian/APT Packages stanza (11 TSV columns).
type PackageEntry struct {
	RepoBase   string
	Name       string
	Version    string
	Arch       string
	Essential  string
	Depends    string
	PreDepends string
	Provides   string
	Conflicts  string
	Replaces   string
	Filename   string
	Size       string
	SHA256     string
}

// SizeBytes returns the parsed package size in bytes (0 if absent/invalid).
func (p PackageEntry) SizeBytes() int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(p.Size), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// FormatTSV formats the entry as an 11-column tab-separated line matching index.awk.
func (p PackageEntry) FormatTSV() string {
	clean := func(s string) string {
		return strings.ReplaceAll(s, "\t", " ")
	}
	return strings.Join([]string{
		p.Name,
		p.Version,
		p.Arch,
		p.Essential,
		clean(p.Depends),
		clean(p.PreDepends),
		clean(p.Provides),
		clean(p.Conflicts),
		p.Filename,
		p.Size,
		p.SHA256,
		clean(p.Replaces),
	}, "\t")
}

// ParseTSVLine parses one line of repo.N.tsv into a PackageEntry.
func ParseTSVLine(repoBase, line string) (PackageEntry, bool) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return PackageEntry{}, false
	}
	fields := strings.Split(line, "\t")
	get := func(i int) string {
		if i < len(fields) {
			return fields[i]
		}
		return ""
	}
	name := get(0)
	if name == "" {
		return PackageEntry{}, false
	}
	return PackageEntry{
		RepoBase:   repoBase,
		Name:       name,
		Version:    get(1),
		Arch:       get(2),
		Essential:  get(3),
		Depends:    get(4),
		PreDepends: get(5),
		Provides:   get(6),
		Conflicts:  get(7),
		Filename:   get(8),
		Size:       get(9),
		SHA256:     get(10),
		Replaces:   get(11),
	}, true
}

// ParsePackages parses a Debian/APT Packages index stream into PackageEntry records.
func ParsePackages(r io.Reader) ([]PackageEntry, error) {
	var out []PackageEntry
	var cur PackageEntry
	lastKey := ""

	emit := func() {
		if cur.Name == "" {
			return
		}
		cur.Depends = strings.ReplaceAll(cur.Depends, "\t", " ")
		cur.PreDepends = strings.ReplaceAll(cur.PreDepends, "\t", " ")
		cur.Provides = strings.ReplaceAll(cur.Provides, "\t", " ")
		cur.Conflicts = strings.ReplaceAll(cur.Conflicts, "\t", " ")
		cur.Replaces = strings.ReplaceAll(cur.Replaces, "\t", " ")
		out = append(out, cur)
		cur = PackageEntry{}
		lastKey = ""
	}

	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			emit()
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if lastKey != "" {
				cont := line[1:]
				switch lastKey {
				case "Depends":
					cur.Depends += " " + cont
				case "Pre-Depends":
					cur.PreDepends += " " + cont
				case "Provides":
					cur.Provides += " " + cont
				case "Conflicts":
					cur.Conflicts += " " + cont
				case "Replaces":
					cur.Replaces += " " + cont
				}
			}
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		k := line[:colon]
		v := line[colon+1:]
		if len(v) > 0 && (v[0] == ' ' || v[0] == '\t') {
			v = v[1:]
		}
		lastKey = k
		switch k {
		case "Package":
			cur.Name = v
		case "Version":
			cur.Version = v
		case "Architecture":
			cur.Arch = v
		case "Essential":
			cur.Essential = v
		case "Depends":
			cur.Depends = v
		case "Pre-Depends":
			cur.PreDepends = v
		case "Provides":
			cur.Provides = v
		case "Conflicts":
			cur.Conflicts = v
		case "Replaces":
			cur.Replaces = v
		case "Filename":
			cur.Filename = v
		case "Size":
			cur.Size = v
		case "SHA256":
			cur.SHA256 = v
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	emit()
	return out, nil
}

// ParsePackagesFile parses a Debian Packages file on disk.
func ParsePackagesFile(path string) ([]PackageEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParsePackages(f)
}

// IndexRebuild converts a repo.N.Packages file into repo.N.tsv atomically.
func IndexRebuild(packagesPath string) error {
	entries, err := ParsePackagesFile(packagesPath)
	if err != nil {
		return err
	}
	tsvPath := strings.TrimSuffix(packagesPath, ".Packages") + ".tsv"
	f, err := os.CreateTemp(filepath.Dir(tsvPath), ".tsv_tmp_*")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	bw := bufio.NewWriter(f)
	for _, e := range entries {
		if _, err := bw.WriteString(e.FormatTSV() + "\n"); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, tsvPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// IndexRebuildAll rebuilds every repo.*.Packages under cfg.PkgIndex.
func IndexRebuildAll(cfg *Config) error {
	matches, err := filepath.Glob(filepath.Join(cfg.PkgIndex, "repo.*.Packages"))
	if err != nil {
		return err
	}
	sort.Strings(matches)
	for _, m := range matches {
		if err := IndexRebuild(m); err != nil {
			return err
		}
	}
	return nil
}

// IndexTSVs returns sorted repo.*.tsv paths under cfg.PkgIndex.
func IndexTSVs(cfg *Config) []string {
	matches, _ := filepath.Glob(filepath.Join(cfg.PkgIndex, "repo.*.tsv"))
	sort.Strings(matches)
	return matches
}

// IndexPackagesFiles returns sorted repo.*.Packages paths under cfg.PkgIndex.
func IndexPackagesFiles(cfg *Config) []string {
	matches, _ := filepath.Glob(filepath.Join(cfg.PkgIndex, "repo.*.Packages"))
	sort.Strings(matches)
	return matches
}

// IndexCache is an in-memory snapshot of all repo.*.tsv files, turning repeated
// O(N) disk scans during dependency resolution/install/upgrade into O(1) map lookups.
type IndexCache struct {
	byName    map[string]PackageEntry
	providers map[string]PackageEntry
}

// LoadIndexCache scans every repo.*.tsv file once and builds name & provider lookup tables.
func LoadIndexCache(cfg *Config) (*IndexCache, error) {
	c := &IndexCache{
		byName:    make(map[string]PackageEntry),
		providers: make(map[string]PackageEntry),
	}
	for _, tsv := range IndexTSVs(cfg) {
		base := strings.TrimSuffix(filepath.Base(tsv), ".tsv")
		f, err := os.Open(tsv)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			e, ok := ParseTSVLine(base, scanner.Text())
			if !ok {
				continue
			}
			if prev, exists := c.byName[e.Name]; !exists || VersionGT(e.Version, prev.Version) {
				c.byName[e.Name] = e
			}
			if e.Provides != "" {
				for _, part := range strings.Split(e.Provides, ",") {
					vn := cleanDepName(part)
					if vn == "" {
						continue
					}
					if _, exists := c.providers[vn]; !exists {
						c.providers[vn] = e
					}
				}
			}
		}
		serr := scanner.Err()
		_ = f.Close()
		if serr != nil {
			return nil, serr
		}
	}
	return c, nil
}

// Lookup returns a copy of the highest-version PackageEntry for name, or nil if absent.
func (c *IndexCache) Lookup(name string) *PackageEntry {
	if c == nil {
		return nil
	}
	e, ok := c.byName[name]
	if !ok {
		return nil
	}
	cp := e
	return &cp
}

// Provider returns a copy of the first PackageEntry providing virtualName, or nil if absent.
func (c *IndexCache) Provider(virtualName string) *PackageEntry {
	if c == nil {
		return nil
	}
	e, ok := c.providers[virtualName]
	if !ok {
		return nil
	}
	cp := e
	return &cp
}

// IndexLookup finds the highest-version entry for package name across all repo TSVs.
func IndexLookup(cfg *Config, name string) (*PackageEntry, error) {
	var best *PackageEntry
	for _, tsv := range IndexTSVs(cfg) {
		base := strings.TrimSuffix(filepath.Base(tsv), ".tsv")
		f, err := os.Open(tsv)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			e, ok := ParseTSVLine(base, scanner.Text())
			if !ok || e.Name != name {
				continue
			}
			if best == nil || VersionGT(e.Version, best.Version) {
				cp := e
				best = &cp
			}
		}
		serr := scanner.Err()
		_ = f.Close()
		if serr != nil {
			return nil, serr
		}
	}
	return best, nil
}

// IndexProvider returns the first package whose Provides list contains virtualName.
func IndexProvider(cfg *Config, virtualName string) (*PackageEntry, error) {
	for _, tsv := range IndexTSVs(cfg) {
		base := strings.TrimSuffix(filepath.Base(tsv), ".tsv")
		f, err := os.Open(tsv)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			e, ok := ParseTSVLine(base, scanner.Text())
			if !ok || e.Provides == "" {
				continue
			}
			for _, part := range strings.Split(e.Provides, ",") {
				if cleanDepName(part) == virtualName {
					_ = f.Close()
					cp := e
					return &cp, nil
				}
			}
		}
		serr := scanner.Err()
		_ = f.Close()
		if serr != nil {
			return nil, serr
		}
	}
	return nil, nil
}

// IndexList returns sorted formatted lines ("%-24s %s") matching regex pattern (or all if pattern=="").
func IndexList(cfg *Config, pattern string) ([]string, error) {
	var re *regexp.Regexp
	if pattern != "" {
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid regex %q: %w", pattern, err)
		}
	}
	seen := make(map[string]struct{})
	var lines []string
	for _, pf := range IndexPackagesFiles(cfg) {
		entries, err := ParsePackagesFile(pf)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if re != nil && !re.MatchString(e.Name) {
				continue
			}
			line := fmt.Sprintf("%-24s %s", e.Name, e.Version)
			if _, dup := seen[line]; !dup {
				seen[line] = struct{}{}
				lines = append(lines, line)
			}
		}
	}
	sort.Strings(lines)
	return lines, nil
}
