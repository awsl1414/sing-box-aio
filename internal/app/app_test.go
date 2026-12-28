package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestPathConstants(t *testing.T) {
	paths := []string{
		DefaultStateDir,
		DefaultStatePath,
		DefaultCertsDir,
		DefaultSingBoxDir,
		DefaultConfigPath,
		DefaultWorkingDir,
		DefaultRulesetCacheDir,
		DefaultDashboardDir,
		DefaultCacheDBPath,
		DefaultSelfBinaryPath,
		DefaultCoreBinaryPath,
		DefaultBBRSysctlPath,
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			t.Errorf("path constant %q must be absolute", p)
		}
	}
	if SystemDirMode != 0o755 || PrivateFileMode != 0o600 || PublicCertMode != 0o644 || PrivateDirMode != 0o700 {
		t.Fatalf("unexpected permission constants: sys=%o privFile=%o pubCert=%o privDir=%o",
			SystemDirMode, PrivateFileMode, PublicCertMode, PrivateDirMode)
	}
}

func TestWriteJSONErrorNilSafe(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSONError(&buf, nil); err != nil {
		t.Fatalf("WriteJSONError(nil) failed: %v", err)
	}
	var resp JSONResponse
	if err := json.Unmarshal(buf.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%s)", err, buf.String())
	}
	if resp.OK || resp.Error == nil {
		t.Fatalf("expected ok=false with error detail, got %+v", resp)
	}
	if resp.Error.Code != "internal_error" || resp.Error.Message != "unknown error" {
		t.Fatalf("unexpected error detail: %+v", resp.Error)
	}
}

func TestAsAppError(t *testing.T) {
	if AsAppError(nil) != nil {
		t.Fatalf("expected nil for nil error")
	}

	// Bare and wrapped permission errors without *AppError map to PermissionError.
	for _, permErr := range []error{
		os.ErrPermission,
		syscall.EACCES,
		syscall.EPERM,
		fmt.Errorf("open secret: %w", os.ErrPermission),
	} {
		got := AsAppError(permErr)
		if got.ExitCode != ExitPermission || got.Code != "permission_denied" {
			t.Errorf("AsAppError(%v) = code:%q exit:%d, want permission_denied/%d",
				permErr, got.Code, got.ExitCode, ExitPermission)
		}
		if got.Message != permErr.Error() {
			t.Errorf("AsAppError(%v).Message = %q, want %q", permErr, got.Message, permErr.Error())
		}
	}

	// Wrapped *AppError preserves Code, ExitCode, and outer context without mutating inner error.
	inner := NotFoundError("cfg_missing", "missing file", nil)
	wrapped := fmt.Errorf("load config: %w", inner)
	got := AsAppError(wrapped)
	if got.Code != "cfg_missing" || got.ExitCode != ExitNotFound {
		t.Fatalf("AsAppError(wrapped) = code:%q exit:%d, want cfg_missing/%d", got.Code, got.ExitCode, ExitNotFound)
	}
	if !strings.Contains(got.Message, "load config") || !strings.Contains(got.Message, "missing file") {
		t.Fatalf("AsAppError(wrapped).Message = %q, expected outer and inner context", got.Message)
	}
	if !errors.Is(got, inner) {
		t.Fatalf("AsAppError(wrapped) lost unwrap chain to inner error")
	}
	if inner.Message != "missing file" {
		t.Fatalf("AsAppError mutated inner AppError.Message to %q", inner.Message)
	}

	// Generic error maps to ExitSystem.
	gen := errors.New("boom")
	if appErr := AsAppError(gen); appErr.Code != "internal_error" || appErr.ExitCode != ExitSystem {
		t.Fatalf("AsAppError(generic) = %+v", appErr)
	}
}

func TestIsPermissionErrorWalksChain(t *testing.T) {
	perm := PermissionError("self_update_permission_denied", "cannot write", nil)
	wrappedInSys := SystemError("apply_failed", "apply failed", perm)
	deepWrapped := fmt.Errorf("outer: %w", wrappedInSys)
	joined := errors.Join(errors.New("other"), perm)

	for name, err := range map[string]error{
		"os.ErrPermission": os.ErrPermission,
		"EACCES":           syscall.EACCES,
		"EPERM":            syscall.EPERM,
		"direct":           perm,
		"inside SystemErr": wrappedInSys,
		"deep wrapped":     deepWrapped,
		"errors.Join":      joined,
	} {
		if !IsPermissionError(err) {
			t.Errorf("%s: expected IsPermissionError=true", name)
		}
	}

	for name, err := range map[string]error{
		"nil":       nil,
		"generic":   errors.New("nope"),
		"not_found": NotFoundError("nf", "missing", nil),
	} {
		if IsPermissionError(err) {
			t.Errorf("%s: expected IsPermissionError=false", name)
		}
	}
}
