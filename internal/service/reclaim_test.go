package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/provider"
)

type fakeProvider struct{ destroyed []string }

func (f *fakeProvider) Create(context.Context, provider.VMSpec) (*provider.VM, error) {
	return &provider.VM{}, nil
}

func (f *fakeProvider) Destroy(_ context.Context, name string) error {
	f.destroyed = append(f.destroyed, name)
	return nil
}

func (f *fakeProvider) SSH(context.Context, string, string, string, string) (provider.SSHConn, error) {
	return nil, errors.New("not used in this test")
}

func reclaimTestDeployer(t *testing.T) *Deployer {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Setting{}, &model.Deployment{},
		&model.Event{}, &model.WebhookEndpoint{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &Deployer{DB: gdb, Cfg: &config.Config{DataDir: t.TempDir()}, Events: &Events{DB: gdb}}
}

func TestFailKeepsVMByDefault(t *testing.T) {
	d := reclaimTestDeployer(t)
	keyPath, _, err := GenerateVMKey(d.Cfg.DataDir, "demo-pr-2")
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	dep := &model.Deployment{ProjectID: 1, PRNumber: 2, VMName: "demo-pr-2",
		SSHKeyPath: keyPath, Status: model.StatusDeploying, VMIP: "192.0.2.10"}
	prov := &fakeProvider{}

	d.fail(&model.Project{ID: 1}, dep, prov, errors.New("docker compose up failed"))

	if len(prov.destroyed) != 0 {
		t.Fatalf("reclaim is off by default, but the VM was destroyed: %v", prov.destroyed)
	}
	if dep.Status != model.StatusFailed || !strings.Contains(dep.Error, "docker compose up failed") {
		t.Fatalf("unexpected failure record: %+v", dep)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("key must be kept while the VM is kept: %v", err)
	}
	if dep.VMIP != "192.0.2.10" {
		t.Fatalf("VMIP must stay reachable for debugging, got %q", dep.VMIP)
	}
}

func TestFailReclaimsVMAndKeyWhenEnabled(t *testing.T) {
	d := reclaimTestDeployer(t)
	if err := SetSetting(d.DB, SettingReclaimOnFailure, "true"); err != nil {
		t.Fatalf("enable reclaim: %v", err)
	}
	keyPath, _, err := GenerateVMKey(d.Cfg.DataDir, "demo-pr-3")
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	dep := &model.Deployment{ProjectID: 1, PRNumber: 3, VMName: "demo-pr-3",
		SSHKeyPath: keyPath, Status: model.StatusDeploying, VMIP: "192.0.2.11"}
	prov := &fakeProvider{}

	d.fail(&model.Project{ID: 1}, dep, prov, errors.New("health check timed out"))

	if len(prov.destroyed) != 1 || prov.destroyed[0] != "demo-pr-3" {
		t.Fatalf("enabled reclaim must destroy the VM, got %v", prov.destroyed)
	}
	if !strings.Contains(dep.Error, "已回收虚拟机与密钥") {
		t.Fatalf("error must tell the operator what happened: %q", dep.Error)
	}
	if dep.VMIP != "" {
		t.Fatalf("reclaimed VM must not keep an address, got %q", dep.VMIP)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("key must be removed with the VM, stat err = %v", err)
	}
}

// Destroy failures pass a nil provider: there is nothing left to reclaim and
// the call must not panic.
func TestFailWithoutProvider(t *testing.T) {
	d := reclaimTestDeployer(t)
	if err := SetSetting(d.DB, SettingReclaimOnFailure, "true"); err != nil {
		t.Fatalf("enable reclaim: %v", err)
	}
	dep := &model.Deployment{ProjectID: 1, PRNumber: 4, VMName: "demo-pr-4"}
	d.fail(&model.Project{ID: 1}, dep, nil, errors.New("destroy VM: boom"))
	if dep.Status != model.StatusFailed {
		t.Fatalf("status = %q, want failed", dep.Status)
	}
}

func TestTerminalReady(t *testing.T) {
	withStatus := func(status, ip string) *model.Deployment {
		return &model.Deployment{SSHKeyPath: "/data/keys/x.key", VMIP: ip, Status: status}
	}
	cases := []struct {
		name string
		dep  *model.Deployment
		want bool
	}{
		{"healthy with address", withStatus(model.StatusHealthy, "192.0.2.5"), true},
		{"failed after the VM came up", withStatus(model.StatusFailed, "192.0.2.5"), true},
		{"still deploying but the machine is up", withStatus(model.StatusDeploying, "192.0.2.5"), true},
		{"still provisioning without a machine", withStatus(model.StatusProvisioning, ""), false},
		{"destroying", withStatus(model.StatusDestroying, "192.0.2.5"), false},
		{"destroyed", withStatus(model.StatusDestroyed, "192.0.2.5"), false},
		{"failed before an address existed", withStatus(model.StatusFailed, ""), false},
		{"VM failed to start", &model.Deployment{SSHKeyPath: "k", VMIP: "192.0.2.5",
			Status: model.StatusFailed, VMStatus: model.VMStatusFailed}, false},
		{"no key yet", &model.Deployment{VMIP: "192.0.2.5", Status: model.StatusHealthy}, false},
		{"nil deployment", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TerminalReady(tc.dep); got != tc.want {
				t.Fatalf("TerminalReady() = %v, want %v", got, tc.want)
			}
		})
	}
}
