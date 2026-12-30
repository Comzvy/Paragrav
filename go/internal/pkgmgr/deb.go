package pkgmgr

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	arMagic              = "!<arch>\n"
	maxExtractFileBytes  = int64(1) << 30 // 1 GiB per file
	maxExtractTotalBytes = int64(2) << 30 // 2 GiB total per .deb
)

type arMemberMeta struct {
	Name   string
	Offset int64
	Size   int64
}

func scanArMembers(f *os.File) ([]arMemberMeta, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	magic := make([]byte, len(arMagic))
	if _, err := io.ReadFull(f, magic); err != nil {
		return nil, fmt.Errorf("invalid ar archive: %w", err)
	}
	if string(magic) != arMagic {
		return nil, fmt.Errorf("invalid ar magic")
	}

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := info.Size()

	var members []arMemberMeta
	off := int64(len(arMagic))
	hdr := make([]byte, 60)
	for {
		if off < 0 || off >= fileSize {
			break
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return nil, err
		}
		n, err := io.ReadFull(f, hdr)
		if err == io.EOF || err == io.ErrUnexpectedEOF || n < 60 {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr[58] != '`' || hdr[59] != '\n' {
			return nil, fmt.Errorf("corrupt ar header at offset %d", off)
		}
		name := strings.TrimRight(string(hdr[0:16]), " ")
		name = strings.TrimSuffix(name, "/")
		sizeStr := strings.TrimSpace(string(hdr[48:58]))
		size, err := strconv.ParseInt(sizeStr, 10, 64)
		if err != nil || name == "" || size < 0 {
			return nil, fmt.Errorf("invalid ar member header at offset %d", off)
		}
		dataOff := off + 60
		if dataOff > fileSize || size > fileSize-dataOff {
			return nil, fmt.Errorf("truncated or out-of-bounds ar member %q at offset %d", name, off)
		}
		members = append(members, arMemberMeta{
			Name:   name,
			Offset: dataOff,
			Size:   size,
		})
		pad := size % 2
		if pad > fileSize-dataOff-size {
			break
		}
		off = dataOff + size + pad
	}
	return members, nil
}

// ArMembers returns the ordered list of member names inside a .deb (ar) archive.
func ArMembers(debPath string) ([]string, error) {
	f, err := os.Open(debPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	metas, err := scanArMembers(f)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(metas))
	for i, m := range metas {
		out[i] = m.Name
	}
	return out, nil
}

// DebMemberName finds the first ar member matching ^kind.tar.* (e.g. control.tar.xz, data.tar.gz).
func DebMemberName(debPath, kind string) (string, error) {
	members, err := ArMembers(debPath)
	if err != nil {
		return "", err
	}
	prefix := kind + ".tar"
	for _, m := range members {
		if m == prefix || strings.HasPrefix(m, prefix+".") {
			return m, nil
		}
	}
	return "", fmt.Errorf("member %s.tar.* not found in %s", kind, debPath)
}

func openDebTarMember(debPath, kind string) (*tar.Reader, func() error, error) {
	f, err := os.Open(debPath)
	if err != nil {
		return nil, nil, err
	}
	metas, err := scanArMembers(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	prefix := kind + ".tar"
	var chosen *arMemberMeta
	for i := range metas {
		if metas[i].Name == prefix || strings.HasPrefix(metas[i].Name, prefix+".") {
			chosen = &metas[i]
			break
		}
	}
	if chosen == nil {
		f.Close()
		return nil, nil, fmt.Errorf("member %s.tar.* not found in %s", kind, debPath)
	}

	section := io.NewSectionReader(f, chosen.Offset, chosen.Size)
	switch {
	case strings.HasSuffix(chosen.Name, ".gz"):
		gr, err := gzip.NewReader(section)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		cleanup := func() error {
			e1 := gr.Close()
			e2 := f.Close()
			if e1 != nil {
				return e1
			}
			return e2
		}
		return tar.NewReader(gr), cleanup, nil

	case strings.HasSuffix(chosen.Name, ".bz2"):
		br := bzip2.NewReader(section)
		return tar.NewReader(br), f.Close, nil

	case strings.HasSuffix(chosen.Name, ".xz"):
		return spawnDecompressTar("xz", []string{"-dc"}, section, f)

	case strings.HasSuffix(chosen.Name, ".zst"):
		return spawnDecompressTar("zstd", []string{"-dc"}, section, f)

	default:
		return tar.NewReader(section), f.Close, nil
	}
}

func spawnDecompressTar(bin string, args []string, r io.Reader, backing *os.File) (*tar.Reader, func() error, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = r
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = backing.Close()
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = backing.Close()
		return nil, nil, fmt.Errorf("failed to start %s: %w", bin, err)
	}
	cleanup := func() error {
		defer cancel()
		// Drain small tar EOF trailer (<= 64 KiB) so normal completion exits cleanly and reports
		// real decompressor errors; abort immediately via cancel() if caller stopped early.
		_, drainErr := io.CopyN(io.Discard, stdout, 64*1024)
		aborted := drainErr == nil
		if aborted {
			cancel()
		}
		_ = stdout.Close()
		waitErr := cmd.Wait()
		closeErr := backing.Close()
		if !aborted && waitErr != nil {
			return fmt.Errorf("%s failed (%s): %w", bin, strings.TrimSpace(stderrBuf.String()), waitErr)
		}
		return closeErr
	}
	return tar.NewReader(stdout), cleanup, nil
}

// DebField reads a single control field value from control.tar.* in a .deb archive.
func DebField(debPath, field string) (string, error) {
	tr, cleanup, err := openDebTarMember(debPath, "control")
	if err != nil {
		return "", err
	}
	defer cleanup()

	prefix := field + ":"
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Name != "./control" && hdr.Name != "control" {
			continue
		}
        scanner := bufio.NewScanner(io.LimitReader(tr, 4*1024*1024))
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
				val := strings.TrimSpace(line[len(prefix):])
				return val, nil
			}
		}
		return "", scanner.Err()
	}
	return "", fmt.Errorf("control file not found in %s", debPath)
}

