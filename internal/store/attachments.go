package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Attachment 是上传的图片/附件元数据，二进制内容存在磁盘上。
type Attachment struct {
	ID          int64
	UserID      int64
	ReportID    *int64
	FieldKey    string
	Filename    string
	Mime        string
	Size        int64
	SHA256      string
	StoragePath string
	CreatedAt   string
}

// CreateAttachment 写入附件元数据并返回主键。
func (s *Store) CreateAttachment(ctx context.Context, a Attachment) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO attachments (user_id, report_id, field_key, filename, mime, size, sha256, storage_path, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.UserID, a.ReportID, a.FieldKey, a.Filename, a.Mime, a.Size, a.SHA256, a.StoragePath, now)
	if err != nil {
		return 0, fmt.Errorf("写入附件失败: %w", err)
	}
	return result.LastInsertId()
}

// AttachmentByID 读取附件元数据；不存在时返回 (nil, nil)。
func (s *Store) AttachmentByID(ctx context.Context, id int64) (*Attachment, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, report_id, field_key, filename, mime, size, sha256, storage_path, created_at
		FROM attachments WHERE id = ?`, id)

	var (
		a        Attachment
		reportID sql.NullInt64
	)
	err := row.Scan(&a.ID, &a.UserID, &reportID, &a.FieldKey, &a.Filename, &a.Mime, &a.Size, &a.SHA256, &a.StoragePath, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取附件失败: %w", err)
	}
	if reportID.Valid {
		v := reportID.Int64
		a.ReportID = &v
	}
	return &a, nil
}

// SetAttachmentReport 把该用户被引用的附件绑定到报告；
// 这条报告名下不再被引用的附件解绑（report_id 置 NULL），留给后台清理。
func (s *Store) SetAttachmentReport(ctx context.Context, userID, reportID int64, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	if len(ids) > 0 {
		placeholders := make([]string, len(ids))
		args := make([]any, 0, len(ids)+2)
		args = append(args, reportID, userID)
		for i, id := range ids {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := `UPDATE attachments SET report_id = ? WHERE user_id = ? AND id IN (` + strings.Join(placeholders, ",") + `)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("绑定附件失败: %w", err)
		}

		unbindArgs := make([]any, 0, len(ids)+2)
		unbindArgs = append(unbindArgs, userID, reportID)
		for _, id := range ids {
			unbindArgs = append(unbindArgs, id)
		}
		unbind := `UPDATE attachments SET report_id = NULL WHERE user_id = ? AND report_id = ? AND id NOT IN (` + strings.Join(placeholders, ",") + `)`
		if _, err := tx.ExecContext(ctx, unbind, unbindArgs...); err != nil {
			return fmt.Errorf("解绑附件失败: %w", err)
		}
	} else if _, err := tx.ExecContext(ctx,
		`UPDATE attachments SET report_id = NULL WHERE user_id = ? AND report_id = ?`, userID, reportID); err != nil {
		return fmt.Errorf("解绑附件失败: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}
	return nil
}

// ListOrphanAttachments 返回未绑定到报告、且创建时间早于 before 的附件（孤儿附件）。
func (s *Store) ListOrphanAttachments(ctx context.Context, before time.Time) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, report_id, field_key, filename, mime, size, sha256, storage_path, created_at
		FROM attachments
		WHERE report_id IS NULL AND created_at < ?
		ORDER BY id`, before.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("读取孤儿附件失败: %w", err)
	}
	defer rows.Close()

	var items []Attachment
	for rows.Next() {
		var (
			a        Attachment
			reportID sql.NullInt64
		)
		if err := rows.Scan(&a.ID, &a.UserID, &reportID, &a.FieldKey, &a.Filename, &a.Mime, &a.Size, &a.SHA256, &a.StoragePath, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("读取孤儿附件失败: %w", err)
		}
		if reportID.Valid {
			v := reportID.Int64
			a.ReportID = &v
		}
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取孤儿附件失败: %w", err)
	}
	return items, nil
}

// DeleteAttachment 删除一条附件记录。
func (s *Store) DeleteAttachment(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id); err != nil {
		return fmt.Errorf("删除附件失败: %w", err)
	}
	return nil
}

// AttachmentStoragePathsForUser 返回某用户所有附件的磁盘路径（去重，用于删除用户时清理文件）。
func (s *Store) AttachmentStoragePathsForUser(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT storage_path FROM attachments WHERE user_id = ?`, userID)
	if err != nil {
		return nil, fmt.Errorf("读取用户附件路径失败: %w", err)
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("读取用户附件路径失败: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取用户附件路径失败: %w", err)
	}
	return paths, nil
}

// AttachmentPaths 返回所有附件仍在引用的磁盘路径集合。
func (s *Store) AttachmentPaths(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT storage_path FROM attachments`)
	if err != nil {
		return nil, fmt.Errorf("读取附件路径失败: %w", err)
	}
	defer rows.Close()

	paths := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("读取附件路径失败: %w", err)
		}
		paths[p] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取附件路径失败: %w", err)
	}
	return paths, nil
}
