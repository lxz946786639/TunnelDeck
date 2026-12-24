-- 029: Notification history snapshots, per-admin read/delete state and retention.
-- Notifications are snapshotted by triggers on the source business tables so
-- business processing never makes a notification disappear. Only per-admin
-- read/delete state and the retention limit are kept alongside the snapshot.

CREATE TABLE notifications (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  notification_key TEXT NOT NULL UNIQUE,
  type TEXT NOT NULL CHECK (type IN ('certificate_request', 'user_verification', 'alert', 'operation')),
  source_id UUID NOT NULL,
  title TEXT NOT NULL,
  summary TEXT NOT NULL,
  severity TEXT NOT NULL CHECK (severity IN ('brand', 'info', 'warning', 'critical')),
  state TEXT NOT NULL,
  target_id UUID,
  created_at TIMESTAMPTZ NOT NULL,
  activity_at TIMESTAMPTZ NOT NULL,
  resolved_at TIMESTAMPTZ,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (type, source_id)
);
CREATE INDEX notifications_activity_idx ON notifications(activity_at DESC, id DESC);
CREATE INDEX notifications_retention_idx ON notifications(resolved_at) WHERE resolved_at IS NOT NULL;

CREATE TABLE notification_user_states (
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  notification_id UUID NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
  read_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  PRIMARY KEY (user_id, notification_id),
  CHECK (read_at IS NOT NULL OR deleted_at IS NOT NULL)
);
CREATE INDEX notification_user_states_notification_idx ON notification_user_states(notification_id);

-- Upsert one notification snapshot. A resolved notification that becomes
-- actionable again clears per-admin state so it returns to every inbox.
CREATE OR REPLACE FUNCTION notification_sync(
  p_key TEXT,
  p_type TEXT,
  p_source_id UUID,
  p_title TEXT,
  p_summary TEXT,
  p_severity TEXT,
  p_state TEXT,
  p_target_id UUID,
  p_created_at TIMESTAMPTZ,
  p_activity_at TIMESTAMPTZ,
  p_resolved_at TIMESTAMPTZ
) RETURNS VOID
LANGUAGE plpgsql AS $$
DECLARE
  existing_id UUID;
  previous_resolved_at TIMESTAMPTZ;
BEGIN
  SELECT id, resolved_at INTO existing_id, previous_resolved_at
  FROM notifications
  WHERE notification_key = p_key
  FOR UPDATE;

  IF existing_id IS NULL THEN
    INSERT INTO notifications(
      notification_key, type, source_id, title, summary, severity, state,
      target_id, created_at, activity_at, resolved_at
    ) VALUES (
      p_key, p_type, p_source_id, p_title, p_summary, p_severity, p_state,
      p_target_id, p_created_at, p_activity_at, p_resolved_at
    );
    RETURN;
  END IF;

  UPDATE notifications
  SET title = p_title,
      summary = p_summary,
      severity = p_severity,
      state = p_state,
      target_id = p_target_id,
      activity_at = GREATEST(activity_at, p_activity_at),
      resolved_at = p_resolved_at,
      updated_at = now()
  WHERE id = existing_id;

  IF previous_resolved_at IS NOT NULL AND p_resolved_at IS NULL THEN
    DELETE FROM notification_user_states WHERE notification_id = existing_id;
  END IF;
END;
$$;

CREATE OR REPLACE FUNCTION notification_sync_certificate_request(r certificate_requests) RETURNS VOID
LANGUAGE plpgsql AS $$
DECLARE
  applicant TEXT;
  subject TEXT;
  outcome TEXT;
  resolved TIMESTAMPTZ;
BEGIN
  SELECT COALESCE(NULLIF(u.display_name, ''), NULLIF(u.username, ''), '用户')
  INTO applicant
  FROM users u WHERE u.id = r.user_id;
  applicant := COALESCE(applicant, '用户');
  subject := CASE r.kind
    WHEN 'reissue' THEN '证书重签申请（' || COALESCE(NULLIF(r.certificate_name, ''), '未命名证书') || '）'
    ELSE '新证书申请（' || COALESCE(NULLIF(r.certificate_name, ''), '未命名证书') || '）'
  END;
  outcome := CASE r.state
    WHEN 'pending' THEN '等待审批'
    WHEN 'approved' THEN '已通过审批'
    WHEN 'rejected' THEN '已拒绝'
    WHEN 'failed' THEN '签发失败'
    ELSE r.state
  END;
  resolved := CASE WHEN r.state = 'pending' THEN NULL ELSE COALESCE(r.reviewed_at, now()) END;

  PERFORM notification_sync(
    'certificate_request:' || r.id::text,
    'certificate_request',
    r.id,
    '签发申请 · ' || applicant,
    subject || ' · ' || outcome,
    'brand',
    r.state,
    r.id,
    r.created_at,
    COALESCE(r.reviewed_at, r.created_at),
    resolved
  );
