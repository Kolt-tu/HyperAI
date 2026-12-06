FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    GOMEMLIMIT=500MiB

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -p 1 -ldflags="-s -w" -o /out/chat-backend ./cmd/main.go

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
