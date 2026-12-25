# TunnelDeck 证书状态说明

本文档描述 TunnelDeck 中证书相关的**全部状态、含义、触发操作与流转规则**，供开发、运维与测试对照。所有结论均以当前代码实现为准，关键逻辑标注了代码位置。

## 1. 状态模型总览

证书状态分为**两层存储状态**和**两层派生展示状态**：

| 层 | 存储位置 | 类型定义 | 说明 |
|---|---|---|---|
| 证书记录（资产）状态 | `certificates.state` | `domain.CertificateAssetState`（`internal/domain/model.go`） | 稳定身份层：CN、固定 IP、配额、策略版本都挂在证书记录上，贯穿整个生命周期 |
| 证书版本状态 | `certificate_versions.state` | `domain.CertificateState`（`internal/domain/model.go`） | 某一次具体签发（CN + 序列号）的状态；一个证书记录可以有多个历史版本 |
| 门户展示状态 | 不落库，服务端实时推导 | `store.DeriveCertificateAssetCertStatus`（`internal/store/portal_status.go`） | 门户/管理端列表与详情显示的证书状态 |
| 申请展示状态 | 不落库，服务端实时推导 | `store.PortalRequestDisplayState`（同上） | 「我的申请」列表显示的申请状态 |

关系：**资产状态回答"这台设备的证书整体怎么样"，版本状态回答"当前这张证书怎么样"**。只要存在证书版本，展示状态以最新版本为准；没有版本时才回退到资产状态与任务状态推导。

## 2. 证书记录（资产）状态 `certificates.state`

### 2.1 状态一览

| 状态 | 含义 | 进入该状态的操作 |
|---|---|---|
| `pending` | 待签发 | 新增证书申请**审批通过**、签发任务入库时创建（`store.QueueCertificateIssuance` 插入 `state='pending'`、`config_ready=false`） |
| `active` | 可用 | ① 签发成功（`SetCertificateAssetConfigReady(true, cn)`，同时写入 `current_cn`）；② 续期成功（`AppendRenewedCertificate`）；③ 轮换完成（`CompleteCertificateRotation`）；④ 管理员**恢复**证书（`POST /certificates/{id}/restore`，要求无进行中任务）；⑤ 临时证书迁移完成 |
| `disabled` | 已停用 | 见 2.2 停用触发表（共 5 类） |
| `failed` | 签发失败 | 签发任务失败或回滚（`internal/operations/issue.go`：失败 defer 与 `rollback` 均 `SetCertificateAssetState(failed)`） |
| `rejected` | 已拒绝签发 | 管理员**拒绝新增证书申请**，且该资产尚无任何证书版本（`store.UpdateCertificateRequestReview`，仅 `state='pending'` 时生效）。重签申请被拒**不会**改变证书状态 |
| `deleted` | 已删除（永久清除） | 回收站**永久删除**（`store.purgeCertificateAssetTx`：`state='deleted'` 并清空归属、名称、`current_cn`）。注意：普通删除是软删除，只写 `deleted_at`，状态保持 `disabled` |
| `expiring` | （预留） | 类型已定义，**当前没有任何写入路径**，界面也不会产生该资产状态 |

### 2.2 停用（`disabled`）的 5 类触发

停用是一个统一的"收口开关"：凡证书不该再被使用的场景，都先停用资产 + 禁用 VPN 凭据（+ 视场景关闭 `config_ready`、清空 `current_cn`），保证任何部分失败都不会留下可用配置。

