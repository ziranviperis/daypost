package httpapi

import (
	"net/http"
	"strings"

	"daypost/internal/auth"
	"daypost/internal/domain"
	"daypost/internal/store"
)

type loginPageData struct {
	baseData
	Error    string
	Username string
}

func (d Deps) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if user, err := d.currentUser(r); err == nil && user != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d.renderPage(w, http.StatusOK, "login", loginPageData{
		baseData: baseData{Title: "登录", Debug: d.Debug, WrapClass: " wrap--auth"},
	})
}

func (d Deps) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		d.renderErrorPage(w, http.StatusForbidden, "请求来源校验失败，请刷新页面后重试")
		return
	}
	if err := r.ParseForm(); err != nil {
		d.renderErrorPage(w, http.StatusBadRequest, "请求内容格式不正确")
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")

	fail := func(msg string) {
		d.renderPage(w, http.StatusUnauthorized, "login", loginPageData{
			baseData: baseData{Title: "登录", Debug: d.Debug, WrapClass: " wrap--auth"},
			Error:    msg,
			Username: username,
		})
	}

	if username == "" || password == "" {
		fail("请输入账号和密码")
		return
	}

	record, err := d.Store.AuthByUsername(r.Context(), username)
	if err != nil {
		d.Logger.Error("读取用户失败", "username", username, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if record == nil {
		// 账号不存在时也执行一次等价耗时的哈希校验，避免通过响应时间探测账号是否存在。
		d.Passwords.DummyVerify(password)
		fail("账号或密码不正确")
		return
	}

	matched, err := d.Passwords.Verify(record.PasswordHash, password)
	if err != nil {
		d.Logger.Error("校验口令失败", "username", username, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if !matched {
		fail("账号或密码不正确")
		return
	}
	if record.User.Status != domain.UserActive {
		fail("该账号已被禁用，请联系管理员")
		return
	}

	token, expiresAt, err := d.Sessions.Issue(r.Context(), record.User.ID, clientIP(r), r.UserAgent())
	if err != nil {
		d.Logger.Error("创建会话失败", "user_id", record.User.ID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	d.setSessionCookie(w, token, expiresAt)

	if err := d.Store.TouchLogin(r.Context(), record.User.ID, d.Clock.Now()); err != nil {
		d.Logger.Warn("更新登录时间失败", "user_id", record.User.ID, "error", err)
	}
	d.audit(r, record.User.ID, "auth.login", "user", record.User.Username)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (d Deps) handleLogout(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		if err := d.Sessions.Revoke(r.Context(), cookie.Value); err != nil {
			d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
		}
	}
	d.clearSessionCookie(w)
	d.audit(r, user.ID, "auth.logout", "user", user.Username)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (d Deps) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": d.Version})
}

func (d Deps) handleNotFound(w http.ResponseWriter, r *http.Request) {
	d.renderErrorPage(w, http.StatusNotFound, "页面不存在")
}

// audit 写审计日志；审计失败只记录告警，不影响主流程。
func (d Deps) audit(r *http.Request, actorID int64, action, targetType, targetID string) {
	params := store.AuditParams{
		ActorID:    &actorID,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		IP:         clientIP(r),
	}
	if err := d.Store.Audit(r.Context(), params); err != nil {
		d.Logger.Warn("写入审计日志失败", "action", action, "error", err)
	}
}