END;
$$;

CREATE OR REPLACE FUNCTION notification_sync_user_verification(r user_verification_requests) RETURNS VOID
LANGUAGE plpgsql AS $$
DECLARE
  applicant TEXT;
  outcome TEXT;
  resolved TIMESTAMPTZ;
BEGIN
  SELECT COALESCE(NULLIF(u.display_name, ''), NULLIF(u.username, ''), '用户')
  INTO applicant
  FROM users u WHERE u.id = r.user_id;
  applicant := COALESCE(applicant, '用户');
  outcome := CASE r.state
    WHEN 'pending' THEN '等待审批'
    WHEN 'approved' THEN '已通过'
    WHEN 'rejected' THEN '已拒绝'
    ELSE r.state
  END;
  resolved := CASE WHEN r.state = 'pending' THEN NULL ELSE COALESCE(r.reviewed_at, now()) END;

  PERFORM notification_sync(
    'user_verification:' || r.id::text,
    'user_verification',
    r.id,
    '认证申请 · ' || applicant,
    '实名认证：' || r.real_name || ' · ' || outcome,
    'brand',
    r.state,
    r.id,
    r.created_at,
    COALESCE(r.reviewed_at, r.created_at),
    resolved
  );
END;
$$;

CREATE OR REPLACE FUNCTION notification_sync_alert(a alerts) RETURNS VOID
LANGUAGE plpgsql AS $$
DECLARE
  notification_title TEXT;
  notification_summary TEXT;
  resolved TIMESTAMPTZ;
  activity TIMESTAMPTZ;
BEGIN
  notification_title := CASE
    WHEN a.title <> '' THEN CASE a.level
      WHEN 'critical' THEN '严重 · '
      WHEN 'warning' THEN '警告 · '
      ELSE '提示 · '
    END || a.title
    ELSE CASE a.level
      WHEN 'critical' THEN '严重告警'
      WHEN 'warning' THEN '警告'
      ELSE '提示'
    END || ' · ' || a.code
  END;
  notification_summary := CASE
    WHEN a.summary <> '' THEN a.summary || ' · 累计 ' || a.count::text || ' 次'
    ELSE '目标：' || COALESCE(a.target_type, '系统') || ' · 累计 ' || a.count::text || ' 次'
  END;
  resolved := CASE WHEN a.state = 'resolved' THEN COALESCE(a.resolved_at, now()) ELSE NULL END;
  activity := GREATEST(
    a.last_seen_at,
    COALESCE(a.acknowledged_at, a.last_seen_at),
    COALESCE(a.resolved_at, a.last_seen_at)
  );

  PERFORM notification_sync(
    'alert:' || a.id::text,
    'alert',
    a.id,
    notification_title,
    notification_summary,
    a.level,
    a.state,
    a.target_id,
    a.first_seen_at,
    activity,
    resolved
  );
END;
$$;

CREATE OR REPLACE FUNCTION notification_sync_operation(o operations) RETURNS VOID
LANGUAGE plpgsql AS $$
DECLARE
  attention BOOLEAN;
  exists_already BOOLEAN;
  notification_summary TEXT;
  notification_severity TEXT;
  resolved TIMESTAMPTZ;
  target_label TEXT;