| # | 触发操作 | 入口代码 | 附带效果 |
|---|---|---|---|
| 1 | 管理员手动停用单个证书 | `POST /certificates/{id}/disable` → `store.SetCertificateAssetState` | 置 `disabled` + `disabled_at`，禁用该证书 VPN 凭据。**不**吊销版本、**不**清空 `config_ready`/`current_cn`（见第 8 节边界说明） |
| 2 | 管理员停用账号 | 用户管理 `disable`（同步置停用 + 异步 `user.disable` 任务，`operations.LifecycleExecutor.disableUser`）→ `SetCertificateAssetStateForUser` | 该用户**全部**未删除证书置 `disabled` + `config_ready=false`，凭据全部禁用；任务随后逐张吊销仍有效的证书 |
| 3 | 账号到期（自动） | 到期 worker `operations.ExpiryWorker.expireAccount` | 账号置 `expired` 后**先停用**其全部证书（堵住下载），再逐张吊销 + 发布 CRL + `MarkCertificateRevoked` |
| 4 | 证书被吊销 | `store.MarkCertificateRevoked`（管理员吊销、账号到期、删除任务、批量停用都会走到） | 版本置 `revoked`、凭据禁用，所属资产置 `disabled` + `config_ready=false` + `current_cn=NULL`。**"已吊销"的证书底层资产状态就是 `disabled`** |
| 5 | 删除证书（门户或管理端） | `store.BeginCertificateAssetDeletion`（`endpoints_traffic.go` / `server.go`） | **立即**置 `disabled` + `config_ready=false` + `current_cn=NULL` + 禁用凭据；随后排队 `certificate_delete` 任务吊销存活版本、发布 CRL、断开残留会话；任务成功 `SoftDeleteCertificateAsset` 写 `deleted_at`（状态保持 `disabled`） |

### 2.3 状态流转图

```mermaid
stateDiagram-v2
    [*] --> pending : 新增申请审批通过，签发任务入库
    pending --> active : 签发成功
    pending --> rejected : 管理员拒绝申请（且无证书版本）
    pending --> failed : 签发失败/回滚
    active --> disabled : 手动停用 / 账号停用 / 账号到期 / 被吊销 / 删除
    disabled --> active : 管理员恢复（restore）
    disabled --> [*] : 软删除（deleted_at）→ 永久清除后 state='deleted'
    failed --> pending : 管理端对失败资产重新签发
```

> 恢复（`restore`）只把状态置回 `active`，**不会**自动恢复凭据或补写 `current_cn`（吊销/删除/停用场景下 `current_cn` 已被清空）；因此恢复后必须重新签发证书才能连接，这也是管理端恢复确认文案"恢复后需重新签发证书才能连接"的依据。回收站**还原**（`RestoreTrash`）同样只回到 `disabled`。

## 3. 证书版本状态 `certificate_versions.state`

### 3.1 状态一览与触发操作

| 状态 | 含义 | 进入该状态的操作 |
|---|---|---|
| `pending` | 签发中 | 签发编排开始时创建版本行（`store.CreateCertificateRecord` 默认 `pending`、`config_ready=false`） |
| `valid` | 有效 | ① 签发就绪：`MarkCertificateConfigReady`（`pending→valid` + `config_ready=true`）；② **续期成功**：新版本直接以 `valid` 插入（`AppendRenewedCertificate`，同 CN）；③ 轮换完成：`CompleteCertificateRotation`（`pending→valid`） |
| `expiring` | 即将到期 | 到期预警 worker：`MarkCertificateExpiring(days)`，`valid` 且 `not_after ≤ now + N 天` |
| `expired` | 已过期 | ① 到期 worker：`MarkCertificateExpired`（`not_after < now`）；② 账号到期路径：`ExpireCertificateForCN`（同时置 `config_ready=false`） |
| `revoking` | 吊销处理中 | 吊销任务**入库时**：`QueueCertificateLifecycleOperation(revoke=true)` 置版本 `revoking` + `config_ready=false`，同时禁用凭据、资产 `config_ready=false` |
| `revoked` | 已吊销 | ① 吊销任务成功：`MarkCertificateRevoked`（记 `revoked_at`）；② 删除任务：`MarkCertificatesRevokedByCN`；③ 签发失败回滚：`rollback` 对本次 CN 执行 `MarkCertificateRevoked`；④ 临时证书迁移作废旧版本 |
| `superseded` | 已被新版本替代 | ① **续期成功**：旧版本置 `superseded` + `config_ready=false`；② **轮换完成**：旧版本置 `superseded`；③ 临时证书迁移：旧版本置 `superseded`（并补 `revoked_at`） |
| `failed` | （预留） | 类型已定义，**当前没有写入路径**。展示推导会把 `pending/revoking/failed` 的版本行统一映射为"签发失败"显示（见第 4 节） |

