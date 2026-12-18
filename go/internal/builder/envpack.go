package builder

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// EnvManifestSchema is the locked schema version emitted by MakeManifest.
const EnvManifestSchema = 1

var bootstrapTrimPrefixes = []string{
	"share/man/",
	"share/doc/",
	"share/info/",
	"libexec/installed-tests/",
}

// PackBootstrapOptions configures bootstrap-aarch64.zip -> bootstrap.tar.gz packing.
type PackBootstrapOptions struct {
	ZipPath   string
	OutTarGz  string
	NoTrim    bool
	ExtraDebs []string
}

// EnvPackOptions configures env/build.sh operations (bootstrap | assets | all | manifest).
type EnvPackOptions struct {
	ProjectRoot string
	EnvDir      string
	AssetsDir   string
	Mode        string
	Check       bool
	NoTrim      bool
}

type envManifestIdentity struct {
	BootstrapSha256       string   `json:"bootstrapSha256"`
	BootstrapSymlinkCount int      `json:"bootstrapSymlinkCount"`
	OverlaySha256         string   `json:"overlaySha256"`
	PkgSha256             string   `json:"pkgSha256"`
	Schema                int      `json:"schema"`
	SeedPackages          []string `json:"seedPackages"`
}

// EnvManifest is the deterministic manifest.json schema for a staged env bundle.
// Struct fields are declared in strict alphabetical order so json.Marshal /
// json.MarshalIndent match Python json.dumps(..., sort_keys=True) byte-for-byte.
type EnvManifest struct {
	BootstrapSha256       string   `json:"bootstrapSha256"`
	BootstrapSymlinkCount int      `json:"bootstrapSymlinkCount"`
	BundleId              string   `json:"bundleId"`
	OverlaySha256         string   `json:"overlaySha256"`
	PkgSha256             string   `json:"pkgSha256"`
	Schema                int      `json:"schema"`
	SeedPackages          []string `json:"seedPackages"`
}

func trimLeadingDotSlash(s string) string {
	for {
		if strings.HasPrefix(s, "./") {
			s = s[2:]
		} else if strings.HasPrefix(s, "/") {
			s = s[1:]
		} else {
			break
		}
	}
	return s
}

func isValidDebPkgName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (i > 0 && (c == '+' || c == '-' || c == '.'))
		if !ok {
			return false
		}
	}
	return true
}

