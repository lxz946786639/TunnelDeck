ALTER TABLE users
  ADD COLUMN source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('registration', 'manual')),
  ADD COLUMN verified BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN real_name TEXT NOT NULL DEFAULT '';

CREATE TABLE user_verification_requests (
  id UUID PRIMARY KEY,
  user_id UUID NOT NULL REFERENCES users(id),
  real_name TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected')),
  reviewed_by UUID REFERENCES users(id),
  reviewed_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX user_verification_requests_state_idx ON user_verification_requests(state, created_at);
