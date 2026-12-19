-- Daypost 表结构（v2 重写）
--
-- 约定：
--   1. 组就是 org_units 里 kind = 'group' 的节点，users.org_unit_id 指向它；
--      不再保留 users.group_id / reports.group_id 这类重复来源。
--   2. 角色是多对多：user_roles(user_id, role_code, group_id)。
--      group_id 为 NULL 表示全局角色；非 NULL 表示只在某个组内生效。
--   3. 界面文案不落库，写在 Go 模板里；字段定义（标签/占位/必填/长度/顺序）仍在 report_fields。

CREATE TABLE roles (
    code        TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT ''
);

CREATE TABLE permissions (
    code        TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);

CREATE TABLE role_permissions (
    role_code       TEXT NOT NULL REFERENCES roles(code) ON DELETE CASCADE,
    permission_code TEXT NOT NULL REFERENCES permissions(code) ON DELETE CASCADE,
    PRIMARY KEY (role_code, permission_code)
);

-- 组织树：kind = 'org'（组织）或 'group'（组）。
CREATE TABLE org_units (
    id         INTEGER PRIMARY KEY,
    parent_id  INTEGER REFERENCES org_units(id),
    kind       TEXT    NOT NULL CHECK (kind IN ('org', 'group')),
    name       TEXT    NOT NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    status     TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at TEXT    NOT NULL,
    UNIQUE (parent_id, name)
);

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE,
    display_name  TEXT    NOT NULL,
    password_hash TEXT    NOT NULL,
    password_algo TEXT    NOT NULL,
    status        TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    org_unit_id   INTEGER REFERENCES org_units(id),
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL
);

CREATE TABLE user_roles (
    id        INTEGER PRIMARY KEY,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_code TEXT    NOT NULL REFERENCES roles(code) ON DELETE CASCADE,
    -- NULL = 全局角色；非 NULL = 只在某个组内生效
    group_id  INTEGER REFERENCES org_units(id)
);

-- SQLite 里 NULL 彼此不相等，用表达式索引保证「同一用户同一角色同一范围」唯一
CREATE UNIQUE INDEX idx_user_roles_unique ON user_roles(user_id, role_code, IFNULL(group_id, 0));
CREATE INDEX idx_user_roles_user ON user_roles(user_id);

CREATE TABLE sessions (
    token_hash TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL,
    ip         TEXT    NOT NULL DEFAULT '',
    user_agent TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

-- 报告字段定义：页面四段的唯一来源
CREATE TABLE report_fields (
    id          INTEGER PRIMARY KEY,
    field_key   TEXT    NOT NULL UNIQUE,
    label       TEXT    NOT NULL,
    placeholder TEXT    NOT NULL DEFAULT '',
    hint        TEXT    NOT NULL DEFAULT '',
    kind        TEXT    NOT NULL DEFAULT 'text' CHECK (kind IN ('text', 'markdown')),
    is_required INTEGER NOT NULL DEFAULT 1 CHECK (is_required IN (0, 1)),
    max_length  INTEGER NOT NULL DEFAULT 4000,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);

-- 报告元数据。正文在 Markdown 文件里，这里只存摘要与状态。
CREATE TABLE reports (
    id             INTEGER PRIMARY KEY,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    report_date    TEXT    NOT NULL,                      -- YYYY-MM-DD（业务时区）
    status         TEXT    NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted')),
    fill_type      TEXT    NOT NULL CHECK (fill_type IN ('on_time', 'same_day_late', 'backfill')),
    version        INTEGER NOT NULL DEFAULT 1,
    content_sha256 TEXT    NOT NULL,
    submitted_at   TEXT    NOT NULL,                      -- RFC3339 UTC
    created_at     TEXT    NOT NULL,
    updated_at     TEXT    NOT NULL,
    source         TEXT    NOT NULL DEFAULT 'web' CHECK (source IN ('web', 'import')),
    UNIQUE (user_id, report_date)
);

CREATE INDEX idx_reports_date ON reports(report_date);

CREATE TABLE report_revisions (
    report_id      INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL,
    content_sha256 TEXT    NOT NULL,
    editor_id      INTEGER NOT NULL REFERENCES users(id),
    created_at     TEXT    NOT NULL,
    PRIMARY KEY (report_id, version)
);

-- 图片等附件：先上传、再在正文里以 /a/{id} 引用
CREATE TABLE attachments (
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
);

CREATE INDEX idx_attachments_user ON attachments(user_id);
CREATE INDEX idx_attachments_report ON attachments(report_id);

CREATE TABLE audit_logs (
    id          INTEGER PRIMARY KEY,
    actor_id    INTEGER REFERENCES users(id),
    action      TEXT    NOT NULL,
    target_type TEXT    NOT NULL DEFAULT '',
    target_id   TEXT    NOT NULL DEFAULT '',
    detail      TEXT    NOT NULL DEFAULT '',
    ip          TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL
);

CREATE INDEX idx_audit_actor ON audit_logs(actor_id, created_at);
CREATE INDEX idx_audit_action ON audit_logs(action, created_at);
