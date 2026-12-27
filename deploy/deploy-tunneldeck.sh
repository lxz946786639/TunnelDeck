#!/usr/bin/env bash
# TunnelDeck 一键更新脚本（在 227 部署目录执行，如 /opt/docker-data/TunnelDeck）
#
# 用法:
#   ./deploy/deploy-tunneldeck.sh                # 交互选择要更新的组件
#   ./deploy/deploy-tunneldeck.sh api            # 只更新 API（含前端）
#   ./deploy/deploy-tunneldeck.sh agent openvpn  # 更新 agent + openvpn
#   ./deploy/deploy-tunneldeck.sh all            # 全部
#   ./deploy/deploy-tunneldeck.sh api --host-go  # Go 二进制本地交叉编译（最快，需本机 Go）
#   ./deploy/deploy-tunneldeck.sh api --prebuilt # 使用 .build/ 下已编译二进制 + frontend/static（本机已构建时最快）
#   ./deploy/deploy-tunneldeck.sh api --no-cache # 强制无缓存重建
#   ./deploy/deploy-tunneldeck.sh status|logs|restart [服务...]
#
# 组件: api | agent | openvpn | postgres | hostguard | all
set -euo pipefail

DEPLOY_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$DEPLOY_DIR"
COMPOSE="docker compose -f docker-compose.tunneldeck.yml"
API_PORT="${TUNNELDECK_API_PORT:-1196}"
# Resolve the host socket group at deploy time; never bake one host's gid into
# the image. This also supports a socket owned by gid 0.
if [ -z "${TUNNELDECK_DOCKER_GID:-}" ] && [ -S /var/run/docker.sock ]; then
  export TUNNELDECK_DOCKER_GID="$(stat -c '%g' /var/run/docker.sock)"
fi

HOST_GO=false
PREBUILT=false
NO_CACHE=false
SERVICES=()

for arg in "$@"; do
  case "$arg" in
    api|agent|openvpn|postgres|hostguard|all) SERVICES+=("$arg") ;;
    --host-go) HOST_GO=true ;;
    --prebuilt) PREBUILT=true ;;
    --no-cache) NO_CACHE=true ;;
    status|logs|restart)
      CMD="$arg"
      shift_args=1
      ;;
    -h|--help)
      sed -n '2,16p' "${BASH_SOURCE[0]}"
      exit 0
      ;;
    *) echo "未知参数: $arg（可用: api agent openvpn postgres hostguard all --host-go --no-cache status logs restart）"; exit 1 ;;
  esac
done

# 无组件参数时交互选择
if [ ${#SERVICES[@]} -eq 0 ] && [ -z "${CMD:-}" ]; then
  echo "TunnelDeck 更新 — 请选择要更新的组件（输入序号，空格分隔，回车确认）:"
  echo "  1) api      Web API + 前端页面"
  echo "  2) agent    VPN 控制代理"
  echo "  3) openvpn  OpenVPN 服务"
  echo "  4) postgres 数据库（一般不需要更新）"
  echo "  5) hostguard 宿主机路由守护（随 agent 一并更新）"
  echo "  6) all      全部"
  read -r -p "> " choice
  case "$choice" in
    *1*) SERVICES+=(api) ;;
    *2*) SERVICES+=(agent) ;;
    *3*) SERVICES+=(openvpn) ;;
    *4*) SERVICES+=(postgres) ;;
    *5*) SERVICES+=(hostguard) ;;
    *6*) SERVICES+=(all) ;;
    *) echo "未选择任何组件"; exit 0 ;;
  esac
fi

