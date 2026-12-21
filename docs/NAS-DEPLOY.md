# Daypost NAS 部署与运维手册

适用环境：NAS 上的 Linux + Docker Engine + Docker Compose v2（`docker compose`）。
本文以以下目录和网络为例，按实际情况替换 IP 即可：

| 项目 | 示例值 |
| --- | --- |
| 服务部署目录 | `/vol3/apps/daypost` |
| 数据持久化目录 | `/vol3/apps/daypost-data` |
| 备份目录 | `/vol3/apps/daypost-backups` |
| NAS 宿主机 IP / 网卡 | `172.16.181.180` / `ens1f0` |
| 容器独立局域网 IP（macvlan） | `172.16.181.190` |
| 容器端口 | `8080` |
| 访问地址 | `http://172.16.181.190:8080` |

> 约定：标有 `sudo` 的命令需要 root 权限；如果部署账号不能 sudo，请让管理员先完成一次目录初始化和权限设置。
> 部署账号至少需要：对 `/vol3/apps/daypost` 有读写权限、能执行 `docker compose`。

## 架构要点

- 单容器运行，镜像内是静态编译的 Go 程序（distroless，`nonroot` UID 为 `65532`，镜像内没有 shell）。
- NAS 宿主机 IP 是 `172.16.181.180`；服务通过 macvlan 桥接到独立局域网 IP `172.16.181.190`（网卡 `ens1f0`），不使用宿主机端口映射。宿主机本身默认访问不到 `.190`，这是 macvlan 的正常现象；从同一局域网的其他机器访问 `http://172.16.181.190:8080`。
- `/app/data` 绑定挂载到宿主机独立的 `/vol3/apps/daypost-data`，里面包含：
  - `daypost.db`、`daypost.db-wal`、`daypost.db-shm`（SQLite，WAL 模式）
  - `reports/`（报告 Markdown 与历史版本）
  - `drafts/`（草稿）
  - `uploads/img/`（图片附件）
- **更新服务时只替换 `/vol3/apps/daypost` 里的代码/镜像/容器，绝不能动 `/vol3/apps/daypost-data`。**
- 不在 NAS 上开启 debug 模式：`.env` 里 `DAYPOST_DEBUG` 必须为空。

---

## 0. 前置检查

```bash
uname -m                       # 记录架构：x86_64 或 aarch64
docker version
docker compose version
ip -4 addr show
df -h /vol3
```

要求：

- Docker Engine 正常运行，`docker compose` 子命令可用（需 v2.24+，macvlan 覆盖文件里的 `!reset` 依赖该版本；本文环境为 v2.40）。
- 确认 `172.16.181.190` 没有被局域网内其他设备占用，且路由器/DHCP 不会把这个地址分给别的机器。
- 确认宿主机上网卡名称（本文为 `ens1f0`），macvlan 的 `parent` 要与它一致。
- `/vol3` 有足够空间存放数据库、报告和备份。

---

## 1. 首次部署

### 1.1 创建目录与权限（一次性）

```bash
sudo mkdir -p /vol3/apps/daypost /vol3/apps/daypost-data /vol3/apps/daypost-backups
# 容器内进程 UID 为 65532，数据目录必须让它可写
sudo chown -R 65532:65532 /vol3/apps/daypost-data
sudo chmod 750 /vol3/apps/daypost-data
# 数据目录与备份目录不要放在代码目录里面
```

如果部署账号不是 root，再给部署目录和备份目录授权（把 `deploy` 换成实际账号）：

```bash
sudo chown -R deploy:deploy /vol3/apps/daypost /vol3/apps/daypost-backups
```

### 1.2 放置程序代码（二选一）

**方式 A：git（推荐）**

```bash
cd /vol3/apps/daypost
git clone <仓库地址> .
```

如果使用部署令牌，建议只给只读仓库权限；不要把令牌写进 `.env` 或提交到仓库。

**方式 B：上传源码压缩包**

在开发机执行：

```bash
git archive --format=tar.gz -o daypost-src-<版本>.tar.gz HEAD
scp daypost-src-<版本>.tar.gz deploy@172.16.181.180:/vol3/apps/daypost/
```

在 NAS 执行：

