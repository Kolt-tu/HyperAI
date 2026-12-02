# AI-Chat 微服务平台（Go + Python + 自研 C 语言 kvstore + Zilliz 云向量库 + Docker Swarm）

一个采用**前后端分离 + 多语言微服务架构**的流式 AI 对话系统，集成了自研 C 语言高性能 KV 存储引擎（`kvstore`）作为精确问答缓存与增量持久化层，接入 Zilliz Cloud（Milvus 3.0）实现中文 BM25 向量化入库与相似检索，并通过多阶段 `Dockerfile` + Docker Swarm（`docker stack`）实现一键编排与 `start-first` 零停机滚动更新。

## 系统架构与端口规划

| 服务 / 组件 | 技术栈 | 默认端口 | 核心职责 |
| :--- | :--- | :--- | :--- |
| `ai-chat-backend` | Go + Gin | `7080` | 唯一对外 HTTP 入口、CORS/令牌桶限流、`octet-stream` 流式输出、托管前端 `www/`、优雅关闭 |
| `ai-chat-service` | Go + gRPC | `50055` / `8080` | 核心对话编排（服务端流式 gRPC、上下文裁剪、四层存储协同、Prometheus 指标） |
| `keywords-filter` | Go + gRPC (DFA) | `50053` / `50054` | 敏感词过滤（`Validate`）与关键词提取（`FindAll`），同镜像双配置独立部署 |
| `tokenizer` | Python + Flask + tiktoken | `3002` | 分词与 Token 预算计算（支持通用模型 `cl100k_base` 降级与镜像内预热缓存） |
| `kvstore` | C + NtyCo + RESP2 | `2000` | 自研高性能内存 KV 存储，缓存 `qa:<问题> -> 回答` 并通过 `journal.aof` 卷持久化 |
| `mock-openai-api` | Go + Gin | `8083` | 本地开发调试用的 OpenAI SSE 流式模拟服务 |
| `Redis` | Redis | `6379` | 多轮对话上下文逻辑链表（`ID -> PID`，1800s TTL） |
| `MySQL` | MySQL 8.0 | `3306` | `ai_chat.chat_records` 问答记录与 Token 统计永久账本 |
| `Zilliz Cloud` | Milvus 3.0 (RESTful V2) | HTTPS | 云端 BM25 中文自动向量化入库与相似问题检索（可选开关，支持优雅降级） |

## 分阶段开发里程碑

- [x] **阶段 0**：项目骨架、`.gitignore` 安全隔离与建表 SQL 初始化
- [x] **阶段 1**：三层存储底座（MySQL + Redis + 自研 `kvstore` `journal` 持久化）
- [x] **阶段 2**：`tokenizer` Python 分词预算服务（`:3002`）
- [x] **阶段 3**：`keywords-filter` 敏感词/关键词过滤 gRPC 服务（`:50053` / `:50054`）
- [x] **阶段 4**：`mock-openai-api` 本地模拟大模型 SSE 服务（`:8083`）
- [x] **阶段 5**：`ai-chat-service` 核心流式对话与 Redis 链表上下文（`:50055`）
- [x] **阶段 6**：`ai-chat-service` 接入自研 `kvstore` 缓存 + MySQL 异步落盘 + Zilliz 云向量库 + Prometheus 指标
- [x] **阶段 7**：`ai-chat-backend` Web 网关（`:7080`）与前端页面闭环
- [x] **阶段 8**：全套多阶段 `Dockerfile`、`ai-chat-stack/compose.yaml` (`docker stack`) 编排与 `docker service` 零停机滚动更新

## 快速容器化部署（Docker Swarm）

```bash
# 1. 初始化数据库表
sudo mysql < docs/sql/create_db.sql

# 2. 复制并填写生产配置（仅保存在服务器本地，已被 .gitignore 屏蔽）
cd ai-chat-stack/configs
cp sensitive.example.yaml       sensitive.yaml
cp keywords.example.yaml        keywords.yaml
cp ai-chat-service.example.yaml ai-chat-service.yaml
cp ai-chat-backend.example.yaml ai-chat-backend.yaml

# 3. 一键构建全部 5 个多阶段生产镜像
cd .. && ./build-images.sh 1.0.0

# 4. Docker Swarm 一键编排与滚动更新
docker stack deploy -c compose.yaml aichat
docker stack services aichat
```
