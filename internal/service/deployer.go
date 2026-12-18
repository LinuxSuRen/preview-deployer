package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/provider"
)

// PREvent is the subset of a GitHub pull_request event we act on.
type PREvent struct {
	Action  string
	Number  int
	HeadSHA string
	HeadRef string
	// HeadRepo is set for pull requests from a fork, so the compose file is
	// read from the repository that actually holds the commit.
	HeadRepo string
	// Branch is set for branch based environments; Number stays 0 for them.
	Branch string
	// Tag is set for tag based environments (the newest release). Number and
	// Branch stay empty for them.
	Tag string
	// Force rebuilds even when the environment already runs this commit, which
	// is what a manual "redeploy" does.
	Force bool
	// Rebuild asks for a clean machine even when the agent could converge in
	// place (used by the "重建虚拟机" action).
	Rebuild      bool
	RepoFullName string
}

// RefKey identifies the environment an event targets: "pr:<n>" or
// "branch:<name>". It is the uniqueness key of active environments.
func (ev PREvent) RefKey() string {
	if ev.Tag != "" {
		return "tag:" + ev.Tag
	}
	if ev.Branch != "" {
		return "branch:" + ev.Branch
	}
	return fmt.Sprintf("pr:%d", ev.Number)
}

// Source reports whether the event belongs to a pull request or a branch.
func (ev PREvent) Source() string {
	if ev.Tag != "" {
		return model.SourceTag
	}
	if ev.Branch != "" {
		return model.SourceBranch
	}
	return model.SourcePR
}

// EventForDeployment rebuilds the event that identifies an existing environment.
// Tag and branch environments are not addressed by PR number, so the record (not
// the request) must decide how the ref key is formed.
func EventForDeployment(dep *model.Deployment) PREvent {
	ev := PREvent{
		Number: dep.PRNumber, Branch: dep.Branch,
		HeadRef: dep.HeadRef, HeadSHA: dep.HeadSHA, HeadRepo: dep.HeadRepo,
	}
	switch dep.Source {
	case model.SourceTag:
		ev.Tag, ev.Branch = dep.HeadRef, ""
	case model.SourceBranch:
		ev.Branch = dep.Branch
	}
	return ev
}

// vmNameFor builds the libvirt domain name of an environment.
func vmNameFor(project *model.Project, ev PREvent) string {
	base := SanitizeName(project.RepoFullName)
	if ev.Tag != "" {
		return fmt.Sprintf("%s-tag-%s", base, SanitizeName(ev.Tag))
	}
	if ev.Branch != "" {
		return fmt.Sprintf("%s-branch-%s", base, SanitizeName(ev.Branch))
	}
	return fmt.Sprintf("%s-pr-%d", base, ev.Number)
}

// Deployer provisions one VM per pull request and deploys the PR image on it.
type Deployer struct {
	DB     *gorm.DB
	Cfg    *config.Config
	GitHub *GitHub
	Events *Events

	locks sync.Map // key: projectID:prNumber -> *sync.Mutex
}

// NewDeployer builds the orchestrator.
func NewDeployer(db *gorm.DB, cfg *config.Config, gh *GitHub, events *Events) *Deployer {
	return &Deployer{DB: db, Cfg: cfg, GitHub: gh, Events: events}
}

