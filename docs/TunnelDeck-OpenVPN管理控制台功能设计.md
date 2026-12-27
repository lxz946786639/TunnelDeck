# TunnelDeck · OpenVPN 管理控制台功能设计 v2

> 本文是产品范围和设计基线，不保证每条规划与当前源码一致；不要据此推断功能已交付。当前实现、配置、证书生命周期和验证命令以 [`README.md`](../README.md) 与 [`TunnelDeck-全栈实施运行手册.md`](TunnelDeck-全栈实施运行手册.md) 为准；临时证书免审批快捷申请（迁移 031）的业务规则以第 8、11、12、16 章补充的具体实现说明为准。`172.16.30.227` 自 2026-12-28 起为生产级真实试运行环境。

| 项目 | 内容 |
|---|---|
| 产品名称 | TunnelDeck |
| 产品全称 | TunnelDeck OpenVPN 管理控制台 |
| 页面标题 | TunnelDeck · OpenVPN 管理控制台 |
| 包名/仓库名 | `tunneldeck-console` |
| 文档状态 | 设计评估与实施基线，待部署兼容验证 |
| 日期 | 2026-12-18 |
| 目标部署 | 172.16.30.227，Linux + Docker Compose，单实例 |
| 代码基线 | `84a48ca324b6b882e58781bfbf8f948973915d37`；仓库 `README.md`、`main.go` 有未提交修改，文档只读评估并保留 |
| 组件基线 | Go、OpenVPN Community 2.7.10、Easy-RSA 3.2.5、独立 PostgreSQL；实际运行值以变更前核实为准 |
| 身份体系 | TunnelDeck 独立本地账号；管理员、普通用户；不接入公司 OIDC/SSO |

## 1. 项目定位与设计目标

把当前的单机部署，逐步演进为仅供公司内部使用的 TunnelDeck OpenVPN 管理控制台。目标是让管理员能管理本地账号、证书、固定 IP、服务配置和受管网络规则；让用户只看见和下载自己的有效 VPN 证书配置；并能追溯连接、流量、变更和故障。

证书签发以证书为对象，证书既可以归属本地用户，也可以是仅由管理员维护的独立证书。管理员签发证书时可选择继承服务端默认、转发全部 IPv4 流量或仅转发指定网段，并可设置受控 DNS 覆盖；无需先创建或绑定管理台用户。

延续 Go 后端、Docker Compose、单台 Linux 主机和 Easy-RSA/PKI 技术路线；按已确认策略，新平台初始化独立的新 PKI，不迁移现有客户端证书和固定 IP。前端建议使用 Vue 3、TypeScript、Vite、Vue Router 和 Pinia，锁定受支持的 Node.js LTS 与依赖版本。前端支持深色/浅色主题切换，默认跟随设备系统主题，用户可在右上角切换；所有颜色通过设计令牌（CSS 变量）统一管理，确保组件在两种主题下一致适配。管理 API 使用独立 PostgreSQL 持久化业务数据；同一 Go 单体进程内可运行轮询器和操作 worker，不增加消息队列、服务拆分或集群。独立 VPN 控制代理是高权限边界，管理 API 通过受限 RPC 调用它；代理只提供固定操作，不接受任意 Shell、OpenVPN 指令、文件路径或防火墙规则。

TunnelDeck 本地账号与 OpenVPN 客户端证书是两套凭据。客户端 CN 不作为管理台登录名或用户主键。CA 私钥和客户端私钥留在受限 PKI 存储，不存入 PostgreSQL；`.ovpn` 是敏感凭据，按证书授权下载。

本次交付是设计文档，不连接或变更生产服务器、生产 PKI、配置、防火墙、容器或服务。部署说明中的服务器状态是 2026-12-17 的记录，不视为本次重新实测。

## 2. 审查结论与原设计问题

整体路线可行，原设计覆盖了本地登录、代理隔离、持久化连接历史、固定 IP、配置版本、NAT、备份和权限边界。本版本保留该路线，重点修正模型职责、版本与实际部署基线的混用，以及 OpenVPN/Easy-RSA 的实现边界。

### 2.1 源码能力和边界

本次对 Go 路由、用户与证书处理、management 状态解析、CCD、Shell helper、OpenVPN 配置和启动脚本、Compose、Dockerfile、前端入口及原设计进行了检查。以下是仓库源码事实，不等同于 172.16.30.227 当前运行态：

| 领域 | 当前代码可确认的事实 | 设计含义 |
|---|---|---|
| Web/API | Go 单体注册静态文件和多条 HTTP handler；源码路由没有统一登录、会话或角色中间件 | 登录、服务端授权、CSRF、安全 cookie 和统一 API 必须新建；旧路由逐条迁移或封闭 |
| 用户/证书 | 主要以 Easy-RSA CN / `index.txt` 为对象；有创建、轮换、撤销/恢复、删除等流程 | 不是企业本地账号体系，也没有多证书归属模型；按用户、证书、证书拆分 |
| 外部命令 | `runBash` 经 `bash -c` 运行命令；操作结果检查不一致，若干函数会忽略错误 | 新代理用固定可执行文件和参数数组、允许路径、退出码校验及结构化结果 |
| 在线状态 | TCP management 轮询 `status 1`，解析 CN、来源/虚拟 IP、连接时间、累计收发字节；源码约每 28 秒更新内存状态并暴露 Prometheus gauge | 当前只有在线快照/累计计数类指标，没有持久会话历史、速率、日周月统计或可靠事件账本 |
| 断开连接 | `userDisconnectHandler` 目前只回显用户名；旧 mgmt kill 通过 CN 发 `kill` 命令 | 断开功能尚未实现；目标是先按会话重新核验后用支持的连接标识断开，须在 2.7.10 验证 |
| CCD/IP | 按 CN 文件读写固定地址和静态路由，并尝试冲突校验；尚无全流量/指定网段策略、不可变路由版本及独立证书模型 | 增加数据库分配与路由策略版本、唯一约束、并发互斥、原子文件写入及回滚 |
| 网络/服务 | `configure.sh` 启动时配置 MASQUERADE；OpenVPN 参数分布在模板和命令行 | 当前没有管理 UI 端的结构化服务配置版本、受控应用和回滚 |
| 前端 | Vue 2.6、Bootstrap-Vue 2；Dockerfile 使用 Node 16 构建 | 新管理界面应迁移到当前受支持的 Vue 主版本及 Node.js LTS，具体版本在实施时锁定 |
| 数据库/任务 | 源码未集成独立 PostgreSQL 业务模型或可恢复任务系统 | 新增 PostgreSQL、迁移管理、operation 表和同进程 worker；不引入消息队列 |

### 2.2 部署记录和代码配置的差异

原设计所引用的部署 README 记录：Compose 项目目录 `/opt/docker-data/ovp`，OpenVPN TCP/1194、网段 `10.8.0.0/24`，管理台宿主机 TCP/18080；Easy-RSA 3.2.5；管理接口 `127.0.0.1:8989`；容器共享 OpenVPN 网络命名空间并共同挂载 PKI/CCD；当前管理台没有认证，管理端口绑定所有地址。README 还记录 DNS `94.140.14.14` / `94.140.15.15` 和 `redirect-gateway def1 bypass-dhcp`。CCD 已记录 `10.8.0.2` 至 `.8`，旧 `.9` 映射未确认。原 systemd OpenVPN 服务已停用，旧服务使用不同的 PKI 和传输参数，旧 `.ovpn` 文件不能直接作为当前容器服务的配置来源。根据本次确认，现有客户端证书和固定 IP 不作为新平台资产保留；上线前只做只读盘点和废止清单，平台从新 PKI 和新地址分配开始。

仓库示例 Compose 和 `setup/openvpn.conf` 的默认网络、端口、认证、DNS 与部署 README 不一致：例如示例使用 `192.168.100.0/24`，配置模板包含 `1.1.1.1`，启动脚本将服务参数拼到命令行。不得把示例默认值当作生产实况；实施阶段 0 只读核验 Compose 生效配置、容器参数、有效配置、PKI/CCD、客户端收到的 DNS/路由和受管 NAT 规则。README 中的服务器状态未在本轮重新检查。

## 3. 保留、调整、删除、新增对照

| 原设计/现有路线 | 处理 | v2 决策与理由 |
|---|---|---|
| 单机 Compose、Go 后端、独立 PostgreSQL、Vue 前端重构 | 保留 | 作为目标部署和持久化架构 |
| 独立本地管理账号、管理员/普通用户 | 保留并细化 | 首个管理员受控引导；账号停用、恢复、有效期、临时账号、密码策略及会话撤销 |
| 独立 VPN 控制代理 | 保留并收紧 | 独占 OpenVPN management 客户端；最小文件/网络权限；固定 RPC；API 无 PKI 写挂载和 Docker socket |
| 按 CN 承载管理用户的做法 | 调整 | CN 归属证书；本地 `user_id` 是登录与授权主键 |
| 用户直接对应一张证书 | 调整 | 一个用户多证书；证书对应唯一活动 CN 和可追溯的多代证书记录 |
| 证书必须先绑定管理台用户 | 调整 | 证书是证书的归属对象，`certificates.user_id` 可空；管理员可直接签发独立证书，无需创建或绑定普通用户；独立证书只由管理员管理 |
| 所有客户端统一全局路由或手工维护 CCD | 调整 | 签发时按证书选择继承服务端默认、全流量转发或指定网段，并可覆盖受控 DNS；生成不可变策略版本并写入对应 CN 的 CCD；服务端基础配置不得无条件推送全隧道，避免全局推送干扰分流 |
| 当前状态轮询和 Prometheus 指标 | 保留并补充 | 作为实时观察与对账；增加连接事件、持久会话、流量采样及统计仓储 |
| 固定 IP 直接映射 CCD 文件 | 调整 | 管理 API 保存期望/IP 分配，代理原子写 CCD；数据库唯一约束和现场回读 |
| 续期、旋转、撤销、删除统称“用户操作” | 调整 | 分别定义证书续期、证书密钥轮换、证书停用、证书吊销和逻辑删除，操作到具体序列号 |
| 在原 UI 直接加权限 | 删除旧入口作为目标产品入口 | 旧 UI/API 当前未见统一鉴权；新路由封闭后再分批开放，不能只隐藏按钮 |
| 不确定的 OpenVPN 钩子、重载能力视为既有能力 | 删除该假设 | 钩子、管理协议字段、信号、重启/部署路径均列为 2.7.10 实测门槛 |
| 用户组/部门/项目、ACL、复杂访问策略 | 删除 | 本需求明确不引入组织层级和网络授权体系 |
| OIDC/SSO、MFA、API Token | 删除 | 采用本地用户名/密码和服务端会话；公开注册入口使用一次性图片验证码 |
| 多节点、Kubernetes、微服务、消息队列 | 删除 | 当前单实例；用 Go worker + PostgreSQL 操作表 |
| 邮件/Webhook 通知 | 延后 | 首期站内告警；外部投递需另行设计密钥、网络与失败语义 |
| 用户/证书/证书/连接模型，账号导入对账 | 新增/扩展 | 支撑所有权、自助下载、审计和统计；本次确认不迁移既有证书/IP，改为旧资产只读盘点及废止清单、新 PKI/地址初始化 |
| 统一告警、操作任务、失败补偿、备份恢复记录 | 新增 | 让故障可见、长操作可查询、状态可恢复 |
| 客户端安装包管理、用户申请新增/重签 | 新增 | 管理员可上传安装包或登记外部下载链接；证书申请进入管理员审核任务 |

## 4. 功能架构与菜单

### 4.1 管理员工作区

| 菜单 | 主要内容 |
|---|---|
| 工作台 | OpenVPN/代理/数据库状态及新鲜度、在线证书和人数、流量趋势、今日流量 Top 5 排行（用户/证书切换）、证书到期、未处理告警、异常任务、常用安全操作；告警与异常任务各显示最近更新的前 5 条，并通过“更多”进入对应业务列表，点击单条打开详情 |
| 用户管理 | 本地账号、角色、来源、认证状态、真实姓名、有效期、临时账号、启停、密码重置、批量导入、备注及证书概览；「账号列表 / 认证申请」两个 Tab 同时承载本地账号与实名认证审批（通过后转为已认证长期账号，拒绝后允许重新申请），原独立「用户认证」菜单已并入本页 |
| 证书管理 | 绑定用户的证书及独立证书、状态、系统信息、证书生命周期、证书 VPN 密码状态、路由策略、固定 IP、证书下载和连接概况；含签发申请 Tab，挂载时加载待审批数量并支持 `?request=<id>` 深链直达审批抽屉；右上角提供「临时证书配置」入口，弹窗维护开放网段、有效期（小时）和每用户同时拥有数量（默认 1） |
| VPN 连接 | 实时会话、历史会话、断开指定证书、用户/证书/时间流量统计和排行 |
| 服务配置 | 结构化参数、模板、配置版本/差异、预检、应用、回滚与重载/重启；版本历史中的草稿版本可删除（已应用版本作为回滚锚点保留） |
| 网络管理 | 地址池视图、IP 分配与冲突、全局默认路由/DNS 与网段白名单、证书生效策略预览、受管转发/NAT 预览和应用 |
| 客户端接入 | 生效接入地址（已保存地址，未保存时为运行时探测的宿主机主 IP + 默认端口 1195）、连通性测试（结果不落库）、可用性监控设置；`.ovpn` 按生效地址生成 |
| 通知中心 | 聚合待审批签发申请、实名认证申请、未处理告警及需人工关注任务；保留已处理历史，支持类型/状态筛选、分页、单条/全部已读、单条删除与清理已处理；到期历史按通知保留期自动清理 |
| 告警中心 | 告警等级、规则启停、历史、确认人/时间、解决说明和状态；侧栏 badge 仅统计未处理告警 |
| 运维管理 | 服务和代理健康、受限日志、操作任务、回收站、备份/校验/恢复、预定义诊断 |
| 系统管理 | 管理账号角色、账号操作、全局策略（可编辑并即时生效）、客户端安装包与外部链接、操作审计 |

菜单顺序与实际侧边栏一致：服务配置排在网络管理之前，符合先配置服务、再配置网络的流程。

用户界面为独立「我的 VPN」门户：个人 VPN 状态、证书和本人连接历史、流量、服务器可用性卡片（基于可用性监控统计，仅展示、不告警）、证书有效期、证书改名、有效配置下载、经管理员发布的客户端安装包/外部链接、增加证书/重签申请、教程与 FAQ。普通用户看不到其他人的资料、管理菜单、服务日志、策略与运维操作。管理员在系统管理中维护安装包版本、平台、SHA-256 校验摘要和发布状态；上传文件保存在受限应用数据卷，外部链接要求 HTTPS，上传/改链/发布均写审计，未发布内容用户不可见。

独立证书不出现在普通用户门户中，仅管理员可签发、查看、变更策略、吊销和下载其配置。用户管理和证书管理页右上角提供回收站快捷入口，统一进入运维管理内的回收站 Tab。普通用户门户提供快捷申请证书入口，可选择普通证书（提交待审申请）或临时证书（符合条件免审批自动签发）。

## 5. 账号和权限设计

