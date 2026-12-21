# Daypost

**一个部署在内网的轻量日报提交系统。**

Daypost 把「谁今天还没交、报告写了什么、哪些内容已经补交」收进一个内网 Web 服务：账号与组织关系明确，报告有提交状态和版本历史，字段与业务规则可配置。

## 功能概览

### 身份与权限

- 账号密码登录；口令使用 `argon2id`（64 MiB / 3 轮 / 2 路并行）哈希存储。
- 服务端会话表只保存会话令牌的 SHA-256 摘要；Cookie 为 `HttpOnly`、`SameSite=Lax`。
- 角色模型：`student` / `teacher` / `admin`，角色可叠加；`teacher` 可按组授权。
- 新账号、批量导入、密码重置、CLI 创建与初始管理员都要求首次登录修改初始密码。
- 登录同时按账号和 IP 限速；支持在可信反向代理后读取 `X-Forwarded-For`。

### 报告

- 字段数量、顺序、标签、占位提示、是否必填、长度上限由 `report_fields` 表驱动。
- 支持当天提交与补交；`fill_type` 记录首次提交时的按时 / 当日迟交 / 补交判定。
- 同一人同一天只有一条报告（数据库唯一约束），重复提交版本号自增。
- 正文以 Markdown 保存在不可变版本文件里；数据库只保存元数据、摘要与版本号。
- 草稿按「用户 + 日期」隔离，自动保存；已提交报告的草稿只在基于当前报告版本时恢复。
- 图片上传限制为 PNG / JPEG / GIF / WebP，默认单张 10 MiB、单用户累计 200 MiB。
- 图片先上传再在正文中引用；提交时与报告元数据在同一事务内绑定，草稿引用不会被孤儿清理误删。

### 首页与组

- 学生首页：近 56 周提交热力图、选中日期状态与提交/补交入口。
- 教师 / 管理员首页：按可管理组汇总学生提交情况、提交明细与只读报告查看。
- 组管理：管理员可创建、重命名、删除组并调整成员；教师只能管理自己范围内的组，且只能把未分组学生加入本组，不能跨组拉人或添加教师/管理员。

### 运维

- 内嵌迁移器：启动时按版本顺序执行迁移；已应用脚本带校验和，禁止原地修改。
- 支持从 v0.1 数据库自动升级到当前结构（含角色、组、附件与密码策略相关变更）。
- 健康检查接口 `GET /healthz` 与容器自检子命令 `daypost healthcheck`。
- 审计日志记录登录、退出、提交、成员与组管理操作。
- 单二进制、无 CGO，可交叉编译到 NAS。

## 角色与权限

| 角色 | 说明 | 主要能力 |
| --- | --- | --- |
| `student` | 学生 | 提交/修改本人报告、补交、查看本人报告 |
| `teacher` | 教师 | 学生能力 + 查看授权组的报告与提交看板 + 管理授权组 |
| `admin` | 管理员 | 全部权限，含成员、组、字段与审计 |

权限判定全部在服务端完成；前端隐藏按钮不承担安全职责。教师的管理组范围保存在 `user_roles.group_id`，学生的归属保存在 `users.org_unit_id`。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 后端 | Go 1.26+，标准库 `net/http` |
| 数据库 | SQLite（WAL），`modernc.org/sqlite`（纯 Go，无 CGO） |
| 迁移 | 内嵌 SQL + 少量 Go 兼容迁移 |
| 口令 | `argon2id` |
| 前端 | Go `html/template` 服务端渲染 + 手写 CSS + 原生 JavaScript，无 Node 构建步骤 |
| 部署 | Docker / Docker Compose，distroless 非 root 镜像 |

## 系统架构

```
浏览器（PC / 手机）
        │ HTTP / HTTPS
        ▼
反向代理（可选） → daypost（单进程 Go）
                    ├─ httpapi  页面 / 表单 / 鉴权 / CSRF / 安全头
                    ├─ auth     口令哈希 / 会话
                    ├─ report   提交规则 / Markdown / 附件
                    ├─ store    唯一持有 SQL 的一层
                    └─ webui    内嵌模板与静态资源
                            │
              ┌─────────────┴─────────────┐
              ▼                           ▼
      data/daypost.db           data/reports/**.md、data/drafts/、data/uploads/
```

分层约定：

- `store` 持有 SQL；
- `report` 持有提交、版本、草稿与附件规则；
- `httpapi` 负责协议、页面渲染与统一授权；
- 报告正文与数据库元数据通过不可变版本文件 + 单个数据库事务协调，避免文件与元数据不一致。

## 快速开始

前置条件：

- Go `1.26+`
- 可选：`sqlite3` 命令行