```bash
cd /vol3/apps/daypost
tar -xzf daypost-src-<版本>.tar.gz
rm -f daypost-src-<版本>.tar.gz
```

不要删除已有的 `.env`。

### 1.3 创建 `.env`

```bash
cd /vol3/apps/daypost
cp .env.example .env
chmod 600 .env
```

编辑 `.env`，至少确认/修改以下内容：

```dotenv
# 首次启动创建超级管理员；创建成功后建议清空这一行
DAYPOST_ADMIN_PASSWORD=<首次启动用的强密码>
DAYPOST_ADMIN_USER=admin
DAYPOST_ADMIN_NAME=

# 固定版本号，更新/回滚时方便区分镜像
DAYPOST_VERSION=1.0.0

# Docker Compose 宿主机配置
DAYPOST_BIND_IP=172.16.181.190
DAYPOST_PORT=8080
DAYPOST_DATA_PATH=/vol3/apps/daypost-data

# 基础镜像来源（国内网络拉 Docker Hub 不畅时使用镜像加速；本 NAS 使用 docker.1ms.run）
DAYPOST_GO_IMAGE=docker.1ms.run/library/golang:1.26-alpine
DAYPOST_RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

# 容器内配置
DAYPOST_TIMEZONE=Asia/Shanghai
DAYPOST_SESSION_TTL=168h
DAYPOST_LOG_LEVEL=info
DAYPOST_BACKFILL_DAYS=7
DAYPOST_SUBMIT_DEADLINE=24:00

# 生产环境不要开启
DAYPOST_DEBUG=

# 纯内网 HTTP：下面两项保持为空
# 如果前面加了 HTTPS 反向代理：SECURE_COOKIE 和 TRUST_PROXY 设为 1，
# 并把实际反向代理地址填入 DAYPOST_TRUSTED_PROXIES（IP/CIDR，逗号分隔）
DAYPOST_SECURE_COOKIE=
DAYPOST_TRUST_PROXY=
DAYPOST_TRUSTED_PROXIES=
```

说明：

- `DAYPOST_BIND_IP`、`DAYPOST_PORT`、`DAYPOST_DATA_PATH` 只影响 Docker Compose 的端口映射和数据卷挂载；本 NAS 用 macvlan 后端口映射会在 `docker-compose.override.yml` 里清空，`DAYPOST_BIND_IP`/`DAYPOST_PORT` 仅作为未用 macvlan 时的备用配置保留。
- 容器内 `DAYPOST_LISTEN`、`DAYPOST_DATA_DIR`、`DAYPOST_DB_PATH` 已由 `docker-compose.yml` 固定为 `:8080`、`/app/data`、`/app/data/daypost.db`，无需修改。
- `DAYPOST_ADMIN_PASSWORD` 只在数据库里一个用户都没有时使用，首次成功启动后即使保留也不会重置密码；密码必须为 8–128 个字符，初始管理员首次登录后会被要求修改密码。建议首次成功后马上把值清空并保存 `.env`。
- 不要使用 `DAYPOST_DEBUG=1`，它会切到内存数据库并创建演示账号。

### 1.4 配置 macvlan 桥接（本 NAS 实际环境）

在 `docker-compose.override.yml` 里给容器分配独立局域网 IP `172.16.181.190`，并清空默认的宿主机端口映射：

```bash
cd /vol3/apps/daypost
cat > docker-compose.override.yml <<'EOF'
services:
  daypost:
    ports: !reset []
    networks:
      daypost_net:
        ipv4_address: 172.16.181.190
networks:
  daypost_net:
    driver: macvlan
    driver_opts:
      parent: ens1f0
    ipam:
      config:
        - subnet: 172.16.181.0/24
          gateway: 172.16.181.254
EOF
```

说明：

- `docker-compose.override.yml` 是 NAS 本地配置，不进 git；以后同步代码时不要删除它。
- `parent` 必须与 NAS 实际网卡名一致（用 `ip -4 addr show` 确认）；`gateway` 为局域网网关 `172.16.181.254`。
- Compose 会在第一次 `up` 时自动创建 `daypost_daypost_net` 这个 macvlan 网络，不需要手动 `docker network create`。
- 容器上的 `ports: !reset []` 需要 Compose v2.24+；如果 NAS 的 Compose 版本较旧，不要使用 `!reset`，改为把基础 `docker-compose.yml` 里的 `ports` 段落注释/删除。

