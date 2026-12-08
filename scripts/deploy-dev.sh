#!/usr/bin/env bash
# ==============================================================================
# 本地开发环境（Dev）一键启动脚本（WSL / 开发机）
# 特点：
#   - 首次运行自动从 .env.dev.example 生成 .env.dev（零外部 API 费用，内置 mock-openai + 自研 HyperKV）
#   - 动态渲染 ai-chat-stack/configs/dev/*.yaml
#   - 启动 docker compose 并等待网关 /api/health 就绪
# 用法：
#   bash scripts/deploy-dev.sh           # 构建并启动开发环境（http://127.0.0.1:17080）
#   bash scripts/deploy-dev.sh down      # 停止并清理开发环境容器（保留数据卷）
# ==============================================================================
set -euo pipefail

ACTION="${1:-up}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="$ROOT_DIR/ai-chat-stack"
ENV_FILE="$STACK_DIR/.env.dev"

if [[ "$ACTION" == "down" ]]; then
  echo ">>> 停止本地开发环境 aichat-dev ..."
  docker compose -f "$STACK_DIR/compose.dev.yaml" down
  exit 0
fi

if [[ ! -f "$ENV_FILE" ]]; then
  echo ">>> 未检测到 $ENV_FILE，自动从 .env.dev.example 初始化本地开发配置 ..."
  cp "$STACK_DIR/.env.dev.example" "$ENV_FILE"
  chmod 600 "$ENV_FILE"
fi

echo ">>> [1/3] 渲染开发环境配置文件 ..."
bash "$ROOT_DIR/scripts/render-config.sh" dev "$ENV_FILE"

echo ">>> [2/3] 构建并启动本地 Dev 栈（compose.dev.yaml）..."
export IMAGE_TAG="${IMAGE_TAG:-dev}"
docker compose --env-file "$ENV_FILE" -f "$STACK_DIR/compose.dev.yaml" up -d --build

DEV_PORT="$(grep -E '^DEV_PUBLISH_PORT=' "$ENV_FILE" | cut -d= -f2 || echo 17080)"
DEV_PORT="${DEV_PORT:-17080}"

echo ">>> [3/3] 等待 Dev 网关就绪 (http://127.0.0.1:${DEV_PORT}/api/health) ..."
for i in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${DEV_PORT}/api/health" >/dev/null 2>&1; then
    echo ""
    echo ">>> 本地开发环境启动成功！"
    echo ">>> 访问地址: http://127.0.0.1:${DEV_PORT}"
    docker compose -f "$STACK_DIR/compose.dev.yaml" ps
    exit 0
  fi
  sleep 2
done

echo "错误: Dev 网关在 60s 内未就绪，请检查日志: docker compose -f $STACK_DIR/compose.dev.yaml logs --tail 50" >&2
exit 1
