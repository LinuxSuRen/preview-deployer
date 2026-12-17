package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRawFileErrorClassification(t *testing.T) {
	missingRef := &RawFileError{Repo: "acme/app", Path: "preview/docker-compose.yml",
		Ref: "deadbeef", Status: http.StatusNotFound,
		Body: `{"message":"No commit found for the ref deadbeef"}`}
	if !IsMissingRef(missingRef) {
		t.Fatal("a 'No commit found' 404 must be classified as a missing ref")
	}
	if !strings.Contains(missingRef.Error(), "ref 不存在") {
		t.Fatalf("message should name the missing ref: %s", missingRef.Error())
	}
	if strings.Contains(missingRef.Error(), "@") {
		t.Fatalf("the reason must not repeat repo@ref, the caller adds it: %s", missingRef.Error())
	}

	missingFile := &RawFileError{Repo: "acme/app", Path: "preview/docker-compose.yml",
		Ref: "feat/x", Status: http.StatusNotFound, Body: `{"message":"Not Found"}`}
	if IsMissingRef(missingFile) {
		t.Fatal("a plain 404 is a missing file, not a missing ref")
	}
	if !strings.Contains(missingFile.Error(), "该 ref 上没有这个文件") {
		t.Fatalf("message should tell the file is missing: %s", missingFile.Error())
	}

	serverError := &RawFileError{Status: http.StatusInternalServerError, Body: "boom"}
	if IsMissingRef(serverError) {
		t.Fatal("5xx must not be treated as a missing ref")
	}
}

func TestComposeCandidatesFiltersComposeFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/app/git/trees/abc123" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"tree":[
			{"path":"preview/docker-compose.yml","type":"blob"},
			{"path":"server/docker-compose.yml","type":"blob"},
			{"path":"server/deploy/docker-compose.yml","type":"blob"},
			{"path":"compose.yaml","type":"blob"},
			{"path":"README.md","type":"blob"},
			{"path":"preview","type":"tree"},
			{"path":"a/b/c/docker-compose.yaml","type":"blob"}
		]}`))
	}))
	defer srv.Close()

	g := NewGitHub("", srv.URL)
	got := g.ComposeCandidates("acme/app", "abc123")
	want := []string{
		"preview/docker-compose.yml",
		"server/docker-compose.yml",
		"server/deploy/docker-compose.yml",
		"compose.yaml",
		"a/b/c/docker-compose.yaml",
	}
	if len(got) != len(want) {
		t.Fatalf("candidates = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	if g2 := NewGitHub("", srv.URL); len(g2.ComposeCandidates("acme/app", "missing")) != 0 {
		t.Fatal("a failing tree request must yield no candidates")
	}
}