管理账号独立于 OpenVPN 客户端证书和证书 VPN 密码。支持通过注册页自助注册；注册入口与注册接口由全局策略 `registration_enabled` 控制（默认关闭，管理员可在「系统管理 → 全局策略」开启；关闭时注册接口拒绝新注册），注册和登录均要求一次性图片验证码；新注册账号默认普通用户、来源为注册、临时账号且未认证。仅注册来源且仍为临时、未认证的账号可在门户提交真实姓名申请认证，管理员审批通过后转为已认证的长期账号并清除有效期，拒绝后允许修改姓名重新申请；管理员可维护真实姓名和认证状态，门户不能直接修改。首个管理员账号固定为 `admin`，默认初始密码为 `admin123456`，首次登录必须立即修改。该固定默认凭据风险较高，只能用于受限的首次部署引导；不得烘焙进镜像、写入源码或日志，管理入口须先限制在受控内网。部署凭据交付、遗失后的应急恢复责任人仍待确定。后续由管理员创建本地账号并设为管理员或普通用户。普通账号默认长期有效；临时账号默认有效 7 天。支持姓名/备注、启用/停用/恢复、开始/截止有效期、批量 CSV 导入（预览错误及重复项后确认导入）、密码重置和本人修改密码。批量导入只写账号资料，不通过 CSV 导入密码或私钥。每个用户最多 3 台归属该用户的 VPN 证书；不绑定用户的独立证书不占用户额度。账号过期或停用时拒绝新登录、撤销既有会话，并仅吊销其归属证书的有效证书与禁用凭据、断开相关 VPN；独立证书不随之处置。恢复账号时仅对其仍归属的证书重新签发证书并沿用当前路由策略。用户管理不包含用户组、部门或项目组。

门户登录密码采用经维护的密码哈希实现，例如 Argon2id，哈希带随机盐；最小长度按已确认策略设为 6 个字符，允许长口令和密码管理器。`admin123456` 是部署初始默认值，首次登录强制修改；任何密码重置也要求下次登录修改。登录失败采用统一错误响应、按账号和来源地址限速、递增退避及短期锁定，具体次数和时长待业务确认。不强制定期轮换，疑似泄露或管理员重置时立即更新；不记录明文密码。密码重置交付渠道、密码重用规则、最长会话期限和管理员应急恢复流程待定。停用或改密后撤销用户会话。不得停用/降权最后一个管理员。

证书 VPN 密码是每台证书独立的第二认证因素，与门户登录密码无关，也不写入 `.ovpn`。管理员签发时设置或自动生成，用户申请时设置或自动生成；所有证书必须通过证书加证书 VPN 用户名密码登录。初始密码用 `TUNNELDECK_VPN_CREDENTIAL_SECRET` 派生的 AES-GCM 密钥加密保存，未修改前管理员可查看；修改或重置后旧密文清空并标记 `changed`。明文密码不进入操作输入、审计、日志、普通接口响应和浏览器缓存。

采用 PostgreSQL 存储的服务端会话，浏览器使用 `Secure`、`HttpOnly`、`SameSite` Cookie；登录时轮换会话标识，写请求验证 CSRF，跨站策略限制来源；空闲和绝对期限均由服务端校验。普通用户每次请求按会话 `user_id` 加载数据范围，拒绝使用请求体中传入的其他 user ID/CN 进行越权。所有 API 默认拒绝；静态页面和指标路由也明确设置访问策略。门户密码哈希方案为设计建议，安全参数及依赖选型在实现时复核。

| 能力 | 管理员 | 普通用户 | 未登录 |
|---|---|---|---|
| 登录、登出 | 是 | 是 | 登录接口仅 |
| 工作台/服务健康 | 全局及诊断摘要 | VPN 可用性及个人状态 | 否 |
| 本地账号管理 | 查看、创建、修改、删除、启停、恢复、授权、期限、重置、导入 | 查看本人基本资料、改本人密码 | 否 |
| 证书及证书（含独立证书） | 管理全部证书，签发独立证书或用户证书，删除证书并设置路由策略 | 仅查看本人绑定证书；改证书名；提交申请 | 否 |
| 回收站 | 查看、恢复和永久删除已删除的用户与证书 | 否 | 否 |
| 证书 VPN 密码 | 查看未修改的初始密码、手动设置或自动生成新密码、解锁未初始化凭据 | 查看本人证书密码状态、修改本人证书 VPN 密码 | 否 |
| 在线与历史连接/统计 | 全局查询、断开指定会话 | 本人查询 | 否 |
| 配置下载/客户端安装包 | 受审计下载任一可正常连接使用的证书配置（有效/即将到期，且配置与凭据就绪）；上传安装包、管理外部链接及发布状态 | 仅本人可连接使用的证书配置及已发布客户端来源 | 否 |
| 服务、网络、NAT、日志、重启、备份 | 管理操作并审计 | 否 | 否 |
| 告警、任务、审计 | 管理查询和处理 | 本人申请状态 | 否 |
| 通知中心 | 查看和处理管理员聚合通知（申请/认证/告警/任务），保留并删除历史 | 否 | 否 |

用户自助新增证书或重签只创建申请。申请表包含密码方式、有效期、可选固定 VPN IP、访问网段、路由模式和 DNS；管理员审核可修改除密码配置外的全部字段，通过后运行同一签发任务。禁止普通用户调用签发、续期、吊销、IP、NAT、服务配置等管理 API。敏感管理员操作必须校验当前权限、记录审计、返回可追踪任务；服务控制和网络变更做影响预览与二次确认。

管理员可以直接为新建或已有证书签发证书并选择 `user_id` 为空（独立证书）或指定归属用户；不要求先存在普通用户。管理员签发时在提交前集中设置密码方式、有效期、固定 IP 和路由策略，全部成功后才开放下载。普通用户始终不能访问、下载或修改独立证书，也不能通过请求参数取得无主证书的所有权。
## 6. 用户、证书版本及 IP 数据模型

使用独立 PostgreSQL 数据库。实体 ID 采用稳定 UUID；时间统一存 UTC。切换时保留账号和业务历史，将旧签发版本全部吊销、关闭旧凭据并释放固定 IP；旧 CCD 全量清理。旧资产保持禁用/历史状态，管理员须按新证书流程重新签发并分配地址后才能恢复接入。稳定的 `certificates` 业务记录可归属用户，也可由管理员独立管理；每条 `certificate_versions` 对应实际 PKI 签发版本，保存历史 CN 和唯一 serial，因此续期和换钥均保留证书业务 ID 和完整签发历史。设备说明与平台仅用于资产备注，不约束使用位置或客户端。建议逻辑模型如下：

```mermaid
graph LR
  U[users] --> AS[auth_sessions]
  C[certificates] -.->|optional owner| U
  C --> CV[certificate_versions]
  C --> RP[routing_policy_revisions]
  CV --> RP
  C --> IP[ip_allocations]
  P[address_pools] --> IP
  C --> VS[vpn_sessions]
  VS --> CE[connection_events]
  VS --> TS[traffic_samples]
  U --> CR[certificate_requests]
  C --> VC[certificate_vpn_credentials]
  U --> OP[operations]
  OP --> OS[operation_steps]
  U --> NUS[notification_user_states]
  NUS --> N[notifications]
  U --> AUD[audit_events]
  U -.->|soft delete| TR[trash views]
  C -.->|soft delete| TR
  AR[alert_rules] --> A[alerts]
  U --> RP
  U --> SCR[server_config_revisions]
  U --> NCR[network_config_revisions]
  U --> BR[backup_records]
  U --> CP[client_packages]
  CP --> CPE[client_package_events]
  U --> CPE
```

图中只表达实体关系，字段、主键、外键、唯一约束和状态约束以本节后续表格为准。`certificates → routing_policy_revisions` 表示当前采用的不可变策略版本，`certificate_versions → routing_policy_revisions` 保存每次签发所用版本供追溯；同一证书可有多代策略和签发版本。

核心表和约束：

| 表 | 关键字段/约束 | 说明 |
|---|---|---|
| `users` | 规范化 username 唯一；role 仅 `admin/user`；state、valid_from/until、temporary、note、password_hash、must_change_password、failed_login_count、locked_until、created/updated；`deleted_at`、`deleted_state`、`purged_at` | 管理台登录主体；只存门户登录密码哈希，不存证书 VPN 凭据。`deleted_at` 非空表示进入回收站，`deleted_state` 保存删除前账号状态，`purged_at` 标记匿名化墓碑 |
| `auth_sessions` | user_id FK、随机 token 哈希唯一、created/idle_expires/absolute_expires/revoked、IP 摘要 | Cookie 原文不落库；用户禁用/改密时撤销 |
| `certificates` | user_id FK **可空**（NULL=管理员独立证书）、稳定业务 ID、当前 CN 唯一、name、platform、可选 device_description、note、state、active_routing_policy_revision_id FK、last_seen_at、created/disabled/deleted、purged_at | 用户可有多张证书；独立证书仅管理员管理且不占用户额度。设备说明只是备注，不限制证书使用位置。删除时设置 `deleted_at` 并进入回收站；永久删除后保留匿名化墓碑 |
| `certificate_versions` | certificate_id FK 非空、历史 CN、Easy-RSA serial 唯一、指纹、签发/生效/过期/吊销时间、状态、issued_policy_revision_id FK、operation_id、metadata | 每行对应一次实际 PKI 签发；续期和轮换追加版本、保留历史及稳定业务 ID，不保存私钥或完整配置 |
| `routing_policy_revisions` | 不可变版本 ID、schema_version、mode（`full_tunnel`/`split_tunnel`）、route_cidrs、dns_servers、source（`server_default`/`admin_custom`/`user_request`）、canonical digest、created_by/at | 每版完整记录有效路由/DNS；`full_tunnel` 不允许混入 split 网段，`split_tunnel` 保存经白名单校验的 CIDR；不保存任意 OpenVPN 指令 |
| `address_pools` | CIDR 唯一、VPN 服务端地址、动态分配范围、明确保留范围、状态和配置版本 | 单机首期通常一池，保留模型可支持后续地址规划变更 |
| `ip_allocations` | `inet` 地址、pool_id FK、certificate_id、dynamic/static、reserved/active/released、时间；活动地址部分唯一索引 | 地址必须在确认后的池范围，排除网络、服务端、保留地址；并发分配事务锁 |
| `vpn_sessions` | 证书 FK 可空（未映射 CN）、OpenVPN connection ID、来源 IP、VPN IP、开始/结束、最后采样时间、字节计数、结束原因、可信度 | session `(server_epoch, connection_id)` 唯一；覆盖服务重启时的 ID 重用 |
| `connection_events` | session FK 可空、event_id 唯一、事件类型、事件时间、来源、可信度、脱敏 payload | 钩子重试幂等；轮询对账的推断事件与实测事件区分 |
| `traffic_samples` | session_id、sampled_at、bytes_in/out、唯一 `(session_id,sampled_at)` | 可按月分区/保留策略实现；只保存统计所需字段 |
| `certificate_vpn_credentials` | certificate_id 唯一、vpn_username、password_hash、initial_password_encrypted、initial_password_source（`admin_manual`/`auto_generated`/`user_manual`）、password_status（`uninitialized`/`initial`/`changed`）、password_changed_at、enabled、must_reset、created/updated | 每张证书独立 VPN 用户名密码；初始密码用 AES-GCM 密文保存以便未修改前查看，明文不进入日志、审计、普通接口响应和 `.ovpn`；修改或重置后清空旧密文并标记 changed |
| `certificate_requests` | user_id 非空、可选 certificate_id、申请类型、理由、状态、审核者/时间、validity_days、fixed_ip、policy JSON、vpn_credential_mode（`manual`/`auto`）、vpn_password_encrypted、credential_delivery_encrypted、credential_delivery_ready | 普通用户新增/重签申请；审批前不创建新证书；审批通过后事务内创建稳定证书记录和签发任务；独立证书由管理员直接签发 |
| `client_packages` | 平台、版本、上传文件受限存储引用或 HTTPS URL、SHA-256、发布状态、创建者/时间 | 客户端安装包元数据；二进制文件不入数据库 |
| `client_package_events` | user_id、package_id、时间、来源、结果 | 记录用户获取安装包入口/下载结果，不记录文件内容 |
| `server_config_revisions` | 版本号唯一、结构化 JSON、前版、diff、预检/应用/回滚状态、操作者 | 不存私钥/秘密；敏感值脱敏或引用安全配置 |
| `network_config_revisions` | 地址池、全局默认路由策略、路由/DNS allowlist、转发/NAT 期望状态、版本、实测结果 | 保存全局默认和约束，不直接改写已有证书策略；期望状态与代理读回状态分开 |
| `operations` / `operation_steps` | 幂等键、类型、目标、状态、尝试次数、租约、deadline、step/checkpoint、错误码、操作者 | 单实例 worker 恢复；不在错误内容中放密钥/命令秘密 |
| `alert_rules` | 唯一 code、启用状态、阈值/窗口、级别、对象范围、规则版本、更新时间/操作者 | 首期规则限于预定义类型；阈值按字段约束，不能配置任意表达式 |
| `alerts` | rule_id FK、级别快照、指纹、首次/最近时间、计数、ack/resolve 人员和时间 | 同一故障指纹合并，保留历史与处理痕迹 |
| `audit_events` | 操作者、动作、目标、request_id、来源、结果、脱敏摘要、时间 | 管理操作追加写；按策略归档/保留 |
| `notifications` | notification_key 唯一、type、source_id、title、summary、severity、state、target_id、created_at、activity_at、resolved_at、updated_at | 全局业务事件快照；由 `certificate_requests` / `user_verification_requests` / `alerts` / `operations` 触发器维护，不依赖源数据外键；`resolved_at` 为空表示待处理，非空表示已处理历史 |
| `notification_user_states` | user_id + notification_id 主键、read_at、deleted_at | 按管理员保存已读与软删除状态；单条/批量删除只影响当前管理员，自动清理删除通知时级联删除这些状态 |
| `backup_records` | 组件、生成/校验/恢复时间、文件摘要、加密状态、结果、操作者 | 不存备份密钥；只记录受限文件引用和校验元数据 |

外键默认禁止级联物理删除用户/证书/证书历史；`019_recycle_bin.sql` 增加用户软删除与恢复字段、证书 `purged_at`，并为未完成永久删除的已删除对象建立部分索引。索引覆盖 username/state、证书 owner/state（`user_id IS NULL` 单独支持独立证书筛选）、证书版本/有效期/state、路由策略创建时间/摘要、池 subnet、活动 IP、会话证书与时间、活动告警、未完成任务和审计时间。日期/状态字段及策略模式加 CHECK 约束；跨文件生效状态以 operation 和代理读回为准。迁移脚本可重复检测版本，不自动吞掉异常。数据库权限按应用专用账号最小化。`TUNNELDECK_VPN_CREDENTIAL_SECRET` 用于初始密码、申请密码和一次性展示密文的 AES-GCM 加密，未配置时 API 启动失败。

路由策略版本的语义如下：

