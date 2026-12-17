package service

import (
	"strings"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestPREventRefKeyAndSource(t *testing.T) {
	pr := PREvent{Number: 7}
	if pr.RefKey() != "pr:7" || pr.Source() != model.SourcePR {
		t.Fatalf("pr event: refKey=%q source=%q", pr.RefKey(), pr.Source())
	}
	branch := PREvent{Branch: "release/1.x"}
	if branch.RefKey() != "branch:release/1.x" || branch.Source() != model.SourceBranch {
		t.Fatalf("branch event: refKey=%q source=%q", branch.RefKey(), branch.Source())
	}
}

func TestVMNameForBranch(t *testing.T) {
	project := &model.Project{RepoFullName: "LinuxSuRen/preview-deployer"}
	if got := vmNameFor(project, PREvent{Number: 12}); got != "linuxsuren-preview-deployer-pr-12" {
		t.Fatalf("pr vm name = %q", got)
	}
	if got := vmNameFor(project, PREvent{Branch: "feature/x"}); got != "linuxsuren-preview-deployer-branch-feature-x" {
		t.Fatalf("branch vm name = %q", got)
	}
}

func TestImageTagForBranch(t *testing.T) {
	d := &Deployer{}
	branch := PREvent{Branch: "feature/x", HeadSHA: "0123456789abcdef"}

	project := &model.Project{ImageTagTemplate: "{branch}-{sha}"}
	if got, want := d.imageTag(project, branch), "feature-x-01234567"; got != want {
		t.Fatalf("branch tag = %q, want %q", got, want)
	}

	// The default template still works for branches; {number} becomes 0.
	defaulted := &model.Project{}
	if got, want := d.imageTag(defaulted, branch), "pr-0-01234567"; got != want {
		t.Fatalf("default branch tag = %q, want %q", got, want)
	}
}

func TestSanitizeImageTag(t *testing.T) {
	cases := map[string]string{
		"Feature/X":        "feature-x",
		"release/1.x":      "release-1.x",
		"a  b":             "a-b",
		"..":               "",
		"main":             "main",
		"__x__":            "x",
		"already-good.tag": "already-good.tag",
	}
	for in, want := range cases {
		if got := sanitizeImageTag(in); got != want {
			t.Fatalf("sanitizeImageTag(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sanitizeImageTag(repeat("a", 200)); len(got) != 128 {
		t.Fatalf("long tag must be truncated to 128, got %d", len(got))
	}
}

func TestBranchConfigured(t *testing.T) {
	configured := " main , release/2.0 ,"
	if !BranchConfigured(configured, "main") {
		t.Fatal("main should be watched")
	}
	if !BranchConfigured(configured, "release/2.0") {
		t.Fatal("release/2.0 should be watched")
	}
	if BranchConfigured(configured, "Main") {
		t.Fatal("branch matching is case sensitive, like git refs")
	}
	if BranchConfigured(configured, "feature/x") {
		t.Fatal("unlisted branch must not be watched")
	}
	if BranchConfigured("", "main") {
		t.Fatal("an empty configuration watches nothing")
	}
}

func TestSplitList(t *testing.T) {
	got := SplitList(" a , ,b ")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("SplitList = %v", got)
	}
	if len(SplitList("")) != 0 {
		t.Fatal("empty string must yield no items")
	}
}

func repeat(value string, n int) string {
	out := make([]byte, 0, len(value)*n)
	for i := 0; i < n; i++ {
		out = append(out, value...)
	}
	return string(out)
}

func TestComposeEnvPublishesFacts(t *testing.T) {
	project := &model.Project{RegistryHost: "ghcr.io"}
	dep := &model.Deployment{ImageRef: "pr-7-01234567", HeadSHA: "0123456789abcdef",
		HeadRef: "feat/x", Branch: "main", PRNumber: 7}
	env := composeEnv(project, dep)
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"PREVIEW_TAG=pr-7-01234567",
		"PREVIEW_SHA=0123456789abcdef",
		"PREVIEW_SHORT_SHA=01234567",
		"PREVIEW_REF=feat/x",
		"PREVIEW_BRANCH=main",
		"PREVIEW_PR=7",
		"PREVIEW_REGISTRY=ghcr.io",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("compose env missing %q:\n%s", want, joined)
		}
	}

	// No credentials configured: no registry variable is published.
	plain := strings.Join(composeEnv(&model.Project{}, dep), "\n")
	if strings.Contains(plain, "PREVIEW_REGISTRY") {
		t.Fatalf("registry variable must be absent without credentials:\n%s", plain)
	}
}

