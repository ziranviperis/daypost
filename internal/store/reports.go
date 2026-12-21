package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"daypost/internal/domain"
)

// ReportByUserDate 读取某用户某日的报告元数据；不存在时返回 (nil, nil)。
func (s *Store) ReportByUserDate(ctx context.Context, userID int64, date string) (*domain.Report, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, report_date, fill_type, version, content_sha256, submitted_at
		FROM reports
		WHERE user_id = ? AND report_date = ?`, userID, date)

	var (
		report      domain.Report
		submittedAt string
	)
	err := row.Scan(&report.ID, &report.UserID, &report.Date, &report.FillType, &report.Version, &report.SHA256, &submittedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取报告失败: %w", err)
	}
	report.SubmittedAt, err = time.Parse(time.RFC3339, submittedAt)
	if err != nil {
		return nil, fmt.Errorf("解析提交时间失败: %w", err)
	}
	return &report, nil
}

// ReportDatesForUser 返回某用户全部报告的日期（用于删除用户时清理磁盘文件）。
func (s *Store) ReportDatesForUser(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT report_date FROM reports WHERE user_id = ? ORDER BY report_date`, userID)
	if err != nil {
		return nil, fmt.Errorf("读取用户报告日期失败: %w", err)
	}
	defer rows.Close()

	var dates []string
	for rows.Next() {
		var date string
		if err := rows.Scan(&date); err != nil {
			return nil, fmt.Errorf("读取用户报告日期失败: %w", err)
		}
		dates = append(dates, date)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取用户报告日期失败: %w", err)
	}
	return dates, nil
}

// SubmittedDates 返回某用户在某闭区间 [from, to] 内已提交的日期（YYYY-MM-DD）。
func (s *Store) SubmittedDates(ctx context.Context, userID int64, from, to string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT report_date FROM reports
		WHERE user_id = ? AND report_date >= ? AND report_date <= ?
		ORDER BY report_date`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("读取提交日期失败: %w", err)
	}
	defer rows.Close()

	var dates []string
	for rows.Next() {
		var date string
		if err := rows.Scan(&date); err != nil {
			return nil, fmt.Errorf("读取提交日期失败: %w", err)
		}
		dates = append(dates, date)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取提交日期失败: %w", err)
	}
	return dates, nil
}

// SubmittedCountsByDate 返回 [from, to] 内每天、给定用户里已提交报告的人数。
func (s *Store) SubmittedCountsByDate(ctx context.Context, from, to string, userIDs []int64) (map[string]int, error) {
	result := map[string]int{}
	if len(userIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(userIDs))
	args := make([]any, 0, len(userIDs)+2)
	args = append(args, from, to)
	for i, id := range userIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := `SELECT report_date, COUNT(*) FROM reports
		WHERE report_date >= ? AND report_date <= ? AND user_id IN (` + strings.Join(placeholders, ",") + `)
		GROUP BY report_date`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("统计提交人数失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var n int
		if err := rows.Scan(&date, &n); err != nil {
			return nil, fmt.Errorf("统计提交人数失败: %w", err)
		}
		result[date] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("统计提交人数失败: %w", err)
	}
	return result, nil
}

// SubmitParams 是写入报告元数据的入参。正文不经过数据库。
type SubmitParams struct {
	UserID      int64
	Date        string
	FillType    string
	SHA256      string
	SubmittedAt time.Time
	EditorID    int64
	Source      string
	// ExpectedVersion 为 0 表示首次提交；大于 0 时要求数据库当前版本
	// 必须等于该值，避免并发/多实例覆盖别的提交。
	ExpectedVersion int
	// AttachmentIDs 是本次正文引用的附件，必须在同一事务内绑定到报告。
	AttachmentIDs []int64
}

// SubmitReport 在单个事务内完成「报告元数据 + 版本历史 + 附件绑定」。
//
// 唯一约束 (user_id, report_date) 由数据库保证：同一人同一天只有一条报告。
// 文件先写入不可变版本路径，这里以 ExpectedVersion 作为数据库提交点。
func (s *Store) SubmitReport(ctx context.Context, p SubmitParams) (*domain.Report, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	submittedAt := p.SubmittedAt.UTC().Format(time.RFC3339)
	source := p.Source
	if source == "" {
		source = "web"
	}

	var (
		reportID int64
		version  int
	)
	if p.ExpectedVersion == 0 {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO reports
				(user_id, report_date, status, fill_type, version, content_sha256, submitted_at, created_at, updated_at, source)
			VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?)`,
			p.UserID, p.Date, domain.StatusSubmitted, p.FillType, p.SHA256, submittedAt, now, now, source)
		if err != nil {
			return nil, fmt.Errorf("写入报告失败（可能已被并发提交）: %w", err)
		}
		reportID, err = result.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("读取报告主键失败: %w", err)
		}
		version = 1
	} else {
		row := tx.QueryRowContext(ctx, `
			UPDATE reports
			SET fill_type = ?, content_sha256 = ?, submitted_at = ?, updated_at = ?, source = ?,
			    version = version + 1
			WHERE user_id = ? AND report_date = ? AND version = ?
			RETURNING id, version`,
			p.FillType, p.SHA256, submittedAt, now, source,
			p.UserID, p.Date, p.ExpectedVersion)
		if err := row.Scan(&reportID, &version); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("报告版本冲突：期望 v%d，已有人提交了新版本", p.ExpectedVersion)
			}
			return nil, fmt.Errorf("更新报告失败: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO report_revisions (report_id, version, content_sha256, editor_id, created_at)
		VALUES (?, ?, ?, ?, ?)`, reportID, version, p.SHA256, p.EditorID, now); err != nil {
		return nil, fmt.Errorf("写入版本记录失败: %w", err)
	}

	if err := bindAttachmentsTx(ctx, tx, p.UserID, reportID, p.AttachmentIDs); err != nil {
		return nil, err
	}
	// 草稿已经转成正式报告，清除该日期的草稿附件保护记录。
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM draft_attachments WHERE user_id = ? AND report_date = ?`, p.UserID, p.Date); err != nil {
		return nil, fmt.Errorf("清理草稿附件失败: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交事务失败: %w", err)
	}

	return &domain.Report{
		ID:          reportID,
		UserID:      p.UserID,
		Date:        p.Date,
		FillType:    p.FillType,
		Version:     version,
		SubmittedAt: p.SubmittedAt.UTC(),
		SHA256:      p.SHA256,
	}, nil
}

func bindAttachmentsTx(ctx context.Context, tx *sql.Tx, userID, reportID int64, ids []int64) error {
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
	return nil
}

// ResetReports 清空所有报告、版本记录与附件（仅 debug 重置使用）。
func (s *Store) ResetReports(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	for _, stmt := range []string{
		`DELETE FROM draft_attachments`,
		`DELETE FROM attachments`,
		`DELETE FROM report_revisions`,
		`DELETE FROM reports`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("重置报告数据失败: %w", err)
		}
	}
	return tx.Commit()
}
