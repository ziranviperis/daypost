# 数据模型

本文说明当前 Daypost 的表结构、授权范围、报告文件存储与迁移策略。

一句话版本：**元数据与权限在 SQLite 中，报告正文在不可变 Markdown 版本文件中，附件图片按 SHA-256 去重存放。**

## 1. 设计约束

| 约束 | 落地方式 |
| --- | --- |
| 同一人同一天只有一条报告 | `reports(user_id, report_date)` 唯一约束 |
| 报告正文与元数据可恢复地对应 | 每个版本写入独立文件；`reports.version` 是数据库提交点 |
| 角色可叠加、教师可按组授权 | `user_roles(user_id, role_code, group_id)`，`group_id IS NULL` 表示全局 |
| 学生只属于一个组 | `users.org_unit_id` 指向 `kind = 'group'` 的 `org_units` |
| 初始口令必须修改 | `users.must_change_password` 标记；改密后清零 |
| 附件不会被草稿/报告引用时误删 | `attachments.report_id` + `draft_attachments` 保护引用 |
| 已发布迁移不可修改 | `schema_migrations` 保存版本与脚本 SHA-256 校验和 |

## 2. 表清单

```text
roles ──< role_permissions >── permissions
  │
  └──< user_roles >── users ──< sessions
                         │
                         ├──< reports ──< report_revisions
                         │       │
                         │       └──< attachments >── draft_attachments
                         ├──< attachments
                         └──< audit_logs

org_units (自引用，kind = org | group)
report_fields
schema_migrations
```

### `roles` / `permissions` / `role_permissions`

- `roles(code)`：`student`、`teacher`、`admin`。
- `permissions(code)`：`report.submit`、`report.submit.backfill`、`report.view.self`、`report.view.group`、`admin.users`、`admin.meta`、`audit.view`。
- `role_permissions`：角色到权限点的多对多映射。`student` 可提交/补交/查看本人；`teacher` 增加查看本组；`admin` 拥有全部权限。

### `org_units`

| 列 | 说明 |
| --- | --- |
| `id` | 主键 |
| `parent_id` | 自引用，组织或组的上级 |
| `kind` | `org` 或 `group` |
| `name` | 名称，同一父节点下唯一 |
| `status` | `active` / `disabled` |
| `created_at` | 创建时间 |

### `users`

| 列 | 说明 |
| --- | --- |
| `id` / `username` / `display_name` | 主键、唯一账号、显示名 |
| `password_hash` / `password_algo` | argon2id PHC 字符串与算法标识 |
| `status` | `active` / `disabled` |
| `org_unit_id` | 学生所属组引用；教师的管理范围在 `user_roles.group_id` |
| `must_change_password` | 首次登录是否必须修改初始密码 |
| `created_at` / `updated_at` | 时间戳 |

### `user_roles`

| 列 | 说明 |
| --- | --- |
| `user_id` | 用户 |
| `role_code` | 角色码 |
| `group_id` | `NULL` 为全局角色；非空表示角色只在指定组内生效 |

唯一表达式索引 `(user_id, role_code, IFNULL(group_id, 0))` 防止重复授权。

### `sessions`

| 列 | 说明 |
| --- | --- |
| `token_hash` PK | 会话令牌的 SHA-256 摘要，明文不落库 |
| `user_id` | 所属用户，用户删除时级联 |
| `created_at` / `expires_at` | 有效期 |
| `ip` / `user_agent` | 审计参考 |

### `report_fields`

| 列 | 说明 |
| --- | --- |
| `field_key` UNIQUE | 机器键，页面与 Markdown 解析只认它 |
| `label` / `placeholder` / `hint` | 界面文案 |
| `kind` | `text` / `markdown`；当前编辑器均支持 Markdown |
| `is_required` / `max_length` / `sort_order` | 校验与展示规则 |
| `status` | `active` / `disabled` |

停用字段不会删除历史文件中的内容；重新提交时旧内容会保留。

### `reports` / `report_revisions`

`reports` 保存 `(user_id, report_date)` 唯一报告：