- **继承不是动态跟随：**“继承服务端默认”只在签发时把当时的默认模式、路由和 DNS 物化为新的不可变版本；随后修改服务端默认只影响后续签发，不静默改动已有证书，批量迁移须单独预览和应用。
- **默认值缓存即时刷新：**网络管理保存默认路由、DNS 和批准范围后，前端立即刷新全局配置缓存，策略抽屉据此解析继承默认值；保存成功前不把旧缓存当作“服务端默认值尚未配置”。
- **签发与现状分开：**证书记录签发时选择的策略，证书指向当前生效策略；管理员后续调整生成新版本。未签发证书可先冻结策略版本，apply 任务标记 `applied=false`、`deferred_until_issuance=true` 并成功返回，待证书签发时写 CCD 并标记版本已应用。续期同 CN 默认沿用证书当前版本；密钥轮换改 CN 时须迁移当前版本并核验新 CCD。
- **独立证书同一规则：**`user_id IS NULL` 不影响证书、路由、IP 和会话模型；只是归属、配额、门户可见性和下载授权不同。普通用户停用/到期仅处理 `user_id` 等于该用户的证书，独立证书不会被连带吊销。
- **范围限制：**首期全流量指 IPv4 默认路由；IPv6 不因 UI 选择“全流量”而被宣称已强制走隧道，须按 OpenVPN 2.7.10 和目标客户端实测结果另行提示、阻断或纳入后续版本。
- **可选绑定：**数据模型允许管理员将独立证书显式绑定给用户，但须校验用户状态、3 台额度、证书和路由有效性，并提示该用户将获得配置下载权；绑定/解绑属于 P1 审计操作，首期核心不提供普通用户自助绑定。
## 7. VPN 状态、连接历史和流量

### 7.1 采集路径和精度

1. **在线快照：**独立代理是 OpenVPN management 的唯一客户端，按可配置周期读取兼容 2.7.10 的状态表，生成当前 CID、CN、来源 IP、虚拟 IP、连接时间和累计收发字节快照。沿用当前约 28 秒轮询作为初始参考，阶段 0 压测后设定频率。采集失败时标记为未知及最后成功时间，不以旧数据冒充在线。
2. **连接事件：**优先在 OpenVPN `client-connect` / `client-disconnect` 钩子验证后向本机代理的受限、快速事件入口写入白名单字段。代理将事件写入有空间上限和重放游标的本地持久 spool，再异步写 PostgreSQL；不在钩子里访问数据库，不阻塞隧道建立/断开。spool 满、磁盘不可写或事件损坏时记录独立日志/指标并依靠快照对账，事件完整性降级为推断。钩子失败是否影响连接由 2.7.10 实测确定；若失败有影响，则改用 management 事件/快照对账。
3. **对账：**代理以状态快照校准 session 集合。钩子提供的 CN、来源地址、虚拟地址和时间等信息需与 management 快照关联；若同一证书可有并发/重连实例且钩子不提供可对应的 CID，关联可能有歧义。先验证目标配置的重复 CN 策略和事件字段；存在歧义时保留未归属事件或标记推断，不强行绑定。代理重启、钩子缺失或短会话也可能产生推断开始/结束时间；记录 `source` 和 `confidence`，不伪称精确事件。事件 ID 与状态差分具有幂等键。OpenVPN 状态可能按 CN 汇总或在连接参数变更，状态解析必须以该版实际输出列头为准。
4. **累计流量：**在线期间使用 management 状态快照的 OpenVPN 字节计数。区分客户端接收/发送与管理台“上传/下载”的定义（按 VPN 服务端视角统一换算并在 UI 标注）。session 开始时建基线；进程重启/计数归零形成新 epoch，避免负增量。
5. **速率：**仅由相邻有效样本字节差除以实际时间间隔计算；出现负差、过期采样、断线或换 epoch 时显示空/未知，不计算负速率。刷新周期与 UI 的实时含义一并披露。
6. **日/周/月、排行和均值：**以持久 session 与 `traffic_samples` 聚合；统一使用北京时间（`Asia/Shanghai`，UTC+08:00）自然日、周一开始的自然周和自然月边界，页面显示统计时区，跨夏令时按当地日历日而非固定 24 小时计算。窗口起点取该会话在起点前最近一条样本作为累计计数基线，仅计算窗口内的相邻样本增量，避免跨日会话把旧累计字节误计为新流量。趋势“今日”按北京时间小时分桶，“本周/本月”按北京时间自然日分桶并补齐无流量桶；横轴按北京时间显示。重复连接/重连在会话明细中分别保留；平均时长只对有可信开始和结束时间的样本计算。长时汇总可由 PostgreSQL 查询/物化汇总任务产生，不需额外分析库。
7. **首页流量排行：**在所选时间窗口内先按统计对象汇总上下行字节和会话数，再按总流量倒序取前 5 条，同一证书的重连/多会话必须合并为一项。默认“证书”模式按证书 ID 聚合，缺失证书 ID 时通过证书 CN 补齐已有会话关联，展示证书名与证书 CN；切换“用户”模式按账号汇总，未归属用户的证书统一归入“独立证书”。无流量显示空状态，接口读取失败显示错误状态与重试入口，不把读取失败误报为无数据。

在线和历史字段：用户名、证书名/CN、证书 ID、服务 epoch/CID、VPN IP、来源 IP、开始/结束、在线时长、上传/下载累计字节和速率、结束原因、采集来源及可信度。未映射证书显示为“待归属”，不能错误挂给同名管理账号。历史默认保留建议 180 天；样本/原始事件可按统计需求缩短或按月汇总，须由公司确认。

断开会话：管理员传 session ID；代理重新抓取最新状态并确认 CID 属于目标证书，然后通过已验证的 2.7.10 management 操作断开该连接，再等状态消失并记录结果。CID 可复用，需在代理校验快照 epoch 和连接身份后短时执行。若管理接口仅支持按 CN 断开，将断开同 CN 多个在线会话的影响明确展示并待评审；不能把无匹配的命令回复视作成功。

### 7.2 OpenVPN 能力和待验证项

官方 Community 手册描述连接事件环境变量以及 management 状态/命令接口；这些接口会随版本、配置和协议输出而异。本设计不保证生产镜像已启用事件钩子，也不假定现有 `status 1` 输出含 status 3 所需的稳定连接标识。阶段 0 在 OpenVPN 2.7.10 镜像验证 status 版本、CID/字节字段、`client-kill` 行为、连接钩子环境变量、退出码影响、日志缓存、服务重启行为和 management 的单客户端约束。若某统计字段无法稳定读取，产品显示能力限制，不能用 Prometheus gauge 当历史库。

## 8. 用户、证书和证书操作

### 8.1 证书管理

证书通过 `certificate_type` 区分普通证书（`normal`，默认）与临时证书（`temp`），申请记录通过 `certificate_type` 与 `kind`（`new_certificate`/`reissue`/`quick_temp`）标识类型与来源；列表和详情在名称开头展示证书类型标签。管理员创建/修改/停用/恢复/删除逻辑证书，维护显示名、类型（桌面/手机/平板/其他）、操作系统及备注。创建证书时 `user_id` 可选：指定本地用户即为用户证书，留空即为独立证书；独立证书不计入 3 台额度、不出现在用户门户，其管理、策略变更、吊销和配置下载仅管理员可执行。归属用户的普通证书在创建或绑定时事务校验每用户最多 3 台；临时证书使用独立配额 `temp_cert_limit_per_user`（默认 1），不占用普通证书名额。列表显示归属（用户/独立）、在线状态、最后连接时间、活动证书、证书有效期、当前与已应用路由策略、IP 和申请状态。证书停用后禁止配置下载、撤销活动连接并吊销证书；恢复证书须由管理员确认当前路由策略并签发新证书，不能恢复已吊销凭据。删除是可审计逻辑删除，仅在没有有效证书时允许：未签发、证书已过期或已吊销可删除；有效/即将到期、签发中、吊销中、失败待处理或存在进行中的证书任务时禁止删除。删除不自动吊销证书、不发布 CRL，只隐藏证书、禁用凭据、断开残留会话，并保留证书序列号、会话、审计和固定 IP 占用。用户只能改本人普通证书名称，其他字段由管理员维护；临时证书禁止修改名称、密码、路由策略、轮换或重签，仅允许到期后续期，违规操作统一返回 `409 CERTIFICATE_TYPE_IMMUTABLE`（提示“临时证书不允许修改名称、密码、路由策略、轮换或重签”）。

### 8.2 证书生命周期

所有证书必须使用证书级 OpenVPN 用户名密码认证。管理门户登录密码与证书 VPN 密码互不影响；没有禁用密码认证的业务入口。密码状态为 `uninitialized`（未初始化）、`initial`（初始密码未修改）和 `changed`（已修改或重置）；存量没有可用密码的证书为 `uninitialized`，必须设置密码后才能连接。

| 操作 | 设计行为 |
|---|---|
| 管理员签发 | 管理员选择已有证书或新建独立证书，指定归属用户 → 在提交前集中设置密码方式（手动设置/自动生成）、有效期、可选固定 VPN IP 和路由策略 → 后端规范化并预览有效 CCD、NAT/DNS 覆盖及风险 → 先生成并加密 VPN 密码，再创建 operation 和不可变策略版本 → 代理对 CA 加锁、签发并核验 serial/fingerprint/有效期和 PKI index → 原子写入该 CN 的 CCD 并回读 → 核对 CRL、策略、地址、凭据和证书状态 → 成功才启用 VPN 凭据并开放下载。手动密码由管理员输入，自动生成密码由系统生成；初始密码用 AES-GCM 密文保存，未修改前管理员可在证书列表/详情查看，查看写审计 |
| 用户申请 | 用户申请时填写密码方式（手动/自动）、申请有效期、可选固定 VPN IP、访问网段、路由模式和 DNS → 手动密码在申请时加密保存，自动密码在签发时生成 → 创建待审 request；用户不能触发签发。管理员审批可修改证书名、平台、有效期、固定 IP、路由模式、访问网段和 DNS；密码方式与密码内容对管理员只读，审批不能修改 → 审批通过后使用审批后的非密码配置创建同一签发流程 |
| 路由策略 | 列表和详情统一显示“路由策略”。查看抽屉展示当前生效版本、路由模式、可访问网段、DNS、来源和生效时间，并列出策略版本历史；点击“修改路由策略”加载当前策略进入编辑态，预检通过后创建新的不可变版本。签发后修改不覆盖历史，备份旧 CCD、原子替换目标 CN、回读并记录已应用版本。OpenVPN 不会保证向既有连接重新推送路由，界面显示“已应用，重连后生效”，必要时由管理员断开该证书 |
| 证书下载 | 下载资格以「证书能正常连接使用」为准：证书状态为有效/即将到期（即将到期仍属有效，允许下载），且 `config_ready`、VPN 凭据已初始化、策略/CCD 已应用。下载接口按证书和证书归属校验权限并执行上述检查；门户与管理端的列表/详情仅对该类证书显示下载按钮，已过期（先续期/重签）、已吊销（走删除/重签）或停用的证书不提供下载入口。响应设置 `no-store`，审计只记录下载元数据。历史证书只展示 serial、fingerprint、有效期、策略版本和生命周期状态 |
| 续期 | 续期统一约定仅在证书已过期后进行：续期是到期后的恢复手段，普通证书到期前的延期走重签申请（管理员审批）流程；未过期时返回 `409 CERTIFICATE_STATE_INVALID`。已过期证书的新到期时间 = 当前时间 + 续期天数，后端把目标到期时间换算成 Easy-RSA 实际签发天数，签发后回读真实 `not_after` 写库。续期保留当前 CN、私钥、VPN 密码、固定 IP 和当前路由策略，不重置密码或策略；旧证书不被吊销（Easy-RSA `renew` 仅归档），但因已过期被服务器拒绝，续期成功后须下载新配置并重新导入客户端才能连接。临时证书不支持在续期请求中指定 `validity_days`，过期后在门户通过 `POST /me/certificates/{id}/renew` 按后台当前有效期（小时）和当前开放网段续期，沿用原 CN、私钥、自动生成密码与不可变约束；未过期时返回 `409 TEMP_CERT_NOT_EXPIRED` |
| 密钥轮换 | 生成新密钥、新 CN/serial 和证书；默认沿用现有 VPN 密码，只有明确选择密码重置时才替换。先用临时/动态地址验证新配置，再进入有审计的切换窗口：停止旧配置下载、断开旧会话、吊销旧 serial 并核验 CRL、将固定地址与当前路由策略从旧 CN 的 CCD 迁移到新 CN、验证新连接。CN 变化时不允许两个 CCD 同时占用同一固定 IP；失败则停在受限状态并按 checkpoint 恢复或人工处理 |
| 吊销 | 按 serial/CN 唯一对应证书吊销 → 生成 CRL 到临时文件 → 检验 CRL 可解析、签名、版本与更新时间 → 原子发布 → 按需重载/确认服务可见 → 断开会话 → 禁止配置下载并禁用 VPN 凭据 → 回读核对。仅当该 CN 已无有效证书时清理该 CN 的 CCD 文件；数据库中的固定 IP 占用仍归属证书记录 |
| 批量签发/吊销 | 管理员上传经校验清单，展示预览和重复/未知项；每项明确归属用户或独立证书以及路由策略；拆成每对象子任务，保存成功/失败项；同 CA 加锁、限速；不会将“部分成功”报告成全成功 |
| 删除 | 不直接擦除 PKI 索引；产品删除是逻辑停用，且只在有效证书已解除后允许。删除本身不吊销证书、不发布 CRL，保留证据和审计。物理清理需独立保留期/备份策略 |
| 到期提醒 | 按证书 `not_after` 生成可合并告警，建议 30/14/7/1 天梯度，可配置；过期证书不提供下载，显示过期而非误报撤销。临时证书过期提示固定为“临时证书过期后无法连接，请及时关注并续期。”，不允许申请重签，仅提供续期入口 |
| 历史/CRL | 记录每张证书的 serial、fingerprint、签发的路由策略版本、签发/续期/吊销时间、操作者、操作任务、CRL generation 和发布核验状态；定期比对 Easy-RSA index 与 CRL |

Easy-RSA 是命令行 PKI 工具，不提供管理台所需的事务和跨文件回滚保证。适配器按固定动作/参数执行，CA 级互斥；每一步落 operation checkpoint。证书、CCD、CRL、启用和凭据都必须成功，才能把任务标记为成功并开放下载。任一必需步骤失败时执行补偿：撤销本次签发的证书、发布 CRL、关闭 `config_ready`、禁用凭据、标记策略失败并保留步骤记录；不得把“证书已生效但凭据失败”报告为签发成功。生成 CRL/写证书失败时读取 PKI 实态后再决定重试；不得盲目重复吊销/轮换，不得通过手改 `index.txt`、移动私钥等方式实现续期。生产 CA 操作前备份状态并校验可恢复性。

普通证书密码由管理员或用户设置，密文只存于受限字段。管理员可在证书列表/详情手动设置或自动生成新密码，也可查看未修改的初始密码；用户可在门户修改本人证书 VPN 密码，需输入当前密码、新密码和确认密码。修改或重置后旧初始密码密文清空、状态变为 `changed`，旧密码不再展示。临时证书密码由系统在快捷免审批签发时自动生成（`vpn_credential_mode='auto'`），禁止修改或解锁，也不消费一次性查看；门户与后台均可重复查看初始密码，响应设置 `Cache-Control: no-store` 并写审计 `certificate.vpn_credential_initial_revealed`。证书吊销、证书停用、账号到期时自动禁用凭据；没有单独启用/禁用密码认证的操作。

### 8.3 证书 VPN 密码管理

