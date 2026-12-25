package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

// QueueCertificateIssuance commits the stable identity, review and frozen job
// together. A failed validation or insert leaves none of these changes behind.
func (s *Store) QueueCertificateIssuance(ctx context.Context, op domain.Operation, key string, actor *uuid.UUID, input any, asset *domain.CertificateAsset, review *CertificateRequest) (domain.Operation, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return op, err
	}
	var frozen map[string]json.RawMessage
	if err := json.Unmarshal(raw, &frozen); err != nil {
		return op, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return op, err
	}
	defer tx.Rollback()
	// Serialize equal keys before any side effects, including concurrent retries.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", key); err != nil {
		return op, err
	}
	var existing uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT id FROM operations WHERE idempotency_key=$1", key).Scan(&existing); err == nil {
		if err := tx.Commit(); err != nil {
			return op, err
		}
		queued, err := s.FindOperation(ctx, existing)
		if err != nil {
			return op, err
		}
		// A new issuance has no caller-owned target yet; its target ID is
		// generated before the insert and will naturally differ on a replay.
		// The idempotency key is the identity in that case. Existing-asset
		// operations still require an exact target match.
		if queued.Type != op.Type || queued.TargetType != op.TargetType || (asset == nil && !sameUUID(queued.TargetID, op.TargetID)) {
			return op, errors.New("idempotency key belongs to a different operation")
		}
		return queued, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return op, err
	}

	var owner *uuid.UUID
	if asset != nil {
		owner = asset.UserID
	} else if op.TargetID != nil {
		if err := tx.QueryRowContext(ctx, "SELECT user_id FROM certificates WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", *op.TargetID).Scan(&owner); err != nil {
			return op, err
		}
	}
	if owner != nil {
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM users WHERE id=$1 AND deleted_at IS NULL AND deleted_state IS NULL AND (valid_until IS NULL OR valid_until>now()) FOR UPDATE", *owner).Scan(&state); err != nil {
			return op, err
		}
		if state != "active" && state != "first_login" && state != "expiring" {
			return op, errors.New("certificate owner is not active")
		}
	}
	if review != nil {
		if actor == nil {
			return op, errors.New("reviewer is required")
		}
		var state string
		var requestOwner uuid.UUID
		var linked *uuid.UUID
		if err := tx.QueryRowContext(ctx, "SELECT state,user_id,certificate_id FROM certificate_requests WHERE id=$1 FOR UPDATE", review.ID).Scan(&state, &requestOwner, &linked); err != nil {
			return op, err
		}
		if state != "pending" || owner == nil || requestOwner != *owner {
			return op, errors.New("certificate request is no longer pending or owner differs")
		}
		if linked != nil && (op.TargetID == nil || *linked != *op.TargetID) {
			return op, errors.New("certificate request target differs")
		}
	}
	if asset != nil {
		asset.Name = strings.TrimSpace(asset.Name)
		if n := utf8.RuneCountInString(asset.Name); n < 2 || n > 64 {
			return op, errors.New("certificate name must be 2-64 characters")
		}
		if asset.Platform == "" {
			asset.Platform = "other"
		}
		certificateType := asset.CertificateType
		if certificateType == "" {
			certificateType = "normal"
		}
		if certificateType != "normal" && certificateType != "temp" {
			return op, errors.New("invalid certificate type")
		}
		if owner != nil {
			var excluded *uuid.UUID
			if review != nil {
				excluded = &review.ID
			}
			used, err := s.countOwnedCertificatesTx(ctx, tx, *owner, certificateType, excluded, nil)
			if err != nil {
				return op, err
			}
			settings := s.SystemSettingsValue()
			limit := settings.CertificateAssetLimitPerUser
			if certificateType == "temp" {
				limit = settings.TempCertLimitPerUser
			}
			if used >= limit {
				return op, errors.New("certificate quota exceeded")
			}
		}
		if asset.ID == uuid.Nil {
			asset.ID = uuid.New()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO certificates(id,user_id,name,platform,certificate_type,state,note,device_description,config_ready,creation_operation_id)
    VALUES($1,$2,$3,$4,$5,'pending',$6,$7,false,$8)`, asset.ID, asset.UserID, asset.Name, asset.Platform, certificateType, asset.Note, asset.DeviceDescription, op.ID); err != nil {
			return op, err
		}
		op.TargetID = &asset.ID
	} else {
		if op.TargetID == nil {
			return op, errors.New("certificate target is required")
		}
		var busy bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM operations WHERE target_id=$1 AND state IN ('queued','running','retrying'))`, *op.TargetID).Scan(&busy); err != nil {
			return op, err
		}
		if busy {
			return op, errors.New("certificate has an active operation")
		}
	}
	// The worker always receives an already-created business identity.
	target := map[string]any{"id": op.TargetID, "new": false, "user_id": owner}
	frozen["certificate"], err = json.Marshal(target)
	if err != nil {
		return op, err
	}
	raw, err = json.Marshal(frozen)
	if err != nil {
		return op, err
	}
	if review != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE certificate_requests SET state='approved',certificate_id=$2,reviewed_by=$3,reviewed_at=now(),
   certificate_name=$4,platform=$5,reason=$6,validity_days=$7,fixed_ip=$8,policy=$9,coverage_exception_note=$10,review_note=$11 WHERE id=$1 AND certificate_type='normal'`,
			review.ID, op.TargetID, actor, review.CertificateName, review.Platform, review.Reason, review.ValidityDays, review.FixedIP, stringPolicy(review.Policy), review.CoverageExceptionNote, strings.TrimSpace(review.ReviewNote)); err != nil {
			return op, err
		}
		// A reissue approval may rename the certificate: synchronize the reviewed
		// name onto the asset row in the same transaction. New-certificate approvals
		// already inserted the row with this name, so this is a no-op there.
		if _, err := tx.ExecContext(ctx, "UPDATE certificates SET name = $2 WHERE id = $1 AND deleted_at IS NULL", op.TargetID, review.CertificateName); err != nil {
			return op, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO operations(id,idempotency_key,type,target_type,target_id,state,actor_id,request_id,input)
  VALUES($1,$2,$3,'certificate',$4,'queued',$5,$6,$7)`, op.ID, key, op.Type, op.TargetID, actor, op.RequestID, raw); err != nil {
		return op, err
	}
	if err := tx.Commit(); err != nil {
		return op, err
	}
	return op, nil
}

func sameUUID(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
