package runner

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var homeAppIDRe = regexp.MustCompile(`/data/user/0/([^/]+)`)

func resolveCSRFToken(envMap map[string]string) (string, error) {
	if existing := strings.TrimSpace(envMap["ANTIGRAVITY_SERVER_CSRF_TOKEN"]); existing != "" {
		return existing, nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("failed to generate per-boot CSRF token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// DetectAppID resolves AGY_APPLICATION_ID -> HOME regex -> /data/user/0/com.paragrav.dev -> com.paragrav.
func DetectAppID() string {
	if v := strings.TrimSpace(os.Getenv("AGY_APPLICATION_ID")); v != "" {
		return v
	}
	if h := os.Getenv("HOME"); h != "" {
		if m := homeAppIDRe.FindStringSubmatch(filepath.ToSlash(h)); len(m) == 2 {
			return m[1]
		}
	}
	if info, err := os.Stat("/data/user/0/com.paragrav.dev"); err == nil && info.IsDir() {
		return "com.paragrav.dev"
	}
	return "com.paragrav"
}

// DefaultRuntimeDir returns the standalone_runtime path for the active app ID.
func DefaultRuntimeDir() string {
	home := os.Getenv("HOME")
	if home == "" {
		home = "/data/user/0/" + DetectAppID() + "/files"
	}
	return filepath.Join(home, "standalone_runtime")
}

// ResolveTargetPID resolves a target core PID from CLI arg/file, env vars, or standalone.pid files.
func ResolveTargetPID(pidArg string) int {
	readPIDFile := func(p string) int {
		raw, err := os.ReadFile(p)
		if err != nil {
			return 0
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 0 {
			return 0
		}
		if n, err := strconv.Atoi(fields[0]); err == nil && n > 0 {
			return n
		}
		return 0
	}

	if s := strings.TrimSpace(pidArg); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return n
		}
		if n := readPIDFile(s); n > 0 {
			return n
		}
	}
	for _, envVar := range []string{"STANDALONE_PID", "AGY_PID"} {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(envVar))); err == nil && n > 0 {
			return n
		}
	}

	var candidates []string
	if rt := os.Getenv("RT"); rt != "" {
		candidates = append(candidates, filepath.Join(rt, "standalone.pid"))
	}
	if h := os.Getenv("HOME"); h != "" {
		candidates = append(candidates, filepath.Join(h, "standalone_runtime", "standalone.pid"))
	}
	candidates = append(candidates,
		"/data/user/0/com.paragrav.dev/files/standalone_runtime/standalone.pid",
		"/data/user/0/com.paragrav/files/standalone_runtime/standalone.pid",
		"standalone.pid",
	)
	for _, p := range candidates {
		if n := readPIDFile(p); n > 0 {
			return n
		}
	}
	return 0
}

// ProbeServer polls http://127.0.0.1:<port> until any HTTP response is received or timeout/PID death.
func ProbeServer(port, timeoutSec int, pidArg string, stdout, stderr io.Writer) bool {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	if port <= 0 {
		port = 45259
	}
	if port > 65535 {
		fmt.Fprintf(stderr, "[FAIL] Invalid port %d (must be 1..65535).\n", port)
		return false
	}
	if timeoutSec <= 0 {
		timeoutSec = 20
	}

	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	targetPID := ResolveTargetPID(pidArg)
	pidMsg := ""
	if targetPID > 0 {
		pidMsg = fmt.Sprintf(" (monitoring PID: %d)", targetPID)
	}
	fmt.Fprintf(stdout, "[*] Probing core server at %s (timeout: %ds)%s...\n", url, timeoutSec, pidMsg)

	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   1500 * time.Millisecond,
		Transport: tr,
	}
	start := time.Now()
	deadline := start.Add(time.Duration(timeoutSec) * time.Second)

	for time.Now().Before(deadline) {
		if targetPID > 0 && !IsProcessAlive(targetPID) {
			fmt.Fprintf(stderr, "[FAIL] Target process (PID %d) died unexpectedly! Fail-fast aborting probe after %.2fs.\n",
				targetPID, time.Since(start).Seconds())
			return false
		}
		req, rerr := http.NewRequest(http.MethodGet, url, nil)
		if rerr != nil {
			fmt.Fprintf(stderr, "[FAIL] Failed to construct probe request for %s: %v\n", url, rerr)
			return false
		}
		req.Header.Set("User-Agent", "ParagravProbe/1.0")
		resp, err := client.Do(req)
		if err == nil {
			status := resp.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if status >= 400 {
				fmt.Fprintf(stdout, "[OK] Server responded with HTTP %d in %.2fs (Server is UP!)\n", status, time.Since(start).Seconds())
			} else {
				fmt.Fprintf(stdout, "[OK] Server responded with HTTP status %d in %.2fs!\n", status, time.Since(start).Seconds())
			}
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}

	fmt.Fprintf(stderr, "[FAIL] Server at %s did not respond within %ds.\n", url, timeoutSec)
	return false
}

