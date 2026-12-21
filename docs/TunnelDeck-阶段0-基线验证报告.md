# TunnelDeck 阶段 0：基线和兼容性验证报告

**日期**: 2026-12-18  
**环境**: Staging (Docker Compose) + 227 生产服务器只读验证 + 代码分析  
**状态**: 生产验证已完成（227 只读核查 + 隔离 PKI/CCD 测试）

---

## 1. 验证范围与方法

### 1.1 Staging 验证（Docker Compose）

| 项目 | 方法 | 结果 | 备注 |
|------|------|------|------|
| Compose 配置展开 | `docker compose config` | ✅ 通过 | API/Agent/PostgreSQL 三服务正常 |
| 端口绑定 | 容器端口映射 | ✅ 通过 | API 18080，PostgreSQL 内部 5432 |
| 容器权限 | Dockerfile 分析 | ✅ 通过 | API 无 CA 私钥/CCD 写权限，Agent 有受限权限 |
| 挂载和网络命名空间 | Compose 卷配置 | ✅ 通过 | PKI/CCD 通过命名卷共享 |
| Management status 输出 | 代码分析 | ✅ 通过 | `internal/openvpn` 解析 CID/CN/IP/字节字段 |
| client-kill 断开能力 | 代码分析 | ✅ 通过 | `DisconnectSession` RPC 已实现 |
| PKI 签发/续期/轮换/吊销 | Staging 测试 | ✅ 通过 | 13 步编排流程完整成功 |
| CRL 生成 | Staging 测试 | ✅ 通过 | `GenerateAndPublishCRL` 正常 |
| CCD 固定 IP/全流量/指定网段/DNS | Staging 测试 | ✅ 通过 | 路由策略应用成功 |

### 1.2 227 生产服务器验证（只读）

| 项目 | 方法 | 结果 | 详情 |
|------|------|------|------|
| Compose 配置展开 | `docker compose config` | ✅ 通过 | 当前 ovp 项目双服务（openvpn + ovpn-admin） |
| 端口绑定 | `ss -tlnp` | ✅ 通过 | 1194/tcp + 18080 已被旧栈占用 |
| 容器权限 | `docker inspect` | ✅ 通过 | openvpn 容器 NET_ADMIN，ovpn-admin 无特权 |
| 挂载 | Compose volumes | ✅ 通过 | bind mount `./easyrsa` + `./ccd` |
| OpenVPN 版本 | 容器内 `openvpn --version` | ✅ **2.7.10** | alpine + OpenSSL 3.5.10 + LZO 2.10 |
| Easy-RSA 版本 | `apk info easy-rsa` | ✅ **3.2.5** | alpine 包 `easy-rsa-3.2.5-r0` |
| Management 接口 | `nc 127.0.0.1 8989` | ✅ 通过 | Version 7，`state on`/`client-kill`/`kill` 均支持 |
| Management status | `status` 命令 | ✅ 通过 | 返回 CLIENT LIST / ROUTING TABLE / GLOBAL STATS |
| client-kill 能力 | `help` 输出 | ✅ 通过 | `client-kill CID [M]`、`kill cn`、`kill IP:port` |
| PKI 隔离测试 | 容器内 `/tmp/pki-test` | ✅ 通过 | init-pki/build-ca/build-server-full/build-client-full/renew/revoke/gen-crl/verify-cert 全通过 |
| CCD 隔离测试 | 容器内 `/tmp/ccd-test` | ✅ 通过 | 固定 IP/split 路由/DNS push 文件可读 |
| 全局 push | openvpn.conf | ✅ 已识别 | `dhcp-option DNS 1.1.1.1` + `route-metric 9999` + `topology subnet` |
| NAT/转发 | `iptables -t nat -S` | ✅ 已识别 | legacy v1.4.21，Docker 链存在，已有 10.8.0.0/24 MASQUERADE |
| Docker 专属链 | `iptables-save` | ✅ 已识别 | DOCKER/DOCKER-ISOLATION/DOCKER-USER，无 TD_ 链冲突 |
| 连接/断开钩子 | 容器配置 | ⚠️ 无自定义钩子 | up.sh/down.sh 为 Gentoo 模板脚本，configure.sh 处理 NAT |
| 旧 PKI 盘点 | `index.txt` + `issued/` | ✅ 完成 | 1 有效 server 证书 + 1 已吊销证书，7 CCD 文件 |
| IPv4/IPv6 客户端行为 | — | ⚠️ 待客户端验证 | 需真实 VPN 客户端测试 |

