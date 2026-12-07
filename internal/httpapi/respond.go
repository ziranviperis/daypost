// Package httpapi 是协议层：只做请求解析、鉴权调用与响应编码，不承载业务规则。
package httpapi

import (
	"encoding/json"
	"net/http"

	"daypost/internal/domain"
)

type errorPayload struct {
	Code string            `json:"code"`
	Meta map[string]string `json:"meta,omitempty"`
}

type errorBody struct {
	Error errorPayload `json:"error"`
}

// writeJSON 输出 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError 输出统一的错误结构：只有机器可读的 code 与参数，没有面向用户的文案。
func writeError(w http.ResponseWriter, status int, code string, meta map[string]string) {
	writeJSON(w, status, errorBody{Error: errorPayload{Code: code, Meta: meta}})
}

// statusForCode 把业务错误码映射为 HTTP 状态码。
func statusForCode(code string) int {
	switch code {
	case domain.CodeInvalidCredentials, domain.CodeUnauthorized:
		return http.StatusUnauthorized
	case domain.CodeAccountDisabled, domain.CodeForbidden, domain.CodeCSRFFailed:
		return http.StatusForbidden
	case domain.CodePayloadInvalid, domain.CodeDateInvalid:
		return http.StatusBadRequest
	case domain.CodeFieldRequired, domain.CodeFieldTooLong, domain.CodeDateFuture, domain.CodeOutOfWindow:
		return http.StatusUnprocessableEntity
	case domain.CodeNotFound:
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

// fail 把任意错误转换为 HTTP 响应；非领域错误一律视为内部错误并记录日志。
func (d Deps) fail(w http.ResponseWriter, r *http.Request, err error) {
	if domainErr, ok := domain.AsError(err); ok {
		status := statusForCode(domainErr.Code)
		if status >= http.StatusInternalServerError {
			d.Logger.Error("请求处理失败", "method", r.Method, "path", r.URL.Path, "error", err)
		}
		writeError(w, status, domainErr.Code, domainErr.Meta)
		return
	}
	d.Logger.Error("请求处理失败", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, domain.CodeInternal, nil)
}

// decodeJSON 解析请求体，限制体积并拒绝未知字段。
func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
