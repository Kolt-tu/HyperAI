# syntax=docker/dockerfile:1
# BuildKit 缓存挂载 + 共享 aichat/zrpc 模块（需以仓库根目录为构建上下文）
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

COPY zrpc /src/zrpc
WORKDIR /src/hyperkv-api
COPY hyperkv-api/go.mod hyperkv-api/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY hyperkv-api/. ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/hyperkv-api .

FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates curl \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/hyperkv-api /app/hyperkv-api
RUN chmod +x /app/hyperkv-api

EXPOSE 8090 50056
ENTRYPOINT ["./hyperkv-api"]