```bash
git clone <repo-url> daypost && cd daypost
cp .env.example .env
# 至少填写 DAYPOST_ADMIN_PASSWORD（8–128 个字符）
make run
# 打开 http://127.0.0.1:8080
```

首次启动且数据库没有任何用户时，服务会用 `DAYPOST_ADMIN_USER`（默认 `admin`）和 `DAYPOST_ADMIN_PASSWORD` 创建初始管理员；初始管理员首次登录必须修改密码。未设置管理员密码会直接报错退出。

调试模式：

```bash
DAYPOST_DEBUG=1 make run
```

调试模式使用内存数据库、临时数据目录，并创建 `stu1/stu1`、`teacher1/teacher1`、`admin/admin` 等演示账号；生产环境必须保持 `DAYPOST_DEBUG` 为空。

## 配置说明

环境变量优先级：**环境变量 > `.env` > 默认值**。`.env.example` 是完整样例。

| 变量 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `DAYPOST_ADMIN_PASSWORD` | 首次启动必填 | — | 初始管理员密码，8–128 个字符 |
| `DAYPOST_ADMIN_USER` | 否 | `admin` | 初始管理员账号 |
| `DAYPOST_ADMIN_NAME` | 否 | 同账号 | 初始管理员显示名 |
| `DAYPOST_LISTEN` | 否 | `:8080` | 监听地址 |
| `DAYPOST_DATA_DIR` | 否 | `./data` | 数据目录（SQLite、报告、草稿、上传） |
| `DAYPOST_DB_PATH` | 否 | `<数据目录>/daypost.db` | SQLite 路径 |
| `DAYPOST_TIMEZONE` | 否 | `Asia/Shanghai` | 业务时区 |
| `DAYPOST_BACKFILL_DAYS` | 否 | `7` | 允许补交的最大回溯天数，`0` 表示不限 |
| `DAYPOST_SUBMIT_DEADLINE` | 否 | `24:00` | 当日按时提交截止时刻；`24:00` 表示不设截止 |
| `DAYPOST_SESSION_TTL` | 否 | `168h` | 登录会话有效期 |
| `DAYPOST_LOG_LEVEL` | 否 | `info` | `debug` / `info` / `warn` / `error` |
| `DAYPOST_SECURE_COOKIE` | 否 | 空 | HTTPS 反代部署时设为 `1` |
| `DAYPOST_TRUST_PROXY` | 否 | 空 | 是否信任代理提供的 `X-Forwarded-For` |
| `DAYPOST_TRUSTED_PROXIES` | 否 | 空 | 可信代理 IP/CIDR，逗号分隔；直连地址在此列表中才采信 XFF；留空会忽略 XFF 并记录告警 |
| `DAYPOST_DEBUG` | 否 | 空 | 调试模式；生产必须为空 |
| `DAYPOST_ENV_FILE` | 否 | `./.env` | 配置文件路径 |

> 会话 Cookie 本身是随机会话令牌，不再需要 `DAYPOST_SECRET` 之类的前端签名密钥。

## 数据模型

完整说明见 [docs/DATA-MODEL.md](docs/DATA-MODEL.md)。

| 表 | 职责 |
| --- | --- |
| `users` / `user_roles` / `roles` / `permissions` / `role_permissions` | 身份、角色与组范围授权 |
| `org_units` | 组织树；`kind = 'group'` 为组 |
| `sessions` | 登录会话，仅存令牌摘要 |
| `report_fields` | 报告字段定义 |
| `reports` / `report_revisions` | 报告元数据与版本历史 |
| `attachments` / `draft_attachments` | 图片附件与草稿附件保护 |
| `audit_logs` | 审计日志 |
| `schema_migrations` | 迁移版本与脚本校验和 |

报告正文文件：

```text
data/reports/<yyyy>/<mm>/history/<user_id>-<date>.v<n>.md  每个正式版本（不可变）
data/drafts/<user_id>/<date>.md                            按日期隔离的草稿
data/uploads/img/<sha256>.png|jpg|gif|webp                 图片内容（按哈希去重）
```

v0.1 的旧文件 `data/reports/<yyyy>/<mm>/<user_id>-<date>.md` 仍可读取；首次重新提交时会自动迁移为版本文件。v0.1 的旧草稿按元数据里的日期归属迁移。

## 页面与接口

