# TunnelDeck · OpenVPN 管理控制台

> **当前实现说明（2026-12-23）**：本文件和《全栈实施运行手册》描述当前代码；《OpenVPN 管理控制台功能设计》保留为范围/历史设计材料，不能代替代码验证。`172.16.30.227` 自 2026-12-28 起为生产级真实试运行环境，功能升级与缺陷修复必须考虑现有数据的兼容、更新与迁移。

TunnelDeck 使用 Go API、PostgreSQL、低权限 PKI Agent、OpenVPN 和 React/TypeScript 管理端/用户门户。当前界面位于 `frontend/`。

## 当前模块

| 模块 | 当前职责 |
|---|---|
| API 与认证 | `/api/v1`、一次性图片验证码、会话/CSRF、角色授权、用户注册/实名认证与通知联动、临时账号到期提醒/续期、审计和统一任务 API || 通知中心 | 申请/认证/告警/任务全局快照与按管理员已读、删除状态；已处理历史保留；独立页采用单层分类 Tab、状态工具栏、紧凑对齐列表与页码/每页条数分页，支持单条/全部已读、清理已处理及 `notification_retention_days` 自动清理 |
| 证书业务 | 以稳定证书资产和不可变签发版本为模型；支持普通证书申请审批、临时证书免审批快捷申请（开放网段/有效期/配额受后台配置约束）、签发、续期、轮换、吊销、凭据、路由策略、固定 IP 和配置下载 |
| 操作任务 | PostgreSQL operation 队列、幂等键、步骤结果和后台 worker；外部 PKI/CRL/CCD 操作失败时保留任务状态供重试或人工恢复 |
| 回收站 | 用户和证书删除后的暂存、恢复与永久删除；管理端位于运维管理页内，用户管理和证书管理提供快捷入口 |
| Agent | UID/GID 999 的低权限服务，通过 Unix socket 接受固定 RPC；负责 Easy-RSA 与受限文件操作，不接受任意 shell 命令 |
| OpenVPN | 独立容器；OpenVPN 运行时降权为 `nobody:nogroup`，启动入口把 server key 的组设为 `nogroup` 并限制为 `0640` |
| 前端 | `frontend/` React 19 + TypeScript + Vite；管理员、门户和系统管理页通过 `/api/v1` 工作 |

## 证书生命周期与 PKI

### 首次启动

`tunneldeck-agent` 启动时运行 `EnsurePKI`：

1. 在空 PKI volume 上初始化 Easy-RSA 3.2.5，创建 CA、`server` 证书/私钥、DH 参数和 CRL。
2. 对已存在且完整的 PKI 仅修复预期权限；对非空但缺少必需文件的 PKI 拒绝启动，不自动覆盖或重建数据。
3. PKI 文件策略为 CA/客户端私钥 `0600`、server 私钥 `0640`、证书/CRL/DH 等公开材料 `0644`；目录 `0750`。OpenVPN 入口将 server key 设为 UID 999、GID 65534（`nogroup`）并保持 `0640`；不会依赖补充组或把 server 私钥改成全局可读。OpenVPN 入口仅处理它自己生成的 `tls-crypt.key`。

这意味着空卷会创建一套**新 CA**；部署时不要把既有生产 PKI 挂入一个预期全新的环境。半成品目录应先检查、备份，再由运维明确修复或替换，Agent 不会静默删除它。

### 签发、下载、续期、轮换和吊销

