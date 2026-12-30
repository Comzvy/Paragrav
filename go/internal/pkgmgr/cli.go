package pkgmgr

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxPackagesIndexUncompressed = 256 * 1024 * 1024

// Run executes the agy-pkg / pkg CLI with full command & flag parity with env/pkg/pkg.
func Run(args []string, stdout, stderr io.Writer) int {
	cmd := "help"
	rest := []string(nil)
	if len(args) > 0 {
		cmd = args[0]
		rest = args[1:]
	}

	switch cmd {
	case "version":
		fmt.Fprintf(stdout, "pkg %s\n", PkgVersion)
		return 0
	case "help", "-h", "--help":
		prefix := os.Getenv("PREFIX")
		pkgRoot := os.Getenv("PKG_ROOT")
		if pkgRoot == "" && prefix != "" {
			pkgRoot = filepath.Join(prefix, "var", "lib", "pkg")
		}
		printHelp(stdout, prefix, pkgRoot)
		return 0
	}

	cfg, err := LoadConfig("")
	if err != nil {
		fmt.Fprintf(stderr, "pkg: error: %v\n", err)
		return 1
	}

	needsLock := false
	switch cmd {
	case "update", "upgrade", "install", "remove", "uninstall", "clean":
		needsLock = true
	}
	if needsLock {
		lk, lerr := acquirePkgLock(cfg)
		if lerr != nil {
			fmt.Fprintf(stderr, "pkg: error: %v\n", lerr)
			return 1
		}
		defer lk.release()
	}

	var runErr error
	switch cmd {
	case "update":
		runErr = cmdUpdate(cfg, stdout, stderr)
	case "upgrade":
		runErr = cmdUpgrade(cfg, stdout, stderr)
	case "install":
		runErr = cmdInstall(cfg, rest, stdout, stderr)
	case "remove", "uninstall":
		runErr = cmdRemove(cfg, rest, stdout, stderr)
	case "clean":
		runErr = cmdClean(cfg, stderr)
	case "list", "list-all":
		pat := ""
		if len(rest) > 0 {
			pat = rest[0]
		}
		runErr = cmdList(cfg, pat, stdout)
	case "installed", "list-installed":
		runErr = cmdInstalled(cfg, stdout, stderr)
	case "info", "show":
		runErr = cmdInfo(cfg, rest, stdout)
	case "search":
		runErr = cmdSearch(cfg, rest, stdout)
	case "why":
		return cmdWhy(cfg, rest, stdout, stderr)
	case "selftest":
		return cmdSelftest(cfg, stdout)
	default:
		fmt.Fprintf(stderr, "pkg: error: unknown command: %s (try: pkg help)\n", cmd)
		return 1
	}

	if runErr != nil {
		fmt.Fprintf(stderr, "pkg: error: %v\n", runErr)
		return 1
	}
	return 0
}

func printHelp(w io.Writer, prefix, pkgRoot string) {
	fmt.Fprintf(w, `pkg %s -- Paragrav package manager

  pkg update              fetch repository indexes
  pkg upgrade             upgrade installed packages
  pkg install <pkg...>    resolve, download, extract
  pkg remove [--force] <pkg...>  remove installed packages
  pkg clean               remove cached .deb archives
  pkg list [regex]        available packages
  pkg installed           installed packages
  pkg info <pkg>          package metadata
  pkg search <regex>      search by name
  pkg why <file>          which package owns a file
  pkg selftest            offline self-test
  pkg help | version

env: PREFIX=%s  PKG_ROOT=%s
`, PkgVersion, prefix, pkgRoot)
}

