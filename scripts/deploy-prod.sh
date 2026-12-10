#!/usr/bin/env bash
# ==============================================================================
# HyperAI 生产环境（Prod）Docker Swarm 增量极速零停机部署脚本
# 特性：
#   1. 零外部数据库依赖（无 MySQL / 无 Redis / 无云向量库），全部数据由自研 HyperKV 承载
#   2. 按服务目录内容哈希打标（svc-<git_tree_hash>）：未改动的微服务跳过构建且不重启
#   3. 启用 BuildKit 缓存挂载（Go mod + go-build cache 持久化），单服务增量编译秒级完成
#   4. 按独立配置哈希挂载 Swarm Config，改业务配置不重启 HyperKV / tokenizer / filter
# ==============================================================================
set -euo pipefail

export DOCKER_BUILDKIT=1

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="$ROOT_DIR/ai-chat-stack"
STACK_NAME="${STACK_NAME:-aichat}"
IMAGE_TAG="${IMAGE_TAG:-1.0.0}"
PROD_PUBLISH_PORT="${PROD_PUBLISH_PORT:-7080}"
KVSTORE_PUBLISH_PORT="${KVSTORE_PUBLISH_PORT:-2000}"
SKIP_BUILD="${SKIP_BUILD:-false}"
FORCE_REBUILD="${FORCE_REBUILD:-false}"
CLEAN_RENDERED="${CLEAN_RENDERED:-true}"
ENV_FILE="${ENV_FILE:-}"

if [[ -z "$ENV_FILE" && -f "/etc/aichat/prod.env" ]]; then
  ENV_FILE="/etc/aichat/prod.env"
elif [[ -z "$ENV_FILE" && -f "$STACK_DIR/.env.prod" ]]; then
  ENV_FILE="$STACK_DIR/.env.prod"
fi

if [[ -n "$ENV_FILE" && -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
fi

# 新机器首次部署自动初始化 Docker Swarm，无需手动执行 docker swarm init
if [[ "$(docker info --format '{{.Swarm.LocalNodeState}}' 2>/dev/null || true)" != "active" ]]; then
  echo ">>> 检测到宿主机尚未初始化 Docker Swarm，自动执行初始化..."
  docker swarm init >/dev/null 2>&1 || docker swarm init --advertise-addr 127.0.0.1 >/dev/null
fi

cleanup() {
  if [[ "$CLEAN_RENDERED" == "true" && -d "$STACK_DIR/configs/prod" ]]; then
    rm -rf "$STACK_DIR/configs/prod"
  fi
}
trap cleanup EXIT

# 计算单个或多个目录的内容哈希标签：目录无未提交改动时使用 Git tree hash，确保未改服务 100% 复用镜像不重启
service_tag() {
  local dirs=("$@")
  if git -C "$ROOT_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
     && [[ -z "$(git -C "$ROOT_DIR" status --porcelain -- "${dirs[@]}" 2>/dev/null)" ]]; then
    local combined="" d tree_hash
    for d in "${dirs[@]}"; do
      tree_hash="$(git -C "$ROOT_DIR" rev-parse --short=8 "HEAD:${d}" 2>/dev/null || true)"
      if [[ -z "$tree_hash" ]]; then
        combined=""
        break
      fi
      combined="${combined}${d}:${tree_hash};"
    done
    if [[ -n "$combined" ]]; then
      if [[ "${#dirs[@]}" -eq 1 ]]; then
        echo "svc-${tree_hash}"
      else
        echo "svc-$(printf '%s' "$combined" | sha256sum | cut -c1-8)"
      fi
      return 0
    fi
  fi
  echo "${IMAGE_TAG}"
}

echo ">>> [1/5] 渲染 HyperAI 生产配置（动态注入密钥，按服务独立哈希）..."
bash "$ROOT_DIR/scripts/render-config.sh" prod "$ENV_FILE"
# shellcheck disable=SC1091
source "$STACK_DIR/configs/prod/.config_hashes.env"

KVSTORE_TAG="$(service_tag kvstore)"
TOKENIZER_TAG="$(service_tag tokenizer zrpc)"
EMBEDDING_TAG="$(service_tag embedding zrpc)"
HYPERKV_API_TAG="$(service_tag hyperkv-api zrpc)"
FILTER_TAG="$(service_tag keywords-filter zrpc)"
SERVICE_TAG="$(service_tag ai-chat-service zrpc)"
BACKEND_TAG="$(service_tag ai-chat-backend zrpc)"

export IMAGE_TAG CONFIG_HASH PROD_PUBLISH_PORT KVSTORE_PUBLISH_PORT
export LLM_API_KEY LLM_BASE_URL LLM_PROXY_URL LLM_MODEL LLM_REASONING_EFFORT LLM_STREAM_IDLE_TIMEOUT SEMANTIC_THRESHOLD
export KVSTORE_CONF_HASH KVSTORE_SLAVE_CONF_HASH SENSITIVE_CONF_HASH KEYWORDS_CONF_HASH SERVICE_CONF_HASH BACKEND_CONF_HASH
export KVSTORE_TAG TOKENIZER_TAG EMBEDDING_TAG HYPERKV_API_TAG FILTER_TAG SERVICE_TAG BACKEND_TAG

if [[ "$SKIP_BUILD" != "true" ]]; then
  echo ">>> [2/5] 增量构建变更的微服务镜像（未变更服务自动跳过）..."
  build_if_needed() {
    local svc="$1"
    local tag="$2"
    local img="localhost/aichat/${svc}:${tag}"
    if [[ "$FORCE_REBUILD" != "true" ]] && docker image inspect "$img" >/dev/null 2>&1; then
      echo "    [复用] ${img}（源码未变更，跳过构建）"
      return 0
    fi
    echo "    [构建] ${img} ..."
    case "$svc" in
      tokenizer|embedding|hyperkv-api|keywords-filter|ai-chat-service|ai-chat-backend)
        docker build -t "$img" -f "$ROOT_DIR/${svc}/Dockerfile" "$ROOT_DIR"
        ;;
      *)
        docker build -t "$img" "$ROOT_DIR/${svc}"
        ;;
    esac
  }

  build_if_needed kvstore           "$KVSTORE_TAG"
  build_if_needed tokenizer         "$TOKENIZER_TAG"
  build_if_needed embedding         "$EMBEDDING_TAG"
  build_if_needed hyperkv-api       "$HYPERKV_API_TAG"
  build_if_needed keywords-filter   "$FILTER_TAG"
  build_if_needed ai-chat-service   "$SERVICE_TAG"
  build_if_needed ai-chat-backend   "$BACKEND_TAG"
