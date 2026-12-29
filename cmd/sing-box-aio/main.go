package main

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cli"
	"github.com/awsl1414/sing-box-aio/internal/tui"
)

var (
	version   = "0.4.1-dev"
	commit    = "none"
	buildDate = "unknown"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := &cli.Options{
		BuildInfo: app.BuildInfo{
			Version:   version,
			Commit:    commit,
			BuildDate: buildDate,
			GoVersion: runtime.Version(),
		},
		RunTUI: func(ctx context.Context, o *cli.Options) error {
			return tui.Run(ctx, tui.Options{
				StatePath: o.StatePath,
				BuildInfo: o.BuildInfo,
			})
		},
	}
	code := cli.Execute(ctx, opts, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}
