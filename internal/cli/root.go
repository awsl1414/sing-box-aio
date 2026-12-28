package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

// Options 保存根命令全局参数与可注入依赖（便于单元测试与 TUI 集成）。
type Options struct {
	BuildInfo      app.BuildInfo
	StatePath      string
	JSON           bool
	Yes            bool
	IsTTY          func() bool
	EffectiveUID   func() int
	RuntimeGOOS    string
	RunTUI         func(ctx context.Context, opts *Options) error
	ServiceFactory func(statePath string) *service.Service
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
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return checkPrivilege(cmd, opts)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.JSON {
				return app.UsageError("json_requires_subcommand", "交互界面不支持 --json；请指定子命令（如 sbaio status --json）", nil)
			}
			if opts.IsTTY() && opts.RunTUI != nil {
				return opts.RunTUI(cmd.Context(), opts)
			}
			if opts.IsTTY() {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "提示：当前终端未挂载交互界面；请直接运行 sbaio --help 查看全部命令。")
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

	cmd.AddCommand(newInitCommand(opts))
	cmd.AddCommand(newStatusCommand(opts))
	cmd.AddCommand(newDoctorCommand(opts))
	cmd.AddCommand(newProtoCommand(opts))
	cmd.AddCommand(newPortCommand(opts))
	cmd.AddCommand(newCertCommand(opts))
	cmd.AddCommand(newTunnelCommand(opts))
	cmd.AddCommand(newRouteCommand(opts))
	cmd.AddCommand(newSubCommand(opts))
	cmd.AddCommand(newSubServerCommand(opts))
	cmd.AddCommand(newCoreCommand(opts))
	cmd.AddCommand(newSelfUpdateCommand(opts))
	cmd.AddCommand(newStateCommand(opts))
	cmd.AddCommand(newUninstallCommand(opts))
	cmd.AddCommand(newVersionCommand(opts))
	cmd.AddCommand(newCompletionCommand())

	return cmd
}

type jsonErrorWithData struct {
	appErr *app.AppError
	data   any
}

func (e *jsonErrorWithData) Error() string {
	if e == nil || e.appErr == nil {
		return ""
	}
	return e.appErr.Error()
}

func (e *jsonErrorWithData) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.appErr
}

// Execute 执行根命令并返回稳定退出码；错误渲染遵循 --json 与 stdout/stderr 契约。
func Execute(ctx context.Context, opts *Options, args []string, stdout, stderr io.Writer) int {
	if opts == nil {
		opts = &Options{}
	}
	cmd := NewRootCommand(opts)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	if err := cmd.ExecuteContext(ctx); err != nil {
		appErr := normalizeError(err)
		jsonMode := opts.JSON || rawArgsHaveJSON(args)
		if jsonMode {
			outErr := appErr
			if app.IsPermissionError(appErr) && opts.effectiveUID() != 0 {
				outErr = app.PermissionError(
					appErr.Code,
					fmt.Sprintf("%s。请使用 %s 重新运行", appErr.Message, formatSudoCommand(args)),
					appErr.Err,
				)
			}
			var withData *jsonErrorWithData
			if errors.As(err, &withData) && withData != nil {
				_ = app.WriteJSON(stdout, app.JSONResponse{
					OK:   false,
					Data: withData.data,
					Error: &app.ErrorDetail{
						Code:    outErr.Code,
						Message: outErr.Error(),
					},
				})
			} else {
				_ = app.WriteJSONError(stdout, outErr)
			}
		} else {
			_, _ = fmt.Fprintf(stderr, "error [%s]: %s\n", appErr.Code, appErr.Error())
			var readinessErr *service.ProtocolReadinessError
			if app.IsPermissionError(appErr) && opts.effectiveUID() != 0 {
				_, _ = fmt.Fprintln(stderr, formatPermissionHint(args))
			} else if errors.As(appErr, &readinessErr) {
				if len(readinessErr.Report.MissingItems) > 0 {
					_, _ = fmt.Fprintln(stderr, "缺失/待配置项：")
					for _, item := range readinessErr.Report.MissingItems {
						_, _ = fmt.Fprintf(stderr, "  - %s\n", item)
					}
				}
				if strings.TrimSpace(readinessErr.Report.CompatNote) != "" {
					_, _ = fmt.Fprintf(stderr, "兼容性提示：%s\n", readinessErr.Report.CompatNote)
				}
				if strings.TrimSpace(readinessErr.Report.CLIGuide) != "" {
					_, _ = fmt.Fprintf(stderr, "参考配置命令：%s\n", readinessErr.Report.CLIGuide)
				}
			} else if hint := errorHint(appErr.Code, opts.effectiveUID() == 0); hint != "" {
				_, _ = fmt.Fprintln(stderr, hint)
			}
		}
		return appErr.ExitCode
	}
	return app.ExitOK
}

