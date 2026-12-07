# FlashChat · CI/CD 持续集成与双环境（Dev / Prod）部署指南

本项目采用 **「本地 WSL 开发环境（Dev）+ 阿里云 ECS 生产环境（Prod）+ GitLab CI/CD 自动化流水线」**，所有数据统一存储于自研 **`FlashKV`**（零 MySQL / 零 Redis / 零外部云向量库），敏感配置零明文入库。

---

## 一、Dev vs Prod 架构对比

| 对比维度 | 开发环境（`dev`） | 生产环境（`prod`） |
| :--- | :--- | :--- |
| **运行位置** | 本地 WSL / 开发机 | 阿里云 ECS（`47.94.45.204`） |
| **编排文件** | `ai-chat-stack/compose.dev.yaml`（Docker Compose） | `ai-chat-stack/compose.prod.yaml`（Docker Swarm） |
| **对外端口** | `17080`（`http://127.0.0.1:17080`） | `7080`（`http://47.94.45.204:7080`） |
| **存储引擎** | 自研 `FlashKV`（独立 `kvstore_dev_data` 卷） | 自研 `FlashKV`（独立 `kvstore_data` 卷） |
| **大模型** | 内置 `mock-openai-api:8083`（零 API 费用） | 公有大模型（默认 `gpt-5.6-luna`） |

---

## 二、GitLab CI/CD 生产变量清单（仅需 6 个！）

在 GitLab **Settings → CI/CD → Variables** 添加：

| Key | Masked | Protected | 说明 |
| :--- | :---: | :---: | :--- |
| `PROD_SSH_HOST` | ❌ | ✅ | `47.94.45.204` |
| `PROD_SSH_USER` | ❌ | ✅ | `root` |
| `PROD_SSH_PRIVATE_KEY` | ❌ | ✅ | ECS `/root/.ssh/id_gitlab_cd` 私钥内容 |
| `CHAT_SERVICE_TOKEN` | ✅ | ✅ | 网关调用核心服务的内部 Token |
| `FILTER_TOKEN` | ✅ | ✅ | 核心服务调用敏感词/关键词服务的内部 Token |
| `LLM_API_KEY` | ✅ | ✅ | 公有大模型 API Key |

*(可选变量：`LLM_BASE_URL` 默认 `https://codeapi.icu/v1`，`LLM_MODEL` 默认 `gpt-5.6-luna`，`SEMANTIC_THRESHOLD` 默认 `0.85`。)*
