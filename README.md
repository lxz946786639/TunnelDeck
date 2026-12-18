# TunnelDeck · OpenVPN 管理控制台

> **文档状态：目标设计与改造基线。** 本 README 根据 [`docs/TunnelDeck-OpenVPN管理控制台功能设计.md`](docs/TunnelDeck-OpenVPN管理控制台功能设计.md) 更新，描述 TunnelDeck 的目标能力、当前源码状态、部署基线和实施顺序。设计文档中的规划能力不等于当前代码已经实现；任何生产变更均以隔离环境验证和专项审批为前提。

| 项目 | 内容 |
|---|---|
| 产品名称 | TunnelDeck · OpenVPN 管理控制台 |
| 目标仓库名 | `tunneldeck-console`（当前仓库名与 Go module 仍为 `ovpn-admin`） |
| 设计代码基线 | `84a48ca324b6b882e58781bfbf8f948973915d37` |
| 目标部署 | `172.16.30.227`，Linux + Docker Compose，单实例 |
| 组件基线 | Go、OpenVPN Community 2.7.10、Easy-RSA 3.2.5、独立 PostgreSQL；实际运行版本须在实施前重新核验 |
| 身份体系 | TunnelDeck 独立本地账号，角色为管理员/普通用户；不接入公司 OIDC/SSO |
| 设计日期 | 2026-12-18 |

---

## 1. 项目定位

