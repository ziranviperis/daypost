package httpapi

import (
	"context"
	"net/http"
	"strings"

	"daypost/internal/domain"
	"daypost/internal/store"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type rolePayload struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type userPayload struct {
	ID          int64       `json:"id"`
	Username    string      `json:"username"`
	DisplayName string      `json:"display_name"`
	Role        rolePayload `json:"role"`
	Permissions []string    `json:"permissions"`
}

type sessionPayload struct {
	User  userPayload `json:"user"`
	Today string      `json:"today"`
}

// handleLogin 校验口令并签发会话 Cookie。
func (d Deps) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if err := decodeJSON(w, r, &request); err != nil {
		d.fail(w, r, domain.NewError(domain.CodePayloadInvalid))
		return
	}

	username := strings.TrimSpace(request.Username)
	if username == "" {
		writeError(w, http.StatusUnprocessableEntity, domain.CodeFieldRequired, map[string]string{"field": "username"})
		return
	}
	if request.Password == "" {
		writeError(w, http.StatusUnprocessableEntity, domain.CodeFieldRequired, map[string]string{"field": "password"})
		return
	}

	record, err := d.Store.AuthByUsername(r.Context(), username)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	if record == nil {
		// 账号不存在时也执行一次等价耗时的哈希校验，避免通过响应时间探测账号是否存在。
		d.Passwords.DummyVerify(request.Password)
		writeError(w, http.StatusUnauthorized, domain.CodeInvalidCredentials, nil)
		return
	}

	matched, err := d.Passwords.Verify(record.PasswordHash, request.Password)
	if err != nil {
		d.Logger.Error("校验口令失败", "username", username, "error", err)
		writeError(w, http.StatusInternalServerError, domain.CodeInternal, nil)
		return
	}
	if !matched {
		writeError(w, http.StatusUnauthorized, domain.CodeInvalidCredentials, nil)
		return
	}
	if record.User.Status != domain.UserActive {
		writeError(w, http.StatusForbidden, domain.CodeAccountDisabled, nil)
		return
	}

	token, expiresAt, err := d.Sessions.Issue(r.Context(), record.User.ID, clientIP(r), r.UserAgent())
	if err != nil {
		d.fail(w, r, err)
		return
	}
	d.setSessionCookie(w, token, expiresAt)

	if err := d.Store.TouchLogin(r.Context(), record.User.ID, d.Clock.Now()); err != nil {
		d.Logger.Warn("更新登录时间失败", "user_id", record.User.ID, "error", err)
	}
	d.recordAuditFor(r, record.User.ID, "auth.login", "user", record.User.Username, "")

	payload, err := d.buildUserPayload(r.Context(), &record.User)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionPayload{User: payload, Today: d.Reports.Today()})
}

// handleMe 返回当前登录用户与其权限。
func (d Deps) handleMe(w http.ResponseWriter, r *http.Request, user *domain.User) {
	payload, err := d.buildUserPayload(r.Context(), user)
	if err != nil {
		d.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionPayload{User: payload, Today: d.Reports.Today()})
}

// handleLogout 吊销当前会话并清除 Cookie。
func (d Deps) handleLogout(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if err := d.Sessions.Revoke(r.Context(), d.sessionToken(r)); err != nil {
		d.Logger.Warn("吊销会话失败", "user_id", user.ID, "error", err)
	}
	d.clearSessionCookie(w)
	d.recordAudit(r, "auth.logout", "user", user.Username, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// buildUserPayload 组装用户视图，角色名与权限均来自数据库。
func (d Deps) buildUserPayload(ctx context.Context, user *domain.User) (userPayload, error) {
	roleName, err := d.Store.RoleName(ctx, user.RoleCode)
	if err != nil {
		return userPayload{}, err
	}
	permissions, err := d.Store.PermissionsForRole(ctx, user.RoleCode)
	if err != nil {
		return userPayload{}, err
	}
	return userPayload{
		ID:          user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Role:        rolePayload{Code: user.RoleCode, Name: roleName},
		Permissions: permissions,
	}, nil
}

// audit 写审计日志；审计失败只记录告警，不影响主流程。
// actorID 为 nil 时从请求上下文中取已登录用户。
func (d Deps) audit(r *http.Request, actorID *int64, action, targetType, targetID, detail string) {
	if actorID == nil {
		if user, ok := r.Context().Value(userContextKey{}).(*domain.User); ok && user != nil {
			id := user.ID
			actorID = &id
		}
	}
	params := store.AuditParams{
		ActorID:    actorID,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Detail:     detail,
		IP:         clientIP(r),
	}
	if err := d.Store.Audit(r.Context(), params); err != nil {
		d.Logger.Warn("写入审计日志失败", "action", action, "error", err)
	}
}

// recordAudit 记录已登录用户的操作。
func (d Deps) recordAudit(r *http.Request, action, targetType, targetID, detail string) {
	d.audit(r, nil, action, targetType, targetID, detail)
}

// recordAuditFor 在用户尚未进入上下文时（例如登录）显式指定操作者。
func (d Deps) recordAuditFor(r *http.Request, actorID int64, action, targetType, targetID, detail string) {
	d.audit(r, &actorID, action, targetType, targetID, detail)
}

type userContextKey struct{}
