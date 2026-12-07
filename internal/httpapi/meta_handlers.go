package httpapi

import (
	"net/http"
	"strings"

	"daypost/internal/domain"
)

// handleHealth 健康检查，供容器与反代探活。
func (d Deps) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": d.Version})
}

// handleUIStrings 返回全部界面文案，供前端刷新使用。
func (d Deps) handleUIStrings(w http.ResponseWriter, r *http.Request) {
	texts, err := d.Store.UIStrings(r.Context())
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"strings": texts})
}

// handleReportFields 返回报告字段定义（标签、占位提示、是否必填等）。
func (d Deps) handleReportFields(w http.ResponseWriter, r *http.Request, user *domain.User) {
	fields, err := d.Store.Fields(r.Context())
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fields": toFieldPayloads(fields)})
}

// handleIndex 渲染首页并注入启动数据（界面文案与服务端日期）。
//
// 界面文案随首页一起下发，既省掉一次往返，也让「接口挂了还能看到正确提示文字」成立。
func (d Deps) handleIndex(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/assets/") {
		writeError(w, http.StatusNotFound, domain.CodeNotFound, nil)
		return
	}

	texts, err := d.Store.UIStrings(r.Context())
	if err != nil {
		d.fail(w, r, err)
		return
	}

	html, err := d.Web.IndexHTML(map[string]any{
		"version": d.Version,
		"strings": texts,
		"today":   d.Reports.Today(),
	})
	if err != nil {
		d.fail(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
}

// handleAPINotFound 保证未定义的接口路径返回 JSON 404，而不是被首页兜住。
func (d Deps) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, domain.CodeNotFound, nil)
}