| 动作 | 规则 |
|---|---|
| 管理员签发 | 签发前选择手动设置或自动生成密码；手动密码由管理员输入，自动密码由系统生成，初始来源分别记录为 `admin_manual` 或 `auto_generated` |
| 用户申请 | 申请时选择手动设置或自动生成密码；手动密码在申请时加密保存，来源为 `user_manual`；自动密码在签发时生成 |
| 审批 | 密码方式和密码内容只读，管理员不能修改；审批可以修改有效期、固定 IP、路由模式、访问网段、DNS、证书名和平台 |
| 初始密码查看 | 普通证书仅 `initial` 状态可查看，接口返回 AES-GCM 解密后的明文并写审计；`changed` 和 `uninitialized` 状态不返回旧密码。临时证书密码不可修改，门户与后台均可通过 `/vpn-credential/initial-password` 重复查看解密后的明文密码，不消费密码，响应 `no-store` 并写审计；普通证书调用临时证书专用接口返回 `409 TEMP_CERTIFICATE_ONLY` |
| 管理员改密/重置 | 手动设置或自动生成新密码；更新 Argon2ID 哈希，清空初始密码密文，状态设为 `changed`，记录修改时间；用户下次连接使用新密码 |
| 用户改密 | 用户提供当前密码、新密码和确认密码；校验当前密码后才更新哈希，状态设为 `changed` |
| 未初始化恢复 | 存量或异常证书为 `uninitialized`，不能连接；管理员设置密码或重新签发后才启用凭据 |
| 凭据禁用 | 证书吊销、证书停用、账号到期或任务失败补偿时立即禁用凭据；恢复连接须重新签发或由管理员明确解锁并设置密码 |

### 8.4 配置页统一交互（FormActionBar）

系统管理的「全局策略」以及「网络管理」「服务配置」「客户端接入」采用统一底部全局操作栏组件 `FormActionBar`（`frontend/src/ds/primitives.tsx`）：左侧显示当前状态提示（已保存 / 有未保存更改），右侧放置“重置”与主操作按钮，并通过 `extra` 插槽承载页面专有操作（如检测网络路由、恢复默认值）。卡片内部不再嵌入分散的保存按钮，统一遵循「加载 → 编辑 → 底部操作栏保存/重置 → toast → 重载」流程，且仅在表单有改动时启用重置；主操作语义按页面区分：全局策略与客户端接入为“保存”，网络管理为“保存默认配置”，服务配置为“预检并生成版本”。

## 9. 网络、地址池与 OpenVPN 服务配置

### 9.2 地址池和固定 IP

现有 `.2` 到 `.9` CCD 和固定 IP 仅用于只读盘点与废止清单，不导入为新平台的有效分配。新平台上线时重新确定地址池、保留段和证书地址；地址池画面显示总数、动态保留段、静态预留、已分配、冲突和剩余使用率。固定/动态分配均明确证书身份；静态 IP 由 IP 分配表做唯一约束和行锁，跳过服务端地址、网络/广播地址、动态池或显式保留地址。冲突时拒绝新分配。

变更流程先预留新 IP → 写 CCD 临时文件并权限校验 → 原子 rename → 代理读回/校验 → 提交数据库并释放旧 IP；失败恢复旧 CCD 和分配记录。OpenVPN 对既有在线连接何时应用 CCD 变化需实际确认；必要时提示断开重连，不能声称即时生效。地址回收前确认证书和 PKI 状态，保留历史分配行。

### 9.2 路由策略、推送路由与 DNS

服务端维护全局默认路由/DNS、可批准的路由 CIDR 与 DNS 白名单以及转发/NAT 覆盖范围；每张证书在签发时选择继承默认、全流量或指定网段，并可继承或覆盖 DNS。所有值必须是结构化字段并物化为不可变 `routing_policy_revisions`，UI 和 API 不接受原始 OpenVPN 指令、任意网关、metric 或脚本。

- **全流量：**`full_tunnel` 按 IPv4 默认路由生成规范化的 `redirect-gateway def1`，是否附带 `bypass-dhcp` 为受控布尔项并取自明确 schema；该模式不得混入 split 网段。必须检查服务端转发与 NAT 是否覆盖预期出口，否则客户端虽收到默认路由也可能无法访问外网。首期不宣称 IPv6 已强制走隧道。
- **指定网段：**`split_tunnel` 推送经白名单验证的 `route_cidrs`；空列表表示不额外推送业务网段（仅保留 VPN 内网可达）。非空项须规范化、去重，拒绝 `0.0.0.0/0`、组播/保留地址、与 VPN 网段冲突或越出允许范围的条目。DNS 覆盖地址也须来自批准列表，并检查所选路由是否覆盖内网 DNS；客户端平台是否接受推送 DNS 应通过实收验证。
- **按 CN 生成 CCD：**生效策略、固定 IP 和 DNS 由代理从不可变版本生成到对应 CN 的 CCD。OpenVPN 的全局 `push "redirect-gateway ..."`、全局路由或 DNS 会作用于所有客户端，单个 CCD 不能可靠取消，因此服务端基础配置必须移除会与单证书策略冲突的无条件全局推送，并仅在 staging 验证 2.7.10 接受的 CCD `push` 行为后启用；未验证前不开放多策略 UI。
- **预览、应用与约束：**签发或修改前展示实际将推送的路由/DNS、策略 diff 和风险，检测重复、重叠、与 VPN 网段/DNS 的冲突以及 NAT 可覆盖性。修改时备份旧 CCD、原子替换、回读并记录已应用版本；旧策略版本保留用于审计和回滚。路由推送不是访问控制，最终可达性仍由受管转发/NAT 决定。普通用户不能读取或修改策略、CCD 或 NAT。

### 9.3 NAT 与转发

OpenVPN 容器入口脚本在容器网络命名空间内自动维护虚拟子网的 `MASQUERADE`；平台受管的 NAT 运行在宿主机 iptables，使用本系统创建的专属链（默认 `TunnelDeck`）。链名在保存时即校验：仅允许 1–28 位字母、数字、下划线、连字符，禁止与 PREROUTING/POSTROUTING 等 iptables 内建链及 DOCKER、DOCKER-USER 等宿主已占用链名冲突，避免应用时误清无关防火墙规则。管理界面明确展示转发开关、NAT 链及期望与实际读回状态的对照；「应用到宿主机」按虚拟网段重建宿主机 NAT 规则与路由。

转发/NAT 是全局受管网络能力，不随单张证书复制规则。证书选择全流量或指定网段时只决定客户端发往哪些目的地；预检必须核对目标网段是否被已启用的转发/NAT 配置覆盖，不能把“已推送路由”显示成“已放行”。全流量模式若没有可覆盖外网出口的 NAT/转发，会明确告警或阻断签发预览，由管理员先调整受管网络或改选指定网段。

应用时先检查内核转发、iptables/nftables backend、接口和链归属 → 生成候选规则 → 预览 → 在自有链内原子替换 → 查询规则核验 → 记录版本；失败恢复上个自有链规则。绝不清空/改写 Docker 或宿主机其他规则链，不允许 UI 输入任意命令。OpenVPN 容器能力与持久化规则在 2.7.10 + 当前镜像/宿主内核组合下验证；宿主机/云安全组规则不由本页面管理。复杂 QoS 不属于当前范围。

### 9.4 OpenVPN 服务配置

通过结构化表单管理经白名单验证的协议、VPN CIDR、全局默认 DNS/路由策略与允许网段、加密套件、会话限制、Keepalive、认证策略、日志级别等；容器内监听端口固定为 `1194`，topology 固定为 `subnet`，重复 CN 固定关闭，不作为可编辑字段。表单含「客户端互访」开关（对应 `client-to-client`，默认开启；纯服务端指令，不嵌入客户端 `.ovpn`，开关变更在应用时受控重启生效，客户端无需重新下载配置）；客户端上限在服务端从未配置时默认 253。每个可编辑字段有格式、范围、重启要求和 2.7.10 适用性。另有具版本和用途的命名模板，模板只由支持字段组成，不是任意文本。首期只展示/编辑可安全建模的子集。

监听端口、协议和网段同时涉及 OpenVPN daemon、Compose 端口/环境和客户端配置；若变更要求重建容器，不能只改容器内文件后报告应用成功。候选流程：读取实际有效配置与 Compose 部署元数据 → 对比期望和实态 → 检查 IP、路由、端口和加密参数 → 生成候选配置/部署差异 → OpenVPN 配置预检 → 备份 → 以原子替换/受控部署操作应用 → 受限重载或重启 → 检查进程、management、地址、NAT 和测试客户端 → 提交版本。失败自动恢复上一配置并复验；回滚失败形成高等级告警和人工操作任务。阶段 0 判断可否安全在线重载；不支持的字段要求维护窗口重启。

配置版本存储结构化值、diff、操作者、预检结果、应用健康结果、旧配置校验摘要和回滚指针。模板/导出前脱敏。配置只允许明确 schema 字段，拒绝未知键和指令注入。草稿版本可删除：仅 `draft` 状态可删，已应用/回滚版本作为回滚锚点保留，仍被排队/运行中应用任务引用的版本拒绝删除，删除成功写审计。

修改全局默认路由/DNS只影响之后继承该默认的签发；将新默认批量应用到已有证书须作为独立操作展示逐证书 diff、允许范围、重连影响和失败项，不因保存服务配置而静默改写 CCD。预检还要确认基础 OpenVPN/Compose 配置没有无条件全局推送 `redirect-gateway`、业务路由或 DNS 覆盖单证书策略。

## 10. 告警与运维

### 10.1 站内告警

| 触发项 | 级别建议 | 检测方式/处理 |
|---|---|---|
| OpenVPN 不可达/服务异常 | 严重 | 进程健康和 management 探测；恢复后自动解决关联告警 |
| VPN 控制代理失联/连续采集失败 | 严重 | API 到代理心跳/任务租约；显示最后成功时间 |
| 本地用户登录频繁失败 | 警告/严重 | 按账号和来源限速计数；隐藏敏感主体标识 |
| 证书将到期/CA 到期 | 提醒/严重 | 按 `system_settings.cert_expiry_warn_days` 降序逐阈值扫描 `not_after`（默认 30/14/7/1 天，管理员可修改）；CA 到期单独告警 |
| IP 地址池余量低/分配冲突 | 警告/严重 | 数据库占用率和 CCD 差异检测 |
| 异常流量 | 警告 | `TrafficAlerter` 每分钟按证书资产检测：当前 5 分钟速率（入+出）超过证书自身 7 天活跃分钟 P95 基线的 `traffic_alert_baseline_multiplier` 倍且达到 `traffic_alert_min_rate_mbps` 下限，或达到 `traffic_alert_max_rate_mbps` 绝对上限（0=禁用）；活跃分钟不足 60 的证书跳过基线判据、仅上限可触发；连续两轮超阈生成告警（指纹 `traffic-anomaly:<证书资产ID>`，动作深链 `/admin/connections?cert=<id>`），连续两轮正常自动解决；默认开启；不是入侵检测保证 |
| 配置/网络/路由策略/CRL 应用失败，重启失败 | 严重 | operation 非成功终态，回滚和人工处置状态 |
| PostgreSQL 连接/存储异常 | 严重 | 数据库探针、查询失败/存储余量 |
| 备份失败、校验失败、备份过期 | 严重/警告 | 备份任务状态、检查时间及保留期 |

告警含 code、level、fingerprint、首次/最近时间、次数、对象、脱敏详情、ack/resolve 操作者和备注。相同指纹在未解决期间合并，不丢历史；支持待确认、已确认、处理中、已解决、重新打开。数据库不可用时站内告警存储本身不可用；应用必须通过不依赖 PostgreSQL 的健康端点、进程日志和受控 Prometheus 指标暴露故障，由主机/现有监控负责发现。数据库恢复后写入故障时间窗告警并对账。首期只做站内通知；邮件/Webhook 暂不纳入首期。登录失败锁定参数与异常流量告警阈值均由全局策略配置；异常流量检测默认开启，阈值见 `traffic_alert_*` 字段。

### 10.2 通知中心

通知中心由全局事件快照 `notifications` 与按管理员状态 `notification_user_states` 组成，已读和管理员删除都不会删除业务快照：

- **签发申请：**`certificate_request:<id>`；提交时生成待处理通知，通过/拒绝/失败后更新为已处理历史并保留。待审批申请点击进入 `/admin/certificates?request=<id>` 并打开审批抽屉；已处理申请切换到申请列表并定位记录，记录不存在时提示。
- **实名认证申请：**`user_verification:<id>`；提交时生成，审批完成保留历史；点击进入 `/admin/users?tab=verifications&request=<id>`，待审批直接打开审批，已处理定位记录。
- **告警：**`alert:<id>`；首次产生生成快照，确认/处理中仍为待处理，解决后保留为已处理历史；点击打开 `/admin/alerts?id=<id>`，已不存在时提示。
- **任务：**`operation:<id>`；仅进入 `failed / partially_failed / manual_recovery_required / rolled_back / rollback_running` 时生成，后续成功/取消保留为已处理；点击通过详情接口打开任务 Drawer，不存在时提示。已处理项重新进入待处理会清除已读/删除状态并重新显示为未读。

触发器与业务状态更新保持同一事务，保证后台任务、自动解决告警和超时失败等路径一致。通知中心采用扁平布局：唯一一组分类 Tabs（全部/签发申请/认证申请/告警/任务）+ 工具栏（状态下拉、已读/清理操作、刷新和未读数）+ 紧凑对齐列表（类型、内容、状态、时间、操作）+ 页码与每页条数分页；列表按 `activity_at` 倒序，窄屏隐藏类型/状态独立列并在内容区合并展示。铃铛优先展示待处理及未读项；已读按管理员隔离，铃铛 badge 统计全部未删除且未读的通知；侧栏告警 badge 仍只统计未解决告警。

待处理通知不可删除；已处理通知支持当前管理员单条删除和“清理已处理”，不影响原始业务数据或其他管理员。全局策略 `notification_retention_days` 默认 30 天、0 禁用；`RetentionWorker` 每小时删除 `resolved_at` 超过保留期的通知并级联状态，待处理通知始终保留。SSE 推送快照变化，60 秒轮询作为降级。普通用户不访问通知中心。
### 10.3 日志、操作任务、备份与诊断

- **日志：**管理员按服务、级别、时间和文本筛选 OpenVPN 与代理近期日志；代理通过受限日志缓存/只读路径读取，限制查询范围、分页和行数。日志中脱敏私钥、密码、完整配置、session cookie、密钥材料；普通用户不能查看服务日志。OpenVPN management log cache 可读取的容量和权限须在版本上验证；长留存由宿主现有日志轮转/明确的只读日志卷解决。管理 API 不访问 Docker socket。
- **服务监控：**运维页「服务健康」页签在进入页面与点击「重新采集」时实时探测三项核心依赖：OpenVPN（`GET /server/status` 的 management 快照，展示版本、在线会话、PID、运行时长）、控制代理（`agent_health` 预定义检查）与 PostgreSQL（`database_backup_status` 检查中的数据库连通性结果）；结果区分健康 / 异常 / 探测失败 / 探测中，并附探测时间，服务未知与服务停止区分表达。逐项深度检查在「只读诊断」页签执行。metrics endpoint 仅供受控监控网络并避免暴露用户敏感 label。
- **任务：**证书批处理、配置/网络应用、重启、备份和恢复均返回 operation ID。状态：queued、running、succeeded、failed、rollback_running、manual_recovery_required、cancelled。操作有租约、超时、幂等键、分步骤 checkpoint、尝试计数和审计。进程重启后 worker 扫描到期租约，重新读组件实态，按步骤定义决定安全续作/挂起，禁止盲目重放不可逆步骤。取消只适用于尚未开始或显式定义可中断的步骤。
- **备份：**纳入 PostgreSQL（含路由策略版本）、Easy-RSA 新 PKI（包括受控密钥）、CCD（含固定 IP、路由/DNS）、OpenVPN/Compose 有效配置、期望网络配置及版本元数据。管理员可生成后保存在应用受限备份目录，或下载加密归档；两种方式均需校验摘要与可读性。私钥/数据库备份必须加密并限制访问。备份自动保留期限由全局策略 `backup_retention_days` 控制（默认 30 天，0 为禁用），异地副本和密钥托管方式待确认。应用页展示备份日期、组件、保存位置和校验结果。
- **恢复：**支持从应用内备份恢复，及管理员上传/选择已下载的有效备份归档恢复。执行前验证签名/校验摘要、组件清单与版本，随后“停管理变更 → 保护当前状态 → 恢复数据库/PKI/CCD/配置一致版本 → 权限核验 → PKI index 与证书/CRL 对账 → CCD/IP/路由/DNS 对账 → OpenVPN 健康检查 → 恢复流量管理”。服务/Compose 重启可接受短时中断，但具体维护时长、RPO/RTO 尚未设定；恢复仍需二次确认、操作者和备份点。
- **诊断：**预定义只读检查：management 连通性、状态快照、端口监听、tun 接口及地址、DNS/路由期望配置、转发位、受管 NAT 链存在性、CCD/IP 冲突、PKI/CRL 可读/有效、数据库/备份状态。每项返回检查代码、采样时间、结果和脱敏说明。不得提交任意命令、参数、脚本、主机或路径；连通性探测的目标从管理员审核的地址范围选择。

