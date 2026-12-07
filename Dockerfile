# Daypost 容器镜像
#
# 纯 Go 实现（modernc.org/sqlite 不需要 CGO），因此可以静态编译进 distroless，
# 镜像小、无 shell、无包管理器，攻击面最低。

FROM golang:1.25-alpine AS build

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

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=build /out/daypost /app/daypost
# 静态镜像不含时区数据库，漏掉这一行 TZ 会静默退回 UTC，「今天」就算错了
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo

ENV TZ=Asia/Shanghai \
    DAYPOST_LISTEN=:8080 \
    DAYPOST_DATA_DIR=/app/data

VOLUME ["/app/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/daypost", "healthcheck"]

ENTRYPOINT ["/app/daypost"]