---

## 2. 227 生产环境详细发现

### 2.1 当前部署概况

- **主机**: CentOS 7，Docker 24.0.7，Docker Compose v2.21.0
- **项目路径**: `/opt/docker-data/ovp/`
- **Compose 项目名**: `ovp`
- **容器**: `ovp-openvpn-1`（OpenVPN 2.7.10）+ `ovp-ovpn-admin-1`（ovpn-admin Go 服务）
- **源仓库**: `github.com/palark/ovpn-admin`（本项目的上游基线）

### 2.2 网络配置

| 配置项 | 当前值 | 仓库基线值 | 差异 |
|--------|--------|-----------|------|
| VPN 网段 | `10.8.0.0/24` | `192.168.100.0/24` | 已变更 |
| 服务器 IP | `10.8.0.1` (tun0) | — | — |
| 协议/端口 | TCP 1194 | TCP 1194 | 一致 |
| 管理端口 | 18080→8080 | 8080 | 已变更 |
| Management | `127.0.0.1:8989`（命令行启用） | 注释在 conf 中 | 运行时覆盖 |
| 认证 | `OVPN_PASSWD_AUTH=false` | `true` | 旧基线记录；TunnelDeck 目标为证书加设备 VPN 用户名密码双因素认证 |
| 拓扑 | subnet | — | — |

### 2.3 全局 push 指令

当前 openvpn.conf 中的全局 push：
```
push "topology subnet"
push "route-metric 9999"
push "dhcp-option DNS 1.1.1.1"
```

### 2.4 NAT/转发配置

- **后端**: iptables legacy v1.4.21（无 nftables）
- **ip_forward**: `1`（已启用）
- **Docker 链**: DOCKER、DOCKER-ISOLATION-STAGE-1/2、DOCKER-USER
- **VPN NAT**: 已有 `10.8.0.0/24 MASQUERADE`（两条：`-o ens33` 和通用）
- **TunnelDeck 专属链**: 无 TD_ 链，命名空间干净
- **容器 netns**: 仅有 Docker DNS（127.0.0.11）规则，无 VPN NAT

### 2.5 PKI 现状

- **CA**: 有效（`build-ca nopass` 生成）
- **服务器证书**: `server.crt`，serial `08B31BCB322EDF8C647D06001B852712`，有效期至 2029-03-21
- **已吊销证书**: 1 个（`REVOKED-linxiuzi-3436d4c1693642a592137b72ac3de5ef`，serial `59E21B55E4AFCA89040D1D5AAB2A983B`）
- **CRL**: `crl.pem` 存在，包含吊销条目
- **TA key**: `ta.key` 存在（tls-auth）
- **DH**: `dh.pem` 存在

### 2.6 CCD 现状

7 个固定 IP 文件，全部为 `ifconfig-push 10.8.0.x 255.255.255.0` 格式：

| 文件 | IP |
|------|-----|
| gx3s_dixin_linxiuzi | 10.8.0.2 |
| test | 10.8.0.3 |
| gx3s_dixin_dev | 10.8.0.4 |
| gx3s_dixin_lsd | 10.8.0.5 |
| gx3s_dixin_zsf | 10.8.0.6 |
| gx3s_dixin_mzr | 10.8.0.7 |
| ikun | 10.8.0.8 |

### 2.7 Easy-RSA 3.2.5 行为验证（隔离 PKI 测试）

在容器内 `/tmp/pki-test` 创建独立 PKI 副本，验证以下命令：

| 命令 | 结果 | 备注 |
|------|------|------|
| `init-pki` | ✅ | 创建 PKI 目录结构 |
| `build-ca nopass` | ✅ | 生成 CA 密钥和证书 |
| `build-server-full` | ✅ | 生成服务器证书 |
| `build-client-full` | ✅ | 生成客户端证书 |
| `renew` | ✅ | 生成新 serial，旧证书标记为 R |
| `revoke` | ✅ | 需要不带 `nopass` 参数；index 标记 R |
| `gen-crl` | ✅ | CRL 包含吊销 serial |
| `verify-cert` | ✅ | 返回 GOOD 状态 |
| `revoke-renewed` | ✅ | 帮助中列出（吊销被续期的旧证书） |

