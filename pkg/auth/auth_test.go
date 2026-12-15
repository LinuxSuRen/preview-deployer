package auth

import (
	"testing"
	"time"
)

func TestHashAndCheckPassword(t *testing.T) {
	hash, err := HashPassword("s3cret-pass")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !CheckPassword(hash, "s3cret-pass") {
		t.Fatal("expected password to match")
	}
	if CheckPassword(hash, "wrong") {
		t.Fatal("expected wrong password to be rejected")
	}
}

func TestTokenRoundTrip(t *testing.T) {
	token, err := IssueToken("secret", time.Hour, 7, "alice", "admin")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	claims, err := ParseToken("secret", token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if claims.UserID != 7 || claims.Username != "alice" || claims.Role != "admin" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if _, err := ParseToken("other", token); err == nil {
		t.Fatal("expected token signed with another secret to fail")
	}
}

func TestGenerateSecret(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		s, err := GenerateSecret(16)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if len(s) != 16 {
			t.Fatalf("unexpected length %d", len(s))
		}
		if seen[s] {
			t.Fatalf("duplicate secret generated")
		}
		seen[s] = true
	}
}
