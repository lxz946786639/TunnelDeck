package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/openvpn"
	"tunneldeck-openvpn/internal/store"
)

// statusAgent is the subset of the agent client the collector consumes.
// Keeping it an interface lets tests drive collect() with a fake agent.
type statusAgent interface {
	ReadStatus(ctx context.Context, requestID string) (any, error)
	ReadHookEvents(ctx context.Context, requestID string) (any, error)
}

// Collector polls the agent for OpenVPN status snapshots and persists them.
// It runs as a background goroutine started by the API process.
type Collector struct {
	Store    *store.Store
	Agent    statusAgent
	Interval time.Duration
}

func (c *Collector) Run(ctx context.Context) {
	if c.Interval <= 0 {
		c.Interval = 15 * time.Second
	}
	ticker := time.NewTicker(c.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.collect(ctx); err != nil {
				log.Printf("connection collector: %v", err)
			}
			if err := c.processHookEvents(ctx); err != nil {
				log.Printf("connection collector hooks: %v", err)
			}
		}
	}
}

func (c *Collector) collect(ctx context.Context) error {
	result, err := c.Agent.ReadStatus(ctx, "collector-"+uuid.NewString()[:8])
	if err != nil {
		return err
	}
	snapshot, err := parseSnapshot(result)
	if err != nil {
		return err
	}
	for _, session := range snapshot.Sessions {
		// Skip placeholder entries: OpenVPN reports "UNDEF" (or an empty
		// common name) for connections that opened TCP but never completed
		// authentication. They carry no certificate, user or VPN IP and are
		// probe noise (often from the docker bridge gateway), so they are
		// not persisted as sessions.
		if isUnattributedPlaceholder(session.CommonName) {
			continue
		}
		certificateID, certificateVersionID, err := c.certificateIDsForCN(ctx, session.CommonName)
		if err != nil {
			return err
		}
		record := store.VPNSession{
			ID:                   uuid.New(),
			CertificateID:        certificateID,
			CertificateVersionID: certificateVersionID,
			ServerEpoch:          snapshot.Epoch,
			ConnectionID:         itoa(session.CID),
			CommonName:           session.CommonName,
			SourceIP:             sourceIP(session.SourceIP, session.RealAddress),
			VPNIP:                session.VPNAddress,
			StartedAt:            parseTime(session.StartedAt),
			LastSampledAt:        &snapshot.CapturedAt,
			BytesIn:              session.BytesIn,
			BytesOut:             session.BytesOut,
			Source:               "agent_snapshot",
			Confidence:           "high",
		}
		if err := c.Store.UpsertVPNSession(ctx, record); err != nil {
			return err
		}
	}
	// Reconcile: any active session for this epoch that is no longer present
	// in the live status has vanished (server restart, missed hook, abrupt
	// drop). Close it so it stops appearing in the realtime list.
	// Placeholder sessions were never recorded, so they are excluded here too.
	present := make([]string, 0, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		if isUnattributedPlaceholder(session.CommonName) {
			continue
		}
		present = append(present, itoa(session.CID))
	}
	if err := c.Store.EndSessionsNotIn(ctx, snapshot.Epoch, present, "absent_from_status"); err != nil {
		return err
	}
	return nil
}

// isUnattributedPlaceholder reports whether a CLIENT_LIST common name is
// OpenVPN's placeholder for an unauthenticated connection. The placeholder
// is exactly "UNDEF"; an empty name means the same (no identity at all).
func isUnattributedPlaceholder(commonName string) bool {
	cn := strings.TrimSpace(commonName)
	return cn == "" || cn == "UNDEF"
}

