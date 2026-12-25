package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

type AccountState string

const (
	AccountActive     AccountState = "active"
	AccountFirstLogin AccountState = "first_login"
	AccountDisabled   AccountState = "disabled"
	AccountExpired    AccountState = "expired"
	AccountExpiring   AccountState = "expiring"
	AccountDisabling  AccountState = "disabling"
)

type CertificateAssetState string

const (
	CertificateAssetPending  CertificateAssetState = "pending"
	CertificateAssetActive   CertificateAssetState = "active"
	CertificateAssetDisabled CertificateAssetState = "disabled"
	CertificateAssetDeleted  CertificateAssetState = "deleted"
	CertificateAssetExpiring CertificateAssetState = "expiring"
	CertificateAssetFailed   CertificateAssetState = "failed"
	CertificateAssetRejected CertificateAssetState = "rejected"
)

type CertificateState string

const (
	CertificatePending    CertificateState = "pending"
	CertificateValid      CertificateState = "valid"
	CertificateExpiring   CertificateState = "expiring"
	CertificateExpired    CertificateState = "expired"
	CertificateRevoking   CertificateState = "revoking"
	CertificateRevoked    CertificateState = "revoked"
	CertificateSuperseded CertificateState = "superseded"
	CertificateFailed     CertificateState = "failed"
)

type PolicyMode string

const (
	PolicyFullTunnel  PolicyMode = "full_tunnel"
	PolicySplitTunnel PolicyMode = "split_tunnel"
)

type RoutingPolicy struct {
	Mode        PolicyMode `json:"mode"`
	RouteCIDRs  []string   `json:"route_cidrs"`
	DNSServers  []string   `json:"dns_servers"`
	BypassDHCP  bool       `json:"bypass_dhcp"`
	Inherited   bool       `json:"inherited"`
	Source      string     `json:"source"`
	Schema      int        `json:"schema"`
	CanonicalID string     `json:"canonical_id,omitempty"`
}

func (p RoutingPolicy) Normalize(allowedRoutes, allowedDNS []netip.Prefix, vpn netip.Prefix) (RoutingPolicy, error) {
	if p.Schema == 0 {
		p.Schema = 1
	}
	if p.Mode != PolicyFullTunnel && p.Mode != PolicySplitTunnel {
		return RoutingPolicy{}, errors.New("routing policy mode is invalid")
	}
	if p.Mode == PolicyFullTunnel && len(p.RouteCIDRs) > 0 {
		return RoutingPolicy{}, errors.New("full tunnel cannot include split routes")
	}
	if p.Mode == PolicySplitTunnel {
		seen := map[string]struct{}{}
		out := make([]string, 0, len(p.RouteCIDRs))
		for _, raw := range p.RouteCIDRs {
			prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
			if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
				return RoutingPolicy{}, fmt.Errorf("invalid route CIDR: %s", raw)
			}
			prefix = prefix.Masked()
			// An empty allowedRoutes list means "no allowlist configured", which is
			// treated as unrestricted (mirrors freezePolicy's permissive prefix used
			// at issuance time). A configured list is enforced strictly.
			if len(allowedRoutes) > 0 {
				allowed := false
				for _, candidate := range allowedRoutes {
					if candidate.Contains(prefix.Addr()) && candidate.Bits() <= prefix.Bits() {
						allowed = true
						break
					}
				}
				if !allowed {
					return RoutingPolicy{}, fmt.Errorf("route CIDR is not allowed: %s", prefix)
				}
			}
			if prefix.Overlaps(vpn) {
				return RoutingPolicy{}, fmt.Errorf("route CIDR overlaps VPN network: %s", prefix)
			}
			key := prefix.String()
			if _, ok := seen[key]; ok {
				return RoutingPolicy{}, fmt.Errorf("duplicate route CIDR: %s", key)
			}
			for _, existing := range out {
				previous, _ := netip.ParsePrefix(existing)
				if previous.Overlaps(prefix) {
					return RoutingPolicy{}, fmt.Errorf("overlapping route CIDR: %s", key)
				}
			}
			seen[key] = struct{}{}
			out = append(out, key)
		}
		sort.Strings(out)
		p.RouteCIDRs = out
	} else {
		p.RouteCIDRs = nil
	}

	dns := make([]string, 0, len(p.DNSServers))
	seenDNS := map[string]struct{}{}
	for _, raw := range p.DNSServers {
		address, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || !address.Is4() {
			return RoutingPolicy{}, fmt.Errorf("invalid DNS address: %s", raw)
		}
		key := address.String()
		if _, ok := seenDNS[key]; ok {
			continue
		}
		// An empty allowedDNS list means "no allowlist configured": treated as
		// unrestricted, matching the permissive allowlist used at issuance time.
		// A configured list is enforced strictly.
		if len(allowedDNS) > 0 {
			allowed := false
			for _, candidate := range allowedDNS {
				if candidate.Contains(address) {
					allowed = true
					break
				}
			}
			if !allowed {
				return RoutingPolicy{}, fmt.Errorf("DNS address is not allowed: %s", key)
			}
		}
		seenDNS[key] = struct{}{}
		dns = append(dns, key)
	}
	sort.Strings(dns)
	p.DNSServers = dns

	canonical, _ := json.Marshal(struct {
		Mode       PolicyMode
		Routes     []string
		DNS        []string
		BypassDHCP bool
	}{p.Mode, p.RouteCIDRs, p.DNSServers, p.BypassDHCP})
	digest := sha256.Sum256(canonical)
	p.CanonicalID = hex.EncodeToString(digest[:])
	return p, nil
}

