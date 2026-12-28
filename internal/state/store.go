package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"golang.org/x/sys/unix"
)

const maxImportBytes = 10 << 20 // 10 MiB

type ExportOptions struct {
	Redact bool
}

// Store 负责 state.json 的并发安全原子读写、校验与导入导出。
type Store struct {
	path string
}

// NewStore 创建指向指定路径的 Store；空路径回退到 DefaultStatePath。
func NewStore(path string) *Store {
	if path == "" {
		path = DefaultStatePath
	}
	return &Store{path: path}
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) lockPath() string {
	return s.path + ".lock"
}

func ensureStateDir(dir string) error {
	if err := os.MkdirAll(dir, app.SystemDirMode); err != nil {
		return fmt.Errorf("create state directory %s: %w", dir, err)
	}
	if filepath.Clean(dir) == filepath.Clean(app.DefaultStateDir) {
		if err := os.Chmod(dir, app.SystemDirMode); err != nil {
			return fmt.Errorf("chmod state directory %s: %w", dir, err)
		}
	}
	return nil
}

func flockRetry(fd, how int) error {
	for {
		err := unix.Flock(fd, how)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func (s *Store) withSharedLock(fn func() error) error {
	lockPath := s.lockPath()
	f, err := os.OpenFile(lockPath, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, statErr := os.Stat(s.path); errors.Is(statErr, os.ErrNotExist) {
				return fn()
			}
			f, err = os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, app.PrivateFileMode)
			if err != nil {
				if errors.Is(err, os.ErrPermission) ||
					errors.Is(err, syscall.EACCES) ||
					errors.Is(err, syscall.EPERM) ||
					errors.Is(err, syscall.EROFS) {
					return fn()
				}
				return fmt.Errorf("open state lock file %s: %w", lockPath, err)
			}
			_ = f.Chmod(app.PrivateFileMode)
		} else {
			return fmt.Errorf("open state lock file %s: %w", lockPath, err)
		}
	}
	defer func() { _ = f.Close() }()

	if err := flockRetry(int(f.Fd()), unix.LOCK_SH); err != nil {
		return fmt.Errorf("acquire shared lock %s: %w", lockPath, err)
	}
	defer func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }()
	return fn()
}

func (s *Store) withExclusiveLock(fn func() error) error {
	dir := filepath.Dir(s.path)
	if err := ensureStateDir(dir); err != nil {
		return err
	}
	lockPath := s.lockPath()
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, app.PrivateFileMode)
	if err != nil {
		return fmt.Errorf("open state lock file %s: %w", lockPath, err)
	}
	defer func() { _ = f.Close() }()

	if err := f.Chmod(app.PrivateFileMode); err != nil {
		return fmt.Errorf("chmod state lock file %s: %w", lockPath, err)
	}
	if err := flockRetry(int(f.Fd()), unix.LOCK_EX); err != nil {
		return fmt.Errorf("acquire exclusive lock %s: %w", lockPath, err)
	}
	defer func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }()
	return fn()
}

// WithLock 在独占文件锁（LOCK_EX）保护下执行多步骤临界区操作。
// 回调内不得再次调用会申请 Store 锁的方法，以免同一 goroutine 自锁。
func (s *Store) WithLock(fn func() error) error {
	if fn == nil {
		return nil
	}
	return s.withExclusiveLock(fn)
}

// Update 在独占文件锁保护下原子执行 Load -> mutate -> Validate -> Save。
func (s *Store) Update(fn func(*State) error) (*State, error) {
	if fn == nil {
		return nil, fmt.Errorf("%w: update callback is nil", ErrValidation)
	}
	var updated *State
	err := s.withExclusiveLock(func() error {
		st, err := s.loadLocked()
		if err != nil {
			return err
		}
		if err := fn(st); err != nil {
			return err
		}
		if err := s.saveLocked(st); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// Load 读取 state.json（持有共享锁 LOCK_SH），执行版本校验与结构校验。文件不存在时返回 ErrNotFound。
func (s *Store) Load() (*State, error) {
	var st *State
	err := s.withSharedLock(func() error {
		var loadErr error
		st, loadErr = s.loadLocked()
		return loadErr
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

func (s *Store) loadLocked() (*State, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, s.path)
		}
		return nil, fmt.Errorf("read state file %s: %w", s.path, err)
	}
	return ParseAndValidate(raw)
}

func ParseAndValidate(raw []byte) (*State, error) {
	migrated, err := Migrate(raw)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(migrated, &st); err != nil {
		return nil, fmt.Errorf("%w: decode state json: %v", ErrValidation, err)
	}
	if st.CustomOverride == nil {
		st.CustomOverride = map[string]any{}
	}
	if err := st.Validate(); err != nil {
		return nil, err
	}
	return &st, nil
}

// Save 在独占锁保护下校验状态并以原子方式（0755 目录 + 0600 同目录临时文件 + Sync + Rename + 目录 fsync）写入磁盘。
func (s *Store) Save(st *State) error {
	return s.withExclusiveLock(func() error {
		return s.saveLocked(st)
	})
}

func (s *Store) saveLocked(st *State) error {
	if err := st.Validate(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := ensureStateDir(dir); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(app.PrivateFileMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp state file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace state file %s: %w", s.path, err)
	}
	committed = true
	syncDirBestEffort(dir)
	return nil
}

func syncDirBestEffort(dir string) {
	df, err := os.Open(dir)
	if err != nil {
		return
	}
	defer func() { _ = df.Close() }()
	_ = df.Sync()
}

func (s *Store) Export(w io.Writer, opts ExportOptions) error {
	st, err := s.Load()
	if err != nil {
		return err
	}
	if opts.Redact {
		st, err = st.RedactedCopy()
		if err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal exported state: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write exported state: %w", err)
	}
	return nil
}

func (s *Store) Import(r io.Reader) (*State, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxImportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read import payload: %w", err)
	}
	if len(raw) > maxImportBytes {
		return nil, fmt.Errorf("%w: import payload exceeds maximum size of %d bytes", ErrValidation, maxImportBytes)
	}
	st, err := ParseAndValidate(raw)
	if err != nil {
		return nil, err
	}
	if err := s.Save(st); err != nil {
		return nil, err
	}
	return st, nil
}
