# TunnelDeck 更新指南

> `172.16.30.227` 自 2026-12-28 起为生产级真实试运行环境。下文旧有“测试环境”字样是历史说明；功能升级与缺陷修复必须考虑现有数据的兼容、更新与迁移，数据库变更通过新增 migration 落地；运行破坏性命令前仍须确认项目名、volume 与数据备份。

## 为什么以前更新慢

旧流程每次都在 227 的 Docker 里完整重建：`pnpm install`（经常网络超时）→ `vite build` → `go mod download` → `go build`。任何一层失败就要 `--no-cache` 全量重来，一次 5 分钟以上。另外 `COPY . .` 会把整个仓库拷进构建上下文，改任何无关文件都会让 Go 构建层缓存失效。

现在做了两件事：

1. **`.dockerignore` 排除无关目录**（docs、scripts 等），Go 构建层缓存不再被无关改动击穿。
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

Agent、OpenVPN 入口或 Dockerfile 变更必须一并重建对应镜像（`agent`、`openvpn`）；API/worker 生命周期变更重建 `api`。PKI 新建和权限修复由 Agent 启动时完成：空 PKI volume 会创建 CA/server/DH/CRL，完整 PKI 保留原数据，非空半成品会拒绝启动。不要为修复启动错误直接删除挂载卷；先核对并备份证书资产。

发布前至少执行 `go test ./...`、`go vet ./...`，以及 `frontend` 目录中的 `pnpm test`、`pnpm typecheck`、`pnpm build`。完整签发和下载 E2E 说明见《全栈实施运行手册》的“证书签发 E2E”；该测试会产生新证书，只能针对隔离测试环境运行。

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

> agent 的 `--prebuilt` 支持：当前脚本已支持 `agent --prebuilt`；只改 Go 代码时也可交叉编译两个二进制，分别执行 `api --prebuilt` 与 `agent --prebuilt`。

## 平台标签与证书 VPN 用户名密码认证

### 行为变化

- 新建证书默认平台为 `Windows`；平台仅用于管理分类、筛选与审计，不写入证书，也不能限制证书使用平台。
- OpenVPN 全局启用用户名密码校验（`auth-user-pass-verify`）。客户端证书仍是必需的第一因素；每台证书独立的用户名密码是第二因素。管理门户登录密码与证书 VPN 密码完全独立。
- 所有证书必须使用证书级 VPN 用户名密码认证，没有“启用/禁用密码认证”的业务入口。
- 管理员主动签发时先设置密码方式（手动/自动生成）、有效期、固定 IP 和路由策略，再提交签发。自动密码由系统生成，手动密码由管理员输入；凭据密钥和初始密码在证书签发前准备完成。
- 用户申请时填写密码方式、有效期、可选固定 VPN IP、访问网段、路由模式和 DNS；原始固定 IP 与访问网段独立保存，审批修改不会覆盖。默认策略已包含申请网段时提示“已覆盖，无需重复添加”，全流量模式覆盖所有 IPv4 申请网段；多条相邻或重叠策略网段按区间并集判断覆盖，并集覆盖整个申请网段时同样视为已覆盖。固定 VPN IP 是隧道地址，不写入访问网段且不参与覆盖判断。用户可提交未覆盖网段，管理员审批必须调整策略覆盖或填写例外说明，否则返回 `POLICY_ROUTE_COVERAGE_REQUIRED`，例外说明写入审计。管理员审批通过后必须创建签发任务；若任务创建失败，接口返回 `DEVICE_REQUEST_AUTO_ISSUE_FAILED` 409，不得返回 200 假成功。管理员审批可修改非密码配置，密码方式和内容对管理员只读。
- 密码状态分为 `uninitialized`（未初始化）、`initial`（初始密码未修改）、`changed`（已修改或重置）。初始密码只在 `initial` 状态可由管理员查看，查看写审计；修改或重置后旧密码不再展示并标记 `changed`。
- 用户可在门户修改本人证书 VPN 密码，需输入当前密码、新密码和确认密码。管理员可在证书列表/详情手动设置或自动生成新密码。
- 证书、CCD、路由策略全部成功后才创建可用 VPN 凭据并开放下载；中间步骤失败时补偿回滚，避免“证书已生效但任务失败”。
- 网络管理保存默认值后立即刷新前端全局配置缓存；路由策略抽屉打开时重新拉取当前策略与历史。未签发证书可先冻结策略版本，apply 任务以 `deferred_until_issuance=true` 成功返回，待证书签发时写 CCD 并标记版本已应用。已有当前策略版本的证书在签发向导第 2 步只读复用；续期、轮换和审批后签发复用当前版本，请求同时携带策略正文时以版本内容为准；`failed` / `manual_recovery_required` 版本禁止复用，`pending` 可复用。
- `.ovpn` 配置新增 `auth-user-pass` 指令，客户端连接时提示输入用户名密码；配置文件本身不包含任何凭据。

