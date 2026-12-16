package envkit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	clrReset  = "\033[0m"
	clrRed    = "\033[31m"
	clrGreen  = "\033[32m"
	clrYellow = "\033[33m"
	clrBlue   = "\033[34m"
	clrCyan   = "\033[36m"
	clrGray   = "\033[90m"
)

// CommandRecord is the persistent JSONL audit record for executed commands.
type CommandRecord struct {
	ID         string `json:"id"`
	Time       int64  `json:"time"`
	Cmd        string `json:"cmd"`
	Cwd        string `json:"cwd"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Status     string `json:"status"`
	Source     string `json:"source"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

func resolveLogDir() string {
	if h := os.Getenv("HOME"); h != "" {
		if info, err := os.Stat(h); err == nil && info.IsDir() {
			return filepath.Join(h, "logs")
		}
	}
	if paths, err := LoadPaths("", ""); err == nil && paths["app_root"] != "" {
		return filepath.Join(paths["app_root"], "logs")
	}
	return "/data/user/0/com.paragrav/files/logs"
}

func commandsLogFile() string {
	return filepath.Join(resolveLogDir(), "commands.jsonl")
}

func randomHex4() string {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// RunShellCommand executes a shell command with timeout, captures output, and records it to commands.jsonl.
func RunShellCommand(cmdStr, cwd string, extraEnv map[string]string, timeoutSec int, source string, verbose *bool, stdout io.Writer) CommandRecord {
	if stdout == nil {
		stdout = os.Stdout
	}
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	if source == "" {
		source = "user"
	}
	isVerbose := false
	if verbose != nil {
		isVerbose = *verbose
	} else {
		isVerbose = os.Getenv("AGY_VERBOSE") == "1" || os.Getenv("DEV_MODE") == "1"
	}

	start := time.Now()
	cmdID := fmt.Sprintf("cmd_%d_%s", start.Unix(), randomHex4())
	isoTime := start.Format("2006-01-02 15:04:05")

	if isVerbose {
		fmt.Fprintf(stdout, "\n%s┌── [COMMAND #%s] [%s] [source: %s]%s\n", clrCyan, cmdID, isoTime, source, clrReset)
		fmt.Fprintf(stdout, "%s│%s $ %s\n", clrCyan, clrReset, cmdStr)
		if cwd != "" {
			fmt.Fprintf(stdout, "%s│%s cwd: %s\n", clrCyan, clrReset, cwd)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.CommandContext(ctx, "cmd", "/C", cmdStr)
	} else {
		sh := "/system/bin/sh"
		if _, err := os.Stat(sh); err != nil {
			sh = "sh"
		}
		c = exec.CommandContext(ctx, sh, "-c", cmdStr)
	}
	if cwd != "" {
		c.Dir = cwd
	}
	if len(extraEnv) > 0 {
		env := os.Environ()
		for k, v := range extraEnv {
			env = append(env, k+"="+v)
		}
		c.Env = env
	}

	var outBuf, errBuf bytes.Buffer
	c.Stdout = &outBuf
	c.Stderr = &errBuf

	err := c.Run()
	exitCode := 0
	status := "SUCCESS"
	stdoutStr := outBuf.String()
	stderrStr := errBuf.String()

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		status = "TIMEOUT"
		stderrStr = fmt.Sprintf("Command timed out after %d seconds", timeoutSec)
		exitCode = 124
	} else if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
			status = "FAILED"
		} else {
			exitCode = 1
			status = "ERROR"
			stderrStr = err.Error()
		}
	}

	durMS := time.Since(start).Milliseconds()
	effCwd := cwd
	if effCwd == "" {
		effCwd, _ = os.Getwd()
	}

	rec := CommandRecord{
		ID:         cmdID,
		Time:       start.UnixMilli(),
		Cmd:        cmdStr,
		Cwd:        effCwd,
		ExitCode:   exitCode,
		DurationMS: durMS,
		Status:     status,
		Source:     source,
		Stdout:     strings.TrimSpace(stdoutStr),
		Stderr:     strings.TrimSpace(stderrStr),
	}

	logDir := resolveLogDir()
	if err := os.MkdirAll(logDir, 0o755); err == nil {
		if line, err := json.Marshal(rec); err == nil {
			if f, err := os.OpenFile(filepath.Join(logDir, "commands.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				_, _ = f.Write(append(line, '\n'))
				_ = f.Close()
			}
		}
	}

	if isVerbose {
		statCol := clrRed
		if status == "SUCCESS" {
			statCol = clrGreen
		}
		fmt.Fprintf(stdout, "%s├──%s Status: %s%s%s | Exit: %d | Duration: %dms\n", clrCyan, clrReset, statCol, status, clrReset, exitCode, durMS)
		if rec.Stdout != "" {
			lines := strings.Split(rec.Stdout, "\n")
			fmt.Fprintf(stdout, "%s├──%s Output (%d lines):\n", clrCyan, clrReset, len(lines))
			limit := len(lines)
			if limit > 20 {
				limit = 20
			}
			for _, l := range lines[:limit] {
				fmt.Fprintf(stdout, "%s│%s   %s\n", clrCyan, clrReset, l)
			}
			if len(lines) > 20 {
				fmt.Fprintf(stdout, "%s│%s   ... (+%d more lines)\n", clrCyan, clrReset, len(lines)-20)
			}
		}
		if rec.Stderr != "" {
			lines := strings.Split(rec.Stderr, "\n")
			fmt.Fprintf(stdout, "%s├──%s %sStderr:%s\n", clrCyan, clrReset, clrRed, clrReset)
			limit := len(lines)
			if limit > 10 {
				limit = 10
			}
			for _, l := range lines[:limit] {
				fmt.Fprintf(stdout, "%s│%s   %s%s%s\n", clrCyan, clrReset, clrRed, l, clrReset)
			}
		}
		fmt.Fprintf(stdout, "%s└──%s\n\n", clrCyan, clrReset)
	}

	return rec
}

// ListRecentCommands loads the last `limit` records from commands.jsonl.
func ListRecentCommands(limit int) []CommandRecord {
	if limit <= 0 {
		limit = 20
	}
	f, err := os.Open(commandsLogFile())
	if err != nil {
		return nil
	}
	defer f.Close()

	var all []CommandRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec CommandRecord
		if err := json.Unmarshal([]byte(line), &rec); err == nil {
			all = append(all, rec)
		}
	}
	if len(all) > limit {
		return all[len(all)-limit:]
	}
	return all
}
