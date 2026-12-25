package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

// Options 定义 Bubble Tea v2 交互式 TUI 的启动参数与可注入依赖。
type Options struct {
	StatePath string
	BuildInfo app.BuildInfo
	Service   *service.Service
}

// Run 创建并运行 sing-box-aio 的 Bubble Tea v2 交互式程序。
func Run(ctx context.Context, opts Options) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.StatePath == "" {
		opts.StatePath = state.DefaultStatePath
	}
	if opts.Service == nil {
		opts.Service = service.NewDefaultService(opts.StatePath)
	}

	m := NewModel(opts)
	p := tea.NewProgram(m, tea.WithContext(ctx))
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("run tui: %w", err)
	}
	return nil
}
