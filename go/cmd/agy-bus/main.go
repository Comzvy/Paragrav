package main

import (
	"os"

	"agy/internal/iobus"
)

func main() {
	os.Exit(iobus.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
