package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"daypost/internal/auth"
	"daypost/internal/clock"
	"daypost/internal/domain"
	"daypost/internal/report"
	"daypost/internal/store"
	"daypost/internal/webui"
)

// Deps 是路由所需的依赖。
type Deps struct {
	Store        *store.Store
	Sessions     *auth.Manager
	Passwords    *auth.Hasher
	Reports      *report.Service
	Attachments  *report.AttachmentService
	Web          *webui.Bundle
	Clock        clock.Clock
	Logger       *slog.Logger
	Version      string
	Debug        bool
	SecureCookie bool
	TrustProxy   bool
	// TrustedProxies 是允许提供 X-Forwarded-For 的代理地址（IP/CIDR）。
	TrustedProxies []string
	trustedNets    []*net.IPNet
	// AdminUser 是初始超级管理员账号的用户名，用于在成员管理中区分并保护它。
	AdminUser string
	// Scores 是 agent 评审的接入点，目前为 nil；接入后热力图按分数分档。
	Scores ScoreFunc

	loginLimit *loginLimiter
}

// NewRouter 组装全部路由。
func NewRouter(d Deps) http.Handler {
	d.loginLimit = newLoginLimiter()
	d.trustedNets = parseTrustedNets(d.TrustedProxies)
	mux := http.NewServeMux()

	// 公开
	mux.HandleFunc("GET /healthz", d.handleHealth)
	mux.HandleFunc("GET /login", d.handleLoginPage)
	mux.HandleFunc("POST /login", d.handleLoginPost)
	mux.HandleFunc("POST /logout", d.page(d.handleLogout))

	// 页面
	mux.HandleFunc("GET /{$}", d.page(d.handleHome))
	mux.HandleFunc("GET /report", d.page(d.handleReportToday))
	mux.HandleFunc("GET /report/{date}", d.page(d.handleReportPage))
	mux.HandleFunc("POST /report/{date}", d.page(d.handleSubmit))
	mux.HandleFunc("POST /draft", d.api(d.handleSaveDraft))
	mux.HandleFunc("POST /draft/delete", d.page(d.handleDiscardDraft))

	// 教师/管理员：组与报告查看
	mux.HandleFunc("GET /groups", d.page(d.handleGroupsPage))
	mux.HandleFunc("GET /groups/{id}/edit", d.page(d.handleGroupEditPage))
	mux.HandleFunc("POST /groups", d.page(d.handleGroupCreate))
	mux.HandleFunc("POST /groups/{id}", d.page(d.handleGroupRename))
	mux.HandleFunc("POST /groups/{id}/delete", d.page(d.handleGroupDelete))
	mux.HandleFunc("GET /members", d.page(d.handleMembersPage))
	mux.HandleFunc("POST /members", d.page(d.handleMemberCreate))
	mux.HandleFunc("POST /members/batch", d.page(d.handleMemberBatch))
	mux.HandleFunc("POST /members/import", d.page(d.handleMemberImport))
	mux.HandleFunc("GET /members/import/template", d.page(d.handleImportTemplate))
	mux.HandleFunc("POST /members/{id}", d.page(d.handleMemberUpdate))
	mux.HandleFunc("POST /members/{id}/reset-password", d.page(d.handleMemberResetPassword))
	mux.HandleFunc("POST /members/{id}/delete", d.page(d.handleMemberDelete))
	mux.HandleFunc("POST /groups/{id}/members", d.page(d.handleGroupAddMember))
	mux.HandleFunc("POST /groups/{id}/members/{uid}/remove", d.page(d.handleGroupRemoveMember))
	mux.HandleFunc("POST /groups/{id}/teachers", d.page(d.handleGroupAddTeacher))
	mux.HandleFunc("POST /groups/{id}/teachers/{uid}/remove", d.page(d.handleGroupRemoveTeacher))
	mux.HandleFunc("GET /reports/{id}/{date}", d.page(d.handleViewUserReport))

	// 账号：设置、快捷切换
	mux.HandleFunc("GET /settings", d.page(d.handleSettingsPage))
	mux.HandleFunc("POST /settings/password", d.page(d.handleChangePassword))
	mux.HandleFunc("POST /switch", d.page(d.handleSwitchAccount))

	// 图片上传与访问
	mux.HandleFunc("POST /upload", d.api(d.handleUpload))
	mux.HandleFunc("GET /a/{id}", d.page(d.handleAttachment))

	// debug 重置
	if d.Debug {
		mux.HandleFunc("POST /debug/reset", d.page(d.handleDebugReset))
	}

	// 静态资源
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", staticCache(http.FileServerFS(d.Web.Assets()))))

	// 其余路径
	mux.HandleFunc("/", d.handleNotFound)

	return d.recoverer(d.requestLogger(d.securityHeaders(mux)))
}

