package httpapi

import (
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
)

type fieldView struct {
	Key         string
	Label       string
	Placeholder string
	Kind        string
	Required    bool
	MaxLength   int
	Value       string
	Raw         string
	HTML        template.HTML
	Tall        bool
}

type reportData struct {
	baseData
	Date      string
	DateLabel string
	Heading   string
	Subtitle  string
	Fields    []fieldView
	Error     string
}

func (d Deps) handleReportToday(w http.ResponseWriter, r *http.Request, user *domain.User) {
	http.Redirect(w, r, "/report/"+d.Reports.Today(), http.StatusSeeOther)
}

func (d Deps) handleReportPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	date := r.PathValue("date")
	if !validDate(date) {
		d.renderErrorPage(w, http.StatusNotFound, "日期格式不正确")
		return
	}
	today := d.Reports.Today()
	if date > today {
		d.renderErrorPage(w, http.StatusBadRequest, "不能提交未来日期的报告")
		return
	}

	view, err := d.Reports.Get(r.Context(), user, date)
	if err != nil {
		d.Logger.Error("读取报告失败", "user_id", user.ID, "date", date, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	blocks := view.Blocks
	if blocks == nil {
		blocks = map[string]string{}
	}
	// 用户草稿（一个用户一份，不分日期）：有草稿就优先回填
	if draftBlocks, ok, err := d.Reports.LoadDraft(r.Context(), user); err != nil {
		d.Logger.Warn("读取草稿失败", "user_id", user.ID, "error", err)
	} else if ok && len(draftBlocks) > 0 {
		blocks = draftBlocks
	}
	d.renderReportPage(w, r, user, date, view.Fields, blocks, http.StatusOK, "")
}

type draftRequest struct {
	Blocks map[string]string `json:"blocks"`
}

// handleSaveDraft 保存用户草稿：一个用户只保留一份，与日期无关。
func (d Deps) handleSaveDraft(w http.ResponseWriter, r *http.Request, user *domain.User) {
	var req draftRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req.Blocks == nil {
		writeJSONError(w, http.StatusBadRequest, domain.CodePayloadInvalid)
		return
	}
	if err := d.Reports.SaveDraft(r.Context(), user, req.Blocks); err != nil {
		d.Logger.Error("保存草稿失败", "user_id", user.ID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, domain.CodeInternal)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// renderReportPage 渲染提交/修改表单。blocks 是当前要回填的内容。
func (d Deps) renderReportPage(w http.ResponseWriter, r *http.Request, user *domain.User, date string, fields []domain.Field, blocks map[string]string, status int, formErr string) {
	existing, err := d.Store.ReportByUserDate(r.Context(), user.ID, date)
	if err != nil {
		d.Logger.Error("读取报告失败", "user_id", user.ID, "date", date, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	data := reportData{
		baseData:  d.base(r, user, "报告提交", "report"),
		Date:      date,
		DateLabel: dateLabel(date, d.Reports.Location),
		Error:     formErr,
	}
	if existing != nil {
		data.Heading = "修改报告"
		data.Subtitle = "修改后提交会覆盖当前版本"
	} else {
		data.Heading = "提交报告"
		data.Subtitle = "请填写以下内容，完成后点击提交"
	}

	for _, f := range fields {
		value := blocks[f.Key]
		v := fieldView{
			Key:         f.Key,
			Label:       f.Label,
			Placeholder: f.Placeholder,
			Kind:        f.Kind,
			Required:    f.Required,
			MaxLength:   f.MaxLength,
			// 四个字段都是富文本编辑器；内容量大的字段（学习内容）给更高的初始高度
			Tall: f.MaxLength >= 10000,
			Raw:  value,
			HTML: template.HTML(report.RenderHTML(value)),
		}
		data.Fields = append(data.Fields, v)
	}
	d.renderPage(w, status, "report", data)
}

func (d Deps) handleSubmit(w http.ResponseWriter, r *http.Request, user *domain.User) {
	date := r.PathValue("date")
	if !validDate(date) {
		d.renderErrorPage(w, http.StatusNotFound, "日期格式不正确")
		return
	}
	today := d.Reports.Today()
	if date > today {
		d.renderErrorPage(w, http.StatusBadRequest, "不能提交未来日期的报告")
		return
	}
	if date == today {
		if !user.HasPermission(domain.PermReportSubmit) {
			d.renderErrorPage(w, http.StatusForbidden, "没有权限提交报告")
			return
		}
	} else if !user.HasPermission(domain.PermReportBackfill) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限补交报告")
		return
	}

	if err := r.ParseForm(); err != nil {
		d.renderErrorPage(w, http.StatusBadRequest, "请求内容格式不正确")
		return
	}

	fields, err := d.Store.Fields(r.Context())
	if err != nil {
		d.Logger.Error("读取字段定义失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	blocks := make(map[string]string, len(fields))
	for _, f := range fields {
		blocks[f.Key] = r.PostFormValue("blocks." + f.Key)
	}

	if _, err := d.Reports.Submit(r.Context(), user, date, blocks); err != nil {
		if _, ok := domain.AsError(err); ok {
			d.renderReportPage(w, r, user, date, fields, blocks, http.StatusUnprocessableEntity, errorText(err))
			return
		}
		d.Logger.Error("提交报告失败", "user_id", user.ID, "date", date, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	d.audit(r, user.ID, "report.submit", "report", date)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// dateLabel 生成「2026-12-08 星期一」。
func dateLabel(date string, loc *time.Location) string {
	t, err := time.ParseInLocation(domain.DateLayout, date, loc)
	if err != nil {
		return date
	}
	return t.Format(domain.DateLayout) + " " + weekdayNames[t.Weekday()]
}
