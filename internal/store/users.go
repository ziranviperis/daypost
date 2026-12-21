// Package store 是唯一持有 SQL 的包；上层服务只调用这里的方法。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"daypost/internal/domain"
)

// Store 封装数据库访问。
type Store struct {
	db *sql.DB
}

// New 构造 Store。
func New(db *sql.DB) *Store { return &Store{db: db} }

// DB 返回底层连接，仅供测试与迁移使用。
func (s *Store) DB() *sql.DB { return s.db }

// userColumns 与 userScanTargets 必须保持列顺序一致。
const userColumns = `id, username, display_name, status, org_unit_id, must_change_password`

// userScanTargets 返回用户投影的扫描目标，以及把 NULL 列回填到结构体的收尾函数。
func userScanTargets(u *domain.User) ([]any, func()) {
	var (
		orgUnitID  sql.NullInt64
		mustChange int
	)
	targets := []any{
		&u.ID, &u.Username, &u.DisplayName, &u.Status, &orgUnitID, &mustChange,
	}
	finish := func() {
		if orgUnitID.Valid {
			v := orgUnitID.Int64
			u.OrgUnitID = &v
		}
		u.MustChangePassword = mustChange == 1
	}
	return targets, finish
}

// AuthRecord 是登录校验所需的用户信息，含密码材料，仅供认证层使用。
type AuthRecord struct {
	User         domain.User
	PasswordHash string
	PasswordAlgo string
}

// AuthByUsername 按账号读取登录所需信息；账号不存在时返回 (nil, nil)。
func (s *Store) AuthByUsername(ctx context.Context, username string) (*AuthRecord, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+`, password_hash, password_algo FROM users WHERE username = ?`, username)

	record := &AuthRecord{}
	targets, finish := userScanTargets(&record.User)
	targets = append(targets, &record.PasswordHash, &record.PasswordAlgo)

	if err := row.Scan(targets...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取用户失败: %w", err)
	}
	finish()
	if err := s.fillAuthorization(ctx, &record.User); err != nil {
		return nil, err
	}
	return record, nil
}

// UserByID 按主键读取用户投影（含角色与权限）。
func (s *Store) UserByID(ctx context.Context, id int64) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)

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

// CountUsers 返回用户总数，用于判断是否需要初始化管理员。
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return 0, fmt.Errorf("统计用户失败: %w", err)
	}
	return total, nil
}

// CreateUserParams 是创建用户的入参。
type CreateUserParams struct {
	Username     string
	DisplayName  string
	PasswordHash string
	PasswordAlgo string
	RoleCode     string
	// ExtraRoles 是附加的全局角色：管理员是独立身份，可与学生/教师并存。
	ExtraRoles []string
	OrgUnitID  *int64
	// RoleGroupID 非空时角色只在该组内生效（教师分组），为空表示全局角色。
	RoleGroupID *int64
	// RoleGroupIDs 非空时把基础角色同时授予这些组（教师多组）；优先于 RoleGroupID。
	RoleGroupIDs []int64
	// MustChangePassword 为 true 时，用户首次登录后必须先修改密码。
	MustChangePassword bool
}

// CreateUser 插入用户并授予角色（全局范围），返回主键。
func (s *Store) CreateUser(ctx context.Context, p CreateUserParams) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO users
			(username, display_name, password_hash, password_algo, status, org_unit_id,
			 must_change_password, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'active', ?, ?, ?, ?)`,
		p.Username, p.DisplayName, p.PasswordHash, p.PasswordAlgo, p.OrgUnitID,
		boolToInt(p.MustChangePassword), now, now)
	if err != nil {
		return 0, fmt.Errorf("创建用户失败: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("创建用户失败: %w", err)
	}
	if len(p.RoleGroupIDs) > 0 {
		for _, gid := range p.RoleGroupIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, ?)`,
				id, p.RoleCode, gid); err != nil {
				return 0, fmt.Errorf("授予角色失败: %w", err)
			}
		}
	} else if _, err := tx.ExecContext(ctx,
		`INSERT INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, ?)`,
		id, p.RoleCode, p.RoleGroupID); err != nil {
		return 0, fmt.Errorf("授予角色失败: %w", err)
	}
	for _, code := range p.ExtraRoles {
		if code == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, NULL)`,
			id, code); err != nil {
			return 0, fmt.Errorf("授予附加角色失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交事务失败: %w", err)
	}
	return id, nil
}

// TouchLogin 记录最近一次登录时间。
func (s *Store) TouchLogin(ctx context.Context, userID int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET updated_at = ? WHERE id = ?`,
		at.UTC().Format(time.RFC3339), userID)
	if err != nil {
		return fmt.Errorf("更新时间失败: %w", err)
	}
	return nil
}

// RolesForUser 返回用户的全部角色分配。
func (s *Store) RolesForUser(ctx context.Context, userID int64) ([]domain.RoleAssignment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT role_code, group_id FROM user_roles WHERE user_id = ? ORDER BY role_code, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("读取用户角色失败: %w", err)
	}
	defer rows.Close()

	var roles []domain.RoleAssignment
	for rows.Next() {
		var (
			code  string
			group sql.NullInt64
		)
		if err := rows.Scan(&code, &group); err != nil {
			return nil, fmt.Errorf("读取用户角色失败: %w", err)
		}
		assignment := domain.RoleAssignment{Code: code}
		if group.Valid {
			v := group.Int64
			assignment.GroupID = &v
		}
		roles = append(roles, assignment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取用户角色失败: %w", err)
	}
	return roles, nil
}