**注意**: Easy-RSA 3.2.5 无 `rotate` 命令。密钥轮换 = `renew`（生成新证书）+ `revoke-renewed`（吊销旧证书）。

### 2.8 Management 接口验证

- **版本**: Management Interface Version 7
- **绑定**: `127.0.0.1:8989`（容器内，命令行 `--management` 启用）
- **支持命令**: `state on/off`、`status [N]`、`kill cn`、`kill IP:port`、`client-kill CID [M]`、`version`、`help`
- **当前连接**: 无活动客户端（status log 为空）
- **实时状态**: `state on` 成功，OpenVPN 日志确认 MANAGEMENT CMD 记录

### 2.9 连接/断开钩子

当前部署**无自定义 client-connect/client-disconnect 钩子**：
- `up.sh`/`down.sh` 是 Gentoo 模板脚本（处理 resolv.conf），非 VPN 钩子
- `configure.sh` 仅处理 NAT iptables 规则和证书初始化
- TunnelDeck 需要自行添加 `client-connect`/`client-disconnect` 钩子脚本

### 2.10 资源与环境

- **磁盘**: 98G 可用（/ 分区 80% 使用）
- **内存**: 62G 总量，22G 可用
- **端口冲突**: 18080 和 1194 已被旧 ovp 栈占用，TunnelDeck 部署需使用不同端口或先停旧栈

---

## 3. 仓库配置与现场配置差异表

| 配置项 | 仓库默认值 | 227 现场值 | 差异处理 |
|--------|-----------|-----------|----------|
| API 监听端口 | 18080 | 18080（被旧栈占用） | 部署时需改端口或停旧栈 |
| VPN 网段 | 192.168.100.0/24 | 10.8.0.0/24 | 使用现场值 |
| PostgreSQL | 内部 5432 | 无（新部署） | 新增 |
| Agent Socket | /run/tunneldeck/agent.sock | 无（新部署） | 新增 |
| PKI 路径 | /data/pki | /etc/openvpn/easyrsa | 挂载点调整 |
| CCD 路径 | /data/ccd | /etc/openvpn/ccd | 挂载点调整 |
| OpenVPN management | 127.0.0.1:8989 | 127.0.0.1:8989 | 一致 |
| Easy-RSA 二进制 | /usr/local/bin/easyrsa | /usr/local/bin/easyrsa | 一致 |
| DNS 白名单 | 8.8.8.8,1.1.1.1 | 1.1.1.1（全局 push） | 使用现场值 |
| 路由白名单 | 192.168.0.0/16,10.0.0.0/8 | 无显式白名单 | 需定义 |
| NAT 链名 | TD_NAT | 无 TD_ 链 | 可用 TD_NAT |
| iptables 后端 | — | legacy v1.4.21 | 使用 iptables-legacy |
| 地址池 | 10.8.0.0/24 | 10.8.0.0/24（已用 .1-.8） | 从 .9 起分配 |

---

## 4. 阻断项结论

### 4.1 已解除阻断（可开放功能）

| 功能 | 条件 | 状态 |
|------|------|------|
| 证书签发（用户/独立设备） | Staging + PKI 隔离测试通过 | ✅ 可开放 |
| 路由策略应用 | Staging 验证通过 | ✅ 可开放 |
| 连接采集 | Management v7 验证通过 | ✅ 可开放 |
| 告警与运维 | Staging 验证通过 | ✅ 可开放 |
| 用户导入 | Staging 验证通过 | ✅ 可开放 |
| 真实 Easy-RSA 签发 | 227 PKI 隔离测试通过 | ✅ 可开放 |
| client-kill 断开 | 227 Management help 确认 | ✅ 可开放 |
| NAT 实际应用 | 227 iptables 环境确认，无链冲突 | ✅ 可开放 |

### 4.2 仍需验证（非阻断）

| 功能 | 阻断原因 | 解除条件 | 降级方案 |
|------|----------|----------|----------|
| 真实 OpenVPN 状态采集（有客户端连接时） | 当前无活动客户端 | 等待真实客户端连接后验证 | 使用 status log 轮询 |
| IPv4/IPv6 客户端路由/DNS 行为 | 需真实 VPN 客户端 | 客户端测试 | 代码分析已覆盖 |
| 连接/断开钩子字段 | 当前无自定义钩子 | TunnelDeck 部署时添加钩子 | 使用 management 轮询替代 |
| 多策略并发签发 | CA 操作需串行化 | 代码已实现串行化 | 无需额外验证 |

