package envkit

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RunMain dispatches multi-call argv[0] invocations (agy-system, agy-logs,
// termux-clipboard-get, termux-clipboard-set) or agy-env subcommands.
func RunMain(argv0 string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(argv0)), ".exe")
	switch base {
	case "agy-system", "agy_system":
		return RunSystemCLI(args, stdin, stdout, stderr)
	case "agy-logs", "agy_logs":
		return RunLogsCLI(args, stdout, stderr)
	case "termux-clipboard-get":
		return RunClipboardGet(stdout, stderr)
	case "termux-clipboard-set":
		return RunClipboardSet(args, stdin, stderr)
	}

	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, `agy-env -- Paragrav Environment, Diagnostics, Gateway & Clipboard CLI

Usage:
  agy-env system [args...]     System Gateway controller (notify|open|wakelock|info|clipboard)
  agy-env logs [args...]       Execution & crash log inspector
  agy-env run <cmd...>         Execute audited shell command (logged to commands.jsonl)
  agy-env list [limit]         List recent audited command executions
  agy-env preflight [dir]      Run architecture/disk/write preflight diagnostics
  agy-env port-check <port>    Check loopback TCP port availability
  agy-env paths [app_id]       Print resolved environment paths JSON
  agy-env clip-get             Read Android clipboard via System Gateway
  agy-env clip-set [text...]   Write stdin or arguments to Android clipboard`)
		return 0
	}

	sub := args[0]
	rest := args[1:]
	switch sub {
	case "system":
		return RunSystemCLI(rest, stdin, stdout, stderr)
	case "logs":
		return RunLogsCLI(rest, stdout, stderr)
	case "clip-get", "clipboard-get":
		return RunClipboardGet(stdout, stderr)
	case "clip-set", "clipboard-set":
		return RunClipboardSet(rest, stdin, stderr)
	case "run":
		if len(rest) == 0 {
			fmt.Fprintln(stderr, "Usage: agy-env run <cmd...>")
			return 1
		}
		v := true
		rec := RunShellCommand(strings.Join(rest, " "), "", nil, 60, "user", &v, stdout)
		return rec.ExitCode
	case "list":
		limit := 20
		if len(rest) > 0 {
			if n, err := strconv.Atoi(rest[0]); err == nil && n > 0 {
				limit = n
			}
		}
		printRecentCommandsTable(ListRecentCommands(limit), stdout)
		return 0
	case "preflight":
		root := ""
		if len(rest) > 0 {
			root = rest[0]
		}
		res := RunPreflight(root, 250)
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Fprintln(stdout, string(b))
		if !res.OK {
			return 1
		}
		return 0
	case "port-check":
		if len(rest) == 0 {
			fmt.Fprintln(stderr, "Usage: agy-env port-check <port>")
			return 1
		}
		p, err := strconv.Atoi(rest[0])
		if err != nil || p < 0 || p > 65535 {
			fmt.Fprintf(stderr, "Invalid port: %s\n", rest[0])
			return 1
		}
		res := CheckPortAvailable(p, "127.0.0.1")
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Fprintln(stdout, string(b))
		if !res.Available {
			return 1
		}
		return 0
	case "paths":
		appID := ""
		if len(rest) > 0 {
			appID = rest[0]
		}
		paths, err := LoadPaths("", appID)
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		b, _ := json.MarshalIndent(paths, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	default:
		fmt.Fprintf(stderr, "agy-env: unknown subcommand %q (try: agy-env help)\n", sub)
		return 1
	}
}

const maxClipboardBytes = 10 * 1024 * 1024

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

