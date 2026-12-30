package daemon

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy/internal/agycommon"
)

func readPIDFile(p Paths) (int, bool) {
	raw, err := os.ReadFile(p.PIDFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func isAgyDaemonPID(pid int) bool {
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	if len(cmdline) == 0 {
		return false
	}
	argv0 := cmdline
	if idx := strings.IndexByte(string(cmdline), 0); idx >= 0 {
		argv0 = cmdline[:idx]
	}
	if len(argv0) == 0 {
		return false
	}
	return filepath.Base(string(argv0)) == "agy-daemon"
}

func getRunningPID(p Paths) (int, bool) {
	pid, ok := readPIDFile(p)
	if !ok {
		return 0, false
	}
	if !pidAlive(pid) || !isAgyDaemonPID(pid) {
		return 0, false
	}
	return pid, true
}

func removeOwnPIDFile(p Paths) {
	if pid, ok := readPIDFile(p); ok && pid == os.Getpid() {
		_ = os.Remove(p.PIDFile)
	}
}

func printHelp(w io.Writer) {
	_, _ = fmt.Fprintln(w, `agy-daemon - Paragrav Autonomous Background Daemon & Task Manager (Go)
Usage:
  agy-daemon start [--foreground|-f]
  agy-daemon stop | restart | status
  agy-daemon task add|list|remove|pause|resume|run-now|logs [options]
  agy-daemon add|list|remove|clear [options]
  agy-daemon --version | -V | --help | -h

Environment:
  AGY_TASK_TIMEOUT_SECS   Watchdog limit per task execution (default 3600).
                          A task that exceeds it is killed together with its
                          process group and reported as "timeout".
                          0 disables the watchdog.`)
}

func cmdStart(p Paths, foreground bool, stdout, stderr io.Writer) int {
	if pid, ok := getRunningPID(p); ok {
		_, _ = fmt.Fprintf(stdout, "[agy-daemon] Daemon is already running (PID: %d).\n", pid)
		return 0
	}
	if daemonInstanceHeld(p) {
		_, _ = fmt.Fprintln(stdout, "[agy-daemon] Daemon is already running.")
		return 0
	}
	_ = os.MkdirAll(p.ConfigDir, 0o700)
	if foreground {
		_, _ = fmt.Fprintf(stdout, "[agy-daemon] Running in foreground (PID: %d). Press Ctrl+C to exit.\n", os.Getpid())
		daemonLoop(p)
		return 0
	}
	_, _ = fmt.Fprintln(stdout, "[agy-daemon] Starting background daemon...")
	exe, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] Cannot resolve executable path: %v\n", err)
		return 1
	}
	cmd := exec.Command(exe, "--daemon-child")
	if logf, err := os.OpenFile(p.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		cmd.Stdout = logf
		cmd.Stderr = logf
		defer logf.Close()
	}
	setDetachSysProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] Failed to spawn daemon: %v\n", err)
		return 1
	}
	_ = os.WriteFile(p.PIDFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	return 0
}

func cmdStop(p Paths, stdout io.Writer) int {
	pid, ok := readPIDFile(p)
	if !ok || !pidAlive(pid) {
		_ = os.Remove(p.PIDFile)
		_, _ = fmt.Fprintln(stdout, "[agy-daemon] Daemon is not running.")
		return 0
	}
	if !isAgyDaemonPID(pid) {
		_ = os.Remove(p.PIDFile)
		_, _ = fmt.Fprintf(stdout, "[agy-daemon] Stale PID %d does not belong to agy-daemon; refusing to signal.\n", pid)
		return 0
	}
	_, _ = fmt.Fprintf(stdout, "[agy-daemon] Stopping daemon (PID: %d)...\n", pid)
	signalTerminate(pid)
	alive := true
	for attempt := 0; attempt < 48; attempt++ {
		wait := 100 * time.Millisecond
		if attempt < 20 {
			wait = 10 * time.Millisecond
		}
		time.Sleep(wait)
		if !pidAlive(pid) || !isAgyDaemonPID(pid) {
			alive = false
			break
		}
	}
	if alive && isAgyDaemonPID(pid) {
		_, _ = fmt.Fprintln(stdout, "[agy-daemon] Force killing unresponsive daemon...")
		signalForceKill(pid)
	}
	_ = os.Remove(p.PIDFile)
	_, _ = fmt.Fprintln(stdout, "[agy-daemon] Daemon stopped.")
	return 0
}

