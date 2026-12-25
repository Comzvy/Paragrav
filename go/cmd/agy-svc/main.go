package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"agy/internal/byok"
	"agy/internal/envkit"
	"agy/internal/iobus"
	"agy/internal/pkgmgr"
	"agy/internal/runner"
)

var canonicalServices = []string{
	"byok",
	"env",
	"pkg",
	"bus",
	"runner",
}

func runByok(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	env := byok.DefaultCLIEnv()
	env.Stdin = stdin
	env.Stdout = stdout
	env.Stderr = stderr
	if err := byok.RunCLI(context.Background(), args, env); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %s\n", byok.RedactSecrets(err.Error()))
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, `agy-svc -- Paragrav unified multicall Go service binary

Usage:
  agy-svc <service> [args...]
  agy-svc list
  agy-svc help

Services:
  byok     Hybrid BYOK proxy CLI (aliases: byok-proxy, agy-byok-proxy)
  env      Environment, diagnostics, gateway & clipboard CLI (alias: agy-env)
  pkg      Native Bionic package manager (alias: agy-pkg)
  bus      IO event bus (alias: agy-bus)
  runner   Standalone core supervisor (alias: agy-runner)

Additional env aliases:
  system, agy-system
  logs, agy-logs
  clip-get, termux-clipboard-get
  clip-set, termux-clipboard-set

Symlink / argv[0] dispatch is also supported for any alias above (including pkg and .exe suffixes).`)
}

func dispatch(argv0 string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(argv0)), ".exe")

	// Symlink / argv[0] multicall dispatch.
	switch base {
	case "agy-byok-proxy", "agy_byok_proxy", "byok-proxy":
		return runByok(args, stdin, stdout, stderr)
	case "agy-env", "agy_env",
		"agy-system", "agy_system",
		"agy-logs", "agy_logs",
		"termux-clipboard-get", "termux-clipboard-set":
		return envkit.RunMain(argv0, args, stdin, stdout, stderr)
	case "agy-pkg", "agy_pkg", "pkg":
		return pkgmgr.Run(args, stdout, stderr)
	case "agy-bus", "agy_bus":
		return iobus.Run(args, stdin, stdout, stderr)
	case "agy-runner", "agy_runner":
		return runner.Run(args, stdout, stderr)
	}

	// Explicit subcommand dispatch.
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage(stdout)
		return 0
	}

	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "list":
		for _, svc := range canonicalServices {
			_, _ = fmt.Fprintln(stdout, svc)
		}
		return 0
	case "byok", "byok-proxy", "agy-byok-proxy":
		return runByok(rest, stdin, stdout, stderr)
	case "env", "agy-env":
		return envkit.RunMain("agy-env", rest, stdin, stdout, stderr)
	case "system", "agy-system":
		return envkit.RunMain("agy-system", rest, stdin, stdout, stderr)
	case "logs", "agy-logs":
		return envkit.RunMain("agy-logs", rest, stdin, stdout, stderr)
	case "clip-get", "termux-clipboard-get":
		return envkit.RunMain("termux-clipboard-get", rest, stdin, stdout, stderr)
	case "clip-set", "termux-clipboard-set":
		return envkit.RunMain("termux-clipboard-set", rest, stdin, stdout, stderr)
	case "pkg", "agy-pkg":
		return pkgmgr.Run(rest, stdout, stderr)
	case "bus", "agy-bus":
		return iobus.Run(rest, stdin, stdout, stderr)
	case "runner", "agy-runner":
		return runner.Run(rest, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "Unknown agy-svc service %q. Run \"agy-svc help\" for usage.\n", args[0])
		return 2
	}
}

func main() {
	os.Exit(dispatch(os.Args[0], os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
