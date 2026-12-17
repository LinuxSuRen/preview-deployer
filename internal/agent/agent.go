// Package agent runs inside a preview VM: it polls the control plane for the
// desired state, applies it with docker compose and reports the outcome. The
// control plane never reaches into the VM when a project deploys this way.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config is everything the agent needs, all of it from environment variables.
type Config struct {
	Server   string
	AgentID  string
	Token    string
	WebAddr  string
	WorkDir  string
	Interval time.Duration
	Timeout  time.Duration
}

// DesiredState mirrors the control plane payload.
type DesiredState struct {
	Action   string            `json:"action"`
	Revision int               `json:"revision"`
	Compose  string            `json:"compose"`
	Env      map[string]string `json:"env"`
	Port     int               `json:"port"`
	Health   string            `json:"health_path"`
	Ref      string            `json:"ref"`
	Registry *RegistryAuth     `json:"registry"`
	Proxy    *ProxyConfig      `json:"proxy,omitempty"`
	// SourceURL streams the compose file's directory from the control plane.
	SourceURL string `json:"source_url,omitempty"`
	// Fingerprint changes whenever what should run changes, including project
	// settings such as registry credentials that are not part of a commit.
	Fingerprint string `json:"fingerprint"`
}

// ProxyConfig is the egress proxy a project configured.
type ProxyConfig struct {
	HTTP    string `json:"http"`
	NoProxy string `json:"no_proxy"`
}

