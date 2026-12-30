package config

import (
	"fmt"
	"net"
)

// Canonical Paragrav loopback port contract (matching docs/ARCHITECTURE.md).
const (
	DefaultCorePort        = 45257
	DefaultCoreDevPort     = 45258
	DefaultWorkbenchPort   = 45259
	DefaultGatewayPort     = 45260
	DefaultGatewayDevPort  = 45261
	DefaultRemoteRelayPort = 45262
	DefaultRemoteHostPort  = 45263
	DefaultRemoteRelayAlt  = 45264
	DefaultRemoteHostAlt1  = 45265
	DefaultGatewayAlt1     = 45266
	DefaultRemoteHostAlt2  = 45267
	DefaultGatewayAlt2     = 45268
	DefaultDesktopBYOKPort = 45269
	DefaultCDPPort         = 45270
	DefaultLocalAIPort     = 45272
	DefaultOpenCodePort    = 45273
	DefaultOpenCodeDevPort = 45274
)

// PortPlan captures the resolved loopback ports for a running desktop session.
type PortPlan struct {
	CorePort      int `json:"corePort"`
	CoreHTTPPort  int `json:"coreHttpPort"`
	WorkbenchPort int `json:"workbenchPort"`
	GatewayPort   int `json:"gatewayPort"`
	LocalAIPort   int `json:"localAiPort"`
	OpenCodePort  int `json:"openCodePort"`
}

// IsReservedLoopbackPort returns true if port falls in Paragrav's (45257..45274)
// or the legacy (45157..45172) reserved service port blocks. 45273 and 45274
// are the OpenCode engine ports and must never be sidecar proxy targets.
func IsReservedLoopbackPort(port int) bool {
	return (port >= 45257 && port <= 45274) || (port >= 45157 && port <= 45172)
}

