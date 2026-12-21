package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"daypost/internal/domain"
)

// CreateSession 写入一条会话记录，只保存令牌哈希。
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, ip, userAgent string, now, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (token_hash, user_id, created_at, expires_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?)`,
		tokenHash, userID,
		now.UTC().Format(time.RFC3339), expiresAt.UTC().Format(time.RFC3339),
		ip, truncate(userAgent, 255))
	if err != nil {
		return fmt.Errorf("创建会话失败: %w", err)
	}
	return nil
}

// UserBySession 按令牌哈希读取未过期会话对应的用户（含角色与权限）；无有效会话时返回 (nil, nil)。
func (s *Store) UserBySession(ctx context.Context, tokenHash string, now time.Time) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT users.id, users.username, users.display_name, users.status, users.org_unit_id, users.must_change_password
		FROM sessions
		JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ? AND users.status = 'active'`,
		tokenHash, now.UTC().Format(time.RFC3339))

	user := &domain.User{}
	targets, finish := userScanTargets(user)
	if err := row.Scan(targets...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取会话失败: %w", err)
	}
	finish()
	if err := s.fillAuthorization(ctx, user); err != nil {
		return nil, err
	}
	return user, nil
}

// DeleteSession 删除会话（退出登录）。
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("删除会话失败: %w", err)
	}
	return nil
}

// DeleteSessionsForUser 删除某用户的全部会话（改口令/停用账号时使用）。
func (s *Store) DeleteSessionsForUser(ctx context.Context, userID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("删除会话失败: %w", err)
	}
	return nil
}

// DeleteExpiredSessions 清理过期会话，返回删除条数。
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("清理会话失败: %w", err)
	}
	return result.RowsAffected()
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