func (d *Deployer) lock(projectID uint, pr int) *sync.Mutex {
	key := fmt.Sprintf("%d:%d", projectID, pr)
	actual, _ := d.locks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// Handle PR lifecycle. It is safe to call concurrently for different PRs.
func (d *Deployer) Apply(ctx context.Context, project *model.Project, ev PREvent) {
	mu := d.lock(project.ID, ev.Number)
	mu.Lock()
	defer mu.Unlock()

	var target model.Target
	if err := d.DB.First(&target, project.TargetID).Error; err != nil {
		logger.Error("project target missing", "project", project.ID, "err", err)
		return
	}
	prov, err := providerFor(target, d.Cfg.SSHKeyPath)
	if err != nil {
		logger.Error("build provider failed", "err", err)
		return
	}

	dep := d.activeDeploymentByRef(project.ID, ev.RefKey())
	if !ev.Force && dep != nil && dep.HeadSHA == ev.HeadSHA && dep.Status == model.StatusHealthy {
		logger.Info("deployment already up to date", "project", project.ID, "pr", ev.Number)
		return
	}
	if dep == nil {
		dep = &model.Deployment{ProjectID: project.ID}
	}
	// Agent mode applies in place: the VM already runs the agent, so a new commit
	// or a manual redeploy only needs a new revision, not a new machine.
	if shouldReapplyInPlace(project, dep, ev.Rebuild) {
		d.ReapplyInPlace(project, dep, ev)
		return
	}

	dep.PRNumber = ev.Number
	dep.Source = ev.Source()
	dep.Branch = ev.Branch
	dep.RefKey = ev.RefKey()
	// A synchronize event reuses the PR slot: drop the previous VM first so
	// virt-install does not collide with an existing domain.
	if dep.VMName != "" {
		_ = prov.Destroy(ctx, dep.VMName)
		RemoveVMKey(dep.SSHKeyPath)
		dep.SSHKeyPath = ""
		// The old IP is meaningless once its VM is gone; keeping it only makes
		// the API report a dead address while the new VM is still booting.
		dep.VMIP = ""
	}
	dep.HeadSHA = ev.HeadSHA
	dep.HeadRef = ev.HeadRef
	dep.HeadRepo = ev.HeadRepo
	dep.Status = model.StatusProvisioning
	dep.VMStatus = model.VMStatusCreating
	dep.AppStatus = model.AppStatusPending
	dep.Error = ""
	if err := d.DB.Save(dep).Error; err != nil {
		logger.Error("save deployment failed", "err", err)
		return
	}

	vmName := vmNameFor(project, ev)
	dep.VMName = vmName
	d.DB.Save(dep)
	d.Events.Emit(EventDeployStarted, &project.ID, &dep.ID, "开始创建预览环境", nil)

	deployCtx, cancel := context.WithTimeout(ctx, d.Cfg.DeployTimeout)
	defer cancel()

	// Every environment gets its own keypair, so a leaked key cannot reach
	// another PR's VM. It is removed together with the VM.
	keyPath, pubKey, err := GenerateVMKey(d.Cfg.DataDir, vmName)
	if err != nil {
		d.failDeploy(project, dep, nil, fmt.Errorf("generate vm key: %w", err))
		return
	}
	dep.SSHKeyPath = keyPath
	d.DB.Save(dep)

	var install *agentInstall
	if project.DeployMode == model.DeployModeAgent {
		if d.Cfg.AgentServerURL == "" {
			d.failDeploy(project, dep, nil, errors.New("未配置 AGENT_SERVER_URL，无法使用 agent 部署模式"))
			return
		}
		token, err := GenerateAgentToken()
		if err != nil {
			d.failDeploy(project, dep, nil, fmt.Errorf("generate agent token: %w", err))
			return
		}
		d.PublishDesired(dep, token)
		install = &agentInstall{ServerURL: d.Cfg.AgentServerURL, Token: token, VMName: vmName}
	}

	// A shared pull-through cache on this host keeps every VM from downloading the
	// same layers. If it cannot be started we deploy without it instead of
	// pointing the VM's docker daemon at a dead mirror.
	mirror := ""
	if ImageCacheEnabled(d.DB) {
		if err := d.EnsureImageCache(deployCtx); err != nil {
			logger.Warn("image cache unavailable, deploying without it", "err", err)
		} else {
			mirror = d.ImageCacheMirror()
		}
	}

	userData, metaData, err := d.cloudInit(vmName, pubKey, install, project, mirror)
	if err != nil {
		d.failDeploy(project, dep, nil, fmt.Errorf("build cloud-init: %w", err))
		return
	}

	// Warm the compose directory cache before the agent can ask for it.
	go d.warmSource(project, dep)
	vm, err := prov.Create(deployCtx, provider.VMSpec{
		Name: vmName, CPU: project.CPU, MemoryMB: project.MemoryMB, DiskGB: project.DiskGB,
		BaseImage: target.BaseImage, Network: target.Network, WorkDir: target.WorkDir,
		UserData: userData, MetaData: metaData, SSHUser: "preview", SSHKeyPath: keyPath,
		SkipSSHWait: project.DeployMode == model.DeployModeAgent,
	})
	if err != nil {
		d.failDeploy(project, dep, prov, fmt.Errorf("create VM: %w", err))
		return
	}
	dep.VMIP = vm.IP
	// A new machine invalidates URLs derived from the previous address. The app
	// address is only produced once the environment is actually ready (see
	// markHealthy): a link that does not serve 200 is a trap for reviewers.
	dep.HealthURL = ""
	dep.AppURL = ""
	dep.VMStatus = model.VMStatusRunning
	dep.Status = model.StatusDeploying
	d.DB.Save(dep)
	d.Events.Emit(EventVMCreated, &project.ID, &dep.ID, "预览虚拟机已创建",
		map[string]any{"vm": vm.Name, "ip": vm.IP})

	dep.ImageRef = d.imageTagFor(project, dep)
	d.DB.Save(dep)

	// Agent mode hands the work to the in-VM agent: it polls for the desired
	// state and reports back, so the control plane never reaches into the VM.
	if project.DeployMode == model.DeployModeAgent {
		dep.Status = model.StatusDeploying
		dep.AgentPhase = "published"
		d.DB.Save(dep)
		d.Events.Emit(EventDeployStarted, &project.ID, &dep.ID, "已下发期望状态，等待 agent 应用",
			map[string]any{"revision": dep.AgentRevision})
		go d.watchAgent(project, dep.ID, dep.AgentRevision)
		return
	}

	if err := d.deployCompose(deployCtx, prov, project, dep); err != nil {
		d.failDeploy(project, dep, prov, err)
		return
	}
	if err := d.waitHealthy(deployCtx, prov, project, dep); err != nil {
		d.failDeploy(project, dep, prov, err)
		return
	}

	dep.Status = model.StatusHealthy
	dep.VMStatus = model.VMStatusRunning
	dep.AppStatus = model.AppStatusHealthy
	d.DB.Save(dep)
	d.Events.Emit(EventDeployOK, &project.ID, &dep.ID, "预览环境部署成功",
		map[string]any{"vm": dep.VMName, "ip": dep.VMIP, "image": dep.ImageRef, "health": dep.HealthURL})
	d.comment(project, dep, readyCommentBody(dep))
}

// Destroy tears down the preview environment of a closed PR. reason explains why
// it is recycled and is echoed in the PR comment, so a reviewer is not left
// wondering why the environment disappeared.
func (d *Deployer) Destroy(ctx context.Context, project *model.Project, ev PREvent, reason string) {
	mu := d.lock(project.ID, ev.Number)
	mu.Lock()
	defer mu.Unlock()

	dep := d.activeDeploymentByRef(project.ID, ev.RefKey())
	if dep == nil {
		return
	}
	var target model.Target
	if err := d.DB.First(&target, project.TargetID).Error; err != nil {
		d.fail(project, dep, nil, err)
		return
	}
	prov, err := providerFor(target, d.Cfg.SSHKeyPath)
	if err != nil {
		d.fail(project, dep, nil, err)
		return
	}
	dep.Status = model.StatusDestroying
	d.DB.Save(dep)

	if err := prov.Destroy(ctx, dep.VMName); err != nil {
		d.fail(project, dep, nil, fmt.Errorf("destroy VM: %w", err))
		return
	}
	RemoveVMKey(dep.SSHKeyPath)
	dep.SSHKeyPath = ""
	// A reclaimed environment has no address to offer any more.
	dep.HealthURL = ""
	dep.AppURL = ""
	now := time.Now()
	dep.Status = model.StatusDestroyed
	dep.VMStatus = model.VMStatusDestroyed
	dep.AppStatus = model.AppStatusRemoved
	dep.DestroyedAt = &now
	d.DB.Save(dep)
	d.Events.Emit(EventVMDestroyed, &project.ID, &dep.ID, "预览虚拟机已销毁", map[string]any{"vm": dep.VMName})
	d.Events.Emit(EventEnvDestroyed, &project.ID, &dep.ID, "预览环境已回收", nil)
	d.comment(project, dep, destroyedCommentBody(dep, reason))
}

func (d *Deployer) activeDeploymentByRef(projectID uint, refKey string) *model.Deployment {
	var dep model.Deployment
	err := d.DB.Where("project_id = ? AND ref_key = ? AND destroyed_at IS NULL", projectID, refKey).
		Order("id desc").First(&dep).Error
	if err != nil {
		return nil
	}
	return &dep
}

// imageTag renders the tag shared by every image of the project. A project may
// contain several images, so the deployer no longer names one image: the compose
// file references PREVIEW_TAG (or the other PREVIEW_* variables).
// imageTagFor derives the image tag from what the deployment record already
// holds. Re-applies and rebuilds carry no event, so the record is the reliable
// source (notably for tag environments, where the tag name is the image tag).
func (d *Deployer) imageTagFor(project *model.Project, dep *model.Deployment) string {
	ev := PREvent{Number: dep.PRNumber, Branch: dep.Branch, HeadRef: dep.HeadRef, HeadSHA: dep.HeadSHA}
	if dep.Source == model.SourceTag {
		ev.Tag = dep.HeadRef
	}
	return d.imageTag(project, ev)
}

func (d *Deployer) imageTag(project *model.Project, ev PREvent) string {
	tmpl := project.ImageTagTemplate
	if ev.Tag != "" {
		// A release is built by CI under its own name. A PR oriented template
		// cannot express that, so the tag name wins unless the template opts in
		// with {tag}.
		if !strings.Contains(tmpl, "{tag}") {
			tmpl = "{tag}"
		}
	} else if tmpl == "" {
		tmpl = "pr-{number}-{sha}"
	}
	tag := strings.NewReplacer(
		"{number}", strconv.Itoa(ev.Number),
		"{sha}", shortSHA(ev.HeadSHA),
		"{branch}", sanitizeImageTag(ev.Branch),
		"{tag}", sanitizeImageTag(ev.Tag),
		"{ref}", sanitizeImageTag(ev.HeadRef),
	).Replace(tmpl)
	return sanitizeImageTag(tag)
}

// composeEnv renders the variables handed to the compose file. The deployer only
// publishes facts about the build being previewed; which images exist and how
// they are named is up to the compose file.
func composeEnv(project *model.Project, dep *model.Deployment) []string {
	env := []string{
		"PREVIEW_TAG=" + dep.ImageRef,
		imageTagEnvName(project) + "=" + dep.ImageRef,
		"PREVIEW_SHA=" + dep.HeadSHA,
		"PREVIEW_SHORT_SHA=" + shortSHA(dep.HeadSHA),
		"PREVIEW_REF=" + dep.HeadRef,
		"PREVIEW_BRANCH=" + dep.Branch,
		"PREVIEW_PR=" + strconv.Itoa(dep.PRNumber),
	}
	if project.RegistryHost != "" {
		env = append(env, "PREVIEW_REGISTRY="+project.RegistryHost)
	}
	return env
}

// deliverSource copies the compose file's directory (sub directories included)
// into the VM, so relative bind mounts and build contexts resolve there.
func (d *Deployer) deliverSource(conn provider.SSHConn, project *model.Project, dep *model.Deployment) error {
	raw, err := d.sourceArchive(project, dep)
	if err != nil {
		return fmt.Errorf("投递源码目录: %w", err)
	}
	if len(raw) == 0 {
		return nil
	}
	cmd := "cd /opt/preview && base64 -d > source.tar.gz && tar -xzf source.tar.gz && rm -f source.tar.gz"
	if _, err := conn.RunInput(cmd, base64.StdEncoding.EncodeToString(raw)); err != nil {
		return fmt.Errorf("解压源码目录: %w", err)
	}
	return nil
}

// sourceArchive renders the archive of the compose file's directory for a
// deployment. An empty result means the directory has nothing to deliver.
func (d *Deployer) sourceArchive(project *model.Project, dep *model.Deployment) ([]byte, error) {
	repo := composeRepo(project, dep)
	ref := dep.HeadSHA
	if ref == "" {
		ref = dep.HeadRef
	}
	if repo == "" || ref == "" {
		return nil, nil
	}
	return d.GitHub.sourceArchive(repo, ref, composeDir(project))
}

// imageTagEnvName is the compose variable that receives the rendered tag. Projects
// can pick their own name (for example IMAGE_TAG) and it defaults to IMAGE_TAG.
func imageTagEnvName(project *model.Project) string {
	name := strings.TrimSpace(project.ImageTagEnv)
	if name == "" {
		name = "IMAGE_TAG"
	}
	return name
}

// registryLogin signs the VM in to the project registry, if credentials are
// configured. The password is passed on stdin so it never appears in a process
// list or the compose file.
func (d *Deployer) registryLogin(project *model.Project, conn provider.SSHConn) error {
	if project.RegistryHost == "" || project.RegistryUser == "" || project.RegistryPassword == "" {
		return nil
	}
	password, err := OpenSecret(d.Cfg.JWTSecret, project.RegistryPassword)
	if err != nil {
		return fmt.Errorf("解密镜像仓库凭据失败: %w", err)
	}
	cmd := proxyEnvPrefix(project) + fmt.Sprintf("docker login %s --username %s --password-stdin",
		shellQuote(project.RegistryHost), shellQuote(project.RegistryUser))
	if out, err := conn.RunInput(cmd, password+"\n"); err != nil {
		return fmt.Errorf("docker login %s: %w: %s", project.RegistryHost, err, strings.TrimSpace(out))
	}
	return nil
}

// shellQuote wraps a value in single quotes for safe use on a remote shell.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

// sanitizeImageTag makes a value usable as a Docker tag: lowercase, only
// [a-z0-9._-], no leading/trailing separator, at most 128 characters. Branch
// names contain slashes, so "{branch}" must be cleaned before it reaches a tag.
func sanitizeImageTag(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-._")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	if len(out) > 128 {
		out = strings.Trim(out[:128], "-._")
	}
	return out
}

