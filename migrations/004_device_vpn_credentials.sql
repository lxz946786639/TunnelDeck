-- 004: device-level VPN username/password credentials.
--
-- The client certificate remains the primary OpenVPN factor. Each device may
-- own at most one additional username/password credential that the API
-- verifies during the auth-user-pass-verify step. Plaintext passwords are
-- never stored; the hash column holds an Argon2ID encoding.
--
-- Backfill: existing non-deleted devices get a credential row with a unique
-- username and an unusable random placeholder hash plus must_reset=true, so
-- administrators must generate a real password before the credential can be
-- used. No plaintext password is produced by this migration.

CREATE TABLE IF NOT EXISTS device_vpn_credentials (
  id UUID PRIMARY KEY,
  device_id UUID NOT NULL UNIQUE REFERENCES devices(id),
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'password',
  enabled BOOLEAN NOT NULL DEFAULT true,
  must_reset BOOLEAN NOT NULL DEFAULT true,
  failed_attempts INTEGER NOT NULL DEFAULT 0,
  locked_until TIMESTAMPTZ,
  last_success_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS device_vpn_credentials_device_idx ON device_vpn_credentials(device_id);

INSERT INTO device_vpn_credentials(id, device_id, username, password_hash, mode, enabled, must_reset)
SELECT
  gen_random_uuid(),
  d.id,
  'vpn-' || d.id::text,
  -- Placeholder hash: deterministic and structurally valid Argon2ID, but
  -- the embedded salt/hash bytes can never match any real password. The
  -- value only needs to be unusable, not secret: must_reset blocks usage
  -- until an administrator generates a real password. (PostgreSQL 15 has
  -- no gen_random_bytes(), so a fixed placeholder is used instead.)
  '$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA',
  'password',
  CASE WHEN d.state IN ('pending', 'active', 'expiring') THEN true ELSE false END,
  true
FROM devices d
WHERE d.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM device_vpn_credentials c WHERE c.device_id = d.id);