func cmdStatus(p Paths, stdout io.Writer) int {
	pid, running := getRunningPID(p)
	var tasks []map[string]any
	var loadErr error
	if lock, err := acquireTasksLock(p); err == nil {
		tasks, loadErr = loadTasksLocked(p)
		lock.Release()
	} else {
		loadErr = err
	}
	active := 0
	for _, t := range tasks {
		if boolField(t, "enabled", true) {
			active++
		}
	}
	_, _ = fmt.Fprintln(stdout, "--------------------------------------------------")
	_, _ = fmt.Fprintln(stdout, " Paragrav Autonomous Background Daemon (v2)")
	_, _ = fmt.Fprintln(stdout, "--------------------------------------------------")
	if running {
		_, _ = fmt.Fprintf(stdout, "Status:       RUNNING (PID: %d)\n", pid)
	} else {
		_, _ = fmt.Fprintln(stdout, "Status:       STOPPED")
	}
	if loadErr != nil {
		_, _ = fmt.Fprintf(stdout, "Tasks:        ERROR (%v)\n", loadErr)
	} else {
		_, _ = fmt.Fprintf(stdout, "Tasks:        %d active / %d total\n", active, len(tasks))
	}
	_, _ = fmt.Fprintf(stdout, "Config Dir:   %s\n", p.ConfigDir)
	_, _ = fmt.Fprintf(stdout, "Tasks File:   %s\n", p.TasksFile)
	_, _ = fmt.Fprintf(stdout, "Log File:     %s\n", p.LogFile)
	_, _ = fmt.Fprintln(stdout, "--------------------------------------------------")
	if raw, err := os.ReadFile(p.LogFile); err == nil {
		_, _ = fmt.Fprintln(stdout, "Recent logs:")
		lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
		start := len(lines) - 5
		if start < 0 {
			start = 0
		}
		for _, line := range lines[start:] {
			_, _ = fmt.Fprintf(stdout, "  %s\n", line)
		}
	}
	return 0
}

