package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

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
