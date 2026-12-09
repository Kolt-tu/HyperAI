#!/usr/bin/env bash
# ==============================================================================
# HyperAI 动态配置渲染脚本（模板 + 环境变量 -> 真实 YAML，零外部数据库依赖）
# 用法：
#   bash scripts/render-config.sh <dev|prod> [env_file]
# ==============================================================================
set -euo pipefail

APP_ENV="${1:-}"
ENV_FILE="${2:-}"

if [[ "$APP_ENV" != "dev" && "$APP_ENV" != "prod" ]]; then
  echo "用法: bash scripts/render-config.sh <dev|prod> [env_file]" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STACK_DIR="$ROOT_DIR/ai-chat-stack"
TPL_DIR="$STACK_DIR/templates"
OUT_DIR="$STACK_DIR/configs/$APP_ENV"

if [[ -z "$ENV_FILE" && -f "$STACK_DIR/.env.$APP_ENV" ]]; then
  ENV_FILE="$STACK_DIR/.env.$APP_ENV"
fi

if [[ -n "$ENV_FILE" ]]; then
  if [[ ! -f "$ENV_FILE" ]]; then
    echo "错误: 找不到环境变量文件: $ENV_FILE" >&2
    exit 1
  fi
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    [[ -z "$line" || "$line" =~ ^[[:space:]]*# ]] && continue
    key="${line%%=*}"
    val="${line#*=}"
    val="${val%\"}"
    val="${val#\"}"
    val="${val%\'}"
    val="${val#\'}"
    if [[ -z "${!key+x}" ]]; then
      export "$key=$val"
    fi
  done < "$ENV_FILE"
fi

export APP_ENV
export LOG_LEVEL="${LOG_LEVEL:-$([[ "$APP_ENV" == "dev" ]] && echo debug || echo info)}"
export GIN_MODE="${GIN_MODE:-$([[ "$APP_ENV" == "dev" ]] && echo debug || echo release)}"
export CHAT_SERVICE_TOKEN="${CHAT_SERVICE_TOKEN:-hyperai-internal-chat-token}"
export FILTER_TOKEN="${FILTER_TOKEN:-hyperai-internal-filter-token}"
export LLM_BASE_URL="${LLM_BASE_URL:-https://api.deepseek.com/v1}"
export LLM_PROXY_URL="${LLM_PROXY_URL:-}"
export LLM_MODEL="${LLM_MODEL:-deepseek-chat}"
export LLM_REASONING_EFFORT="${LLM_REASONING_EFFORT:-}"
export LLM_STREAM_IDLE_TIMEOUT="${LLM_STREAM_IDLE_TIMEOUT:-90}"
export KVSTORE_ENABLE_CACHE="${KVSTORE_ENABLE_CACHE:-true}"
export KVSTORE_ENABLE_SEMANTIC="${KVSTORE_ENABLE_SEMANTIC:-true}"
export SEMANTIC_THRESHOLD="${SEMANTIC_THRESHOLD:-0.85}"

REQUIRED_VARS=(
  CHAT_SERVICE_TOKEN
  FILTER_TOKEN
  LLM_BASE_URL
  LLM_API_KEY
)

for var in "${REQUIRED_VARS[@]}"; do
  val="${!var:-}"
  if [[ -z "$val" || "$val" == REPLACE_WITH_* ]]; then
    echo "错误: 环境变量 $var 未设置或仍为占位符（当前环境: $APP_ENV）" >&2
    exit 1
  fi
done

mkdir -p "$OUT_DIR"
chmod 700 "$OUT_DIR"

render_one() {
  local src="$1"
  local dst="$2"
  if command -v envsubst >/dev/null 2>&1; then
    envsubst < "$src" > "$dst"
  else
    python3 - "$src" "$dst" << 'PY'
import os, re, sys
src, dst = sys.argv[1], sys.argv[2]
with open(src, "r", encoding="utf-8") as f:
    text = f.read()
def repl(m):
    return os.environ.get(m.group(1), "")
rendered = re.sub(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}", repl, text)
with open(dst, "w", encoding="utf-8") as f:
    f.write(rendered)
PY
  fi
  chmod 600 "$dst"
}

render_one "$TPL_DIR/ai-chat-service.yaml.tpl" "$OUT_DIR/ai-chat-service.yaml"
render_one "$TPL_DIR/ai-chat-backend.yaml.tpl" "$OUT_DIR/ai-chat-backend.yaml"
render_one "$TPL_DIR/sensitive.yaml.tpl"       "$OUT_DIR/sensitive.yaml"
render_one "$TPL_DIR/keywords.yaml.tpl"        "$OUT_DIR/keywords.yaml"
if [[ "$APP_ENV" == "dev" ]]; then
  render_one "$TPL_DIR/mock-openai.yaml.tpl"   "$OUT_DIR/mock-openai.yaml"
fi

cp -f "$STACK_DIR/configs/kvstore.conf" "$OUT_DIR/kvstore.conf"
cp -f "$STACK_DIR/configs/kvstore-slave.conf" "$OUT_DIR/kvstore-slave.conf"

CONFIG_HASH="$(cat \
  "$OUT_DIR/ai-chat-service.yaml" \
  "$OUT_DIR/ai-chat-backend.yaml" \
  "$OUT_DIR/sensitive.yaml" \
  "$OUT_DIR/keywords.yaml" \
  "$OUT_DIR/kvstore.conf" \
  "$OUT_DIR/kvstore-slave.conf" \
  "$ROOT_DIR/keywords-filter/configs/sensitive-dict.txt" \
  "$ROOT_DIR/keywords-filter/configs/keywords-dict.txt" \
  | sha256sum | awk '{print substr($1,1,8)}')"

KVSTORE_CONF_HASH="$(sha256sum "$OUT_DIR/kvstore.conf" | awk '{print substr($1,1,8)}')"
KVSTORE_SLAVE_CONF_HASH="$(sha256sum "$OUT_DIR/kvstore-slave.conf" | awk '{print substr($1,1,8)}')"
SENSITIVE_CONF_HASH="$(cat "$OUT_DIR/sensitive.yaml" "$ROOT_DIR/keywords-filter/configs/sensitive-dict.txt" | sha256sum | awk '{print substr($1,1,8)}')"
KEYWORDS_CONF_HASH="$(cat "$OUT_DIR/keywords.yaml" "$ROOT_DIR/keywords-filter/configs/keywords-dict.txt" | sha256sum | awk '{print substr($1,1,8)}')"
SERVICE_CONF_HASH="$(sha256sum "$OUT_DIR/ai-chat-service.yaml" | awk '{print substr($1,1,8)}')"
BACKEND_CONF_HASH="$(sha256sum "$OUT_DIR/ai-chat-backend.yaml" | awk '{print substr($1,1,8)}')"

echo "$CONFIG_HASH" > "$OUT_DIR/.config_hash"
cat > "$OUT_DIR/.config_hashes.env" <<EOF
CONFIG_HASH=${CONFIG_HASH}
KVSTORE_CONF_HASH=${KVSTORE_CONF_HASH}
KVSTORE_SLAVE_CONF_HASH=${KVSTORE_SLAVE_CONF_HASH}
SENSITIVE_CONF_HASH=${SENSITIVE_CONF_HASH}
KEYWORDS_CONF_HASH=${KEYWORDS_CONF_HASH}
SERVICE_CONF_HASH=${SERVICE_CONF_HASH}
BACKEND_CONF_HASH=${BACKEND_CONF_HASH}
EOF
chmod 600 "$OUT_DIR/.config_hashes.env"
echo ">>> [$APP_ENV] HyperAI 配置渲染完成: $OUT_DIR (CONFIG_HASH=$CONFIG_HASH)"
