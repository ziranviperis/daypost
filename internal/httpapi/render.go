package httpapi

import (
	"encoding/json"
	"html/template"
	"net/http"

	"daypost/internal/domain"
	"daypost/internal/webui"
)

// baseData 是每个页面模板都有的公共字段。
type baseData struct {
	Title            string
	User             *domain.User
	Avatar           template.HTML
	Active           string
	Debug            bool
	WrapClass        string
	CanManageGroups  bool
	CanManageMembers bool
	// SwitchAccounts 是本浏览器里已登录、可直接快捷切换的其他账号。
	SwitchAccounts []string
}

func (d Deps) base(r *http.Request, user *domain.User, title, active string) baseData {
	b := baseData{Title: title, Active: active, Debug: d.Debug}
	if user != nil {
		b.User = user
		b.Avatar = webui.AvatarSVG(user.Username)
		b.CanManageGroups = !user.MustChangePassword && user.HasPermission(domain.PermReportViewGroup)
		b.CanManageMembers = !user.MustChangePassword && user.HasPermission(domain.PermAdminUsers)
		if !user.MustChangePassword {
			for _, acc := range d.readSwitchAccounts(r) {
				if acc.Username != "" && acc.Username != user.Username {
					b.SwitchAccounts = append(b.SwitchAccounts, acc.Username)
				}
			}
		}
	}
	return b
}

// renderPage 渲染模板并写入响应。
func (d Deps) renderPage(w http.ResponseWriter, status int, page string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := d.Web.Render(w, page, data); err != nil {
		d.Logger.Error("渲染页面失败", "page", page, "error", err)
	}
}

// errorPageData 是错误页的数据。
type errorPageData struct {
	baseData
	Message string
}

// renderErrorPage 渲染一个简单的错误页。
func (d Deps) renderErrorPage(w http.ResponseWriter, status int, message string) {
	d.renderPage(w, status, "error", errorPageData{
		baseData: baseData{Title: "出错了", Debug: d.Debug},
		Message:  message,
	})
}

// writeJSON 输出 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeJSONError 输出机器可读的错误结构。
func writeJSONError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code}})
}

// errorText 把领域错误翻译成界面上的中文提示。
func errorText(err error) string {
	if de, ok := domain.AsError(err); ok {
		switch de.Code {
		case domain.CodeInvalidCredentials:
			return "账号或密码不正确"
		case domain.CodeAccountDisabled:
			return "该账号已被禁用，请联系管理员"
		case domain.CodeFieldRequired:
			return "「" + de.Meta["field_label"] + "」不能为空"
		case domain.CodeFieldTooLong:
			return "「" + de.Meta["field_label"] + "」超出 " + de.Meta["max"] + " 字上限"
		case domain.CodeDateFuture:
			return "不能提交未来日期的报告"
		case domain.CodeOutOfWindow:
			return "已超出可补交的期限"
		case domain.CodeUnauthorized:
			return "请先登录"
		case domain.CodeForbidden:
			return "没有权限执行该操作"
		default:
			return "操作失败，请稍后重试"
		}
	}
	return "服务器内部错误，请稍后重试"
}
