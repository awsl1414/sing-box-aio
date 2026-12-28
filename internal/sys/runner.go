package sys

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// Runner 抽象宿主机命令执行与 PATH 查找，便于在非 Linux 环境下进行离线单测。
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
	RunWithStdin(ctx context.Context, stdin io.Reader, name string, args ...string) (string, error)
	RunStream(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error
	LookPath(name string) (string, error)
}

type ExecRunner struct{}

// Run 执行命令并返回 stdout；若失败则将 stderr 一并写入错误上下文。
func (ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	return (ExecRunner{}).RunWithStdin(ctx, nil, name, args...)
}

func (ExecRunner) RunWithStdin(ctx context.Context, stdin io.Reader, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return stdout.String(), fmt.Errorf("exec %s %s: %w (stderr: %s)", name, strings.Join(args, " "), err, errText)
		}
		return stdout.String(), fmt.Errorf("exec %s %s: %w", name, strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

// RunStream 执行命令并将 stdout/stderr 直接流式绑定到调用方 Writer，不做内存缓冲。
func (ExecRunner) RunStream(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("exec %s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func (ExecRunner) LookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func defaultRunner(r Runner) Runner {
	if r == nil {
		return ExecRunner{}
	}
	return r
}
