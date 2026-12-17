package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestOnlyHTTP200CountsAsHealthy(t *testing.T) {
	cases := map[int]bool{200: true, 204: false, 301: false, 404: false, 500: false}
	for code, wantOK := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
		}))
		got, err := ProbeHealth(context.Background(), server.URL)
		server.Close()
		if err != nil {
			t.Fatalf("probe %d: %v", code, err)
		}
		if (got == http.StatusOK) != wantOK {
			t.Fatalf("status %d treated as healthy=%v, want %v", got, got == http.StatusOK, wantOK)
		}
	}
}

func TestHealthURLOfUsesPreviewPortAndPath(t *testing.T) {
	project := &model.Project{PreviewPort: 8090, HealthPath: "/healthz"}
	dep := &model.Deployment{VMIP: "192.0.2.9"}
	if got := HealthURLOf(project, dep); got != "http://192.0.2.9:8090/healthz" {
		t.Fatalf("health url = %q", got)
	}
	// AppURL and HealthURL stay separate: the UI links the app, the probe uses the
	// health endpoint.
	applyURLs(project, dep)
	if dep.HealthURL != "http://192.0.2.9:8090/healthz" {
		t.Fatalf("deployment health url = %q", dep.HealthURL)
	}
	if dep.AppURL != "http://192.0.2.9:8090/" {
		t.Fatalf("deployment app url = %q", dep.AppURL)
	}
	if got := HealthURLOf(project, &model.Deployment{}); got != "" {
		t.Fatalf("no address should mean no url, got %q", got)
	}
}