func hasBootstrapTrimPrefix(rel string) bool {
	for _, p := range bootstrapTrimPrefixes {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// ReadArMembers parses a Debian .deb (GNU ar) archive into a map of member name -> raw bytes.
func ReadArMembers(debPath string) (map[string][]byte, error) {
	f, err := os.Open(debPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := info.Size()

	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != "!<arch>\n" {
		return nil, fmt.Errorf("not a valid deb (ar) archive: %s", debPath)
	}

	members := make(map[string][]byte)
	var hdr [60]byte
	pos := int64(8)
	for {
		n, err := io.ReadFull(f, hdr[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) && n < 60 {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read ar header in %s: %w", debPath, err)
		}
		if hdr[58] != '`' || hdr[59] != '\n' {
			return nil, fmt.Errorf("corrupt ar header trailer in %s at offset %d", debPath, pos)
		}
		pos += 60
		name := strings.TrimRight(strings.TrimSpace(string(hdr[:16])), "/")
		if name == "" {
			return nil, fmt.Errorf("empty ar member name in %s", debPath)
		}
		sizeStr := strings.TrimSpace(string(hdr[48:58]))
		size, pErr := strconv.ParseInt(sizeStr, 10, 64)
		if pErr != nil || size < 0 || size > fileSize-pos {
			return nil, fmt.Errorf("invalid ar member size %q in %s", sizeStr, debPath)
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(f, data); err != nil {
			return nil, fmt.Errorf("read ar member %q in %s: %w", name, debPath, err)
		}
		pos += size
		if size%2 == 1 {
			var pad [1]byte
			_, _ = io.ReadFull(f, pad[:])
			pos++
		}
		members[name] = data
	}
	return members, nil
}

func openCompressedTar(memberName string, raw []byte) (*tar.Reader, func(), error) {
	lower := strings.ToLower(memberName)
	switch {
	case strings.HasSuffix(lower, ".gz") || strings.HasSuffix(lower, ".tgz") || (len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b):
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, nil, fmt.Errorf("gzip decode %s: %w", memberName, err)
		}
		return tar.NewReader(gz), func() { _ = gz.Close() }, nil

	case strings.HasSuffix(lower, ".bz2") || strings.HasSuffix(lower, ".tbz2") || (len(raw) >= 3 && raw[0] == 'B' && raw[1] == 'Z' && raw[2] == 'h'):
		bz := bzip2.NewReader(bytes.NewReader(raw))
		return tar.NewReader(bz), func() {}, nil

	case strings.HasSuffix(lower, ".xz") || (len(raw) >= 6 && bytes.Equal(raw[:6], []byte{0xfd, '7', 'z', 'X', 'Z', 0x00})):
		xzBin, err := exec.LookPath("xz")
		if err != nil {
			return nil, nil, fmt.Errorf("xz binary required to extract %s: %w", memberName, err)
		}
		cmd := exec.Command(xzBin, "-dc")
		cmd.Stdin = bytes.NewReader(raw)
		out, err := cmd.Output()
		if err != nil {
			return nil, nil, fmt.Errorf("xz -dc failed for %s: %w", memberName, err)
		}
		return tar.NewReader(bytes.NewReader(out)), func() {}, nil

	case strings.HasSuffix(lower, ".zst") || (len(raw) >= 4 && bytes.Equal(raw[:4], []byte{0x28, 0xb5, 0x2f, 0xfd})):
		zstdBin, err := exec.LookPath("zstd")
		if err != nil {
			return nil, nil, fmt.Errorf("zstd binary required to extract %s: %w", memberName, err)
		}
		cmd := exec.Command(zstdBin, "-dc")
		cmd.Stdin = bytes.NewReader(raw)
		out, err := cmd.Output()
		if err != nil {
			return nil, nil, fmt.Errorf("zstd -dc failed for %s: %w", memberName, err)
		}
		return tar.NewReader(bytes.NewReader(out)), func() {}, nil

	default:
		return tar.NewReader(bytes.NewReader(raw)), func() {}, nil
	}
}

func extractDebIntoBootstrap(debPath, dest string, trim bool, newSLLines *[]string, symlinks map[string]string, fileModes map[string]int64) error {
	if info, err := os.Stat(debPath); err != nil || info.IsDir() {
		return fmt.Errorf("extra deb file not found: %s", debPath)
	}
	fmt.Printf("[pack_bootstrap] Ingesting extra package: %s\n", debPath)

	members, err := ReadArMembers(debPath)
	if err != nil {
		return err
	}

	var controlKey, dataKey string
	for k := range members {
		if strings.HasPrefix(k, "control.tar") && controlKey == "" {
			controlKey = k
		}
		if strings.HasPrefix(k, "data.tar") && dataKey == "" {
			dataKey = k
		}
	}
	if controlKey == "" {
		return fmt.Errorf("control.tar missing in %s", debPath)
	}
	if dataKey == "" {
		return fmt.Errorf("data.tar missing in %s", debPath)
	}

	// Parse control fields from control.tar*
	ctrlFields := make(map[string]string)
	ctrlTr, ctrlClose, err := openCompressedTar(controlKey, members[controlKey])
	if err != nil {
		return fmt.Errorf("open %s in %s: %w", controlKey, debPath, err)
	}
	foundControl := false
	for {
		hdr, err := ctrlTr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			ctrlClose()
			return fmt.Errorf("read %s in %s: %w", controlKey, debPath, err)
		}
		cleanName := strings.TrimPrefix(hdr.Name, "./")
		if cleanName == "control" {
			rawCtrl, rErr := io.ReadAll(ctrlTr)
			if rErr != nil {
				ctrlClose()
				return rErr
			}
			for _, line := range strings.Split(string(rawCtrl), "\n") {
				line = strings.TrimSuffix(line, "\r")
				if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
					continue
				}
				if colon := strings.IndexByte(line, ':'); colon > 0 {
					k := strings.TrimSpace(line[:colon])
					v := strings.TrimSpace(line[colon+1:])
					ctrlFields[k] = v
				}
			}
			foundControl = true
			break
		}
	}
	ctrlClose()
	if !foundControl {
		return fmt.Errorf("control file missing in %s (%s)", controlKey, debPath)
	}

	pkgName := ctrlFields["Package"]
	version := ctrlFields["Version"]
	arch := ctrlFields["Architecture"]
	if arch == "" {
		arch = "aarch64"
	}
	if pkgName == "" || version == "" {
		return fmt.Errorf("invalid control fields in %s: missing Package or Version", debPath)
	}
	if !isValidDebPkgName(pkgName) {
		return fmt.Errorf("invalid Package name %q in %s", pkgName, debPath)
	}

	dataTr, dataClose, err := openCompressedTar(dataKey, members[dataKey])
	if err != nil {
		return fmt.Errorf("open %s in %s: %w", dataKey, debPath, err)
	}
	defer dataClose()

	var installedFiles []string
	addedFiles := 0
	addedLinks := 0
	prunedFiles := 0

	for {
		hdr, err := dataTr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read %s in %s: %w", dataKey, debPath, err)
		}
		trimmed := trimLeadingDotSlash(hdr.Name)
		parts := strings.Split(trimmed, "/")
		usrIdx := -1
		for i, p := range parts {
			if p == "usr" {
				usrIdx = i
				break
			}
		}
		if usrIdx < 0 || usrIdx+1 >= len(parts) {
			continue
		}
		relName := strings.TrimSuffix(strings.Join(parts[usrIdx+1:], "/"), "/")
		if relName == "" {
			continue
		}
		if trim && hasBootstrapTrimPrefix(relName) {
			prunedFiles++
			continue
		}

		targetPath := filepath.Join(dest, filepath.FromSlash(relName))
		if !isInsideDir(dest, targetPath) {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			delete(fileModes, relName)
			symlinks[relName] = hdr.Linkname
			*newSLLines = append(*newSLLines, hdr.Linkname+"←./"+relName)
			installedFiles = append(installedFiles, relName)
			addedLinks++
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			delete(symlinks, relName)
			outF, cErr := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if cErr != nil {
				return cErr
			}
			_, cpErr := io.Copy(outF, dataTr)
			clErr := outF.Close()
			if cpErr != nil {
				return cpErr
			}
			if clErr != nil {
				return clErr
			}
			mode := hdr.Mode & 0o7777
			if mode == 0 {
				mode = 0o644
			}
			fileModes[relName] = mode
			if runtime.GOOS != "windows" {
				_ = os.Chmod(targetPath, os.FileMode(mode))
			}
			installedFiles = append(installedFiles, relName)
			addedFiles++
		}
	}

	// Update var/lib/dpkg/status
	dpkgStatus := filepath.Join(dest, "var", "lib", "dpkg", "status")
	if err := os.MkdirAll(filepath.Dir(dpkgStatus), 0o755); err != nil {
		return err
	}
	statusContent := ""
	if rawStatus, rErr := os.ReadFile(dpkgStatus); rErr == nil {
		statusContent = string(rawStatus)
	}
	if !strings.Contains(statusContent, "Package: "+pkgName+"\n") {
		section := ctrlFields["Section"]
		if section == "" {
			section = "vcs"
		}
		installedSize := ctrlFields["Installed-Size"]
		if installedSize == "" {
			installedSize = "0"
		}
		maintainer := ctrlFields["Maintainer"]
		if maintainer == "" {
			maintainer = "Paragrav"
		}
		description := ctrlFields["Description"]
		if description == "" {
			description = pkgName
		}
		stanza := fmt.Sprintf(
			"Package: %s\nStatus: install ok installed\nPriority: optional\nSection: %s\nInstalled-Size: %s\nMaintainer: %s\nArchitecture: %s\nVersion: %s\nDepends: %s\nDescription: %s\n\n",
			pkgName, section, installedSize, maintainer, arch, version, ctrlFields["Depends"], description,
		)
		prefixSep := ""
		if len(statusContent) > 0 && !strings.HasSuffix(statusContent, "\n\n") {
			if strings.HasSuffix(statusContent, "\n") {
				prefixSep = "\n"
			} else {
				prefixSep = "\n\n"
			}
		}
		f, oErr := os.OpenFile(dpkgStatus, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if oErr != nil {
			return oErr
		}
		_, wErr := f.WriteString(prefixSep + stanza)
		cErr := f.Close()
		if wErr != nil {
			return wErr
		}
		if cErr != nil {
			return cErr
		}
		fileModes["var/lib/dpkg/status"] = 0o644
	}

	// Update var/lib/pkg/installed/<pkg>.{meta,files}
	pkgInstalledDir := filepath.Join(dest, "var", "lib", "pkg", "installed")
	if err := os.MkdirAll(pkgInstalledDir, 0o755); err != nil {
		return err
	}
	metaContent := fmt.Sprintf("name=%s\nversion=%s\narch=%s\n", pkgName, version, arch)
	metaPath := filepath.Join(pkgInstalledDir, pkgName+".meta")
	if err := os.WriteFile(metaPath, []byte(metaContent), 0o644); err != nil {
		return err
	}
	fileModes["var/lib/pkg/installed/"+pkgName+".meta"] = 0o644

	sort.Strings(installedFiles)
	filesContent := strings.Join(installedFiles, "\n") + "\n"
	filesPath := filepath.Join(pkgInstalledDir, pkgName+".files")
	if err := os.WriteFile(filesPath, []byte(filesContent), 0o644); err != nil {
		return err
	}
	fileModes["var/lib/pkg/installed/"+pkgName+".files"] = 0o644

	fmt.Printf("[pack_bootstrap] Ingested %s %s: %d files, %d symlinks (pruned %d doc files)\n",
		pkgName, version, addedFiles, addedLinks, prunedFiles)
	return nil
}

// PackBootstrap unpacks bootstrap-aarch64.zip, trims doc/man/info/installed-tests
// (unless opts.NoTrim), preserves symlinks, updates SYMLINKS.txt, ingests any
// opts.ExtraDebs, and packs a deterministic bootstrap.tar.gz.
func PackBootstrap(opts PackBootstrapOptions) error {
	if opts.ZipPath == "" {
		return errors.New("ZipPath is required")
	}
	if opts.OutTarGz == "" {
		return errors.New("OutTarGz is required")
	}
	if info, err := os.Stat(opts.ZipPath); err != nil || info.IsDir() {
		return fmt.Errorf("input zip not found: %s", opts.ZipPath)
	}

	trim := !opts.NoTrim
	tmpDir, err := os.MkdirTemp("", "bootstrap_build_")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	dest, err := filepath.Abs(tmpDir)
	if err != nil {
		return err
	}

	zr, err := zip.OpenReader(opts.ZipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", opts.ZipPath, err)
	}
	defer zr.Close()

	var slRaw string
	foundSYMLINKS := false
	for _, f := range zr.File {
		if f.Name == "SYMLINKS.txt" {
			rc, oErr := f.Open()
			if oErr != nil {
				return oErr
			}
			raw, rErr := io.ReadAll(rc)
			rc.Close()
			if rErr != nil {
				return rErr
			}
			slRaw = string(raw)
			foundSYMLINKS = true
			break
		}
	}
	if !foundSYMLINKS {
		return fmt.Errorf("SYMLINKS.txt not found in %s", opts.ZipPath)
	}

	totalFiles := 0
	prunedFiles := 0
	var prunedBytes uint64
	fileModes := make(map[string]int64)
	symlinks := make(map[string]string)

	for _, f := range zr.File {
		name := trimLeadingDotSlash(f.Name)
		if name == "" || strings.HasSuffix(name, "/") || name == "SYMLINKS.txt" {
			continue
		}
		totalFiles++
		if trim && hasBootstrapTrimPrefix(name) {
			prunedFiles++
			prunedBytes += f.UncompressedSize64
			continue
		}

		targetFile := filepath.Join(dest, filepath.FromSlash(name))
		if !isInsideDir(dest, targetFile) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
			return err
		}

		rc, oErr := f.Open()
		if oErr != nil {
			return oErr
		}
		outF, cErr := os.OpenFile(targetFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if cErr != nil {
			rc.Close()
			return cErr
		}
		_, cpErr := io.Copy(outF, rc)
		rc.Close()
		clErr := outF.Close()
		if cpErr != nil {
			return cpErr
		}
		if clErr != nil {
			return clErr
		}

		mode := int64((f.ExternalAttrs >> 16) & 0o7777)
		if mode == 0 {
			mode = 0o644
		}
		fileModes[name] = mode
		if runtime.GOOS != "windows" {
			_ = os.Chmod(targetFile, os.FileMode(mode))
		}
	}

	// Process SYMLINKS.txt entries
	var newSLLines []string
	for _, rawLine := range strings.Split(slRaw, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		sepIdx := strings.Index(line, "←")
		if sepIdx < 0 {
			continue
		}
		target := line[:sepIdx]
		linkName := line[sepIdx+len("←"):]
		relName := trimLeadingDotSlash(linkName)
		if relName == "" {
			continue
		}
		if trim && hasBootstrapTrimPrefix(relName) {
			continue
		}
		linkPath := filepath.Join(dest, filepath.FromSlash(relName))
		if !isInsideDir(dest, linkPath) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
			return err
		}
		_ = os.Remove(linkPath)
		delete(fileModes, relName)
		symlinks[relName] = target
		newSLLines = append(newSLLines, target+"←"+linkName)
	}

	// Ingest extra deb packages if provided
	for _, deb := range opts.ExtraDebs {
		if err := extractDebIntoBootstrap(deb, dest, trim, &newSLLines, symlinks, fileModes); err != nil {
			return err
		}
	}

	// Write clean SYMLINKS.txt
	slOutPath := filepath.Join(dest, "SYMLINKS.txt")
	slOutContent := ""
	if len(newSLLines) > 0 {
		slOutContent = strings.Join(newSLLines, "\n") + "\n"
	} else {
		slOutContent = "\n"
	}
	if err := os.WriteFile(slOutPath, []byte(slOutContent), 0o644); err != nil {
		return err
	}
	fileModes["SYMLINKS.txt"] = 0o644

	fmt.Printf("[pack_bootstrap] Extracted: %d base files (pruned %d doc/man files, ~%.2f MB)\n",
		totalFiles-prunedFiles, prunedFiles, float64(prunedBytes)/(1024*1024))
	fmt.Printf("[pack_bootstrap] Symlinks: %d total preserved\n", len(newSLLines))

	// Pack deterministic bootstrap.tar.gz
	absOut, err := filepath.Abs(opts.OutTarGz)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return err
	}
	tmpF, err := os.CreateTemp(filepath.Dir(absOut), ".bootstrap_tmp_*")
	if err != nil {
		return err
	}
	tmpTar := tmpF.Name()
	_ = tmpF.Close()

	if err := writeDeterministicBootstrapTarGz(dest, tmpTar, symlinks, fileModes); err != nil {
		_ = os.Remove(tmpTar)
		return err
	}
	if err := os.Rename(tmpTar, absOut); err != nil {
		_ = os.Remove(tmpTar)
		return err
	}
	if st, stErr := os.Stat(absOut); stErr == nil {
		fmt.Printf("[pack_bootstrap] Successfully wrote: %s (%.2f MB)\n", absOut, float64(st.Size())/(1024*1024))
	}
	return nil
}

