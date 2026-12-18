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

### 已实现（阶段 1-10）

**认证与账号**：登录、登出、当前用户、改密、用户列表/创建/编辑/停用/恢复、重置密码、CSV 导入预览/应用、最后管理员保护、登录限速。

**设备与证书**：设备列表/详情/创建/停用/恢复、独立设备支持、12 步证书签发编排、续期/轮换/吊销/CRL 发布、配置未就绪状态、管理员下载审计。

**路由策略**：策略预览/应用、版本历史、固定 IP 分配、NAT 状态、全局默认值、推送冲突检查、策略版本复用。

**网络管理**：地址池使用率、全局默认路由/DNS、白名单校验、NAT 链状态、批量应用任务。

**连接与流量**：活动/历史会话、流量统计、用户会话/流量（portal）、连接事件采集。

**告警与运维**：告警列表/确认/解决、备份记录、日志查询（审计事件源）、诊断检查（agent/db/openvpn/pki/ccd）。

**客户端包**：包列表/创建/发布/撤回、事件记录。

**任务系统**：统一任务状态机（queued/running/succeeded/failed/rolled_back/partially_failed/manual_recovery_required/cancelled）、租约恢复、幂等重试、多步骤部分失败、策略应用执行器。

### Agent RPC

已实现：`ReadHealth`、`ReadStatus`、`IssueCertificate`、`RenewCertificate`、`RotateCertificate`、`RevokeCertificate`、`GenerateAndPublishCRL`、`WriteCcd`、`ReadCcd`、`DisconnectSession`、`ApplyServerConfig`、`ApplyNetworkConfig`、`ReadRecentLogs`、`RunPredefinedDiagnostic`。

### 待生产环境验证（阶段 0）

- OpenVPN 2.7.10 management 实际输出格式
- Easy-RSA 3.2.5 真实签发行为
- `client-kill` 断开会话可靠性
- 生产网络环境 NAT/iptables 链
- 旧 PKI/CCD 废止清单

详见 `docs/TunnelDeck-阶段0-基线验证报告.md`。
