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
	first time.Time
	until time.Time
}

const (
	// 账号维度是防撞库的主要边界；IP 维度阈值更高，避免 NAT/代理后
	// 一个人输错几次就把整个办公室锁住。
	loginMaxUserFailures = 5
	loginMaxIPFailures   = 20
	loginLockWindow      = 15 * time.Minute
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: map[string]*loginFailure{}}
}

func (l *loginLimiter) blocked(ip, username string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.isBlockedLocked("ip:"+ip, now) {
		return true
	}
	return username != "" && l.isBlockedLocked("user:"+strings.ToLower(username), now)
}

func (l *loginLimiter) isBlockedLocked(key string, now time.Time) bool {
	entry, ok := l.failures[key]
	if !ok {
		return false
	}
	if !entry.until.IsZero() {
		if now.After(entry.until) {
			delete(l.failures, key)
			return false
		}
		return true
	}
	// 未达到锁定阈值但已经超出统计窗口的记录也一并清掉，避免 map 长期增长。
	if now.Sub(entry.first) > loginLockWindow {
		delete(l.failures, key)
		return false
	}
	return false
}

// fail 记录一次失败；IP 与账号分别累计，达到阈值后各自锁定。
func (l *loginLimiter) fail(ip, username string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recordLocked("ip:"+ip, loginMaxIPFailures, now)
	if username != "" {
		l.recordLocked("user:"+strings.ToLower(username), loginMaxUserFailures, now)
	}
}

func (l *loginLimiter) recordLocked(key string, limit int, now time.Time) {
	entry, ok := l.failures[key]
	if !ok || now.Sub(entry.first) > loginLockWindow || (!entry.until.IsZero() && now.After(entry.until)) {
		entry = &loginFailure{first: now}
		l.failures[key] = entry
	}
	entry.count++
	if entry.count >= limit {
		entry.until = now.Add(loginLockWindow)
	}
}

// reset 在登录成功后清除该 IP 与该账号的失败记录。
func (l *loginLimiter) reset(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, "ip:"+ip)
	if username != "" {
		delete(l.failures, "user:"+strings.ToLower(username))
	}
}

func (d Deps) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	addAccount := r.URL.Query().Get("add") == "1"
	if user, err := d.currentUser(r); err == nil && user != nil && !addAccount {
		if user.MustChangePassword {
			http.Redirect(w, r, "/settings?force=1", http.StatusSeeOther)
			return
		}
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
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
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

	if d.loginLimit != nil && d.loginLimit.blocked(ip, username, now) {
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
			d.loginLimit.fail(ip, username, now)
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
		d.loginLimit.reset(ip, username)
	}
	d.setSessionCookie(w, token, expiresAt)
	d.rememberSwitchAccount(w, r, record.User.Username, token)

	if err := d.Store.TouchLogin(r.Context(), record.User.ID, d.Clock.Now()); err != nil {
		d.Logger.Warn("更新登录时间失败", "user_id", record.User.ID, "error", err)
	}
	d.audit(r, record.User.ID, "auth.login", "user", record.User.Username)
	target := "/"
	if record.User.MustChangePassword {
		target = "/settings?force=1"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (d Deps) handleLogout(w http.ResponseWriter, r *http.Request, user *domain.User) {
	activeToken := ""
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		activeToken = cookie.Value
	}
	// 退出必须结束本浏览器记住的全部账号会话，否则下一位登录者可以直接
	// 免密切换回前一位用户。快捷切换仍可在未退出时使用。
	for _, acc := range d.readSwitchAccounts(r) {
		if acc.Token == "" || acc.Token == activeToken {
			continue
		}
		if err := d.Sessions.Revoke(r.Context(), acc.Token); err != nil {
			d.Logger.Warn("吊销快捷切换会话失败", "username", acc.Username, "error", err)
		}
	}
	if activeToken != "" {
		if err := d.Sessions.Revoke(r.Context(), activeToken); err != nil {
			d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
		}
	}
	d.writeSwitchAccounts(w, nil)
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
