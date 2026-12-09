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
  max_tokens: 16384
  temperature: 0.7
  top_p: 0.9
  presence_penalty: 0
  frequency_penalty: 0
  bot_desc: "你是 HyperAI，由自研 HyperKV 存储与语义向量引擎驱动的极速 AI 助手，请用清晰、简洁、准确的中文回答问题。"
  min_response_tokens: 8192
  context_ttl: 1800
  context_len: 4
  reasoning_effort: "${LLM_REASONING_EFFORT}"
  stream_idle_timeout: ${LLM_STREAM_IDLE_TIMEOUT}
# 纯自研单引擎：HyperKV 统一承接精确缓存、原生语义向量检索、多轮上下文、对话账本与 Token 统计
kvstore:
  host: "kvstore"
  port: 2000
  enable_cache: ${KVSTORE_ENABLE_CACHE}
  enable_semantic: ${KVSTORE_ENABLE_SEMANTIC}
  semantic_threshold: ${SEMANTIC_THRESHOLD}
dependOn:
  sensitive:
    address: "sensitive:50053"
    accessToken: "${FILTER_TOKEN}"
  keywords:
    address: "keywords:50054"
    accessToken: "${FILTER_TOKEN}"
  tokenizer:
    address: "http://tokenizer:3002"
  embedding:
    address: "http://embedding:3003"
  hyperkvApi:
    address: "http://hyperkv-api:8090"