else
  echo ">>> [2/5] SKIP_BUILD=true，跳过镜像构建"
fi

echo ">>> [3/5] 执行 Docker Swarm 增量滚动部署 (STACK=${STACK_NAME}) ..."
echo "    镜像版本: kvstore=${KVSTORE_TAG}, tokenizer=${TOKENIZER_TAG}, embedding=${EMBEDDING_TAG}, hyperkv-api=${HYPERKV_API_TAG}, filter=${FILTER_TAG}, service=${SERVICE_TAG}, backend=${BACKEND_TAG}"
cd "$STACK_DIR"
docker stack deploy --resolve-image=never -c compose.prod.yaml "$STACK_NAME"

echo ">>> [4/5] 等待 9 个生产微服务全部就绪并验收网关健康检查 ..."
READY=0
for i in $(seq 1 30); do
  READY="$(docker stack services "$STACK_NAME" --format '{{.Replicas}}' | grep -c '^1/1$' || true)"
  if [[ "$READY" -eq 9 ]] && curl -fsS "http://127.0.0.1:${PROD_PUBLISH_PORT}/api/health" >/dev/null 2>&1; then
    break
  fi
  sleep 2
done

docker stack services "$STACK_NAME"
if [[ "$READY" -ne 9 ]] || ! curl -fsS "http://127.0.0.1:${PROD_PUBLISH_PORT}/api/health" >/dev/null 2>&1; then
  echo "错误: 生产部署健康验收未通过（就绪服务数: ${READY}/9）！" >&2
  exit 1
fi

echo ">>> [5/5] 清理已失效的历史 Swarm configs 与悬空容器/镜像（保留 BuildKit 编译缓存）..."
ACTIVE_CONFIGS="aichat_kvstore-conf-${KVSTORE_CONF_HASH}|aichat_kvstore-slave-conf-${KVSTORE_SLAVE_CONF_HASH}|aichat_sensitive-conf-${SENSITIVE_CONF_HASH}|aichat_sensitive-dict-${SENSITIVE_CONF_HASH}|aichat_keywords-conf-${KEYWORDS_CONF_HASH}|aichat_keywords-dict-${KEYWORDS_CONF_HASH}|aichat_chat-service-conf-${SERVICE_CONF_HASH}|aichat_chat-backend-conf-${BACKEND_CONF_HASH}"
for cid in $(docker config ls --format '{{.Name}}' | grep "^${STACK_NAME}_" | grep -Ev "^(${ACTIVE_CONFIGS})$" || true); do
  docker config rm "$cid" >/dev/null 2>&1 || true
done
docker container prune -f >/dev/null 2>&1 || true
docker image prune -f >/dev/null 2>&1 || true

echo ">>> HyperAI 生产环境部署并验收成功！(COMMIT=${IMAGE_TAG}, CONFIG_HASH=${CONFIG_HASH})"
