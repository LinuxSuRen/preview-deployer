package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
)

// OIDCProvider talks to an external identity provider (home-gate in production):
// discovery, authorization code + PKCE, and the userinfo claims.
type OIDCProvider struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURL is what the provider was registered with. Empty means the
	// handler derives it from the incoming request.
	RedirectURL string
	AdminGroups []string
	DefaultRole string
	// InsecureSkipVerify accepts self-signed certificates from the provider.
	InsecureSkipVerify bool
	// RootCAPEM pins the provider's certificate to a private CA bundle.
	RootCAPEM string

	client *http.Client

	mu       sync.Mutex
	discover *discovery
	states   map[string]pendingLogin
}

// discovery is the subset of the OIDC discovery document we need.
type discovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
	fetchedAt             time.Time
}

// pendingLogin is one in-flight authorization attempt.
type pendingLogin struct {
	verifier string
	next     string
	expires  time.Time
}

// stateTTL bounds how long a login may sit between redirect and callback.
const stateTTL = 10 * time.Minute

// Settings keys for the portal login. Environment variables act as defaults, so an
// operator can configure it either way.
const (
	SettingOIDCIssuer       = "oidc_issuer"
	SettingOIDCClientID     = "oidc_client_id"
	SettingOIDCClientSecret = "oidc_client_secret"
	SettingOIDCRedirectURL  = "oidc_redirect_url"
	SettingOIDCAdminGroups  = "oidc_admin_groups"
	SettingOIDCDefaultRole  = "oidc_default_role"
	SettingOIDCInsecure     = "oidc_insecure_skip_verify"
	SettingOIDCCAPEM        = "oidc_ca_pem"
)

// OIDCConfigFromSettings merges the settings page over the environment defaults.
func OIDCConfigFromSettings(db *gorm.DB, cfg *config.Config) *config.Config {
	merged := *cfg
	merged.OIDCIssuer = strings.TrimRight(GetSetting(db, SettingOIDCIssuer, cfg.OIDCIssuer), "/")
	merged.OIDCClientID = GetSetting(db, SettingOIDCClientID, cfg.OIDCClientID)
	merged.OIDCRedirectURL = GetSetting(db, SettingOIDCRedirectURL, cfg.OIDCRedirectURL)
	merged.OIDCAdminGroups = GetSetting(db, SettingOIDCAdminGroups, cfg.OIDCAdminGroups)
	merged.OIDCDefaultRole = GetSetting(db, SettingOIDCDefaultRole, cfg.OIDCDefaultRole)
	merged.OIDCInsecureSkipVerify = GetSetting(db, SettingOIDCInsecure, BoolText(cfg.OIDCInsecureSkipVerify)) == "true"
	merged.OIDCCAPEM = GetSetting(db, SettingOIDCCAPEM, cfg.OIDCCAPEM)
	sealed := GetSetting(db, SettingOIDCClientSecret, "")
	if sealed != "" {
		if secret, err := OpenSecret(cfg.JWTSecret, sealed); err == nil {
			merged.OIDCClientSecret = secret
		}
	}
	return &merged
}

// NewOIDCProviderFromSettings builds the provider the settings page describes.
func NewOIDCProviderFromSettings(db *gorm.DB, cfg *config.Config) *OIDCProvider {
	return NewOIDCProvider(OIDCConfigFromSettings(db, cfg))
}

// SaveOIDCSettings persists the portal login configuration. An empty secret keeps
// the stored one, so re-saving the form does not wipe it.
func SaveOIDCSettings(db *gorm.DB, jwtSecret, issuer, clientID, clientSecret, redirectURL, adminGroups, defaultRole string, insecureSkipVerify bool, caPEM string) error {
	values := map[string]string{
		SettingOIDCIssuer:      strings.TrimRight(strings.TrimSpace(issuer), "/"),
		SettingOIDCClientID:    strings.TrimSpace(clientID),
		SettingOIDCRedirectURL: strings.TrimSpace(redirectURL),
		SettingOIDCAdminGroups: strings.TrimSpace(adminGroups),
		SettingOIDCDefaultRole: strings.TrimSpace(defaultRole),
		SettingOIDCInsecure:    BoolText(insecureSkipVerify),
		SettingOIDCCAPEM:       strings.TrimSpace(caPEM),
	}
	for key, value := range values {
		if err := SetSetting(db, key, value); err != nil {
			return err
		}
	}
	if secret := strings.TrimSpace(clientSecret); secret != "" {
		sealed, err := SealSecret(jwtSecret, secret)
		if err != nil {
			return err
		}
		return SetSetting(db, SettingOIDCClientSecret, sealed)
	}
	return nil
}

