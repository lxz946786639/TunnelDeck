-- 011: per-user read markers for the notification center. Notifications are
-- derived live from device_requests / alerts / operations; only the read state
-- is persisted, keyed by the derived notification key (e.g. alert:<uuid>).
CREATE TABLE IF NOT EXISTS notification_reads (
  user_id UUID NOT NULL REFERENCES users(id),
  notification_key TEXT NOT NULL,
  read_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, notification_key)
);