// CanBindLoopbackPort probes whether 127.0.0.1:<port> can be bound right now.
func CanBindLoopbackPort(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// ResolveAvailablePort tries preferred, then each explicit fallback, and finally
// selects an OS-assigned loopback port (avoiding reserved blocks and any excluded ports).
func ResolveAvailablePort(preferred int, fallbacks []int, exclude map[int]bool) (int, error) {
	isExcluded := func(p int) bool {
		return exclude != nil && exclude[p]
	}

	candidates := make([]int, 0, 1+len(fallbacks))
	if preferred > 0 && preferred <= 65535 {
		candidates = append(candidates, preferred)
	}
	for _, fb := range fallbacks {
		if fb > 0 && fb <= 65535 {
			candidates = append(candidates, fb)
		}
	}

	seen := make(map[int]bool, len(candidates))
	for _, c := range candidates {
		if seen[c] || isExcluded(c) {
			continue
		}
		seen[c] = true
		if CanBindLoopbackPort(c) {
			return c, nil
		}
	}

	// Dynamic loopback fallback avoiding Paragrav & legacy reserved blocks.
	rejected := make([]net.Listener, 0, 4)
	defer func() {
		for _, ln := range rejected {
			_ = ln.Close()
		}
	}()

	for attempt := 0; attempt < 16; attempt++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("allocate ephemeral loopback port: %w", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if port > 0 && !IsReservedLoopbackPort(port) && !isExcluded(port) {
			_ = ln.Close()
			return port, nil
		}
		rejected = append(rejected, ln)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate fallback loopback port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

// ResolveCorePort resolves the loopback HTTPS port for language_server (default 45257).
func ResolveCorePort(preferred int, exclude map[int]bool) (int, error) {
	if preferred <= 0 {
		preferred = DefaultCorePort
	}
	return ResolveAvailablePort(preferred, nil, exclude)
}

// ResolveWorkbenchPort resolves the loopback HTTP front-door port (default 45259),
// avoiding the LAN Remote Host ports (45263, 45265, 45267) on fallback.
func ResolveWorkbenchPort(preferred int, exclude map[int]bool) (int, error) {
	if preferred <= 0 {
		preferred = DefaultWorkbenchPort
	}
	mergedExclude := map[int]bool{
		DefaultRemoteHostPort: true,
		DefaultRemoteHostAlt1: true,
		DefaultRemoteHostAlt2: true,
	}
	for k, v := range exclude {
		if v {
			mergedExclude[k] = true
		}
	}
	return ResolveAvailablePort(preferred, nil, mergedExclude)
}

// ResolveGatewayPort resolves the System & AI Gateway loopback port (default 45260),
// falling back to 45266, 45268, or ephemeral while NEVER colliding with Remote Relay (45262/45264).
func ResolveGatewayPort(preferred int, exclude map[int]bool) (int, error) {
	if preferred <= 0 {
		preferred = DefaultGatewayPort
	}
	mergedExclude := map[int]bool{
		DefaultRemoteRelayPort: true,
		DefaultRemoteRelayAlt:  true,
	}
	for k, v := range exclude {
		if v {
			mergedExclude[k] = true
		}
	}
	return ResolveAvailablePort(preferred, []int{DefaultGatewayAlt1, DefaultGatewayAlt2}, mergedExclude)
}

// ResolvePortPlan allocates non-overlapping loopback ports for Core HTTPS, Core HTTP,
// Workbench UI, System Gateway, and Local AI.
func ResolvePortPlan(corePreferred, workbenchPreferred, gatewayPreferred, localAIPreferred int) (PortPlan, error) {
	used := make(map[int]bool, 6)

	gwPort, err := ResolveGatewayPort(gatewayPreferred, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("gateway port: %w", err)
	}
	used[gwPort] = true

	wbPort, err := ResolveWorkbenchPort(workbenchPreferred, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("workbench port: %w", err)
	}
	used[wbPort] = true

	corePort, err := ResolveCorePort(corePreferred, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("core port: %w", err)
	}
	used[corePort] = true

	// Core HTTP port is always dynamically chosen outside reserved ranges so it never
	// collides with standard Paragrav services.
	coreHTTPPort, err := ResolveAvailablePort(0, nil, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("core http port: %w", err)
	}
	used[coreHTTPPort] = true

	if localAIPreferred <= 0 {
		localAIPreferred = DefaultLocalAIPort
	}
	localPort, err := ResolveAvailablePort(localAIPreferred, nil, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("local ai port: %w", err)
	}
	used[localPort] = true

	openCodePort, err := ResolveOpenCodePort(DefaultOpenCodePort, used)
	if err != nil {
		return PortPlan{}, fmt.Errorf("opencode port: %w", err)
	}

	return PortPlan{
		CorePort:      corePort,
		CoreHTTPPort:  coreHTTPPort,
		WorkbenchPort: wbPort,
		GatewayPort:   gwPort,
		LocalAIPort:   localPort,
		OpenCodePort:  openCodePort,
	}, nil
}

// ResolveOpenCodePort resolves the loopback port for the optional OpenCode engine
// (default 45273), falling back dynamically while avoiding all other allocated ports.
func ResolveOpenCodePort(preferred int, exclude map[int]bool) (int, error) {
	if preferred <= 0 {
		preferred = DefaultOpenCodePort
	}
	// Avoid all other reserved Paragrav service ports for OpenCode so it never
	// collides with Core/Workbench/Gateway/LocalAI/RemoteRelay.
	merged := map[int]bool{
		DefaultCorePort:        true,
		DefaultCoreDevPort:     true,
		DefaultWorkbenchPort:   true,
		DefaultGatewayPort:     true,
		DefaultGatewayDevPort:  true,
		DefaultRemoteRelayPort: true,
		DefaultRemoteRelayAlt:  true,
		DefaultDesktopBYOKPort: true,
		DefaultCDPPort:         true,
		DefaultLocalAIPort:     true,
	}
	for k, v := range exclude {
		if v {
			merged[k] = true
		}
	}
	if !merged[preferred] && CanBindLoopbackPort(preferred) {
		return preferred, nil
	}
	for _, fb := range []int{DefaultOpenCodeDevPort} {
		if !merged[fb] && CanBindLoopbackPort(fb) {
			return fb, nil
		}
	}
	return ResolveAvailablePort(0, nil, merged)
}