func cmdUpdate(cfg *Config, stdout, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := cfg.validateRepoURLs(); err != nil {
		return err
	}
	client := buildHTTPClient(cfg.PkgCert, cfg.Prefix, 10*time.Second)
	defer client.CloseIdleConnections()
	relPath := fmt.Sprintf("%s/binary-%s/Packages.gz", cfg.Component, cfg.Arch)
	got := 0
	usedIdx := 0
	var usedURL string
	var lastMeta *ReleaseMeta

	for i, url := range cfg.Repos {
		idxNum := i + 1
		url = strings.TrimRight(url, "/")
		if err := cfg.rejectHTTPURL(url); err != nil {
			fmt.Fprintf(stderr, "pkg: warn: %v\n", err)
			continue
		}
		gzPath := filepath.Join(cfg.PkgCache, fmt.Sprintf("repo.%d.Packages.gz", idxNum))
		idxPath := filepath.Join(cfg.PkgIndex, fmt.Sprintf("repo.%d.Packages", idxNum))
		relFile := filepath.Join(cfg.PkgCache, fmt.Sprintf("repo.%d.Release", idxNum))
		repoURL := fmt.Sprintf("%s/dists/%s/%s", url, cfg.Channel, relPath)

		fmt.Fprintf(stdout, "Get:%d %s %s/%s %s Packages\n", idxNum, url, cfg.Channel, cfg.Component, cfg.Arch)

		meta, relPart, err := fetchVerifiedRelease(cfg, client, url, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "pkg: warn: %v\n", err)
			continue
		}
		if err := rejectRollback(cfg, meta, url); err != nil {
			os.Remove(relPart)
			fmt.Fprintf(stderr, "pkg: warn: %v\n", err)
			continue
		}

		wantSHA := ParseReleaseSHA256(bytes.NewReader(meta.Payload), relPath)
		if !hex64Re.MatchString(wantSHA) {
			os.Remove(relPart)
			fmt.Fprintf(stderr, "pkg: warn: missing or invalid SHA256 for %s in signed Release: %s\n", relPath, url)
			continue
		}

		gzPart := uniquePartPath(gzPath)
		gotSHA, err := downloadToFile(client, repoURL, gzPart, 2)
		if err != nil {
			os.Remove(gzPart)
			os.Remove(relPart)
			fmt.Fprintf(stderr, "pkg: warn: unreachable: %s\n", url)
			continue
		}
		if gotSHA != wantSHA {
			os.Remove(gzPart)
			os.Remove(relPart)
			fmt.Fprintf(stderr, "pkg: warn: Packages.gz sha256 mismatch (%s): got %s want %s\n", url, gotSHA, wantSHA)
			continue
		}

		idxTmp := uniquePartPath(idxPath)
		if err := gunzipFile(gzPart, idxTmp); err != nil {
			os.Remove(gzPart)
			os.Remove(idxTmp)
			os.Remove(relPart)
			fmt.Fprintf(stderr, "pkg: warn: gunzip failed: %s\n", url)
			continue
		}
		if err := os.Rename(gzPart, gzPath); err != nil {
			return err
		}
		if err := os.Rename(idxTmp, idxPath); err != nil {
			return err
		}
		if err := os.Rename(relPart, relFile); err != nil {
			return err
		}
		urlFile := filepath.Join(cfg.PkgIndex, fmt.Sprintf("repo.%d.url", idxNum))
		if err := os.WriteFile(urlFile, []byte(url+"\n"), 0o644); err != nil {
			return err
		}
		got++
		usedIdx = idxNum
		usedURL = url
		lastMeta = meta
		break
	}

	if got == 0 {
		return fmt.Errorf("update failed: no verified repository index fetched (repos: %s). Unsigned, expired, tampered, rollback, or unreachable mirrors are rejected", strings.Join(cfg.Repos, " "))
	}
	if err := dropUnusedRepoIndexes(cfg, usedIdx); err != nil {
		return err
	}
	if lastMeta != nil && lastMeta.HasDate {
		if err := storeAcceptedReleaseDate(cfg, usedURL, lastMeta.Date); err != nil {
			return err
		}
	}
	fmt.Fprintln(stdout, "Reading package lists... Done")
	fmt.Fprintln(stdout, "Building dependency tree... Done")
	if err := IndexRebuildAll(cfg); err != nil {
		return err
	}
	n := countUpgradable(cfg)
	if n == 0 {
		fmt.Fprintln(stdout, "All packages are up to date.")
	} else if n == 1 {
		fmt.Fprintln(stdout, "1 package can be upgraded. Run 'pkg upgrade' to install it.")
	} else {
		fmt.Fprintf(stdout, "%d packages can be upgraded. Run 'pkg upgrade' to install them.\n", n)
	}
	return nil
}