| 列 | 说明 |
| --- | --- |
| `fill_type` | 首次提交判定的 `on_time` / `same_day_late` / `backfill` 快照 |
| `version` | 从 1 开始，每次提交递增；文件路径按此版本不可变 |
| `content_sha256` | 对应版本 Markdown 的摘要 |
| `submitted_at` | RFC3339 UTC |
| `source` | `web` / `import` |

`report_revisions` 以 `(report_id, version)` 记录每个版本摘要、编辑人与时间。

### `attachments` / `draft_attachments`

`attachments`：

| 列 | 说明 |
| --- | --- |
| `id` | 主键 |
| `user_id` | 上传者 |
| `report_id` | 绑定到的正式报告；未绑定为 `NULL` |
| `filename` / `mime` / `size` / `sha256` | 文件元数据 |
| `storage_path` | `uploads/img/<hash>.<ext>` 的路径 |
| `created_at` | 创建时间 |

`draft_attachments(user_id, report_date, attachment_id)` 记录草稿引用的附件。清理器只删除既没有绑定报告、也没有被任何草稿引用的过期附件。

### `audit_logs`

只增不改；记录操作者、动作、目标、IP 与时间。用户删除时 `actor_id` 会被置空。

### `schema_migrations`

保存 `version`、`applied_at` 与 `checksum`。启动时校验已应用脚本的 SHA-256；脚本变化会拒绝启动，提醒新增迁移版本。

## 3. 报告正文文件

新提交写入不可变版本文件：

```text
data/reports/<yyyy>/<mm>/history/<user_id>-<date>.v<n>.md
```

v0.1 的旧路径仍保留读取兼容：

```text
data/reports/<yyyy>/<mm>/<user_id>-<date>.md
```

升级逻辑：

- 读取时优先版本文件；不存在则回退旧版 current 文件。
- 第一次重新提交旧报告时，把旧 current 文件迁移为当前版本的版本文件，再写新版本。
- 文件先写成功，数据库再提交元数据与版本号；文件失败不会破坏旧版本，数据库失败只会留下未被引用的新版本文件。
- 删除用户时清理其报告版本文件、草稿目录与无其他引用的附件文件。

草稿路径：

```text
data/drafts/<user_id>/<date>.md
```

草稿元数据中的 `version` 表示它基于的报告版本：无正式报告时为 `0`；已有报告时只有版本匹配才会自动恢复。v0.1 的 `data/drafts/<user_id>.md` 会按元数据里的 `report_date` 惰性迁移。

## 4. 迁移策略

- 已发布迁移文件不可修改；结构变更必须新增版本。
- `0003_v2_compat` 是 Go 兼容迁移：
  - v0.1 数据库：重建 `users`（移除 `role_code` 等旧列）、创建 `user_roles`、把 `member/leader/admin` 映射到 `student/teacher/admin`、补齐 `report_fields`/`reports` 新列、创建附件表、清理 `ui_strings`。
  - 已经处于 v2 的数据库：补 `must_change_password`、`draft_attachments` 等增量结构。
- 迁移在独立事务内执行；v1→v2 期间临时关闭外键，避免重建 `users` 时触发子表级联删除。
- 升级前应备份整个数据目录；数据库迁移只向前兼容，回滚需要同时恢复旧数据。

## 5. 常见修改

### 改字段标签

```sql
UPDATE report_fields SET label = '今日学习安排' WHERE field_key = 'plan';
```

### 停用字段

```sql
UPDATE report_fields SET status = 'disabled' WHERE field_key = 'issue';
```

### 调整业务规则

| 规则 | 位置 |
| --- | --- |
| 补交期限 | `DAYPOST_BACKFILL_DAYS` |
| 当日截止时刻 | `DAYPOST_SUBMIT_DEADLINE` |
| 字段必填与长度 | `report_fields` |
| 登录有效期 | `DAYPOST_SESSION_TTL` |
| 可信反向代理 | `DAYPOST_TRUST_PROXY` + `DAYPOST_TRUSTED_PROXIES` |

### 新增迁移

在 `internal/storage/migrations/` 下按 `0004_xxx.sql` 命名；需要读取现有 schema 的兼容逻辑放在 Go 迁移中并递增版本名。不要修改已应用的迁移文件。