// BoolText renders a boolean the way settings store them.
func BoolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// NewOIDCProvider builds the provider from configuration. A nil result means the
// feature is disabled (issuer or client id missing).
func NewOIDCProvider(cfg *config.Config) *OIDCProvider {
	if strings.TrimSpace(cfg.OIDCIssuer) == "" || strings.TrimSpace(cfg.OIDCClientID) == "" {
		return nil
	}
	adminGroups := SplitList(cfg.OIDCAdminGroups)
	if len(adminGroups) == 0 {
		adminGroups = []string{"admin"}
	}
	role := strings.TrimSpace(cfg.OIDCDefaultRole)
	if role == "" {
		role = "user"
	}
	p := &OIDCProvider{
		Issuer:             strings.TrimRight(cfg.OIDCIssuer, "/"),
		ClientID:           cfg.OIDCClientID,
		ClientSecret:       cfg.OIDCClientSecret,
		RedirectURL:        cfg.OIDCRedirectURL,
		AdminGroups:        adminGroups,
		DefaultRole:        role,
		InsecureSkipVerify: cfg.OIDCInsecureSkipVerify,
		RootCAPEM:          cfg.OIDCCAPEM,
		states:             map[string]pendingLogin{},
	}
	p.client = p.buildClient()
	return p
}

// buildClient gives the provider its own transport so TLS settings (a private CA
// or skipping verification for a self-signed certificate) apply only to it. The
// proxy rules of the control plane are kept.
func (p *OIDCProvider) buildClient() *http.Client {
	transport := outboundTransport.Clone()
	tlsConfig := &tls.Config{InsecureSkipVerify: p.InsecureSkipVerify} // #nosec G402 -- explicit opt-in
	if strings.TrimSpace(p.RootCAPEM) != "" {
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM([]byte(p.RootCAPEM)) {
			tlsConfig.RootCAs = pool
			// A pinned CA is enough; verification stays on.
			tlsConfig.InsecureSkipVerify = false
		}
	}
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Timeout: 20 * time.Second, Transport: transport}
}

// Ping verifies that the provider metadata is reachable, which is what the
// settings page tests before asking someone to log in through it.
func (p *OIDCProvider) Ping(ctx context.Context) error {
	_, err := p.discoveryDoc(ctx)
	return err
}

// RoleForGroups maps the provider's groups claim to a local role.
func (p *OIDCProvider) RoleForGroups(groups []string) string {
	for _, group := range groups {
		for _, admin := range p.AdminGroups {
			if strings.EqualFold(strings.TrimSpace(group), strings.TrimSpace(admin)) {
				return "admin"
			}
		}
	}
	return p.DefaultRole
}