### 部署顺序（必须遵守）

1. **配置密钥**：在 227 的 `.env` 中设置 `TUNNELDECK_VPN_AUTH_SHARED_SECRET`（强随机，如 `openssl rand -hex 32`），用于 OpenVPN 校验脚本调用受限内部接口；同时设置 `TUNNELDECK_VPN_CREDENTIAL_SECRET`（强随机），用于 AES-GCM 加密保存证书初始密码和用户申请密码。缺少 `TUNNELDECK_VPN_CREDENTIAL_SECRET` 时 API 启动失败，签发/审批入口也会拒绝请求，不能带病部署。
2. **应用数据库迁移**：更新 `migrations/`，确认 `004_device_vpn_credentials.sql`、`007_certificate_validity_password_delivery.sql`、`008_certificate_password_request_config.sql`、`009_request_credential_delivery_ciphertext.sql`、`010_request_policy_coverage.sql` 已同步；重启 api 容器自动执行迁移。存量没有可用密码的证书为 `uninitialized`，必须设置密码后才能连接。
3. **更新 API 和前端**：部署新 API（含前端），迁移与凭据接口生效。
4. **设置存量证书密码**：管理员在证书列表/详情为存量未初始化证书设置密码或自动生成密码；用户申请获批后，自动密码在门户一次性展示，手动密码沿用用户申请时设置的值。
5. **用户重新下载配置**：用户重新下载 `.ovpn`（不含密码），并在客户端输入证书 VPN 用户名密码。
6. **启用 OpenVPN 校验**：部署新 openvpn 配置（`auth-user-pass-verify`）并重启 openvpn 容器。此步骤之后所有证书必须同时具备有效证书与可用凭据。

### 回滚说明

- 新 API 强制要求 `TUNNELDECK_VPN_CREDENTIAL_SECRET` 和证书 VPN 凭据；把 API 回滚到旧镜像会造成门户状态、凭据状态和 OpenVPN 双因素认证不一致，只能作为经审批的整体回滚方案的一部分。
- 若整体回退到仅证书认证，需要同时回滚 API、移除 `conf/server.conf` 中的 `auth-user-pass-verify` 并重启 openvpn 容器，并明确旧版本不再适配当前证书列表/申请审批流程。
- 凭据表与迁移保留在数据库中不会损坏旧版本，但旧版本不会维护 `uninitialized`/`initial`/`changed` 状态，也不能查看或管理证书 VPN 密码。

### 缺密钥导致签发失败的排障

症状：任务显示 `initial password encryption failed: TUNNELDECK_VPN_CREDENTIAL_SECRET is required for VPN password storage`，但证书可能已经生成并生效。

处理顺序：

1. 在 227 的 `.env` 补全 `TUNNELDECK_VPN_CREDENTIAL_SECRET`，重建并重启 api 容器，确认 `/health/live` 返回正常。
2. 检查相关 operation 的 steps：当前版本会在签发后步骤失败时补偿撤销证书、发布 CRL、关闭 `config_ready`、禁用凭据并标记策略失败。
3. 若发现历史数据仍显示证书有效但任务失败，先撤销该 serial、发布 CRL、重置证书为待签发并禁用凭据，然后重新签发；不要直接把旧任务改为成功。
4. 重新签发后核验：证书 `valid`、`config_ready=true`、凭据 `enabled=true`、密码状态为 `initial` 或 `changed`，且所有 operation steps 均成功。

## 全局策略（系统设置）与自动清理