func normalizeAbsPOSIX(p string) string {
	parts := strings.Split(p, "/")
	var stack []string
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(stack) == 0 {
				return ""
			}
			stack = stack[:len(stack)-1]
		} else {
			stack = append(stack, seg)
		}
	}
	if len(stack) == 0 {
		return "/"
	}
	return "/" + strings.Join(stack, "/")
}

type parsedPrefixPath struct {
	root  bool
	parts []string
	rel   string
}

func parsePrefixPath(raw string, appID *string) (parsedPrefixPath, bool) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") || strings.IndexByte(raw, 0) >= 0 {
		return parsedPrefixPath{}, false
	}
	if raw == "." || raw == "./" {
		return parsedPrefixPath{root: true}, true
	}
	if !strings.HasPrefix(raw, "./") {
		return parsedPrefixPath{}, false
	}
	p := strings.TrimSuffix(raw[2:], "/")
	if p == "" {
		return parsedPrefixPath{}, false
	}
	parts := strings.Split(p, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return parsedPrefixPath{}, false
		}
	}
	n := len(parts)
	if parts[0] != "data" {
		return parsedPrefixPath{}, false
	}
	if n >= 2 && parts[1] != "data" {
		return parsedPrefixPath{}, false
	}
	if n >= 3 {
		if !ValidPackageName(parts[2]) {
			return parsedPrefixPath{}, false
		}
		if *appID == "" {
			*appID = parts[2]
		} else if parts[2] != *appID {
			return parsedPrefixPath{}, false
		}
	}
	if n >= 4 && parts[3] != "files" {
		return parsedPrefixPath{}, false
	}
	if n >= 5 && parts[4] != "usr" {
		return parsedPrefixPath{}, false
	}
	rel := ""
	if n >= 6 {
		rel = strings.Join(parts[5:], "/")
	}
	return parsedPrefixPath{root: false, parts: parts, rel: rel}, true
}

