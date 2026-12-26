package main

import (
	"context"
	"os"
	"runtime"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cli"
	"github.com/awsl1414/sing-box-aio/internal/tui"
)

var (
	version   = "0.2.1-dev"
	commit    = "none"
	buildDate = "unknown"
)

func main() {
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
	code := cli.Execute(context.Background(), opts, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}