func cmdTaskAdd(p Paths, args []string, stdout, stderr io.Writer) int {
	var name, command, prompt, project, convoID string
	var delay, interval, cronExpr, githubPR, githubIssue, watchFile, batteryBelow, webhookPort, webhookToken string
	convoID = os.Getenv("AGY_CONVERSATION_ID")
	wakeApp := false
	jsonOut := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--name":
			if i+1 < len(args) {
				i++
				name = args[i]
			}
		case "--command":
			if i+1 < len(args) {
				i++
				command = args[i]
			}
		case "--prompt":
			if i+1 < len(args) {
				i++
				prompt = args[i]
			}
		case "--project":
			if i+1 < len(args) {
				i++
				project = args[i]
			}
		case "--conversation-id":
			if i+1 < len(args) {
				i++
				convoID = args[i]
			}
		case "--delay":
			if i+1 < len(args) {
				i++
				delay = args[i]
			}
		case "--interval":
			if i+1 < len(args) {
				i++
				interval = args[i]
			}
		case "--cron":
			if i+1 < len(args) {
				i++
				cronExpr = args[i]
			}
		case "--github-pr":
			if i+1 < len(args) {
				i++
				githubPR = args[i]
			}
		case "--github-issue":
			if i+1 < len(args) {
				i++
				githubIssue = args[i]
			}
		case "--watch-file":
			if i+1 < len(args) {
				i++
				watchFile = args[i]
			}
		case "--battery-below":
			if i+1 < len(args) {
				i++
				batteryBelow = args[i]
			}
		case "--webhook-port":
			if i+1 < len(args) {
				i++
				webhookPort = args[i]
			}
		case "--webhook-token":
			if i+1 < len(args) {
				i++
				webhookToken = args[i]
			}
		case "--wake-app":
			wakeApp = true
		case "--json":
			jsonOut = true
		}
	}

	failAdd := func(msg string) int {
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"error\": %s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %s\n", msg)
		}
		return 1
	}
	parseIntervalOr := func(raw string, fallback uint64) (uint64, error) {
		if raw == "" {
			return fallback, nil
		}
		return ParseDuration(raw)
	}

	now := float64(time.Now().UnixNano()) / 1e9
	trig := make(map[string]any)
	switch {
	case delay != "":
		sec, err := ParseDuration(delay)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "delay"
		trig["run_at"] = now + float64(sec)
		trig["delay_sec"] = float64(sec)
	case interval != "" && githubPR == "" && githubIssue == "" && watchFile == "" && batteryBelow == "":
		sec, err := ParseDuration(interval)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "interval"
		trig["interval_sec"] = float64(sec)
		trig["last_run"] = now
	case cronExpr != "":
		expr := strings.TrimSpace(cronExpr)
		if err := ValidateCron(expr); err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "cron"
		trig["cron"] = expr
		trig["last_cron_min"] = float64(0)
	case githubPR != "":
		sec, err := parseIntervalOr(interval, 180)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "github_pr"
		trig["repo"] = githubPR
		trig["interval_sec"] = float64(sec)
	case githubIssue != "":
		sec, err := parseIntervalOr(interval, 180)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "github_issue"
		trig["repo"] = githubIssue
		trig["interval_sec"] = float64(sec)
	case watchFile != "":
		sec, err := parseIntervalOr(interval, 15)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "watch_file"
		trig["path"] = watchFile
		trig["interval_sec"] = float64(sec)
	case batteryBelow != "":
		lvl, err := strconv.ParseInt(batteryBelow, 10, 64)
		if err != nil {
			return failAdd("invalid --battery-below value: " + batteryBelow)
		}
		sec, err := parseIntervalOr(interval, 300)
		if err != nil {
			return failAdd(err.Error())
		}
		trig["type"] = "battery"
		trig["below_level"] = float64(lvl)
		trig["interval_sec"] = float64(sec)
	case webhookPort != "":
		port, err := strconv.Atoi(webhookPort)
		if err != nil || port <= 0 || port > 65535 {
			return failAdd("invalid --webhook-port value: " + webhookPort)
		}
		tok := webhookToken
		if tok == "" {
			tok = generateHexToken()
		}
		trig["type"] = "webhook"
		trig["port"] = float64(port)
		trig["token"] = tok
	default:
		msg := "Missing trigger. Provide --delay, --interval, --cron, --github-pr, --github-issue, --watch-file, --battery-below, or --webhook-port"
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"error\": %s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] error: %s\n", msg)
		}
		return 1
	}

	lock, err := acquireTasksLock(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	defer lock.Release()
	tasks, err := loadTasksLocked(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	baseID := fmt.Sprintf("task_%d", time.Now().UnixMilli()%1000000)
	taskID := baseID
	for suffix := 1; ; suffix++ {
		dup := false
		for _, t := range tasks {
			if strField(t, "id") == taskID {
				dup = true
				break
			}
		}
		if !dup {
			break
		}
		taskID = fmt.Sprintf("%s_%d", baseID, suffix)
	}
	if name == "" {
		name = taskID
	}
	newTask := map[string]any{
		"id":              taskID,
		"name":            name,
		"command":         command,
		"prompt":          prompt,
		"project":         project,
		"conversation_id": convoID,
		"wake_app":        wakeApp,
		"trigger":         trig,
		"enabled":         true,
		"created_at":      now,
	}
	tasks = append(tasks, newTask)
	if err := saveTasksLocked(p, tasks); err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	if jsonOut {
		out, _ := agycommon.MarshalPrettyJSON(map[string]any{"status": "success", "task": newTask})
		_, _ = fmt.Fprintln(stdout, out)
	} else {
		_, _ = fmt.Fprintf(stdout, "[agy-daemon] Task added: %s (ID: %s)\n", name, taskID)
		if strField(trig, "type") == "webhook" {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] POST http://127.0.0.1:%d/\n", int(floatField(trig, "port")))
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] Include header X-AGY-Token: %s\n", strField(trig, "token"))
		}
	}
	return 0
}