// cloudInit renders the user-data of one preview VM. pubKey is the public half
// of that environment's own keypair. agent is non-nil when the project deploys
// through the in-VM agent, which then also pulls its binary from the control
// plane and runs as a systemd unit.
func (d *Deployer) cloudInit(vmName, pubKey string, agent *agentInstall, project *model.Project, imageMirror string) (string, string, error) {
	userData := fmt.Sprintf(`#cloud-config
hostname: %s
users:
  - name: preview
    groups: [sudo, docker]
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    shell: /bin/bash
    ssh_authorized_keys:
      - %s
ssh_pwauth: false
write_files:
  # A base image may carry authorized_keys baked in at build time. Replacing the
  # file keeps this environment's key the only way in; this runs after the users
  # module, so it overwrites whatever cloud-init just appended.
  - path: /home/preview/.ssh/authorized_keys
    owner: preview:preview
    permissions: '0600'
    content: |
      %s
%s%s%s
bootcmd:
  # A cloned image carries the machine-id of the image it was built from, so
  # every clone presents the same DHCP DUID and they fight over one lease.
  # Rebuild the identity exactly once per instance.
  - |
    if [ ! -f /etc/preview-deployer-identity ]; then
      rm -f /etc/machine-id /var/lib/dbus/machine-id /var/lib/systemd/network/duid
      systemd-machine-id-setup
      touch /etc/preview-deployer-identity
      systemctl restart systemd-networkd || true
    fi
%s
packages:
  - docker.io
  - docker-compose-v2
runcmd:
  - systemctl enable --now docker
%s%s%s
`, vmName, pubKey, pubKey, agent.writeFiles(), proxyCloudInit(project), imageCacheCloudInit(imageMirror),
		aptMirrorBlock(d.Cfg.APTMirror), agent.runCmd(), proxyCloudCommands(project), imageCacheCloudCommands(imageMirror))
	metaData := fmt.Sprintf("instance-id: %s\nlocal-hostname: %s\n", vmName, vmName)
	return userData, metaData, nil
}

