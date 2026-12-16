package service

import (
	"os"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestGenerateVMKeyIsUsableAndPrivate(t *testing.T) {
	dir := t.TempDir()
	path, publicKey, err := GenerateVMKey(dir, "demo-pr-1")
	if err != nil {
		t.Fatalf("GenerateVMKey: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("private key mode = %o, want 600", perm)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if _, err := ssh.ParsePrivateKey(raw); err != nil {
		t.Fatalf("private key does not parse: %v", err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		t.Fatalf("public key does not parse: %v", err)
	}
	if pub.Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("public key type = %s, want %s", pub.Type(), ssh.KeyAlgoED25519)
	}
}

func TestGenerateVMKeyIsUniquePerEnvironment(t *testing.T) {
	dir := t.TempDir()
	path1, pub1, err := GenerateVMKey(dir, "demo-pr-1")
	if err != nil {
		t.Fatalf("first key: %v", err)
	}
	path2, pub2, err := GenerateVMKey(dir, "demo-pr-2")
	if err != nil {
		t.Fatalf("second key: %v", err)
	}
	if path1 == path2 {
		t.Fatal("each environment must get its own key file")
	}
	if pub1 == pub2 {
		t.Fatal("each environment must get its own keypair")
	}
}

func TestRemoveVMKey(t *testing.T) {
	dir := t.TempDir()
	path, _, err := GenerateVMKey(dir, "demo-pr-1")
	if err != nil {
		t.Fatalf("GenerateVMKey: %v", err)
	}
	RemoveVMKey(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("key must be gone after RemoveVMKey, stat err = %v", err)
	}
	// Removing nothing is not an error: an environment may fail before it gets
	// a key.
	RemoveVMKey("")
}
