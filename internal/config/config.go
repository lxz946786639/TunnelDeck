package config

import (
	"crypto/rand"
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
	SessionIdle       time.Duration
	SessionAbsolute   time.Duration
	LoginWindow       time.Duration
	LoginLimit        int
	LoginLock         time.Duration
	OperationPoll     time.Duration
	OperationLease    time.Duration
	OperationDeadline time.Duration
	PKIPath           string
	CCDPath           string
	EasyRSABin        string
	OpenVPNManagement string
	HookSpoolDir      string
	BackupPath        string
	MigrationsPath    string
	StaticPath        string
	BootstrapAdmin    string
	BootstrapPassword string
	Environment       string
	// DockerSocket is the read-only mounted Docker Engine API socket used by
	// the host network probe collector. Empty disables host discovery.
	DockerSocket string
	// OpenVPN second-factor (auth-user-pass-verify) settings. The shared
	// secret authenticates the restricted internal auth endpoint used by the
	// OpenVPN verification script.
	VpnAuthSharedSecret string
	VpnAuthFailLimit    int
	VpnAuthLock         time.Duration
	// ServerConfPath points at the OpenVPN server.conf used to seed the
	// initial server config revision on first boot. Empty disables seeding.
	ServerConfPath string
	// Client profile deployment defaults.
	ClientProfileRemoteHost string
	ClientProfileRemotePort int
	ClientProfileProtocol   string
	ClientProfileCipher     string
	ClientProfileTopology   string
}

func Load() (Config, error) {
	c := load()
	if c.DatabaseURL == "" {
		return Config{}, errors.New("TUNNELDECK_DATABASE_URL is required")
	}
	if c.Environment != "development" && c.Environment != "staging" && c.BootstrapPassword == "" {
		return Config{}, errors.New("TUNNELDECK_BOOTSTRAP_PASSWORD is required outside development")
	}
	return c, nil
}

func LoadAgent() (Config, error) {
	c := load()
	if c.AgentSocket == "" {
		return Config{}, errors.New("TUNNELDECK_AGENT_SOCKET is required")
	}
	return c, nil
}

func load() Config {
	c := Config{
		APIListen:               env("TUNNELDECK_API_LISTEN", "0.0.0.0:18080"),
		AgentSocket:             env("TUNNELDECK_AGENT_SOCKET", "/run/tunneldeck/agent.sock"),
		DatabaseURL:             os.Getenv("TUNNELDECK_DATABASE_URL"),
		CookieName:              env("TUNNELDECK_COOKIE_NAME", "tunneldeck_session"),
		CookieSecure:            envBool("TUNNELDECK_COOKIE_SECURE", true),
		CSRFHeader:              env("TUNNELDECK_CSRF_HEADER", "X-CSRF-Token"),
		SessionIdle:             envDuration("TUNNELDECK_SESSION_IDLE", 30*time.Minute),
		SessionAbsolute:         envDuration("TUNNELDECK_SESSION_ABSOLUTE", 12*time.Hour),
		LoginWindow:             envDuration("TUNNELDECK_LOGIN_WINDOW", 15*time.Minute),
		LoginLimit:              envInt("TUNNELDECK_LOGIN_LIMIT", 5),
		LoginLock:               envDuration("TUNNELDECK_LOGIN_LOCK", 15*time.Minute),
		OperationPoll:           envDuration("TUNNELDECK_OPERATION_POLL", time.Second),
		OperationLease:          envDuration("TUNNELDECK_OPERATION_LEASE", 30*time.Second),
		OperationDeadline:       envDuration("TUNNELDECK_OPERATION_DEADLINE", 30*time.Minute),
		PKIPath:                 env("TUNNELDECK_PKI_PATH", "/etc/openvpn/easyrsa"),
		CCDPath:                 env("TUNNELDECK_CCD_PATH", "/etc/openvpn/ccd"),
		EasyRSABin:              env("TUNNELDECK_EASYRSA_BIN", "/usr/local/bin/easyrsa"),
		OpenVPNManagement:       env("TUNNELDECK_OPENVPN_MANAGEMENT", "127.0.0.1:8989"),
		HookSpoolDir:            env("TUNNELDECK_HOOK_SPOOL_DIR", "/run/tunneldeck/hooks"),
		BackupPath:              env("TUNNELDECK_BACKUP_PATH", "/var/lib/tunneldeck/backups"),
		MigrationsPath:          env("TUNNELDECK_MIGRATIONS_PATH", "./migrations"),
		StaticPath:              env("TUNNELDECK_STATIC_PATH", "./frontend/static"),
		BootstrapAdmin:          env("TUNNELDECK_BOOTSTRAP_ADMIN", "admin"),
		BootstrapPassword:       os.Getenv("TUNNELDECK_BOOTSTRAP_PASSWORD"),
		Environment:             env("TUNNELDECK_ENV", "production"),
		DockerSocket:            env("TUNNELDECK_DOCKER_SOCKET", "/var/run/docker.sock"),
		VpnAuthSharedSecret:     os.Getenv("TUNNELDECK_VPN_AUTH_SHARED_SECRET"),
		VpnAuthFailLimit:        envInt("TUNNELDECK_VPN_AUTH_FAIL_LIMIT", 5),
		VpnAuthLock:             envDuration("TUNNELDECK_VPN_AUTH_LOCK", 15*time.Minute),
		ServerConfPath:          env("TUNNELDECK_SERVER_CONF_PATH", ""),
		ClientProfileRemoteHost: env("TUNNELDECK_CLIENT_PROFILE_REMOTE_HOST", ""),
		ClientProfileRemotePort: envInt("TUNNELDECK_CLIENT_PROFILE_REMOTE_PORT", 0),
		ClientProfileProtocol:   env("TUNNELDECK_CLIENT_PROFILE_PROTOCOL", ""),
		ClientProfileCipher:     env("TUNNELDECK_CLIENT_PROFILE_CIPHER", ""),
		ClientProfileTopology:   env("TUNNELDECK_CLIENT_PROFILE_TOPOLOGY", ""),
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