// proxyEnabled reports whether a project configured an egress proxy.
func proxyEnabled(project *model.Project) bool {
	return project != nil && strings.TrimSpace(project.HTTPProxy) != ""
}

// proxyCloudInit renders the files that put the proxy into the VM: login shells,
// apt and the docker daemon (which is what actually pulls images).
func proxyCloudInit(project *model.Project) string {
	if !proxyEnabled(project) {
		return ""
	}
	proxy := strings.TrimSpace(project.HTTPProxy)
	noProxy := strings.TrimSpace(project.NoProxy)
	if noProxy == "" {
		noProxy = "localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8,172.16.0.0/12"
	}
	return fmt.Sprintf(`  - path: /etc/profile.d/99-preview-proxy.sh
    owner: root:root
    permissions: '0644'
    content: |
      export HTTP_PROXY=%[1]s
      export HTTPS_PROXY=%[1]s
      export http_proxy=%[1]s
      export https_proxy=%[1]s
      export NO_PROXY=%[2]s
  - path: /etc/systemd/system/docker.service.d/http-proxy.conf
    owner: root:root
    permissions: '0644'
    content: |
      [Service]
      Environment="HTTP_PROXY=%[1]s"
      Environment="HTTPS_PROXY=%[1]s"
      Environment="NO_PROXY=%[2]s"
  - path: /etc/apt/apt.conf.d/99preview-proxy
    owner: root:root
    permissions: '0644'
    content: |
      Acquire::http::Proxy "%[1]s";
      Acquire::https::Proxy "%[1]s";
`, proxy, noProxy)
}