- 新增 `017_system_settings.sql`：单例行 `system_settings`（`id = true`），首次迁移自动播种默认值；API 启动时预热缓存并运行迁移，无需手工写入初始行。
- 管理端 `GET/PUT /api/v1/system/settings`（仅管理员）提供完整策略的读写，严格校验入参并写 `system.settings_updated` 审计；门户 `GET /api/v1/me/system-settings` 仅返回密码最小长度供输入校验。
- 可编辑项及默认值：默认账号类型 `long`、临时账号默认 7 天、每用户证书上限 3、密码最小长度 6（范围 6–128）、证书提醒梯度 `[30,14,7,1]`、账号到期提醒 3 天、会话空闲 30 / 绝对 720 分钟、登录失败 5 次锁定 15 分钟、审计/连接/备份保留 180/90/30 天（0 表示禁用清理）。RPO/RTO 目标说明已下线（`034_drop_rpo_rto_settings.sql` 删除 `rpo_target` / `rto_target` 列，前后端字段一并移除）。
- 证书上限、密码最小长度、会话时长、登录锁定、证书提醒梯度、账号到期提醒全部从缓存读取并即时生效；不再使用 `TUNNELDECK_SESSION_*` / `TUNNELDECK_LOGIN_*` 环境变量作为第二配置源。
- `RetentionWorker` 每小时按保留期清理过期 `audit_events`、`vpn_sessions`（级联连接事件/流量样本）以及超期且非 `running` 的 `backup_records` 与 `BackupPath/<id>/` 归档目录，并写 `system.retention_cleanup` 审计；将保留期设为 0 可禁用对应清理。
- 前端「系统管理 → 全局策略」以及「网络管理」「服务配置」「客户端接入」页统一使用底部全局操作栏 `FormActionBar`（左侧状态提示 + 右侧重置/主操作）；通过 Dockerfile 重建前端时记得同步 `frontend/src`，不能只复制 `frontend/static`。
- 「服务配置」预检只生成草稿，不会修改 OpenVPN 运行文件；确认应用或回滚会自动受控重启 OpenVPN，并等待 management 恢复后才算任务成功。容器内端口固定为 `1194`，topology 固定为 `subnet`，重复 CN 固定关闭；页面不再提供这些不可用开关，API、Agent、profile 生成和环境变量校验也会拒绝其他 topology。

## 用户与证书回收站

- 新增 `019_recycle_bin.sql`：用户增加 `deleted_at`、`deleted_state`、`purged_at`，证书增加 `purged_at`；重启 API 自动执行。
- 用户管理和证书管理删除会先撤销会话并停用凭据，后台任务逐张吊销有效证书、断开会话、发布 CRL，成功后对象进入“运维管理 → 回收站”。证书吊销或 CRL 失败时对象保持不可连接并留在普通列表，operation 保留失败步骤。
- 回收站不再是独立侧边栏页面，统一通过 `/admin/ops?tab=trash` 访问；用户管理和证书管理页右上角提供快捷入口。
- 回收站支持恢复和永久删除。恢复用户会还原删除前账号状态并连带恢复证书资料，证书保持停用且需重新签发；恢复单台证书不恢复证书或 VPN 凭据。永久删除清除业务数据、释放用户名，并保留匿名化 PKI/审计历史。
- 删除任务进行中时，新签发、续期、轮换、吊销和申请审批后的自动签发会被拒绝。

## 用户注册与实名认证（迁移 026）

- 登录页增加图片验证码与注册入口；注册页仅收集用户名、密码、确认密码和验证码。验证码由 API 进程内存生成 PNG 图片并返回 base64 data URL，5 分钟过期、单次消费，提交失败后前端自动刷新；当前单实例部署不依赖外部验证码或缓存服务。
- 注册账号默认普通用户角色、来源 `registration`、临时账号、认证状态 `false`、真实姓名空、首次登录不强制改密，有效期按全局策略的临时账号默认天数计算。管理员新建与 CSV 导入账号来源由服务端自动记为 `manual`，现有数据迁移后同样视为手动创建且未认证。
- 用户管理列表增加「账号来源」列，统一显示为「注册 / 系统」：注册表示通过用户注册入口创建，系统表示在系统中后台创建或导入；用户详情与门户个人安全页使用相同文案。
- 门户「个人安全」展示账号来源、认证状态、真实姓名和最新申请；仅来源为注册、账号类型仍为临时且未认证的用户可以填写真实姓名发起申请，待审批期间不能重复提交，拒绝后可修改姓名重新申请。门户接口不能直接修改真实姓名或认证状态。
- 后台「用户管理」页通过「账号列表 / 认证申请」两个 Tab 同时承载本地账号与实名认证审批，交互与「证书管理」一致；认证申请支持按待审批/已通过/已拒绝筛选并执行通过或拒绝，通过后以事务写入真实姓名、认证状态、长期账号并清除有效期。用户管理同时支持管理员直接维护真实姓名与认证状态。原独立 `/admin/user-verifications` 入口已移除并重定向到 `/admin/users?tab=verifications`。
- 主要接口：`GET /api/v1/auth/captcha`、`POST /api/v1/auth/register`、`POST /api/v1/auth/login`（均需验证码字段）、`GET/POST /api/v1/me/verification`、`GET /api/v1/user-verifications`、`POST /api/v1/user-verifications/{id}/approve|reject`。
- 数据库迁移 `migrations/026_user_registration_verification.sql` 会在 API 容器启动时自动应用；永久清理用户时同步删除其认证申请并清除匿名化用户上的真实姓名与认证字段。

