package store

import (
	"context"
	"fmt"
	"time"
)

// AuditParams 是审计日志入参。
type AuditParams struct {
	ActorID    *int64
	Action     string
	TargetType string
	TargetID   string
	Detail     string
	IP         string
}

// Audit 写入一条审计日志。审计失败不应阻断主流程，由调用方决定是否只记录日志。
func (s *Store) Audit(ctx context.Context, p AuditParams) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_logs (actor_id, action, target_type, target_id, detail, ip, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ActorID, p.Action, p.TargetType, p.TargetID, p.Detail, p.IP,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("写入审计日志失败: %w", err)
	}
	return nil
}