func readFileTail(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxBytes {
		if _, err := f.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func printRecentCommandsTable(recent []CommandRecord, stdout io.Writer) {
	fmt.Fprintf(stdout, "%s=== Recent Command Executions (%d) ===%s\n", clrBlue, len(recent), clrReset)
	fmt.Fprintf(stdout, "%-10s %-9s %-4s %-6s %s\n", "TIME", "STATUS", "EXIT", "DUR", "COMMAND")
	fmt.Fprintln(stdout, strings.Repeat("-", 65))
	for _, r := range recent {
		tStr := "--:--:--"
		if r.Time > 0 {
			tStr = time.UnixMilli(r.Time).Format("15:04:05")
		}
		stCol := clrRed
		if r.Status == "SUCCESS" {
			stCol = clrGreen
		}
		cmd := truncateRunes(r.Cmd, 35)
		fmt.Fprintf(stdout, "%s%-10s%s %s%-9s%s %-4d %-6s %s\n",
			clrGray, tStr, clrReset, stCol, r.Status, clrReset, r.ExitCode, fmt.Sprintf("%dms", r.DurationMS), cmd)
	}
}

// ---------------------------------------------------------------------------
// agy-system CLI (1:1 port of modules/env/cli/agy_system.py)
// ---------------------------------------------------------------------------

func RunSystemCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	asJSON := false
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--json" {
			asJSON = true
			continue
		}
		if args[i] == "-h" || args[i] == "--help" {
			printSystemHelp(stdout)
			return 0
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		printSystemHelp(stdout)
		return 0
	}

	sub := rest[0]
	subArgs := rest[1:]
	switch sub {
	case "notify":
		return sysCmdNotify(subArgs, asJSON, stdout, stderr)
	case "open":
		if len(subArgs) == 0 {
			fmt.Fprintln(stderr, "Usage: agy-system open <url>")
			return 2
		}
		res := SendCommand("open_url", map[string]any{"url": subArgs[0]}, "", "")
		return emitSystemResult(res, asJSON, fmt.Sprintf("[OK] Opened URL: %s", subArgs[0]), "Failed to open URL", stdout, stderr)
	case "wakelock":
		return sysCmdWakelock(subArgs, asJSON, stdout, stderr)
	case "info":
		res := SendCommand("system_info", nil, "", "")
		if asJSON || !isOK(res) {
			printJSON(stdout, res)
			if isOK(res) {
				return 0
			}
			return 1
		}
		charging := ""
		if b, _ := res["charging"].(bool); b {
			charging = "(Charging)"
		}
		fmt.Fprintln(stdout, "=== Android System Info ===")
		fmt.Fprintf(stdout, "  Battery:      %v%% %s\n", valueOr(res["battery"], "?"), charging)
		fmt.Fprintf(stdout, "  Network:      %v\n", valueOr(res["network"], "unknown"))
		fmt.Fprintf(stdout, "  Storage Free: %v MB\n", valueOr(res["storage_free_mb"], "?"))
		fmt.Fprintf(stdout, "  Memory Free:  %v MB\n", valueOr(res["memory_free_mb"], "?"))
		return 0
	case "clipboard":
		return sysCmdClipboard(subArgs, asJSON, stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "Unknown command: %s\n", sub)
		return 2
	}
}

func printSystemHelp(w io.Writer) {
	fmt.Fprintln(w, `Paragrav System Gateway Controller

Usage: agy-system [--json] <command> [options]

Commands:
  notify [post|cancel] [-t|--title] [-m|--message] [--tag] [--id] [--progress] [--ongoing] [--channel]
  open <url>
  wakelock <on|off> [--tag]
  info
  clipboard <get|set> [text]`)
}

func sysCmdNotify(args []string, asJSON bool, stdout, stderr io.Writer) int {
	action := "post"
	title := "Paragrav"
	message := ""
	tag := "agy_task"
	id := 1001
	channel := "agy_tasks"
	ongoing := false
	var progress *int

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "post", "cancel":
			action = a
		case "-t", "--title":
			if i+1 < len(args) {
				i++
				title = args[i]
			}
		case "-m", "--message":
			if i+1 < len(args) {
				i++
				message = args[i]
			}
		case "--tag":
			if i+1 < len(args) {
				i++
				tag = args[i]
			}
		case "--id":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil {
					id = n
				}
			}
		case "--progress":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil {
					progress = &n
				}
			}
		case "--ongoing":
			ongoing = true
		case "--channel":
			if i+1 < len(args) {
				i++
				channel = args[i]
			}
		case "--json":
			asJSON = true
		}
	}

	var res map[string]any
	if action == "cancel" {
		res = SendCommand("notify", map[string]any{"action": "cancel", "tag": tag, "id": id}, "", "")
	} else {
		payload := map[string]any{
			"action":  "post",
			"title":   title,
			"message": message,
			"tag":     tag,
			"channel": channel,
		}
		if progress != nil {
			payload["progress"] = *progress
		}
		if ongoing {
			payload["ongoing"] = true
		}
		res = SendCommand("notify", payload, "", "")
	}
	return emitSystemResult(res, asJSON, fmt.Sprintf("[OK] Notification %sed (tag=%s)", action, tag), "Notification failed", stdout, stderr)
}