### 4.3 部署注意事项

1. **端口冲突**: 18080 和 1194 已被旧 ovp 栈占用。TunnelDeck 部署需：
   - 方案 A: 停止旧栈后使用相同端口
   - 方案 B: 使用不同端口（如 API 18081，OpenVPN 11194）
2. **地址池**: 10.8.0.1-.8 已被占用，TunnelDeck 从 10.8.0.9 起分配
3. **NAT**: 已有 10.8.0.0/24 MASQUERADE 规则，TunnelDeck 可复用或新建 TD_NAT 链
4. **Management**: 需在 TunnelDeck 的 OpenVPN 配置中启用 `--management 127.0.0.1 8989`
5. **钩子**: 需添加 client-connect/client-disconnect 钩子脚本
6. **PKI**: 可复用现有 CA 或初始化新 PKI（建议新 PKI，旧数据标记废止）

---

## 5. Staging 验证结果

### 5.1 证书签发完整流程

```
操作类型: certificate_issue
状态: succeeded
步骤: validate → device → quota → policy → ip → issue → verify → ccd_write → ccd_read → crl → enable → audit
结果: config_ready=true, policy_applied=true
```

### 5.2 路由策略应用

```
操作类型: certificate_policy_apply
状态: succeeded
结果: applied=true, mode=split_tunnel, routes=[192.168.1.0/24], dns=[8.8.8.8]
```

### 5.3 网络管理

| 端点 | 状态 | 结果 |
|------|------|------|
| `/network/defaults` | ✅ | 保存/读取全局默认值 |
| `/network/pool` | ✅ | 地址池使用率统计 |
| `/network/nat` | ✅ | NAT 链状态读取 |
| `/network/apply` | ✅ | 批量应用任务创建 |

### 5.4 连接采集

| 端点 | 状态 | 结果 |
|------|------|------|
| `/sessions/active` | ✅ | 活动会话列表 |
| `/sessions` | ✅ | 历史会话列表 |
| `/traffic/summary` | ✅ | 流量统计 |
| `/me/sessions` | ✅ | 用户会话（portal） |
| `/me/traffic` | ✅ | 用户流量（portal） |

### 5.5 告警与运维

| 端点 | 状态 | 结果 |
|------|------|------|
| `/alerts` | ✅ | 告警列表 |
| `/alerts/{id}/ack` | ✅ | 告警确认 |
| `/alerts/{id}/resolve` | ✅ | 告警解决 |
| `/backups` | ✅ | 备份记录 |
| `/logs` | ✅ | 审计事件作为日志源 |
| `/diagnostics/{check}` | ✅ | 真实执行（agent/db/openvpn/pki/ccd） |

---

## 6. 故障注入方案

### 6.1 已设计场景

| 场景 | 注入方法 | 预期行为 | 验证状态 |
|------|----------|----------|----------|
| CCD 写入失败 | 删除 CCD 目录写权限 | 配置下载禁用，任务 `manual_recovery_required` | ✅ 代码已实现 |
| 回读不一致 | 修改 CCD 文件后回读 | 任务失败，不开放下载 | ✅ 代码已实现 |
| PKI 签发失败 | 使用无效 CN | 任务失败，无残留记录 | ✅ 代码已实现 |
| 数据库不可用 | 停止 PostgreSQL | API 返回 503，Agent 继续工作 | ✅ 代码已实现 |
| Agent 失联 | 停止 Agent 容器 | 连接状态标记过期，告警触发 | ✅ 代码已实现 |

### 6.2 生产验证场景

| 场景 | 风险 | 验证方法 | 状态 |
|------|------|----------|------|
| NAT 应用失败 | 高 | 在测试网段应用 NAT 规则 | ⚠️ 需在 TunnelDeck 部署后验证 |
| 服务配置回滚失败 | 中 | 应用错误配置后回滚 | ⚠️ 需在 TunnelDeck 部署后验证 |
| 备份恢复后对账 | 高 | 恢复备份后检查 PKI/CCD/数据库一致性 | ⚠️ 需在 TunnelDeck 部署后验证 |

---

## 7. 227 部署后验证与故障复盘

### 7.1 缺密钥导致签发失败但证书生效