## 用户认证过滤、通知联动与临时账号续期（迁移 027）

- 用户认证审批页新增「用户名」「真实姓名」输入过滤，短防抖后与申请状态组合查询；筛选为忽略大小写的字面子串匹配，`%`、`_` 不作为通配符。通知中心支持 `/admin/users?tab=verifications&request=<申请ID>` 深链进入待审批确认。
- 通知中心新增「认证申请」类型。待审批实名认证申请会派生通知，包含显示名、申请真实姓名与提交时间，支持单条/全部已读；审批通过或拒绝后通知自动消失。管理台共享库存由通知流和审批成功回调刷新，认证通过后的用户列表、详情、认证状态、账号类型与有效期立即更新。
- 全局策略「账号与证书」新增「账号到期提醒（天）」，默认 3，范围 1–3650。`ExpiryWorker` 每分钟为距离 `valid_until` 不超过阈值的有效临时账号生成独立 `account.expiring` 告警和系统通知，告警可跳转到 `/admin/users?user=<用户ID>` 打开账号详情；续期、认证转长期、停用、到期、删除或调小提醒天数后自动解决。
- 用户管理对状态为 `active`/`first_login` 且尚未到期的临时账号显示「续期」按钮，弹窗按天输入并预览新的到期时间。`POST /api/v1/users/{id}/renew` 在数据库行锁内按 `valid_until + days` 累加，默认天数为全局「临时账号默认期限」；到期或停用账号仍走现有恢复流程，不直接续期。
- 迁移 `migrations/027_account_expiry_warn_days.sql` 为 `system_settings` 增加 `account_expiry_warn_days` 字段，API 启动时自动应用。

## 实名认证审批弹窗与审批意见（迁移 028）

- 「用户管理 → 认证申请」待审批行改为单一「审批」按钮，弹窗展示申请人的当前账号摘要、申请真实姓名和提交时间，管理员明确选择通过或拒绝并填写审批意见；通知深链直接打开同一弹窗。
- 审批意见去首尾空白后最多 500 字符。拒绝必填，通过可选；列表新增「审批意见」列。`POST /api/v1/user-verifications/{id}/approve|reject` 请求体为 `{"review_note":"..."}`，拒绝空白与超长均在数据库访问前返回明确 400 错误，审批事务同时保存决定、审批人和意见并写审计。
- 认证申请读取结果补充当前用户的显示姓名、来源、角色、账号类型、状态和有效期；门户最新申请包含审批意见。门户个人安全在拒绝申请弹窗展示拒绝意见，已认证且通过时填写了意见的也在本人资料卡展示。
- 迁移 `migrations/028_user_verification_review_note.sql` 为 `user_verification_requests` 增加 `review_note TEXT NOT NULL DEFAULT ''`，API 启动时自动应用。

## 内置客户端安装包

- `client-packages/` 是客户端安装包的单一目录：内置官方安装包（部署人员提供）与用户上传的包（UUID 文件名）共存；容器将该目录读写绑定挂载到 `/var/lib/tunneldeck/client-packages`（取代原命名卷）。
- 安装包二进制**不入库**（`.gitignore` 忽略，部署打包与 `.dockerignore` 均不携带）；部署时由部署人员另行提供安装包文件放入部署目录的 `client-packages/`（保持原名，与 `seed.json` 的 `file` 一致）。
- API 启动时仅在 `client_packages` 表为空时从该目录的 `seed.json` 播种一次（→ 平台/名称/版本/外链）；**播种只写数据库，不检查、不拷贝、不哈希安装包文件**，文件后补不影响播种、只影响下载（缺失时下载 404）。播种后数据库是唯一事实源；后续部署不会改动已有数据。
- 更新安装包 = 撤回旧版 + 在「系统管理 → 客户端安装包」上传新版并发布；门户用户始终看到已发布版本。
- 要更换内置基线（如面向新部署的初始化版本），替换 `client-packages/` 文件并更新 `seed.json`；仅对空库（全新环境）生效，已有环境需清库或运营手动维护。
- 内置版本号采用官方版本号（如 Windows `3.9.1.5153`、macOS `3.9.2.6318`），门户与下载文件名均展示「名称+版本」；内置包 SHA-256 为空显示 `—`（播种不哈希），上传的包仍计算 SHA-256。已播种的包可由运营在详情中编辑名称、版本与说明（外链可改地址）。
## 临时证书免审批快捷申请（迁移 031）