func sysCmdWakelock(args []string, asJSON bool, stdout, stderr io.Writer) int {
	state := ""
	tag := "agy_cli"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "on", "off":
			state = args[i]
		case "--tag":
			if i+1 < len(args) {
				i++
				tag = args[i]
			}
		case "--json":
			asJSON = true
		}
	}
	if state == "" {
		fmt.Fprintln(stderr, "Usage: agy-system wakelock <on|off> [--tag <tag>]")
		return 2
	}
	action := "release"
	if state == "on" {
		action = "acquire"
	}
	res := SendCommand("wakelock", map[string]any{"action": action, "tag": tag}, "", "")
	return emitSystemResult(res, asJSON, fmt.Sprintf("[OK] Wakelock %sd (tag=%s)", action, tag), "Wakelock error", stdout, stderr)
}

func sysCmdClipboard(args []string, asJSON bool, stdin io.Reader, stdout, stderr io.Writer) int {
	action := ""
	text := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--json" {
			asJSON = true
			continue
		}
		if action == "" {
			action = args[i]
		} else if text == "" {
			text = args[i]
		}
	}
	if action != "get" && action != "set" {
		fmt.Fprintln(stderr, "Usage: agy-system clipboard <get|set> [text]")
		return 2
	}
	if action == "set" {
		if text == "" && stdin != nil {
			raw, _ := io.ReadAll(io.LimitReader(stdin, maxClipboardBytes))
			text = string(raw)
		}
		res := SendCommand("clipboard", map[string]any{"action": "set", "text": text}, "", "")
		return emitSystemResult(res, asJSON, fmt.Sprintf("[OK] Copied %d characters to clipboard.", len([]rune(text))), "Clipboard set failed", stdout, stderr)
	}
	res := SendCommand("clipboard", map[string]any{"action": "get"}, "", "")
	if asJSON {
		printJSON(stdout, res)
		if isOK(res) {
			return 0
		}
		return 1
	}
	if isOK(res) {
		fmt.Fprintln(stdout, stringVal(res["text"]))
		return 0
	}
	fmt.Fprintf(stderr, "[ERROR] Clipboard get failed: %v\n", valueOr(res["error"], "unknown error"))
	return 1
}

func emitSystemResult(res map[string]any, asJSON bool, okMsg, errPrefix string, stdout, stderr io.Writer) int {
	if asJSON {
		printJSON(stdout, res)
		if isOK(res) {
			return 0
		}
		return 1
	}
	if isOK(res) {
		fmt.Fprintln(stdout, okMsg)
		return 0
	}
	fmt.Fprintf(stderr, "[ERROR] %s: %v\n", errPrefix, valueOr(res["error"], "unknown error"))
	return 1
}

func isOK(m map[string]any) bool {
	if m == nil {
		return false
	}
	b, _ := m["ok"].(bool)
	return b
}

func valueOr(v any, def string) any {
	if v == nil {
		return def
	}
	return v
}

func stringVal(v any) string {
	s, _ := v.(string)
	return s
}

func int64Val(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	default:
		return 0
	}
}

func printJSON(w io.Writer, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Fprintln(w, string(b))
}

// ---------------------------------------------------------------------------
// agy-logs CLI (1:1 port of modules/env/cli/agy_logs.py)
// ---------------------------------------------------------------------------

