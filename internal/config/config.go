package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"time"
)

// Config contains only process configuration. Business state belongs in PostgreSQL.
type Config struct {
	APIListen         string
	AgentSocket       string
	DatabaseURL       string
	CookieName        string
	CookieSecure      bool
	CSRFHeader        string
	LoginWindow       time.Duration
	OperationPoll     time.Duration
	OperationLease    time.Duration
	OperationDeadline time.Duration
	PKIPath           string
	CCDPath           string
	EasyRSABin        string
	OpenVPNManagement string
	HookSpoolDir      string
	BackupPath        string
	ClientPackagePath string
	MigrationsPath    string
	StaticPath        string
	BootstrapAdmin    string
	BootstrapPassword string
	Environment       string
	// DockerSocket is the read-only mounted Docker Engine API socket used by
	// the host network probe collector. Empty disables host discovery.
	DockerSocket string
	// CSRFSecret is the server-side key used to derive the per-session CSRF
	// token as HMAC-SHA256(CSRFSecret, sessionToken). Deriving (rather than
	// storing) keeps the token re-issuable on page reload without persisting it.
	CSRFSecret string
	// OpenVPN second-factor (auth-user-pass-verify) settings. The shared
	// secret authenticates the restricted internal auth endpoint used by the
	// OpenVPN verification script. Lockout thresholds are managed in the
	// global policy settings (系统管理 → 全局策略), not here.
	VpnCredentialSecret string
	VpnAuthSharedSecret string
	// ServerConfPath points at the OpenVPN server.conf template used by the
	// agent to render approved structured changes. The API uses its separate
	// ServerConfDefaultsPath for reading recommended defaults and its own
	// active config path for status parsing.
	ServerConfPath         string
	ServerConfDefaultsPath string
	// Client profile deployment defaults.
	ClientProfileProtocol string
	ClientProfileCipher   string
	ClientProfileTopology string
	// ClientEndpointDefaultPort is the port paired with the auto-detected
	// host IP when no client endpoint row has been saved yet (客户端接入默认
	// 地址). It matches the compose port mapping for tunneldeck-openvpn.
	ClientEndpointDefaultPort int
	// VPNTopology and VPNNetmask describe the OpenVPN server's address
	// semantics used when rendering fixed-IP CCD entries. They must match the
	// server.conf deployment values; fixed addresses are intentionally rejected
	// for unsupported topologies instead of silently generating a wrong CCD.
	VPNTopology string
	VPNNetmask  string
	// HostRoute* configure the agent's host-route guardian, a background
	// loop that keeps the host route for the OpenVPN subnet pointed at the
	// openvpn container's current bridge IP. Docker reassigns container IPs
	// whenever a container is recreated, which silently orphans the route
	// installed by the NAT applier and breaks all VPN-to-LAN return traffic.
	// Enabled defaults to true; set TUNNELDECK_HOST_ROUTE_GUARDIAN=false to
	// disable it. Container/network/subnet defaults match natprobe.sh.
	HostRouteGuardian  bool
	HostRouteContainer string
	HostRouteNetwork   string
	HostRouteSubnet    string
	HostRouteInterval  time.Duration
}

func Load() (Config, error) {
	c := load()
	if c.DatabaseURL == "" {
		return Config{}, errors.New("TUNNELDECK_DATABASE_URL is required")
	}
	if c.Environment != "development" && c.Environment != "staging" && c.BootstrapPassword == "" {
		return Config{}, errors.New("TUNNELDECK_BOOTSTRAP_PASSWORD is required outside development")
	}
	if c.VpnCredentialSecret == "" {
		return Config{}, errors.New("TUNNELDECK_VPN_CREDENTIAL_SECRET is required")
	}
	if err := validateTopology(c); err != nil {
		return Config{}, err
	}
	return c, nil
}

func LoadAgent() (Config, error) {
	c := load()
	if c.AgentSocket == "" {
		return Config{}, errors.New("TUNNELDECK_AGENT_SOCKET is required")
	}
	if err := validateTopology(c); err != nil {
		return Config{}, err
	}
	return c, nil
}

func validateTopology(c Config) error {
	if c.ClientProfileTopology != "" && c.ClientProfileTopology != "subnet" {
		return errors.New("TUNNELDECK_CLIENT_PROFILE_TOPOLOGY must be subnet")
	}
	if c.VPNTopology != "" && c.VPNTopology != "subnet" {
		return errors.New("TUNNELDECK_VPN_TOPOLOGY must be subnet")
	}
	return nil
}

