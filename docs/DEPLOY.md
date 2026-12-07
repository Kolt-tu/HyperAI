# FlashChat · Powered by FlashKV 生产部署指南

> 本系统已实现 **100% 零外部数据库依赖（无 MySQL / 无 Redis / 无云向量库）**，**宿主机仅需安装 Docker**，所有精确缓存、语义向量、多轮上下文、对话记录与 Token 统计全部持久化在自研 C 语言引擎 **`FlashKV`** 中，全部 6 个微服务运行在 Docker Swarm 私有 `overlay` 网络中，对公网仅暴露 `7080` 端口。

---

## 一、宿主机环境初始化（Ubuntu 24.04）

```bash
# 1. 安装 Docker CE 与国内镜像加速
sudo apt-get update && sudo apt-get install -y git curl ca-certificates gnupg
curl -fsSL https://mirrors.aliyun.com/docker-ce/linux/ubuntu/gpg | sudo gpg --dearmor -o /etc/apt/keyrings/docker.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://mirrors.aliyun.com/docker-ce/linux/ubuntu $(. /etc/os-release && echo "$VERSION_CODENAME") stable" | sudo tee /etc/apt/sources.list.d/docker.list
sudo apt-get update && sudo apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin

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

# 2. 初始化单节点 Swarm
docker swarm init --advertise-addr 127.0.0.1
```

## 二、拉取代码、填配置、构建并上线

```bash
git clone git@gitlab.0voice.com:tulongqing/aichat.git /root/my-ai-chat
cd /root/my-ai-chat/ai-chat-stack

cp configs/ai-chat-service.example.yaml configs/ai-chat-service.yaml
cp configs/ai-chat-backend.example.yaml configs/ai-chat-backend.yaml
cp configs/sensitive.example.yaml       configs/sensitive.yaml
cp configs/keywords.example.yaml        configs/keywords.yaml

# 仅需填写 ai-chat-service.yaml 的 api_key 以及服务间内部 Token
bash build-images.sh 1.0.0
docker stack deploy --resolve-image=never -c compose.yaml aichat
watch -n 2 docker stack services aichat
```

部署完成后访问：`http://<服务器公网IP>:7080`，实时统计接口：`http://<服务器公网IP>:7080/api/stats`。