func TestShouldReapplyInPlace(t *testing.T) {
	agentProject := &model.Project{DeployMode: model.DeployModeAgent}
	composeProject := &model.Project{DeployMode: model.DeployModeCompose}
	ready := &model.Deployment{AgentToken: "tok", VMName: "vm-1", VMIP: "192.0.2.5", Status: model.StatusHealthy}

	cases := []struct {
		name    string
		project *model.Project
		dep     *model.Deployment
		rebuild bool
		want    bool
	}{
		{"agent env is reused", agentProject, ready, false, true},
		{"explicit rebuild wins", agentProject, ready, true, false},
		{"compose env is not reusable", composeProject, ready, false, false},
		{"env without agent token is not reusable", agentProject,
			&model.Deployment{VMName: "vm-1", VMIP: "192.0.2.5", Status: model.StatusHealthy}, false, false},
		{"destroyed env is not reusable", agentProject,
			&model.Deployment{AgentToken: "tok", VMName: "vm-1", VMIP: "192.0.2.5", Status: model.StatusDestroyed}, false, false},
		{"env without address is not reusable", agentProject,
			&model.Deployment{AgentToken: "tok", VMName: "vm-1", Status: model.StatusFailed}, false, false},
		{"nil deployment", agentProject, nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldReapplyInPlace(tc.project, tc.dep, tc.rebuild); got != tc.want {
				t.Fatalf("shouldReapplyInPlace = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDesiredFingerprintCoversRegistryCredentials(t *testing.T) {
	base := &DesiredState{Revision: 1, Compose: "services: {}", Env: map[string]string{"PREVIEW_TAG": "t1"}}
	base.Fingerprint = desiredFingerprint(base)

	same := &DesiredState{Revision: 1, Compose: "services: {}", Env: map[string]string{"PREVIEW_TAG": "t1"}}
	if desiredFingerprint(same) != base.Fingerprint {
		t.Fatal("identical desired state must produce the same fingerprint")
	}

	withCreds := &DesiredState{Revision: 1, Compose: "services: {}", Env: map[string]string{"PREVIEW_TAG": "t1"},
		Registry: &RegistryAuth{Host: "ghcr.io", User: "bot", Password: "token-a"}}
	first := desiredFingerprint(withCreds)
	if first == base.Fingerprint {
		t.Fatal("adding registry credentials must change the fingerprint")
	}
	withCreds.Registry.Password = "token-b"
	if desiredFingerprint(withCreds) == first {
		t.Fatal("rotating the password must change the fingerprint")
	}
}

func TestComposeEnvPublishesConfiguredTagVariable(t *testing.T) {
	dep := &model.Deployment{ImageRef: "pr-12-e2138026", HeadSHA: "e2138026", HeadRef: "feat/x", PRNumber: 12}

	defaulted := strings.Join(composeEnv(&model.Project{}, dep), "\n")
	if !strings.Contains(defaulted, "IMAGE_TAG=pr-12-e2138026") {
		t.Fatalf("default tag variable missing:\n%s", defaulted)
	}
	if !strings.Contains(defaulted, "PREVIEW_TAG=pr-12-e2138026") {
		t.Fatalf("PREVIEW_TAG must stay available:\n%s", defaulted)
	}

	custom := strings.Join(composeEnv(&model.Project{ImageTagEnv: "APP_IMAGE_TAG"}, dep), "\n")
	if !strings.Contains(custom, "APP_IMAGE_TAG=pr-12-e2138026") {
		t.Fatalf("custom tag variable missing:\n%s", custom)
	}
	if strings.Contains(custom, "\nIMAGE_TAG=") {
		t.Fatalf("default name must not be injected once a custom one is set:\n%s", custom)
	}
}

func TestApplyURLsDerivesAppAndHealthURLs(t *testing.T) {
	project := &model.Project{PreviewPort: 8090, HealthPath: "/healthz"}
	dep := &model.Deployment{VMIP: "192.0.2.10"}
	applyURLs(project, dep)
	if dep.HealthURL != "http://192.0.2.10:8090/healthz" {
		t.Fatalf("health url = %q", dep.HealthURL)
	}
	if dep.AppURL != "http://192.0.2.10:8090/" {
		t.Fatalf("app url defaults to the preview port: %q", dep.AppURL)
	}

	custom := &model.Project{PreviewPort: 8090, HealthPath: "/healthz", AppPort: 8080, AppPath: "/app"}
	dep2 := &model.Deployment{VMIP: "192.0.2.11"}
	applyURLs(custom, dep2)
	if dep2.AppURL != "http://192.0.2.11:8080/app" {
		t.Fatalf("app url = %q", dep2.AppURL)
	}
	if dep2.HealthURL != "http://192.0.2.11:8090/healthz" {
		t.Fatalf("health url = %q", dep2.HealthURL)
	}

	noIP := &model.Deployment{}
	applyURLs(custom, noIP)
	if noIP.AppURL != "" || noIP.HealthURL != "" {
		t.Fatal("a deployment without an address must not get URLs")
	}
}
