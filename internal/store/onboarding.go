package store

import (
	"context"

	"github.com/google/uuid"
)

// MarkUserOnboardingCompleted records that the user finished or dismissed the
// portal onboarding guide. Idempotent: the first completion time wins. It
// deliberately leaves updated_at untouched so the guide never looks like an
// account change to administrators.
func (s *Store) MarkUserOnboardingCompleted(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE users SET onboarding_completed_at = COALESCE(onboarding_completed_at, now())
		WHERE id = $1 AND deleted_at IS NULL`, id)
	return err
}

// HasUserDownloadedClientPackage reports whether the user has a recorded
// successful client-package download. Anonymous downloads carry a NULL
// user_id and therefore never count.
func (s *Store) HasUserDownloadedClientPackage(ctx context.Context, userID uuid.UUID) (bool, error) {
	var exists bool
	err := s.DB.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM client_package_events
			WHERE user_id = $1 AND event_type = 'download' AND result = 'succeeded'
		)`, userID).Scan(&exists)
	return exists, err
}
