package httpapi

import (
	"net/http"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
)

type fieldPayload struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Required    bool   `json:"required"`
	MaxLength   int    `json:"max_length"`
}

type reportPayload struct {
	Version     int    `json:"version"`
	FillType    string `json:"fill_type"`
	Status      string `json:"status"`
	SubmittedAt string `json:"submitted_at"`
}

type reportViewPayload struct {
	Date   string            `json:"date"`
	Today  string            `json:"today"`
	Fields []fieldPayload    `json:"fields"`
	Report *reportPayload    `json:"report"`
	Blocks map[string]string `json:"blocks"`
}

type submitRequest struct {
	Blocks map[string]string `json:"blocks"`
}

// handleTodayReport 返回今日报告视图（不存在时正文为空）。
func (d Deps) handleTodayReport(w http.ResponseWriter, r *http.Request, user *domain.User) {
	date := d.Reports.Today()
	view, err := d.Reports.Get(r.Context(), user, date)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d.toReportView(view))
}

// handleReportByDate 按日期返回报告视图。
func (d Deps) handleReportByDate(w http.ResponseWriter, r *http.Request, user *domain.User) {
	view, err := d.Reports.Get(r.Context(), user, r.PathValue("date"))
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d.toReportView(view))
}

// handleSubmitReport 提交或重新提交某日报告。
func (d Deps) handleSubmitReport(w http.ResponseWriter, r *http.Request, user *domain.User) {
	var request submitRequest
	if err := decodeJSON(w, r, &request); err != nil {
		d.fail(w, r, domain.NewError(domain.CodePayloadInvalid))
		return
	}
	if request.Blocks == nil {
		d.fail(w, r, domain.NewError(domain.CodePayloadInvalid))
		return
	}

	date := r.PathValue("date")
	view, err := d.Reports.Submit(r.Context(), user, date, request.Blocks)
	if err != nil {
		d.fail(w, r, err)
		return
	}

	d.recordAudit(r, "report.submit", "report", date, view.Report.FillType)
	writeJSON(w, http.StatusOK, d.toReportView(view))
}

// toFieldPayloads 把字段定义转换为响应结构。
func toFieldPayloads(fields []domain.Field) []fieldPayload {
	payload := make([]fieldPayload, 0, len(fields))
	for _, field := range fields {
		payload = append(payload, fieldPayload{
			Key:         field.Key,
			Label:       field.Label,
			Placeholder: field.Placeholder,
			Required:    field.Required,
			MaxLength:   field.MaxLength,
		})
	}
	return payload
}

// toReportView 把领域视图转换为响应结构。
func (d Deps) toReportView(view *report.View) reportViewPayload {
	payload := reportViewPayload{
		Date:   view.Date,
		Today:  d.Reports.Today(),
		Fields: toFieldPayloads(view.Fields),
		Blocks: view.Blocks,
	}
	if view.Report != nil {
		payload.Report = &reportPayload{
			Version:     view.Report.Version,
			FillType:    view.Report.FillType,
			Status:      domain.StatusSubmitted,
			SubmittedAt: view.Report.SubmittedAt.UTC().Format(time.RFC3339),
		}
	}
	if payload.Blocks == nil {
		payload.Blocks = map[string]string{}
	}
	return payload
}
