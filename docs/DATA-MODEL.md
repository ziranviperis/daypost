# 数据模型

本文说明 Daypost 的表结构、规范化依据，以及「正文为什么存在文件里」。

一句话版本：**元数据在库里、正文在 Markdown 文件里、界面文字在 `ui_strings` 表里、字段定义在 `report_fields` 表里。**

---

## 1. 设计约束

| 约束 | 落地方式 |
| --- | --- |
| 数据表满足 **2NF 以上**（本项目全部达到 3NF） | 每张表只存属于其主键的属性；多值属性一律拆表；不存可由其他列推导的冗余列 |
| 代码中不出现面向用户的文案 | 字段标签在 `report_fields`，界面文字在 `ui_strings`，角色名在 `roles` |
| 预留 `group` 层级但不实现 | `org_units.kind` 含 `'group'` 枚举值；`users.group_id`、`reports.group_id` 两列保留但恒为 `NULL` |
| 同一人同一天只有一条报告 | `reports(user_id, report_date)` 上的唯一约束 |

---

## 2. 表清单

```
roles ──┐                      org_units (自引用，kind = org | group)
        │                          │
        ├─< role_permissions >─ permissions
        │                          │
      users ───────────────────────┘
        │
        ├─< sessions
        ├─< reports ──< report_revisions
        └─< audit_logs

report_fields      （页面字段定义）
ui_strings         （界面文案）
schema_migrations  （迁移记录）
```

### `roles`

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `code` | TEXT PK | `admin` / `leader` / `member` |
| `name` | TEXT | 显示名，例如「系统管理员」 |
| `description` | TEXT | 说明 |

### `permissions` / `role_permissions`

| 表 | 列 | 说明 |
| --- | --- | --- |
| `permissions` | `code` PK, `description` | 原子权限点 |
| `role_permissions` | `role_code` PK1, `permission_code` PK2 | 多对多映射，复合主键 |

`role_permissions` 只存两个外键，没有其它属性，因此不存在任何部分依赖或传递依赖——它是典型的满足 6NF 的连接表。多值属性（一个角色拥有多个权限）拆表存放，避免在 `roles` 里用逗号串表达。

### `org_units`

| 列 | 类型 | 说明 |
| --- | --- | --- |
| `id` | INTEGER PK | |
| `parent_id` | INTEGER NULL → `org_units(id)` | 自引用，表达层级 |
| `kind` | TEXT | `'org'`（组织）或 `'group'`（组，v1 预留） |
| `name` | TEXT | 名称 |
| `sort_order` | INTEGER | 排序 |
| `status` | TEXT | `active` / `disabled` |
| `created_at` | TEXT | |

**没有 `path` 列**。物化路径（如 `/1/4/9/`）是从 `parent_id` 链推导出来的传递闭包，属于冗余存储。虽然它能加速子树查询，但在 v1 的规模下（几十个节点）用递归 CTE 完全够用；需要时再引入，届时作为明确的性能优化记录在案。

### `users`

| 列 | 类型 | 约束 |
| --- | --- | --- |
| `id` | INTEGER PK | |
| `username` | TEXT | UNIQUE |
| `display_name` | TEXT | |
| `password_hash` | TEXT | argon2id PHC 字符串 |
| `password_algo` | TEXT | `argon2id`，便于将来平滑换算法 |
| `status` | TEXT | `active` / `disabled` |
| `role_code` | TEXT | → `roles(code)` |
| `org_unit_id` | INTEGER NULL | → `org_units(id)` |
| `group_id` | INTEGER NULL | **v1 预留，恒为 NULL** |
| `must_change_password` | INTEGER | 0/1 |
| `last_login_at` | TEXT NULL | |
| `created_at` / `updated_at` | TEXT | |

口令只存哈希，算法与哈希写在同一条记录里（`password_algo` + `password_hash`），换算法时按行渐进迁移即可。

### `sessions`

| 列 | 说明 |
| --- | --- |
| `token_hash` PK | 令牌的 SHA-256 摘要，**令牌明文不落库** |
| `user_id` | → `users(id)`，`ON DELETE CASCADE` |
| `created_at` / `expires_at` | 有效期 |
| `ip` / `user_agent` | 审计参考 |

### `report_fields`（页面四段文本的唯一来源）

| 列 | 说明 |
| --- | --- |
| `field_key` UNIQUE | 机器键，如 `training_plan`，代码只认这个 |
| `label` | 界面上显示的文本，如「我今天的训练计划」 |
| `placeholder` | 输入框占位提示 |
| `is_required` | 0/1 |
| `max_length` | 长度上限（按字符数） |
| `sort_order` | 渲染顺序 |
| `status` | `active` / `disabled`，停用即从页面消失 |

### `ui_strings`

`text_key` PK + `text_value`。前端所有可见文字（标题、按钮、错误提示）均在此表；支持 `{name}` 占位符。

### `reports`（元数据，不含正文）

| 列 | 说明 |
| --- | --- |
| `id` | PK |
| `user_id` | → `users(id)` |
| `report_date` | `YYYY-MM-DD`，按业务时区归属 |
| `status` | `submitted` |
| `fill_type` | `on_time` / `same_day_late` / `backfill` |
| `version` | 从 1 开始，每次重新提交 +1 |
| `content_sha256` | 正文摘要，用于校验文件与记录是否一致 |
| `submitted_at` | RFC3339 **UTC** |
| `created_at` / `updated_at` | |
| `group_id` | **v1 预留，恒为 NULL** |
| **UNIQUE** | `(user_id, report_date)` |

### `report_revisions`