## 11. 数据库与 API 草案

API 使用 `/api/v1`、JSON、统一分页/错误格式、request ID、服务端授权、写请求 CSRF 校验和幂等键。高权限长操作返回 `202 Accepted` 与 operation ID；请求成功接收不等同业务操作成功。普通用户只能访问 `user_id` 等于会话用户的证书/证书；`user_id IS NULL` 的独立证书仅管理员可访问，不能仅依赖对象 ID 或前端隐藏按钮。配置下载为 `Cache-Control: no-store`，不记录响应体。

| 类别 | 方法和路径示例 | 权限/语义 |
|---|---|---|
| 认证/注册 | `GET /auth/captcha`、`GET /auth/registration-status`、`POST /auth/register`、`POST /auth/login`、`POST /auth/logout`、`GET /me`、`POST /me/password` | 验证码一次性且 5 分钟过期；登录和注册强制校验验证码；注册接口受全局策略 `registration_enabled` 门控，`GET /auth/registration-status` 为公开只读开关状态；登录限速；改密用户本人；登出撤销会话 |
| 用户 | `GET/POST /users`、`GET/PATCH /users/{id}`、`POST /users/{id}/{action}`（禁用/恢复/重置密码）、`POST /users/import/{action}`（预览/应用） | 管理员；导入先预览；保护最后管理员 |
| 个人资料/门户 | `GET/PATCH /me/profile`、`GET/POST /me/verification`、`GET /me/certificates`、`GET /me/sessions`、`GET /me/traffic`、`GET /client-packages` | 已登录，仅本人；资料接口只允许修改显示姓名；实名认证仅注册来源的未认证临时用户可提交，门户不能直接修改认证状态或真实姓名 |
| 用户认证审批 | `GET /user-verifications?state=pending|approved|rejected`、`POST /user-verifications/{id}/approve|reject` | 仅管理员；通过后账号转为已认证长期用户并永久有效；拒绝后可重新申请；防重复审批 |
| 证书 VPN 凭据 | `GET /certificates/{id}/vpn-credential`、`GET /certificates/{id}/vpn-credential/initial-password`、`POST /certificates/{id}/vpn-credential/password`、`POST /certificates/{id}/vpn-credential/unlock`、`GET /me/certificates/{id}/vpn-credential`、`GET /me/certificates/{id}/vpn-credential/initial-password`、`POST /me/certificates/{id}/vpn-credential/password` | 管理员可查看未修改初始密码、设置或生成新密码、解锁未初始化凭据；用户仅可查看本人证书密码状态和修改本人普通证书密码；临时证书通过专用 `initial-password` 接口可重复查看自动生成的初始密码（不消费、响应 `no-store`、写审计），禁止改密/解锁；明文密码不进入普通响应 |
| 客户端安装包 | `GET /client-packages`、`POST /client-packages/upload`、`POST /client-packages/link`、`POST /client-packages/{id}/{action}`（发布/取消发布） | 登录用户只读已发布条目；上传、外链和发布仅管理员 |
| 证书 | `GET /certificates`、`GET /certificates/{id}`、`DELETE /certificates/{id}`（安全删除任务）、`POST /certificates/issue`、`POST /certificates/issuance-preview`、`POST /certificates/{id}/disable`、`POST /certificates/{id}/restore` | 仅管理员；签发请求一次提交证书资料和签发配置，`user_id` 可空；返回 operation，不允许单独创建空证书记录 |
| 证书申请 | `POST/GET /me/certificate-requests`、`POST /me/quick-certificate-requests`、`POST /certificate-requests/{id}/{action}`（批准/拒绝） | 用户提交本人普通证书申请（待审）或临时证书快捷申请（`202 Accepted`，免审批）；`POST /me/quick-certificate-requests` 接受 `certificate_type=normal|temp`，临时证书需账号有效、开关开启、开放网段与 VPN 凭据加密密钥就绪且未超 `temp_cert_limit_per_user`；管理员审核普通申请，批准和签发任务在一个事务中关联 |
| 证书生命周期 | `POST /certificates/{id}/renew`、`POST /certificates/{id}/rotate`、`POST /certificates/{id}/revoke`、`POST /me/certificates/{id}/renew` | 管理员操作携带预期当前签发版本 ID，过期请求冲突；续期/轮换/吊销均任务化。管理员 `POST /certificates/{id}/renew` 仅在证书已过期后允许（未过期返回 `409 CERTIFICATE_STATE_INVALID`）；轮换在有效/即将到期/已过期时均可主动操作。门户 `POST /me/certificates/{id}/renew` 仅用于本人已过期临时证书，不接受 `validity_days`，按后台当前有效期与开放网段续期，禁止临时证书重签 |
| 路由策略 | `GET /certificates/{id}/routing-policy`、`POST /certificates/{id}/routing-policy/{action}`（预览/应用） | 仅管理员；只接受结构化模式/CIDR/DNS 字段；预览结果和任务 ID，不接受原始 CCD/OpenVPN 指令 |
| 配置下载 | `GET /me/certificates/{id}/profile`、`POST /certificates/{id}/profile-download` | 仅证书能正常连接使用时可下载：状态为有效/即将到期、配置就绪且凭据已初始化；用户仅限本人证书，管理员可受审计下载（含独立证书）；不返回已吊销、过期或停用证书，前端两端入口仅对有效/即将到期证书显示 |
| 在线/连接历史与流量 | `GET /sessions/active`、`GET /sessions`、`GET /traffic/summary`、`GET /traffic/series`、`GET /traffic/ranks`、`POST /sessions/{id}/disconnect` | 管理员全局；普通用户仅本人；断开后重查状态。`summary` 与 `series` 接受 `window=day|week|month`（北京时间自然日/周一自然周/自然月）；`series` 返回补零后的按小时或按日流量点。`ranks` 接受 `window`、`group_by=certificate|user`（默认 `certificate`）与 `limit`（首页取 5）；返回 `key`、`label`、可选 `subtitle`、`bytes_in`、`bytes_out`、`sessions`，非法 `group_by` 返回 400 |
| IP/地址池 | `GET /network/pool`、`GET/PUT /certificates/{id}/ip-allocation` | 管理员；固定 IP 与稳定证书绑定，返回预览/operation；独立证书同样适用 |
| NAT/服务配置 | `GET /network/nat`、`POST /network/nat/{action}`（校验/应用）、`GET /server/config/revisions`、`POST /server/config/{action}`（校验/应用/回滚）、`DELETE /server/config/revisions/{id}`（删除草稿版本） | 管理员；字段白名单、版本并发校验；草稿删除仅限 `draft` 状态，已应用版本作为回滚锚点保留 |
| 客户端接入 | `GET/PUT /client-endpoint`、`POST /client-endpoint/test`、`GET/PUT /client-endpoint/monitor`、`GET /me/endpoint-monitor` | 管理员读写接入地址与监控设置；测试结果即时返回不落库；监控设置由迁移 036 播种默认行，巡检任务在领导选举内运行；门户接口为可用性卡片数据源（仅展示、不告警） |
| 健康/告警/运维 | `GET /health`、`GET/PATCH /alerts`、`GET /logs`、`GET /operations/{id}`、`POST /server/restart` | 详细信息/运维仅管理员；重启返回任务 ID |
| 通知中心 | `GET /notifications?type=&status=&limit=&offset=`、`POST /notifications/read`（`{"id":"..."}` 或 `{"all":true}`）、`DELETE /notifications/{id}`、`DELETE /notifications/resolved` | 仅管理员；返回快照项、未读总数、筛选总数与按类型统计；已处理可删除，待处理删除返回 409；已读/删除按管理员隔离 |
| 备份/诊断/审计 | `POST /backups`、`GET /backups/{id}/download`、`POST /backups/{id}/{action}`（校验/恢复）、`POST /backups/restore-upload`、`POST /diagnostics/{fixed-check}`、`GET /audit-events` | 管理员；下载加密归档，恢复强确认，诊断只能选预定义代码 |
| 全局策略 | `GET/PUT /system/settings`、`GET/PUT /system/temp-certificate-settings`；`GET /me/system-settings`（返回 `password_min_length` 及临时证书开关、开放网段、有效期小时数、每用户配额） | 完整策略读写仅管理员；严格 JSON 入参，保存写 `system.settings_updated` 审计（含 old→new diff）；门户接口供普通用户密码输入校验及展示临时证书规则 |

API 不提供任意命令、任意 OpenVPN 指令或任意文件 API。代理 RPC 同样版本化并限制操作枚举，例如 ReadHealth、ReadStatus、IssueCertificate、RenewCertificate、RevokeCertificate、GenerateAndPublishCRL、WriteCcd、ApplyConfigRevision、ApplyManagedNetworkRevision、DisconnectSession、ReadRecentLogs、RunPredefinedDiagnostic。RPC 校验主体、参数 schema、目标对象、超时和幂等键。

证书签发请求中的路由字段仅包括 `mode`（`full_tunnel`/`split_tunnel`）、`route_cidrs`、`dns_servers`及白名单内的全隧道布尔选项；后端解析“继承默认”并物化为不可变版本。管理员签发还包含密码方式、可选手动密码密文、有效期和固定 IP；用户申请另含密码方式、有效期、固定 IP、访问网段和路由模式。`issuance-preview` 返回规范化后的有效路由/DNS、NAT 覆盖告警、CN 与 CCD 预期内容摘要，不返回私钥、密码或初始密码密文。代理 `WriteCcd` 只接受后端生成的规范化版本和固定 IP，不接受前端提交的任意文件文本。

### 11.1 全局策略（系统设置）

「系统管理 → 全局策略」不再展示只读摘要或“待确认”标签，而是管理员可编辑、保存后立即生效的配置表单。唯一事实源为数据库单例行 `system_settings`（迁移 `migrations/017_system_settings.sql`，`id = true` 并在首次迁移时 `ON CONFLICT DO NOTHING` 播种默认值）。API 启动时 `PrimeSystemSettings` 预热进程内缓存；`Store.SystemSettingsValue()` 使用 `atomic.Pointer` 读取，未预热时回退内置默认值；`SaveSystemSettings` 校验通过后写库并立即刷新缓存，单实例内无需重启。

| 配置项 | 字段 | 范围与默认值 | 真实生效点 |
|---|---|---|---|
| 默认账号类型 | `default_account_type` | `long` / `temp`，默认 `long` | 新建用户对话框的默认值；不覆盖管理员显式选择 |
| 临时账号默认期限 | `temp_account_default_days` | 1–3650 天，默认 7 | 新建临时账号的有效期默认值 |
| 开放用户注册 | `registration_enabled` | 布尔，默认 `false` | 登录页注册入口与 `POST /api/v1/auth/register` 的开关；关闭时注册接口返回 `403 REGISTRATION_DISABLED`，公开接口 `GET /api/v1/auth/registration-status` 供登录/注册页读取开关状态 |
| 每用户证书上限 | `certificate_limit_per_user` | 1–100 张，默认 3 | 普通证书申请、签发队列和提交时配额检查；独立证书和临时证书不占额度，已批准申请在原子创建证书时抵扣预占额度 |
| 临时证书开关 | `temp_cert_enabled` | 布尔，默认 `true` | 门户临时证书快捷申请与续期；关闭时拒绝新申请 |
| 临时证书开放网段 | `temp_cert_allowed_routes` | IPv4 CIDR 数组，默认 `[]`；启用时至少 1 个，不得为 `/0`，须在网络管理批准路由范围内（批准范围为空时不限制） | 后台「证书管理 → 临时证书配置」通过 `GET/PUT /api/v1/system/temp-certificate-settings` 维护，保存后立即生效；作为临时证书 `split_tunnel` 策略路由与续期路由来源 |
| 临时证书有效期 | `temp_cert_validity_hours` | 1–720 小时，默认 24 | 临时证书快捷申请与到期续期的有效期，不允许单证书自行指定 |
| 每用户临时证书上限 | `temp_cert_limit_per_user` | 1–20 张，默认 1 | 按用户统计未吊销临时证书数量，与普通证书名额独立；超配额返回 `409 TEMP_CERT_QUOTA_EXCEEDED` |
| 密码最小长度 | `password_min_length` | 6–128 位，默认 6（安全基线不可低于 6） | `auth.Service.HashPassword`（建号/重置/改密/引导/VPN 凭据哈希）与 `operations.ValidateManualVpnPassword` 及前端各密码表单；门户通过 `GET /me/system-settings` 仅读取这一项 |
| 证书到期提醒梯度 | `cert_expiry_warn_days` | 1–20 个 1–3650 的整数，去重并降序，默认 `[30,14,7,1]` | `ExpiryWorker` 按最大阈值（`MarkCertificateExpiring` / `ListExpiringCertificatesDetailed`）扫描 `not_after`，对进入任一提醒窗口的证书生成/合并告警：指纹固定为 `cert-expiring:<cn>`，每个 CN 一条，摘要按当次扫描刷新剩余天数；`Alerter` 只关闭已不再临期（续期/吊销）证书的同类告警，两个 worker 不争夺同一指纹 |
| 会话空闲时长 | `session_idle_minutes` | 1–1440 分钟，默认 30；不得大于绝对时长 | 新登录会话空闲超时 |
| 会话绝对时长 | `session_absolute_minutes` | 1–14400 分钟，默认 720 | 新登录会话绝对超时及登录 Cookie `Max-Age`；已有会话沿用签发时的 `absolute_expires_at` |
| 登录锁定阈值 | `login_limit` | 1–100 次，默认 5 | `auth.Service.Login` 判定锁定，按用户累计失败次数在判定时读取 |
| 登录锁定时长 | `login_lock_minutes` | 1–1440 分钟，默认 15 | `auth.Service.Login` 锁定时间 |
| 审计记录保留期限 | `audit_retention_days` | 0=禁用或 1–3650 天，默认 180 | `RetentionWorker` 删除过期 `audit_events` |
| 连接记录保留期限 | `connection_retention_days` | 0=禁用或 1–3650 天，默认 90 | `RetentionWorker` 删除过期 `vpn_sessions`（级联 `connection_events`、`traffic_samples`） |
| 备份保留期限 | `backup_retention_days` | 0=禁用或 1–3650 天，默认 30 | `RetentionWorker` 删除超期且非 `running` 的 `backup_records` 及 `BackupPath/<id>/` 归档目录 |
| 通知保留期限 | `notification_retention_days` | 0=禁用或 1–3650 天，默认 30 | `RetentionWorker` 删除 `resolved_at` 超过期限的已处理通知及管理员状态；待处理通知不自动删除 |
| 异常流量告警开关 | `traffic_alert_enabled` | 布尔，默认 `true` | `TrafficAlerter` 总开关；关闭时不做评估、不产生新告警，已有未解决告警保留并可人工处理 |
| 异常流量基线倍数 | `traffic_alert_baseline_multiplier` | 1–1000，默认 3 | 当前速率超过证书自身基线（近 7 天活跃分钟每分钟速率 P95）的该倍数且达到告警下限时判为超阈 |
| 异常流量告警下限 | `traffic_alert_min_rate_mbps` | 0–100000 Mbps，默认 10 | 当前速率低于该值时即使超过基线倍数也不告警，防止空闲链路误报 |
| 异常流量告警上限 | `traffic_alert_max_rate_mbps` | 0=禁用或 0–100000 Mbps，默认 100 | 绝对兜底：当前速率达到该值即告警；两者均大于 0 时不得小于下限；基线历史不足（活跃分钟 < 60）的证书仅能由该上限触发 |