func cmdTaskList(p Paths, args []string, stdout, stderr io.Writer) int {
	jsonOut := false
	activeOnly := false
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		} else if a == "--active-only" {
			activeOnly = true
		}
	}
	lock, err := acquireTasksLock(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	defer lock.Release()
	tasks, err := loadTasksLocked(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	if activeOnly {
		filtered := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			if boolField(t, "enabled", true) {
				filtered = append(filtered, t)
			}
		}
		tasks = filtered
	}
	if jsonOut {
		out, _ := agycommon.MarshalPrettyJSON(tasks)
		_, _ = fmt.Fprintln(stdout, out)
		return 0
	}
	_, _ = fmt.Fprintf(stdout, "Total scheduled tasks: %d\n", len(tasks))
	for _, t := range tasks {
		st := "Disabled"
		if boolField(t, "enabled", false) {
			st = "Active"
		}
		lastSt := strField(t, "last_run_status")
		if lastSt == "" {
			lastSt = "never"
		}
		ttype := "unknown"
		if trig, ok := t["trigger"].(map[string]any); ok {
			if s := strField(trig, "type"); s != "" {
				ttype = s
			}
		}
		_, _ = fmt.Fprintf(stdout, "- [%s] %s | Status: %s | Last: %s\n", strField(t, "id"), strField(t, "name"), st, lastSt)
		_, _ = fmt.Fprintf(stdout, "  Trigger: %s\n", ttype)
		if c := strField(t, "command"); c != "" {
			_, _ = fmt.Fprintf(stdout, "  Command: %s\n", c)
		}
		if pr := strField(t, "prompt"); pr != "" {
			_, _ = fmt.Fprintf(stdout, "  AI Prompt: %s\n", pr)
		}
		if proj := strField(t, "project"); proj != "" {
			_, _ = fmt.Fprintf(stdout, "  Project: %s\n", proj)
		}
	}
	return 0
}

func cmdTaskModify(p Paths, args []string, mode string, stdout, stderr io.Writer) int {
	jsonOut := false
	target := ""
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		} else if target == "" && !strings.HasPrefix(a, "-") {
			target = a
		}
	}
	if target == "" {
		_, _ = fmt.Fprintln(stderr, "[agy-daemon] Missing task id or name")
		return 1
	}

	if mode == "run-now" {
		lock, err := acquireTasksLock(p)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
			return 1
		}
		tasks, err := loadTasksLocked(p)
		lock.Release()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
			return 1
		}
		for _, t := range tasks {
			if strField(t, "id") == target || strField(t, "name") == target {
				if !jsonOut {
					_, _ = fmt.Fprintf(stdout, "[agy-daemon] Triggering immediate run for task [%s]...\n", strField(t, "id"))
				}
				var mu sync.Mutex
				ok := executeTaskSync(p, t, &mu)
				if jsonOut {
					st := "failed"
					if ok {
						st = "completed"
					}
					_, _ = fmt.Fprintf(stdout, "{\"status\":%s,\"id\":%s}\n", agycommon.EscapeJSONString(st), agycommon.EscapeJSONString(strField(t, "id")))
				}
				return 0
			}
		}
		msg := "Task not found: " + target
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"status\":\"error\",\"message\":%s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] %s\n", msg)
		}
		return 0
	}

	lock, err := acquireTasksLock(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}
	defer lock.Release()
	tasks, err := loadTasksLocked(p)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
		return 1
	}

	if mode == "logs" {
		for _, t := range tasks {
			if strField(t, "id") == target || strField(t, "name") == target {
				lastSt := strField(t, "last_run_status")
				if lastSt == "" {
					lastSt = "none"
				}
				tsStr := "never"
				if ts := floatField(t, "last_run_ts"); ts > 0 {
					tsStr = FormatTimestamp(int64(ts))
				}
				outText := strField(t, "last_output")
				if outText == "" {
					outText = "(no output recorded)"
				}
				_, _ = fmt.Fprintf(stdout, "Task: %s [%s]\n", strField(t, "name"), strField(t, "id"))
				_, _ = fmt.Fprintf(stdout, "Last Status:   %s\n", lastSt)
				_, _ = fmt.Fprintf(stdout, "Last Duration: %ds\n", int64(floatField(t, "last_run_duration")))
				_, _ = fmt.Fprintf(stdout, "Last Run Time: %s\n", tsStr)
				_, _ = fmt.Fprintf(stdout, "Last Output:\n%s\n", outText)
				return 0
			}
		}
		msg := "Task not found: " + target
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"status\":\"error\",\"message\":%s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] %s\n", msg)
		}
		return 0
	}

	found := false
	if mode == "remove" {
		kept := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			if strField(t, "id") == target || strField(t, "name") == target {
				found = true
				continue
			}
			kept = append(kept, t)
		}
		tasks = kept
	} else {
		for _, t := range tasks {
			if strField(t, "id") == target || strField(t, "name") == target {
				found = true
				if mode == "pause" {
					t["enabled"] = false
				} else if mode == "resume" {
					t["enabled"] = true
					t["executed"] = false
				}
				break
			}
		}
	}
	if found {
		if err := saveTasksLocked(p, tasks); err != nil {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
			return 1
		}
		msg := fmt.Sprintf("Task %sd: %s", mode, target)
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"status\":\"success\",\"message\":%s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] %s\n", msg)
		}
	} else {
		msg := "Task not found: " + target
		if jsonOut {
			_, _ = fmt.Fprintf(stdout, "{\"status\":\"error\",\"message\":%s}\n", agycommon.EscapeJSONString(msg))
		} else {
			_, _ = fmt.Fprintf(stdout, "[agy-daemon] %s\n", msg)
		}
	}
	return 0
}