// proxyCloudCommands reloads systemd and restarts docker so the drop-in applies.
func proxyCloudCommands(project *model.Project) string {
	if !proxyEnabled(project) {
		return ""
	}
	return "  - systemctl daemon-reload\n  - systemctl restart docker || true\n"
}

// proxyEnvPrefix renders shell assignments for commands run over SSH: the docker
// CLI (login, compose) needs the proxy in its own environment as well.
func proxyEnvPrefix(project *model.Project) string {
	if !proxyEnabled(project) {
		return ""
	}
	proxy := shellQuote(strings.TrimSpace(project.HTTPProxy))
	noProxy := shellQuote(strings.TrimSpace(project.NoProxy))
	if strings.TrimSpace(project.NoProxy) == "" {
		noProxy = shellQuote("localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8,172.16.0.0/12")
	}
	return fmt.Sprintf("HTTP_PROXY=%[1]s HTTPS_PROXY=%[1]s http_proxy=%[1]s https_proxy=%[1]s NO_PROXY=%[2]s ",
		proxy, noProxy)
}

// aptMirrorBlock renders the cloud-init apt override. Empty input keeps the
// image's own mirror, so this stays a no-op unless explicitly configured.
func aptMirrorBlock(mirror string) string {
	if mirror == "" {
		return ""
	}
	return fmt.Sprintf("apt:\n  primary:\n    - arches: [default]\n      uri: %s\n", mirror)
}

// composePath returns the compose file path of a project.
func composePath(project *model.Project) string {
	if project.ComposeFile != "" {
		return project.ComposeFile
	}
	return "docker-compose.yml"
}

// composeRepo returns the repository that holds the PR commit: the fork for a
// cross-repository pull request, the project repository otherwise.
func composeRepo(project *model.Project, dep *model.Deployment) string {
	if dep.HeadRepo != "" {
		return dep.HeadRepo
	}
	return project.RepoFullName
}

