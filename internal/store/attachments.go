package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