func isPortInUse(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ResolveCoreVersion reads CORE_VERSION from env or modules/core/spec/version.env.
func ResolveCoreVersion(projectRoot string) (string, error) {
	if v := strings.TrimSpace(os.Getenv("CORE_VERSION")); v != "" {
		return v, nil
	}
	if projectRoot == "" {
		projectRoot = detectProjectRoot()
	}
	versionFile := filepath.Join(projectRoot, "modules", "core", "spec", "version.env")
	raw, err := os.ReadFile(versionFile)
	if err != nil {
		return "", fmt.Errorf("unable to determine CORE_VERSION from %s: %w", versionFile, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CORE_VERSION=") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "CORE_VERSION="))
			val = strings.Trim(val, `"'`)
			if val != "" {
				return val, nil
			}
		}
	}
	return "", fmt.Errorf("unable to determine CORE_VERSION from %s", versionFile)
}

// StartOptions configures standalone core launch.
type StartOptions struct {
	RuntimeDir  string
	Port        int
	ProjectRoot string
	BusBin      string
}

type standaloneMeta struct {
	PID         int    `json:"pid"`
	SplitterPID int    `json:"splitter_pid"`
	PGID        int    `json:"pgid"`
	Port        int    `json:"port"`
	LogFile     string `json:"log_file"`
	FIFOFile    string `json:"fifo_file"`
}

// StartCore launches the standalone Paragrav core with reserved-port protection,
// env-only CSRF injection, process-group isolation, and agy-bus stream interception.
func StartCore(opts StartOptions, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	rt := opts.RuntimeDir
	if rt == "" {
		rt = DefaultRuntimeDir()
	}
	port := opts.Port
	if port == 0 {
		port = 45259
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d: must be in range 1..65535", port)
	}

	if port == 45257 || port == 45258 {
		return fmt.Errorf("port %d is reserved for the primary Paragrav runtime; standalone runner must use port 45259 or another port", port)
	}

	loader := filepath.Join(rt, "bin", "libloader.so")
	if _, err := os.Stat(loader); err != nil {
		loader = filepath.Join(rt, "bin", "ld-linux-aarch64.so.1")
	}
	coreBin := filepath.Join(rt, "bin", "liblanguage_server.so")
	if _, err := os.Stat(coreBin); err != nil {
		coreBin = filepath.Join(rt, "bin", "language_server")
	}
	lseCompat := filepath.Join(rt, "lib", "liblse_compat.so")

	if _, err := os.Stat(loader); err != nil {
		return fmt.Errorf("loader missing: %s", loader)
	}
	if _, err := os.Stat(coreBin); err != nil {
		return fmt.Errorf("core binary missing: %s", coreBin)
	}

	pidFile := filepath.Join(rt, "standalone.pid")
	splitterPIDFile := filepath.Join(rt, "standalone.splitter_pid")
	pgidFile := filepath.Join(rt, "standalone.pgid")
	metaFile := filepath.Join(rt, "standalone.json")
	fifoFile := filepath.Join(rt, "core_stream.fifo")
	logFile := filepath.Join(rt, "core_output.log")

	if isPortInUse(port) {
		fmt.Fprintf(stdout, "[!] Pre-flight check: Port %d is currently occupied.\n", port)
		if _, err := os.Stat(pidFile); err == nil {
			fmt.Fprintln(stdout, "[*] Found existing PID file. Attempting graceful stop...")
			_ = StopCore(rt, stdout, stderr)
		}
		if isPortInUse(port) {
			fmt.Fprintf(stdout, "[*] Searching for orphaned standalone core processes on port %d...\n", port)
			for _, orphanPID := range FindOrphanStandaloneCores(port) {
				fmt.Fprintf(stdout, "[*] Found orphaned core process PID %d on port %d. Terminating...\n", orphanPID, port)
				killPID(orphanPID, syscall.SIGTERM)
				time.Sleep(500 * time.Millisecond)
				killPID(orphanPID, syscall.SIGKILL)
			}
		}
		freed := false
		for i := 0; i < 20; i++ {
			if !isPortInUse(port) {
				freed = true
				fmt.Fprintf(stdout, "[OK] Port %d has been freed.\n", port)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !freed {
			return fmt.Errorf("port %d is still in use by another process; cannot start core server", port)
		}
	}

	coreVer, err := ResolveCoreVersion(opts.ProjectRoot)
	if err != nil {
		return err
	}

	appID := DetectAppID()
	appBase := "/data/user/0/" + appID
	home := os.Getenv("HOME")
	if home == "" {
		home = appBase + "/files"
	}
	tmpDir := os.Getenv("TMPDIR")
	if tmpDir == "" {
		tmpDir = appBase + "/cache"
	}
	prefix := os.Getenv("PREFIX")
	if prefix == "" {
		prefix = filepath.Join(home, "usr")
	}

	shellBin := "/bin/sh"
	for _, cand := range []string{filepath.Join(rt, "bin", "bash"), filepath.Join(prefix, "bin", "bash"), "/system/bin/sh", "/bin/sh"} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			shellBin = cand
			break
		}
	}

	cmdArgs := []string{"--library-path", filepath.Join(rt, "lib")}
	if _, err := os.Stat(lseCompat); err == nil {
		cmdArgs = append(cmdArgs, "--preload", lseCompat)
	}
	cmdArgs = append(cmdArgs,
		coreBin,
		"--standalone",
		"--override_ide_name", "antigravity",
		"--subclient_type", "hub",
		"--override_ide_version", coreVer,
		"--override_user_agent_name", "antigravity",
		"--http_server_port", strconv.Itoa(port),
		"--app_data_dir", "antigravity-app-standalone",
		"--enable_sidecars",
	)

	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			k := kv[:eq]
			if k == "LD_PRELOAD" {
				continue
			}
			envMap[k] = kv[eq+1:]
		}
	}
	envMap["HOME"] = home
	envMap["TMPDIR"] = tmpDir
	envMap["SSL_CERT_FILE"] = filepath.Join(rt, "certs", "ca-certificates.crt")
	pathParts := []string{filepath.Join(rt, "bin"), filepath.Join(prefix, "bin")}
	if curPath := strings.TrimSpace(envMap["PATH"]); curPath != "" {
		pathParts = append(pathParts, curPath)
	}
	envMap["PATH"] = strings.Join(pathParts, ":")
	envMap["SHELL"] = shellBin
	envMap["LANG"] = "C.UTF-8"
	envMap["LC_ALL"] = "C.UTF-8"
	envMap["GODEBUG"] = "netdns=go"
	envMap["ANTIGRAVITY_VSCODE_HOST"] = "1"
	envMap["BROWSER"] = filepath.Join(rt, "bin", "xdg-open")
	envMap["LD_LIBRARY_PATH"] = filepath.Join(prefix, "lib")
	// Pass CSRF token ONLY via environment (language_server reads & unsets it).
	csrfToken, err := resolveCSRFToken(envMap)
	if err != nil {
		return err
	}
	envMap["ANTIGRAVITY_SERVER_CSRF_TOKEN"] = csrfToken

	envSlice := make([]string, 0, len(envMap))
	for k, v := range envMap {
		envSlice = append(envSlice, k+"="+v)
	}

	fmt.Fprintf(stdout, "[*] Launching core server on port %d...\n", port)

	logF, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	busBin := opts.BusBin
	if busBin == "" {
		if p, err := exec.LookPath("agy-bus"); err == nil {
			busBin = p
		} else if p := filepath.Join(prefix, "bin", "agy-bus"); fileExists(p) {
			busBin = p
		}
	}

	var fifoReadF, fifoWriteF *os.File
	splitterPID := 0
	var spCmd *exec.Cmd
	if busBin != "" {
		fmt.Fprintln(stdout, "[*] Connecting stdout/stderr to agy-bus stream splitter...")
		if err := makeFIFO(fifoFile); err != nil {
			_ = logF.Close()
			return fmt.Errorf("failed to create FIFO %s: %w", fifoFile, err)
		}
		// Hold a temporary O_RDWR descriptor while opening pure O_RDONLY and O_WRONLY ends
		// so neither open blocks, and closing the holder ensures spCmd receives EOF as soon as
		// coreCmd closes its write end.
		fifoHolder, err := os.OpenFile(fifoFile, os.O_RDWR, 0)
		if err != nil {
			_ = logF.Close()
			return err
		}
		fifoReadF, err = os.OpenFile(fifoFile, os.O_RDONLY, 0)
		if err != nil {
			_ = fifoHolder.Close()
			_ = logF.Close()
			return err
		}
		fifoWriteF, err = os.OpenFile(fifoFile, os.O_WRONLY, 0)
		_ = fifoHolder.Close()
		if err != nil {
			_ = fifoReadF.Close()
			_ = logF.Close()
			return err
		}

		spCmd = exec.Command(busBin, "split")
		spCmd.Stdin = fifoReadF
		spCmd.Stdout = logF
		spCmd.Stderr = logF
		setNewProcessGroup(spCmd)
		if err := spCmd.Start(); err != nil {
			_ = fifoWriteF.Close()
			_ = fifoReadF.Close()
			_ = logF.Close()
			return fmt.Errorf("failed to start agy-bus split: %w", err)
		}
		splitterPID = spCmd.Process.Pid
		go func(c *exec.Cmd) { _ = c.Wait() }(spCmd)
	}

	coreCmd := exec.Command(loader, cmdArgs...)
	coreCmd.Env = envSlice
	if busBin != "" {
		coreCmd.Stdout = fifoWriteF
		coreCmd.Stderr = fifoWriteF
	} else {
		coreCmd.Stdout = logF
		coreCmd.Stderr = logF
	}
	setNewProcessGroup(coreCmd)
	if err := coreCmd.Start(); err != nil {
		if splitterPID > 0 {
			killPID(splitterPID, syscall.SIGTERM)
		}
		if fifoWriteF != nil {
			_ = fifoWriteF.Close()
		}
		if fifoReadF != nil {
			_ = fifoReadF.Close()
		}
		_ = logF.Close()
		return fmt.Errorf("failed to launch core process: %w", err)
	}
	go func(c *exec.Cmd) { _ = c.Wait() }(coreCmd)
	if fifoWriteF != nil {
		_ = fifoWriteF.Close()
	}
	if fifoReadF != nil {
		_ = fifoReadF.Close()
	}
	_ = logF.Close()

	corePID := coreCmd.Process.Pid
	corePGID := ReadProcPGID(corePID)

	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(corePID)+"\n"), 0o644)
	_ = os.WriteFile(splitterPIDFile, []byte(strconv.Itoa(splitterPID)+"\n"), 0o644)
	_ = os.WriteFile(pgidFile, []byte(strconv.Itoa(corePGID)+"\n"), 0o644)

	metaBytes, _ := json.MarshalIndent(standaloneMeta{
		PID:         corePID,
		SplitterPID: splitterPID,
		PGID:        corePGID,
		Port:        port,
		LogFile:     logFile,
		FIFOFile:    fifoFile,
	}, "", "  ")
	_ = os.WriteFile(metaFile, append(metaBytes, '\n'), 0o644)

	fmt.Fprintf(stdout, "[OK] Core process started with PID: %d (PGID: %d)\n", corePID, corePGID)
	fmt.Fprintf(stdout, "[OK] Stream splitter started with PID: %d\n", splitterPID)
	fmt.Fprintf(stdout, "[*] Log stream: %s\n", logFile)
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func readIntFile(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(fields[0])
	return n
}

