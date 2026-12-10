# syntax=docker/dockerfile:1
# BuildKit 缓存挂载：零依赖纯标准库秒级编译
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64

WORKDIR /src
COPY go.mod ./
COPY resp ./resp
COPY zrpc ./zrpc
COPY cache ./cache
COPY main.go ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/hyperkv-api .

FROM alpine:3.20
RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories \
    && apk add --no-cache tzdata ca-certificates curl \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime

WORKDIR /app
COPY --from=builder /out/hyperkv-api /app/hyperkv-api
RUN chmod +x /app/hyperkv-api

EXPOSE 8090
ENTRYPOINT ["./hyperkv-api"]
