server:
  ip: 0.0.0.0
  port: 50055
  accessToken: "${CHAT_SERVICE_TOKEN}"
log:
  level: "${LOG_LEVEL}"
  logPath: "runtime/logs/chat-service.log"
chat:
  api_key: "${LLM_API_KEY}"
  base_url: "${LLM_BASE_URL}"
  proxy_url: "${LLM_PROXY_URL}"
  model: "${LLM_MODEL}"
  max_tokens: 4096
  temperature: 0.8
  top_p: 0.9
  presence_penalty: 0
  frequency_penalty: 0
  bot_desc: "你是一个专业的 AI 助手，请用清晰、简洁的中文回答用户问题。"
  min_response_tokens: 2048
  context_ttl: 1800
  context_len: 4
# 宿主机或 Dev 容器 MySQL（已彻底移除外部 Redis）
mysql:
  dsn: "${MYSQL_USER}:${MYSQL_PWD}@tcp(${MYSQL_HOST}:${MYSQL_PORT})/${MYSQL_DB}?collation=utf8mb4_unicode_ci&charset=utf8mb4"
  maxLifeTime: 3600
  maxOpenConn: 10
  maxIdleConn: 5
# 自研 kvstore 全面取代 Redis（同时承接 1800s TTL 多轮上下文链表 + 永久精确问答缓存）
kvstore:
  host: "kvstore"
  port: 2000
  enable_cache: ${KVSTORE_ENABLE_CACHE}
dependOn:
  sensitive:
    address: "sensitive:50053"
    accessToken: "${FILTER_TOKEN}"
  keywords:
    address: "keywords:50054"
    accessToken: "${FILTER_TOKEN}"
  tokenizer:
    address: "http://tokenizer:3002"
vectorDB:
  url: "${ZILLIZ_URL}"
  token: "${ZILLIZ_TOKEN}"
  collection: "${ZILLIZ_COLLECTION}"
  timeout: 15