// Run executes the agy-daemon CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	p := ResolvePaths()
	if len(args) == 0 {
		printHelp(stdout)
		return 0
	}
	switch args[0] {
	case "--version", "-V":
		_, _ = fmt.Fprintf(stdout, "agy-daemon %s\n", Version)
		return 0
	case "--help", "-h", "help":
		printHelp(stdout)
		return 0
	case "--daemon-child":
		p.IsDaemonChild = true
		_ = os.MkdirAll(p.ConfigDir, 0o700)
		daemonLoop(p)
		return 0
	case "start":
		fg := false
		for _, a := range args[1:] {
			if a == "--foreground" || a == "-f" {
				fg = true
			}
		}
		return cmdStart(p, fg, stdout, stderr)
	case "stop":
		return cmdStop(p, stdout)
	case "restart":
		cmdStop(p, stdout)
		time.Sleep(100 * time.Millisecond)
		return cmdStart(p, false, stdout, stderr)
	case "status":
		return cmdStatus(p, stdout)
	case "add":
		return cmdTaskAdd(p, args[1:], stdout, stderr)
	case "list":
		return cmdTaskList(p, args[1:], stdout, stderr)
	case "remove":
		return cmdTaskModify(p, args[1:], "remove", stdout, stderr)
	case "clear":
		lock, err := acquireTasksLock(p)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
			return 1
		}
		err = saveTasksLocked(p, []map[string]any{})
		lock.Release()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "[agy-daemon] error: %v\n", err)
			return 1
		}
		jsonOut := false
		for _, a := range args[1:] {
			if a == "--json" {
				jsonOut = true
			}
		}
		if jsonOut {
			_, _ = fmt.Fprintln(stdout, `{"status":"cleared"}`)
		} else {
			_, _ = fmt.Fprintln(stdout, "[agy-daemon] All scheduled tasks cleared.")
		}
		return 0
	case "task":
		if len(args) < 2 {
			printHelp(stdout)
			return 0
		}
		rest := args[2:]
		switch args[1] {
		case "add":
			return cmdTaskAdd(p, rest, stdout, stderr)
		case "list":
			return cmdTaskList(p, rest, stdout, stderr)
		case "remove":
			return cmdTaskModify(p, rest, "remove", stdout, stderr)
		case "pause":
			return cmdTaskModify(p, rest, "pause", stdout, stderr)
		case "resume":
			return cmdTaskModify(p, rest, "resume", stdout, stderr)
		case "run-now":
			return cmdTaskModify(p, rest, "run-now", stdout, stderr)
		case "logs":
			return cmdTaskModify(p, rest, "logs", stdout, stderr)
		default:
			printHelp(stdout)
			return 0
		}
	default:
		printHelp(stdout)
		return 0
	}
}
