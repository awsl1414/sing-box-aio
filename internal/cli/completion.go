package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

func newCompletionCommand() *cobra.Command {
	return markPrivilegeNone(&cobra.Command{
		Use:       "completion <bash|zsh|fish>",
		Short:     "生成 Shell 自动补全脚本",
		ValidArgs: []string{"bash", "zsh", "fish"},
		Args:      exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			out := cmd.OutOrStdout()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(out, true)
			case "zsh":
				return root.GenZshCompletion(out)
			case "fish":
				return root.GenFishCompletion(out, true)
			default:
				return app.UsageError(
					"unsupported_shell",
					fmt.Sprintf("unsupported shell %q (must be bash, zsh, or fish)", args[0]),
					nil,
				)
			}
		},
	})
}
