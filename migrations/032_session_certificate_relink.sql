-- 032: Repair vpn_sessions rows whose certificate link was carried over from
-- a stale occupant of a reused (server_epoch, connection_id) key.
--
-- Background: OpenVPN reuses connection ids after a restart while the server
-- epoch (the version string) stays the same, so a new session can upsert onto
-- an old row. The upsert previously kept the stored certificate link via
-- COALESCE(vpn_sessions.certificate_id, EXCLUDED...), which misattributed the
-- new session's owner. The upsert now prefers the freshly resolved link; this
-- migration fixes historical rows by re-resolving the certificate through the
-- session's common_name (latest version per CN, matching FindCertificateByCN).
UPDATE vpn_sessions s
SET certificate_id = v.certificate_id,
    certificate_version_id = v.id
FROM (
  SELECT DISTINCT ON (common_name) common_name, certificate_id, id
  FROM certificate_versions
  ORDER BY common_name, issued_at DESC
) v
WHERE v.common_name = s.common_name
  AND s.certificate_id IS DISTINCT FROM v.certificate_id;