type User struct {
	ID                 uuid.UUID    `json:"id"`
	Username           string       `json:"username"`
	Source             string       `json:"source"`
	Verified           bool         `json:"verified"`
	RealName           string       `json:"real_name"`
	DisplayName        string       `json:"display_name"`
	Role               Role         `json:"role"`
	AccountType        string       `json:"account_type"`
	State              AccountState `json:"state"`
	ValidFrom          *time.Time   `json:"valid_from,omitempty"`
	ValidUntil         *time.Time   `json:"valid_until,omitempty"`
	Temporary          bool         `json:"temporary"`
	Note               string       `json:"note"`
	MustChangePassword bool         `json:"must_change_password"`
	// OnboardingCompletedAt is set the first time the user finishes or
	// dismisses the portal onboarding guide. NULL means the guide still shows.
	OnboardingCompletedAt *time.Time `json:"onboarding_completed_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
	DeletedAt             *time.Time `json:"deleted_at,omitempty"`
	DeletePending         bool       `json:"delete_pending"`
}

// CertificateVersionBrief is the latest certificate projection attached to
// a certificate list row so the admin UI can act on the certificate (renew,
// rotate, revoke) without an extra round trip per certificate.
type CertificateVersionBrief struct {
	ID          uuid.UUID        `json:"id"`
	Serial      string           `json:"serial"`
	State       CertificateState `json:"state"`
	NotAfter    *time.Time       `json:"not_after,omitempty"`
	ConfigReady bool             `json:"config_ready"`
}

// CertificatePortalStatus is the portal-facing certificate state of one certificate. It
// is derived from the latest certificate row plus the certificate state so the portal
// can tell "revoked" apart from "never issued" without guessing.
type CertificatePortalStatus struct {
	// CertStatus is one of: valid, expiring, expired, revoked, failed,
	// issuing, unissued, disabled.
	CertStatus string `json:"cert_status"`
	// Issuing is true only while a live certificate issuance task exists for a
	// certificate that has no certificate yet.
	Issuing bool `json:"issuing"`
}

// CertificatePolicyBrief is the active routing policy projection attached to a
// certificate list row so the admin UI can show a policy summary (mode, route
// count) without a per-certificate round trip. The full revision lives in the
// routing-policy drawer.
type CertificatePolicyBrief struct {
	Mode       PolicyMode   `json:"mode"`
	RouteCIDRs []string     `json:"route_cidrs"`
	DNSServers []string     `json:"dns_servers"`
	BypassDHCP bool         `json:"bypass_dhcp"`
	Inherited  bool         `json:"inherited"`
	Source     PolicySource `json:"source"`
}

type CertificateAsset struct {
	ID                uuid.UUID             `json:"id"`
	UserID            *uuid.UUID            `json:"user_id,omitempty"`
	Name              string                `json:"name"`
	Platform          string                `json:"platform"`
	CurrentCN         string                `json:"current_cn,omitempty"`
	CertificateType   string                `json:"certificate_type"`
	State             CertificateAssetState `json:"state"`
	DeviceDescription string                `json:"device_description"`
	Note              string                `json:"note"`
	ConfigReady       bool                  `json:"config_ready"`
	LastSeenAt        *time.Time            `json:"last_seen_at,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
	PolicyRevision    *uuid.UUID            `json:"policy_revision_id,omitempty"`
	// CertificateVersion carries the latest certificate projection for list rows.
	CertificateVersion *CertificateVersionBrief `json:"certificate,omitempty"`
	// PortalStatus is the derived portal-facing certificate status for the
	// certificate. It is only populated by portal-facing list endpoints; admin list
	// rows keep using CertificateVersion.State directly.
	PortalStatus *CertificatePortalStatus `json:"portal_status,omitempty"`
	// Policy carries the active routing policy projection for list rows.
	Policy *CertificatePolicyBrief `json:"policy,omitempty"`
	// VpnCredential is the safe display state of the certificate VPN password
	// credential. It never contains any password or hash material.
	VpnCredential *VpnCredentialState `json:"vpn_credential,omitempty"`
}

