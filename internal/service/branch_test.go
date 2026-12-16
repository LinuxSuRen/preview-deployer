package service

import (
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

func TestImageRefForBranch(t *testing.T) {
	d := &Deployer{}
	branch := PREvent{Branch: "feature/x", HeadSHA: "0123456789abcdef"}

	project := &model.Project{ImageRepo: "ghcr.io/acme/app", ImageTagTemplate: "{branch}-{sha}"}
	if got, want := d.imageRef(project, branch), "ghcr.io/acme/app:feature-x-01234567"; got != want {
		t.Fatalf("branch tag = %q, want %q", got, want)
	}

	// The default template still works for branches; {number} becomes 0.
	defaulted := &model.Project{ImageRepo: "ghcr.io/acme/app"}
	if got, want := d.imageRef(defaulted, branch), "ghcr.io/acme/app:pr-0-01234567"; got != want {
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
