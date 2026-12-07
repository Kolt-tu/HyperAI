FROM python:3.12-slim
WORKDIR /app

# 安装 curl 用于 Docker Swarm healthcheck 与下载离线量化向量模型
RUN apt-get update && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*

COPY requirements.txt /app/
RUN pip install --no-cache-dir -i https://pypi.tuna.tsinghua.edu.cn/simple -r requirements.txt

# 预热下载 cl100k_base 词表打入镜像，防止运行期外网依赖
ENV TIKTOKEN_CACHE_DIR=/app/tiktoken_cache
RUN mkdir -p /app/tiktoken_cache && python -c "import tiktoken; tiktoken.get_encoding('cl100k_base')"

# 预烘焙 INT8 量化版 BAAI/bge-small-zh-v1.5 中文语义模型（仅 ~23MB，100% 离线毫秒级推理）
ENV EMBED_MODEL_DIR=/app/models/bge-small-zh-v1.5
RUN mkdir -p /app/models/bge-small-zh-v1.5 \
    && curl -fsSL https://hf-mirror.com/Xenova/bge-small-zh-v1.5/resolve/main/onnx/model_quantized.onnx \
       -o /app/models/bge-small-zh-v1.5/model_quantized.onnx \
    && curl -fsSL https://hf-mirror.com/Xenova/bge-small-zh-v1.5/resolve/main/tokenizer.json \
       -o /app/models/bge-small-zh-v1.5/tokenizer.json

COPY tokenizer.py /app/
# 容器内改为监听 0.0.0.0 供 Swarm 内网服务访问
RUN sed -i 's/host="127.0.0.1"/host="0.0.0.0"/' /app/tokenizer.py

EXPOSE 3002
CMD ["python", "tokenizer.py"]
