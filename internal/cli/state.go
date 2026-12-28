package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newStateCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "state",
		Short: "管理单一事实状态文件 state.json（查看、导出、导入与覆写）",
	}
	cmd.AddCommand(newStateShowCommand(opts))
	cmd.AddCommand(newStateExportCommand(opts))
	cmd.AddCommand(newStateImportCommand(opts))
	cmd.AddCommand(newStateOverrideCommand(opts))
	return cmd
}

func newStateShowCommand(opts *Options) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "展示当前 state.json（默认脱敏隐藏敏感字段）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := opts.store().Load()
			if err != nil {
				return err
			}
			if !raw {
				st, err = st.RedactedCopy()
				if err != nil {
					return err
				}
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), st)
			}
			return app.WriteJSON(cmd.OutOrStdout(), st)
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "输出未脱敏的原始敏感字段")
	return cmd
}

func newStateExportCommand(opts *Options) *cobra.Command {
	var outputPath string
	var redact bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "导出 state.json 至标准输出或指定文件",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			var buf bytes.Buffer
			if err := opts.store().Export(&buf, state.ExportOptions{Redact: redact}); err != nil {
				return err
			}

			if !redact && !opts.JSON {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "提示：当前导出包含完整密钥与凭据，请妥善保管；如需脱敏分享请加 --redact")
			}

			if outputPath != "" {
				if err := writeFileAtomic0600(outputPath, buf.Bytes()); err != nil {
					return app.SystemError("export_write_failed", err.Error(), err)
				}
				if opts.JSON {
					return app.WriteJSONOK(cmd.OutOrStdout(), map[string]any{
						"output":   outputPath,
						"redacted": redact,
					})
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "已导出状态至 %s\n", outputPath)
				return err
			}

			if opts.JSON {
				var payload state.State
				if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
					return app.SystemError("export_decode_failed", err.Error(), err)
				}
				return app.WriteJSONOK(cmd.OutOrStdout(), &payload)
			}
			_, err := cmd.OutOrStdout().Write(buf.Bytes())
			return err
		},
	}
	cmd.Flags().StringVar(&outputPath, "output", "", "导出目标文件路径")
	cmd.Flags().BoolVar(&redact, "redact", false, "脱敏隐藏敏感凭据字段")
	return cmd
}

func newStateImportCommand(opts *Options) *cobra.Command {
	var noApply bool
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "校验并原子导入 state.json（默认通过 Service.Apply 渲染生效）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filePath := args[0]
			f, err := os.Open(filePath)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return app.NotFoundError("import_file_not_found", fmt.Sprintf("import file not found: %s", filePath), err)
				}
				return app.SystemError("import_open_failed", err.Error(), err)
			}
			defer func() { _ = f.Close() }()

			var (
				st       *state.State
				applyRes *service.ApplyResult
			)
			if noApply {
				st, err = opts.store().Import(f)
				if err != nil {
					return err
				}
			} else {
				raw, readErr := io.ReadAll(f)
				if readErr != nil {
					return app.SystemError("import_read_failed", readErr.Error(), readErr)
				}
				st, err = state.ParseAndValidate(raw)
				if err != nil {
					return err
				}
				applyRes, err = opts.service().Apply(cmd.Context(), st)
				if err != nil {
					return err
				}
			}
			payload := map[string]any{
				"path":           opts.StatePath,
				"schema_version": st.SchemaVersion,
				"applied":        !noApply,
			}
			if applyRes != nil {
				payload["apply"] = applyRes
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), payload)
			}
			if noApply {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "已导入并校验状态至 %s（未应用运行态配置）\n", opts.StatePath)
			} else {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "已导入并原子生效状态至 %s\n", opts.StatePath)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&noApply, "no-apply", false, "仅校验并写入 state.json，不触发渲染校验与服务重载")
	return cmd
}

func newStateOverrideCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "override",
		Short: "管理 custom_override 高级自定义配置片段",
	}
	cmd.AddCommand(newStateOverrideShowCommand(opts))
	cmd.AddCommand(newStateOverrideSetCommand(opts))
	cmd.AddCommand(newStateOverrideEditCommand(opts))
	cmd.AddCommand(newStateOverrideClearCommand(opts))
	return cmd
}

func newStateOverrideShowCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "查看当前 custom_override JSON 对象",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := opts.store().Load()
			if err != nil {
				return err
			}
			override := st.CustomOverride
			if override == nil {
				override = map[string]any{}
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), override)
			}
			return app.WriteJSON(cmd.OutOrStdout(), override)
		},
	}
}

