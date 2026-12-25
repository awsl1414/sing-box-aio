package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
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
	return &cobra.Command{
		Use:   "import <file>",
		Short: "校验并原子导入 state.json",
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

			st, err := opts.store().Import(f)
			if err != nil {
				return err
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), map[string]any{
					"path":           opts.StatePath,
					"schema_version": st.SchemaVersion,
				})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已导入并校验状态至 %s\n", opts.StatePath)
			return err
		},
	}
}

func newStateOverrideCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "override",
		Short: "管理 custom_override 高级自定义配置片段",
	}
	cmd.AddCommand(newStateOverrideShowCommand(opts))
	cmd.AddCommand(newStateOverrideSetCommand(opts))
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
	return &cobra.Command{
		Use:   "set <json-or-file>",
		Short: "设置 custom_override（支持内联 JSON 对象或文件路径/@file）",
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
			if err := store.Save(st); err != nil {
				return err
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), override)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已更新 custom_override（%d 个顶层键）\n", len(override))
			return err
		},
	}
}

func newStateOverrideClearCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "clear",
		Short: "清空 custom_override",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			store := opts.store()
			st, err := store.Load()
			if err != nil {
				return err
			}
			st.CustomOverride = map[string]any{}
			if err := store.Save(st); err != nil {
				return err
			}
			if opts.JSON {
				return app.WriteJSONOK(cmd.OutOrStdout(), map[string]any{})
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "已清空 custom_override")
			return err
		},
	}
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
