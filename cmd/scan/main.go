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

	"kairotrade/internal/core"
	"kairotrade/internal/scan"
)

func runWithSource(ctx context.Context, args []string, app *core.App, out io.Writer, source scan.Source) error {
	if len(args) == 0 || args[0] != "run" {
		return errors.New("usage: scan run [--dry-run] [--date YYYY-MM-DD] [--phase intraday|final|premarket]")
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(out)
	dry := flags.Bool("dry-run", false, "fetch and compute without comments, database writes or notifications")
	date := flags.String("date", time.Now().In(newYork()).Format("2006-01-02"), "New York trading date")
	phase := flags.String("phase", "intraday", "intraday, final or premarket")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	explicitPhase := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "phase" {
			explicitPhase = true
		}
	})
	if !*dry && !explicitPhase {
		return errors.New("usage: scan run --phase intraday|final|premarket [--date YYYY-MM-DD] [--dry-run]")
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *phase != "intraday" && *phase != "final" && *phase != "premarket" {
		return errors.New("invalid scan phase")
	}
	day, err := scan.ParseDate(*date)
	if err != nil {
		return err
	}
	if *phase == "premarket" {
		service := scan.New(app, source, nil)
		var list scan.HotList
		if *dry {
			list, err = service.BuildHot(ctx, day)
		} else {
			list, err = service.ExecuteHot(ctx, day)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s premarket\nSymbol    Reason     Gap%%\n", list.Date)
		for _, item := range list.Symbols {
			gap := "—"
			if item.GapPct != nil {
				gap = fmt.Sprintf("%+.2f", *item.GapPct)
			}
			fmt.Fprintf(out, "%-9s %-8s %s\n", item.Symbol, item.Reason, gap)
		}
		return nil
	}
	rows := []scan.Candidate{}
	if *dry {
		result, err := source.Compute(ctx, day)
		if err != nil {
			return err
		}
		rows = result.Candidates
	} else {
		saved, err := scan.New(app, source, scan.PaidCommenter(app)).Execute(ctx, day, *phase)
		if err != nil {
			return err
		}
		if saved.AppliedPending {
			fmt.Fprintln(out, "Applied pending commentary.")
		}
		for _, r := range saved.Rows {
			rows = append(rows, r.Candidate)
		}
	}
	fmt.Fprintf(out, "%s %s\nTicker     Entry     Stop  Target1    R%%\n", *date, *phase)
	for _, c := range rows {
		fmt.Fprintf(out, "%-7s %8.*f %8.*f %8.*f %5.2f\n", c.Ticker, c.Decimals, c.Entry, c.Decimals, c.Stop, c.Decimals, c.Target1, c.RPct)
	}
	return nil
}
func newYork() *time.Location {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.UTC
	}
	return zone
}
func run(ctx context.Context, args []string, app *core.App, out io.Writer) error {
	source := scan.NewData(app, scan.NewFinnhubReader(app))
	return runWithSource(ctx, args, app, out, source)
}
func main() {
	root, env, err := core.LoadEnvironment()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Invalid application configuration")
		os.Exit(1)
	}
	app := &core.App{Root: root, Env: env, Client: &http.Client{Timeout: 30 * time.Second}}
	app.Cache = core.NewCache(app.Get("REDIS_URL", "redis://127.0.0.1:6379"))
	defer app.Cache.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = run(ctx, os.Args[1:], app, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
