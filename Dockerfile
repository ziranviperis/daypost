# Daypost 容器镜像
#
# 纯 Go 实现（modernc.org/sqlite 不需要 CGO），静态编译后默认放进 distroless；
# 如果 gcr.io 不可达，可用 RUNTIME_IMAGE 换成 alpine 等镜像，并保持非 root 运行。

# 基础镜像可通过 build-arg 覆盖（国内网络可换成镜像加速地址）
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${GO_IMAGE} AS build

# Go 模块代理可通过 build-arg 覆盖（国内构建可设为 https://goproxy.cn,direct）
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /src

# 先只拷贝依赖清单，充分利用构建缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -tags 'osusergo netgo' \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/daypost ./cmd/server

FROM ${RUNTIME_IMAGE}

WORKDIR /app

COPY --from=build /out/daypost /app/daypost
# 静态镜像不含时区数据库，漏掉这一行 TZ 会静默退回 UTC，「今天」就算错了
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo

ENV TZ=Asia/Shanghai \
    DAYPOST_LISTEN=:8080 \
    DAYPOST_DATA_DIR=/app/data

# 无论运行镜像默认用户是什么，都固定用非 root 的 65532 运行
USER 65532:65532

VOLUME ["/app/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/daypost", "healthcheck"]

ENTRYPOINT ["/app/daypost"]
