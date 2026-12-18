// 全部为本地演示数据，不对应任何真实人员、设备或生产环境。
import type { AccountStatus, CertStatus, Severity } from '../ds/status'

const NOW = Date.now()
export const ago = (min: number) => new Date(NOW - min * 60000).toISOString()
export const inDays = (d: number) => new Date(NOW + d * 86400000).toISOString()

export type Role = 'admin' | 'user'
export type User = {
  id: string
  login: string
  displayName: string
  role: Role
  accountType: 'long' | 'temp'
  expiresAt?: string
  status: AccountStatus
  lastLoginAt?: string
  createdAt: string
}

export const users: User[] = [
  { id: 'u1', login: 'zhang.admin', displayName: '张明', role: 'admin', accountType: 'long', status: 'active', lastLoginAt: ago(3), createdAt: ago(60 * 24 * 40) },
  { id: 'u2', login: 'li.wei', displayName: '李伟', role: 'user', accountType: 'long', status: 'active', lastLoginAt: ago(130), createdAt: ago(60 * 24 * 32) },
  { id: 'u3', login: 'chen.xin', displayName: '陈欣', role: 'user', accountType: 'long', status: 'first_login', createdAt: ago(60 * 5) },
  { id: 'u4', login: 'wang.hao', displayName: '王浩', role: 'user', accountType: 'temp', expiresAt: inDays(2), status: 'active', lastLoginAt: ago(60 * 26), createdAt: ago(60 * 24 * 5) },
  { id: 'u5', login: 'zhao.lin', displayName: '赵琳', role: 'user', accountType: 'long', status: 'disabled', lastLoginAt: ago(60 * 24 * 12), createdAt: ago(60 * 24 * 31) },
  { id: 'u6', login: 'sun.qi', displayName: '孙琦', role: 'user', accountType: 'temp', expiresAt: ago(60 * 24), status: 'expired', lastLoginAt: ago(60 * 24 * 3), createdAt: ago(60 * 24 * 8) },
  { id: 'u7', login: 'zhou.yu', displayName: '周宇', role: 'admin', accountType: 'long', status: 'active', lastLoginAt: ago(60 * 20), createdAt: ago(60 * 24 * 40) },
  { id: 'u8', login: 'wu.fan', displayName: '吴凡', role: 'user', accountType: 'long', status: 'disabling', lastLoginAt: ago(60 * 24 * 2), createdAt: ago(60 * 24 * 30) },
  { id: 'u9', login: 'zheng.yi', displayName: '郑怡', role: 'user', accountType: 'long', status: 'active', lastLoginAt: ago(45), createdAt: ago(60 * 24 * 29) },
  { id: 'u10', login: 'feng.lei', displayName: '冯磊', role: 'user', accountType: 'temp', expiresAt: inDays(6), status: 'active', lastLoginAt: ago(60 * 3), createdAt: ago(60 * 24 * 1) },
]

export type Device = {
  id: string
  userId: string
  name: string
  platform: 'Windows' | 'macOS' | 'Linux' | 'iOS' | 'Android'
  certCN: string
  certSerial: string
  certStatus: CertStatus
  notBefore: string
  notAfter: string
  fixedIp: string | null
  lastSeenAt?: string
}

export const devices: Device[] = [
  { id: 'd1', userId: 'u2', name: '办公笔记本', platform: 'Windows', certCN: 'td-dev-8f3c21a7', certSerial: '5E:1A:9C:03:7B:44:D2:10', certStatus: 'valid', notBefore: ago(60 * 24 * 30), notAfter: inDays(335), fixedIp: null, lastSeenAt: ago(1) },
  { id: 'd2', userId: 'u2', name: '家用台式机', platform: 'macOS', certCN: 'td-dev-2b90e6d4', certSerial: '5E:1A:9C:03:7B:44:D2:2F', certStatus: 'expiring', notBefore: ago(60 * 24 * 347), notAfter: inDays(18), fixedIp: null, lastSeenAt: ago(60 * 24 * 2) },
  { id: 'd3', userId: 'u2', name: '旧手机', platform: 'Android', certCN: 'td-dev-c41d7a0e', certSerial: '5E:1A:9C:03:7B:44:D1:E8', certStatus: 'revoked', notBefore: ago(60 * 24 * 200), notAfter: inDays(165), fixedIp: null, lastSeenAt: ago(60 * 24 * 40) },
  { id: 'd4', userId: 'u4', name: '外包测试机', platform: 'Linux', certCN: 'td-dev-77e0b512', certSerial: '5E:1A:9C:03:7B:44:D3:01', certStatus: 'valid', notBefore: ago(60 * 24 * 5), notAfter: inDays(2), fixedIp: null, lastSeenAt: ago(60 * 26) },
  { id: 'd5', userId: 'u9', name: '工作站', platform: 'Windows', certCN: 'td-dev-90aa3f6c', certSerial: '5E:1A:9C:03:7B:44:D2:91', certStatus: 'valid', notBefore: ago(60 * 24 * 28), notAfter: inDays(337), fixedIp: null, lastSeenAt: ago(5) },
  { id: 'd6', userId: 'u8', name: '笔记本', platform: 'macOS', certCN: 'td-dev-1fe3c088', certSerial: '5E:1A:9C:03:7B:44:D2:5A', certStatus: 'revoking', notBefore: ago(60 * 24 * 29), notAfter: inDays(336), fixedIp: null },
]

export type Connection = {
  id: string
  userId: string
  deviceId: string
  startedAt: string
  endedAt: string | null
  sourceAddr: string
  bytesIn: number
  bytesOut: number
}

