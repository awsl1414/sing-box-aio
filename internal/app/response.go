package app

import (
	"encoding/json"
	"fmt"
	"io"
)

// BuildInfo 描述二进制构建与版本元数据。
type BuildInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
}

// ErrorDetail 描述 JSON 错误响应中的错误详情。
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// JSONResponse 是 --json 模式下的统一响应信封。
type JSONResponse struct {
	OK    bool         `json:"ok"`
	Data  any          `json:"data,omitempty"`
	Error *ErrorDetail `json:"error,omitempty"`
}

// WriteJSON 将任意值以格式化 JSON 写入 w。
func WriteJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json response: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write json response: %w", err)
	}
	return nil
}

// WriteJSONOK 写入成功 JSON 响应 {"ok": true, "data": ...}。
func WriteJSONOK(w io.Writer, data any) error {
	return WriteJSON(w, JSONResponse{
		OK:   true,
		Data: data,
	})
}

// WriteJSONError 写入失败 JSON 响应 {"ok": false, "error": {"code": ..., "message": ...}}。
func WriteJSONError(w io.Writer, err error) error {
	appErr := AsAppError(err)
	return WriteJSON(w, JSONResponse{
		OK: false,
		Error: &ErrorDetail{
			Code:    appErr.Code,
			Message: appErr.Error(),
		},
	})
}
