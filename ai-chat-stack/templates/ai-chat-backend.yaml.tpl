http:
  ip: 0.0.0.0
  port: 7080
log:
  level: "${LOG_LEVEL}"
  logPath: "runtime/logs/chat-backend.log"
chat:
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
dependOn:
  ai-chat-service:
    address: "ai-chat-service:50055"
    accessToken: "${CHAT_SERVICE_TOKEN}"
