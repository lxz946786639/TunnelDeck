package store

import (
	"context"

	"github.com/google/uuid"
)

func (s *Store) MarkRequestCredentialReady(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE certificate_requests SET credential_delivery_ready = true WHERE id = $1`, id)
	return err
}

// ClearRequestCredentialDelivery removes only the one-time delivery buffer.
// The applicant's encrypted password is preserved so approval and reissue can
// still use the original credential configuration.
func (s *Store) ClearRequestCredentialDelivery(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_requests
		SET vpn_username = '', credential_delivery_encrypted = '',
			credential_delivery_ready = false, password_revealed_at = NULL
		WHERE id = $1`, id)
	return err
}

// MarkCertificateRequestIssuanceFailed moves an approved request to failed
// after its issuance task terminates without a usable certificate. Keeping the
// request in "approved" would make a failed temporary certificate continue to
// consume the per-user quota without any chance of credential delivery.
func (s *Store) MarkCertificateRequestIssuanceFailed(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_requests
		SET state = 'failed', vpn_username = '', credential_delivery_encrypted = '',
			credential_delivery_ready = false, password_revealed_at = NULL
		WHERE id = $1 AND state = 'approved'`, id)
	return err
}