func RunLogsCLI(args []string, stdout, stderr io.Writer) int {
	tail := 30
	channel := ""
	level := ""
	showCmds := false
	cmdID := ""
	showCrashFlag := false
	asJSON := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Fprintln(stdout, `Paragrav Execution Log Inspector

Usage: agy-logs [options]

Options:
  --tail, -n <N>       Number of recent log entries to show (default: 30)
  --channel <name>     Filter by channel (e.g. core, supervisor, gateway)
  --level <LEVEL>      Filter by severity level (DEBUG|INFO|WARN|ERROR)
  --commands, -c       Display recent command executions and responses
  --cmd-id <ID>        Display full details and responses for a specific command ID
  --crash              Display details of the most recent crash
  --json               Output in raw JSON format`)
			return 0
		case "--tail", "-n":
			if i+1 < len(args) {
				i++
				if n, err := strconv.Atoi(args[i]); err == nil && n > 0 {
					tail = n
				}
			}
		case "--channel":
			if i+1 < len(args) {
				i++
				channel = args[i]
			}
		case "--level":
			if i+1 < len(args) {
				i++
				level = strings.ToUpper(args[i])
			}
		case "--commands", "-c":
			showCmds = true
		case "--cmd-id":
			if i+1 < len(args) {
				i++
				cmdID = args[i]
			}
		case "--crash":
			showCrashFlag = true
		case "--json":
			asJSON = true
		}
	}

	gwBase := strings.TrimRight(ResolveGatewayURL(), "/")
	if showCmds {
		showLogsCommands(gwBase, tail, asJSON, stdout)
		return 0
	}
	if cmdID != "" {
		showCommandDetail(cmdID, asJSON, stdout, stderr)
		return 0
	}
	if showCrashFlag {
		showCrashReport(gwBase, asJSON, stdout)
		return 0
	}

	var entries []map[string]any
	if data := FetchFromGateway(gwBase + "/logs"); data != nil {
		if arr, ok := data["logs"].([]any); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]any); ok {
					entries = append(entries, m)
				}
			}
		}
	}
	if entries == nil {
		entries = readCoreLogFallback(tail)
	}

	var filtered []map[string]any
	for _, e := range entries {
		if channel != "" && !strings.EqualFold(stringVal(e["channel"]), channel) {
			continue
		}
		if level != "" && stringVal(e["level"]) != level {
			continue
		}
		filtered = append(filtered, e)
	}
	if len(filtered) > tail {
		filtered = filtered[len(filtered)-tail:]
	}
	if filtered == nil {
		filtered = []map[string]any{}
	}

	if asJSON {
		printJSON(stdout, filtered)
		return 0
	}
	if len(filtered) == 0 {
		fmt.Fprintln(stdout, "[INFO] No log entries available.")
		return 0
	}
	for _, e := range filtered {
		fmt.Fprintln(stdout, formatLogEntry(e))
	}
	return 0
}

func readCoreLogFallback(maxLines int) []map[string]any {
	var candidates []string
	if h := os.Getenv("HOME"); h != "" {
		candidates = append(candidates,
			filepath.Join(h, "logs", "core.log"),
			filepath.Join(h, ".gemini", "logs", "core.log"),
		)
	}
	if paths, err := LoadPaths("", ""); err == nil && paths["app_root"] != "" {
		candidates = append(candidates, filepath.Join(paths["app_root"], "logs", "core.log"))
	}
	candidates = append(candidates,
		"/data/user/0/com.paragrav.dev/files/logs/core.log",
		"/data/user/0/com.paragrav/files/logs/core.log",
		"/data/user/0/com.paragrav/files/standalone_runtime/core_output.log",
	)
	for _, p := range candidates {
		data, err := readFileTail(p, 1024*1024)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
		}
		out := make([]map[string]any, 0, len(lines))
		for _, l := range lines {
			out = append(out, map[string]any{
				"time":    int64(0),
				"channel": "file",
				"level":   "INFO",
				"msg":     strings.TrimRight(l, "\r"),
			})
		}
		return out
	}
	return []map[string]any{}
}

