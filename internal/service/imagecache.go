package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
)

// imageCacheContainer is the docker run name of the pull-through registry. One
// cache serves every preview VM: a VM's docker daemon asks it first and only
// falls back to the upstream registry on a miss.
const imageCacheContainer = "preview-registry"

// imageCacheVolume keeps cached blobs across container restarts.
const imageCacheVolume = "preview-registry-data"

// ImageCacheMirror renders the URL a VM's docker daemon should use, or "" when
// the cache is not configured.
func (d *Deployer) ImageCacheMirror() string {
	addr := strings.TrimSpace(d.Cfg.ImageCacheAddr)
	if addr == "" {
		return ""
	}
	if !strings.Contains(addr, ":") {
		addr += ":5000"
	}
	return "http://" + addr
}

// ImageCacheStatus reports what the cache container is doing right now. It is
// shown in the settings page so the switch is not a black box.
func (d *Deployer) ImageCacheStatus(ctx context.Context) string {
	out, err := dockerOutput(ctx, "inspect", "-f", "{{.State.Running}}", imageCacheContainer)
	if err != nil {
		return "absent"
	}
	if strings.TrimSpace(out) == "true" {
		return "running"
	}
	return "stopped"
}

// EnsureImageCache makes sure the pull-through registry runs on this host. It is
// idempotent: enabled settings call it on every deployment.
func (d *Deployer) EnsureImageCache(ctx context.Context) error {
	mirror := d.ImageCacheMirror()
	if mirror == "" {
		return fmt.Errorf("未配置镜像缓存地址（IMAGE_CACHE_ADDR）")
	}
	switch d.ImageCacheStatus(ctx) {
	case "running":
		return nil
	case "stopped":
		if _, err := dockerOutput(ctx, "start", imageCacheContainer); err != nil {
			return fmt.Errorf("启动镜像缓存容器失败: %w", err)
		}
		logger.Info("image cache started", "container", imageCacheContainer)
		return nil
	}
	bind := strings.TrimPrefix(mirror, "http://")
	args := []string{
		"run", "-d",
		"--name", imageCacheContainer,
		"--restart", "unless-stopped",
		"-p", bind + ":5000",
		"-v", imageCacheVolume + ":/var/lib/registry",
		"-e", "REGISTRY_PROXY_REMOTEURL=https://registry-1.docker.io",
		"-e", "REGISTRY_HTTP_ADDR=0.0.0.0:5000",
	}
	// Container egress is not covered by the daemon's systemd proxy, so the cache
	// needs its own: the configured one wins, otherwise inherit the service env.
	proxy := strings.TrimSpace(d.Cfg.ImageCacheProxy)
	if proxy != "" {
		noProxy := "localhost,127.0.0.1," + strings.TrimPrefix(mirror, "http://")
		args = append(args,
			"-e", "HTTP_PROXY="+proxy, "-e", "HTTPS_PROXY="+proxy, "-e", "NO_PROXY="+noProxy,
			"-e", "http_proxy="+proxy, "-e", "https_proxy="+proxy, "-e", "no_proxy="+noProxy)
	} else {
		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
			if value := os.Getenv(key); value != "" {
				args = append(args, "-e", key+"="+value)
			}
		}
	}
	args = append(args, "registry:2")
	if _, err := dockerOutput(ctx, args...); err != nil {
		return fmt.Errorf("启动镜像缓存失败: %w", err)
	}
	logger.Info("image cache created", "container", imageCacheContainer, "bind", bind)
	return nil
}

// StopImageCache stops the container but keeps the cached blobs in its volume.
func (d *Deployer) StopImageCache(ctx context.Context) error {
	if d.ImageCacheStatus(ctx) != "running" {
		return nil
	}
	if _, err := dockerOutput(ctx, "stop", imageCacheContainer); err != nil {
		return fmt.Errorf("停止镜像缓存失败: %w", err)
	}
	logger.Info("image cache stopped", "container", imageCacheContainer)
	return nil
}

// dockerOutput runs a docker CLI command on the host (the control plane runs
// there too, and its user is in the docker group).
func dockerOutput(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	return string(out), err
}

// CachedRepository is one repository the cache already holds.
type CachedRepository struct {
	Name      string   `json:"name"`
	Tags      []string `json:"tags"`
	TagCount  int      `json:"tag_count"`
	SizeBytes int64    `json:"size_bytes"`
}