// RegistryAuth lets the agent log in before pulling.
type RegistryAuth struct {
	Host     string `json:"host"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// Status is what the agent shows on its page and reports to the control plane.
type Status struct {
	Revision  int       `json:"revision"`
	Applied   int       `json:"applied"`
	Phase     string    `json:"phase"`
	Message   string    `json:"message"`
	Ref       string    `json:"ref"`
	UpdatedAt time.Time `json:"updated_at"`
	Server    bool      `json:"server_ok"`
}

// Agent polls, applies and reports.
type Agent struct {
	cfg    Config
	client *http.Client

	mu        sync.RWMutex
	status    Status
	desired   *DesiredState
	removedAt int
	// appliedFingerprint guards against re-applying the same desired state.
	appliedFingerprint string
	// retryAt delays the next attempt after a slow or failed apply.
	retryAt time.Time
}

// New builds an agent from the environment.
func New(cfg Config) *Agent {
	if cfg.WebAddr == "" {
		cfg.WebAddr = ":8099"
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = "/opt/preview"
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 3 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	return &Agent{cfg: cfg, client: &http.Client{Timeout: 20 * time.Second}}
}

// Status returns a snapshot for the web page.
func (a *Agent) Status() Status {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

// Run blocks, reconciling until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	a.setPhase("idle", "agent 已启动")
	log.Printf("agent %s polling %s every %s", a.cfg.AgentID, a.cfg.Server, a.cfg.Interval)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if err := a.cycle(ctx); err != nil {
			log.Printf("cycle failed: %v", err)
			a.setPhase("offline", err.Error())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.cfg.Interval):
		}
	}
}

// cycle fetches the desired state and converges to it.
func (a *Agent) cycle(ctx context.Context) error {
	desired, err := a.fetch(ctx)
	if err != nil {
		a.setServer(false)
		return err
	}
	a.setServer(true)
	a.mu.Lock()
	a.desired = desired
	applied := a.status.Applied
	a.mu.Unlock()

	if desired.Action == "remove" {
		if a.removedAt >= desired.Revision {
			return nil
		}
		a.setPhase("removing", "正在卸载应用")
		if out, err := a.compose(ctx, "down", "-v", "--remove-orphans"); err != nil {
			a.report(ctx, desired.Revision, "failed", trim(out))
			return err
		}
		_ = os.RemoveAll(a.cfg.WorkDir)
		a.removedAt = desired.Revision
		a.markApplied(desired.Revision, "removed", "应用已卸载")
		return a.report(ctx, desired.Revision, "removed", "应用已卸载")
	}

	// Act on a new revision or on changed content (for example registry
	// credentials edited in the project settings). The fingerprint is recorded only
	// after a healthy result: a slow start (image pulls, a manual fix in between)
	// keeps being retried instead of being forgotten.
	a.mu.RLock()
	fingerprint := a.appliedFingerprint
	retryAt := a.retryAt
	a.mu.RUnlock()
	if !shouldApply(desired, applied, fingerprint) {
		return nil
	}
	if time.Now().Before(retryAt) {
		return nil
	}
	if err := a.apply(ctx, desired); err != nil {
		if err == errRetryLater {
			return nil
		}
		// A hard failure is retried eventually, not on every poll.
		a.setRetryAfter(5 * time.Minute)
		return err
	}
	a.setFingerprint(desired.Fingerprint)
	a.setRetryAfter(0)
	return nil
}

// apply writes the compose file and environment, then brings the stack up.
func (a *Agent) apply(ctx context.Context, desired *DesiredState) error {
	// One apply (compose up + health) must not outlive its budget; otherwise a
	// hung pull keeps the agent busy forever.
	ctx, cancel := context.WithTimeout(ctx, a.cfg.Timeout)
	defer cancel()
	a.setPhase("applying", fmt.Sprintf("应用 revision %d", desired.Revision))
	if err := a.report(ctx, desired.Revision, "applying", "开始应用 compose"); err != nil {
		log.Printf("report applying: %v", err)
	}
	if err := os.MkdirAll(a.cfg.WorkDir, 0o755); err != nil {
		return a.fail(ctx, desired, "准备目录失败: "+err.Error())
	}
	if err := os.WriteFile(filepath.Join(a.cfg.WorkDir, "docker-compose.yml"), []byte(desired.Compose), 0o644); err != nil {
		return a.fail(ctx, desired, "写入 compose 失败: "+err.Error())
	}
	var env bytes.Buffer
	for key, value := range desired.Env {
		fmt.Fprintf(&env, "%s=%s\n", key, value)
	}
	if err := os.WriteFile(filepath.Join(a.cfg.WorkDir, ".env"), env.Bytes(), 0o644); err != nil {
		return a.fail(ctx, desired, "写入 .env 失败: "+err.Error())
	}
	if desired.SourceURL != "" {
		if err := a.deliverSource(ctx, desired.SourceURL); err != nil {
			var transient transientSourceError
			if errors.As(err, &transient) {
				// The control plane could not fetch the repository right now; that is
				// not the VM's fault and is worth another try shortly.
				return a.later(ctx, desired, "源码目录暂时取不到，稍后重试: "+err.Error())
			}
			return a.fail(ctx, desired, "投递源码目录失败: "+err.Error())
		}
	}
	if desired.Registry != nil && desired.Registry.Host != "" {
		login := exec.CommandContext(ctx, "docker", "login", desired.Registry.Host,
			"--username", desired.Registry.User, "--password-stdin")
		login.Stdin = strings.NewReader(desired.Registry.Password)
		login.Dir = a.cfg.WorkDir
		login.Env = a.commandEnv()
		if out, err := login.CombinedOutput(); err != nil {
			return a.fail(ctx, desired, "docker login 失败: "+trim(string(out)))
		}
		// Share the credentials with root and with login shells, so `sudo docker`
		// and a debugging session see the same registry auth as the deployment.
		a.runBestEffort(ctx, "sudo", "install", "-D", "-m", "0600",
			filepath.Join(a.cfg.WorkDir, ".docker", "config.json"), "/root/.docker/config.json")
	}
	// Publish the deployment facts to a login shell as well.
	envFile := filepath.Join(a.cfg.WorkDir, ".env")
	if data, err := os.ReadFile(envFile); err == nil {
		cmd := exec.CommandContext(ctx, "sudo", "tee", "/etc/profile.d/99-preview-env.sh")
		cmd.Stdin = bytes.NewReader(data)
		_ = cmd.Run()
	}
	out, err := a.compose(ctx, "up", "-d", "--remove-orphans", "--force-recreate")
	if err != nil {
		if ctx.Err() != nil {
			// The daemon keeps pulling in the background; killing the client is not
			// evidence that the deployment failed.
			return a.later(ctx, desired, "镜像拉取/启动超过本次预算，继续观察并重试")
		}
		return a.fail(ctx, desired, "docker compose up 失败: "+trim(out))
	}
	if err := a.waitHealthy(ctx, desired); err != nil {
		if ctx.Err() != nil {
			return a.later(ctx, desired, "健康检查超时，容器可能仍在启动，继续观察并重试")
		}
		return a.fail(ctx, desired, err.Error())
	}
	a.markApplied(desired.Revision, "healthy", "应用已就绪")
	return a.report(ctx, desired.Revision, "healthy", "应用已就绪")
}

// deliverSource downloads the compose file's directory from the control plane
// (the VM has no repository credentials) and unpacks it next to the compose file.
// transientSourceError marks a source download that is worth retrying: the
// control plane answered 5xx (it could not reach the repository right now) or the
// connection failed.
type transientSourceError struct{ err error }

func (e transientSourceError) Error() string { return e.err.Error() }
func (e transientSourceError) Unwrap() error { return e.err }

// sourceClient is separate from the control plane client: the archive hop is slow
// (the control plane may have to fetch the repository first), so it must not be
// bound by the short poll timeout.
var sourceClient = &http.Client{Timeout: 5 * time.Minute}

func (a *Agent) deliverSource(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Agent-Token", a.cfg.Token)
	resp, err := sourceClient.Do(req)
	if err != nil {
		return transientSourceError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		detail := fmt.Errorf("HTTP %d: %s", resp.StatusCode, trim(string(body)))
		if resp.StatusCode >= 500 {
			return transientSourceError{detail}
		}
		return detail
	}
	target := filepath.Join(a.cfg.WorkDir, "source.tar.gz")
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, resp.Body); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "tar", "-xzf", "source.tar.gz")
	cmd.Dir = a.cfg.WorkDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("解压失败: %v: %s", err, trim(string(out)))
	}
	_ = os.Remove(target)
	return nil
}

// waitHealthy polls the service from inside the VM, which keeps the health check
// independent of the control plane's reachability.
func (a *Agent) waitHealthy(ctx context.Context, desired *DesiredState) error {
	port := desired.Port
	if port == 0 {
		port = 8080
	}
	path := desired.Health
	if path == "" {
		path = "/healthz"
	}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	deadline := time.Now().Add(a.cfg.Timeout)
	var last string
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := a.client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			// Only 200 means the service is really serving; redirects and empty
			// responses are not evidence that the application works.
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			last = err.Error()
		}
		time.Sleep(3 * time.Second)
	}
	ps, _ := a.compose(ctx, "ps")
	return fmt.Errorf("健康检查超时（%s）：%s\n%s", url, last, trim(ps))
}

// errRetryLater tells the cycle that this attempt merely ran out of budget.
var errRetryLater = errors.New("retry later")

// later keeps the deployment in "applying" and schedules another attempt: a slow
// image pull is not a failure.
func (a *Agent) later(ctx context.Context, desired *DesiredState, message string) error {
	log.Printf("apply deferred: %s", message)
	a.setPhase("applying", message)
	if err := a.report(ctx, desired.Revision, "applying", message); err != nil {
		log.Printf("report deferred: %v", err)
	}
	a.setRetryAfter(60 * time.Second)
	return errRetryLater
}

// setRetryAfter schedules the next apply attempt.
func (a *Agent) setRetryAfter(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d == 0 {
		a.retryAt = time.Time{}
		return
	}
	a.retryAt = time.Now().Add(d)
}

// fail records a failed apply locally and on the control plane.
func (a *Agent) fail(ctx context.Context, desired *DesiredState, message string) error {
	log.Printf("apply failed: %s", message)
	a.markApplied(desired.Revision, "failed", message)
	if err := a.report(ctx, desired.Revision, "failed", message); err != nil {
		log.Printf("report failed: %v", err)
	}
	return errors.New(message)
}

// compose runs docker compose in the work dir and returns combined output.
func (a *Agent) compose(ctx context.Context, args ...string) (string, error) {
	full := append([]string{"compose"}, args...)
	cmd := exec.CommandContext(ctx, "docker", full...)
	cmd.Dir = a.cfg.WorkDir
	cmd.Env = a.commandEnv()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// runBestEffort runs a helper command and only logs failures.
func (a *Agent) runBestEffort(ctx context.Context, name string, args ...string) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = a.commandEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("best effort %s failed: %v: %s", name, err, trim(string(out)))
	}
}

// shouldApply reports whether the desired state differs from what the agent last
// applied: a newer revision, or changed content such as registry credentials.
func shouldApply(desired *DesiredState, applied int, fingerprint string) bool {
	if desired.Revision > applied {
		return true
	}
	return desired.Fingerprint != fingerprint
}

// commandEnv pins DOCKER_CONFIG next to the compose file so the credentials the
// agent writes are the ones the compose run reads, regardless of HOME.
func (a *Agent) commandEnv() []string {
	dir := filepath.Join(a.cfg.WorkDir, ".docker")
	_ = os.MkdirAll(dir, 0o700)
	env := append(os.Environ(), "DOCKER_CONFIG="+dir)
	a.mu.RLock()
	proxy := a.desired
	a.mu.RUnlock()
	if proxy != nil && proxy.Proxy != nil && proxy.Proxy.HTTP != "" {
		noProxy := proxy.Proxy.NoProxy
		if noProxy == "" {
			noProxy = "localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8,172.16.0.0/12"
		}
		env = append(env,
			"HTTP_PROXY="+proxy.Proxy.HTTP, "HTTPS_PROXY="+proxy.Proxy.HTTP,
			"http_proxy="+proxy.Proxy.HTTP, "https_proxy="+proxy.Proxy.HTTP,
			"NO_PROXY="+noProxy, "no_proxy="+noProxy)
	}
	return env
}

// Containers returns `docker compose ps` output for the status page.
func (a *Agent) Containers(ctx context.Context) string {
	out, err := a.compose(ctx, "ps")
	if err != nil {
		return trim(out) + "\n" + err.Error()
	}
	return trim(out)
}

func (a *Agent) fetch(ctx context.Context) (*DesiredState, error) {
	url := fmt.Sprintf("%s/api/v1/agents/%s/desired", a.cfg.Server, a.cfg.AgentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Agent-Token", a.cfg.Token)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("desired: HTTP %d: %s", resp.StatusCode, trim(string(body)))
	}
	var envelope struct {
		Data DesiredState `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("desired: %w", err)
	}
	return &envelope.Data, nil
}

