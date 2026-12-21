package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"daypost/internal/domain"
	"daypost/internal/store"
)

// v1Schema 是 v0.1.0 的核心表结构（与当时嵌在二进制中的迁移一致），
// 用来验证升级路径；这里不依赖 git 历史，避免测试随仓库历史变化。
const v1Schema = `
CREATE TABLE roles (
    code TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT ''
);
CREATE TABLE permissions (
    code TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);
CREATE TABLE role_permissions (
    role_code TEXT NOT NULL REFERENCES roles(code) ON DELETE CASCADE,
    permission_code TEXT NOT NULL REFERENCES permissions(code) ON DELETE CASCADE,
    PRIMARY KEY (role_code, permission_code)
);
CREATE TABLE org_units (
    id INTEGER PRIMARY KEY,
    parent_id INTEGER REFERENCES org_units(id),
    kind TEXT NOT NULL CHECK (kind IN ('org', 'group')),
    name TEXT NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at TEXT NOT NULL,
    UNIQUE (parent_id, name)
);
CREATE TABLE users (
    id INTEGER PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    password_algo TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    role_code TEXT NOT NULL REFERENCES roles(code),
    org_unit_id INTEGER REFERENCES org_units(id),
    group_id INTEGER REFERENCES org_units(id),
    must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1)),
    last_login_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_users_role ON users(role_code);
CREATE INDEX idx_users_group ON users(group_id);
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    ip TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT ''
);
CREATE TABLE report_fields (
    id INTEGER PRIMARY KEY,
    field_key TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    placeholder TEXT NOT NULL DEFAULT '',
    is_required INTEGER NOT NULL DEFAULT 1 CHECK (is_required IN (0, 1)),
    max_length INTEGER NOT NULL DEFAULT 4000,
    sort_order INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE ui_strings (
    text_key TEXT PRIMARY KEY,
    text_value TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE reports (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    report_date TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted')),
    fill_type TEXT NOT NULL CHECK (fill_type IN ('on_time', 'same_day_late', 'backfill')),
    version INTEGER NOT NULL DEFAULT 1,
    content_sha256 TEXT NOT NULL,
    submitted_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    group_id INTEGER REFERENCES org_units(id),
    UNIQUE (user_id, report_date)
);
CREATE INDEX idx_reports_date ON reports(report_date);
CREATE INDEX idx_reports_group ON reports(group_id);
CREATE TABLE report_revisions (
    report_id INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    content_sha256 TEXT NOT NULL,
    editor_id INTEGER NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    PRIMARY KEY (report_id, version)
);
CREATE TABLE audit_logs (
    id INTEGER PRIMARY KEY,
    actor_id INTEGER REFERENCES users(id),
    action TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
`

const v1Seed = `
INSERT INTO roles (code, name, description) VALUES
    ('admin', '系统管理员', '旧管理员'),
    ('leader', '组长', '旧组长'),
    ('member', '成员', '旧成员');
INSERT INTO permissions (code, description) VALUES
    ('report.submit', '提交'),
    ('report.submit.backfill', '补交'),
    ('report.view.self', '本人'),
    ('report.view.group', '本组'),
    ('admin.users', '成员'),
    ('admin.meta', '字段'),
    ('audit.view', '审计');
INSERT INTO role_permissions (role_code, permission_code) VALUES
    ('member', 'report.submit'),
    ('leader', 'report.view.group'),
    ('admin', 'admin.users');
INSERT INTO org_units (id, parent_id, kind, name, created_at) VALUES
    (1, NULL, 'org', '默认组织', '2026-12-07T00:00:00Z');
INSERT INTO users
    (id, username, display_name, password_hash, password_algo, status, role_code,
     org_unit_id, must_change_password, created_at, updated_at) VALUES
    (1, 'admin', '管理员', 'x', 'argon2id', 'active', 'admin', 1, 1, '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z'),
    (2, 'leader', '组长', 'x', 'argon2id', 'active', 'leader', 1, 0, '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z'),
    (3, 'member', '成员', 'x', 'argon2id', 'active', 'member', 1, 0, '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z');
INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES
    ('token', 3, '2026-12-07T00:00:00Z', '2099-01-01T00:00:00Z');
INSERT INTO report_fields
    (id, field_key, label, placeholder, is_required, max_length, sort_order, status, created_at, updated_at) VALUES
    (1, 'training_plan', '今日训练计划', '', 1, 4000, 10, 'active', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z'),
    (2, 'training_content', '今日训练内容', '', 1, 4000, 20, 'active', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z');
INSERT INTO ui_strings (text_key, text_value, updated_at) VALUES
    ('login.title', '登录', '2026-12-07T00:00:00Z');
INSERT INTO reports
    (id, user_id, report_date, status, fill_type, version, content_sha256,
     submitted_at, created_at, updated_at) VALUES
    (1, 3, '2026-12-07', 'submitted', 'on_time', 1, 'abc',
     '2026-12-07T02:00:00Z', '2026-12-07T02:00:00Z', '2026-12-07T02:00:00Z');
INSERT INTO report_revisions (report_id, version, content_sha256, editor_id, created_at) VALUES
    (1, 1, 'abc', 3, '2026-12-07T02:00:00Z');
INSERT INTO audit_logs (actor_id, action, created_at) VALUES
    (3, 'auth.login', '2026-12-07T02:00:00Z');
`