`(report_id, version)` 复合主键，记录每个版本的摘要与编辑人。历史正文文件与之一一对应。

### `audit_logs`

只增不改。`actor_id` 可为 NULL（例如账号被删除后保留的日志）。

---

## 3. 为什么这些表满足 2NF / 3NF

以最容易出问题的 `reports` 为例：

- **候选键**：`(user_id, report_date)`；`id` 是代理主键。
- **1NF**：所有列都是原子值，没有数组、没有逗号分隔串。多值属性「报告的多个字段正文」被拆到文件与 `report_fields`，不在这一行里。
- **2NF**：`fill_type`、`version`、`submitted_at` 等全部依赖于 **完整的** `(user_id, report_date)`，不存在只依赖其中一半的列。
- **3NF**：所有非主属性之间没有函数依赖。特别注意——`storage_path` 与字数统计这类**可推导值都没有存**：文件路径由 `(user_id, report_date, version)` 按约定拼出（见 `internal/report/files.go`），避免了 `(user_id, report_date) → version → path` 这样的传递依赖。

唯一有意保留的「派生值」是 `fill_type`。它虽然可以由 `submitted_at` 与 `report_date` 算出来，但判定规则（截止时刻）是**可配置的**，事后改配置不应该追溯改写历史归类。存快照比每次现算更符合事实，这一点在代码与迁移脚本中都有注释说明。

其余表同理：

| 表 | 规范化要点 |
| --- | --- |
| `role_permissions` | 只有两个外键，全键依赖，无冗余 |
| `org_units` | 不存路径、不存子节点数量 |
| `users` | 角色名不冗余存（只存 `role_code`，名称查 `roles`） |
| `report_fields` | 每个字段定义只出现一次，页面按 `sort_order` 取用 |
| `ui_strings` | 键值对，无重复文案存储 |

---

## 4. 正文为什么存成 Markdown 文件

正文是长文本、以人读为主、需要能直接打开、grep、随 NAS 快照备份。因此：

```
data/reports/<yyyy>/<mm>/<user_id>-<date>.md              当前版本
data/reports/<yyyy>/<mm>/history/<user_id>-<date>.v<n>.md 历史版本
```

文件结构：

```markdown
---
report_date: 2026-12-07
user_id: 1
username: admin
display_name: "admin"
version: 1
fill_type: on_time
submitted_at: 2026-12-07T14:36:55Z
---

# 2026-12-07

## 我今天的训练计划 <!-- field:training_plan -->

上肢推日：卧推 4×8 @ 70kg，辅助引体 3×10
```

关键点：**解析依赖行尾的 `<!-- field:key -->` 标记，而不是中文标题**。所以字段标签在库里改了名，历史文件依然能被正确读回（有测试覆盖）。正文里若出现同样的标记文本会被转义，不会破坏回读。

数据库只存摘要与状态，同一份正文不会在两处各存一份、各说各话。

---

## 5. group 层级的预留情况

v1 **没有任何** group 逻辑：没有表的写入、没有接口、没有 UI。预留的是结构，不是代码：

1. `org_units.kind` 的 CHECK 约束接受 `'group'`（当前只有一条 `kind='org'` 的记录）。
2. `users.group_id` 列存在，恒为 `NULL`，已建索引。
3. `reports.group_id` 列存在，恒为 `NULL`，已建索引。
4. `permissions` 里有 `report.view.group` 权限点，只挂在 `leader` / `admin` 上，当前没有任何接口使用它。

**v2 启用时要做的事**：插入 `kind='group'` 的组织节点，把 `users.group_id` 指向它，实现按组聚合查询。**不需要改表结构。**

校验方式：

```bash
sqlite3 data/daypost.db "SELECT kind, COUNT(*) FROM org_units GROUP BY kind;"       # 期望只有 org
sqlite3 data/daypost.db "SELECT COUNT(*) FROM users WHERE group_id IS NOT NULL;"    # 期望 0
sqlite3 data/daypost.db "SELECT COUNT(*) FROM reports WHERE group_id IS NOT NULL;"  # 期望 0
```

有测试 `TestGroupLevelIsReservedButEmpty` 守住这条边界。

---

## 6. 常见修改

### 改字段标签

```sql
UPDATE report_fields SET label = '今日训练安排' WHERE field_key = 'training_plan';
```

刷新页面即生效，无需重启、无需改代码。

### 增删字段

```sql
-- 新增：出现在页面末尾
INSERT INTO report_fields (field_key, label, placeholder, is_required, max_length, sort_order, status, created_at, updated_at)
VALUES ('training_heart_rate', '今日平均心率', '例如 138 bpm', 0, 64, 50, 'active',
        strftime('%Y-%m-%dT%H:%M:%SZ','now'), strftime('%Y-%m-%dT%H:%M:%SZ','now'));

-- 停用（历史文件不受影响，页面不再显示）
UPDATE report_fields SET status = 'disabled' WHERE field_key = 'training_issue';
```

### 改界面文字

```sql
UPDATE ui_strings SET text_value = '登录系统' WHERE text_key = 'login.submit';
```

### 调整提交规则

| 规则 | 位置 |
| --- | --- |
| 补交期限 | 环境变量 `DAYPOST_BACKFILL_DAYS` |
| 当日截止时刻 | 环境变量 `DAYPOST_SUBMIT_DEADLINE`（`24:00` 表示不设截止） |
| 字段必填 | `report_fields.is_required` |
| 字段长度 | `report_fields.max_length` |

### 新增迁移

在 `internal/storage/migrations/` 下按 `0003_xxx.sql` 命名即可，服务启动时按文件名顺序在事务内执行，已应用的记录在 `schema_migrations` 中。
