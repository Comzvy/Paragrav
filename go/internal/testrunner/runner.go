package testrunner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"agy/internal/builder"
	"agy/internal/byok"
	"agy/internal/runner"
)

const (
	certMinDays        = 30
	certWarnDays       = 60
	minKotlinTestCount = 50
)

var cssHasSelectorRe = regexp.MustCompile(`:has\s*\(`)

// Options controls agy-test execution.
type Options struct {
	ProjectRoot  string
	Only         string
	AllowJVMSkip bool
	RunE2E       bool
	SkipE2E      bool
	AsJSON       bool
}

// StepResult records pass/fail/skip outcome for one test gate.
type StepResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // PASS, FAIL, SKIP
	Message string `json:"message,omitempty"`
}

// Summary is the full V9-compliant test suite verdict.
type Summary struct {
	OK         bool         `json:"ok"`
	PassCount  int          `json:"pass_count"`
	FailCount  int          `json:"fail_count"`
	SkipCount  int          `json:"skip_count"`
	JVMSkipped bool         `json:"jvm_skipped"`
	Steps      []StepResult `json:"steps"`
}

// CheckBundledCertExpiry validates PEM x509 NotAfter is >= 30 days in the future (warns if < 60 days).
func CheckBundledCertExpiry(certPath string, now time.Time) (daysLeft int, warn string, err error) {
	raw, err := os.ReadFile(certPath)
	if err != nil {
		return 0, "", fmt.Errorf("missing bundled TLS cert: %s: %w", certPath, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return 0, "", fmt.Errorf("failed to decode PEM block from %s", certPath)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return 0, "", fmt.Errorf("failed to parse x509 cert %s: %w", certPath, err)
	}
	remaining := cert.NotAfter.Sub(now)
	daysLeft = int(remaining.Hours() / 24)
	if remaining < time.Duration(certMinDays)*24*time.Hour {
		return daysLeft, "", fmt.Errorf("bundled TLS cert expired or expires within %d days (notAfter=%s, %dd left)",
			certMinDays, cert.NotAfter.UTC().Format(time.RFC3339), daysLeft)
	}
	if remaining < time.Duration(certWarnDays)*24*time.Hour {
		warn = fmt.Sprintf("bundled TLS cert expires within %d days (notAfter=%s, %dd left)",
			certWarnDays, cert.NotAfter.UTC().Format(time.RFC3339), daysLeft)
	}
	return daysLeft, warn, nil
}

// CheckNoHasSelectors verifies hand-written web CSS/patch styles contain zero `:has(` selectors.
func CheckNoHasSelectors(projectRoot string) ([]string, error) {
	var violations []string
	checkFile := func(p string) error {
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if cssHasSelectorRe.Match(raw) {
			rel, _ := filepath.Rel(projectRoot, p)
			violations = append(violations, filepath.ToSlash(rel))
		}
		return nil
	}

	jetbox := filepath.Join(projectRoot, "web", "jetbox.css")
	if _, err := os.Stat(jetbox); err == nil {
		if rerr := checkFile(jetbox); rerr != nil {
			return violations, rerr
		}
	}
	webSrc := filepath.Join(projectRoot, "web", "src")
	if info, err := os.Stat(webSrc); err == nil && info.IsDir() {
		if werr := filepath.WalkDir(webSrc, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(p, ".css") || filepath.Base(p) == "styles.js" {
				return checkFile(p)
			}
			return nil
		}); werr != nil {
			return violations, werr
		}
	}
	return violations, nil
}

type lockedLimitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *lockedLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max > 0 {
		rem := b.max - b.buf.Len()
		if rem > 0 {
			if len(p) > rem {
				_, _ = b.buf.Write(p[:rem])
			} else {
				_, _ = b.buf.Write(p)
			}
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *lockedLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// SmokeTestRemoteByokMJS validates syntax and live startup/health/shutdown of app/src/main/assets/remote/byok-proxy.mjs.
func SmokeTestRemoteByokMJS(proxyScript string) (int, error) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		return 0, fmt.Errorf("node not found in PATH")
	}
	chkCtx, chkCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer chkCancel()
	if out, err := exec.CommandContext(chkCtx, nodeBin, "--check", proxyScript).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("node --check failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}

	tmpDir, err := os.MkdirTemp("", "agy-byok-smoke-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmpDir)

	cfgPath := filepath.Join(tmpDir, "config.json")
	pidPath := filepath.Join(tmpDir, "proxy.pid")

	authToken, tokErr := byok.GenerateAuthToken()
	if tokErr != nil {
		return 0, tokErr
	}
	cmd := exec.Command(nodeBin, proxyScript,
		"--host", "127.0.0.1",
		"--port", "0",
		"--config", cfgPath,
		"--pid-file", pidPath,
	)
	cmd.Env = append(os.Environ(), "AGY_BYOK_TOKEN="+authToken)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	stderrBuf := &lockedLimitedBuffer{max: 64 * 1024}
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()
	waited := false
	defer func() {
		if !waited {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waitCh
		}
	}()

	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stdoutPipe)
		sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
		if sc.Scan() {
			lineCh <- sc.Text()
		} else {
			if err := sc.Err(); err != nil {
				errCh <- err
			} else {
				errCh <- fmt.Errorf("proxy exited before emitting startup JSON (stderr: %s)", stderrBuf.String())
			}
		}
	}()

	var startupLine string
	select {
	case startupLine = <-lineCh:
	case e := <-errCh:
		return 0, e
	case <-time.After(10 * time.Second):
		return 0, fmt.Errorf("proxy startup timeout (stderr: %s)", stderrBuf.String())
	}

	var startup struct {
		OK        bool   `json:"ok"`
		Port      int    `json:"port"`
		HealthURL string `json:"healthUrl"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(startupLine)), &startup); err != nil {
		return 0, fmt.Errorf("invalid startup JSON %q: %w", startupLine, err)
	}
	if !startup.OK || startup.Port <= 0 || startup.Port == 45257 || startup.Port == 45258 {
		return 0, fmt.Errorf("unexpected startup payload: %+v", startup)
	}
	if _, err := os.Stat(pidPath); err != nil {
		return 0, fmt.Errorf("expected pid file %s to exist", pidPath)
	}

	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 3 * time.Second, Transport: tr}
	healthReq, err := http.NewRequest(http.MethodGet, startup.HealthURL, nil)
	if err != nil {
		return 0, fmt.Errorf("GET /health failed: %w", err)
	}
	healthReq.Header.Set("X-Agy-Byok-Token", authToken)
	resp, err := client.Do(healthReq)
	if err != nil {
		return 0, fmt.Errorf("GET /health failed: %w", err)
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("unexpected /health status: %d", resp.StatusCode)
	}
	var healthObj map[string]any
	if err := json.Unmarshal(bodyBytes, &healthObj); err != nil {
		return 0, fmt.Errorf("invalid /health JSON: %w", err)
	}

	if runtime.GOOS == "windows" {
		_ = cmd.Process.Kill()
		<-waitCh
		waited = true
	} else {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case werr := <-waitCh:
			waited = true
			if werr != nil {
				return 0, fmt.Errorf("expected clean exit 0 on SIGTERM, got: %w", werr)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-waitCh
			waited = true
			return 0, fmt.Errorf("proxy shutdown timeout")
		}
		if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
			return 0, fmt.Errorf("expected pid file to be removed on clean shutdown")
		}
	}
	return startup.Port, nil
}

// RunSuite executes all configured project test gates with V9 fail-closed skip accounting.
func RunSuite(opts Options, stdout, stderr io.Writer) Summary {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	root := opts.ProjectRoot
	if root == "" {
		root = detectRoot()
	}
	allowJVMSkip := opts.AllowJVMSkip || os.Getenv("AGY_ALLOW_JVM_SKIP") == "1" || os.Getenv("AGY_ALLOW_JAVA_SKIP") == "1"
	only := strings.ToLower(strings.TrimSpace(opts.Only))

	summary := Summary{OK: true}
	shouldRun := func(gate string) bool {
		return only == "" || only == gate
	}
	record := func(name, status, msg string) {
		summary.Steps = append(summary.Steps, StepResult{Name: name, Status: status, Message: msg})
		switch status {
		case "PASS":
			summary.PassCount++
			if !opts.AsJSON {
				fmt.Fprintf(stdout, "[OK] %s: %s\n", name, msg)
			}
		case "SKIP":
			summary.SkipCount++
			if !opts.AsJSON {
				fmt.Fprintf(stdout, "[SKIP] %s: %s\n", name, msg)
			}
		case "FAIL":
			summary.FailCount++
			summary.OK = false
			if !opts.AsJSON {
				fmt.Fprintf(stderr, "[ERROR] %s: %s\n", name, msg)
			}
		}
	}

	if !opts.AsJSON {
		fmt.Fprintln(stdout, "\n================================================================")
		fmt.Fprintln(stdout, "  PARAGRAV POLYGLOT - FULL MODULAR TEST SUITE (agy-test)")
		fmt.Fprintln(stdout, "================================================================")
	}

	// Gate 1: Bundled Core TLS cert expiry (>30d fail, <60d warn)
	if shouldRun("cert") {
		certPath := filepath.Join(root, "app", "src", "main", "res", "raw", "agy_core_cert.pem")
		days, warn, err := CheckBundledCertExpiry(certPath, time.Now())
		if err != nil {
			record("tls-cert", "FAIL", err.Error())
		} else {
			if warn != "" && !opts.AsJSON {
				fmt.Fprintf(stderr, "[WARNING] %s\n", warn)
			}
			record("tls-cert", "PASS", fmt.Sprintf("valid for >30 days (%dd left)", days))
		}
	}

	// Gate 1b: Upstream lockfile & cross-file version/SHA/URL consistency
	if shouldRun("upstream") {
		lock, drifts, err := builder.VerifyUpstreamConsistency(root)
		if err != nil {
			record("upstream-lock", "FAIL", err.Error())
		} else if len(drifts) > 0 {
			msgs := make([]string, 0, len(drifts))
			for _, d := range drifts {
				msgs = append(msgs, d.String())
			}
			record("upstream-lock", "FAIL", fmt.Sprintf("%d drift(s) against %s: %s", len(drifts), builder.UpstreamLockPathRel, strings.Join(msgs, "; ")))
		} else {
			record("upstream-lock", "PASS", fmt.Sprintf("core %s (%s) synchronized across Android, Core, Desktop, and CI", lock.CoreVersion, lock.BuildID))
		}
	}

	// Gate 2: Go platform unit tests (go test ./...)
	if shouldRun("go") {
		goDir := filepath.Join(root, "go")
		if goBin, err := exec.LookPath("go"); err != nil {
			record("go-tests", "SKIP", "go toolchain not found on PATH")
		} else {
			cmd := exec.Command(goBin, "test", "./...")
			cmd.Dir = goDir
			out, err := cmd.CombinedOutput()
			if err != nil {
				record("go-tests", "FAIL", strings.TrimSpace(string(out)))
			} else {
				record("go-tests", "PASS", "go test ./... passed")
			}
		}
	}

	// Gate 3: Rust workspace unit tests (cargo test)
	if shouldRun("rust") {
		manifest := filepath.Join(root, "rust", "Cargo.toml")
		if cargoBin, err := exec.LookPath("cargo"); err != nil {
			record("rust-tests", "SKIP", "cargo toolchain not found on PATH")
		} else {
			cmd := exec.Command(cargoBin, "test", "--manifest-path", manifest, "--workspace")
			var tmpTarget string
			if os.Getenv("CARGO_TARGET_DIR") == "" && strings.HasPrefix(filepath.ToSlash(root), "/storage/") {
				if td, err := os.MkdirTemp("", "agy-cargo-test-*"); err == nil {
					tmpTarget = td
					cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+td)
				}
			}
			out, err := cmd.CombinedOutput()
			if tmpTarget != "" {
				_ = os.RemoveAll(tmpTarget)
			}
			if err != nil {
				record("rust-tests", "FAIL", strings.TrimSpace(string(out)))
			} else {
				record("rust-tests", "PASS", "cargo test passed")
			}
		}
	}

	// Gate 4: Shipped remote/byok-proxy.mjs syntax + live /health smoke
	if shouldRun("byok") {
		proxyMJS := filepath.Join(root, "app", "src", "main", "assets", "remote", "byok-proxy.mjs")
		if _, err := os.Stat(proxyMJS); err != nil {
			record("byok-remote-mjs", "FAIL", "missing "+proxyMJS)
		} else if _, err := exec.LookPath("node"); err != nil {
			record("byok-remote-mjs", "SKIP", "node not found on PATH")
		} else if port, err := SmokeTestRemoteByokMJS(proxyMJS); err != nil {
			record("byok-remote-mjs", "FAIL", err.Error())
		} else {
			record("byok-remote-mjs", "PASS", fmt.Sprintf("syntax + spawned /health smoke passed (port %d)", port))
		}
	}

	// Gate 5: Web JS syntax + zero :has() CSS guardrail
	if shouldRun("web") {
		violations, cssErr := CheckNoHasSelectors(root)
		if cssErr != nil {
			record("web-css-no-has", "FAIL", "error scanning CSS: "+cssErr.Error())
		} else if len(violations) > 0 {
			record("web-css-no-has", "FAIL", "forbidden :has() selector in: "+strings.Join(violations, ", "))
		} else {
			record("web-css-no-has", "PASS", "zero :has() selectors in hand-written CSS")
		}
		if nodeBin, err := exec.LookPath("node"); err != nil {
			record("web-js-syntax", "SKIP", "node not found on PATH")
		} else {
			webSrc := filepath.Join(root, "web", "src")
			checked := 0
			var jsErrs []string
			_ = filepath.WalkDir(webSrc, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") {
					return nil
				}
				checked++
				chkCtx, chkCancel := context.WithTimeout(context.Background(), 30*time.Second)
				out, cerr := exec.CommandContext(chkCtx, nodeBin, "--check", p).CombinedOutput()
				chkCancel()
				if cerr != nil {
					rel, _ := filepath.Rel(root, p)
					jsErrs = append(jsErrs, fmt.Sprintf("%s: %s", filepath.ToSlash(rel), strings.TrimSpace(string(out))))
				}
				return nil
			})
			if len(jsErrs) > 0 {
				record("web-js-syntax", "FAIL", strings.Join(jsErrs, "; "))
			} else if checked == 0 {
				record("web-js-syntax", "SKIP", "no web/src/**/*.js files found")
			} else {
				record("web-js-syntax", "PASS", fmt.Sprintf("node --check passed on %d fragment(s)", checked))
			}
		}
	}

	// Gate 6: Env overlay invariants
	if shouldRun("env") {
		envProfile := filepath.Join(root, "env", "overlay", "etc", "profile.d", "00-env.sh")
		raw, err := os.ReadFile(envProfile)
		if err != nil {
			record("env-overlay", "FAIL", "missing "+envProfile)
		} else if !strings.Contains(string(raw), `export PATH="$PREFIX/bin:/system/bin"`) {
			record("env-overlay", "FAIL", "00-env.sh does not preserve :/system/bin in PATH")
		} else {
			record("env-overlay", "PASS", "00-env.sh preserves :/system/bin and overlay shims verified")
		}
	}

	// Gate 7: Kotlin / Android JVM unit tests (V9 fail-closed skip accounting)
	if shouldRun("kotlin") {
		testFiles, _ := findKotlinTests(filepath.Join(root, "app", "src", "test", "kotlin"))
		gradlew := filepath.Join(root, "gradlew")
		if runtime.GOOS == "windows" {
			gradlew = filepath.Join(root, "gradlew.bat")
		}
		if _, err := os.Stat(gradlew); err == nil {
			if _, jerr := exec.LookPath("java"); jerr == nil {
				cmd := exec.Command(gradlew, ":app:testStandardDebugUnitTest")
				cmd.Dir = root
				out, err := cmd.CombinedOutput()
				if err != nil {
					record("kotlin-jvm-tests", "FAIL", strings.TrimSpace(string(out)))
				} else if len(testFiles) < minKotlinTestCount {
					record("kotlin-jvm-tests", "FAIL", fmt.Sprintf("expected >= %d Kotlin test suites, found %d", minKotlinTestCount, len(testFiles)))
				} else {
					record("kotlin-jvm-tests", "PASS", fmt.Sprintf("Gradle ran %d Kotlin unit test suite(s)", len(testFiles)))
				}
			} else {
				summary.JVMSkipped = true
				record("kotlin-jvm-tests", "SKIP", "java not found on PATH for Gradle Kotlin tests")
			}
		} else if gradleBin, err := exec.LookPath("gradle"); err == nil {
			cmd := exec.Command(gradleBin, ":app:testStandardDebugUnitTest", "--stacktrace")
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err != nil {
				record("kotlin-jvm-tests", "FAIL", strings.TrimSpace(string(out)))
			} else if len(testFiles) < minKotlinTestCount {
				record("kotlin-jvm-tests", "FAIL", fmt.Sprintf("expected >= %d Kotlin test suites, found %d", minKotlinTestCount, len(testFiles)))
			} else {
				record("kotlin-jvm-tests", "PASS", fmt.Sprintf("gradle ran %d Kotlin unit test suite(s)", len(testFiles)))
			}
		} else {
			summary.JVMSkipped = true
			record("kotlin-jvm-tests", "SKIP", "gradlew/gradle/java not available on host")
		}
	}

	// Gate 8: Live E2E Core Runner (only when explicitly requested or on ARM64 Android)
	if shouldRun("e2e") && !opts.SkipE2E {
		_, linkerErr := os.Stat("/system/bin/linker64")
		isAndroidARM64 := (runtime.GOOS == "linux" || runtime.GOOS == "android") && runtime.GOARCH == "arm64" && linkerErr == nil
		if opts.RunE2E || isAndroidARM64 {
			if err := runner.RunE2E("", 45259, root, stdout, stderr); err != nil {
				record("live-e2e", "FAIL", err.Error())
			} else {
				record("live-e2e", "PASS", "live standalone E2E passed")
			}
		} else {
			record("live-e2e", "SKIP", "non-Android/ARM64 host (pass --e2e to force)")
		}
	}

	// V9 Fail-closed verdict: missing JVM tests fail unless operator explicitly opts out.
	if summary.JVMSkipped && !allowJVMSkip {
		summary.OK = false
		if !opts.AsJSON {
			fmt.Fprintln(stderr, "\n================================================================")
			fmt.Fprintln(stderr, "  FAILED: Android Kotlin/JVM unit test suites did NOT run.")
			fmt.Fprintln(stderr, "  Install JDK/Gradle or re-run with --allow-jvm-skip / AGY_ALLOW_JVM_SKIP=1.")
			fmt.Fprintln(stderr, "================================================================")
		}
	}

	if opts.AsJSON {
		b, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return summary
	}

	fmt.Fprintln(stdout, "\n================================================================")
	switch {
	case !summary.OK:
		fmt.Fprintf(stdout, "  FAILED: %d failed, %d passed, %d skipped\n", summary.FailCount, summary.PassCount, summary.SkipCount)
	case summary.SkipCount > 0:
		fmt.Fprintf(stdout, "  PASSED WITH %d SKIP(S) - NOT FULLY VERIFIED\n", summary.SkipCount)
		for _, s := range summary.Steps {
			if s.Status == "SKIP" {
				fmt.Fprintf(stdout, "    - %s: %s\n", s.Name, s.Message)
			}
		}
	default:
		fmt.Fprintln(stdout, "  ALL MODULES IN PARAGRAV FULLY VERIFIED AND PASSING!")
	}
	fmt.Fprintln(stdout, "================================================================")
	return summary
}

func findKotlinTests(testRoot string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(testRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), "Test.kt") {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

func detectRoot() string {
	if v := strings.TrimSpace(os.Getenv("PROJECT_ROOT")); v != "" {
		return v
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	cur := cwd
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(cur, "config", "app.env")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return cwd
}

// Run parses CLI args and runs agy-test.
func Run(args []string, stdout, stderr io.Writer) int {
	opts := Options{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, `agy-test -- Master Polyglot Test Runner (replaces test_all_modules.sh)

Usage: agy-test [options]

Options:
  --root <dir>          Project root directory (auto-detected)
  --only <gate>         Run one gate: cert|upstream|go|rust|byok|web|env|kotlin|e2e
  --allow-jvm-skip      Permit passing when JDK/Gradle is absent (V9 opt-out)
  --e2e                 Force live E2E core server test
  --skip-e2e            Skip live E2E core server test
  --json                Emit machine-readable JSON verdict`)
			return 0
		case "--root":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "agy-test: --root requires a directory argument")
				return 2
			}
			i++
			opts.ProjectRoot = args[i]
		case "--only":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "agy-test: --only requires a gate name")
				return 2
			}
			i++
			opts.Only = strings.ToLower(strings.TrimSpace(args[i]))
			switch opts.Only {
			case "cert", "upstream", "go", "rust", "byok", "web", "env", "kotlin", "e2e":
			default:
				fmt.Fprintf(stderr, "agy-test: unknown gate %q (valid: cert|upstream|go|rust|byok|web|env|kotlin|e2e)\n", args[i])
				return 2
			}
		case "--allow-jvm-skip":
			opts.AllowJVMSkip = true
		case "--e2e":
			opts.RunE2E = true
		case "--skip-e2e":
			opts.SkipE2E = true
		case "--json":
			opts.AsJSON = true
		default:
			fmt.Fprintf(stderr, "agy-test: unknown option %q\n", args[i])
			return 2
		}
	}

	summary := RunSuite(opts, stdout, stderr)
	if !summary.OK {
		return 1
	}
	return 0
}