- 新签发按任务编排凭据准备、证书生成与回读、策略/IP/CCD、CRL、凭据启用和审计；只有数据库状态、凭据及配置全部就绪后才允许下载 `.ovpn`。
- 临时证书由门户免审批快捷申请触发同一签发任务，自动创建名为 `用户名-temp-6位随机字母数字` 的证书资产与 `approved` 交付申请，密码由系统自动生成且不可修改，可反复查看；到期后仅支持按后台当前有效期续期。
- 续期保留 CN/私钥并产生新的签发版本；下载和门户操作依据当前版本及配置状态判定。
- 轮换涉及 Easy-RSA、数据库、CCD、凭据、CRL 等多个系统，不存在跨系统数据库事务；operation 记录各步状态，异常不得被解释为成功。
- 吊销在 operation 入队的同一数据库事务内将当前版本设为 `revoking`、关闭配置下载并禁用 VPN 凭据。随后 Agent 吊销 PKI 证书、发布 CRL、断开在线会话，最后落库为 `revoked`。中途失败时业务侧保持 fail-closed，可在任务恢复后重试。

### 配置项

- `certificate_limit_per_user` 等业务策略由系统设置 API/数据库提供；用户管理页的证书计数展示使用同一个动态上限，不应添加界面硬编码。
- 临时证书策略由 `system_settings` 的 `temp_cert_enabled`、`temp_cert_allowed_routes`、`temp_cert_validity_hours`、`temp_cert_limit_per_user` 提供，后台「证书管理 → 临时证书配置」弹窗维护，保存后即时生效；与普通证书名额相互独立。
- `TUNNELDECK_VPN_AUTH_SHARED_SECRET` 用于 OpenVPN 与 API 的认证校验；`TUNNELDECK_VPN_CREDENTIAL_SECRET` 用于加密保存 VPN 初始/手动密码。两者用途不同，均应由部署环境注入，不进入仓库、镜像构建参数或日志。
- `TUNNELDECK_PKI_PATH` 在 Compose 中指向 Agent 的持久化 PKI volume；同一个 volume 以 `/etc/openvpn/pki` 挂载到 OpenVPN 服务。

### OpenVPN 服务配置

管理员的「服务配置」页只编辑 Agent 支持的结构化字段。监听端口固定为容器内 `1194`（宿主机映射由 Compose 管理），topology 固定为 `subnet`，重复 CN 固定关闭；这些值不能通过页面修改。预检只校验并创建草稿，不会改写运行配置。确认应用后，Agent 原子写入共享控制卷的 `/run/tunneldeck/server.conf.active`，OpenVPN supervisor 通过固定的 `restart.request` / `restart.ack` 通道终止旧进程并从 active 文件重新启动，待 management 恢复后任务才标记成功。每次应用都会造成短暂连接中断，配置版本历史中的旧生效版本会标记为 `rolled_back`，便于明确当前唯一生效版本。

完整环境变量清单以 [`deploy/env.template`](deploy/env.template) 和 [`docker-compose.tunneldeck.yml`](docker-compose.tunneldeck.yml) 为准；Compose 有必填变量，配置检查时应使用本地未提交的 `.env`。

## 开发与回归验证

```bash
go test ./...
go vet ./...

cd frontend
pnpm install --frozen-lockfile
pnpm test
pnpm typecheck
pnpm build
```

`scripts/e2e-issue-test.sh` 是面向隔离测试环境的端到端流程，不提供默认账号或密码。运行者需设置 `TUNNELDECK_E2E_BASE_URL`、`TUNNELDECK_E2E_USERNAME`、`TUNNELDECK_E2E_PASSWORD`、`TUNNELDECK_E2E_CAPTCHA_ID`、`TUNNELDECK_E2E_CAPTCHA_TEXT`；验证码 ID/答案来自有效的一次性验证码。脚本需要 `curl` 和 `jq`，会创建新的证书资产并下载配置，不应指向 `172.16.30.227` 等真实运行环境。

部署、迁移、回滚与故障排查见 [`docs/TunnelDeck-全栈实施运行手册.md`](docs/TunnelDeck-全栈实施运行手册.md) 和 [`docs/TunnelDeck-更新指南.md`](docs/TunnelDeck-更新指南.md)。227 为生产级真实试运行环境：部署、重启、重建与清理等破坏性操作须先经确认，并核对 Compose project、volume 和端口属于本项目、数据备份可用；不要清理同主机上的其它栈。
