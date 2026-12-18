package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
)

func TestParseDuKB(t *testing.T) {
	if got := parseDuKB("1234\t/var/lib/registry\n"); got != 1234*1024 {
		t.Fatalf("parseDuKB = %d", got)
	}
	if got := parseDuKB("garbage"); got != 0 {
		t.Fatalf("parseDuKB garbage = %d", got)
	}
}

// TestImageCacheDetailsReadsCatalog uses a fake registry so the catalog and tag
// parsing is covered without docker.
func TestImageCacheDetailsReadsCatalog(t *testing.T) {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	mux.HandleFunc("/v2/_catalog", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"repositories": []string{"library/postgres", "library/redis"}})
	})
	mux.HandleFunc("/v2/library/postgres/tags/list", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "library/postgres", "tags": []string{"16"}})
	})
	mux.HandleFunc("/v2/library/redis/tags/list", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "library/redis", "tags": []string{"7-alpine"}})
	})

	d := &Deployer{Cfg: &config.Config{ImageCacheAddr: server.URL[7:]}}
	// Reuse the catalog reader through the public helper; docker calls will fail
	// harmlessly on a test host.
	repos, err := d.cachedRepositories(context.Background())
	if err != nil {
		t.Fatalf("cachedRepositories: %v", err)
	}
	if len(repos) != 2 || repos[0].Name != "library/postgres" || len(repos[0].Tags) != 1 {
		t.Fatalf("repositories = %+v", repos)
	}
}
