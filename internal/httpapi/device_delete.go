package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

const deviceDeleteBlockedCode = "DEVICE_DELETE_BLOCKED"
const deviceDeleteInProgressCode = "DEVICE_DELETE_IN_PROGRESS"
const deviceOperationInProgressCode = "DEVICE_OPERATION_IN_PROGRESS"

type activeOperationConflictError struct {
	Op store.ActiveDeviceOperation
}

func (e *activeOperationConflictError) Error() string {
	return e.Op.ID.String() + " " + e.Op.Type + " is still " + e.Op.State
}

func activeOperationConflict(op store.ActiveDeviceOperation) error {
	return &activeOperationConflictError{Op: op}
}

func writeActiveOperationConflictFromError(w http.ResponseWriter, r *http.Request, err error) bool {
	var conflict *activeOperationConflictError
	if !errors.As(err, &conflict) {
		return false
	}
	writeActiveOperationConflict(w, r, conflict.Op, conflict.Op.Type == "device_delete")
	return true
}

func writeDeviceDeleteBlocked(w http.ResponseWriter, r *http.Request, eligibility domain.DeviceDeleteEligibility) {
	details := map[string]any{"reason": eligibility.Reason, "cert_state": string(eligibility.CertState)}
	if eligibility.NotAfter != nil {
		details["not_after"] = eligibility.NotAfter
	}
	writeError(w, r, http.StatusConflict, deviceDeleteBlockedCode, "设备存在有效证书，无法删除，请先吊销或等待证书过期", details)
}

func writeActiveOperationConflict(w http.ResponseWriter, r *http.Request, op store.ActiveDeviceOperation, deleteInProgress bool) {
	code := deviceOperationInProgressCode
	message := "设备存在进行中的证书任务，请稍后重试"
	if deleteInProgress {
		code = deviceDeleteInProgressCode
		message = "设备删除任务进行中，无法执行证书操作"
	}
	writeError(w, r, http.StatusConflict, code, message, map[string]any{
		"reason":          "active_operation",
		"operation_id":    op.ID,
		"operation_type":  op.Type,
		"operation_state": op.State,
	})
}

func (s *Server) activeDeviceOperations(r *http.Request, deviceID uuid.UUID) ([]store.ActiveDeviceOperation, error) {
	return s.Store.ListActiveDeviceOperations(r.Context(), deviceID, 50)
}

func (s *Server) checkActiveOperation(r *http.Request, deviceID uuid.UUID) error {
	ops, err := s.activeDeviceOperations(r, deviceID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.Type == "device_delete" || op.Type == "user_delete" || op.Type == "certificate_issue" || op.Type == "certificate_renew" || op.Type == "certificate_rotate" || op.Type == "certificate_revoke" {
			return activeOperationConflict(op)
		}
	}
	return nil
}

func (s *Server) verifyDeviceDeleteQueueable(w http.ResponseWriter, r *http.Request, deviceID uuid.UUID) bool {
	err := s.checkActiveOperation(r, deviceID)
	if err == nil {
		return true
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return false
	}
	writeError(w, r, http.StatusInternalServerError, "DEVICE_OPERATION_CHECK_FAILED", "设备任务状态读取失败", nil)
	return false
}

func (s *Server) deviceDeleteEligibility(r *http.Request, deviceID uuid.UUID) (domain.DeviceDeleteEligibility, error) {
	cert, err := s.Store.FindLatestCertificateByDevice(r.Context(), deviceID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.CanDeleteDevice(nil, time.Now().UTC()), nil
		}
		return domain.DeviceDeleteEligibility{}, err
	}
	return domain.CanDeleteDevice(&domain.DeviceCertificateBrief{ID: cert.ID, State: cert.State, NotAfter: cert.NotAfter}, time.Now().UTC()), nil
}

func (s *Server) verifyDeviceDeletable(w http.ResponseWriter, r *http.Request, deviceID uuid.UUID) bool {
	eligibility, err := s.deviceDeleteEligibility(r, deviceID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "DEVICE_CERTIFICATE_CHECK_FAILED", "设备证书状态读取失败", nil)
		return false
	}
	if !eligibility.Allowed {
		writeDeviceDeleteBlocked(w, r, eligibility)
		return false
	}
	err = s.checkActiveOperation(r, deviceID)
	if err == nil {
		return true
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return false
	}
	writeError(w, r, http.StatusInternalServerError, "DEVICE_OPERATION_CHECK_FAILED", "设备任务状态读取失败", nil)
	return false
}

func (s *Server) checkDeleteInProgress(r *http.Request, deviceID *uuid.UUID) error {
	if deviceID == nil {
		return nil
	}
	ops, err := s.activeDeviceOperations(r, *deviceID)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.Type == "device_delete" {
			return activeOperationConflict(op)
		}
	}
	return nil
}

func (s *Server) rejectDeleteInProgress(w http.ResponseWriter, r *http.Request, deviceID *uuid.UUID) bool {
	err := s.checkDeleteInProgress(r, deviceID)
	if err == nil {
		return false
	}
	if writeActiveOperationConflictFromError(w, r, err) {
		return true
	}
	writeError(w, r, http.StatusInternalServerError, "DEVICE_OPERATION_CHECK_FAILED", "设备任务状态读取失败", nil)
	return true
}
