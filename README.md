# AI-Chat 微服务平台（Go + Python + 自研 C 语言 kvstore）

一个采用**前后端分离 + 多语言微服务架构**的流式 AI 对话系统，集成了自研 C 语言高性能 KV 存储引擎（`kvstore`）作为精确问答缓存与增量持久化层。

## 系统架构与端口规划

| 服务 / 组件 | 技术栈 | 默认端口 | 核心职责 |
| :--- | :--- | :--- | :--- |
| `ai-chat-backend` | Go + Gin | `7080` | 对外 HTTP 网关、CORS/限流中间件、`octet-stream` 流式输出、托管静态前端 |
| `ai-chat-service` | Go + gRPC | `50055` / `8080` | 核心对话编排（服务端流式 gRPC、上下文裁剪、三层存储协同、Prometheus 指标） |
| `keywords-filter` | Go + gRPC (DFA) | `50053` / `50054` | 敏感词过滤（`Validate`）与关键词提取（`FindAll`），同码双配置独立部署 |
| `tokenizer` | Python + tiktoken | `3002` | 分词与 Token 预算计算（支持通用模型 `cl100k_base` 降级） |
| `kvstore` | C + NtyCo + RESP2 | `2000` | 自研高性能内存 KV 存储，存储 `qa:<问题> -> 回答` 并通过 `journal.aof` 持久化 |
| `mock-openai-api` | Go + Gin | `8083` | 本地开发调试用的 OpenAI SSE 流式模拟服务 |
| `Redis` | Redis | `6379` | 多轮对话上下文逻辑链表（`ID -> PID`，1800s TTL） |
| `MySQL` | MySQL 8.0 | `3306` | `ai_chat.chat_records` 问答记录与 Token 统计永久账本 |

## 分阶段开发里程碑

- [x] **阶段 0**：项目骨架、`.gitignore` 安全隔离与建表 SQL 初始化
- [ ] **阶段 1**：存储底座（WSL 2 MySQL + Redis + 自研 `kvstore` `journal` 持久化）
- [ ] **阶段 2**：`tokenizer` Python 分词预算服务（`:3002`）
- [ ] **阶段 3**：`keywords-filter` 敏感词/关键词过滤 gRPC 服务（`:50053` / `:50054`）
- [ ] **阶段 4**：`mock-openai-api` 本地模拟大模型 SSE 服务（`:8083`）
- [ ] **阶段 5**：`ai-chat-service` 核心流式对话与 Redis 链表上下文（`:50055`）
- [ ] **阶段 6**：`ai-chat-service` 接入自研 `kvstore` 缓存 + MySQL 异步落盘 + Prometheus 指标
- [ ] **阶段 7**：`ai-chat-backend` Web 网关（`:7080`）与前端页面闭环
- [ ] **阶段 8**：运维脚本、交叉编译与阿里云 ECS 部署上线

## 配置约定

所有含密钥或密码的配置文件均已被 `.gitignore` 忽略。拉取代码后，请将各模块下的 `*.config.example.yaml` 复制为 `dev.config.yaml` 再填入本地或生产环境的配置。
