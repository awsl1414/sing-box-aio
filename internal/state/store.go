package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type ExportOptions struct {
	Redact bool
}

// Store 负责 state.json 的原子读写、迁移校验与导入导出。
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

// Load 读取 state.json，执行版本迁移与结构校验。文件不存在时返回 ErrNotFound。
func (s *Store) Load() (*State, error) {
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

// Save 校验状态并以原子方式（0700 目录 + 0600 同目录临时文件 + Sync + Rename）写入磁盘。
func (s *Store) Save(st *State) error {
	if err := st.Validate(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state directory %s: %w", dir, err)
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

	if err := tmp.Chmod(0o600); err != nil {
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
	return nil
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
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read import payload: %w", err)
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
