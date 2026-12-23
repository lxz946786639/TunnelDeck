package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

func TestTrashRestoreAndPurgeWithDB(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	userID, certificateID, certID, credentialID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	username := "trash-" + userID.String()
	replacementID := uuid.New()
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM traffic_samples WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id=$1)", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM connection_events WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id=$1)", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM vpn_sessions WHERE certificate_id=$1", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM certificate_versions WHERE certificate_id=$1", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM certificate_vpn_credentials WHERE certificate_id=$1", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM certificate_requests WHERE user_id=$1 OR certificate_id=$2", userID, certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM ip_allocations WHERE certificate_id=$1", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM certificates WHERE id=$1", certificateID)
		_, _ = db.ExecContext(ctx, "DELETE FROM users WHERE id=$1", userID)
		_, _ = db.ExecContext(ctx, "DELETE FROM users WHERE id=$1", replacementID)
	})
	if _, err := db.ExecContext(ctx, "INSERT INTO users(id,username,display_name,password_hash,role,account_type,state) VALUES($1,$2,'Recycle test','hash','user','long','active')", userID, username); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO certificates(id,user_id,name,platform,state,config_ready) VALUES($1,$2,'Recycle certificate','Windows','active',true)", certificateID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO certificate_versions(id,certificate_id,common_name,serial,state,issued_at,config_ready) VALUES($1,$2,$3,$4,'revoked',now(),false)", certID, certificateID, "trash-cn-"+certificateID.String(), "trash-serial-"+certificateID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO certificate_vpn_credentials(id,certificate_id,username,password_hash,mode,enabled,must_reset) VALUES($1,$2,$3,'hash','password',true,true)", credentialID, certificateID, "trash-vpn-"+certificateID.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginUserDeletion(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishUserDeletion(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindUser(ctx, userID); !IsNotFound(err) {
		t.Fatalf("deleted account remains visible: %v", err)
	}
	if _, _, err := s.FindUserByUsername(ctx, username); !IsNotFound(err) {
		t.Fatalf("deleted account still authenticates: %v", err)
	}
	if _, err := s.FindCertificateAsset(ctx, certificateID); !IsNotFound(err) {
		t.Fatalf("deleted certificate remains visible: %v", err)
	}
	items, err := s.ListTrash(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	var found *TrashItem
	for i := range items {
		if items[i].Type == "user" && items[i].ID == userID {
			found = &items[i]
		}
	}
	if found == nil || found.CertificateAssetCount != 1 {
		t.Fatalf("user trash aggregation missing certificate: %#v", items)
	}
	if err := s.RestoreTrash(ctx, "certificate", certificateID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("child certificate restore should require restoring its user first, got %v", err)
	}
	if err := s.PurgeTrash(ctx, "certificate", certificateID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("child certificate purge should require purging its user, got %v", err)
	}
	for _, item := range items {
		if item.Type == "certificate" && item.ID == certificateID {
			t.Fatal("child certificate should be represented by its user")
		}
	}
	if err := s.RestoreTrash(ctx, "user", userID); err != nil {
		t.Fatal(err)
	}
	user, err := s.FindUser(ctx, userID)
	if err != nil || user.State != "active" {
		t.Fatalf("user state not restored: %#v %v", user, err)
	}
	certificate, err := s.FindCertificateAsset(ctx, certificateID)
	if err != nil || certificate.State != "disabled" || certificate.ConfigReady {
		t.Fatalf("certificate was not restored disabled: %#v %v", certificate, err)
	}
	var credentialEnabled bool
	if err := db.QueryRowContext(ctx, "SELECT enabled FROM certificate_vpn_credentials WHERE id=$1", credentialID).Scan(&credentialEnabled); err != nil || credentialEnabled {
		t.Fatalf("restored certificate VPN credential enabled=%v err=%v", credentialEnabled, err)
	}
	if err := s.BeginUserDeletion(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishUserDeletion(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeTrash(ctx, "user", userID); err != nil {
		t.Fatal(err)
	}
	var serial, commonName, userName string
	if err := db.QueryRowContext(ctx, "SELECT serial,common_name FROM certificate_versions WHERE id=$1", certID).Scan(&serial, &commonName); err != nil {
		t.Fatal(err)
	}
	if serial != "trash-serial-"+certificateID.String() || commonName == "trash-cn-"+certificateID.String() {
		t.Fatalf("PKI history not anonymized/preserved: %q %q", serial, commonName)
	}
	if err := db.QueryRowContext(ctx, "SELECT username FROM users WHERE id=$1", userID).Scan(&userName); err != nil {
		t.Fatal(err)
	}
	if userName == username {
		t.Fatal("permanent deletion did not release username")
	}
	var credentialCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM certificate_vpn_credentials WHERE id=$1", credentialID).Scan(&credentialCount); err != nil || credentialCount != 0 {
		t.Fatalf("permanent delete retained VPN credential count=%d err=%v", credentialCount, err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO users(id,username,display_name,password_hash,role,account_type,state) VALUES($1,$2,'Replacement','hash','user','long','active')", replacementID, username); err != nil {
		t.Fatalf("released username cannot be reused: %v", err)
	}
}