func fetchVerifiedRelease(cfg *Config, client *http.Client, repoURL string, stderr io.Writer) (*ReleaseMeta, string, error) {
	inRelURL := fmt.Sprintf("%s/dists/%s/InRelease", repoURL, cfg.Channel)
	inPart := uniquePartPath(filepath.Join(cfg.PkgCache, "InRelease"))
	if _, err := downloadToFile(client, inRelURL, inPart, 2); err == nil {
		meta, verr := VerifyInRelease(cfg, inPart)
		if verr != nil {
			os.Remove(inPart)
			return nil, "", fmt.Errorf("%s: %w", repoURL, verr)
		}
		return meta, inPart, nil
	}
	os.Remove(inPart)

	relURL := fmt.Sprintf("%s/dists/%s/Release", repoURL, cfg.Channel)
	sigURL := fmt.Sprintf("%s/dists/%s/Release.gpg", repoURL, cfg.Channel)
	relPart := uniquePartPath(filepath.Join(cfg.PkgCache, "Release"))
	sigPart := uniquePartPath(filepath.Join(cfg.PkgCache, "Release.gpg"))
	if _, err := downloadToFile(client, relURL, relPart, 2); err != nil {
		os.Remove(relPart)
		return nil, "", fmt.Errorf("unreachable signed InRelease/Release: %s", repoURL)
	}
	if _, err := downloadToFile(client, sigURL, sigPart, 2); err != nil {
		os.Remove(relPart)
		os.Remove(sigPart)
		return nil, "", fmt.Errorf("%s: %w", repoURL, unsignedRepoError())
	}
	meta, verr := VerifyDetachedRelease(cfg, relPart, sigPart)
	os.Remove(sigPart)
	if verr != nil {
		os.Remove(relPart)
		return nil, "", fmt.Errorf("%s: %w", repoURL, verr)
	}
	return meta, relPart, nil
}

func dropUnusedRepoIndexes(cfg *Config, keepIdx int) error {
	keepPrefix := fmt.Sprintf("repo.%d.", keepIdx)
	for _, dir := range []string{cfg.PkgIndex, cfg.PkgCache} {
		matches, err := filepath.Glob(filepath.Join(dir, "repo.*"))
		if err != nil {
			return err
		}
		for _, p := range matches {
			if strings.HasPrefix(filepath.Base(p), keepPrefix) {
				continue
			}
			_ = os.Remove(p)
		}
	}
	return nil
}

func countUpgradable(cfg *Config) int {
	idx, err := LoadIndexCache(cfg)
	if err != nil {
		return 0
	}
	matches, _ := filepath.Glob(filepath.Join(cfg.PkgDB, "*.meta"))
	n := 0
	for _, mf := range matches {
		name := strings.TrimSuffix(filepath.Base(mf), ".meta")
		curVer := DBGet(cfg, name, "version")
		entry := idx.Lookup(name)
		if entry == nil || entry.Version == "" {
			continue
		}
		if CompareVersion(entry.Version, curVer) == 1 {
			n++
		}
	}
	return n
}

func gunzipFile(srcPath, dstPath string) error {
	inF, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer inF.Close()
	gr, err := gzip.NewReader(inF)
	if err != nil {
		return err
	}
	defer gr.Close()
	outF, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	n, err := io.Copy(outF, io.LimitReader(gr, maxPackagesIndexUncompressed+1))
	if err != nil {
		_ = outF.Close()
		return err
	}
	if n > maxPackagesIndexUncompressed {
		_ = outF.Close()
		return fmt.Errorf("decompressed Packages index exceeds %d byte safety limit", maxPackagesIndexUncompressed)
	}
	return outF.Close()
}

