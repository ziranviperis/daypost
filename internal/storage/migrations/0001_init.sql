-- Daypost 初始表结构
--
-- 规范化约定（全部数据表满足 2NF 及以上，详见 docs/DATA-MODEL.md）：
--   1. 每张表只存放属于其主键的原子属性；
--   2. 多值属性一律拆表（如角色权限、报告字段），不留逗号分隔串；
--   3. 不存储可由其他列推导出的冗余列；
--   4. 组织层级通过 parent_id 自引用表达，不用路径列冗余（避免传递依赖）。
--
-- 文本一律存放在数据表中（roles.name / report_fields.label / ui_strings.text_value），
-- 代码中不出现任何面向用户的硬编码文案。

-- schema_migrations 由 internal/storage/migrate.go 在迁移前创建，此处不再定义。

-- ---------------------------------------------------------------------------
-- 身份与权限
-- ---------------------------------------------------------------------------

-- 角色：权限的集合。名称属于数据，不写在代码里。
CREATE TABLE roles (
    code        TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT ''
);

-- 权限点（原子能力），供角色引用。
CREATE TABLE permissions (
    code        TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);

-- 角色-权限映射。复合主键，无部分依赖。
CREATE TABLE role_permissions (
    role_code       TEXT NOT NULL REFERENCES roles(code) ON DELETE CASCADE,
    permission_code TEXT NOT NULL REFERENCES permissions(code) ON DELETE CASCADE,
    PRIMARY KEY (role_code, permission_code)
);

-- 组织树。
--   kind = 'org'   组织（v1 已使用）
--   kind = 'group' 组（v1 预留，仅存在于约束中，不写入任何行、无任何业务逻辑）
-- TODO(v2): 引入 group 层级时，只需插入 kind='group' 的行并启用 users.group_id，
--           不需要改动表结构。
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
    id                   INTEGER PRIMARY KEY,
    username             TEXT    NOT NULL UNIQUE,
    display_name         TEXT    NOT NULL,
    password_hash        TEXT    NOT NULL,
    password_algo        TEXT    NOT NULL,
    status               TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    role_code            TEXT    NOT NULL REFERENCES roles(code),
    org_unit_id          INTEGER REFERENCES org_units(id),
    -- v1 预留：所属组。v1 恒为 NULL，不参与任何查询与鉴权。
    group_id             INTEGER REFERENCES org_units(id),
    must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1)),
    last_login_at        TEXT,
    created_at           TEXT    NOT NULL,
    updated_at           TEXT    NOT NULL
);

CREATE INDEX idx_users_role ON users(role_code);
CREATE INDEX idx_users_group ON users(group_id);

-- 登录会话。只存令牌哈希，令牌本身不进数据库。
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

-- ---------------------------------------------------------------------------
-- 报告模板（字段定义即数据）
-- ---------------------------------------------------------------------------

-- 报告字段：标签、占位提示、是否必填、长度上限、排序全部可改，代码只认 field_key。
CREATE TABLE report_fields (
    id          INTEGER PRIMARY KEY,
    field_key   TEXT    NOT NULL UNIQUE,
    label       TEXT    NOT NULL,
    placeholder TEXT    NOT NULL DEFAULT '',
    is_required INTEGER NOT NULL DEFAULT 1 CHECK (is_required IN (0, 1)),
    max_length  INTEGER NOT NULL DEFAULT 4000,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);

-- 界面文案键值对。前端所有可见文字均由此表提供。
CREATE TABLE ui_strings (
    text_key   TEXT PRIMARY KEY,
    text_value TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- ---------------------------------------------------------------------------
-- 报告主体
-- ---------------------------------------------------------------------------

-- 报告元数据。正文不在此表：正文以 Markdown 文件形式落盘，
-- 表内只保存内容摘要（content_sha256）与状态，避免同一份正文两处存储。
CREATE TABLE reports (
    id             INTEGER PRIMARY KEY,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    report_date    TEXT    NOT NULL,                      -- YYYY-MM-DD（按配置时区）
    status         TEXT    NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted')),
    fill_type      TEXT    NOT NULL CHECK (fill_type IN ('on_time', 'same_day_late', 'backfill')),
    version        INTEGER NOT NULL DEFAULT 1,
    content_sha256 TEXT    NOT NULL,
    submitted_at   TEXT    NOT NULL,                      -- RFC3339 UTC
    created_at     TEXT    NOT NULL,
    updated_at     TEXT    NOT NULL,
    -- v1 预留：提交时所在的组。v1 恒为 NULL。
    group_id       INTEGER REFERENCES org_units(id),
    UNIQUE (user_id, report_date)
);

CREATE INDEX idx_reports_date ON reports(report_date);
CREATE INDEX idx_reports_group ON reports(group_id);

-- 报告历史版本。复合主键 (report_id, version)，无部分依赖。
CREATE TABLE report_revisions (
    report_id      INTEGER NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL,
    content_sha256 TEXT    NOT NULL,
    editor_id      INTEGER NOT NULL REFERENCES users(id),
    created_at     TEXT    NOT NULL,
    PRIMARY KEY (report_id, version)
);

-- 审计日志：只增不改。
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