### 3.2 版本状态流转图

```mermaid
stateDiagram-v2
    [*] --> pending : 签发任务开始
    pending --> valid : 签发就绪（config_ready=true）
    valid --> expiring : 到期预警（not_after ≤ now+N 天）
    valid --> expired : 超过 not_after
    expiring --> expired : 超过 not_after
    valid --> revoking : 吊销任务入库
    expiring --> revoking : 吊销任务入库
    revoking --> revoked : 吊销任务成功（CRL 已发布）
    expired --> revoked : 吊销/账号到期/删除
    valid --> superseded : 续期/轮换产生新版本
    expiring --> superseded : 续期/轮换产生新版本
    pending --> revoked : 签发失败回滚
```

### 3.3 各生命周期操作对版本的影响

| 操作 | 旧版本 | 新版本 | 资产 `current_cn` |
|---|---|---|---|
| 新增签发（首次/重签） | **重签时旧版本保持 `valid`**：不吊销、不标记替代、不进 CRL；但资产 `current_cn` 切换到新 CN，VPN 认证要求 CN 精确匹配，旧证书随即无法连接 | `pending → valid`（新 CN） | 切换为新 CN |
| 续期（仅允许已过期后） | `superseded` | 直接以 `valid` 插入（**同 CN**，easyrsa `renew` 只归档） | 不变（同 CN） |
| 轮换 | `superseded` | `pending → valid`（**新 CN**） | 切换为新 CN |
| 吊销 | `revoking → revoked` | — | 置空（`NULL`） |
| 删除 | 存活版本 `revoked` | — | 置空 |
| 临时证书迁移 | `superseded`（补 `revoked_at`） | 新 CN `valid` | 切换为新 CN |

## 4. 门户展示状态（服务端推导）

门户与管理端列表/显示的证书状态**不直接存库**，由 `store.DeriveCertificateAssetCertStatus`（`internal/store/portal_status.go`）按以下规则推导：

1. **存在最新证书版本时，版本状态优先**（已有证书的证书绝不显示"签发中"）：

   | 最新版本状态 | 展示状态 | 前端文案 |
   |---|---|---|
   | `revoked` | `revoked` | 已吊销 |
   | `expired` | `expired` | 已过期 |
   | `expiring` | `expiring` | 即将到期 |
   | `valid` | `valid` | 有效 |
   | `pending` / `revoking` / `failed` | `failed` | 签发失败（粗粒度兜底，避免误报"签发中"；`revoking` 为短暂过渡态） |

2. **无证书版本时**，按资产状态与任务状态推导：

   | 条件 | 展示状态 | 前端文案 |
   |---|---|---|
   | 资产 `failed` | `failed` | 签发失败 |
   | 资产 `disabled` | `disabled` | 已停用 |
   | 资产 `rejected` | `rejected` | 已拒绝 |
   | 资产 `pending` 且存在进行中的 `certificate_issue` 任务 | `issuing` | 签发中 |
   | 资产 `pending` 且无进行中任务 | `pending` | 待审批签发 |
   | 最近一次签发任务为终态失败（`failed/partially_failed/rolled_back/manual_recovery_required/cancelled`）且无进行中任务 | `failed` | 签发失败 |
   | 其余 | `unissued` | 未签发 |

前端文案与色调映射见 `frontend/src/ds/status.tsx` 的 `certStatusMeta`。

## 5. 申请展示状态（服务端推导）

「我的申请」列表状态由 `store.PortalRequestDisplayState` 从申请状态 + 签发任务状态推导，**与一次性密码是否已读取无关**（揭示凭据不会让状态回退）：

| 申请状态 | 签发任务状态 | 展示状态 | 前端文案 |
|---|---|---|---|
| `pending` | — | `pending` | 待审核 |
| `rejected` | — | `rejected` | 已拒绝 |
| `approved` | `queued` / `running` / `rollback_running` | `issuing` | 签发中 |
| `approved` | `succeeded` | `completed` | 已完成 |
| `approved` | `failed` / `partially_failed` / `rolled_back` / `manual_recovery_required` / `cancelled` | `issue_failed` | 签发失败 |
| `approved` | 无任务 | `approved` | 已批准（待签发） |