func newStateOverrideSetCommand(opts *Options) *cobra.Command {
	var noApply bool
	cmd := &cobra.Command{
		Use:   "set <json-or-file>",
		Short: "设置 custom_override（支持内联 JSON 对象或文件路径/@file，默认原子生效）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			override, err := loadOverrideObject(args[0])
			if err != nil {
				return err
			}
			store := opts.store()
			st, err := store.Load()
			if err != nil {
				return err
			}
			st.CustomOverride = override
			var applyRes *service.ApplyResult
			if noApply {
				if err := store.Save(st); err != nil {
					return err
				}
			} else {
				applyRes, err = opts.service().Apply(cmd.Context(), st)
				if err != nil {
					return err
				}
			}
			if opts.JSON {
				payload := map[string]any{
					"override": override,
					"applied":  !noApply,
				}
				if applyRes != nil {
					payload["apply"] = applyRes
				}
				return app.WriteJSONOK(cmd.OutOrStdout(), payload)
			}
			if noApply {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "已更新 custom_override（%d 个顶层键，未应用运行态配置）\n", len(override))
			} else {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "已更新并生效 custom_override（%d 个顶层键）\n", len(override))
				if err == nil && applyRes != nil {
					for _, warn := range applyRes.Warnings {
						if _, err = fmt.Fprintf(cmd.OutOrStdout(), "警告: %s\n", warn); err != nil {
							return err
						}
					}
				}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&noApply, "no-apply", false, "仅写入 state.json，不触发渲染校验与服务重载")
	return cmd
}

func newStateOverrideEditCommand(opts *Options) *cobra.Command {
	var noApply bool
	cmd := &cobra.Command{
		Use:   "edit",
		Short: "在交互式终端中使用 $EDITOR 编辑 custom_override 并校验写回（默认原子生效）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !opts.IsTTY() {
				return app.UsageError(
					"interactive_required",
					"state override edit 仅支持交互式终端；非交互环境请使用: sbaio state override set <json-or-file>",
					nil,
				)
			}

			store := opts.store()
			st, err := store.Load()
			if err != nil {
				return err
			}
			override := st.CustomOverride
			if override == nil {
				override = map[string]any{}
			}
			raw, err := json.MarshalIndent(override, "", "  ")
			if err != nil {
				return app.SystemError("override_encode_failed", err.Error(), err)
			}
			raw = append(raw, '\n')

			tmp, err := os.CreateTemp("", "sbaio-override-*.json")
			if err != nil {
				return app.SystemError("override_temp_failed", err.Error(), err)
			}
			tmpPath := tmp.Name()
			defer func() { _ = os.Remove(tmpPath) }()
			if err := tmp.Chmod(0o600); err != nil {
				_ = tmp.Close()
				return app.SystemError("override_temp_chmod_failed", err.Error(), err)
			}
			if _, err := tmp.Write(raw); err != nil {
				_ = tmp.Close()
				return app.SystemError("override_temp_write_failed", err.Error(), err)
			}
			if err := tmp.Close(); err != nil {
				return app.SystemError("override_temp_close_failed", err.Error(), err)
			}

			editorRaw := strings.TrimSpace(os.Getenv("VISUAL"))
			if editorRaw == "" {
				editorRaw = strings.TrimSpace(os.Getenv("EDITOR"))
			}
			if editorRaw == "" {
				editorRaw = "vi"
			}
			editorArgs, splitErr := splitCommandArgs(editorRaw)
			if splitErr != nil || len(editorArgs) == 0 {
				return app.UsageError("invalid_editor", fmt.Sprintf("解析编辑器命令 %q 失败: %v", editorRaw, splitErr), splitErr)
			}
			cmdArgs := append(editorArgs[1:], tmpPath)
			editorCmd := exec.CommandContext(cmd.Context(), editorArgs[0], cmdArgs...)
			editorCmd.Stdin = os.Stdin
			editorCmd.Stdout = os.Stdout
			editorCmd.Stderr = os.Stderr
			if err := editorCmd.Run(); err != nil {
				return app.SystemError("override_editor_failed", fmt.Sprintf("执行编辑器 %s 失败: %v", editorRaw, err), err)
			}

			updatedRaw, err := os.ReadFile(tmpPath)
			if err != nil {
				return app.SystemError("override_read_failed", err.Error(), err)
			}
			updated, err := parseStrictJSONObject(updatedRaw)
			if err != nil {
				return err
			}
			st.CustomOverride = updated
			var applyRes *service.ApplyResult
			if noApply {
				if err := store.Save(st); err != nil {
					return err
				}
			} else {
				applyRes, err = opts.service().Apply(cmd.Context(), st)
				if err != nil {
					return err
				}
			}
			payload := map[string]any{
				"override": updated,
				"applied":  !noApply,
			}
			if applyRes != nil {
				payload["apply"] = applyRes
			}
			return writeOutput(cmd, opts, payload, func(w io.Writer) error {
				if noApply {
					_, err := fmt.Fprintf(w, "已更新 custom_override（%d 个顶层键，未应用运行态配置）\n", len(updated))
					return err
				}
				if _, err := fmt.Fprintf(w, "已更新并生效 custom_override（%d 个顶层键）\n", len(updated)); err != nil {
					return err
				}
				if applyRes != nil {
					for _, warn := range applyRes.Warnings {
						if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
							return err
						}
					}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&noApply, "no-apply", false, "仅写入 state.json，不触发渲染校验与服务重载")
	return cmd
}

func newStateOverrideClearCommand(opts *Options) *cobra.Command {
	var noApply bool
	cmd := &cobra.Command{
		Use:   "clear",
		Short: "清空 custom_override（默认原子生效）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			store := opts.store()
			st, err := store.Load()
			if err != nil {
				return err
			}
			st.CustomOverride = map[string]any{}
			var applyRes *service.ApplyResult
			if noApply {
				if err := store.Save(st); err != nil {
					return err
				}
			} else {
				applyRes, err = opts.service().Apply(cmd.Context(), st)
				if err != nil {
					return err
				}
			}
			if opts.JSON {
				payload := map[string]any{
					"override": map[string]any{},
					"applied":  !noApply,
				}
				if applyRes != nil {
					payload["apply"] = applyRes
				}
				return app.WriteJSONOK(cmd.OutOrStdout(), payload)
			}
			if noApply {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "已清空 custom_override（未应用运行态配置）")
			} else {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "已清空并生效 custom_override")
				if err == nil && applyRes != nil {
					for _, warn := range applyRes.Warnings {
						if _, err = fmt.Fprintf(cmd.OutOrStdout(), "警告: %s\n", warn); err != nil {
							return err
						}
					}
				}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&noApply, "no-apply", false, "仅写入 state.json，不触发渲染校验与服务重载")
	return cmd
}

