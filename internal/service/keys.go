package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
)

// keyDirName is the sub-directory of DATA_DIR that holds per-environment keys.
const keyDirName = "keys"

// GenerateVMKey creates a keypair that belongs to exactly one preview
// environment, so a leaked or shared key cannot reach other environments. The
// private key lives under DATA_DIR/keys and is removed together with the VM.
func GenerateVMKey(dataDir, name string) (keyPath, publicKey string, err error) {
	dir := filepath.Join(dataDir, keyDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create key dir: %w", err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, "preview-deployer "+name)
	if err != nil {
		return "", "", fmt.Errorf("marshal private key: %w", err)
	}
	keyPath = filepath.Join(dir, name+".key")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		return "", "", fmt.Errorf("write private key: %w", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	return keyPath, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), nil
}

// RemoveVMKey deletes the private key of a destroyed environment. A missing key
// is not an error: the environment may never have got that far.
func RemoveVMKey(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		logger.Warn("remove vm key failed", "path", path, "err", err)
	}
}

// GenerateAgentToken creates the per-environment secret the in-VM agent uses to
// authenticate against the control plane.
func GenerateAgentToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
