package main

import (
	"os"

	"agy/internal/fixpaths"
)

func main() {
	os.Exit(fixpaths.Run(os.Args[1:], os.Stdout, os.Stderr))
}
