-- TunnelDeck host NAT status cache.
--
-- Single-row table caching the last probed/applied state of the host nat
-- table's TunnelDeck chain and the ip_forward sysctl. This replaces the old
-- (buggy) practice of stashing NAT status rows into network_config_revisions,
-- which corrupted LatestNetworkDefaults because it selects by version without
-- a state filter.
CREATE TABLE IF NOT EXISTS network_nat_status (
  id INTEGER PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  chain TEXT NOT NULL,
  exists BOOLEAN NOT NULL DEFAULT FALSE,
  forward_enabled BOOLEAN NOT NULL DEFAULT FALSE,
  probed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
