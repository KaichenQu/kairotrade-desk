package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"kairotrade/internal/terminal"
)

var version = "0.1.3-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	if err := terminal.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, version); err != nil {
		fmt.Fprintln(os.Stderr, "kairo:", err)
		os.Exit(1)
	}
}