### 1.5 确认 Compose 配置

```bash
cd /vol3/apps/daypost
docker compose config
```

重点确认输出里：

- `networks.daypost_net` 的 `driver` 是 `macvlan`，`parent: ens1f0`，`subnet: 172.16.181.0/24`
- 服务 `networks.daypost_net.ipv4_address` 是 `172.16.181.190`
- 没有发布 `ports`（macvlan 模式不需要端口映射）
- 数据卷的 `source` 是 `/vol3/apps/daypost-data`，`target` 是 `/app/data`

确认无误后继续。

### 1.6 构建并启动

**在线构建（NAS 可以访问 Docker Hub 和 Go 模块代理时）：**

```bash
cd /vol3/apps/daypost
docker compose build --pull
docker compose up -d
```

**离线构建（NAS 访问不了外网时）：**

在线构建时如果 NAS 拉取 `golang:1.26-alpine` 超时，`.env` 里的 `DAYPOST_GO_IMAGE=docker.1ms.run/library/golang:1.26-alpine` 会自动把构建阶段切到镜像加速源；`gcr.io` 在当前 NAS 可直连，运行阶段保持默认。

在开发机（架构必须与 NAS 一致，例如都是 `x86_64`/`amd64`）执行：

```bash
docker build --platform linux/amd64 -t daypost:1.0.0 .
docker save daypost:1.0.0 | gzip > daypost-1.0.0.tar.gz
scp daypost-1.0.0.tar.gz deploy@172.16.181.180:/vol3/apps/daypost/
```

如果 NAS 是 ARM（`uname -m` 为 `aarch64`），把 `--platform` 改成 `linux/arm64`。

在 NAS 执行：

```bash
cd /vol3/apps/daypost
docker load -i daypost-1.0.0.tar.gz
# 确保 .env 里 DAYPOST_VERSION=1.0.0
docker compose up -d --no-build
```

### 1.7 启动确认

在 NAS 上：

```bash
cd /vol3/apps/daypost
docker compose ps
docker compose logs --tail=100
```

从同一局域网的另一台电脑（不是 NAS 本机）验证：

```bash
curl -fsS http://172.16.181.190:8080/healthz
```

期望结果：

- `docker compose ps` 显示容器为 `running`，健康检查变为 `healthy`（首次启动最多等 30 秒；健康检查是在容器内部访问 `127.0.0.1:8080`，不受 macvlan 隔离影响）。
- 另一台局域网电脑访问 `http://172.16.181.190:8080/healthz` 返回类似：`{"status":"ok","version":"1.0.0"}`。
- 在 NAS 本机 `curl http://172.16.181.190:8080` 不通是 macvlan 的正常现象，不代表服务异常；如果局域网其他机器也打不开，检查 `.190` 是否被占用、交换机/路由器 ARP、宿主机防火墙和 macvlan 父网卡名。

### 1.8 首次登录与收尾

浏览器打开 `http://172.16.181.190:8080`：

1. 用 `DAYPOST_ADMIN_USER`（默认 `admin`）和 `.env` 中设置的 `DAYPOST_ADMIN_PASSWORD` 登录。
2. 进入「设置」修改超级管理员密码。
3. 回到 NAS，把 `.env` 里的 `DAYPOST_ADMIN_PASSWORD=` 清空并保存，保持 `chmod 600 .env`。
4. 如果是全新数据库，此时只有超级管理员账号，没有演示学生/教师；后续可在成员管理中维护账号（或先用 CLI 添加，见下文）。

---

## 2. 日常运维

在 `/vol3/apps/daypost` 目录下执行：

```bash
docker compose ps                 # 查看运行与健康状态
docker compose logs --tail=200    # 查看最近日志
docker compose logs -f --tail=100 # 持续跟踪日志（Ctrl+C 退出）
docker compose restart            # 重启容器
docker compose stop               # 停止
docker compose start              # 启动
```

