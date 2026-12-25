package service

import (
	"context"

	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// Doctor 执行严格只读的内核网络能力与双栈 ICMP/TCP 建连 P90 诊断，不读写 state.json。
func (s *Service) Doctor(ctx context.Context, opts sys.DoctorOptions) (*sys.DoctorReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Runner == nil {
		opts.Runner = s.deps.SysRunner
	}
	if opts.RootDir == "" {
		opts.RootDir = s.deps.SysRootDir
	}
	if opts.DialContext == nil && s.deps.DoctorDialer != nil {
		opts.DialContext = s.deps.DoctorDialer
	}
	report := sys.RunNetworkDoctor(ctx, opts)
	return &report, nil
}