服务端 `validate()` 与迁移 CHECK 约束双重校验；PUT 使用严格 JSON 解码拒绝未知字段，保存成功写审计 `system.settings_updated`（含 old→new diff）并返回最新设置。会话/登录参数不再由 `TUNNELDECK_SESSION_*` / `TUNNELDECK_LOGIN_*` 环境变量提供，数据库为唯一来源（`LoginWindow` 保持不动）。

`RetentionWorker` 与 Collector、Alerter、ExpiryWorker 同进程启动，默认每小时执行一次，按上述四类保留期清理过期数据、备份归档及已处理通知历史，每类删除数量写入 `system.retention_cleanup` 审计；值为 0 时禁用该类清理。备份清理会实际删除超期归档文件。

## 12. 关键业务流程

### 12.1 用户创建、批量导入与到期

管理员填写或导入 CSV → 校验列、用户名唯一性、角色和有效期并预览错误 → 提交后逐项事务写入本地用户 → 为临时账号生成限时首次登录凭据 → 写审计。默认账号类型（`default_account_type`）、临时账号默认天数（`temp_account_default_days`）、每用户证书上限（`certificate_limit_per_user`）与密码最小长度（`password_min_length`）均取自 `system_settings`，由管理员在「系统管理 → 全局策略」调整；默认长期账号、临时账号 7 天、每用户 3 张、密码至少 6 位；独立证书不占额度。有效期涵盖管理台登录和该用户拥有的 VPN 证书。到期 worker 将账号设为 `expiring`，立即拒绝登录/配置下载、撤销 Web 会话，并仅对 `certificates.user_id` 等于该用户的证书执行断开、吊销及 CRL 发布；`user_id IS NULL` 的独立证书不参与。全部核验后设为 `expired`，保留记录。部分失败时账号保持 `expiring` 和受限状态，逐项重试或转人工恢复并告警。数据库不可用期间无法在管理台可靠调度到期操作，依靠数据库健康监控/值班流程发现；数据库恢复后先扫描已过期账号并运行补偿任务。恢复账号时仅对其仍归属的证书重新签发并沿用当前路由策略。重复执行导入按幂等规则报告跳过/冲突。

### 12.2 证书创建与证书签发

管理员直接签发独立证书时不需要选择用户；为用户签发时须校验用户状态和证书归属，新建归属普通证书要校验 `certificate_limit_per_user` 额度（默认 3 张）。普通用户普通证书新申请只创建申请记录，不提前落库证书；管理员批准、稳定证书记录创建和签发任务排队在同一事务中完成，已批准申请不额外增加额度。临时证书走免审批快捷申请：门户选择“临时证书”后调用 `POST /me/quick-certificate-requests`，后端校验账号有效、`temp_cert_enabled`、开放网段非空、`VpnCredentialConfigured()` 和 `temp_cert_limit_per_user`，写审计 `temp_certificate.quick_requested` 并返回 `202 Accepted` 与 `request_id`/`certificate_id`/`operation_id`；任一条件不满足时明确拒绝（如 `TEMP_CERT_DISABLED`、`TEMP_CERT_QUOTA_EXCEEDED`），不返回假成功。

管理员填写证书名称、可选归属用户/设备说明、密码方式、有效期、可选固定 VPN IP 和路由策略 → 后端规范化并预览有效 CCD、NAT/DNS 覆盖及风险 → 以幂等键在单事务中写入稳定证书记录和 operation → 物化不可变策略版本并预留 CN/IP → 代理对 CA 加锁、签发并核验 serial/证书 → 原子写入该 CN 的 CCD（固定 IP、有效路由/DNS）并回读 → 核对 PKI、CRL、CCD、地址、策略版本、凭据与证书状态 → 全部一致后启用凭据并开放下载 → 审计完成。新证书创建和签发是一次操作；设备说明只作备注。

用户申请普通证书时填写密码方式、有效期、固定 IP、访问网段和路由模式；手动密码在申请时加密保存，自动密码在签发时生成。管理员审批可修改证书名、平台、有效期、固定 IP、路由模式、访问网段和 DNS，密码方式与密码内容只读；审批通过后使用审批后的配置创建同一签发任务。

临时证书快捷申请在同一事务中创建 `pending`、`config_ready=false` 的 `certificates`（`certificate_type='temp'`）、`kind='quick_temp'`、`state='approved'`、`reason='临时证书免审批快速申请'`、`vpn_credential_mode='auto'`、`credential_delivery_ready=false` 的 `certificate_requests` 以及 `certificate_issue` operation。CN 采用规范化用户名派生 `<base>-temp-<6 位 A-Za-z0-9>` 并校验 `certificate_versions.common_name` 防重名；策略来源为 `temp_cert_config` 的 `split_tunnel`，路由为后台当前开放网段，有效期为后台当前小时数，密码系统自动生成且明文密码不进入 operation 输入，经申请表加密字段交付。代理签发成功后开放配置下载，门户与后台可重复查看自动生成的初始密码。

失败时保留任务步骤并执行补偿：撤销本次签发的证书、发布 CRL、关闭 `config_ready`、禁用凭据、标记策略失败；不能删除痕迹后重试，也不能把“证书已生效但凭据失败”报告为成功。证书、CCD、CRL、启用和凭据全部成功后，当前证书才可在列表下载。
### 12.3 路由策略变更与重连

管理员在证书列表或详情打开“路由策略”抽屉 → 顶部显示当前生效版本、路由模式、可访问网段、DNS、来源、生效时间和版本历史 → 点击“修改路由策略”默认加载当前策略进入编辑态 → 校验允许网段、VPN 网段冲突、DNS 覆盖及 NAT 可达性 → 展示客户端预期路由差异和影响 → 预检通过后创建新策略版本与 operation → 备份旧 CCD → 目标 CN 原子写入并回读 → 标记新版本已应用。应用失败恢复旧 CCD，数据库仍指向已核验的旧版本。已建立的会话不会因 CCD 文件变化自动获得新路由，界面显示待重连；需要立即切换时由管理员二次确认断开对应证书，重连后通过 management 和测试客户端复核。历史策略、旧 CCD 摘要和操作结果保留用于审计与回滚。

### 12.4 吊销与用户/证书停用

请求先校验作用域、确认具体证书和 serial → 禁止下载并禁用 VPN 凭据，标记操作中 → 生成吊销/CRL 任务 → Easy-RSA 操作后核验 index → 生成、验证、原子发布 CRL → 断开关联在线 CID → 回读服务/PKI 状态；该 CN 已无有效证书时清理其 CCD 文件 → 完成证书/证书/用户状态及审计。单证书停用适用于独立证书或用户证书；用户停用/到期仅作用域于其 `user_id` 归属证书。任一失败显示已完成步骤和未完成项，证书维持受限状态，提供安全重试/人工恢复。全用户停用是多证书批处理，不把部分成功伪装成原子成功。已确认批量吊销/停用不要求双人审批，仍须管理员二次确认并逐项审计。

### 12.4.1 用户与证书删除

`DELETE /api/v1/users/{id}` 与证书删除共用后台安全删除流程：请求进入时立即撤销会话并停用账号或证书凭据；任务逐张吊销仍有效的证书、断开相关在线会话、发布并核验 CRL，全部成功后才写入 `deleted_at`。用户删除同时处理名下未删除证书；最后一个有效管理员受保护。证书任务冲突、吊销或 CRL 失败时，对象保持不可连接并留在普通列表，operation 记录失败步骤，允许安全重试或人工恢复；失败对象不会被误标为已删除。

证书不提供独立删除入口。证书吊销是 PKI 生命周期操作，证书历史随证书记录保留；普通用户在“我的 VPN”中仍只能删除待审批或已拒绝证书，该删除也进入回收站，已签发证书由管理员删除。

### 12.4.2 回收站

回收站位于管理员“运维管理”页内，仅管理员可访问；用户管理和证书管理页右上角提供快捷入口。列表聚合已删除用户及其证书，展示对象类型、名称、删除时间和证书状态，可按对象恢复或永久删除。

- 恢复用户：把用户与其名下已删除证书一并移出回收站，用户状态还原为删除前 `deleted_state`，证书保持停用且凭据禁用，旧证书不恢复，必须重新签发后才能连接。
- 恢复单台证书：证书资料恢复但保持停用，证书与 VPN 凭据不恢复。
- 永久删除：在事务中清除登录凭据、VPN 凭据、证书申请、策略、连接流量、地址分配等关联业务数据并释放用户名；为维持外键与 PKI/审计引用，用户和证书改为匿名化墓碑，清除可识别资料与认证能力，保留证书 serial、吊销历史和审计。该操作不可恢复，无自动清理期限。
- 用户永久删除会连带处理其名下证书；证书永久删除需确认其归属用户未处于回收站，避免破坏用户条目的聚合恢复关系。

管理 API：

- `GET /api/v1/trash`
- `POST /api/v1/trash/{user|certificate}/{id}/restore`
- `DELETE /api/v1/trash/{user|certificate}/{id}`

### 12.4.3 续期与证书 VPN 密码

续期统一约定仅在证书已过期后进行——续期定位为到期后的恢复手段（与门户临时证书续期语义一致），证书未过期时返回 `409 CERTIFICATE_STATE_INVALID`；普通证书到期前的延期走重签申请（管理员审批）流程。已过期证书的新到期时间 = 当前时间 + 续期天数，后端把目标到期时间换算成 Easy-RSA 实际签发天数，签发后回读真实 `not_after` 写库。续期保留当前 CN、私钥、VPN 密码、固定 IP 和当前路由策略，不重置密码或策略；旧证书不被吊销（Easy-RSA `renew` 仅归档旧证书），但已过期即被服务器拒绝，续期成功后须下载新配置并重新导入客户端才能连接。

临时证书仅在已过期时由门户 `POST /me/certificates/{id}/renew` 续期，不接受 `validity_days`（否则返回 `409 TEMP_CERT_VALIDITY_IMMUTABLE`），未过期返回 `409 TEMP_CERT_NOT_EXPIRED`；续期按后台当前 `temp_cert_validity_hours` 与 `temp_cert_allowed_routes` 更新有效期和路由策略，沿用原 CN、私钥与自动生成密码。临时证书禁止修改名称、密码、路由策略、轮换或重签，统一返回 `409 CERTIFICATE_TYPE_IMMUTABLE`；过期提示为“临时证书过期后无法连接，请及时关注并续期。”，不能申请重签。临时证书因密码不可修改，门户与后台可重复查看初始密码（`GET /me/certificates/{id}/vpn-credential/initial-password`、`GET /certificates/{id}/vpn-credential/initial-password`），不消费密码、响应 `no-store` 并写审计。

密钥轮换生成新 CN 和新私钥，默认沿用现有 VPN 密码；只有管理员明确选择密码重置时才生成新密码。管理员可在证书列表/详情手动设置或自动生成新密码，用户可在门户输入当前密码、新密码和确认密码修改本人证书密码。修改或重置后旧初始密码密文清空并标记 `changed`，VPN 认证立即使用新密码。

### 12.5 连接采集与重启对账

代理启动时读取 OpenVPN epoch 和状态 → 将活动连接与数据库 session 对比 → 匹配现存连接并补录重启窗口内的推断事件 → 监听本机连接钩子队列 → 定时样本 up/down bytes → 断开事件关闭 session → PostgreSQL 聚合流量。代理/数据库中断后恢复时先对账再更新实时视图，事件 idempotency 防重复；无法确定的时间或证书映射保留置信度。

### 12.6 配置/网络应用与回滚

读取版本 ETag → 校验结构化字段、地址和网络约束 → 生成候选文件及 diff/影响预览 → 做目标版本预检 → 创建配置/规则快照 → operation 记录 checkpoint → 代理应用 → 读取 OpenVPN/management/NAT 实态 → 健康通过后提交版本。任何失败恢复旧版并复验；恢复本身失败时标为 manual_recovery_required，生成严重告警并保留受限 runbook 数据。

更新全局默认策略只保存默认值供后续签发；批量应用到已有证书的策略，须按证书逐一生成差异、应用 CCD 并记录结果，不能将该动作并入保存默认值。服务配置预检须拒绝会让全局路由/DNS覆盖单证书策略的无条件推送。

### 12.7 备份与恢复

备份任务先取得全局变更锁并暂停证书、CCD、配置和网络写任务，采集同一 backup ID 下的数据库快照、PKI/CCD/配置版本及各自校验摘要，再生成受限加密归档，记录清单和一致性结果后恢复写入；失败则标记不完整并清理未完成临时归档。恢复先验证来源、校验摘要和目标版本，要求维护窗口与二次确认，再按数据库/PKI/CCD/服务配置的有序 runbook 恢复、对账和健康验证；不从不完整快照中自动猜测目标状态。

## 13. 安全、审计与故障恢复

