package pkgmgr

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var hex64Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// HumanSize formats byte sizes identically to env/pkg/lib/fetch.sh.
func HumanSize(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	if bytes >= 1048576 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/1048576.0)
	}
	if bytes >= 1024 {
		return fmt.Sprintf("%d kB", (bytes+1023)/1024)
	}
	return fmt.Sprintf("%d B", bytes)
}

// ParseReleaseSHA256 extracts the lowercase 64-hex SHA256 for relPath from a Release or InRelease file.
func ParseReleaseSHA256(r io.Reader, relPath string) string {
	scanner := bufio.NewScanner(r)
	inSHA := false
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, "SHA256:") && strings.TrimSpace(line[len("SHA256:"):]) == "" {
			inSHA = true
			continue
		}
		if len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			inSHA = false
			continue
		}
		if !inSHA {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[2] == relPath && hex64Re.MatchString(fields[0]) {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

// ParseReleaseSHA256File parses a Release/InRelease file from disk.
func ParseReleaseSHA256File(path, relPath string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	inSHA := false
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(line, "SHA256:") && strings.TrimSpace(line[len("SHA256:"):]) == "" {
			inSHA = true
			continue
		}
		if len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			inSHA = false
			continue
		}
		if !inSHA {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[2] == relPath && hex64Re.MatchString(fields[0]) {
			return strings.ToLower(fields[0]), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", nil
}

// parseResolvConfNameservers extracts unique valid IP nameservers from the first readable resolv.conf path.
func parseResolvConfNameservers(paths ...string) []string {
	seen := make(map[string]struct{})
	var servers []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "nameserver" {
				ip := net.ParseIP(fields[1])
				if ip == nil {
					continue
				}
				norm := ip.String()
				if _, dup := seen[norm]; !dup {
					seen[norm] = struct{}{}
					servers = append(servers, norm)
				}
			}
		}
		f.Close()
		if len(servers) > 0 {
			return servers
		}
	}
	return servers
}

// buildFallbackResolver returns a pure-Go DNS resolver backed by $PREFIX/etc/resolv.conf
// when /etc/resolv.conf is absent (Android), or nil when the host already has /etc/resolv.conf (or Windows).
func buildFallbackResolver(prefix string, connectTimeout time.Duration) *net.Resolver {
	if runtime.GOOS == "windows" {
		return nil
	}
	if _, err := os.Stat("/etc/resolv.conf"); err == nil {
		return nil
	}
	var candidates []string
	if prefix != "" {
		candidates = append(candidates,
			filepath.Join(prefix, "etc", "resolv.conf"),
			filepath.Join(prefix, "..", "etc", "resolv.conf"),
		)
	}
	servers := parseResolvConfNameservers(candidates...)
	if len(servers) == 0 {
		servers = []string{"1.1.1.1", "8.8.8.8"}
	}
	dnsTimeout := connectTimeout
	if dnsTimeout <= 0 || dnsTimeout > 5*time.Second {
		dnsTimeout = 5 * time.Second
	}
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := &net.Dialer{Timeout: dnsTimeout}
			var lastErr error
			for _, srv := range servers {
				conn, err := d.DialContext(ctx, network, net.JoinHostPort(srv, "53"))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func buildHTTPClient(certPath, prefix string, connectTimeout time.Duration) *http.Client {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if certPath != "" {
		if pemData, err := os.ReadFile(certPath); err == nil && len(pemData) > 0 {
			pool := x509.NewCertPool()
			if pool.AppendCertsFromPEM(pemData) {
				tlsCfg.RootCAs = pool
			}
		}
	}
	dialer := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
		Resolver:  buildFallbackResolver(prefix, connectTimeout),
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: connectTimeout * 2,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing HTTPS to %s redirect downgrade", req.URL.Scheme)
			}
			if strings.EqualFold(req.URL.Scheme, "http") && (len(via) == 0 || !strings.EqualFold(via[0].URL.Scheme, "http")) {
				return fmt.Errorf("refusing redirect to http://")
			}
			return nil
		},
	}
}

const maxPkgDownloadBytes int64 = 512 * 1024 * 1024 // 512 MiB safety cap per package/index download

// SHA256File computes the lowercase hex SHA-256 digest of a file.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func downloadToFile(client *http.Client, url, partPath string, retries int) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
		}
		reqCtx, reqCancel := context.WithTimeout(context.Background(), 10*time.Minute)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		if err != nil {
			reqCancel()
			return "", err
		}
		if req.URL == nil || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
			reqCancel()
			return "", fmt.Errorf("unsupported URL scheme for %s", url)
		}
		req.Header.Set("User-Agent", "agy-pkg/"+PkgVersion)
		resp, err := client.Do(req)
		if err != nil {
			reqCancel()
			lastErr = err
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			reqCancel()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 {
				break
			}
			continue
		}

		outF, err := os.Create(partPath)
		if err != nil {
			resp.Body.Close()
			reqCancel()
			return "", err
		}
		h := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(outF, h), io.LimitReader(resp.Body, maxPkgDownloadBytes+1))
		closeErr := outF.Close()
		resp.Body.Close()
		reqCancel()
		if copyErr != nil {
			os.Remove(partPath)
			lastErr = copyErr
			continue
		}
		if written > maxPkgDownloadBytes {
			os.Remove(partPath)
			return "", fmt.Errorf("download exceeded %d byte safety cap", maxPkgDownloadBytes)
		}
		if closeErr != nil {
			os.Remove(partPath)
			lastErr = closeErr
			continue
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	os.Remove(partPath)
	return "", lastErr
}

// Fetch downloads url to outPath with fail-closed SHA-256 verification and cache reuse.
func Fetch(cfg *Config, url, expectedSHA, outPath string, size int64, getIdx int, stdout, stderr io.Writer) error {
	if !hex64Re.MatchString(expectedSHA) {
		shown := expectedSHA
		if shown == "" {
			shown = "<empty>"
		}
		fmt.Fprintf(stderr, "pkg: warn: refusing download without valid sha256 (%s): '%s'\n", filepath.Base(outPath), shown)
		return fmt.Errorf("missing or invalid sha256 for %s", filepath.Base(outPath))
	}
	want := strings.ToLower(expectedSHA)
	if err := cfg.rejectHTTPURL(url); err != nil {
		fmt.Fprintf(stderr, "pkg: warn: %v\n", err)
		return err
	}

	if info, err := os.Stat(outPath); err == nil && !info.IsDir() {
		if have, err := SHA256File(outPath); err == nil && have == want {
			return nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}

	szStr := ""
	if hs := HumanSize(size); hs != "" {
		szStr = " [" + hs + "]"
	}
	fmt.Fprintf(stdout, "Get:%d %s%s\n", getIdx, url, szStr)

	client := buildHTTPClient(cfg.PkgCert, cfg.Prefix, 20*time.Second)
	defer client.CloseIdleConnections()
	partPath := uniquePartPath(outPath)
	have, err := downloadToFile(client, url, partPath, 3)
	if err != nil {
		fmt.Fprintf(stderr, "pkg: warn: download failed: %s\n", url)
		return err
	}
	if have != want {
		os.Remove(partPath)
		fmt.Fprintf(stderr, "pkg: warn: sha256 mismatch %s: got %s want %s\n", filepath.Base(outPath), have, want)
		return fmt.Errorf("sha256 mismatch for %s", filepath.Base(outPath))
	}
	return os.Rename(partPath, outPath)
}

func uniquePartPath(outPath string) string {
	return fmt.Sprintf("%s.part.%d.%d", outPath, os.Getpid(), time.Now().UnixNano())
}