// ImageCacheDetails is what the settings page shows when the cache is enabled.
type ImageCacheDetails struct {
	Enabled      bool               `json:"enabled"`
	Running      bool               `json:"running"`
	Mirror       string             `json:"mirror"`
	Uptime       string             `json:"uptime"`
	DiskBytes    int64              `json:"disk_bytes"`
	Repositories []CachedRepository `json:"repositories"`
	// Truncated tells the UI that only the first repositories are listed.
	Truncated bool   `json:"truncated"`
	Error     string `json:"error"`
}

// maxCachedRepositories bounds how many repositories the settings page lists.
const maxCachedRepositories = 100

// maxCachedTags bounds how many tags one repository reports; a proxy cache for
// Docker Hub accumulates hundreds of tags for a popular image.
const maxCachedTags = 12

// ImageCacheDetails inspects the running cache: uptime, disk usage and the
// repositories it already serves. It never fails the request: a stopped or
// missing container is reported as such.
func (d *Deployer) ImageCacheDetails(ctx context.Context) ImageCacheDetails {
	details := ImageCacheDetails{Mirror: d.ImageCacheMirror(), Enabled: ImageCacheEnabled(d.DB)}
	if d.ImageCacheStatus(ctx) != "running" {
		if details.Enabled {
			details.Error = "缓存容器已停止"
		} else {
			details.Error = "缓存容器未创建"
		}
		return details
	}
	details.Running = true

	if out, err := dockerOutput(ctx, "inspect", "-f", "{{.State.StartedAt}}", imageCacheContainer); err == nil {
		if started, perr := time.Parse(time.RFC3339Nano, strings.TrimSpace(out)); perr == nil {
			details.Uptime = time.Since(started).Round(time.Second).String()
		}
	}
	if out, err := dockerOutput(ctx, "exec", imageCacheContainer, "du", "-sk", "/var/lib/registry"); err == nil {
		details.DiskBytes = parseDuKB(out)
	}

	repos, err := d.cachedRepositories(ctx)
	if err != nil {
		details.Error = "读取缓存清单失败: " + err.Error()
		return details
	}
	details.Repositories = repos
	if len(repos) > maxCachedRepositories {
		details.Repositories = repos[:maxCachedRepositories]
		details.Truncated = true
	}
	return details
}

// cachedRepositories reads the registry catalog, its tags and the on-disk size of
// each repository.
func (d *Deployer) cachedRepositories(ctx context.Context) ([]CachedRepository, error) {
	mirror := strings.TrimSuffix(d.ImageCacheMirror(), "/")
	if mirror == "" {
		return nil, fmt.Errorf("未配置镜像缓存地址")
	}
	catalog, err := registryJSON[struct {
		Repositories []string `json:"repositories"`
	}](ctx, mirror+"/v2/_catalog")
	if err != nil {
		return nil, err
	}
	sizes := d.repositorySizes(ctx)
	out := make([]CachedRepository, 0, len(catalog.Repositories))
	for _, name := range catalog.Repositories {
		repo := CachedRepository{Name: name, SizeBytes: sizes[name]}
		if tags, err := registryJSON[struct {
			Tags []string `json:"tags"`
		}](ctx, mirror+"/v2/"+name+"/tags/list"); err == nil {
			repo.TagCount = len(tags.Tags)
			if len(tags.Tags) > maxCachedTags {
				repo.Tags = tags.Tags[:maxCachedTags]
			} else {
				repo.Tags = tags.Tags
			}
		}
		out = append(out, repo)
	}
	return out, nil
}

// repositorySizes measures every repository with one du call; the registry keeps
// each repository under its own directory.
func (d *Deployer) repositorySizes(ctx context.Context) map[string]int64 {
	sizes := map[string]int64{}
	const root = "/var/lib/registry/docker/registry/v2/repositories/"
	// One exec for every repository: a plain glob would stop at the namespace
	// directory (repositories/library) instead of each repository below it.
	script := "cd " + root + " && find . -mindepth 2 -maxdepth 2 -type d"
	out, err := dockerOutput(ctx, "exec", imageCacheContainer, "sh", "-c",
		script+` | while read -r d; do echo "$(du -sk "$d" | cut -f1) ${d#./}"; done`)
	if err != nil {
		return sizes
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		sizes[strings.TrimPrefix(fields[1], root)] = kb * 1024
	}
	return sizes
}

// registryJSON fetches and decodes a registry API endpoint.
func registryJSON[T any](ctx context.Context, url string) (T, error) {
	var zero T
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return zero, err
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: directTransport}
	resp, err := client.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return zero, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var value T
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&value); err != nil {
		return zero, err
	}
	return value, nil
}

// parseDuKB turns "1234\t/path" from du -sk into bytes.
func parseDuKB(out string) int64 {
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return 0
	}
	kb, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}
