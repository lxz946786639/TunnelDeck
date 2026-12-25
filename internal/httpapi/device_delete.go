package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

const certificateDeleteBlockedCode = "CERTIFICATE_DELETE_BLOCKED"
const certificateDeleteInProgressCode = "CERTIFICATE_DELETE_IN_PROGRESS"
const certificateOperationInProgressCode = "CERTIFICATE_OPERATION_IN_PROGRESS"

type activeOperationConflictError struct {
	Op store.ActiveCertificateAssetOperation
}

func (e *activeOperationConflictError) Error() string {
	return e.Op.ID.String() + " " + e.Op.Type + " is still " + e.Op.State
}

func activeOperationConflict(op store.ActiveCertificateAssetOperation) error {
	return &activeOperationConflictError{Op: op}
}

func writeActiveOperationConflictFromError(w http.ResponseWriter, r *http.Request, err error) bool {
	var conflict *activeOperationConflictError
	if !errors.As(err, &conflict) {
		return false
	}
	writeActiveOperationConflict(w, r, conflict.Op, conflict.Op.Type == "certificate_delete")
	return true
}

func writeCertificateAssetDeleteBlocked(w http.ResponseWriter, r *http.Request, eligibility domain.CertificateAssetDeleteEligibility) {
	details := map[string]any{"reason": eligibility.Reason, "cert_state": string(eligibility.CertState)}
	if eligibility.NotAfter != nil {
		details["not_after"] = eligibility.NotAfter
	}
	writeError(w, r, http.StatusConflict, certificateDeleteBlockedCode, "设备存在有效证书，无法删除，请先吊销或等待证书过期", details)
}

func writeActiveOperationConflict(w http.ResponseWriter, r *http.Request, op store.ActiveCertificateAssetOperation, deleteInProgress bool) {
	code := certificateOperationInProgressCode
	message := "设备存在进行中的证书任务，请稍后重试"
	if deleteInProgress {
		code = certificateDeleteInProgressCode
		message = "设备删除任务进行中，无法执行证书操作"
	}
	writeError(w, r, http.StatusConflict, code, message, map[string]any{
		"reason":          "active_operation",
		"operation_id":    op.ID,
		"operation_type":  op.Type,
		"operation_state": op.State,
	})
}

func (s *Server) activeCertificateAssetOperations(r *http.Request, certificateID uuid.UUID) ([]store.ActiveCertificateAssetOperation, error) {
	return s.Store.ListActiveCertificateAssetOperations(r.Context(), certificateID, 50)
}

func (s *Server) checkActiveOperation(r *http.Request, certificateID uuid.UUID) error {
	ops, err := s.activeCertificateAssetOperations(r, certificateID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.Type == "certificate_delete" || op.Type == "user_delete" || op.Type == "certificate_issue" || op.Type == "certificate_migrate_temp" || op.Type == "certificate_renew" || op.Type == "certificate_rotate" || op.Type == "certificate_revoke" {
			return activeOperationConflict(op)
		}
	}
	return nil
}

func (s *Server) verifyCertificateAssetDeleteQueueable(w http.ResponseWriter, r *http.Request, certificateID uuid.UUID) bool {
	err := s.checkActiveOperation(r, certificateID)
	if err == nil {
		return true
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return false
	}
	writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_OPERATION_CHECK_FAILED", "证书任务状态读取失败", nil)
	return false
}

func (s *Server) certificateDeleteEligibility(r *http.Request, certificateID uuid.UUID) (domain.CertificateAssetDeleteEligibility, error) {
	cert, err := s.Store.FindLatestCertificateByCertificateAsset(r.Context(), certificateID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.CanDeleteCertificateAsset(nil, time.Now().UTC()), nil
		}
		return domain.CertificateAssetDeleteEligibility{}, err
	}
	return domain.CanDeleteCertificateAsset(&domain.CertificateVersionBrief{ID: cert.ID, State: cert.State, NotAfter: cert.NotAfter}, time.Now().UTC()), nil
}

func (s *Server) verifyCertificateAssetDeletable(w http.ResponseWriter, r *http.Request, certificateID uuid.UUID) bool {
	eligibility, err := s.certificateDeleteEligibility(r, certificateID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_CERTIFICATE_CHECK_FAILED", "设备证书状态读取失败", nil)
		return false
	}
	if !eligibility.Allowed {
		writeCertificateAssetDeleteBlocked(w, r, eligibility)
		return false
	}
	err = s.checkActiveOperation(r, certificateID)
	if err == nil {
		return true
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return false
	}
	writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_OPERATION_CHECK_FAILED", "证书任务状态读取失败", nil)
	return false
}

func (s *Server) checkDeleteInProgress(r *http.Request, certificateID *uuid.UUID) error {
	if certificateID == nil {
		return nil
	}
	ops, err := s.activeCertificateAssetOperations(r, *certificateID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.Type == "certificate_delete" {
			return activeOperationConflict(op)
		}
	}
	return nil
}

func (s *Server) rejectDeleteInProgress(w http.ResponseWriter, r *http.Request, certificateID *uuid.UUID) bool {
	err := s.checkDeleteInProgress(r, certificateID)
	if err == nil {
		return false
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return true
	}
	writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_OPERATION_CHECK_FAILED", "证书任务状态读取失败", nil)
	return true
}
