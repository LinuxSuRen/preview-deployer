package service

import (
	"strings"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestImageRefUsesPRNumberAndShortSHA(t *testing.T) {
	d := &Deployer{}
	project := &model.Project{ImageRepo: "ghcr.io/acme/app", ImageTagTemplate: "pr-{number}-{sha}"}
	got := d.imageRef(project, PREvent{Number: 42, HeadSHA: "0123456789abcdef"})
	if want := "ghcr.io/acme/app:pr-42-01234567"; got != want {
		t.Fatalf("imageRef = %q, want %q", got, want)
	}
}

func TestImageRefDefaultTemplate(t *testing.T) {
	d := &Deployer{}
	project := &model.Project{ImageRepo: "registry.local/app"}
	got := d.imageRef(project, PREvent{Number: 7, HeadSHA: "deadbeefcafe"})
	if want := "registry.local/app:pr-7-deadbeef"; got != want {
		t.Fatalf("imageRef = %q, want %q", got, want)
	}
}

func TestEndpointMatches(t *testing.T) {
	if !endpointMatches("*", EventVMCreated) {
		t.Fatal("wildcard should match")
	}
	if !endpointMatches("", EventVMCreated) {
		t.Fatal("empty list should match everything")
	}
	if !endpointMatches("deploy.succeeded, vm.destroyed", EventVMDestroyed) {
		t.Fatal("comma list should match")
	}
	if endpointMatches("deploy.succeeded", EventVMDestroyed) {
		t.Fatal("unlisted event must not match")
	}
}

func TestAptMirrorBlock(t *testing.T) {
	if got := aptMirrorBlock(""); got != "" {
		t.Fatalf("empty mirror should keep image defaults, got %q", got)
	}
	got := aptMirrorBlock("https://mirrors.aliyun.com/ubuntu-ports")
	want := "apt:\n  primary:\n    - arches: [default]\n      uri: https://mirrors.aliyun.com/ubuntu-ports\n"
	if got != want {
		t.Fatalf("aptMirrorBlock = %q, want %q", got, want)
	}
}

func TestCloudInitUsesEnvironmentKeyAndRebuildsIdentity(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	pub := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITESTKEY preview-deployer"
	userData, metaData, err := d.cloudInit("demo-pr-7", pub)
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	for _, want := range []string{
		"hostname: demo-pr-7",
		pub,                              // the per-environment public key is injected
		"ssh_pwauth: false",              // no password login
		"systemd-machine-id-setup",       // identity rebuilt per instance
		"rm -f /etc/machine-id",          // ...including the DUID source
		"/etc/preview-deployer-identity", // ...exactly once per instance
		"docker-compose-v2",
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("user-data missing %q:\n%s", want, userData)
		}
	}
	if !strings.Contains(metaData, "instance-id: demo-pr-7") {
		t.Fatalf("meta-data missing instance-id: %q", metaData)
	}
}