// Begin starts a login attempt: it returns the provider URL to redirect to and
// remembers the PKCE verifier under a single-use state.
func (p *OIDCProvider) Begin(ctx context.Context, redirectURL, next string) (string, error) {
	doc, err := p.discoveryDoc(ctx)
	if err != nil {
		return "", err
	}
	verifier, challenge, err := newPKCE()
	if err != nil {
		return "", err
	}
	state, err := randomToken(24)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.pruneLocked()
	p.states[state] = pendingLogin{verifier: verifier, next: next, expires: time.Now().Add(stateTTL)}
	p.mu.Unlock()

	params := url.Values{}
	params.Set("response_type", "code")
	params.Set("client_id", p.ClientID)
	params.Set("redirect_uri", redirectURL)
	params.Set("scope", "openid profile email")
	params.Set("state", state)
	params.Set("code_challenge", challenge)
	params.Set("code_challenge_method", "S256")
	sep := "?"
	if strings.Contains(doc.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return doc.AuthorizationEndpoint + sep + params.Encode(), nil
}

// Exchange trades the authorization code for the user's claims and consumes the
// state, so a callback cannot be replayed.
func (p *OIDCProvider) Exchange(ctx context.Context, state, code, redirectURL string) (subject, name, email string, groups []string, next string, err error) {
	p.mu.Lock()
	pending, ok := p.states[state]
	delete(p.states, state)
	p.mu.Unlock()
	if !ok || time.Now().After(pending.expires) {
		return "", "", "", nil, "", errors.New("登录状态已过期，请重新登录")
	}
	next = pending.next
	doc, err := p.discoveryDoc(ctx)
	if err != nil {
		return "", "", "", nil, next, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURL)
	form.Set("code_verifier", pending.verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", nil, next, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if p.ClientSecret != "" {
		req.SetBasicAuth(p.ClientID, p.ClientSecret)
	} else {
		form.Set("client_id", p.ClientID)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return "", "", "", nil, next, fmt.Errorf("换取代币失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", "", nil, next, fmt.Errorf("换取代币失败: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &token); err != nil {
		return "", "", "", nil, next, fmt.Errorf("解析代币响应失败: %w", err)
	}
	if token.AccessToken == "" {
		return "", "", "", nil, next, errors.New("代币响应缺少 access_token")
	}
	subject, username, email, groups, _, err := p.userinfo(ctx, doc.UserinfoEndpoint, token.AccessToken)
	if err != nil {
		return "", "", "", nil, next, err
	}
	return subject, username, email, groups, next, nil
}

// userinfo reads the claims of the signed-in user.
func (p *OIDCProvider) userinfo(ctx context.Context, endpoint, accessToken string) (string, string, string, []string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", "", nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", "", "", nil, "", fmt.Errorf("获取用户信息失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", "", nil, "", fmt.Errorf("获取用户信息失败: HTTP %d", resp.StatusCode)
	}
	var claims struct {
		Sub               string   `json:"sub"`
		Name              string   `json:"name"`
		PreferredUsername string   `json:"preferred_username"`
		Email             string   `json:"email"`
		Groups            []string `json:"groups"`
	}
	if err := json.Unmarshal(body, &claims); err != nil {
		return "", "", "", nil, "", fmt.Errorf("解析用户信息失败: %w", err)
	}
	if claims.Sub == "" {
		return "", "", "", nil, "", errors.New("用户信息缺少 sub")
	}
	username := claims.PreferredUsername
	if username == "" {
		username = claims.Name
	}
	if username == "" {
		username = claims.Email
	}
	if username == "" {
		username = claims.Sub
	}
	return claims.Sub, username, claims.Email, claims.Groups, "", nil
}

// discoveryDoc fetches and caches the provider metadata.
func (p *OIDCProvider) discoveryDoc(ctx context.Context) (*discovery, error) {
	p.mu.Lock()
	cached := p.discover
	p.mu.Unlock()
	if cached != nil && time.Since(cached.fetchedAt) < time.Hour {
		return cached, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取身份提供方配置失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("读取身份提供方配置失败: HTTP %d", resp.StatusCode)
	}
	var doc discovery
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("解析身份提供方配置失败: %w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.UserinfoEndpoint == "" {
		return nil, errors.New("身份提供方配置缺少必要端点")
	}
	doc.fetchedAt = time.Now()
	p.mu.Lock()
	p.discover = &doc
	p.mu.Unlock()
	return &doc, nil
}

// pruneLocked drops expired login attempts. Callers hold the mutex.
func (p *OIDCProvider) pruneLocked() {
	now := time.Now()
	for state, pending := range p.states {
		if now.After(pending.expires) {
			delete(p.states, state)
		}
	}
}

// newPKCE returns a verifier and its S256 challenge.
func newPKCE() (string, string, error) {
	verifier, err := randomToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// randomToken returns n random bytes encoded as url-safe base64.
func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
