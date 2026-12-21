# 贡献指南

感谢你为 Daypost 提交问题或 Pull Request。

## 行为准则

参与本项目即表示同意遵守 [行为准则](./CODE_OF_CONDUCT.md)。

## 提交 Issue

提交前请先搜索已有 Issue。Bug 报告请提供：

1. 版本（`git describe --tags` 或镜像标签）
2. 部署方式（本地 `go run` / Docker Compose）
3. 关键日志片段（先脱敏：不要粘贴密码、会话令牌、真实姓名或完整日报内容）
4. 复现步骤与期望结果

## 开发环境

```bash
git clone <repo-url> daypost && cd daypost
cp .env.example .env
# 填写 DAYPOST_ADMIN_PASSWORD（8–128 个字符）
go run ./cmd/server
```

前端是服务端模板 + 内嵌静态资源，没有 Node / npm 构建步骤。调试可使用：

```bash
DAYPOST_DEBUG=1 go run ./cmd/server
```

## 分支与提交

- 从 `main` 切出功能分支：`feat/<描述>`、`fix/<描述>`、`docs/<描述>`。
- 提交信息遵循 Conventional Commits。
- 一次提交聚焦一件事，格式化改动不要与逻辑改动混在一起。

## 代码要求

| 项 | 要求 |
| --- | --- |
| Go 格式 | `gofmt -l .` 为空 |
| 静态检查 | `go vet ./...` 无告警 |
| 测试 | `go test ./...` 通过；业务规则变更需补回归测试 |
| 前端 | `node --check internal/webui/static/app.js` 通过 |
| 数据库 | 新增结构变更必须新增迁移版本，禁止修改已应用迁移 |

推荐本地验证：

```bash
go test ./...
go vet ./...
go build ./...
node --check internal/webui/static/app.js
```

## 设计约束

- 日报以 `(user_id, report_date)` 唯一。
- 权限判定只在服务端进行，前端隐藏不作为安全手段。
- 报告正文写入不可变版本文件；文件与数据库的提交顺序必须保证旧版本可恢复。
- 草稿按用户 + 日期隔离；草稿附件与正式报告附件都必须被清理器保护。
- 业务代码不直接调用外部系统；外部集成后续统一经 outbox。
- 不引入需要外网常连的运行时依赖。

## 数据库迁移

- 禁止修改已发布迁移文件；迁移器会校验 checksum 并拒绝启动。
- 需要读取现有 schema 的兼容逻辑使用新的 Go 迁移版本。
- 涉及重建被外键引用的表时，必须在迁移连接上临时关闭外键并写升级测试。
- 每个迁移需要增加从旧结构升级的回归测试。

## Pull Request

1. 说明改了什么、为什么、如何验证。
2. 界面变更附截图；配置或行为变化同步更新文档。
3. 数据库结构变化附迁移和升级测试说明。

## 文档

README、`docs/DATA-MODEL.md`、`SECURITY.md` 与 `docs/NAS-DEPLOY.md` 必须与实现一致；文档与行为不符视为 Bug。

## 许可证

你的贡献将以 [MIT License](./LICENSE) 授权。