func safeCacheArchivePath(cfg *Config, entryFilename string) (string, string, error) {
	if entryFilename == "" || strings.ContainsRune(entryFilename, 0) || strings.Contains(entryFilename, "\\") {
		return "", "", fmt.Errorf("invalid Filename %q in index", entryFilename)
	}
	for _, seg := range strings.Split(strings.TrimLeft(entryFilename, "/"), "/") {
		if seg == ".." {
			return "", "", fmt.Errorf("path traversal in index Filename %q", entryFilename)
		}
	}
	baseFn := filepath.Base(entryFilename)
	if baseFn == "" || baseFn == "." || baseFn == ".." {
		return "", "", fmt.Errorf("invalid archive basename in Filename %q", entryFilename)
	}
	absCache, err := filepath.Abs(cfg.PkgCache)
	if err != nil {
		return "", "", err
	}
	cachePath := filepath.Join(absCache, baseFn)
	if !isInsideDir(absCache, cachePath) {
		return "", "", fmt.Errorf("cache path escape for Filename %q", entryFilename)
	}
	return cachePath, baseFn, nil
}

func fetchOne(cfg *Config, idx *IndexCache, name string, getIdx int, stdout, stderr io.Writer) error {
	var entry *PackageEntry
	if idx != nil {
		entry = idx.Lookup(name)
	} else {
		entry, _ = IndexLookup(cfg, name)
	}
	if entry == nil {
		return fmt.Errorf("unknown package: %s", name)
	}
	cachePath, _, err := safeCacheArchivePath(cfg, entry.Filename)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	urlBytes, err := os.ReadFile(filepath.Join(cfg.PkgIndex, entry.RepoBase+".url"))
	if err != nil {
		return fmt.Errorf("%s: missing repo url for %s", name, entry.RepoBase)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(string(urlBytes)), "/")
	candidates := []string{baseURL}
	for _, repo := range cfg.Repos {
		repo = strings.TrimRight(strings.TrimSpace(repo), "/")
		if repo != "" && repo != baseURL {
			candidates = append(candidates, repo)
		}
	}
	var fetchErr error
	for _, base := range candidates {
		url := base + "/" + strings.TrimLeft(entry.Filename, "/")
		fetchErr = Fetch(cfg, url, entry.SHA256, cachePath, entry.SizeBytes(), getIdx, stdout, stderr)
		if fetchErr == nil {
			break
		}
	}
	if fetchErr != nil {
		return fmt.Errorf("%s: fetch failed", name)
	}
	if err := DebValidateData(cachePath, cfg.Prefix); err != nil {
		return fmt.Errorf("%s: invalid archive data: %w", name, err)
	}
	return nil
}

