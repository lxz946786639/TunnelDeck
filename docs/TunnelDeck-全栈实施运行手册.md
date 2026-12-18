# TunnelDeck 全栈实施运行手册

本仓库当前包含 API、Agent、PostgreSQL migration、React API 客户端和独立 staging Compose 骨架。生产 PKI、CCD、OpenVPN 和旧 Compose 不会由该文件自动修改。

## 本地验证

前端：

pnpm install --frozen-lockfile
pnpm build

后端：

go test ./...
go vet ./...

## 启动 staging

docker compose -f docker-compose.staging.yml build
docker compose -f docker-compose.staging.yml up -d
Invoke-WebRequest http://localhost:18080/health/live

staging 首个管理员默认用户名为 admin，密码来自 TUNNELDECK_BOOTSTRAP_PASSWORD。Compose 中的 change-me-in-staging 只用于本地演示，部署到共享环境前必须通过环境变量替换。

OpenVPN fixture 使用 openvpn profile，并保持停用状态，直到阶段 0 完成 management、Easy-RSA、CCD、路由、DNS、NAT 和断开会话兼容性验证。

## API 模式前端

前端开发默认保留现有演示数据。要在 staging 中使用真实会话接口，设置 VITE_API_MODE=true 和 VITE_API_BASE_URL=/api/v1 后重新构建。生产构建应开启 API 模式。

## 当前接口范围

已实现：登录、登出、当前用户、改密、用户列表和创建、停用/恢复、管理员设备列表和创建、设备详情、设备停用/恢复、普通用户设备列表、任务读取、统一错误响应、CSRF、请求 ID 和静态 SPA fallback。

Agent 已实现固定 RPC 协议、健康读取、CCD 读取、CCD 原子写入、管理端按 CID 断开入口和预定义诊断占位。Easy-RSA 证书生命周期、OpenVPN management 状态采集、操作 worker、告警、网络应用和备份恢复仍需按方案后续阶段接入，未伪装成已完成。
