# TunnelDeck 全栈实施运行手册

本仓库当前包含 API、Agent、PostgreSQL migration、React API 客户端和独立 staging Compose 骨架。生产 PKI、CCD、OpenVPN 和旧 Compose 不会由该文件自动修改。

## 本地验证

前端：

```bash
pnpm install --frozen-lockfile
pnpm build
```

后端：

```bash
go test ./...
go vet ./...
```

## 启动 staging

```bash
docker compose -f docker-compose.staging.yml build
docker compose -f docker-compose.staging.yml up -d
Invoke-WebRequest http://localhost:18080/health/live
```

staging 首个管理员默认用户名为 admin，密码来自 TUNNELDECK_BOOTSTRAP_PASSWORD。Compose 中的 change-me-in-staging 只用于本地演示，部署到共享环境前必须通过环境变量替换。

OpenVPN fixture 使用 openvpn profile，并保持停用状态，直到阶段 0 完成 management、Easy-RSA、CCD、路由、DNS、NAT 和断开会话兼容性验证。

## 部署前置条件

除数据库、bootstrap 管理员密码和 OpenVPN 校验共享密钥外，API 还必须配置 `TUNNELDECK_VPN_CREDENTIAL_SECRET`：

- 用途：AES-GCM 加密保存证书初始密码、用户申请时填写的手动密码以及一次性展示密文。
- 要求：强随机值，建议 32 字节十六进制字符串。
- 缺失行为：API 启动失败；签发和审批入口在运行时也会拒绝缺少密钥的请求，避免生成证书后再写凭据失败。
- 管理门户登录密码与证书 VPN 用户名密码是两套独立凭据，不能混用。

`deploy/env.template` 和 `docker-compose.tunneldeck.yml` 已包含该变量。API 启动时自动执行尚未应用的 migration；数据库迁移失败时启动失败。迁移 020/021 将稳定证书记录、签发版本、申请、凭据、策略、IP 与会话关系切换到证书模型，并增加签发创建幂等键；迁移 026 为用户增加来源、认证状态、真实姓名并创建实名认证申请表，现有账号自动视为手动创建且未认证。

## API 模式前端

前端开发默认保留现有演示数据。要在 staging 中使用真实会话接口，设置 `VITE_API_MODE=true` 和 `VITE_API_BASE_URL=/api/v1` 后重新构建。生产构建应开启 API 模式。

## 当前接口范围

### 已实现（阶段 1-10）

**认证与账号**：图片验证码、用户注册、登录、登出、当前用户、改密、用户列表/创建/编辑/删除/停用/恢复、重置密码、CSV 导入预览/应用、最后管理员保护、登录限速。登录与注册均强制校验一次性图片验证码；注册账号默认普通用户、注册来源、临时账号、未认证，管理员创建和导入账号来源自动记为手动创建。管理员可在用户管理中维护真实姓名和认证状态。用户删除进入后台安全删除流程，成功后可在回收站恢复或永久删除。管理员角色账号不允许停用或删除（服务端 409 `ADMIN_PROTECTED`）。停用普通用户会立即禁用账号、会话、证书与 VPN 凭据，并创建 `user_disable` 任务逐张吊销证书、断开连接、发布 CRL；恢复账号时重置名下证书为需重新签发状态（disabled、config_ready=false、current_cn 清空），用户须重新申请证书。用户本人可通过 `PATCH /api/v1/me/profile` 修改显示姓名（1–64 位，仅显示姓名），备注、角色、真实姓名和认证状态由管理员通过 `PUT /api/v1/users/{id}` 维护。

**实名认证**：`GET /api/v1/auth/captcha`、`POST /api/v1/auth/register`；门户 `GET/POST /api/v1/me/verification` 查询和提交本人真实姓名申请；管理员 `GET /api/v1/user-verifications` 与 `POST /api/v1/user-verifications/{id}/approve|reject` 审批。仅注册来源、临时且未认证账号可申请；同一时间仅允许一个待审批申请。通过后写入真实姓名、设为已认证、转为长期账号并清除有效期；拒绝后保留临时未认证状态，可修改姓名重新提交。

**回收站**：`GET /api/v1/trash`、`POST /api/v1/trash/{user|certificate}/{id}/restore`、`DELETE /api/v1/trash/{user|certificate}/{id}`。仅管理员可访问；恢复用户连带恢复证书资料但证书保持停用，永久删除清除业务数据并保留匿名化 PKI/审计历史。

