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

// Group 是 org_units 里 kind = 'group' 的节点投影。
type Group struct {
	ID   int64
	Name string
}

// ListGroups 返回全部启用中的组。
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name FROM org_units WHERE kind = 'group' AND status = 'active' ORDER BY sort_order, id`)
	if err != nil {
		return nil, fmt.Errorf("读取组列表失败: %w", err)
	}
	defer rows.Close()

	var groups []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			return nil, fmt.Errorf("读取组列表失败: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取组列表失败: %w", err)
	}
	return groups, nil
}

// GroupByID 读取一个组；不存在时返回 (nil, nil)。
func (s *Store) GroupByID(ctx context.Context, id int64) (*Group, error) {
	var g Group
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name FROM org_units WHERE id = ? AND kind = 'group' AND status = 'active'`, id).
		Scan(&g.ID, &g.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取组失败: %w", err)
	}
	return &g, nil
}

// GroupsForUser 返回用户能管理的组：
// 管理员与全局 teacher 看全部组；范围 teacher 只看 user_roles 指定的组。
func (s *Store) GroupsForUser(ctx context.Context, user *domain.User) ([]Group, error) {
	if user == nil {
		return nil, nil
	}
	if user.HasPermission(domain.PermAdminUsers) {
		return s.ListGroups(ctx)
	}
	for _, r := range user.Roles {
		if r.Code == domain.RoleTeacher && r.GroupID == nil {
			return s.ListGroups(ctx)
		}
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT g.id, g.name
		FROM user_roles ur
		JOIN org_units g ON g.id = ur.group_id
		WHERE ur.user_id = ? AND ur.role_code = ? AND g.kind = 'group' AND g.status = 'active'
		ORDER BY g.id`, user.ID, domain.RoleTeacher)
	if err != nil {
		return nil, fmt.Errorf("读取用户的组失败: %w", err)
	}
	defer rows.Close()

	var groups []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			return nil, fmt.Errorf("读取用户的组失败: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取用户的组失败: %w", err)
	}
	return groups, nil
}

// GroupMembers 返回组内的学生成员（users.org_unit_id 指向该组）。
func (s *Store) GroupMembers(ctx context.Context, groupID int64) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name, status, org_unit_id, must_change_password
		FROM users
		WHERE org_unit_id = ? AND status = 'active'
		ORDER BY username`, groupID)
	if err != nil {
		return nil, fmt.Errorf("读取组成员失败: %w", err)
	}
	defer rows.Close()

	var users []domain.User
	for rows.Next() {
		var u domain.User
		targets, finish := userScanTargets(&u)
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("读取组成员失败: %w", err)
		}
		finish()
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取组成员失败: %w", err)
	}
	return users, nil
}

// AddGroupMember 把用户放进组（改 users.org_unit_id）。
func (s *Store) AddGroupMember(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET org_unit_id = ?, updated_at = ? WHERE id = ?`,
		groupID, time.Now().UTC().Format(time.RFC3339), userID)
	if err != nil {
		return fmt.Errorf("添加组成员失败: %w", err)
	}
	return nil
}

// RemoveGroupMember 把用户移出组（仅当当前确实在该组时）。
func (s *Store) RemoveGroupMember(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET org_unit_id = NULL, updated_at = ? WHERE id = ? AND org_unit_id = ?`,
		time.Now().UTC().Format(time.RFC3339), userID, groupID)
	if err != nil {
		return fmt.Errorf("移除组成员失败: %w", err)
	}
	return nil
}

// GroupTeachers 返回某组的教师（user_roles 里 role_code = teacher 且 group_id = 该组）。
func (s *Store) GroupTeachers(ctx context.Context, groupID int64) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.username, u.display_name, u.status, u.org_unit_id, u.must_change_password
		FROM user_roles ur
		JOIN users u ON u.id = ur.user_id
		WHERE ur.role_code = ? AND ur.group_id = ?
		ORDER BY u.username`, domain.RoleTeacher, groupID)
	if err != nil {
		return nil, fmt.Errorf("读取组教师失败: %w", err)
	}
	defer rows.Close()

	var users []domain.User
	for rows.Next() {
		var u domain.User
		targets, finish := userScanTargets(&u)
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("读取组教师失败: %w", err)
		}
		finish()
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取组教师失败: %w", err)
	}
	return users, nil
}

// AddGroupTeacher 授予某用户在该组的 teacher 角色（已存在时忽略）。
func (s *Store) AddGroupTeacher(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, ?)`,
		userID, domain.RoleTeacher, groupID)
	if err != nil {
		return fmt.Errorf("授予组教师失败: %w", err)
	}
	return nil
}

// RemoveGroupTeacher 撤销某用户在该组的 teacher 角色。
func (s *Store) RemoveGroupTeacher(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM user_roles WHERE user_id = ? AND role_code = ? AND group_id = ?`,
		userID, domain.RoleTeacher, groupID)
	if err != nil {
		return fmt.Errorf("撤销组教师失败: %w", err)
	}
	return nil
}

// RenameGroup 修改组名。
func (s *Store) RenameGroup(ctx context.Context, id int64, name string) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE org_units SET name = ? WHERE id = ? AND kind = 'group' AND status = 'active'`,
		name, id); err != nil {
		return fmt.Errorf("重命名组失败: %w", err)
	}
	return nil
}

// DeleteGroup 删除一个组：成员变为未分组，组内的角色范围与子组归属一并清理。
func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE group_id = ?`, id); err != nil {
		return fmt.Errorf("清理组角色失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET org_unit_id = NULL, updated_at = ? WHERE org_unit_id = ?`,
		time.Now().UTC().Format(time.RFC3339), id); err != nil {
		return fmt.Errorf("清理组成员失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE org_units SET parent_id = NULL WHERE parent_id = ?`, id); err != nil {
		return fmt.Errorf("清理子组失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM org_units WHERE id = ? AND kind = 'group'`, id); err != nil {
		return fmt.Errorf("删除组失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}
	return nil
}

// FindUserByUsername 按账号读取用户投影；不存在时返回 (nil, nil)。
func (s *Store) FindUserByUsername(ctx context.Context, username string) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username)
	user := &domain.User{}
	targets, finish := userScanTargets(user)
	if err := row.Scan(targets...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取用户失败: %w", err)
	}
	finish()
	if err := s.fillAuthorization(ctx, user); err != nil {
		return nil, err
	}
	return user, nil
}

// CreateGroup 在组织下创建一个组，返回主键。
func (s *Store) CreateGroup(ctx context.Context, parentID int64, name string) (int64, error) {
	var parent any
	if parentID > 0 {
		parent = parentID
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO org_units (parent_id, kind, name, sort_order, status, created_at)
		VALUES (?, 'group', ?, 0, 'active', ?)`,
		parent, name, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("创建组失败: %w", err)
	}
	return result.LastInsertId()
}

// SubmittedUserIDs 返回指定日期下、给定用户里已提交报告的用户集合。
func (s *Store) SubmittedUserIDs(ctx context.Context, date string, userIDs []int64) (map[int64]bool, error) {
	result := make(map[int64]bool, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(userIDs))
	args := make([]any, 0, len(userIDs)+1)
	args = append(args, date)
	for i, id := range userIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := `SELECT user_id FROM reports WHERE report_date = ? AND user_id IN (` + strings.Join(placeholders, ",") + `)`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("读取提交状态失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("读取提交状态失败: %w", err)
		}
		result[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取提交状态失败: %w", err)
	}
	return result, nil
}