- 新增 `migrations/031_temp_certificates.sql`，API 启动时自动应用：`certificates` 和 `certificate_requests` 增加 `certificate_type`（`normal` / `temp`），`certificate_requests.kind` 增加 `quick_temp`，`routing_policy_revisions.source` 增加 `temp_cert_config`，`system_settings` 增加 `temp_cert_enabled`（默认 `true`）、`temp_cert_allowed_routes`（默认 `[]`）、`temp_cert_validity_hours`（1–720，默认 24）、`temp_cert_limit_per_user`（1–20，默认 1）。
- 后台「证书管理」右上角「临时证书配置」弹窗维护以上四项，对应 `GET/PUT /api/v1/system/temp-certificate-settings`；启用时必须配置至少一个 IPv4 CIDR 开放网段，且不得超出「网络管理」批准路由范围。保存后立即生效并写 `system.temp_certificate_settings_updated` 审计；普通「全局策略」保存不会覆盖这些字段。
- 门户「申请证书」弹窗支持选择普通证书或临时证书，两类名额独立。临时证书走 `POST /api/v1/me/quick-certificate-requests` 免审批快速下发：校验账号有效、开关与开放网段已配置、VPN 凭据加密密钥就绪、本人临时证书数未达上限后，事务内创建 `quick_temp` 已批准申请、`certificate_type='temp'` 资产和 `certificate_issue` 任务，返回 `202`。
- 临时证书名称与 VPN 用户名固定为 `用户名-temp-6位随机字母数字`（历史 CN 查重）；路由策略取后台开放网段（`temp_cert_config`），有效期取后台小时数，密码固定系统自动生成，明文不进入任务输入，仅经申请表加密字段交付。门户弹窗轮询任务并展示凭据，管理员后台也可查看。
- 临时证书因不能改密，凭据支持重复查看：门户 `GET /api/v1/me/certificates/{id}/vpn-credential/initial-password` 与后台 `GET /api/v1/certificates/{id}/vpn-credential/initial-password` 均返回 `certificate_id`、`vpn_username`、`password`，响应 `no-store` 并写审计，但不消费密码。普通证书仍沿用一次性查看流程，误调临时证书接口返回 `TEMP_CERTIFICATE_ONLY`。
- 临时证书禁止修改名称、密码、路由策略、轮换和重签，服务端统一返回 `409 CERTIFICATE_TYPE_IMMUTABLE`；过期提示文案为「临时证书过期后无法连接，请及时关注并续期。」。到期后由门户 `POST /api/v1/me/certificates/{id}/renew` 续期，不接受自定义有效期，按当前后台有效期与开放网段重新签发，仍受开关与配额约束。后台可吊销或删除临时证书。
- 对不符合新命名规则的存量临时证书，提供 `certificate_migrate_temp` 重建流程，完成后门户提示重新下载配置并查看新凭据。

## 用户管理优化（管理员保护、停用吊销证书、资料修改）

