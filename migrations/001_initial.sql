CREATE TABLE IF NOT EXISTS schema_migrations (
  version BIGINT PRIMARY KEY,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS users (
  id UUID PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  display_name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('admin', 'user')),
  account_type TEXT NOT NULL CHECK (account_type IN ('long', 'temp')),
  state TEXT NOT NULL CHECK (state IN ('active', 'first_login', 'disabled', 'expired', 'expiring', 'disabling')),
  valid_from TIMESTAMPTZ,
  valid_until TIMESTAMPTZ,
  temporary BOOLEAN NOT NULL DEFAULT false,
  note TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  must_change_password BOOLEAN NOT NULL DEFAULT false,
  failed_login_count INTEGER NOT NULL DEFAULT 0,
  locked_until TIMESTAMPTZ,
  last_login_at TIMESTAMPTZ,
  password_changed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (valid_until IS NULL OR valid_from IS NULL OR valid_until > valid_from)
);

CREATE TABLE IF NOT EXISTS auth_sessions (
  id UUID PRIMARY KEY,
  user_id UUID NOT NULL REFERENCES users(id),
  token_hash BYTEA NOT NULL UNIQUE,
  csrf_hash BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  idle_expires_at TIMESTAMPTZ NOT NULL,
  absolute_expires_at TIMESTAMPTZ NOT NULL,
  source_ip INET,
  user_agent TEXT NOT NULL DEFAULT '',
  revoked_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS auth_sessions_user_idx ON auth_sessions(user_id, revoked_at);

CREATE TABLE IF NOT EXISTS devices (
  id UUID PRIMARY KEY,
  user_id UUID REFERENCES users(id),
  name TEXT NOT NULL,
  platform TEXT NOT NULL CHECK (platform IN ('Windows', 'macOS', 'Linux', 'iOS', 'Android', 'other')),
  current_cn TEXT UNIQUE,
  state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'disabled', 'deleted', 'expiring', 'failed', 'rejected')),
  note TEXT NOT NULL DEFAULT '',
  active_routing_policy_revision_id UUID,
  config_ready BOOLEAN NOT NULL DEFAULT false,
  last_seen_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  disabled_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS devices_owner_idx ON devices(user_id, state);
CREATE INDEX IF NOT EXISTS devices_standalone_idx ON devices(state) WHERE user_id IS NULL;

CREATE TABLE IF NOT EXISTS routing_policy_revisions (
  id UUID PRIMARY KEY,
  device_id UUID NOT NULL REFERENCES devices(id),
  version INTEGER NOT NULL,
  schema_version INTEGER NOT NULL DEFAULT 1,
  mode TEXT NOT NULL CHECK (mode IN ('full_tunnel', 'split_tunnel')),
  route_cidrs JSONB NOT NULL DEFAULT '[]'::jsonb,
  dns_servers JSONB NOT NULL DEFAULT '[]'::jsonb,
  bypass_dhcp BOOLEAN NOT NULL DEFAULT false,
  inherited BOOLEAN NOT NULL DEFAULT false,
  source TEXT NOT NULL CHECK (source IN ('server_default', 'admin_custom')),
  canonical_digest TEXT NOT NULL,
  created_by UUID REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  applied_at TIMESTAMPTZ,
  result TEXT NOT NULL CHECK (result IN ('pending', 'applied', 'failed', 'rolled_back', 'superseded', 'not_ready')),
  UNIQUE(device_id, version),
  UNIQUE(device_id, canonical_digest)
);
ALTER TABLE devices
  ADD CONSTRAINT devices_active_policy_fk
  FOREIGN KEY (active_routing_policy_revision_id) REFERENCES routing_policy_revisions(id);

CREATE TABLE IF NOT EXISTS certificates (
  id UUID PRIMARY KEY,
  device_id UUID NOT NULL REFERENCES devices(id),
  common_name TEXT NOT NULL,
  serial TEXT NOT NULL UNIQUE,
  fingerprint TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('pending', 'valid', 'expiring', 'expired', 'revoking', 'revoked', 'failed')),
  not_before TIMESTAMPTZ,
  not_after TIMESTAMPTZ,
  issued_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  renewed_from_id UUID REFERENCES certificates(id),
  revoked_at TIMESTAMPTZ,
  issued_policy_revision_id UUID REFERENCES routing_policy_revisions(id),
  config_ready BOOLEAN NOT NULL DEFAULT false,
  operation_id UUID,
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS certificates_device_idx ON certificates(device_id, state);
CREATE INDEX IF NOT EXISTS certificates_expiry_idx ON certificates(state, not_after);

