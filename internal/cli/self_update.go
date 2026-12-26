package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
)

func newSelfUpdateCommand(opts *Options) *cobra.Command {
	var (
		checkOnly         bool
		version           string
		force             bool
		includePrerelease bool
		noRestartSub      bool
		repo              string
	)

	// 标注 privilegeNone 确保 --check 免 sudo 可用；实际写入由 Updater 在零下载前预检目录写权限并返回退出码 5。
	cmd := markPrivilegeNone(&cobra.Command{
		Use:   "self-update",
		Short: "检查或原子更新 sing-box-aio 管理工具自身（与 sing-box 内核更新独立）",
		Long: "从 GitHub Release 检查或原子更新 sing-box-aio（sbaio）二进制自身。\n" +
			"支持 SHA-256 严格校验、切换前自检、保留 sbaio 软链、自动重启 sing-box-aio-sub 与失败自动回滚。\n" +
			"如需升级底层 sing-box 代理内核，请使用 sbaio core upgrade。",
		Args: exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if checkOnly && force {
				return app.UsageError("invalid_flag_combination", "--check 与 --force 不能同时使用", nil)
			}

			currentVersion := strings.TrimSpace(opts.BuildInfo.Version)
			if currentVersion == "" {
				currentVersion = "dev"
			}
			svc := opts.service()

			if checkOnly {
				res, err := svc.SelfUpdateCheck(cmd.Context(), currentVersion, selfupdate.CheckOptions{
					Version:           version,
					IncludePrerelease: includePrerelease,
					Repo:              repo,
				})
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, res, func(w io.Writer) error {
					return writeSelfUpdateCheckHuman(w, res)
				})
			}

			res, err := svc.SelfUpdateApply(cmd.Context(), currentVersion, selfupdate.UpdateOptions{
				Version:           version,
				Force:             force,
				IncludePrerelease: includePrerelease,
				NoRestartSub:      noRestartSub,
				Repo:              repo,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				return writeSelfUpdateApplyHuman(w, res, noRestartSub)
			})
		},
	})

	f := cmd.Flags()
	f.BoolVar(&checkOnly, "check", false, "仅检查是否存在新版本，不下载、不写入（免 sudo）")
	f.StringVar(&version, "version", "", "安装或切换到指定版本（如 v0.1.1）")
	f.BoolVar(&force, "force", false, "即使当前已是目标版本仍强制重新校验覆盖")
	f.BoolVar(&includePrerelease, "include-prerelease", false, "检查或更新时包含预发布版本（如 rc）")
	f.BoolVar(&noRestartSub, "no-restart-sub", false, "更新完成后不自动重启 sing-box-aio-sub 订阅服务")
	f.StringVar(&repo, "repo", "", "自定义 GitHub 仓库（默认 awsl1414/sing-box-aio）")

	return cmd
}

func writeSelfUpdateCheckHuman(w io.Writer, res *selfupdate.CheckResult) error {
	if res == nil {
		return nil
	}
	channel := "稳定版"
	if res.IsPrerelease {
		channel = "预发布版"
	}
	status := "已是最新版本"
	if res.UpdateAvailable {
		status = "发现可用更新"
	}
	if _, err := fmt.Fprintf(w, "sing-box-aio 自更新检查：%s\n", status); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "  当前版本: %s\n", res.CurrentVersion); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "  目标版本: %s（%s）\n", res.LatestVersion, channel); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "  匹配资产: %s\n", res.AssetName); err != nil {
		return err
	}
	if res.PublishedAt != "" {
		if _, err := fmt.Fprintf(w, "  发布时间: %s\n", res.PublishedAt); err != nil {
			return err
		}
	}
	if res.UpdateAvailable {
		_, err := fmt.Fprintln(w, "提示：执行 sudo sbaio self-update 即可原子校验并更新程序自身")
		return err
	}
	return nil
}

func writeSelfUpdateApplyHuman(w io.Writer, res *selfupdate.UpdateResult, noRestartSub bool) error {
	if res == nil {
		return nil
	}
	if res.AlreadyUpToDate {
		_, err := fmt.Fprintf(w, "sing-box-aio 当前已是最新版本（%s），无需更新\n", res.TargetVersion)
		return err
	}
	checksumLabel := "未校验"
	if res.ChecksumVerified {
		shortSHA := res.SHA256
		if len(shortSHA) > 12 {
			shortSHA = shortSHA[:12] + "…"
		}
		checksumLabel = fmt.Sprintf("已通过（%s）", shortSHA)
	}
	subLabel := "未运行（无需重启）"
	switch {
	case noRestartSub:
		subLabel = "已按选项跳过重启"
	case res.SubServiceRestarted:
		subLabel = "已自动重启"
	case res.SubServiceWasActive:
		subLabel = "运行中（未重启）"
	}

	if _, err := fmt.Fprintf(w, "sing-box-aio 自更新完成：%s → %s\n", res.PreviousVersion, res.TargetVersion); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "  程序路径: %s\n", res.BinaryPath); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "  SHA-256 校验: %s\n", checksumLabel); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "  sing-box-aio-sub 订阅服务: %s\n", subLabel)
	return err
}
