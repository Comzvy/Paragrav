package pkgmgr

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func conflictNames(field string) []string {
	var out []string
	for _, part := range strings.Split(field, ",") {
		if n := cleanDepName(part); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func replacesPackage(replaces, other string) bool {
	for _, n := range conflictNames(replaces) {
		if n == other {
			return true
		}
	}
	return false
}

func installedFileOwners(cfg *Config, skip map[string]bool) map[string]string {
	owners := make(map[string]string)
	names, err := DBNames(cfg)
	if err != nil {
		return owners
	}
	for _, name := range names {
		if skip[name] {
			continue
		}
		files, err := DBReadFiles(cfg, name)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f == "" {
				continue
			}
			if _, exists := owners[f]; !exists {
				owners[f] = name
			}
		}
	}
	return owners
}

func checkInstallConflicts(cfg *Config, idx *IndexCache, order []string, stderr io.Writer) error {
	installing := make(map[string]bool, len(order))
	for _, n := range order {
		installing[n] = true
	}
	installed, _ := DBNames(cfg)
	for _, name := range order {
		entry := idx.Lookup(name)
		if entry == nil {
			continue
		}
		for _, other := range conflictNames(entry.Conflicts) {
			if other == name {
				continue
			}
			if installing[other] {
				return fmt.Errorf("package %s conflicts with %s; install only one of them", name, other)
			}
			if DBExists(cfg, other) && !installing[other] {
				return fmt.Errorf("package %s conflicts with installed package %s. Remove %s first: pkg remove %s", name, other, other, other)
			}
		}
		for _, inst := range installed {
			if installing[inst] || inst == name {
				continue
			}
			other := idx.Lookup(inst)
			if other == nil {
				continue
			}
			for _, c := range conflictNames(other.Conflicts) {
				if c == name {
					return fmt.Errorf("installed package %s conflicts with %s. Remove %s first: pkg remove %s", inst, name, inst, inst)
				}
			}
		}
	}
	_ = stderr
	return nil
}

func checkFileOwnership(cfg *Config, idx *IndexCache, name string, newFiles []string) error {
	replaces := ""
	if idx != nil {
		if entry := idx.Lookup(name); entry != nil {
			replaces = entry.Replaces
		}
	}
	skip := map[string]bool{name: true}
	owners := installedFileOwners(cfg, skip)
	for _, f := range newFiles {
		owner, taken := owners[f]
		if !taken || owner == name {
			continue
		}
		if replacesPackage(replaces, owner) {
			continue
		}
		return fmt.Errorf("refusing to overwrite %s: owned by installed package %s (package %s does not Replace it)", f, owner, name)
	}
	return nil
}

func warnMaintainerScripts(debPath, name string, stderr io.Writer) {
	if stderr == nil {
		return
	}
	tr, cleanup, err := openDebTarMember(debPath, "control")
	if err != nil {
		return
	}
	defer cleanup()
	var scripts []string
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		base := filepath.Base(hdr.Name)
		switch base {
		case "preinst", "postinst", "prerm", "postrm", "config":
			scripts = append(scripts, base)
		}
	}
	if len(scripts) > 0 {
		fmt.Fprintf(stderr, "pkg: warn: %s has maintainer scripts (%s) that pkg does not run; the package may need manual setup\n", name, strings.Join(scripts, ", "))
	}
}

func readConffiles(debPath string) []string {
	tr, cleanup, err := openDebTarMember(debPath, "control")
	if err != nil {
		return nil
	}
	defer cleanup()
	for {
		hdr, err := tr.Next()
		if err != nil {
			return nil
		}
		base := filepath.Base(hdr.Name)
		if base != "conffiles" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 1<<20))
		if err != nil {
			return nil
		}
		var out []string
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "/")
			const termux = "data/data/com.termux/files/usr/"
			line = strings.TrimPrefix(line, termux)
			if line != "" && !strings.Contains(line, "..") {
				out = append(out, line)
			}
		}
		return out
	}
}

func fileSHA256OrEmpty(path string) string {
	sum, err := SHA256File(path)
	if err != nil {
		return ""
	}
	return sum
}

