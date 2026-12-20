package httpapi

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"daypost/internal/auth"
	"daypost/internal/domain"
	"daypost/internal/store"
)

type loginPageData struct {
	baseData
	Error      string
	Username   string
	AddAccount bool
}

// loginLimiter 按客户端 IP 记录连续登录失败次数，达到阈值后锁定一段时间。
// 纯内存实现：单实例部署足够，进程重启清零。
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string]*loginFailure
}

type loginFailure struct {
	count int
	until time.Time
}

const (
	loginMaxFailures = 5
	loginLockWindow  = 15 * time.Minute
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: map[string]*loginFailure{}}
}

// blocked 判断该 IP 当前是否处于锁定状态。
func (l *loginLimiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.failures[ip]
	if !ok {
		return false
	}
	if !entry.until.IsZero() {
		if now.After(entry.until) {
			delete(l.failures, ip)
			return false
		}
		return true
	}
	return false
}

// fail 记录一次失败；达到阈值后开始锁定。
func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.failures[ip]
	if !ok {
		entry = &loginFailure{}
		l.failures[ip] = entry
	}
	entry.count++
	if entry.count >= loginMaxFailures {
		entry.until = now.Add(loginLockWindow)
	}
}

// reset 在登录成功后清除该 IP 的失败记录。
func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, ip)
}

func (d Deps) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	addAccount := r.URL.Query().Get("add") == "1"
	if user, err := d.currentUser(r); err == nil && user != nil && !addAccount {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	title := "登录"
	if addAccount {
		title = "添加账号"
	}
	d.renderPage(w, http.StatusOK, "login", loginPageData{
		baseData:   baseData{Title: title, Debug: d.Debug, WrapClass: " wrap--auth"},
		Username:   r.URL.Query().Get("u"),
		AddAccount: addAccount,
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
	ip := d.clientIP(r)
	now := d.Clock.Now()
	addAccount := r.URL.Query().Get("add") == "1" || r.PostFormValue("add") == "1"

	loginTitle := "登录"
	if addAccount {
		loginTitle = "添加账号"
	}

	if d.loginLimit != nil && d.loginLimit.blocked(ip, now) {
		d.renderPage(w, http.StatusTooManyRequests, "login", loginPageData{
			baseData:   baseData{Title: loginTitle, Debug: d.Debug, WrapClass: " wrap--auth"},
			Error:      "尝试次数过多，请稍后再试",
			Username:   username,
			AddAccount: addAccount,
		})
		return
	}

	fail := func(msg string) {
		if d.loginLimit != nil {
			d.loginLimit.fail(ip, now)
		}
		d.renderPage(w, http.StatusUnauthorized, "login", loginPageData{
			baseData:   baseData{Title: loginTitle, Debug: d.Debug, WrapClass: " wrap--auth"},
			Error:      msg,
			Username:   username,
			AddAccount: addAccount,
		})
	}

	if username == "" || password == "" {
		d.renderPage(w, http.StatusUnauthorized, "login", loginPageData{
			baseData:   baseData{Title: loginTitle, Debug: d.Debug, WrapClass: " wrap--auth"},
			Error:      "请输入账号和密码",
			Username:   username,
			AddAccount: addAccount,
		})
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

	token, expiresAt, err := d.Sessions.Issue(r.Context(), record.User.ID, ip, r.UserAgent())
	if err != nil {
		d.Logger.Error("创建会话失败", "user_id", record.User.ID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if d.loginLimit != nil {
		d.loginLimit.reset(ip)
	}
	d.setSessionCookie(w, token, expiresAt)
	d.rememberSwitchAccount(w, r, record.User.Username, token)

	if err := d.Store.TouchLogin(r.Context(), record.User.ID, d.Clock.Now()); err != nil {
		d.Logger.Warn("更新登录时间失败", "user_id", record.User.ID, "error", err)
	}
	d.audit(r, record.User.ID, "auth.login", "user", record.User.Username)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (d Deps) handleLogout(w http.ResponseWriter, r *http.Request, user *domain.User) {
	activeToken := ""
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		activeToken = cookie.Value
		if err := d.Sessions.Revoke(r.Context(), activeToken); err != nil {
			d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
		}
	}
	if activeToken != "" {
		d.forgetSwitchAccount(w, r, func(acc switchAccount) bool { return acc.Token == activeToken })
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
		IP:         d.clientIP(r),
	}
	if err := d.Store.Audit(r.Context(), params); err != nil {
		d.Logger.Warn("写入审计日志失败", "action", action, "error", err)
	}
}
