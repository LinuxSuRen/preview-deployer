package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// checkEvery is how often the poller looks at the configured interval. Reading
// one row every 15s is cheap and lets the UI change the interval without a
// restart.
const checkEvery = 15 * time.Second

// Poller reconciles registered projects against the open pull requests on
// GitHub. It exists because a deployment inside a LAN usually cannot receive
// GitHub webhooks: without it, a PR would never get a preview environment.
type Poller struct {
	DB       *gorm.DB
	Cfg      *config.Config
	GitHub   *GitHub
	Deployer *Deployer

	runMu    sync.Mutex // only one reconcile pass at a time
	statusMu sync.RWMutex
	lastRun  time.Time
	lastErr  string
	running  bool
}

// NewPoller builds a poller for the given dependencies.
func NewPoller(db *gorm.DB, cfg *config.Config, gh *GitHub, d *Deployer) *Poller {
	return &Poller{DB: db, Cfg: cfg, GitHub: gh, Deployer: d}
}

// PollerStatus is what the UI shows to make polling observable.
type PollerStatus struct {
	// Interval is the effective interval, "" or "0s" when disabled.
	Interval string `json:"poll_interval"`
	Enabled  bool   `json:"poll_enabled"`
	Running  bool   `json:"poll_running"`
	// LastRun is when the last pass started, nil when it never ran.
	LastRun   *time.Time `json:"poll_last_run"`
	LastError string     `json:"poll_last_error"`
}

// Interval reports the effective interval (zero when polling is disabled).
func (p *Poller) Interval() time.Duration {
	return pollInterval(p.DB, p.Cfg.PollInterval)
}

// Status snapshots the poller so the UI can explain why nothing happened.
func (p *Poller) Status() PollerStatus {
	d := p.Interval()
	p.statusMu.RLock()
	defer p.statusMu.RUnlock()
	st := PollerStatus{
		Interval:  d.String(),
		Enabled:   d > 0,
		Running:   p.running,
		LastError: p.lastErr,
	}
	if !p.lastRun.IsZero() {
		last := p.lastRun
		st.LastRun = &last
	}
	return st
}

// Start runs the reconcile loop until ctx is cancelled.
func (p *Poller) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(checkEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.runIfDue(ctx)
			}
		}
	}()
}

// runIfDue starts a pass when one is enabled and the interval has elapsed.
func (p *Poller) runIfDue(ctx context.Context) {
	interval := p.Interval()
	if interval <= 0 {
		return
	}
	p.statusMu.RLock()
	last := p.lastRun
	p.statusMu.RUnlock()
	if !last.IsZero() && time.Since(last) < interval {
		return
	}
	_ = p.RunOnce(ctx)
}

// RunOnce performs one reconcile pass over every enabled project. Passes never
// overlap: if one is already running this is a no-op.
// recheckUnhealthy probes environments that are not healthy yet but still have a
// machine. Health is a property of the running service: if it answers 200 now, the
// deployment is successful even if an earlier attempt timed out.
func (p *Poller) recheckUnhealthy(ctx context.Context) {
	// A ready environment is the only one with an address to offer.
	p.DB.Model(&model.Deployment{}).
		Where("destroyed_at IS NULL AND status <> ? AND (app_url <> '' OR health_url <> '')", model.StatusHealthy).
		Updates(map[string]any{"app_url": "", "health_url": ""})

	// Keep the two status fields consistent for rows written by older versions
	// (and by any path that updated one without the other).
	p.DB.Model(&model.Deployment{}).
		Where("destroyed_at IS NULL AND status = ? AND app_status <> ?", model.StatusHealthy, model.AppStatusHealthy).
		Updates(map[string]any{"app_status": model.AppStatusHealthy, "vm_status": model.VMStatusRunning})

	var deps []model.Deployment
	if err := p.DB.Where("destroyed_at IS NULL AND vm_ip <> '' AND status IN ?",
		[]string{model.StatusDeploying, model.StatusFailed}).
		Order("id desc").Limit(20).Find(&deps).Error; err != nil {
		logger.Warn("health recheck: list deployments failed", "err", err)
		return
	}
	for i := range deps {
		if ctx.Err() != nil {
			return
		}
		dep := &deps[i]
		var project model.Project
		if err := p.DB.First(&project, dep.ProjectID).Error; err != nil {
			continue
		}
		code, err := ProbeHealth(ctx, HealthURLOf(&project, dep))
		if err != nil {
			continue
		}
		if code != http.StatusOK {
			continue
		}
		logger.Info("health recheck: service answers 200, marking healthy",
			"deployment", dep.ID, "url", dep.HealthURL, "previous", dep.Status)
		dep.VMStatus = model.VMStatusRunning
		p.Deployer.markHealthy(&project, dep)
	}
}

