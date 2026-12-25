package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

const (
	StateQueued                 = "queued"
	StateRunning                = "running"
	StateSucceeded              = "succeeded"
	StateFailed                 = "failed"
	StateManualRecoveryRequired = "manual_recovery_required"
	StatePartiallyFailed        = "partially_failed"
	StateRolledBack             = "rolled_back"
	StateRollbackRunning        = "rollback_running"
	StateCancelled              = "cancelled"
)

// TerminalStates lists operation states that stop further processing.
var TerminalStates = domain.OperationTerminalStates

type Executor interface {
	Execute(context.Context, domain.Operation, json.RawMessage) (any, error)
}

type Worker struct {
	Store                *store.Store
	Executor             Executor
	Issuer               *CertificateIssuer
	TempMigrate          *TempCertificateMigrator
	Lifecycle            *LifecycleExecutor
	PolicyApply          *PolicyApplyExecutor
	ServerConfigApply    *ServerConfigApplyExecutor
	ServerConfigRollback *ServerConfigRollbackExecutor
	NetworkApply         *NetworkApplyExecutor
	NetworkNatApply      *NetworkNatApplyExecutor
	BackupRestore        *BackupRestoreExecutor
	ServiceRestart       *ServiceRestartExecutor
	Poll                 time.Duration
	Lease                time.Duration
}

func NewWorker(db *store.Store, executor Executor, poll, lease time.Duration) *Worker {
	if poll <= 0 {
		poll = time.Second
	}
	if lease <= 0 {
		lease = 30 * time.Second
	}
	return &Worker{Store: db, Executor: executor, Poll: poll, Lease: lease}
}

// execute routes certificate_issue operations to the orchestrator and all
// other types to the configured executor.
func (w *Worker) execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	if op.Type == "certificate_issue" && w.Issuer != nil {
		return w.Issuer.Execute(ctx, op, input)
	}
	if op.Type == "certificate_migrate_temp" && w.TempMigrate != nil {
		return w.TempMigrate.Execute(ctx, op, input)
	}
	if (op.Type == "certificate_renew" || op.Type == "certificate_rotate" || op.Type == "certificate_revoke" || op.Type == "crl_publish" || op.Type == "certificate_delete" || op.Type == "user_delete" || op.Type == "user_disable") && w.Lifecycle != nil {
		return w.Lifecycle.Execute(ctx, op, input)
	}
	if op.Type == "certificate_policy_apply" && w.PolicyApply != nil {
		return w.PolicyApply.Execute(ctx, op, input)
	}
	if op.Type == "server_config_apply" && w.ServerConfigApply != nil {
		return w.ServerConfigApply.Execute(ctx, op, input)
	}
	if op.Type == "server_config_rollback" && w.ServerConfigRollback != nil {
		return w.ServerConfigRollback.Execute(ctx, op, input)
	}
	if op.Type == "network_apply" && w.NetworkApply != nil {
		return w.NetworkApply.Execute(ctx, op, input)
	}
	if op.Type == "network_nat_apply" && w.NetworkNatApply != nil {
		return w.NetworkNatApply.Execute(ctx, op, input)
	}
	if op.Type == "backup_create" && w.BackupRestore != nil {
		return w.BackupRestore.Execute(ctx, op, input)
	}
	if op.Type == "server_restart" && w.ServiceRestart != nil {
		return w.ServiceRestart.Execute(ctx, op, input)
	}
	return w.Executor.Execute(ctx, op, input)
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.Poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for {
				claimed, err := w.runOne(ctx)
				if err != nil || !claimed {
					break
				}
			}
		}
	}
}

