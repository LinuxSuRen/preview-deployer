// Package config loads runtime configuration from environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime knob. Only environment variables drive it.
type Config struct {
	HTTPAddr      string
	DataDir       string
	DBPath        string
	JWTSecret     string
	JWTExpire     time.Duration
	GitHubToken   string
	GitHubAPIBase string
	AdminUsername string
	// OIDC lets users sign in through an external identity provider (home-gate
	// style): issuer discovery, authorization code + PKCE, groups claim.
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCRedirectURL  string
	OIDCAdminGroups  string
	OIDCDefaultRole  string
	// OIDCInsecureSkipVerify accepts a self-signed provider certificate. It
	// disables man-in-the-middle protection, so it is an explicit opt-in.
	OIDCInsecureSkipVerify bool
	// OIDCCAPEM is a PEM bundle the provider certificate is checked against.
	OIDCCAPEM string
	// SSHKeyPath is the default private key used to reach libvirt hosts and VMs.
	SSHKeyPath string
	// DeployTimeout bounds a single provision+deploy cycle.
	DeployTimeout time.Duration
	// HealthTimeout bounds how long a new deployment may stay unhealthy.
	HealthTimeout time.Duration
	// ImageCacheAddr is where the pull-through registry listens on this host and
	// what every preview VM's docker daemon uses as a registry mirror.
	ImageCacheAddr string
	// ImageCacheProxy lets the cache container reach Docker Hub when the host
	// itself has to go through an egress proxy.
	ImageCacheProxy string
	// APTMirror overrides the cloud image's apt primary mirror. Preview VMs
	// install docker.io through cloud-init, and the stock ports.ubuntu.com
	// mirror can be slow enough (measured ~70 KB/s vs ~2.7 MB/s) that the
	// install never finishes inside DEPLOY_TIMEOUT.
	APTMirror string
	// AgentServerURL is the control plane address the in-VM agent polls. It must
	// be reachable from the preview VM network.
	AgentServerURL string
	// PollInterval is the default reconcile interval used when the operator has
	// not set one in the UI. Zero disables polling: without a reachable webhook
	// a LAN deployment would otherwise never notice a new pull request.
	PollInterval time.Duration
}

// Load builds the configuration, creating the data directory when missing.
func Load() (*Config, error) {
	c := &Config{
		HTTPAddr:               env("HTTP_ADDR", ":8020"),
		DataDir:                env("DATA_DIR", "data"),
		GitHubToken:            os.Getenv("GITHUB_TOKEN"),
		GitHubAPIBase:          env("GITHUB_API_BASE", "https://api.github.com"),
		AdminUsername:          env("ADMIN_USERNAME", "admin"),
		OIDCIssuer:             strings.TrimRight(os.Getenv("OIDC_ISSUER"), "/"),
		OIDCClientID:           os.Getenv("OIDC_CLIENT_ID"),
		OIDCClientSecret:       os.Getenv("OIDC_CLIENT_SECRET"),
		OIDCRedirectURL:        os.Getenv("OIDC_REDIRECT_URL"),
		OIDCAdminGroups:        env("OIDC_ADMIN_GROUPS", "admin"),
		OIDCDefaultRole:        env("OIDC_DEFAULT_ROLE", "user"),
		OIDCInsecureSkipVerify: env("OIDC_INSECURE_SKIP_VERIFY", "false") == "true",
		OIDCCAPEM:              os.Getenv("OIDC_CA_PEM"),
		SSHKeyPath:             os.Getenv("VM_SSH_KEY_PATH"),
		JWTExpire:              envDuration("JWT_EXPIRE", 12*time.Hour),
		DeployTimeout:          envDuration("DEPLOY_TIMEOUT", 20*time.Minute),
		HealthTimeout:          envDuration("HEALTH_TIMEOUT", 5*time.Minute),
		ImageCacheAddr:         env("IMAGE_CACHE_ADDR", "192.168.122.1:5000"),
		ImageCacheProxy:        os.Getenv("IMAGE_CACHE_PROXY"),
		APTMirror:              os.Getenv("APT_MIRROR"),
		AgentServerURL:         strings.TrimRight(os.Getenv("AGENT_SERVER_URL"), "/"),
		PollInterval:           envDuration("POLL_INTERVAL", 0),
	}
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return nil, err
	}
	c.DBPath = env("DB_PATH", filepath.Join(c.DataDir, "preview-deployer.db"))

	secret, err := loadOrCreateSecret(filepath.Join(c.DataDir, "jwt.secret"))
	if err != nil {
		return nil, err
	}
	c.JWTSecret = secret
	return c, nil
}

// InitialAdminPasswordFile is where the one-time admin password is written.
func (c *Config) InitialAdminPasswordFile() string {
	return filepath.Join(c.DataDir, "initial-admin-password")
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return d
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		return time.Duration(secs) * time.Second
	}
	return def
}

// loadOrCreateSecret keeps the JWT signing key stable across restarts without
// requiring the operator to set one.
func loadOrCreateSecret(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return string(b), nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", err
	}
	return secret, nil
}
