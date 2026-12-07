# 变更日志

本项目的所有重要变更都会记录在此文件中。

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [0.1.0] - 2026-12-07

首个可用版本：内网日报提交闭环（登录 → 填写 → 提交 → Markdown 落盘）。

### Added

- **身份与权限**
  - 账号密码登录，口令以 `argon2id` 哈希存储，算法标识随记录保存。
  - 服务端会话表 + HttpOnly Cookie，数据库只保存令牌的 SHA-256 摘要，可即时吊销。
  - `roles` / `permissions` / `role_permissions` 三表建模角色与权限点，权限码由接口返回。
  - 账号不存在时执行等价耗时代校验，避免时序探测。
- **报告提交**
  - 首页即表单，字段数量、顺序、标签、占位提示、必填与长度上限全部由 `report_fields` 表驱动。
  - 提交、重新提交与版本归档：同一人同一天唯一，重复提交使 `version` 自增，旧版本归档为独立 Markdown 文件。
  - 往期补交，带可配置窗口期（`DAYPOST_BACKFILL_DAYS`）与填报类型区分（按时 / 当日迟交 / 补交）。
  - 报告正文以 Markdown 存储，路径为 `data/reports/<yyyy>/<mm>/<user_id>-<date>.md`，历史版本在 `history/` 下。
  - Markdown 解析依赖行尾 `<!-- field:key -->` 标记而非中文标题，字段改名后历史文件仍可读。
- **界面与文案**
  - 前端为无构建步骤的 ES Module 应用，由 Go `embed` 托管。
  - 全部界面文字来自 `ui_strings` 表，经首页注入启动数据下发；缺失时显示键名而非内置兜底文案。
  - 服务端返回的只有机器可读错误码，前端据此查表翻译并高亮对应字段。
  - 支持浅色/深色模式、移动端布局、键盘可达。
- **数据与运维**
  - SQLite（WAL）+ 内嵌迁移器，启动时按文件名顺序执行未应用的脚本。
  - 全部数据表满足 2NF 以上（实际达到 3NF），不存可由其他列推导的冗余列。
  - 组织树 `org_units` 自引用建模，`kind` 预留 `group` 层级；`users.group_id`、`reports.group_id` 为 v1 预留列，恒为 `NULL`。
  - 审计日志记录登录、退出、提交（含 IP）。
  - `daypost healthcheck` 自检子命令，配合 Docker healthcheck 使用。
  - `daypost user add|list|passwd` 账号管理子命令。
  - `scripts/db-inspect.sh` 数据库体检脚本。
- **工程**
  - Makefile（run/build/test/vet/fmt/db-inspect/docker）、多阶段 Dockerfile（distroless）、docker-compose。
  - 单元与集成测试：领域规则表驱动、Markdown 往返、迁移幂等、HTTP 全链路、CSRF 与鉴权边界。
- **文档**
  - README、`docs/DATA-MODEL.md`（含规范化依据与 group 预留说明）、界面截图。

### Known limitations

- 「组」层级只有结构没有实现：无接口、无界面、无逻辑。
- 尚无成员管理界面，账号通过 CLI 或直接写库创建。
- 尚无组织看板、缺交统计、CSV 导出、周聚合与群推送。

---

## 版本说明

- `MAJOR`：数据库结构或权限模型发生不兼容变更，需要人工迁移。
- `MINOR`：新增面向用户的能力，向后兼容。
- `PATCH`：缺陷修复与文档订正。
