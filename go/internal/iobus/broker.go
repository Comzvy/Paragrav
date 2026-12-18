package iobus

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// HandlerFunc handles an event in-memory.
type HandlerFunc func(env *Envelope)

type namedHandler struct {
	name string
	fn   HandlerFunc
}

// EventBroker routes validated events to in-memory handlers, built-in Go outputs, and custom scripts.
type EventBroker struct {
	mu              sync.RWMutex
	Router          *SubscriberRouter
	OutputsDir      string
	DispatchTimeout time.Duration
	UseBuiltins     bool
	LogPath         string
	Stdout          io.Writer
	Stderr          io.Writer
	handlers        map[string][]namedHandler
}

// NewEventBroker constructs a broker with default routes and 5s dispatch timeout.
func NewEventBroker(routesPath, outputsDir string, dispatchTimeout time.Duration) *EventBroker {
	if dispatchTimeout <= 0 {
		dispatchTimeout = 5 * time.Second
	}
	useDefaults := routesPath == ""
	return &EventBroker{
		Router:          NewSubscriberRouter(routesPath, useDefaults),
		OutputsDir:      outputsDir,
		DispatchTimeout: dispatchTimeout,
		UseBuiltins:     outputsDir == "",
		Stdout:          os.Stdout,
		Stderr:          os.Stderr,
		handlers:        make(map[string][]namedHandler),
	}
}

// RegisterHandler attaches an in-memory callback for events matching pattern.
func (b *EventBroker) RegisterHandler(pattern, name string, fn HandlerFunc) {
	if fn == nil {
		return
	}
	if name == "" {
		name = "handler"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[pattern] = append(b.handlers[pattern], namedHandler{name: name, fn: fn})
}

// Publish validates and dispatches an event envelope, returning the list of targets reached.
func (b *EventBroker) Publish(env *Envelope, timeoutOverride time.Duration) ([]string, error) {
	if err := ValidateEvent(env); err != nil {
		return nil, err
	}
	effTimeout := b.DispatchTimeout
	if timeoutOverride > 0 {
		effTimeout = timeoutOverride
	}

	var dispatched []string

	// 1. In-memory handlers
	b.mu.RLock()
	var matched []namedHandler
	for pat, list := range b.handlers {
		if WildcardMatch(pat, env.Event) {
			matched = append(matched, list...)
		}
	}
	b.mu.RUnlock()

	for _, h := range matched {
		func() {
			defer func() {
				if r := recover(); r != nil && b.Stderr != nil {
					fmt.Fprintf(b.Stderr, "[EventBroker] Panic in handler %s: %v\n", h.name, r)
				}
			}()
			h.fn(env)
			dispatched = append(dispatched, "handler:"+h.name)
		}()
	}

	// 2. Routed output destinations
	rawJSON, err := SerializeEvent(env)
	if err != nil {
		return dispatched, err
	}
	var destinations []string
	if b.Router != nil {
		destinations = b.Router.GetDestinations(env.Event)
	}
	var absOut, realOut string
	if b.OutputsDir != "" {
		if a, aErr := filepath.Abs(b.OutputsDir); aErr == nil {
			absOut = a
			if r, rErr := filepath.EvalSymlinks(a); rErr == nil {
				realOut = r
			}
		}
	}
	for _, dest := range destinations {
		// External script in OutputsDir takes priority when present (strictly confined inside OutputsDir,
		// including after symlink resolution).
		if absOut != "" && !strings.ContainsRune(dest, 0) {
			scriptPath := filepath.Join(absOut, dest)
			if absScript, sErr := filepath.Abs(scriptPath); sErr == nil && isStrictlyInsideDir(absOut, absScript) {
				if info, err := os.Stat(absScript); err == nil && !info.IsDir() {
					if realOut != "" {
						if realScript, rErr := filepath.EvalSymlinks(absScript); rErr == nil && isStrictlyInsideDir(realOut, realScript) {
							if b.dispatchScript(realScript, dest, rawJSON, effTimeout) {
								dispatched = append(dispatched, dest)
							}
							continue
						}
					}
				}
			}
		}

		// Native built-in Go sinks (zero subprocess overhead for file_sink)
		if b.UseBuiltins {
			switch dest {
			case "file_sink.py", "file_sink":
				if err := AppendEventToFileSink(rawJSON, b.LogPath); err == nil {
					dispatched = append(dispatched, dest)
				}
			case "notify_tray.sh", "notify_tray":
				notifyTrayWithTimeout(env, b.Stdout, effTimeout)
				dispatched = append(dispatched, dest)
			case "broadcast_emitter.sh", "broadcast_emitter":
				broadcastOpenURLWithTimeout(env, effTimeout)
				dispatched = append(dispatched, dest)
			}
		}
	}
	return dispatched, nil
}

func isStrictlyInsideDir(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (b *EventBroker) dispatchScript(scriptPath, destName, rawJSON string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	switch {
	case strings.HasSuffix(scriptPath, ".sh"):
		shBin := "bash"
		if runtime.GOOS != "windows" {
			if _, err := os.Stat("/system/bin/sh"); err == nil {
				shBin = "/system/bin/sh"
			}
		}
		cmd = exec.CommandContext(ctx, shBin, scriptPath)
	case strings.HasSuffix(scriptPath, ".py"):
		pyBin := "python3"
		if _, err := exec.LookPath(pyBin); err != nil {
			pyBin = "python"
		}
		cmd = exec.CommandContext(ctx, pyBin, scriptPath)
	default:
		cmd = exec.CommandContext(ctx, scriptPath)
	}

	cmd.Stdin = strings.NewReader(rawJSON + "\n")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 500 * time.Millisecond

	if err := cmd.Start(); err != nil {
		if b.Stderr != nil {
			fmt.Fprintf(b.Stderr, "[EventBroker] Error dispatching to %s: %v\n", destName, err)
		}
		return false
	}

	err := cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		if b.Stderr != nil {
			fmt.Fprintf(b.Stderr, "[EventBroker] Timeout dispatching to %s\n", destName)
		}
		return false
	}
	if err != nil {
		if b.Stderr != nil {
			fmt.Fprintf(b.Stderr, "[EventBroker] Error dispatching to %s: %v\n", destName, err)
		}
		return false
	}
	return true
}
