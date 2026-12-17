package service

import "testing"

func TestSealOpenSecret(t *testing.T) {
	sealed, err := SealSecret("app-secret", "ghp_token_123")
	if err != nil {
		t.Fatalf("SealSecret: %v", err)
	}
	if sealed == "" || sealed == "ghp_token_123" {
		t.Fatalf("secret must be encrypted, got %q", sealed)
	}
	plain, err := OpenSecret("app-secret", sealed)
	if err != nil || plain != "ghp_token_123" {
		t.Fatalf("OpenSecret = %q, %v", plain, err)
	}
	if _, err := OpenSecret("other-secret", sealed); err == nil {
		t.Fatal("a different key must not decrypt the secret")
	}
	if got, err := SealSecret("app-secret", ""); err != nil || got != "" {
		t.Fatalf("empty secret must stay empty, got %q %v", got, err)
	}
}