export const connections: Connection[] = [
  { id: 'c1', userId: 'u2', deviceId: 'd1', startedAt: ago(134), endedAt: null, sourceAddr: '203.0.113.24', bytesIn: 1_482_331_905, bytesOut: 214_558_120 },
  { id: 'c2', userId: 'u2', deviceId: 'd1', startedAt: ago(60 * 24 + 300), endedAt: ago(60 * 24 - 120), sourceAddr: '203.0.113.24', bytesIn: 3_902_114_771, bytesOut: 488_201_302 },
  { id: 'c3', userId: 'u2', deviceId: 'd2', startedAt: ago(60 * 48 + 90), endedAt: ago(60 * 48 - 30), sourceAddr: '198.51.100.7', bytesIn: 702_118_330, bytesOut: 50_221_004 },
  { id: 'c4', userId: 'u2', deviceId: 'd1', startedAt: ago(60 * 72 + 500), endedAt: ago(60 * 72), sourceAddr: '203.0.113.24', bytesIn: 5_210_880_101, bytesOut: 610_400_213 },
  { id: 'c5', userId: 'u2', deviceId: 'd2', startedAt: ago(60 * 96 + 60), endedAt: ago(60 * 96 + 12), sourceAddr: '198.51.100.7', bytesIn: 88_004_120, bytesOut: 9_120_440 },
  { id: 'c6', userId: 'u9', deviceId: 'd5', startedAt: ago(42), endedAt: null, sourceAddr: '192.0.2.81', bytesIn: 302_114_009, bytesOut: 41_220_118 },
]

export type DeviceRequest = {
  id: string
  userId: string
  kind: 'new_device' | 'reissue'
  deviceName: string
  deviceId?: string
  reason: string
  status: 'pending' | 'approved' | 'rejected'
  createdAt: string
}

export const deviceRequests: DeviceRequest[] = [
  { id: 'r1', userId: 'u2', kind: 'reissue', deviceName: '家用台式机', deviceId: 'd2', reason: '证书即将到期', status: 'pending', createdAt: ago(60 * 5) },
  { id: 'r2', userId: 'u9', kind: 'new_device', deviceName: '平板', reason: '出差使用', status: 'pending', createdAt: ago(60 * 20) },
  { id: 'r3', userId: 'u10', kind: 'new_device', deviceName: '临时笔记本', reason: '外包项目接入', status: 'pending', createdAt: ago(60 * 2) },
]

export type Alert = {
  id: string
  severity: Severity
  title: string
  source: string
  status: 'open' | 'acknowledged' | 'resolved'
  firstAt: string
}

export const alerts: Alert[] = [
  { id: 'a1', severity: 'critical', title: '任务需人工恢复：服务配置应用回滚未通过核验', source: '运维任务', status: 'open', firstAt: ago(52) },
  { id: 'a2', severity: 'warning', title: '连接统计采集超时，数据已过期', source: '状态采集', status: 'open', firstAt: ago(16) },
  { id: 'a3', severity: 'warning', title: '3 张设备证书将在 30 天内到期', source: '证书', status: 'acknowledged', firstAt: ago(60 * 9) },
  { id: 'a4', severity: 'info', title: '临时账号 wang.hao 将在 2 天后到期', source: '账号', status: 'open', firstAt: ago(60 * 3) },
]

/** 部署期望配置与实际状态。未经现场核实的项保持 待核实 / 未配置 / 未知。 */
export type FactValue = { kind: 'value'; text: string } | { kind: '待核实' | '未配置' | '未知'; note?: string }
export const serviceFacts: { label: string; expected: FactValue; actual: FactValue }[] = [
  { label: 'OpenVPN 服务进程', expected: { kind: 'value', text: '运行' }, actual: { kind: 'value', text: '运行中' } },
  { label: '监听端口 / 协议', expected: { kind: '待核实', note: '需现场确认实际监听端口与协议' }, actual: { kind: '未知', note: '采集器尚未上报' } },
  { label: '客户端地址池', expected: { kind: '待核实', note: '新平台独立地址分配，地址段待确认' }, actual: { kind: '未知' } },
  { label: 'DNS 下发', expected: { kind: '未配置' }, actual: { kind: '未配置' } },
  { label: '路由下发', expected: { kind: '待核实' }, actual: { kind: '未知' } },
  { label: '出口接口 / NAT', expected: { kind: '待核实', note: '出口接口与 NAT 方式需现场核验' }, actual: { kind: '未知' } },
]

export const legacyInventory = { certs: 86, fixedIps: 41, markedRevoke: 12, lastScanAt: ago(60 * 24 * 2) }

export const collectors = {
  service: ago(0.6),
  connections: ago(16), // 已过期，演示采集超时
  traffic: ago(4),
}

export const lastKnownOnline = 23

// 24 小时流量，每小时一个点（演示数据）
export const traffic24h = Array.from({ length: 24 }, (_, i) => {
  const h = (new Date(NOW).getHours() - 23 + i + 24) % 24
  const work = h >= 9 && h <= 19 ? 1 : 0.25
  const seed = Math.sin(i * 1.7) * 0.3 + 1
  return {
    hour: h,
    bytesIn: Math.round(work * seed * 2.1e9 + 1.2e8),
    bytesOut: Math.round(work * seed * 3.2e8 + 2.4e7),
  }
})

export const publishedClients = [
  { id: 'p1', name: 'OpenVPN 客户端（Windows）', version: '演示版本 2.6.x', kind: 'package' as const, size: 6_291_456, publishedAt: ago(60 * 24 * 10) },
  { id: 'p2', name: 'Tunnelblick（macOS）', version: '外部链接', kind: 'link' as const, publishedAt: ago(60 * 24 * 10) },
  { id: 'p3', name: 'OpenVPN Connect（iOS / Android）', version: '应用商店外部链接', kind: 'link' as const, publishedAt: ago(60 * 24 * 10) },
]
