package daemon

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agy/internal/agycommon"
)

const (
	// Version matches the legacy Rust crate version.
	Version = "1.0.0"

	maxLogFileBytes       = 2 * 1024 * 1024 // 2 MiB
	maxTaskOutputBytes    = 64 * 1024       // 64 KiB
	webhookMaxBodyBytes   = 64 * 1024       // 64 KiB
	watchHashMaxBytes     = 64 * 1024       // 64 KiB
	defaultTaskTimeoutSec = 3600
	taskTimeoutEnv        = "AGY_TASK_TIMEOUT_SECS"
	batteryCheckTimeout   = 5 * time.Second
	taskWaitDelay         = 500 * time.Millisecond
	taskKillWait          = 2 * time.Second
)

var logMu sync.Mutex

// Paths holds resolved daemon filesystem paths.
type Paths struct {
	Prefix         string
	Home           string
	AppID          string
	RishBin        string
	BashBin        string
	NotifyBin      string
	ConfigDir      string
	TasksFile      string
	TasksLockFile  string
	LogFile        string
	PIDFile        string
	DaemonLockFile string
	IsDaemonChild  bool
}

func isValidAndroidAppID(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, seg := range parts {
		if seg == "" {
			return false
		}
		first := seg[0]
		if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')) {
			return false
		}
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
				return false
			}
		}
	}
	return true
}

func resolveAppID(agyID, rishID, prefix string) string {
	if isValidAndroidAppID(agyID) {
		return agyID
	}
	if isValidAndroidAppID(rishID) {
		return rishID
	}
	filesDir := filepath.Dir(prefix)
	if filepath.Base(filesDir) == "files" {
		pkg := filepath.Base(filepath.Dir(filesDir))
		if isValidAndroidAppID(pkg) {
			return pkg
		}
	}
	return ""
}