// StopCore gracefully terminates the standalone core with PID-recycling protection and PGID cleanup.
func StopCore(rtDir string, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	if rtDir == "" {
		rtDir = DefaultRuntimeDir()
	}

	pidFile := filepath.Join(rtDir, "standalone.pid")
	splitterPIDFile := filepath.Join(rtDir, "standalone.splitter_pid")
	pgidFile := filepath.Join(rtDir, "standalone.pgid")
	metaFile := filepath.Join(rtDir, "standalone.json")
	fifoFile := filepath.Join(rtDir, "core_stream.fifo")

	cleanupStale := func() {
		for _, f := range []string{pidFile, splitterPIDFile, pgidFile, metaFile, fifoFile} {
			_ = os.Remove(f)
		}
	}

	pid := readIntFile(pidFile)
	splitterPID := readIntFile(splitterPIDFile)
	pgid := readIntFile(pgidFile)

	if pid <= 0 {
		fmt.Fprintf(stdout, "[*] No PID found in %s.\n", pidFile)
		cleanupStale()
		return nil
	}

	if !IsProcessAlive(pid) {
		fmt.Fprintf(stdout, "[*] Process %d is not running.\n", pid)
		if isLikelySplitterPID(splitterPID) {
			killPID(splitterPID, syscall.SIGTERM)
		}
		cleanupStale()
		return nil
	}

	// PID Recycling Protection: verify /proc/<pid>/cmdline contains "language_server"
	cmdline := ReadProcCmdline(pid)
	if !strings.Contains(cmdline, "language_server") {
		shown := cmdline
		if shown == "" {
			shown = "unknown"
		}
		fmt.Fprintf(stderr, "[WARNING] Process %d is active but does not appear to be language_server (cmdline: '%s').\n", pid, shown)
		fmt.Fprintln(stderr, "[WARNING] Aborting kill to protect against PID recycling hazard!")
		cleanupStale()
		return nil
	}

	livePGID := ReadProcPGID(pid)
	if livePGID > 0 {
		// Always trust the live kernel PGID of the verified language_server PID over a potentially stale file.
		pgid = livePGID
	} else if pgid != pid {
		// If live PGID cannot be read, only signal pgid when it matches the verified core PID.
		pgid = 0
	}
	fmt.Fprintf(stdout, "[*] Terminating standalone core process (PID: %d, PGID: %d)...\n", pid, pgid)

	// Phase 1: Graceful SIGTERM
	if pgid > 0 {
		killPGID(pgid, syscall.SIGTERM)
	}
	killPID(pid, syscall.SIGTERM)
	if isLikelySplitterPID(splitterPID) {
		killPID(splitterPID, syscall.SIGTERM)
	}

	// Phase 2: Poll every 100ms up to 5.0s
	terminated := false
	for i := 0; i < 50; i++ {
		if !IsProcessAlive(pid) {
			terminated = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Phase 3: Escalate to SIGKILL after 5s
	if !terminated {
		fmt.Fprintf(stdout, "[!] Process %d did not exit within 5s; sending SIGKILL (-9)...\n", pid)
		if pgid > 0 {
			killPGID(pgid, syscall.SIGKILL)
		}
		killPID(pid, syscall.SIGKILL)
		if isLikelySplitterPID(splitterPID) {
			killPID(splitterPID, syscall.SIGKILL)
		}
		for i := 0; i < 10; i++ {
			if !IsProcessAlive(pid) {
				terminated = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	if isLikelySplitterPID(splitterPID) {
		killPID(splitterPID, syscall.SIGKILL)
	}
	cleanupStale()

	if terminated {
		fmt.Fprintln(stdout, "[OK] Core process terminated.")
		return nil
	}
	return fmt.Errorf("failed to terminate core process %d", pid)
}

// RunE2E runs prepare -> start -> probe -> log inspection -> stop.
func RunE2E(rtDir string, port int, projectRoot string, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	if rtDir == "" {
		rtDir = DefaultRuntimeDir()
	}
	if port == 0 {
		port = 45259
	}

	stopped := false
	defer func() {
		if !stopped {
			_ = StopCore(rtDir, stdout, stderr)
		}
	}()

	fmt.Fprintln(stdout, "=== STEP 1: Preparing and Assembling Patched Runtime ===")
	if err := PrepareRuntime(PrepareOptions{DestRuntimeDir: rtDir, ProjectRoot: projectRoot}, stdout, stderr); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "\n=== STEP 2: Starting Standalone Core Server with I/O Bus ===")
	if err := StartCore(StartOptions{RuntimeDir: rtDir, Port: port, ProjectRoot: projectRoot}, stdout, stderr); err != nil {
		return err
	}

	fmt.Fprintf(stdout, "\n=== STEP 3: Probing HTTP / LSP Server on Port %d ===\n", port)
	if !ProbeServer(port, 40, filepath.Join(rtDir, "standalone.pid"), stdout, stderr) {
		fmt.Fprintln(stderr, "[FAILURE] Server failed to respond! Dumping log:")
		if raw, err := readTailFile(filepath.Join(rtDir, "core_output.log"), 64*1024); err == nil {
			_, _ = stderr.Write(raw)
		}
		return fmt.Errorf("E2E server probe failed on port %d", port)
	}
	fmt.Fprintln(stdout, "[SUCCESS] Standalone Core is UP and accepting requests!")

	fmt.Fprintln(stdout, "\n=== STEP 4: Inspecting Live Core Log Stream ===")
	if f, err := os.Open(filepath.Join(rtDir, "core_output.log")); err == nil {
		sc := bufio.NewScanner(f)
		for i := 0; i < 25 && sc.Scan(); i++ {
			fmt.Fprintln(stdout, sc.Text())
		}
		_ = f.Close()
	}

	fmt.Fprintln(stdout, "\n=== STEP 5: Gracefully Stopping Test Server ===")
	if err := StopCore(rtDir, stdout, stderr); err != nil {
		return err
	}
	stopped = true

	fmt.Fprintln(stdout, "\n============================================================")
	fmt.Fprintln(stdout, "  END-TO-END VALIDATION PASSED (Core + Patches + I/O OK!)")
	fmt.Fprintln(stdout, "============================================================")
	return nil
}

func isLikelySplitterPID(pid int) bool {
	if pid <= 0 || !IsProcessAlive(pid) {
		return false
	}
	cmdline := ReadProcCmdline(pid)
	return strings.Contains(cmdline, "agy-bus") || strings.Contains(cmdline, "stream-splitter")
}

func matchesStandaloneCoreCmdline(cmd string, port int) bool {
	if !strings.Contains(cmd, "language_server") || !strings.Contains(cmd, "antigravity-app-standalone") {
		return false
	}
	portStr := strconv.Itoa(port)
	fields := strings.Fields(cmd)
	for i := 0; i < len(fields); i++ {
		if fields[i] == "--http_server_port" && i+1 < len(fields) && fields[i+1] == portStr {
			return true
		}
		if fields[i] == "--http_server_port="+portStr {
			return true
		}
	}
	return false
}

func readTailFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size > maxBytes {
		if _, err := f.Seek(size-maxBytes, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}
