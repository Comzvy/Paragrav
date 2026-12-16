package pkgmgr

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RemoveViolation describes an Essential or reverse-dependency guard failure.
type RemoveViolation struct {
	Kind   string // "ESSENTIAL" or "RDEP"
	Target string
	RDeps  []string
}

func cleanDepName(s string) string {
	if idx := strings.IndexByte(s, '('); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// CheckRemoveGuards checks Essential and Depends/Pre-Depends reverse-dependency guards
// merging PKG_DB/*.meta > dpkg/status > PKG_INDEX/repo.*.tsv metadata.
func CheckRemoveGuards(cfg *Config, removeList []string) []RemoveViolation {
	removing := make(map[string]bool, len(removeList))
	for _, r := range removeList {
		if r != "" {
			removing[r] = true
		}
	}

	idxEss := make(map[string]string)
	idxDeps := make(map[string]string)
	idxProv := make(map[string]string)
	for _, tsv := range IndexTSVs(cfg) {
		f, err := os.Open(tsv)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			e, ok := ParseTSVLine("", scanner.Text())
			if !ok {
				continue
			}
			idxEss[e.Name] = strings.ToLower(e.Essential)
			idxDeps[e.Name] = e.Depends + "," + e.PreDepends
			idxProv[e.Name] = e.Provides
		}
		f.Close()
	}

	dpkgEss := make(map[string]string)
	dpkgDeps := make(map[string]string)
	dpkgProv := make(map[string]string)
	if f, err := os.Open(filepath.Join(cfg.Prefix, "var", "lib", "dpkg", "status")); err == nil {
		var pkg, ess, dep, pdep, prov, last string
		inst := false
		flushDpkg := func() {
			if inst && pkg != "" {
				dpkgEss[pkg] = strings.ToLower(ess)
				dpkgDeps[pkg] = dep + "," + pdep
				dpkgProv[pkg] = prov
			}
			pkg, ess, dep, pdep, prov, last = "", "", "", "", "", ""
			inst = false
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if line == "" {
				flushDpkg()
				continue
			}
			if line[0] == ' ' || line[0] == '\t' {
				v := strings.TrimSpace(line)
				switch last {
				case "Depends":
					dep += " " + v
				case "Pre-Depends":
					pdep += " " + v
				case "Provides":
					prov += " " + v
				}
				continue
			}
			colon := strings.IndexByte(line, ':')
			if colon < 0 {
				continue
			}
			k := line[:colon]
			v := strings.TrimSpace(line[colon+1:])
			last = k
			switch k {
			case "Package":
				pkg = v
			case "Essential":
				ess = v
			case "Depends":
				dep = v
			case "Pre-Depends":
				pdep = v
			case "Provides":
				prov = v
			case "Status":
				if v == "installed" || strings.HasSuffix(v, " installed") || strings.HasSuffix(v, "\tinstalled") {
					inst = true
				}
			}
		}
		flushDpkg()
		f.Close()
	}

	installed := make(map[string]bool)
	metaEss := make(map[string]string)
	hasMetaEss := make(map[string]bool)
	metaDeps := make(map[string]string)
	hasMetaDeps := make(map[string]bool)
	metaProv := make(map[string]string)
	hasMetaProv := make(map[string]bool)

	matches, _ := filepath.Glob(filepath.Join(cfg.PkgDB, "*.meta"))
	for _, mf := range matches {
		m, err := readMetaFile(mf)
		if err != nil || m.Name == "" {
			continue
		}
		installed[m.Name] = true
		if m.HasEssential {
			metaEss[m.Name] = strings.ToLower(m.Essential)
			hasMetaEss[m.Name] = true
		}
		if m.HasDepends {
			metaDeps[m.Name] = m.Depends + "," + m.PreDepends
			hasMetaDeps[m.Name] = true
		}
		if m.HasProvides {
			metaProv[m.Name] = m.Provides
			hasMetaProv[m.Name] = true
		}
	}

	getEss := func(p string) string {
		if hasMetaEss[p] {
			return metaEss[p]
		}
		if v := dpkgEss[p]; v != "" {
			return v
		}
		return idxEss[p]
	}
	getDeps := func(p string) string {
		if hasMetaDeps[p] {
			return metaDeps[p]
		}
		if v, ok := dpkgDeps[p]; ok && v != "," {
			return v
		}
		return idxDeps[p]
	}
	getProv := func(p string) string {
		if hasMetaProv[p] {
			return metaProv[p]
		}
		if v := dpkgProv[p]; v != "" {
			return v
		}
		return idxProv[p]
	}

	remaining := make(map[string]bool)
	remProv := make(map[string]bool)
	for p := range installed {
		if removing[p] {
			continue
		}
		remaining[p] = true
		if pv := getProv(p); pv != "" {
			for _, part := range strings.Split(pv, ",") {
				if vn := cleanDepName(part); vn != "" {
					remProv[vn] = true
				}
			}
		}
	}

	var remList []string
	for p := range remaining {
		remList = append(remList, p)
	}
	sort.Strings(remList)

	var violations []RemoveViolation
	for _, t := range removeList {
		if t == "" {
			continue
		}
		if getEss(t) == "yes" {
			violations = append(violations, RemoveViolation{Kind: "ESSENTIAL", Target: t})
		}
		tProv := make(map[string]bool)
		if tpv := getProv(t); tpv != "" {
			for _, part := range strings.Split(tpv, ",") {
				if vn := cleanDepName(part); vn != "" {
					tProv[vn] = true
				}
			}
		}
		var rdeps []string
		for _, other := range remList {
			dstr := getDeps(other)
			if dstr == "" || dstr == "," {
				continue
			}
			needsT := false
			for _, rawTerm := range strings.Split(dstr, ",") {
				term := strings.TrimSpace(rawTerm)
				if term == "" {
					continue
				}
				hitsT := false
				satRem := false
				for _, alt := range strings.Split(term, "|") {
					an := cleanDepName(alt)
					if an == "" {
						continue
					}
					if an == t || tProv[an] {
						hitsT = true
					}
					if remaining[an] || remProv[an] {
						satRem = true
					}
				}
				if hitsT && !satRem {
					needsT = true
					break
				}
			}
			if needsT {
				rdeps = append(rdeps, other)
			}
		}
		if len(rdeps) > 0 {
			violations = append(violations, RemoveViolation{Kind: "RDEP", Target: t, RDeps: rdeps})
		}
	}

	return violations
}
