FROM python:3.12-slim
WORKDIR /app

# 安装 curl 用于 Docker Swarm healthcheck
RUN apt-get update && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*

COPY requirements.txt /app/
RUN pip install --no-cache-dir -i https://pypi.tuna.tsinghua.edu.cn/simple -r requirements.txt

# 预热下载 cl100k_base 词表打入镜像，防止全新国内裸机首次对话拉词表超时
ENV TIKTOKEN_CACHE_DIR=/app/tiktoken_cache
RUN mkdir -p /app/tiktoken_cache && python -c "import tiktoken; tiktoken.get_encoding('cl100k_base')"

COPY tokenizer.py /app/
# 容器内改为监听 0.0.0.0 供 Swarm 内网服务访问
RUN sed -i 's/host="127.0.0.1"/host="0.0.0.0"/' /app/tokenizer.py

EXPOSE 3002
CMD ["python", "tokenizer.py"]