- **管理员账号保护**：所有 admin 角色账号一律不允许停用或删除。前端在列表与详情抽屉隐藏「停用」「删除」按钮并显示提示；服务端在 `POST /api/v1/users/{id}/disable` 与 `DELETE /api/v1/users/{id}` 返回 409 `ADMIN_PROTECTED` 硬拦截（原有「最后一个管理员」保护保留，作为降权等场景的第二道防线）。
- **停用账号自动吊销证书**：停用普通用户时，账号立即置为 disabled、吊销全部会话、把名下证书与 VPN 凭据置为停用（防部分失败留下可用下载），随后创建 `user_disable` 后台任务逐张吊销有效证书、断开会话并发布 CRL。任务失败时账号保持停用、证书保持不可用，失败原因可在任务中心查看。
- **恢复账号需重新申请证书**：恢复账号时把名下未删除证书统一重置为需重新签发状态（disabled、config_ready=false、current_cn 清空、VPN 凭据禁用）；门户对已吊销/已停用证书提供「申请重签」入口，用户走现有重签流程重新申请，不自动签发。
- **用户资料可修改**：管理端用户详情新增「编辑资料」，可修改姓名与备注（`PUT /api/v1/users/{id}`）；门户「个人安全」页允许用户自行修改本人姓名（`PATCH /api/v1/me/profile`，仅姓名，备注/角色/有效期仍由管理员维护），保存后顶部菜单与概览即时更新。
- 顺带修复：worker 的 operation 注册表缺少 `user_delete`/`user_disable` 定义，导致这两类任务不会被 ValidateType 接受、也不会路由到 Lifecycle 执行器；本次已补全。

## 客户端接入地址探测与可用性监控（迁移 036）

- 新增 `migrations/036_endpoint_monitor.sql`，API 启动时自动应用：`endpoint_monitor_settings` 播种默认行（关闭、每 60 秒探测、统计窗口 7 天），由管理员在「客户端接入」页在线调整。
- 平台启动后通过 netprobe 采集器探测宿主机主 IPv4（`ip -4 route get` 的源地址），作为**默认**接入地址：未保存接入地址时，生效地址为探测值 + 默认端口 1195（界面标注「默认值，未保存」），`.ovpn` 可直接下载；探测不到或需要公网入口地址时在页面上手动保存。端口用 `TUNNELDECK_CLIENT_ENDPOINT_PORT` 调整（默认 1195，仅影响默认地址展示，不影响任何端口映射）。
- 「客户端接入」页提供「测试连通性」：从服务器侧即时发起 TCP 连通性测试，结果即时展示、不落库。「可用性监控」开启后由后台任务按配置间隔持续探测（任务在领导选举内运行，多副本安全），门户概览页展示可用性卡片（统计窗口内的可用性百分比，仅展示、不告警）。
- 主要接口：`GET/PUT /api/v1/client-endpoint/monitor`（监控设置读写）、`POST /api/v1/client-endpoint/test`（即时连通性测试）、`GET /api/v1/me/endpoint-monitor`（门户可用性卡片数据源，任何已登录会话可读，监控未开启时返回 `enabled:false`）。

## 开放用户注册开关（迁移 037）

- 全局策略「账号策略」新增「开放用户注册」开关，默认关闭。关闭时登录页不展示注册入口，直接访问注册页提示未开放，`POST /api/v1/auth/register` 返回 `403 REGISTRATION_DISABLED`；开启后自助注册立即恢复，保存即生效、无需重启。
- 新增公开只读接口 `GET /api/v1/auth/registration-status`，登录页与注册页据此决定是否展示注册入口；注册接口仍在服务端二次校验，前端隐藏入口不作为唯一防线。
- 迁移 `migrations/037_registration_enabled.sql` 为 `system_settings` 增加 `registration_enabled BOOLEAN NOT NULL DEFAULT false`，API 启动时自动应用；已有环境迁移后默认为关闭，需要开放注册时由管理员在全局策略中手动开启。

## 服务配置与网络管理体验修复

- 菜单顺序调整：「服务配置」排在「网络管理」之前，符合先配置服务、再配置网络的使用流程。
- 路由信息变更（新增、删除、自动发现导入）后同步共享 ConfigStore，「网络管理」页的批准路由范围切回即更新，无需刷新页面；网络管理页进入时也会重新同步一次路由表。
- NAT 规则链：留空保存自动使用默认链 `TunnelDeck`；前后端按同一规则校验（1–28 位字母、数字、下划线、连字符，禁止与 PREROUTING/POSTROUTING 等 iptables 内建链及 DOCKER/DOCKER-USER 等宿主已占用链名冲突），非法链名在保存时即返回 400 `INVALID_NAT_CHAIN`，不再等到「应用到宿主机」才报错；输入框附安全提示，链名非法时保存按钮禁用。
- 服务参数表单：客户端上限在服务端从未配置时默认 253（预检/应用时一并写入配置，保证表单展示与实际下发一致）；修复当前生效版本缺失的字段（如从未配置过 max_clients）被误判为「已修改」的问题；辅助提示合并为单行展示，表单行距收紧。

## 服务配置版本历史支持删除草稿版本

