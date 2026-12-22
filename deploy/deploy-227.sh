#!/bin/bash
# TunnelDeck 227 部署脚本（在 227 上执行）
# 前提：仓库已克隆/复制到 /opt/docker-data/TunnelDeck
set -euo pipefail

DEPLOY_DIR="/opt/docker-data/TunnelDeck"
ENV_FILE="$DEPLOY_DIR/.env"

echo "== TunnelDeck 部署开始 =="

# 1. 检查 .env
if [ ! -f "$ENV_FILE" ]; then
  echo "错误: $ENV_FILE 不存在。请先创建并填写:"
  echo "  TUNNELDECK_DB_PASSWORD=<数据库密码>"
  echo "  TUNNELDECK_BOOTSTRAP_PASSWORD=<admin 初始密码>"
  exit 1
fi

# 2. 构建镜像（使用国内代理）
cd "$DEPLOY_DIR"
export DOCKER_BUILDKIT=1
if [ -z "${TUNNELDECK_DOCKER_GID:-}" ] && [ -S /var/run/docker.sock ]; then
  export TUNNELDECK_DOCKER_GID="$(stat -c '%g' /var/run/docker.sock)"
fi
docker compose -f docker-compose.tunneldeck.yml build

# 3. 启动
docker compose -f docker-compose.tunneldeck.yml up -d

# 4. 等待健康
echo "等待 API 健康检查..."
for i in $(seq 1 30); do
  if curl -sf http://127.0.0.1:18082/health/live >/dev/null 2>&1; then
    echo "API 健康检查通过"
    break
  fi
  sleep 2
done

# 5. 显示状态
docker compose -f docker-compose.tunneldeck.yml ps
echo "== 部署完成 =="
echo "API: http://172.16.30.227:18082"
echo "OpenVPN: 172.16.30.227:11194/tcp"
