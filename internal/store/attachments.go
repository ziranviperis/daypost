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

// AttachmentUsageForUser 返回某用户所有附件记录的总字节数（用于上传配额）。
func (s *Store) AttachmentUsageForUser(ctx context.Context, userID int64) (int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(size), 0) FROM attachments WHERE user_id = ?`, userID).Scan(&total); err != nil {
		return 0, fmt.Errorf("读取用户附件用量失败: %w", err)
	}
	return total, nil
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

// ListOrphanAttachments 返回未绑定到报告、未被草稿引用、且创建时间早于 before 的附件（孤儿附件）。
func (s *Store) ListOrphanAttachments(ctx context.Context, before time.Time) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.user_id, a.report_id, a.field_key, a.filename, a.mime, a.size, a.sha256, a.storage_path, a.created_at
		FROM attachments a
		WHERE a.report_id IS NULL
		  AND a.created_at < ?
		  AND NOT EXISTS (
			SELECT 1 FROM draft_attachments d WHERE d.attachment_id = a.id
		  )
		ORDER BY a.id`, before.UTC().Format(time.RFC3339))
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

// SetDraftAttachments 替换某用户某日期草稿所引用的附件集合。
func (s *Store) SetDraftAttachments(ctx context.Context, userID int64, date string, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启草稿附件事务失败: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM draft_attachments WHERE user_id = ? AND report_date = ?`, userID, date); err != nil {
		return fmt.Errorf("清理草稿附件失败: %w", err)
	}
	if len(ids) > 0 {
		placeholders := make([]string, len(ids))
		args := make([]any, 0, len(ids)+3)
		args = append(args, userID, date, userID)
		for i, id := range ids {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := `INSERT OR IGNORE INTO draft_attachments (user_id, report_date, attachment_id)
			SELECT ?, ?, id FROM attachments WHERE user_id = ? AND id IN (` + strings.Join(placeholders, ",") + `)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("绑定草稿附件失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交草稿附件失败: %w", err)
	}
	return nil
}

// DeleteDraftAttachments 清除某用户某日期草稿的附件引用。
func (s *Store) DeleteDraftAttachments(ctx context.Context, userID int64, date string) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM draft_attachments WHERE user_id = ? AND report_date = ?`, userID, date); err != nil {
		return fmt.Errorf("清理草稿附件失败: %w", err)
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