- 新增 `DELETE /api/v1/server/config/revisions/{id}`（仅管理员）：仅 `draft` 状态的版本可删除；已应用/回滚版本是「回滚到上一版本」的锚点，不可删除（409 `REVISION_NOT_DELETABLE`，状态守卫在 SQL 内）；仍被排队/运行中应用任务引用的版本返回 409 `OPERATION_IN_PROGRESS`；检查与删除之间的竞态同样按 409 处理；删除成功写 `server_config.revision_deleted` 审计。
- 「配置版本历史」对话框中草稿行增加删除按钮（复用确认对话框），已应用行无删除入口；若删除的正是当前预检生成的版本，预检条同步失效。
- 草稿由每次预检产生、是历史堆积的源头，且不会被其他版本的 `previous_id` 引用，硬删不破坏外键；删除顶部草稿后，新版本号仍按 `MAX(version)+1` 生成（仅展示用途）。

## 客户端互访开关（client-to-client，默认开启）

- 服务参数表单新增「客户端互访」开关（对应 OpenVPN `client-to-client` 指令），**默认开启**：当前配置从未设置该指令时表单展示「开启」，下次预检/应用会一并写入默认值并生效；显式关闭后应用时会从 server.conf 移除该指令。
- 该指令是纯服务端行为，不嵌入客户端 `.ovpn`：开关变更在应用时受控重启生效，已有客户端无需重新下载配置，也不会触发「重新签发」提示。
- 两份 server.conf 模板（`conf/`、`deploy/conf/`）默认启用该指令，新环境首次播种即为开启；已有环境的共享卷活动配置（`server.conf.active`）不会被模板覆盖，需在页面上「预检 → 应用」一次开启（或手动在活动配置追加指令后重启 OpenVPN）。
- serverconf 包的解析、校验、渲染均支持该字段，API 与 agent 边界复用同一套校验。

## 全模块回归 review 修复

- **运维管理「服务健康」页签改为真实探测**：原实现用前端清单数据是否拉取成功来给 OpenVPN / 控制代理 / PostgreSQL 三行打「健康」标签，属误导性展示；「重新采集」按钮也只是重设页签、不触发任何采集。现在进入页签或点击「重新采集」时实时探测：OpenVPN 走 `GET /server/status`（展示版本、在线会话、PID、运行时长），控制代理走 `agent_health` 检查，PostgreSQL 走 `database_backup_status` 检查的数据库连通性结果；状态区分健康 / 异常 / 探测失败 / 探测中并附探测时间。
- **告警中心确认 / 解决失败现在有反馈**：此前 `ackAlert` / `resolveAlert` 失败时没有任何提示（未处理的 Promise rejection），按钮只是停止转圈；现在失败弹出 toast 说明原因。页脚移除「异常流量阈值：待确认」占位文案（系统中不存在该配置项），改为提示现有阈值可在系统管理 → 全局策略调整。
- **VPN 连接历史保留期限文案落地**：「连接记录保留期限待确认」替换为全局策略 `connection_retention_days` 的实际值（0 时提示自动清理已禁用）。
- **工作台卡片单位修正**：「未处理告警」卡片的辅助文字由遗留的「待确认」改为「条」。
- **导航定义清理**：`admin/nav.ts` 中无人消费的 `desc` / `scope` 字段（含过时的「地址池待核实」文案）删除，导航只保留路径、标签、图标与分组。
- **健壮性**：可见性轮询封装 `startVisiblePolling` 吞掉任务 rejection，保证轮询循环不中断且不产生未处理 rejection；登出请求失败不再产生未处理 rejection（本地会话仍同步清空）。

## 异常流量监控告警（迁移 038）