func formatLogEntry(entry map[string]any) string {
	ts := int64Val(entry["time"])
	timeStr := "--:--:--"
	if ts > 0 {
		timeStr = time.UnixMilli(ts).Format("15:04:05")
	}
	lvl := stringVal(entry["level"])
	if lvl == "" {
		lvl = "INFO"
	}
	ch := strings.ToUpper(stringVal(entry["channel"]))
	if ch == "" {
		ch = "CORE"
	}
	msg := stringVal(entry["msg"])
	col := clrReset
	switch lvl {
	case "ERROR":
		col = clrRed
	case "WARN":
		col = clrYellow
	case "DEBUG":
		col = clrGray
	}
	return fmt.Sprintf("%s[%s]%s %s[%-5s]%s %s[%s]%s %s", clrGray, timeStr, clrReset, col, lvl, clrReset, clrBlue, ch, clrReset, msg)
}

func showCrashReport(gwBase string, asJSON bool, stdout io.Writer) {
	var crash map[string]any
	if data := FetchFromGateway(gwBase + "/crash"); data != nil {
		if m, ok := data["crash"].(map[string]any); ok {
			crash = m
		}
	}
	if crash == nil {
		for _, dir := range candidateLogDirs() {
			cdir := filepath.Join(dir, "crashes")
			entries, err := os.ReadDir(cdir)
			if err != nil || len(entries) == 0 {
				continue
			}
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				if !e.IsDir() {
					names = append(names, e.Name())
				}
			}
			sort.Sort(sort.Reverse(sort.StringSlice(names)))
			if len(names) > 0 {
				if raw, err := os.ReadFile(filepath.Join(cdir, names[0])); err == nil {
					var m map[string]any
					if json.Unmarshal(raw, &m) == nil {
						crash = m
						break
					}
				}
			}
		}
	}
	if crash == nil {
		fmt.Fprintln(stdout, "[OK] No crash reports recorded. Runtime is healthy!")
		return
	}
	if asJSON {
		printJSON(stdout, crash)
		return
	}
	ts := int64Val(crash["timestamp"])
	tStr := "unknown"
	if ts > 0 {
		tStr = time.UnixMilli(ts).Format("2006-01-02 15:04:05")
	}
	fmt.Fprintf(stdout, "\n%s=== CRASH REPORT (%s) ===%s\n", clrRed, tStr, clrReset)
	fmt.Fprintf(stdout, "  Exit Code:    %v\n", valueOr(crash["exit_code"], "?"))
	fmt.Fprintf(stdout, "  Uptime:       %.1fs\n", float64(int64Val(crash["uptime_ms"]))/1000.0)
	fmt.Fprintf(stdout, "  Error:        %v\n", valueOr(crash["error"], "none"))
	if mem, ok := crash["memory"].(map[string]any); ok && len(mem) > 0 {
		fmt.Fprintf(stdout, "  Memory:       Free=%vMB / Total=%vMB / Max=%vMB\n", mem["free_mb"], mem["total_mb"], mem["max_mb"])
	}
	if tailArr, ok := crash["log_tail"].([]any); ok && len(tailArr) > 0 {
		fmt.Fprintf(stdout, "\n%s--- Last Log Output Leading to Crash ---%s\n", clrYellow, clrReset)
		for _, l := range tailArr {
			fmt.Fprintf(stdout, "  %v\n", l)
		}
	}
	fmt.Fprintf(stdout, "%s=====================================%s\n\n", clrRed, clrReset)
}

