#!/usr/bin/env bash
# ==============================================================================
# 动态渲染带密码的微服务配置文件（模板 + 环境变量 -> 真实 YAML）
# 用法：
#   bash scripts/render-config.sh <dev|prod> [env_file]
# 说明：
#   1. 优先使用当前 Shell / GitLab CI/CD 注入的环境变量，缺失时再从 env_file 补齐默认值。
#   2. 严格校验必填密钥不为空且不含 REPLACE_WITH_ 占位符。
#   3. 产物写入 ai-chat-stack/configs/<env>/（权限 600，已被 .gitignore 忽略）。
#   4. 自动计算 8 位配置内容哈希并写入 ai-chat-stack/configs/<env>/.config_hash，
#      供 Docker Swarm 版本化挂载 configs 实现“改配置零停机滚动更新”。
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

# 若未显式传 env_file，且本地存在 .env.<env> 则自动加载（已设置的环境变量优先级更高）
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
    # 去掉首尾引号（若存在）
    val="${val%\"}"
    val="${val#\"}"
    val="${val%\'}"
    val="${val#\'}"
    # 仅在当前进程未显式提供该变量时采用 env_file 中的值（CI Variables 优先）
    if [[ -z "${!key+x}" ]]; then
      export "$key=$val"
    fi
  done < "$ENV_FILE"
fi

# 提供非敏感字段默认值
export APP_ENV
export LOG_LEVEL="${LOG_LEVEL:-$([[ "$APP_ENV" == "dev" ]] && echo debug || echo info)}"
export GIN_MODE="${GIN_MODE:-$([[ "$APP_ENV" == "dev" ]] && echo debug || echo release)}"
export LLM_PROXY_URL="${LLM_PROXY_URL:-}"
export LLM_MODEL="${LLM_MODEL:-deepseek-flash}"
export MYSQL_PORT="${MYSQL_PORT:-3306}"
export MYSQL_USER="${MYSQL_USER:-root}"
export MYSQL_DB="${MYSQL_DB:-ai_chat}"
export KVSTORE_ENABLE_CACHE="${KVSTORE_ENABLE_CACHE:-true}"
export ZILLIZ_URL="${ZILLIZ_URL:-}"
export ZILLIZ_TOKEN="${ZILLIZ_TOKEN:-}"
export ZILLIZ_COLLECTION="${ZILLIZ_COLLECTION:-chat_records}"

# 校验必填变量（严防占位符上线）
REQUIRED_VARS=(
  CHAT_SERVICE_TOKEN
  FILTER_TOKEN
  LLM_BASE_URL
  LLM_API_KEY
  MYSQL_HOST
  MYSQL_PWD
)
if [[ "$APP_ENV" == "prod" ]]; then
  REQUIRED_VARS+=(ZILLIZ_URL ZILLIZ_TOKEN)
fi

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
    key = m.group(1)
    return os.environ.get(key, "")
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

# 同步一份非敏感的 kvstore.conf 方便统一目录引用
cp -f "$STACK_DIR/configs/kvstore.conf" "$OUT_DIR/kvstore.conf"

# 计算配置版本哈希（8 位），用于 Swarm configs 版本化滚动更新
CONFIG_HASH="$(cat \
  "$OUT_DIR/ai-chat-service.yaml" \
  "$OUT_DIR/ai-chat-backend.yaml" \
  "$OUT_DIR/sensitive.yaml" \
  "$OUT_DIR/keywords.yaml" \
  "$OUT_DIR/kvstore.conf" \
  "$ROOT_DIR/keywords-filter/configs/sensitive-dict.txt" \
  "$ROOT_DIR/keywords-filter/configs/keywords-dict.txt" \
  | sha256sum | awk '{print substr($1,1,8)}')"

echo "$CONFIG_HASH" > "$OUT_DIR/.config_hash"
echo ">>> [$APP_ENV] 配置渲染完成: $OUT_DIR (CONFIG_HASH=$CONFIG_HASH)"