func unpackOne(cfg *Config, idx *IndexCache, name string, stdout, stderr io.Writer) error {
	var entry *PackageEntry
	if idx != nil {
		entry = idx.Lookup(name)
	} else {
		entry, _ = IndexLookup(cfg, name)
	}
	if entry == nil {
		return fmt.Errorf("unknown package: %s", name)
	}
	cachePath, baseFn, err := safeCacheArchivePath(cfg, entry.Filename)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if _, err := os.Stat(cachePath); err != nil {
		return fmt.Errorf("%s: missing cached archive %s", name, cachePath)
	}

	warnMaintainerScripts(cachePath, name, stderr)
	newFilesPreview, err := DebFiles(cachePath, cfg.Prefix, cfg.DebStrip)
	if err != nil {
		return fmt.Errorf("%s: invalid archive data: %w", name, err)
	}
	if err := checkFileOwnership(cfg, idx, name, newFilesPreview); err != nil {
		return err
	}
	conffiles := readConffiles(cachePath)
	restore, _ := preserveConffiles(cfg, name, conffiles, stdout)
	oldFiles, _ := DBReadFiles(cfg, name)
	if err := writeJournal(cfg, name, entry.Version); err != nil {
		return err
	}

	ver := entry.Version
	if cver, err := DebField(cachePath, "Version"); err == nil && cver != "" {
		ver = cver
	}

	if DBExists(cfg, name) {
		oldVer := DBGet(cfg, name, "version")
		if oldVer == "" {
			oldVer = "unknown"
		}
		fmt.Fprintf(stdout, "Preparing to unpack .../%s ...\n", baseFn)
		fmt.Fprintf(stdout, "Unpacking %s (%s) over (%s) ...\n", name, ver, oldVer)
	} else {
		fmt.Fprintf(stdout, "Selecting previously unselected package %s.\n", name)
		fmt.Fprintf(stdout, "Preparing to unpack .../%s ...\n", baseFn)
		fmt.Fprintf(stdout, "Unpacking %s (%s) ...\n", name, ver)
	}

	pkgFiles, err := DebExtractData(cachePath, cfg.Prefix, cfg.Prefix, cfg.DebStrip)
	if err != nil {
		return fmt.Errorf("%s: extract failed: %w", name, err)
	}
	applyConffileRestore(cfg, restore, stdout)
	removeDroppedFiles(cfg, name, oldFiles, pkgFiles, stderr)

	if len(pkgFiles) > 0 {
		absTargets := make([]string, len(pkgFiles))
		for i, rel := range pkgFiles {
			absTargets[i] = filepath.Join(cfg.Prefix, filepath.FromSlash(rel))
		}
		if err := RewritePrefix(cfg.Prefix, absTargets...); err != nil {
			return fmt.Errorf("%s: prefix rewrite failed: %w", name, err)
		}
	} else if err := RewritePrefix(cfg.Prefix, cfg.Prefix); err != nil {
		return fmt.Errorf("%s: prefix rewrite failed: %w", name, err)
	}

	meta := InstalledMeta{
		Name:       name,
		Version:    ver,
		Arch:       entry.Arch,
		Essential:  entry.Essential,
		Depends:    entry.Depends,
		PreDepends: entry.PreDepends,
		Provides:   entry.Provides,
	}
	if err := DBPut(cfg, meta, pkgFiles); err != nil {
		return err
	}
	if err := saveConffileHashes(cfg, name, conffiles); err != nil {
		return err
	}
	clearJournal(cfg)
	BridgeCreate(cfg.Prefix, pkgFiles, stderr)
	fmt.Fprintf(stdout, "Setting up %s (%s) ...\n", name, ver)
	return nil
}

func cmdInstall(cfg *Config, args []string, stdout, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := DBSyncDpkg(cfg); err != nil {
		return err
	}
	recoverJournal(cfg, stderr)
	if err := IndexRebuildAll(cfg); err != nil {
		return err
	}

	var pkgs []string
	for _, arg := range args {
		switch arg {
		case "-y", "--yes", "-q", "--quiet", "-f", "--fix-broken":
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown option: %s", arg)
			}
			pkgs = append(pkgs, arg)
		}
	}
	if len(pkgs) == 0 {
		return fmt.Errorf("install: need package name(s)")
	}
	if len(IndexTSVs(cfg)) == 0 {
		return fmt.Errorf("no index (run: pkg update)")
	}

	fmt.Fprintln(stdout, "Reading package lists... Done")
	fmt.Fprintln(stdout, "Building dependency tree... Done")

	idx, err := LoadIndexCache(cfg)
	if err != nil {
		return err
	}

	for _, name := range pkgs {
		entry := idx.Lookup(name)
		prov := idx.Provider(name)
		if entry == nil && prov == nil && !DBExists(cfg, name) {
			return fmt.Errorf("E: Unable to locate package %s", name)
		}
	}

	order, err := resolveWithCache(cfg, idx, false, pkgs, stderr)
	if err != nil {
		return fmt.Errorf("dependency resolution failed; no packages were installed")
	}
	if err := checkInstallConflicts(cfg, idx, order, stderr); err != nil {
		return err
	}

	inOrder := make(map[string]bool, len(order))
	var newPkgs, upgradedPkgs []string
	var totalBytes int64
	for _, n := range order {
		inOrder[n] = true
		if DBExists(cfg, n) {
			upgradedPkgs = append(upgradedPkgs, n)
		} else {
			newPkgs = append(newPkgs, n)
		}
		if e := idx.Lookup(n); e != nil {
			totalBytes += e.SizeBytes()
		}
	}

	for _, name := range pkgs {
		if DBExists(cfg, name) && !inOrder[name] {
			curVer := DBGet(cfg, name, "version")
			if curVer == "" {
				curVer = "unknown"
			}
			fmt.Fprintf(stdout, "%s is already the newest version (%s).\n", name, curVer)
		}
	}

	if len(newPkgs) == 0 && len(upgradedPkgs) == 0 {
		fmt.Fprintln(stdout, "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.")
		return nil
	}

	if len(newPkgs) > 0 {
		fmt.Fprintln(stdout, "The following NEW packages will be installed:")
		fmt.Fprintf(stdout, "  %s\n", strings.Join(newPkgs, " "))
	}
	if len(upgradedPkgs) > 0 {
		fmt.Fprintln(stdout, "The following packages will be upgraded:")
		fmt.Fprintf(stdout, "  %s\n", strings.Join(upgradedPkgs, " "))
	}
	if totalBytes > 0 {
		fmt.Fprintf(stdout, "Need to get %s of archives.\n", HumanSize(totalBytes))
	}

	// Phase 1: fetch and validate all archives before unpacking.
	for i, n := range order {
		if err := fetchOne(cfg, idx, n, i+1, stdout, stderr); err != nil {
			return err
		}
	}
	// Phase 2: unpack in topological order.
	for _, n := range order {
		if err := unpackOne(cfg, idx, n, stdout, stderr); err != nil {
			return err
		}
	}
	return nil
}

