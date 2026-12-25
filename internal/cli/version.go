package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

func newVersionCommand(opts *Options) *cobra.Command {
	return markPrivilegeNone(&cobra.Command{
		Use:   "version",
		Short: "输出二进制版本与构建信息",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			info := opts.BuildInfo
			if info.Version == "" {
				info.Version = "dev"
			}
			if info.Commit == "" {
				info.Commit = "unknown"
			}
			if info.BuildDate == "" {
				info.BuildDate = "unknown"
			}
			if info.GoVersion == "" {
				info.GoVersion = runtime.Version()
			}

			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), info)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(),
				"sing-box-aio %s (commit %s, built %s, %s)\n",
				info.Version, info.Commit, info.BuildDate, info.GoVersion,
			)
			return err
		},
	})
}
