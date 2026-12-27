export type ApiUser = {
  id: string;
  username: string;
  display_name: string;
  source: "registration" | "manual";
  verified: boolean;
  real_name: string;
  role: "admin" | "user";
  account_type: "long" | "temp";
  state: string;
  valid_from?: string;
  valid_until?: string;
  temporary: boolean;
  note: string;
  must_change_password: boolean;
  onboarding_completed_at?: string;
  created_at: string;
  updated_at: string;
  delete_pending?: boolean;
};

export type ApiCaptcha = { captcha_id: string; image: string };

export type ApiUserVerificationRequest = {
  id: string;
  user_id: string;
  username: string;
  display_name: string;
  source: "registration" | "manual";
  role: "admin" | "user";
  account_type: "long" | "temp";
  account_state: string;
  valid_until?: string;
  real_name: string;
  state: "pending" | "approved" | "rejected";
  reviewed_by?: string;
  reviewed_at?: string;
  review_note: string;
  created_at: string;
};

export type ApiTrashItem = {
  type: "user" | "certificate";
  id: string;
  name: string;
  username?: string;
  owner?: string;
  deleted_at: string;
  state: string;
  certificate_state?: string;
  certificate_count?: number;
};

export type ApiCertificateVersionBrief = {
  id: string;
  serial: string;
  state: string;
  not_after?: string;
  config_ready: boolean;
};

export type ApiCertificateAsset = {
  id: string;
  user_id?: string;
  certificate_type: "normal" | "temp";
  name: string;
  platform: string;
  current_cn?: string;
  state: string;
  device_description: string;
  note: string;
  config_ready: boolean;
  last_seen_at?: string;
  created_at: string;
  policy_revision_id?: string;
  /** Active routing policy projection (list rows only). */
  policy?: {
    mode: string;
    route_cidrs: string[];
    dns_servers: string[];
    inherited: boolean;
    source: string;
  };
  certificate?: ApiCertificateVersionBrief;
  vpn_credential?: ApiVpnCredential;
  /** Derived portal-facing certificate state (portal list endpoints only). */
  portal_status?: {
    cert_status: string;
    issuing: boolean;
  };
};

export type ApiAuditEvent = {
  id: string;
  actor_id?: string;
  actor: string;
  action: string;
  target_type: string;
  target_id?: string;
  request_id: string;
  source: string;
  result: string;
  diff?: Record<string, unknown>;
  created_at: string;
  // action_label is the server-computed Chinese label of action.
  action_label?: string;
  // target_name is the human-readable display name of the target entity.
  target_name?: string;
  // operation_id links the event to the operation created under the same
  // request_id, when one exists.
  operation_id?: string;
};

export type ApiOperationStep = {
  index: number;
  name: string;
  state: string;
  started_at?: string;
  finished_at?: string;
  detail?: string;
  result?: unknown;
};

export type ApiOperation = {
  id: string;
  type: string;
  target_type: string;
  target_id?: string;
  // actor is the resolved username of the submitter; empty for system tasks.
  actor?: string;
  // target_name is the human-readable display name of the target entity.
  target_name?: string;
  // summary is a one-sentence Chinese description of what the task does.
  summary?: string;
  state: string;
  request_id: string;
  current_step: number;
  attempts: number;
  error_code?: string;
  error_message?: string;
  result?: unknown;
  created_at: string;
  updated_at: string;
  steps?: ApiOperationStep[];
};

export type ApiError = {
  error: {
    code: string;
    message: string;
    request_id: string;
    details?: Record<string, unknown>;
  };
};

export type ApiSession = {
  id: string;
  certificate_id?: string;
  server_epoch: string;
  connection_id: string;
  common_name: string;
  source_ip?: string;
  vpn_ip?: string;
  started_at?: string;
  ended_at?: string;
  last_sampled_at?: string;
  bytes_in: number;
  bytes_out: number;
  end_reason?: string;
  source: string;
  confidence: string;
};

export type ApiTrafficSummary = {
  window: string;
  bytes_in: number;
  bytes_out: number;
  sessions: number;
};

export type ApiAlert = {
  id: string;
  code: string;
  level: string;
  fingerprint: string;
  target_type: string;
  target_id?: string;
  title: string;
  summary: string;
  action?: { label: string; to: string };
  detail?: Record<string, unknown>;
  state: string;
  count: number;
  last_seen_at: string;
  created_at: string;
};

export type ApiNotification = {
  id: string;
  key: string;
  type: "certificate_request" | "user_verification" | "alert" | "operation";
  title: string;
  summary: string;
  severity: string;
  state: string;
  status: "active" | "resolved";
  target_id?: string;
  created_at: string;
  activity_at: string;
  resolved_at?: string;
  read_at?: string;
};

export type ApiNotificationCounts = {
  all: number;
  certificate_request: number;
  user_verification: number;
  alert: number;
  operation: number;
};

export type ApiNotificationPage = {
  items: ApiNotification[];
  unread_count: number;
  total: number;
  counts: ApiNotificationCounts;
};

export type ApiBackupRecord = {
  id: string;
  components?: string[] | Record<string, unknown>;
  storage_ref: string;
  sha256: string;
  encrypted: boolean;
  state: string;
  created_at: string;
};

export type ApiServerStatus = {
  online: boolean;
  version: string;
  sessions: number;
  pid: number | null;
  uptime: string;
  device: string | null;
  virtual_address: string | null;
  checked_at?: string;
};

export type ApiServerRoute = {
  id: string;
  network: string;
  mask: string;
  /** 服务端路由的 CIDR 前缀长度形式（如 172.16.20.0/24），由后端从 network+mask 换算。 */
  cidr: string;
  created_at: string;
  updated_at: string;
  created_by?: string | null;
};

