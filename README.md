# FlashChat · Powered by FlashKV

> **零外部数据库依赖（无 Redis / 无 MySQL / 无云向量库）**，基于 **自研 C 语言 `FlashKV`（KV + TTL + 原生向量语义检索 + 原子统计 + `journal.aof` 持久化）+ 本地离线 ONNX 中文语义模型（`bge-small-zh-v1.5`）+ Go gRPC 流式网关 + Docker Swarm + GitLab CI/CD** 打造的极速语义缓存 AI 对话平台。

---

## 核心产品与技术亮点

- **自研 C 语言单核全能引擎 `FlashKV`（`kvstore/`）**：
  - NtyCo 协程网络 + 131,072 槽位 $O(1)$ Hash 引擎（50 并发实测 **64,400+ QPS**，P50 仅 **0.61ms**）；
  - 原生实现 **TTL 过期淘汰**（`SETEX` / `EXPIRE` / `TTL` / `PEXPIREAT`）、**原子计数器**（`INCR` / `INCRBY`）、**原生 float32 向量索引与余弦相似度 Top-K 检索**（`VSET` / `VSEARCH` / `VDEL` / `VSIZE`），全命令通过 `io_uring` + `mmap` `journal.aof` 跨重启无损恢复；
  - **彻底移除外部 Redis、MySQL 与外部云向量库**，所有精确缓存、语义向量、多轮上下文、对话账本、Token 消耗与节省统计 100% 统一落盘 `FlashKV`。
- **L1 精确缓存 + L2 本地离线语义缓存（`tokenizer/` + `ai-chat-service/`）**：
  - 离线预烘焙 INT8 量化版 **`BAAI/bge-small-zh-v1.5`**（仅 23MB，512 维中文语义向量，CPU 推理 ~20ms，零外部 Embedding API 费用）；
  - 精确命中 **< 10ms**，近似语义改写（余弦相似度 ≥ `0.85`）**~25ms** 毫秒级直出，自动标注来源、相似度、首字/总耗时与本轮/累计节省 Token 账单。
- **公有大模型首字极速优化**：
  - 选用无隐藏思考链的极速模型（默认 `gpt-5.6-luna`，首字 ~1.4s），全局复用 HTTP/2 Keep-Alive 长连接池消除重复 TLS 握手，关键词提取与数据落盘全异步化，严禁缓存空响应。
- **实时可视化 Token 账单与监控**：
  - 前端顶部悬浮实时 HUD 监控条（`/api/stats`），实时展示累计消耗 Tokens、累计节省 Tokens、节省率、精确/语义命中数与向量库规模；同时暴露 Prometheus `/metrics`。
- **Dev / Prod 双环境 + GitLab CI/CD**：
  - 宿主机零数据库安装，仅需 Docker 即可一条命令部署全部 6 个微服务；详见 [docs/DEPLOY.md](docs/DEPLOY.md) 与 [docs/CICD.md](docs/CICD.md)。

---

## 系统架构

```text
Browser (:7080 FlashChat Web UI + 实时 Token 节省 HUD)
    │  HTTP NDJSON 流式转发 + /api/stats
    ▼
ai-chat-backend (Go/Gin 网关, 限流/CORS/静态托管)
    │  gRPC Server Streaming (Bearer Token 鉴权)
    ▼
ai-chat-service (Go 核心对话引擎 + 纯标准库 RESP2 客户端 + HTTP/2 连接池 + Prometheus :8080)
    ├── sensitive-filter (Go/gRPC/DFA 敏感词拦截 :50053)
    ├── keywords-filter  (Go/gRPC/DFA 关键词异步提取 :50054)
    ├── tokenizer        (Python Flask: tiktoken 分词 + 本地离线 ONNX bge-small-zh-v1.5 /embed :3002)
    ├── FlashKV          (自研 C 语言: O(1) Hash + TTL + VSET/VSEARCH 向量检索 + INCRBY 统计 + AOF :2000)
    └── Public LLM API   (OpenAI 兼容 SSE 流式大模型)
```

---

## 快速启动

### 生产部署（宿主机仅需 Docker，零 MySQL / 零 Redis！）
```bash
cd ai-chat-stack
cp configs/ai-chat-service.example.yaml configs/ai-chat-service.yaml
cp configs/ai-chat-backend.example.yaml configs/ai-chat-backend.yaml
cp configs/sensitive.example.yaml       configs/sensitive.yaml
cp configs/keywords.example.yaml        configs/keywords.yaml
# 填写 configs/ai-chat-service.yaml 中的 api_key 与内部 Token
bash build-images.sh 1.0.0
docker stack deploy --resolve-image=never -c compose.yaml aichat
```

### 本地开发（内置 `mock-openai-api`，零 API 费用）
```bash
bash scripts/deploy-dev.sh
# 访问 http://127.0.0.1:17080
```