当前项目源自 [`palark/ovpn-admin`](https://github.com/palark/ovpn-admin)，部署在单台 Linux 主机上，以 Go 后端、OpenVPN、Easy-RSA/PKI 和 CCD 文件管理 VPN 客户端。TunnelDeck 是在该基础上演进的内部 VPN 管理控制台，目标是把“以 Easy-RSA CN 为中心的文件操作工具”改造为“以本地账号、设备、证书和不可变策略版本为中心的管理系统”。

目标包括：

1. 管理员管理本地账号、用户设备、独立设备、证书、固定 IP、路由/DNS、网络转发和服务配置。
2. 普通用户仅能查看自己的 VPN 状态、设备、连接历史与流量，并下载本人有效设备的 `.ovpn` 配置。
3. 管理 API、PKI/网络高权限操作、OpenVPN management 访问相互隔离。
4. 连接、流量、证书生命周期、配置变更和敏感下载均可追溯、可对账、可恢复。
5. 在单实例 Go + PostgreSQL + Docker Compose 架构内实现，不引入消息队列、微服务或集群。

**本期明确不做：** OIDC/SSO、MFA、API Token、自助注册、用户组/部门/ACL、多节点/HA、Kubernetes、邮件/Webhook 通知、复杂 QoS、任意命令或任意 OpenVPN 指令输入框。

---

## 2. 当前状态与目标状态

### 2.1 当前源码和工作树

设计审查基于提交 `84a48ca...`。当前工作树已经包含未完成的重构内容，不能把目录中的代码直接等同于 TunnelDeck 的已完成实现。

| 领域 | 当前可确认状态 | 目标状态 |
|---|---|---|
| Go 后端 | 保留 ovpn-admin 的静态文件路由和 `/api/...` handler；没有统一登录、会话、角色或服务端授权中间件 | 新增 `/api/v1`、服务端授权、CSRF、安全 Cookie、统一错误/分页/request ID 和默认拒绝策略；旧路由逐条迁移或封闭 |
| 用户/证书 | 主要以 Easy-RSA CN 和 `index.txt` 为对象；提供创建、轮换、撤销/恢复、删除等流程 | 本地 `user_id` 是登录和授权主键；设备、证书、CN、serial、路由策略版本分离 |
| 在线状态 | 轮询 OpenVPN management `status 1`，约每 28 秒更新内存状态并暴露 Prometheus gauge | 独立代理采集快照、连接事件和流量样本；持久化 session、统计和采集可信度 |
| 断开连接 | `userDisconnectHandler` 目前只回显用户名；旧 kill 路径通过 CN 执行命令 | 按 session 重新核验 CID/epoch 后断开，并在目标 OpenVPN 2.7.10 上验证 |
| CCD/IP | 按 CN 读写固定地址，尝试做简单冲突检查 | 数据库分配 + 唯一约束 + 行锁；代理原子写 CCD 并回读；版本化路由/DNS 策略 |
| 外部命令 | `runBash` 经 `bash -c` 执行，部分调用错误检查不一致 | 独立高权限代理仅接受固定 RPC 和结构化参数；禁止任意 Shell、路径、CN、CID 或防火墙规则 |
| 持久化 | 未集成 PostgreSQL 业务模型或可恢复任务系统 | PostgreSQL + migration + operation 表 + 同进程 worker |
| 前端 | `frontend_bak/` 是原 ovpn-admin 前端代码；`frontend/` 是使用 Figma 根据[功能设计文档](docs/TunnelDeck-OpenVPN管理控制台功能设计.md)重构的前端代码，当前为 React 19 + TypeScript + Vite 原型，使用本地模拟数据、sessionStorage 和服务端状态占位，包含登录、改密、管理工作区和“我的 VPN”门户页面 | 设计文档建议 Vue 3 + TypeScript + Vite + Vue Router + Pinia；实际技术栈、Node LTS 和依赖版本必须在阶段 0 锁定并完成前后端接线 |

> **构建提示：** 当前 `main.go` 通过 `//go:embed frontend/static` 嵌入静态资源，但工作树中尚无 `frontend/static` 或构建后的 `frontend/dist`；`build.sh` 和 `Dockerfile.ovpn-admin` 仍沿用旧版 npm/packr2/Node 16 构建链。`frontend/` 原型使用 pnpm、Node 22 以及 `.figma` 插件配置。旧构建命令不能视为当前可运行入口，实施时需先统一前端产物目录、依赖管理器和 Docker 构建阶段。

### 2.2 当前部署基线

以下为部署记录中 **2026-12-17** 的状态，不是本 README 重新实测的生产结果。详细记录见 [`Z:\LinXiuzi\HomeServer\GX3S\openvpn\README.md`](Z:\LinXiuzi\HomeServer\GX3S\openvpn\README.md)。

| 项目 | 部署记录 |
|---|---|
| Compose 项目/目录 | `ovp`，`/opt/docker-data/ovp` |
| OpenVPN | `TCP/1194`，网段 `10.8.0.0/24`，容器共享网络命名空间 |
| 管理台 | 宿主机 `18080`，容器进程原监听 `8080` |
| PKI / CCD | `/opt/docker-data/ovp/easyrsa`、`/opt/docker-data/ovp/ccd` |
| 加密/认证 | `tls-auth`、`AES-128-CBC`，当前未启用额外用户名密码认证 |
| 管理接口 | `127.0.0.1:8989`，不应映射到公网 |
| 旧服务 | 原 systemd OpenVPN 已停止并禁用 |
| 管理台认证 | 当前 UI 没有统一认证，`18080` 监听所有地址，仅允许受控内网访问 |
| 旧客户端资产 | 旧 PKI、旧 `.ovpn` 和固定 IP 不作为新平台资产迁移；只做只读盘点和废止清单 |

仓库示例 `docker-compose.yaml` 使用 `192.168.100.0/24`、`7777`、`8080` 等默认值，与现场部署不同。**示例 Compose 默认值不是生产实况。** 实施前必须核验生效 Compose、容器参数、端口绑定、PKI/CCD、客户端实收路由/DNS 和 NAT 规则。

---

## 3. 目标功能架构

### 3.1 管理员工作区

| 菜单 | 主要内容 |
|---|---|
| 工作台 | OpenVPN/代理/数据库健康与数据新鲜度、在线设备与人数、流量趋势、证书到期、告警和失败任务 |
| 用户管理 | 本地账号、角色、有效期、临时账号、启停、密码重置、CSV 批量导入、备注和设备概览 |
| 设备与证书 | 用户设备及独立设备、证书生命周期、路由/DNS 策略、固定 IP、连接概况和配置下载资格 |
| VPN 连接 | 实时会话、历史会话、断开指定设备、用户/设备/时间维度统计和排行 |
| 网络管理 | 地址池、IP 分配与冲突、全局默认路由/DNS、网段与 DNS 白名单、设备策略预览、受管 NAT 预览和应用 |
| 服务配置 | 结构化参数、模板、版本与 diff、预检、应用、回滚、重载/重启 |
| 告警中心 | 规则启停、告警等级、历史、确认、解决说明和处理状态 |
| 运维管理 | 服务/代理健康、受限日志、操作任务、备份/校验/恢复和预定义诊断 |
| 系统管理 | 管理账号、全局策略、客户端安装包/外部链接和操作审计 |

### 3.2 普通用户“我的 VPN”门户

普通用户只能看到自己的数据：

- 个人 VPN 状态、设备列表和本人连接历史；
- 本人流量统计、证书有效期和设备改名；
- 本人有效设备的配置下载；
- 管理员已发布的客户端安装包或 HTTPS 外部链接；
- 新增设备和证书重签申请、教程与 FAQ。

普通用户不能查看其他用户资料、独立设备、管理菜单、服务日志、策略或运维操作，不能自行签发、续期、吊销证书，也不能读取或修改 IP、NAT、CCD 和服务配置。

---

## 4. 账号、设备与证书模型

### 4.1 账号与权限

- 管理账号独立于 OpenVPN 客户端证书；客户端 CN 不作为登录名或用户主键。
- 禁止公开注册。首个管理员为 `admin`，初始密码为 `admin123456`，首次登录必须立即修改。该默认值只用于受控内网首次部署引导，不得写入镜像、源码或日志；初始凭据交付和应急恢复责任人须在实施前确定。
- 角色只有 `admin` 和 `user`。不提供用户组、部门、项目组或复杂访问策略。
- 普通账号默认长期有效；临时账号默认有效 7 天。支持有效期、启停/恢复、密码重置、本人改密和 CSV 导入预览。
- 最小密码长度 6 位，密码哈希建议使用 Argon2id；登录失败采用统一响应、限速、递增退避和短期锁定，具体阈值待确认。
- 使用 PostgreSQL 存储服务端会话，Cookie 设置 `Secure`、`HttpOnly`、`SameSite`，登录时轮换会话 ID，写请求校验 CSRF；停用、到期或改密后撤销会话。
- 不得停用、降权或删除最后一个管理员。

| 能力 | 管理员 | 普通用户 |
|---|---|---|
| 本地账号管理 | 创建、修改、授权、期限、启停、重置、导入 | 查看本人资料并修改本人密码 |
| 设备与证书 | 管理全部设备；签发用户设备或独立设备；设置路由策略 | 查看本人设备、改名、提交申请 |
| 在线/历史连接与统计 | 全局查询、断开指定会话 | 仅本人查询 |
| 配置下载/客户端安装包 | 受审计下载任一有效设备配置；管理安装包发布 | 仅本人有效设备和已发布客户端来源 |
| 服务、网络、NAT、日志、重启、备份 | 管理并审计 | 否 |
| 告警、任务、审计 | 管理查询和处理 | 仅查看本人申请状态 |

### 4.2 设备和独立设备

- 管理员创建设备时 `user_id` 可空。指定用户则为用户设备，留空则为独立设备。
- 每个用户最多 3 台归属设备；独立设备不占额度，也不出现在普通用户门户。
- 独立设备由管理员签发、变更策略、吊销和下载配置；普通用户不能通过请求参数访问、认领或修改无主设备。
- 用户停用/到期只断开并吊销其归属设备证书，独立设备不受影响；恢复用户时仅对其仍归属的设备重新签发并沿用当前策略。
- 设备删除是可审计的逻辑删除，证书 serial、会话和审计记录保留。

### 4.3 证书生命周期

| 操作 | 目标行为 |
|---|---|
| 签发 | 选择已有设备、新建用户设备或新建独立设备 → 选择继承默认、全流量或指定网段及 DNS 策略 → 预览有效 CCD/NAT 风险 → 签发并核验 serial、fingerprint、有效期和 PKI index → 原子写 CCD 并回读 → 提供授权下载 |
| 续期 | Easy-RSA `renew` 保留原私钥，不等于密钥轮换；同 CN 默认沿用当前策略；旧 serial 的吊销是独立步骤 |
| 密钥轮换 | 新密钥、新 CN 和 serial；迁移固定 IP 与当前策略，完成切换窗口验证后吊销旧凭据 |
| 策略变更 | 创建新的不可变策略版本，备份旧 CCD、原子替换目标 CN、回读并标记“已应用，重连后生效”；不伪称既有连接热更新 |
| 吊销 | 按具体 serial/CN 吊销，生成并验证 CRL，原子发布，断开关联会话，禁止配置下载，核验后清理无有效证书的 CCD |
| 批量签发/吊销 | 预览和校验清单，拆成逐对象任务并保留成功/失败结果；不把部分成功报告为全部成功 |
| 到期提醒 | 按 `not_after` 生成告警，采用 30/14/7/1 天梯度；过期证书不提供下载 |

CA 私钥和客户端私钥只保存在受限 PKI 存储，不进入 PostgreSQL、日志、审计或浏览器缓存。Easy-RSA 是命令行 PKI 工具，适配层必须通过固定动作、CA 互斥、幂等键和 operation checkpoint 处理跨文件失败，禁止手改 `index.txt` 或移动私钥实现续期。若证书已签发但 CCD 写入/回读失败，配置下载保持禁用，先补偿或吊销后转人工。

---

## 5. 路由、地址池与网络配置

### 5.1 路由策略

- 证书签发时选择 `full_tunnel`、`split_tunnel` 或继承服务端默认。继承只在签发时物化当时的默认策略，不随后续默认配置动态改变。
- 全流量模式生成规范化 IPv4 `redirect-gateway def1`；`bypass-dhcp` 是受控布尔项。首期不宣称 IPv6 已强制走隧道。
- 指定网段模式只推送经白名单验证的 `route_cidrs`，拒绝 `0.0.0.0/0`、组播/保留地址、VPN 网段冲突和未批准 DNS。
- 所有策略保存为不可变 `routing_policy_revisions`。API 和 UI 不接受原始 CCD/OpenVPN 指令、任意网关、metric 或脚本。
- 服务端基础配置必须移除会与单设备策略冲突的无条件全局 `redirect-gateway`、业务路由或 DNS 推送；相关 CCD `push` 行为须在 OpenVPN 2.7.10 和目标客户端上实测后才开放多策略 UI。
- 修改全局默认值只影响之后的签发。批量迁移已有设备必须作为独立操作展示逐设备 diff 和重连影响。

### 5.2 地址池与固定 IP

新平台重新初始化地址池和固定 IP，旧 `.2`–`.9` CCD 只用于只读盘点和废止清单。静态分配需要：

- 数据库唯一约束、行锁和保留地址检查；
- 临时文件写入、权限校验、原子替换和代理回读；
- 失败时恢复旧 CCD 和分配记录；
- 保留历史分配行，不随证书吊销释放审计证据。

### 5.3 NAT、转发与服务配置

- NAT 管理范围仅限已确认的 VPN 容器命名空间内、由本系统创建的专属链。
- 路由推送不等于流量放行；签发/策略预览必须核对目标网段是否被已启用的转发/NAT 覆盖。
- 应用 NAT 前检查内核转发、iptables/nftables backend、接口和链归属；失败时恢复自有链旧规则，绝不清空或改写 Docker/宿主机其他链。
- OpenVPN 服务配置只接受字段白名单内的协议、端口、VPN CIDR、加密套件、Keepalive、日志级别等子集；保存版本、diff、操作者和回滚指针。
- 变更端口、协议或网段可能同时涉及 OpenVPN、Compose 和客户端模板；不能只改容器内文件后报告成功。

---

## 6. 目标技术架构

```text
浏览器（HTTPS）
    │
    ▼
Go 管理 API  /api/v1
    │  服务端授权 / 审计 / operation worker
    ├──────────────► PostgreSQL（用户、设备、证书、策略、会话、任务、告警）
    │
    │ 受限 RPC（固定操作枚举）
    ▼
VPN 控制代理（高权限边界）
    ├── OpenVPN management（唯一客户端）
    ├── Easy-RSA / PKI / CCD
    └── 受管网络配置与只读诊断
```

关键边界：

- 管理 API 不挂载 CA 私钥写权限，不访问 Docker socket；代理独占 management 连接并只提供固定操作。
- 代理 RPC 示例：`ReadHealth`、`ReadStatus`、`IssueCertificate`、`RenewCertificate`、`RevokeCertificate`、`WriteCcd`、`DisconnectSession`、`ApplyConfigRevision`、`RunPredefinedDiagnostic` 等。
- 外部调用使用固定程序绝对路径、参数数组、允许路径、超时、互斥和退出码校验；不执行 `bash -c`。
- API 默认拒绝；普通用户按会话 `user_id` 校验对象归属，`user_id IS NULL` 的独立设备仅管理员可访问。
- `.ovpn` 下载响应设置 `Cache-Control: no-store`，只记录下载元数据，不记录配置内容。
- 数据库不可用时拒绝证书/网络/配置写操作；代理不可用时在线状态标记为未知，不能拿旧快照冒充在线。
- Prometheus 指标仅供受控监控网络访问，不包含高基数个人身份数据。

### 核心数据域

| 数据域 | 内容 |
|---|---|
| 账号与设备 | `users`、`devices`、设备归属、有效期、状态和额度 |
| 证书与策略 | 证书 serial/fingerprint/生命周期、`routing_policy_revisions`、CRL 发布核验 |
| 地址与连接 | `address_pools`、`ip_allocations`、`vpn_sessions`、`connection_events`、`traffic_samples` |
| 申请与发布 | `device_requests`、`client_packages`、`client_package_events` |
| 配置与运维 | 服务/网络配置版本、`operations`/`operation_steps`、告警、审计、备份记录 |

多步骤操作以 operation 状态机表达真实结果。数据库事务不能与 Easy-RSA、文件系统或防火墙构成分布式事务；每一步必须有 checkpoint、互斥、组件回读、补偿和人工恢复状态。业务页面必须区分“期望状态”和“实际状态”。

---

## 7. 仓库结构

```text
.
├── docs/                       # TunnelDeck 功能设计 v2（目标基线）
├── frontend/                   # Figma 按功能设计重构的 React + TypeScript + Vite 前端代码（原型）
│   ├── src/admin/              # 管理员工作区页面
│   ├── src/auth/               # 登录与首次改密页面
│   ├── src/portal/             # “我的 VPN”门户
│   └── src/state/              # 原型状态与模拟数据
├── frontend_bak/               # 原 ovpn-admin 前端代码备份
├── main.go                     # 当前 Go HTTP 入口（旧 ovpn-admin 路由）
├── helpers.go / certificates.go# 命令、文件与证书处理
├── setup/ templates/           # OpenVPN 启动配置和模板
├── docker-compose.yaml         # 仓库示例 Compose，不是生产生效配置
├── Dockerfile.*                # 当前镜像构建定义，待与新前端管线对齐
└── charts/ dashboard/          # 上游遗留内容，不属于本期目标
```

`frontend_bak/` 保存原 ovpn-admin 前端代码；`frontend/` 是使用 Figma 根据[功能设计文档](docs/TunnelDeck-OpenVPN管理控制台功能设计.md)重构的前端代码。当前 `frontend/` 原型仅用于确认交互、角色边界和页面结构；其本地模拟登录、sessionStorage 会话和浏览器内数据层不能作为生产鉴权或持久化实现，也不代表目标技术栈已经锁定。

---

## 8. 部署与运行约束

### 8.1 当前部署运维入口

在部署主机上，现有 ovpn-admin 栈可使用以下命令观察，不代表 TunnelDeck 已完成：

```bash
cd /opt/docker-data/ovp
docker compose -p ovp ps
docker logs --tail 200 ovp-openvpn-1
docker logs --tail 200 ovp-ovpn-admin-1
ss -lntp | grep -E ':1194|:18080'
```

启动/停止当前栈：

```bash
docker compose -p ovp up -d
docker compose -p ovp down
```

> 当前管理台没有认证。在完成服务端鉴权、封闭旧路由并限制入口之前，不开放普通用户门户，不得把 `18080` 暴露到公网。

### 8.2 实施前必须核验

1. 生效 Compose 展开值、监听绑定、容器权限、挂载和端口占用。
2. OpenVPN 2.7.10 与 Easy-RSA 3.2.5 的真实镜像版本。
3. management `status` 输出、CID、字节字段、断开命令、连接钩子和单客户端约束。
4. 现有全局 `push` 是否与按设备路由/DNS 策略冲突。
5. 目标客户端上的 IPv4 路由、DNS 和 IPv6 行为。
6. NAT/iptables/nftables 后端和 Docker 自有链的当前状态。
7. 旧 PKI、CCD 和未归属对象的只读清单；不得自动导入为有效资产。

---

## 9. 实施顺序

| 阶段 | 范围 | 退出条件 |
|---|---|---|
| 阶段 0：基线确认 | 只读核验部署；在副本验证 Easy-RSA 签发/续期/轮换/吊销/CRL；验证 OpenVPN management、CID 断开、钩子、CCD 按 CN 推送路由/DNS 和客户端实收；设计 staging 与回滚点 | 形成实态差异表，无生产写操作；所有阻断项有结论 |
| P0-A：身份和数据底座 | 新 API 路由封闭、本地登录、角色与账号生命周期、PostgreSQL schema/migration、会话、审计、代理协议和 operation worker | 未登录/越权请求被拒绝；重启后数据和任务可恢复 |
| P0-B：核心业务 | 新 PKI/CCD 初始化；用户多设备与独立设备；证书与策略版本；固定 IP、在线/历史连接、配置下载和用户门户 | 新证书/IP 映射正确；全流量/分流 CCD 与回读一致；旧资产未误导入；小范围试运行 |
| P0-C：基础运维 | 健康、受限日志、全局默认路由/DNS 与 NAT 覆盖、配置预检/版本/回滚、受控重启、备份与诊断 | 恢复演练和配置回滚达标；路由策略与全局配置不冲突 |
| P1：增强运营 | 速率与日周月聚合、排行、异常流量、站内告警、批量操作、模板和地址池使用率 | 统计精度、时区和保留策略通过验收 |
| P2：后续评估 | 邮件/Webhook、多节点/HA、复杂 QoS、外部身份认证 | 本期无实现承诺 |

推荐顺序：实态与兼容验证 → 身份授权和任务审计 → 旧资产只读盘点 → 新 PKI/设备/策略代理 → 连接采集和门户 → 受管网络与服务配置 → 告警统计 → 备份恢复演练和逐步开放。

---

## 10. 验收要求

1. 管理员能创建、导入、授权、设期限、启停、恢复和重置本地账号。
2. 每用户最多 3 台归属设备；独立设备不占额度、只由管理员管理；账号停用不连带处置独立设备。
3. 可直接签发独立设备证书；签发时可选择继承默认、全流量或指定网段并配置受控 DNS。
4. 续期、轮换、批量/单个吊销均与 PKI index、serial、CRL、在线状态和配置下载资格一致。
5. 路由策略可预览、预检、应用和回滚；全局配置不覆盖单设备策略；策略变更明确显示待重连。
6. 在线和历史页面区分实时快照、实测事件与对账推断，并展示来源、VPN IP、时长、字节量和最后采集时间。
7. 用户门户只能读取本人归属数据，仅本人有效设备可下载配置，不能访问独立设备或管理 API。
8. 固定 IP 唯一、无越界/冲突；数据库、CCD、策略版本和 PKI 回读一致。
9. 服务与网络配置只接受白名单字段；应用失败可恢复；NAT 只改应用自有链。
10. 日志、重启、任务、告警、备份/恢复和诊断按角色限制；诊断仅提供预定义检查。
11. 敏感写操作和配置下载均记录 actor、时间、目标、request ID 和结果；异常不报告假成功。
12. 日志、审计和浏览器存储中无明文密码、私钥、完整 `.ovpn` 或 session cookie。

所有集成验收优先在隔离的 staging Compose、独立 PostgreSQL 和测试 PKI 副本完成。设计文档和本 README 本身不构成生产变更授权。

---

## 11. 参考文档

- [TunnelDeck 功能设计 v2](docs/TunnelDeck-OpenVPN管理控制台功能设计.md) — 功能范围、数据边界、安全要求、优先级和验收标准的维护基线。
- [当前部署说明](Z:\LinXiuzi\HomeServer\GX3S\openvpn\README.md) — `172.16.30.227` 在 2026-12-17 的部署盘点，不是实时状态。
- [OpenVPN Community 2.7 手册](https://openvpn.net/community-docs/community-articles/openvpn-2-7-manual/)
- [OpenVPN management interface](https://openvpn.net/community-docs/management-interface/)
- [Easy-RSA 3.2.5 Renew and Revoke](https://github.com/OpenVPN/easy-rsa/blob/v3.2.5/doc/EasyRSA-Renew-and-Revoke.md)

## 上游致谢

`ovpn-admin` 最初由 [Flant](https://github.com/flant/) 创建并在内部使用，2021 年公开，2024 年移交 [Palark](https://github.com/palark/) 维护。TunnelDeck 保留其 Go、OpenVPN、Easy-RSA 和 Docker Compose 技术路线，但产品模型、权限边界和运维要求已按本设计重新定义。
