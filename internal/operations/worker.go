package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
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
var TerminalStates = []string{
	StateSucceeded, StateFailed, StateRolledBack, StatePartiallyFailed,
	StateManualRecoveryRequired, StateCancelled,
}

type Executor interface {
	Execute(context.Context, domain.Operation, json.RawMessage) (any, error)
}

type Worker struct {
	Store                *store.Store
	Executor             Executor
	Issuer               *CertificateIssuer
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
	if (op.Type == "certificate_renew" || op.Type == "certificate_rotate" || op.Type == "certificate_revoke" || op.Type == "crl_publish") && w.Lifecycle != nil {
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
	op, input, claimed, err := claim(ctx, w.Store.DB, w.Lease)
	if err != nil || !claimed {
		return claimed, err
	}
	if err := ensureStep(ctx, w.Store.DB, op.ID, 0, op.Type); err != nil {
		_ = w.Store.UpdateOperation(ctx, op.ID, StateFailed, 0, "OPERATION_STEP_FAILED", safeError(err), nil)
		return true, err
	}
	result, execErr := w.execute(ctx, op, input)
	if execErr != nil {
		_ = finishStep(ctx, w.Store.DB, op.ID, 0, "failed", safeError(execErr), nil)
		state := StateFailed
		if errors.Is(execErr, ErrConfigNotReady) {
			state = StateManualRecoveryRequired
		} else if strings.Contains(strings.ToLower(execErr.Error()), "rollback") {
			state = StateManualRecoveryRequired
		}
		_ = w.Store.UpdateOperation(ctx, op.ID, state, 0, "OPERATION_EXECUTION_FAILED", safeError(execErr), map[string]any{"step": op.Type})
		return true, nil
	}
	if err := finishStep(ctx, w.Store.DB, op.ID, 0, "succeeded", "", result); err != nil {
		_ = w.Store.UpdateOperation(ctx, op.ID, StateFailed, 0, "OPERATION_STEP_FAILED", safeError(err), nil)
		return true, err
	}
	if err := w.Store.UpdateOperation(ctx, op.ID, StateSucceeded, 1, "", "", result); err != nil {
		return true, err
	}
	return true, nil
}

// RunMultiStep executes an operation with multiple tracked steps and supports
// partial failure. Each step is recorded in operation_steps. If some steps
// succeed and others fail, the operation is marked partially_failed.
func (w *Worker) RunMultiStep(ctx context.Context, op domain.Operation, steps []MultiStep, executeStep func(ctx context.Context, step MultiStep, index int) (any, error)) error {
	results := make([]StepResult, 0, len(steps))
	failed := 0
	for i, step := range steps {
		if err := ensureStep(ctx, w.Store.DB, op.ID, i, step.Name); err != nil {
			return err
		}
		result, err := executeStep(ctx, step, i)
		if err != nil {
			failed++
			_ = finishStep(ctx, w.Store.DB, op.ID, i, "failed", safeError(err), nil)
			results = append(results, StepResult{Name: step.Name, State: "failed", Error: safeError(err)})
			if step.Critical {
				state := StateFailed
				if errors.Is(err, ErrConfigNotReady) {
					state = StateManualRecoveryRequired
				}
				_ = w.Store.UpdateOperation(ctx, op.ID, state, i, "STEP_FAILED", safeError(err), map[string]any{"results": results})
				return err
			}
			continue
		}
		_ = finishStep(ctx, w.Store.DB, op.ID, i, "succeeded", "", result)
		results = append(results, StepResult{Name: step.Name, State: "succeeded", Result: result})
	}
	if failed > 0 {
		_ = w.Store.UpdateOperation(ctx, op.ID, StatePartiallyFailed, len(steps), "PARTIAL_FAILURE", fmt.Sprintf("%d step(s) failed", failed), map[string]any{"results": results})
		return fmt.Errorf("operation completed with %d failed step(s)", failed)
	}
	_ = w.Store.UpdateOperation(ctx, op.ID, StateSucceeded, len(steps), "", "", map[string]any{"results": results})
	return nil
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

func claim(ctx context.Context, db *sql.DB, lease time.Duration) (domain.Operation, json.RawMessage, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Operation{}, nil, false, err
	}
	defer tx.Rollback()
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM operations
		WHERE state = 'queued' OR (state = 'running' AND (lease_until IS NULL OR lease_until < now()))
		ORDER BY created_at, id
		FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Operation{}, nil, false, nil
	}
	if err != nil {
		return domain.Operation{}, nil, false, err
	}
	var op domain.Operation
	var input []byte
	if err := tx.QueryRowContext(ctx, `UPDATE operations SET state = 'running', lease_until = now() + $2::interval, attempts = attempts + 1, updated_at = now() WHERE id = $1 RETURNING id, type, target_type, target_id, state, request_id, current_step, attempts, COALESCE(error_code,''), COALESCE(error_message,''), input, created_at, updated_at`, id, lease.String()).Scan(&op.ID, &op.Type, &op.TargetType, &op.TargetID, &op.State, &op.RequestID, &op.CurrentStep, &op.Attempts, &op.ErrorCode, &op.ErrorMessage, &input, &op.CreatedAt, &op.UpdatedAt); err != nil {
		return domain.Operation{}, nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Operation{}, nil, false, err
	}
	return op, input, true, nil
}

func ensureStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, index int, name string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO operation_steps(id, operation_id, step_index, name, state, started_at) VALUES ($1,$2,$3,$4,'running',now()) ON CONFLICT (operation_id, step_index) DO UPDATE SET state = 'running', started_at = COALESCE(operation_steps.started_at, now())`, uuid.New(), operationID, index, name)
	return err
}

func finishStep(ctx context.Context, db *sql.DB, operationID uuid.UUID, index int, state, detail string, result any) error {
	body, _ := json.Marshal(result)
	_, err := db.ExecContext(ctx, `UPDATE operation_steps SET state = $3, detail = $4, result = $5, finished_at = now() WHERE operation_id = $1 AND step_index = $2`, operationID, index, state, detail, body)
	return err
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

func ValidateType(operationType string) error {
	switch operationType {
	case "agent_health", "agent_status", "certificate_issue", "certificate_renew", "certificate_rotate", "certificate_revoke", "crl_publish", "ccd_write", "ccd_read", "session_disconnect", "certificate_policy_apply", "server_config_apply", "server_config_rollback", "network_apply", "network_nat_apply", "server_restart", "backup_create":
		return nil
	default:
		return fmt.Errorf("unsupported operation type: %s", operationType)
	}
}