// composeFile fetches the compose file of a deployment.
//
// A fork PR is read from the fork: its head commit does not exist in the base
// repository at all. When the API cannot resolve the commit (force push, or a
// head that was garbage collected) the branch name is used as a fallback, and
// the label returned tells the caller exactly which reference was used.
func (d *Deployer) composeFile(project *model.Project, dep *model.Deployment) ([]byte, string, error) {
	path := composePath(project)
	repo := composeRepo(project, dep)
	label := fmt.Sprintf("%s@%s(%s)", repo, orDash(dep.HeadRef), shortSHA(dep.HeadSHA))
	if dep.HeadSHA == "" {
		return nil, label, errors.New("缺少提交 SHA")
	}
	content, err := d.GitHub.RawFile(repo, path, dep.HeadSHA)
	if err == nil {
		return content, label, nil
	}
	if !IsMissingRef(err) && IsNotFound(err) && dep.HeadSHA != "" {
		// The ref exists but the configured file does not: naming the compose
		// files this ref does have saves a round trip of guessing.
		if candidates := d.GitHub.ComposeCandidates(repo, dep.HeadSHA); len(candidates) > 0 {
			return nil, label, fmt.Errorf("%w（该 ref 上的候选：%s）", err, strings.Join(candidates, ", "))
		}
		return nil, label, err
	}
	if dep.HeadRef == "" || !IsMissingRef(err) {
		return nil, label, err
	}
	logger.Warn("compose ref missing, retrying with the branch",
		"repo", repo, "ref", dep.HeadSHA, "branch", dep.HeadRef)
	alt, altErr := d.GitHub.RawFile(repo, path, dep.HeadRef)
	if altErr != nil {
		return nil, label, fmt.Errorf("%w（回退到分支 %s 也失败：%v）", err, dep.HeadRef, altErr)
	}
	return alt, fmt.Sprintf("%s@%s", repo, dep.HeadRef), nil
}

// applyURLs derives the operator facing URLs from the VM address. HealthURL is
// the probe the deployer uses; AppURL is what a reviewer opens and may sit on a
// different port (for example a web UI next to an API).
func applyURLs(project *model.Project, dep *model.Deployment) {
	if dep.VMIP == "" {
		return
	}
	port := project.PreviewPort
	if port == 0 {
		port = 8080
	}
	path := project.HealthPath
	if path == "" {
		path = "/healthz"
	}
	dep.HealthURL = fmt.Sprintf("http://%s:%d%s", dep.VMIP, port, path)

	appPort := project.AppPort
	if appPort == 0 {
		appPort = port
	}
	appPath := project.AppPath
	if appPath == "" {
		appPath = "/"
	}
	if !strings.HasPrefix(appPath, "/") {
		appPath = "/" + appPath
	}
	dep.AppURL = fmt.Sprintf("http://%s:%d%s", dep.VMIP, appPort, appPath)
}

// orDash renders an empty value as a dash for log and error messages.
func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func (d *Deployer) deployCompose(ctx context.Context, prov provider.Provider, project *model.Project, dep *model.Deployment) error {
	content, label, err := d.composeFile(project, dep)
	if err != nil {
		return fmt.Errorf("fetch %s @ %s: %w", composePath(project), label, err)
	}
	conn, err := prov.SSH(ctx, dep.VMName, dep.VMIP, "preview", dep.SSHKeyPath)
	if err != nil {
		return fmt.Errorf("ssh to VM: %w", err)
	}
	defer conn.Close()

	if err := ensureComposeDir(conn); err != nil {
		return err
	}
	if err := conn.WriteFile("/opt/preview/docker-compose.yml", string(content)); err != nil {
		return fmt.Errorf("upload compose file: %w", err)
	}
	// docker compose reads .env automatically; writing it keeps the values
	// visible to anyone debugging the VM.
	envFile := strings.Join(composeEnv(project, dep), "\n") + "\n"
	if err := conn.WriteFile("/opt/preview/.env", envFile); err != nil {
		return fmt.Errorf("upload compose env: %w", err)
	}
	// The same facts belong in a login shell too: someone debugging inside the VM
	// should see IMAGE_TAG / PREVIEW_* without hunting for the compose .env.
	if _, err := conn.RunInput("sudo tee /etc/profile.d/99-preview-env.sh >/dev/null", envFile); err != nil {
		logger.Warn("write profile env failed", "deployment", dep.ID, "err", err)
	}
	if err := d.deliverSource(conn, project, dep); err != nil {
		return err
	}
	if err := d.registryLogin(project, conn); err != nil {
		return err
	}
	// 让 root 也能用同一份凭据（例如在终端里 sudo docker pull），而不是只有 preview 用户有。
	if _, err := conn.Run("sudo install -D -m 0600 ~/.docker/config.json /root/.docker/config.json"); err != nil {
		logger.Warn("copy docker config for root failed", "deployment", dep.ID, "err", err)
	}
	ready, err := waitDocker(ctx, conn)
	if err != nil {
		return err
	}
	if !ready {
		return errors.New("docker 未在预期时间内就绪，请确认云镜像可安装 docker.io")
	}
	// Bound the remote command: a hung image pull must fail instead of blocking
	// the deployment forever.
	budget := int(d.Cfg.DeployTimeout.Seconds())
	if budget <= 0 {
		budget = 1200
	}
	cmd := fmt.Sprintf("%scd /opt/preview && timeout %d docker compose up -d --remove-orphans --force-recreate 2>&1",
		proxyEnvPrefix(project), budget)
	if out, err := conn.Run(cmd); err != nil {
		// Pull failures are the common case and compose reports them on stderr;
		// add a one line status summary so the deployment error is actionable.
		status, _ := conn.Run("cd /opt/preview && docker compose ps --format '{{.Service}} {{.State}} {{.Status}}' 2>&1 | head -5")
		return fmt.Errorf("docker compose up @ tag %s: %w: %s %s", dep.ImageRef, err,
			strings.TrimSpace(out), strings.TrimSpace(status))
	}
	return nil
}

