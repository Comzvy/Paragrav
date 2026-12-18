package runner

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Run executes the agy-runner CLI.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, `agy-runner -- Paragrav Standalone Core Lifecycle Runner

Usage:
  agy-runner prepare [dest] [--no-bypass|--skip-gates] [--core-dir <dir>]
  agy-runner start [runtime_dir] [port=45259]
  agy-runner stop [runtime_dir]
  agy-runner probe [port=45259] [timeout_sec=20] [pid_or_file]
  agy-runner e2e [runtime_dir] [port=45259]`)
		return 0
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "prepare":
		opts := PrepareOptions{}
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch a {
			case "--no-bypass", "--nobypass", "--skip-gates", "--no-gates":
				opts.NoBypass = true
			case "--core-dir":
				if i+1 >= len(rest) {
					fmt.Fprintln(stderr, "[ERROR] --core-dir requires a directory argument")
					return 1
				}
				i++
				opts.CoreDir = rest[i]
			default:
				if !strings.HasPrefix(a, "-") && opts.DestRuntimeDir == "" {
					opts.DestRuntimeDir = a
				}
			}
		}
		if err := PrepareRuntime(opts, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0

	case "start":
		opts := StartOptions{Port: 45259}
		if len(rest) >= 1 {
			opts.RuntimeDir = rest[0]
		}
		if len(rest) >= 2 {
			p, err := strconv.Atoi(rest[1])
			if err != nil || p < 1 || p > 65535 {
				fmt.Fprintf(stderr, "[ERROR] invalid port: %s\n", rest[1])
				return 1
			}
			opts.Port = p
		}
		if err := StartCore(opts, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0

	case "stop":
		rt := ""
		if len(rest) >= 1 {
			rt = rest[0]
		}
		if err := StopCore(rt, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0

	case "probe":
		port := 45259
		timeout := 20
		pidArg := ""
		if len(rest) >= 1 {
			p, err := strconv.Atoi(rest[0])
			if err != nil || p < 1 || p > 65535 {
				fmt.Fprintf(stderr, "[ERROR] invalid port: %s\n", rest[0])
				return 1
			}
			port = p
		}
		if len(rest) >= 2 {
			t, err := strconv.Atoi(rest[1])
			if err != nil || t <= 0 {
				fmt.Fprintf(stderr, "[ERROR] invalid timeout: %s\n", rest[1])
				return 1
			}
			timeout = t
		}
		if len(rest) >= 3 {
			pidArg = rest[2]
		}
		if ProbeServer(port, timeout, pidArg, stdout, stderr) {
			return 0
		}
		return 1

	case "e2e":
		rt := ""
		port := 45259
		if len(rest) >= 1 {
			rt = rest[0]
		}
		if len(rest) >= 2 {
			p, err := strconv.Atoi(rest[1])
			if err != nil || p < 1 || p > 65535 {
				fmt.Fprintf(stderr, "[ERROR] invalid port: %s\n", rest[1])
				return 1
			}
			port = p
		}
		if err := RunE2E(rt, port, "", stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(stderr, "agy-runner: unknown command %q (try: agy-runner help)\n", sub)
		return 1
	}
}