func rawArgsHaveJSON(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--json" || arg == "--json=true" {
			return true
		}
		if arg == "--json=false" {
			return false
		}
	}
	return false
}

func (o *Options) store() *state.Store {
	return state.NewStore(o.StatePath)
}

func (o *Options) service() *service.Service {
	if o.ServiceFactory != nil {
		return o.ServiceFactory(o.StatePath)
	}
	return service.NewWiredService(o.StatePath)
}

func writeOutput(cmd *cobra.Command, opts *Options, data any, humanFn func(w io.Writer) error) error {
	if opts.JSON {
		return app.WriteJSONOK(cmd.OutOrStdout(), data)
	}
	return humanFn(cmd.OutOrStdout())
}

func writeApplyResult(cmd *cobra.Command, opts *Options, action string, res *service.ApplyResult) error {
	return writeOutput(cmd, opts, res, func(w io.Writer) error {
		if res == nil {
			_, err := fmt.Fprintf(w, "%s 完成\n", action)
			return err
		}
		fwState := "未同步"
		if res.FirewallSynced {
			fwState = "已同步"
		}
		if _, err := fmt.Fprintf(w, "%s 已生效（配置=%s, 重载=%s, 防火墙=%s）\n",
			action, res.ConfigPath, res.ReloadAction, fwState); err != nil {
			return err
		}
		for _, warn := range res.Warnings {
			if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
				return err
			}
		}
		return nil
	})
}

func newTabWriter(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
}

func boolEnabledLabel(b bool) string {
	if b {
		return "已启用"
	}
	return "已禁用"
}

func boolRunningLabel(b bool) string {
	if b {
		return "运行中"
	}
	return "已停止"
}

func boolAvailableLabel(b bool) string {
	if b {
		return "正常"
	}
	return "不可用"
}

func errorHint(code string, isRoot bool) string {
	switch code {
	case "state_not_found":
		return "提示：尚未初始化，请运行 sudo sbaio init 或直接运行 sudo sbaio 启动引导"
	case "already_initialized":
		if isRoot {
			return "提示：已完成初始化；查看状态请运行 sbaio status，如需覆盖重初始化请加 --force"
		}
		return "提示：已完成初始化；查看状态请运行 sudo sbaio status，如需覆盖重初始化请加 --force"
	default:
		return ""
	}
}

func normalizeError(err error) *app.AppError {
	if err == nil {
		return nil
	}
	if app.IsPermissionError(err) {
		var appErr *app.AppError
		if errors.As(err, &appErr) && appErr != nil && appErr.ExitCode == app.ExitPermission &&
			appErr.Code != "" && appErr.Code != "internal_error" && appErr.Message != "" {
			return app.AsAppError(err)
		}
		var underlying error = err
		if appErr != nil && appErr.Err != nil {
			underlying = appErr.Err
		}
		return app.PermissionError("permission_denied", permissionDeniedMessage, underlying)
	}
	var appErr *app.AppError
	if errors.As(err, &appErr) {
		return app.AsAppError(err)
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
		strings.HasPrefix(msg, "unknown flag") ||
		strings.HasPrefix(msg, "required flag") ||
		strings.HasPrefix(msg, "flag needs an argument") {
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

func strSliceTrimmed(in []string) []string {
	var out []string
	for _, item := range in {
		if t := strings.TrimSpace(item); t != "" {
			out = append(out, t)
		}
	}
	return out
}