type Operation struct {
	ID           uuid.UUID       `json:"id"`
	Type         string          `json:"type"`
	TargetType   string          `json:"target_type"`
	TargetID     *uuid.UUID      `json:"target_id,omitempty"`
	State        string          `json:"state"`
	RequestID    string          `json:"request_id"`
	CurrentStep  int             `json:"current_step"`
	Attempts     int             `json:"attempts"`
	ErrorCode    string          `json:"error_code,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	Result       any             `json:"result,omitempty"`
	// Actor is the resolved username of the person who submitted the
	// operation; empty for system-created operations.
	Actor string `json:"actor,omitempty"`
	// TargetName is the human-readable display name of the target entity
	// (certificate name, username, backup file, ...), resolved at read time.
	TargetName string `json:"target_name,omitempty"`
	// Summary is a one-sentence Chinese description of what the operation
	// does, computed at read time from the frozen input payload.
	Summary string `json:"summary,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	Steps        []OperationStep `json:"steps,omitempty"`
}

// OperationTerminalStates lists operation states that stop further processing.
// It lives in domain so store and worker can share the same terminal set.
var OperationTerminalStates = []string{
	"succeeded", "failed", "rolled_back", "partially_failed",
	"manual_recovery_required", "cancelled",
}

type OperationStep struct {
	Index      int        `json:"index"`
	Name       string     `json:"name"`
	State      string     `json:"state"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Detail     string     `json:"detail,omitempty"`
	Result     any        `json:"result,omitempty"`
}

// IssuePurpose identifies the certificate lifecycle action requested.
type IssuePurpose string

const (
	PurposeIssue    IssuePurpose = "issue"
	PurposeRenew    IssuePurpose = "renew"
	PurposeRotate   IssuePurpose = "rotate"
	PurposeReissue  IssuePurpose = "reissue"
	PurposeRecovery IssuePurpose = "recovery"
)

// tempCertificateCommonNameRe matches the generated temporary certificate
// identity: <normalized username>-temp-<6 alphanumeric characters>.
var tempCertificateCommonNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*-temp-[A-Za-z0-9]{6}$`)

// IsTempCertificateCommonName reports whether cn follows the temporary
// certificate naming rule. The total length matches the general CN limit.
func IsTempCertificateCommonName(cn string) bool {
	cn = strings.TrimSpace(cn)
	return len(cn) <= 128 && tempCertificateCommonNameRe.MatchString(cn)
}

// TempCertificateCommonName constructs a temporary certificate name from a
// normalized username base and a six-character alphanumeric suffix.
func TempCertificateCommonName(base, suffix string) string {
	return base + "-temp-" + suffix
}

// PolicySource records where a routing policy revision came from.
type PolicySource string

const (
	PolicySourceServerDefault      PolicySource = "server_default"
	PolicySourceAdminCustom        PolicySource = "admin_custom"
	PolicySourceCertificateRequest PolicySource = "certificate_request"
	PolicySourceTempCertConfig     PolicySource = "temp_cert_config"
)