func showLogsCommands(gwBase string, limit int, asJSON bool, stdout io.Writer) {
	var cmds []map[string]any
	if data := FetchFromGateway(fmt.Sprintf("%s/commands?limit=%d", gwBase, limit)); data != nil {
		if arr, ok := data["commands"].([]any); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]any); ok {
					cmds = append(cmds, m)
				}
			}
		}
	}
	if len(cmds) == 0 {
		for _, r := range ListRecentCommands(limit) {
			cmds = append(cmds, map[string]any{
				"id":          r.ID,
				"time":        float64(r.Time),
				"cmd":         r.Cmd,
				"cwd":         r.Cwd,
				"exit_code":   float64(r.ExitCode),
				"duration_ms": float64(r.DurationMS),
				"status":      r.Status,
				"source":      r.Source,
				"stdout":      r.Stdout,
				"stderr":      r.Stderr,
			})
		}
	}
	if cmds == nil {
		cmds = []map[string]any{}
	}
	if asJSON {
		printJSON(stdout, cmds)
		return
	}
	if len(cmds) == 0 {
		fmt.Fprintln(stdout, "[INFO] No command execution history recorded.")
		return
	}
	fmt.Fprintf(stdout, "\n%s=== Command Execution Audit & Responses (%d) ===%s\n", clrBlue, len(cmds), clrReset)
	fmt.Fprintf(stdout, "%-8s %-9s %-4s %-6s %-15s %s\n", "TIME", "STATUS", "EXIT", "DUR", "ID", "COMMAND")
	fmt.Fprintln(stdout, strings.Repeat("-", 75))
	for _, c := range cmds {
		ts := int64Val(c["time"])
		tStr := "--:--:--"
		if ts > 0 {
			tStr = time.UnixMilli(ts).Format("15:04:05")
		}
		st := stringVal(c["status"])
		stCol := clrRed
		if st == "SUCCESS" {
			stCol = clrGreen
		}
		cmd := truncateRunes(stringVal(c["cmd"]), 30)
		fmt.Fprintf(stdout, "%s%-8s%s %s%-9s%s %-4v %-6s %s%-15s%s %s\n",
			clrGray, tStr, clrReset, stCol, st, clrReset,
			valueOr(c["exit_code"], "?"), fmt.Sprintf("%dms", int64Val(c["duration_ms"])),
			clrCyan, stringVal(c["id"]), clrReset, cmd)
	}
	fmt.Fprintf(stdout, "%sTip: Use 'agy-logs --cmd-id <ID>' to view complete output/stderr.%s\n\n", clrGray, clrReset)
}

func showCommandDetail(cmdID string, asJSON bool, stdout, stderr io.Writer) {
	var record map[string]any
	for _, dir := range candidateLogDirs() {
		if rec, ok := findCommandRecord(dir, cmdID); ok {
			record = map[string]any{
				"id":          rec.ID,
				"time":        float64(rec.Time),
				"cmd":         rec.Cmd,
				"cwd":         rec.Cwd,
				"exit_code":   float64(rec.ExitCode),
				"duration_ms": float64(rec.DurationMS),
				"status":      rec.Status,
				"source":      rec.Source,
				"stdout":      rec.Stdout,
				"stderr":      rec.Stderr,
			}
			break
		}
	}
	if record == nil {
		fmt.Fprintf(stderr, "[ERROR] Command with ID '%s' not found.\n", cmdID)
		return
	}
	if asJSON {
		printJSON(stdout, record)
		return
	}
	ts := int64Val(record["time"])
	tStr := "unknown"
	if ts > 0 {
		tStr = time.UnixMilli(ts).Format("2006-01-02 15:04:05")
	}
	st := stringVal(record["status"])
	stCol := clrRed
	if st == "SUCCESS" {
		stCol = clrGreen
	}
	fmt.Fprintf(stdout, "\n%s=== COMMAND DETAILS [%s] ===%s\n", clrCyan, stringVal(record["id"]), clrReset)
	fmt.Fprintf(stdout, "  Time:        %s\n", tStr)
	fmt.Fprintf(stdout, "  Status:      %s%s%s (Exit code: %v)\n", stCol, st, clrReset, record["exit_code"])
	fmt.Fprintf(stdout, "  Duration:    %dms\n", int64Val(record["duration_ms"]))
	fmt.Fprintf(stdout, "  Source:      %v\n", record["source"])
	fmt.Fprintf(stdout, "  Directory:   %v\n", record["cwd"])
	fmt.Fprintf(stdout, "  Command:     %s$%s %s\n", clrYellow, clrReset, stringVal(record["cmd"]))
	if s := strings.TrimSpace(stringVal(record["stdout"])); s != "" {
		fmt.Fprintf(stdout, "\n%s--- STDOUT (%d lines) ---%s\n%s\n", clrGreen, len(strings.Split(s, "\n")), clrReset, s)
	}
	if s := strings.TrimSpace(stringVal(record["stderr"])); s != "" {
		fmt.Fprintf(stdout, "\n%s--- STDERR (%d lines) ---%s\n%s\n", clrRed, len(strings.Split(s, "\n")), clrReset, s)
	}
	fmt.Fprintf(stdout, "%s==========================================%s\n\n", clrCyan, clrReset)
}