type tarItem struct {
	rel      string
	kind     byte
	diskPath string
	linkDest string
	mode     int64
}

func writeDeterministicBootstrapTarGz(dest, outPath string, symlinks map[string]string, fileModes map[string]int64) error {
	dirSet := make(map[string]bool)
	var items []tarItem

	err := filepath.WalkDir(dest, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dest, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			dirSet[relSlash] = true
			return nil
		}
		if _, isSym := symlinks[relSlash]; isSym {
			return nil
		}
		mode := fileModes[relSlash]
		if mode == 0 {
			if info, stErr := d.Info(); stErr == nil {
				mode = int64(info.Mode().Perm())
			}
			if mode == 0 {
				mode = 0o644
			}
		}
		items = append(items, tarItem{
			rel:      relSlash,
			kind:     tar.TypeReg,
			diskPath: path,
			mode:     mode,
		})
		return nil
	})
	if err != nil {
		return err
	}

	for rel, target := range symlinks {
		dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
		for dir != "." && dir != "" && dir != "/" {
			dirSet[dir] = true
			next := filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir)))
			if next == dir {
				break
			}
			dir = next
		}
		items = append(items, tarItem{
			rel:      rel,
			kind:     tar.TypeSymlink,
			linkDest: target,
			mode:     0o777,
		})
	}

	for dir := range dirSet {
		items = append(items, tarItem{
			rel:  dir,
			kind: tar.TypeDir,
			mode: 0o755,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].rel != items[j].rel {
			return items[i].rel < items[j].rel
		}
		return items[i].kind < items[j].kind
	})

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	gz, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		f.Close()
		return err
	}
	epoch := time.Unix(0, 0).UTC()
	gz.ModTime = epoch
	tw := tar.NewWriter(gz)

	// Root "." directory header matching tarfile.add(dest, arcname=".")
	if err := tw.WriteHeader(&tar.Header{
		Name:     ".",
		Typeflag: tar.TypeDir,
		Mode:     0o755,
		ModTime:  epoch,
	}); err != nil {
		tw.Close()
		gz.Close()
		f.Close()
		return err
	}

	for _, item := range items {
		arcName := "./" + item.rel
		switch item.kind {
		case tar.TypeDir:
			if err := tw.WriteHeader(&tar.Header{
				Name:     arcName,
				Typeflag: tar.TypeDir,
				Mode:     item.mode,
				ModTime:  epoch,
			}); err != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return err
			}
		case tar.TypeSymlink:
			if err := tw.WriteHeader(&tar.Header{
				Name:     arcName,
				Typeflag: tar.TypeSymlink,
				Linkname: item.linkDest,
				Mode:     0o777,
				ModTime:  epoch,
			}); err != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return err
			}
		case tar.TypeReg:
			st, stErr := os.Stat(item.diskPath)
			if stErr != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return stErr
			}
			if err := tw.WriteHeader(&tar.Header{
				Name:     arcName,
				Typeflag: tar.TypeReg,
				Mode:     item.mode,
				Size:     st.Size(),
				ModTime:  epoch,
			}); err != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return err
			}
			inF, oErr := os.Open(item.diskPath)
			if oErr != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return oErr
			}
			_, cpErr := io.Copy(tw, inF)
			inF.Close()
			if cpErr != nil {
				tw.Close()
				gz.Close()
				f.Close()
				return cpErr
			}
		}
	}

	if err := tw.Close(); err != nil {
		gz.Close()
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// TreeDigest computes the deterministic SHA-256 digest of a directory tree,
// hashing sorted relative POSIX paths (`rel + "\0" + bytes + "\0"`) independently
// of mtimes and host paths (exact parity with env/scripts/make_manifest.py).
func TreeDigest(root string) (string, error) {
	type fileEntry struct {
		rel   string
		parts []string
		abs   string
	}
	var files []fileEntry
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		info, stErr := os.Stat(path)
		if stErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, rErr := filepath.Rel(root, path)
		if rErr != nil {
			return rErr
		}
		relSlash := filepath.ToSlash(rel)
		files = append(files, fileEntry{
			rel:   relSlash,
			parts: strings.Split(relSlash, "/"),
			abs:   path,
		})
		return nil
	})
	if err != nil {
		return "", err
	}

	// Match Python pathlib.Path component-wise ordering.
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i].parts, files[j].parts
		minLen := len(a)
		if len(b) < minLen {
			minLen = len(b)
		}
		for k := 0; k < minLen; k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})

	h := sha256.New()
	buf := make([]byte, 1024*1024)
	var nul [1]byte
	for _, fe := range files {
		h.Write([]byte(fe.rel))
		h.Write(nul[:])
		f, oErr := os.Open(fe.abs)
		if oErr != nil {
			return nilErrString(oErr)
		}
		_, cpErr := io.CopyBuffer(h, f, buf)
		f.Close()
		if cpErr != nil {
			return "", cpErr
		}
		h.Write(nul[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func nilErrString(err error) (string, error) {
	return "", err
}

func isValidSeedPkgChar(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	return r == '+' || r == '.' || r == '-' || r == '_'
}

// ReadSeedPackages parses optional seed-packages.txt under root, stripping comments,
// validating characters, deduplicating, and sorting ascending.
func ReadSeedPackages(root string) ([]string, error) {
	p := filepath.Join(root, "seed-packages.txt")
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(raw), "\n") {
		if hash := strings.IndexByte(line, '#'); hash >= 0 {
			line = line[:hash]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, r := range line {
			if !isValidSeedPkgChar(r) {
				return nil, fmt.Errorf("invalid seed package name: %q", line)
			}
		}
		seen[line] = true
	}
	out := make([]string, 0, len(seen))
	for pkg := range seen {
		out = append(out, pkg)
	}
	sort.Strings(out)
	return out, nil
}

func countTarGzSymlinks(tarGzPath string) (int, error) {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, fmt.Errorf("open gzip %s: %w", tarGzPath, err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("read tar %s: %w", tarGzPath, err)
		}
		if hdr.Typeflag == tar.TypeSymlink {
			count++
		}
	}
	return count, nil
}

// MakeManifest computes the deterministic schema-1 EnvManifest for a staged env directory.
func MakeManifest(root string) (*EnvManifest, error) {
	bootstrapPath := filepath.Join(root, "bootstrap", "bootstrap.tar.gz")
	overlayDir := filepath.Join(root, "overlay")
	pkgDir := filepath.Join(root, "pkg")

	for _, req := range []string{bootstrapPath, overlayDir, pkgDir} {
		if _, err := os.Stat(req); err != nil {
			return nil, fmt.Errorf("required env bundle input is missing: %s", req)
		}
	}

	bootSHA, err := SHA256File(bootstrapPath)
	if err != nil {
		return nil, err
	}
	symCount, err := countTarGzSymlinks(bootstrapPath)
	if err != nil {
		return nil, err
	}
	overlaySHA, err := TreeDigest(overlayDir)
	if err != nil {
		return nil, err
	}
	pkgSHA, err := TreeDigest(pkgDir)
	if err != nil {
		return nil, err
	}
	seedPkgs, err := ReadSeedPackages(root)
	if err != nil {
		return nil, err
	}
	if seedPkgs == nil {
		seedPkgs = []string{}
	}

	identity := envManifestIdentity{
		BootstrapSha256:       bootSHA,
		BootstrapSymlinkCount: symCount,
		OverlaySha256:         overlaySHA,
		PkgSha256:             pkgSHA,
		Schema:                EnvManifestSchema,
		SeedPackages:          seedPkgs,
	}
	canonical, err := json.Marshal(identity)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	bundleID := hex.EncodeToString(sum[:])

	return &EnvManifest{
		BootstrapSha256:       identity.BootstrapSha256,
		BootstrapSymlinkCount: identity.BootstrapSymlinkCount,
		BundleId:              bundleID,
		OverlaySha256:         identity.OverlaySha256,
		PkgSha256:             identity.PkgSha256,
		Schema:                identity.Schema,
		SeedPackages:          identity.SeedPackages,
	}, nil
}

// MarshalManifestJSON serializes m with 2-space indentation, sorted keys, and trailing newline
// matching Python json.dumps(..., indent=2, sort_keys=True) + "\n".
func MarshalManifestJSON(m *EnvManifest) ([]byte, error) {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// WriteManifest computes and writes <root>/manifest.json.
func WriteManifest(root string) (*EnvManifest, error) {
	m, err := MakeManifest(root)
	if err != nil {
		return nil, err
	}
	data, err := MarshalManifestJSON(m)
	if err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(root, "manifest.json")
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		return nil, err
	}
	fmt.Printf("[env.manifest] bundle=%s -> %s\n", m.BundleId, manifestPath)
	return m, nil
}

// VerifyManifest verifies that <root>/manifest.json exists and matches MakeManifest(root)
// byte-for-byte.
func VerifyManifest(root string) error {
	manifestPath := filepath.Join(root, "manifest.json")
	actual, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("manifest missing: %s", manifestPath)
		}
		return err
	}
	m, err := MakeManifest(root)
	if err != nil {
		return err
	}
	expected, err := MarshalManifestJSON(m)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, expected) {
		return fmt.Errorf("manifest is stale: %s", manifestPath)
	}
	fmt.Printf("[env.manifest] verified %s\n", manifestPath)
	return nil
}

