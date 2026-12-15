package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestValidSignature(t *testing.T) {
	body := []byte(`{"action":"opened"}`)
	sig := sign("topsecret", body)
	if !validSignature("topsecret", body, sig) {
		t.Fatal("expected valid signature to pass")
	}
	if validSignature("topsecret", []byte(`{"action":"closed"}`), sig) {
		t.Fatal("tampered body must fail")
	}
	if validSignature("other", body, sig) {
		t.Fatal("wrong secret must fail")
	}
	if validSignature("topsecret", body, "") {
		t.Fatal("missing header must fail")
	}
}