// ValidateTarStream enforces fail-closed security validation over a deb data.tar stream.
func ValidateTarStream(tr *tar.Reader, prefix string) error {
	normPrefix := ""
	if prefix != "" {
		normPrefix = normalizeAbsPOSIX(filepath.ToSlash(prefix))
		if normPrefix == "/" {
			normPrefix = ""
		}
	}

	appID := ""
	symlinks := make(map[string]struct{})
	dirsUsed := make(map[string]struct{})
	regFiles := make(map[string]struct{})

	checkAncestors := func(parts []string) bool {
		anc := ""
		for i := 5; i < len(parts)-1; i++ {
			if anc == "" {
				anc = parts[i]
			} else {
				anc += "/" + parts[i]
			}
			if _, isSym := symlinks[anc]; isSym {
				return false
			}
			dirsUsed[anc] = struct{}{}
		}
		return true
	}

	const maxTarEntries = 100000
	entries := 0
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("tar stream read error: %w", err)
		}
		entries++
		if entries > maxTarEntries {
			return fmt.Errorf("rejected tar stream exceeding %d entries", maxTarEntries)
		}
		if hdr.Size < 0 || hdr.Size > maxExtractFileBytes {
			return fmt.Errorf("rejected tar entry %q exceeding size limit (%d bytes)", hdr.Name, hdr.Size)
		}
		totalBytes += hdr.Size
		if totalBytes > maxExtractTotalBytes {
			return fmt.Errorf("rejected tar stream exceeding total decompressed limit (%d bytes)", maxExtractTotalBytes)
		}

		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeRegA, tar.TypeDir, tar.TypeSymlink, tar.TypeLink:
		default:
			return fmt.Errorf("rejected disallowed tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}

		if hdr.Typeflag == tar.TypeSymlink {
			pinfo, ok := parsePrefixPath(hdr.Name, &appID)
			if !ok || len(pinfo.parts) < 6 {
				return fmt.Errorf("rejected symlink path outside prefix: %q", hdr.Name)
			}
			rel := pinfo.rel
			if !checkAncestors(pinfo.parts) {
				return fmt.Errorf("rejected symlink traversing prior symlink ancestor: %q", hdr.Name)
			}
			if _, ok := dirsUsed[rel]; ok {
				return fmt.Errorf("rejected symlink colliding with directory: %q", rel)
			}
			if _, ok := symlinks[rel]; ok {
				return fmt.Errorf("rejected duplicate symlink: %q", rel)
			}
			if _, ok := regFiles[rel]; ok {
				return fmt.Errorf("rejected symlink colliding with file: %q", rel)
			}
			target := hdr.Linkname
			if target == "" || strings.Contains(target, "\\") || strings.IndexByte(target, 0) >= 0 {
				return fmt.Errorf("rejected invalid symlink target %q", target)
			}
			if strings.HasPrefix(target, "/") {
				for _, seg := range strings.Split(target, "/") {
					if seg == ".." {
						return fmt.Errorf("rejected absolute symlink with '..': %q -> %q", hdr.Name, target)
					}
				}
				norm := normalizeAbsPOSIX(target)
				const termuxPrefix = "/data/data/com.termux/files/usr/"
				okAbs := false
				if norm != "" && strings.HasPrefix(norm, termuxPrefix) && len(norm) > len(termuxPrefix) {
					okAbs = true
				}
				if norm != "" && normPrefix != "" && strings.HasPrefix(norm, normPrefix+"/") && len(norm) > len(normPrefix)+1 {
					okAbs = true
				}
				if !okAbs {
					return fmt.Errorf("rejected escaping absolute symlink: %q -> %q", hdr.Name, target)
				}
			} else {
				d := len(pinfo.parts) - 6
				descended := false
				for _, seg := range strings.Split(target, "/") {
					if seg == "" || seg == "." {
						continue
					}
					if seg == ".." {
						if descended {
							return fmt.Errorf("rejected chained relative symlink: %q -> %q", hdr.Name, target)
						}
						d--
						if d < 0 {
							return fmt.Errorf("rejected escaping relative symlink: %q -> %q", hdr.Name, target)
						}
					} else {
						descended = true
						d++
					}
				}
				if d <= 0 {
					return fmt.Errorf("rejected prefix-root relative symlink: %q -> %q", hdr.Name, target)
				}
			}
			symlinks[rel] = struct{}{}
			continue
		}

		if hdr.Typeflag == tar.TypeLink {
			pinfo, ok := parsePrefixPath(hdr.Name, &appID)
			if !ok || len(pinfo.parts) < 6 {
				return fmt.Errorf("rejected hardlink path outside prefix: %q", hdr.Name)
			}
			tinfo, ok := parsePrefixPath(hdr.Linkname, &appID)
			if !ok || len(tinfo.parts) < 6 {
				return fmt.Errorf("rejected hardlink target outside prefix: %q -> %q", hdr.Name, hdr.Linkname)
			}
			rel := pinfo.rel
			trel := tinfo.rel
			if !checkAncestors(pinfo.parts) || !checkAncestors(tinfo.parts) {
				return fmt.Errorf("rejected hardlink traversing symlink ancestor: %q", hdr.Name)
			}
			if _, ok := symlinks[rel]; ok {
				return fmt.Errorf("rejected hardlink colliding with symlink: %q", rel)
			}
			if _, ok := dirsUsed[rel]; ok {
				return fmt.Errorf("rejected hardlink colliding with directory: %q", rel)
			}
			if _, ok := regFiles[trel]; !ok {
				return fmt.Errorf("rejected hardlink to non-existent regular file: %q -> %q", rel, trel)
			}
			regFiles[rel] = struct{}{}
			continue
		}

		pinfo, ok := parsePrefixPath(hdr.Name, &appID)
		if !ok {
			return fmt.Errorf("rejected tar path outside prefix: %q", hdr.Name)
		}
		if pinfo.root || len(pinfo.parts) <= 5 {
			if hdr.Typeflag != tar.TypeDir {
				return fmt.Errorf("rejected non-directory entry above usr/: %q", hdr.Name)
			}
			continue
		}
		rel := pinfo.rel
		if !checkAncestors(pinfo.parts) {
			return fmt.Errorf("rejected entry traversing prior symlink ancestor: %q", hdr.Name)
		}
		if _, ok := symlinks[rel]; ok {
			return fmt.Errorf("rejected entry colliding with symlink: %q", rel)
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if _, ok := dirsUsed[rel]; ok {
				return fmt.Errorf("rejected file colliding with directory: %q", rel)
			}
			regFiles[rel] = struct{}{}
		} else if hdr.Typeflag == tar.TypeDir {
			if _, ok := regFiles[rel]; ok {
				return fmt.Errorf("rejected directory colliding with file: %q", rel)
			}
			dirsUsed[rel] = struct{}{}
		}
	}

	if entries == 0 {
		return fmt.Errorf("empty tar archive rejected")
	}
	return nil
}

