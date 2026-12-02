# Stage 0: 编译 NtyCo 与 kvstore
FROM ubuntu:24.04 AS builder
ENV DEBIAN_FRONTEND=noninteractive
RUN sed -i 's|archive.ubuntu.com|mirrors.aliyun.com|g; s|security.ubuntu.com|mirrors.aliyun.com|g' /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null || true \
    && apt-get update && apt-get install -y --no-install-recommends \
       build-essential gcc make libjemalloc-dev liburing-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY . /src
RUN make clean && make kvstore

# Stage 1: 极简运行镜像（仅保留 jemalloc / uring 运行库 + nc 探活）
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN sed -i 's|archive.ubuntu.com|mirrors.aliyun.com|g; s|security.ubuntu.com|mirrors.aliyun.com|g' /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null || true \
    && apt-get update && apt-get install -y --no-install-recommends \
       libjemalloc2 liburing2 netcat-openbsd \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
RUN mkdir -p /app/data
COPY --from=builder /src/kvstore /app/kvstore
COPY kvstore.conf /app/kvstore.conf

EXPOSE 2000
ENTRYPOINT ["./kvstore"]
CMD ["/app/kvstore.conf"]