- **信任边界：**浏览器只访问 HTTPS 管理入口；Go API 无高权限 PKI/网络写挂载、无 Docker socket；控制代理独占 management 访问并拥有完成固定操作所需最小权限。若用 Unix socket，验证 socket 文件属主/组/权限和同机容器边界。management TCP 无认证时只绑定受保护的网络命名空间/本地接口，代理为唯一授权客户端。
- **访问控制：**所有 API 与下载资源服务端鉴权；默认拒绝；普通用户按对象 `user_id` 归属校验，`user_id IS NULL` 的独立证书只允许管理员操作；管理角色只能二值 admin/user，不隐含用户组。路由/DNS策略、证书签发和 CCD 写入仅管理员可用。登录限速、CSRF、会话撤销、安全响应头、CORS 同源、请求体/分页大小限制。Prometheus 指标不公开或包含高基数个人身份数据。
- **外部调用：**固定程序绝对路径、固定子命令、结构化参数和强校验；不执行 `bash -c`。禁止用户控制路径、CN 字符、CID、文件名或 Shell 元字符；命令输出按 allowlist 脱敏。限制执行时间、资源和并发；CA、配置及防火墙操作使用互斥。
- **秘密：**CA/客户端私钥只在权限受限的文件系统；客户端 key 不进数据库、日志、审计、错误追踪、前端 localStorage 或缓存。下载配置流量 TLS/no-store，记录元数据但无内容。管理密码只存专用哈希。备份 PKI/数据库加密并限制读取。
- **审计：**登录成功/失败、密码重置、角色/账号状态、独立证书签发、证书和证书、每版路由/DNS策略差异、IP/CCD、配置/NAT、断开/重启、管理员或用户下载、备份/恢复、告警处理、用户/证书删除请求、回收站恢复与永久删除均记录 actor、action、目标、时间、request ID、结果和脱敏差异；不记录私钥或完整配置。数据库审计 append-only 逻辑权限；保护审计导出和保留期。
- **原子性与对账：**PostgreSQL 事务不能与 Easy-RSA/文件系统/防火墙构成分布式事务；以 operation 状态机、step checkpoint、互斥锁、原子文件替换、组件回读、补偿动作和人工恢复状态表达真实结果。业务页始终区分期望状态与实际状态。
- **失效默认：**数据库不可用时拒绝证书/网络/配置等写操作并禁用敏感下载；代理不可用时在线状态未知，拒绝依赖实时快照的断开操作；CRL 发布失败不得把证书标为“撤销完成”；回滚未验证不能显示成功。
- **版本安全：**锁定 Go/前端/容器依赖版本，CI 检查依赖漏洞和镜像源；Docker 镜像采用固定 tag/digest 与可追溯构建。Node/Vue 的实际 LTS/支持状态在开发启动时从官方发布政策重新核验。

## 14. 功能优先级与实施顺序

| 优先级/阶段 | 范围 | 交付/退出条件 |
|---|---|---|
| 阶段 0：基线确认（P0 前置） | 只读核验部署；PKI 副本验证 Easy-RSA 3.2.5 issue/renew/rotate/revoke/CRL；验证 OpenVPN 2.7.10 management 字段、CID 断开、钩子、配置预检/重启；在本机副本验证 CCD 按 CN 推送全流量/指定路由/DNS 及目标客户端实收；核对既有全局 push、NAT/CCD；设计 staging 和回滚点 | 形成实态差异表、无生产写操作；确认全局推送不与单证书策略冲突，所有阻断项有结论 |
| P0-A：身份和数据底座 | 新 API 架构/路由封闭、本地登录、用户角色与账号生命周期、PostgreSQL schema/migration、会话、审计、代理协议、operation worker | 未登录/普通用户越权拒绝；服务重启后数据和任务可恢复 |
| P0-B：用户、证书、证书、路由策略核心 | 现有 PKI/CCD 只读盘点和废止清单；新 PKI/CCD 初始化；用户多证书与独立证书、单证书、签发时全流量/指定网段/DNS策略版本、基本签发/续期/吊销/换钥、CRL 核验、固定 IP、在线/历史连接、配置下载及用户门户 | 新证书、新 IP、用户证书/独立证书映射正确；全流量/指定网段实际 CCD 与读回一致；旧资产不被误导入；失败任务可追踪；小范围试运行 |
| P0-C：服务基础运维 | 健康页、日志只读、全局默认路由/DNS与 NAT覆盖、配置结构化读取/有限变更、预检/版本/回滚、受控重启、数据库/PKI/CCD/配置备份和校验/恢复 runbook、基本诊断 | 恢复演练和配置回滚达标；路由策略与 NAT/全局配置不冲突；管理员可安全值守 |
| P1：增强运营 | 上传下载速率、日周月聚合、排行、异常流量提示、站内告警规则/处理、批量用户和证书、配置模板、地址池使用率视图、网络预览 | 统计精度/时区/保留策略通过验收；批处理逐项可恢复 |
| P2：后续评估 | 邮件/Webhook、多节点/HA、复杂 QoS、外部身份认证等不在当前实现计划；待业务及架构重新立项 | 本期无实现承诺；集群/Kubernetes/MFA/API Token 均不纳入当前设计 |

推荐实施顺序：实态/兼容验证（含单证书路由/DNS推送）→ 身份授权与任务审计 → 旧 PKI/CCD 只读盘点及废止清单 → 新 PKI、独立/用户证书、路由策略版本与证书代理 → 连接采集和自助门户 → 全局默认/路由白名单、NAT 与配置受控应用 → 告警统计 → 运维备份恢复演练和逐步开放。公网/内网入口未增加服务端鉴权前，不开放普通用户门户。

## 15. 工作量估算

以下估算是规划范围，不是实施承诺。假设一名熟悉 Go、Vue、PostgreSQL 和 Docker 的全职开发工程师，部署/网络管理员阶段性参与；包含设计范围的实现、必要集成验证和迁移准备。阶段 0 后根据实态更新。

| 阶段 | 人日 | 工作内容/不确定因素 |
|---|---:|---|
| 阶段 0 基线、组件副本验证、迁移方案 | 5–8 | 收集实际有效配置、Easy-RSA/management/NAT、验证单证书 CCD 推送与客户端实收、确定 staging；生产只读 |
| P0-A 本地账号、安全 API、PG、审计/任务、代理骨架 | 16–23 | 老路由迁移和隔离、角色/会话、migration、worker、审计、前端基础 |
| P0-B 用户/独立证书、证书、路由策略、CCD/IP/连接/门户 | 23–33 | 旧 PKI/CCD 只读盘点及废止清单、新 PKI/地址初始化、独立证书与路由策略版本、全流量/分流预览和 CCD 回读、CRL 对账、会话采集与配置下载 |
| P0-C 服务配置、受管网络、日志/重启/备份/诊断 | 15–23 | 全局默认/白名单与 NAT 覆盖预检、受限配置 schema、回滚、iptables 适配、恢复 runbook；高度依赖实测部署限制 |
| P1 统计聚合、站内告警、批量操作、模板 | 10–16 | 数据采样/保留、批处理 UI 和逐项重试 |
| 集成、迁移演练、权限/恢复验收 | 9–14 | staged upgrade、独立证书/策略权限、全流量/分流实收、失败注入和恢复演练 |
| **P0 合计（阶段 0 + P0 + 集成）** | **68–101** | 不含 P1 |
| **P0 + P1 合计** | **78–117** | 单实例范围；规格字段、告警阈值、RPO/RTO 和保留期未决会调整 |

估算明显高于原设计的 38–58 人日，原因是本需求增加完整本地账号生命周期、用户多证书/独立证书/证书映射、按证书路由策略版本与 CCD 预览/回读、稳定连接/流量历史、批量工作流、告警、备份恢复，以及 API/代理权限边界重构。相比上一版估算，本期主要增量为独立证书和全流量/指定网段策略的签发、回读、实收及异常恢复。最主要风险是旧资产废止和新 PKI/CCD 切换、全局推送与单证书策略冲突、管理接口单客户端与事件完整性、Easy-RSA 文件状态及 OpenVPN/Compose 端口/重启联动。以 1 名开发者粗略计算，P0 约 14–20 周；多人协作不能简单线性缩短，网络/安全验收还会拉长日历时间。

## 16. 测试和验收标准

### 16.1 自动化/集成验证

- **认证/权限：**登录失败统一响应和限速；临时账号过期、禁用、改密后旧会话失效；首个/最后管理员保护；普通用户通过替换 user/device/cert/session ID、分页参数和下载路径均不能读取/操作他人资源，且不能访问、下载、绑定或修改 `user_id IS NULL` 的独立证书；普通用户调用签发、路由策略和 CCD 写入 API 一律拒绝；CSRF 和未登录 API 覆盖。
- **账号导入：**规范化重复用户名、非法角色/日期、缺失字段、超长备注和中途失败均有逐行预览/结果；重放同一幂等批次不重复创建账号。
- **证书上限与归属：**并发创建达到 `certificate_limit_per_user`（默认 3 张）上限时仅允许配置数量；调整全局策略后超限建号/签发立即被拒；独立证书 `user_id IS NULL` 不占用户额度；停用用户不吊销独立证书；停用/删除后保留关联历史；恢复不可使吊销证书重新有效。
- **管理员签发：**手动密码和自动生成密码分别签发成功；签发前必须配置密码方式、有效期、固定 IP 和路由策略；所有步骤成功后才启用凭据和开放下载；凭据加密失败、CCD 失败或策略失败时补偿撤销本次证书、发布 CRL、关闭 `config_ready`、禁用凭据并标记任务失败，不出现“证书已生效但任务成功显示失败”的残留。
- **用户申请与审批：**申请表保存密码方式、有效期、固定 IP、访问网段和路由模式；用户原始固定 IP 与访问网段分别保存为 `requested_fixed_ip` / `requested_route_cidrs`，审批修改不会覆盖原始要求。手动密码申请时加密保存，自动密码签发时生成；管理员审批可修改有效期、固定 IP、路由模式、访问网段、DNS、证书名和平台，密码方式与密码内容只读；审批通过后使用审批后的配置签发。固定 VPN IP 是隧道地址，不写入访问网段且不参与覆盖判断。
- **证书 VPN 密码：**管理员查看未修改初始密码并写审计；管理员手动设置或自动生成新密码后旧密文清空、状态为 `changed`；用户使用当前密码、新密码和确认密码修改本人证书密码；修改或重置后 VPN 认证立即使用新密码；所有有效证书缺少可用凭据时拒绝连接；吊销、证书停用、账号到期自动禁用凭据。
- **证书下载：**管理员和用户按归属下载当前有效证书；无权证书、已吊销证书、`config_ready=false`、凭据未就绪或策略/CCD 未应用时拒绝下载；下载响应 `no-store`，审计不含证书内容或密码。
- **续期与轮换：**续期仅在证书已过期后允许（未过期返回 `409 CERTIFICATE_STATE_INVALID`）；已过期证书的新到期时间 = 当前时间 + 续期天数，回读真实 `not_after` 写库，续期成功后须下载新配置并重新导入；续期保留 CN、私钥、密码、固定 IP 和当前路由策略版本；密钥轮换在有效/即将到期/已过期时均可主动操作，生成新 CN 和私钥，复用当前路由策略版本，默认沿用密码，明确重置时才替换。
- **通知中心：**待审批/已处理申请、认证、告警、任务均形成快照并保留历史；已读与已处理独立，按管理员隔离；单条/全部已读、单条删除、清理已处理符合限制；原业务记录被处理后仍可查看历史，源记录不存在时给出提示；重新进入待处理会恢复未读；保留期只清理超期已处理通知，待处理通知始终保留。
- **PKI：**在 Easy-RSA 3.2.5 专用副本验证无用户独立证书签发、签发时带策略版本、续期保留密钥、密钥轮换使用新密钥、部分步骤失败、重复请求、CRL 签名/时间/吊销 serial 核对、备份恢复及下载封禁。真实生产 CA 不作为测试环境。
- **IP/CCD：**并行申请同一地址只有一方成功；越界/保留/冲突拒绝；固定 IP 与有效路由/DNS策略原子写入同一目标 CN，回读失败后 IP、策略版本和文件恢复一致；修改一个证书的策略不影响其他 CN；现有 CCD 只读盘点结果不会被误导入为有效分配。
- **路由策略：**列表和详情显示“路由策略”；查看抽屉展示当前生效版本、模式、网段、DNS、来源和生效时间以及版本历史；修改默认加载当前策略，预检通过后创建不可变版本；既有连接标记为待重连，不伪报即时生效。已有当前策略版本的证书在签发向导第 2 步只读复用该版本，同时提交策略正文时仍以版本内容为准；无版本证书首次签发可配置策略并冻结为首个版本；`failed` / `manual_recovery_required` 版本禁止复用，`pending` 可复用。
- **全流量/指定网段：**结构化策略验证拒绝原始指令、未知字段、split 中的 `0.0.0.0/0`、非法/保留 CIDR、未批准 DNS 和不满足 VPN 冲突规则的条目；全流量与指定网段证书各自获得正确 CCD，服务端基础配置无无条件全局 `redirect-gateway`/业务路由/DNS 干扰；缺失 NAT 覆盖时拒绝或明确告警；策略变更只更新目标 CN，备份/回读/回滚一致，既有连接在断开重连前不伪报为新策略；在目标客户端平台实收验证 IPv4 路由与 DNS，保留 IPv6 行为记录。
- **连接/流量：**management 输出 fixture 和目标版本验证、计数方向映射、epoch 重置、短会话/轮询漏采、代理/DB 中断重连对账、重复钩子幂等、未知断开时间标注；采样间隔模拟证明速率公式和日周月界线。
- **断开：**目标证书一个 CID、同 CN 多连接、CID 消失/复用、代理断开、management 超时/错误回复，均能确认影响范围且不伪报成功。
- **配置/网络：**非法字段、未知 OpenVPN 指令、端口/子网/路由重叠在预检阶段拒绝；应用健康检查失败恢复旧配置；NAT 只改应用自有链；宿主 Docker 链保持字节级无变化。
- **操作恢复：**每个多步骤任务在关键 checkpoint 崩溃重启，worker 先读实态再安全续作或转人工；证书已签发但 CCD 失败时下载保持禁用并可补偿重试/吊销；幂等重试不会重复创建证书/覆盖凭据或留下两个固定 IP 的 CCD。
- **备份/恢复：**归档篡改/缺件被校验发现；恢复后核对 users/certificates/certificate_versions、routing_policy_revisions、device_vpn_credentials 与 PKI index、CRL、CCD（固定 IP/路由/DNS）、配置版本、session 和审计；记录达到公司设定 RPO/RTO 的结果。
- **全局策略生效：**越界值和非法证书提醒梯度被拒绝；修改密码最小长度后短密码在管理密码哈希与手动 VPN 密码校验中均被拒；修改会话/登录参数后新登录 Cookie `Max-Age` 与锁定阈值同步变化；修改证书提醒梯度后 ExpiryWorker 按各阈值产出告警并按最大阈值关闭超窗告警；设置保留期后 `RetentionWorker` 清理过期审计/连接/备份与归档目录，设为 0 时停止对应清理；关闭 `registration_enabled` 后注册接口拒绝新用户注册且登录页不再展示注册入口，开启后立即恢复。
- **敏感数据：**扫应用日志、审计、错误、APM、浏览器缓存/存储和数据库普通字段，确认无明文密码、私钥、完整 `.ovpn` 或 session cookie；只有受限初始密码接口在 `initial` 状态返回明文且写审计，临时证书初始密码接口可重复查看但同样受鉴权、`no-store` 与审计约束；下载响应 `no-store`。
- **临时证书快捷申请：**配置开关、开放网段、有效期（小时）和每用户配额保存后立即生效；禁用、开放网段为空、配额超限或凭据加密密钥未就绪时明确拒绝并返回对应错误码；快捷申请返回 `202 Accepted`，签发成功后 CN 为 `<base>-temp-<6 位随机字母数字>`、密码自动生成且不可修改、路由来源为 `temp_cert_config`；临时证书过期后仅能续期，不能改名、改密、改路由、轮换或重签，过期提示为“临时证书过期后无法连接，请及时关注并续期。”，门户与后台可重复查看凭据。
### 16.2 业务验收

