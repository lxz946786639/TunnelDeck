-- Allow explicitly rejected device applications to retain their real device record.
ALTER TABLE devices DROP CONSTRAINT IF EXISTS devices_state_check;
ALTER TABLE devices ADD CONSTRAINT devices_state_check
  CHECK (state IN ('pending', 'active', 'disabled', 'deleted', 'expiring', 'failed', 'rejected'));
