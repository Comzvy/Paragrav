package iobus

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

// Run executes the agy-bus CLI.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, `agy-bus -- Paragrav I/O Event Bus & Stream Interceptor

Usage:
  agy-bus split                       Tee stdin->stdout while intercepting URL/task/error events
  agy-bus fifo-listen <fifo_path>     Listen on named FIFO pipe (auto-redirects FUSE /storage paths)
  agy-bus fifo-write <fifo_path> <json>  Non-blocking write to FIFO pipe
  agy-bus publish <event> [source] [json_data]  Publish one event envelope to the bus
  agy-bus sink [log_path]             Append stdin JSONL lines to file sink
  agy-bus notify-tray                 Read one event envelope from stdin and notify tray
  agy-bus broadcast-url               Read one event envelope from stdin and emit ACTION_OPEN_URL
  agy-bus filter-errors               Read stdin lines and print JSON error alerts`)
		return 0
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "split", "stream-splitter":
		broker := NewEventBroker("", "", 0)
		broker.Stdout = io.Discard
		broker.Stderr = stderr
		ProcessStream(stdin, stdout, broker, 0)
		return 0

	case "fifo-listen":
		if len(rest) == 0 {
			fmt.Fprintln(stderr, "Usage: agy-bus fifo-listen <fifo_path>")
			return 1
		}
		orig := rest[0]
		safe := GetSafePipePath(orig)
		if safe != orig {
			fmt.Fprintf(stdout, "[FifoInput] Redirected FUSE path '%s' to safe path '%s'\n", orig, safe)
		}
		broker := NewEventBroker("", "", 0)
		broker.Stdout = stdout
		broker.Stderr = stderr
		fmt.Fprintf(stdout, "[FifoInput] Listening on FIFO: %s\n", safe)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if _, err := RunFifoListener(ctx, safe, broker, 0); err != nil {
			fmt.Fprintf(stderr, "[FifoInput] Error: %v\n", err)
			return 1
		}
		return 0

	case "fifo-write":
		if len(rest) < 2 {
			fmt.Fprintln(stderr, "Usage: agy-bus fifo-write <fifo_path> <json_event>")
			return 1
		}
		if WriteFifoNonBlocking(rest[0], rest[1]) {
			return 0
		}
		return 1

	case "publish":
		if len(rest) == 0 {
			fmt.Fprintln(stderr, "Usage: agy-bus publish <event> [source] [json_data]")
			return 1
		}
		source := "cli"
		if len(rest) >= 2 && rest[1] != "" {
			source = rest[1]
		}
		data := map[string]any{}
		if len(rest) >= 3 && strings.TrimSpace(rest[2]) != "" {
			if err := json.Unmarshal([]byte(rest[2]), &data); err != nil {
				fmt.Fprintf(stderr, "Invalid JSON data: %v\n", err)
				return 1
			}
		}
		env, err := CreateEvent(rest[0], source, data)
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		broker := NewEventBroker("", "", 0)
		broker.Stdout = stdout
		broker.Stderr = stderr
		if _, err := broker.Publish(env, 0); err != nil {
			fmt.Fprintf(stderr, "Publish error: %v\n", err)
			return 1
		}
		return 0

	case "sink", "file-sink":
		target := ""
		if len(rest) > 0 {
			target = rest[0]
		}
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line != "" {
				if err := AppendEventToFileSink(line, target); err != nil {
					fmt.Fprintf(stderr, "Sink error: %v\n", err)
					return 1
				}
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintf(stderr, "Sink read error: %v\n", err)
			return 1
		}
		return 0

	case "notify-tray":
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		if scanner.Scan() {
			raw := strings.TrimSpace(scanner.Text())
			if raw != "" {
				if env, err := DeserializeEvent(raw); err == nil {
					NotifyTray(env, stdout)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintf(stderr, "notify-tray read error: %v\n", err)
			return 1
		}
		return 0

	case "broadcast-url":
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		if scanner.Scan() {
			raw := strings.TrimSpace(scanner.Text())
			if raw != "" {
				if env, err := DeserializeEvent(raw); err == nil {
					BroadcastOpenURL(env)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintf(stderr, "broadcast-url read error: %v\n", err)
			return 1
		}
		return 0

	case "filter-errors":
		scanner := bufio.NewScanner(stdin)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if encoded, ok := FormatAlertJSON(scanner.Text()); ok {
				fmt.Fprintln(stdout, encoded)
			}
		}
		if err := scanner.Err(); err != nil {
			fmt.Fprintf(stderr, "filter-errors read error: %v\n", err)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(stderr, "agy-bus: unknown command %q (try: agy-bus help)\n", sub)
		return 1
	}
}