export type ApiServerConfigDetail = {
  lines: string[];
  total: number;
};

export type ApiNetworkDefaults = {
  mode: "full_tunnel" | "split_tunnel";
  dns_servers: string[];
  allowed_routes: string[];
  default_routes: string[];
  allowed_dns: string[];
  nat_enabled: boolean;
  nat_chain: string;
  forward_enabled: boolean;
  updated_at?: string;
};

export type ApiHostProbeResult = {
  exists: boolean;
  routes: string[];
  dns: string[];
  collected_at?: string;
  host_routes_sha256?: string;
  fresh: boolean;
};

export type ApiPoolUsage = {
  pool_id: string;
  name: string;
  cidr: string;
  server_address?: string;
  total: number;
  /** 固定 IP 分配记录数（ip_allocations，reserved/active）。 */
  fixed_used: number;
  /** 当前在线会话占用的动态 IP 数（与固定分配合并去重后）。 */
  dynamic_used: number;
  used: number;
  available: number;
  usage_ratio: number;
};

/** 地址池当前可分配的固定 IP 列表（已排除服务器地址、保留地址、已分配与在线占用）。 */
export type ApiPoolAvailable = {
  pool: { name: string; cidr: string; server_address?: string };
  available: string[];
  /** 首个可分配 IP，适合作为默认建议值。 */
  next?: string | null;
};

export type ApiPolicyRevision = {
  id: string;
  certificate_id: string;
  version: number;
  schema_version: number;
  mode: string;
  route_cidrs: string[];
  dns_servers: string[];
  inherited: boolean;
  source: string;
  canonical_digest: string;
  created_by?: string;
  created_at: string;
  applied_at?: string;
  result?: string;
};

export type ApiCertificateRequest = {
  id: string;
  user_id: string;
  certificate_id?: string | null;
  certificate_type: "normal" | "temp";
  kind: string;
  certificate_name: string;
  platform: string;
  reason: string;
  validity_days: number;
  fixed_ip: string;
  requested_fixed_ip?: string;
  requested_route_cidrs?: string[];
  coverage_exception_note?: string;
  policy?: Record<string, unknown>;
  vpn_credential_mode: string;
  credential_delivery_ready: boolean;
  state: string;
  /** Server-derived portal display state (pending/issuing/completed/issue_failed/...). */
  display_state?: string;
  reviewed_by?: string;
  reviewed_at?: string;
  created_at: string;
  vpn_username?: string;
  password_revealed_at?: string;
  /** 管理员审批时填写的审批信息；拒绝必填，通过可选。 */
  review_note?: string;
};

// 一次性凭据：仅在申请界面揭示一次，之后服务端即清空明文。
export type ApiOneTimeCredential = {
  request_id: string;
  vpn_username: string;
  password: string;
};

export type ApiClientPackage = {
  id: string;
  platform: string;
  name: string;
  version: string;
  kind: string;
  storage_ref: string;
  external_url: string;
  sha256: string;
  description: string;
  state: string;
  created_by: string | null;
  created_at: string;
  published_at?: string;
};

export type ApiTrafficPoint = {
  at: string;
  bytes_in: number;
  bytes_out: number;
  sessions: number;
};

export type ApiTrafficRank = {
  key: string;
  label: string;
  subtitle?: string;
  bytes_in: number;
  bytes_out: number;
  sessions: number;
};

export type ApiLogEntry = {
  source: string;
  message: string;
  read_at?: string;
  id?: string;
  actor?: string;
  action?: string;
  target?: string;
  request_id?: string;
  result?: string;
  created_at?: string;
};

export type ApiDiagnostic = {
  check: string;
  status: string;
  details: Record<string, unknown>;
  checked_at?: string;
};
export type ApiVpnCredential = {
  exists: boolean;
  certificate_id: string;
  username?: string;
  mode?: string;
  enabled: boolean;
  initial_password_source?: string;
  password_status: "initial" | "changed" | "uninitialized";
  password_changed_at?: string;
  failed_attempts: number;
  locked: boolean;
  locked_until?: string;
  last_success_at?: string;
  created_at?: string;
  updated_at?: string;
};

export type ApiCertificateAssetCertificate = {
  id: string;
  common_name?: string;
  serial: string;
  fingerprint?: string;
  state: string;
  not_before?: string;
  not_after?: string;
  issued_at?: string;
  revoked_at?: string;
  config_ready: boolean;
};

/** 证书生命周期时间线：证书、申请与审批、签发版本、审计与任务。 */
export type ApiCertificateTimeline = {
  certificate: {
    id: string;
    name: string;
    platform: string;
    state: string;
    created_at: string;
  };
  requests: ApiCertificateRequest[];
  audits: ApiAuditEvent[];
  operations: ApiOperation[];
  versions: Array<{
    id: string;
    common_name?: string;
    serial: string;
    state: string;
    not_before?: string;
    not_after?: string;
    issued_at?: string;
    revoked_at?: string;
    purpose?: string;
  }>;
};

/** 客户端接入可用性监控：设置、单次探测记录与窗口统计（管理端与门户共享）。 */
export type ApiEndpointMonitorSettings = {
  enabled: boolean;
  interval_seconds: number;
  window_days: number;
  updated_at?: string;
};
export type ApiEndpointCheck = {
  checked_at: string;
  ok: boolean;
  latency_ms: number | null;
  error?: string;
};
export type ApiEndpointMonitorStats = {
  total_checks: number;
  ok_checks: number;
  availability_percent: number | null;
  last_check: ApiEndpointCheck | null;
  recent: ApiEndpointCheck[];
};