## 6. 业务操作 → 状态变化速查表

| 业务操作 | 资产状态 | 版本状态 | VPN 凭据 | 能否连接 / 下载 |
|---|---|---|---|---|
| 门户提交新增证书申请 | 不变 | 不变 | 不变 | 不受影响 |
| 管理员批准新增申请 | → `pending`（任务入库时创建资产） | → `pending`（任务执行时） | — | — |
| 签发成功 | `pending → active` | `pending → valid` | 启用，初始密码就绪 | ✅ / ✅ |
| 签发失败（回滚） | → `failed` | 已执行 PKI 步骤时：本次版本 → `revoked`（回滚吊销 + CRL）；否则无版本 | 禁用 | ❌ / ❌ |
| 管理员拒绝新增申请 | `pending → rejected`（仅当无证书版本） | 不变 | — | ❌ / ❌ |
| 重签申请待审批 / 已批准未签发 | **不变** | **不变** | 不变 | 申请本身不影响（能否连接/下载取决于证书自身状态） |
| 重签签发成功 | 保持 `active`，`current_cn` → 新 CN | 新版本 `pending → valid`；**旧版本保持 `valid`**（靠 CN 切换关闭） | 重置，新一次性凭据经申请交付 | 旧配置 ❌（CN 不匹配）/ 新配置 ✅ |
| 续期（仅过期后允许；管理端普通证书 / 门户临时证书） | → `active` | 旧版本 `superseded`；新版本直接 `valid`（同 CN） | 保留（续期不重置密码） | 须下载新配置后 ✅ |
| 轮换 | → `active`，`current_cn` → 新 CN | 旧版本 `superseded`；新版本 `pending → valid` | 默认沿用，明确重置时替换 | 旧配置 ❌ / 新配置 ✅ |
| 吊销 | 成功后 → `disabled`（`current_cn=NULL`） | 入库 `revoking` → 成功 `revoked` | 入库时即禁用 | ❌（入库后立即拒绝连接） |
| 管理员停用单个证书 | → `disabled` | **不变**（版本保持原状态） | 禁用 | ❌ 连接拒绝 / ⚠️ 见第 8 节 |
| 管理员恢复证书 | `disabled → active` | 不变 | 不自动恢复 | 需重新签发后 ✅（`current_cn` 可能为空） |
| 删除证书 | → `disabled`（立即）→ 任务成功软删除（`deleted_at`） | 存活版本 → `revoked` | 禁用 | ❌ / ❌ |
| 回收站还原 | → `disabled` | 不变 | — | 需重新签发 |
| 回收站永久删除 | → `deleted`（清空归属/名称/CN） | — | — | 记录清除 |
| 停用账号 | 全部证书 → `disabled` + `config_ready=false` | 各存活证书 → `revoked`（异步任务） | 全部禁用 | ❌ / ❌ |
| 账号到期（自动） | 全部证书 → `disabled` + `config_ready=false` | → `revoked` + 发布 CRL | 全部禁用 | ❌ / ❌ |
| 临时证书迁移（命名规则重建） | → `active`，`current_cn` → 新 CN | 旧版本 `superseded`（补 `revoked_at`） | 自动密码保留 | 须重新下载后 ✅ |

## 7. 状态与可用性门禁

### 7.1 VPN 连接认证（`internal/auth/vpn_credentials.go` `VerifyVpnAuth`）

允许连接须同时满足：

1. VPN 凭据存在、`enabled`、密码已初始化、账号未锁定；
2. 证书记录状态**不是** `disabled` / `deleted`；
3. 客户端出示证书的 CN == 资产 `current_cn`（精确匹配）；
4. 该 CN 对应版本 `config_ready=true` 且状态为 `valid` / `expiring`。

### 7.2 配置下载（`internal/httpapi/endpoints.go` `downloadableCertificateAsset`，门户与管理端共用）

允许下载须同时满足（即"证书能正常连接使用"）：

