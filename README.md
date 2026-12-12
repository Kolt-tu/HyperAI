# HyperAI · Powered by HyperKV

> **零外部数据库依赖（无 Redis / 无 MySQL / 无云向量库）**，基于 **自研 C 语言 `HyperKV`（主从读写分离 + 原生向量语义检索 + `journal.aof`）+ 标准 `gRPC`（网关 ↔ 对话引擎 ↔ 过滤器 ↔ 缓存网关）+ 内部自研 `zRPC`（`hyperkv-api` ↔ `embedding`/`tokenizer`）+ 本地离线 ONNX 中文语义模型 + Docker Swarm + GitLab CI/CD** 打造的极速语义缓存 AI 对话平台。

---

## 核心产品与技术亮点

- **自研 C 语言单核全能引擎 `HyperKV` 主从读写分离（`kvstore/`）**：
  - NtyCo 协程网络 + 131,072 槽位 $O(1)$ Hash 引擎，兼容标准 RESP2 协议（可直接用 `redis-cli` 连接查询与管理）；
  - 部署 **Master (`kvstore:2000`, 复制端口 `:2050`) + Slave (`kvstore-slave:2000`)** 主从集群，全量同步与增量复制同步支持 KV、TTL、原子计数器及 **原生向量索引（`VSET`/`VSEARCH`/`VDEL`/`FLUSHALL`）**；
  - **写操作（`SET`/`VSET`/`SETEX`/`INCRBY`）统一落 Master** 并通过 `journal.aof` 持久化，**读与语义向量检索（`GET`/`VSEARCH`）分流到 Slave**，彻底消除高并发向量点积检索对写入路径的竞争，实测万级向量亚毫秒级响应。
- **独立 `cache-system` 边界封装（`hyperkv-api` + `embedding` + `tokenizer`）**：
  - Go 微服务 **`hyperkv-api`（gRPC `:50056` + HTTP 探活/统计 `:8090`）** 作为 `cache-system` 统一出口网关，对内通过 `aichat/zrpc` 共享包调用 ONNX 语义服务（`embedding:3003`）与分词服务（`tokenizer:3002`）、通过 RESP2 连接 HyperKV 主从，并统一代理公有大模型调用；**对外通过 gRPC（含 Server-Streaming）仅与 `ai-chat-service` 通信**，彻底解耦底层存储、向量/词表推理与大模型访问。
- **L1 精确缓存 + L2 独立 ONNX 语义检索 + 多轮追问语境化检索（`embedding/` + `ai-chat-service/`）**：
  - 将本地离线 ONNX 语义模型独立拆分为 **`embedding` 微服务（`:3003`）**，预烘焙 INT8 量化版 **`BAAI/bge-small-zh-v1.5`**（512 维中文语义向量，CPU 推理 ~20ms，零外部 Embedding API 费用）；`tokenizer` 服务（`:3002`）回归纯 `tiktoken` 词表计算并改为 Python zRPC，职责完全解耦；
  - 内置**中英文计算机术语规范化引擎**（如 `rbtree` / `rb-tree` / `red black tree` → `红黑树`，`skiplist` → `跳表`，`hashmap` → `哈希表`，`quicksort` → `快速排序`等），消除跨语言缩写的向量偏移；
  - 独立提问支持 L1 精确命中（**~10ms**）与 L2 近似语义命中（余弦相似度 ≥ `0.85`，内置编程语言冲突防误命中护栏）；
  - 多轮追问自动回溯 `HyperKV` 上下文主题锚点，拼装 `"上一轮主题 -> 当前追问"` 进行语境化精确/语义缓存命中（阈值 `0.88`），既能秒回同主题追问又避免跨主题串台；
  - 每条回复底部自动标注来源（`⚡ HyperKV 精确缓存命中` / `🧠 HyperKV 近似语义缓存命中` / `☁️ 公有大模型生成`）、耗时以及基于本地离线 `tokenizer` 统计的真实 Token 消耗与节省账单。
- **丝滑流式输出与上游容错（`ai-chat-backend/` + `ai-chat-service/`）**：
  - 全局复用 HTTP/2 Keep-Alive 连接池，支持推理模型思考链实时透传（展示思考进度与耗时），内置 40ms 漏桶平滑吐字缓冲器吸收上游网络突发抖动；
  - 客户端断开级联取消 + 上游流式空闲超时看门狗，避免僵尸连接与页面死等。
- **一键增量部署与可观测性**：
  - 宿主机仅需安装 Docker，**直接 `git clone` 即可一条命令部署全部 9 个微服务实例**（自动初始化 Swarm、BuildKit 缓存挂载加速编译、按目录内容哈希增量构建、未改动服务零重启）；
  - 暴露 `/api/health`、`/api/stats` 与 Prometheus `:8080/metrics`。

---

## 系统架构