### 账号与密码（容器内没有 shell，直接执行程序）

```bash
# 查看账号
docker compose exec daypost /app/daypost user list

# 重置某个账号密码（留空 --password 会生成随机密码并只打印一次）
docker compose exec daypost /app/daypost user passwd --username admin

# 新建账号（--role 取 student / teacher / admin）
docker compose exec daypost /app/daypost user add --username zhangsan --name 张三 --role teacher
```

> 不要执行 `docker compose exec daypost sh`，镜像里没有 shell。

---

## 3. 更新服务（标准流程）

核心原则：**数据目录独立存放；更新只替换代码、镜像和容器。**

### 3.1 更新前备份

为了 SQLite WAL 一致性，建议先停容器再打包（内网低峰期，停几秒钟）：

```bash
cd /vol3/apps/daypost
docker compose stop
sudo tar -C /vol3/apps \
  -czf /vol3/apps/daypost-backups/data-$(date +%F-%H%M%S).tgz \
  daypost-data
docker compose start
```

如果 NAS 上装有 `sqlite3` 且不能停服务，可以改用在线备份数据库 + 直接复制其他目录：

```bash
sqlite3 /vol3/apps/daypost-data/daypost.db \
  ".backup '/vol3/apps/daypost-backups/daypost-$(date +%F-%H%M%S).db'"
sudo tar -C /vol3/apps/daypost-data -czf \
  /vol3/apps/daypost-backups/files-$(date +%F-%H%M%S).tgz reports drafts uploads
```

### 3.2 获取新版本代码

**git 方式：**

```bash
cd /vol3/apps/daypost
git fetch --all --tags
git checkout <新版本tag或commit>
# 或：git pull --ff-only
```

**压缩包方式：** 按 1.2 的方式上传并解压覆盖代码目录；`.env` 不在压缩包里，不会被覆盖。

### 3.3 构建并启动新版本

先把 `.env` 里的 `DAYPOST_VERSION` 改为新版本号，然后：

```bash
cd /vol3/apps/daypost
docker compose build --pull
docker compose up -d
docker compose ps
docker compose logs --tail=100
curl -fsS http://172.16.181.190:8080/healthz
```

容器重建后会自动挂载同一个 `/vol3/apps/daypost-data`，数据不会丢。程序启动时会自动执行数据库迁移。

最后用浏览器做一次冒烟检查：

1. 打开首页，用超级管理员登录。
2. 检查学生首页/教师首页、组管理、成员管理可正常打开。
3. 提交或查看一次报告，确认文件读写正常。

### 3.4 回滚

程序只做了向前迁移的数据库迁移时，**旧程序配新数据库可能不兼容**，回滚时要同时恢复代码/镜像和更新前的数据备份。

1. 停服务：

```bash
cd /vol3/apps/daypost
docker compose stop
```

2. 恢复数据（先保留当前数据以便调查）：

```bash
sudo mv /vol3/apps/daypost-data \
  /vol3/apps/daypost-data.rollback-$(date +%F-%H%M%S)
sudo tar -C /vol3/apps -xzf \
  /vol3/apps/daypost-backups/data-<要恢复的时间戳>.tgz
sudo chown -R 65532:65532 /vol3/apps/daypost-data
```

3. 切回旧版本代码/镜像：

- 如果旧版本镜像是单独打过 tag 的：把 `.env` 的 `DAYPOST_VERSION` 改回旧版本号，执行 `docker compose up -d --no-build`。
- 如果用 git 源码构建：`git checkout <旧版本commit>` 后 `docker compose build && docker compose up -d`。

4. 验证健康检查和登录。

> 建议每次发布都给 `DAYPOST_VERSION` 一个明确版本号（如日期或 git 短哈希），这样旧镜像会保留在本地，回滚更快。

---

## 4. 备份与恢复

### 4.1 备份内容

至少备份整个 `/vol3/apps/daypost-data` 目录；`.env` 另行妥善保管（含配置和首次管理员密码，权限 600）。

### 4.2 每日自动备份（示例，root 执行）

先手动创建备份脚本，保证即使打包失败也会把服务重新启动：

