# CI/CD 持续集成与双环境（Dev / Prod）部署指南

本项目采用 **「本地 WSL 开发环境（Dev）+ 阿里云 ECS 生产环境（Prod）+ GitLab CI/CD 自动化流水线」** 的工程架构，并实现了**敏感配置文件零明文入库**与**Docker Swarm 改配置零停机滚动更新**。

---

## 一、整体架构与分支策略

```mermaid
flowchart LR
    Dev["本地开发 (WSL)\ncompose.dev.yaml\n含 mock-openai + mysql-dev\n端口 :17080"] -->|git push dev / MR| CI["GitLab CI\n1. lint (Go/Python/C)\n2. test (go test + 模板渲染校验)"]
    CI -->|合并到 main / 打 Tag v*| Gate{"人工审批\n(when: manual)"}
    Gate -->|SSH 加密注入 Masked 变量| Prod["阿里云 ECS 生产环境\ncompose.prod.yaml (Swarm)\norder: start-first 零停机滚动\n端口 :7080"]
    Gate -.->|紧急故障| RB["rollback_prod\nSwarm 秒级一键回滚"]
```

| 对比维度 | 开发环境（`dev`） | 生产环境（`prod`） |
| :--- | :--- | :--- |
| **运行位置** | 本地 WSL / 开发机（不占 ECS 2G 内存） | 阿里云 ECS（`47.94.45.204`） |
| **编排文件** | `ai-chat-stack/compose.dev.yaml`（Docker Compose） | `ai-chat-stack/compose.prod.yaml`（Docker Swarm） |
| **对外端口** | `17080`（`http://127.0.0.1:17080`） | `7080`（`http://47.94.45.204:7080`） |
| **大模型** | 默认同栈 `mock-openai-api:8083`（**零 API 费用**） | 真实上游 LLM（`deepseek-flash`） |
| **MySQL** | 内置 `mysql-dev` 容器（自动执行 `create_db.sql` 建表） | 宿主机 MySQL 8.0（经 `172.18.0.1:3306`） |
| **Zilliz 向量库** | 默认留空禁用（防止污染生产向量数据） | 阿里云杭州 Zilliz Cloud Serverless |
| **日志级别** | `debug` | `info` |

---

## 二、带密码的 `.yaml` 如何安全管理？

**原则**：真实密码、API Key、Token **严禁进入 Git 仓库**，仓库中仅保存带 `${VAR}` 占位符的模板文件。

1. **配置模板（已入库）**：`ai-chat-stack/templates/*.yaml.tpl`
2. **动态渲染引擎**：`scripts/render-config.sh`
   - 优先读取 CI/CD 注入的环境变量，缺失时再从 `.env.<env>` 补充默认值；
   - 自动校验必填密码不为空、不含 `REPLACE_WITH_` 占位符；
   - 将渲染后的真实配置写入受 `.gitignore` 保护的 `ai-chat-stack/configs/<env>/`（目录权限 `700`，文件权限 `600`）；
   - 自动计算 8 位配置内容哈希 `CONFIG_HASH`，挂载为 `aichat_chat-service-conf-${CONFIG_HASH}`，解决 Docker Swarm 同名 `config` 不可原地修改的痛点，**改密码也能零停机滚动生效**；
   - 生产部署完成后通过 `trap` 自动删除临时明文配置，宿主机不留冗余明文。

---

## 三、本地开发环境（Dev）一键启动

在本地 WSL 终端只需一行命令：

```bash
cd ~/aichat
bash scripts/deploy-dev.sh
```

- 首次运行会自动从 `ai-chat-stack/.env.dev.example` 复制一份 `ai-chat-stack/.env.dev`（已 gitignore）。
- 自动拉起 `mysql-dev`（自动建表）+ `kvstore` + `tokenizer` + `sensitive` + `keywords` + `mock-openai-api` + `ai-chat-service` + `ai-chat-backend`。
- 启动后浏览器直接访问：`http://127.0.0.1:17080`。
- 停止开发环境：`bash scripts/deploy-dev.sh down`。

> **提示**：如果想在本地 Dev 临时联调真实大模型，直接改 `ai-chat-stack/.env.dev` 中的 `LLM_BASE_URL` 和 `LLM_API_KEY`，再执行 `bash scripts/deploy-dev.sh` 即可，绝不会被 `git add` 误提交。

---

## 四、GitLab CI/CD 生产发布配置（一次性配置）

打开 GitLab 项目页面 → **Settings（设置）→ CI/CD → Variables（变量）**，添加以下变量：

| 变量名（Key） | 类型 | Masked（日志打码） | Protected（仅保护分支） | 说明 / 示例 |
| :--- | :--- | :---: | :---: | :--- |
| `PROD_SSH_HOST` | Variable | 否 | ✅ | `47.94.45.204` |
| `PROD_SSH_USER` | Variable | 否 | ✅ | `root` |
| `PROD_SSH_PRIVATE_KEY` | Variable | 否（多行私钥不可 Masked） | ✅ | 专用于 CD 登录 ECS 的 SSH 私钥 |
| `CHAT_SERVICE_TOKEN` | Variable | ✅ | ✅ | 网关调用核心服务的内部 Token |
| `FILTER_TOKEN` | Variable | ✅ | ✅ | 核心服务调用 DFA 过滤服务的内部 Token |
| `LLM_BASE_URL` | Variable | 否 | ✅ | `https://codeapi.icu/v1` |
| `LLM_API_KEY` | Variable | ✅ | ✅ | 真实大模型 API Key |
| `MYSQL_PWD` | Variable | ✅ | ✅ | 宿主机 MySQL `root` 密码 |
| `ZILLIZ_URL` | Variable | 否 | ✅ | 阿里云杭州 Zilliz Cloud Endpoint |
| `ZILLIZ_TOKEN` | Variable | ✅ | ✅ | Zilliz Cloud API Token |

### 生产发布与回滚操作

1. **常规上线**：开发完成后提 MR 到 `main` 分支，GitLab 自动跑完 `lint` 和 `test` 阶段（全部变绿）→ 合并到 `main` → 在 **CI/CD → Pipelines** 页面点击 `deploy_prod` 的 ▶ 按钮确认发布。
2. **手工在 ECS 触发同一套生产脚本**（即使暂未启用 GitLab Runner 也能立即使用）：
   ```bash
   # 在 ECS 将模板复制一份到安全目录并填入真实密钥（权限 600）
   sudo mkdir -p /etc/aichat && sudo chmod 700 /etc/aichat
   sudo cp /root/my-ai-chat/ai-chat-stack/.env.prod.example /etc/aichat/prod.env
   sudo chmod 600 /etc/aichat/prod.env
   sudo vim /etc/aichat/prod.env

   # 一键零停机滚动发布新版本
   cd /root/my-ai-chat
   IMAGE_TAG=prod-$(git rev-parse --short HEAD) bash scripts/deploy-prod.sh
   ```
3. **紧急回滚**：在 GitLab Pipeline 点击 `rollback_prod` 的 ▶ 按钮，Swarm 自动把所有微服务回退到上一稳定镜像与配置版本。
