package handler

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

// ListDeployments returns preview environments.
func (h *Handler) ListDeployments(c *gin.Context) {
	page, size := pageParams(c)
	q := h.DB.Model(&model.Deployment{})
	if pid := c.Query("project_id"); pid != "" {
		q = q.Where("project_id = ?", pid)
	}
	if status := c.Query("status"); status != "" {
		q = q.Where("status = ?", status)
	}
	if source := c.Query("source"); source != "" {
		q = q.Where("source = ?", source)
	}
	// The machine and the workload are filtered separately: "VM is up but the app
	// failed" is a different situation than "the VM never started".
	if vm := c.Query("vm_status"); vm != "" {
		q = q.Where("vm_status = ?", vm)
	}
	if app := c.Query("app_status"); app != "" {
		q = q.Where("app_status = ?", app)
	}
	// q matches what an operator sees in the list: branch, VM name, image, the
	// PR number or the commit.
	if keyword := strings.TrimSpace(c.Query("q")); keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where(`branch LIKE ? OR vm_name LIKE ? OR image_ref LIKE ? OR head_sha LIKE ?
			OR CAST(pr_number AS TEXT) LIKE ?`, like, like, like, like, like)
	}
	var total int64
	q.Count(&total)
	var items []model.Deployment
	q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	paged(c, h.deploymentItems(items), total, page, size)
}

// DeploymentLogs returns the deployment's log collected from the VM.
func (h *Handler) DeploymentLogs(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	if !service.TerminalReady(&dep) {
		fail(c, http.StatusConflict, "not_ready", "该环境没有可登录的虚拟机，暂时看不到日志")
		return
	}
	ctx, cancel := context.WithTimeout(backgroundContext(), 40*time.Second)
	defer cancel()
	text, truncated, err := h.Deployer.DeploymentLogs(ctx, &project, &dep, queryInt(c, "tail", 200))
	if err != nil {
		logger.Warn("read deployment logs failed", "deployment", dep.ID, "err", err)
		fail(c, http.StatusBadGateway, "logs_failed", "读取日志失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"text": text, "truncated": truncated}})
}

// GetDeployment returns one environment.
func (h *Handler) GetDeployment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": h.deploymentItems([]model.Deployment{dep})[0]})
}

// deploymentItem carries the deployment plus the pull request it belongs to, so
// the UI can link straight back to the PR without a second request.
type deploymentItem struct {
	model.Deployment
	RepoFullName string `json:"repo_full_name"`
	PullURL      string `json:"pull_url"`
	// HasKey tells the UI whether the environment's private key can be
	// downloaded.
	HasKey bool `json:"has_key"`
	// TerminalReady tells the UI whether opening a shell makes sense yet.
	TerminalReady bool `json:"terminal_ready"`
}

// deploymentItems decorates deployments with their project's repo and PR link.
func (h *Handler) deploymentItems(deps []model.Deployment) []deploymentItem {
	ids := make([]uint, 0, len(deps))
	seen := make(map[uint]struct{}, len(deps))
	for _, d := range deps {
		if _, ok := seen[d.ProjectID]; !ok {
			seen[d.ProjectID] = struct{}{}
			ids = append(ids, d.ProjectID)
		}
	}
	projects := make(map[uint]model.Project, len(ids))
	if len(ids) > 0 {
		var list []model.Project
		h.DB.Where("id IN ?", ids).Find(&list)
		for _, p := range list {
			projects[p.ID] = p
		}
	}
	out := make([]deploymentItem, 0, len(deps))
	for _, d := range deps {
		item := deploymentItem{Deployment: d}
		item.HasKey = d.SSHKeyPath != "" && d.Status != model.StatusDestroyed
		item.TerminalReady = service.TerminalReady(&d)
		if p, ok := projects[d.ProjectID]; ok {
			item.RepoFullName = p.RepoFullName
			item.PullURL = pullRequestURL(p.RepoFullName, d.PRNumber)
		}
		out = append(out, item)
	}
	return out
}

// pullRequestURL builds the browser URL of a pull request.
func pullRequestURL(repo string, number int) string {
	if repo == "" || number <= 0 {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/pull/%d", repo, number)
}

// DestroyDeployment tears down the environment of one deployment.
func (h *Handler) DestroyDeployment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		// The project was deleted while the deployment row survived. There is no
		// target left to destroy the VM with, so mark the record instead of
		// answering 404 while the UI keeps showing it as running.
		now := time.Now()
		dep.Status = model.StatusDestroyed
		dep.DestroyedAt = &now
		dep.SSHKeyPath = ""
		dep.VMIP = ""
		dep.HealthURL = ""
		h.DB.Save(&dep)
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true, "note": "项目已删除，仅清理了记录"}})
		return
	}
	go h.Deployer.Destroy(backgroundContext(), &project, service.PREvent{Number: dep.PRNumber}, "管理员手动回收")
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
}

// ListEvents returns the audit trail.
func (h *Handler) ListEvents(c *gin.Context) {
	page, size := pageParams(c)
	q := h.DB.Model(&model.Event{})
	if pid := c.Query("project_id"); pid != "" {
		q = q.Where("project_id = ?", pid)
	}
	var total int64
	q.Count(&total)
	var items []model.Event
	q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	paged(c, items, total, page, size)
}

func parseUint(raw string) uint {
	v, _ := strconv.ParseUint(raw, 10, 64)
	return uint(v)
}

// RedeployDeployment rebuilds an environment from the commit it already tracks.
// It is the manual equivalent of a pull request update: the old VM is dropped and
// a fresh one is created from the same head SHA.
func (h *Handler) RedeployDeployment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	if dep.Status == model.StatusDestroyed {
		fail(c, http.StatusConflict, "destroyed", "环境已销毁，无法重新部署")
		return
	}
	rebuild := c.Query("rebuild") != ""
	// A rebuild is always allowed while the environment still owns a machine: it
	// is the way out of a deployment that is running or stuck. A plain redeploy
	// still waits for the in-flight deployment to finish.
	if !rebuild {
		switch dep.Status {
		case model.StatusProvisioning, model.StatusDeploying, model.StatusDestroying:
			fail(c, http.StatusConflict, "in_flight", "部署正在进行中，请稍后再试")
			return
		}
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	ev := service.PREvent{
		Action: "redeploy", Number: dep.PRNumber, HeadSHA: dep.HeadSHA,
		HeadRef: dep.HeadRef, HeadRepo: dep.HeadRepo, Branch: dep.Branch,
		Force: true, Rebuild: rebuild, RepoFullName: project.RepoFullName,
	}
	h.Events.Emit(service.EventRedeploy, &project.ID, &dep.ID, "收到手动重新部署请求",
		map[string]any{"ref": dep.RefKey, "sha": dep.HeadSHA, "rebuild": rebuild})
	if rebuild {
		h.Deployer.Rebuild(backgroundContext(), &project, &dep, ev)
	} else {
		go h.Deployer.Apply(backgroundContext(), &project, ev)
	}
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
}
