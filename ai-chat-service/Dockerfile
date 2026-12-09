# syntax=docker/dockerfile:1
# BuildKit 缓存挂载：已彻底移除 gRPC / grpc-health-probe，增量构建秒级完成
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/chat-server ./chat-server

FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/chat-server /app/chat-server
RUN chmod +x /app/chat-server

EXPOSE 50055 8080
ENTRYPOINT ["./chat-server"]
CMD ["-config", "/app/config.yaml"]