```text
Browser (:7080 HyperAI Web UI)
    │  HTTP NDJSON 平滑流式转发 + /api/stats
    ▼
ai-chat-backend (Go/Gin 网关: 限流 / CORS / 静态托管 / 漏桶平滑吐字)
    │  gRPC Server-Streaming (:50055 + Bearer Metadata 鉴权)
    ▼
ai-chat-service (Go 核心对话引擎: 敏感词过滤 / 多轮追问判断 / Prometheus :8080)
    ├── sensitive-filter (Go/gRPC/DFA 敏感词拦截 :50053)
    ├── keywords-filter  (Go/gRPC/DFA 关键词异步提取 :50054)
    └── cache-system     (核心对话引擎通过 gRPC :50056 对接 hyperkv-api)
         └── hyperkv-api (Go gRPC :50056 + HTTP 探活 :8090，共享模块 zrpc/)
              ├── kvstore       (HyperKV Master :2000/:2050 写缓存 + VSET 向量落盘 AOF)
              ├── kvstore-slave (HyperKV Slave  :2000       全量/增量复制 + GET/VSEARCH 语义检索)
              ├── embedding     (Python/zRPC + ONNX: bge-small-zh-v1.5 + 中英术语规范化 :3003)
              ├── tokenizer     (Python/zRPC + tiktoken: 离线真实 Token 计数 :3002)
              └── Public LLM API (HTTP/2 Keep-Alive 代理 OpenAI 兼容 SSE 流式大模型)
```

---

## 快速启动（宿主机仅需 Docker，零 MySQL / 零 Redis）

### 方式一：生产环境一键部署（Clone 后 1 条命令上线）

```bash
git clone git@gitlab.0voice.com:tulongqing/aichat.git
cd aichat

# 仅需传入你的大模型 API Key（默认对接 DeepSeek 官方 API: deepseek-chat）
# 脚本会自动初始化 Docker Swarm、构建镜像、渲染配置并完成全部 9 个服务实例的健康验收
LLM_API_KEY="sk-你的API_Key" bash scripts/deploy-prod.sh
```

部署完成后访问：`http://<服务器IP>:7080`

> **自定义模型或接口地址**（可选）：复制模板 `cp ai-chat-stack/.env.prod.example ai-chat-stack/.env.prod`，修改其中的 `LLM_BASE_URL`、`LLM_MODEL`、`LLM_API_KEY` 后直接执行 `bash scripts/deploy-prod.sh` 即可，无需手动拷贝多个 YAML 文件。

### 方式二：本地零费用体验（内置 `mock-openai-api`，无需 API Key）

```bash
git clone git@gitlab.0voice.com:tulongqing/aichat.git
cd aichat

bash scripts/deploy-dev.sh
# 访问 http://127.0.0.1:17080（停止环境执行：bash scripts/deploy-dev.sh down）
```

### 方式三：GitLab CI/CD 自动化发布

流水线包含 `lint → test → deploy` 三阶段，配置好 GitLab **Settings → CI/CD → Variables**（`PROD_SSH_HOST`、`PROD_SSH_PRIVATE_KEY`、`CHAT_SERVICE_TOKEN`、`FILTER_TOKEN`、`LLM_API_KEY`，可选 `LLM_BASE_URL` / `LLM_MODEL`）后，推送 `main` 分支即可一键触发 `deploy_prod` 增量零停机发布；详见 [docs/DEPLOY.md](docs/DEPLOY.md) 与 [docs/CICD.md](docs/CICD.md)。

---

## 常用运维命令（直连自研 HyperKV）

```bash
# 1. 连接 HyperKV 查看缓存与统计（支持中文原样输出）
redis-cli --raw -h 127.0.0.1 -p 2000 KEYS "*"
redis-cli --raw -h 127.0.0.1 -p 2000 DBSIZE
redis-cli --raw -h 127.0.0.1 -p 2000 VSIZE
redis-cli --raw -h 127.0.0.1 -p 2000 GET "qa:你好"

# 2. 清空全部测试缓存（同步清空内存、向量索引与磁盘 journal.aof）
redis-cli -h 127.0.0.1 -p 2000 FLUSHALL

# 3. 查看核心服务当前生效模型
docker logs $(docker ps -q -f name=aichat_ai-chat-service) | grep "模型:"
```

---

## 向量检索性能基准（HyperKV vs FAISS / Milvus Lite / pgvector）

> 压测代码与数据集位于 `vsearch_bench/`，与线上服务完全隔离（压测容器监听 `23000`，不触碰生产 `2000`）。

### 测试口径

| 项 | 设置 |
|---|---|
| 底库 | 10,000 条 × 512 维，随机单位向量（L2 归一化），落盘 `.npy`，四个引擎读取**同一份文件** |
| 查询集 | 每场景 1,000 次。`HIT` = 底库打乱顺序的副本（相似度 1.0）；`MISS` = 独立随机向量（相似度 < 0.2） |
| 检索方式 | 全部为精确扫描：FAISS `IndexFlatIP` / HyperKV 暴力余弦 / pgvector 不建索引顺序扫描 / Milvus `FLAT + IP` |
| 参数 | `topk=1`、`threshold=0.85`、单线程、单连接串行（`pipeline=1`），预热 50 次后计时 |
| 计时口径 | 仅统计查询循环总耗时，`QPS = 查询次数 / 总耗时`；字符串拼接、数组切片、类型转换均在计时外完成 |

### 测试结果（QPS，越高越好）

| 引擎 | HIT | MISS |
|---|---:|---:|
| FAISS（`IndexFlatIP`） | **80.2** | **76.3** |
| **HyperKV（原生 `VSEARCH`）** | **77.3** | **71.7** |
| Milvus Lite（`FLAT + IP`） | 14.7 | 15.5 |
| pgvector（无索引） | 12.0 | 11.9 |
