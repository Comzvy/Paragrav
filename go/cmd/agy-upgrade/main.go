package main

import (
	"os"

	"agy/internal/upgrade"
)

func main() {
	os.Exit(upgrade.Run(os.Args[1:], os.Stdout, os.Stderr))
}
