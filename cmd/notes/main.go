package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"kairotrade/internal/accounts"
	"kairotrade/internal/core"
)

func run(ctx context.Context, args []string, app *core.App, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: notes sync|rebuild [--dry-run]")
	}
	command := args[0]
	if command != "sync" && command != "rebuild" {
		return fmt.Errorf("unknown notes command %q; use sync or rebuild", command)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(out)
	dryRun := flags.Bool("dry-run", false, "report planned writes without mutating cloud data")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	service := accounts.New(app)
	if command == "sync" {
		_, err := service.SyncObsidian(ctx, accounts.NoteSyncOptions{DryRun: *dryRun}, out)
		return err
	}
	_, err := service.RebuildNotes(ctx, *dryRun, out)
	return err
}

func main() {
	root, env, err := core.LoadEnvironment()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Invalid application configuration")
		os.Exit(1)
	}
	app := &core.App{Root: root, Env: env, Client: &http.Client{Timeout: 30 * time.Second}}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = run(ctx, os.Args[1:], app, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
