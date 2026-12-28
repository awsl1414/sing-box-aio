package app

import (
	"encoding/json"
	"fmt"
	"io"
)

type BuildInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
}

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

func WriteJSONOK(w io.Writer, data any) error {
	return WriteJSON(w, JSONResponse{
		OK:   true,
		Data: data,
	})
}

func WriteJSONError(w io.Writer, err error) error {
	if err == nil {
		return WriteJSON(w, JSONResponse{
			OK: false,
			Error: &ErrorDetail{
				Code:    "internal_error",
				Message: "unknown error",
			},
		})
	}
	appErr := AsAppError(err)
	return WriteJSON(w, JSONResponse{
		OK: false,
		Error: &ErrorDetail{
			Code:    appErr.Code,
			Message: appErr.Error(),
		},
	})
}
