package pkgmgr

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	clearsignBegin  = "-----BEGIN PGP SIGNED MESSAGE-----"
	clearsignSig    = "-----BEGIN PGP SIGNATURE-----"
	maxReleaseBytes = 8 * 1024 * 1024
)

// ReleaseMeta is parsed from a verified Release/InRelease payload.
type ReleaseMeta struct {
	Date       time.Time
	ValidUntil time.Time
	HasDate    bool
	HasUntil   bool
	Payload    []byte
}

func lookGPGV(prefix string) (string, error) {
	if prefix != "" {
		p := filepath.Join(prefix, "bin", "gpgv")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath("gpgv"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("gpgv is not available yet; wait until the Linux environment finishes installing (the bootstrap ships bin/gpgv), then run pkg update")
}

func collectKeyrings(cfg *Config) ([]string, error) {
	dirs := []string{
		filepath.Join(cfg.PkgEtc, "trusted.gpg.d"),
		filepath.Join(cfg.Prefix, "share", "termux-keyring"),
		filepath.Join(cfg.Prefix, "etc", "apt", "trusted.gpg.d"),
	}
	seen := make(map[string]struct{})
	var out []string
	for _, dir := range dirs {
		matches, _ := filepath.Glob(filepath.Join(dir, "*.gpg"))
		asc, _ := filepath.Glob(filepath.Join(dir, "*.asc"))
		for _, p := range append(matches, asc...) {
			if _, dup := seen[p]; dup {
				continue
			}
			st, err := os.Stat(p)
			if err != nil || st.IsDir() || st.Size() == 0 {
				continue
			}
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no trusted package keyring found; expected keys in %s or %s. Reinstall the environment, or add a repository public key as a .gpg file in %s",
			filepath.Join(cfg.PkgEtc, "trusted.gpg.d"),
			filepath.Join(cfg.Prefix, "share", "termux-keyring"),
			filepath.Join(cfg.PkgEtc, "trusted.gpg.d"))
	}
	return out, nil
}

func concatKeyrings(paths []string, dst string) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, p := range paths {
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(in, 4*1024*1024))
		_ = in.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return out.Close()
}

func gpgvEnv(prefix string) []string {
	env := os.Environ()
	if prefix == "" {
		return env
	}
	lib := filepath.Join(prefix, "lib")
	foundLib := false
	foundPath := false
	for i, e := range env {
		if strings.HasPrefix(e, "LD_LIBRARY_PATH=") {
			env[i] = "LD_LIBRARY_PATH=" + lib + string(os.PathListSeparator) + strings.TrimPrefix(e, "LD_LIBRARY_PATH=")
			foundLib = true
		}
		if strings.HasPrefix(e, "PATH=") {
			env[i] = "PATH=" + filepath.Join(prefix, "bin") + string(os.PathListSeparator) + strings.TrimPrefix(e, "PATH=")
			foundPath = true
		}
	}
	if !foundLib {
		env = append(env, "LD_LIBRARY_PATH="+lib)
	}
	if !foundPath {
		env = append(env, "PATH="+filepath.Join(prefix, "bin"))
	}
	return env
}

func hasValidGPGStatus(status string) bool {
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "[GNUPG:] GOODSIG ") || strings.HasPrefix(line, "[GNUPG:] VALIDSIG ") {
			return true
		}
	}
	return false
}