func preserveConffiles(cfg *Config, name string, conffiles []string, stdout io.Writer) (restore map[string][]byte, pkgnew map[string][]byte) {
	restore = make(map[string][]byte)
	pkgnew = make(map[string][]byte)
	stored := loadConffileHashes(cfg, name)
	for _, rel := range conffiles {
		full := filepath.Join(cfg.Prefix, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		sum := fileSHA256OrEmpty(full)
		if old, ok := stored[rel]; ok && old != "" && sum == old {
			// Unchanged from the previously installed package version; allow overwrite.
			continue
		}
		if !DBExists(cfg, name) && len(stored) == 0 {
			// Fresh install: keep a pre-existing user file if present.
		}
		restore[rel] = data
	}
	_ = stdout
	return restore, pkgnew
}

func applyConffileRestore(cfg *Config, restore map[string][]byte, stdout io.Writer) {
	for rel, old := range restore {
		full := filepath.Join(cfg.Prefix, filepath.FromSlash(rel))
		now, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if string(now) == string(old) {
			continue
		}
		_ = os.WriteFile(full+".pkgnew", now, 0o644)
		_ = os.WriteFile(full, old, 0o644)
		if stdout != nil {
			fmt.Fprintf(stdout, "Configuration file '%s' kept; new version saved as '%s.pkgnew'\n", rel, rel)
		}
	}
}

func conffileHashPath(cfg *Config, name string) string {
	return filepath.Join(cfg.PkgDB, name+".conffiles")
}

func loadConffileHashes(cfg *Config, name string) map[string]string {
	out := make(map[string]string)
	data, err := os.ReadFile(conffileHashPath(cfg, name))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			out[fields[1]] = fields[0]
		}
	}
	return out
}

func saveConffileHashes(cfg *Config, name string, conffiles []string) error {
	if len(conffiles) == 0 {
		_ = os.Remove(conffileHashPath(cfg, name))
		return nil
	}
	var b strings.Builder
	for _, rel := range conffiles {
		full := filepath.Join(cfg.Prefix, filepath.FromSlash(rel))
		sum := fileSHA256OrEmpty(full)
		if sum == "" {
			continue
		}
		fmt.Fprintf(&b, "%s %s\n", sum, rel)
	}
	return writeAtomicFile(conffileHashPath(cfg, name), []byte(b.String()), 0o644)
}

func removeDroppedFiles(cfg *Config, name string, oldFiles, newFiles []string, stderr io.Writer) {
	keep := make(map[string]struct{}, len(newFiles))
	for _, f := range newFiles {
		keep[f] = struct{}{}
	}
	skip := map[string]bool{name: true}
	owners := installedFileOwners(cfg, skip)
	absPrefix, err := filepath.Abs(cfg.Prefix)
	if err != nil {
		return
	}
	for _, rel := range oldFiles {
		if rel == "" {
			continue
		}
		if _, ok := keep[rel]; ok {
			continue
		}
		if _, owned := owners[rel]; owned {
			continue
		}
		if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
			continue
		}
		full := filepath.Join(absPrefix, filepath.FromSlash(rel))
		if !isInsideDir(absPrefix, full) {
			continue
		}
		if _, err := os.Lstat(full); err == nil {
			_ = os.Remove(full)
			BridgeRemove(cfg.Prefix, rel)
		}
	}
	_ = stderr
}

func journalPath(cfg *Config) string {
	return filepath.Join(cfg.PkgRoot, "journal")
}

func writeJournal(cfg *Config, name, version string) error {
	return writeAtomicFile(journalPath(cfg), []byte(name+" "+version+"\n"), 0o644)
}

func clearJournal(cfg *Config) {
	_ = os.Remove(journalPath(cfg))
}

func recoverJournal(cfg *Config, stderr io.Writer) {
	data, err := os.ReadFile(journalPath(cfg))
	if err != nil {
		return
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		clearJournal(cfg)
		return
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "pkg: warn: previous install of %s was interrupted; retrying that package if requested\n", fields[0])
	}
}
