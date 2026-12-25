package fixpaths

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"agy/internal/agycommon"
)

const (
	// Version matches the legacy Rust crate version.
	Version = "1.0.0"

	maxWalkDepth = 64
	tmpPrefix    = ".agyfix."

	usage = `agy-fix-paths - Paragrav Android prefix & shebang rewriter
Usage: agy-fix-paths [OPTIONS] [PATH...]

Rewrites hardcoded Android/Termux prefixes and /usr/bin/env shebangs to $PREFIX.
Defaults to scanning $PREFIX when no PATH arguments are supplied.

Options:
  -h, --help     Show this help message
  -V, --version  Show version information`
)

var tmpSeq uint64

type actionKind int

const (
	actionHelp actionKind = iota
	actionVersion
	actionRewrite
)

type cliAction struct {
	kind    actionKind
	targets []string
}

func parseArgs(args []string) (cliAction, error) {
	var targets []string
	afterDoubleDash := false
	for _, arg := range args {
		if !afterDoubleDash {
			switch {
			case arg == "-h" || arg == "--help":
				return cliAction{kind: actionHelp}, nil
			case arg == "-V" || arg == "--version":
				return cliAction{kind: actionVersion}, nil
			case arg == "--":
				afterDoubleDash = true
				continue
			case strings.HasPrefix(arg, "-"):
				return cliAction{}, fmt.Errorf("agy-fix-paths: unknown option '%s'\n%s", arg, usage)
			}
		}
		targets = append(targets, arg)
	}
	return cliAction{kind: actionRewrite, targets: targets}, nil
}

func resolvePrefix() string {
	if p := os.Getenv("PREFIX"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(filepath.Dir(exe))
		if dir != "" && dir != "." && dir != string(os.PathSeparator) {
			return dir
		}
	}
	return "/data/user/0/com.paragrav/files/usr"
}

func processFile(path string, newPrefix []byte, count *int) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return
	}
	buf, ok := agycommon.ReadTextFileBounded(path, info.Size())
	if !ok {
		return
	}

	modified := false
	current := buf
	if next, ch := agycommon.RewriteAndroidPrefixes(current, newPrefix); ch {
		current = next
		modified = true
	}
	if next, ch := agycommon.RewriteEnvShebang(current, newPrefix); ch {
		current = next
		modified = true
	}
	if !modified {
		return
	}

	dir := filepath.Dir(path)
	var tmpPath string
	var out *os.File
	pid := os.Getpid()
	for i := 0; i < 64; i++ {
		seq := atomic.AddUint64(&tmpSeq, 1) - 1
		cand := filepath.Join(dir, fmt.Sprintf("%s%d.%d", tmpPrefix, pid, seq))
		f, openErr := os.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if openErr == nil {
			tmpPath = cand
			out = f
			break
		}
		if os.IsExist(openErr) {
			continue
		}
		return
	}
	if out == nil {
		return
	}

	_, writeErr := out.Write(current)
	chmodErr := out.Chmod(info.Mode().Perm())
	closeErr := out.Close()
	if writeErr != nil || chmodErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	*count++
}

func walkDir(dir string, newPrefix []byte, count *int) {
	walkDirDepth(dir, newPrefix, count, 0)
}

func walkDirDepth(dir string, newPrefix []byte, count *int, depth int) {
	if depth > maxWalkDepth {
		return
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return
	}
	if info.Mode().IsRegular() {
		processFile(dir, newPrefix, count)
		return
	}
	if !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	// Snapshot paths before mutating directory via atomic renames.
	paths := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, tmpPrefix) {
			continue
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	for _, p := range paths {
		m, lerr := os.Lstat(p)
		if lerr != nil || m.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if m.IsDir() {
			walkDirDepth(p, newPrefix, count, depth+1)
		} else if m.Mode().IsRegular() {
			processFile(p, newPrefix, count)
		}
	}
}

// Run executes the agy-fix-paths CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	action, err := parseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	switch action.kind {
	case actionHelp:
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	case actionVersion:
		_, _ = fmt.Fprintf(stdout, "agy-fix-paths %s\n", Version)
		return 0
	}

	prefix := resolvePrefix()
	targets := action.targets
	if len(targets) == 0 {
		targets = []string{prefix}
	}
	count := 0
	prefixBytes := []byte(prefix)
	for _, target := range targets {
		walkDir(target, prefixBytes, &count)
	}
	_, _ = fmt.Fprintf(stdout, "agy-fix-paths: rewrote %d file(s) -> %s\n", count, prefix)
	return 0
}