**证书管理**：证书列表/详情/创建/停用/恢复、独立证书支持、13 步证书签发编排、续期/轮换/吊销/CRL 发布、配置未就绪状态、管理员和用户按证书归属下载有效配置。13 步为凭据准备、预览、签发、回读、CCD 写入、CCD 回读、CRL、启用、VPN 凭据、策略、审计等步骤；凭据密钥和初始密码必须在证书签发前准备，签发后任一必需步骤失败时执行补偿回滚，避免“证书已生效但任务失败”。

**证书 VPN 凭据**：管理员读取凭据状态、查看未修改的初始密码、手动设置或自动生成新密码、解锁未初始化凭据；用户读取本人证书凭据状态、修改本人证书 VPN 密码。主要接口：

- `GET /api/v1/certificates/{id}/vpn-credential`
- `GET /api/v1/certificates/{id}/vpn-credential/initial-password`
- `POST /api/v1/certificates/{id}/vpn-credential/password`
- `POST /api/v1/certificates/{id}/vpn-credential/unlock`
- `GET /api/v1/me/certificates/{id}/vpn-credential`
- `POST /api/v1/me/certificates/{id}/vpn-credential/password`

密码状态为 `uninitialized`、`initial`、`changed`。初始密码仅在 `initial` 状态可查看，查看操作写审计；修改或重置后旧密文清空并标记 `changed`。不存在“启用/禁用密码认证”的业务开关；证书吊销、证书停用、账号到期时自动禁用凭据。

**证书下载**：管理员可下载任一有效证书配置，用户只能下载本人有效证书配置。下载前检查证书归属、证书状态、`config_ready`、VPN 凭据就绪和策略/CCD 状态；响应设置 `Cache-Control: no-store`，审计只记录下载元数据。

**路由策略**：路由策略预览/应用、版本历史、固定 IP 分配、NAT 状态、全局默认值、推送冲突检查、策略版本复用。列表和详情统一显示“路由策略”，查看抽屉展示当前生效版本、模式、可访问网段、DNS、DHCP 兼容、来源和生效时间，并可进入修改态；修改后提示在线证书需要重新连接。已有当前策略版本的证书在签发、续期、轮换和审批后签发中复用该版本，请求同时携带策略正文时以版本内容为准；`failed` / `manual_recovery_required` 版本禁止复用，`pending` 可复用。

**用户申请与审批**：申请时填写密码方式、有效期、可选固定 VPN IP、访问网段、路由模式和 DNS 等配置。用户原始固定 IP 与访问网段独立保存，审批修改不会覆盖。默认策略已包含申请网段时提示“已覆盖，无需重复添加”，相邻或重叠策略网段按区间并集计算，合并后覆盖完整申请网段也视为已覆盖，全流量模式覆盖所有 IPv4 申请网段；固定 VPN IP 是隧道地址，不写入访问网段且不参与覆盖判断。用户可提交未覆盖网段，管理员审批必须调整策略覆盖或填写例外说明，否则返回 `POLICY_ROUTE_COVERAGE_REQUIRED`；例外说明写入审计。管理员审批可修改证书名、平台、有效期、固定 IP、路由模式、访问网段和 DNS，密码方式与密码内容只读；审批通过后使用审批后的配置创建签发任务，任务创建失败返回 `DEVICE_REQUEST_AUTO_ISSUE_FAILED` 409。

**网络管理**：地址池使用率、全局默认路由/DNS、白名单校验、NAT 链状态、批量应用任务。

**连接与流量**：活动/历史会话、流量统计、用户会话/流量（portal）、连接事件采集。

**告警与运维**：告警列表/确认/解决、备份记录、日志查询（审计事件源）、诊断检查（agent/db/openvpn/pki/ccd）。

**通知中心**：`GET /api/v1/notifications?limit=50`、`POST /api/v1/notifications/read`。仅管理员可访问；通知从 `certificate_requests`（pending）、`alerts`（open/reopened）、`operations`（failed/partially_failed/manual_recovery_required/rolled_back/rollback_running）实时派生，按用户写入 `notification_reads`。铃铛 badge 为三类未读总数，独立页面支持按类型筛选、单条已读和全部已读；侧栏告警 badge 仍只统计未处理告警。证书管理页挂载即加载申请列表，支持 `?request=<id>` 深链打开审批抽屉。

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
