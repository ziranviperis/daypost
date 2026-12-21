package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"strconv"

	"daypost/internal/domain"
)

func (d Deps) handleUpload(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.CanSubmit() {
		writeJSONError(w, http.StatusForbidden, domain.CodeForbidden)
		return
	}
	if d.Attachments == nil {
		writeJSONError(w, http.StatusInternalServerError, domain.CodeInternal)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, domain.CodeUploadTooLarge)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, domain.CodeUploadInvalid)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, domain.CodeUploadInvalid)
		return
	}

	att, err := d.Attachments.Save(r.Context(), user.ID, header.Filename, data)
	if err != nil {
		if de, ok := domain.AsError(err); ok {
			status := http.StatusBadRequest
			if de.Code == domain.CodeUploadTooLarge {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSONError(w, status, de.Code)
			return
		}
		d.Logger.Error("保存附件失败", "user_id", user.ID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, domain.CodeInternal)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"url":  fmt.Sprintf("/a/%d", att.ID),
		"name": att.Filename,
	})
}

func (d Deps) handleAttachment(w http.ResponseWriter, r *http.Request, user *domain.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "附件不存在")
		return
	}
	att, err := d.Store.AttachmentByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取附件失败", "id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if att == nil {
		d.renderErrorPage(w, http.StatusNotFound, "附件不存在")
		return
	}

	allowed := att.UserID == user.ID
	if !allowed && user.HasPermission(domain.PermReportViewGroup) && att.ReportID != nil {
		// 教师权限由 user_roles.group_id 表示，不是 users.org_unit_id；
		// 并且非所有者只能读取已经绑定到正式报告的图片，避免读取草稿附件。
		if owner, err := d.Store.UserByID(r.Context(), att.UserID); err == nil && owner != nil &&
			owner.OrgUnitID != nil && d.canManageGroup(user, *owner.OrgUnitID) {
			allowed = true
		}
	}
	if !allowed && user.HasPermission(domain.PermAdminUsers) {
		allowed = true
	}
	if !allowed {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限查看该图片")
		return
	}

	data, err := d.Attachments.Open(att)
	if err != nil {
		d.Logger.Error("读取附件内容失败", "id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	w.Header().Set("Content-Type", att.Mime)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (d Deps) handleDebugReset(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.Debug {
		d.renderErrorPage(w, http.StatusNotFound, "页面不存在")
		return
	}
	if err := d.Store.ResetReports(r.Context()); err != nil {
		d.Logger.Error("重置演示数据失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if d.Attachments != nil {
		if err := d.Attachments.Cleanup(); err != nil {
			d.Logger.Warn("清理附件失败", "error", err)
		}
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
