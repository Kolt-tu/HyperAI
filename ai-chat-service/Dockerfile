# syntax=docker/dockerfile:1
# BuildKit 缓存挂载：Go 模块与编译缓存跨部署持久化，增量构建从分钟级降到秒级
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

RUN go install github.com/grpc-ecosystem/grpc-health-probe@v0.4.63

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
COPY --from=builder /go/bin/grpc-health-probe /usr/local/bin/grpc_health_probe
RUN chmod +x /usr/local/bin/grpc_health_probe /app/chat-server

EXPOSE 50055 8080
ENTRYPOINT ["./chat-server"]
CMD ["-config", "/app/config.yaml"]
