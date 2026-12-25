package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostnat"
	"tunneldeck-openvpn/internal/store"
)

// networkNAT returns the cached host NAT status plus the expected defaults.
//
// "expected" mirrors the saved network defaults (what the admin wants);
// "actual" is the last observed host state from the natprobe collector, with
// a stale flag when the observation is older than the fresh window.
func (s *Server) networkNAT(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	defaults, err := s.Store.LatestNetworkDefaults(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "NAT_STATUS_FAILED", "NAT 状态读取失败", nil)
		return
	}
	status, ok, err := s.Store.LatestNATStatus(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "NAT_STATUS_FAILED", "NAT 状态读取失败", nil)
		return
	}
	actual := map[string]any{
		"exists":          false,
		"chain":           defaults.NATChain,
		"forward_enabled": false,
		"probed_at":       nil,
		"stale":           true,
	}
	if ok {
		stale := status.ProbedAt == nil || time.Since(*status.ProbedAt) > hostProbeFreshWindow
		actual = map[string]any{
			"exists":          status.Exists,
			"chain":           status.Chain,
			"forward_enabled": status.ForwardEnabled,
			"probed_at":       status.ProbedAt,
			"stale":           stale,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nat": map[string]any{
		"enabled":  defaults.NATEnabled,
		"chain":    defaults.NATChain,
		"expected": map[string]any{"enabled": defaults.NATEnabled, "chain": defaults.NATChain, "forward_enabled": defaults.ForwardEnabled},
		"actual":   actual,
	}})
}

// networkNATProbe runs the read-only host NAT state check now and caches the
// result. It never modifies host configuration.
func (s *Server) networkNATProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	collector := s.HostNAT
	if collector == nil {
		collector = hostnat.New(s.Config.DockerSocket)
	}
	result, err := collector.Probe(r.Context())
	if err != nil {
		s.audit(r, nil, "network.nat_probe", "system", nil, "failed", map[string]any{"error": err.Error()})
		writeError(w, r, http.StatusBadGateway, "HOST_NAT_PROBE_FAILED", "宿主 NAT 状态探测失败", map[string]any{"detail": err.Error()})
		return
	}
	probedAt := result.CollectedAt
	if probedAt.IsZero() {
		probedAt = time.Now().UTC()
	}
	if err := s.Store.SaveNATStatus(r.Context(), store.NATStatus{
		Chain:          result.Chain,
		Exists:         result.Exists,
		ForwardEnabled: result.ForwardEnabled,
		ProbedAt:       &probedAt,
	}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "NAT_STATUS_CACHE_FAILED", "NAT 状态缓存失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	var actorID *uuid.UUID
	if session.User.ID.String() != "" {
		actorID = &session.User.ID
	}
	s.audit(r, actorID, "network.nat_probe", "system", nil, "succeeded", map[string]any{
		"chain":           result.Chain,
		"exists":          result.Exists,
		"forward_enabled": result.ForwardEnabled,
	})
	writeJSON(w, http.StatusOK, map[string]any{"nat": map[string]any{
		"exists":          result.Exists,
		"chain":           result.Chain,
		"forward_enabled": result.ForwardEnabled,
		"probed_at":       probedAt,
		"stale":           false,
	}})
}

// networkNATApply creates an operation that brings the host iptables nat
// table in line with the saved network defaults. The request body is ignored;
// all parameters derive from the stored defaults and the default address pool.
func (s *Server) networkNATApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "network_nat_apply", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		idempotencyKey = requestIDFromContext(r.Context())
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	applyInput := map[string]any{"actor_id": session.User.ID}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "宿主 NAT 应用任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "network.nat_apply_requested", "system", nil, op.RequestID, "api", "accepted", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}
