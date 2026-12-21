package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// migrateV2Compat 把 v0.1 的表结构补齐到当前 v2 结构，同时为已经处于 v2 的
// 数据库补上后续需要的新列/新表。它不修改已发布迁移文件，可重复执行。
func migrateV2Compat(ctx context.Context, tx *sql.Tx) error {
	hasUserRoles, err := tableExists(ctx, tx, "user_roles")
	if err != nil {
		return err
	}
	if !hasUserRoles {
		if err := upgradeV1ToV2(ctx, tx); err != nil {
			return err
		}
	}

	// 当前 v2 数据库没有这一列；v1 升级已经在重建 users 时带上。
	exists, err := hasColumn(ctx, tx, "users", "must_change_password")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1))`); err != nil {
			return fmt.Errorf("补充 users.must_change_password 失败: %w", err)
		}
	}

	if err := ensureReportFieldColumns(ctx, tx); err != nil {
		return err
	}
	if err := ensureReportSource(ctx, tx); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS attachments (
			id           INTEGER PRIMARY KEY,
			user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			report_id    INTEGER REFERENCES reports(id) ON DELETE SET NULL,
			field_key    TEXT    NOT NULL DEFAULT '',
			filename     TEXT    NOT NULL,
			mime         TEXT    NOT NULL,
			size         INTEGER NOT NULL,
			sha256       TEXT    NOT NULL,
			storage_path TEXT    NOT NULL,
			created_at   TEXT    NOT NULL
		)`); err != nil {
		return fmt.Errorf("创建 attachments 表失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_attachments_user ON attachments(user_id)`); err != nil {
		return fmt.Errorf("创建附件索引失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_attachments_report ON attachments(report_id)`); err != nil {
		return fmt.Errorf("创建附件索引失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS draft_attachments (
			user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			report_date   TEXT    NOT NULL,
			attachment_id INTEGER NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
			PRIMARY KEY (user_id, report_date, attachment_id)
		)`); err != nil {
		return fmt.Errorf("创建 draft_attachments 表失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_draft_attachments_attachment ON draft_attachments(attachment_id)`); err != nil {
		return fmt.Errorf("创建草稿附件索引失败: %w", err)
	}

	// ui_strings 在 v2 已不再使用；保留会误导后续维护，直接清理。
	if ok, err := tableExists(ctx, tx, "ui_strings"); err != nil {
		return err
	} else if ok {
		if _, err := tx.ExecContext(ctx, `DROP TABLE ui_strings`); err != nil {
			return fmt.Errorf("清理 ui_strings 表失败: %w", err)
		}
	}
	return nil
}

func upgradeV1ToV2(ctx context.Context, tx *sql.Tx) error {
	mustChangeExpr := "0"
	if ok, err := hasColumn(ctx, tx, "users", "must_change_password"); err != nil {
		return err
	} else if ok {
		mustChangeExpr = "must_change_password"
	}

	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE users_new (
			id                   INTEGER PRIMARY KEY,
			username             TEXT    NOT NULL UNIQUE,
			display_name         TEXT    NOT NULL,
			password_hash        TEXT    NOT NULL,
			password_algo        TEXT    NOT NULL,
			status               TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
			org_unit_id          INTEGER REFERENCES org_units(id),
			must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1)),
			created_at           TEXT    NOT NULL,
			updated_at           TEXT    NOT NULL
		)`); err != nil {
		return fmt.Errorf("创建 users_new 失败: %w", err)
	}

	copySQL := fmt.Sprintf(`
		INSERT INTO users_new
			(id, username, display_name, password_hash, password_algo, status,
			 org_unit_id, must_change_password, created_at, updated_at)
		SELECT id, username, display_name, password_hash, password_algo, status,
			 org_unit_id, %s, created_at, updated_at
		FROM users`, mustChangeExpr)
	if _, err := tx.ExecContext(ctx, copySQL); err != nil {
		return fmt.Errorf("迁移 users 数据失败: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE user_roles (
			id        INTEGER PRIMARY KEY,
			user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			role_code TEXT    NOT NULL REFERENCES roles(code) ON DELETE CASCADE,
			group_id  INTEGER REFERENCES org_units(id)
		)`); err != nil {
		return fmt.Errorf("创建 user_roles 失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_roles (user_id, role_code, group_id)
		SELECT id,
			CASE role_code
				WHEN 'member' THEN 'student'
				WHEN 'leader' THEN 'teacher'
				WHEN 'admin'  THEN 'admin'
				ELSE 'student'
			END,
			NULL
		FROM users`); err != nil {
		return fmt.Errorf("迁移用户角色失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE users`); err != nil {
		return fmt.Errorf("替换 users 表失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE users_new RENAME TO users`); err != nil {
		return fmt.Errorf("重命名 users 表失败: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO roles (code, name, description) VALUES
			('student', '学生',   '提交并查看本人报告'),
			('teacher', '教师',   '查看本组报告'),
			('admin',   '管理员', '管理系统与全部数据')`); err != nil {
		return fmt.Errorf("迁移角色失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE roles SET name = '管理员', description = '管理系统与全部数据' WHERE code = 'admin'`); err != nil {
		return fmt.Errorf("更新管理员角色失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO permissions (code, description) VALUES
			('report.submit',          '提交当日报告'),
			('report.submit.backfill', '在补交窗口内补交往期报告'),
			('report.view.self',       '查看本人报告'),
			('report.view.group',      '查看本组报告'),
			('admin.users',            '管理成员'),
			('admin.meta',             '管理字段定义'),
			('audit.view',             '查看审计日志')`); err != nil {
		return fmt.Errorf("迁移权限失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO role_permissions (role_code, permission_code) VALUES
			('student', 'report.submit'),
			('student', 'report.submit.backfill'),
			('student', 'report.view.self'),
			('teacher', 'report.submit'),
			('teacher', 'report.submit.backfill'),
			('teacher', 'report.view.self'),
			('teacher', 'report.view.group'),
			('admin',   'report.submit'),
			('admin',   'report.submit.backfill'),
			('admin',   'report.view.self'),
			('admin',   'report.view.group'),
			('admin',   'admin.users'),
			('admin',   'admin.meta'),
			('admin',   'audit.view')`); err != nil {
		return fmt.Errorf("迁移角色权限失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM role_permissions WHERE role_code IN ('member', 'leader')`); err != nil {
		return fmt.Errorf("清理旧角色权限失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM roles WHERE code IN ('member', 'leader')`); err != nil {
		return fmt.Errorf("清理旧角色失败: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_user_roles_unique ON user_roles(user_id, role_code, IFNULL(group_id, 0))`); err != nil {
		return fmt.Errorf("创建 user_roles 唯一索引失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_user_roles_user ON user_roles(user_id)`); err != nil {
		return fmt.Errorf("创建 user_roles 索引失败: %w", err)
	}

	if err := ensureReportFieldColumns(ctx, tx); err != nil {
		return err
	}
	if err := ensureReportSource(ctx, tx); err != nil {
		return err
	}
	return nil
}

func ensureReportFieldColumns(ctx context.Context, tx *sql.Tx) error {
	exists, err := hasColumn(ctx, tx, "report_fields", "hint")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE report_fields ADD COLUMN hint TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("补充 report_fields.hint 失败: %w", err)
		}
	}
	exists, err = hasColumn(ctx, tx, "report_fields", "kind")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE report_fields ADD COLUMN kind TEXT NOT NULL DEFAULT 'text' CHECK (kind IN ('text', 'markdown'))`); err != nil {
			return fmt.Errorf("补充 report_fields.kind 失败: %w", err)
		}
		// v1 的字段都通过富文本编辑器填写，升级后按 markdown 处理。
		if _, err := tx.ExecContext(ctx, `UPDATE report_fields SET kind = 'markdown' WHERE kind = 'text'`); err != nil {
			return fmt.Errorf("迁移 report_fields.kind 失败: %w", err)
		}
	}
	return nil
}

func ensureReportSource(ctx context.Context, tx *sql.Tx) error {
	exists, err := hasColumn(ctx, tx, "reports", "source")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE reports ADD COLUMN source TEXT NOT NULL DEFAULT 'web' CHECK (source IN ('web', 'import'))`); err != nil {
		return fmt.Errorf("补充 reports.source 失败: %w", err)
	}
	return nil
}