BEGIN
  attention := o.state IN ('failed', 'partially_failed', 'manual_recovery_required', 'rolled_back', 'rollback_running');
  SELECT EXISTS(SELECT 1 FROM notifications WHERE notification_key = 'operation:' || o.id::text) INTO exists_already;
  IF NOT attention AND NOT exists_already THEN
    RETURN;
  END IF;

  target_label := COALESCE(NULLIF(o.target_type, ''), '系统');
  IF attention THEN
    notification_summary := COALESCE(
      NULLIF(o.error_message, ''),
      NULLIF(o.error_code, ''),
      '任务状态：' || o.state || '，请前往任务中心查看'
    ) || '（目标：' || target_label || '）';
    notification_severity := CASE WHEN o.state IN ('failed', 'manual_recovery_required') THEN 'critical' ELSE 'warning' END;
    resolved := NULL;
  ELSE
    notification_summary := CASE o.state
      WHEN 'succeeded' THEN '任务已成功完成'
      WHEN 'cancelled' THEN '任务已取消'
      WHEN 'running' THEN '任务已重新进入执行'
      ELSE '任务状态：' || o.state
    END || '（目标：' || target_label || '）';
    notification_severity := 'info';
    resolved := COALESCE(o.updated_at, now());
  END IF;

  PERFORM notification_sync(
    'operation:' || o.id::text,
    'operation',
    o.id,
    '任务需关注 · ' || COALESCE(NULLIF(o.type, ''), '后台任务'),
    notification_summary,
    notification_severity,
    o.state,
    o.target_id,
    o.created_at,
    COALESCE(o.updated_at, o.created_at),
    resolved
  );
END;
$$;

CREATE OR REPLACE FUNCTION notification_certificate_request_trigger() RETURNS TRIGGER
LANGUAGE plpgsql AS $$ BEGIN PERFORM notification_sync_certificate_request(NEW); RETURN NEW; END; $$;
CREATE OR REPLACE FUNCTION notification_user_verification_trigger() RETURNS TRIGGER
LANGUAGE plpgsql AS $$ BEGIN PERFORM notification_sync_user_verification(NEW); RETURN NEW; END; $$;
CREATE OR REPLACE FUNCTION notification_alert_trigger() RETURNS TRIGGER
LANGUAGE plpgsql AS $$ BEGIN PERFORM notification_sync_alert(NEW); RETURN NEW; END; $$;
CREATE OR REPLACE FUNCTION notification_operation_trigger() RETURNS TRIGGER
LANGUAGE plpgsql AS $$ BEGIN PERFORM notification_sync_operation(NEW); RETURN NEW; END; $$;

DROP TRIGGER IF EXISTS notification_certificate_request_sync ON certificate_requests;
CREATE TRIGGER notification_certificate_request_sync
AFTER INSERT OR UPDATE OF state, kind, certificate_name, certificate_id, reviewed_at, review_note
ON certificate_requests FOR EACH ROW EXECUTE FUNCTION notification_certificate_request_trigger();

DROP TRIGGER IF EXISTS notification_user_verification_sync ON user_verification_requests;
CREATE TRIGGER notification_user_verification_sync
AFTER INSERT OR UPDATE OF state, real_name, reviewed_at, review_note
ON user_verification_requests FOR EACH ROW EXECUTE FUNCTION notification_user_verification_trigger();

DROP TRIGGER IF EXISTS notification_alert_sync ON alerts;
CREATE TRIGGER notification_alert_sync
AFTER INSERT OR UPDATE OF state, level, title, summary, target_type, target_id, last_seen_at, count, acknowledged_at, resolved_at
ON alerts FOR EACH ROW EXECUTE FUNCTION notification_alert_trigger();

DROP TRIGGER IF EXISTS notification_operation_sync ON operations;
CREATE TRIGGER notification_operation_sync
AFTER INSERT OR UPDATE OF state, type, target_type, target_id, error_code, error_message
ON operations FOR EACH ROW EXECUTE FUNCTION notification_operation_trigger();

-- Backfill existing source records. Successful operations that never entered
-- the attention set cannot be reconstructed and are intentionally not seeded.
SELECT notification_sync_certificate_request(r) FROM certificate_requests r;
SELECT notification_sync_user_verification(r) FROM user_verification_requests r;
SELECT notification_sync_alert(a) FROM alerts a;
SELECT notification_sync_operation(o) FROM operations o;

-- Preserve legacy read markers where the referenced notification exists.
INSERT INTO notification_user_states(user_id, notification_id, read_at)
SELECT nr.user_id, n.id, nr.read_at
FROM notification_reads nr
JOIN notifications n ON n.notification_key = nr.notification_key
ON CONFLICT (user_id, notification_id) DO NOTHING;
DROP TABLE notification_reads;

ALTER TABLE system_settings
  ADD COLUMN notification_retention_days INTEGER NOT NULL DEFAULT 30
    CHECK (notification_retention_days = 0 OR notification_retention_days BETWEEN 1 AND 3650);