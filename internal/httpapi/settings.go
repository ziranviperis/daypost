package httpapi

import (
	"net/http"
	"net/url"
	"strings"

	"daypost/internal/auth"
	"daypost/internal/domain"
)

type settingsPageData struct {
	baseData
	Error string
}

func (d Deps) handleSettingsPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	d.renderPage(w, http.StatusOK, "settings", settingsPageData{baseData: d.base(user, "设置", "")})
}

func (d Deps) handleChangePassword(w http.ResponseWriter, r *http.Request, user *domain.User) {
	current := r.PostFormValue("current")
	newPassword := r.PostFormValue("new")
	confirm := r.PostFormValue("confirm")

	fail := func(msg string) {
		d.renderPage(w, http.StatusBadRequest, "settings", settingsPageData{
			baseData: d.base(user, "设置", ""),
			Error:    msg,
		})
	}

	record, err := d.Store.AuthByUsername(r.Context(), user.Username)
	if err != nil || record == nil {
		d.Logger.Error("读取用户失败", "user_id", user.ID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	matched, err := d.Passwords.Verify(record.PasswordHash, current)
	if err != nil || !matched {
		fail("当前密码不正确")
		return
	}
	if newPassword == "" {
		fail("新密码不能为空")
		return
	}
	if len([]rune(newPassword)) < 6 {
		fail("新密码至少需要 6 位")
		return
	}
	if newPassword != confirm {
		fail("两次输入的新密码不一致")
		return
	}

	hash, err := d.Passwords.Hash(newPassword)
	if err != nil {
		d.Logger.Error("生成口令哈希失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if err := d.Store.UpdatePassword(r.Context(), user.ID, hash, auth.Algorithm); err != nil {
		d.Logger.Error("更新口令失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if err := d.Store.DeleteSessionsForUser(r.Context(), user.ID); err != nil {
		d.Logger.Warn("清理会话失败", "error", err)
	}
	d.clearSessionCookie(w)
	d.audit(r, user.ID, "auth.password", "user", user.Username)
	http.Redirect(w, r, "/login?u="+url.QueryEscape(user.Username), http.StatusSeeOther)
}

// handleSwitchAccount 退出当前账号并跳到登录页（预填用户名），用于账号快捷切换。
func (d Deps) handleSwitchAccount(w http.ResponseWriter, r *http.Request, user *domain.User) {
	username := strings.TrimSpace(r.PostFormValue("username"))
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		if err := d.Sessions.Revoke(r.Context(), cookie.Value); err != nil {
			d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
		}
	}
	d.clearSessionCookie(w)
	http.Redirect(w, r, "/login?u="+url.QueryEscape(username), http.StatusSeeOther)
}