// ensureComposeDir makes /opt/preview writable for the unprivileged preview
// user. /opt belongs to root, and the cloud-init user only gets passwordless
// sudo, so a plain `mkdir -p` would fail with "Permission denied".
func ensureComposeDir(conn provider.SSHConn) error {
	if _, err := conn.Run("mkdir -p /opt/preview"); err == nil {
		return nil
	}
	out, err := conn.Run("sudo -n install -d -o preview -g preview /opt/preview")
	if err != nil {
		return fmt.Errorf("prepare /opt/preview: %w: %s", err, out)
	}
	return nil
}

// dockerReadyTimeout bounds how long we wait for the preview VM to finish
// installing docker. A stock Ubuntu cloud image pulls docker.io + containerd
// through cloud-init/apt (~80 MB), which measured 5-10 minutes on a cold
// mirror and routinely blew the previous 3-minute budget.
const dockerReadyTimeout = 10 * time.Minute

func waitDocker(ctx context.Context, conn provider.SSHConn) (bool, error) {
	deadline := time.Now().Add(dockerReadyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		default:
		}
		if _, err := conn.Run("docker info >/dev/null 2>&1"); err == nil {
			return true, nil
		}
		time.Sleep(5 * time.Second)
	}
	return false, nil
}

func (d *Deployer) waitHealthy(ctx context.Context, prov provider.Provider, project *model.Project, dep *model.Deployment) error {
	conn, err := prov.SSH(ctx, dep.VMName, dep.VMIP, "preview", dep.SSHKeyPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	port := project.PreviewPort
	if port == 0 {
		port = 8080
	}
	path := project.HealthPath
	if path == "" {
		path = "/healthz"
	}
	// Only 200 means the application is really serving.
	cmd := fmt.Sprintf("curl -s -o /dev/null -m 5 -w '%%{http_code}' 'http://127.0.0.1:%d%s'", port, path)
	deadline := time.Now().Add(d.Cfg.HealthTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if out, err := conn.Run(cmd); err == nil && strings.TrimSpace(out) == "200" {
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("健康检查超时：%s", dep.HealthURL)
}

// failDeploy records a failed deployment and explains it on the pull request.
func (d *Deployer) failDeploy(project *model.Project, dep *model.Deployment, prov provider.Provider, err error) {
	d.fail(project, dep, prov, err)
	d.comment(project, dep, failedCommentBody(dep, dep.Error))
}

// fail records a failed deployment. When the operator enabled reclaim-on-failure
// the VM and its key are recycled here, otherwise they stay for debugging.
func (d *Deployer) fail(project *model.Project, dep *model.Deployment, prov provider.Provider, err error) {
	// A deployment that was already closed (rebuilt, destroyed, project removed)
	// must stay closed: a late failure from the old goroutine would otherwise
	// resurrect it.
	if dep.Status == model.StatusDestroyed || dep.DestroyedAt != nil {
		logger.Warn("ignoring failure of a closed deployment", "deployment", dep.ID, "err", err)
		return
	}
	if dep.VMIP != "" {
		dep.VMStatus = model.VMStatusRunning
	} else {
		dep.VMStatus = model.VMStatusFailed
	}
	dep.AppStatus = model.AppStatusFailed
	msg := err.Error()
	if prov != nil && dep.VMName != "" && ReclaimOnFailure(d.DB) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if derr := prov.Destroy(ctx, dep.VMName); derr != nil {
			logger.Warn("reclaim vm of failed deployment failed", "vm", dep.VMName, "err", derr)
			msg += "；回收虚拟机失败：" + derr.Error()
		} else {
			logger.Info("vm of failed deployment reclaimed", "vm", dep.VMName)
			RemoveVMKey(dep.SSHKeyPath)
			dep.VMIP = ""
			msg += "；已回收虚拟机与密钥"
		}
	}
	dep.Status = model.StatusFailed
	dep.Error = msg
	d.DB.Save(dep)
	logger.Error("deployment failed", "project", project.ID, "pr", dep.PRNumber, "err", msg)
	d.Events.Emit(EventDeployFailed, &project.ID, &dep.ID, "预览环境部署失败", map[string]any{"error": msg})
}

// comment posts body on the pull request of the deployment.
func (d *Deployer) comment(project *model.Project, dep *model.Deployment, body string) {
	if d.GitHub == nil || d.Cfg.GitHubToken == "" {
		return
	}
	// Branch environments have no pull request to comment on.
	if dep.PRNumber <= 0 {
		return
	}
	if err := d.GitHub.Comment(project.RepoFullName, dep.PRNumber, body); err != nil {
		logger.Warn("comment on PR failed", "err", err)
	}
}

// readyCommentBody renders the comment posted when an environment is ready.
func readyCommentBody(dep *model.Deployment) string {
	return fmt.Sprintf("✅ **预览环境已就绪**\n\n| 项目 | 值 |\n|---|---|\n| 镜像 Tag | `%s` |\n| 虚拟机 | `%s` |\n| 地址 | %s |\n| 提交 | `%s` |",
		dep.ImageRef, dep.VMName, dep.HealthURL, shortSHA(dep.HeadSHA))
}

// failedCommentBody renders the comment posted when a deployment fails. The
// reason is the point of this comment: without it a reviewer only learns that
// something broke and has to open the control plane to find out what.
func failedCommentBody(dep *model.Deployment, reason string) string {
	var b strings.Builder
	b.WriteString("❌ **预览环境部署失败**\n\n")
	b.WriteString("| 项目 | 值 |\n|---|---|\n")
	b.WriteString(fmt.Sprintf("| 提交 | `%s` |\n", shortSHA(dep.HeadSHA)))
	if dep.ImageRef != "" {
		b.WriteString(fmt.Sprintf("| 镜像 Tag | `%s` |\n", dep.ImageRef))
	}
	if dep.VMName != "" {
		b.WriteString(fmt.Sprintf("| 虚拟机 | `%s` |\n", dep.VMName))
	}
	if dep.HealthURL != "" {
		b.WriteString(fmt.Sprintf("| 地址 | %s |\n", dep.HealthURL))
	}
	b.WriteString("\n**失败原因**\n\n```\n")
	b.WriteString(truncate(strings.TrimSpace(reason), 1500))
	b.WriteString("\n```\n")
	b.WriteString("\n推送新提交到本 PR 会重新尝试部署。")
	return b.String()
}

// destroyedCommentBody renders the comment posted when an environment is
// recycled, including the reason so the disappearance is explained.
func destroyedCommentBody(dep *model.Deployment, reason string) string {
	if reason == "" {
		reason = "环境已回收"
	}
	return fmt.Sprintf("🧹 **预览环境已回收**\n\n虚拟机 `%s` 已销毁。\n\n**原因**：%s", dep.VMName, reason)
}

func providerFor(target model.Target, defaultKey string) (provider.Provider, error) {
	switch target.Kind {
	case "", "libvirt":
		return provider.NewLibvirt(target, defaultKey), nil
	default:
		return nil, fmt.Errorf("unsupported target kind %q", target.Kind)
	}
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// shellSession ties an interactive shell to the connection that carries it, so
// closing the shell also releases the jump connection.
type shellSession struct {
	provider.ShellConn
	conn provider.SSHConn
}

func (s *shellSession) Close() error {
	err := s.ShellConn.Close()
	_ = s.conn.Close()
	return err
}

// OpenShell starts an interactive shell inside the VM of a deployment, signing
// in with that environment's own key. It is the backend of the web terminal.
func (d *Deployer) OpenShell(ctx context.Context, project *model.Project, dep *model.Deployment,
	term string, rows, cols int) (provider.ShellConn, error) {
	if dep.SSHKeyPath == "" {
		return nil, errors.New("该环境没有可用的私钥")
	}
	var target model.Target
	if err := d.DB.First(&target, project.TargetID).Error; err != nil {
		return nil, fmt.Errorf("target missing: %w", err)
	}
	prov, err := providerFor(target, d.Cfg.SSHKeyPath)
	if err != nil {
		return nil, err
	}
	conn, err := prov.SSH(ctx, dep.VMName, dep.VMIP, "preview", dep.SSHKeyPath)
	if err != nil {
		return nil, fmt.Errorf("ssh to VM: %w", err)
	}
	shell, err := conn.Shell(term, rows, cols)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &shellSession{ShellConn: shell, conn: conn}, nil
}

// TerminalReady reports whether the shell of an environment can be opened. It
// follows the machine, not the application: as soon as the VM exists and has an
// address an operator may want to look inside, especially while a deployment is
// still running or stuck. Only environments without a machine are excluded.
func TerminalReady(dep *model.Deployment) bool {
	if dep == nil || dep.SSHKeyPath == "" || dep.VMIP == "" {
		return false
	}
	switch dep.Status {
	case model.StatusDestroying, model.StatusDestroyed:
		return false
	}
	if dep.VMStatus != "" && dep.VMStatus != model.VMStatusRunning {
		return false
	}
	return true
}

// imageCacheCloudInit renders the docker daemon configuration that sends pulls
// through the host's pull-through registry. An empty mirror renders nothing.
func imageCacheCloudInit(mirror string) string {
	if mirror == "" {
		return ""
	}
	host := strings.TrimPrefix(mirror, "http://")
	return fmt.Sprintf(`  - path: /etc/docker/daemon.json
    owner: root:root
    permissions: '0644'
    content: |
      {
        "registry-mirrors": ["%[1]s"],
        "insecure-registries": ["%[2]s"]
      }
`, mirror, host)
}

// imageCacheCloudCommands restarts docker so the mirror takes effect.
func imageCacheCloudCommands(mirror string) string {
	if mirror == "" {
		return ""
	}
	return "  - systemctl restart docker || true\n"
}
