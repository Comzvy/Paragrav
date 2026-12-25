package main

import (
	"os"

	"agy/internal/notify"
)

func main() {
	os.Exit(notify.Run(os.Args[1:], os.Stdout, os.Stderr))
}