func runGPGV(cfg *Config, keyring string, args ...string) error {
	bin, err := lookGPGV(cfg.Prefix)
	if err != nil {
		return err
	}
	cmdArgs := append([]string{"--keyring", keyring, "--status-fd", "1"}, args...)
	cmd := exec.Command(bin, cmdArgs...)
	cmd.Env = gpgvEnv(cfg.Prefix)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("repository signature check failed: %s", firstLine(msg))
	}
	if !hasValidGPGStatus(stdout.String()) {
		return fmt.Errorf("repository signature check failed: gpgv did not report a good signature")
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func withKeyring(cfg *Config, fn func(keyring string) error) error {
	paths, err := collectKeyrings(cfg)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(cfg.PkgRoot, ".keyring-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)
	if err := concatKeyrings(paths, tmpPath); err != nil {
		return err
	}
	return fn(tmpPath)
}

// VerifyInRelease checks a clearsigned InRelease against the bundled keyring
// and returns the signed payload. Fail closed on any verification error.
func VerifyInRelease(cfg *Config, path string) (*ReleaseMeta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maxReleaseBytes {
		return nil, fmt.Errorf("InRelease is empty or exceeds size limit")
	}
	if !bytes.Contains(raw, []byte(clearsignBegin)) || !bytes.Contains(raw, []byte(clearsignSig)) {
		return nil, unsignedRepoError()
	}
	outTmp, err := os.CreateTemp(cfg.PkgRoot, ".inrelease-verified-*")
	if err != nil {
		return nil, err
	}
	outPath := outTmp.Name()
	_ = outTmp.Close()
	defer os.Remove(outPath)
	if err := withKeyring(cfg, func(kr string) error {
		return runGPGV(cfg, kr, "--output", outPath, path)
	}); err != nil {
		return nil, err
	}
	payload, err := os.ReadFile(outPath)
	if err != nil || len(payload) == 0 || len(payload) > maxReleaseBytes {
		return nil, fmt.Errorf("verified InRelease payload is missing or exceeds size limit")
	}
	return parseReleaseMeta(payload)
}

// VerifyDetachedRelease checks Release against Release.gpg.
func VerifyDetachedRelease(cfg *Config, releasePath, sigPath string) (*ReleaseMeta, error) {
	raw, err := os.ReadFile(releasePath)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maxReleaseBytes {
		return nil, fmt.Errorf("Release is empty or exceeds size limit")
	}
	if err := withKeyring(cfg, func(kr string) error {
		return runGPGV(cfg, kr, sigPath, releasePath)
	}); err != nil {
		return nil, err
	}
	return parseReleaseMeta(raw)
}

func unsignedRepoError() error {
	return fmt.Errorf("repository metadata is unsigned. pkg now requires a signed InRelease (or Release + Release.gpg) from a trusted key. Use an official HTTPS Termux mirror, or add the repository public key as a .gpg file in $PREFIX/etc/pkg/trusted.gpg.d and run pkg update again")
}

// ExtractClearsignedPayload returns the dash-unescaped signed body.
func ExtractClearsignedPayload(raw []byte) ([]byte, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	start := strings.Index(text, clearsignBegin)
	if start < 0 {
		return nil, unsignedRepoError()
	}
	rest := text[start+len(clearsignBegin):]
	// Skip armor headers until the blank line that starts the body.
	idx := strings.Index(rest, "\n\n")
	if idx < 0 {
		return nil, fmt.Errorf("malformed clearsigned InRelease")
	}
	body := rest[idx+2:]
	sig := strings.Index(body, "\n"+clearsignSig)
	if sig < 0 {
		return nil, fmt.Errorf("malformed clearsigned InRelease: missing signature")
	}
	body = body[:sig]
	var out strings.Builder
	scanner := bufio.NewScanner(strings.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), maxReleaseBytes)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "- ") {
			line = line[2:]
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return []byte(out.String()), nil
}

func parseReleaseMeta(payload []byte) (*ReleaseMeta, error) {
	meta := &ReleaseMeta{Payload: payload}
	scanner := bufio.NewScanner(bytes.NewReader(payload))
	scanner.Buffer(make([]byte, 0, 64*1024), maxReleaseBytes)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, "Date:") {
			if t, ok := parseReleaseTime(strings.TrimSpace(line[len("Date:"):])); ok {
				meta.Date = t
				meta.HasDate = true
			}
		}
		if strings.HasPrefix(line, "Valid-Until:") {
			if t, ok := parseReleaseTime(strings.TrimSpace(line[len("Valid-Until:"):])); ok {
				meta.ValidUntil = t
				meta.HasUntil = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if meta.HasUntil && time.Now().After(meta.ValidUntil) {
		return nil, fmt.Errorf("repository index expired at %s (Valid-Until); refusing to use a stale or expired index", meta.ValidUntil.UTC().Format(time.RFC3339))
	}
	return meta, nil
}

func parseReleaseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	layouts := []string{
		"Mon, 02 Jan 2006 15:04:05 MST",
		"Mon, 2 Jan 2006 15:04:05 MST",
		time.RFC1123,
		time.RFC1123Z,
		"Mon, 02 Jan 2006 15:04:05 -0700",
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func acceptedReleasePath(cfg *Config, repoURL string) string {
	clean := strings.TrimRight(strings.TrimSpace(repoURL), "/")
	if clean == "" {
		return filepath.Join(cfg.PkgIndex, "accepted-release")
	}
	sum := sha256.Sum256([]byte(clean))
	return filepath.Join(cfg.PkgIndex, "accepted-release."+hex.EncodeToString(sum[:8]))
}

func loadAcceptedReleaseDate(cfg *Config, repoURL string) (time.Time, bool) {
	data, err := os.ReadFile(acceptedReleasePath(cfg, repoURL))
	if err != nil {
		return time.Time{}, false
	}
	line := strings.TrimSpace(string(data))
	if line == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, line)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func storeAcceptedReleaseDate(cfg *Config, repoURL string, t time.Time) error {
	if t.IsZero() {
		return nil
	}
	return writeAtomicFile(acceptedReleasePath(cfg, repoURL), []byte(t.UTC().Format(time.RFC3339)+"\n"), 0o644)
}

func rejectRollback(cfg *Config, meta *ReleaseMeta, repoURL string) error {
	if meta == nil || !meta.HasDate {
		return nil
	}
	prev, ok := loadAcceptedReleaseDate(cfg, repoURL)
	if !ok {
		return nil
	}
	if meta.Date.Before(prev) {
		return fmt.Errorf("refusing repository index from %s dated %s: older than the last accepted index (%s). This blocks a rollback to stale package hashes",
			repoURL, meta.Date.UTC().Format(time.RFC3339), prev.UTC().Format(time.RFC3339))
	}
	return nil
}
