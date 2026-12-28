-- User-applied certificates now derive their VPN username from the owner's
-- login name instead of "<login>-<certificateName>". Rename existing
-- credential rows to match; standalone and temporary certificates keep their
-- usernames. The statement is idempotent and collision-safe: the bare login
-- name goes to the oldest credential of each user (ordered by credential
-- creation time); later credentials of the same user and any login name
-- already owned by another credential fall back to
-- "<login>-<certificate UUID prefix>", mirroring the Go derivation.
WITH ranked AS (
  SELECT v.certificate_id AS cid,
         u.username AS base,
         row_number() OVER (
           PARTITION BY c.user_id
           ORDER BY v.created_at, v.certificate_id
         ) AS rn
  FROM certificate_vpn_credentials v
  JOIN certificates c ON c.id = v.certificate_id
  JOIN users u ON u.id = c.user_id
  WHERE c.user_id IS NOT NULL
    AND COALESCE(c.certificate_type, '') <> 'temp'
    AND c.deleted_at IS NULL
),
targets AS (
  SELECT r.cid,
         CASE
           WHEN r.rn > 1
             OR EXISTS (
                  SELECT 1 FROM certificate_vpn_credentials x
                  WHERE x.username = r.base AND x.certificate_id <> r.cid
                )
           THEN r.base || '-' || left(replace(r.cid::text, '-', ''), 8)
           ELSE r.base
         END AS target
  FROM ranked r
)
UPDATE certificate_vpn_credentials v
SET username = t.target, updated_at = now()
FROM targets t
WHERE v.certificate_id = t.cid
  AND v.username <> t.target
  AND NOT EXISTS (
    SELECT 1 FROM certificate_vpn_credentials x
    WHERE x.username = t.target AND x.certificate_id <> t.cid
  );