expand_all() {
  local out=()
  local s
  for s in "${SERVICES[@]:-}"; do
    [ -z "$s" ] && continue
    if [ "$s" = "all" ]; then out=(api agent openvpn hostguard); else out+=("$s"); fi
  done
  if [ ${#out[@]} -gt 0 ]; then SERVICES=("${out[@]}"); else SERVICES=(); fi
}
expand_all

has() { local x; for x in "${SERVICES[@]:-}"; do [ "$x" = "$1" ] && return 0; done; return 1; }

BUILD_ARGS=()
$NO_CACHE && BUILD_ARGS+=(--no-cache)

sync_files() {
  # 把本机修改过的部署相关文件同步到部署目录（脚本在部署目录内运行时为空操作）
  local repo_root
  repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
  if [ "$repo_root" != "$DEPLOY_DIR" ]; then
    echo "== 同步源文件到 $DEPLOY_DIR =="
    for f in docker-compose.tunneldeck.yml Dockerfile.tunneldeck Dockerfile.tunneldeck-agent Dockerfile.tunneldeck-hostguard \
             deploy/Dockerfile.tunneldeck-openvpn deploy/entrypoint.tunneldeck-openvpn.sh \
             deploy/Dockerfile.tunneldeck-netprobe deploy/netprobe.sh deploy/natprobe.sh; do
      [ -f "$repo_root/$f" ] && cp -f "$repo_root/$f" "$DEPLOY_DIR/$f"
    done
    [ -d "$repo_root/deploy/hooks" ] && cp -rf "$repo_root/deploy/hooks/." "$DEPLOY_DIR/deploy/hooks/"
    if [ -f "$repo_root/deploy/conf/server.conf" ]; then
      # 目标是文件而非目录；若已存在为目录（历史遗留）先移除，避免 cp 把文件塞进目录里
      if [ -d "$DEPLOY_DIR/conf/server.conf" ]; then rm -rf "$DEPLOY_DIR/conf/server.conf"; fi
      cp -f "$repo_root/deploy/conf/server.conf" "$DEPLOY_DIR/conf/server.conf"
    fi
    [ -d "$repo_root/migrations" ] && cp -rf "$repo_root/migrations/." "$DEPLOY_DIR/migrations/"
    # 安装包二进制不入库：仅同步 seed.json/README.md 等元数据，二进制由部署人员另行提供
    if [ -d "$repo_root/client-packages" ]; then
      mkdir -p "$DEPLOY_DIR/client-packages"
      for ci in seed.json README.md; do
        [ -f "$repo_root/client-packages/$ci" ] && cp -f "$repo_root/client-packages/$ci" "$DEPLOY_DIR/client-packages/$ci"
      done
    fi
    for d in cmd internal; do
      [ -d "$repo_root/$d" ] && cp -rf "$repo_root/$d/." "$DEPLOY_DIR/$d/"
    done
    [ -f "$repo_root/go.mod" ] && cp -f "$repo_root/go.mod" "$repo_root/go.sum" "$DEPLOY_DIR/"
    [ -f "$repo_root/EasyRSA-3.2.5.tgz" ] && cp -f "$repo_root/EasyRSA-3.2.5.tgz" "$DEPLOY_DIR/"
    if [ -d "$repo_root/frontend/static" ]; then
      mkdir -p "$DEPLOY_DIR/frontend"
      cp -rf "$repo_root/frontend/static/." "$DEPLOY_DIR/frontend/static/"
    fi
  fi
}

build_api() {
  if $PREBUILT; then
    # 使用本机已编译的 .build/tunneldeck-api + frontend/static，Docker 仅打包
    [ -f .build/tunneldeck-api ] || { echo "错误: .build/tunneldeck-api 不存在，请先在本机执行 go build 或去掉 --prebuilt"; exit 1; }
    [ -d frontend/static/assets ] || { echo "错误: frontend/static 不存在，请先执行 pnpm build"; exit 1; }
    echo "== Docker 打包（预编译二进制 + 已构建前端）=="
    # .dockerignore 排除了 .build（保护镜像内 Go 全量构建的层缓存），因此预编译
    # 打包不能以部署目录为上下文直接 COPY .build；改为在 .build 下组装一个仅含
    # 二进制、migrations 与前端产物的最小上下文，用 docker build 单独打包，
    # 产出的镜像 tag 与 compose 中 image: tunneldeck-api:local 一致。
    STAGE_DIR=".build/prebuilt-context"
    rm -rf "$STAGE_DIR"
    mkdir -p "$STAGE_DIR"
    cp .build/tunneldeck-api "$STAGE_DIR/tunneldeck-api"
    cp -r migrations "$STAGE_DIR/migrations"
    cp -r frontend/static "$STAGE_DIR/frontend-static"
    cat > "$STAGE_DIR/Dockerfile.api.prebuilt" <<'EOF'
FROM docker.m.daocloud.io/library/debian:bookworm-slim
RUN useradd --system --home-dir /var/lib/tunneldeck --create-home --shell /usr/sbin/nologin tunneldeck
# Host socket group is supplied at build time so no environment-specific gid is hardcoded.
ARG DOCKER_GID=""
RUN if [ -n "$DOCKER_GID" ]; then \
      group_name="$(getent group "$DOCKER_GID" | cut -d: -f1 || true)"; \
      if [ -z "$group_name" ]; then \
        groupadd --system --gid "$DOCKER_GID" dockerhost; \
        group_name=dockerhost; \
      fi; \
      usermod -aG "$group_name" tunneldeck; \
    fi
RUN install -d -o tunneldeck -g tunneldeck -m 0700 /var/lib/tunneldeck/client-packages
WORKDIR /app
RUN apt-get update && apt-get install -y --no-install-recommends postgresql-client && rm -rf /var/lib/apt/lists/*
COPY tunneldeck-api /app/tunneldeck-api
RUN chmod +x /app/tunneldeck-api
COPY migrations /app/migrations
COPY frontend-static /app/frontend/static
USER tunneldeck
EXPOSE 1196
ENTRYPOINT ["/app/tunneldeck-api"]
EOF
    # 预编译路径绕过 compose，必须显式传 DOCKER_GID 构建参数，否则镜像内
    # tunneldeck 用户不会加入宿主机 docker 组，宿主 IP/NAT 探测访问
    # docker.sock 会被拒绝（compose 构建路径由 compose 文件注入该参数）。
    docker build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} --build-arg "DOCKER_GID=${TUNNELDECK_DOCKER_GID:-}" -t tunneldeck-api:local -f "$STAGE_DIR/Dockerfile.api.prebuilt" "$STAGE_DIR"
    rm -rf "$STAGE_DIR"
  elif $HOST_GO; then
    # 本地交叉编译 Go 二进制 + 复用 frontend/static，Docker 只做打包，秒级
    command -v go >/dev/null || { echo "错误: 本机未安装 go，无法使用 --host-go"; exit 1; }
    echo "== 本地构建前端（如需要）=="
    if [ ! -d frontend/static/assets ] || [ -n "$(find frontend/src -newer frontend/static/index.html 2>/dev/null | head -1)" ]; then
      (cd frontend && pnpm install --frozen-lockfile && pnpm build)
    fi
    echo "== 本地交叉编译 Go (linux/amd64) =="
    mkdir -p .build
    (CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o .build/tunneldeck-api ./cmd/tunneldeck-api)
    echo "== Docker 打包（仅拷贝层）=="
    cat > .build/Dockerfile.api.host <<'EOF'
FROM docker.m.daocloud.io/library/debian:bookworm-slim
RUN useradd --system --home-dir /var/lib/tunneldeck --create-home --shell /usr/sbin/nologin tunneldeck
# Host socket group is supplied at build time so no environment-specific gid is hardcoded.
ARG DOCKER_GID=""
RUN if [ -n "$DOCKER_GID" ]; then \
      group_name="$(getent group "$DOCKER_GID" | cut -d: -f1 || true)"; \
      if [ -z "$group_name" ]; then \
        groupadd --system --gid "$DOCKER_GID" dockerhost; \
        group_name=dockerhost; \
      fi; \
      usermod -aG "$group_name" tunneldeck; \
    fi
RUN install -d -o tunneldeck -g tunneldeck -m 0700 /var/lib/tunneldeck/client-packages
WORKDIR /app
RUN apt-get update && apt-get install -y --no-install-recommends postgresql-client && rm -rf /var/lib/apt/lists/*
COPY .build/tunneldeck-api /app/tunneldeck-api
RUN chmod +x /app/tunneldeck-api
COPY migrations /app/migrations
COPY frontend/static /app/frontend/static
USER tunneldeck
EXPOSE 1196
ENTRYPOINT ["/app/tunneldeck-api"]
EOF
    cp Dockerfile.tunneldeck .build/Dockerfile.tunneldeck.bak
    cp .build/Dockerfile.api.host Dockerfile.tunneldeck
    $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-api
    mv .build/Dockerfile.tunneldeck.bak Dockerfile.tunneldeck
  else
    sync_files
    echo "== Docker 内构建 api（前端使用 frontend/static 已提交产物）=="
    $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-api
  fi
}

build_agent() { sync_files; echo "== 构建 agent =="; $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-agent; }
build_hostguard() { sync_files; echo "== 构建 hostguard =="; $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-hostguard; }
build_netprobe() { sync_files; echo "== 构建 netprobe 采集器镜像 =="; $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-netprobe; }
build_openvpn() { sync_files; echo "== 构建 openvpn =="; $COMPOSE build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} tunneldeck-openvpn; }

# ---- 辅助命令 ----
case "${CMD:-}" in
  status) $COMPOSE ps; exit 0 ;;
  logs)   $COMPOSE logs -f --tail=100 "${SERVICES[@]:-}"; exit 0 ;;
  restart) $COMPOSE restart "${SERVICES[@]:-}"; exit 0 ;;
esac

# ---- 构建 ----
has api && build_api
has agent && build_agent
has hostguard && build_hostguard
has openvpn && build_openvpn
# netprobe 采集器镜像随 api 一并构建（API 通过 docker.sock 按需创建其容器）
has api && build_netprobe
has postgres && echo "== postgres 使用官方镜像，无需构建；如需重建容器: $COMPOSE up -d --force-recreate tunneldeck-postgres"

# ---- 重启 ----
echo "== 重启所选服务 =="
TARGETS=()
has api && TARGETS+=(tunneldeck-api)
has agent && TARGETS+=(tunneldeck-agent)
has hostguard && TARGETS+=(tunneldeck-hostguard)
has openvpn && TARGETS+=(tunneldeck-openvpn)
if [ ${#TARGETS[@]} -gt 0 ]; then
  $COMPOSE up -d --force-recreate "${TARGETS[@]}"
fi

# ---- 健康检查 ----
echo "== 健康检查 =="
for i in $(seq 1 30); do
  if curl -sf "http://127.0.0.1:${API_PORT}/health/live" >/dev/null 2>&1; then
    echo "API 健康检查通过"
    break
  fi
  [ "$i" = 30 ] && { echo "警告: API 健康检查超时，请查看日志: $COMPOSE logs tunneldeck-api"; }
  sleep 2
done
$COMPOSE ps
echo "== 完成 =="