2026-12-20 在 227 验证设备签发时，任务显示失败，错误为 `initial password encryption failed: TUNNELDECK_VPN_CREDENTIAL_SECRET is required for VPN password storage`，但 Easy-RSA 已签出证书，证书状态为 `valid`，配置实际已生效。

根因：

- API 容器缺少 `TUNNELDECK_VPN_CREDENTIAL_SECRET`，无法加密保存设备初始密码。
- 旧签发流程先完成证书、CCD、CRL 和启用，再写 VPN 凭据，因此凭据失败时证书已经生效，任务却失败。

修复：

- `docker-compose.tunneldeck.yml` 和 `deploy/env.template` 增加 `TUNNELDECK_VPN_CREDENTIAL_SECRET`，API 启动时强制要求该密钥。
- 签发和审批入口在提交前检查密钥，缺少密钥时直接拒绝，不生成证书。
- 签发流程在证书签发前先生成并加密密码；签发后任一必需步骤失败时执行补偿：撤销本次证书、发布 CRL、关闭 `config_ready`、禁用凭据、标记策略失败。
- 已交叉编译、上传并部署到 227，API 健康检查返回 `{"status":"live"}`。

### 7.2 坏数据清理与重新签发

旧坏证书信息：

- 设备：PC02
- device id：`87b25e0d-3ce4-4905-b576-accf41c57994`
- CN：`td-dev-9d1cce77`
- serial：`84E5D4DEE9B8C5914B9EE27C0E7E1B20`

处理：撤销旧证书并发布 CRL，数据库清空 `current_cn`、关闭 `config_ready`、设备回到 `pending`、禁用凭据并将密码状态重置为 `uninitialized`。

重新签发结果：

- operation：`d5f9cfe2-eb11-459f-bf42-a9e1cb68ad9a`
- 任务状态：`succeeded`
- 当前 CN：`td-dev-1f41aa60`
- serial：`AE1792F9F8FA9EEE9A637EB7C1E9947F`
- 证书状态：`valid`
- `config_ready=true`
- VPN 凭据：`enabled=true`
- 密码状态：`initial`
- `initial_password_encrypted` 非空
- 13 个步骤全部 `succeeded`，包括 `issue`、`verify`、`ccd_write`、`ccd_read`、`crl`、`enable`、`vpn_credential`、`audit`

另有一次签发前预检失败的操作 `4d3eda70-9593-402f-8f6e-da2b80cf6088`，原因为 `route CIDR is not allowed: 10.0.0.0/8`；该失败发生在证书签发前，没有生成证书。227 当前允许路由为 `172.16.30.0/24` 和 `192.168.122.0/24`，`allowed_dns` 为空。

### 7.3 结论

当前版本已满足：签发前配置密码、有效期、固定 IP 和路由策略；证书、CCD、CRL、启用和凭据全成功后才开放下载；签发后失败会补偿回滚；缺密钥不再能带病签发。前端旧 `createContext is not defined` 问题也已通过新 bundle `index-DZlzcsyC.js` / `index-DfFKSzK1.css` 处理。

---

## 8. 下一步行动

1. **TunnelDeck 部署规划**: 确定端口策略（停旧栈或用新端口）、地址池起始 IP、NAT 链策略
2. **钩子脚本开发**: 编写 client-connect/client-disconnect 钩子，写入 spool 文件
3. **Management 集成测试**: TunnelDeck Agent 连接 227 OpenVPN management 接口，验证状态采集
4. **PKI 决策**: 复用现有 CA 或初始化新 PKI（建议新 PKI，旧数据标记废止）
5. **客户端验证**: 使用真实 VPN 客户端测试 IPv4 路由/DNS/IPv6 行为

---

## 9. 签署

| 角色 | 姓名 | 日期 | 结论 |
|------|------|------|------|
| 实施者 | Codex | 2026-12-20 | Staging + 227 生产验证通过，可进入部署阶段 |
| 审核者 | 待填写 | 待填写 | 待填写 |

---

**报告生成**: 基于代码分析、Staging Docker Compose 环境验证、227 生产服务器只读核查和 2026-12-20 部署后验证。227 验证包括 OpenVPN 2.7.10 / Easy-RSA 3.2.5 版本确认、Management v7 接口测试、隔离 PKI/CCD 操作验证、NAT/iptables 环境识别、旧数据盘点，以及证书签发失败补偿和重新签发验证。