#!/usr/bin/env bash
# ==============================================================================
# 微服务镜像构建脚本（兼容全量构建与 CI/CD 增量按需构建）
# 用法：
#   bash build-images.sh [TAG] [SERVICE...]
# 示例：
#   bash build-images.sh 1.0.0                              # 全量构建生产 5 个镜像
#   bash build-images.sh prod-a1b2c3d ai-chat-service       # 仅构建单个变更服务
#   bash build-images.sh dev all-dev                        # 全量构建开发环境 6 个镜像（含 mock-openai-api）
# ==============================================================================
set -euo pipefail

TAG="${1:-1.0.0}"
shift || true

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

PROD_SERVICES=(kvstore tokenizer keywords-filter ai-chat-service ai-chat-backend)
DEV_SERVICES=(kvstore tokenizer keywords-filter ai-chat-service ai-chat-backend mock-openai-api)

if [[ $# -eq 0 ]]; then
  TARGETS=("${PROD_SERVICES[@]}")
elif [[ "$1" == "all-dev" ]]; then
  TARGETS=("${DEV_SERVICES[@]}")
else
  TARGETS=("$@")
fi

TOTAL="${#TARGETS[@]}"
IDX=0
for svc in "${TARGETS[@]}"; do
  IDX=$((IDX + 1))
  case "$svc" in
    kvstore|tokenizer|keywords-filter|ai-chat-service|ai-chat-backend|mock-openai-api)
      echo ">>> [$IDX/$TOTAL] 构建 localhost/aichat/${svc}:${TAG} ..."
      docker build -t "localhost/aichat/${svc}:${TAG}" "$ROOT_DIR/${svc}"
      ;;
    *)
      echo "错误: 未知服务名 '$svc'（可选: ${DEV_SERVICES[*]}）" >&2
      exit 1
      ;;
  esac
done

echo ">>> 镜像构建完成（TAG=${TAG}）！"
docker images | grep "^localhost/aichat/" || true
