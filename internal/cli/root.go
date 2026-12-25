package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

// Options 保存根命令全局参数与可注入依赖（便于单元测试与 M5 TUI 集成）。
type Options struct {
	BuildInfo app.BuildInfo
	StatePath string
	JSON      bool
	Yes       bool
	IsTTY     func() bool
	RunTUI    func(ctx context.Context, opts *Options) error
}

// NewRootCommand 构建 sing-box-aio（sbaio）Cobra 根命令与所有已注册子命令。
func NewRootCommand(opts *Options) *cobra.Command {
	if opts == nil {
		opts = &Options{}
	}
	if opts.StatePath == "" {
		opts.StatePath = state.DefaultStatePath
	}
	if opts.IsTTY == nil {
		opts.IsTTY = defaultIsTTY
	}

	cmd := &cobra.Command{
		Use:           "sing-box-aio",
		Aliases:       []string{"sbaio"},
		Short:         "sing-box (>=1.14) 多协议代理管理、全本地化订阅与服务端分流套件",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.IsTTY() && opts.RunTUI != nil {
				return opts.RunTUI(cmd.Context(), opts)
			}
			if opts.IsTTY() {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "提示：交互式 TUI 将在 M5 阶段启用；当前可使用 CLI 子命令（示例：sbaio --help）。")
				_, _ = fmt.Fprintln(cmd.OutOrStdout())
			}
			return cmd.Help()
		},
	}

	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return app.UsageError("invalid_flag", err.Error(), err)
	})

	pf := cmd.PersistentFlags()
	pf.StringVar(&opts.StatePath, "state", opts.StatePath, "state.json 文件路径")
	pf.BoolVar(&opts.JSON, "json", opts.JSON, "以统一 JSON 信封输出结果")
	pf.BoolVarP(&opts.Yes, "yes", "y", opts.Yes, "跳过交互确认提示")

	cmd.AddCommand(newVersionCommand(opts))
	cmd.AddCommand(newCompletionCommand())
	cmd.AddCommand(newStateCommand(opts))

	return cmd
}

// Execute 执行根命令并返回稳定退出码；错误渲染遵循 --json 与 stdout/stderr 契约。
func Execute(ctx context.Context, opts *Options, args []string, stdout, stderr io.Writer) int {
	cmd := NewRootCommand(opts)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.ExecuteContext(ctx); err != nil {
		appErr := normalizeError(err)
		if opts != nil && opts.JSON {
			_ = app.WriteJSONError(stdout, appErr)
		} else {
			_, _ = fmt.Fprintf(stderr, "error [%s]: %s\n", appErr.Code, appErr.Error())
		}
		return appErr.ExitCode
	}
	return app.ExitOK
}

func (o *Options) store() *state.Store {
	return state.NewStore(o.StatePath)
}

func normalizeError(err error) *app.AppError {
	if err == nil {
		return nil
	}
	var appErr *app.AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	if errors.Is(err, state.ErrNotFound) {
		return app.NotFoundError("state_not_found", err.Error(), err)
	}
	if errors.Is(err, state.ErrValidation) {
		return app.ValidationError("state_invalid", err.Error(), err)
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "unknown command ") ||
		strings.HasPrefix(msg, "unknown shorthand flag") ||
		strings.HasPrefix(msg, "unknown flag") {
		return app.UsageError("invalid_usage", msg, err)
	}
	return app.AsAppError(err)
}

func exactArgs(n int) cobra.PositionalArgs {
	fn := cobra.ExactArgs(n)
	return func(cmd *cobra.Command, args []string) error {
		if err := fn(cmd, args); err != nil {
			return app.UsageError("invalid_args", err.Error(), err)
		}
		return nil
	}
}

func defaultIsTTY() bool {
	return isCharDevice(os.Stdin) && isCharDevice(os.Stdout)
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