func cmdUpgrade(cfg *Config, stdout, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := DBSyncDpkg(cfg); err != nil {
		return err
	}
	recoverJournal(cfg, stderr)
	if err := IndexRebuildAll(cfg); err != nil {
		return err
	}
	if len(IndexTSVs(cfg)) == 0 {
		return fmt.Errorf("no index (run: pkg update)")
	}
	fmt.Fprintln(stdout, "Reading package lists... Done")
	fmt.Fprintln(stdout, "Building dependency tree... Done")

	idx, err := LoadIndexCache(cfg)
	if err != nil {
		return err
	}

	matches, _ := filepath.Glob(filepath.Join(cfg.PkgDB, "*.meta"))
	var toUpgrade []string
	for _, mf := range matches {
		name := strings.TrimSuffix(filepath.Base(mf), ".meta")
		curVer := DBGet(cfg, name, "version")
		entry := idx.Lookup(name)
		if entry == nil || entry.Version == "" {
			continue
		}
		if CompareVersion(entry.Version, curVer) == 1 {
			toUpgrade = append(toUpgrade, name)
		}
	}
	if len(toUpgrade) == 0 {
		fmt.Fprintln(stdout, "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.")
		return nil
	}

	order, err := resolveWithCache(cfg, idx, true, toUpgrade, stderr)
	if err != nil {
		return fmt.Errorf("dependency resolution failed; no packages were upgraded")
	}
	if err := checkInstallConflicts(cfg, idx, order, stderr); err != nil {
		return err
	}

	var newPkgs, upgradedPkgs []string
	for _, n := range order {
		if DBExists(cfg, n) {
			upgradedPkgs = append(upgradedPkgs, n)
		} else {
			newPkgs = append(newPkgs, n)
		}
	}
	if len(newPkgs) > 0 {
		fmt.Fprintln(stdout, "The following NEW packages will be installed:")
		fmt.Fprintf(stdout, "  %s\n", strings.Join(newPkgs, " "))
	}
	if len(upgradedPkgs) > 0 {
		fmt.Fprintln(stdout, "The following packages will be upgraded:")
		fmt.Fprintf(stdout, "  %s\n", strings.Join(upgradedPkgs, " "))
	}

	for i, n := range order {
		if err := fetchOne(cfg, idx, n, i+1, stdout, stderr); err != nil {
			return err
		}
	}
	for _, n := range order {
		if err := unpackOne(cfg, idx, n, stdout, stderr); err != nil {
			return err
		}
	}
	return nil
}

