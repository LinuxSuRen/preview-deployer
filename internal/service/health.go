package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// healthClient is used by the control plane to re-probe an environment. The VMs
// are on a private network reachable from the host, so no SSH hop is needed.
// The VM network is reached directly: the egress proxy is for the internet.
var healthClient = &http.Client{Timeout: 8 * time.Second, Transport: directTransport}

// HealthURLOf renders the probe address of an environment.
func HealthURLOf(project *model.Project, dep *model.Deployment) string {
	if dep.VMIP == "" {
		return ""
	}
	port := project.PreviewPort
	if port == 0 {
		port = 8080
	}
	path := project.HealthPath
	if path == "" {
		path = "/healthz"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return fmt.Sprintf("http://%s:%d%s", dep.VMIP, port, path)
}

// ProbeHealth fetches the health address and returns the status code. Only HTTP
// 200 counts as healthy: the deployment is judged by the service itself, not by
// how the process got there (a slow pull or a manual fix in between is fine).
func ProbeHealth(ctx context.Context, url string) (int, error) {
	if url == "" {
		return 0, fmt.Errorf("no address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}
