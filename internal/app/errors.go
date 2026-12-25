package app

import (
	"errors"
	"fmt"
)

// 稳定 CLI 退出码契约（供自动化脚本与编排器判断失败类别）。
const (
	ExitOK         = 0
	ExitSystem     = 1
	ExitUsage      = 2
	ExitValidation = 3
	ExitNotFound   = 4
)

// AppError 携带机器可读错误码与稳定退出码的应用层错误。
type AppError struct {
	Code     string
	Message  string
	ExitCode int
	Err      error
}

// Error 返回人类可读的错误消息。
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

// Unwrap 保留底层错误链，便于 errors.Is / errors.As 判定。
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

// SystemError 构造系统或 I/O 错误（退出码 1）。
func SystemError(code, message string, err error) *AppError {
	return &AppError{
		Code:     code,
		Message:  message,
		ExitCode: ExitSystem,
		Err:      err,
	}
}

// AsAppError 将任意错误规范化为 *AppError；未知错误映射为 ExitSystem。
func AsAppError(err error) *AppError {
	if err == nil {
		return nil
	}
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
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