func execScript(t *testing.T, db *sql.DB, script string) {
	t.Helper()
	for _, stmt := range splitStatements(script) {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("执行测试脚本失败: %v\n%s", err, stmt)
		}
	}
}

func seedV1Database(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "v1.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	execScript(t, db, v1Schema)
	execScript(t, db, v1Seed)
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("创建旧迁移表失败: %v", err)
	}
	for _, v := range []string{"0001_init", "0002_seed"} {
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, '2026-12-07T00:00:00Z')`, v); err != nil {
			t.Fatalf("写入旧迁移记录失败: %v", err)
		}
	}
	return db, ctx
}

func TestMigrateUpgradesV1Database(t *testing.T) {
	db, ctx := seedV1Database(t)
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("v1 数据库升级失败: %v", err)
	}

	var (
		roles, users, reports, revisions, sessionsCount, audits int
		fieldKeys                                               string
		userRole                                                string
		mustChange                                              int
		source                                                  string
	)
	if err := db.QueryRow(`SELECT COUNT(*) FROM roles WHERE code IN ('student', 'teacher', 'admin')`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if roles != 3 {
		t.Errorf("新角色数量 = %d，期望 3", roles)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM roles WHERE code IN ('member', 'leader')`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if roles != 0 {
		t.Errorf("旧角色应被清理，剩余 %d", roles)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if users != 3 {
		t.Errorf("用户数量 = %d，期望 3", users)
	}
	if err := db.QueryRow(`SELECT role_code FROM user_roles WHERE user_id = 2`).Scan(&userRole); err != nil {
		t.Fatal(err)
	}
	if userRole != "teacher" {
		t.Errorf("leader 应迁移为 teacher，实际 %q", userRole)
	}
	if err := db.QueryRow(`SELECT role_code FROM user_roles WHERE user_id = 3`).Scan(&userRole); err != nil {
		t.Fatal(err)
	}
	if userRole != "student" {
		t.Errorf("member 应迁移为 student，实际 %q", userRole)
	}
	if err := db.QueryRow(`SELECT must_change_password FROM users WHERE id = 1`).Scan(&mustChange); err != nil {
		t.Fatal(err)
	}
	if mustChange != 1 {
		t.Errorf("旧 must_change_password 应保留，实际 %d", mustChange)
	}
	if ok, _ := hasColumn(ctx, db, "users", "role_code"); ok {
		t.Error("v2 users 不应保留 role_code 列")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM reports WHERE source = 'web'`).Scan(&reports); err != nil {
		t.Fatal(err)
	}
	if reports != 1 {
		t.Errorf("报告数量 = %d，期望 1", reports)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM report_revisions`).Scan(&revisions); err != nil {
		t.Fatal(err)
	}
	if revisions != 1 {
		t.Errorf("版本记录数 = %d，期望 1", revisions)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessionsCount); err != nil {
		t.Fatal(err)
	}
	if sessionsCount != 1 {
		t.Errorf("会话数 = %d，期望 1", sessionsCount)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Errorf("审计日志数 = %d，期望 1", audits)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM report_fields`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if roles != 2 {
		t.Errorf("旧字段应保留，实际 %d", roles)
	}
	if err := db.QueryRow(`SELECT group_concat(field_key, ',') FROM report_fields ORDER BY id`).Scan(&fieldKeys); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fieldKeys, "training_plan") || !strings.Contains(fieldKeys, "training_content") {
		t.Errorf("旧字段 key 应保留，实际 %q", fieldKeys)
	}
	if ok, _ := tableExists(ctx, db, "ui_strings"); ok {
		t.Error("ui_strings 应被清理")
	}
	for _, table := range []string{"attachments", "draft_attachments", "user_roles"} {
		if ok, _ := tableExists(ctx, db, table); !ok {
			t.Errorf("缺少表 %s", table)
		}
	}
	if err := db.QueryRow(`SELECT source FROM reports WHERE id = 1`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "web" {
		t.Errorf("source = %q，期望 web", source)
	}

	// 升级后的账号必须能走完整的认证/授权读取路径。
	st := store.New(db)
	record, err := st.AuthByUsername(ctx, "member")
	if err != nil || record == nil {
		t.Fatalf("升级后读取旧账号失败: %v", err)
	}
	if !record.User.HasRole(domain.RoleStudent) {
		t.Errorf("旧 member 账号应拥有 student 角色，实际 %+v", record.User.Roles)
	}
	if !record.User.HasPermission(domain.PermReportSubmit) {
		t.Errorf("旧 member 账号应继承 student 权限，实际 %+v", record.User.Permissions)
	}

	// 第二次启动不应重复执行或报错。
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("升级后再次迁移失败: %v", err)
	}
}

func TestMigrateRejectsChangedAppliedScript(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "checksum.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	if _, err := db.Exec(`UPDATE schema_migrations SET checksum = 'tampered' WHERE version = '0001_init'`); err != nil {
		t.Fatalf("篡改校验和失败: %v", err)
	}
	err = Migrate(ctx, db)
	if err == nil || !strings.Contains(err.Error(), "校验和已变化") {
		t.Fatalf("应拒绝被修改的已应用迁移，实际 %v", err)
	}
}