```bash
sudo tee /usr/local/sbin/daypost-backup.sh >/dev/null <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

APP_DIR="${DAYPOST_APP_DIR:-/vol3/apps/daypost}"
DATA_ROOT="/vol3/apps"
DATA_NAME="daypost-data"
BACKUP_DIR="/vol3/apps/daypost-backups"
KEEP_DAYS=14
STAMP="$(date +%F-%H%M%S)"
mkdir -p "$BACKUP_DIR"

cd "$APP_DIR"
stopped=0
restore_service() {
  if [ "$stopped" = "1" ]; then
    docker compose start >/dev/null 2>&1 || true
  fi
}
trap restore_service EXIT

docker compose stop
stopped=1
tar -C "$DATA_ROOT" -czf "$BACKUP_DIR/data-$STAMP.tgz" "$DATA_NAME"
find "$BACKUP_DIR" -name 'data-*.tgz' -mtime +"$KEEP_DAYS" -delete
EOF
sudo chmod 700 /usr/local/sbin/daypost-backup.sh
```

先手动执行一次确认可用：

```bash
sudo /usr/local/sbin/daypost-backup.sh
ls -lh /vol3/apps/daypost-backups
docker compose -f /vol3/apps/daypost/docker-compose.yml ps
```

然后加入 `/etc/cron.d/daypost-backup`：

```cron
30 3 * * * root /usr/local/sbin/daypost-backup.sh >> /var/log/daypost-backup.log 2>&1
```

建议定期把备份复制到 NAS 之外的位置，并定期演练恢复。

### 4.3 恢复步骤

```bash
cd /vol3/apps/daypost
docker compose stop
sudo mv /vol3/apps/daypost-data /vol3/apps/daypost-data.old-$(date +%F-%H%M%S)
sudo tar -C /vol3/apps -xzf /vol3/apps/daypost-backups/data-<时间戳>.tgz
sudo chown -R 65532:65532 /vol3/apps/daypost-data
sudo chmod 750 /vol3/apps/daypost-data
docker compose start
docker compose ps
curl -fsS http://172.16.181.190:8080/healthz
```

---

## 5. 故障排查

| 现象 | 排查与处理 |
| --- | --- |
| 容器反复重启、日志报权限错误 | 检查数据目录属主：`ls -ln /vol3/apps/daypost-data`，应为 `65532:65532`；重新执行 `sudo chown -R 65532:65532 /vol3/apps/daypost-data` |
| 启动报端口占用 / `address already in use` | `ss -lntp \| grep ':8080'`，停掉冲突进程或修改 `.env` 的 `DAYPOST_PORT` 后 `docker compose up -d` |
| 启动报 `address already in use` / `failed to allocate gateway` / IP 冲突 | 确认 `172.16.181.190` 未被局域网其他设备占用；确认 `ens1f0` 网卡存在且是 `172.16.181.180` 所在网卡；`docker compose config` 检查 override 是否生效 |
| 局域网访问不了 `.190` | 先在另一台局域网机器测 `ping 172.16.181.190` 和 `curl http://172.16.181.190:8080/healthz`；在 NAS 本机不通是 macvlan 正常现象；检查 `.env`、override、`docker compose ps` 是否 healthy |
| 容器启动报 `permission denied` 访问 `/app/data/daypost.db` | 数据目录属主必须是 `65532:65532`：`sudo chown -R 65532:65532 /vol3/apps/daypost-data` |
| 健康检查一直 unhealthy | `docker compose logs --tail=200`；检查数据目录权限、磁盘空间 `df -h /vol3` |
| 忘了超级管理员密码 | `docker compose exec daypost /app/daypost user list` 确认账号；`docker compose exec daypost /app/daypost user passwd --username admin` 重置（会生成随机新密码并打印一次） |
| 登录后马上掉登录 / Cookie 不生效 | 纯 HTTP 时 `DAYPOST_SECURE_COOKIE` 必须为空；只有 HTTPS 反代后才设 `1`；反代后设置 `DAYPOST_TRUST_PROXY=1`，并配置 `DAYPOST_TRUSTED_PROXIES`；未配置可信代理列表时会忽略 XFF 并在日志中告警 |
| 页面显示的“今天”日期不对 | 确认 `.env` 的 `DAYPOST_TIMEZONE=Asia/Shanghai`，检查容器内 `TZ`（compose 已从该变量注入） |
| 更新后数据不见了 | 执行 `docker compose config`，确认数据卷 source 为 `/vol3/apps/daypost-data`，而不是 `./data`；恢复最近一次备份 |
| `docker compose up` 报 `.env` 不存在 | `cp .env.example .env` 后按 1.3 修改 |
| 忘记当前部署参数 | `docker compose config` 会打印合并后的端口、卷和容器环境变量 |