当前是服务端渲染页面，不是 JSON API：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/healthz` | 健康检查 |
| `GET` / `POST` | `/login` | 登录 / 添加账号 |
| `POST` | `/logout` | 退出当前浏览器记住的全部账号会话 |
| `GET` | `/` | 学生状态首页或教师提交看板 |
| `GET` | `/report/{date}` | 填写 / 修改指定日期报告 |
| `POST` | `/report/{date}` | 提交报告 |
| `POST` | `/draft` | 自动保存草稿（JSON，需 `X-Requested-With: daypost`） |
| `POST` | `/draft/delete` | 丢弃指定日期草稿 |
| `POST` | `/upload` | 上传图片（JSON，需 `X-Requested-With: daypost`） |
| `GET` | `/a/{id}` | 读取图片；仅本人、管理员或已绑定报告的授权教师 |
| `GET` | `/groups` | 组管理 |
| `GET` / `POST` | `/members` | 成员管理（管理员） |
| `GET` / `POST` | `/settings` | 设置与修改密码 |
| `POST` | `/switch` | 在已登录账号间快捷切换 |

写表单请求通过同源 `Origin` 校验；JSON 写请求额外要求 `X-Requested-With: daypost`。

## 账号与成员管理

管理员登录后可在「成员管理」中创建、编辑、禁用、删除账号，重置密码，批量操作，或从 Excel 模板导入学生。导入限制单次最多 1000 行，每行密码满足统一策略；密码为空时使用表单中的默认初始密码。

命令行也保留最小账号管理能力：

```bash
daypost user add --username zhangsan --name 张三 --role student
daypost user list
daypost user passwd --username zhangsan
```

`--role` 取 `student` / `teacher` / `admin`。不传 `--password` 会生成随机密码并只打印一次。CLI 创建和密码重置后的账号首次登录必须改密。

## 测试

```bash
make test      # go test ./...
make check     # gofmt + go vet + go test
```

覆盖重点：

- 领域规则：按时 / 迟交 / 补交、补交窗口、未来日期、必填与长度校验。
- Markdown 往返与 HTML 转义。
- 迁移幂等、v0.1 → 当前结构升级、迁移校验和拒绝篡改。
- 文件版本不可变、数据库提交失败时旧版本仍可读。
- 草稿按日期隔离、版本校验、草稿/报告附件清理与配额。
- HTTP 集成：登录、强制改密、退出清理全部快捷账号、教师查看含图报告、组边界、成员管理、批量导入、上传、CSRF 与权限。
- 登录限速与可信代理 IP 解析。

## 部署

### Docker / Compose

```bash
cp .env.example .env      # 至少填写 DAYPOST_ADMIN_PASSWORD
docker compose up -d --build
# 打开 http://<nas-ip>:8080
```

部署要点：

1. `./data`（或 `DAYPOST_DATA_PATH`）必须放在持久卷，容器重建不丢数据。
2. 首次启动后建议清空 `.env` 里的 `DAYPOST_ADMIN_PASSWORD`。
3. 生产环境 `DAYPOST_DEBUG` 必须为空。
4. 反向代理部署时设置 `DAYPOST_SECURE_COOKIE=1`、`DAYPOST_TRUST_PROXY=1`，并配置 `DAYPOST_TRUSTED_PROXIES`；不要把应用直接暴露到公网。
5. 升级前先停止容器并备份整个数据目录；数据库迁移只向前执行，回滚需要同时恢复旧镜像和旧数据备份。
6. 详细 NAS / macvlan 运维步骤见 [docs/NAS-DEPLOY.md](docs/NAS-DEPLOY.md)。

### 升级与回滚

- v0.1 数据库可直接启动当前二进制，启动时自动执行兼容迁移；迁移失败会回滚事务并拒绝启动。
- 迁移记录包含校验和；如果已应用迁移脚本被修改，服务会拒绝启动并提示新增迁移版本。
- 回滚到旧版本时必须恢复升级前的数据备份，因为新结构可能无法被旧二进制理解。

## 项目结构

```text
daypost/
├── cmd/server/            # 入口、装配、健康检查、账号 CLI
├── internal/
│   ├── config/            # 配置加载与校验
│   ├── domain/            # 领域类型、错误码、截止时刻
│   ├── clock/             # 可替换时间源
│   ├── storage/           # SQLite 连接、迁移、v1→v2 兼容升级
│   ├── store/             # SQL 访问层
│   ├── auth/              # argon2id、密码策略、会话
│   ├── report/            # 提交、版本文件、草稿、附件、Markdown
│   ├── httpapi/           # 路由、权限、页面处理
│   └── webui/             # 内嵌模板与静态资源
├── docs/                  # 数据模型与 NAS 部署手册
├── .github/workflows/     # CI（测试、vet、构建、前端语法检查）
├── Dockerfile / docker-compose.yml / Makefile
└── .env.example
```

## 许可证

[MIT](LICENSE)

安全策略见 [SECURITY.md](SECURITY.md)，贡献约定见 [CONTRIBUTING.md](CONTRIBUTING.md)。
