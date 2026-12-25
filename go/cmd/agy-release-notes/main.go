package main

import (
	"os"

	"agy/internal/releasenotes"
)

func main() {
	os.Exit(releasenotes.Run(os.Args[1:], os.Stdout, os.Stderr))
}
