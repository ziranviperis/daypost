package storage_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"daypost/internal/storage"
)

func openTempDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)

	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	// 再次执行不应报错也不应重复插入种子数据
	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}

	var versions int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatalf("读取迁移记录失败: %v", err)
	}
	if versions != 3 {
		t.Errorf("迁移记录数 = %d，期望 3", versions)
	}

	var fields int
	if err := db.QueryRow(`SELECT COUNT(*) FROM report_fields`).Scan(&fields); err != nil {
		t.Fatalf("读取字段定义失败: %v", err)
	}
	if fields != 4 {
		t.Errorf("字段定义数 = %d，期望 4", fields)
	}

	var roles int
	if err := db.QueryRow(`SELECT COUNT(*) FROM roles`).Scan(&roles); err != nil {
		t.Fatalf("读取角色失败: %v", err)
	}
	if roles != 3 {
		t.Errorf("角色数 = %d，期望 3", roles)
	}
}

func TestSeedRolesAndPermissions(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)
	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	for _, role := range []string{"student", "teacher", "admin"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM roles WHERE code = ?`, role).Scan(&count); err != nil {
			t.Fatalf("查询角色失败: %v", err)
		}
		if count != 1 {
			t.Errorf("缺少角色 %q", role)
		}
	}

	checks := []struct {
		role string
		perm string
	}{
		{"student", "report.submit"},
		{"student", "report.submit.backfill"},
		{"student", "report.view.self"},
		{"teacher", "report.view.group"},
		{"admin", "admin.users"},
	}
	for _, c := range checks {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM role_permissions WHERE role_code = ? AND permission_code = ?`,
			c.role, c.perm).Scan(&count); err != nil {
			t.Fatalf("查询角色权限失败: %v", err)
		}
		if count != 1 {
			t.Errorf("角色 %s 应拥有权限 %s", c.role, c.perm)
		}
	}
}

func TestGroupIsNowFirstClass(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)
	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 可以创建组节点并挂在组织下
	if _, err := db.Exec(`INSERT INTO org_units (parent_id, kind, name, created_at) VALUES (1, 'group', 'A 组', '2026-12-08T00:00:00Z')`); err != nil {
		t.Fatalf("应允许创建 group 节点: %v", err)
	}
	var groupID int64
	if err := db.QueryRow(`SELECT id FROM org_units WHERE kind = 'group' AND name = 'A 组'`).Scan(&groupID); err != nil {
		t.Fatalf("读取组失败: %v", err)
	}

	// user_roles 支持组范围角色，且表达式唯一索引生效
	if _, err := db.Exec(`INSERT INTO users (username, display_name, password_hash, password_algo, status, created_at, updated_at)
		VALUES ('u1', 'u1', 'x', 'argon2id', 'active', '2026-12-08T00:00:00Z', '2026-12-08T00:00:00Z')`); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO user_roles (user_id, role_code, group_id) VALUES (1, 'teacher', ?)`, groupID); err != nil {
		t.Fatalf("插入组范围角色失败: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO user_roles (user_id, role_code, group_id) VALUES (1, 'teacher', ?)`, groupID); err == nil {
		t.Error("重复的组范围角色应被唯一索引拒绝")
	}
	// 全局角色与组范围角色可以并存
	if _, err := db.Exec(`INSERT INTO user_roles (user_id, role_code, group_id) VALUES (1, 'teacher', NULL)`); err != nil {
		t.Fatalf("全局角色应可插入: %v", err)
	}
}

func TestSeedHasNoOrphanPermissions(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)

	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	rows, err := db.Query(`
		SELECT rp.role_code, rp.permission_code
		FROM role_permissions rp
		LEFT JOIN roles r ON r.code = rp.role_code
		LEFT JOIN permissions p ON p.code = rp.permission_code
		WHERE r.code IS NULL OR p.code IS NULL`)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	defer rows.Close()

	for rows.Next() {
		var role, permission string
		if err := rows.Scan(&role, &permission); err != nil {
			t.Fatalf("扫描失败: %v", err)
		}
		t.Errorf("角色权限映射存在悬空引用: %s -> %s", role, permission)
	}
}
