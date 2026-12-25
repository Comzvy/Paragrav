package main

import (
	"os"

	"agy/internal/syncmeta"
)

func main() {
	os.Exit(syncmeta.Run(os.Args[1:], os.Stdout, os.Stderr))
}
