package main

import (
	"context"
	"fmt"
	"os"

	"agy/internal/byok"
)

func run(args []string) int {
	if err := byok.RunCLI(context.Background(), args, byok.DefaultCLIEnv()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", byok.RedactSecrets(err.Error()))
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:]))
}
