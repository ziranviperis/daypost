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

// requestedWithHeader 是前端在写请求上必须携带的头部值，配合 SameSite Cookie 抵御 CSRF。
const requestedWithHeader = "daypost"

// Deps 是路由所需的依赖。
type Deps struct {
	Store        *store.Store
	Sessions     *auth.Manager
	Passwords    *auth.Hasher
	Reports      *report.Service
	Web          *webui.Bundle
	Clock        clock.Clock
	Logger       *slog.Logger
	Version      string
	SecureCookie bool
}

// NewRouter 组装全部路由。
func NewRouter(d Deps) http.Handler {
	mux := http.NewServeMux()

	// 公开接口
	mux.HandleFunc("GET /api/v1/healthz", d.handleHealth)
	mux.HandleFunc("GET /api/v1/meta/ui-strings", d.handleUIStrings)
	mux.HandleFunc("POST /api/v1/auth/login", d.handleLogin)

	// 需要登录
	mux.HandleFunc("GET /api/v1/auth/me", d.authed(d.handleMe))
	mux.HandleFunc("POST /api/v1/auth/logout", d.authed(d.handleLogout))
	mux.HandleFunc("GET /api/v1/meta/report-fields", d.authed(d.handleReportFields))
	mux.HandleFunc("GET /api/v1/reports/today", d.authed(d.handleTodayReport))
	mux.HandleFunc("GET /api/v1/reports/{date}", d.authed(d.handleReportByDate))
	mux.HandleFunc("POST /api/v1/reports/{date}/submit", d.authed(d.handleSubmitReport))

	// 其余 /api/v1/* 一律 404 JSON，避免落到首页
	mux.HandleFunc("/api/v1/", d.handleAPINotFound)

	// 静态资源
	mux.Handle("GET /assets/", staticCache(http.FileServerFS(d.Web.Assets())))

	// 浏览器会自动请求 favicon，直接回 204，避免拿到首页 HTML
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// 首页（及其余非接口路径回落到首页，交由前端路由处理）
	mux.HandleFunc("/", d.handleIndex)

	return d.recoverer(d.requestLogger(d.securityHeaders(d.csrfGuard(mux))))
}

// authedHandler 是带登录用户的处理函数。
type authedHandler func(http.ResponseWriter, *http.Request, *domain.User)

// authed 包装需要登录的处理函数。
func (d Deps) authed(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := d.Sessions.Authenticate(r.Context(), d.sessionToken(r))
		if err != nil {
			d.fail(w, r, err)
			return
		}
		if user == nil {
			writeError(w, http.StatusUnauthorized, domain.CodeUnauthorized, nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userContextKey{}, user)), user)
	}
}

func (d Deps) sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// csrfGuard 拒绝缺少自定义头或跨源的写请求。
func (d Deps) csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("X-Requested-With") != requestedWithHeader {
			writeError(w, http.StatusForbidden, domain.CodeCSRFFailed, nil)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Host != r.Host {
				writeError(w, http.StatusForbidden, domain.CodeCSRFFailed, nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders 设置基础安全响应头。
func (d Deps) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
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
				writeError(w, http.StatusInternalServerError, domain.CodeInternal, nil)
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
			"ip", clientIP(r))
	})
}

// statusRecorder 记录响应状态码。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(body []byte) (int, error) {
	return s.ResponseWriter.Write(body)
}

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

// clientIP 取自反向代理头或连接地址。
func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		if first, _, ok := strings.Cut(forwarded, ","); ok {
			return strings.TrimSpace(first)
		}
		return strings.TrimSpace(forwarded)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// staticCache 为静态资源设置可协商缓存。
func staticCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		next.ServeHTTP(w, r)
	})
}