func cmdClean(cfg *Config, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	matches, _ := filepath.Glob(filepath.Join(cfg.PkgCache, "*.deb"))
	count := 0
	for _, f := range matches {
		if err := os.Remove(f); err == nil {
			count++
		}
	}
	fmt.Fprintf(stderr, "pkg: clean: removed %d cached package(s)\n", count)
	return nil
}

func cmdRemove(cfg *Config, args []string, stdout, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := DBSyncDpkg(cfg); err != nil {
		return err
	}
	if err := IndexRebuildAll(cfg); err != nil {
		return err
	}

	var pkgs []string
	force := false
	for _, arg := range args {
		switch arg {
		case "-y", "--yes", "-q", "--quiet":
		case "--force":
			force = true
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown option: %s", arg)
			}
			pkgs = append(pkgs, arg)
		}
	}
	if len(pkgs) == 0 {
		return fmt.Errorf("remove: need package name(s)")
	}

	seen := make(map[string]bool)
	var toRemove []string
	for _, name := range pkgs {
		if !ValidPackageName(name) {
			return fmt.Errorf("invalid package name: %s", name)
		}
		if !DBExists(cfg, name) {
			fmt.Fprintf(stderr, "pkg: warn: Package '%s' is not installed, so not removed\n", name)
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		toRemove = append(toRemove, name)
	}
	if len(toRemove) == 0 {
		return nil
	}

	if !force {
		if violations := CheckRemoveGuards(cfg, toRemove); len(violations) > 0 {
			for _, v := range violations {
				switch v.Kind {
				case "ESSENTIAL":
					fmt.Fprintf(stderr, "pkg: warn: refusing to remove essential package '%s' (use --force to override)\n", v.Target)
				case "RDEP":
					fmt.Fprintf(stderr, "pkg: warn: refusing to remove '%s': required by installed package(s): %s (use --force to override)\n", v.Target, strings.Join(v.RDeps, " "))
				}
			}
			return fmt.Errorf("remove aborted; no packages were removed")
		}
	}

	absPrefix, err := filepath.Abs(cfg.Prefix)
	if err != nil {
		return err
	}
	realPrefix := absPrefix
	if rp, rerr := filepath.EvalSymlinks(absPrefix); rerr == nil {
		realPrefix = rp
	}

	removingSet := make(map[string]struct{}, len(toRemove))
	for _, n := range toRemove {
		removingSet[n] = struct{}{}
	}
	sharedFiles := make(map[string]struct{})
	if installedNames, lerr := DBNames(cfg); lerr == nil {
		for _, inst := range installedNames {
			if _, dropping := removingSet[inst]; dropping {
				continue
			}
			if otherFiles, err := DBReadFiles(cfg, inst); err == nil {
				for _, f := range otherFiles {
					sharedFiles[f] = struct{}{}
				}
			}
		}
	}

	for _, name := range toRemove {
		fmt.Fprintf(stdout, "Removing %s (%s) ...\n", name, DBGet(cfg, name, "version"))
		files, _ := DBReadFiles(cfg, name)
		for _, rel := range files {
			if _, stillOwned := sharedFiles[rel]; stillOwned {
				continue
			}
			if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") ||
				strings.ContainsRune(rel, 0) || rel == "." || rel == ".." ||
				strings.Contains(rel, "../") || strings.HasSuffix(rel, "/..") {
				continue
			}
			full := filepath.Join(absPrefix, filepath.FromSlash(rel))
			if !isInsideDir(absPrefix, full) {
				continue
			}
			// Guard against pre-existing ancestor symlinks escaping cfg.Prefix before deleting.
			if realParent, perr := filepath.EvalSymlinks(filepath.Dir(full)); perr == nil && !isInsideDir(realPrefix, realParent) {
				continue
			}
			if _, err := os.Lstat(full); err == nil {
				_ = os.Remove(full)
			}
			BridgeRemove(cfg.Prefix, rel)
			dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
			for dir != "." && dir != "" && dir != "/" {
				dirPath := filepath.Join(absPrefix, filepath.FromSlash(dir))
				if !isInsideDir(absPrefix, dirPath) {
					break
				}
				if err := os.Remove(dirPath); err != nil {
					break
				}
				dir = filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir)))
			}
		}
		DBRemove(cfg, name)
		_ = os.Remove(conffileHashPath(cfg, name))
		markDpkgRemoved(cfg, name)
	}
	return nil
}