1. 资产 `current_cn` 非空且 `config_ready=true`；
2. 最新版本 `config_ready=true` 且状态为 `valid` / `expiring`（**即将到期仍属有效，允许下载**）；
3. 按 `current_cn` 回读的证书与资产一致且就绪；
4. VPN 密码已初始化（非 `uninitialized` 且哈希非空）。

前端门户与管理端的列表/详情**仅对上述可下载证书显示下载按钮**（门户 `certificateDownloadable`、管理端 `Inventory.canDownload`：状态 ∈ {`valid`, `expiring`}），过期、吊销、停用、签发中/失败的证书不显示下载入口。

## 8. 已知边界与注意事项

1. **单个证书停用不彻底收口下载**：管理员手动停用（`SetCertificateAssetState`）只置资产 `disabled` + 禁用凭据，不吊销版本、不清空 `config_ready`/`current_cn`。VPN 连接会被拒绝（认证检查资产状态），但**配置下载接口不检查资产状态**，理论上仍可下载配置（连不上）。管理端停用确认文案声称"配置下载将被拒绝"，与实现存在差距。如需彻底收口应使用**吊销**或**删除**；该差距待后续统一修复。
2. **预留状态**：资产状态 `expiring`、版本状态 `failed` 已定义但当前无写入路径，属于预留。
3. **重签旧版本不吊销**：重签成功只切换 `current_cn`，旧版本记录保持 `valid` 且不进 CRL；安全性依赖"用户名 + 密码 + CN 精确匹配"的认证模型。若未来接入基于 CRL 的其它校验，需补"重签时吊销旧 CN"步骤。
4. **软删除与永久删除是两档**：回收站中的记录状态为 `disabled`（`deleted_at` 非空）；只有永久清除才写 `state='deleted'` 并清空敏感字段。
5. **吊销的过渡态**：版本 `revoking` 期间凭据与下载已被关闭（入库时即生效），连接在 CRL 发布前仍可能建立，属设计内行为；门户展示推导将 `revoking` 映射为"签发失败"文案（粗粒度兜底）。
6. **到期不吊销**：普通到期只把版本置 `expired`（worker 路径不改 `config_ready`），连接因证书过期被服务器拒绝；账号到期路径会额外 `config_ready=false` 并吊销 + 发 CRL。

## 9. 相关代码索引

| 主题 | 位置 |
|---|---|
| 状态枚举定义 | `internal/domain/model.go`（`CertificateAssetState`、`CertificateState`） |
| 展示状态推导 | `internal/store/portal_status.go`（`DeriveCertificateAssetCertStatus`、`PortalRequestDisplayState`） |
| 资产状态写入 | `internal/store/store.go`（`SetCertificateAssetState`、`SetCertificateAssetStateForUser`）、`internal/store/lifecycle.go`（`MarkCertificateRevoked`、`BeginCertificateAssetDeletion`、`SoftDeleteCertificateAsset`、`AppendRenewedCertificate`、`CompleteCertificateRotation`、`MarkCertificateExpired`、`MarkCertificateExpiring`、`ExpireCertificateForCN`） |
| 签发编排 | `internal/operations/issue.go`（`Execute`、`run`、`enableDownload`、`rollback`） |
| 吊销/删除/停用任务 | `internal/operations/lifecycle.go`（`revoke`、`renew`、`rotate`、`deleteCertificateAsset`、`disableUser`） |
| 到期 worker | `internal/operations/expiry.go`（`RunOnce`、`expireAccount`） |
| 申请审批与拒绝 | `internal/store/portal.go`（`UpdateCertificateRequestReview`）、`internal/httpapi/endpoints_backup.go`（`certificateRequestAction`） |
| 下载/连接门禁 | `internal/httpapi/endpoints.go`（`downloadableCertificateAsset`）、`internal/auth/vpn_credentials.go`（`VerifyVpnAuth`） |
| 前端状态文案 | `frontend/src/ds/status.tsx`（`certStatusMeta`）、`frontend/src/portal/pages/CertificateAssets.tsx`、`frontend/src/admin/Inventory.tsx` |
