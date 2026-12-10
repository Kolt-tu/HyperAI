FROM python:3.12-slim
WORKDIR /app

# 安装 curl 仅用于下载离线量化向量模型
RUN apt-get update && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*

COPY embedding/requirements.txt /app/
RUN pip install --no-cache-dir -i https://pypi.tuna.tsinghua.edu.cn/simple -r requirements.txt

# 预烘焙 INT8 量化版 BAAI/bge-small-zh-v1.5 中文语义模型（仅 ~23MB，100% 离线毫秒级推理）
ENV EMBED_MODEL_DIR=/app/models/bge-small-zh-v1.5
RUN mkdir -p /app/models/bge-small-zh-v1.5 \
    && curl -fsSL https://hf-mirror.com/Xenova/bge-small-zh-v1.5/resolve/main/onnx/model_quantized.onnx \
       -o /app/models/bge-small-zh-v1.5/model_quantized.onnx \
    && curl -fsSL https://hf-mirror.com/Xenova/bge-small-zh-v1.5/resolve/main/tokenizer.json \
       -o /app/models/bge-small-zh-v1.5/tokenizer.json

COPY zrpc/zrpc_frame.py embedding/canonicalizer.py embedding/embedding.py /app/
ENV EMBED_HOST=0.0.0.0 EMBED_PORT=3003

EXPOSE 3003
CMD ["python", "embedding.py"]
