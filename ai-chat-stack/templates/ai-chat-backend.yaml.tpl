http:
  ip: 0.0.0.0
  port: 7080
log:
  level: "${LOG_LEVEL}"
  logPath: "runtime/logs/chat-backend.log"
chat:
  model: "${LLM_MODEL}"
  max_tokens: 16384
  temperature: 0.7
  top_p: 0.9
  presence_penalty: 0
  frequency_penalty: 0
  bot_desc: "你是 FlashChat，由自研 FlashKV 存储与语义向量引擎驱动的极速 AI 助手，请用清晰、简洁、准确的中文回答问题。"
  min_response_tokens: 8192
  context_ttl: 1800
  context_len: 4
dependOn:
  ai-chat-service:
    address: "ai-chat-service:50055"
    accessToken: "${CHAT_SERVICE_TOKEN}"
