package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchAndReport(t *testing.T) {
	var gotToken, gotPhase string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Agent-Token")
		switch {
		case r.URL.Path == "/api/v1/agents/vm-1/desired":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"action": "apply", "revision": 3, "compose": "services: {}", "port": 8080, "health_path": "/healthz",
			}})
		case r.URL.Path == "/api/v1/agents/vm-1/status":
			body, _ := io.ReadAll(r.Body)
			var payload struct {
				Phase string `json:"phase"`
			}
			_ = json.Unmarshal(body, &payload)
			gotPhase = payload.Phase
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"ok": true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	a := New(Config{Server: srv.URL, AgentID: "vm-1", Token: "secret"})
	desired, err := a.fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if desired.Revision != 3 || desired.Action != "apply" || desired.Port != 8080 {
		t.Fatalf("unexpected desired state: %+v", desired)
	}
	if gotToken != "secret" {
		t.Fatalf("agent token not sent, got %q", gotToken)
	}
	if err := a.report(context.Background(), 3, "healthy", "应用已就绪"); err != nil {
		t.Fatalf("report: %v", err)
	}
	if gotPhase != "healthy" {
		t.Fatalf("report phase = %q", gotPhase)
	}
}

func TestReportRejectsBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"agent 凭据无效"}`))
	}))
	defer srv.Close()
	a := New(Config{Server: srv.URL, AgentID: "vm-1", Token: "bad"})
	if err := a.report(context.Background(), 1, "healthy", "x"); err == nil {
		t.Fatal("a non-200 report must fail")
	} else if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error should carry the status code: %v", err)
	}
}

func TestTrimKeepsTail(t *testing.T) {
	long := strings.Repeat("a", 5000)
	if got := trim(long); len(got) != 4000 {
		t.Fatalf("trim length = %d", len(got))
	}
}

func TestShouldApplyOnContentChange(t *testing.T) {
	desired := &DesiredState{Revision: 3, Fingerprint: "abc"}
	if !shouldApply(desired, 3, "old") {
		t.Fatal("a changed fingerprint must trigger apply even with the same revision")
	}
	if shouldApply(desired, 3, "abc") {
		t.Fatal("identical state must not re-apply")
	}
	if !shouldApply(desired, 2, "abc") {
		t.Fatal("a newer revision must apply")
	}
}
