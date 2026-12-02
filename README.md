# AI-Chat 微服务对话平台

基于 **Go + Python + 自研 C 语言 `kvstore` + Zilliz 云向量库 + Docker Swarm** 构建的流式 AI 对话系统。

## 架构概览

![整体架构图](docs/images/overall-architecture.png)

```text
Browser (:7080)
  └── ai-chat-backend (Go/Gin 网关: CORS / 令牌桶限流 / octet-stream 流式 / 静态前端 www)
        └── ai-chat-service (Go/gRPC 核心编排: 服务端流 / 上下文裁剪 / Prometheus :8080)
              ├── keywords-filter (Go/gRPC DFA: 敏感词 :50053 & 关键词 :50054)
              ├── tokenizer       (Python/Flask + tiktoken: Token 预算计算 :3002)
              ├── kvstore         (自研 C/NtyCo/RESP2: 精确问答缓存 & journal.aof :2000)
              ├── Redis           (多轮上下文逻辑单链表，1800s TTL :6379)
              ├── MySQL           (ai_chat.chat_records 异步永久落盘 :3306)
              ├── Zilliz Cloud    (Milvus 3.0 RESTful V2: 中文 BM25 向量入库与检索)
              └── LLM API         (兼容 OpenAI 协议，支持本地 mock-openai-api :8083)
```

<details>
<summary>点击展开：系统架构图 / 技术架构图 / 业务流程图 / 项目导图</summary>

- **业务流程图**：![业务流程图](docs/images/business-flow.png)
- **技术架构图**：![技术架构图](docs/images/tech-architecture.png)
- **系统架构图**：![系统架构图](docs/images/system-architecture.png)
- **项目规划导图**：![项目导图](docs/images/project-roadmap.jpg)

</details>

## 核心亮点

- **三段式流式输出**：大模型 HTTP SSE → gRPC Server Stream → HTTP `octet-stream` 逐行 JSON + `Flush()`，低首字延迟并支持优雅关闭。
- **四层存储协同**：自研 `kvstore` 缓存高频独立问答（实测 4.1s → 5ms，命中后异步补写 Redis 上下文防追问断链）；Redis 链表管理多轮上下文；MySQL 异步归档；Zilliz Cloud 云端 BM25 向量化。
- **高并发与可观测性**：`sync.Pool` 复用 gRPC/Redis 连接并自动剔除坏连接；Prometheus 暴露应用耗时（P50/P90/P99）、协程数及业务指标。
- **容器化编排与零停机发布**：全服务多阶段 `Dockerfile`（内置 `grpc_health_probe`）+ `docker stack` 编排 + `order: start-first` 零停机滚动更新与自动回滚。

## 目录结构

| 目录 | 说明 |
| :--- | :--- |
| `ai-chat-backend/` | Gin Web 网关与前端静态资源 `www/`（`:7080`） |
| `ai-chat-service/` | 核心对话编排 gRPC 服务（`:50055` / 指标 `:8080`） |
| `keywords-filter/` | 敏感词（`:50053`）与关键词（`:50054`）过滤 gRPC 服务 |
| `tokenizer/` | Python `tiktoken` 分词预算服务（`:3002`） |
| `kvstore/` | 自研 C 语言内存 KV 存储引擎（`:2000`） |
| `mock-openai-api/` | 本地调试用模拟大模型 SSE 服务（`:8083`） |
| `ai-chat-stack/` | Docker Swarm `compose.yaml`、构建脚本与配置模板 |
| `docs/` | 架构/流程图（`images/`）、建表 SQL（`sql/`）与 gRPC/Protobuf 参考文档（`reference/`） |

## 快速部署（Docker Swarm）

```bash
# 1. 初始化数据库表
sudo mysql < docs/sql/create_db.sql

# 2. 复制并填写生产配置（*.yaml 已被 .gitignore 屏蔽，仅保留本地）
cd ai-chat-stack/configs
cp sensitive.example.yaml       sensitive.yaml
cp keywords.example.yaml        keywords.yaml
cp ai-chat-service.example.yaml ai-chat-service.yaml
cp ai-chat-backend.example.yaml ai-chat-backend.yaml

# 3. 构建全部 5 个多阶段生产镜像
cd .. && ./build-images.sh 1.0.0

# 4. 启动集群并查看健康状态
docker stack deploy -c compose.yaml aichat
docker stack services aichat

# 5. 零停机滚动更新 / 回滚示例
docker service update --image aichat/ai-chat-backend:1.0.1 aichat_ai-chat-backend
docker service rollback aichat_ai-chat-backend
```
