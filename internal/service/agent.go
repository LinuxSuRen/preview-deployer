package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/provider"
)

// DesiredState is the state an in-VM agent converges to. The control plane never
// reaches into the VM when a project deploys this way: the agent polls, applies
// and reports back.
type DesiredState struct {
	Action   string            `json:"action"` // apply | remove
	Revision int               `json:"revision"`
	Compose  string            `json:"compose,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Port     int               `json:"port"`
	Health   string            `json:"health_path"`
	Registry *RegistryAuth     `json:"registry,omitempty"`
	Proxy    *ProxyConfig      `json:"proxy,omitempty"`
	// SourceURL points at the control plane endpoint that streams the compose
	// file's directory (configs, build contexts) for this deployment.
	SourceURL string `json:"source_url,omitempty"`
	Ref       string `json:"ref,omitempty"`
	// Fingerprint summarises everything the agent applies. The agent re-applies
	// when it changes, even if the revision did not (registry credentials are
	// project settings, not commits).
	Fingerprint string `json:"fingerprint,omitempty"`
}

// ProxyConfig is the egress proxy a project configured; the agent exports it for
// every docker command so pulls and builds go through it.
type ProxyConfig struct {
	HTTP    string `json:"http"`
	NoProxy string `json:"no_proxy,omitempty"`
}

// RegistryAuth lets the agent log in to a private registry before pulling.
type RegistryAuth struct {
	Host     string `json:"host"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// AgentReport is one status report from an in-VM agent.
type AgentReport struct {
	Revision int    `json:"revision"`
	Phase    string `json:"phase"` // applying | healthy | failed | removed
	Message  string `json:"message"`
	// IP is the address the VM currently holds. It is authoritative: rebuilding
	// the machine identity moves the VM to a new DHCP lease.
	IP string `json:"ip"`
}

// DesiredState renders what the agent of a deployment should converge to.
func (d *Deployer) DesiredState(project *model.Project, dep *model.Deployment) (*DesiredState, error) {
	if dep.Status == model.StatusDestroyed || dep.Status == model.StatusDestroying {
		return &DesiredState{Action: "remove", Revision: dep.AgentRevision}, nil
	}
	content, label, err := d.composeFile(project, dep)
	if err != nil {
		return nil, err
	}
	state := &DesiredState{
		Action:   "apply",
		Revision: dep.AgentRevision,
		Compose:  string(content),
		Env:      map[string]string{},
		Port:     project.PreviewPort,
		Health:   project.HealthPath,
		Ref:      label,
	}
	if state.Port == 0 {
		state.Port = 8080
	}
	if state.Health == "" {
		state.Health = "/healthz"
	}
	for _, kv := range composeEnv(project, dep) {
		if key, value, ok := strings.Cut(kv, "="); ok {
			state.Env[key] = value
		}
	}
	if project.DeployMode == model.DeployModeAgent && d.Cfg.AgentServerURL != "" && dep.VMName != "" {
		state.SourceURL = fmt.Sprintf("%s/api/v1/agents/%s/source", d.Cfg.AgentServerURL, dep.VMName)
	}
	if proxyEnabled(project) {
		state.Proxy = &ProxyConfig{HTTP: strings.TrimSpace(project.HTTPProxy), NoProxy: strings.TrimSpace(project.NoProxy)}
	}
	state.Fingerprint = desiredFingerprint(state)
	if project.RegistryHost != "" && project.RegistryUser != "" && project.RegistryPassword != "" {
		password, err := OpenSecret(d.Cfg.JWTSecret, project.RegistryPassword)
		if err != nil {
			return nil, fmt.Errorf("解密镜像仓库凭据失败: %w", err)
		}
		state.Registry = &RegistryAuth{Host: project.RegistryHost, User: project.RegistryUser, Password: password}
	}
	return state, nil
}

// desiredFingerprint hashes everything that affects the running workload so a
// change in project settings (registry credentials, compose path) is noticed by
// the agent even without a new commit.
func desiredFingerprint(state *DesiredState) string {
	keys := make([]string, 0, len(state.Env))
	for key := range state.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(state.Compose)
	for _, key := range keys {
		b.WriteString("\n")
		b.WriteString(key)
		b.WriteString("=")
		b.WriteString(state.Env[key])
	}
	if state.Proxy != nil {
		b.WriteString("\nproxy=")
		b.WriteString(state.Proxy.HTTP)
		b.WriteString("/")
		b.WriteString(state.Proxy.NoProxy)
	}
	if state.Registry != nil {
		b.WriteString("\nregistry=")
		b.WriteString(state.Registry.Host)
		b.WriteString("/")
		b.WriteString(state.Registry.User)
		b.WriteString("/")
		b.WriteString(state.Registry.Password)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// SourceArchive exposes the compose directory archive to the agent endpoint.
func (d *Deployer) SourceArchive(project *model.Project, dep *model.Deployment) ([]byte, error) {
	return d.sourceArchive(project, dep)
}

// warmSource fetches the compose directory ahead of time. The agent asks for it
// right after boot; without this the agent waits for the (slow) repository
// download and may time out before it starts.
func (d *Deployer) warmSource(project *model.Project, dep *model.Deployment) {
	raw, err := d.SourceArchive(project, dep)
	if err != nil {
		logger.Warn("warm source archive failed", "project", project.ID, "deployment", dep.ID, "err", err)
		return
	}
	if len(raw) > 0 {
		logger.Info("source archive warmed", "project", project.ID, "deployment", dep.ID, "bytes", len(raw))
	}
}

// Rebuild tears the machine down and starts a fresh deployment. It is available
// whenever the environment still owns a machine, including while a deployment is
// running or stuck: the old record is closed first so the new Apply starts from a
// clean slate instead of queueing behind the stuck one.
func (d *Deployer) Rebuild(ctx context.Context, project *model.Project, dep *model.Deployment, ev PREvent) {
	if prov, err := d.providerForProject(project); err == nil && dep.VMName != "" {
		if err := prov.Destroy(ctx, dep.VMName); err != nil {
			logger.Warn("rebuild: destroy VM failed", "vm", dep.VMName, "err", err)
		}
	} else if err != nil {
		logger.Warn("rebuild: provider unavailable", "project", project.ID, "err", err)
	}
	RemoveVMKey(dep.SSHKeyPath)
	now := time.Now()
	dep.Status = model.StatusDestroyed
	dep.VMStatus = model.VMStatusDestroyed
	dep.AppStatus = model.AppStatusRemoved
	dep.HealthURL = ""
	dep.AppURL = ""
	dep.DestroyedAt = &now
	dep.SSHKeyPath = ""
	dep.VMIP = ""
	dep.HealthURL = ""
	dep.AppURL = ""
	dep.AgentToken = ""
	d.DB.Save(dep)
	d.Events.Emit(EventRedeploy, &project.ID, &dep.ID, "重建虚拟机", map[string]any{"ref": dep.RefKey})

	ev.Force = true
	ev.Rebuild = true
	go d.Apply(context.Background(), project, ev)
}

// shouldReapplyInPlace reports whether an agent environment can take a new
// desired state without recreating the VM: the machine is up, it was provisioned
// with the agent, and the operator did not ask for a clean rebuild.
func shouldReapplyInPlace(project *model.Project, dep *model.Deployment, rebuild bool) bool {
	if rebuild || dep == nil || project.DeployMode != model.DeployModeAgent {
		return false
	}
	if dep.AgentToken == "" || dep.VMName == "" || dep.VMIP == "" {
		return false
	}
	return dep.Status != model.StatusDestroyed && dep.Status != model.StatusDestroying
}

// ReapplyInPlace hands a new desired state (new commit, or a manual redeploy) to
// the agent of an existing VM. Recreating the machine would only add boot time
// and lose whatever state the environment already has; the agent converges.
func (d *Deployer) ReapplyInPlace(project *model.Project, dep *model.Deployment, ev PREvent) {
	dep.PRNumber = ev.Number
	dep.Source = ev.Source()
	dep.Branch = ev.Branch
	dep.RefKey = ev.RefKey()
	dep.HeadSHA = ev.HeadSHA
	dep.HeadRef = ev.HeadRef
	dep.HeadRepo = ev.HeadRepo
	dep.ImageRef = d.imageTagFor(project, dep)
	dep.Error = ""
	dep.Status = model.StatusDeploying
	dep.VMStatus = model.VMStatusRunning
	dep.AppStatus = model.AppStatusPending
	dep.AgentPhase = "published"
	dep.AgentMessage = ""
	d.PublishDesired(dep, dep.AgentToken)
	d.DB.Save(dep)
	d.Events.Emit(EventRedeploy, &project.ID, &dep.ID, "复用虚拟机，重新下发应用",
		map[string]any{"revision": dep.AgentRevision, "ref": dep.RefKey, "sha": ev.HeadSHA})
	go d.watchAgent(project, dep.ID, dep.AgentRevision)
	logger.Info("agent reapply in place", "deployment", dep.ID, "revision", dep.AgentRevision)
}

// PublishDesired gives an agent deployed environment a fresh revision the agent
// will pick up on its next poll.
func (d *Deployer) PublishDesired(dep *model.Deployment, token string) {
	dep.AgentToken = token
	dep.AgentRevision++
	dep.AgentPhase = "pending"
	dep.AgentMessage = ""
	d.DB.Save(dep)
}

// ApplyAgentReport folds an agent status report into the deployment lifecycle.
// The agent owns the convergence; this only records the outcome and finishes the
// PR side effects (comment, events).
func (d *Deployer) ApplyAgentReport(project *model.Project, dep *model.Deployment, report AgentReport) {
	now := time.Now()
	dep.AgentSeenAt = &now
	dep.AgentApplied = report.Revision
	dep.AgentPhase = report.Phase
	dep.AgentMessage = truncate(report.Message, 500)
	if report.IP != "" && report.IP != dep.VMIP {
		logger.Info("agent reported its address", "deployment", dep.ID, "old", dep.VMIP, "new", report.IP)
		dep.VMIP = report.IP
		// A moved address invalidates the URLs derived from the old one.
		dep.HealthURL = ""
		dep.AppURL = ""
	}
	d.DB.Save(dep)

	switch report.Phase {
	case "applying":
		dep.AppStatus = model.AppStatusApplying
		if dep.VMIP != "" {
			dep.VMStatus = model.VMStatusRunning
		}
		if dep.Status != model.StatusDeploying {
			dep.Status = model.StatusDeploying
			d.DB.Save(dep)
			d.Events.Emit(EventDeployStarted, &project.ID, &dep.ID, "agent 正在应用期望状态",
				map[string]any{"revision": report.Revision})
		}
	case "healthy":
		dep.AppStatus = model.AppStatusHealthy
		if dep.VMIP != "" {
			dep.VMStatus = model.VMStatusRunning
		}
		if dep.Status != model.StatusHealthy {
			d.markHealthy(project, dep)
		}
	case "failed":
		dep.AppStatus = model.AppStatusFailed
		if dep.Status != model.StatusFailed {
			prov, _ := d.providerForProject(project)
			d.failDeploy(project, dep, prov, errors.New("agent 上报失败: "+report.Message))
		}
	}
}

// markHealthy finishes a successful deployment: it records the URL, emits the
// event and comments on the pull request.
func (d *Deployer) markHealthy(project *model.Project, dep *model.Deployment) {
	// Ready means "the machine is up and the service answers 200". Without an
	// address there is nothing to probe and nothing to link to.
	if dep.VMIP == "" {
		logger.Warn("not marking healthy without an address", "deployment", dep.ID)
		return
	}
	dep.VMStatus = model.VMStatusRunning
	if dep.HealthURL == "" || dep.AppURL == "" {
		applyURLs(project, dep)
	}
	dep.Status = model.StatusHealthy
	// One place decides "this environment works", so the per-application state
	// must agree with the overall one whichever path got here.
	dep.AppStatus = model.AppStatusHealthy
	if dep.VMIP != "" {
		dep.VMStatus = model.VMStatusRunning
	}
	dep.Error = ""
	d.DB.Save(dep)
	d.Events.Emit(EventDeployOK, &project.ID, &dep.ID, "预览环境部署成功",
		map[string]any{"vm": dep.VMName, "ip": dep.VMIP, "tag": dep.ImageRef, "health": dep.HealthURL, "mode": "agent"})
	d.comment(project, dep, readyCommentBody(dep))
}

// providerForProject builds the provider of a project, used where no Apply call
// frame is available (for example when an agent reports a failure).
func (d *Deployer) providerForProject(project *model.Project) (provider.Provider, error) {
	var target model.Target
	if err := d.DB.First(&target, project.TargetID).Error; err != nil {
		return nil, err
	}
	return providerFor(target, d.Cfg.SSHKeyPath)
}

// watchAgent fails a deployment whose agent never reports back.
func (d *Deployer) watchAgent(project *model.Project, depID uint, revision int) {
	deadline := time.Now().Add(d.Cfg.HealthTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(5 * time.Second)
		var dep model.Deployment
		if err := d.DB.First(&dep, depID).Error; err != nil {
			return
		}
		switch dep.Status {
		case model.StatusHealthy, model.StatusFailed, model.StatusDestroyed:
			return
		}
		if dep.AgentApplied >= revision && dep.AgentPhase == "failed" {
			return
		}
	}
	var dep model.Deployment
	if err := d.DB.First(&dep, depID).Error; err != nil || dep.Status != model.StatusDeploying {
		return
	}
	logger.Warn("agent did not report in time", "deployment", depID, "revision", revision)
	prov, _ := d.providerForProject(project)
	d.failDeploy(project, &dep, prov, errors.New("agent 未在预期时间内完成部署（检查虚拟机内 preview-agent 服务与网络）"))
}

// agentInstall is what cloud-init needs to install the agent in one VM.
type agentInstall struct {
	ServerURL string
	Token     string
	VMName    string
}

// writeFiles renders the extra write_files entries for the agent.
func (a *agentInstall) writeFiles() string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf(`  - path: /etc/preview-agent/env
    owner: root:root
    permissions: '0600'
    content: |
      PREVIEW_SERVER=%s
      PREVIEW_AGENT_ID=%s
      PREVIEW_AGENT_TOKEN=%s
      PREVIEW_WEB=:8099
  - path: /etc/systemd/system/preview-agent.service
    owner: root:root
    permissions: '0644'
    content: |
      [Unit]
      Description=Preview Deployer agent
      After=network-online.target docker.service
      Wants=network-online.target

      [Service]
      EnvironmentFile=/etc/preview-agent/env
      ExecStart=/usr/local/bin/preview-agent
      User=preview
      Restart=always
      RestartSec=5

      [Install]
      WantedBy=multi-user.target
`, a.ServerURL, a.VMName, a.Token)
}

// runCmd renders the extra runcmd entries for the agent. The binary comes from
// the control plane so the base image stays generic.
func (a *agentInstall) runCmd() string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf(`  - install -d -o preview -g preview /opt/preview
  - curl -fsSL -m 120 '%s/api/v1/agent/binary' -o /usr/local/bin/preview-agent && chmod 0755 /usr/local/bin/preview-agent
  - systemctl daemon-reload
  - systemctl enable --now preview-agent
`, a.ServerURL)
}

// CleanupProject recycles every environment of a project before the project row
// is removed. Without it the deployment rows would survive their project and the
// destroy endpoint could never resolve the target to delete the VM.
func (d *Deployer) CleanupProject(ctx context.Context, project *model.Project) {
	var deps []model.Deployment
	d.DB.Where("project_id = ? AND destroyed_at IS NULL", project.ID).Find(&deps)
	prov, provErr := d.providerForProject(project)
	for i := range deps {
		dep := &deps[i]
		if provErr != nil {
			logger.Warn("cleanup project: provider unavailable", "project", project.ID, "err", provErr)
		} else if dep.VMName != "" {
			if err := prov.Destroy(ctx, dep.VMName); err != nil {
				logger.Warn("cleanup project: destroy VM failed", "vm", dep.VMName, "err", err)
			}
		}
		RemoveVMKey(dep.SSHKeyPath)
		now := time.Now()
		dep.Status = model.StatusDestroyed
		dep.VMStatus = model.VMStatusDestroyed
		dep.AppStatus = model.AppStatusRemoved
		dep.DestroyedAt = &now
		dep.SSHKeyPath = ""
		dep.VMIP = ""
		dep.HealthURL = ""
		dep.AppURL = ""
		d.DB.Save(dep)
		d.Events.Emit(EventEnvDestroyed, &project.ID, &dep.ID, "项目删除，环境已回收",
			map[string]any{"vm": dep.VMName, "ref": dep.RefKey})
	}
}
