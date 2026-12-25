package main

import (
	"os"

	"agy/internal/patcher"
)

func main() {
	os.Exit(patcher.Run(os.Args[1:], os.Stdout, os.Stderr))
}