func (w *Worker) runOne(ctx context.Context) (bool, error) {
	if w.Store == nil || w.Executor == nil {
		return false, errors.New("operation worker is not configured")
	}
	op, input, token, claimed, err := claim(ctx, w.Store.DB, w.Lease)
	if err != nil || !claimed {
		return claimed, err
	}
	execCtx, cancel := context.WithCancel(withLeaseToken(ctx, token))
	var leaseLost atomic.Bool
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		interval := w.Lease / 3
		if interval < 100*time.Millisecond {
			interval = 100 * time.Millisecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-execCtx.Done():
				return
			case <-ticker.C:
				res, err := w.Store.DB.ExecContext(execCtx, `UPDATE operations SET lease_until = now() + $3::interval, updated_at = now() WHERE id = $1 AND lease_token = $2 AND state = 'running'`, op.ID, token, w.Lease.String())
				if err != nil {
					continue
				}
				n, err := res.RowsAffected()
				if err == nil && n != 1 {
					leaseLost.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	if err := ensureStep(execCtx, w.Store.DB, op.ID, token, 0, op.Type); err != nil {
		cancel()
		<-heartbeatDone
		if leaseLost.Load() || errors.Is(err, store.ErrOperationLeaseLost) {
			return true, nil
		}
		updateErr := w.Store.UpdateOperationLeased(ctx, op.ID, token, StateFailed, 0, "OPERATION_STEP_FAILED", safeError(err), nil)
		return true, updateErr
	}
	result, execErr := w.execute(execCtx, op, input)
	cancel()
	<-heartbeatDone
	if leaseLost.Load() {
		// The fencing token prevents this stale executor from changing the row.
		// Mutating operations are parked for manual reconciliation by the next claim.
		return true, nil
	}
	if execErr != nil {
		state := StateFailed
		if errors.Is(execErr, ErrConfigNotReady) || strings.Contains(strings.ToLower(execErr.Error()), "rollback") {
			state = StateManualRecoveryRequired
		}
		if err := finishStep(ctx, w.Store.DB, op.ID, token, 0, "failed", safeError(execErr), nil); err != nil && !errors.Is(err, store.ErrOperationLeaseLost) {
			return true, err
		}
		err := w.Store.UpdateOperationLeased(ctx, op.ID, token, state, 0, "OPERATION_EXECUTION_FAILED", safeError(execErr), map[string]any{"step": op.Type})
		if errors.Is(err, store.ErrOperationLeaseLost) {
			return true, nil
		}
		return true, err
	}
	if err := finishStep(ctx, w.Store.DB, op.ID, token, 0, "succeeded", "", result); err != nil {
		if errors.Is(err, store.ErrOperationLeaseLost) {
			return true, nil
		}
		updateErr := w.Store.UpdateOperationLeased(ctx, op.ID, token, StateFailed, 0, "OPERATION_STEP_FAILED", safeError(err), nil)
		return true, updateErr
	}
	err = w.Store.UpdateOperationLeased(ctx, op.ID, token, StateSucceeded, 1, "", "", result)
	if errors.Is(err, store.ErrOperationLeaseLost) {
		return true, nil
	}
	return true, err
}

// RunMultiStep executes an operation with multiple tracked steps and supports
// partial failure. Each step is recorded in operation_steps. If some steps
// succeed and others fail, the operation is marked partially_failed.
func (w *Worker) RunMultiStep(ctx context.Context, op domain.Operation, steps []MultiStep, executeStep func(ctx context.Context, step MultiStep, index int) (any, error)) error {
	token, ok := leaseTokenFrom(ctx)
	if !ok {
		return store.ErrOperationLeaseLost
	}
	results := make([]StepResult, 0, len(steps))
	failed := 0
	for i, step := range steps {
		if err := ensureStep(ctx, w.Store.DB, op.ID, token, i, step.Name); err != nil {
			return err
		}
		result, err := executeStep(ctx, step, i)
		if err != nil {
			failed++
			if finishErr := finishStep(ctx, w.Store.DB, op.ID, token, i, "failed", safeError(err), nil); finishErr != nil {
				return finishErr
			}
			results = append(results, StepResult{Name: step.Name, State: "failed", Error: safeError(err)})
			if step.Critical {
				state := StateFailed
				if errors.Is(err, ErrConfigNotReady) {
					state = StateManualRecoveryRequired
				}
				if updateErr := w.Store.UpdateOperationLeased(ctx, op.ID, token, state, i, "STEP_FAILED", safeError(err), map[string]any{"results": results}); updateErr != nil {
					return updateErr
				}
				return err
			}
			continue
		}
		if err := finishStep(ctx, w.Store.DB, op.ID, token, i, "succeeded", "", result); err != nil {
			return err
		}
		results = append(results, StepResult{Name: step.Name, State: "succeeded", Result: result})
	}
	if failed > 0 {
		if err := w.Store.UpdateOperationLeased(ctx, op.ID, token, StatePartiallyFailed, len(steps), "PARTIAL_FAILURE", fmt.Sprintf("%d step(s) failed", failed), map[string]any{"results": results}); err != nil {
			return err
		}
		return nil
	}
	return w.Store.UpdateOperationLeased(ctx, op.ID, token, StateSucceeded, len(steps), "", "", map[string]any{"results": results})
}

// MultiStep describes one step in a multi-step operation.
type MultiStep struct {
	Name     string
	Critical bool
}

// StepResult records the outcome of one step.
type StepResult struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	Result any    `json:"result,omitempty"`
}

type leaseTokenKey struct{}

func withLeaseToken(ctx context.Context, token int64) context.Context {
	return context.WithValue(ctx, leaseTokenKey{}, token)
}

func leaseTokenFrom(ctx context.Context) (int64, bool) {
	token, ok := ctx.Value(leaseTokenKey{}).(int64)
	return token, ok && token > 0
}

// claim leases one queued operation. An interrupted read-only operation may be
// reclaimed automatically. Interrupted mutating operations are parked for
// manual reconciliation because their external side effects are unknown.
func claim(ctx context.Context, db *sql.DB, lease time.Duration) (domain.Operation, json.RawMessage, int64, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Operation{}, nil, 0, false, err
	}
	defer tx.Rollback()
	var id uuid.UUID
	var operationType, previousState string
	err = tx.QueryRowContext(ctx, `
		SELECT id, type, state FROM operations
		WHERE state = 'queued' OR (state = 'running' AND (lease_until IS NULL OR lease_until < now()))
		ORDER BY created_at, id
		FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &operationType, &previousState)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Operation{}, nil, 0, false, nil
	}
	if err != nil {
		return domain.Operation{}, nil, 0, false, err
	}
	if previousState == "running" && !autoRetryable(operationType) {
		if _, err := tx.ExecContext(ctx, `UPDATE operations
			SET state = 'manual_recovery_required', lease_until = NULL,
			    error_code = 'LEASE_EXPIRED', error_message = '执行实例已失联，需核对现场后重新预检重试', updated_at = now()
			WHERE id = $1`, id); err != nil {
			return domain.Operation{}, nil, 0, false, err
		}
		if err := tx.Commit(); err != nil {
			return domain.Operation{}, nil, 0, false, err
		}
		return domain.Operation{}, nil, 0, false, nil
	}
	var op domain.Operation
	var input []byte
	var token int64
	if err := tx.QueryRowContext(ctx, `UPDATE operations
		SET state = 'running', lease_until = now() + $2::interval, lease_token = lease_token + 1,
		    attempts = attempts + 1, error_code = NULL, error_message = NULL, updated_at = now()
		WHERE id = $1
		RETURNING id, type, target_type, target_id, state, request_id, current_step, attempts,
		          COALESCE(error_code,''), COALESCE(error_message,''), input, created_at, updated_at, lease_token`, id, lease.String()).Scan(
		&op.ID, &op.Type, &op.TargetType, &op.TargetID, &op.State, &op.RequestID, &op.CurrentStep,
		&op.Attempts, &op.ErrorCode, &op.ErrorMessage, &input, &op.CreatedAt, &op.UpdatedAt, &token); err != nil {
		return domain.Operation{}, nil, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Operation{}, nil, 0, false, err
	}
	return op, input, token, true, nil
}

func ensureStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, token int64, index int, name string) error {
	res, err := db.ExecContext(ctx, `INSERT INTO operation_steps(id, operation_id, step_index, name, state, started_at)
		SELECT $1,$2,$3,$4,'running',now()
		FROM operations o
		WHERE o.id = $2 AND o.lease_token = $5 AND o.state = 'running'
		ON CONFLICT (operation_id, step_index) DO UPDATE
		SET state = 'running', started_at = COALESCE(operation_steps.started_at, now())
		WHERE EXISTS (SELECT 1 FROM operations o WHERE o.id = $2 AND o.lease_token = $5 AND o.state = 'running')`, uuid.New(), operationID, index, name, token)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return store.ErrOperationLeaseLost
	}
	return nil
}

func finishStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, token int64, index int, state, detail string, result any) error {
	body, _ := json.Marshal(result)
	res, err := db.ExecContext(ctx, `UPDATE operation_steps s
		SET state = $4, detail = $5, result = $6, finished_at = now()
		WHERE s.operation_id = $1 AND s.step_index = $3
		  AND EXISTS (SELECT 1 FROM operations o WHERE o.id = $1 AND o.lease_token = $2 AND o.state = 'running')`, operationID, token, index, state, detail, body)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return store.ErrOperationLeaseLost
	}
	return nil
}

func safeError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	if len(message) > 500 {
		message = message[:500]
	}
	return message
}

type operationDefinition struct {
	autoRetry  bool
	systemOnly bool
}

// operationDefinitions is the single backend registry for supported operation
// types and whether a lost lease can be retried without reconciliation.
var operationDefinitions = map[string]operationDefinition{
	"agent_health":             {autoRetry: true},
	"agent_status":             {autoRetry: true},
	"ccd_read":                 {autoRetry: true},
	"certificate_issue":        {},
	"certificate_migrate_temp": {systemOnly: true},
	"certificate_renew":        {},
	"certificate_rotate":       {},
	"certificate_revoke":       {},
	"crl_publish":              {},
	"ccd_write":                {},
	"session_disconnect":       {},
	"certificate_policy_apply": {},
	"server_config_apply":      {},
	"server_config_rollback":   {},
	"network_apply":            {},
	"network_nat_apply":        {},
	"server_restart":           {},
	"backup_create":            {},
	"certificate_delete":       {},
	"user_delete":              {},
	"user_disable":             {},
}

// IsSystemOnlyType reports operation types that may only be inserted by
// server-side orchestration and must not be accepted by the generic operation
// creation endpoint.
func IsSystemOnlyType(operationType string) bool {
	definition, ok := operationDefinitions[operationType]
	return ok && definition.systemOnly
}

func autoRetryable(operationType string) bool {
	definition, ok := operationDefinitions[operationType]
	return ok && definition.autoRetry
}

func ValidateType(operationType string) error {
	if _, ok := operationDefinitions[operationType]; ok {
		return nil
	}
	return fmt.Errorf("unsupported operation type: %s", operationType)
}
