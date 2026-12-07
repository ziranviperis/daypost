# Daypost

**一个部署在内网的轻量日报提交系统。**

写日报是团队里最容易变形、也最容易漏掉的环节：有人忘了交，有人补交到聊天记录里，管理者想知道「今天谁还没交」只能挨个问。Daypost 把这些动作收进一个内网 Web 服务里——**身份是明确的，提交是有状态的，正文是可读可归档的，界面文案是可以改的。**

<p>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white">
  <img alt="License" src="https://img.shields.io/badge/License-MIT-green">
  <img alt="Deploy" src="https://img.shields.io/badge/Deploy-Docker-2496ED?logo=docker&logoColor=white">
  <img alt="Network" src="https://img.shields.io/badge/Runtime-Intranet%20Only-lightgrey">
  <img alt="Status" src="https://img.shields.io/badge/v0.1-available-brightgreen">
</p>

![登录页](docs/screenshots/login.png)

---

## 目录

- [项目概述](#项目概述)
- [功能特性](#功能特性)
- [界面](#界面)
- [角色与权限](#角色与权限)
- [技术栈](#技术栈)
- [系统架构](#系统架构)
- [快速开始](#快速开始)
- [配置说明](#配置说明)
- [数据模型](#数据模型)
- [API](#api)
- [自定义文案与字段](#自定义文案与字段)
- [账号与成员管理](#账号与成员管理)
- [部署](#部署)
- [项目结构](#项目结构)
- [测试](#测试)
- [路线图](#路线图)
- [常见问题](#常见问题)
- [贡献指南](#贡献指南)
- [安全策略](#安全策略)
- [许可证](#许可证)

---

## 项目概述

Daypost 面向 **小中型团队**，以 **单机、内网、无外部依赖** 为设计前提。它不试图成为项目管理平台，只把一条固定的日常闭环做扎实：

```
登录（身份 + 组织） → 填写当天报告 → 提交 → 正文落成 Markdown 文件
                                    ↘ 漏交可在窗口期内补交，且留痕
```

三条设计取向贯穿全部代码：

| 取向 | 说明 |
| --- | --- |
| **文字即数据** | 页面上的每一句话——字段标签、占位提示、按钮文字、错误提示、角色名——都来自数据库，代码里没有面向用户的硬编码文案。改文案不需要重新编译。 |
| **一份正文只存一处** | 报告的正文以 Markdown 文件落盘，数据库只保存元数据与内容摘要，避免同一份内容两处存储、各说各话。 |
| **结构预留优于过度实现** | 组织层级为将来的「组」预留了字段与约束，但当前版本不含任何 group 逻辑——预留的是结构，不是半成品代码。 |

默认预置的四个字段是「训练计划 / 训练内容 / 训练问题 / 训练总结」，适合训练、教学、值班一类的日常记录；字段本身可在数据库里增删改，因此也适用于普通工作日报。

---

## 功能特性

### v0.1 已实现

**身份识别**

- 账号密码登录，口令以 `argon2id` 哈希存储，登录态使用 HttpOnly Cookie + 服务端会话表（令牌只存 SHA-256 摘要，可即时吊销）。
- 角色与权限点落在数据库：`roles` / `permissions` / `role_permissions` 三张表，接口按权限码判定。
- 账号不存在时同样执行一次等价耗时的哈希校验，避免通过响应时间探测账号是否存在。

**报告提交**

- 首页即表单：字段数量、顺序、标签、占位提示、是否必填、长度上限全部由 `report_fields` 表驱动。
- 支持按任意历史日期提交：今天是「按时提交」，往期是「补交」，二者在数据库里是不同的 `fill_type`。
- 同一人同一天只有一条报告（数据库唯一约束保证），重复提交使版本号自增，旧版本归档为独立 Markdown 文件。
- 提交后可随时回看，页面会自动回填已提交内容。

**数据与运维**

- 正文以 Markdown 存储，路径形如 `data/reports/2026/12/1-2026-12-07.md`，历史版本在 `history/` 子目录。
- 审计日志记录登录、退出、提交等动作（含 IP）。
- 健康检查接口与容器内自检子命令（`daypost healthcheck`）。
- 内置迁移：启动时按文件名顺序执行未应用的 SQL，已应用记录在 `schema_migrations`。

### 后续版本

| 版本 | 内容 |
| --- | --- |
| `v0.2` | 组织看板：按人/按日查看提交情况、缺交名单、CSV 导出 |
| `v0.3` | 周聚合视图与周总结生成，自动推送至绑定的 QQ 群 |
| `v0.4` | 提醒与催报（站内 / 邮件 / 群内提醒） |
| `v1.0` | 备份与恢复、指标暴露、单机恢复演练 |

> 推送能力在数据层以「出站队列」的方式预留，业务表不会因为接入外部系统而变形。

---

## 界面

| 登录 | 每日报告 |
| --- | --- |
| ![登录页](docs/screenshots/login.png) | ![报告页](docs/screenshots/report.png) |

移动端同源可用：手机浏览器打开同一个地址即可填写。

---

## 角色与权限

| 角色 | 说明 | 权限点 |
| --- | --- | --- |
| `member` 成员 | 默认角色 | 提交报告、查看本人报告 |
| `leader` 组长 | 预留（v0.2 起生效） | 成员权限 + 查看本组报告 |
| `admin` 系统管理员 | 初始账号 | 全部权限，含成员、字段与文案管理 |

权限判定全部在服务端完成，遵循「默认拒绝」：未显式授予的能力一律不可用。前端隐藏按钮只是体验优化，不承担安全职责。

---

## 技术栈

| 层 | 选型 | 说明 |
| --- | --- | --- |
| 后端 | **Go 1.25+**，标准库 `net/http` 路由 | 无 Web 框架依赖；单二进制、静态编译 |
| 数据库 | **SQLite（WAL）**，`modernc.org/sqlite` | 纯 Go 驱动，不需要 CGO，交叉编译到 NAS 无痛 |
| 迁移 | 自研极简迁移器（约 150 行） | 启动即迁移，脚本 `embed` 进二进制 |
| 口令 | `argon2id`（`golang.org/x/crypto`） | 64 MiB / 3 轮 / 2 路并行 |
| 前端 | **无构建步骤的 ES Module + 手写 CSS** | 产物即源码，由 Go `embed` 托管；无 Node 依赖，改完即生效 |
| 部署 | Docker / Docker Compose → distroless 静态镜像 | 无 shell、无包管理器 |

依赖只有两个：`modernc.org/sqlite` 与 `golang.org/x/crypto`。

> 前端刻意不引入 React/Vite：这个规模的界面（两个视图、一个表单）不值得为此背上 node_modules 与构建链。前后端在 HTTP 层严格分离（SPA + REST），需要时替换前端不影响后端。

---

## 系统架构

```
┌──────────────────────────── 内网（无外网依赖） ────────────────────────────┐
│                                                                          │
│   浏览器（PC / 手机）                                                     │
│      │ HTTP / HTTPS                                                      │
│      ▼                                                                   │
│   ┌──────────────┐      ┌───────────────────────────────────────────┐    │
│   │ 反向代理(可选) │ ───▶ │  daypost（单进程 Go）                      │    │
│   └──────────────┘      │  ├─ httpapi  路由 / 鉴权 / 安全头 / CSRF    │    │
│                         │  ├─ auth     口令哈希 / 会话                 │    │
│                         │  ├─ report   提交规则 / Markdown 渲染与解析  │    │
│                         │  ├─ store    唯一持有 SQL 的一层             │    │
│                         │  └─ webui    内嵌前端 + 文案注入             │    │
│                         └───────────────┬───────────────────────────┘    │
│                                         │                                │
│                    ┌────────────────────┴────────────────────┐          │
│                    ▼                                         ▼          │
│        data/daypost.db (WAL)                 data/reports/**.md        │
│        元数据 / 会话 / 审计 / 文案              报告正文与历史版本         │
└──────────────────────────────────────────────────────────────────────────┘
```

分层约定：

- `httpapi` 只做协议转换，业务规则一律不写在这里；
- 业务规则在 `report` / `domain` 中，**可以脱离 HTTP 单独测试**；
- SQL 只出现在 `store` 包内，改查询不影响其它层；
- 界面文字不进代码：接口只返回机器可读的错误码，前端按 `error.<CODE>` 去 `ui_strings` 里查。

---

## 快速开始

### 前置条件

- Go `1.25+`
- 可选：`sqlite3` 命令行（用于直接查看数据）

### 运行

```bash
git clone <repo-url> daypost && cd daypost

# 1. 准备配置（至少改掉 DAYPOST_SECRET 与管理员密码）
cp .env.example .env
openssl rand -base64 48     # 把输出填给 DAYPOST_SECRET

# 2. 启动（首次启动自动建表、写入种子数据、创建管理员）
make run

# 3. 打开 http://127.0.0.1:8080
```

首次启动时若 `DAYPOST_ADMIN_PASSWORD` 为空，服务会直接报错退出——不会用默认口令悄悄放行。

### 查看数据库

```bash
make db-inspect          # 用户、角色、权限、字段、报告、版本历史、group 预留检查
make db-shell            # 进入 sqlite3 交互终端
```

---

## 配置说明

全部通过环境变量注入，`KEY=VALUE` 形式的 `.env` 也会被读取。优先级：**环境变量 > `.env` > 默认值**。

| 变量 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `DAYPOST_SECRET` | **是** | — | 会话签名密钥，≥ 32 字符 |
| `DAYPOST_ADMIN_PASSWORD` | 首次启动必填 | — | 初始管理员口令，建好后该变量可移除 |
| `DAYPOST_LISTEN` | 否 | `:8080` | 监听地址 |
| `DAYPOST_DATA_DIR` | 否 | `./data` | 数据目录（数据库 + 报告文件） |
| `DAYPOST_DB_PATH` | 否 | `<数据目录>/daypost.db` | SQLite 路径 |
| `DAYPOST_ADMIN_USER` | 否 | `admin` | 初始管理员账号 |
| `DAYPOST_ADMIN_NAME` | 否 | 同账号 | 初始管理员显示名 |
| `DAYPOST_TIMEZONE` | 否 | `Asia/Shanghai` | 业务时区，决定「今天」是谁 |
| `DAYPOST_BACKFILL_DAYS` | 否 | `7` | 允许补交的最大回溯天数，`0` 表示不限 |
| `DAYPOST_SUBMIT_DEADLINE` | 否 | `24:00` | 当日按时提交的截止时刻，如 `22:00`；`24:00` 表示不设截止 |
| `DAYPOST_SESSION_TTL` | 否 | `168h` | 登录态有效期 |
| `DAYPOST_LOG_LEVEL` | 否 | `info` | `debug` / `info` / `warn` / `error` |
| `DAYPOST_ENV_FILE` | 否 | `./.env` | 配置文件路径 |

---

## 数据模型

完整的表结构、规范化依据与「正文为什么在文件里」的说明见 **[docs/DATA-MODEL.md](docs/DATA-MODEL.md)**。

概要：

| 表 | 职责 |
| --- | --- |
| `users` / `roles` / `permissions` / `role_permissions` | 身份与权限 |
| `org_units` | 组织树（`kind` 预留 `group`） |
| `sessions` | 登录会话（只存令牌摘要） |
| `report_fields` | 页面字段定义（标签即数据） |
| `ui_strings` | 界面文案 |
| `reports` / `report_revisions` | 报告元数据与版本历史 |
| `audit_logs` | 审计日志 |

所有表满足 **2NF 以上**（实际达到 3NF）：不存可由其他列推导的冗余列，多值属性一律拆表。唯一有意保留的派生值是 `reports.fill_type`——判定规则可配置，事后改配置不应追溯改写历史归类。

---

## API

统一前缀 `/api/v1`，JSON 请求与响应。写请求需携带 `X-Requested-With: daypost`（CSRF 防护）。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/healthz` | 公开 | 健康检查 |
| `GET` | `/meta/ui-strings` | 公开 | 界面文案 |
| `POST` | `/auth/login` | 公开 | 登录，下发 HttpOnly Cookie |
| `GET` | `/auth/me` | 登录 | 当前用户、角色与权限 |
| `POST` | `/auth/logout` | 登录 | 退出并吊销会话 |
| `GET` | `/meta/report-fields` | 登录 | 字段定义 |
| `GET` | `/reports/today` | 登录 | 今日报告视图 |
| `GET` | `/reports/{date}` | 登录 | 指定日期报告视图 |
| `POST` | `/reports/{date}/submit` | 登录 | 提交/重新提交 |

错误响应只携带机器可读的码与参数：

```json
{
  "error": {
    "code": "FIELD_REQUIRED",
    "meta": { "field": "training_issue", "field_label": "我今天的训练问题" }
  }
}
```

前端据此查 `ui_strings` 中的 `error.FIELD_REQUIRED`（`{field_label} 不能为空`）并高亮对应输入框。

提交示例：

```bash
curl -c cookie.txt -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' -H 'X-Requested-With: daypost' \
  -d '{"username":"admin","password":"***"}'

curl -b cookie.txt -X POST http://127.0.0.1:8080/api/v1/reports/2026-12-07/submit \
  -H 'Content-Type: application/json' -H 'X-Requested-With: daypost' \
  -d '{"blocks":{"training_plan":"卧推 4×8","training_content":"完成","training_issue":"无","training_summary":"稳定"}}'
```

---

## 自定义文案与字段

这是本项目最重要的可维护性约定：**改文字不改代码**。

```sql
-- 改字段标签
UPDATE report_fields SET label = '今日训练安排' WHERE field_key = 'training_plan';

-- 改按钮文字
UPDATE ui_strings SET text_value = '登录系统' WHERE text_key = 'login.submit';

-- 新增一个字段（页面按 sort_order 自动出现）
INSERT INTO report_fields (field_key, label, placeholder, is_required, max_length, sort_order, status, created_at, updated_at)
VALUES ('training_rpe', '今日主观疲劳 (RPE)', '例如 7', 0, 32, 50, 'active',
        strftime('%Y-%m-%dT%H:%M:%SZ','now'), strftime('%Y-%m-%dT%H:%M:%SZ','now'));

-- 停用字段（历史文件不受影响）
UPDATE report_fields SET status = 'disabled' WHERE field_key = 'training_issue';
```

改完刷新页面即可生效，不需要重新编译或重启。

缺失文案时前端会直接显示键名（例如 `report.title`）而不是内置兜底文字——漏配会在界面上立刻暴露，而不是被硬编码的默认值掩盖。

---

## 账号与成员管理

v0.1 尚未提供管理后台，账号通过命令行创建与维护：

```bash
# 新增成员（不传 --password 会生成随机口令并只打印一次）
go run ./cmd/server user add --username zhangsan --name 张三 --role member

# 查看全部账号
go run ./cmd/server user list

# 重置口令（同时吊销该账号的全部登录态）
go run ./cmd/server user passwd --username zhangsan
```

`--role` 取 `member` / `leader` / `admin`，`--org` 指定所属组织节点（默认根组织）。容器部署时把 `go run ./cmd/server` 换成 `docker compose exec daypost /app/daypost`。

---

## 部署

目标环境：**飞牛 OS（fnOS）等 NAS 上的 Docker 服务，仅内网可达。**

```bash
cp .env.example .env      # 至少填写 DAYPOST_SECRET 与 DAYPOST_ADMIN_PASSWORD
docker compose up -d --build
# 打开 http://<nas-ip>:8080
```

```yaml
services:
  daypost:
    build: .
    restart: unless-stopped
    ports: ["8080:8080"]
    env_file: [.env]
    volumes: [./data:/app/data]   # 必须持久化
    healthcheck:
      test: ["CMD", "/app/daypost", "healthcheck"]
```

部署要点：

1. **`./data` 必须落在持久卷上**——容器重建不丢数据。
2. **`TZ` 必须正确**——容器的日期归属依赖它，静态镜像还需要 `zoneinfo`（Dockerfile 已处理）。
3. **`restart: unless-stopped`**——NAS 重启后自动恢复。
4. **备份**：SQLite 用 `VACUUM INTO` 做热备（不要在 WAL 模式下直接 `cp`），报告目录随 NAS 快照策略备份。
5. **网络边界**：只监听内网，不做公网端口映射；需要外网访问请走 VPN。

---

## 项目结构

```
daypost/
├── cmd/server/            # 入口：装配依赖、优雅关闭、healthcheck 与 user 子命令
├── internal/
│   ├── config/            # 环境变量与 .env 解析、校验
│   ├── domain/            # 领域类型、错误码、截止时刻
│   ├── clock/             # 可替换时间源（测试用）
│   ├── storage/           # 数据库连接、迁移器、SQL 脚本
│   │   └── migrations/    # 0001_init.sql、0002_seed.sql
│   ├── store/             # 唯一持有 SQL 的一层
│   ├── auth/              # argon2id 哈希、会话管理
│   ├── report/            # 提交规则、Markdown 渲染与解析、文件存储
│   ├── httpapi/           # 路由、中间件、处理函数、响应编码
│   └── webui/             # 内嵌前端（static/）与文案注入
├── docs/                  # 数据模型文档、截图
├── scripts/db-inspect.sh  # 数据库体检脚本
├── Dockerfile / docker-compose.yml / Makefile
└── .env.example
```

---

## 测试

```bash
make test     # go test ./...
make check    # fmt + vet + test
```

覆盖重点：

- **领域规则**：按时/迟交/补交判定、补交窗口、未来日期拒绝、必填与长度校验（表驱动）。
- **Markdown 往返**：正文含标题与伪标记时仍能正确回读；字段改标签后历史文件依旧可读。
- **存储层**：迁移幂等、种子数据完整、group 预留区为空。
- **协议层**：未登录 401、错误口令、Cookie 为 HttpOnly、校验错误带 `meta.field`、CSRF 拦截、未知接口返回 JSON 404。
- **前端**：用无头浏览器验证登录 → 四字段渲染 → 提交 → 刷新回填 → 退出，并断言无横向溢出、输入框均有 `label` 关联。

---

## 路线图

- [x] 身份认证（argon2id + 服务端会话）
- [x] 角色与权限点建模
- [x] 字段定义与界面文案外置
- [x] 今日报告提交、重新提交与版本归档
- [x] 往期补交（带期限与类型标记）
- [x] Markdown 正文存储与历史版本
- [x] 审计日志、健康检查、容器化与迁移
- [x] 组织层级与 `group` 结构预留
- [ ] 组织看板、缺交名单、CSV 导出
- [ ] 周聚合视图
- [ ] 周总结推送至 QQ 群
- [ ] 提醒与催报
- [ ] 备份与恢复演练

---

## 常见问题

**为什么正文存成文件而不是数据库？**
长文本、以人读为主、需要能直接打开与备份。Markdown 天然满足；数据库只留元数据与摘要，避免同一份内容两处存储。详见 [docs/DATA-MODEL.md](docs/DATA-MODEL.md)。

**为什么前端不用 React？**
两个视图、一个表单，不值得为它背上构建链和依赖升级负担。前后端在 HTTP 层严格分离，将来换前端不影响后端。

**只有一条 `admin` 记录，怎么加成员？**
用命令行：`daypost user add --username <账号> --role member`（详见[账号与成员管理](#账号与成员管理)）。管理界面是 v0.2 的优先事项——手写 argon2 哈希不现实，所以先提供了 CLI。

**日报会不会被用来考核？**
系统只做记录与统计，不提供评分、排名、内容分析能力。数据如何使用由团队自行约定。

**「今天」是按哪个时区算的？**
按 `DAYPOST_TIMEZONE`（默认 `Asia/Shanghai`）。日期以 `DATE` 存、提交时间以 UTC 存，二者不混用。

---

## 贡献指南

见 [CONTRIBUTING.md](CONTRIBUTING.md)。核心约定：业务规则的改动必须补充测试；界面文字不允许写进代码；表结构变更必须提供可回滚的迁移脚本。

---

## 安全策略

见 [SECURITY.md](SECURITY.md)。**请勿在公开 Issue 中披露未修复的安全问题。**

---

## 许可证

[MIT](LICENSE)
