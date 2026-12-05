# 全新 Ubuntu 裸机服务器 Docker Swarm 部署指南

> 本项目已由自研 C 语言 `kvstore` 全面取代外部 Redis，**宿主机仅需安装 MySQL + Docker**，全部 6 个应用微服务运行在 Docker Swarm 私有 `overlay` 网络中，对公网仅暴露 `7080` 端口。

## Step 0：裸机底座初始化（2G Swap + Git + MySQL 低内存调优）

```bash
# 1. 2G 小内存机器新增 2G Swap 防构建 OOM
if [ "$(swapon --show | wc -l)" -eq 0 ]; then
  sudo fallocate -l 2G /swapfile && sudo chmod 600 /swapfile
  sudo mkswap /swapfile && sudo swapon /swapfile
  grep -q '/swapfile' /etc/fstab || echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
fi

# 2. 安装基础依赖（无需安装 redis-server！）
sudo apt-get update
sudo apt-get install -y git curl ca-certificates gnupg mysql-server redis-tools

# 3. 2G 服务器专用 MySQL 低内存调优（节省约 350MB 内存）
cat << 'MYEOF' | sudo tee /etc/mysql/mysql.conf.d/99-lowmem.cnf
[mysqld]
performance_schema = OFF
innodb_buffer_pool_size = 64M
max_connections = 50
MYEOF
sudo systemctl enable --now mysql
```

## Step 1：安装 Docker CE + 国内镜像加速 + 初始化 Swarm

```bash
curl -fsSL https://mirrors.aliyun.com/docker-ce/linux/ubuntu/gpg | sudo gpg --dearmor -o /usr/share/keyrings/docker-archive-keyring.gpg
echo "deb [arch=amd64 signed-by=/usr/share/keyrings/docker-archive-keyring.gpg] https://mirrors.aliyun.com/docker-ce/linux/ubuntu $(lsb_release -cs) stable" | sudo tee /etc/apt/sources.list.d/docker.list
sudo apt-get update && sudo apt-get install -y docker-ce docker-ce-cli containerd.io

sudo mkdir -p /etc/docker
cat << 'DEOF' | sudo tee /etc/docker/daemon.json
{
  "registry-mirrors": [
    "https://docker.1ms.run",
    "https://docker.xuanyuan.me",
    "https://docker.m.daocloud.io",
    "https://docker.1panel.live"
  ],
  "log-driver": "json-file",
  "log-opts": { "max-size": "10m", "max-file": "3" }
}
DEOF
sudo systemctl daemon-reload && sudo systemctl enable docker && sudo systemctl restart docker

# 初始化单节点 Swarm 并查出宿主机网桥 IP（通常为 172.18.0.1）
docker swarm init --advertise-addr 127.0.0.1
GW_IP=$(ip -4 -o addr show docker_gwbridge | awk '{print $4}' | cut -d/ -f1)
echo "Docker Swarm 宿主机网桥 IP = $GW_IP"
```

## Step 2：放通宿主机 MySQL 给 Docker 内网（公网安全组保持封死 3306）

```bash
sudo sed -i 's/^bind-address.*/bind-address = 0.0.0.0/' /etc/mysql/mysql.conf.d/mysqld.cnf
sudo systemctl restart mysql

# 兼容全新免密（auth_socket）与已设密码（123456）两种情况
sudo mysql -e "CREATE USER IF NOT EXISTS 'root'@'172.%' IDENTIFIED WITH caching_sha2_password BY '123456'; GRANT ALL PRIVILEGES ON ai_chat.* TO 'root'@'172.%'; FLUSH PRIVILEGES;" 2>/dev/null || \
mysql -h 127.0.0.1 -uroot -p123456 -e "CREATE USER IF NOT EXISTS 'root'@'172.%' IDENTIFIED WITH caching_sha2_password BY '123456'; GRANT ALL PRIVILEGES ON ai_chat.* TO 'root'@'172.%'; FLUSH PRIVILEGES;"
```

## Step 3：拉取代码、建表并准备生产配置

```bash
git clone git@gitlab.0voice.com:tulongqing/aichat.git /root/my-ai-chat
cd /root/my-ai-chat

# 导入幂等建库建表 SQL
(sudo mysql < docs/sql/create_db.sql 2>/dev/null || mysql -h 127.0.0.1 -uroot -p123456 < docs/sql/create_db.sql)
mysql -h 172.18.0.1 -uroot -p123456 -e "SHOW TABLES FROM ai_chat;"

# 复制 4 份脱敏配置模板并填入真实密钥（绝不入库）
cd ai-chat-stack/configs
cp sensitive.example.yaml       sensitive.yaml
cp keywords.example.yaml        keywords.yaml
cp ai-chat-service.example.yaml ai-chat-service.yaml
cp ai-chat-backend.example.yaml ai-chat-backend.yaml
```
编辑上述 4 份 `.yaml`（可用 FinalShell 可视化双击编辑）：
- `sensitive.yaml`、`keywords.yaml` 与 `ai-chat-service.yaml` 中的内部过滤 Token 保持一致；
- `ai-chat-service.yaml` 与 `ai-chat-backend.yaml` 的服务 Token 及 `chat.model`（如 `deepseek-flash`）保持一致；
- `ai-chat-service.yaml` 填入 `mysql.dsn`（用 Step 1 查出的 `GW_IP` 如 `172.18.0.1`）、大模型 `api_key` 及可选的 Zilliz Cloud `url` & `token`。

## Step 4：构建 5 个多阶段生产镜像并部署 Swarm 集群

```bash
cd /root/my-ai-chat/ai-chat-stack
./build-images.sh 1.0.0
docker stack deploy -c compose.yaml aichat

# 观察 6 个服务全部通过健康检查变为 1/1 Running
watch -n 2 "docker stack services aichat"
```
> **安全组提醒**：云服务器控制台入方向只需放行 **TCP `7080`**，严禁放行 `3306`、`2000`、`50053~50055`、`8080`。浏览器打开 `http://<公网IP>:7080` 即可使用。

## Step 5：零停机滚动更新与回滚演练

```bash
# 打包新版本并触发 start-first 零停机滚动更新
cd /root/my-ai-chat
docker build -t aichat/ai-chat-backend:1.0.1 ./ai-chat-backend
docker service update --image aichat/ai-chat-backend:1.0.1 aichat_ai-chat-backend
docker service ps aichat_ai-chat-backend

# 如需秒级回滚
docker service rollback aichat_ai-chat-backend
```
