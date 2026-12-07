package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"daypost/internal/clock"
	"daypost/internal/domain"
	"daypost/internal/store"
)

// CookieName 是会话 Cookie 的名称。
const CookieName = "daypost_session"

// Manager 负责签发、校验与吊销登录会话。
//
// 数据库里只保存令牌的 SHA-256 摘要：即使数据库泄露，也无法直接冒用会话。
type Manager struct {
	store *store.Store
	clock clock.Clock
	ttl   time.Duration
}

// NewManager 构造会话管理器。
func NewManager(st *store.Store, clk clock.Clock, ttl time.Duration) *Manager {
	return &Manager{store: st, clock: clk, ttl: ttl}
}

// TTL 返回会话有效期。
func (m *Manager) TTL() time.Duration { return m.ttl }

// Issue 为用户签发新会话，返回明文令牌与过期时间。
func (m *Manager) Issue(ctx context.Context, userID int64, ip, userAgent string) (string, time.Time, error) {
	token, err := newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := m.clock.Now().UTC()
	expiresAt := now.Add(m.ttl)
	if err := m.store.CreateSession(ctx, HashToken(token), userID, ip, userAgent, now, expiresAt); err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// Authenticate 校验令牌并返回对应用户；无效令牌返回 (nil, nil)。
func (m *Manager) Authenticate(ctx context.Context, token string) (*domain.User, error) {
	if token == "" {
		return nil, nil
	}
	return m.store.UserBySession(ctx, HashToken(token), m.clock.Now())
}

// Revoke 吊销令牌对应的会话。
func (m *Manager) Revoke(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return m.store.DeleteSession(ctx, HashToken(token))
}

// HashToken 返回令牌的十六进制摘要。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成会话令牌失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