- 新增按证书资产的异常流量检测告警（`TrafficAlerter`，随 `api-housekeeping` 领导选举每 60 秒运行）：以证书自身近 7 天活跃分钟的每分钟速率 P95 为基线，当前 5 分钟速率（入+出合计）超过基线倍数且达到告警下限、或达到绝对上限（0=禁用）时判为超阈；活跃分钟不足 60 的证书跳过基线判据、仅上限可触发，避免历史不足时误报。
- 防抖：连续两轮（约 2 分钟）超阈才生成告警，连续两轮正常自动解决（`resolved`，备注「流量已恢复正常，系统自动解决」）；证书不再出现在检测结果中（如资产删除）时同样自动解决。告警 code `traffic_anomaly`、级别 `warning`、指纹 `traffic-anomaly:<证书资产ID>`，同一证书未解决期间合并；动作深链 `/admin/connections?cert=<id>` 直达该证书的连接历史。
- 全局策略新增「异常流量告警」卡片：`traffic_alert_enabled`（默认 `true`，关闭时完全不评估，已有未解决告警保留可人工处理）、`traffic_alert_baseline_multiplier`（默认 3，范围 1–1000）、`traffic_alert_min_rate_mbps`（默认 10，防止空闲链路误报）、`traffic_alert_max_rate_mbps`（默认 100，0=禁用，两者均大于 0 时不得小于下限）。保存即生效，无需重启。
- 告警中心页脚恢复异常流量说明并显示当前实值（启用时展示倍数/下限/上限，未启用时显示「已关闭」）；连接历史页证书过滤改为按证书资产 ID 匹配并支持 `?cert=` 深链参数。
- 迁移 `migrations/038_traffic_alert_settings.sql` 为 `system_settings` 增加上述四列（默认开启、基线倍数 3、下限 10 Mbps、上限 100 Mbps，已有环境自动落默认），并为 `traffic_samples(sampled_at)` 补时间索引支撑 7 天基线扫描；API 启动时自动应用。
- 通知中心无需额外接线：告警快照由 `alerts` 表通用触发器生成，新 code 自动进入通知流程。

## 深色主题与主题切换

- 前端实现深色/浅色主题切换，默认跟随设备系统主题（`prefers-color-scheme`）。用户可通过右上角图标在三态间循环切换：跟随系统 → 浅色 → 深色；选择持久化到 `localStorage`（key `tunneldeck-theme`）并通过 `storage` 事件跨标签页同步。
- 所有颜色令牌定义在 `frontend/src/index.css` 的 `@theme` 块中，Tailwind v4 将其输出为 `:root` 级 CSS 变量，工具类（如 `.bg-canvas`）编译为 `var(--color-canvas)` 引用。深色主题在 `html[data-theme="dark"]` 下覆盖同名变量，所有现有组件自动适配，无需 `dark:` 前缀。同时设置 `color-scheme` 让原生表单控件和滚动条适配。
- 深色色板针对深色背景提亮了品牌色和状态色（如 `brand: #2458d6 → #5b8def`、`ok: #1f8a4c → #3cb371`），保证对比度；管理台侧栏保持深色不随主题翻转（`--color-sidebar` 微调至 `#0d1420` 以融入深色画布）。
- 管理台（`AdminShell`）、门户（`PortalShell`）和认证页（`AuthFrame`）右上角均放置主题切换图标，图标随模式切换（Monitor / Sun / Moon），复用 `IconButton` 组件。
- 认证页面的硬编码颜色（`slate-*`、`bg-[#f5f8fe]`、`bg-white`、`border-[#e1e8f2]` 等）已替换为设计令牌（`ink-*`、`bg-canvas`、`bg-surface`、`border-line` 等），自动适配深色主题；认证页卡片阴影和波浪装饰在深色模式下通过 CSS 覆盖。
- `index.html` 中添加内联防闪烁脚本，在 React 挂载前从 `localStorage` 或 `prefers-color-scheme` 读取并预设 `data-theme` 属性，避免首屏闪烁。
- Tooltip 等使用 `bg-ink text-white` 的组件改为 `bg-ink text-canvas`，确保深色模式下 `ink` 变浅色后文字仍可读（浅色：深底浅字，深色：浅底深字）。
- 新增 `frontend/src/state/theme.tsx`（`ThemeProvider` + `useTheme`，含系统主题监听和跨标签页同步）和 `frontend/src/shared/ThemeToggle.tsx`；`frontend/src/state/theme.test.tsx` 覆盖默认值、系统跟随、三态循环、持久化、读取已存偏好和跨标签页同步，6 个测试全部通过。

## 注意事项

- 227 部署目录是 `/opt/docker-data/TunnelDeck`，源码镜像在 `/tmp/td-src`（GitHub 拉取经常超时，推荐 scp 直接传文件）。
- `.env` 里有数据库密码、bootstrap 密码和凭据加密密钥，不在仓库中。
- 前端必须保持 `VITE_API_MODE=true`（`frontend/.env.production` 和 Dockerfile 都已固定），否则又会落入演示数据模式白屏。
- postgres 用官方镜像，一般不需要更新；如需重建：`docker compose -f docker-compose.tunneldeck.yml up -d --force-recreate tunneldeck-postgres`。
