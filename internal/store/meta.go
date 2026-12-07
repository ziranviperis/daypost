package store

import (
	"context"
	"fmt"

	"daypost/internal/domain"
)

// Fields 返回启用中的报告字段定义，按 sort_order 排序。
// 页面上「四段文本」的内容完全由这张表决定，代码中不含任何字段文案。
func (s *Store) Fields(ctx context.Context) ([]domain.Field, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT field_key, label, placeholder, is_required, max_length, sort_order
		FROM report_fields
		WHERE status = 'active'
		ORDER BY sort_order, id`)
	if err != nil {
		return nil, fmt.Errorf("读取字段定义失败: %w", err)
	}
	defer rows.Close()

	var fields []domain.Field
	for rows.Next() {
		var (
			field    domain.Field
			required int
		)
		if err := rows.Scan(&field.Key, &field.Label, &field.Placeholder, &required, &field.MaxLength, &field.SortOrder); err != nil {
			return nil, fmt.Errorf("读取字段定义失败: %w", err)
		}
		field.Required = required == 1
		fields = append(fields, field)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取字段定义失败: %w", err)
	}
	return fields, nil
}

// UIStrings 返回全部界面文案。
func (s *Store) UIStrings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT text_key, text_value FROM ui_strings`)
	if err != nil {
		return nil, fmt.Errorf("读取界面文案失败: %w", err)
	}
	defer rows.Close()

	strings := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("读取界面文案失败: %w", err)
		}
		strings[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取界面文案失败: %w", err)
	}
	return strings, nil
}
