#!/usr/bin/env bash
# ==============================================================================
# FlashChat 生产环境（Prod）Docker Swarm 零停机滚动部署脚本
# 零外部数据库依赖（无 MySQL / 无 Redis / 无云向量库），全部数据由自研 FlashKV 承载
# ==============================================================================
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="$ROOT_DIR/ai-chat-stack"
STACK_NAME="${STACK_NAME:-aichat}"
IMAGE_TAG="${IMAGE_TAG:-1.0.0}"
PROD_PUBLISH_PORT="${PROD_PUBLISH_PORT:-7080}"
KVSTORE_PUBLISH_PORT="${KVSTORE_PUBLISH_PORT:-2000}"
SKIP_BUILD="${SKIP_BUILD:-false}"
CLEAN_RENDERED="${CLEAN_RENDERED:-true}"
ENV_FILE="${ENV_FILE:-}"

if [[ -z "$ENV_FILE" && -f "/etc/aichat/prod.env" ]]; then
  ENV_FILE="/etc/aichat/prod.env"
fi

cleanup() {
  if [[ "$CLEAN_RENDERED" == "true" && -d "$STACK_DIR/configs/prod" ]]; then
    rm -rf "$STACK_DIR/configs/prod"
  fi
}
trap cleanup EXIT

echo ">>> [1/5] 渲染 FlashChat 生产配置（动态注入密钥，不落入 Git）..."
bash "$ROOT_DIR/scripts/render-config.sh" prod "$ENV_FILE"
CONFIG_HASH="$(cat "$STACK_DIR/configs/prod/.config_hash")"
export IMAGE_TAG CONFIG_HASH PROD_PUBLISH_PORT KVSTORE_PUBLISH_PORT

if [[ "$SKIP_BUILD" != "true" ]]; then
  echo ">>> [2/5] 构建 FlashChat 全部 5 个微服务镜像 (TAG=${IMAGE_TAG}) ..."
  bash "$STACK_DIR/build-images.sh" "$IMAGE_TAG"
else
  echo ">>> [2/5] SKIP_BUILD=true，跳过镜像构建"
fi

echo ">>> [3/5] 执行 Docker Swarm 零停机滚动部署 (STACK=${STACK_NAME}, TAG=${IMAGE_TAG}, CONFIG_HASH=${CONFIG_HASH}) ..."
cd "$STACK_DIR"
docker stack deploy --resolve-image=never -c compose.prod.yaml "$STACK_NAME"

echo ">>> [4/5] 等待 6 个生产微服务全部就绪并验收网关健康检查 ..."
READY=0
for i in $(seq 1 30); do
  READY="$(docker stack services "$STACK_NAME" --format '{{.Replicas}}' | grep -c '^1/1$' || true)"
  if [[ "$READY" -eq 6 ]] && curl -fsS "http://127.0.0.1:${PROD_PUBLISH_PORT}/api/health" >/dev/null 2>&1; then
    break
  fi
  sleep 2
done

docker stack services "$STACK_NAME"
if [[ "$READY" -ne 6 ]] || ! curl -fsS "http://127.0.0.1:${PROD_PUBLISH_PORT}/api/health" >/dev/null 2>&1; then
  echo "错误: 生产部署健康验收未通过（就绪服务数: ${READY}/6）！" >&2
  exit 1
fi

echo ">>> [5/5] 清理已失效的历史 Swarm configs（保留当前 ${CONFIG_HASH}）..."
for cid in $(docker config ls --format '{{.Name}}' | grep "^${STACK_NAME}_" | grep -v "${CONFIG_HASH}" || true); do
  docker config rm "$cid" >/dev/null 2>&1 || true
done

echo ">>> FlashChat 生产环境部署并验收成功！(TAG=${IMAGE_TAG}, CONFIG_HASH=${CONFIG_HASH})"
