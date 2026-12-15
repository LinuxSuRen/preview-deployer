package service

import (
	"testing"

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