// PermissionsForUser 返回用户全部角色授予的权限码（去重）。
func (s *Store) PermissionsForUser(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT rp.permission_code
		FROM user_roles ur
		JOIN role_permissions rp ON rp.role_code = ur.role_code
		WHERE ur.user_id = ?
		ORDER BY rp.permission_code`, userID)
	if err != nil {
		return nil, fmt.Errorf("读取权限失败: %w", err)
	}
	defer rows.Close()

	var codes []string
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, fmt.Errorf("读取权限失败: %w", err)
		}
		codes = append(codes, code)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取权限失败: %w", err)
	}
	return codes, nil
}

// fillAuthorization 给用户投影补上角色与权限。
func (s *Store) fillAuthorization(ctx context.Context, u *domain.User) error {
	roles, err := s.RolesForUser(ctx, u.ID)
	if err != nil {
		return err
	}
	u.Roles = roles
	perms, err := s.PermissionsForUser(ctx, u.ID)
	if err != nil {
		return err
	}
	u.Permissions = perms
	return nil
}

// RootOrgUnitID 返回第一个组织根节点的 ID。
func (s *Store) RootOrgUnitID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM org_units WHERE kind = 'org' AND status = 'active' ORDER BY id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取组织失败: %w", err)
	}
	return id, nil
}

// ListUsers 返回全部账号（含角色），按主键排序。
func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("读取用户列表失败: %w", err)
	}
	defer rows.Close()

	var users []domain.User
	for rows.Next() {
		user := domain.User{}
		targets, finish := userScanTargets(&user)
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("读取用户列表失败: %w", err)
		}
		finish()
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取用户列表失败: %w", err)
	}
	for i := range users {
		roles, err := s.RolesForUser(ctx, users[i].ID)
		if err != nil {
			return nil, err
		}
		users[i].Roles = roles
	}
	return users, nil
}

// UpdatePassword 更新口令哈希，并设置是否需要强制修改密码。
func (s *Store) UpdatePassword(ctx context.Context, userID int64, hash, algo string, mustChange bool) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, password_algo = ?, must_change_password = ?, updated_at = ? WHERE id = ?`,
		hash, algo, boolToInt(mustChange), now, userID)
	if err != nil {
		return fmt.Errorf("更新口令失败: %w", err)
	}
	return nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// UpdateUserProfile 更新显示名与所属组（orgUnitID 为空表示未分组/无）。
func (s *Store) UpdateUserProfile(ctx context.Context, userID int64, displayName string, orgUnitID *int64) error {
	var org any
	if orgUnitID != nil {
		org = *orgUnitID
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET display_name = ?, org_unit_id = ?, updated_at = ? WHERE id = ?`,
		displayName, org, now, userID); err != nil {
		return fmt.Errorf("更新用户资料失败: %w", err)
	}
	return nil
}

// SetUserStatus 更新账号启用/禁用状态。
func (s *Store) SetUserStatus(ctx context.Context, userID int64, status string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET status = ?, updated_at = ? WHERE id = ?`,
		status, now, userID); err != nil {
		return fmt.Errorf("更新用户状态失败: %w", err)
	}
	return nil
}

// SetBaseRole 把用户的学生/教师基础身份替换为 roleCode（管理员身份不受影响）。
// roleGroupID 仅对 teacher 有意义：非空表示只管理该组，空表示全局教师。
func (s *Store) SetBaseRole(ctx context.Context, userID int64, roleCode string, roleGroupID *int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM user_roles WHERE user_id = ? AND role_code IN (?, ?)`,
		userID, domain.RoleStudent, domain.RoleTeacher); err != nil {
		return fmt.Errorf("清理基础身份失败: %w", err)
	}
	var group any
	if roleCode == domain.RoleTeacher && roleGroupID != nil {
		group = *roleGroupID
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, ?)`,
		userID, roleCode, group); err != nil {
		return fmt.Errorf("授予基础身份失败: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if roleCode == domain.RoleTeacher {
		// 教师不属于学生组；管理范围通过 user_roles.group_id 表示
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET org_unit_id = NULL, updated_at = ? WHERE id = ?`, now, userID); err != nil {
			return fmt.Errorf("更新用户所属组失败: %w", err)
		}
	} else if _, err := tx.ExecContext(ctx,
		`UPDATE users SET updated_at = ? WHERE id = ?`, now, userID); err != nil {
		return fmt.Errorf("更新用户失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}
	return nil
}

// SetUserAdminRole 授予或取消用户的管理员身份（不影响学生/教师身份）。
func (s *Store) SetUserAdminRole(ctx context.Context, userID int64, enabled bool) error {
	if enabled {
		if _, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO user_roles (user_id, role_code, group_id) VALUES (?, ?, NULL)`,
			userID, domain.RoleAdmin); err != nil {
			return fmt.Errorf("授予管理员身份失败: %w", err)
		}
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM user_roles WHERE user_id = ? AND role_code = ?`,
		userID, domain.RoleAdmin); err != nil {
		return fmt.Errorf("取消管理员身份失败: %w", err)
	}
	return nil
}

// DeleteUser 删除用户；关联的会话、角色、报告元数据、附件记录由外键级联清理。
// 审计日志保留，但把 actor_id 置空，避免无 ON DELETE 的外键阻止删除。
func (s *Store) DeleteUser(ctx context.Context, userID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE audit_logs SET actor_id = NULL WHERE actor_id = ?`, userID); err != nil {
		return fmt.Errorf("清理审计日志引用失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID); err != nil {
		return fmt.Errorf("删除用户失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}
	return nil
}

// RoleNames 返回角色码到显示名的映射。
func (s *Store) RoleNames(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT code, name FROM roles`)
	if err != nil {
		return nil, fmt.Errorf("读取角色失败: %w", err)
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var code, name string
		if err := rows.Scan(&code, &name); err != nil {
			return nil, fmt.Errorf("读取角色失败: %w", err)
		}
		names[code] = name
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取角色失败: %w", err)
	}
	return names, nil
}
