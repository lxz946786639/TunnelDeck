package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

func TestLegacyTempCertificateMigrationQueueAndCompletionWithDB(t *testing.T) {
	st, ctx := openAccountLifecycleTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	username := "mig-" + uuid.NewString()[:8]
	user := domain.User{
		ID: uuid.New(), Username: username, DisplayName: "迁移测试", Source: "manual",
		Role: domain.RoleUser, AccountType: "long", State: domain.AccountActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, user, "x"); err != nil {
		t.Fatalf("create user: %v", err)
	}
	certID := uuid.New()
	policyID := uuid.New()
	oldVersionID := uuid.New()
	oldCredentialID := uuid.New()
	oldCN := username + "-Ab12Cd"
	oldSerial := "LEG-" + uuid.NewString()[:8]
	oldNotAfter := now.Add(time.Hour)
	t.Cleanup(func() {
		db := st.DB
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_user_states WHERE notification_id IN (
			SELECT id FROM notifications WHERE (type='operation' AND source_id IN (SELECT id FROM operations WHERE target_id=$1 OR target_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1)))
			   OR (type='certificate_request' AND source_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1)))`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notifications WHERE (type='operation' AND source_id IN (SELECT id FROM operations WHERE target_id=$1 OR target_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1)))
			   OR (type='certificate_request' AND source_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1))`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM operation_steps WHERE operation_id IN (SELECT id FROM operations WHERE target_id=$1 OR target_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1))`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM operations WHERE target_id=$1 OR target_id IN (SELECT id FROM certificate_requests WHERE certificate_id=$1)`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificate_requests WHERE certificate_id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificate_vpn_credentials WHERE certificate_id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `UPDATE certificates SET active_routing_policy_revision_id=NULL WHERE id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `UPDATE certificate_versions SET issued_policy_revision_id=NULL WHERE certificate_id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM routing_policy_revisions WHERE certificate_id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificate_versions WHERE certificate_id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM certificates WHERE id=$1`, certID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
	})

	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificates(id,user_id,name,platform,current_cn,certificate_type,state,config_ready,created_at)
		VALUES($1,$2,$3,'Linux',$3,'temp','active',true,now())`, certID, user.ID, oldCN); err != nil {
		t.Fatalf("insert legacy certificate: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO routing_policy_revisions(id,certificate_id,version,schema_version,mode,route_cidrs,dns_servers,bypass_dhcp,inherited,source,canonical_digest,result)
		VALUES($1,$2,1,1,'split_tunnel','["172.16.30.0/24"]'::jsonb,'[]'::jsonb,false,false,'temp_cert_config',$3,'applied')`, policyID, certID, "legacy-policy-"+policyID.String()); err != nil {
		t.Fatalf("insert policy: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_versions(id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_policy_revision_id,config_ready)
		VALUES($1,$2,$3,$4,'',$5,$6,$7,$8,true)`, oldVersionID, certID, oldCN, oldSerial, "valid", now.Add(-time.Hour), oldNotAfter, policyID); err != nil {
		t.Fatalf("insert legacy version: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `UPDATE certificates SET active_routing_policy_revision_id=$2 WHERE id=$1`, certID, policyID); err != nil {
		t.Fatalf("set active policy: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_vpn_credentials(id,certificate_id,username,password_hash,mode,enabled,must_reset,initial_password_encrypted,initial_password_source,password_status)
		VALUES($1,$2,$3,'old-hash','password',true,false,'old-cipher','auto','initial')`, oldCredentialID, certID, "vpn-"+uuid.NewString()[:8]); err != nil {
		t.Fatalf("insert legacy credential: %v", err)
	}

	candidate := legacyTempCandidate{CertificateID: certID, UserID: user.ID, Username: username, OldCommonName: oldCN}
	queued, err := st.queueOneLegacyTempMigration(ctx, candidate, 6)
	if err != nil {
		t.Fatalf("queue migration: %v", err)
	}
	if queued != 1 {
		t.Fatalf("queued = %d, want 1", queued)
	}
	queued, err = st.queueOneLegacyTempMigration(ctx, candidate, 6)
	if err != nil || queued != 0 {
		t.Fatalf("second queue = %d, %v; want 0, nil", queued, err)
	}
	key := "temp-cert-name-migration:" + certID.String() + ":" + oldCN
	var opID uuid.UUID
	var rawInput []byte
	if err := st.DB.QueryRowContext(ctx, `SELECT id, input FROM operations WHERE idempotency_key=$1`, key).Scan(&opID, &rawInput); err != nil {
		t.Fatalf("read migration operation: %v", err)
	}
	var input TempCertificateMigrationInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		t.Fatalf("decode migration input: %v", err)
	}
	if input.CertificateID != certID || input.OldCommonName != oldCN || !domain.IsTempCertificateCommonName(input.NewCommonName) {
		t.Fatalf("unexpected migration input: %+v", input)
	}
	if input.NewCommonName != normalizeTempCNBase(username)+"-temp-"+input.NewCommonName[len(input.NewCommonName)-6:] {
		t.Fatalf("new name %q does not follow username-temp-6 rule", input.NewCommonName)
	}

	newVersionID := uuid.New()
	newNotAfter := now.Add(6 * time.Hour)
	completion := TempCertificateMigrationCompletion{
		CertificateID: certID, UserID: user.ID, OldCommonName: oldCN, NewCommonName: input.NewCommonName,
		NewVersionID: newVersionID, OperationID: opID, Serial: "MIG-" + uuid.NewString()[:8],
		Fingerprint: "AA:BB", NotBefore: now, NotAfter: newNotAfter, PolicyID: policyID,
		Policy:    domain.RoutingPolicy{Mode: domain.PolicySplitTunnel, RouteCIDRs: []string{"172.16.30.0/24"}, Source: "temp_cert_config", Schema: 1},
		RequestID: input.RequestID, PasswordHash: "new-hash", PasswordEncrypted: "new-cipher", PasswordSource: "auto",
		Metadata: map[string]any{"purpose": "temp_migration", "certificate_type": "temp", "validity_hours": 6},
	}
	if err := st.CompleteTempCertificateMigration(ctx, completion); err != nil {
		t.Fatalf("complete migration: %v", err)
	}
	// Idempotent re-completion must not create a second version or request.
	if err := st.CompleteTempCertificateMigration(ctx, completion); err != nil {
		t.Fatalf("repeat completion: %v", err)
	}
	var certName, certCN, certState string
	var configReady bool
	var activePolicy uuid.UUID
	if err := st.DB.QueryRowContext(ctx, `SELECT name,current_cn,state,config_ready,active_routing_policy_revision_id FROM certificates WHERE id=$1`, certID).Scan(&certName, &certCN, &certState, &configReady, &activePolicy); err != nil {
		t.Fatalf("read migrated certificate: %v", err)
	}
	if certName != input.NewCommonName || certCN != input.NewCommonName || certState != "active" || !configReady || activePolicy != policyID {
		t.Fatalf("unexpected migrated asset: name=%q cn=%q state=%q ready=%v policy=%s", certName, certCN, certState, configReady, activePolicy)
	}
	var oldState string
	var revokedAt *time.Time
	if err := st.DB.QueryRowContext(ctx, `SELECT state,revoked_at FROM certificate_versions WHERE id=$1`, oldVersionID).Scan(&oldState, &revokedAt); err != nil {
		t.Fatalf("read old version: %v", err)
	}
	if oldState != "superseded" || revokedAt == nil {
		t.Fatalf("old version state=%q revoked_at=%v, want superseded with revoked_at", oldState, revokedAt)
	}
	var versionState, versionCN string
	var versionNotAfter time.Time
	if err := st.DB.QueryRowContext(ctx, `SELECT state,common_name,not_after FROM certificate_versions WHERE id=$1`, newVersionID).Scan(&versionState, &versionCN, &versionNotAfter); err != nil {
		t.Fatalf("read new version: %v", err)
	}
	if versionState != "valid" || versionCN != input.NewCommonName || !versionNotAfter.Equal(newNotAfter) {
		t.Fatalf("unexpected new version: state=%q cn=%q not_after=%v", versionState, versionCN, versionNotAfter)
	}
	var credUsername, passwordStatus, encrypted string
	if err := st.DB.QueryRowContext(ctx, `SELECT username,password_status,initial_password_encrypted FROM certificate_vpn_credentials WHERE certificate_id=$1`, certID).Scan(&credUsername, &passwordStatus, &encrypted); err != nil {
		t.Fatalf("read migrated credential: %v", err)
	}
	if credUsername != input.NewCommonName || passwordStatus != "initial" || encrypted != "new-cipher" {
		t.Fatalf("unexpected credential: username=%q status=%q encrypted=%q", credUsername, passwordStatus, encrypted)
	}
	var reqState, reqKind, reqUsername, reqReason string
	var deliveryReady bool
	var revealedAt *time.Time
	if err := st.DB.QueryRowContext(ctx, `SELECT state,kind,vpn_username,reason,credential_delivery_ready,password_revealed_at FROM certificate_requests WHERE id=$1`, input.RequestID).Scan(&reqState, &reqKind, &reqUsername, &reqReason, &deliveryReady, &revealedAt); err != nil {
		t.Fatalf("read migration delivery request: %v", err)
	}
	if reqState != "approved" || reqKind != "quick_temp" || reqUsername != input.NewCommonName || reqReason != TempCertificateMigrationReason || !deliveryReady || revealedAt != nil {
		t.Fatalf("unexpected migration request: state=%q kind=%q username=%q reason=%q ready=%v revealed_at=%v", reqState, reqKind, reqUsername, reqReason, deliveryReady, revealedAt)
	}
	var versionCount, requestCount int
	_ = st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM certificate_versions WHERE certificate_id=$1`, certID).Scan(&versionCount)
	_ = st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM certificate_requests WHERE certificate_id=$1 AND reason=$2`, certID, TempCertificateMigrationReason).Scan(&requestCount)
	if versionCount != 2 || requestCount != 1 {
		t.Fatalf("idempotency counts: versions=%d requests=%d, want 2 and 1", versionCount, requestCount)
	}
}
