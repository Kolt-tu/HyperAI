FROM python:3.12-slim
WORKDIR /app

COPY tokenizer/requirements.txt /app/
RUN pip install --no-cache-dir -i https://pypi.tuna.tsinghua.edu.cn/simple -r requirements.txt

# 预热下载 cl100k_base 词表打入镜像，防止运行期外网依赖
ENV TIKTOKEN_CACHE_DIR=/app/tiktoken_cache
RUN mkdir -p /app/tiktoken_cache && python -c "import tiktoken; tiktoken.get_encoding('cl100k_base')"

COPY zrpc/zrpc_frame.py tokenizer/tokenizer.py /app/
ENV TOKENIZER_HOST=0.0.0.0 TOKENIZER_PORT=3002

EXPOSE 3002
CMD ["python", "tokenizer.py"]
