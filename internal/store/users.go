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

// userColumns 与 userScanTargets 必须保持列顺序一致。
const userColumns = `id, username, display_name, status, role_code, org_unit_id, group_id, must_change_password`

// userScanTargets 返回用户投影的扫描目标，以及把 NULL 列回填到结构体的收尾函数。
func userScanTargets(u *domain.User) ([]any, func()) {
	var (
		orgUnitID sql.NullInt64
		groupID   sql.NullInt64
		must      int
	)
	targets := []any{
		&u.ID, &u.Username, &u.DisplayName, &u.Status, &u.RoleCode,
		&orgUnitID, &groupID, &must,
	}
	finish := func() {
		if orgUnitID.Valid {
			v := orgUnitID.Int64
			u.OrgUnitID = &v
		}
		if groupID.Valid {
			v := groupID.Int64
			u.GroupID = &v
		}
		u.MustChangePassword = must == 1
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
	return record, nil
}

// UserByID 按主键读取用户投影。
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
	OrgUnitID    *int64
}

// CreateUser 插入用户并返回主键。
func (s *Store) CreateUser(ctx context.Context, p CreateUserParams) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO users
			(username, display_name, password_hash, password_algo, status, role_code, org_unit_id, must_change_password, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'active', ?, ?, 0, ?, ?)`,
		p.Username, p.DisplayName, p.PasswordHash, p.PasswordAlgo, p.RoleCode, p.OrgUnitID, now, now)
	if err != nil {
		return 0, fmt.Errorf("创建用户失败: %w", err)
	}
	return result.LastInsertId()
}

// TouchLogin 记录最近一次登录时间。
func (s *Store) TouchLogin(ctx context.Context, userID int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at = ?, updated_at = ? WHERE id = ?`,
		at.UTC().Format(time.RFC3339), at.UTC().Format(time.RFC3339), userID)
	if err != nil {
		return fmt.Errorf("更新时间失败: %w", err)
	}
	return nil
}

// RoleName 返回角色显示名（来自 roles 表，不写在代码里）。
func (s *Store) RoleName(ctx context.Context, code string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM roles WHERE code = ?`, code).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取角色失败: %w", err)
	}
	return name, nil
}

// PermissionsForRole 返回角色拥有的权限码集合。
func (s *Store) PermissionsForRole(ctx context.Context, roleCode string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT permission_code FROM role_permissions WHERE role_code = ? ORDER BY permission_code`, roleCode)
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

// RootOrgUnitID 返回第一个组织节点的 ID（v1 只有一个根组织）。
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

// ListUsers 返回全部账号，按主键排序。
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
	return users, nil
}

// UpdatePassword 更新口令哈希。
func (s *Store) UpdatePassword(ctx context.Context, userID int64, hash, algo string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, password_algo = ?, must_change_password = 0, updated_at = ? WHERE id = ?`,
		hash, algo, now, userID)
	if err != nil {
		return fmt.Errorf("更新口令失败: %w", err)
	}
	return nil
}