// ---------------------------------------------------------------------------
// Native Go termux-clipboard-get & termux-clipboard-set
// (replaces env/overlay/bin/termux-clipboard-{get,set} sh+python+awk+curl shims)
// ---------------------------------------------------------------------------

func resolveClipboardGateway() (port int, token string, err error) {
	agyHome := os.Getenv("HOME")
	if agyHome == "" {
		if prefix := os.Getenv("PREFIX"); prefix != "" {
			agyHome = filepath.Dir(prefix)
		}
	}
	var dirs []string
	if agyHome != "" {
		dirs = append(dirs, filepath.Join(agyHome, "logs"))
	}
	dirs = append(dirs, candidateLogDirs()...)

	port = 45260
	if os.Getenv("DEV_MODE") == "1" ||
		os.Getenv("AGY_APPLICATION_ID") == "com.paragrav.dev" ||
		strings.Contains(agyHome, "com.paragrav.dev") {
		port = 45261
	}
	for _, logsDir := range dirs {
		if rawPort, rerr := os.ReadFile(filepath.Join(logsDir, "gateway.port")); rerr == nil {
			digits := strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return r
				}
				return -1
			}, string(rawPort))
			if len(digits) > 5 {
				digits = digits[:5]
			}
			if p, perr := strconv.Atoi(digits); perr == nil && p >= 1 && p <= 65535 {
				port = p
				break
			}
		}
	}

	token = ResolveGatewayToken(dirs)
	if token == "" {
		return 0, "", fmt.Errorf("AGY gateway token not available")
	}
	return port, token, nil
}

func singleLineErr(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

// RunClipboardGet implements termux-clipboard-get via direct loopback SystemGatewayServer HTTP POST.
func RunClipboardGet(stdout, stderr io.Writer) int {
	port, token, err := resolveClipboardGateway()
	if err != nil {
		fmt.Fprintf(stderr, "termux-clipboard-get: %s\n", singleLineErr(err))
		return 1
	}
	body, _ := json.Marshal(map[string]any{
		"command": "clipboard",
		"payload": map[string]any{"action": "get"},
	})
	resp, err := postGatewayJSON(fmt.Sprintf("http://127.0.0.1:%d/gateway", port), body, token, 3*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "termux-clipboard-get: %s\n", singleLineErr(err))
		return 1
	}
	if !isOK(resp) {
		return 1
	}
	if text, ok := resp["text"].(string); ok {
		_, _ = io.WriteString(stdout, text)
	}
	return 0
}

// RunClipboardSet implements termux-clipboard-set via direct loopback SystemGatewayServer HTTP POST.
func RunClipboardSet(args []string, stdin io.Reader, stderr io.Writer) int {
	port, token, err := resolveClipboardGateway()
	if err != nil {
		fmt.Fprintf(stderr, "termux-clipboard-set: %s\n", singleLineErr(err))
		return 1
	}

	var text string
	if len(args) > 0 {
		clean := make([]string, len(args))
		for i, a := range args {
			clean[i] = string([]rune(a))
		}
		text = strings.Join(clean, " ")
	} else if stdin != nil {
		raw, rerr := io.ReadAll(io.LimitReader(stdin, maxClipboardBytes))
		if rerr != nil {
			fmt.Fprintf(stderr, "termux-clipboard-set: %s\n", singleLineErr(rerr))
			return 1
		}
		text = string([]rune(string(raw)))
	}

	body, _ := json.Marshal(map[string]any{
		"command": "clipboard",
		"payload": map[string]any{"action": "set", "text": text},
	})
	resp, err := postGatewayJSON(fmt.Sprintf("http://127.0.0.1:%d/gateway", port), body, token, 3*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "termux-clipboard-set: %s\n", singleLineErr(err))
		return 1
	}
	if isOK(resp) {
		return 0
	}
	return 1
}
