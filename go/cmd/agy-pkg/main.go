package main

import (
	"os"

	"agy/internal/pkgmgr"
)

func main() {
	os.Exit(pkgmgr.Run(os.Args[1:], os.Stdout, os.Stderr))
}
