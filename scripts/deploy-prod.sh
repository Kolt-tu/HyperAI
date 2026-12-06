#!/usr/bin/env bash
# ==============================================================================
# 生产环境（Prod）Docker Swarm 零停机滚动部署脚本（运行在阿里云 ECS）
# 可由 GitLab CD 通过 SSH 自动调用，也可在 ECS 手工执行：
#   IMAGE_TAG=prod-abc1234 bash scripts/deploy-prod.sh
#
# 支持的环境变量：
#   IMAGE_TAG            镜像标签（默认 1.0.0，CI 传入 prod-<short_sha> 或 <tag>）
#   STACK_NAME           Swarm Stack 名（默认 aichat）
#   ENV_FILE             宿主机密钥文件（默认优先读取当前环境变量，否则尝试 /etc/aichat/prod.env）
#   STOP_MYSQL_ON_BUILD  2G 云主机编译期间是否临时停 MySQL 释放内存（默认 true）
#   SKIP_BUILD           仅更新配置不重编镜像时设为 true（默认 false）
#   CLEAN_RENDERED       部署完成后是否清理临时明文配置目录（默认 true）
# ==============================================================================
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="$ROOT_DIR/ai-chat-stack"
STACK_NAME="${STACK_NAME:-aichat}"
IMAGE_TAG="${IMAGE_TAG:-1.0.0}"
PROD_PUBLISH_PORT="${PROD_PUBLISH_PORT:-7080}"
STOP_MYSQL_ON_BUILD="${STOP_MYSQL_ON_BUILD:-true}"
SKIP_BUILD="${SKIP_BUILD:-false}"
CLEAN_RENDERED="${CLEAN_RENDERED:-true}"
ENV_FILE="${ENV_FILE:-}"

if [[ -z "$ENV_FILE" && -f "/etc/aichat/prod.env" ]]; then
  ENV_FILE="/etc/aichat/prod.env"
fi

MYSQL_STOPPED_BY_SCRIPT=false
cleanup() {
  if [[ "$MYSQL_STOPPED_BY_SCRIPT" == "true" ]]; then
    echo ">>> [cleanup] 恢复宿主机 MySQL 服务 ..."
    systemctl start mysql || true
  fi
  if [[ "$CLEAN_RENDERED" == "true" && -d "$STACK_DIR/configs/prod" ]]; then
    rm -rf "$STACK_DIR/configs/prod"
  fi
}
trap cleanup EXIT

echo ">>> [1/5] 渲染生产环境配置文件（不入 Git，动态生成）..."
bash "$ROOT_DIR/scripts/render-config.sh" prod "$ENV_FILE"
CONFIG_HASH="$(cat "$STACK_DIR/configs/prod/.config_hash")"
export IMAGE_TAG CONFIG_HASH PROD_PUBLISH_PORT

if [[ "$SKIP_BUILD" != "true" ]]; then
  echo ">>> [2/5] 构建生产微服务镜像 (TAG=${IMAGE_TAG}) ..."
  if [[ "$STOP_MYSQL_ON_BUILD" == "true" ]] && systemctl is-active --quiet mysql 2>/dev/null; then
    echo ">>> 临时停止宿主机 MySQL 腾出物理内存（2C 2G 保护）..."
    systemctl stop mysql
    MYSQL_STOPPED_BY_SCRIPT=true
  fi

  bash "$STACK_DIR/build-images.sh" "$IMAGE_TAG"

  if [[ "$MYSQL_STOPPED_BY_SCRIPT" == "true" ]]; then
    echo ">>> 编译完成，恢复宿主机 MySQL ..."
    systemctl start mysql
    MYSQL_STOPPED_BY_SCRIPT=false
  fi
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

echo ">>> 生产环境部署并验收成功！(TAG=${IMAGE_TAG}, CONFIG_HASH=${CONFIG_HASH})"
