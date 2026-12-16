package main

import (
	"os"

	"agy/internal/envkit"
)

func main() {
	os.Exit(envkit.RunMain(os.Args[0], os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
