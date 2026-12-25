-- 035: 门户操作引导完成时间。NULL 表示用户尚未完成或跳过首次使用引导。
ALTER TABLE users ADD COLUMN onboarding_completed_at TIMESTAMPTZ;
