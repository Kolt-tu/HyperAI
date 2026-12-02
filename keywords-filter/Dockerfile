# Stage 0: 编译阶段（单核低内存保护，2G 机器也能稳编）
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    GOMAXPROCS=1 GOGC=20

# 编译标准 gRPC 健康探针（独立分层，后续改业务代码自动命中 Docker 缓存）
RUN go install github.com/grpc-ecosystem/grpc-health-probe@v0.4.63

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /out/filter-server ./filter-server

# Stage 1: 极简 Alpine 运行阶段
FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/filter-server /app/filter-server
COPY --from=builder /go/bin/grpc-health-probe /usr/local/bin/grpc_health_probe
RUN chmod +x /usr/local/bin/grpc_health_probe /app/filter-server

ENTRYPOINT ["./filter-server"]
CMD ["-config", "/app/config.yaml", "-dict", "/app/dict.txt"]
