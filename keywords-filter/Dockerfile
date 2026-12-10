# syntax=docker/dockerfile:1
# Stage 0: 编译阶段（BuildKit 缓存挂载 + 共享 aichat/zrpc 模块，需以仓库根目录为构建上下文）
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

COPY zrpc /src/zrpc
WORKDIR /src/keywords-filter
COPY keywords-filter/go.mod keywords-filter/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY keywords-filter/. ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/filter-server ./filter-server

# Stage 1: 极简 Alpine 运行阶段
FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/filter-server /app/filter-server
RUN chmod +x /app/filter-server

ENTRYPOINT ["./filter-server"]
CMD ["-config", "/app/config.yaml", "-dict", "/app/dict.txt"]