// pageHandler 是带登录用户的处理函数。
type pageHandler func(http.ResponseWriter, *http.Request, *domain.User)

// page 包装需要登录的页面：未登录跳 /login；非 GET 做来源校验。
func (d Deps) page(next pageHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := d.currentUser(r)
		if err != nil {
			d.Logger.Error("读取登录态失败", "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if user == nil {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			d.renderErrorPage(w, http.StatusForbidden, "请求来源校验失败，请刷新页面后重试")
			return
		}
		if user.MustChangePassword && !mustChangeAllowedPath(r.URL.Path) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, "/settings?force=1", http.StatusSeeOther)
			} else {
				d.renderErrorPage(w, http.StatusForbidden, "请先修改初始密码")
			}
			return
		}
		next(w, r, user)
	}
}

// mustChangeAllowedPath 是强制改密期间唯一允许访问的页面集合。
func mustChangeAllowedPath(path string) bool {
	switch path {
	case "/settings", "/settings/password", "/logout":
		return true
	default:
		return false
	}
}

// api 包装需要登录的 JSON 接口：未登录或缺少自定义头时返回 JSON 错误。
func (d Deps) api(next pageHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := d.currentUser(r)
		if err != nil {
			d.Logger.Error("读取登录态失败", "error", err)
			writeJSONError(w, http.StatusInternalServerError, domain.CodeInternal)
			return
		}
		if user == nil {
			writeJSONError(w, http.StatusUnauthorized, domain.CodeUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Requested-With") != "daypost" {
			writeJSONError(w, http.StatusForbidden, domain.CodeCSRFFailed)
			return
		}
		if user.MustChangePassword {
			writeJSONError(w, http.StatusForbidden, domain.CodeForbidden)
			return
		}
		next(w, r, user)
	}
}

func (d Deps) currentUser(r *http.Request) (*domain.User, error) {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		return nil, nil
	}
	return d.Sessions.Authenticate(r.Context(), cookie.Value)
}

// sameOrigin 校验请求来源：有 Origin 头时必须与 Host 一致。
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return parsed.Host == r.Host
}

// securityHeaders 设置基础安全响应头。
func (d Deps) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; "+
				"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// recoverer 捕获 panic，保证单个请求出错不会带崩进程。
func (d Deps) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				d.Logger.Error("请求处理发生 panic",
					"method", r.Method, "path", r.URL.Path,
					"panic", recovered, "stack", string(debug.Stack()))
				writeJSONError(w, http.StatusInternalServerError, domain.CodeInternal)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// requestLogger 记录每个请求的结果。
func (d Deps) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		d.Logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", recorder.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"ip", d.clientIP(r))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Unwrap 让 http.NewResponseController 能拿到底层 ResponseWriter，
// 批量导入等长任务可单独延长写超时。
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (d Deps) setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   d.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
		MaxAge:   int(d.Sessions.TTL().Seconds()),
	})
}

func (d Deps) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   d.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// clientIP 返回客户端 IP。
// 只有显式打开 DAYPOST_TRUST_PROXY 且直连地址属于 DAYPOST_TRUSTED_PROXIES 时
// 才读取 X-Forwarded-For；从右往左跳过可信代理，避免客户端伪造审计与限速用的 IP。
func (d Deps) clientIP(r *http.Request) string {
	remote := hostOnly(r.RemoteAddr)
	if !d.TrustProxy || !d.isTrustedProxy(remote) {
		return remote
	}
	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		return remote
	}
	parts := strings.Split(forwarded, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := normalizeIP(parts[i])
		if ip == "" {
			continue
		}
		if !d.isTrustedProxy(ip) {
			return ip
		}
	}
	return remote
}

func hostOnly(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return strings.Trim(address, "[]")
	}
	return host
}

func normalizeIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.Trim(raw, "[]")
	ip := net.ParseIP(raw)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func parseTrustedNets(entries []string) []*net.IPNet {
	nets := make([]*net.IPNet, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if ip := net.ParseIP(entry); ip != nil {
			if ip4 := ip.To4(); ip4 != nil {
				nets = append(nets, &net.IPNet{IP: ip4, Mask: net.CIDRMask(32, 32)})
			} else {
				nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
			}
			continue
		}
		if _, network, err := net.ParseCIDR(entry); err == nil {
			nets = append(nets, network)
		}
	}
	return nets
}

func (d Deps) isTrustedProxy(ipText string) bool {
	ip := net.ParseIP(ipText)
	if ip == nil {
		return false
	}
	for _, network := range d.trustedNets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// staticCache 为静态资源设置可协商缓存。
func staticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		next.ServeHTTP(w, r)
	})
}

// withUser 把用户放进上下文，供审计辅助函数使用。
func withUser(r *http.Request, user *domain.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userContextKey{}, user))
}

type userContextKey struct{}