// DebValidateData verifies that data.tar.* inside debPath contains only safe entries.
func DebValidateData(debPath, prefix string) error {
	tr, cleanup, err := openDebTarMember(debPath, "data")
	if err != nil {
		return err
	}
	valErr := ValidateTarStream(tr, prefix)
	cleanErr := cleanup()
	if valErr != nil {
		return valErr
	}
	return cleanErr
}

func stripTarComponents(raw string, strip int) (string, bool) {
	cleaned := strings.TrimSuffix(raw, "/")
	if cleaned == "" {
		return "", false
	}
	parts := strings.Split(cleaned, "/")
	if len(parts) <= strip {
		return "", false
	}
	rel := path.Clean(strings.Join(parts[strip:], "/"))
	if rel == "." || rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return rel, true
}

// DebFiles returns the sorted, unique stripped relative paths of entries in data.tar.*.
func DebFiles(debPath, prefix string, strip int) ([]string, error) {
	if err := DebValidateData(debPath, prefix); err != nil {
		return nil, err
	}
	tr, cleanup, err := openDebTarMember(debPath, "data")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var files []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = cleanup()
			return nil, err
		}
		if rel, ok := stripTarComponents(hdr.Name, strip); ok {
			if _, dup := seen[rel]; !dup {
				seen[rel] = struct{}{}
				files = append(files, rel)
			}
		}
	}
	if err := cleanup(); err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// DebExtractData validates and extracts data.tar.* from debPath into destDir stripping N components.