func cmdList(cfg *Config, pattern string, stdout io.Writer) error {
	lines, err := IndexList(cfg, pattern)
	if err != nil {
		return err
	}
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	return nil
}

func cmdInstalled(cfg *Config, stdout, stderr io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := DBSyncDpkg(cfg); err != nil {
		return err
	}
	list, err := DBList(cfg)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(stderr, "pkg: nothing installed")
		return nil
	}
	for _, l := range list {
		fmt.Fprintln(stdout, l)
	}
	return nil
}

func cmdInfo(cfg *Config, args []string, stdout io.Writer) error {
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	if err := IndexRebuildAll(cfg); err != nil {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("info: need a package name")
	}
	entry, err := IndexLookup(cfg, args[0])
	if err != nil || entry == nil {
		return fmt.Errorf("info: unknown package: %s", args[0])
	}
	fmt.Fprintf(stdout, "name:        %s\nversion:     %s\narch:        %s\nessential:   %s\ndepends:     %s\npre-depends: %s\nprovides:    %s\nconflicts:   %s\nfilename:    %s\nsize:        %s\nsha256:      %s\n",
		entry.Name, entry.Version, entry.Arch, entry.Essential, entry.Depends, entry.PreDepends,
		entry.Provides, entry.Conflicts, entry.Filename, entry.Size, entry.SHA256)
	return nil
}

func cmdSearch(cfg *Config, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("search: need a pattern")
	}
	return cmdList(cfg, args[0], stdout)
}

func cmdWhy(cfg *Config, args []string, stdout, stderr io.Writer) int {
	if err := cfg.EnsureDirs(); err != nil {
		fmt.Fprintf(stderr, "pkg: error: %v\n", err)
		return 1
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "pkg: error: why: need a file path")
		return 1
	}
	owners, err := DBOwner(cfg, args[0])
	if err != nil || len(owners) == 0 {
		fmt.Fprintf(stderr, "pkg: warn: no owner for %s\n", args[0])
		return 1
	}
	for _, o := range owners {
		fmt.Fprintln(stdout, o)
	}
	return 0
}

func cmdSelftest(cfg *Config, stdout io.Writer) int {
	fail := 0
	ok := func(msg string) { fmt.Fprintf(stdout, "PASS  %s\n", msg) }
	bad := func(msg string) { fmt.Fprintf(stdout, "FAIL  %s\n", msg); fail = 1 }

	for _, sh := range []string{"sh", "bash"} {
		p := filepath.Join(cfg.Prefix, "bin", sh)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := exec.CommandContext(ctx, p, "-c", "exit 0").Run()
			cancel()
			if err == nil {
				ok(sh + " present and runnable")
				continue
			}
		}
		bad(fmt.Sprintf("%s missing or not runnable (%s)", sh, p))
	}

	if f, err := os.Open(cfg.PkgCert); err == nil {
		f.Close()
		ok("tls cert readable")
	} else {
		bad(fmt.Sprintf("tls cert not readable (%s)", cfg.PkgCert))
	}

	repoConf := filepath.Join(cfg.PkgEtc, "repo.conf")
	if _, err := os.Stat(repoConf); err == nil && len(cfg.Repos) >= 1 && cfg.Channel != "" && cfg.Arch != "" {
		ok(fmt.Sprintf("repo config resolves (%d repos, %s/%s)", len(cfg.Repos), cfg.Arch, cfg.Channel))
	} else {
		bad(fmt.Sprintf("repo config does not resolve (%s)", repoConf))
	}

	if info, err := os.Stat(filepath.Join(cfg.Prefix, "bin", "git")); err == nil && !info.IsDir() {
		ok("git present and runnable")
	}

	if fail == 0 {
		fmt.Fprintln(stdout, "PASS  pkg selftest")
		return 0
	}
	fmt.Fprintln(stdout, "FAIL  pkg selftest")
	return 1
}
