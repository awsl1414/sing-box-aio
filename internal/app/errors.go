package app

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// 稳定 CLI 退出码契约（供自动化脚本与编排器判断失败类别）。
const (
	ExitOK         = 0
	ExitSystem     = 1
	ExitUsage      = 2
	ExitValidation = 3
	ExitNotFound   = 4
	ExitPermission = 5
)

// AppError 携带机器可读错误码与稳定退出码的应用层错误。
type AppError struct {
	Code     string
	Message  string
	ExitCode int
	Err      error
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// UsageError 构造参数或命令用法错误（退出码 2）。
func UsageError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitUsage,
		Err:      err,
	}
}

// ValidationError 构造校验失败错误（退出码 3）。
func ValidationError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitValidation,
		Err:      err,
	}
}

// NotFoundError 构造目标资源不存在错误（退出码 4）。
func NotFoundError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitNotFound,
		Err:      err,
	}
}

// PermissionError 构造权限不足错误（退出码 5）。
func PermissionError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitPermission,
		Err:      err,
	}
}

// IsPermissionError 判断错误链中是否表示权限不足（EACCES / EPERM / os.ErrPermission / ExitPermission）。
func IsPermissionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) {
		return true
	}
	return hasPermissionAppError(err)
}

func hasPermissionAppError(err error) bool {
	if err == nil {
		return false
	}
	if appErr, ok := err.(*AppError); ok && appErr != nil && appErr.ExitCode == ExitPermission {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return hasPermissionAppError(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if hasPermissionAppError(inner) {
				return true
			}
		}
	}
	return false
}

// SystemError 构造系统或 I/O 错误（退出码 1）。
func SystemError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitSystem,
		Err:      err,
	}
}

// AsAppError 将任意错误规范化为 *AppError；未知错误映射为 ExitSystem（裸权限错误映射为 ExitPermission）。
func AsAppError(err error) *AppError {
	if err == nil {
		return nil
	}
	var appErr *AppError
	if errors.As(err, &appErr) && appErr != nil {
		if err.Error() != appErr.Error() {
			return &AppError{
				Code:     appErr.Code,
				Message:  err.Error(),
				ExitCode: appErr.ExitCode,
				Err:      err,
			}
		}
		return appErr
	}
	if errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) {
		return PermissionError("permission_denied", fmt.Sprintf("%v", err), err)
	}
	return SystemError("internal_error", fmt.Sprintf("%v", err), err)
}

// ExitCodeOf 返回错误对应的稳定退出码；nil 返回 ExitOK。
func ExitCodeOf(err error) int {
	if err == nil {
		return ExitOK
	}
	return AsAppError(err).ExitCode
}