CREATE TABLE IF NOT EXISTS address_pools (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  cidr CIDR NOT NULL UNIQUE,
  server_address INET NOT NULL,
  dynamic_start INET,
  dynamic_end INET,
  reserved CIDR[] NOT NULL DEFAULT '{}',
  state TEXT NOT NULL CHECK (state IN ('active', 'disabled')),
  revision INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS ip_allocations (
  id UUID PRIMARY KEY,
  pool_id UUID NOT NULL REFERENCES address_pools(id),
  device_id UUID NOT NULL REFERENCES devices(id),
  address INET NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('static', 'dynamic')),
  state TEXT NOT NULL CHECK (state IN ('reserved', 'active', 'released', 'conflict')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  released_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS ip_allocations_active_address_idx
  ON ip_allocations(address) WHERE state IN ('reserved', 'active');
CREATE UNIQUE INDEX IF NOT EXISTS ip_allocations_active_device_idx
  ON ip_allocations(device_id) WHERE state IN ('reserved', 'active');

CREATE TABLE IF NOT EXISTS vpn_sessions (
  id UUID PRIMARY KEY,
  device_id UUID REFERENCES devices(id),
  certificate_id UUID REFERENCES certificates(id),
  server_epoch TEXT NOT NULL,
  connection_id TEXT NOT NULL,
  common_name TEXT NOT NULL,
  source_ip INET,
  vpn_ip INET,
  started_at TIMESTAMPTZ,
  ended_at TIMESTAMPTZ,
  last_sampled_at TIMESTAMPTZ,
  bytes_in BIGINT NOT NULL DEFAULT 0,
  bytes_out BIGINT NOT NULL DEFAULT 0,
  end_reason TEXT,
  source TEXT NOT NULL CHECK (source IN ('agent_event', 'agent_snapshot', 'reconciliation')),
  confidence TEXT NOT NULL CHECK (confidence IN ('high', 'medium', 'low')),
  UNIQUE(server_epoch, connection_id)
);
CREATE INDEX IF NOT EXISTS vpn_sessions_device_time_idx ON vpn_sessions(device_id, started_at DESC);

CREATE TABLE IF NOT EXISTS connection_events (
  id UUID PRIMARY KEY,
  session_id UUID REFERENCES vpn_sessions(id),
  event_key TEXT NOT NULL UNIQUE,
  event_type TEXT NOT NULL CHECK (event_type IN ('connected', 'disconnected', 'snapshot_started', 'snapshot_ended', 'reconciled')),
  event_at TIMESTAMPTZ NOT NULL,
  source TEXT NOT NULL,
  confidence TEXT NOT NULL,
  payload JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE IF NOT EXISTS traffic_samples (
  id UUID PRIMARY KEY,
  session_id UUID NOT NULL REFERENCES vpn_sessions(id),
  sampled_at TIMESTAMPTZ NOT NULL,
  bytes_in BIGINT NOT NULL,
  bytes_out BIGINT NOT NULL,
  epoch TEXT NOT NULL,
  UNIQUE(session_id, sampled_at)
);

CREATE TABLE IF NOT EXISTS device_requests (
  id UUID PRIMARY KEY,
  user_id UUID NOT NULL REFERENCES users(id),
  device_id UUID REFERENCES devices(id),
  kind TEXT NOT NULL CHECK (kind IN ('new_device', 'reissue')),
  device_name TEXT NOT NULL,
  platform TEXT NOT NULL,
  reason TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected', 'failed')),
  reviewed_by UUID REFERENCES users(id),
  reviewed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS client_packages (
  id UUID PRIMARY KEY,
  platform TEXT NOT NULL,
  name TEXT NOT NULL,
  version TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('package', 'link')),
  storage_ref TEXT NOT NULL DEFAULT '',
  external_url TEXT NOT NULL DEFAULT '',
  sha256 TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('draft', 'published', 'withdrawn')),
  created_by UUID NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  published_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS client_package_events (
  id UUID PRIMARY KEY,
  package_id UUID NOT NULL REFERENCES client_packages(id),
  user_id UUID REFERENCES users(id),
  event_type TEXT NOT NULL,
  result TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS server_config_revisions (
  id UUID PRIMARY KEY,
  version INTEGER NOT NULL UNIQUE,
  values JSONB NOT NULL,
  diff JSONB NOT NULL DEFAULT '[]'::jsonb,
  precheck JSONB NOT NULL DEFAULT '{}'::jsonb,
  state TEXT NOT NULL CHECK (state IN ('draft', 'validated', 'applied', 'rolled_back', 'failed')),
  previous_id UUID REFERENCES server_config_revisions(id),
  created_by UUID REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  applied_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS network_config_revisions (
  id UUID PRIMARY KEY,
  version INTEGER NOT NULL UNIQUE,
  values JSONB NOT NULL,
  diff JSONB NOT NULL DEFAULT '[]'::jsonb,
  actual JSONB NOT NULL DEFAULT '{}'::jsonb,
  state TEXT NOT NULL CHECK (state IN ('draft', 'validated', 'applied', 'rolled_back', 'failed')),
  previous_id UUID REFERENCES network_config_revisions(id),
  created_by UUID REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  applied_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS operations (
  id UUID PRIMARY KEY,
  idempotency_key TEXT NOT NULL UNIQUE,
  type TEXT NOT NULL,
  target_type TEXT NOT NULL,
  target_id UUID,
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'rollback_running', 'rolled_back', 'partially_failed', 'manual_recovery_required', 'cancelled')),
  actor_id UUID REFERENCES users(id),
  request_id TEXT NOT NULL,
  current_step INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  lease_until TIMESTAMPTZ,
  deadline TIMESTAMPTZ,
  error_code TEXT,
  error_message TEXT,
  result JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS operations_state_idx ON operations(state, lease_until, created_at);

CREATE TABLE IF NOT EXISTS operation_steps (
  id UUID PRIMARY KEY,
  operation_id UUID NOT NULL REFERENCES operations(id),
  step_index INTEGER NOT NULL,
  name TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'skipped', 'rolled_back')),
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ,
  detail TEXT NOT NULL DEFAULT '',
  result JSONB NOT NULL DEFAULT '{}'::jsonb,
  UNIQUE(operation_id, step_index)
);

CREATE TABLE IF NOT EXISTS alert_rules (
  id UUID PRIMARY KEY,
  code TEXT NOT NULL UNIQUE,
  enabled BOOLEAN NOT NULL DEFAULT true,
  level TEXT NOT NULL CHECK (level IN ('info', 'warning', 'critical')),
  threshold JSONB NOT NULL DEFAULT '{}'::jsonb,
  updated_by UUID REFERENCES users(id),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS alerts (
  id UUID PRIMARY KEY,
  rule_id UUID REFERENCES alert_rules(id),
  code TEXT NOT NULL,
  level TEXT NOT NULL CHECK (level IN ('info', 'warning', 'critical')),
  fingerprint TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('open', 'acknowledged', 'processing', 'resolved', 'reopened')),
  target_type TEXT,
  target_id UUID,
  detail JSONB NOT NULL DEFAULT '{}'::jsonb,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  count INTEGER NOT NULL DEFAULT 1,
  acknowledged_by UUID REFERENCES users(id),
  acknowledged_at TIMESTAMPTZ,
  resolved_by UUID REFERENCES users(id),
  resolved_at TIMESTAMPTZ,
  resolution_note TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS alerts_open_fingerprint_idx ON alerts(fingerprint) WHERE state IN ('open', 'acknowledged', 'processing', 'reopened');

CREATE TABLE IF NOT EXISTS audit_events (
  id UUID PRIMARY KEY,
  actor_id UUID REFERENCES users(id),
  action TEXT NOT NULL,
  target_type TEXT NOT NULL,
  target_id UUID,
  request_id TEXT NOT NULL,
  source TEXT NOT NULL,
  result TEXT NOT NULL,
  diff JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS audit_events_time_idx ON audit_events(created_at DESC);

CREATE TABLE IF NOT EXISTS backup_records (
  id UUID PRIMARY KEY,
  components JSONB NOT NULL,
  storage_ref TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  encrypted BOOLEAN NOT NULL DEFAULT true,
  state TEXT NOT NULL CHECK (state IN ('running', 'complete', 'invalid', 'restored', 'failed')),
  created_by UUID REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  verified_at TIMESTAMPTZ,
  restored_at TIMESTAMPTZ
);
