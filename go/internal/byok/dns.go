package byok

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const dnsDialTimeout = 5 * time.Second

var defaultFallbackDNSServers = []string{"1.1.1.1", "8.8.8.8"}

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
		_ = f.Close()
		if len(servers) > 0 {
			return servers
		}
	}
	return servers
}

func defaultResolvConfCandidates() []string {
	var candidates []string
	if prefix := strings.TrimSpace(os.Getenv("PREFIX")); prefix != "" {
		candidates = append(candidates,
			filepath.Join(prefix, "etc", "resolv.conf"),
			filepath.Join(prefix, "..", "etc", "resolv.conf"),
		)
	}
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		candidates = append(candidates,
			filepath.Join(home, "etc", "resolv.conf"),
			filepath.Join(home, "usr", "etc", "resolv.conf"),
		)
	}
	return candidates
}

// buildUpstreamResolver returns a DNS resolver that works on Android where /etc/resolv.conf is absent.
// When /etc/resolv.conf exists (or on Windows), it returns net.DefaultResolver.
// On Android, it reads nameservers from $PREFIX/etc/resolv.conf or $HOME/etc/resolv.conf on each dial
// (so network switches are picked up without restarting the proxy), falling back to 1.1.1.1/8.8.8.8.
func buildUpstreamResolver(systemResolvPath string, candidatesFn func() []string) *net.Resolver {
	if runtime.GOOS == "windows" {
		return net.DefaultResolver
	}
	if systemResolvPath != "" {
		if _, err := os.Stat(systemResolvPath); err == nil {
			return net.DefaultResolver
		}
	}
	if candidatesFn == nil {
		candidatesFn = defaultResolvConfCandidates
	}
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			servers := parseResolvConfNameservers(candidatesFn()...)
			if len(servers) == 0 {
				servers = defaultFallbackDNSServers
			}
			d := &net.Dialer{Timeout: dnsDialTimeout}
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

// defaultUpstreamResolver returns the resolver used by NewSSRFGuardedTransport.
func defaultUpstreamResolver() *net.Resolver {
	return buildUpstreamResolver("/etc/resolv.conf", defaultResolvConfCandidates)
}
