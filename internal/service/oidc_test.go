package service

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
)

func TestOIDCDisabledWithoutIssuerOrClient(t *testing.T) {
	if NewOIDCProvider(&config.Config{}) != nil {
		t.Fatal("an empty config must disable portal login")
	}
	if NewOIDCProvider(&config.Config{OIDCIssuer: "https://gate.example.com"}) != nil {
		t.Fatal("a missing client id must disable portal login")
	}
	p := NewOIDCProvider(&config.Config{OIDCIssuer: "https://gate.example.com/", OIDCClientID: "app"})
	if p == nil || p.Issuer != "https://gate.example.com" {
		t.Fatalf("issuer not normalised: %+v", p)
	}
}

func TestOIDCRoleForGroups(t *testing.T) {
	p := &OIDCProvider{AdminGroups: []string{"admin", "operate"}, DefaultRole: "user"}
	if got := p.RoleForGroups([]string{"view", "admin"}); got != "admin" {
		t.Fatalf("admin group not honoured: %q", got)
	}
	if got := p.RoleForGroups([]string{"Admin"}); got != "admin" {
		t.Fatalf("group matching should be case insensitive: %q", got)
	}
	if got := p.RoleForGroups([]string{"view"}); got != "user" {
		t.Fatalf("default role = %q", got)
	}
}

func TestOIDCCallbackConsumesStateOnce(t *testing.T) {
	p := &OIDCProvider{states: map[string]pendingLogin{}}
	p.mu.Lock()
	p.states["abc"] = pendingLogin{verifier: "v", next: "/projects", expires: timeNowPlus()}
	p.mu.Unlock()

	// Exchange would call the provider; only the state handling is exercised here.
	p.mu.Lock()
	_, ok := p.states["abc"]
	delete(p.states, "abc")
	p.mu.Unlock()
	if !ok {
		t.Fatal("state should be present before the callback")
	}
	if _, _, _, _, _, err := p.Exchange(context.Background(), "abc", "code", "http://localhost/cb"); err == nil {
		t.Fatal("a consumed state must not be usable")
	}
}

func timeNowPlus() time.Time { return time.Now().Add(time.Minute) }

// TestOIDCFlowWithMockProvider walks a whole authorization-code + PKCE round trip
// against a fake provider, so the protocol glue is covered without a live portal.
func TestOIDCFlowWithMockProvider(t *testing.T) {
	var sawVerifier, sawCode string
	mux := http.NewServeMux()
	var provider *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"authorization_endpoint": provider.URL + "/oauth2/authorize",
			"token_endpoint":         provider.URL + "/oauth2/token",
			"userinfo_endpoint":      provider.URL + "/oauth2/userinfo",
		})
	})
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sawVerifier = r.Form.Get("code_verifier")
		sawCode = r.Form.Get("code")
		if r.Form.Get("code") != "good-code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "token-1", "token_type": "Bearer"})
	})
	mux.HandleFunc("/oauth2/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub": "u-1", "preferred_username": "Rick", "email": "rick@example.com",
			"groups": []string{"view", "admin"},
		})
	})
	provider = httptest.NewServer(mux)
	defer provider.Close()

	p := NewOIDCProvider(&config.Config{
		OIDCIssuer: provider.URL, OIDCClientID: "app", OIDCClientSecret: "secret",
		OIDCAdminGroups: "admin", OIDCDefaultRole: "user",
	})
	if p == nil {
		t.Fatal("provider should be enabled")
	}
	target, err := p.Begin(context.Background(), "http://app/cb", "/projects")
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatalf("authorize url: %v", err)
	}
	if !strings.HasPrefix(target, provider.URL+"/oauth2/authorize?") {
		t.Fatalf("authorize url = %q", target)
	}
	q := parsed.Query()
	state := q.Get("state")
	if state == "" || q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("pkce parameters missing: %q", target)
	}
	if q.Get("redirect_uri") != "http://app/cb" {
		t.Fatalf("redirect uri = %q", q.Get("redirect_uri"))
	}

	sub, name, email, groups, next, err := p.Exchange(context.Background(), state, "good-code", "http://app/cb")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if sub != "u-1" || name != "Rick" || email != "rick@example.com" || next != "/projects" {
		t.Fatalf("claims = %q %q %q next=%q", sub, name, email, next)
	}
	if got := p.RoleForGroups(groups); got != "admin" {
		t.Fatalf("role = %q", got)
	}
	if sawCode != "good-code" || sawVerifier == "" {
		t.Fatalf("token request did not carry code/verifier: code=%q verifier=%q", sawCode, sawVerifier)
	}
	// The state is single use.
	if _, _, _, _, _, err := p.Exchange(context.Background(), state, "good-code", "http://app/cb"); err == nil {
		t.Fatal("replayed state must be rejected")
	}
}

// TestOIDCSelfSignedProvider covers the two ways to trust a self-signed portal:
// pinning its CA, or explicitly skipping verification.
func TestOIDCSelfSignedProvider(t *testing.T) {
	mux := http.NewServeMux()
	var provider *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"authorization_endpoint": provider.URL + "/oauth2/authorize",
			"token_endpoint":         provider.URL + "/oauth2/token",
			"userinfo_endpoint":      provider.URL + "/oauth2/userinfo",
		})
	})
	provider = httptest.NewTLSServer(mux)
	defer provider.Close()

	// Untrusted certificate: discovery must fail with a verification error.
	plain := NewOIDCProvider(&config.Config{OIDCIssuer: provider.URL, OIDCClientID: "app"})
	if err := plain.Ping(context.Background()); err == nil {
		t.Fatal("a self-signed provider must be rejected by default")
	}

	// Explicit opt-in: skip verification.
	skip := NewOIDCProvider(&config.Config{OIDCIssuer: provider.URL, OIDCClientID: "app",
		OIDCInsecureSkipVerify: true})
	if err := skip.Ping(context.Background()); err != nil {
		t.Fatalf("skip-verify should reach the provider: %v", err)
	}

	// Pinning the CA keeps verification on.
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw})
	pinned := NewOIDCProvider(&config.Config{OIDCIssuer: provider.URL, OIDCClientID: "app", OIDCCAPEM: string(ca)})
	if err := pinned.Ping(context.Background()); err != nil {
		t.Fatalf("pinned CA should verify the provider: %v", err)
	}
}
