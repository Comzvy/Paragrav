package pkgmgr

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

type resolveState struct {
	cfg     *Config
	idx     *IndexCache
	stderr  io.Writer
	upgrade map[string]bool
	keep    map[string]bool
	done    map[string]bool
	doing   map[string]bool
	order   []string
	inOrder map[string]bool
}

func parseDepAlt(alt string) (name, op, ver string) {
	alt = strings.TrimSpace(alt)
	if alt == "" {
		return "", "", ""
	}
	nm := alt
	if idx := strings.IndexByte(nm, '('); idx >= 0 {
		if end := strings.IndexByte(alt[idx+1:], ')'); end >= 0 {
			con := strings.TrimSpace(alt[idx+1 : idx+1+end])
			fields := strings.Fields(con)
			if len(fields) >= 2 {
				op = fields[0]
				ver = fields[1]
			}
		}
		nm = nm[:idx]
	}
	if idx := strings.IndexByte(nm, '['); idx >= 0 {
		nm = nm[:idx]
	}
	if idx := strings.IndexByte(nm, ':'); idx >= 0 {
		nm = nm[:idx]
	}
	return strings.TrimSpace(nm), op, ver
}

func (s *resolveState) warn(format string, args ...any) {
	if s.stderr != nil {
		fmt.Fprintf(s.stderr, "pkg: warn: "+format+"\n", args...)
	}
}

func (s *resolveState) chooseDep(term string) *PackageEntry {
	alts := strings.Split(term, "|")

	// Pass 1: prefer an already-installed alternative satisfying the constraint.
	for _, rawAlt := range alts {
		nm, op, ver := parseDepAlt(rawAlt)
		if nm == "" || !DBExists(s.cfg, nm) || s.upgrade[nm] {
			continue
		}
		instVer := DBGet(s.cfg, nm, "version")
		if ver != "" && !VersionSatisfies(instVer, op, ver) {
			continue
		}
		entry := s.idx.Lookup(nm)
		if entry != nil {
			if ver != "" && !VersionSatisfies(entry.Version, op, ver) {
				s.keep[nm] = true
			}
			return entry
		}
		s.keep[nm] = true
		return &PackageEntry{Name: nm, Version: instVer}
	}

	// Pass 2: resolve from repository index or virtual provider.
	for _, rawAlt := range alts {
		nm, op, ver := parseDepAlt(rawAlt)
		if nm == "" {
			continue
		}
		entry := s.idx.Lookup(nm)
		if entry == nil {
			entry = s.idx.Provider(nm)
		}
		if entry == nil {
			continue
		}
		if ver != "" && !VersionSatisfies(entry.Version, op, ver) {
			continue
		}
		return entry
	}
	return nil
}

func (s *resolveState) visit(name string, depsOnly bool) error {
	if !ValidPackageName(name) {
		s.warn("invalid package name in index: %s", name)
		return fmt.Errorf("invalid package name in index: %s", name)
	}
	if s.done[name] || s.keep[name] {
		return nil
	}
	if s.doing[name] {
		s.warn("dependency cycle at: %s", name)
		return fmt.Errorf("dependency cycle at: %s", name)
	}

	entry := s.idx.Lookup(name)
	if entry == nil {
		if !depsOnly && !s.upgrade[name] && DBExists(s.cfg, name) {
			return nil
		}
		s.warn("unknown package in dependency closure: %s", name)
		return fmt.Errorf("unknown package in dependency closure: %s", name)
	}

	if !depsOnly && !s.upgrade[name] && DBExists(s.cfg, name) {
		curVer := DBGet(s.cfg, name, "version")
		if entry.Version == "" {
			return nil
		}
		if curVer != "" && !VersionGT(entry.Version, curVer) {
			return nil
		}
	}

	s.doing[name] = true
	depsCombined := entry.Depends + "," + entry.PreDepends
	for _, rawTerm := range strings.Split(depsCombined, ",") {
		term := strings.TrimSpace(rawTerm)
		if term == "" {
			continue
		}
		cand := s.chooseDep(term)
		if cand == nil {
			delete(s.doing, name)
			s.warn("cannot resolve dependency: %s (for %s)", term, name)
			return fmt.Errorf("cannot resolve dependency: %s (for %s)", term, name)
		}
		if err := s.visit(cand.Name, false); err != nil {
			delete(s.doing, name)
			return err
		}
	}
	delete(s.doing, name)
	s.done[name] = true
	if !depsOnly {
		s.order = append(s.order, name)
		s.inOrder[name] = true
	}
	return nil
}

