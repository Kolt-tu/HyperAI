#!/usr/bin/env bash
set -euo pipefail

TAG="${1:-1.0.0}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

echo ">>> [1/5] 构建 aichat/kvstore:${TAG} ..."
docker build -t "aichat/kvstore:${TAG}" "$ROOT_DIR/kvstore"

echo ">>> [2/5] 构建 aichat/tokenizer:${TAG} ..."
docker build -t "aichat/tokenizer:${TAG}" "$ROOT_DIR/tokenizer"

echo ">>> [3/5] 构建 aichat/keywords-filter:${TAG} ..."
docker build -t "aichat/keywords-filter:${TAG}" "$ROOT_DIR/keywords-filter"

echo ">>> [4/5] 构建 aichat/ai-chat-service:${TAG} ..."
docker build -t "aichat/ai-chat-service:${TAG}" "$ROOT_DIR/ai-chat-service"

echo ">>> [5/5] 构建 aichat/ai-chat-backend:${TAG} ..."
docker build -t "aichat/ai-chat-backend:${TAG}" "$ROOT_DIR/ai-chat-backend"

echo ">>> 全部 5 个镜像构建完成！"
docker images | grep "^aichat/"
