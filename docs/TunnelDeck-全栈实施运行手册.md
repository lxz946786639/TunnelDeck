# TunnelDeck 全栈实施运行手册

本仓库当前包含 API、Agent、PostgreSQL migration、React API 客户端和独立 staging Compose 骨架。生产 PKI、CCD、OpenVPN 和旧 Compose 不会由该文件自动修改。

**环境标记：** `172.16.30.227` 是测试环境，不是生产环境。下文出现的“部署主机/227”只表示测试部署；任何破坏性验证仍须先核对 Compose project、卷和端口归属。

**环境标记：** `172.16.30.227` 是测试环境，不是生产环境。下文出现的“部署主机/227”只表示测试部署；任何破坏性验证仍须先核对 Compose project、卷和端口归属。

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
Invoke-WebRequest http://localhost:1196/health/live
```

staging 首个管理员默认用户名为 admin，密码来自 TUNNELDECK_BOOTSTRAP_PASSWORD。Compose 中的 change-me-in-staging 只用于本地演示，部署到共享环境前必须通过环境变量替换。

OpenVPN fixture 使用 openvpn profile，并保持停用状态，直到阶段 0 完成 management、Easy-RSA、CCD、路由、DNS、NAT 和断开会话兼容性验证。

## 部署前置条件

除数据库、bootstrap 管理员密码和 OpenVPN 校验共享密钥外，API 还必须配置 `TUNNELDECK_VPN_CREDENTIAL_SECRET`：

- 用途：AES-GCM 加密保存证书初始密码、用户申请时填写的手动密码以及一次性展示密文。
- 要求：强随机值，建议 32 字节十六进制字符串。
- 缺失行为：API 启动失败；签发和审批入口在运行时也会拒绝缺少密钥的请求，避免生成证书后再写凭据失败。
- 管理门户登录密码与证书 VPN 用户名密码是两套独立凭据，不能混用。

`deploy/env.template` 和 `docker-compose.tunneldeck.yml` 已包含该变量。API 启动时自动执行尚未应用的 migration；数据库迁移失败时启动失败。迁移 020/021 将稳定证书记录、签发版本、申请、凭据、策略、IP 与会话关系切换到证书模型，并增加签发创建幂等键；迁移 026 为用户增加来源、认证状态、真实姓名并创建实名认证申请表，现有账号自动视为手动创建且未认证；迁移 027 增加默认 3 天的账号到期提醒策略字段；迁移 029 新增通知快照与按管理员已读/删除状态表、四类业务触发器、历史通知回填及 `notification_retention_days`（默认 30 天，0 禁用）。

## API 模式前端

前端开发默认保留现有演示数据。要在 staging 中使用真实会话接口，设置 `VITE_API_MODE=true` 和 `VITE_API_BASE_URL=/api/v1` 后重新构建。生产构建应开启 API 模式。

## PKI 首启与权限契约

- Agent 启动先检查 `TUNNELDECK_PKI_PATH`。空目录会用 Easy-RSA 3.2.5 创建 CA、server 证书/私钥、DH 参数和 CRL；完整目录只应用权限策略；非空但缺少必需文件的目录会让 Agent 失败退出，避免自动覆盖现有 CA 或证书。
- Compose 中 Agent 与 OpenVPN 共用 `tunneldeck-pki` volume。镜像预建 Agent 的 PKI 挂载点并归属 UID/GID 999，空 named volume 首次挂载后可由非 root Agent 初始化。
- CA/客户端私钥 `0600`；server 私钥 `0640`；公开证书、CRL、DH 文件 `0644`；目录 `0750`。OpenVPN 入口在降权前将 server key 的属主/组设为 UID 999、GID 65534（`nogroup`），与 `conf/server.conf` 中的 `group nogroup` 一致，避免依赖补充组在 OpenVPN 降权后仍保留。Agent 仍是 server key 的 owner，可在后续 Easy-RSA 操作后修复 mode。`tls-crypt.key` 由 OpenVPN 容器生成并按 profile 分发要求保持可读，Agent 权限修复不会尝试 chmod 该 root-owned 文件。
- 首启会生成新的 CA；不要通过挂载方式复用不属于当前环境的 PKI。发现半成品时先备份并核验，只有人工明确决定后才修复或清理。

## 证书吊销的失败关闭和恢复

管理员提交吊销时，API 在同一 PostgreSQL 事务中锁定证书资产、确认签发版本仍为当前版本、置 `certificate_versions.state=revoking`、关闭配置下载并禁用 VPN 二因子，再写入 operation。Agent 吊销、发布 CRL、断开会话成功后才将版本记为 `revoked`。因此 Agent/CRL/断连步骤失败不会重新开放下载或凭据；任务可排查后以新幂等键再次排队，Easy-RSA 对已吊销 CN 的处理保持幂等。证书维度的签发/续期/轮换/吊销任务会检查在途 operation，拒绝重叠入队。

续期和轮换仍跨越 Easy-RSA、数据库、CCD、凭据及 CRL，不是分布式事务；操作失败需按 operation 步骤和 PKI 实态核对，禁止只改数据库状态假装完成。

## 证书签发 E2E

`scripts/e2e-issue-test.sh` 面向隔离测试环境，使用当前 `/api/v1/auth/login` 验证码、`/api/v1/certificates/issue` 和 `/api/v1/certificates/{id}/profile-download` 接口。它会创建证书资产，不提供内置账号或密码。运行前准备一个新鲜验证码并设置：

```bash
export TUNNELDECK_E2E_BASE_URL=http://127.0.0.1:1196
export TUNNELDECK_E2E_USERNAME=... TUNNELDECK_E2E_PASSWORD=...
export TUNNELDECK_E2E_CAPTCHA_ID=... TUNNELDECK_E2E_CAPTCHA_TEXT=...
bash scripts/e2e-issue-test.sh
```

需要 `curl` 和 `jq`。不要把密码、验证码答案或会话 cookie 写入脚本、命令历史或共享日志。

## 当前接口范围

### 已实现（阶段 1-10）

**认证与账号**：图片验证码、用户注册、登录、登出、当前用户、改密、用户列表/创建/编辑/删除/停用/恢复、重置密码、CSV 导入预览/应用、最后管理员保护、登录限速。登录与注册均强制校验一次性图片验证码；注册账号默认普通用户、注册来源、临时账号、未认证，管理员创建和导入账号来源自动记为手动创建。管理员可在用户管理中维护真实姓名和认证状态。用户删除进入后台安全删除流程，成功后可在回收站恢复或永久删除。管理员角色账号不允许停用或删除（服务端 409 `ADMIN_PROTECTED`）。停用普通用户会立即禁用账号、会话、证书与 VPN 凭据，并创建 `user_disable` 任务逐张吊销证书、断开连接、发布 CRL；恢复账号时重置名下证书为需重新签发状态（disabled、config_ready=false、current_cn 清空），用户须重新申请证书。用户本人可通过 `PATCH /api/v1/me/profile` 修改显示姓名（1–64 位，仅显示姓名），备注、角色、真实姓名和认证状态由管理员通过 `PUT /api/v1/users/{id}` 维护。

**实名认证**：`GET /api/v1/auth/captcha`、`POST /api/v1/auth/register`；门户 `GET/POST /api/v1/me/verification` 查询和提交本人真实姓名申请；管理员 `GET /api/v1/user-verifications`（支持 `state`、`username`、`real_name` 组合字面过滤，返回当前账号摘要）与 `POST /api/v1/user-verifications/{id}/approve|reject`（请求体 `{"review_note":"..."}`，通过可选、拒绝必填且最多 500 字符）审批。仅注册来源、临时且未认证账号可申请；同一时间仅允许一个待审批申请。待审批行通过「审批」弹窗明确选择通过或拒绝并填写意见；通过后写入真实姓名、设为已认证、转为长期账号并清除有效期并消除该账号到期提醒；拒绝后保留临时未认证状态，可修改姓名重新提交。审批意见持久化并在门户申请端展示。迁移 028 为申请表增加 `review_note`。

**临时账号到期提醒与续期**：全局策略 `account_expiry_warn_days`（默认 3、范围 1–3650）控制 `ExpiryWorker` 的账号提醒窗口。有效临时账号进入窗口时每账号生成一条 `account.expiring` 告警并派生到系统通知；续期、认证转长期及失去资格后自动解决。`POST /api/v1/users/{id}/renew`（`{"days":<正整数>}`）仅允许未删除且未处于删除流程、临时账号、`active`/`first_login` 且 `valid_until` 晚于当前时间的账号，在行锁内按当前到期时间累加天数并写 `user.renew` 审计。

**回收站**：`GET /api/v1/trash`、`POST /api/v1/trash/{user|certificate}/{id}/restore`、`DELETE /api/v1/trash/{user|certificate}/{id}`。仅管理员可访问；恢复用户连带恢复证书资料但证书保持停用，永久删除清除业务数据并保留匿名化 PKI/审计历史。

**证书管理**：证书列表/详情/创建/停用/恢复、独立证书支持、13 步证书签发编排、续期/轮换/吊销/CRL 发布、配置未就绪状态、管理员和用户按证书归属下载有效配置。13 步为凭据准备、预览、签发、回读、CCD 写入、CCD 回读、CRL、启用、VPN 凭据、策略、审计等步骤；凭据密钥和初始密码必须在证书签发前准备，签发后任一必需步骤失败时执行补偿回滚，避免“证书已生效但任务失败”。

**临时证书快捷申请（迁移 031）**：门户「申请证书」弹窗区分普通证书与临时证书，两类名额相互独立。临时证书免审批，满足后台配置与账号状态条件后由 `POST /api/v1/me/quick-certificate-requests` 创建 `quick_temp` 已批准交付申请、`certificate_type='temp'` 证书资产和 `certificate_issue` 任务，返回 `202 Accepted`（`request_id`、`certificate_id`、`operation_id`）；申请记录与证书资产均带 `certificate_type`（`normal` / `temp`）。条件包括：账号有效且未删除、临时证书开关开启且配置至少一个开放网段、VPN 凭据加密密钥已配置、本人临时证书数未达上限。名称与 VPN 用户名固定为 `用户名-temp-6位随机字母数字`（检查历史 `certificate_versions` 防重名），路由策略为 `temp_cert_config` 来源的 split-tunnel，网段取后台开放网段，有效期取后台小时数，密码方式固定 `auto`。密码明文不写入任务输入，签发后通过申请表的加密交付字段提供；门户 `TempCertificateCredentialDialog` 轮询任务状态并展示凭据，因密码不可修改，临时证书凭据可多次读取而不消耗。临时证书不允许改名、改密、改路由策略、轮换、重签或调整续期有效期；服务端统一返回 `409 CERTIFICATE_TYPE_IMMUTABLE`，门户过期提示为「临时证书过期后无法连接，请及时关注并续期。」，过期后仅可通过 `POST /api/v1/me/certificates/{id}/renew` 按后台当前有效期与开放网段续期（需仍满足开关与配额）。后台「证书管理」右上角「临时证书配置」弹窗通过 `GET/PUT /api/v1/system/temp-certificate-settings` 维护 `temp_cert_enabled`、`temp_cert_allowed_routes`（IPv4 CIDR，启用时至少一个，不得超出网络管理的批准路由范围）、`temp_cert_validity_hours`（1–720，默认 24）、`temp_cert_limit_per_user`（1–20，默认 1），保存写 `system.temp_certificate_settings_updated` 审计并即时生效；保存全局策略时保留临时证书字段。接口主要错误码：`TEMP_CERT_DISABLED`、`TEMP_CERT_QUOTA_EXCEEDED`、`TEMP_CERT_ISSUE_FAILED`、`TEMP_CERT_NOT_EXPIRED`、`TEMP_CERT_VALIDITY_IMMUTABLE`、`INITIAL_PASSWORD_UNAVAILABLE`、`TEMP_CERTIFICATE_ONLY`。

**证书 VPN 凭据**：管理员读取凭据状态、查看未修改的初始密码、手动设置或自动生成新密码、解锁未初始化凭据；用户读取本人证书凭据状态、修改本人证书 VPN 密码。临时证书额外提供可重复读取的凭据接口，且禁用一切密码变更入口。主要接口：

- `GET /api/v1/certificates/{id}/vpn-credential`
- `GET /api/v1/certificates/{id}/vpn-credential/initial-password`
- `POST /api/v1/certificates/{id}/vpn-credential/password`
- `POST /api/v1/certificates/{id}/vpn-credential/unlock`
- `GET /api/v1/me/certificates/{id}/vpn-credential`
- `GET /api/v1/me/certificates/{id}/vpn-credential/initial-password`（仅临时证书，所有者与管理员均可重复读取；普通证书调用返回 `TEMP_CERTIFICATE_ONLY`）
- `GET /api/v1/certificates/{id}/vpn-credential/initial-password`（仅临时证书，管理员重复读取）
- `POST /api/v1/me/certificates/{id}/vpn-credential/password`（仅普通证书）

密码状态为 `uninitialized`、`initial`、`changed`。临时证书凭据读取仍写审计且响应 `Cache-Control: no-store`，但不消费或清空密码；请求 `password_revealed_at` 仍用于交付确认。初始密码仅在 `initial` 状态可查看，查看操作写审计；修改或重置后旧密文清空并标记 `changed`。不存在“启用/禁用密码认证”的业务开关；证书吊销、证书停用、账号到期时自动禁用凭据。

**证书下载**：管理员可下载任一有效证书配置，用户只能下载本人有效证书配置。下载前检查证书归属、证书状态、`config_ready`、VPN 凭据就绪和策略/CCD 状态；响应设置 `Cache-Control: no-store`，审计只记录下载元数据。

**路由策略**：路由策略预览/应用、版本历史、固定 IP 分配、NAT 状态、全局默认值、推送冲突检查、策略版本复用。列表和详情统一显示“路由策略”，查看抽屉展示当前生效版本、模式、可访问网段、DNS、DHCP 兼容、来源和生效时间，并可进入修改态；修改后提示在线证书需要重新连接。已有当前策略版本的证书在签发、续期、轮换和审批后签发中复用该版本，请求同时携带策略正文时以版本内容为准；`failed` / `manual_recovery_required` 版本禁止复用，`pending` 可复用。

**用户申请与审批**：申请时填写密码方式、有效期、可选固定 VPN IP、访问网段、路由模式和 DNS 等配置。用户原始固定 IP 与访问网段独立保存，审批修改不会覆盖。默认策略已包含申请网段时提示“已覆盖，无需重复添加”，相邻或重叠策略网段按区间并集计算，合并后覆盖完整申请网段也视为已覆盖，全流量模式覆盖所有 IPv4 申请网段；固定 VPN IP 是隧道地址，不写入访问网段且不参与覆盖判断。用户可提交未覆盖网段，管理员审批必须调整策略覆盖或填写例外说明，否则返回 `POLICY_ROUTE_COVERAGE_REQUIRED`；例外说明写入审计。管理员审批可修改证书名、平台、有效期、固定 IP、路由模式、访问网段和 DNS，密码方式与密码内容只读；审批通过后使用审批后的配置创建签发任务，任务创建失败返回 `DEVICE_REQUEST_AUTO_ISSUE_FAILED` 409。

**网络管理**：地址池使用率、全局默认路由/DNS、白名单校验、NAT 链状态（规则链默认 `TunnelDeck`，命名在保存时校验：1–28 位字母数字下划线连字符，禁止 iptables 内建链与 Docker 占用链名）、批量应用任务。

**服务配置**：管理员只能提交结构化的 server.conf 字段。容器内监听端口固定为 `1194`，topology 固定为 `subnet`，重复 CN 固定关闭；页面、API、Agent、profile 生成和环境变量校验都会拒绝其他 topology。表单含「客户端互访」开关（`client-to-client`，默认开启；纯服务端指令，不嵌入 `.ovpn`，开关变更受控重启生效、客户端无需重新下载）；客户端上限未配置时默认 253。页面预检只调用 Agent 校验，不写运行文件。确认应用后，Agent 把渲染结果原子发布到共享卷 `/run/tunneldeck/server.conf.active`，OpenVPN supervisor 通过固定 request/ack 文件向受管 OpenVPN 进程发送 `SIGTERM`，entrypoint 从 active 文件重新启动，management 恢复后才将 revision 标记为 `applied`。所有服务配置应用和回滚都会短暂中断连接，历史中只保留一个 `applied` revision，其余已生效版本标为 `rolled_back`。版本历史中的草稿版本可删除：`DELETE /api/v1/server/config/revisions/{id}` 仅允许删除 `draft` 版本（已应用版本是回滚锚点），仍被排队/运行中应用任务引用的版本拒绝删除，成功写 `server_config.revision_deleted` 审计。

**客户端接入**：生效接入地址为已保存地址，未保存时为运行时 netprobe 探测的宿主机主 IPv4 + 默认端口 1195（`TUNNELDECK_CLIENT_ENDPOINT_PORT` 可调，仅影响默认地址展示），`.ovpn` 按生效地址生成可直接下载。`POST /api/v1/client-endpoint/test` 从服务器侧即时连通性测试（不落库）；`GET/PUT /api/v1/client-endpoint/monitor` 维护可用性监控设置（迁移 036 播种默认行：关闭、60 秒间隔、7 天窗口），巡检任务在领导选举内按间隔运行；门户 `GET /api/v1/me/endpoint-monitor` 为可用性卡片数据源（仅展示、不告警）。

**连接与流量**：活动/历史会话、流量统计、用户会话/流量（portal）、连接事件采集。

**告警与运维**：告警列表/确认/解决、备份记录、日志查询（审计事件源）、诊断检查（agent/db/openvpn/pki/ccd）。异常流量检测由 `TrafficAlerter` 在 `api-housekeeping` 领导选举内每 60 秒运行（迁移 038）：按证书资产比较当前 5 分钟速率与自身 7 天活跃分钟 P95 基线，超阈判据为「超过 `traffic_alert_baseline_multiplier` 倍且 ≥ `traffic_alert_min_rate_mbps`」或「≥ `traffic_alert_max_rate_mbps`（0=禁用）」，活跃分钟 < 60 仅上限可触发；连续两轮命中生成 `traffic_anomaly` 告警（指纹 `traffic-anomaly:<证书资产ID>`，深链 `/admin/connections?cert=<id>`），连续两轮正常或证书消失自动解决。默认开启（`traffic_alert_enabled=true`，上限默认 100 Mbps），关闭时不评估、已有告警保留；防抖计数为进程内存态，重启后重新累积两轮。

**通知中心**：`GET /api/v1/notifications?type=&status=&limit=&offset=` 返回快照项、全局未读总数 `unread_count`、筛选总数 `total` 与按类型统计 `counts`；`POST /api/v1/notifications/read` 接受 `{"id":"..."}` 或 `{"all":true}`；`DELETE /api/v1/notifications/{id}` 删除当前管理员的已处理通知，`DELETE /api/v1/notifications/resolved` 清理当前管理员全部已处理通知。仅管理员可访问。`notifications` 由 `certificate_requests`、`user_verification_requests`、`alerts`、`operations` 触发器同步快照：申请/认证提交为待处理、审批完成转历史；告警确认/处理中仍待处理、解决后转历史；任务仅进入 `failed/partially_failed/manual_recovery_required/rolled_back/rollback_running` 时生成，成功后保留历史；重新进入待处理会恢复未读。已读/删除写入 `notification_user_states` 并按管理员隔离，待处理项禁止删除。铃铛 badge 为未读总数且优先展示待处理/未读项，SSE 监听快照变化并提供 60 秒轮询降级；独立页采用单层分类 Tab、状态下拉工具栏、紧凑对齐列表及页码/每页条数分页（20/50），支持单条/全部已读、删除已处理与清理已处理；窄屏隐藏类型/状态独立列并在内容区合并展示。`RetentionWorker` 每小时删除 `resolved_at` 超过 `notification_retention_days` 的已处理通知，待处理通知始终保留；侧栏告警 badge 仍只统计未解决告警。证书审批支持 `/admin/certificates?request=<id>` 深链并定位待处理/历史申请；认证通知支持 `/admin/users?tab=verifications&request=<id>` 深链；告警与历史任务不存在时前端提示记录已被清理。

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