1. 管理员能本地创建、调整角色、设置期限、停用/恢复、重置密码、批量导入账号并查看其证书；门户登录密码与证书 VPN 密码互不影响。
2. 一个账号可拥有多台普通 VPN 证书（最多 3 台）；独立证书可不绑定用户、不占额度且只由管理员管理；临时证书使用独立配额（默认每用户 1 张），符合条件免审批快捷签发，每台证书有独立 CN/serial、VPN 用户名密码和生命周期。账号停用/到期只处置其归属证书，独立证书保持独立。
3. 管理员可直接签发独立证书，无需先创建用户；签发前能集中设置手动或自动生成密码、有效期、固定 IP 和路由策略，预览有效配置后完成签发；签发成功列表可随时下载证书；续期、轮换、批量/单个吊销均核对 PKI index、serial、CRL、在线连接和配置下载资格。
4. 用户申请时可设置密码方式、有效期、固定 VPN IP、访问网段和路由模式；原始访问网段独立保存，审批修改不会覆盖。默认策略已包含申请网段时提示“已覆盖，无需重复添加”，相邻或重叠策略网段按区间并集计算，合并后覆盖完整申请网段也视为已覆盖；全流量模式覆盖所有申请网段。用户可提交未覆盖网段，管理员审批必须调整策略覆盖或填写例外说明，否则返回 `POLICY_ROUTE_COVERAGE_REQUIRED`；例外说明写入审计。管理员审批可修改除密码外的配置，审批通过后按审批配置签发，签发任务创建失败返回 `DEVICE_REQUEST_AUTO_ISSUE_FAILED` 409，不得返回假成功；自动密码在门户一次性展示，手动密码沿用用户申请值。
5. 管理员可在证书列表/详情查看未修改的初始密码、手动设置新密码或自动生成新密码；用户可在门户修改本人证书 VPN 密码；修改或重置后旧密码隐藏并标记“已修改”，VPN 连接立即使用新密码。所有有效证书必须有可用证书 VPN 密码才能连接。
6. 续期仅在证书已过期后允许（未过期返回 `409 CERTIFICATE_STATE_INVALID`）；已过期证书的新到期时间 = 当前时间 + 续期天数，续期成功后须下载新配置并重新导入；续期保留密码、固定 IP 和路由策略；密钥轮换在有效/即将到期/已过期时均可主动操作，默认沿用密码，明确重置时才替换。
7. 路由策略可预览、预检、应用和回滚；列表和详情统一显示“路由策略”，查看界面展示当前策略与版本历史，修改界面默认加载当前策略；签发、续期、轮换和审批后签发统一复用当前不可变策略版本。固定 VPN IP 是隧道地址，不参与访问网段覆盖判断；用户申请要求与审批最终配置同时展示，差异高亮。全流量与指定网段互不干扰，全局配置不会无条件覆盖单证书策略，NAT 不覆盖时明确提示或阻断；策略变更后清楚显示“已应用、待重连”，不误报既有会话即时生效。
8. 活动列表和历史页区分实时快照、实测事件和对账推断，展示来源 IP、VPN IP、连接时长、字节量及最后采集时间；流量历史在服务重启后存在。
9. 用户门户只能查看本人绑定证书的状态、历史、统计和证书期限；普通证书可修改证书名、证书 VPN 密码、提交新增/重签申请，不能自行签发或看到独立证书；临时证书可免审批快捷申请、到期续期和重复查看自动生成密码，不能改名、改密、改路由、轮换或重签，过期提示为“临时证书过期后无法连接，请及时关注并续期。”；仅本人有效证书可下载配置。
10. IP 池占用数、静态分配唯一性、冲突检测及 CCD/数据库读回一致；固定 IP、路由策略和密码状态在签发、续期、轮换后符合预期。
11. 全局默认路由、地址池、NAT 与服务配置可预览、预检、应用、回滚并保存版本差异；保存默认值不会静默批量改写已有证书。
12. 日志、重启、任务、告警、备份/校验/恢复与诊断按角色限制；诊断仅固定检查；无通用 Shell/配置命令输入框。
13. 所有敏感写操作及下载（含独立证书签发/配置下载、初始密码查看和路由策略变更、用户/证书删除、回收站恢复和永久删除）有审计 actor、时间、目标、结果；API/代理/数据库/服务异常不会报告假成功。
14. 用户和证书删除后不出现在常规列表和门户，但出现在“运维管理 → 回收站”；删除任务先禁用访问、撤销有效证书、发布 CRL 并断开会话，全部成功后才移入回收站。恢复用户还原删除前账号状态并连带恢复证书资料，证书保持停用且需重新签发后才能连接；恢复单台证书同样不恢复证书和凭据。
15. 永久删除释放用户名，清除登录/VPN 凭据、证书申请、策略、连接流量和地址分配，保留匿名化用户/证书墓碑、证书 serial 与吊销历史及审计；接口仅管理员可访问，非法类型、重复操作、不存在对象返回明确错误。
## 17. 技术风险及待确认事项

### 17.1 风险

| 风险 | 影响 | 缓解/退出条件 |
|---|---|---|
| 生产实际配置与仓库/部署文档不一致 | 管理台错误展示或配置重写导致断连 | 阶段 0 只读采集实际 Compose 展开值、启动参数、配置、客户端实收 DNS/路由和 NAT，确认后才导入期望状态 |
| 既有证书/IP 不保留，旧 PKI/CCD 用户归属不完整 | 切换时旧客户端失去连接，新证书/IP 重新分配可能造成中断 | 只读盘点形成废止清单；新平台为用户逐证书签发和分配；制定通知、切换、旧凭据停用的实施步骤并先在 staging 演练 |
| 服务端全局 `push redirect-gateway`、路由或 DNS 与单证书策略并存 | 分流客户端继承全局全隧道，CCD 难以可靠取消，可能断网或流量绕过预期路径 | 阶段 0 盘点并移除受管基础配置中的无条件全局推送；由每 CN 的 CCD 物化有效策略；仅在 2.7.10 副本和目标客户端验证通过后开放，验证不通过则阻断多策略上线 |
| 不同客户端对推送路由/DNS/redirect-gateway 的执行差异及 IPv6 旁路 | 用户误以为全流量已完全走 VPN，或指定网段/DNS 未按预期工作 | 首期只承诺 IPv4 默认路由；在目标桌面/移动客户端上实收验证路由与 DNS，界面标明平台与重连要求；IPv6 未验证前不宣称覆盖，按实收结果提示或由管理员受控关闭 |
| 独立证书无用户归属，可能成为被遗漏的长期有效凭据 | 人员或用途变化后未及时吊销，留下无主访问入口 | 独立证书单独筛选、到期提醒、使用审计和明确责任人备注；删除任务先撤销有效证书、发布 CRL 并断开会话，成功后移入回收站；证书操作冲突或失败时保持不可连接并留在普通列表，由管理员处理；可选绑定/解绑仅管理员显式操作并校验额度与下载权 |
| 固定首登密码 `admin123456` 且密码最小长度为 6 位 | 初始管理账号容易被猜测或撞库 | 仅用于首次受限部署；管理端口先限于受控内网；首次登录强制修改，初始化密码不得进入镜像、源码和日志；登录限速与告警 |
| Easy-RSA 跨文件操作无原生事务；renew 与 revoke 后状态/私钥文件处理易误判 | 证书状态分裂、错误恢复或 PKI 损坏 | 只在精确版本 PKI 副本验证；operation checkpoint；备份/串行化/实态核验 |
| status/management 输出与脚本字段在 OpenVPN 2.7.10 有版本差异 | 漏记连接/流量、断错客户端 | 版本 fixture + 实例解析测试；唯一 management 客户端；未知数据明确降级 |
| OpenVPN 事件钩子行为、排队时序和退出码影响未验证 | 隧道连接受采集失败影响或历史不全 | 钩子异步本机队列、限时；验证脚本执行模型；保留轮询对账和置信度 |
| CID 重用或同证书多会话 | 误断会话 | 对最新快照二次确认 epoch/CID/CN/IP；失败时停止并提示 |
| PostgreSQL 与 PKI/文件/防火墙不共享事务 | 页面状态和组件实态不同 | 期望/实态分离、任务 checkpoint、回读、补偿、人工恢复告警 |
| PostgreSQL 长时间不可用时账号到期任务无法调度、站内告警无法持久化，已发放 VPN 证书可能仍可连接 | 过期/停用用户的 VPN 权限回收延后 | 管理操作和配置下载 fail closed；独立健康探针交给主机/外部监控；DB 恢复后先补跑过期扫描。业务需接受恢复前的延迟窗口，或另行建设独立于 DB 的代理到期清单 |
| 管理容器当前共享 OpenVPN 网络并挂载 PKI，18080 面向全部接口 | API 攻陷带来证书控制风险 | 架构迁移后 API 去掉共享 namespace/PKI mount；TLS/网络限制；代理最小权限 |
| Compose 网络命名空间和容器重建的生命周期耦合 | Web 暴露/代理状态随服务操作失效 | 新网络边界和受控 Compose 适配器须 staged 验证；无 Docker socket |
| 旧管理 UI 页面/API 未鉴权 | 上线迁移期间继续暴露写能力 | 新入口部署前封闭旧路由/限制网络；切换检查旧 URL 与 metrics 绕过 |
| 使用部署服务器直接调试生产目录 | 测试操作误触生产 PKI、CCD、配置或网络 | 服务器仅用于只读核验和隔离 staging；staging 使用独立 Compose 项目、端口、数据库、日志、测试 PKI/CCD；生产变更另行审批 |
| Docker iptables/nftables 和宿主机规则历史复杂 | 路由中断或破坏 Docker 转发 | 只管理专属链；备份/读取 diff；staging/维护窗验收 |
| 凭据及审计/连接数据增长 | 数据库或备份体积增长 | 定义分层保留、索引和样本聚合；容量告警 |
| Go fork 含非必要 Kubernetes 代码与依赖 | 维护面偏大 | 首期保持能构建；后续确认是否删除旧 slave/Kubernetes 支持代码，不为本需求增加该依赖 |

### 17.2 待业务/实施确认

1. 用户确认部署 README/Compose/镜像记录可作为基线；实施前仍须核验 Compose 展开值、管理台/API 监听绑定、容器权限/挂载、管理端口唯一使用情况及 OpenVPN 2.7.10、Easy-RSA 3.2.5 实际镜像内容，最终以现场运行值为准。
2. 已确认现有客户端证书和固定 IP 不保留；实施阶段仍需只读清点 `.2`–`.9`、现有 PKI 对象和未归属项，形成废止清单，不能自动导入。
3. 已确认首个管理员名为 `admin`，初始密码固定 `admin123456`、最小密码长度 6 位（可通过全局策略上调，不可低于 6），首次登录强制改密；管理员初始凭据交付、密码重置交付和应急恢复责任人仍待确定。门户登录密码与证书 VPN 密码独立。默认账号类型、临时账号默认期限（默认 7 天）和每用户证书上限（默认 3 张）由全局策略配置，独立证书不占额度；用户停用/到期仅吊销其归属证书并禁用凭据、断开连接，恢复时重新签发。
4. 已确认管理员签发时设置或自动生成证书 VPN 密码、有效期、固定 IP 和路由策略；用户申请时设置密码方式、有效期、固定 IP、访问网段和路由模式；管理员审批可修改非密码配置，密码方式和内容只读。初始密码未修改前管理员可查看，修改后隐藏并标记已修改。
5. 已确认续期统一约定仅在证书已过期后进行，已过期证书的新到期时间 = 当前时间 + 续期天数，续期成功后须下载新配置并重新导入；密钥轮换默认沿用证书 VPN 密码；证书、CCD、CRL、启用和凭据全部成功后才开放下载。
6. 已确认管理员可上传客户端安装包或配置外部链接、首期仅提供站内告警；连接历史、流量样本、操作审计等保留期限由全局策略配置并由 `RetentionWorker` 自动执行（默认审计 180 天、连接 90 天、备份 30 天，0 表示禁用清理），异地副本和密钥托管方式待确定。
7. 已确认需要支持证书签发时选择继承服务端默认、全流量转发或指定网段并可设置受控 DNS，以及地址池和 NAT；具体动态范围/保留段、默认策略、DNS 地址、路由白名单、NAT 出口接口及目的网段待以部署实态和业务策略核定。README 记录的 DNS 与源码/容器实态不一致，不能仅凭“是”选择其中一组。
8. 已确认采用登录失败限制、异常流量提示及管理员审核新证书/重签申请；证书提醒梯度、登录失败阈值与锁定时长均可在全局策略中调整（默认 30/14/7/1 天、连续失败 5 次锁定 15 分钟），停用/到期立即吊销并断开、恢复时重签，批量吊销/停用无需双人审批。异常流量告警已实现且默认开启：基线倍数、告警下限与绝对上限可在全局策略调整（默认 3 倍、10 Mbps、上限 100 Mbps），防抖为连续两轮命中/正常。
9. 已确认服务未正式投入使用，可接受服务/Compose 重启导致的短时中断；备份支持应用内受限保存或下载加密归档。备份保留期默认 30 天且支持自动清理；RPO/RTO 目标说明字段已下线（`034_drop_rpo_rto_settings.sql`），目标值本身仍待设定；异地副本与加密密钥托管仍待确定。
10. 已确认批量吊销/批量停用不要求双人审批；按单管理员授权、逐项结果、二次确认和审计执行。
11. 阶段 0 须在 OpenVPN 2.7.10 目标镜像和目标客户端平台验证按 CN 的 `redirect-gateway`、路由与 DNS 推送、IPv6 行为及全局推送移除；验证前不开放多策略签发，无法稳定实现的能力按实测结果缩减或明确限制。

## 18. 参考资料和依据

- 原设计文档中的有效内容已合并至本文 v2；交付后仅保留本文作为维护基线。
- 用户提供部署说明（workspace 映射）：`Z:/LinXiuzi/HomeServer/GX3S/openvpn/README.md`，记录 2026-12-17 部署盘点；本轮读取了该文档，没有远程重新检查服务器。
- 当前 fork 源码：`main.go`（路由、CN/证书、management、CCD）、`helpers.go`（命令调用/文件操作）、`certificates.go`（证书和 CRL 相关结构）、`setup/configure.sh`、`setup/openvpn.conf`、`templates/*.tpl`、`docker-compose.yaml`、`Dockerfile.*`、`frontend/package.json`。源码提交基线 `84a48ca...`，并存在本地未提交改动，审查未覆盖。
- OpenVPN Community 2.7 官方手册和 management 接口资料：<https://openvpn.net/community-docs/community-articles/openvpn-2-7-manual/>、<https://openvpn.net/community-docs/management-interface/>。手册说明 `client-kill` 可按 CID 断开实例，客户端连接/断开脚本和环境字段可供事件采集；目标镜像的状态输出、CID 对应和钩子行为仍须测试。
- Easy-RSA 3.2.5 官方续期/吊销说明：<https://github.com/OpenVPN/easy-rsa/blob/v3.2.5/doc/EasyRSA-Renew-and-Revoke.md> 和 3.2.5 [命令实现](https://github.com/OpenVPN/easy-rsa/blob/v3.2.5/easyrsa3/easyrsa)。其说明 `renew` version 4 只续签证书、保留私钥并复制支持的扩展；`revoke-renewed` 可处理续期存储中的证书。目标 PKI 的文件状态仍须副本验证。
- Vue 与 Node 官方维护/发布政策：<https://vuejs.org/about/faq.html>、<https://nodejs.org/en/about/previous-releases>。前端实施时重新选定受支持版本。

---

本文用于功能范围、数据边界和实施规划评审。实现前先完成阶段 0；任何 OpenVPN、PKI、配置和网络变更必须走 operation、审计、预检和回滚设计，并在隔离环境验证。