// PackEnvAssets implements env/build.sh modes: bootstrap, assets, all, manifest.
func PackEnvAssets(opts EnvPackOptions) error {
	envDir := opts.EnvDir
	if envDir == "" {
		root := opts.ProjectRoot
		if root == "" {
			var err error
			root, err = os.Getwd()
			if err != nil {
				return err
			}
		}
		envDir = filepath.Join(root, "env")
	}
	assetsDir := opts.AssetsDir
	if assetsDir == "" {
		if envAssets := os.Getenv("ASSETS"); envAssets != "" {
			assetsDir = envAssets
		} else {
			assetsDir = filepath.Join(envDir, "dist")
		}
	}
	mode := opts.Mode
	if mode == "" {
		mode = "all"
	}

	buildBootstrap := func() error {
		zipPath := filepath.Join(envDir, "bootstrap", "bootstrap-aarch64.zip")
		outTar := filepath.Join(envDir, "bootstrap", "bootstrap.tar.gz")
		if _, err := os.Stat(zipPath); err != nil {
			return fmt.Errorf("missing %s", zipPath)
		}
		var extraDebs []string
		pkgDebDir := filepath.Join(envDir, "packages")
		if entries, err := os.ReadDir(pkgDebDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".deb") {
					extraDebs = append(extraDebs, filepath.Join(pkgDebDir, e.Name()))
				}
			}
			sort.Strings(extraDebs)
		}
		return PackBootstrap(PackBootstrapOptions{
			ZipPath:   zipPath,
			OutTarGz:  outTar,
			NoTrim:    opts.NoTrim,
			ExtraDebs: extraDebs,
		})
	}

	packAssets := func() error {
		bootTar := filepath.Join(envDir, "bootstrap", "bootstrap.tar.gz")
		if _, err := os.Stat(bootTar); err != nil {
			if err := buildBootstrap(); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(assetsDir); err != nil {
			return err
		}
		distEnv := filepath.Join(assetsDir, "env")
		if err := os.MkdirAll(filepath.Join(distEnv, "bootstrap"), 0o755); err != nil {
			return err
		}

		// Copy pkg/ if present; in pure-Go repos where pkg lives in overlay/bin/pkg,
		// ensure an empty pkg/ dir exists so manifest schema 1 remains valid.
		pkgSrc := filepath.Join(envDir, "pkg")
		pkgDst := filepath.Join(distEnv, "pkg")
		if info, err := os.Stat(pkgSrc); err == nil && info.IsDir() {
			if _, err := copyTreeFilter(pkgSrc, pkgDst, nil); err != nil {
				return fmt.Errorf("stage env/pkg: %w", err)
			}
		} else {
			if err := os.MkdirAll(pkgDst, 0o755); err != nil {
				return err
			}
		}

		overlaySrc := filepath.Join(envDir, "overlay")
		overlayDst := filepath.Join(distEnv, "overlay")
		if _, err := copyTreeFilter(overlaySrc, overlayDst, nil); err != nil {
			return fmt.Errorf("stage env/overlay: %w", err)
		}

		if _, err := copyFileWithMode(bootTar, filepath.Join(distEnv, "bootstrap", "bootstrap.tar.gz"), 0o644); err != nil {
			return fmt.Errorf("stage bootstrap.tar.gz: %w", err)
		}

		seedSrc := filepath.Join(envDir, "seed-packages.txt")
		if info, err := os.Stat(seedSrc); err == nil && !info.IsDir() {
			if _, err := copyFileWithMode(seedSrc, filepath.Join(distEnv, "seed-packages.txt"), 0o644); err != nil {
				return fmt.Errorf("stage seed-packages.txt: %w", err)
			}
		}

		if _, err := WriteManifest(distEnv); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "build: assets -> %s\n", assetsDir)
		return nil
	}

	switch mode {
	case "bootstrap":
		return buildBootstrap()
	case "assets", "all":
		return packAssets()
	case "manifest":
		distEnv := filepath.Join(assetsDir, "env")
		if opts.Check {
			return VerifyManifest(distEnv)
		}
		_, err := WriteManifest(distEnv)
		return err
	default:
		return fmt.Errorf("unknown env mode %q (expected bootstrap|assets|all|manifest)", mode)
	}
}