func (a *Agent) report(ctx context.Context, revision int, phase, message string) error {
	payload, _ := json.Marshal(map[string]any{
		"revision": revision, "phase": phase, "message": message, "ip": localIP(),
	})
	url := fmt.Sprintf("%s/api/v1/agents/%s/status", a.cfg.Server, a.cfg.AgentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Token", a.cfg.Token)
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("status: HTTP %d: %s", resp.StatusCode, trim(string(body)))
	}
	return nil
}

func (a *Agent) setPhase(phase, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Phase = phase
	a.status.Message = message
	a.status.UpdatedAt = time.Now()
}

func (a *Agent) markApplied(revision int, phase, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Applied = revision
	a.status.Phase = phase
	a.status.Message = message
	a.status.Revision = revision
	a.status.UpdatedAt = time.Now()
	if a.desired != nil {
		a.status.Ref = a.desired.Ref
	}
}

func (a *Agent) setFingerprint(value string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.appliedFingerprint = value
}

func (a *Agent) setServer(ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Server = ok
}

// localIP returns the VM's primary IPv4 address. The control plane keeps this
// instead of the address it saw when the lease was first handed out: rebuilding
// the machine identity moves the VM to a new lease.
func localIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return ""
}

func trim(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 4000 {
		value = value[len(value)-4000:]
	}
	return value
}