func (c *Collector) certificateIDsForCN(ctx context.Context, cn string) (*uuid.UUID, *uuid.UUID, error) {
	cert, err := c.Store.FindCertificateByCN(ctx, cn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &cert.CertificateID, &cert.ID, nil
}

type snapshotPayload struct {
	Epoch    string `json:"epoch"`
	Sessions []struct {
		CID         int    `json:"cid"`
		CommonName  string `json:"common_name"`
		RealAddress string `json:"real_address"`
		SourceIP    string `json:"source_ip"`
		VPNAddress  string `json:"vpn_address"`
		StartedAt   string `json:"started_at"`
		BytesIn     int64  `json:"bytes_in"`
		BytesOut    int64  `json:"bytes_out"`
	} `json:"sessions"`
	CapturedAt time.Time `json:"captured_at"`
}

func parseSnapshot(result any) (snapshotPayload, error) {
	var payload snapshotPayload
	body, err := json.Marshal(result)
	if err != nil {
		return payload, err
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return payload, err
	}
	if payload.Epoch == "" {
		return payload, errors.New("snapshot missing epoch")
	}
	return payload, nil
}

// sourceIP prefers the parsed source IP and falls back to the raw real
// address field when the parser could not split it.
func sourceIP(parsed, raw string) string {
	if parsed != "" {
		return parsed
	}
	return raw
}

func parseTime(value string) *time.Time {
	if value == "" {
		return nil
	}
	parsed, err := time.Parse("2006-01-02 15:04:05", value)
	if err != nil {
		return nil
	}
	return &parsed
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	negative := i < 0
	if negative {
		i = -i
	}
	digits := ""
	for i > 0 {
		digits = string(rune('0'+i%10)) + digits
		i /= 10
	}
	if negative {
		digits = "-" + digits
	}
	return digits
}

// processHookEvents drains the agent's hook spool and reconciles the events
// against snapshot-tracked sessions. Hook events are the authoritative
// connect/disconnect signal; the management poller remains the source for
// live byte counters and presence.
func (c *Collector) processHookEvents(ctx context.Context) error {
	result, err := c.Agent.ReadHookEvents(ctx, "collector-hooks-"+uuid.NewString()[:8])
	if err != nil {
		return err
	}
	payload, err := parseHookEvents(result)
	if err != nil {
		return err
	}
	for _, event := range payload.Events {
		if err := c.recordHookEvent(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func (c *Collector) recordHookEvent(ctx context.Context, event openvpn.HookEvent) error {
	eventAt := event.EventAt()
	// Deterministic idempotency key: one event per CN per second per type.
	eventKey := fmt.Sprintf("hook-%s-%s-%d", event.Event, event.CommonName, event.UnixTime)

	var sessionID uuid.UUID
	switch event.Event {
	case "connected":
		// 连接 hook 是"最近连接"的第一手信号：立即推进证书的 last_seen_at，
		// 不必等下一次 15 秒快照轮询。
		if err := c.Store.TouchCertificateLastSeenByCN(ctx, event.CommonName, eventAt); err != nil {
			return err
		}
		session, err := c.Store.FindLatestSessionByCN(ctx, event.CommonName)
		if err != nil {
			return err
		}
		if session != nil {
			sessionID = session.ID
		}
		return c.Store.RecordConnectionEvent(ctx, sessionID, eventKey, "connected", eventAt, "hook", "high", map[string]any{
			"common_name":    event.CommonName,
			"remote_ip":      event.RemoteIP,
			"bytes_received": event.BytesReceived,
			"bytes_sent":     event.BytesSent,
		})
	case "disconnected":
		// The hook spool can deliver events out of order (a late disconnect
		// from a previous connection arrives after a new one started), so
		// only sessions that were already open when the event fired are
		// eligible for closure.
		if err := c.Store.EndSessionByCN(ctx, event.CommonName, "client_disconnect_hook", eventAt); err != nil {
			return err
		}
		session, err := c.Store.FindLatestSessionByCN(ctx, event.CommonName)
		if err != nil {
			return err
		}
		if session != nil {
			sessionID = session.ID
		}
		return c.Store.RecordConnectionEvent(ctx, sessionID, eventKey, "disconnected", eventAt, "hook", "high", map[string]any{
			"common_name":    event.CommonName,
			"reason":         event.Reason,
			"duration":       event.Duration,
			"bytes_received": event.BytesReceived,
			"bytes_sent":     event.BytesSent,
		})
	default:
		return nil
	}
}

type hookEventsPayload struct {
	Events []openvpn.HookEvent `json:"events"`
}

func parseHookEvents(result any) (hookEventsPayload, error) {
	var payload hookEventsPayload
	body, err := json.Marshal(result)
	if err != nil {
		return payload, err
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return payload, err
	}
	return payload, nil
}
