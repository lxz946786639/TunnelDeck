package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

var (
	ErrVerificationNotEligible        = errors.New("account is not eligible for verification")
	ErrVerificationPending            = errors.New("verification request is already pending")
	ErrVerificationNotPending         = errors.New("verification request is not pending")
	ErrVerificationReviewNoteRequired = errors.New("verification review note is required")
	ErrVerificationReviewNoteTooLong  = errors.New("verification review note is too long")
)

const MaxVerificationReviewNoteLength = 500

// CreateVerificationRequest submits a real-name review request. Only accounts
// created through self-registration that are still temporary and unverified
// may apply.
func (s *Store) CreateVerificationRequest(ctx context.Context, userID uuid.UUID, realName string) (domain.UserVerificationRequest, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.UserVerificationRequest{}, err
	}
	defer tx.Rollback()
	var source, accountType string
	var verified, active bool
	if err := tx.QueryRowContext(ctx, `
		SELECT source, account_type, verified, deleted_at IS NULL
		FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&source, &accountType, &verified, &active); err != nil {
		return domain.UserVerificationRequest{}, err
	}
	if !active || source != "registration" || accountType != "temp" || verified {
		return domain.UserVerificationRequest{}, ErrVerificationNotEligible
	}
	var pending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_verification_requests WHERE user_id = $1 AND state = 'pending')`, userID).Scan(&pending); err != nil {
		return domain.UserVerificationRequest{}, err
	}
	if pending {
		return domain.UserVerificationRequest{}, ErrVerificationPending
	}
	req := domain.UserVerificationRequest{ID: uuid.New(), UserID: userID, RealName: realName, State: "pending", CreatedAt: time.Now().UTC()}
	if _, err := tx.ExecContext(ctx, `INSERT INTO user_verification_requests(id, user_id, real_name, state, created_at) VALUES ($1,$2,$3,$4,$5)`, req.ID, req.UserID, req.RealName, req.State, req.CreatedAt); err != nil {
		return domain.UserVerificationRequest{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserVerificationRequest{}, err
	}
	return req, nil
}

func (s *Store) LatestVerificationRequest(ctx context.Context, userID uuid.UUID) (*domain.UserVerificationRequest, error) {
	var req domain.UserVerificationRequest
	var role, accountState string
	err := s.DB.QueryRowContext(ctx, `
		SELECT r.id, r.user_id, u.username, u.display_name, u.source, u.role, u.account_type, u.state,
		       u.valid_until, r.real_name, r.state, r.reviewed_by, r.reviewed_at, r.review_note, r.created_at
		FROM user_verification_requests r JOIN users u ON u.id = r.user_id
		WHERE r.user_id = $1 ORDER BY r.created_at DESC, r.id DESC LIMIT 1`, userID).Scan(
		&req.ID, &req.UserID, &req.Username, &req.DisplayName, &req.Source, &role, &req.AccountType, &accountState,
		&req.ValidUntil, &req.RealName, &req.State, &req.ReviewedBy, &req.ReviewedAt, &req.ReviewNote, &req.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	req.Role = domain.Role(role)
	req.AccountState = domain.AccountState(accountState)
	return &req, err
}

type VerificationFilter struct {
	State    string
	Username string
	RealName string
	Limit    int
}

func (s *Store) ListVerificationRequests(ctx context.Context, filter VerificationFilter) ([]domain.UserVerificationRequest, error) {
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 50
	}
	filter.State = strings.TrimSpace(filter.State)
	filter.Username = strings.TrimSpace(filter.Username)
	filter.RealName = strings.TrimSpace(filter.RealName)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT r.id, r.user_id, u.username, u.display_name, u.source, u.role, u.account_type, u.state,
		       u.valid_until, r.real_name, r.state, r.reviewed_by, r.reviewed_at, r.review_note, r.created_at
		FROM user_verification_requests r JOIN users u ON u.id = r.user_id
		WHERE ($1 = '' OR r.state = $1)
		  AND ($2 = '' OR strpos(lower(u.username), lower($2)) > 0)
		  AND ($3 = '' OR strpos(lower(r.real_name), lower($3)) > 0)
		  AND u.deleted_at IS NULL
		ORDER BY CASE WHEN r.state = 'pending' THEN 0 ELSE 1 END, r.created_at DESC, r.id DESC LIMIT $4`,
		filter.State, filter.Username, filter.RealName, filter.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.UserVerificationRequest, 0)
	for rows.Next() {
		var req domain.UserVerificationRequest
		var role, accountState string
		if err := rows.Scan(&req.ID, &req.UserID, &req.Username, &req.DisplayName, &req.Source, &role, &req.AccountType, &accountState,
			&req.ValidUntil, &req.RealName, &req.State, &req.ReviewedBy, &req.ReviewedAt, &req.ReviewNote, &req.CreatedAt); err != nil {
			return nil, err
		}
		req.Role = domain.Role(role)
		req.AccountState = domain.AccountState(accountState)
		items = append(items, req)
	}
	return items, rows.Err()
}

func (s *Store) ReviewVerificationRequest(ctx context.Context, requestID, reviewerID uuid.UUID, approve bool, reviewNote string) (domain.User, error) {
	reviewNote = strings.TrimSpace(reviewNote)
	if !approve && reviewNote == "" {
		return domain.User{}, ErrVerificationReviewNoteRequired
	}
	if utf8.RuneCountInString(reviewNote) > MaxVerificationReviewNoteLength {
		return domain.User{}, ErrVerificationReviewNoteTooLong
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback()
	var userID uuid.UUID
	var realName, state string
	if err := tx.QueryRowContext(ctx, `SELECT user_id, real_name, state FROM user_verification_requests WHERE id = $1 FOR UPDATE`, requestID).Scan(&userID, &realName, &state); err != nil {
		return domain.User{}, err
	}
	if state != "pending" {
		return domain.User{}, ErrVerificationNotPending
	}
	now := time.Now().UTC()
	nextState := "rejected"
	if approve {
		nextState = "approved"
		result, err := tx.ExecContext(ctx, `
			UPDATE users SET verified = true, real_name = $2, account_type = 'long', temporary = false,
				valid_until = NULL, updated_at = $3
			WHERE id = $1 AND source = 'registration' AND deleted_at IS NULL`, userID, realName, now)
		if err != nil {
			return domain.User{}, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return domain.User{}, err
		}
		if affected == 0 {
			return domain.User{}, ErrVerificationNotEligible
		}
		if err := resolveAccountExpiryAlertTx(ctx, tx, userID); err != nil {
			return domain.User{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_verification_requests SET state = $2, reviewed_by = $3, reviewed_at = $4, review_note = $5 WHERE id = $1`, requestID, nextState, reviewerID, now, reviewNote); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	return s.FindUser(ctx, userID)
}