// ResolvePaths computes daemon directories and binary locations from env/executable.
func ResolvePaths() Paths {
	prefix := os.Getenv("PREFIX")
	if prefix == "" {
		if exe, err := os.Executable(); err == nil {
			prefix = filepath.Dir(filepath.Dir(exe))
		}
	}
	if prefix == "" {
		prefix = "/data/user/0/com.paragrav/files/usr"
	}
	home := os.Getenv("HOME")
	if home == "" {
		home = filepath.Dir(prefix)
	}
	if home == "" {
		home = "/data/user/0/com.paragrav/files"
	}
	configDir := filepath.Join(home, ".gemini", "antigravity-app", "daemon")
	return Paths{
		Prefix:         prefix,
		Home:           home,
		AppID:          resolveAppID(os.Getenv("AGY_APPLICATION_ID"), os.Getenv("RISH_APPLICATION_ID"), prefix),
		RishBin:        filepath.Join(prefix, "bin", "rish"),
		BashBin:        filepath.Join(prefix, "bin", "bash"),
		NotifyBin:      filepath.Join(prefix, "bin", "agy-notify"),
		ConfigDir:      configDir,
		TasksFile:      filepath.Join(configDir, "tasks.json"),
		TasksLockFile:  filepath.Join(configDir, "tasks.lock"),
		LogFile:        filepath.Join(configDir, "daemon.log"),
		PIDFile:        filepath.Join(configDir, "daemon.pid"),
		DaemonLockFile: filepath.Join(configDir, "daemon.lock"),
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func rotateLogIfNeeded(logFile string, maxBytes int64) bool {
	info, err := os.Stat(logFile)
	if err != nil || info.Size() <= maxBytes {
		return false
	}
	return os.Rename(logFile, logFile+".1") == nil
}

func logMsg(p Paths, msg string) {
	ts := FormatTimestamp(time.Now().Unix())
	line := fmt.Sprintf("[%s] %s\n", ts, msg)
	logMu.Lock()
	defer logMu.Unlock()
	_ = os.MkdirAll(p.ConfigDir, 0o700)
	rotateLogIfNeeded(p.LogFile, maxLogFileBytes)
	wrote := false
	if f, err := os.OpenFile(p.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		if _, werr := f.WriteString(line); werr == nil {
			wrote = true
		}
		_ = f.Close()
	}
	if !p.IsDaemonChild || !wrote {
		fmt.Print(line)
	}
}

func notifyUser(p Paths, title, message, tag string) {
	logMsg(p, fmt.Sprintf("Notification: %s - %s", title, message))
	bin := "agy-notify"
	if info, err := os.Stat(p.NotifyBin); err == nil && info.Mode().IsRegular() {
		bin = p.NotifyBin
	}
	args := []string{"post", "-t", title, "-m", message}
	if tag != "" {
		args = append(args, "--tag", tag)
	}
	_ = exec.Command(bin, args...).Run()
}

type tasksLock struct {
	f *os.File
}

func acquireTasksLock(p Paths) (*tasksLock, error) {
	if err := os.MkdirAll(p.ConfigDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p.TasksLockFile, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		f, err = os.OpenFile(p.TasksLockFile, os.O_CREATE|os.O_RDWR, 0o600)
	}
	if err != nil {
		return nil, err
	}
	if err := flockEx(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &tasksLock{f: f}, nil
}

func (l *tasksLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	flockUn(l.f)
	_ = l.f.Close()
}

func acquireDaemonInstanceLock(p Paths) (*os.File, error) {
	if err := os.MkdirAll(p.ConfigDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p.DaemonLockFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flockExNB(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func daemonInstanceHeld(p Paths) bool {
	f, err := os.OpenFile(p.DaemonLockFile, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := flockExNB(f); err != nil {
		return true
	}
	flockUn(f)
	return false
}

func loadTasksLocked(p Paths) ([]map[string]any, error) {
	raw, err := os.ReadFile(p.TasksFile)
	if os.IsNotExist(err) {
		return []map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []map[string]any{}, nil
	}
	var tasks []map[string]any
	if err := json.Unmarshal(trimmed, &tasks); err != nil {
		bak := fmt.Sprintf("%s.corrupt.%d", p.TasksFile, time.Now().Unix())
		_ = os.Rename(p.TasksFile, bak)
		return nil, fmt.Errorf("invalid tasks.json (backed up to %s): %w", bak, err)
	}
	return tasks, nil
}

func truncateUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func saveTasksLocked(p Paths, tasks []map[string]any) error {
	if err := os.MkdirAll(p.ConfigDir, 0o700); err != nil {
		return err
	}
	if tasks == nil {
		tasks = []map[string]any{}
	}
	pretty, err := agycommon.MarshalPrettyJSON(tasks)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(p.ConfigDir, ".tasks-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.WriteString(pretty + "\n"); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p.TasksFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func taskTimeout() time.Duration {
	raw, ok := os.LookupEnv(taskTimeoutEnv)
	if !ok || strings.TrimSpace(raw) == "" {
		return time.Duration(defaultTaskTimeoutSec) * time.Second
	}
	secs, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return time.Duration(defaultTaskTimeoutSec) * time.Second
	}
	if secs == 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

type boundedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type cmdOutcome struct {
	success  bool
	timedOut bool
	output   string
}

func runWithTimeout(cmd *exec.Cmd, timeout time.Duration) cmdOutcome {
	outBuf := &boundedBuffer{limit: maxTaskOutputBytes}
	errBuf := &boundedBuffer{limit: maxTaskOutputBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	setProcessGroupSysProcAttr(cmd)
	cmd.WaitDelay = taskWaitDelay

	if err := cmd.Start(); err != nil {
		return cmdOutcome{output: err.Error()}
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		select {
		case waitErr = <-done:
			timer.Stop()
		case <-timer.C:
			timedOut = true
			if cmd.Process != nil {
				killProcessGroup(cmd.Process.Pid, syscall.SIGTERM)
			}
			select {
			case waitErr = <-done:
			case <-time.After(500 * time.Millisecond):
				if cmd.Process != nil {
					killProcessGroup(cmd.Process.Pid, syscall.SIGKILL)
				}
				select {
				case waitErr = <-done:
				case <-time.After(taskKillWait):
					waitErr = errors.New("timed out waiting for process exit")
				}
			}
		}
	} else {
		waitErr = <-done
	}

	combined := strings.TrimSpace(outBuf.String())
	if es := strings.TrimSpace(errBuf.String()); es != "" {
		if combined != "" {
			combined += "\n"
		}
		combined += es
	}
	return cmdOutcome{
		success:  !timedOut && waitErr == nil,
		timedOut: timedOut,
		output:   combined,
	}
}

func strField(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func boolField(m map[string]any, key string, def bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return def
}

func floatField(m map[string]any, key string) float64 {
	if f, ok := m[key].(float64); ok {
		return f
	}
	return 0
}

func wakeParagravApp(p Paths) {
	if !isValidAndroidAppID(p.AppID) {
		return
	}
	if info, err := os.Stat(p.RishBin); err == nil && info.Mode().IsRegular() {
		cmdStr := "am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p " + shellQuote(p.AppID)
		_ = exec.Command(p.RishBin, "-c", cmdStr).Run()
	}
}

func executeTaskSync(p Paths, task map[string]any, tasksMu *sync.Mutex) bool {
	taskID := strField(task, "id")
	if taskID == "" {
		taskID = "unknown"
	}
	name := strField(task, "name")
	if name == "" {
		name = taskID
	}
	command := strField(task, "command")
	prompt := strField(task, "prompt")
	project := strField(task, "project")
	convoID := strField(task, "conversation_id")
	wakeApp := boolField(task, "wake_app", false)

	logMsg(p, fmt.Sprintf("Worker started for task [%s] (ID: %s)", name, taskID))
	if command == "" && prompt != "" {
		clipped := prompt
		if len(clipped) > 100 {
			clipped = clipped[:100]
		}
		command = "agy-notify post -t 'AI Task Trigger' -m " + shellQuote(clipped)
	}
	notifyUser(p, "Paragrav Daemon", "Running task: "+name, "task_"+taskID)

	startT := time.Now().Unix()
	shell := "/system/bin/sh"
	if info, err := os.Stat(p.BashBin); err == nil && info.Mode().IsRegular() {
		shell = p.BashBin
	} else if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	cwd := p.Home
	if project != "" {
		if info, err := os.Stat(project); err == nil && info.IsDir() {
			cwd = project
		}
	}
	env := append(os.Environ(),
		"PATH="+filepath.Join(p.Prefix, "bin")+":"+os.Getenv("PATH"),
		"HOME="+p.Home,
		"PREFIX="+p.Prefix,
	)
	if convoID != "" {
		env = append(env, "AGY_CONVERSATION_ID="+convoID)
	}
	if project != "" {
		env = append(env, "AGY_PROJECT_DIR="+project)
	}

	cmd := exec.Command(shell, "-c", command)
	cmd.Dir = cwd
	cmd.Env = env
	outcome := runWithTimeout(cmd, taskTimeout())
	duration := time.Now().Unix() - startT
	if duration < 0 {
		duration = 0
	}
	statusStr := "Failed"
	runStatus := "failed"
	if outcome.timedOut {
		statusStr = "Timed out"
		runStatus = "timeout"
	} else if outcome.success {
		statusStr = "Completed successfully"
		runStatus = "success"
	}
	summary := truncateUTF8(outcome.output, 200)
	logMsg(p, fmt.Sprintf("Task [%s] %s in %ds. Output summary: %s", name, statusStr, duration, summary))
	shortOut := truncateUTF8(outcome.output, 120)
	notifyUser(p, fmt.Sprintf("Task %s: %s", statusStr, name), fmt.Sprintf("Finished in %ds. %s", duration, shortOut), "task_done_"+taskID)
	if wakeApp {
		wakeParagravApp(p)
	}

	tasksMu.Lock()
	defer tasksMu.Unlock()
	if lock, err := acquireTasksLock(p); err == nil {
		defer lock.Release()
		if all, err := loadTasksLocked(p); err == nil {
			for _, t := range all {
				if strField(t, "id") == taskID {
					t["last_run_status"] = runStatus
					t["last_run_duration"] = float64(duration)
					t["last_run_ts"] = float64(time.Now().UnixNano()) / 1e9
					t["last_output"] = truncateUTF8(outcome.output, 1000)
					break
				}
			}
			if err := saveTasksLocked(p, all); err != nil {
				logMsg(p, "Failed saving task state: "+err.Error())
			}
		}
	}
	return outcome.success
}

func generateHexToken() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func fileQuickHash(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > watchHashMaxBytes {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return agycommon.SHA256Bytes(data), true
}

func parseBatteryLevel(out string) (int64, bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "level:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "level:"))
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func readBatteryLevel(p Paths) (int64, bool) {
	if info, err := os.Stat(p.RishBin); err == nil && info.Mode().IsRegular() {
		cmd := exec.Command(p.RishBin, "-c", "dumpsys battery")
		outcome := runWithTimeout(cmd, batteryCheckTimeout)
		if outcome.success {
			if n, ok := parseBatteryLevel(outcome.output); ok {
				return n, true
			}
		}
	}
	if raw, err := os.ReadFile("/sys/class/power_supply/battery/capacity"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func isValidGitHubRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 {
		return false
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
				c == '.' || c == '_' || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}

func githubIDIsNewer(prev, id int64) bool {
	return prev != 0 && id > prev
}

func fetchGitHubTopID(repo, endpoint, token string) (int64, string, bool) {
	if !isValidGitHubRepo(repo) || (endpoint != "pulls" && endpoint != "issues") {
		return 0, "", false
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s?state=open&per_page=1", repo, endpoint)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, "", false
	}
	req.Header.Set("User-Agent", "agy-daemon/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "token "+token)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", false
	}
	var items []map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&items); err != nil || len(items) == 0 {
		return 0, "", false
	}
	id := int64(floatField(items[0], "id"))
	title := strField(items[0], "title")
	return id, title, true
}

type dueProbe struct {
	id    string
	kind  string
	below int64
	repo  string
}

type probeResult struct {
	id      string
	kind    string
	battery int64
	battOK  bool
	ghID    int64
	ghOK    bool
}

func matchWebhookTask(tasks []map[string]any, port int) map[string]any {
	matched := matchWebhookTasks(tasks, port)
	if len(matched) == 0 {
		return nil
	}
	return matched[0]
}

func matchWebhookTasks(tasks []map[string]any, port int) []map[string]any {
	var matched []map[string]any
	for _, t := range tasks {
		if !boolField(t, "enabled", true) {
			continue
		}
		trig, ok := t["trigger"].(map[string]any)
		if !ok || strField(trig, "type") != "webhook" {
			continue
		}
		if int(floatField(trig, "port")) == port {
			matched = append(matched, t)
		}
	}
	return matched
}

func daemonLoop(p Paths) {
	lockFile, err := acquireDaemonInstanceLock(p)
	if err != nil {
		logMsg(p, "Another agy-daemon instance holds the lock; exiting.")
		return
	}
	defer func() {
		flockUn(lockFile)
		_ = lockFile.Close()
	}()
	_ = os.WriteFile(p.PIDFile, []byte(strconv.Itoa(os.Getpid())), 0o600)

	logMsg(p, fmt.Sprintf("Paragrav background micro-daemon started (PID: %d).", os.Getpid()))
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigCh)

	var tasksMu sync.Mutex
	var runningMu sync.Mutex
	running := make(map[string]struct{})
	var wg sync.WaitGroup

	webhookServers := make(map[int]*http.Server)
	defer func() {
		for _, srv := range webhookServers {
			_ = srv.Close()
		}
	}()

	launchAsync := func(task map[string]any) {
		tid := strField(task, "id")
		runningMu.Lock()
		if _, busy := running[tid]; busy {
			runningMu.Unlock()
			return
		}
		running[tid] = struct{}{}
		runningMu.Unlock()
		wg.Add(1)
		go func(tk map[string]any) {
			defer wg.Done()
			defer func() {
				runningMu.Lock()
				delete(running, tid)
				runningMu.Unlock()
			}()
			executeTaskSync(p, tk, &tasksMu)
		}(task)
	}

	ensureWebhook := func(port int) {
		if _, exists := webhookServers[port]; exists {
			return
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			logMsg(p, fmt.Sprintf("Webhook bind failed on port %d: %v", port, err))
			return
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			got := r.Header.Get("X-AGY-Token")
			tasksMu.Lock()
			var candidates []map[string]any
			if lock, err := acquireTasksLock(p); err == nil {
				if all, err := loadTasksLocked(p); err == nil {
					candidates = matchWebhookTasks(all, port)
				}
				lock.Release()
			}
			tasksMu.Unlock()
			if len(candidates) == 0 {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			var matched []map[string]any
			gotBytes := []byte(got)
			for _, cand := range candidates {
				want := ""
				if trig, ok := cand["trigger"].(map[string]any); ok {
					want = strField(trig, "token")
				}
				if want != "" && subtle.ConstantTimeCompare(gotBytes, []byte(want)) == 1 {
					matched = append(matched, cand)
				}
			}
			if len(matched) == 0 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, webhookMaxBodyBytes))
			for _, task := range matched {
				launchAsync(task)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		})
		srv := &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       5 * time.Second,
			WriteTimeout:      5 * time.Second,
		}
		webhookServers[port] = srv
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logMsg(p, fmt.Sprintf("Webhook listener error on port %d: %v", port, err))
				tasksMu.Lock()
				if webhookServers[port] == srv {
					delete(webhookServers, port)
				}
				tasksMu.Unlock()
			}
		}()
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case sig := <-sigCh:
			if sig == syscall.SIGHUP {
				logMsg(p, "Received SIGHUP; reloading tasks.")
				continue
			}
			logMsg(p, fmt.Sprintf("Received signal %v; shutting down.", sig))
			removeOwnPIDFile(p)
			done := make(chan struct{})
			go func() {
				wg.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(1500 * time.Millisecond):
			}
			logMsg(p, "Paragrav background micro-daemon stopped.")
			return
		case <-ticker.C:
		}

		now := time.Now()
		nowF := float64(now.UnixNano()) / 1e9
		var toRun []map[string]any
		var probes []dueProbe
		wantedPorts := make(map[int]struct{})

		tasksMu.Lock()
		lock, err := acquireTasksLock(p)
		if err != nil {
			tasksMu.Unlock()
			continue
		}
		tasks, err := loadTasksLocked(p)
		if err != nil {
			lock.Release()
			tasksMu.Unlock()
			continue
		}
		changed := false
		for _, task := range tasks {
			if !boolField(task, "enabled", true) {
				continue
			}
			trig, ok := task["trigger"].(map[string]any)
			if !ok {
				continue
			}
			switch strField(trig, "type") {
			case "delay":
				runAt := floatField(trig, "run_at")
				if nowF >= runAt && !boolField(task, "executed", false) {
					task["executed"] = true
					task["enabled"] = false
					toRun = append(toRun, task)
					changed = true
				}
			case "interval":
				iv := floatField(trig, "interval_sec")
				if iv <= 0 {
					iv = 300
				}
				last := floatField(trig, "last_run")
				if nowF-last >= iv {
					trig["last_run"] = nowF
					toRun = append(toRun, task)
					changed = true
				}
			case "cron":
				expr := strField(trig, "cron")
				key := LocalMinuteKey(now)
				lastKey := int64(floatField(trig, "last_cron_min"))
				if MatchesCron(expr, now) && key != lastKey {
					trig["last_cron_min"] = float64(key)
					toRun = append(toRun, task)
					changed = true
				}
			case "watch_file":
				wf := strField(trig, "path")
				iv := floatField(trig, "interval_sec")
				if iv <= 0 {
					iv = 15
				}
				if nowF-floatField(trig, "last_check_ts") >= iv {
					trig["last_check_ts"] = nowF
					changed = true
					if h, ok := fileQuickHash(wf); ok {
						prev := strField(trig, "last_hash")
						if prev != "" && prev != h {
							toRun = append(toRun, task)
						}
						trig["last_hash"] = h
					}
				}
			case "battery":
				iv := floatField(trig, "interval_sec")
				if iv <= 0 {
					iv = 300
				}
				if nowF-floatField(trig, "last_check_ts") >= iv {
					trig["last_check_ts"] = nowF
					changed = true
					probes = append(probes, dueProbe{
						id:    strField(task, "id"),
						kind:  "battery",
						below: int64(floatField(trig, "below_level")),
					})
				}
			case "github_pr", "github_issue":
				iv := floatField(trig, "interval_sec")
				if iv <= 0 {
					iv = 180
				}
				if nowF-floatField(trig, "last_check_ts") >= iv {
					trig["last_check_ts"] = nowF
					changed = true
					probes = append(probes, dueProbe{
						id:   strField(task, "id"),
						kind: strField(trig, "type"),
						repo: strField(trig, "repo"),
					})
				}
			case "webhook":
				port := int(floatField(trig, "port"))
				tok := strField(trig, "token")
				if port > 0 && tok != "" {
					wantedPorts[port] = struct{}{}
				}
			}
		}
		if changed {
			_ = saveTasksLocked(p, tasks)
		}
		lock.Release()
		tasksMu.Unlock()

		var results []probeResult
		for _, probe := range probes {
			res := probeResult{id: probe.id, kind: probe.kind}
			switch probe.kind {
			case "battery":
				res.battery, res.battOK = readBatteryLevel(p)
			case "github_pr":
				res.ghID, _, res.ghOK = fetchGitHubTopID(probe.repo, "pulls", os.Getenv("GITHUB_TOKEN"))
			case "github_issue":
				res.ghID, _, res.ghOK = fetchGitHubTopID(probe.repo, "issues", os.Getenv("GITHUB_TOKEN"))
			}
			results = append(results, res)
		}

		if len(results) > 0 {
			tasksMu.Lock()
			if lock, err := acquireTasksLock(p); err == nil {
				if all, err := loadTasksLocked(p); err == nil {
					probeChanged := false
					byID := make(map[string]probeResult, len(results))
					for _, res := range results {
						byID[res.id] = res
					}
					for _, task := range all {
						res, ok := byID[strField(task, "id")]
						if !ok || !boolField(task, "enabled", true) {
							continue
						}
						trig, ok := task["trigger"].(map[string]any)
						if !ok {
							continue
						}
						switch res.kind {
						case "battery":
							if res.battOK && res.battery <= int64(floatField(trig, "below_level")) {
								task["enabled"] = false
								toRun = append(toRun, task)
								probeChanged = true
							}
						case "github_pr", "github_issue":
							if res.ghOK {
								prev := int64(floatField(trig, "last_seen_id"))
								if githubIDIsNewer(prev, res.ghID) {
									toRun = append(toRun, task)
								}
								trig["last_seen_id"] = float64(res.ghID)
								probeChanged = true
							}
						}
					}
					if probeChanged {
						_ = saveTasksLocked(p, all)
					}
				}
				lock.Release()
			}
			tasksMu.Unlock()
		}

		tasksMu.Lock()
		for port := range wantedPorts {
			ensureWebhook(port)
		}
		for port, srv := range webhookServers {
			if _, keep := wantedPorts[port]; !keep {
				_ = srv.Close()
				delete(webhookServers, port)
			}
		}
		tasksMu.Unlock()

		for _, t := range toRun {
			launchAsync(t)
		}
	}
}