func load() Config {
	c := Config{
		APIListen:              env("TUNNELDECK_API_LISTEN", "0.0.0.0:1196"),
		AgentSocket:            env("TUNNELDECK_AGENT_SOCKET", "/run/tunneldeck/agent.sock"),
		DatabaseURL:            os.Getenv("TUNNELDECK_DATABASE_URL"),
		CookieName:             env("TUNNELDECK_COOKIE_NAME", "tunneldeck_session"),
		CookieSecure:           envBool("TUNNELDECK_COOKIE_SECURE", true),
		CSRFHeader:             env("TUNNELDECK_CSRF_HEADER", "X-CSRF-Token"),
		LoginWindow:            envDuration("TUNNELDECK_LOGIN_WINDOW", 15*time.Minute),
		OperationPoll:          envDuration("TUNNELDECK_OPERATION_POLL", time.Second),
		OperationLease:         envDuration("TUNNELDECK_OPERATION_LEASE", 30*time.Second),
		OperationDeadline:      envDuration("TUNNELDECK_OPERATION_DEADLINE", 30*time.Minute),
		PKIPath:                env("TUNNELDECK_PKI_PATH", "/etc/openvpn/easyrsa"),
		CCDPath:                env("TUNNELDECK_CCD_PATH", "/etc/openvpn/ccd"),
		EasyRSABin:             env("TUNNELDECK_EASYRSA_BIN", "/usr/local/bin/easyrsa"),
		OpenVPNManagement:      env("TUNNELDECK_OPENVPN_MANAGEMENT", "127.0.0.1:8989"),
		HookSpoolDir:           env("TUNNELDECK_HOOK_SPOOL_DIR", "/run/tunneldeck/hooks"),
		BackupPath:             env("TUNNELDECK_BACKUP_PATH", "/var/lib/tunneldeck/backups"),
		ClientPackagePath:      env("TUNNELDECK_CLIENT_PACKAGE_PATH", "/var/lib/tunneldeck/client-packages"),
		MigrationsPath:         env("TUNNELDECK_MIGRATIONS_PATH", "./migrations"),
		StaticPath:             env("TUNNELDECK_STATIC_PATH", "./frontend/static"),
		BootstrapAdmin:         env("TUNNELDECK_BOOTSTRAP_ADMIN", "admin"),
		BootstrapPassword:      os.Getenv("TUNNELDECK_BOOTSTRAP_PASSWORD"),
		Environment:            env("TUNNELDECK_ENV", "production"),
		DockerSocket:           env("TUNNELDECK_DOCKER_SOCKET", "/var/run/docker.sock"),
		CSRFSecret:             csrfSecret(),
		VpnCredentialSecret:    os.Getenv("TUNNELDECK_VPN_CREDENTIAL_SECRET"),
		VpnAuthSharedSecret:    os.Getenv("TUNNELDECK_VPN_AUTH_SHARED_SECRET"),
		ServerConfPath:         env("TUNNELDECK_SERVER_CONF_PATH", ""),
		ServerConfDefaultsPath: env("TUNNELDECK_SERVER_CONF_DEFAULTS_PATH", ""),
		ClientProfileProtocol:  env("TUNNELDECK_CLIENT_PROFILE_PROTOCOL", ""),
		ClientProfileCipher:    env("TUNNELDECK_CLIENT_PROFILE_CIPHER", ""),
		ClientProfileTopology:  env("TUNNELDECK_CLIENT_PROFILE_TOPOLOGY", ""),
		ClientEndpointDefaultPort: envInt("TUNNELDECK_CLIENT_ENDPOINT_PORT", 1195),
		VPNTopology:            env("TUNNELDECK_VPN_TOPOLOGY", "subnet"),
		VPNNetmask:             env("TUNNELDECK_VPN_NETMASK", "255.255.255.0"),
		HostRouteGuardian:      envBool("TUNNELDECK_HOST_ROUTE_GUARDIAN", true),
		HostRouteContainer:     env("TUNNELDECK_HOST_ROUTE_CONTAINER", "tunneldeck-openvpn"),
		HostRouteNetwork:       env("TUNNELDECK_HOST_ROUTE_NETWORK", "tunneldeck_default"),
		HostRouteSubnet:        env("TUNNELDECK_HOST_ROUTE_SUBNET", ""),
		HostRouteInterval:      envDuration("TUNNELDECK_HOST_ROUTE_INTERVAL", 15*time.Second),
	}
	return c
}

func NewToken(bytes int) (string, error) {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// csrfSecret resolves the CSRF derivation key. An explicit
// TUNNELDECK_CSRF_SECRET wins; otherwise a stable key is derived from the
// database URL so the token survives restarts without extra configuration.
func csrfSecret() string {
	if v := os.Getenv("TUNNELDECK_CSRF_SECRET"); v != "" {
		return v
	}
	return "tunneldeck-csrf::" + os.Getenv("TUNNELDECK_DATABASE_URL")
}

// DeriveCSRFToken computes the per-session CSRF token as
// hex(HMAC-SHA256(secret, sessionToken)). Because it is derived from the
// session token (which the server recovers from the session cookie on every
// request), the token can be re-issued after a page reload without ever being
// stored or transmitted as a separate secret.
func DeriveCSRFToken(secret, sessionToken string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(sessionToken))
	return hex.EncodeToString(mac.Sum(nil))
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(key))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func envBool(key string, fallback bool) bool {
	value, err := strconv.ParseBool(os.Getenv(key))
	if err != nil {
		return fallback
	}
	return value
}

func envDuration(key string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(os.Getenv(key))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
