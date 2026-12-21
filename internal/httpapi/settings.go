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
	Force bool
}

func (d Deps) handleSettingsPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	d.renderPage(w, http.StatusOK, "settings", settingsPageData{
		baseData: d.base(r, user, "设置", ""),
		Force:    user.MustChangePassword || r.URL.Query().Get("force") == "1",
	})
}

func (d Deps) handleChangePassword(w http.ResponseWriter, r *http.Request, user *domain.User) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	current := r.PostFormValue("current")
	newPassword := r.PostFormValue("new")
	confirm := r.PostFormValue("confirm")

	fail := func(msg string) {
		d.renderPage(w, http.StatusBadRequest, "settings", settingsPageData{
			baseData: d.base(r, user, "设置", ""),
			Error:    msg,
			Force:    user.MustChangePassword,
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
	if err := auth.ValidatePassword(newPassword); err != nil {
		fail(err.Error())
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
	if err := d.Store.UpdatePassword(r.Context(), user.ID, hash, auth.Algorithm, false); err != nil {
		d.Logger.Error("更新口令失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if err := d.Store.DeleteSessionsForUser(r.Context(), user.ID); err != nil {
		d.Logger.Warn("清理会话失败", "error", err)
	}
	d.forgetSwitchAccount(w, r, func(acc switchAccount) bool { return acc.Username == user.Username })
	d.clearSessionCookie(w)
	d.audit(r, user.ID, "auth.password", "user", user.Username)
	http.Redirect(w, r, "/login?u="+url.QueryEscape(user.Username), http.StatusSeeOther)
}

// handleSwitchAccount 直接切换到本浏览器里已登录过的另一个账号（无需密码）。
// 如果目标账号的会话已失效，则退出当前账号并回到登录页。
func (d Deps) handleSwitchAccount(w http.ResponseWriter, r *http.Request, user *domain.User) {
	username := strings.TrimSpace(r.PostFormValue("username"))
	accounts := d.readSwitchAccounts(r)

	targetIndex := -1
	for i := range accounts {
		if accounts[i].Username == username {
			targetIndex = i
			break
		}
	}
	if targetIndex >= 0 {
		target := accounts[targetIndex]
		nextUser, err := d.Sessions.Authenticate(r.Context(), target.Token)
		if err != nil {
			d.Logger.Error("校验切换目标会话失败", "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if nextUser != nil && nextUser.IsActive() {
			d.setSessionCookie(w, target.Token, d.Clock.Now().Add(d.Sessions.TTL()))
			d.audit(r, user.ID, "auth.switch", "user", nextUser.Username)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		// 目标账号的登录状态已过期/失效，从记录里移除后走登录页兜底
		accounts = append(accounts[:targetIndex], accounts[targetIndex+1:]...)
	}

	activeToken := ""
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		activeToken = cookie.Value
		if err := d.Sessions.Revoke(r.Context(), activeToken); err != nil {
			d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
		}
	}
	if activeToken != "" {
		kept := make([]switchAccount, 0, len(accounts))
		for _, acc := range accounts {
			if acc.Token != activeToken {
				kept = append(kept, acc)
			}
		}
		accounts = kept
	}
	d.writeSwitchAccounts(w, accounts)
	d.clearSessionCookie(w)
	http.Redirect(w, r, "/login?u="+url.QueryEscape(username), http.StatusSeeOther)
}
