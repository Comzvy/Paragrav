package main

import (
	"os"

	"agy/internal/corekit"
)

func main() {
	os.Exit(corekit.Run(os.Args[1:], os.Stdout, os.Stderr))
}