func DebExtractData(debPath, destDir, prefix string, strip int) ([]string, error) {
	if err := DebValidateData(debPath, prefix); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	realDest, err := filepath.EvalSymlinks(absDest)
	if err != nil {
		return nil, fmt.Errorf("resolve destination dir %q: %w", absDest, err)
	}

	// ensureSafeExtractDir walks each path component from realDest to relDir,
	// checking every existing component via Lstat/EvalSymlinks (failing closed on
	// any escape, non-directory, or resolution error) BEFORE creating missing subdirs.
	ensureSafeExtractDir := func(relDir string, leafMode os.FileMode) (string, error) {
		if relDir == "" || relDir == "." {
			return realDest, nil
		}
		segs := strings.Split(relDir, "/")
		cur := realDest
		for i, seg := range segs {
			if seg == "" || seg == "." {
				continue
			}
			if seg == ".." || strings.Contains(seg, "\\") || strings.ContainsRune(seg, 0) {
				return "", fmt.Errorf("invalid directory segment %q in %q", seg, relDir)
			}
			next := filepath.Join(cur, seg)
			_, lerr := os.Lstat(next)
			if lerr == nil {
				resolved, rerr := filepath.EvalSymlinks(next)
				if rerr != nil {
					return "", fmt.Errorf("failed to resolve directory component %q: %w", next, rerr)
				}
				if !isInsideDir(realDest, resolved) {
					return "", fmt.Errorf("symlink directory escape during extraction: %q -> %q", next, resolved)
				}
				st, serr := os.Stat(resolved)
				if serr != nil || !st.IsDir() {
					return "", fmt.Errorf("existing non-directory component %q blocks extraction", next)
				}
				cur = resolved
				continue
			}
			if !os.IsNotExist(lerr) {
				return "", lerr
			}
			mkMode := os.FileMode(0o755)
			if i == len(segs)-1 && leafMode != 0 {
				mkMode = leafMode | 0o700
			}
			if err := os.Mkdir(next, mkMode); err != nil {
				return "", err
			}
			cur = next
		}
		return cur, nil
	}

	tr, cleanup, err := openDebTarMember(debPath, "data")
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var files []string
	var extractErr error
	var totalExtracted int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			extractErr = err
			break
		}
		rel, ok := stripTarComponents(hdr.Name, strip)
		if !ok {
			continue
		}
		outPath := filepath.Join(absDest, filepath.FromSlash(rel))
		if !isInsideDir(absDest, outPath) {
			extractErr = fmt.Errorf("path escape during extraction: %q", rel)
			break
		}
		if _, dup := seen[rel]; !dup {
			seen[rel] = struct{}{}
			files = append(files, rel)
		}

		parentRel := path.Dir(rel)
		leafName := path.Base(rel)

		switch hdr.Typeflag {
		case tar.TypeDir:
			mode := os.FileMode(hdr.Mode & 0o777)
			if mode == 0 {
				mode = 0o755
			}
			// Always keep owner rwx on extracted directories so subsequent child files can be created.
			mode |= 0o700
			if _, err := ensureSafeExtractDir(rel, mode); err != nil {
				extractErr = err
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || hdr.Size > maxExtractFileBytes {
				extractErr = fmt.Errorf("archive entry %q exceeds file size limit (%d bytes)", rel, hdr.Size)
				break
			}
			safeParent, err := ensureSafeExtractDir(parentRel, 0o755)
			if err != nil {
				extractErr = err
				break
			}
			safeOut := filepath.Join(safeParent, leafName)
			if !isInsideDir(realDest, safeOut) {
				extractErr = fmt.Errorf("resolved path escape during extraction: %q", rel)
				break
			}
			mode := os.FileMode(hdr.Mode & 0o777)
			if mode == 0 {
				mode = 0o644
			}
			tmpOut := safeOut + fmt.Sprintf(".pkg-tmp.%d", os.Getpid())
			_ = os.Remove(tmpOut)
			outF, err := os.OpenFile(tmpOut, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode|0o200)
			if err != nil {
				extractErr = err
				break
			}
			written, err := io.Copy(outF, io.LimitReader(tr, maxExtractFileBytes+1))
			if err != nil {
				_ = outF.Close()
				_ = os.Remove(tmpOut)
				extractErr = err
				break
			}
			if written > maxExtractFileBytes {
				_ = outF.Close()
				_ = os.Remove(tmpOut)
				extractErr = fmt.Errorf("archive entry %q exceeded %d byte limit", rel, maxExtractFileBytes)
				break
			}
			totalExtracted += written
			if totalExtracted > maxExtractTotalBytes {
				_ = outF.Close()
				_ = os.Remove(tmpOut)
				extractErr = fmt.Errorf("archive total extracted size exceeded %d byte limit", maxExtractTotalBytes)
				break
			}
			if err := outF.Close(); err != nil {
				_ = os.Remove(tmpOut)
				extractErr = err
				break
			}
			_ = os.Chmod(tmpOut, mode)
			if err := os.Rename(tmpOut, safeOut); err != nil {
				_ = os.Remove(tmpOut)
				extractErr = err
				break
			}
		case tar.TypeSymlink:
			safeParent, err := ensureSafeExtractDir(parentRel, 0o755)
			if err != nil {
				extractErr = err
				break
			}
			safeOut := filepath.Join(safeParent, leafName)
			if !isInsideDir(realDest, safeOut) {
				extractErr = fmt.Errorf("resolved symlink path escape during extraction: %q", rel)
				break
			}
			_ = os.Remove(safeOut)
			linkTarget := hdr.Linkname
			const termuxPrefix = "/data/data/com.termux/files/usr/"
			if strings.HasPrefix(linkTarget, termuxPrefix) {
				relTarget := strings.TrimPrefix(linkTarget, termuxPrefix)
				linkTarget = filepath.Join(absDest, filepath.FromSlash(relTarget))
			}
			if err := os.Symlink(linkTarget, safeOut); err != nil {
				extractErr = err
			}
		case tar.TypeLink:
			trel, ok := stripTarComponents(hdr.Linkname, strip)
			if !ok {
				extractErr = fmt.Errorf("invalid hardlink target %q", hdr.Linkname)
				break
			}
			targetPath := filepath.Join(absDest, filepath.FromSlash(trel))
			if !isInsideDir(absDest, targetPath) {
				extractErr = fmt.Errorf("hardlink escape %q", trel)
				break
			}
			tInfo, lerr := os.Lstat(targetPath)
			if lerr != nil {
				extractErr = fmt.Errorf("hardlink target %q missing or unreadable: %w", trel, lerr)
				break
			}
			if tInfo.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				extractErr = fmt.Errorf("hardlink target %q cannot be a symlink", trel)
				break
			}
			realTarget, rerr := filepath.EvalSymlinks(targetPath)
			if rerr != nil {
				extractErr = fmt.Errorf("hardlink target %q failed symlink resolution: %w", trel, rerr)
				break
			}
			if realTarget == realDest || !isInsideDir(realDest, realTarget) {
				extractErr = fmt.Errorf("hardlink symlink escape %q", trel)
				break
			}
			safeParent, err := ensureSafeExtractDir(parentRel, 0o755)
			if err != nil {
				extractErr = err
				break
			}
			safeOut := filepath.Join(safeParent, leafName)
			if !isInsideDir(realDest, safeOut) {
				extractErr = fmt.Errorf("resolved hardlink destination escape: %q", rel)
				break
			}
			_ = os.Remove(safeOut)
			if err := os.Link(realTarget, safeOut); err != nil {
				extractErr = err
			}
		}
		if extractErr != nil {
			break
		}
	}

	cleanErr := cleanup()
	if extractErr != nil {
		return nil, extractErr
	}
	if cleanErr != nil {
		return nil, cleanErr
	}
	sort.Strings(files)
	return files, nil
}

func isInsideDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
