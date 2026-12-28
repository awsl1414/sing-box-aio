package service

import (
	"context"

	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// SelfUpdater 抽象 sing-box-aio 自身更新器的检查与执行契约。
type SelfUpdater interface {
	Check(ctx context.Context, opts selfupdate.CheckOptions) (*selfupdate.CheckResult, error)
	Apply(ctx context.Context, opts selfupdate.UpdateOptions) (*selfupdate.UpdateResult, error)
}

func (s *Service) selfUpdater(currentVersion string) SelfUpdater {
	if s.deps.SelfUpdater != nil {
		return s.deps.SelfUpdater(currentVersion)
	}
	return &selfupdate.Updater{
		Repo:           selfupdate.DefaultRepo,
		APIBaseURL:     selfupdate.DefaultAPIBaseURL,
		CurrentVersion: currentVersion,
		SubServiceActive: func(ctx context.Context) bool {
			if s.deps.ServiceManager == nil {
				return false
			}
			st, err := s.deps.ServiceManager.Status(ctx, sys.SubServerServiceName)
			return err == nil && st.Active
		},
		RestartSubService: func(ctx context.Context) error {
			if s.deps.ServiceManager == nil {
				return nil
			}
			if err := s.deps.ServiceManager.Restart(ctx, sys.SubServerServiceName); err != nil {
				return err
			}
			return s.waitServiceActive(ctx, sys.SubServerServiceName)
		},
	}
}

// SelfUpdateCheck 检查 sing-box-aio 是否有可用更新（免 state.json 初始化、免 root）。
func (s *Service) SelfUpdateCheck(ctx context.Context, currentVersion string, opts selfupdate.CheckOptions) (*selfupdate.CheckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.selfUpdater(currentVersion).Check(ctx, opts)
}

// SelfUpdateApply 执行 sing-box-aio 自身原子更新（免 state.json 初始化，失败自动回滚）。
func (s *Service) SelfUpdateApply(ctx context.Context, currentVersion string, opts selfupdate.UpdateOptions) (*selfupdate.UpdateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.selfUpdater(currentVersion).Apply(ctx, opts)
}