// IssueCertificateAssetInput is the frozen, validated payload stored in
// operations.input for a certificate_issue operation. The orchestrator must
// never trust request data beyond this payload.
type IssueCertificateAssetInput struct {
	CommonName       string                 `json:"common_name"`
	Purpose          IssuePurpose           `json:"purpose"`
	Policy           RoutingPolicy          `json:"policy"`
	FixedIP          string                 `json:"fixed_ip,omitempty"`
	RenewedFrom      *uuid.UUID             `json:"renewed_from_id,omitempty"`
	Rotation         *string                `json:"rotation_from_cn,omitempty"`
	ActorID          *uuid.UUID             `json:"actor_id,omitempty"`
	CertificateAsset IssueCertificateTarget `json:"certificate"`
}

// IssueCertificateTarget selects certificate ownership at orchestration time. Exactly
// one creation mode is resolved by the orchestrator.
type IssueCertificateTarget struct {
	New        bool       `json:"new"`
	ID         *uuid.UUID `json:"id,omitempty"`
	UserID     *uuid.UUID `json:"user_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	Platform   string     `json:"platform,omitempty"`
	Note       string     `json:"note,omitempty"`
	Standalone bool       `json:"standalone"`
}

// CertificateVersion mirrors one row of the certificates table.
type CertificateVersion struct {
	ID                     uuid.UUID        `json:"id"`
	CertificateID          uuid.UUID        `json:"certificate_id"`
	CommonName             string           `json:"common_name"`
	Serial                 string           `json:"serial"`
	Fingerprint            string           `json:"fingerprint"`
	State                  CertificateState `json:"state"`
	NotBefore              *time.Time       `json:"not_before,omitempty"`
	NotAfter               *time.Time       `json:"not_after,omitempty"`
	IssuedAt               time.Time        `json:"issued_at"`
	RenewedFromID          *uuid.UUID       `json:"renewed_from_id,omitempty"`
	RevokedAt              *time.Time       `json:"revoked_at,omitempty"`
	IssuedPolicyRevisionID *uuid.UUID       `json:"issued_policy_revision_id,omitempty"`
	ConfigReady            bool             `json:"config_ready"`
	OperationID            *uuid.UUID       `json:"operation_id,omitempty"`
	// Metadata carries the issuance metadata JSON (purpose, fixed_ip, ...).
	Metadata map[string]any `json:"-"`
}

// PolicyRevision mirrors one immutable routing_policy_revisions row.
type PolicyRevision struct {
	ID              uuid.UUID    `json:"id"`
	CertificateID   uuid.UUID    `json:"certificate_id"`
	Version         int          `json:"version"`
	SchemaVersion   int          `json:"schema_version"`
	Mode            PolicyMode   `json:"mode"`
	RouteCIDRs      []string     `json:"route_cidrs"`
	DNSServers      []string     `json:"dns_servers"`
	BypassDHCP      bool         `json:"bypass_dhcp"`
	Inherited       bool         `json:"inherited"`
	Source          PolicySource `json:"source"`
	CanonicalDigest string       `json:"canonical_digest"`
	CreatedBy       *uuid.UUID   `json:"created_by,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`
	AppliedAt       *time.Time   `json:"applied_at,omitempty"`
	Result          string       `json:"result"`
}

type UserVerificationRequest struct {
	ID           uuid.UUID    `json:"id"`
	UserID       uuid.UUID    `json:"user_id"`
	Username     string       `json:"username"`
	DisplayName  string       `json:"display_name"`
	Source       string       `json:"source"`
	Role         Role         `json:"role"`
	AccountType  string       `json:"account_type"`
	AccountState AccountState `json:"account_state"`
	ValidUntil   *time.Time   `json:"valid_until,omitempty"`
	RealName     string       `json:"real_name"`
	State        string       `json:"state"`
	ReviewedBy   *uuid.UUID   `json:"reviewed_by,omitempty"`
	ReviewedAt   *time.Time   `json:"reviewed_at,omitempty"`
	ReviewNote   string       `json:"review_note"`
	CreatedAt    time.Time    `json:"created_at"`
}
