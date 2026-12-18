# TunnelDeck 更新指南

## 为什么以前更新慢

旧流程每次都在 227 的 Docker 里完整重建：`pnpm install`（经常网络超时）→ `vite build` → `go mod download` → `go build`。任何一层失败就要 `--no-cache` 全量重来，一次 5 分钟以上。另外 `COPY . .` 会把整个仓库拷进构建上下文，改任何无关文件都会让 Go 构建层缓存失效。

现在做了两件事：

1. **`.dockerignore` 排除无关目录**（frontend_bak、docs、charts 等），Go 构建层缓存不再被无关改动击穿。
2. **预编译产物直接部署**：Go 二进制在本机交叉编译（`GOOS=linux GOARCH=amd64`），前端产物提交在 `frontend/static`，Docker 只做 COPY 打包。

## 一键更新脚本

脚本位置：`deploy/deploy-tunneldeck.sh`（在 227 的 `/opt/docker-data/TunnelDeck` 下执行）。

### 最快路径（推荐，约 3 秒）

前提：本机已构建好二进制和前端产物。

```bash
# 本机（Windows PowerShell）：
$env:CGO_ENABLED='0'; $env:GOOS='linux'; $env:GOARCH='amd64'
go build -o .build\tunneldeck-api .\cmd\tunneldeck-api
go build -o .build\tunneldeck-agent .\cmd\tunneldeck-agent
cd frontend; pnpm build; cd ..

# 传到 227：
scp .build\tunneldeck-api app227:/opt/docker-data/TunnelDeck/.build/
scp .build\tunneldeck-agent app227:/opt/docker-data/TunnelDeck/.build/
scp -r frontend\static app227:/opt/docker-data/TunnelDeck/frontend/

# 227 上更新（只重建受影响的组件）：
ssh app227 'cd /opt/docker-data/TunnelDeck && ./deploy/deploy-tunneldeck.sh api --prebuilt'
```

### 其他用法

```bash
./deploy/deploy-tunneldeck.sh                # 交互选择组件
./deploy/deploy-tunneldeck.sh api            # Docker 内构建 api（前端用 frontend/static）
./deploy/deploy-tunneldeck.sh agent openvpn  # 更新 agent + openvpn
./deploy/deploy-tunneldeck.sh all            # 全部
./deploy/deploy-tunneldeck.sh api --host-go  # 227 本机有 Go 时：本地编译 + Docker 打包
./deploy/deploy-tunneldeck.sh api --no-cache # 强制无缓存
./deploy/deploy-tunneldeck.sh status         # 查看状态
./deploy/deploy-tunneldeck.sh logs api       # 跟踪日志
./deploy/deploy-tunneldeck.sh restart api    # 仅重启
```

### 各模式耗时对比（227 实测）

| 模式 | 命令 | 耗时 | 说明 |
|---|---|---|---|
| 预编译 | `api --prebuilt` | ~3 秒 | 本机已编译，Docker 只打包 |
| 本机 Go | `api --host-go` | ~10 秒 | 227 本机编译（当前 227 无 Go，不可用） |
| Docker 全量 | `api` | 1-5 分钟 | 容器内 pnpm + go build，依赖网络 |

## 每次改代码后的标准流程

1. 本机改代码。
2. 只改了 Go：`go build` 交叉编译两个二进制，scp 到 227 `.build/`，跑 `deploy-tunneldeck.sh api --prebuilt`（或 `agent --prebuilt`，见下）。
3. 只改了前端：`cd frontend && pnpm build`，scp `frontend/static` 到 227，跑 `deploy-tunneldeck.sh api --prebuilt`。
4. 改了 agent：同样交叉编译 `tunneldeck-agent` 传过去，Docker 打包 agent 镜像。
5. 改了 openvpn 配置/钩子：改 `conf/server.conf` 或 `deploy/hooks/`，scp 到 227 对应位置，`deploy-tunneldeck.sh openvpn`（openvpn 镜像构建很快，只有 apk 和 COPY 层）。
6. 改了数据库结构：新增 `migrations/*.sql`，scp 到 227，重启 api 容器自动执行迁移。

> agent 的 `--prebuilt` 支持：脚本目前 `--prebuilt` 只处理 api。agent 二进制更新可用同样思路，或临时用 `docker cp` + `docker restart tunneldeck-agent`。

## 注意事项

- 227 部署目录是 `/opt/docker-data/TunnelDeck`，源码镜像在 `/tmp/td-src`（GitHub 拉取经常超时，推荐 scp 直接传文件）。
- `.env` 里有数据库密码和 bootstrap 密码，不在仓库中。
- 前端必须保持 `VITE_API_MODE=true`（`frontend/.env.production` 和 Dockerfile 都已固定），否则又会落入演示数据模式白屏。
- postgres 用官方镜像，一般不需要更新；如需重建：`docker compose -f docker-compose.tunneldeck.yml up -d --force-recreate tunneldeck-postgres`。