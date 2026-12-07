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
	if versions != 2 {
		t.Errorf("迁移记录数 = %d，期望 2", versions)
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

func TestGroupLevelIsReservedButEmpty(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)

	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 表结构允许 group 层级
	var groups int
	if err := db.QueryRow(`SELECT COUNT(*) FROM org_units WHERE kind = 'group'`).Scan(&groups); err != nil {
		t.Fatalf("统计 group 失败: %v", err)
	}
	if groups != 0 {
		t.Errorf("v1 不应存在任何 group 记录，实际 %d 条", groups)
	}

	// kind 约束确实接受 group，说明预留生效而非遗漏
	if _, err := db.Exec(`INSERT INTO org_units (parent_id, kind, name, created_at) VALUES (1, 'group', '预留组', '2026-12-07T00:00:00Z')`); err != nil {
		t.Fatalf("应允许插入 group 类型: %v", err)
	}

	// users / reports 上预留的 group_id 列必须存在且默认 NULL
	for _, table := range []string{"users", "reports"} {
		if _, err := db.Exec(`SELECT group_id FROM ` + table + ` LIMIT 1`); err != nil {
			t.Errorf("%s.group_id 预留列不存在: %v", table, err)
		}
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

func TestSeedUiStringsCoverFrontendKeys(t *testing.T) {
	ctx := context.Background()
	db := openTempDB(t)

	if err := storage.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 前端在启动阶段必需的关键文案键
	required := []string{
		"app.name", "app.tagline",
		"login.title", "login.username", "login.password", "login.submit",
		"report.title", "report.submit", "report.date", "report.success",
		"nav.logout",
		"error.INVALID_CREDENTIALS", "error.UNAUTHORIZED", "error.FIELD_REQUIRED",
		"error.FIELD_TOO_LONG", "error.INTERNAL", "error.NETWORK",
	}
	for _, key := range required {
		var value string
		err := db.QueryRow(`SELECT text_value FROM ui_strings WHERE text_key = ?`, key).Scan(&value)
		if err != nil {
			t.Errorf("缺少界面文案 %q: %v", key, err)
		}
		if value == "" {
			t.Errorf("界面文案 %q 为空", key)
		}
	}
}