func loadOverrideObject(arg string) (map[string]any, error) {
	var raw []byte
	if strings.HasPrefix(arg, "@") {
		filePath := strings.TrimPrefix(arg, "@")
		data, err := os.ReadFile(filePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, app.NotFoundError("override_file_not_found", fmt.Sprintf("override file not found: %s", filePath), err)
			}
			return nil, app.SystemError("override_read_failed", err.Error(), err)
		}
		raw = data
	} else if fi, err := os.Stat(arg); err == nil && !fi.IsDir() {
		data, err := os.ReadFile(arg)
		if err != nil {
			return nil, app.SystemError("override_read_failed", err.Error(), err)
		}
		raw = data
	} else {
		raw = []byte(arg)
	}

	return parseStrictJSONObject(raw)
}

func splitCommandArgs(raw string) ([]string, error) {
	var (
		args   []string
		cur    strings.Builder
		inArg  bool
		quote  rune
		escape bool
	)
	for _, r := range raw {
		if escape {
			cur.WriteRune(r)
			inArg = true
			escape = false
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			if quote == '"' && r == '\\' {
				escape = true
				continue
			}
			cur.WriteRune(r)
			continue
		}
		switch r {
		case '\\':
			escape = true
			inArg = true
		case '\'', '"':
			quote = r
			inArg = true
		case ' ', '\t', '\n', '\r':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if escape {
		return nil, errors.New("trailing backslash")
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}

func parseStrictJSONObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, app.ValidationError("invalid_override_json", fmt.Sprintf("custom_override must be a valid JSON object: %v", err), err)
	}
	if obj == nil {
		return nil, app.ValidationError("invalid_override_json", "custom_override must be a JSON object, not null", nil)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, app.ValidationError("invalid_override_json", "custom_override must contain a single JSON object without trailing data", nil)
	}
	return obj, nil
}

func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create output directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".export-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp export file: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp export file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp export file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp export file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp export file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace output file %s: %w", path, err)
	}
	committed = true
	return nil
}
