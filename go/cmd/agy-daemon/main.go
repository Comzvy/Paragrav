package main

import (
	"os"

	"agy/internal/daemon"
)

func main() {
	os.Exit(daemon.Run(os.Args[1:], os.Stdout, os.Stderr))
}
