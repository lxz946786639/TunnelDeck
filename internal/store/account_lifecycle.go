package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

const AccountExpiringFingerprintPrefix = "account-expiring:"

var ErrTemporaryAccountRenewalNotAllowed = errors.New("temporary account is not eligible for renewal")

type ExpiringTemporaryAccount struct {
	ID          uuid.UUID
	Username    string
	DisplayName string
	ValidUntil  time.Time
}

// ListExpiringTemporaryAccounts returns active temporary accounts whose
// remaining validity falls inside the configured reminder window.
func (s *Store) ListExpiringTemporaryAccounts(ctx context.Context, warnDays int) ([]ExpiringTemporaryAccount, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, username, display_name, valid_until
		FROM users
		WHERE account_type = 'temp'
		  AND temporary = true
		  AND state IN ('active', 'first_login')
		  AND deleted_at IS NULL
		  AND deleted_state IS NULL
		  AND valid_until IS NOT NULL
		  AND valid_until > now()
		  AND valid_until <= now() + make_interval(days => $1)
		ORDER BY valid_until, id`, warnDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ExpiringTemporaryAccount, 0)
	for rows.Next() {
		var item ExpiringTemporaryAccount
		if err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.ValidUntil); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// RenewTemporaryAccount extends an active temporary account by adding days to
// its current valid_until and resolves any open expiry reminder immediately.
func (s *Store) RenewTemporaryAccount(ctx context.Context, userID uuid.UUID, days int, now time.Time) (domain.User, error) {
	if days < 1 || days > 3650 {
		return domain.User{}, ErrTemporaryAccountRenewalNotAllowed
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback()

	var accountType, state string
	var temporary bool
	var validUntil sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT account_type, temporary, state, valid_until
		FROM users
		WHERE id = $1 AND deleted_at IS NULL AND deleted_state IS NULL
		FOR UPDATE`, userID).Scan(&accountType, &temporary, &state, &validUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, ErrTemporaryAccountRenewalNotAllowed
	}
	if err != nil {
		return domain.User{}, err
	}
	if accountType != "temp" || !temporary || (state != string(domain.AccountActive) && state != string(domain.AccountFirstLogin)) || !validUntil.Valid || !validUntil.Time.After(now) {
		return domain.User{}, ErrTemporaryAccountRenewalNotAllowed
	}
	newValidUntil := validUntil.Time.Add(time.Duration(days) * 24 * time.Hour)
	if _, err := tx.ExecContext(ctx, `UPDATE users SET valid_until = $2, updated_at = $3 WHERE id = $1`, userID, newValidUntil, now); err != nil {
		return domain.User{}, err
	}
	if err := resolveAccountExpiryAlertTx(ctx, tx, userID); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	return s.FindUser(ctx, userID)
}

func resolveAccountExpiryAlertTx(ctx context.Context, tx *sql.Tx, userID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE alerts
		SET state = 'resolved', resolved_at = now(), resolution_note = '条件已消失，系统自动解决'
		WHERE fingerprint = $1
		  AND state IN ('open', 'acknowledged', 'processing', 'reopened')`,
		AccountExpiringFingerprintPrefix+userID.String())
	return err
}