---

## 6. 安全清单

- `.env` 权限 `600`，只让部署账号和 root 可读；不要提交到 git。
- 首次启动后清空 `DAYPOST_ADMIN_PASSWORD`。
- 生产环境 `DAYPOST_DEBUG` 必须为空。
- 8080 只在内网放行，不要直接暴露到公网；如需外网访问，使用 NAS 上的反向代理 + HTTPS，并设置 `DAYPOST_SECURE_COOKIE=1`、`DAYPOST_TRUST_PROXY=1` 与 `DAYPOST_TRUSTED_PROXIES`。
- 部署令牌/账号尽量只给 `/vol3/apps/daypost`（以及需要时的备份目录）；注意能操作 Docker 的账号在宿主机上权限很大，不要给无关的令牌。
- 备份文件包含报告正文和用户数据，注意备份目录权限和保留期限。
- 浏览器会记住同一浏览器里登录过的多个账号用于免密切换（HttpOnly Cookie，默认 7 天）；点击「退出登录」会吊销并清除本浏览器记住的全部账号会话。在公共电脑上使用完请退出登录，或清除浏览器 Cookie。

---

## 7. 常用变量速查

| 变量 | 作用 | 建议值 |
| --- | --- | --- |
| `DAYPOST_BIND_IP` | 宿主机端口监听的 IP（macvlan override 下不使用） | `172.16.181.190` |
| `DAYPOST_PORT` | 宿主机映射端口（macvlan override 下不使用） | `8080` |
| `DAYPOST_DATA_PATH` | 宿主机数据目录 | `/vol3/apps/daypost-data` |
| `DAYPOST_VERSION` | 镜像 tag / 版本号 | 每次发布使用明确版本号 |
| `DAYPOST_GO_IMAGE` | 构建阶段 Go 镜像 | `docker.1ms.run/library/golang:1.26-alpine` |
| `DAYPOST_RUNTIME_IMAGE` | 运行阶段基础镜像 | `gcr.io/distroless/static-debian12:nonroot` |
| `DAYPOST_ADMIN_USER` | 初始超级管理员账号 | `admin` |
| `DAYPOST_ADMIN_PASSWORD` | 首次初始化超级管理员密码 | 首启前填写，成功后清空 |
| `DAYPOST_TIMEZONE` | 业务时区 | `Asia/Shanghai` |
| `DAYPOST_SESSION_TTL` | 登录会话有效期 | `168h` |
| `DAYPOST_BACKFILL_DAYS` | 允许补交的回溯天数 | `7`（0 表示不限） |
| `DAYPOST_SUBMIT_DEADLINE` | 当日按时提交截止时刻 | `24:00` |
| `DAYPOST_DEBUG` | 调试模式（内存库 + 演示账号） | 生产必须为空 |
| `DAYPOST_SECURE_COOKIE` | 会话 Cookie 加 Secure | 仅 HTTPS 反代后设 `1` |
| `DAYPOST_TRUST_PROXY` | 信任反向代理的 X-Forwarded-For | 仅反代后设 `1` |
| `DAYPOST_TRUSTED_PROXIES` | 允许提供 X-Forwarded-For 的代理 IP/CIDR，逗号分隔 | 仅反代后设置实际代理地址；启用 TRUST_PROXY 时建议设置，留空则忽略 XFF |
| `DAYPOST_LISTEN` | 容器内监听地址（compose 固定） | `:8080` |
| `DAYPOST_DATA_DIR` | 容器内数据目录（compose 固定） | `/app/data` |
| `DAYPOST_DB_PATH` | 容器内数据库路径（compose 固定） | `/app/data/daypost.db` |
