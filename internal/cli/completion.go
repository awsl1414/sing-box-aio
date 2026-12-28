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
				if err := root.GenBashCompletionV2(out, true); err != nil {
					return err
				}
				_, err := fmt.Fprint(out, "\n# Register completion for sbaio alias\ncomplete -o default -F __start_sing-box-aio sbaio\n")
				return err
			case "zsh":
				if err := root.GenZshCompletion(out); err != nil {
					return err
				}
				_, err := fmt.Fprint(out, "\n# Register completion for sbaio alias\ncompdef _sing-box-aio sbaio\n")
				return err
			case "fish":
				if err := root.GenFishCompletion(out, true); err != nil {
					return err
				}
				_, err := fmt.Fprint(out, "\n# Register completion for sbaio alias\ncomplete -c sbaio -w sing-box-aio\n")
				return err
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
