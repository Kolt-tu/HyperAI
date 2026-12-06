FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    GOMEMLIMIT=500MiB

RUN go install github.com/grpc-ecosystem/grpc-health-probe@v0.4.63

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -p 1 -ldflags="-s -w" -o /out/chat-server ./chat-server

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
