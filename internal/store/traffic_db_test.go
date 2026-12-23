package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestTrafficRanksAggregateCertificateAndUserTrafficWithDB verifies aggregate
// identities and the prior-window sample baseline against PostgreSQL.
func TestTrafficRanksAggregateCertificateAndUserTrafficWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed traffic ranking test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	s := &Store{DB: db}
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userOne, userTwo := uuid.New(), uuid.New()
	certificateA, certificateB, certificateC, certificateD := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	userOneName, userTwoName := "traffic-user-"+userOne.String()[:8], "traffic-user-"+userTwo.String()[:8]
	certificateIDs := []uuid.UUID{certificateA, certificateB, certificateC, certificateD}
	userIDs := []uuid.UUID{userOne, userTwo}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM traffic_samples WHERE session_id IN (SELECT id FROM vpn_sessions WHERE server_epoch = $1)`, "traffic-test-"+certificateA.String())
		_, _ = db.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE server_epoch = $1`, "traffic-test-"+certificateA.String())
		_, _ = db.ExecContext(ctx, `DELETE FROM certificate_versions WHERE id = ANY($1::uuid[])`, certificateIDs)
		_, _ = db.ExecContext(ctx, `DELETE FROM certificates WHERE id = ANY($1::uuid[])`, certificateIDs)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, userIDs)
	})
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '流量测试用户一', 'x', 'user', 'long', 'active'),
		       ($3, $4, '流量测试用户二', 'x', 'user', 'long', 'active')`,
		userOne, userOneName, userTwo, userTwoName); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	for _, certificate := range []struct {
		id     uuid.UUID
		certID uuid.UUID
		owner  *uuid.UUID
		common string
		name   string
	}{
		{certificateA, certificateA, &userOne, "traffic-cn-a-" + certificateA.String()[:8], "设备 A"},
		{certificateB, certificateB, &userOne, "traffic-cn-b-" + certificateB.String()[:8], "设备 B"},
		{certificateC, certificateC, nil, "traffic-cn-c-" + certificateC.String()[:8], "独立证书 C"},
		{certificateD, certificateD, &userTwo, "traffic-cn-d-" + certificateD.String()[:8], "设备 D"},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO certificates(id, user_id, name, platform, current_cn, state) VALUES ($1, $2, $3, 'other', $4, 'active')`, certificate.id, certificate.owner, certificate.name, certificate.common); err != nil {
			t.Fatalf("seed certificate %s: %v", certificate.id, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO certificate_versions(id, certificate_id, common_name, serial, state, not_after) VALUES ($1, $2, $3, $4, 'valid', now() + interval '1 year')`,
			certificate.certID, certificate.id, certificate.common, "traffic-serial-"+certificate.id.String()); err != nil {
			t.Fatalf("seed certificate for %s: %v", certificate.id, err)
		}
	}

	from := time.Date(2026, time.December, 22, 0, 0, 0, 0, trafficLocation)
	to := from.Add(4*time.Hour + 30*time.Minute)
	insertSession := func(id, certificateID, certID *uuid.UUID, commonName string, connection string) uuid.UUID {
		t.Helper()
		sessionID := uuid.New()
		if _, err := db.ExecContext(ctx, `INSERT INTO vpn_sessions(id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name, source, confidence) VALUES ($1, $2, $3, $4, $5, $6, 'agent_snapshot', 'high')`,
			sessionID, certificateID, certID, "traffic-test-"+certificateA.String(), connection, commonName); err != nil {
			t.Fatalf("seed session %s: %v", sessionID, err)
		}
		return sessionID
	}
	insertSample := func(session uuid.UUID, at time.Time, in, out int64) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO traffic_samples(id, session_id, sampled_at, bytes_in, bytes_out, epoch) VALUES ($1, $2, $3, $4, $5, 'traffic-test')`, uuid.New(), session, at, in, out); err != nil {
			t.Fatalf("seed sample: %v", err)
		}
	}

	first := insertSession(&certificateA, &certificateA, &certificateA, "traffic-cn-a-"+certificateA.String()[:8], "session-a1")
	insertSample(first, from.Add(-time.Hour), 100, 40)
	insertSample(first, from.Add(time.Hour), 150, 70)
	insertSample(first, from.Add(2*time.Hour), 180, 90)
	second := insertSession(&certificateA, &certificateA, &certificateA, "traffic-cn-a-"+certificateA.String()[:8], "session-a2")
	insertSample(second, from.Add(90*time.Minute), 25, 5)
	third := insertSession(&certificateB, &certificateB, &certificateB, "traffic-cn-b-"+certificateB.String()[:8], "session-b1")
	insertSample(third, from.Add(time.Hour), 40, 80)
	// Existing sessions without certificate/certificate foreign keys must be
	// resolved by CN for both certificate and account aggregation.
	fourth := insertSession(nil, nil, nil, "traffic-cn-b-"+certificateB.String()[:8], "session-b-legacy")
	insertSample(fourth, from.Add(2*time.Hour), 10, 2)
	fifth := insertSession(&certificateC, &certificateC, &certificateC, "traffic-cn-c-"+certificateC.String()[:8], "session-independent")
	insertSample(fifth, from.Add(time.Hour), 7, 3)
	sixth := insertSession(&certificateD, &certificateD, &certificateD, "traffic-cn-d-"+certificateD.String()[:8], "session-user-two")
	insertSample(sixth, from.Add(time.Hour), 200, 50)

	certificates, err := s.trafficRanksInWindow(ctx, from, to, TrafficRankByCertificate, 10)
	if err != nil {
		t.Fatalf("certificate ranks: %v", err)
	}
	if len(certificates) != 4 {
		t.Fatalf("certificate rank count = %d, want 4: %+v", len(certificates), certificates)
	}
	if got := certificates[0]; got.Key != "certificate:"+certificateD.String() || got.BytesIn != 200 || got.BytesOut != 50 || got.Sessions != 1 {
		t.Fatalf("first certificate rank = %+v", got)
	}
	wantAKey := "certificate:" + certificateA.String()
	var rankA *TrafficRank
	var rankB *TrafficRank
	for i := range certificates {
		if certificates[i].Key == wantAKey {
			rankA = &certificates[i]
		}
		if certificates[i].Key == "certificate:"+certificateB.String() {
			rankB = &certificates[i]
		}
	}
	if rankA == nil || rankA.BytesIn != 105 || rankA.BytesOut != 55 || rankA.Sessions != 2 {
		t.Fatalf("same-certificate sessions were not aggregated: %+v", rankA)
	}
	if rankB == nil || rankB.BytesIn != 50 || rankB.BytesOut != 82 || rankB.Sessions != 2 {
		t.Fatalf("CN-resolved legacy session was not grouped: %+v", rankB)
	}

	users, err := s.trafficRanksInWindow(ctx, from, to, TrafficRankByUser, 10)
	if err != nil {
		t.Fatalf("user ranks: %v", err)
	}
	if len(users) != 3 {
		t.Fatalf("user rank count = %d, want 3: %+v", len(users), users)
	}
	var ownerRank, independentRank *TrafficRank
	for i := range users {
		if users[i].Key == "user:"+userOne.String() {
			ownerRank = &users[i]
		}
		if users[i].Key == "unassigned" {
			independentRank = &users[i]
		}
	}
	if ownerRank == nil || ownerRank.BytesIn != 155 || ownerRank.BytesOut != 137 || ownerRank.Sessions != 4 {
		t.Fatalf("owned sessions were not aggregated by user: %+v", ownerRank)
	}
	if independentRank == nil || independentRank.Label != "独立证书" || independentRank.BytesIn != 7 || independentRank.Sessions != 1 {
		t.Fatalf("independent-certificate traffic was not grouped: %+v", independentRank)
	}

	series, err := s.trafficSeriesInWindow(ctx, "day", from, to)
	if err != nil {
		t.Fatalf("Beijing-hour traffic series: %v", err)
	}
	if len(series) != 5 || !series[0].At.Equal(from) || series[1].BytesIn != 322 || series[1].BytesOut != 168 {
		t.Fatalf("unexpected timezone-aligned buckets or prior-window deltas: %+v", series)
	}
}
