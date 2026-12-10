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

PROD_SERVICES=(kvstore tokenizer embedding hyperkv-api keywords-filter ai-chat-service ai-chat-backend)
DEV_SERVICES=(kvstore tokenizer embedding hyperkv-api keywords-filter ai-chat-service ai-chat-backend mock-openai-api)

if [[ $# -eq 0 ]]; then
  TARGETS=("${PROD_SERVICES[@]}")
elif [[ "$1" == "all-dev" ]]; then
  TARGETS=("${DEV_SERVICES[@]}")
else
  TARGETS=("$@")
fi

export DOCKER_BUILDKIT=1
SKIP_EXISTING="${SKIP_EXISTING:-false}"

TOTAL="${#TARGETS[@]}"
IDX=0
for svc in "${TARGETS[@]}"; do
  IDX=$((IDX + 1))
  case "$svc" in
    kvstore|tokenizer|embedding|hyperkv-api|keywords-filter|ai-chat-service|ai-chat-backend|mock-openai-api)
      IMG="localhost/aichat/${svc}:${TAG}"
      if [[ "$SKIP_EXISTING" == "true" ]] && docker image inspect "$IMG" >/dev/null 2>&1; then
        echo ">>> [$IDX/$TOTAL] 跳过已存在镜像 ${IMG}（代码未变更）"
        continue
      fi
      echo ">>> [$IDX/$TOTAL] 构建 ${IMG} ..."
      case "$svc" in
        tokenizer|embedding|hyperkv-api|keywords-filter|ai-chat-service|ai-chat-backend)
          docker build -t "${IMG}" -f "$ROOT_DIR/${svc}/Dockerfile" "$ROOT_DIR"
          ;;
        *)
          docker build -t "${IMG}" "$ROOT_DIR/${svc}"
          ;;
      esac
      ;;
    *)
      echo "错误: 未知服务名 '$svc'（可选: ${DEV_SERVICES[*]}）" >&2
      exit 1
      ;;
  esac
done

echo ">>> 镜像构建完成（TAG=${TAG}）！"
docker images | grep "^localhost/aichat/" || true
