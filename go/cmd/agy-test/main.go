package main

import (
	"os"

	"agy/internal/testrunner"
)

func main() {
	os.Exit(testrunner.Run(os.Args[1:], os.Stdout, os.Stderr))
}
