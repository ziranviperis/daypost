package store

import (
	"context"
	"fmt"

	"daypost/internal/domain"
)

// Fields 返回启用中的报告字段定义，按 sort_order 排序。
// 页面上四段内容的标签、占位、类型、必填、长度全部由这张表决定。
func (s *Store) Fields(ctx context.Context) ([]domain.Field, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT field_key, label, placeholder, hint, kind, is_required, max_length, sort_order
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
		if err := rows.Scan(&field.Key, &field.Label, &field.Placeholder, &field.Hint, &field.Kind, &required, &field.MaxLength, &field.SortOrder); err != nil {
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