func (p *Poller) RunOnce(ctx context.Context) error {
	if !p.runMu.TryLock() {
		return nil
	}
	defer p.runMu.Unlock()

	p.statusMu.Lock()
	p.running = true
	p.statusMu.Unlock()
	defer func() {
		p.statusMu.Lock()
		p.running = false
		p.statusMu.Unlock()
	}()

	// Recover deployments left in flight by a control plane restart before
	// deciding anything else: they would otherwise be skipped as "in flight"
	// forever and the environment would never settle.
	p.recoverStale(ctx)
	// Environments are judged by their service, not by how they got there: a slow
	// pull, a retry or a manual fix that finally answers 200 is a success.
	p.recheckUnhealthy(ctx)

	var projects []model.Project
	if err := p.DB.Where("enabled = ?", true).Find(&projects).Error; err != nil {
		p.finish(err)
		return err
	}
	var firstErr error
	for i := range projects {
		if ctx.Err() != nil {
			break
		}
		if err := p.reconcileProject(ctx, &projects[i]); err != nil {
			logger.Warn("poll reconcile failed", "repo", projects[i].RepoFullName, "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	p.finish(firstErr)
	return firstErr
}

func (p *Poller) finish(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	p.statusMu.Lock()
	p.lastRun = time.Now()
	p.lastErr = msg
	p.statusMu.Unlock()
}

// deployModeMatches reports whether a deployment was provisioned for the
// project's current deploy mode. A compose environment has no agent token; an
// agent environment always has one.
func deployModeMatches(project *model.Project, dep *model.Deployment) bool {
	if dep == nil {
		return true
	}
	if project.DeployMode == model.DeployModeAgent {
		return dep.AgentToken != ""
	}
	return dep.AgentToken == ""
}

// recoverStale fails deployments that have been in an in-flight state far longer
// than a deploy can legitimately take. They are usually the remains of a control
// plane restart in the middle of provisioning.
func (p *Poller) recoverStale(ctx context.Context) {
	cutoff := time.Now().Add(-(p.Deployer.Cfg.DeployTimeout + 5*time.Minute))
	var stale []model.Deployment
	p.DB.Where("destroyed_at IS NULL AND status IN ?",
		[]string{model.StatusProvisioning, model.StatusDeploying}).Find(&stale)
	for i := range stale {
		dep := &stale[i]
		if dep.UpdatedAt.After(cutoff) {
			continue
		}
		var project model.Project
		if err := p.DB.First(&project, dep.ProjectID).Error; err != nil {
			continue
		}
		logger.Warn("recovering stale deployment", "deployment", dep.ID,
			"status", dep.Status, "updated", dep.UpdatedAt.Format(time.RFC3339))
		prov, _ := p.Deployer.providerForProject(&project)
		p.Deployer.fail(&project, dep, prov,
			errors.New("部署中断（控制面重启或超时未完成），请重新部署"))
	}
}

// reconcileProject brings one project in line with its open pull requests and
// its watched branches.
// reconcileLatestTag keeps a single environment on the project's newest tag.
// Turning the switch off (or the tag disappearing) reclaims that environment.
func (p *Poller) reconcileLatestTag(ctx context.Context, project *model.Project) {
	var existing []model.Deployment
	p.DB.Where("project_id = ? AND source = ? AND destroyed_at IS NULL", project.ID, model.SourceTag).Find(&existing)
	if !project.DeployLatestTag {
		for i := range existing {
			if isInFlight(existing[i].Status) {
				continue
			}
			logger.Info("poll: reclaiming tag environment, deployment disabled",
				"repo", project.RepoFullName, "tag", existing[i].HeadRef)
			ev := PREvent{Action: "poll", Tag: existing[i].HeadRef, HeadRef: existing[i].HeadRef,
				RepoFullName: project.RepoFullName}
			p.Deployer.Destroy(ctx, project, ev, "项目已关闭最新 tag 部署")
		}
		return
	}
	name, sha, err := p.GitHub.LatestTag(project.RepoFullName)
	if err != nil {
		logger.Warn("poll latest tag failed", "repo", project.RepoFullName, "err", err)
		return
	}
	if name == "" {
		logger.Info("poll: repository has no tags", "repo", project.RepoFullName)
		return
	}
	ev := PREvent{Action: "poll", Tag: name, HeadRef: name, HeadSHA: sha, RepoFullName: project.RepoFullName}
	// Only one release environment per project: an older tag is replaced.
	for i := range existing {
		dep := &existing[i]
		if dep.HeadRef == name || isInFlight(dep.Status) {
			continue
		}
		logger.Info("poll: replacing tag environment", "repo", project.RepoFullName,
			"old", dep.HeadRef, "new", name)
		old := PREvent{Action: "poll", Tag: dep.HeadRef, HeadRef: dep.HeadRef, RepoFullName: project.RepoFullName}
		p.Deployer.Destroy(ctx, project, old, "有更新的 tag")
	}
	dep := activeDeploymentByRef(p.DB, project.ID, ev.RefKey())
	if dep != nil && !isInFlight(dep.Status) && !deployModeMatches(project, dep) {
		logger.Info("poll: deploy mode changed, rebuilding tag", "repo", project.RepoFullName,
			"tag", name, "mode", project.DeployMode)
		go p.Deployer.Apply(ctx, project, ev)
		return
	}
	if decidePollAction(dep, sha, true) == pollDeploy {
		logger.Info("poll: deploying tag", "repo", project.RepoFullName, "tag", name, "sha", shortSHA(sha))
		go p.Deployer.Apply(ctx, project, ev)
	}
}

func (p *Poller) reconcileProject(ctx context.Context, project *model.Project) error {
	prs, err := p.GitHub.ListOpenPRs(project.RepoFullName)
	if err != nil {
		// A fetch failure must never destroy environments: we do not know which
		// PRs are still open, so the only safe move is to change nothing.
		return err
	}
	open := make(map[int]PullRequest, len(prs))
	for _, pr := range prs {
		open[pr.Number] = pr
	}
	for _, pr := range prs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		satisfied := LabelsSatisfied(project.Labels, pr.LabelNames())
		ev := PREvent{Action: "poll", Number: pr.Number, HeadSHA: pr.Head.SHA,
			HeadRef: pr.Head.Ref, HeadRepo: forkRepo(project.RepoFullName, pr.Head.Repo.FullName),
			RepoFullName: project.RepoFullName}
		dep := activeDeploymentByRef(p.DB, project.ID, ev.RefKey())
		if dep != nil && !isInFlight(dep.Status) && !deployModeMatches(project, dep) {
			logger.Info("poll: deploy mode changed, rebuilding", "repo", project.RepoFullName,
				"pr", pr.Number, "mode", project.DeployMode)
			go p.Deployer.Apply(ctx, project, ev)
			continue
		}
		switch decidePollAction(dep, pr.Head.SHA, satisfied) {
		case pollDeploy:
			logger.Info("poll: deploying", "repo", project.RepoFullName, "pr", pr.Number,
				"sha", shortSHA(pr.Head.SHA))
			// A slow deployment must not stall the reconcile of other projects.
			go p.Deployer.Apply(ctx, project, ev)
		case pollDestroy:
			logger.Info("poll: reclaiming environment of a PR that no longer qualifies",
				"repo", project.RepoFullName, "pr", pr.Number, "labels", project.Labels)
			p.Deployer.Destroy(ctx, project, ev, "PR 不再满足触发标签")
		}
	}

	// Watched branches behave like a PR with a single, moving head.
	for _, branch := range SplitList(project.Branches) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ev := PREvent{Action: "poll", Branch: branch, HeadRef: branch, RepoFullName: project.RepoFullName}
		sha, err := p.GitHub.BranchHeadSHA(project.RepoFullName, branch)
		if err != nil {
			if !IsNotFound(err) {
				logger.Warn("poll branch failed", "repo", project.RepoFullName, "branch", branch, "err", err)
				continue
			}
			if dep := activeDeploymentByRef(p.DB, project.ID, ev.RefKey()); dep != nil && !isInFlight(dep.Status) {
				logger.Info("poll: reclaiming environment of a deleted branch",
					"repo", project.RepoFullName, "branch", branch)
				p.Deployer.Destroy(ctx, project, ev, "分支已删除")
			}
			continue
		}
		ev.HeadSHA = sha
		dep := activeDeploymentByRef(p.DB, project.ID, ev.RefKey())
		if dep != nil && !isInFlight(dep.Status) && !deployModeMatches(project, dep) {
			logger.Info("poll: deploy mode changed, rebuilding branch", "repo", project.RepoFullName,
				"branch", branch, "mode", project.DeployMode)
			go p.Deployer.Apply(ctx, project, ev)
			continue
		}
		if decidePollAction(dep, sha, true) == pollDeploy {
			logger.Info("poll: deploying branch", "repo", project.RepoFullName,
				"branch", branch, "sha", shortSHA(sha))
			go p.Deployer.Apply(ctx, project, ev)
		}
	}

	// A release environment is opt-in: one environment tracks the newest tag.
	p.reconcileLatestTag(ctx, project)

	// Environments whose source disappeared must go away, otherwise a missed
	// event (or a removed configuration) would leak a VM forever.
	var active []model.Deployment
	p.DB.Where("project_id = ? AND destroyed_at IS NULL", project.ID).Find(&active)
	for _, dep := range active {
		if isInFlight(dep.Status) {
			continue
		}
		if dep.Source == model.SourceTag {
			// Tag environments are owned by reconcileLatestTag, which replaces or
			// reclaims them; they have no PR to look up here.
			continue
		}
		if dep.Source == model.SourceBranch {
			// Deleted branches are handled above; here we only drop branches that
			// the project no longer watches.
			if BranchConfigured(project.Branches, dep.Branch) {
				continue
			}
			logger.Info("poll: reclaiming environment of a branch removed from the project",
				"repo", project.RepoFullName, "branch", dep.Branch)
			p.Deployer.Destroy(ctx, project, PREvent{Branch: dep.Branch, HeadRef: dep.Branch,
				RepoFullName: project.RepoFullName}, "分支已从项目中移除")
			continue
		}
		if _, ok := open[dep.PRNumber]; ok {
			continue
		}
		logger.Info("poll: reclaiming environment of a closed PR",
			"repo", project.RepoFullName, "pr", dep.PRNumber, "status", dep.Status)
		p.Deployer.Destroy(ctx, project, PREvent{Number: dep.PRNumber, RepoFullName: project.RepoFullName}, "PR 已关闭或合并")
	}
	return nil
}

// forkRepo keeps the head repository only when the PR comes from a fork.
func forkRepo(projectRepo, headRepo string) string {
	if headRepo == "" || strings.EqualFold(headRepo, projectRepo) {
		return ""
	}
	return headRepo
}

// pollAction is the outcome of one reconcile decision.
type pollAction int

const (
	pollSkip pollAction = iota
	pollDeploy
	pollDestroy
)

// decidePollAction is the reconcile rule, kept pure so it is unit testable
// without a database, GitHub or libvirt:
//
//   - no environment yet            -> deploy when the labels qualify
//   - a pass already in flight      -> never stomp on it
//   - labels no longer satisfied    -> reclaim the environment
//   - same commit as the record     -> nothing to do (includes failed, so a
//     broken PR does not rebuild a VM every interval)
//   - a different commit            -> rebuild
func decidePollAction(dep *model.Deployment, headSHA string, satisfied bool) pollAction {
	if dep == nil {
		if satisfied {
			return pollDeploy
		}
		return pollSkip
	}
	if isInFlight(dep.Status) {
		return pollSkip
	}
	if !satisfied {
		return pollDestroy
	}
	if dep.HeadSHA == headSHA {
		return pollSkip
	}
	return pollDeploy
}

// isInFlight reports whether a deployment is being mutated right now.
func isInFlight(status string) bool {
	switch status {
	case model.StatusPending, model.StatusProvisioning,
		model.StatusDeploying, model.StatusDestroying:
		return true
	}
	return false
}

// activeDeploymentByRef returns the live environment of one ref (PR or branch).
func activeDeploymentByRef(db *gorm.DB, projectID uint, refKey string) *model.Deployment {
	var dep model.Deployment
	err := db.Where("project_id = ? AND ref_key = ? AND destroyed_at IS NULL", projectID, refKey).
		Order("id desc").First(&dep).Error
	if err != nil {
		return nil
	}
	return &dep
}