func (s *resolveState) expandLockstepRdeps() error {
	if len(s.order) == 0 {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(s.cfg.PkgDB, "*.meta"))
	sort.Strings(matches)

	for pass := 0; pass < 16; pass++ {
		added := false
		for _, mf := range matches {
			rpkg := strings.TrimSuffix(filepath.Base(mf), ".meta")
			if s.done[rpkg] || s.keep[rpkg] {
				continue
			}
			meta, err := readMetaFile(mf)
			if err != nil {
				continue
			}
			rdeps := meta.Depends + "," + meta.PreDepends
			if !strings.Contains(rdeps, "(= ") {
				continue
			}
			for _, rawTerm := range strings.Split(rdeps, ",") {
				term := strings.TrimSpace(rawTerm)
				if term == "" || strings.Contains(term, "|") || !strings.Contains(term, "(= ") {
					continue
				}
				depName, op, lockedVer := parseDepAlt(term)
				if depName == "" || op != "=" || lockedVer == "" {
					continue
				}
				if !s.inOrder[depName] {
					continue
				}
				dentry := s.idx.Lookup(depName)
				if dentry == nil || dentry.Version == "" || dentry.Version == lockedVer {
					continue
				}
				rentry := s.idx.Lookup(rpkg)
				if rentry == nil || rentry.Version == "" {
					continue
				}
				if meta.Version != "" && !VersionGT(rentry.Version, meta.Version) {
					continue
				}
				s.upgrade[rpkg] = true
				if err := s.visit(rpkg, false); err != nil {
					return err
				}
				added = true
				break
			}
		}
		if !added {
			break
		}
	}
	return nil
}

// Resolve computes the strict topological install/upgrade order (dependencies first).
// Fails closed on invalid names, missing packages/deps, or cycles.
func Resolve(cfg *Config, upgradeMode bool, names []string, stderr io.Writer) ([]string, error) {
	idx, err := LoadIndexCache(cfg)
	if err != nil {
		return nil, err
	}
	return resolveWithCache(cfg, idx, upgradeMode, names, stderr)
}

func resolveWithCache(cfg *Config, idx *IndexCache, upgradeMode bool, names []string, stderr io.Writer) ([]string, error) {
	st := &resolveState{
		cfg:     cfg,
		idx:     idx,
		stderr:  stderr,
		upgrade: make(map[string]bool),
		keep:    make(map[string]bool),
		done:    make(map[string]bool),
		doing:   make(map[string]bool),
		inOrder: make(map[string]bool),
	}

	if upgradeMode {
		for _, nm := range names {
			if ValidPackageName(nm) {
				st.upgrade[nm] = true
			}
		}
	}

	for _, name := range names {
		if !ValidPackageName(name) {
			st.warn("invalid package name: %s", name)
			return nil, fmt.Errorf("invalid package name: %s", name)
		}
		entry := idx.Lookup(name)
		rootName := ""
		if entry == nil {
			prov := idx.Provider(name)
			if prov == nil {
				if !upgradeMode && DBExists(cfg, name) {
					continue
				}
				st.warn("unknown package or provider: %s", name)
				return nil, fmt.Errorf("unknown package or provider: %s", name)
			}
			entry = prov
			rootName = prov.Name
			if upgradeMode {
				st.upgrade[rootName] = true
			}
		} else {
			rootName = entry.Name
		}

		if !upgradeMode && DBExists(cfg, rootName) {
			curVer := DBGet(cfg, rootName, "version")
			if entry.Version != "" && (curVer == "" || VersionGT(entry.Version, curVer)) {
				st.upgrade[rootName] = true
				if err := st.visit(rootName, false); err != nil {
					return nil, err
				}
			} else {
				if err := st.visit(rootName, true); err != nil {
					return nil, err
				}
			}
		} else {
			if err := st.visit(rootName, false); err != nil {
				return nil, err
			}
		}
	}

	if len(st.order) > 0 {
		if err := st.expandLockstepRdeps(); err != nil {
			return nil, err
		}
	}

	return st.order, nil
}
