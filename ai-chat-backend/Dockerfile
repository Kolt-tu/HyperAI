# syntax=docker/dockerfile:1
# BuildKit 缓存挂载：Go 模块与编译缓存跨部署持久化，增量构建从分钟级降到秒级
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
# 仅复制 Go 源码目录，修改 www/ 静态前端资源时 100% 命中缓存跳过 Go 编译
COPY cmd ./cmd
COPY pkg ./pkg
COPY services ./services
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/chat-backend ./cmd/main.go

FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates curl \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/chat-backend /app/chat-backend
COPY www /app/www
RUN chmod +x /app/chat-backend

EXPOSE 7080
ENTRYPOINT ["./chat-backend"]
CMD ["-config", "/app/config.yaml"]
